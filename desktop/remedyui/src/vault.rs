//! The Windows vault workspace opens before the ordinary sidecar. Its origin
//! and TLS trust anchor come from administrator-controlled machine registration.
use remedy_ui::{App, El, Ui, WindowSpec, reactive::Signal, widgets as w};
use serde::Deserialize;
use serde_json::{Value, json};
use std::{
    sync::{Arc, mpsc},
    time::{Duration, Instant},
};
use ureq::tls::{Certificate, RootCerts, TlsConfig};
use url::{Host, Url};
use windows::{
    Win32::{
        Foundation::{ERROR_FILE_NOT_FOUND, ERROR_SUCCESS},
        System::Registry::{
            HKEY_LOCAL_MACHINE, RRF_RT_REG_SZ, RRF_SUBKEY_WOW6464KEY, RegGetValueW,
        },
    },
    core::w,
};
use zeroize::Zeroizing;

#[derive(Deserialize)]
struct Registration {
    origin: String,
    certificate: String,
}

#[derive(Clone)]
struct Vault {
    origin: Url,
    agent: ureq::Agent,
}

#[derive(Clone)]
struct Lease {
    bearer: Arc<Zeroizing<String>>,
    expires: Instant,
}

#[derive(Clone, Deserialize)]
struct Session {
    id: String,
    title: String,
}

#[derive(Clone, Deserialize)]
struct Message {
    id: String,
    role: String,
    content: String,
    #[serde(default)]
    tool_results: Value,
}

#[derive(Clone, Deserialize)]
struct AlongsidePage {
    #[serde(default)]
    title: String,
    final_url: String,
    content: String,
}

pub(crate) fn open_if_registered(app: &App) -> bool {
    let Some(registration) = registered().transpose() else {
        return false;
    };
    let vault = registration.and_then(Vault::connect);
    app.open(
        WindowSpec::new("Remedy Vault").size(820.0, 680.0),
        move |ui, _| {
            ui.root().child(match &vault {
                Ok(vault) => workspace(ui, vault.clone()),
                Err(error) => w::column(ui)
                    .padding(24.0)
                    .child(w::text(ui, shown(ui, error))),
            });
        },
    );
    true
}

fn registered() -> Result<Option<Registration>, String> {
    let value: Vec<u16> = current_user_sid()?.encode_utf16().chain([0]).collect();
    // A single value makes the origin and trust anchor visible together.
    let mut raw = vec![0u16; 8192];
    let mut bytes = (raw.len() * 2) as u32;
    // SAFETY: raw is a writable buffer of the stated size and the string literals
    // are NUL-terminated. We only interpret the successful, bounded result.
    let result = unsafe {
        RegGetValueW(
            HKEY_LOCAL_MACHINE,
            w!("SOFTWARE\\RemedyAI\\Vault"),
            windows::core::PCWSTR(value.as_ptr()),
            RRF_RT_REG_SZ | RRF_SUBKEY_WOW6464KEY,
            None,
            Some(raw.as_mut_ptr().cast()),
            Some(&mut bytes),
        )
    };
    if result == ERROR_FILE_NOT_FOUND {
        return Ok(None);
    }
    if result != ERROR_SUCCESS || bytes < 2 || bytes % 2 != 0 || bytes as usize > raw.len() * 2 {
        return Err("vault-err-registration-read".into());
    }
    let text = String::from_utf16(&raw[..bytes as usize / 2 - 1])
        .map_err(|_| "vault-err-registration-invalid")?;
    serde_json::from_str(&text)
        .map(Some)
        .map_err(|_| "vault-err-registration-invalid".into())
}

fn current_user_sid() -> Result<String, String> {
    use windows::Win32::{
        Foundation::{CloseHandle, HANDLE, HLOCAL, LocalFree},
        Security::{
            Authorization::ConvertSidToStringSidW, GetTokenInformation, TOKEN_QUERY, TOKEN_USER,
            TokenUser,
        },
        System::Threading::{GetCurrentProcess, OpenProcessToken},
    };
    use windows::core::PWSTR;
    let mut handle = HANDLE::default();
    // SAFETY: the token is queried only for this process and is always closed.
    unsafe { OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut handle) }
        .map_err(|_| "vault-err-user-unknown")?;
    let error = "vault-err-user-unknown";
    let result = (|| {
        let mut required = 0;
        let _ = unsafe { GetTokenInformation(handle, TokenUser, None, 0, &mut required) };
        if !(std::mem::size_of::<TOKEN_USER>() as u32..=8192).contains(&required) {
            return Err(error);
        }
        // Pointer-sized entries supply the alignment required by TOKEN_USER.
        let mut buffer = vec![0usize; (required as usize).div_ceil(std::mem::size_of::<usize>())];
        unsafe {
            GetTokenInformation(
                handle,
                TokenUser,
                Some(buffer.as_mut_ptr().cast()),
                required,
                &mut required,
            )
        }
        .map_err(|_| error)?;
        let user = unsafe { &*buffer.as_ptr().cast::<TOKEN_USER>() };
        let mut sid = PWSTR::null();
        unsafe { ConvertSidToStringSidW(user.User.Sid, &mut sid) }.map_err(|_| error)?;
        let text = unsafe { sid.to_string() }.map_err(|_| error);
        unsafe { LocalFree(Some(HLOCAL(sid.0.cast()))) };
        text
    })();
    let _ = unsafe { CloseHandle(handle) };
    result.map_err(str::to_string)
}

