//! General: you and the agent, voice, workspace, appearance.

use remedy_ui::reactive::{Effect, Signal};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};
use serde_json::json;

use super::bits;
use super::form;
use super::logic;
use super::state::Settings;
use crate::settings::bits::{tx, txf, tx_or};

pub fn sections(ui: &Ui, s: Settings) -> El {
    form::stack(ui)
        .child(you_agent(ui, s))
        .child(voice(ui, s))
        .child(workspace(ui, s))
        .child(theme(ui, s))
}

fn you_agent(ui: &Ui, s: Settings) -> El {
    let mut armed = false;
    Effect::new(move || {
        let lang = s.ui_language.get();
        if !armed {
            armed = true;
            return;
        }
        if s.preview {
            return;
        }
        let lang = if lang.trim().is_empty() { "auto".into() } else { lang };
        super::http::put_settings(s, json!({ "ui_language": lang }), move |out| {
            s.report(out, tx("settings-language-saved"));
        });
    });
    let help = form::hint(ui, tx("settings-help-articles-stay-in-english"));
    let help = bits::visible_when(help, move || s.mode.get() == "advanced" || logic::searching(&s.search.get()));
    let persona_hint = w::text(ui, move || persona_hint(&s.persona.get()).to_string()).variant("small");
    form::block(ui, s, "you-agent", move |ui, s| {
        let langs = s.ui_languages.get();
        form::stack(ui)
            .child(bits::picker(ui, tx("settings-language"), &langs, s.ui_language))
            .child(form::hint(ui, tx("settings-menus-follow-this-language-auto-uses")))
            .child(help.clone())
            .child(bits::field(ui, tx("settings-your-name"), s.user_name, "Ada"))
            .child(bits::field(ui, tx("settings-partner-name"), s.agent_name, "Remedy"))
            .child(bits::choice(
                ui,
                tx("settings-partner"),
                &[("female", tx("settings-female")), ("male", tx("settings-male")), ("neutral", tx("settings-neutral"))],
                s.agent_gender,
            ))
            .child(bits::picker(
                ui,
                tx("settings-communication-style"),
                &[
                    ("balanced".into(), tx("settings-balanced").into()),
                    ("warm".into(), tx("settings-warm").into()),
                    ("candid".into(), tx("settings-candid").into()),
                    ("efficient".into(), tx("settings-efficient").into()),
                    ("detailed".into(), tx("settings-detailed").into()),
                    ("playful".into(), tx("settings-playful").into()),
                ],
                s.persona,
            ))
            .child(persona_hint.clone())
            .child(bits::choice(
                ui,
                tx("settings-while-she-works"),
                &[("steps", tx("settings-regular-updates")), ("key", tx("settings-key-moments")), ("end", tx("settings-mostly-at-the-end"))],
                s.work_updates,
            ))
            .child(form::hint(
                ui,
                tx("settings-regular-updates-share-findings-as-work"),
            ))
    })
}

fn persona_hint(id: &str) -> String {
    match id {
        "warm" => tx("settings-an-encouraging-friend-patient-notices-your"),
        "candid" => tx("settings-tells-it-straight-names-weak-spots"),
        "efficient" => tx("settings-a-sharp-peer-on-a-deadline"),
        "detailed" => tx("settings-walks-you-through-it-context-options"),
        "playful" => tx("settings-casual-and-warm-with-light-humour"),
        _ => tx("settings-a-trusted-colleague-warm-plain-and"),
    }
}

fn voice(ui: &Ui, s: Settings) -> El {
    bits::when_open(s, "voice");
    form::block(ui, s, "voice", move |ui, s| {
        let speak = Signal::new(voice_bool(&s.voice.get(), "settings", "speak_replies"));
        let stt_on = Signal::new(voice_bool(&s.voice.get(), "stt", "enabled"));
        Effect::new(move || {
            let v = s.voice.get();
            speak.set_if_changed(voice_bool(&v, "settings", "speak_replies"));
            stt_on.set_if_changed(voice_bool(&v, "stt", "enabled"));
        });
        Effect::new(move || {
            let on = speak.get();
            if s.preview {
                return;
            }
            let server = voice_bool(&s.voice.get_untracked().unwrap_or(serde_json::Value::Null), "settings", "speak_replies");
            if on == server {
                return;
            }
            crate::depth::note_speak_replies(on);
            bits::ask(s, "POST", "voice/settings", Some(json!({ "speak_replies": on })), tx("settings-voice-updated"));
        });
        Effect::new(move || {
            let on = stt_on.get();
            if s.preview {
                return;
            }
            let server = voice_bool(&s.voice.get_untracked().unwrap_or(serde_json::Value::Null), "stt", "enabled");
            if on == server {
                return;
            }
            bits::ask(s, "POST", "voice/settings", Some(json!({ "stt_enabled": on })), tx("settings-hearing-updated"));
        });
        let status = w::text(ui, move || voice_status_line(&s.voice.get())).variant("small");
        let advanced = form::stack(ui)
            .child(form::toggle(ui, tx("settings-voice-input"), tx("settings-turn-speech-into-text-on-this"), stt_on))
            .child(form::action(ui, tx("settings-download-hearing"), "quiet", move || {
                bits::ask(s, "POST", "voice/install", Some(json!({ "component": "stt" })), tx("settings-hearing-download-started"));
            }));
        let advanced = bits::visible_when(advanced, move || s.mode.get() == "advanced" || logic::searching(&s.search.get()));
        form::stack(ui)
            .child(status)
            .child(form::toggle(
                ui,
                tx("settings-speak-replies-aloud"),
                tx("settings-speech-is-generated-on-this-computer"),
                speak,
            ))
            .child(form::action(ui, tx("settings-download-remedy-s-voice"), "primary", move || {
                bits::ask(s, "POST", "voice/install", Some(json!({ "component": "all" })), tx("settings-voice-download-started"));
            }))
            .child(advanced)
    })
}

