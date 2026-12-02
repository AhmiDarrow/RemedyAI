//! The project layout (project folders, collapsed state, manual order of
//! projects and of chats inside them) lives in the runtime (`/api/projects`),
//! one copy for every window. This module pulls it when the desktop connects
//! or another window changes it, and pushes every local change. The desktop's
//! `sidebar-order.json` is only a cache for the next start.

use std::cell::RefCell;

use remedy_ui::net::Request;
use remedy_ui::reactive::waker;
use serde_json::{Value, json};

use crate::studio::{Project, Studio};

use super::api;

thread_local! {
    /// The live studio, so `DepthState::save_order` (which has none) can push.
    static LIVE: RefCell<Option<Studio>> = const { RefCell::new(None) };
}

/// Remember the studio whose layout follows the runtime.
pub(crate) fn bind(studio: &Studio) {
    if studio.local_only {
        return;
    }
    LIVE.with(|l| *l.borrow_mut() = Some(studio.clone()));
}

/// The open chat in the main window, for places (Settings) that work per project.
pub(crate) fn live_session_id() -> Option<String> {
    LIVE.with(|l| l.borrow().as_ref().and_then(|st| st.active.get()))
}

/// Push the bound studio's layout (called after any local change).
pub(crate) fn push_live() {
    if let Some(st) = LIVE.with(|l| l.borrow().clone()) {
        push(&st);
    }
}

/// The layout as the runtime stores it.
pub(crate) fn layout_body(studio: &Studio) -> Value {
    let projects: Vec<Value> = studio
        .projects
        .get()
        .iter()
        .map(|p| json!({ "path": p.path.clone().unwrap_or_default(), "collapsed": p.collapsed }))
        .collect();
    let order: serde_json::Map<String, Value> = studio
        .depth
        .session_order
        .get()
        .into_iter()
        .map(|(k, ids)| (k, json!(ids)))
        .collect();
    json!({
        "projects": projects,
        "project_order": studio.depth.project_order.get(),
        "session_order": order,
    })
}

pub(crate) fn push(studio: &Studio) {
    if studio.local_only {
        return;
    }
    let Some(client) = studio.runtime() else { return };
    let (st, wake) = (studio.clone(), waker().ok());
    api::spawn_json(&client, Request::put("projects").json(&layout_body(studio)), move |out| {
        let detail = match &out {
            Err(e) => Some(e.clone()),
            Ok(v) => v.get("detail").and_then(|d| d.as_str()).map(str::to_string),
        };
        if let (Some(why), Some(wake)) = (detail, wake) {
            let _ = wake.post(move || st.depth.notice.set(crate::tr("depth-project-layout-failed", &[("reason", why.as_str().into())])));
        }
    });
}

/// Read the runtime's layout. The first time (nothing stored yet), hand over
/// what this desktop kept so far instead of losing it.
pub(crate) fn pull(studio: &Studio) {
    if studio.local_only {
        return;
    }
    let Some(client) = studio.runtime() else { return };
    let Ok(wake) = waker() else { return };
    let st = studio.clone();
    api::spawn_json(&client, Request::get("projects"), move |out| {
        let Ok(v) = out else { return };
        let _ = wake.post(move || {
            if v.get("stored").and_then(Value::as_bool) == Some(false) {
                push(&st);
                return;
            }
            apply(&st, &v);
        });
    });
}

/// Take the runtime's layout. Never pushes back, so windows do not ping-pong.
pub(crate) fn apply(studio: &Studio, v: &Value) {
    let mut projects: Vec<Project> = v
        .get("projects")
        .and_then(Value::as_array)
        .map(|rows| {
            rows.iter()
                .map(|r| {
                    let path = r.get("path").and_then(Value::as_str).unwrap_or("").to_string();
                    Project {
                        path: (!path.is_empty()).then_some(path),
                        collapsed: r.get("collapsed").and_then(Value::as_bool).unwrap_or(false),
                    }
                })
                .collect()
        })
        .unwrap_or_default();
    if !projects.iter().any(|p| p.path.is_none()) {
        projects.insert(0, Project { path: None, collapsed: false });
    }
    // The web UI writes keys with backslashes; read every key in this
    // window's own form so saved order still matches.
    let key = |k: &str| super::logic::project_key(Some(k));
    let order: Vec<String> = v
        .get("project_order")
        .and_then(|o| serde_json::from_value::<Vec<String>>(o.clone()).ok())
        .unwrap_or_default()
        .iter()
        .map(|k| key(k))
        .collect();
    let sessions: Vec<(String, Vec<String>)> = v
        .get("session_order")
        .and_then(Value::as_object)
        .map(|m| {
            m.iter()
                .map(|(k, ids)| (key(k), serde_json::from_value(ids.clone()).unwrap_or_default()))
                .collect()
        })
        .unwrap_or_default();
    studio.projects.set_if_changed(projects);
    studio.depth.project_order.set_if_changed(order);
    studio.depth.session_order.set_if_changed(sessions);
    studio.depth.save_order_cache();
}