impl Vault {
    fn connect(reg: Registration) -> Result<Self, String> {
        let origin = Url::parse(&reg.origin).map_err(|_| "vault-err-address-invalid")?;
        let local = match origin.host() {
            Some(Host::Ipv4(ip)) => ip.is_loopback(),
            Some(Host::Ipv6(ip)) => ip.is_loopback(),
            _ => false,
        };
        if !local
            || origin.scheme() != "https"
            || origin.port().is_none()
            || !origin.username().is_empty()
            || origin.password().is_some()
            || origin.path() != "/"
            || origin.query().is_some()
            || origin.fragment().is_some()
        {
            return Err("vault-err-address-loopback".into());
        }
        let cert = Certificate::from_pem(reg.certificate.as_bytes())
            .map_err(|_| "vault-err-cert-invalid")?;
        let tls = TlsConfig::builder()
            .root_certs(RootCerts::new_with_certs(&[cert]))
            .build();
        let agent: ureq::Agent = ureq::Agent::config_builder()
            .proxy(None)
            .max_redirects(0)
            .timeout_global(Some(Duration::from_secs(30)))
            .tls_config(tls)
            .build()
            .into();
        Ok(Self { origin, agent })
    }

    fn url(&self, path: &str) -> String {
        format!("{}{path}", self.origin)
    }

    fn unlock(&self, phrase: &[u8]) -> Result<Lease, String> {
        #[derive(Deserialize)]
        struct UnlockResponse {
            token: String,
        }
        let auth: UnlockResponse = self
            .agent
            .post(self.url("v1/unlock"))
            .header("Content-Type", "application/octet-stream")
            .send(phrase)
            .map_err(network_error)?
            .body_mut()
            .with_config()
            .limit(1024)
            .read_json()
            .map_err(|_| "vault-err-response-invalid")?;
        let token = Zeroizing::new(auth.token);
        if token.len() != 64 || !token.bytes().all(|c| c.is_ascii_hexdigit()) {
            return Err("vault-err-session-invalid".into());
        }
        // The service leases access for 15 minutes. Clear the UI slightly
        // ahead of the deadline so protected content is removed promptly.
        Ok(Lease {
            bearer: Arc::new(token),
            expires: Instant::now() + Duration::from_secs(14 * 60 + 50),
        })
    }

    fn listing(&self, lease: &Lease) -> Result<Vec<Session>, String> {
        #[derive(Deserialize)]
        struct Listing {
            sessions: Vec<Session>,
        }
        self.get::<Listing>("api/sessions", lease)
            .map(|list| list.sessions)
    }

    fn transcript(&self, lease: &Lease, id: &str) -> Result<Vec<Message>, String> {
        #[derive(Deserialize)]
        struct Transcript {
            messages: Vec<Message>,
        }
        let path = format!("api/sessions/{}/messages", crate::depth::api::query(id));
        self.get::<Transcript>(&path, lease)
            .map(|body| body.messages)
    }

    fn get<T: serde::de::DeserializeOwned>(&self, route: &str, lease: &Lease) -> Result<T, String> {
        self.agent
            .get(self.url(route))
            .header("Authorization", lease.authorization())
            .call()
            .map_err(network_error)?
            .body_mut()
            .with_config()
            .limit(16 << 20)
            .read_json()
            .map_err(|_| "vault-err-profile-invalid".into())
    }

    fn post(&self, route: &str, lease: &Lease, value: Value) -> Result<(), String> {
        self.agent
            .post(self.url(route))
            .header("Authorization", lease.authorization())
            .send_json(value)
            .map_err(network_error)?;
        Ok(())
    }

    fn google_post(&self, route: &str, lease: &Lease, value: Value) -> Result<Value, String> {
        self.agent
            .post(self.url(route))
            .header("Authorization", lease.authorization())
            .send_json(value)
            .map_err(network_error)?
            .body_mut()
            .with_config()
            .limit(32 << 10)
            .read_json()
            .map_err(|_| "vault-err-connector-invalid".into())
    }

