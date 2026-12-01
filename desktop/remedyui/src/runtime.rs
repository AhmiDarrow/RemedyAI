//! Spawn remedy-runtime and talk to it over HTTP+SSE on 127.0.0.1:7400.

use crate::sse::Parser;
use crate::studio::{ChatMessage, Session, WorkMode};
use remedy_ui::net::{Http, Request};
use remedy_ui::reactive::Cancel;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};

#[path = "sidecar.rs"]
mod sidecar;

/// Default loopback origin (no `/api` suffix).
pub const DEFAULT_ORIGIN: &str = "http://127.0.0.1:7400";

/// HTTP client for one runtime, with the bearer already set.
#[derive(Clone)]
pub struct Client {
    http: Http,
    /// Kept so the first contact can check who is listening before the bearer goes out.
    origin: String,
    token: Option<String>,
}

impl Client {
    /// A client for `origin` (e.g. `http://127.0.0.1:7400`) with `token` as Bearer, if any.
    pub fn new(origin: &str, token: Option<&str>) -> Self {
        let base = format!("{}/api", origin.trim_end_matches('/'));
        let mut http = Http::new(&base);
        if let Some(t) = token.filter(|t| !t.is_empty()) {
            http = http.header("Authorization", format!("Bearer {t}"));
        }
        Client { http, origin: origin.to_string(), token: token.filter(|t| !t.is_empty()).map(str::to_string) }
    }

    /// A clone of the bearer-backed client.
    ///
    /// Setup, chat-depth, Grove, diagnostics, and the rails call through it.
    /// Settings moves one onto a worker thread. Cloning shares the cookie jar
    /// and the headers. The base is already `{origin}/api`.
    pub(crate) fn http(&self) -> Http {
        self.http.clone()
    }
}

/// Origin override: `$REMEDY_API`, else the default loopback port.
pub fn origin() -> String {
    std::env::var("REMEDY_API")
        .ok()
        .map(|s| s.trim().trim_end_matches('/').to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| DEFAULT_ORIGIN.into())
}

/// True when the app should not spawn a sidecar (tests, or an explicit opt-out).
pub fn spawn_disabled() -> bool {
    matches!(
        std::env::var("REMEDY_DESKTOP_NO_SPAWN")
            .unwrap_or_default()
            .to_ascii_lowercase()
            .as_str(),
        "1" | "true" | "yes" | "on"
    )
}

/// Bearer: `$REMEDY_API_KEY`, then `~/.remedy/auth/local_api_token` (or `.posix`).
///
/// The file may be a legacy plaintext token or a Windows DPAPI envelope
/// (`{"v":2,"dpapi":"<base64>"}`), the same format the 0.70.5 Tauri shell
/// wrote. Skipping the envelope left the 1.0 port signed out of the local
/// API, so setup sat on "Could not reach your Remedy settings".
pub fn load_token() -> Option<String> {
    if let Ok(k) = std::env::var("REMEDY_API_KEY") {
        let k = k.trim().to_string();
        if k.len() >= 8 {
            return Some(k);
        }
    }
    let dir = remedy_home().join("auth");
    let primary = dir.join("local_api_token");
    if primary.is_file() {
        if let Ok(raw) = std::fs::read(&primary) {
            match decode_local_api_token_bytes(&raw) {
                Ok(tok) => return Some(tok),
                Err(_) => {
                    let alt = dir.join("local_api_token.posix");
                    if let Ok(raw2) = std::fs::read(&alt) {
                        if let Ok(tok) = decode_local_api_token_bytes(&raw2) {
                            return Some(tok);
                        }
                    }
                }
            }
        }
    } else {
        let alt = dir.join("local_api_token.posix");
        if let Ok(raw) = std::fs::read(&alt) {
            if let Ok(tok) = decode_local_api_token_bytes(&raw) {
                return Some(tok);
            }
        }
    }
    None
}

/// Decode on-disk local API token bytes. Same rules as the Tauri shell:
/// a plaintext line, or a `{"v": 2, "dpapi": "<base64>"}` envelope.
pub(crate) fn decode_local_api_token_bytes(raw: &[u8]) -> Result<String, String> {
    let text = String::from_utf8_lossy(raw).trim().to_string();
    if text.is_empty() {
        return Err("local API token is empty or invalid".into());
    }
    if text.starts_with('{') {
        let v: serde_json::Value =
            serde_json::from_str(&text).map_err(|e| format!("token envelope JSON: {e}"))?;
        let is_v2 = v.get("v").and_then(|x| x.as_i64()) == Some(2)
            || v.get("v").and_then(|x| x.as_u64()) == Some(2);
        if is_v2 {
            if let Some(b64) = v.get("dpapi").and_then(|x| x.as_str()) {
                use base64::Engine;
                let cipher = base64::engine::general_purpose::STANDARD
                    .decode(b64.trim())
                    .map_err(|e| format!("token dpapi base64: {e}"))?;
                let plain = dpapi_unprotect_user(&cipher)?;
                let tok = String::from_utf8(plain)
                    .map_err(|e| format!("token utf-8: {e}"))?
                    .trim()
                    .to_string();
                if tok.len() < 16 {
                    return Err("local API token is empty or invalid".into());
                }
                return Ok(tok);
            }
        }
        return Err("local API token envelope unrecognized".into());
    }
    if text.len() < 16 {
        return Err("local API token is empty or invalid".into());
    }
    Ok(text)
}

