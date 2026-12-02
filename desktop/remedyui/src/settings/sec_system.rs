//! Privacy, permissions, startup, help, about, and license.
//!
//! Generation limits save on their own. Everything else waits for Settings Save.
//! Launch-at-login is omitted on Linux. Close-to-tray stays on and cannot be turned off.

use remedy_ui::layout::{Align, Length};
use remedy_ui::reactive::{Effect, Signal};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};
use serde_json::{Number, Value, json};

use super::bits;
use super::form;
use super::logic;
use super::state::Settings;
use crate::runtime;
use crate::tokens;
use crate::settings::bits::{tx, txf, tx_or};

pub fn sections(ui: &Ui, s: Settings) -> El {
    form::stack(ui)
        .child(privacy(ui, s))
        .child(access(ui, s))
        .child(permissions(ui, s))
        .child(always_ready(ui, s))
        .child(tool_process(ui, s))
        .child(advanced(ui, s))
        .child(license(ui, s))
        .child(help(ui, s))
        .child(about(ui, s))
}

fn privacy(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "privacy", move |ui, s| {
        let busy = Signal::new(false);
        let msg = Signal::new(String::new());
        form::stack(ui)
            .child(form::hint(
                ui,
                tx("settings-cloud-models-receive-your-chat-and"),
            ))
            .child(form::toggle(
                ui,
                tx("settings-redact-personal-information"),
                tx("settings-remove-email-addresses-phone-numbers-and"),
                s.privacy_mode,
            ))
            .child(form::hint(ui, tx("settings-stored-api-keys-are-kept-out")))
            .child(form::toggle(
                ui,
                tx("settings-remember-our-working-relationship"),
                tx("settings-keep-personal-context-and-continuity-when"),
                s.soul_field,
            ))
            .child(form::toggle(
                ui,
                "ClaimIDX",
                tx("settings-turn-off-to-stop-the-local"),
                s.claimidx_enabled,
            ))
            .child(wipe_block(ui, s, busy, msg))
    })
}

fn wipe_block(ui: &Ui, s: Settings, busy: Signal<bool>, msg: Signal<String>) -> El {
    let confirm = bits::visible_when(
        form::stack(ui)
            .child(form::notice(
                ui,
                "error",
                tx("settings-this-deletes-your-saved-profile-personal"),
            ))
            .child(form::bound_line(ui, tx("settings-type-wipe-to-confirm-persona-wipe"), s.wipe_text, tx("settings-type-wipe")))
            .child(
                w::button(ui, move || -> String { if busy.get() { tx("settings-wiping").into() } else { tx("settings-wipe-what-remedy-knows-about-me").into() } }, move || {
                    run_wipe(s, busy, msg);
                })
                .variant("danger")
                .disabled(move || busy.get() || !s.wipe_text.get().trim().eq_ignore_ascii_case("WIPE")),
            )
            .child(form::action(ui, tx("cancel"), "quiet", move || {
                s.wipe_open.set(false);
                s.wipe_text.set(String::new());
            })),
        move || s.wipe_open.get(),
    );
    let start = bits::visible_when(
        form::action(ui, tx("settings-wipe-persona"), "danger", move || {
            s.wipe_open.set(true);
            msg.set(String::new());
        }),
        move || !s.wipe_open.get(),
    );
    let note = bits::visible_when(w::text(ui, move || msg.get()).variant("small"), move || !msg.get().is_empty());
    form::stack(ui)
        .child(form::label(ui, tx("settings-delete-personal-memories")))
        .child(form::hint(
            ui,
            tx("settings-delete-remembered-facts-about-you-relationship"),
        ))
        .child(start)
        .child(confirm)
        .child(note)
}

fn run_wipe(s: Settings, busy: Signal<bool>, msg: Signal<String>) {
    if busy.get() || !s.wipe_text.get().trim().eq_ignore_ascii_case("WIPE") {
        return;
    }
    if s.preview {
        msg.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    busy.set(true);
    msg.set(String::new());
    super::http::request(s, "POST", "memory/persona-wipe".into(), Some(json!({ "confirm": "WIPE" })), move |out| {
        busy.set(false);
        match out {
            Ok(_) => {
                s.wipe_text.set(String::new());
                s.wipe_open.set(false);
                let done = tx("settings-persona-wiped-remedy-no-longer-remembers");
                msg.set(done.clone());
                s.banner.set(done);
            }
            Err(e) => {
                let text = if e.is_empty() { tx("settings-wipe-failed").into() } else { e };
                msg.set(text.clone());
                s.banner.set(text);
            }
        }
    });
}

fn access(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "access", move |ui, s| {
        let placeholder = logic::default_workspace_display("");
        let path = w::row(ui)
            .align(Align::Center)
            .gap(form::gap(ui))
            .fill_width()
            .layout(|l| {
                l.min_width = Length::Px(0.0);
                l.wrap = true;
            })
            .child(
                form::bound_line(ui, tx("settings-default-workspace-folder"), s.default_workspace, &placeholder)
                    .grow(1.0),
            )
            .child(form::action(ui, tx("browse-folder"), "quiet", move || bits::browse_default_workspace(s)))
            .child(form::action(ui, tx("settings-use-this-folder"), "quiet", move || bits::use_default_workspace(s)));
        let scopes = form::segments(ui, tx("settings-access-scope"), &logic::access_scope_choices(), s.access_scope);
        let warn = form::notice(
            ui,
            "warn",
            tx("settings-full-machine-access-is-never-implied"),
        );
        let warn = bits::visible_when(warn, move || logic::normalize_access_scope(&s.access_scope.get()) == "full");
        let legacy = form::hint(ui, move || logic::legacy_access_note(&s.access_scope.get()));
        let legacy = bits::visible_when(legacy, move || logic::is_legacy_access_scope(&s.access_scope.get()));
        form::stack(ui)
            .child(form::label(ui, tx("settings-default-workspace")))
            .child(form::hint(
                ui,
                tx("settings-used-when-no-project-folder-is"),
            ))
            .child(path)
            .child(form::label(ui, tx("settings-filesystem-scope")))
            .child(scopes)
            .child(legacy)
            .child(warn)
            .child(form::hint(
                ui,
                tx("settings-project-only-limits-tools-to-the"),
            ))
    })
}