    fn run_turn(
        &self,
        lease: &Lease,
        id: &str,
        prompt: &str,
        calculator: bool,
        cancel: &std::sync::atomic::AtomicBool,
        host: Option<&HostDispatch>,
    ) -> Result<Vec<Message>, String> {
        use std::io::BufRead;
        let route = format!(
            "api/sessions/{}/messages/stream",
            crate::depth::api::query(id)
        );
        let mut response = self
            .agent
            .post(self.url(&route))
            .header("Authorization", lease.authorization())
            .config()
            .timeout_global(Some(Duration::from_secs(135)))
            .build()
            .send_json(json!({"message":prompt, "vault_calculator":calculator, "vault_host_tools":host.map_or("", |h| h.access.selection())}))
            .map_err(network_error)?;
        let mut reader =
            std::io::BufReader::new(response.body_mut().with_config().limit(8 << 20).reader());
        let mut parser = crate::sse::Parser::new();
        let mut line = String::new();
        let mut done = false;
        loop {
            if cancel.load(std::sync::atomic::Ordering::Acquire) {
                return Err("vault-err-turn-cancelled".into());
            }
            line.clear();
            if reader
                .read_line(&mut line)
                .map_err(|_| "vault-err-stream-early")?
                == 0
            {
                break;
            }
            for frame in parser.push(&line) {
                if frame.event == "vault_host_request" {
                    let Some(host) = host else {
                        return Err("vault-err-host-disabled".into());
                    };
                    let request: crate::vault_host::Request = serde_json::from_str(&frame.data)
                        .map_err(|_| "vault-err-host-request-invalid")?;
                    if request.id.len() != 36
                        || !request
                            .id
                            .bytes()
                            .all(|b| b.is_ascii_hexdigit() || b == b'-')
                    {
                        return Err("vault-err-host-id-invalid".into());
                    }
                    let confirmed = host.approve(&request, cancel)?;
                    let path = format!(
                        "api/sessions/{}/host-tool-result/{}",
                        crate::depth::api::query(id),
                        request.id
                    );
                    if cancel.load(std::sync::atomic::Ordering::Acquire) {
                        return Err("vault-err-studio-cancelled".into());
                    }
                    let reply = if confirmed {
                        crate::vault_host::execute(request, &host.workspace)
                    } else {
                        crate::vault_host::Reply::refused("The owner declined this host tool.")
                    };
                    self.post(
                        &path,
                        lease,
                        serde_json::to_value(reply)
                            .map_err(|_| "vault-err-host-encode")?,
                    )?;
                }

                if frame.event == "error" {
                    return Err(crate::sse::error_text(&frame.data));
                }
                if frame.event == "done" {
                    let payload: Value = serde_json::from_str(&frame.data)
                        .map_err(|_| "vault-err-turn-status")?;
                    if payload["status"] != "ok" {
                        return Err(payload["error"]
                            .as_str()
                            .unwrap_or("vault-err-studio-incomplete")
                            .to_owned());
                    }
                    done = true;
                }
            }
        }
        if !done {
            return Err("vault-err-studio-ended".into());
        }
        self.transcript(lease, id)
    }

    fn lock(&self, lease: Lease) {
        let _ = self
            .agent
            .post(self.url("v1/lock"))
            .header("Authorization", lease.authorization())
            .send_empty();
    }
}

impl Lease {
    fn authorization(&self) -> String {
        format!("Bearer {}", self.bearer.as_str())
    }
}

fn network_error(error: ureq::Error) -> String {
    match error {
        ureq::Error::StatusCode(401) => "vault-err-unlock".into(),
        ureq::Error::StatusCode(429) => "vault-err-wait".into(),
        _ => "vault-err-request".into(),
    }
}

/// Feedback and errors are message keys (`vault-...`) so they follow the window
/// locale; anything else came from the server and is shown as sent.
fn shown(ui: &Ui, text: &str) -> String {
    if text.starts_with("vault-") {
        crate::messages().text(ui, text)
    } else {
        text.to_string()
    }
}

fn task<T: Send + 'static>(
    ui: &Ui,
    work: impl FnOnce() -> T + Send + 'static,
    done: impl FnOnce(T) + 'static,
) {
    fn receive<T: 'static>(ui: Ui, rx: mpsc::Receiver<T>, done: impl FnOnce(T) + 'static) {
        match rx.try_recv() {
            Ok(value) => done(value),
            Err(mpsc::TryRecvError::Empty) => {
                let next = ui.clone();
                ui.after(Duration::from_millis(30), move || receive(next, rx, done));
            }
            Err(mpsc::TryRecvError::Disconnected) => {}
        }
    }
    let (tx, rx) = mpsc::sync_channel(1);
    std::thread::spawn(move || {
        let _ = tx.send(work());
    });
    receive(ui.clone(), rx, done);
}