#[cfg(target_os = "windows")]
fn dpapi_unprotect_user(cipher: &[u8]) -> Result<Vec<u8>, String> {
    use std::ptr;

    #[repr(C)]
    struct DataBlob {
        cb_data: u32,
        pb_data: *mut u8,
    }

    #[link(name = "crypt32")]
    unsafe extern "system" {
        fn CryptUnprotectData(
            p_data_in: *const DataBlob,
            ppsz_data_descr: *mut *mut u16,
            p_optional_entropy: *const DataBlob,
            pv_reserved: *mut core::ffi::c_void,
            p_prompt_struct: *mut core::ffi::c_void,
            dw_flags: u32,
            p_data_out: *mut DataBlob,
        ) -> i32;
    }

    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn LocalFree(h: *mut core::ffi::c_void) -> *mut core::ffi::c_void;
    }

    if cipher.is_empty() {
        return Err("empty DPAPI ciphertext".into());
    }
    let in_blob = DataBlob {
        cb_data: cipher.len() as u32,
        // CryptUnprotectData does not mutate input; cast is for C ABI only.
        pb_data: cipher.as_ptr() as *mut u8,
    };
    let mut out_blob = DataBlob {
        cb_data: 0,
        pb_data: ptr::null_mut(),
    };
    // CRYPTPROTECT_UI_FORBIDDEN = 0x1
    let ok = unsafe {
        CryptUnprotectData(
            &in_blob,
            ptr::null_mut(),
            ptr::null(),
            ptr::null_mut(),
            ptr::null_mut(),
            0x1,
            &mut out_blob,
        )
    };
    if ok == 0 {
        return Err("CryptUnprotectData failed for local API token".into());
    }
    let result = unsafe {
        let slice = std::slice::from_raw_parts(out_blob.pb_data, out_blob.cb_data as usize);
        let v = slice.to_vec();
        LocalFree(out_blob.pb_data as *mut core::ffi::c_void);
        v
    };
    Ok(result)
}

#[cfg(not(target_os = "windows"))]
fn dpapi_unprotect_user(_cipher: &[u8]) -> Result<Vec<u8>, String> {
    Err("DPAPI envelopes are only supported on Windows".into())
}

/// Same directory the Tauri shell uses: `REMEDY_HOME`, else `%USERPROFILE%\.remedy`
/// on Windows (even when a Git Bash `HOME` is set), else `$HOME/.remedy`.
/// Updates must keep reading this tree. Nothing here deletes that folder;
/// callers only add their own files under it.
pub fn remedy_home() -> PathBuf {
    let remedy = std::env::var("REMEDY_HOME").ok();
    let profile = std::env::var("USERPROFILE").ok();
    let home = std::env::var("HOME").ok();
    remedy_home_from(remedy.as_deref(), profile.as_deref(), home.as_deref())
}

pub(crate) fn remedy_home_from(
    remedy_home: Option<&str>,
    userprofile: Option<&str>,
    home: Option<&str>,
) -> PathBuf {
    if let Some(h) = remedy_home.map(str::trim).filter(|s| !s.is_empty()) {
        return PathBuf::from(h);
    }
    // Windows prefers USERPROFILE even when a Git Bash HOME is also set.
    let base = if cfg!(windows) {
        userprofile
    } else {
        home
    };
    let base = base.map(str::trim).filter(|s| !s.is_empty()).unwrap_or(".");
    PathBuf::from(base).join(".remedy")
}

/// What [`ensure_running`] did. The splash uses `MissingBinary` to fail
/// immediately instead of waiting ~90s for a server that will never start.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum EnsureOutcome {
    /// Tests, or an explicit opt-out.
    Disabled,
    /// `/api/ping` or `/api/status` already answered.
    AlreadyUp,
    /// A sidecar process was started.
    Spawned,
    /// No `remedy-runtime` (or `remedy`) next to the app or on PATH.
    MissingBinary,
    /// The process could not be started.
    SpawnFailed,
}

/// Starts `remedy-runtime --serve` (or `remedy serve`) if nothing is already on the port.
/// The child is supervised: a job object / parent-death signal ties it to this
/// process, and a watchdog respawns it after a crash. [`restart`] kills and
/// starts a fresh one. A server this process did not start is left alone.
pub fn ensure_running() -> EnsureOutcome {
    sidecar::ensure_running()
}

/// Kill the managed sidecar and start a new one. See [`sidecar::RestartOutcome`].
pub fn restart() -> sidecar::RestartOutcome {
    sidecar::restart()
}

pub use sidecar::{RestartOutcome, note_exiting, snapshot as sidecar_snapshot};

/// Past 32 MB the log moves to `<name>.1` (replacing the older one), so a
/// crash-looping sidecar cannot fill the disk while the last run stays readable.
pub(crate) fn rotate_log(path: &Path) {
    const ROTATE_AT: u64 = 32 * 1024 * 1024;
    if std::fs::metadata(path).is_ok_and(|m| m.len() > ROTATE_AT) {
        let mut old = path.as_os_str().to_owned();
        old.push(".1");
        let _ = std::fs::rename(path, PathBuf::from(old));
    }
}

pub(crate) fn log_desktop(msg: &str) {
    let path = remedy_home().join("logs").join("desktop.log");
    if let Some(parent) = path.parent() {
        let _ = std::fs::create_dir_all(parent);
    }
    rotate_log(&path);
    if let Ok(mut f) = std::fs::OpenOptions::new().create(true).append(true).open(&path) {
        use std::io::Write;
        let ts = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| format!("{}.{:03}", d.as_secs(), d.subsec_millis()))
            .unwrap_or_else(|_| "0".into());
        let _ = writeln!(f, "{ts} {msg}");
    }
}

/// Writes panics (thread, message, backtrace) to `desktop.log` as well as
/// stderr. The 1.0.0 Windows build aborted on a background-thread panic
/// with nothing in the log, because the binary is a Windows subsystem app.
pub fn install_panic_hook() {
    use std::sync::Once;
    static ONCE: Once = Once::new();
    ONCE.call_once(|| {
        let previous = std::panic::take_hook();
        std::panic::set_hook(Box::new(move |info| {
            let thread = std::thread::current();
            let name = thread.name().unwrap_or("unnamed");
            let id = thread.id();
            let loc = info
                .location()
                .map(|l| format!("{}:{}:{}", l.file(), l.line(), l.column()))
                .unwrap_or_else(|| "unknown".into());
            let payload = panic_payload(info);
            // A binding that fails on every run would write a backtrace each time and fill
            // the disk. The first one of a kind is enough.
            if !first_of_its_kind(&format!("{loc} {payload}")) {
                return;
            }
            let backtrace = std::backtrace::Backtrace::force_capture();
            log_desktop(&format_panic(
                name,
                &format!("{id:?}"),
                &loc,
                &payload,
                &backtrace.to_string(),
            ));
            previous(info);
        }));
    });
}

