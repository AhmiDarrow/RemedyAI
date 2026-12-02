//! Changes: what git sees as changed in the chat's project, and the diff of
//! the file you pick (green added, red removed). Reads `/api/git/status` and
//! `/api/git/diff`; the runtime runs git through its own authorized process
//! path. Refresh looks again after Remedy (or you) changed something.

use remedy_ui::core::Insets;
use remedy_ui::layout::{Align, Length};
use remedy_ui::net::Request;
use remedy_ui::reactive::Signal;
use remedy_ui::style::StylePatch;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};
use serde_json::Value;

use super::{api, say_at};
use super::paths::encode_query;
use crate::runtime::Client;

#[derive(Clone, Debug, PartialEq)]
struct Change {
    path: String,
    label: String,
}

#[derive(Clone)]
struct ChangesModel {
    /// Window the panel sits in; its locale words the status lines.
    ui: Ui,
    session_id: Signal<Option<String>>,
    client: Signal<Option<Client>>,
    /// Branch line, or why there is nothing to show.
    head: Signal<String>,
    changes: Signal<Vec<Change>>,
    picked: Signal<Option<String>>,
    diff: Signal<String>,
    /// Render every line of a long diff (the first DIFF_LINES otherwise).
    show_all: Signal<bool>,
}

/// Lines drawn before "Show all": a huge diff is one element per line.
const DIFF_LINES: usize = 5000;

impl ChangesModel {
    fn query(&self, base: &str) -> String {
        match self.session_id.get().filter(|s| !s.is_empty()) {
            Some(sid) => format!("{base}?session_id={}", encode_query(&sid)),
            None => base.to_string(),
        }
    }

    fn say(&self, id: &str, args: &[(&str, remedy_ui::i18n::Arg)]) -> String {
        say_at(Some(&self.ui), id, args)
    }

    fn refresh(&self) {
        let Some(client) = self.client.get() else {
            self.head.set(self.say("slides-changes-offline", &[]));
            return;
        };
        self.head.set(self.say("slides-changes-looking", &[]));
        let m = self.clone();
        let asked_for = self.session_id.get();
        api::request(&client, Request::get(&self.query("git/status")), move |res| match res {
            // An answer for a chat that is no longer open is dropped.
            _ if m.session_id.get() != asked_for => {}
            Err(e) => m.head.set(m.say("slides-changes-err-read", &[("error", e.to_string().into())])),
            Ok(v) => {
                if v.get("repo").and_then(Value::as_bool) != Some(true) {
                    m.head.set(str_of(&v, "detail"));
                    m.changes.set(Vec::new());
                    return;
                }
                let err = str_of(&v, "error");
                let rows: Vec<Change> = v
                    .get("changes")
                    .and_then(Value::as_array)
                    .map(|a| {
                        a.iter()
                            .map(|c| Change { path: str_of(c, "path"), label: str_of(c, "label") })
                            .filter(|c| !c.path.is_empty())
                            .collect()
                    })
                    .unwrap_or_default();
                let branch = str_of(&v, "branch");
                m.head.set(if !err.is_empty() {
                    m.say("slides-changes-git-error", &[("error", err.into())])
                } else if rows.is_empty() {
                    m.say("slides-changes-none", &[("branch", branch.into())])
                } else {
                    m.say(
                        "slides-changes-count",
                        &[("branch", branch.into()), ("count", rows.len().into())],
                    )
                });
                // A picked file that is no longer changed closes its diff.
                if let Some(p) = m.picked.get() {
                    if !rows.iter().any(|c| c.path == p) {
                        m.picked.set(None);
                        m.diff.set(String::new());
                    }
                }
                m.changes.set(rows);
            }
        });
    }

    fn open(&self, path: &str) {
        self.picked.set(Some(path.to_string()));
        self.show_all.set(false);
        self.diff.set(self.say("slides-changes-loading", &[]));
        let Some(client) = self.client.get() else { return };
        let q = format!("{}&path={}", self.query("git/diff"), encode_query(path));
        let q = if q.contains('?') { q } else { q.replacen('&', "?", 1) };
        let m = self.clone();
        let asked_for = path.to_string();
        api::request(&client, Request::get(&q), move |res| {
            // A slower answer for a file picked earlier never replaces this one.
            if m.picked.get().as_deref() != Some(asked_for.as_str()) {
                return;
            }
            m.diff.set(match res {
                Err(e) => m.say("slides-changes-err-diff", &[("error", e.to_string().into())]),
                Ok(v) => {
                    let d = str_of(&v, "diff");
                    if d.trim().is_empty() { m.say("slides-changes-no-text", &[]) } else { d }
                }
            });
        });
    }
}

