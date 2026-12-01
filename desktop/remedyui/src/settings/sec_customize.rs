//! Make it yours: your rules, commands, agents and hooks, in one place. They
//! are files (yours or the open chat's project's), so each row opens the file
//! in your editor, and "New" starts one from a short template. Remedy reads
//! the same files other agent tools use, so this lists those too.

use remedy_ui::reactive::Signal;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};
use serde_json::{Value, json};

use super::bits;
use super::form;
use super::state::Settings;

pub fn section(ui: &Ui, s: Settings) -> El {
    let data: Signal<Value> = Signal::new(Value::Null);
    form::block(ui, s, "customize", move |ui, s| {
        load(s, data);
        let lists = bits::rebuild_on(
            ui,
            move || {
                let _ = data.get().to_string();
            },
            move |ui| body(ui, s, data),
        );
        form::stack(ui)
            .child(form::hint(
                ui,
                "Shape how Remedy works with plain files. Rules she always follows, commands you type with /, \
                 agents she can hand a job to, and hooks that run around her tools. Files set up for Claude Code, \
                 Codex, Cursor, Gemini or OpenCode work here as they are.",
            ))
            .child(lists)
            .child(form::action(ui, "Refresh", "quiet", move || load(s, data)))
    })
}

fn load(s: Settings, data: Signal<Value>) {
    if s.preview {
        return;
    }
    let path = match crate::depth::projects::live_session_id() {
        Some(sid) => format!("customize?session_id={sid}"),
        None => "customize".to_string(),
    };
    super::http::request(s, "GET", path, None, move |out| match out {
        Ok(v) => data.set(v),
        Err(e) => s.banner.set(format!("Could not read your customizations: {e}")),
    });
}

fn body(ui: &Ui, s: Settings, data: Signal<Value>) -> El {
    let v = data.get();
    if v.is_null() {
        return form::hint(ui, "Loading…");
    }
    let project = str_of(&v, "project");
    let mut col = form::stack(ui);
    if project.is_empty() {
        col = col.child(form::hint(ui, "Open a chat in a project to see and add that project's own files too."));
    } else {
        col = col.child(form::hint(ui, format!("Project: {project}")));
    }

    // Rules
    col = col.child(form::label(ui, "Rules"));
    let rules: Vec<Value> = rows(&v, "rules").into_iter().filter(|r| r.get("exists").and_then(Value::as_bool) == Some(true)).collect();
    if rules.is_empty() {
        col = col.child(form::hint(ui, "No rule files yet."));
    }
    for r in rules {
        col = col.child(open_row(ui, s, &str_of(&r, "label"), &str_of(&r, "path")));
    }
    col = col.child(new_buttons(ui, s, data, "rule", None, !project.is_empty()));

    // Commands
    col = col.child(form::label(ui, "Commands"));
    let commands = rows(&v, "commands");
    if commands.is_empty() {
        col = col.child(form::hint(ui, "No commands yet. A command is a prompt you run by typing /its-name."));
    }
    for c in commands {
        let title = format!("{} — {} ({})", str_of(&c, "name"), str_of(&c, "description"), str_of(&c, "scope"));
        col = col.child(open_row(ui, s, &title, &str_of(&c, "path")));
    }
    let cmd_name = Signal::new(String::new());
    col = col.child(bits::field(ui, "New command name", cmd_name, "review")).child(new_buttons(
        ui,
        s,
        data,
        "command",
        Some(cmd_name),
        !project.is_empty(),
    ));

    // Agents
    col = col.child(form::label(ui, "Agents"));
    let agents = rows(&v, "agents");
    if agents.is_empty() {
        col = col.child(form::hint(ui, "No agents yet. An agent is a specialist Remedy can give a job to."));
    }
    for a in agents {
        let mut title = format!("{} — {} ({})", str_of(&a, "name"), str_of(&a, "description"), str_of(&a, "scope"));
        let model = str_of(&a, "model");
        if !model.is_empty() {
            title.push_str(&format!(" · {model}"));
        }
        col = col.child(open_row(ui, s, &title, &str_of(&a, "path")));
    }
    let agent_name = Signal::new(String::new());
    col = col.child(bits::field(ui, "New agent name", agent_name, "reviewer")).child(new_buttons(
        ui,
        s,
        data,
        "agent",
        Some(agent_name),
        !project.is_empty(),
    ));

    // Hooks
    col = col.child(form::label(ui, "Hooks"));
    let hooks = rows(&v, "hooks");
    if hooks.is_empty() {
        col = col.child(form::hint(ui, "No hooks. A hook is your command that runs before or after Remedy uses a tool."));
    }
    for h in hooks {
        let pattern = match str_of(&h, "match") {
            m if m.is_empty() => "every tool".to_string(),
            m => m,
        };
        col = col.child(form::hint(ui, format!("{} · {} → {}", str_of(&h, "event"), pattern, str_of(&h, "run"))));
    }
    let config = v.get("folders").map(|f| str_of(f, "config")).unwrap_or_default();
    col.child(open_row(ui, s, "Edit hooks in config.toml", &config))
        .child(form::hint(ui, "Help → Slash commands reference explains each kind, with examples."))
}

fn open_row(ui: &Ui, s: Settings, title: &str, path: &str) -> El {
    let path = path.to_string();
    form::action(ui, title.to_string(), "quiet", move || open_file(s, &path))
}

fn open_file(s: Settings, path: &str) {
    if path.is_empty() {
        return;
    }
    if let Err(e) = crate::slides::hostcmd::launch_path(path.to_string()) {
        s.banner.set(format!("Could not open {path}: {e}"));
    }
}

fn new_buttons(
    ui: &Ui,
    s: Settings,
    data: Signal<Value>,
    kind: &'static str,
    name: Option<Signal<String>>,
    has_project: bool,
) -> El {
    let mut row = w::wrap(ui).gap(form::gap(ui));
    let scopes: &[(&'static str, &str)] = if has_project {
        &[("you", "New for every project"), ("project", "New for this project")]
    } else {
        &[("you", "New for every project")]
    };
    for (scope, label) in scopes {
        let scope = *scope;
        row = row.child(form::action(ui, *label, "quiet", move || create(s, data, kind, scope, name)));
    }
    row
}

fn create(s: Settings, data: Signal<Value>, kind: &'static str, scope: &'static str, name: Option<Signal<String>>) {
    if s.preview {
        return;
    }
    let name = name.map(|n| n.get().trim().to_string()).unwrap_or_default();
    if kind != "rule" && name.is_empty() {
        s.banner.set(format!("Give the new {kind} a name first."));
        return;
    }
    let body = json!({
        "kind": kind, "scope": scope, "name": name,
        "session_id": crate::depth::projects::live_session_id().unwrap_or_default(),
    });
    super::http::request(s, "POST", "customize/new".into(), Some(body), move |out| match out {
        Ok(v) => {
            let path = str_of(&v, "path");
            let existed = v.get("exists").and_then(Value::as_bool) == Some(true);
            s.banner.set(if existed {
                format!("That one already exists; opening it: {path}")
            } else {
                format!("Created {path}. Edit it and save; Remedy picks it up on the next message.")
            });
            open_file(s, &path);
            load(s, data);
        }
        Err(e) => s.banner.set(e),
    });
}

fn rows(v: &Value, key: &str) -> Vec<Value> {
    v.get(key).and_then(Value::as_array).cloned().unwrap_or_default()
}

fn str_of(v: &Value, key: &str) -> String {
    v.get(key).and_then(Value::as_str).unwrap_or("").to_string()
}