/// The last stop for a binding that panics. The engine hands such a panic to the nearest
/// error boundary, then to the window that owns the binding's element; with neither it
/// unwinds and the app closes. Bindings with no owner chain reach neither: a list's first
/// run (before its binding is attached to its element), and rows a list builds while it is
/// being removed (built unowned, over signals that removal already dropped). Those are
/// logged with where the binding was made, stopped, and the window carries on. Register it
/// after the main window opens so the window's own handler is asked first.
pub fn contain_unowned_binding_panics(main: &remedy_ui::Ui) {
    let weak = main.downgrade();
    let _ = remedy_ui::reactive::add_panic_handler(move |c| {
        if weak.upgrade().is_some_and(|ui| ui.element_of_binding(c.node).is_some()) {
            return false;
        }
        let at = c
            .created_at
            .map(|l| format!("{}:{}", l.file(), l.line()))
            .unwrap_or_else(|| "unknown".into());
        log_desktop(&format!("CONTAINED a binding panic (made at {at}): {}", c.message));
        true
    });
}

/// True the first time `key` is seen in this run of the app.
fn first_of_its_kind(key: &str) -> bool {
    use std::sync::{Mutex, OnceLock};
    static SEEN: OnceLock<Mutex<std::collections::HashSet<String>>> = OnceLock::new();
    SEEN.get_or_init(Default::default)
        .lock()
        .map(|mut seen| seen.insert(key.to_string()))
        .unwrap_or(true)
}

/// Logs each failure a window's error boundary (or the window itself) caught, once per
/// kind: what failed, the element's path in the tree, and where it was made.
pub fn log_window_failures(ui: &remedy_ui::Ui) {
    ui.set_error_hook(Some(std::rc::Rc::new(|e: &remedy_ui::CaughtError| {
        let at = e
            .location
            .map(|l| format!("{}:{}", l.file(), l.line()))
            .unwrap_or_else(|| "unknown".into());
        if first_of_its_kind(&format!("{at} {} {}", e.element_path, e.message)) {
            log_desktop(&format!(
                "CAUGHT {:?} failure at {} (made at {at}): {}",
                e.phase, e.element_path, e.message
            ));
        }
    })));
}

fn panic_payload(info: &std::panic::PanicHookInfo<'_>) -> String {
    if let Some(s) = info.payload().downcast_ref::<&str>() {
        (*s).to_string()
    } else if let Some(s) = info.payload().downcast_ref::<String>() {
        s.clone()
    } else {
        "Box<dyn Any>".into()
    }
}

pub(crate) fn format_panic(
    thread: &str,
    thread_id: &str,
    location: &str,
    payload: &str,
    backtrace: &str,
) -> String {
    format!(
        "PANIC thread={thread} id={thread_id} at {location}: {payload}\n{backtrace}"
    )
}

pub(crate) fn file_name_starts(p: &Path, prefix: &str) -> bool {
    p.file_name()
        .and_then(|n| n.to_str())
        .map(|n| n.to_ascii_lowercase().starts_with(prefix))
        .unwrap_or(false)
}

/// File names the installer and the old Tauri bundle use, plus PATH fallbacks.
pub(crate) const RUNTIME_NAMES: &[&str] = &[
    "remedy-runtime.exe",
    "remedy-runtime",
    "remedy-runtime-x86_64-pc-windows-msvc.exe",
    "remedy-runtime-x86_64-pc-windows-msvc",
    "remedy-runtime-aarch64-pc-windows-msvc.exe",
    "remedy-runtime-aarch64-pc-windows-msvc",
    "remedy-runtime-x86_64-unknown-linux-gnu",
    "remedy-runtime-aarch64-unknown-linux-gnu",
    "remedy-runtime-x86_64-apple-darwin",
    "remedy-runtime-aarch64-apple-darwin",
];

fn find_runtime() -> Option<PathBuf> {
    let exe_dir = std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(Path::to_path_buf));
    let cwd = std::env::current_dir().ok();
    find_runtime_from(exe_dir.as_deref(), cwd.as_deref(), std::env::var_os("PATH").as_deref())
}

/// Locate the sidecar given explicit search roots. Used by tests so a
/// `remedy-runtime.exe` next to the app is found on every host, including Linux CI.
pub(crate) fn find_runtime_from(
    exe_dir: Option<&Path>,
    cwd: Option<&Path>,
    path: Option<&std::ffi::OsStr>,
) -> Option<PathBuf> {
    if let Some(dir) = exe_dir {
        for name in RUNTIME_NAMES {
            if let Some(p) = existing_file(&dir.join(name)) {
                return Some(p);
            }
        }
    }
    if let Some(cwd) = cwd {
        for rel in ["bin", "desktop/bin"] {
            for name in RUNTIME_NAMES {
                if let Some(p) = existing_file(&cwd.join(rel).join(name)) {
                    return Some(p);
                }
            }
        }
        for rel in [
            ".venv/bin/remedy",
            ".venv/Scripts/remedy.exe",
            ".venv/Scripts/remedy",
            "../.venv/bin/remedy",
            "../.venv/Scripts/remedy.exe",
            "../../.venv/bin/remedy",
            "../../.venv/Scripts/remedy.exe",
        ] {
            if let Some(p) = existing_file(&cwd.join(rel)) {
                return Some(p);
            }
        }
    }
    if let Ok(uv) = std::env::var("UV_PROJECT_ENVIRONMENT") {
        for name in ["remedy", "remedy.exe"] {
            if let Some(p) = existing_file(&PathBuf::from(&uv).join("bin").join(name)) {
                return Some(p);
            }
            if let Some(p) = existing_file(&PathBuf::from(&uv).join("Scripts").join(name)) {
                return Some(p);
            }
        }
    }
    which_in("remedy-runtime", path).or_else(|| which_in("remedy", path))
}

/// `path` is a file, or on Windows the same path with `.exe` appended.
fn existing_file(p: &Path) -> Option<PathBuf> {
    if p.is_file() {
        return Some(p.to_path_buf());
    }
    if p.extension().is_none() {
        let exe = p.with_extension("exe");
        if exe.is_file() {
            return Some(exe);
        }
    }
    None
}

fn which(name: &str) -> Option<PathBuf> {
    which_in(name, std::env::var_os("PATH").as_deref())
}

fn which_in(name: &str, path: Option<&std::ffi::OsStr>) -> Option<PathBuf> {
    let path = path?;
    for dir in std::env::split_paths(path) {
        if let Some(p) = existing_file(&dir.join(name)) {
            return Some(p);
        }
    }
    None
}