fn str_of(v: &Value, k: &str) -> String {
    v.get(k).and_then(Value::as_str).unwrap_or("").to_string()
}

pub fn panel(ui: &Ui, session_id: Signal<Option<String>>, client: Signal<Option<Client>>) -> El {
    let m = ChangesModel {
        ui: ui.clone(),
        session_id,
        client,
        head: Signal::new(String::new()),
        changes: Signal::new(Vec::new()),
        picked: Signal::new(None),
        diff: Signal::new(String::new()),
        show_all: Signal::new(false),
    };
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();

    // Look again whenever the open chat (and so the project) changes.
    let root = w::column(ui).gap(unit).padding(Insets::all(unit * 2.0)).layout(|l| {
        l.width = Length::Percent(1.0);
        l.height = Length::Percent(1.0);
        l.min_height = Length::Px(0.0);
    });
    let m_watch = m.clone();
    let mut seen: Option<Option<String>> = None;
    let root = root.bind(move || {
        let sid = m_watch.session_id.get();
        if seen.as_ref() != Some(&sid) {
            seen = Some(sid);
            m_watch.refresh();
        }
    });

    let m_ref = m.clone();
    let top = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .child(
            w::text(ui, {
                let m = m.clone();
                move || m.head.get()
            })
            .variant("muted")
            .layout(|l| l.grow = 1.0),
        )
        .child(
            w::button(
                ui,
                {
                    let u = ui.clone();
                    move || crate::messages().text(&u, "slides-changes-refresh")
                },
                move || m_ref.refresh(),
            )
            .variant("quiet"),
        );

    let list_host = w::column(ui).gap(0.0);
    let lh = list_host.clone();
    let m_list = m.clone();
    let u = ui.clone();
    let list_host = list_host.bind(move || {
        let rows = m_list.changes.get();
        let picked = m_list.picked.get();
        lh.clear();
        for c in rows {
            let on = picked.as_deref() == Some(c.path.as_str());
            let m_click = m_list.clone();
            let path = c.path.clone();
            let label = format!("{}  ·  {}", c.path, c.label);
            let _ = lh.clone().child(
                w::button(&u, label, move || m_click.open(&path))
                    .variant(if on { "primary" } else { "quiet" })
                    .layout(|l| l.width = Length::Percent(1.0)),
            );
        }
    });

    let diff_host = w::column(ui).gap(0.0);
    let dh = diff_host.clone();
    let m_diff = m.clone();
    let u = ui.clone();
    let mono = crate::tokens::typo(crate::tokens::MONO);
    let diff_host = diff_host.bind(move || {
        let text = m_diff.diff.get();
        dh.clear();
        if m_diff.picked.get().is_none() {
            return;
        }
        let total = text.lines().count();
        let shown = if m_diff.show_all.get() { total } else { total.min(DIFF_LINES) };
        for line in text.lines().take(shown) {
            let color = if line.starts_with('+') && !line.starts_with("+++") {
                Some(colors.ok)
            } else if line.starts_with('-') && !line.starts_with("---") {
                Some(colors.danger)
            } else if line.starts_with("@@") {
                Some(colors.accent)
            } else {
                None
            };
            let mut style = mono.clone();
            if let Some(c) = color {
                style = style.foreground(c);
            }
            let _ = dh.clone().child(w::text(&u, line.to_string()).style(style).nowrap());
        }
        if shown < total {
            let m_all = m_diff.clone();
            let _ = dh.clone().child(
                w::button(
                    &u,
                    crate::fmt_ui(&u, "slides-changes-show-all", &[("total", total.into())]),
                    move || m_all.show_all.set(true),
                )
                .variant("quiet"),
            );
        }
    });

    root.child(top)
        .child(
            w::scroll(ui)
                .layout(|l| {
                    l.width = Length::Percent(1.0);
                    l.max_height = Length::Percent(0.4);
                })
                .child(list_host),
        )
        .child(w::divider(ui, false))
        .child(
            w::scroll(ui)
                .layout(|l| {
                    l.width = Length::Percent(1.0);
                    l.grow = 1.0;
                    l.min_height = Length::Px(0.0);
                })
                .style(StylePatch::new().background(ui.theme().colors.bg))
                .child(diff_host),
        )
}
