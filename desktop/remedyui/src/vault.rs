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
                    .child(w::text(ui, error.clone())),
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
        return Err("Remedy could not read the protected vault registration.".into());
    }
    let text = String::from_utf16(&raw[..bytes as usize / 2 - 1])
        .map_err(|_| "Invalid vault registration.")?;
    serde_json::from_str(&text)
        .map(Some)
        .map_err(|_| "Invalid vault registration.".into())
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
        .map_err(|_| "Could not identify the signed-in Windows user.")?;
    let error = "Could not identify the signed-in Windows user.";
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
        let origin = Url::parse(&reg.origin).map_err(|_| "Invalid vault address.")?;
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
            return Err("The vault must have a registered loopback HTTPS address.".into());
        }
        let cert = Certificate::from_pem(reg.certificate.as_bytes())
            .map_err(|_| "The vault certificate is invalid.")?;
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
            .map_err(|_| "The vault returned an invalid response.")?;
        let token = Zeroizing::new(auth.token);
        if token.len() != 64 || !token.bytes().all(|c| c.is_ascii_hexdigit()) {
            return Err("The vault returned an invalid session.".into());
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
            .map_err(|_| "The vault returned invalid profile data.".into())
    }

    fn post(&self, route: &str, lease: &Lease, value: Value) -> Result<(), String> {
        self.agent
            .post(self.url(route))
            .header("Authorization", lease.authorization())
            .send_json(value)
            .map_err(network_error)?;
        Ok(())
    }

    fn run_turn(
        &self,
        lease: &Lease,
        id: &str,
        prompt: &str,
        calculator: bool,
        cancel: &std::sync::atomic::AtomicBool,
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
            .send_json(json!({"message":prompt, "vault_calculator":calculator}))
            .map_err(network_error)?;
        let mut reader =
            std::io::BufReader::new(response.body_mut().with_config().limit(8 << 20).reader());
        let mut parser = crate::sse::Parser::new();
        let mut line = String::new();
        let mut done = false;
        loop {
            if cancel.load(std::sync::atomic::Ordering::Acquire) {
                return Err("The vault turn was cancelled.".into());
            }
            line.clear();
            if reader
                .read_line(&mut line)
                .map_err(|_| "The local model stream ended early.")?
                == 0
            {
                break;
            }
            for frame in parser.push(&line) {
                if frame.event == "error" {
                    return Err(crate::sse::error_text(&frame.data));
                }
                if frame.event == "done" {
                    let payload: Value = serde_json::from_str(&frame.data)
                        .map_err(|_| "The vault turn returned invalid status.")?;
                    if payload["status"] != "ok" {
                        return Err("The protected Studio turn did not complete.".into());
                    }
                    done = true;
                }
            }
        }
        if !done {
            return Err("The protected Studio turn ended before completion.".into());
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
        ureq::Error::StatusCode(401) => "Unlock the vault with your vault passphrase.".into(),
        ureq::Error::StatusCode(429) => "Wait a moment before trying again.".into(),
        _ => "The protected vault request failed.".into(),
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
struct State {
    vault: Vault,
    lease: Signal<Option<Lease>>,
    sessions: Signal<Vec<Session>>,
    current: Signal<Option<Session>>,
    transcript: Signal<Vec<Message>>,
    feedback: Signal<String>,
    busy: Signal<bool>,
    turn_stop: Signal<Option<Arc<std::sync::atomic::AtomicBool>>>,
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
        self.lease.set(None);
        self.sessions.set(Vec::new());
        self.current.set(None);
        self.transcript.set(Vec::new());
        self.feedback.set(String::new());
    }

    fn send(&self, ui: &Ui, prompt: String, calculator: bool) {
        let (Some(lease), Some(session)) = (self.lease.get(), self.current.get()) else {
            return;
        };
        if self.busy.get() || prompt.trim().is_empty() {
            return;
        }
        self.busy.set(true);
        self.feedback
            .set("Running the local model in the vault…".into());
        let stop = Arc::new(std::sync::atomic::AtomicBool::new(false));
        self.turn_stop.set(Some(stop.clone()));
        let vault = self.vault.clone();
        let state = self.clone();
        task(
            ui,
            move || vault.run_turn(&lease, &session.id, &prompt, calculator, &stop),
            move |result| {
                state.busy.set(false);
                state.turn_stop.set(None);
                if state.lease.get().is_none() {
                    return;
                }
                match result {
                    Ok(messages) => {
                        state.transcript.set(messages);
                        state
                            .feedback
                            .set("Local Studio turn saved in the vault.".into());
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
    };
    let feedback = state.feedback;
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
        .child(w::text(ui, move || feedback.get()))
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
    let secret = w::secret_input(ui, "Vault passphrase");
    let field = secret.clone();
    let u = ui.clone();
    w::column(ui)
        .gap(10.0)
        .fill_width()
        .child(secret.el())
        .child(w::button(ui, "Unlock vault", move || {
            if state.busy.get() {
                return;
            }
            let phrase = field.take_secret();
            if phrase.expose().is_empty() {
                state.feedback.set("Enter your vault passphrase.".into());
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

    let session = state.current;
    let view = w::column(ui)
        .gap(8.0)
        .fill_width()
        .child(w::text(ui, move || {
            session.get().map_or_else(
                || "Select a session to open its messages.".into(),
                |s| s.title,
            )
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
    let transcript = w::scroll(ui).grow(2.0).child(view);
    w::column(ui)
        .gap(10.0)
        .grow(1.0)
        .child(
            w::row(ui)
                .gap(8.0)
                .child(w::button(ui, "Lock vault", move || lock.lock())),
        )
        .child(
            w::row(ui)
                .gap(16.0)
                .grow(1.0)
                .child(sessions)
                .child(transcript),
        )
        .child(studio_input(ui, state.clone()))
        .child(note_input(ui, state))
}

fn note_input(ui: &Ui, state: State) -> El {
    let field = w::text_input(ui, "Session note");
    let input = field.clone();
    let u = ui.clone();
    w::row(ui)
        .gap(8.0)
        .fill_width()
        .child(field.el().grow(1.0))
        .child(w::button(ui, "Save note", move || {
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
                                    owner.feedback.set("Note saved in the vault.".into());
                                }
                                Err(_) => {
                                    owner
                                        .feedback
                                        .set("Note saved. Reopen the session to refresh.".into());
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
    let field = w::text_input(ui, "Studio message");
    let plain_input = field.clone();
    let calculator_input = field.clone();
    let plain_state = state.clone();
    let plain_ui = ui.clone();
    let calculator_ui = ui.clone();
    w::row(ui)
        .gap(8.0)
        .fill_width()
        .child(field.el().grow(1.0))
        .child(w::button(ui, "Send local turn", move || {
            plain_state.send(&plain_ui, plain_input.value(), false);
        }))
        .child(w::button(ui, "Send with calculator", move || {
            state.send(&calculator_ui, calculator_input.value(), true);
        }))
}