/// Probe `/api/ping` then `/api/status` up to `attempts` times, with the same
/// backoff the splash uses (250ms doubling to 2s). True once the backend answers.
pub fn wait_until_up(origin: &str, token: Option<&str>, attempts: u32) -> bool {
    let attempts = attempts.max(1);
    for n in 1..=attempts {
        if ping_blocking(origin, token) {
            return true;
        }
        if n == attempts {
            break;
        }
        let shift = (n - 1).min(3);
        let wait = 250u64.saturating_mul(1u64 << shift).min(2000);
        std::thread::sleep(std::time::Duration::from_millis(wait));
    }
    false
}

/// HMAC-SHA256, as hex.
fn hmac_hex(key: &[u8], msg: &[u8]) -> String {
    use sha2::{Digest, Sha256};
    let mut block = [0u8; 64];
    if key.len() > 64 {
        block[..32].copy_from_slice(&Sha256::digest(key));
    } else {
        block[..key.len()].copy_from_slice(key);
    }
    let mut inner = Sha256::new();
    inner.update(block.map(|b| b ^ 0x36));
    inner.update(msg);
    let mut outer = Sha256::new();
    outer.update(block.map(|b| b ^ 0x5c));
    outer.update(inner.finalize());
    outer.finalize().iter().map(|b| format!("{b:02x}")).collect()
}

#[cfg(test)]
#[test]
fn hmac_matches_rfc4231_case_2() {
    assert_eq!(
        hmac_hex(b"Jefe", b"what do ya want for nothing?"),
        "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843"
    );
}

/// Whether the program answering at `origin` holds `token`, asked without
/// sending it. Another program (or another user's) on the port cannot answer,
/// so it never gets the token from us.
pub(crate) fn listener_is_ours(origin: &str, token: &str) -> bool {
    use std::hash::{BuildHasher, Hasher};
    // Unpredictable per call: std's hasher keys come from the OS.
    let word = || std::collections::hash_map::RandomState::new().build_hasher().finish();
    let nonce = format!("{:016x}{:016x}", word(), word());
    let got = Client::new(origin, None)
        .http
        .send_blocking(Request::get(&format!("ping?nonce={nonce}")), &Cancel::new())
        .ok()
        .and_then(|r| r.json::<serde_json::Value>().ok())
        .and_then(|v| v.get("proof").and_then(|p| p.as_str()).map(str::to_string));
    got.is_some_and(|p| p == hmac_hex(token.as_bytes(), format!("remedy-proof/1:{nonce}").as_bytes()))
}

pub(crate) fn ping_blocking(origin: &str, token: Option<&str>) -> bool {
    if let Some(t) = token.filter(|t| !t.is_empty()) {
        if !listener_is_ours(origin, t) {
            return false;
        }
    }
    let client = Client::new(origin, token);
    let cancel = Cancel::new();
    let ok_ping = client
        .http
        .send_blocking(Request::get("ping"), &cancel)
        .is_ok();
    ok_ping
        || client
            .http
            .send_blocking(Request::get("status"), &cancel)
            .is_ok()
}

/// Probes `/api/ping` (then `/api/status`) and reports readiness on the worker thread.
pub fn probe(client: &Client, done: impl FnOnce(bool, Option<String>) + Send + 'static) {
    let http = client.http.clone();
    let (origin, token) = (client.origin.clone(), client.token.clone());
    std::thread::Builder::new()
        .name("remedy-ping".into())
        .spawn(move || {
            if token.is_some_and(|t| !listener_is_ours(&origin, &t)) {
                return done(false, Some("the program on Remedy's port is not Remedy's runtime".into()));
            }
            let cancel = Cancel::new();
            match http.send_blocking(Request::get("ping"), &cancel) {
                Ok(_) => done(true, None),
                Err(_) => match http.send_blocking(Request::get("status"), &cancel) {
                    Ok(_) => done(true, None),
                    Err(e) => done(false, Some(e.to_string())),
                },
            }
        })
        .ok();
}

/// GET `/api/sessions`, page by page until the runtime runs out, so every
/// session is listed however many there are. Grove sessions are hidden.
pub fn list_sessions(
    client: &Client,
    done: impl FnOnce(Result<Vec<Session>, String>) + Send + 'static,
) {
    const PAGE: usize = 500;
    let http = client.http.clone();
    std::thread::Builder::new()
        .name("remedy-sessions".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let mut all = Vec::new();
            let mut seen = std::collections::HashSet::new();
            let mut offset = 0usize;
            let out = loop {
                let page = http
                    .send_blocking(Request::get(&format!("sessions?limit={PAGE}&offset={offset}")), &cancel)
                    .map_err(|e| e.to_string())
                    .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()));
                let v = match page {
                    Ok(v) => v,
                    Err(e) => break Err(e),
                };
                let rows = v.get("sessions").and_then(|s| s.as_array()).map_or(0, |a| a.len());
                // A chat touched mid-listing moves to the front and could come
                // round again on a later page: keep its first copy.
                for sess in parse_sessions(&v) {
                    if seen.insert(sess.id.clone()) {
                        all.push(sess);
                    }
                }
                if rows < PAGE {
                    break Ok(all);
                }
                offset += rows;
            };
            done(out);
        })
        .ok();
}

/// One session row from an event (`session` in a sync event), shaped like a list row.
pub fn parse_session_row(v: &serde_json::Value) -> Option<Session> {
    parse_sessions(&serde_json::json!({ "sessions": [v] })).into_iter().next()
}