fn permissions(ui: &Ui, s: Settings) -> El {
    watch_generation(s);
    form::block(ui, s, "security-power", move |ui, s| {
        form::stack(ui)
            .child(form::hint(
                ui,
                tx("settings-choose-when-remedy-asks-before-acting"),
            ))
            .child(bits::choice(
                ui,
                tx("settings-approvals"),
                &[("ask", tx("bar-approval-ask")), ("auto", tx("bar-approval-auto")), ("full", tx("bar-approval-full"))],
                s.approval_mode,
            ))
            .child(w::text(ui, move || approval_hint(&s.approval_mode.get()).to_string()).variant("small"))
            .child(bits::choice(
                ui,
                tx("bar-thinking"),
                &[("off", tx("settings-off")), ("low", tx("settings-low")), ("medium", tx("font-md")), ("high", tx("settings-high"))],
                s.thinking_level,
            ))
            .child(form::hint(ui, tx("settings-also-on-the-status-bar-high")))
            .child(form::flow(
                ui,
                tx("settings-reasoning-and-context"),
                tx("settings-reasoning-effort-thinking-budget-output-and"),
                false,
                move |ui| generation(ui, s),
            ))
            .child(form::toggle(
                ui,
                tx("settings-search-and-read-the-web"),
                tx("settings-allow-web-search-and-public-page"),
                s.web_tools,
            ))
            .child(form::flow(
                ui,
                tx("settings-safeguards"),
                tx("settings-required-approvals-and-what-outside-contacts"),
                false,
                move |ui| safeguards(ui, s),
            ))
            .child(form::flow(
                ui,
                tx("settings-advanced-permissions"),
                tx("settings-trust-behavior-and-browser-access"),
                false,
                move |ui| advanced_permissions(ui, s),
            ))
    })
}

/// Required approvals and configurable limits for outside requests.
fn safeguards(ui: &Ui, s: Settings) -> El {
    form::stack(ui)
        .child(form::hint(
            ui,
            tx("settings-remedy-asks-each-time-before-sending"),
        ))
        .child(bits::choice(
            ui,
            tx("settings-sandbox-commands-in-auto"),
            &[("guard", tx("settings-ask-when-unclear")), ("ask", tx("settings-always-ask")), ("allow", tx("settings-allow-in-auto"))],
            s.shell_in_auto,
        ))
        .child(w::text(ui, move || shell_hint(&s.shell_in_auto.get()).to_string()).variant("small"))
        .child(bits::choice(
            ui,
            tx("settings-web-requests"),
            &[("ask", tx("settings-web-requests-ask")), ("search", tx("settings-web-requests-search")), ("read", tx("settings-web-requests-read"))],
            s.web_requests,
        ))
        .child(w::text(ui, move || web_requests_hint(&s.web_requests.get())).variant("small"))
        .child(bits::choice(
            ui,
            tx("settings-people-on-your-messenger-allow-lists"),
            &[("safe", tx("settings-web-and-skills-only")), ("all", tx("settings-everything")), ("none", tx("settings-nothing-unasked"))],
            s.messenger_tools,
        ))
        .child(bits::choice(
            ui,
            tx("settings-other-agents-may-read"),
            &[("safe", tx("settings-web-and-skills-only")), ("all", tx("settings-everything")), ("none", tx("settings-nothing-unasked"))],
            s.peer_tools,
        ))
        .child(form::hint(
            ui,
            tx("settings-everything-includes-your-mail-calendar-files"),
        ))
        .child(w::slider(ui, tx("settings-largest-request-to-the-local-api"), s.api_max_body_mb, 0.0, 2048.0, 16.0))
        .child(
            w::text(ui, move || {
                let mb = s.api_max_body_mb.get().round();
                if mb <= 0.0 { tx("settings-no-limit").to_string() } else { txf("settings-mb", &[("mb", format!("{:.0}", mb).into())]) }
            })
            .variant("small"),
        )
}