#[derive(Clone)]
struct HostApproval {
    request: crate::vault_host::Request,
    workspace: String,
    decide: mpsc::SyncSender<bool>,
}

#[derive(Clone, Copy)]
enum HostAccess {
    WorkspaceRead,
    WorkspaceReadFull,
    Ask,
    Full,
}

impl HostAccess {
    fn preapproved(self) -> bool {
        matches!(self, Self::Full | Self::WorkspaceReadFull)
    }

    fn selection(self) -> &'static str {
        match self {
            Self::WorkspaceRead | Self::WorkspaceReadFull => "workspace_read",
            Self::Ask | Self::Full => "all",
        }
    }
}

struct HostDispatch {
    workspace: String,
    access: HostAccess,
    requests: Option<mpsc::Sender<HostApproval>>,
}

impl HostDispatch {
    fn approve(
        &self,
        request: &crate::vault_host::Request,
        cancel: &std::sync::atomic::AtomicBool,
    ) -> Result<bool, String> {
        if self.access.preapproved() {
            return Ok(true);
        }
        let requests = self
            .requests
            .as_ref()
            .ok_or("vault-err-no-approval")?;
        let (decide, choice) = mpsc::sync_channel(1);
        requests
            .send(HostApproval {
                request: request.clone(),
                workspace: self.workspace.clone(),
                decide,
            })
            .map_err(|_| "vault-err-approval-cancelled")?;
        let deadline = Instant::now() + Duration::from_secs(45);
        loop {
            if cancel.load(std::sync::atomic::Ordering::Acquire) {
                return Err("vault-err-studio-cancelled".into());
            }
            match choice.recv_timeout(Duration::from_millis(150)) {
                Ok(answer) => return Ok(answer && Instant::now() < deadline),
                Err(mpsc::RecvTimeoutError::Timeout) if Instant::now() < deadline => {}
                Err(_) => return Ok(false),
            }
        }
    }
}

fn watch_host_requests(ui: &Ui, state: State, rx: mpsc::Receiver<HostApproval>) {
    match rx.try_recv() {
        Ok(request) => state.host_pending.set(Some(request)),
        Err(mpsc::TryRecvError::Empty) => {}
        Err(mpsc::TryRecvError::Disconnected) => return,
    }
    if state.lease.get().is_some() && state.busy.get() {
        let next = ui.clone();
        ui.after(Duration::from_millis(45), move || {
            watch_host_requests(&next, state, rx)
        });
    }
}

#[derive(Clone)]
struct State {
    vault: Vault,
    lease: Signal<Option<Lease>>,
    sessions: Signal<Vec<Session>>,
    current: Signal<Option<Session>>,
    transcript: Signal<Vec<Message>>,
    feedback: Signal<String>,
    busy: Signal<bool>,
    turn_stop: Signal<Option<Arc<std::sync::atomic::AtomicBool>>>,
    host_pending: Signal<Option<HostApproval>>,
    alongside: Signal<bool>,
    alongside_page: Signal<Option<AlongsidePage>>,
    google_panel: Signal<bool>,
}

impl State {
    fn lock(&self) {
        if let Some(stop) = self.turn_stop.get() {
            stop.store(true, std::sync::atomic::Ordering::Release);
        }
        if let Some(lease) = self.lease.get() {
            let vault = self.vault.clone();
            std::thread::spawn(move || vault.lock(lease));
        }
        self.host_pending.set(None);
        self.alongside.set(false);
        self.google_panel.set(false);
        self.alongside_page.set(None);
        self.lease.set(None);
        self.sessions.set(Vec::new());
        self.current.set(None);
        self.transcript.set(Vec::new());
        self.feedback.set(String::new());
    }