fn parse_sessions(v: &serde_json::Value) -> Vec<Session> {
    let arr = v
        .get("sessions")
        .and_then(|s| s.as_array())
        .cloned()
        .unwrap_or_default();
    arr.into_iter()
        .filter_map(|row| {
            let origin = row
                .get("origin_channel")
                .and_then(|o| o.as_str())
                .unwrap_or("");
            if origin == "grove" {
                return None;
            }
            let id = row.get("id")?.as_str()?.to_string();
            let title = row
                .get("title")
                .and_then(|t| t.as_str())
                .unwrap_or("New chat")
                .to_string();
            let project_path = row
                .get("project_path")
                .and_then(|p| p.as_str())
                .map(|s| s.to_string())
                .filter(|s| !s.is_empty());
            let message_count = row
                .get("message_count")
                .and_then(|n| n.as_u64())
                .unwrap_or(0) as u32;
            let updated_at = row
                .get("updated_at")
                .and_then(|t| t.as_str())
                .map(|s| s.to_string());
            let pinned = row.get("pinned").and_then(|p| p.as_bool()).unwrap_or(false);
            let archived = row.get("archived").and_then(|p| p.as_bool()).unwrap_or(false);
            let tags = row
                .get("tags")
                .and_then(|t| t.as_array())
                .map(|a| {
                    a.iter()
                        .filter_map(|v| v.as_str().map(|s| s.to_string()))
                        .collect()
                })
                .unwrap_or_default();
            let claimed = row.get("claimed").and_then(|p| p.as_bool()).unwrap_or(false);
            let active_request_id = row
                .get("active_request_id")
                .and_then(|t| t.as_str())
                .unwrap_or("")
                .to_string();
            Some(Session {
                id,
                title,
                project_path,
                pinned,
                archived,
                tags,
                message_count,
                updated_at,
                claimed,
                active_request_id,
                project_missing: row.get("project_missing").and_then(|m| m.as_bool()).unwrap_or(false),
            })
        })
        .collect()
}

/// POST `/api/sessions`.
/// POST `/api/sessions`. `project_path` files the new chat under a project.
pub fn create_session(
    client: &Client,
    project_path: Option<String>,
    done: impl FnOnce(Result<Session, String>) + Send + 'static,
) {
    let http = client.http.clone();
    std::thread::Builder::new()
        .name("remedy-new-session".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let mut body = serde_json::json!({ "title": "New chat" });
            if let Some(pp) = project_path {
                body["project_path"] = serde_json::json!(pp);
            }
            let out = http
                .send_blocking(Request::post("sessions").json(&body), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()))
                .and_then(|v| {
                    parse_sessions(&serde_json::json!({ "sessions": [v] }))
                        .into_iter()
                        .next()
                        .ok_or_else(|| "the runtime did not return a session".into())
                });
            done(out);
        })
        .ok();
}


pub(crate) fn encode_path_seg(s: &str) -> String {
    let mut out = String::new();
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || b"-_.~".contains(&b) {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

/// DELETE `/api/sessions/{id}`.
pub fn delete_session(
    client: &Client,
    id: &str,
    done: impl FnOnce(Result<(), String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = format!("sessions/{}", encode_path_seg(id));
    std::thread::Builder::new()
        .name("remedy-delete-session".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::delete(&path), &cancel)
                .map(|_| ())
                .map_err(|e| e.to_string());
            done(out);
        })
        .ok();
}

/// GET `/api/sessions/{id}/messages`.
pub fn list_messages(
    client: &Client,
    id: &str,
    done: impl FnOnce(Result<Vec<ChatMessage>, String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = format!("sessions/{id}/messages?limit=200");
    std::thread::Builder::new()
        .name("remedy-messages".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::get(&path), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()))
                .map(|v| parse_messages(&v));
            done(out);
        })
        .ok();
}

pub(crate) fn parse_messages(v: &serde_json::Value) -> Vec<ChatMessage> {
    let arr = v
        .get("messages")
        .and_then(|s| s.as_array())
        .cloned()
        .unwrap_or_default();
    arr.into_iter()
        .filter_map(|row| {
            let id = row
                .get("id")
                .and_then(|t| t.as_str())
                .unwrap_or("")
                .to_string();
            let role = row.get("role")?.as_str()?.to_string();
            if role == "tool" {
                return None;
            }
            if row.get("reverted").and_then(|v| v.as_bool()) == Some(true) {
                return None;
            }
            let content = row
                .get("content")
                .and_then(|t| t.as_str())
                .unwrap_or("")
                .to_string();
            let calls = crate::work::json_array(row.get("tool_calls"));
            let results = crate::work::json_array(row.get("tool_results"));
            let steps = crate::work::steps_from_history(&calls, &results);
            let narrations: Vec<String> = steps.iter().filter_map(|s| s.narration.clone()).collect();
            let content = crate::work::strip_narration(&content, &narrations);
            let thinking = match row.get("thinking") {
                Some(serde_json::Value::String(s)) => s.clone(),
                Some(serde_json::Value::Array(items)) => {
                    items.iter().filter_map(|v| v.as_str()).collect::<Vec<_>>().join("")
                }
                _ => String::new(),
            };
            let created_at = row
                .get("created_at")
                .and_then(|t| t.as_str())
                .map(|s| s.to_string());
            let (user_reaction, agent_reaction) = if let Some(reactions) =
                row.get("reactions").and_then(|value| value.as_object())
            {
                (
                    reactions.get("user").and_then(|value| value.as_str()),
                    reactions.get("agent").and_then(|value| value.as_str()),
                )
            } else {
                // Older runtimes used flat fields.
                (
                    row.get("user_reaction")
                        .or_else(|| row.get("reaction"))
                        .and_then(|value| value.as_str()),
                    row.get("agent_reaction").and_then(|value| value.as_str()),
                )
            };
            let request_id = row
                .get("request_id")
                .and_then(|t| t.as_str())
                .unwrap_or("")
                .to_string();
            Some(ChatMessage {
                created_at,
                steps,
                thinking,
                user_reaction: user_reaction.unwrap_or_default().to_owned(),
                agent_reaction: agent_reaction.unwrap_or_default().to_owned(),
                request_id,
                ..ChatMessage::plain(id, role, content)
            })
        })
        .collect()
}

/// GET `/api/models` — id strings for the status-bar picker.
pub fn list_models(
    client: &Client,
    done: impl FnOnce(Result<Vec<String>, String>) + Send + 'static,
) {
    let http = client.http.clone();
    std::thread::Builder::new()
        .name("remedy-models".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::get("models"), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()))
                .map(|v| parse_models(&v));
            done(out);
        })
        .ok();
}

/// GET a JSON path (`diagnostics`, or a full `https://` address) on a worker thread.
pub fn get_json(
    client: &Client,
    path: &str,
    done: impl FnOnce(Result<serde_json::Value, String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = path.to_string();
    std::thread::Builder::new()
        .name("remedy-get".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::get(&path), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json().map_err(|e| e.to_string()));
            done(out);
        })
        .ok();
}