fn web_requests_hint(mode: &str) -> String {
    match mode {
        "search" => tx("settings-web-requests-search-hint"),
        "read" => tx("settings-web-requests-read-hint"),
        _ => tx("settings-web-requests-ask-hint"),
    }
    .to_string()
}

fn shell_hint(mode: &str) -> String {
    match mode {
        "ask" => tx("settings-scratch-commands-also-wait-for-approval"),
        "allow" => tx("settings-auto-allows-scratch-commands-the-scratch"),
        _ => tx("settings-auto-allows-routine-scratch-commands-and"),
    }
}

fn approval_hint(mode: &str) -> String {
    match mode {
        "full" => tx("settings-full-allows-routine-actions-and-shell"),
        "auto" => tx("settings-auto-allows-routine-work-within-your"),
        _ => tx("settings-ask-lets-you-review-higher-impact"),
    }
}

fn advanced_permissions(ui: &Ui, s: Settings) -> El {
    form::stack(ui)
        .child(bits::choice(
            ui,
            tx("skill-trust"),
            &[("conservative", tx("settings-conservative")), ("balanced", tx("settings-balanced"))],
            s.trust_profile,
        ))
        .child(w::text(ui, move || trust_hint(&s.trust_profile.get()).to_string()).variant("small"))
        .child(form::toggle(
            ui,
            tx("settings-allow-browser-sign-in-on-this"),
            tx("settings-lets-the-local-webui-obtain-access"),
            s.http_bootstrap,
        ))
}

fn trust_hint(profile: &str) -> String {
    match profile {
        "conservative" => tx("settings-auto-and-full-still-ask-before"),
        _ => tx("settings-follows-approvals-ask-auto-full-mail"),
    }
}

/// Keeps the reasoning form on the selected scope. The all-models draft is
/// snapshotted when you switch to one model, and restored when you switch back.
fn watch_generation(s: Settings) {
    let prev = Signal::new(String::new());
    let snap = Signal::new(Value::Null);
    Effect::new(move || {
        let scope = s.gen_scope.get();
        let provider = s.provider.get();
        let model = s.model.get();
        let stored = s.model_settings.get();
        let prev_scope = prev.get_untracked().unwrap_or_default();
        if prev_scope.is_empty() {
            prev.set(scope);
            return;
        }
        if prev_scope != "model" && scope == "model" {
            snap.set(json!({
                "reasoning_effort": s.gen_effort.get_untracked().unwrap_or_default(),
                "thinking_budget_tokens": s.gen_think.get_untracked().unwrap_or_default(),
                "max_output_tokens": s.gen_out.get_untracked().unwrap_or_default(),
                "context_window_tokens": s.gen_ctx.get_untracked().unwrap_or_default(),
            }));
        }
        if scope == "model" {
            let key = logic::model_key(&provider, &model);
            let src = stored
                .get(key.as_str())
                .or_else(|| stored.get(model.trim()))
                .cloned()
                .unwrap_or_else(|| json!({}));
            apply_gen(s, &src);
        } else if prev_scope == "model" {
            let saved = snap.get_untracked().unwrap_or(Value::Null);
            if saved.is_object() {
                apply_gen(s, &saved);
            }
        }
        if prev_scope != scope {
            prev.set(scope);
        }
    });
}

fn apply_gen(s: Settings, src: &Value) {
    s.gen_effort.set_if_changed(logic::form_effort(&as_text(src, "reasoning_effort")));
    s.gen_think.set_if_changed(as_token(src, "thinking_budget_tokens"));
    s.gen_out.set_if_changed(as_token(src, "max_output_tokens"));
    s.gen_ctx.set_if_changed(as_token(src, "context_window_tokens"));
}

fn as_text(v: &Value, key: &str) -> String {
    match v.get(key) {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Number(n)) => n.to_string(),
        _ => String::new(),
    }
}

fn as_token(v: &Value, key: &str) -> String {
    match v.get(key) {
        Some(Value::String(s)) => s.clone(),
        Some(Value::Number(n)) => logic::positive_token_text(number_i64(n)),
        _ => String::new(),
    }
}

fn number_i64(n: &Number) -> Option<i64> {
    n.as_i64().or_else(|| n.as_f64().map(|f| f as i64))
}

