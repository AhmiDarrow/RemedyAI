//! A custom endpoint saved in Settings answers the next message, with no
//! restart. Every message carries the status-bar picker's provider and model,
//! so the picker has to follow the runtime's settings_updated event.

use remedy_desktop::{Client, Studio, shell};
use remedy_ui::a11y::Role;
use remedy_ui::testing::TestApp;
use std::io::{Read, Write};
use std::net::{SocketAddr, TcpListener};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

struct Mock {
    /// Settings now name the saved endpoint as the chat model.
    switched: AtomicBool,
    /// Bodies of every message sent to the runtime.
    sent: Mutex<Vec<String>>,
}

fn start_mock(state: Arc<Mock>) -> SocketAddr {
    let listener = TcpListener::bind("127.0.0.1:0").expect("bind mock runtime");
    let addr = listener.local_addr().expect("addr");
    thread::Builder::new()
        .name("mock-runtime".into())
        .spawn(move || {
            for stream in listener.incoming() {
                let Ok(mut s) = stream else { continue };
                s.set_nodelay(true).ok();
                let mut buf = Vec::new();
                let mut chunk = [0u8; 8192];
                loop {
                    let n = match s.read(&mut chunk) {
                        Ok(0) | Err(_) => break,
                        Ok(n) => n,
                    };
                    buf.extend_from_slice(&chunk[..n]);
                    let text = String::from_utf8_lossy(&buf);
                    let Some(head_end) = text.find("\r\n\r\n") else { continue };
                    let want = text[..head_end]
                        .lines()
                        .find_map(|l| {
                            let (k, v) = l.split_once(':')?;
                            k.eq_ignore_ascii_case("content-length")
                                .then(|| v.trim().parse::<usize>().ok())?
                        })
                        .unwrap_or(0);
                    if buf.len() >= head_end + 4 + want {
                        break;
                    }
                }
                let req = String::from_utf8_lossy(&buf).to_string();
                let line = req.lines().next().unwrap_or("");
                let path = line.split_whitespace().nth(1).unwrap_or("/");
                if path.contains("/messages/stream") {
                    let body = req.split("\r\n\r\n").nth(1).unwrap_or("").to_string();
                    state.sent.lock().unwrap().push(body);
                    let reply = concat!(
                        "event: token\n",
                        "data: {\"type\":\"token\",\"text\":\"Hello from the lab box.\"}\n",
                        "\n",
                        "event: done\n",
                        "data: {\"type\":\"done\"}\n",
                        "\n",
                    );
                    let _ = write!(
                        s,
                        "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nConnection: close\r\nContent-Length: {}\r\n\r\n{}",
                        reply.len(),
                        reply
                    );
                } else if path.starts_with("/api/providers/connected") {
                    let body = if state.switched.load(Ordering::SeqCst) {
                        r#"{"picker":[
                            {"id":"xai","name":"xAI","connected":true,"enabled":true,"models":[{"id":"grok-4.5"}]},
                            {"id":"custom-lab-box","name":"Lab box","connected":true,"enabled":true,"models":[{"id":"qwen3"}]}
                        ],"active_provider":"custom-lab-box","active_model":"qwen3"}"#
                    } else {
                        r#"{"picker":[
                            {"id":"xai","name":"xAI","connected":true,"enabled":true,"models":[{"id":"grok-4.5"}]}
                        ],"active_provider":"xai","active_model":"grok-4.5"}"#
                    };
                    json(&mut s, body);
                } else if path.contains("/messages") {
                    json(&mut s, r#"{"messages":[]}"#);
                } else if path.starts_with("/api/sessions") && line.starts_with("POST") {
                    json(&mut s, r#"{"id":"1","title":"New chat"}"#);
                } else if path.starts_with("/api/sessions") {
                    json(&mut s, r#"{"sessions":[{"id":"1","title":"New chat"}]}"#);
                } else if path.starts_with("/api/models") {
                    json(&mut s, r#"{"models":[]}"#);
                } else if path.starts_with("/api/ping") || path.starts_with("/api/status") {
                    json(&mut s, r#"{"ok":true}"#);
                } else {
                    json(&mut s, r#"{}"#);
                }
            }
        })
        .expect("spawn mock");
    addr
}

fn json(s: &mut std::net::TcpStream, body: &str) {
    let _ = write!(
        s,
        "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
        body.len(),
        body
    );
}

fn pump_until(app: &mut TestApp, secs: u64, done: impl Fn(&mut TestApp) -> bool) -> bool {
    let start = Instant::now();
    while start.elapsed() < Duration::from_secs(secs) {
        app.frames(2);
        thread::sleep(Duration::from_millis(20));
        if done(app) {
            return true;
        }
    }
    false
}

#[test]
fn a_saved_endpoint_answers_the_next_message_without_a_restart() {
    unsafe { std::env::set_var("REMEDY_DESKTOP_NO_SPAWN", "1") };
    let state = Arc::new(Mock { switched: AtomicBool::new(false), sent: Mutex::new(Vec::new()) });
    let addr = start_mock(state.clone());
    thread::sleep(Duration::from_millis(30));

    let studio = Studio::new();
    studio.attach_client(Client::new(&format!("http://{addr}"), None));
    let mut app = TestApp::window({
        let studio = studio.clone();
        move |ui, _| {
            ui.root().child(shell(ui, studio.clone()));
        }
    });
    let s = studio.clone();
    assert!(
        pump_until(&mut app, 5, move |app| {
            s.provider.get() == "xai" && app.find(Role::Button, "What can you help with?").is_some()
        }),
        "the picker starts on the old provider: {:?} {:?} {:?}",
        studio.provider.get(),
        studio.picker_status.get(),
        app.ui().map(|ui| ui.reader_view().into_iter().filter_map(|n| n.name).take(40).collect::<Vec<_>>())
    );

    // Settings saves the endpoint and makes it the chat model; the runtime says so.
    state.switched.store(true, Ordering::SeqCst);
    remedy_desktop::on_runtime_event(
        &studio,
        "settings_updated",
        r#"{"type":"settings_updated","changes":["custom_providers","llm_provider","llm_model"]}"#,
    );
    let s = studio.clone();
    assert!(
        pump_until(&mut app, 5, move |_| s.provider.get() == "custom-lab-box" && s.model.get() == "qwen3"),
        "the picker follows the saved endpoint: {} / {}",
        studio.provider.get(),
        studio.model.get()
    );

    assert!(app.press(Role::Button, "What can you help with?"), "starter sends a message");
    let sent = state.clone();
    assert!(
        pump_until(&mut app, 15, move |_| !sent.sent.lock().unwrap().is_empty()),
        "a message reached the runtime"
    );
    let body: serde_json::Value =
        serde_json::from_str(&state.sent.lock().unwrap()[0]).expect("message body is JSON");
    assert_eq!(body["provider"], "custom-lab-box", "message went to {body}");
    assert_eq!(body["model"], "qwen3", "message went to {body}");
}