/// POST a JSON body on a worker thread.
pub fn post_json(
    client: &Client,
    path: &str,
    body: serde_json::Value,
    done: impl FnOnce(Result<serde_json::Value, String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = path.to_string();
    std::thread::Builder::new()
        .name("remedy-post".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::post(&path).json(&body), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json().map_err(|e| e.to_string()));
            done(out);
        })
        .ok();
}

fn parse_models(v: &serde_json::Value) -> Vec<String> {
    let arr = v
        .get("models")
        .or_else(|| v.as_array().map(|_| v))
        .and_then(|s| s.as_array())
        .cloned()
        .unwrap_or_default();
    arr.iter()
        .filter_map(|m| {
            if let Some(s) = m.as_str() {
                return Some(s.to_string());
            }
            m.get("id").and_then(|i| i.as_str()).map(|s| s.to_string())
        })
        .collect()
}


/// GET `/api/providers/connected` — picker rows plus the active provider/model.
pub fn list_connected_providers(
    client: &Client,
    done: impl FnOnce(Result<crate::model_picker::ConnectedList, String>) + Send + 'static,
) {
    let http = client.http.clone();
    std::thread::Builder::new()
        .name("remedy-providers".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::get("providers/connected"), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()))
                .map(|v| crate::model_picker::parse_connected(&v));
            done(out);
        })
        .ok();
}

/// GET `/api/models` or `/api/models?provider=` (optional catalog `base_url`).
pub fn list_models_for(
    client: &Client,
    provider: Option<&str>,
    base_url: Option<&str>,
    done: impl FnOnce(Result<crate::model_picker::ModelsPage, String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = match provider {
        Some(p) if !p.is_empty() => {
            crate::setup::model::models_request_path(p, base_url.unwrap_or(""))
        }
        _ => "models".into(),
    };
    std::thread::Builder::new()
        .name("remedy-models".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::get(&path), &cancel)
                .map_err(|e| e.to_string())
                .and_then(|r| r.json::<serde_json::Value>().map_err(|e| e.to_string()))
                .map(|v| crate::model_picker::parse_models_page(&v));
            done(out);
        })
        .ok();
}

fn encode_query(s: &str) -> String {
    let mut out = String::new();
    for b in s.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(b as char)
            }
            _ => out.push_str(&format!("%{b:02X}")),
        }
    }
    out
}

/// Persist a provider/model switch. A live session uses `PUT /api/sessions/{id}/llm`
/// with `make_default` so Settings stays in sync; otherwise `PUT /api/settings`.
pub fn apply_llm(
    client: &Client,
    session_id: Option<String>,
    provider: &str,
    model: &str,
    done: impl FnOnce(Result<serde_json::Value, String>) + Send + 'static,
) {
    let http = client.http.clone();
    let (path, body) = if let Some(id) = session_id.filter(|s| !s.is_empty()) {
        (
            format!("sessions/{id}/llm"),
            crate::model_picker::session_body(provider, model, true),
        )
    } else {
        (
            "settings".into(),
            crate::model_picker::settings_body(provider, model),
        )
    };
    std::thread::Builder::new()
        .name("remedy-llm-switch".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = match http.send_blocking(Request::put(&path).json(&body), &cancel) {
                Ok(r) => r.json::<serde_json::Value>().map_err(|e| e.to_string()),
                Err(e) if e.status() == Some(409) => {
                    Err("Stop generation before switching provider or model.".into())
                }
                Err(e) => Err(e.to_string()),
            };
            done(out);
        })
        .ok();
}

/// POST `/api/sessions/{id}/abort` with reason `stop`.
pub fn abort_session(
    client: &Client,
    id: &str,
    done: impl FnOnce(Result<(), String>) + Send + 'static,
) {
    abort_with(client, id, "stop", done);
}

/// POST `/api/sessions/{id}/abort` with `reason` (`stop` or `supersede`).
pub fn abort_with(
    client: &Client,
    id: &str,
    reason: &str,
    done: impl FnOnce(Result<(), String>) + Send + 'static,
) {
    let http = client.http.clone();
    let path = format!("sessions/{id}/abort");
    let body = serde_json::json!({ "reason": reason });
    std::thread::Builder::new()
        .name("remedy-abort".into())
        .spawn(move || {
            let cancel = Cancel::new();
            let out = http
                .send_blocking(Request::post(&path).json(&body), &cancel)
                .map(|_| ())
                .map_err(|e| e.to_string());
            done(out);
        })
        .ok();
}

/// POST `/api/sessions/{id}/messages/stream` and deliver SSE frames to `on_frame`.
///
/// A 409 means the session still has a turn running. Right after an interrupt
/// that is the old turn winding down, so the request is tried again for a few
/// seconds. If it is still refused the frame is `busy` (`queued` when files
/// were attached): the message was NOT delivered, and the caller must say so.
/// `on_frame` runs on a worker thread.
pub fn stream_message(
    client: &Client,
    session_id: &str,
    text: &str,
    model: &str,
    provider: &str,
    mode: WorkMode,
    attachments: &[serde_json::Value],
    on_frame: impl Fn(String, String) + Send + Sync + 'static,
) {
    let path = format!("sessions/{session_id}/messages/stream");
    let mut body = serde_json::json!({
        "message": text,
        "model": model,
        "provider": provider,
        "plan_mode": matches!(mode, WorkMode::Plan),
        "chat_mode": matches!(mode, WorkMode::Chat),
    });
    let files = !attachments.is_empty();
    if files {
        body["attachments"] = serde_json::Value::Array(attachments.to_vec());
    }
    send_turn(client.http(), path, body, files, Arc::new(on_frame), BUSY_TRIES);
}

/// How often a refused turn is tried again, and how long apart.
const BUSY_TRIES: u32 = 12;
const BUSY_WAIT: std::time::Duration = std::time::Duration::from_millis(250);

fn send_turn(
    http: Http,
    path: String,
    body: serde_json::Value,
    files: bool,
    on_frame: Arc<dyn Fn(String, String) + Send + Sync>,
    tries_left: u32,
) {
    let again = (http.clone(), path.clone(), body.clone(), on_frame.clone());
    drive_stream_inner(http, Request::post(&path).json(&body), files, move |kind, data| {
        if kind == "busy" && tries_left > 0 {
            let (http, path, body, on_frame) = again.clone();
            let _ = std::thread::Builder::new().name("remedy-turn-retry".into()).spawn(move || {
                std::thread::sleep(BUSY_WAIT);
                send_turn(http, path, body, files, on_frame, tries_left - 1);
            });
            return;
        }
        on_frame(kind, data);
    });
}