fn generation(ui: &Ui, s: Settings) -> El {
    let efforts = vec![
        ("".into(), tx("settings-provider-default").into()),
        ("none".into(), tx("settings-none").into()),
        ("minimal".into(), tx("settings-minimal").into()),
        ("low".into(), tx("settings-low").into()),
        ("medium".into(), tx("font-md").into()),
        ("high".into(), tx("settings-high").into()),
        ("xhigh".into(), tx("settings-extra-high").into()),
    ];
    let invalid = move || generation_invalid(s);
    form::stack(ui)
        .child(bits::choice(ui, tx("settings-scope"), &[("all", tx("settings-all-models")), ("model", tx("settings-this-model"))], s.gen_scope))
        .child(w::text(ui, move || {
            let model = s.model.get();
            if model.trim().is_empty() {
                tx("settings-this-model-none-selected").into()
            } else {
                txf("settings-this-model-2", &[("model", model.to_string().into())])
            }
        }).variant("small"))
        .child(bits::picker(ui, tx("settings-reasoning-effort"), &efforts, s.gen_effort))
        .child(form::hint(
            ui,
            tx("settings-sent-as-reasoning-effort-openai-reasoning"),
        ))
        .child(bits::field(ui, tx("settings-thinking-budget-tokens"), s.gen_think, tx("settings-provider-default")))
        .child(token_hint(ui, "thinking_budget_tokens", s.gen_think, tx("settings-claude-models-with-budget-thinking-and")))
        .child(bits::field(ui, tx("settings-max-output-tokens"), s.gen_out, tx("settings-provider-default")))
        .child(token_hint(ui, "max_output_tokens", s.gen_out, tx("settings-ceiling-for-one-model-reply")))
        .child(bits::field(ui, tx("settings-context-window-tokens"), s.gen_ctx, tx("settings-provider-default")))
        .child(token_hint(
            ui,
            "context_window_tokens",
            s.gen_ctx,
            tx("settings-how-much-history-is-kept-before"),
        ))
        .child(form::hint(ui, tx("settings-this-button-saves-reasoning-and-context")))
        .child(
            w::button(ui, move || -> String { if s.saving.get() { tx("settings-saving").into() } else { tx("settings-save-reasoning-and-context").into() } }, move || {
                save_generation(s);
            })
            .variant("primary")
            .disabled(move || s.saving.get() || invalid()),
        )
}

fn token_hint(ui: &Ui, key: &'static str, value: Signal<String>, fallback: String) -> El {
    w::text(ui, move || logic::token_error(key, &value.get()).unwrap_or_else(|| fallback.clone())).variant("small")
}

fn generation_invalid(s: Settings) -> bool {
    logic::token_error("thinking_budget_tokens", &s.gen_think.get()).is_some()
        || logic::token_error("max_output_tokens", &s.gen_out.get()).is_some()
        || logic::token_error("context_window_tokens", &s.gen_ctx.get()).is_some()
        || (s.gen_scope.get() == "model" && logic::model_key(&s.provider.get(), &s.model.get()).is_empty())
}

fn save_generation(s: Settings) {
    if s.saving.get() || generation_invalid(s) {
        return;
    }
    if s.preview {
        s.banner.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    let scope = s.gen_scope.get();
    let provider = s.provider.get();
    let model = s.model.get();
    let patch = logic::generation_patch(&scope, &provider, &model, &s.gen_effort.get(), &s.gen_think.get(), &s.gen_out.get(), &s.gen_ctx.get());
    if patch.as_object().is_none_or(|m| m.is_empty()) {
        s.banner.set(tx("settings-choose-a-model-before-saving-limits").into());
        return;
    }
    if scope == "model" {
        remember_model_gen(s, &patch);
    }
    s.put_patch(patch);
}

fn remember_model_gen(s: Settings, patch: &Value) {
    let Some(values) = patch.get("model_settings").and_then(|m| m.as_object()).and_then(|m| m.values().next()).cloned() else {
        return;
    };
    let key = logic::model_key(&s.provider.get(), &s.model.get());
    if key.is_empty() {
        return;
    }
    let mut stored = s.model_settings.get();
    if !stored.is_object() {
        stored = json!({});
    }
    stored[key.as_str()] = values;
    s.model_settings.set(stored);
}

fn always_ready(ui: &Ui, s: Settings) -> El {
    let copy = tray_copy();
    form::block(ui, s, "always-ready", move |ui, s| {
        let col = form::stack(ui);
        #[cfg(not(target_os = "linux"))]
        let col = col.child(form::toggle(ui, copy.launch_label.clone(), copy.launch_hint.clone(), s.launch_at_login));
        col.child(form::toggle(ui, copy.start_label.clone(), copy.start_hint.clone(), s.start_in_tray))
            .child(close_choice(ui, copy.close_label.clone(), copy.close_hint.clone()))
            .child(form::toggle(
                ui,
                tx("settings-don-t-warn-when-quitting-server"),
                tx("settings-opt-in-only-quit-fully-stops"),
                s.skip_quit_warn,
            ))
    })
}

#[allow(dead_code)]
struct TrayCopy {
    launch_label: String,
    launch_hint: String,
    start_label: String,
    start_hint: String,
    close_label: String,
    close_hint: String,
}

fn tray_copy() -> TrayCopy {
    #[cfg(target_os = "linux")]
    {
        return TrayCopy {
            launch_label: String::new(),
            launch_hint: String::new(),
            start_label: tx("settings-start-minimized"),
            start_hint: tx("settings-off-window-opens-normally-recommended-on"),
            close_label: tx("settings-close-window-minimizes-to-the-taskbar"),
            close_hint: tx("settings-on-default-keeps-remedy-running-and"),
        };
    }
    #[cfg(target_os = "macos")]
    {
        return TrayCopy {
            launch_label: tx("settings-start-at-login"),
            launch_hint: tx("settings-writes-a-launch-agent-in-your"),
            start_label: tx("settings-start-hidden-in-the-menu-bar"),
            start_hint: tx("settings-off-window-opens-normally-recommended-on-2"),
            close_label: tx("settings-close-window-hides-to-the-menu"),
            close_hint: tx("settings-on-default-hides-remedy-to-the"),
        };
    }
    #[cfg(not(any(target_os = "linux", target_os = "macos")))]
    {
        TrayCopy {
            launch_label: tx("settings-start-with-windows"),
            launch_hint: tx("settings-uses-the-windows-startup-folder-settings"),
            start_label: tx("settings-start-hidden-in-tray"),
            start_hint: tx("settings-off-window-opens-normally-recommended-on-3"),
            close_label: tx("settings-close-window-hides-to-tray"),
            close_hint: tx("settings-on-default-alt-f4-hides-remedy"),
        }
    }
}

fn close_choice(ui: &Ui, title: impl AsRef<str>, hint: impl AsRef<str>) -> El {
    let start = crate::prefs::DesktopPrefs::load().close_to_tray;
    let on = Signal::new(start);
    let mut last = start;
    Effect::new(move || {
        let now = on.get();
        if now != last {
            last = now;
            crate::chrome::set_close_to_tray_live(now);
        }
    });
    form::stack(ui)
        .child(w::switch(ui, title.as_ref().to_string(), on))
        .child(form::hint(ui, hint.as_ref().to_string()))
}

fn tool_process(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "tool-process", move |ui, s| {
        form::stack(ui)
            .child(form::hint(
                ui,
                tx("settings-how-much-process-detail-to-show"),
            ))
            .child(bits::choice(ui, tx("settings-process-detail"), &[("off", tx("bar-process-min")), ("medium", tx("bar-process-med")), ("full", tx("bar-approval-full"))], s.tool_process))
            .child(w::text(ui, move || tool_hint(&s.tool_process.get()).to_string()).variant("small"))
    })
}