    fn send(&self, ui: &Ui, prompt: String, calculator: bool, host: Option<(String, HostAccess)>) {
        let (Some(lease), Some(session)) = (self.lease.get(), self.current.get()) else {
            return;
        };
        if self.busy.get() || prompt.trim().is_empty() {
            return;
        }
        self.busy.set(true);
        self.feedback
            .set("vault-running".into());
        let stop = Arc::new(std::sync::atomic::AtomicBool::new(false));
        self.turn_stop.set(Some(stop.clone()));
        let host = host.map(|(workspace, access)| {
            let requests = if access.preapproved() {
                None
            } else {
                let (requests, inbox) = mpsc::channel();
                watch_host_requests(ui, self.clone(), inbox);
                Some(requests)
            };
            HostDispatch {
                workspace,
                access,
                requests,
            }
        });
        let vault = self.vault.clone();
        let state = self.clone();
        task(
            ui,
            move || {
                vault.run_turn(
                    &lease,
                    &session.id,
                    &prompt,
                    calculator,
                    &stop,
                    host.as_ref(),
                )
            },
            move |result| {
                state.busy.set(false);
                state.turn_stop.set(None);
                state.host_pending.set(None);
                if state.lease.get().is_none() {
                    return;
                }
                match result {
                    Ok(messages) => {
                        let page = messages
                            .iter()
                            .rev()
                            .take_while(|message| message.role != "user")
                            .flat_map(|message| {
                                message.tool_results.as_array().into_iter().flatten().rev()
                            })
                            .find(|result| result["name"] == "alongside_fetch")
                            .and_then(|result| {
                                serde_json::from_str(result["output"].as_str()?).ok()
                            });
                        if let Some(page) = page {
                            state.alongside_page.set(Some(page));
                            state.alongside.set(true);
                        }
                        state.transcript.set(messages);
                        state
                            .feedback
                            .set("vault-turn-saved".into());
                    }
                    Err(error) => state.feedback.set(error),
                }
            },
        );
    }

    fn open_session(&self, ui: &Ui, session: Session) {
        let Some(lease) = self.lease.get() else {
            return;
        };
        if self.busy.get() {
            return;
        }
        self.busy.set(true);
        let state = self.clone();
        let vault = self.vault.clone();
        let id = session.id.clone();
        task(
            ui,
            move || vault.transcript(&lease, &id),
            move |result| {
                state.busy.set(false);
                if state.lease.get().is_none() {
                    return;
                }
                match result {
                    Ok(transcript) => {
                        state.current.set(Some(session));
                        state.alongside_page.set(None);
                        state.alongside.set(false);
                        state.transcript.set(transcript);
                        state.feedback.set(String::new());
                    }
                    Err(error) => state.feedback.set(error),
                }
            },
        );
    }
}

fn workspace(ui: &Ui, vault: Vault) -> El {
    let state = State {
        vault,
        lease: Signal::new(None),
        sessions: Signal::new(Vec::new()),
        current: Signal::new(None),
        transcript: Signal::new(Vec::new()),
        feedback: Signal::new(String::new()),
        busy: Signal::new(false),
        turn_stop: Signal::new(None),
        host_pending: Signal::new(None),
        alongside: Signal::new(false),
        alongside_page: Signal::new(None),
        google_panel: Signal::new(false),
    };
    let feedback = state.feedback;
    let feedback_ui = ui.clone();
    let has_lease = state.lease;
    let lock_state = state.clone();
    let u = ui.clone();
    let unlock_ui = ui.clone();
    w::column(ui)
        .padding(24.0)
        .gap(14.0)
        .fill_width()
        .grow(1.0)
        .child(w::text(ui, "Remedy Vault"))
        .child(w::text(ui, move || shown(&feedback_ui, &feedback.get())))
        .child(
            remedy_ui::view::show(
                ui,
                move || has_lease.get().is_some(),
                move || unlocked(&u, state.clone()),
            )
            .fallback(move || unlock_screen(&unlock_ui, lock_state.clone()))
            .el()
            .grow(1.0),
        )
}

fn unlock_screen(ui: &Ui, state: State) -> El {
    let secret = w::secret_input(ui, crate::messages().text(ui, "vault-passphrase"));
    let field = secret.clone();
    let u = ui.clone();
    w::column(ui)
        .gap(10.0)
        .fill_width()
        .child(secret.el())
        .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-unlock") }, move || {
            if state.busy.get() {
                return;
            }
            let phrase = field.take_secret();
            if phrase.expose().is_empty() {
                state.feedback.set("vault-enter-passphrase".into());
                return;
            }
            let phrase = Zeroizing::new(phrase.expose().as_bytes().to_vec());
            state.busy.set(true);
            let vault = state.vault.clone();
            let owner = state.clone();
            let timeout_ui = u.clone();
            task(
                &u,
                move || {
                    let lease = vault.unlock(&phrase)?;
                    match vault.listing(&lease) {
                        Ok(sessions) => Ok((lease, sessions)),
                        Err(error) => {
                            vault.lock(lease);
                            Err(error)
                        }
                    }
                },
                move |result| {
                    owner.busy.set(false);
                    match result {
                        Ok((lease, sessions)) => {
                            let expiration =
                                lease.expires.saturating_duration_since(Instant::now());
                            owner.sessions.set(sessions);
                            owner.feedback.set(String::new());
                            let identity = Arc::downgrade(&lease.bearer);
                            owner.lease.set(Some(lease));
                            timeout_ui.after(expiration, move || {
                                if owner.lease.get().is_some_and(|current| {
                                    identity
                                        .upgrade()
                                        .is_some_and(|token| Arc::ptr_eq(&current.bearer, &token))
                                }) {
                                    owner.lock();
                                }
                            });
                        }
                        Err(error) => {
                            owner.feedback.set(error);
                        }
                    }
                },
            );
        }))
}