/// GET or POST an SSE request and deliver frames to `on_frame` (worker thread).
pub fn drive_stream(
    http: Http,
    request: Request,
    on_frame: impl Fn(String, String) + Send + Sync + 'static,
) {
    drive_stream_inner(http, request, false, on_frame);
}

/// SSE chat turns and event subscriptions outlive the HTTP client's 30s
/// default. A tool-heavy turn that is still streaming surfaces that cutoff
/// as "the server did not answer in time". `None` keeps the stream open
/// until the sidecar ends it or the owner cancels.
pub(crate) fn stream_request(request: Request) -> Request {
    request.timeout(None)
}

fn drive_stream_inner(
    http: Http,
    request: Request,
    files: bool,
    on_frame: impl Fn(String, String) + Send + Sync + 'static,
) {
    let parser = Arc::new(Mutex::new(Parser::new()));
    let on_frame = Arc::new(on_frame);
    let terminal = Arc::new(AtomicBool::new(false));
    let on_chunk = {
        let parser = parser.clone();
        let on_frame = on_frame.clone();
        let terminal = terminal.clone();
        move |_res: &remedy_ui::net::Response, chunk: &[u8]| {
            let text = String::from_utf8_lossy(chunk);
            let frames = parser
                .lock()
                .ok()
                .map(|mut p| p.push(&text))
                .unwrap_or_default();
            for f in frames {
                if matches!(f.kind.as_str(), "done" | "end" | "aborted" | "error") {
                    terminal.store(true, Ordering::Relaxed);
                }
                on_frame(f.kind, f.data);
            }
        }
    };
    let on_done = {
        let on_frame = on_frame.clone();
        move |out: Result<remedy_ui::net::Response, remedy_ui::net::NetError>| match out {
            _ if terminal.load(Ordering::Relaxed) => {}
            Ok(res) if res.status == 409 => busy_frame(&on_frame, files),
            Err(e) if e.status() == Some(409) => busy_frame(&on_frame, files),
            Err(e) => {
                let data =
                    serde_json::json!({ "type": "error", "message": e.to_string() }).to_string();
                on_frame("error".into(), data);
            }
            Ok(res) if !(200..300).contains(&res.status) => {
                let data = serde_json::json!({
                    "type": "error",
                    "message": format!("HTTP {}", res.status),
                })
                .to_string();
                on_frame("error".into(), data);
            }
            Ok(_) => on_frame("done".into(), "{\"type\":\"done\"}".into()),
        }
    };
    http.stream(stream_request(request), &Cancel::new(), on_chunk, on_done);
}

fn busy_frame(on_frame: &Arc<impl Fn(String, String)>, files: bool) {
    if files {
        on_frame("queued".into(), "{}".into());
    } else {
        on_frame("busy".into(), "{}".into());
    }
}

/// GET `/api/events/sessions` and deliver SSE frames to `on_frame`.
///
/// `on_frame` and `on_done` run on a worker thread. The caller owns `cancel`
/// so a reconnect loop can drop a stalled stream.
pub fn stream_session_events(
    client: &Client,
    cancel: Cancel,
    on_frame: impl Fn(String, String) + Send + Sync + 'static,
    on_done: impl FnOnce() + Send + 'static,
) {
    let http = client.http.clone();
    let request = stream_request(Request::get("events/sessions").header("Accept", "text/event-stream"));
    let parser = Arc::new(Mutex::new(Parser::new()));
    let on_frame = Arc::new(on_frame);
    let on_chunk = {
        let parser = parser.clone();
        let on_frame = on_frame.clone();
        move |_res: &remedy_ui::net::Response, chunk: &[u8]| {
            let text = String::from_utf8_lossy(chunk);
            let frames = parser
                .lock()
                .ok()
                .map(|mut p| p.push(&text))
                .unwrap_or_default();
            for f in frames {
                on_frame(f.kind, f.data);
            }
        }
    };
    http.stream(request, &cancel, on_chunk, move |_| on_done());
}


#[cfg(test)]
mod tests {
    use super::{parse_messages, parse_sessions};
    use super::remedy_home_from;
    use serde_json::json;
    use std::path::PathBuf;

    #[test]
    fn grove_sessions_stay_out_of_the_studio_list() {
        let rows = parse_sessions(&json!({
            "sessions": [
                {"id": "g1", "title": "Home", "origin_channel": "grove", "project_path": ""},
                {"id": "s1", "title": "New chat", "origin_channel": "studio"},
                {"id": "s2", "title": "Older", "message_count": 3}
            ]
        }));
        let ids: Vec<&str> = rows.iter().map(|s| s.id.as_str()).collect();
        assert_eq!(ids, ["s1", "s2"]);
        assert_eq!(rows[1].message_count, 3);
    }

    #[test]
    fn windows_home_follows_userprofile() {
        let profile = r"C:\Users\Ada";
        let git_bash = r"C:\GitBashHome";
        let home = remedy_home_from(None, Some(profile), Some(git_bash));
        // Windows uses USERPROFILE. Other hosts use HOME. The join follows
        // the host separator, so a Linux run does not expect a backslash.
        let root = if cfg!(windows) { profile } else { git_bash };
        assert_eq!(home, PathBuf::from(root).join(".remedy"));
    }

    #[test]
    fn remedy_home_env_wins() {
        let home = remedy_home_from(Some(r"D:\custom\.remedy"), Some(r"C:\Users\Ada"), Some("/home/ada"));
        assert_eq!(home, PathBuf::from(r"D:\custom\.remedy"));
    }