fn tool_hint(id: &str) -> String {
    match id {
        "medium" => tx("settings-grouped-runs-path-command-line-expand"),
        "full" => tx("settings-every-step-with-full-args-and"),
        _ => tx("settings-compact-chips-and-counts-no-duplicate"),
    }
}


fn updates_panel(ui: &Ui, _s: Settings) -> El {
    let notes = crate::update::last_notes_signal();
    let channel = crate::update::channel_signal();
    let picker = bits::picker(
        ui,
        tx("settings-update-channel"),
        &[
            ("stable".into(), tx("settings-stable").into()),
            ("preview".into(), tx("settings-preview").into()),
        ],
        channel,
    );
    let last = Signal::new(crate::update::channel());
    let picker2 = picker.clone();
    let picker = picker.bind(move || {
        let v = crate::update::channel_signal().get();
        if last.get() != v {
            last.set(v.clone());
            crate::update::set_channel(&v);
        }
        let _ = &picker2;
    });
    let previous = crate::update::previous_version();
    let rollback = if let Some(ver) = previous.clone() {
        form::action(ui, &txf("settings-restore", &[("ver", ver.to_string().into())]), "quiet", || {
            crate::update::press_rollback();
        })
    } else {
        form::hint(ui, tx("settings-no-previous-build-is-kept-on"))
    };
    let ready = crate::update::ready_signal().try_get().unwrap_or_default();
    let restart = if ready.is_empty() {
        form::hint(ui, tx("settings-updates-download-quietly-restart-appears-here"))
    } else {
        form::action(ui, &txf("settings-restart-to-install", &[("ready", ready.to_string().into())]), "primary", || {
            crate::update::press_apply();
        })
    };
    form::stack(ui)
        .child(form::label(ui, tx("settings-updates")))
        .child(w::text(ui, move || {
            let n = notes.get();
            if n.trim().is_empty() {
                tx("settings-no-update-notes-yet").into()
            } else {
                n
            }
        }).variant("small"))
        .child(picker)
        .child(form::hint(
            ui,
            tx("settings-preview-uses-the-same-signed-feed"),
        ))
        .child(rollback)
        .child(restart)
}

fn advanced(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "advanced", move |ui, s| {
        let knobs = bits::rebuild_on(
            ui,
            move || {
                let _ = s.advanced_schema.get();
            },
            move |ui| knob_groups(ui, s),
        );
        let learning = form::stack(ui)
            .child(form::toggle(ui, tx("settings-allow-skill-creation-learning-loop"), "", s.allow_skills))
            .child(form::label(ui, tx("settings-skills-in-the-active-catalog")))
            .child(w::slider(ui, tx("settings-skills-active-budget"), s.skills_budget, 10.0, 500.0, 1.0))
            .child(w::text(ui, move || txf("settings-skills", &[("v0", format!("{:.0}", s.skills_budget.get()).into())])).variant("small"));
        let tone = form::toggle(ui, tx("settings-sarcasm"), tx("settings-dry-humour-when-it-fits-never"), s.sarcasm);
        let ledger = form::stack(ui)
            .child(form::toggle(ui, tx("settings-share-claims-to-the-public-claimidx"), "", s.claimidx))
            .child(form::hint(
                ui,
                tx("settings-off-by-default-claims-stay-on"),
            ));
        form::stack(ui)
            .child(updates_panel(ui, s))
            .child(form::hint(
                ui,
                tx("settings-each-group-has-a-default-you"),
            ))
            .child(fold(ui, tx("settings-learning"), learning))
            .child(fold(ui, tx("settings-tone"), tone))
            .child(fold(ui, tx("settings-ledger"), ledger))
            .child(knobs)
    })
}

