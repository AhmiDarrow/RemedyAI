//! Small helpers shared by the settings sections.

use remedy_ui::layout::Length;
use remedy_ui::reactive::{Effect, Signal};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};
use serde_json::{Value, json};

use super::http;
use super::state::Settings;
use super::{form, logic, prefs};
use remedy_ui::i18n::Arg;
use std::cell::RefCell;
use std::sync::Mutex;

thread_local!(static UI: RefCell<Option<Ui>> = const { RefCell::new(None) });
/// Last window locale seen on the UI thread, for text built on worker threads.
static LOCALE: Mutex<String> = Mutex::new(String::new());

/// Remembers the window so [`tx`] and [`txf`] follow its locale. Settings, Setup and
/// Help call this when they build.
pub(crate) fn bind_ui(ui: &Ui) {
    UI.with(|c| *c.borrow_mut() = Some(ui.clone()));
}

/// Message `id` in the window locale. Tracked inside reactive closures; English
/// before a window is bound.
pub(crate) fn tx(id: &str) -> String {
    txf(id, &[])
}

/// Message `id`, or `text` itself when it is plain text that never had a message.
pub(crate) fn tx_or(id: &str) -> String {
    let text = tx(id);
    if text.starts_with('<') && text.ends_with('>') { id.to_string() } else { text }
}

/// Message `id` with placeholder values.
pub(crate) fn txf(id: &str, args: &[(&str, Arg)]) -> String {
    let ui = UI.with(|c| c.borrow().clone());
    if let Some(ui) = ui {
        let tag = ui.locale();
        if let Ok(mut last) = LOCALE.lock() {
            if *last != tag {
                *last = tag.clone();
            }
        }
        return crate::fmt_in(&tag, id, None, args);
    }
    let tag = LOCALE.lock().map(|l| l.clone()).unwrap_or_default();
    let tag = if tag.is_empty() { "en-US".to_string() } else { tag };
    crate::fmt_in(&tag, id, None, args)
}

pub fn field(ui: &Ui, name: impl AsRef<str>, value: Signal<String>, placeholder: impl Into<String>) -> El {
    let name = name.as_ref();
    form::stack(ui)
        .child(form::label(ui, name))
        .child(form::bound_line(ui, name, value, placeholder))
}

pub fn choice(ui: &Ui, name: impl AsRef<str>, pairs: &[(&str, impl AsRef<str>)], value: Signal<String>) -> El {
    let name = name.as_ref();
    form::stack(ui)
        .child(form::label(ui, name))
        .child(form::segments(ui, name, pairs, value))
}

pub fn picker(ui: &Ui, name: impl AsRef<str>, pairs: &[(String, String)], value: Signal<String>) -> El {
    let name = name.as_ref();
    form::stack(ui)
        .child(form::label(ui, name))
        .child(form::pick(ui, name, pairs, value))
}

/// Hides `el` (it stays mounted) whenever `when` is false.
pub fn visible_when(el: El, when: impl Fn() -> bool + 'static) -> El {
    let flag = el.clone();
    el.bind(move || {
        flag.clone().hidden(!when());
    })
}

/// Rebuilds `build` whenever `watch` reads a new value. `watch` must not write
/// a signal that it also reads.
pub fn rebuild_on(ui: &Ui, watch: impl Fn() + 'static, build: impl Fn(&Ui) -> El + 'static) -> El {
    let epoch = Signal::new(vec![0u64]);
    Effect::new(move || {
        watch();
        epoch.update(|v| {
            let n = v.first().copied().unwrap_or(0).wrapping_add(1);
            *v = vec![n];
        });
    });
    let host = ui.el("rebuild").column().fill_width();
    let ui_b = ui.clone();
    let _ = w::for_each(&host, epoch, |n| *n, move |_| build(&ui_b));
    host
}

/// Refetches a lazy section on the transition from closed to open.
pub fn when_open(s: Settings, id: &'static str) {
    let was = Signal::new(false);
    Effect::new(move || {
        let on = s.is_open(id);
        let prev = was.get_untracked().unwrap_or(false);
        if on != prev {
            was.set(on);
        }
        if on && !prev {
            s.reload_section(id);
        }
    });
}

pub fn open_http(url: &str) {
    let url = url.trim();
    if !(url.starts_with("https://") || url.starts_with("http://") || url.starts_with("mailto:")) {
        return;
    }
    let Some(app) = prefs::host() else { return };
    app.open_url(url.to_string(), |_| {});
}

/// Open a bundled Help chapter in the in-app manual, the same path as F1.
pub fn open_help_topic(id: &str) {
    crate::chrome::open_help_topic(id);
}

/// OAuth and provider verification. The in-app browser keeps Settings mounted.
/// Anything the host cannot take still opens in the system browser.
pub fn open_in_browser_rail(url: &str) {
    let url = url.trim();
    if url.is_empty() {
        return;
    }
    if crate::browser::open_in_rail(url, true) {
        return;
    }
    open_http(url);
}

pub fn browse_folder(s: Settings) {
    let Some(app) = prefs::host() else {
        s.banner.set(tx("settings-folder-picker-is-not-available-in").into());
        return;
    };
    let mut dialog = remedy_ui::host::FileDialog::default();
    dialog.title = tx("settings-choose-a-project-folder").into();
    dialog.folders = true;
    app.file_dialog(crate::prefs::main_window().as_ref(), dialog, move |paths| {
        if let Some(path) = paths.into_iter().next() {
            s.project_path.set(path.display().to_string());
            s.banner.set(tx("settings-folder-selected-click-save-to-load").into());
        }
    });
}

pub fn browse_default_workspace(s: Settings) {
    let Some(app) = prefs::host() else {
        s.banner.set(tx("settings-folder-picker-is-not-available-in").into());
        return;
    };
    let mut dialog = remedy_ui::host::FileDialog::default();
    dialog.title = tx("settings-choose-the-default-workspace-folder").into();
    dialog.folders = true;
    app.file_dialog(crate::prefs::main_window().as_ref(), dialog, move |paths| {
        if let Some(path) = paths.into_iter().next() {
            s.default_workspace.set(path.display().to_string());
            s.banner.set(tx("settings-default-workspace-selected-click-save-to").into());
        }
    });
}

pub fn use_default_workspace(s: Settings) {
    let path = logic::default_workspace_display(&s.default_workspace.get());
    if let Err(err) = std::fs::create_dir_all(&path) {
        s.banner.set(txf("settings-could-not-create-workspace-folder", &[("err", err.to_string().into())]));
        return;
    }
    s.default_workspace.set(path);
    s.banner.set(tx("settings-workspace-folder-ready-click-save-to").into());
}

pub fn ask(s: Settings, method: &str, path: &str, body: Option<Value>, ok: impl AsRef<str>) {
    if s.preview {
        s.banner.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    let path = path.to_string();
    let ok = ok.as_ref().to_string();
    http::request(s, method, path, body, move |out| s.report(out, &ok));
}

pub fn set_obj(root: &mut Value, key: &str, val: Value) {
    if !root.is_object() {
        *root = json!({});
    }
    if let Some(map) = root.as_object_mut() {
        map.insert(key.to_string(), val);
    }
}

pub fn str_of(v: &Value, key: &str) -> String {
    v.get(key).and_then(|x| x.as_str()).unwrap_or("").to_string()
}

pub fn fill(el: El) -> El {
    el.layout(|l| {
        l.width = Length::Percent(1.0);
        l.height = Length::Percent(1.0);
    })
}