fn voice_bool(v: &serde_json::Value, group: &str, key: &str) -> bool {
    v.get(group).and_then(|g| g.get(key)).and_then(|x| x.as_bool()).unwrap_or(false)
}

fn voice_status_line(v: &serde_json::Value) -> String {
    if v.is_null() {
        return tx("settings-voice-status-loads-when-this-section").into();
    }
    let tts = v.get("tts").and_then(|t| t.get("installed")).and_then(|x| x.as_bool()).unwrap_or(false);
    let stt = v.get("stt").and_then(|t| t.get("installed")).and_then(|x| x.as_bool()).unwrap_or(false);
    if tts {
        tx("settings-remedy-s-voice-is-ready-on").into()
    } else if stt {
        tx("settings-hearing-is-installed-remedy-s-speaking").into()
    } else {
        tx("settings-remedy-s-voice-is-not-on").into()
    }
}

fn workspace(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "workspace", move |ui, s| {
        let path = w::row(ui)
            .align(remedy_ui::layout::Align::Center)
            .gap(form::gap(ui))
            .fill_width()
            .child(form::bound_line(ui, tx("project-path"), s.project_path, r"C:\Users\You\Projects\MyApp").grow(1.0))
            .child(form::action(ui, tx("settings-browse"), "quiet", move || bits::browse_folder(s)));
        form::stack(ui)
            .child(form::label(ui, tx("settings-default-project")))
            .child(path)
            .child(form::hint(ui, tx("settings-tools-and-files-use-this-folder")))
            .child(bits::field(ui, tx("settings-browser-homepage"), s.browser_home, logic::DEFAULT_BROWSER_HOME))
            .child(form::hint(ui, tx("settings-in-app-browser-home-blank-becomes")))
            .child(form::toggle(
                ui,
                tx("settings-browser-privacy-shield"),
                tx("settings-saves-the-preference-on-this-computer"),
                s.privacy_shield,
            ))
            .child(form::action(ui, tx("settings-update-lists"), "quiet", move || {
                s.banner.set(tx("settings-filter-lists-are-not-downloaded-by").into());
            }))
    })
}