fn knob_groups(ui: &Ui, s: Settings) -> El {
    let specs = parse_schema(&s.advanced_schema.get());
    if specs.is_empty() {
        return form::hint(
            ui,
            tx("settings-organism-and-token-budget-knobs-also"),
        );
    }
    let mut names: Vec<String> = Vec::new();
    let mut buckets: Vec<Vec<Spec>> = Vec::new();
    for spec in specs {
        if names.last().map(|n| n != &spec.group).unwrap_or(true) {
            names.push(spec.group.clone());
            buckets.push(Vec::new());
        }
        buckets.last_mut().unwrap().push(spec);
    }
    let mut col = form::stack(ui);
    for (name, rows) in names.into_iter().zip(buckets) {
        let mut body = form::stack(ui);
        for spec in rows {
            body = body.child(knob_row(ui, s, spec));
        }
        col = col.child(fold(ui, name, body));
    }
    col
}

/// One advanced topic: a heading that opens on a click. The page is a short
/// list of headings until a topic is wanted, instead of every control at once.
fn fold(ui: &Ui, title: impl Into<String>, body: El) -> El {
    use remedy_ui::a11y::{Action, Role, Semantics};
    let open = Signal::new(false);
    let title = title.into();
    let colors = ui.theme().colors.clone();
    let unit = ui.theme().spacing.unit;
    let mark = w::text(ui, "")
        .text(move || if open.get() { "-".to_string() } else { "+".to_string() })
        .style(tokens::section_kicker(&colors))
        .layout(move |l| {
            l.width = Length::Px(unit * 3.0);
            l.shrink = 0.0;
        });
    let label = title.clone();
    let head = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(mark)
        .child(w::text(ui, title).style(tokens::section_kicker(&colors)).layout(|l| {
            l.grow = 1.0;
            l.min_width = Length::Px(0.0);
        }))
        .on_click(move || open.update(|v| *v = !*v))
        .semantics(move || {
            let state = if open.get() { "open" } else { "closed" };
            Semantics::new(Role::Button).label(txf("settings-text", &[("label", label.to_string().into()), ("state", state.to_string().into())])).action(Action::Click)
        });
    w::column(ui)
        .gap(tokens::space() * 2.0)
        .padding(remedy_ui::core::Insets::all(tokens::space() * 3.0))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .style(tokens::raised_surface(&colors))
        .child(head)
        .child(bits::visible_when(body, move || open.get()))
}

struct Spec {
    key: String,
    kind: String,
    default_bool: bool,
    default_num: f64,
    min: Option<f64>,
    max: Option<f64>,
    unit: String,
    group: String,
    help: String,
}

fn parse_schema(v: &Value) -> Vec<Spec> {
    let Some(rows) = v.as_array() else { return Vec::new() };
    rows.iter().filter_map(parse_knob).collect()
}

fn parse_knob(row: &Value) -> Option<Spec> {
    let key = row.get("key").and_then(|v| v.as_str()).unwrap_or("").trim().to_string();
    if key.is_empty() {
        return None;
    }
    let raw_kind = row.get("kind").and_then(|v| v.as_str()).unwrap_or("float");
    let kind = match raw_kind {
        "bool" | "boolean" => "bool",
        "int" | "integer" => "int",
        _ => "float",
    };
    let default = row.get("default");
    let default_bool = default.and_then(|v| v.as_bool()).unwrap_or(false);
    let default_num = default.and_then(|v| v.as_f64()).unwrap_or(0.0);
    let group = row.get("group").and_then(|v| v.as_str()).unwrap_or("").trim().to_string();
    Some(Spec {
        key,
        kind: kind.to_string(),
        default_bool,
        default_num,
        min: row.get("min").and_then(|v| v.as_f64()),
        max: row.get("max").and_then(|v| v.as_f64()),
        unit: row.get("unit").and_then(|v| v.as_str()).unwrap_or("").to_string(),
        group: if group.is_empty() { tx("settings-other").into() } else { group },
        help: row.get("help").and_then(|v| v.as_str()).unwrap_or("").to_string(),
    })
}

