//! HTTP against the local mind. Paths are under `/api` because [`Client`]
//! already includes that prefix. Calls leave the UI thread and come back
//! through a waker.

use std::cell::RefCell;
use std::collections::VecDeque;
use std::time::Duration;

use remedy_ui::net::Request;
use remedy_ui::reactive::{Cancel, waker};
use serde_json::{Value, json};

use crate::runtime::Client;

use super::state::Settings;
use crate::settings::bits::{tx};

pub fn call(client: &Client, req: Request, done: impl FnOnce(Result<Value, String>) + Send + 'static) {
    let http = client.http();
    let _ = std::thread::Builder::new().name("remedy-settings".into()).spawn(move || {
        let cancel = Cancel::new();
        let out = http
            .send_blocking(req, &cancel)
            .map_err(|e| e.to_string())
            .and_then(|r| r.json::<Value>().map_err(|e| e.to_string()));
        done(out);
    });
}

pub fn get(client: &Client, path: &str, done: impl FnOnce(Result<Value, String>) + Send + 'static) {
    call(client, Request::get(path), done);
}

/// Runs `done` on the UI thread. Drops the result if the UI is gone.
/// `done` is `Send` because the waker posts it across threads.
pub fn ui(done: impl FnOnce(Result<Value, String>) + Send + 'static) -> impl FnOnce(Result<Value, String>) + Send + 'static {
    let wake = waker().ok();
    move |out| {
        if let Some(wake) = wake {
            let _ = wake.post(move || done(out));
        }
    }
}

thread_local! {
    /// Changes waiting their turn, while one is on its way.
    static WAITING: RefCell<Option<VecDeque<Box<dyn FnOnce()>>>> = const { RefCell::new(None) };
}

/// Saves one change. They are sent one after the other: each on its own thread, quick presses
/// of the mode button could land in another order and leave the runtime on an older choice.
pub fn put_settings(s: Settings, body: Value, done: impl FnOnce(Result<Value, String>) + Send + 'static) {
    let Some(client) = s.client.get() else {
        done(Err(tx("settings-remedy-is-not-connected").into()));
        return;
    };
    let send: Box<dyn FnOnce()> = Box::new(move || {
        // One that never answers must not hold up the rest.
        let req = Request::put("settings").json(&body).timeout(Duration::from_secs(20));
        call(&client, req, ui(move |out| {
            done(out);
            send_next();
        }));
    });
    let now = WAITING.with(|w| match &mut *w.borrow_mut() {
        Some(queue) => {
            queue.push_back(send);
            None
        }
        idle => {
            *idle = Some(VecDeque::new());
            Some(send)
        }
    });
    if let Some(send) = now {
        send();
    }
}

fn send_next() {
    let next = WAITING.with(|w| {
        let mut w = w.borrow_mut();
        let next = w.as_mut().and_then(VecDeque::pop_front);
        if next.is_none() {
            *w = None;
        }
        next
    });
    if let Some(send) = next {
        send();
    }
}

pub fn get_settings(s: Settings, done: impl FnOnce(Result<Value, String>) + Send + 'static) {
    let Some(client) = s.client.get() else {
        done(Err(tx("settings-remedy-is-not-connected").into()));
        return;
    };
    get(&client, "settings", ui(done));
}

pub fn request(s: Settings, method: &str, path: String, body: Option<Value>, done: impl FnOnce(Result<Value, String>) + Send + 'static) {
    let Some(client) = s.client.get() else {
        done(Err(tx("settings-remedy-is-not-connected").into()));
        return;
    };
    let req = match method {
        "POST" => Request::post(&path).json(&body.unwrap_or_else(|| json!({}))),
        "PUT" => Request::put(&path).json(&body.unwrap_or_else(|| json!({}))),
        "DELETE" => Request::delete(&path),
        _ => Request::get(&path),
    };
    call(&client, req, ui(done));
}
