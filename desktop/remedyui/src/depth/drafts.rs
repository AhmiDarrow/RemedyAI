//! A draft per chat. The composer is one box; this keeps what was typed (and
//! attached) in each chat when you switch away, puts it back when you return,
//! and saves it to `desktop/drafts.json` so a restart or update keeps it.

use std::cell::RefCell;
use std::collections::HashMap;
use std::path::PathBuf;

use serde_json::{Value, json};

use crate::studio::Studio;

use super::Attachment;

#[derive(Clone, Default)]
struct Draft {
    text: String,
    files: Vec<Attachment>,
    /// Paths read from disk at start; turned into attachments on restore.
    paths: Vec<String>,
}

thread_local! {
    static DRAFTS: RefCell<Option<HashMap<String, Draft>>> = const { RefCell::new(None) };
    static LIVE: RefCell<Option<Studio>> = const { RefCell::new(None) };
}

fn path() -> PathBuf {
    crate::runtime::remedy_home().join("desktop").join("drafts.json")
}

fn with<R>(f: impl FnOnce(&mut HashMap<String, Draft>) -> R) -> R {
    DRAFTS.with(|d| {
        let mut slot = d.borrow_mut();
        let map = slot.get_or_insert_with(load);
        f(map)
    })
}

fn load() -> HashMap<String, Draft> {
    if crate::runtime::spawn_disabled() {
        return HashMap::new();
    }
    let Ok(raw) = std::fs::read_to_string(path()) else { return HashMap::new() };
    let Ok(v) = serde_json::from_str::<Value>(&raw) else { return HashMap::new() };
    let mut out = HashMap::new();
    if let Some(obj) = v.as_object() {
        for (sid, d) in obj {
            let text = d.get("text").and_then(Value::as_str).unwrap_or("").to_string();
            let paths = d
                .get("files")
                .and_then(Value::as_array)
                .map(|a| a.iter().filter_map(|p| p.as_str().map(str::to_string)).collect())
                .unwrap_or_default();
            out.insert(sid.clone(), Draft { text, files: Vec::new(), paths });
        }
    }
    out
}

fn save(map: &HashMap<String, Draft>, wait: bool) {
    if crate::runtime::spawn_disabled() {
        return;
    }
    let body: serde_json::Map<String, Value> = map
        .iter()
        .map(|(sid, d)| {
            let mut files: Vec<String> = d.files.iter().map(|f| f.path.clone()).collect();
            files.extend(d.paths.iter().cloned());
            (sid.clone(), json!({ "text": d.text, "files": files }))
        })
        .collect();
    let raw = Value::Object(body).to_string();
    // One writer for every cache file; on quit, wait for it.
    super::write_cache(path(), raw, wait);
}

/// The window's studio, for saving the open chat's draft on quit.
pub(crate) fn bind(studio: &Studio) {
    if studio.local_only {
        return;
    }
    let first = LIVE.with(|l| l.borrow_mut().replace(studio.clone()).is_none());
    // At start the open chat never went through a switch: show its draft now,
    // unless something is already typed.
    if first && studio.depth.composer_value.get().trim().is_empty() {
        if let Some(sid) = studio.active.get() {
            restore(studio, &sid);
        }
    }
}

/// Keep the composer (text and files) for `sid` before leaving it.
pub(crate) fn stash(studio: &Studio, sid: &str) {
    stash_with(studio, sid, false);
}

fn stash_with(studio: &Studio, sid: &str, wait: bool) {
    if studio.local_only || sid.is_empty() {
        return;
    }
    let text = studio.depth.composer_value.get();
    let files = studio.depth.attachments.get();
    with(|map| {
        if text.trim().is_empty() && files.is_empty() {
            map.remove(sid);
        } else {
            map.insert(sid.to_string(), Draft { text, files, paths: Vec::new() });
        }
        save(map, wait);
    });
}

/// A message that did not reach a chat you have since left goes into that
/// chat's draft, above anything already there, so it is waiting when you return.
pub(crate) fn add_back(studio: &Studio, sid: &str, text: &str, files: Vec<Attachment>) {
    if studio.local_only || sid.is_empty() {
        return;
    }
    with(|map| {
        let d = map.entry(sid.to_string()).or_default();
        let back = text.trim();
        if !back.is_empty() {
            d.text = if d.text.trim().is_empty() { back.to_string() } else { format!("{back}\n\n{}", d.text) };
        }
        for f in files {
            if !d.files.iter().any(|have| have.path == f.path) {
                d.files.push(f);
            }
        }
        save(map, false);
    });
}

/// Put `sid`'s draft in the composer (or empty it when the chat has none).
pub(crate) fn restore(studio: &Studio, sid: &str) {
    if studio.local_only {
        return;
    }
    let draft = with(|map| map.get(sid).cloned()).unwrap_or_default();
    super::actions::replace_composer(studio, &draft.text, draft.files);
    if !draft.paths.is_empty() {
        let paths: Vec<PathBuf> = draft.paths.iter().map(PathBuf::from).filter(|p| p.is_file()).collect();
        super::add_paths(studio, &paths);
    }
}

/// On quit: keep what is in the open chat's composer.
pub(crate) fn save_on_quit() {
    if let Some(st) = LIVE.with(|l| l.borrow().clone()) {
        if let Some(sid) = st.active.get() {
            stash_with(&st, &sid, true);
        }
    }
}