fn knob_row(ui: &Ui, s: Settings, spec: Spec) -> El {
    let title = spec.key.replace('_', " ");
    let title = if spec.unit.is_empty() { title } else { txf("settings-text-2", &[("title", title.to_string().into()), ("v1", spec.unit.to_string().into())]) };
    if spec.kind == "bool" {
        let on = Signal::new(s.advanced.get().get(&spec.key).and_then(|v| v.as_bool()).unwrap_or(spec.default_bool));
        bind_bool(s, spec.key.clone(), on);
        let mut col = form::stack(ui).child(form::toggle(ui, &title, "", on));
        if !spec.help.is_empty() {
            col = col.child(form::hint(ui, spec.help));
        }
        return col;
    }
    let current = s.advanced.get().get(&spec.key).and_then(|v| v.as_f64()).unwrap_or(spec.default_num);
    if let (Some(min), Some(max)) = (spec.min, spec.max) {
        if max > min {
            let n = Signal::new(current.clamp(min, max));
            let step = if spec.kind == "int" { 1.0 } else { ((max - min) / 100.0).max(0.01) };
            bind_num(s, spec.key.clone(), spec.kind.clone(), n);
            let mut col = form::stack(ui)
                .child(form::label(ui, &title))
                .child(w::slider(ui, title.clone(), n, min, max, step));
            if !spec.help.is_empty() {
                col = col.child(form::hint(ui, spec.help));
            }
            return col;
        }
    }
    let text = Signal::new(format_num(current, &spec.kind));
    bind_text_num(s, spec.key.clone(), spec.kind.clone(), text);
    let mut col = form::stack(ui).child(bits::field(ui, &title, text, ""));
    if !spec.help.is_empty() {
        col = col.child(form::hint(ui, spec.help));
    }
    col
}

fn format_num(n: f64, kind: &str) -> String {
    if kind == "int" { format!("{}", n.round() as i64) } else { format!("{n}") }
}

fn bind_bool(s: Settings, key: String, on: Signal<bool>) {
    let key_write = key.clone();
    Effect::new(move || {
        let want = on.get();
        let adv = s.advanced.get_untracked().unwrap_or_else(|_| json!({}));
        if adv.get(&key_write).and_then(|v| v.as_bool()) == Some(want) {
            return;
        }
        write_advanced(s, &key_write, json!(want));
    });
    Effect::new(move || {
        let adv = s.advanced.get();
        if let Some(v) = adv.get(&key).and_then(|v| v.as_bool()) {
            on.set_if_changed(v);
        }
    });
}

fn bind_num(s: Settings, key: String, kind: String, n: Signal<f64>) {
    let key_write = key.clone();
    Effect::new(move || {
        let want = n.get();
        let adv = s.advanced.get_untracked().unwrap_or_else(|_| json!({}));
        if adv.get(&key_write).and_then(|v| v.as_f64()).is_some_and(|cur| (cur - want).abs() < 1e-6) {
            return;
        }
        write_advanced(s, &key_write, num_value(&kind, want));
    });
    Effect::new(move || {
        let adv = s.advanced.get();
        if let Some(v) = adv.get(&key).and_then(|v| v.as_f64()) {
            let cur = n.get_untracked().unwrap_or(v);
            if (cur - v).abs() >= 1e-6 {
                n.set(v);
            }
        }
    });
}

fn bind_text_num(s: Settings, key: String, kind: String, text: Signal<String>) {
    let mut armed = false;
    Effect::new(move || {
        let raw = text.get();
        if !armed {
            armed = true;
            return;
        }
        let Ok(n) = raw.trim().parse::<f64>() else { return };
        let adv = s.advanced.get_untracked().unwrap_or_else(|_| json!({}));
        if adv.get(&key).and_then(|v| v.as_f64()).is_some_and(|cur| (cur - n).abs() < 1e-6) {
            return;
        }
        write_advanced(s, &key, num_value(&kind, n));
    });
}

fn num_value(kind: &str, n: f64) -> Value {
    if kind == "int" { json!(n.round() as i64) } else { json!((n * 1000.0).round() / 1000.0) }
}

fn write_advanced(s: Settings, key: &str, val: Value) {
    let mut adv = s.advanced.get_untracked().unwrap_or_else(|_| json!({}));
    if !adv.is_object() {
        adv = json!({});
    }
    adv[key] = val;
    s.advanced.set(adv);
}

fn license(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "license", move |ui, s| {
        form::stack(ui)
            .child(w::text(ui, tx("settings-apache-license-2-0-free-to")).variant("strong"))
            .child(form::hint(
                ui,
                "Copyright (c) 2025–2026 Ahmi Darrow. Full terms are below and in the repo LICENSE. You are responsible for how you use Remedy, including sites and accounts you point it at.",
            ))
            .child(form::foldout(ui, tx("settings-license-text"), move |ui| legal(ui, s.license_all, logic::license_text())))
            .child(w::link(ui, tx("settings-open-security-data-includes-bootstrap-power"), || {
                bits::open_help_topic("04-security-and-data");
            }))
            .child(form::foldout(ui, tx("settings-third-party-notices"), move |ui| legal(ui, s.notices_all, logic::third_party_text())))
    })
}

fn legal(ui: &Ui, all: Signal<bool>, full: &'static str) -> El {
    const PREVIEW_LINES: usize = 80;
    let total = full.lines().count();
    let head = logic::first_lines(full, PREVIEW_LINES);
    let body = show(ui, move || all.get(), {
        let ui = ui.clone();
        move || legal_pre(&ui, full)
    })
    .fallback({
        let ui = ui.clone();
        let head = head;
        move || legal_pre(&ui, &head)
    })
    .el();
    let more = show(ui, move || !all.get() && total > PREVIEW_LINES, {
        let ui = ui.clone();
        move || w::button(&ui, txf("settings-show-all-lines", &[("total", total.to_string().into())]), move || all.set(true)).variant("quiet")
    })
    .el();
    form::stack(ui).child(body).child(more)
}