fn theme(ui: &Ui, s: Settings) -> El {
    form::block(ui, s, "theme", move |ui, s| {
        let palettes = form::flow(ui, tx("settings-theme-palettes"), tx("settings-choose-a-color-palette"), true, move |ui| {
            let mut rows = form::stack(ui);
            for item in logic::theme_menu() {
                let id = item.id;
                let id_mark = id.clone();
                let id_accessible = id.clone();
                let id_key = id.clone();
                let title = item.name.clone();
                let bg = form::parse_hex(&item.bg).unwrap_or(remedy_ui::core::Color::BLACK);
                let accent = form::parse_hex(&item.accent).unwrap_or(remedy_ui::core::Color::WHITE);
                let split = item.split_bg.as_deref().and_then(form::parse_hex);
                let mark = w::text(ui, move || if s.theme_id.get() == id_mark { "✓".into() } else { String::new() });
                let row = w::row(ui)
                    .align(remedy_ui::layout::Align::Center)
                    .gap(form::gap(ui))
                    .fill_width()
                    .child(form::swatch(ui, bg, accent, split))
                    .child(w::text(ui, item.name).grow(1.0))
                    .child(mark)
                    .focusable(true)
                    .semantics(move || {
                        remedy_ui::a11y::Semantics::new(remedy_ui::a11y::Role::Button)
                            .label(title.clone())
                            .selected(s.theme_id.get() == id_accessible)
                            .action(remedy_ui::a11y::Action::Click)
                    })
                    .on_key(move |event| {
                        if event.pressed
                            && matches!(event.key, remedy_ui::input::Key::Enter | remedy_ui::input::Key::Space)
                        {
                            s.theme_id.set_if_changed(id_key.clone());
                            return true;
                        }
                        false
                    })
                    .on_click(move || s.theme_id.set(id.clone()));
                rows = rows.child(row);
            }
            rows
        });
        let fonts = form::flow(ui, tx("settings-fonts-and-accent"), tx("settings-choose-fonts-for-reading-headings-and"), true, move |ui| fonts(ui, s));
        form::stack(ui)
            .child(form::label(ui, tx("settings-color-palette")))
            .child(form::hint(ui, tx("settings-forest-is-the-remedy-default-colorblind")))
            .child(palettes)
            .child(bits::choice(ui, tx("settings-workspace-theme"), &[
                ("workbench", tx("settings-workbench")), ("open", tx("settings-open-canvas")), ("notebook", tx("settings-notebook")),
            ], s.workspace_style))
            .child(form::hint(ui, move || match s.workspace_style.get().as_str() {
                "open" => tx("settings-open-canvas-uses-flush-panes-slim"),
                "notebook" => tx("settings-notebook-uses-inset-pages-rounded-panels"),
                _ => tx("settings-workbench-uses-square-controls-framed-panes"),
            }.to_owned()))
            .child(bits::choice(ui, tx("settings-density"), &[("cozy", tx("settings-cozy")), ("compact", tx("settings-compact"))], s.density))
            .child(form::hint(ui, tx("settings-compact-fits-more-messages-and-session")))
            .child(bits::choice(ui, tx("settings-message-style"), &[
                ("square", tx("settings-square-cards")), ("rounded", tx("settings-rounded-bubbles")), ("plain", tx("settings-plain-text")),
            ], s.message_style))
            .child(form::hint(ui, tx("settings-square-cards-use-filled-panels-with")))
            .child(bits::choice(ui, tx("settings-text-edges"), &[("system", tx("settings-system")), ("smooth", tx("settings-smooth"))], s.text_edges))
            .child(form::hint(ui, tx("settings-system-uses-windows-cleartype-when-it")))
            .child(drawing(ui))
            .child(bits::choice(
                ui,
                tx("settings-font"),
                &[("sm", tx("font-sm")), ("md", tx("font-md")), ("lg", tx("font-lg")), ("xl", tx("font-xl"))],
                s.font_scale,
            ))
            .child(form::hint(ui, tx("settings-ctrl-and-ctrl-change-text-size")))
            .child(form::toggle(ui, tx("settings-reduce-motion"), tx("settings-keep-movement-short-and-still"), s.reduce_motion))
            .child(form::toggle(
                ui,
                tx("settings-remedy-s-presence"),
                tx("settings-a-small-geometric-mark-that-shows"),
                s.show_presence,
            ))
            .child(form::toggle(ui, tx("settings-high-contrast"), tx("settings-stronger-text-and-borders-including-when"), s.high_contrast))
            .child(fonts)
            .child(theme_pack_editor(ui))
    })
}

fn fonts(ui: &Ui, s: Settings) -> El {
    let mut body = form::stack(ui);
    let installed = ui.font_families();
    for (role, title, hint, _) in logic::FONT_ROLES {
        let value = match *role {
            "heading" => s.font_heading,
            "reading" => s.font_reading,
            "accent" => s.font_accent,
            "code" => s.font_code,
            _ => s.font_ui,
        };
        let pairs = logic::font_choices(role, &installed, &value.get());
        body = body
            .child(bits::picker(ui, tx_or(title), &pairs, value))
            .child(form::hint(ui, tx_or(hint)));
    }
    body.child(bits::field(ui, tx("settings-custom-accent"), s.custom_accent, "#3D8F6E"))
        .child(form::hint(ui, tx("settings-leave-blank-to-use-the-palette")))
        .child(form::action(ui, tx("settings-reset-fonts"), "quiet", move || super::prefs::reset_fonts(s)))
}

fn theme_pack_editor(ui: &Ui) -> El {
    let Some(custom) = crate::theme_custom::current() else {
        return form::stack(ui);
    };
    form::flow(ui, tx("settings-theme-packs"), tx("settings-import-a-pack-or-edit-the"), true, move |ui| {
        remedy_ui::customize::theme_editor(ui, &custom)
    })
}


/// What draws the windows. Saved for this computer and used from the next start.
fn drawing(ui: &Ui) -> El {
    let choice = Signal::new(crate::prefs::DesktopPrefs::load().renderer);
    Effect::new(move || {
        let id = choice.get();
        if crate::prefs::DesktopPrefs::load().renderer != id {
            crate::prefs::save_renderer(&id);
        }
    });
    form::stack(ui)
        .child(bits::choice(
            ui,
            tx("settings-drawing"),
            &[("gpu", tx("settings-graphics-card")), ("auto", tx("settings-automatic")), ("cpu", tx("settings-processor"))],
            choice,
        ))
        .child(form::hint(
            ui,
            txf("settings-graphics-card-is-the-fastest-it", &[("v0", crate::prefs::drawing_report().to_string().into())]),
        ))
}