fn unlocked(ui: &Ui, state: State) -> El {
    let lock = state.clone();
    let session_state = state.clone();
    let list = w::column(ui).gap(4.0).fill_width();
    let ui_for_list = ui.clone();
    w::for_each(
        &list,
        state.sessions,
        |row: &Session| row.id.clone(),
        move |row| {
            let selected = row.clone();
            let state = session_state.clone();
            let click_ui = ui_for_list.clone();
            w::button(&ui_for_list, row.title.clone(), move || {
                state.open_session(&click_ui, selected.clone())
            })
        },
    );
    let sessions = w::scroll(ui).grow(1.0).child(list);

    let active_alongside = state.alongside;
    let show_google = state.google_panel;
    let google_state = state.clone();
    let google_ui = ui.clone();
    let studio_state = state.clone();
    let studio_ui = ui.clone();
    let browser_state = state.clone();
    let browser_ui = ui.clone();
    let content = remedy_ui::view::show(
        ui,
        move || active_alongside.get(),
        move || alongside_panel(&browser_ui, browser_state.clone()),
    )
    .fallback(move || studio_transcript(&studio_ui, studio_state.clone()))
    .el()
    .grow(2.0);
    w::column(ui)
        .gap(10.0)
        .grow(1.0)
        .child(
            w::row(ui)
                .gap(8.0)
                .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-lock") }, move || lock.lock()))
                .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-studio") }, move || active_alongside.set(false)))
                .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-alongside") }, move || {
                    active_alongside.set(true)
                }))
                .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-google") }, move || {
                    show_google.set(!show_google.get())
                })),
        )
        .child(
            w::row(ui)
                .gap(16.0)
                .grow(1.0)
                .child(sessions)
                .child(content),
        )
        .child(
            remedy_ui::view::show(
                ui,
                move || show_google.get(),
                move || google_panel(&google_ui, google_state.clone()),
            )
            .el(),
        )
        .child(approval_panel(ui, state.clone()))
        .child(studio_input(ui, state.clone()))
        .child(host_controls(ui, state.clone()))
        .child(note_input(ui, state))
}

fn studio_transcript(ui: &Ui, state: State) -> El {
    let session = state.current;
    let view = w::column(ui)
        .gap(8.0)
        .fill_width()
        .child(w::text(ui, {
            let u = ui.clone();
            move || {
                session.get().map_or_else(
                    || crate::messages().text(&u, "vault-select-session"),
                    |s| s.title,
                )
            }
        }));
    let message_ui = ui.clone();
    w::for_each(
        &view,
        state.transcript,
        |message: &Message| message.id.clone(),
        move |message| {
            w::text(
                &message_ui,
                format!("{}\n{}", message.role, message.content),
            )
        },
    );
    w::scroll(ui).grow(1.0).child(view)
}

fn alongside_panel(ui: &Ui, state: State) -> El {
    let address = w::text_input(ui, crate::messages().text(ui, "vault-address"));
    let entry = address.clone();
    let action_ui = ui.clone();
    let page = state.alongside_page;
    w::column(ui)
        .gap(8.0)
        .fill_width()
        .child(w::text(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-alongside") }))
        .child(
            w::row(ui)
                .gap(8.0)
                .fill_width()
                .child(address.el().grow(1.0))
                .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-open-page") }, move || {
                    if state.busy.get() || state.lease.get().is_none() {
                        return;
                    }
                    let url = entry.value();
                    let owner = state.clone();
                    state.busy.set(true);
                    state.feedback.set("vault-opening-page".into());
                    task(
                        &action_ui,
                        move || {
                            crate::vault_host::preview_page(json!({"url":url})).and_then(|body| {
                                serde_json::from_str::<AlongsidePage>(&body)
                                    .map_err(|_| "vault-err-page-display".into())
                            })
                        },
                        move |result| {
                            owner.busy.set(false);
                            if owner.lease.get().is_none() {
                                return;
                            }
                            match result {
                                Ok(page) => {
                                    owner.alongside_page.set(Some(page));
                                    owner.feedback.set(String::new());
                                }
                                Err(error) => owner.feedback.set(error),
                            }
                        },
                    );
                })),
        )
        .child(
            w::scroll(ui).grow(1.0).child(
                w::column(ui)
                    .gap(8.0)
                    .fill_width()
                    .child(w::text(ui, {
                        let u = ui.clone();
                        move || {
                        page.get().map_or_else(
                            || crate::messages().text(&u, "vault-page-empty"),
                            |p| {
                                if p.title.is_empty() {
                                    p.final_url
                                } else {
                                    format!("{}\n{}", p.title, p.final_url)
                                }
                            },
                        )
                        }
                    }))
                    .child(w::text(ui, move || {
                        page.get().map_or_else(String::new, |p| p.content)
                    })),
            ),
        )
}