fn legal_pre(ui: &Ui, text: &str) -> El {
    w::scroll(ui)
        .child(w::text(ui, text.to_string()).variant("code").data_text().selectable(true))
        .layout(|l| {
            l.max_height = Length::Px(280.0);
            l.grow = 0.0;
            l.width = Length::Percent(1.0);
        })
}

fn help(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "help", move |ui, _s| {
        let shortcuts = form::foldout(ui, tx("settings-keyboard-shortcuts"), |ui| {
            let mut keys = form::stack(ui);
            for (chord, _scope, action) in logic::HOTKEYS {
                keys = keys.child(
                    w::row(ui)
                        .justify(remedy_ui::layout::Justify::SpaceBetween)
                        .gap(form::gap(ui))
                        .fill_width()
                        .child(w::text(ui, *chord).variant("code"))
                        .child(w::text(ui, tx_or(action)).variant("small")),
                );
            }
            keys
        });
        form::stack(ui)
            .child(form::hint(ui, tx("settings-enter-sends-shift-enter-new-line")))
            .child(form::action(ui, tx("settings-open-help"), "primary", || bits::open_help_topic(crate::help_view::default_id())))
            .child(help_links(ui))
            .child(shortcuts)
            .child(form::hint(
                ui,
                tx("settings-connect-a-provider-above-to-chat"),
            ))
    })
}

fn help_links(ui: &Ui) -> El {
    let pages = [
        ("02-first-run", tx("settings-setup")),
        ("03-providers-and-auth", tx("diag-providers")),
        ("14-visual-decoder", tx("diag-vision")),
        ("09-troubleshooting", tx("settings-troubleshoot")),
        ("13-whats-new", tx("about-whatsNew")),
    ];
    // Wrap so topic labels stay on-screen in a narrow settings column.
    let mut row = w::wrap(ui).gap(form::gap(ui)).layout(|l| {
        l.width = remedy_ui::layout::Length::Percent(1.0);
        l.min_width = remedy_ui::layout::Length::Px(0.0);
    });
    for (id, label) in pages {
        row = row.child(form::action(ui, label, "quiet", move || bits::open_help_topic(id)));
    }
    row
}

fn about(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "about", move |ui, s| {
        let offer = crate::update::offer_signal();
        let note = crate::update::note_signal();
        let update = show(
            ui,
            move || !offer.get().is_empty(),
            {
                let ui = ui.clone();
                move || {
                    if crate::update::can_install_in_app() {
                        form::action(&ui, tx("settings-update-relaunch"), "primary", crate::update::press_install)
                    } else {
                        form::action(&ui, tx("settings-open-releases"), "quiet", || {
                            bits::open_http("https://github.com/AhmiDarrow/RemedyAI/releases/latest");
                        })
                    }
                }
            },
        )
        .el();
        form::stack(ui)
            .child(crate::logo::empty_mark(ui))
            .child(form::hint(
                ui,
                tx("settings-personal-ai-partner-on-this-machine"),
            ))
            .child(form::notice(ui, "ok", tx("about-creator")))
            .child(w::text(ui, move || txf("settings-version", &[("v0", s.version.get().to_string().into())])).variant("small"))
            .child(w::text(ui, "Config  ~/.remedy/config.toml").variant("code"))
            .child(form::action(ui, tx("settings-switch-to-webui"), "quiet", move || {
                let url = format!("{}/", runtime::origin().trim_end_matches('/'));
                bits::open_http(&url);
                s.banner.set(tx("settings-opened-the-local-webui-show-remedy").into());
            }))
            .child(form::hint(ui, tx("settings-opens-the-local-webui-in-your")))
            .child(
                w::button(ui, tx("settings-check-for-updates"), crate::update::press_check)
                    .variant("quiet")
                    .disabled(move || s.preview),
            )
            .child(w::text(ui, move || note.get()).variant("small"))
            .child(update)
            .child(form::action(ui, tx("settings-report-an-issue-on-github"), "quiet", move || bits::open_http(&issue_url(&s.version.get()))))
            .child(w::link(ui, "github.com/AhmiDarrow/RemedyAI/issues", || {
                bits::open_http("https://github.com/AhmiDarrow/RemedyAI/issues");
            }))
    })
}

fn issue_url(version: &str) -> String {
    let ver = version.trim().trim_start_matches('v');
    let title = query_encode(&format!("[Desktop v{ver}] "));
    let body = query_encode(&format!(
        "## What happened\n\n(Describe the issue…)\n\n## Steps to reproduce\n\n1. \n\n## Expected vs actual\n\n\n## Environment\n\n- Remedy Desktop: v{ver}\n"
    ));
    format!("https://github.com/AhmiDarrow/RemedyAI/issues/new?title={title}&body={body}&labels=bug")
}

fn query_encode(s: &str) -> String {
    let mut out = String::new();
    for b in s.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => out.push(b as char),
            _ => out.push_str(&format!("%{b:02X}")),
        }
    }
    out
}