    #[test]
    fn finds_windows_runtime_exe_next_to_the_app() {
        use super::{find_runtime_from, wait_until_up};
        use std::io::{Read, Write};
        use std::net::TcpListener;

        let dir = std::env::temp_dir().join(format!("remedy-find-runtime-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        let exe = dir.join("remedy-runtime.exe");
        std::fs::write(&exe, b"not-a-real-binary").unwrap();
        let found = find_runtime_from(Some(&dir), None, None).expect("exe next to the app");
        assert_eq!(found, exe);
        let _ = std::fs::remove_dir_all(&dir);

        // A listening backend is a connected state: wait_until_up must return
        // true once /api/ping answers, which is what the splash waits for.
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let server = std::thread::spawn(move || {
            if let Ok((mut stream, _)) = listener.accept() {
                let mut buf = [0u8; 2048];
                let _ = stream.read(&mut buf);
                let body = b"{\"ok\":true}";
                let resp = format!(
                    "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                    body.len()
                );
                let _ = stream.write_all(resp.as_bytes());
                let _ = stream.write_all(body);
            }
        });
        let origin = format!("http://127.0.0.1:{port}");
        assert!(
            wait_until_up(&origin, None, 8),
            "splash must reach a connected state when the backend answers /api/ping"
        );
        let _ = server.join();
    }

    #[test]
    fn panic_log_line_names_the_thread_and_the_message() {
        let line = super::format_panic(
            "remedy-approvals",
            "ThreadId(1)",
            "src/studio.rs:659:25",
            "the signal belongs to another thread's runtime; post a closure with a Waker to reach it",
            "stack backtrace:\n   0: rust_begin_unwind",
        );
        assert!(line.starts_with("PANIC thread=remedy-approvals"), "{line}");
        assert!(line.contains("src/studio.rs:659:25"), "{line}");
        assert!(line.contains("the signal belongs to another thread's runtime"), "{line}");
        assert!(line.contains("stack backtrace:"), "{line}");
    }

    #[test]
    fn plaintext_local_api_token_is_accepted() {
        let tok = super::decode_local_api_token_bytes(b"plain-token-value-ok").unwrap();
        assert_eq!(tok, "plain-token-value-ok");
    }

    #[test]
    fn dpapi_envelope_is_not_used_as_a_bearer() {
        let raw = br#"{"v":2,"dpapi":"@@@not-base64@@@","updated_at":0}"#;
        let err = super::decode_local_api_token_bytes(raw).unwrap_err();
        assert!(
            err.contains("dpapi base64") || err.contains("only supported on Windows"),
            "{err}"
        );
    }

    #[test]
    fn unrecognized_json_envelope_is_rejected() {
        let err = super::decode_local_api_token_bytes(br#"{"v":1,"token":"nope"}"#).unwrap_err();
        assert!(err.contains("unrecognized"), "{err}");
    }

    #[test]
    fn parse_messages_skips_tool_and_reverted_rows() {
        let rows = parse_messages(&json!({
            "messages": [
                {"id": "u1", "role": "user", "content": "hello"},
                {"id": "t1", "role": "tool", "content": "hidden"},
                {"id": "u0", "role": "user", "content": "old", "reverted": true},
                {"id": "a1", "role": "assistant", "content": "hi", "reverted": false}
            ]
        }));
        let ids: Vec<&str> = rows.iter().map(|m| m.id.as_str()).collect();
        assert_eq!(ids, ["u1", "a1"]);
    }

    #[test]
    fn reaction_badges_stay_on_their_messages_after_reload() {
        use remedy_ui::a11y::Role;
        use remedy_ui::testing::TestApp;

        let studio = crate::studio::Studio::preview();
        let snapshot = json!({"messages": [
            {"id": "prompt", "role": "user", "content": "Thanks", "reactions": {"agent": "👍"}},
            {"id": "reply", "role": "assistant", "content": "First answer", "reactions": {"user": "❤️"}},
            {"id": "other", "role": "assistant", "content": "Second answer", "reactions": {"user": "👎"}}
        ]});
        studio.messages.set(parse_messages(&snapshot));
        let chat = studio.clone();
        let mut app = TestApp::window(move |ui, _| {
            ui.root().child(crate::chat::feed(ui, chat));
        });
        let heart = "You reacted Heart. Press to remove.";
        let down = "You reacted Thumbs down. Press to remove.";
        assert!(app.find(Role::Button, heart).is_some());
        assert!(app.find(Role::Button, down).is_some());
        assert!(app.find(Role::Label, "Remedy reacted Thumbs up").is_some());

        let mut changed = snapshot;
        changed["messages"][1].as_object_mut().unwrap().remove("reactions");
        studio.messages.set(parse_messages(&changed));
        app.frames(2);
        assert!(app.find(Role::Button, heart).is_none());
        assert!(app.find(Role::Button, down).is_some());
        assert!(app.find(Role::Label, "Remedy reacted Thumbs up").is_some());
    }

    #[test]
    fn parse_messages_accepts_flat_reactions_and_prefers_the_current_wire_format() {
        let rows = parse_messages(&json!({"messages": [
            {"id": "old", "role": "assistant", "reaction": "👍"},
            {"id": "cleared", "role": "assistant", "user_reaction": "👍", "reactions": {}}
        ]}));
        assert_eq!(rows[0].user_reaction, "👍");
        assert!(rows[1].user_reaction.is_empty());
    }
}

#[cfg(test)]
mod delete_path_tests {
    use super::encode_path_seg;

    #[test]
    fn encode_path_seg_keeps_uuids() {
        let id = "6af526a0-d72f-4fff-b226-2791429533e9";
        assert_eq!(encode_path_seg(id), id);
    }

    #[test]
    fn encode_path_seg_percent_encodes_reserved() {
        assert_eq!(encode_path_seg("a/b c"), "a%2Fb%20c");
    }
}

#[cfg(test)]
mod binding_panic_tests {
    use remedy_ui::reactive::{Scope, Signal};
    use remedy_ui::testing::TestApp;
    use remedy_ui::widgets as w;

    /// A list built over a signal that was already dropped panics on its first run, before
    /// its binding is attached to any element. That closed the app (before 2.1.3, changing the
    /// text size). It is logged and stopped instead, and the window keeps working.
    #[test]
    fn a_list_over_a_dropped_signal_does_not_close_the_app() {
        let mut app = TestApp::window(|ui, _| {
            super::contain_unowned_binding_panics(ui);
            let (gone, scope) = Scope::detached(|| Signal::new(vec![1u32, 2, 3]));
            scope.dispose();
            let list = w::column(ui);
            let _ = w::for_each(&list, gone, |n: &u32| *n, {
                let ui = ui.clone();
                move |n| w::text(&ui, format!("row {n}"))
            });
            ui.root().child(list).child(w::text(ui, "still here"));
        });
        app.frames(2);
        assert!(app.ui().is_some(), "the window is still open");
    }
}