fn google_panel(ui: &Ui, state: State) -> El {
    let client = w::text_input(ui, crate::messages().text(ui, "vault-google-client-id"));
    let secret = w::secret_input(ui, crate::messages().text(ui, "vault-google-client-secret"));
    let mail = Signal::new(false);
    let calendar = Signal::new(false);
    let consent = Signal::new(false);
    let client_input = client.clone();
    let secret_input = secret.clone();
    let owner = state.clone();
    let connect_ui = ui.clone();
    let disconnect_ui = ui.clone();
    w::column(ui).gap(6.0).fill_width()
        .child(w::text(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-google-intro") }))
        .child(w::row(ui).gap(8.0).fill_width()
            .child(client.el().grow(1.0))
            .child(secret.el().grow(1.0)))
        .child(w::wrap(ui).gap(8.0)
            .child(w::check(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-read-gmail") }, mail))
            .child(w::check(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-read-calendar") }, calendar))
            .child(w::check(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-google-consent") }, consent)))
        .child(w::row(ui).gap(8.0)
            .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-connect-google") }, move || {
                let Some(lease) = owner.lease.get() else { return };
                if owner.busy.get() {
                    return;
                }
                let permissions: Vec<_> = [(mail.get(), "mail_read"),(calendar.get(), "calendar_read")]
                    .into_iter().filter_map(|(enabled, scope)| enabled.then_some(scope)).collect();
                if permissions.is_empty() || !consent.get() {
                    owner.feedback.set("vault-google-select".into());
                    return;
                }
                let id = client_input.value();
                let password = Zeroizing::new(secret_input.take_secret().expose().to_owned());
                let vault = owner.vault.clone();
                let state = owner.clone();
                let stop = Arc::new(std::sync::atomic::AtomicBool::new(false));
                owner.turn_stop.set(Some(stop.clone()));
                owner.busy.set(true);
                owner.feedback.set("vault-google-finish".into());
                task(&connect_ui, move || {
                    if !id.trim().is_empty() {
                        let mut app = json!({"client_id":id.trim()});
                        if !password.is_empty() {
                            app["client_secret"] = json!(password.as_str());
                        }
                        vault.google_post("api/vault/google/app", &lease, app)?;
                    }
                    let start = vault.google_post("api/vault/google/start", &lease,
                        json!({"permissions":permissions,"consent":true}))?;
                    let address = start["auth_url"].as_str().ok_or("vault-err-google-link")?;
                    let state = start["state"].as_str().ok_or("vault-err-google-state")?;
                    crate::vault_host::open_google_sign_in(address)?;
                    let deadline = Instant::now() + Duration::from_secs(230);
                    while Instant::now() < deadline && !stop.load(std::sync::atomic::Ordering::Acquire) {
                        let status = vault.google_post("api/vault/google/finish", &lease, json!({"state":state}))?;
                        if status["status"] == "connected" { return Ok(()); }
                        std::thread::sleep(Duration::from_secs(2));
                    }
                    Err("vault-err-google-expired".into())
                }, move |result| {
                    state.busy.set(false);
                    state.turn_stop.set(None);
                    if state.lease.get().is_some() {
                        state.feedback.set(result.err().unwrap_or_else(|| "vault-google-connected".into()));
                    }
                });
            }))
            .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-disconnect-google") }, move || {
                let Some(lease) = state.lease.get() else { return };
                if state.busy.get() { return; }
                state.busy.set(true);
                let vault = state.vault.clone();
                let owner = state.clone();
                task(&disconnect_ui, move || vault.post("api/vault/google/disconnect", &lease,json!({})), move |result| {
                    owner.busy.set(false);
                    if owner.lease.get().is_some() {
                        owner.feedback.set(result.err().unwrap_or_else(|| "vault-google-disconnected".into()));
                    }
                });
            })))
}
fn note_input(ui: &Ui, state: State) -> El {
    let field = w::text_input(ui, crate::messages().text(ui, "vault-note"));
    let input = field.clone();
    let u = ui.clone();
    w::row(ui)
        .gap(8.0)
        .fill_width()
        .child(field.el().grow(1.0))
        .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-save-note") }, move || {
            let (Some(lease), Some(session)) = (state.lease.get(), state.current.get()) else {
                return;
            };
            let note = input.value();
            if note.trim().is_empty() || state.busy.get() {
                return;
            }
            state.busy.set(true);
            let vault = state.vault.clone();
            let owner = state.clone();
            let field = input.clone();
            task(
                &u,
                move || {
                    let path = format!(
                        "api/sessions/{}/notes",
                        crate::depth::api::query(&session.id)
                    );
                    vault.post(&path, &lease, json!({"content": note}))?;
                    Ok::<_, String>(vault.transcript(&lease, &session.id))
                },
                move |result| {
                    owner.busy.set(false);
                    if owner.lease.get().is_none() {
                        return;
                    }
                    match result {
                        Ok(transcript) => {
                            field.set_value("");
                            match transcript {
                                Ok(messages) => {
                                    owner.transcript.set(messages);
                                    owner.feedback.set("vault-note-saved".into());
                                }
                                Err(_) => {
                                    owner
                                        .feedback
                                        .set("vault-note-saved-reopen".into());
                                }
                            }
                        }
                        Err(error) => {
                            owner.feedback.set(error);
                        }
                    }
                },
            );
        }))
}

fn studio_input(ui: &Ui, state: State) -> El {
    let field = w::text_input(ui, crate::messages().text(ui, "vault-studio-message"));
    let plain_input = field.clone();
    let calculator_input = field.clone();
    let plain_state = state.clone();
    let plain_ui = ui.clone();
    let calculator_ui = ui.clone();
    w::row(ui)
        .gap(8.0)
        .fill_width()
        .child(field.el().grow(1.0))
        .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-send-local") }, move || {
            plain_state.send(&plain_ui, plain_input.value(), false, None);
        }))
        .child(w::button(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-send-calculator") }, move || {
            state.send(&calculator_ui, calculator_input.value(), true, None);
        }))
}

fn host_controls(ui: &Ui, state: State) -> El {
    let workspace = w::text_input(ui, crate::messages().text(ui, "vault-host-workspace"));
    let prompt = w::text_input(ui, crate::messages().text(ui, "vault-host-request"));
    let mut actions = w::wrap(ui).gap(8.0);
    for (label, access) in [
        ("vault-host-read", HostAccess::WorkspaceRead),
        ("vault-host-read-full", HostAccess::WorkspaceReadFull),
        ("vault-host-send-ask", HostAccess::Ask),
        ("vault-host-send-full", HostAccess::Full),
    ] {
        let u = ui.clone();
        let state = state.clone();
        let workspace = workspace.clone();
        let prompt = prompt.clone();
        let label_ui = ui.clone();
        actions = actions.child(w::button(ui, move || crate::messages().text(&label_ui, label), move || {
            state.send(&u, prompt.value(), false, Some((workspace.value(), access)));
        }));
    }
    w::column(ui)
        .gap(6.0)
        .fill_width()
        .child(
            w::row(ui)
                .gap(8.0)
                .child(workspace.el().grow(1.0))
                .child(prompt.el().grow(2.0)),
        )
        .child(actions)
        .child(w::text(ui, { let u = ui.clone(); move || crate::messages().text(&u, "vault-full-mode-note") }))
}
fn approval_panel(ui: &Ui, state: State) -> El {
    let shown = state.host_pending;
    let inner = ui.clone();
    remedy_ui::view::show(
        ui,
        move || shown.get().is_some(),
        move || {
            let Some(request) = shown.get() else {
                return w::column(&inner);
            };
            let detail = crate::fmt_ui(
                &inner,
                "vault-approval-detail",
                &[
                    ("name", request.request.name.clone().into()),
                    ("workspace", request.workspace.clone().into()),
                    ("args", request.request.args.to_string().into()),
                ],
            );
            let yes = request.decide.clone();
            let no = request.decide;
            w::column(&inner)
                .gap(5.0)
                .child(w::text(&inner, detail))
                .child(
                    w::row(&inner)
                        .gap(8.0)
                        .child(w::button(&inner, { let u = inner.clone(); move || crate::messages().text(&u, "vault-approve") }, move || {
                            let _ = yes.try_send(true);
                            shown.set(None);
                        }))
                        .child(w::button(&inner, { let u = inner.clone(); move || crate::messages().text(&u, "vault-decline") }, move || {
                            let _ = no.try_send(false);
                            shown.set(None);
                        })),
                )
        },
    )
    .el()
}
