//! Form pieces shared by every settings section.
//!
//! Labels sit above controls. Hints use the small text style so a 320 px rail
//! still fits 16 px body labels. Sections stay mounted while the panel is open
//! and hide with `hidden`, so a typed API key survives collapsing a section.

use remedy_ui::core::{Color, Insets};
use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::{Effect, Scope, Signal};
use remedy_ui::style::StylePatch;
use remedy_ui::view::IntoProp;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};

use super::logic;
use super::state::{self, Settings};
use crate::settings::bits::{tx};

pub fn gap(ui: &Ui) -> f32 {
    ui.theme().spacing.unit
}

pub fn stack(ui: &Ui) -> El {
    w::column(ui).gap(gap(ui) * 2.0).fill_width()
}

pub fn hint(ui: &Ui, text: impl IntoProp<String>) -> El {
    w::text(ui, text).variant("small")
}

pub fn label(ui: &Ui, text: impl AsRef<str>) -> El {
    w::text(ui, text.as_ref().to_string()).variant("strong")
}

pub fn notice(ui: &Ui, tone: &str, text: impl IntoProp<String>) -> El {
    let colors = ui.theme().colors.clone();
    let tint = match tone {
        "error" => colors.danger,
        "warn" => colors.warn,
        "ok" => colors.ok,
        _ => colors.accent,
    };
    w::text(ui, text)
        .variant(if tone == "error" { "error" } else { "small" })
        .style(
            StylePatch::new()
                .background(colors.card.mix_oklab(tint, 0.18))
                .foreground(colors.text)
                .radius(ui.theme().radii.small)
                .padding(Insets::all(gap(ui) * 1.5)),
        )
}

pub fn bound_line(
    ui: &Ui,
    name: impl Into<String>,
    value: Signal<String>,
    placeholder: impl Into<String>,
) -> El {
    let field = w::text_input(ui, name).placeholder(placeholder);
    let initial = value.get();
    if !initial.is_empty() {
        field.set_value(&initial);
    }
    let watch = field.clone();
    field.observe_text(move || {
        value.set_if_changed(watch.value());
    });
    let sync = field.clone();
    let el = field.el().layout(|l| {
        l.width = Length::Percent(1.0);
        l.min_width = Length::Px(0.0);
        l.shrink = 1.0;
    });
    el.clone().bind(move || {
        let next = value.get();
        if sync.value() != next {
            sync.set_value(&next);
        }
    });
    el
}

pub fn secret_line(ui: &Ui, name: impl AsRef<str>) -> El {
    let field = w::secret_input(ui, name.as_ref()).placeholder(tx("settings-leave-blank-to-keep-the-saved-2"));
    state::store_api_key(field.clone());
    w::row(ui)
        .align(Align::Center)
        .gap(gap(ui))
        .fill_width()
        .child(field.el().grow(1.0))
        .child(w::reveal_toggle(ui, &field))
}

pub fn pick(ui: &Ui, name: impl AsRef<str>, pairs: &[(String, String)], value: Signal<String>) -> El {
    let mut ids: Vec<String> = pairs.iter().map(|(id, _)| id.clone()).collect();
    let mut labels: Vec<String> = pairs.iter().map(|(_, label)| label.clone()).collect();
    if ids.is_empty() {
        ids.push(String::new());
        labels.push("—".into());
    }
    let current = value.get();
    let start = ids.iter().position(|id| id == &current).unwrap_or(0);
    let selected = Signal::new(start);
    let el = w::select(ui, name.as_ref().to_string(), labels, selected);
    let ids_from_index = ids.clone();
    Effect::new(move || {
        let i = selected.get();
        if let Some(id) = ids_from_index.get(i) {
            value.set_if_changed(id.clone());
        }
    });
    let ids_from_value = ids;
    Effect::new(move || {
        let current = value.get();
        let i = ids_from_value
            .iter()
            .position(|id| id == &current)
            .unwrap_or(0);
        selected.set_if_changed(i);
    });
    el
}

pub fn segments(ui: &Ui, name: impl AsRef<str>, pairs: &[(&str, impl AsRef<str>)], value: Signal<String>) -> El {
    let _ = name;
    if pairs.is_empty() {
        return hint(ui, tx("settings-no-choices"));
    }
    let colors = ui.theme().colors.clone();
    let mut row = w::row(ui)
        .align(Align::Center)
        .gap(crate::tokens::space() * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.wrap = true;
        });
    for (id, label) in pairs {
        let id = (*id).to_string();
        let value = value.clone();
        let colors = colors.clone();
        row = row.child(
            w::button(ui, label.as_ref().to_string(), {
                let value = value.clone();
                let id = id.clone();
                move || value.set_if_changed(id.clone())
            })
            .variant("quiet")
            .style(move || crate::tokens::chip(&colors, value.get() == id).weight(550.0)),
        );
    }
    row
}

pub fn toggle(ui: &Ui, title: impl AsRef<str>, description: impl AsRef<str>, value: Signal<bool>) -> El {
    let col = stack(ui);
    let col = col.child(w::switch(ui, title.as_ref().to_string(), value));
    let description = description.as_ref();
    if description.is_empty() {
        col
    } else {
        col.child(hint(ui, description.to_string()))
    }
}

pub fn action(
    ui: &Ui,
    title: impl Into<String>,
    variant: &'static str,
    on_press: impl Fn() + 'static,
) -> El {
    if variant == "primary" {
        w::button(ui, title.into(), on_press)
            .variant("quiet")
            .style(crate::tokens::primary_button(&ui.theme().colors))
    } else {
        w::button(ui, title.into(), on_press).variant(variant)
    }
}

pub fn flow(
    ui: &Ui,
    title: impl AsRef<str>,
    summary: impl AsRef<str>,
    immediate: bool,
    build: impl Fn(&Ui) -> El + 'static,
) -> El {
    let title_owned = title.as_ref().to_string();
    let build: std::rc::Rc<dyn Fn(&Ui) -> El> = std::rc::Rc::new(build);
    let open_title = title_owned.clone();
    let open_build = build.clone();
    let ui_open = ui.clone();
    w::column(ui)
        .gap(gap(ui) * 0.5)
        .fill_width()
        .child(action(ui, title_owned, "quiet", move || {
            open_flow(&ui_open, open_title.clone(), immediate, open_build.clone());
        }))
        .child(hint(ui, summary.as_ref().to_string()))
}

fn open_flow(ui: &Ui, title: String, immediate: bool, build: std::rc::Rc<dyn Fn(&Ui) -> El>) {
    let note = if immediate {
        tx("settings-changes-here-apply-separately-from-the")
    } else {
        tx("settings-use-save-in-settings-to-apply")
    };
    let holder: std::rc::Rc<std::cell::RefCell<Option<w::Modal>>> =
        std::rc::Rc::new(std::cell::RefCell::new(None));
    let close_holder = holder.clone();
    let done = action(ui, tx("life-task-done"), "primary", move || {
        if let Some(modal) = close_holder.borrow_mut().take() {
            modal.close();
        }
    });
    let window = ui.window_size();
    let (controls, scope) = Scope::detached(|| build(ui));
    let controls = w::scroll(ui).child(controls).layout(|l| {
        l.width = Length::Percent(1.0);
        l.min_height = Length::Px(0.0);
        l.grow = 1.0;
        l.shrink = 1.0;
        l.basis = Length::Px(0.0);
    });
    let body = stack(ui)
        .on_removed(move || scope.dispose())
        .layout(|l| {
            l.width = Length::Px((window.width * 0.82).clamp(260.0, 620.0));
            l.height = Length::Px((window.height * 0.78).clamp(210.0, 640.0));
            l.shrink = 1.0;
        })
        .child(w::heading(ui, 2, title.clone()))
        .child(controls)
        .child(
            w::wrap(ui)
                .fill_width()
                .gap(gap(ui) * 2.0)
                .align(Align::Center)
                .justify(Justify::SpaceBetween)
                .child(hint(ui, note.to_string()))
                .child(done),
        );
    let modal = w::modal_fitted(ui, title, body, true);
    *holder.borrow_mut() = Some(modal);
}

/// A collapsible section. Hidden (no gap) when the category, mode, or search
/// leaves it out. The body stays mounted so fields keep what was typed.
pub fn block(
    ui: &Ui,
    s: Settings,
    id: &'static str,
    body: impl Fn(&Ui, Settings) -> El + 'static,
) -> El {
    let Some(sec) = logic::section(id) else {
        return ui.el("settings-missing");
    };
    let colors = ui.theme().colors.clone();
    let mark = w::text(ui, {
        let s = s;
        move || -> String {
            if s.is_open(id) {
                "▾".into()
            } else {
                "▸".into()
            }
        }
    });
    let head = w::row(ui)
        .align(Align::Center)
        .gap(gap(ui))
        .fill_width()
        .child(mark)
        .child(w::text(ui, move || logic::shown_title(sec)).variant("strong").grow(1.0))
        .semantics(move || {
            Semantics::new(Role::Button)
                .label(logic::shown_title(sec))
                .expanded(s.is_open(id))
                .action(Action::Click)
        })
        .on_click(move || {
            if s.is_open(id) {
                s.note_closed(id);
            } else {
                s.note_opened(id);
            }
        });
    let sum = hint(ui, move || logic::shown_summary(sec));
    let sum_flag = sum.clone();
    sum.clone().bind(move || {
        sum_flag.clone().hidden(s.is_open(id));
    });
    let inner = lazy_body(ui, move || {
        s.is_open(id) && logic::section_visible(sec, &s.category.get(), &s.mode.get(), &s.search.get())
    }, move |ui| body(ui, s));
    let card = stack(ui)
        .padding(Insets::all(gap(ui) * 2.0))
        .style(crate::tokens::raised_surface(&colors))
        .child(head)
        .child(sum)
        .child(inner);
    let card_flag = card.clone();
    card.clone().bind(move || {
        let visible =
            logic::section_visible(sec, &s.category.get(), &s.mode.get(), &s.search.get());
        card_flag.clone().hidden(!visible);
    });
    card
}

fn lazy_body(ui: &Ui, open: impl Fn() -> bool + 'static, build: impl Fn(&Ui) -> El + 'static) -> El {
    let body = ui.el("settings-section-body").column().fill_width();
    let slot = body.clone();
    let host = ui.clone();
    let mut mounted = false;
    body.bind(move || {
        let open = open();
        if open && !mounted {
            mounted = true;
            remedy_ui::reactive::untrack(|| {
                // Keep controls and their signals alive when the visibility binding reruns.
                let _ = slot.clone().child_with(|| build(&host));
            });
        }
        slot.clone().hidden(!open);
    })
}

#[cfg(test)]
#[test]
fn lazy_settings_body_retains_widget_state_when_hidden() {
    use std::{cell::Cell, rc::Rc};

    use remedy_ui::testing::TestApp;

    let progress = Rc::new(Cell::new(None));
    let captured = progress.clone();
    let mut app = TestApp::window(move |ui, _| {
        let open = Signal::new(true);
        ui.root()
            .child(w::button(ui, "Switch settings category", move || {
                open.update(|value| *value = !*value);
            }))
            .child(lazy_body(ui, move || open.get(), move |ui| {
                let fraction = Signal::new(Some(0.6));
                captured.set(Some(fraction));
                w::column(ui)
                    .child(w::progress(ui, "Preview progress", fraction))
                    .child(w::button(ui, "Advance preview", move || fraction.set(Some(0.8))))
            }));
    });

    let initial = progress.get().expect("preview mounted");
    assert!(app.press(Role::Button, "Advance preview"));
    for _ in 0..2 {
        assert!(app.press(Role::Button, "Switch settings category"));
        assert!(app.find(Role::Progress, "Preview progress").is_none());
        assert!(app.press(Role::Button, "Switch settings category"));
        assert!(app.find(Role::Progress, "Preview progress").is_some());
        assert_eq!(initial.try_get().expect("preview signal survived"), Some(0.8));
    }
    assert!(app.ui().expect("settings window").failures().is_empty());
}

#[cfg(test)]
#[test]
fn settings_dialog_keeps_done_visible_and_preserves_the_draft() {
    use remedy_ui::{AppConfig, WindowSpec, testing::TestApp};

    let mut app = TestApp::new(AppConfig::new("Settings dialog"), |app| {
        app.open(WindowSpec::new("Settings").size(700.0, 480.0), |ui, _| {
            let draft = Signal::new(String::new());
            ui.root().child(flow(ui, "Extended settings", "Details", false, move |ui| {
                let mut body = stack(ui).child(bound_line(ui, "Draft URL", draft, "Enter a URL"));
                for _ in 0..30 {
                    body = body.child(hint(ui, "More settings"));
                }
                body
            }));
        });
    });
    assert!(app.press(Role::Button, "Extended settings"));
    let bounds = app.node(Role::Button, "Done").and_then(|node| node.bounds).expect("visible Done");
    assert!(bounds.min.y >= 0.0 && bounds.max.y <= 480.0);
    app.find(Role::TextInput, "Draft URL").expect("shared draft field").focus();
    app.type_text("https://example.com");
    assert!(app.press(Role::Button, "Done"));
    assert!(app.find(Role::Dialog, "Extended settings").is_none());
    assert!(app.press(Role::Button, "Extended settings"));
    assert_eq!(app.node(Role::TextInput, "Draft URL").and_then(|node| node.value).as_deref(), Some("https://example.com"));
    app.key(remedy_ui::input::KeyEvent::press(remedy_ui::input::Key::Escape));
    assert!(app.find(Role::Dialog, "Extended settings").is_none());
    assert!(app.ui().expect("settings window").failures().is_empty());
}

pub fn foldout(ui: &Ui, title: impl Into<String>, build: impl Fn(&Ui) -> El + 'static) -> El {
    let open = Signal::new(false);
    let title: String = title.into();
    let name = title.clone();
    let header = w::button(ui, title, move || open.update(|on| *on = !*on))
        .variant("quiet")
        .semantics(move || Semantics::new(Role::Button).label(name.clone()).expanded(open.get()).action(Action::Click));
    stack(ui).child(header).child(lazy_body(ui, move || open.get(), build))
}

pub fn swatch(ui: &Ui, bg: Color, accent: Color, split: Option<Color>) -> El {
    let left = ui
        .el("swatch-l")
        .style(StylePatch::new().background(bg))
        .layout(|l| {
            l.width = Length::Px(14.0);
            l.height = Length::Px(14.0);
        });
    let right_color = split.unwrap_or(accent);
    let right = ui
        .el("swatch-r")
        .style(StylePatch::new().background(right_color))
        .layout(|l| {
            l.width = Length::Px(14.0);
            l.height = Length::Px(14.0);
        });
    w::row(ui).child(left).child(right)
}

pub fn parse_hex(raw: &str) -> Option<Color> {
    Color::from_hex(raw.trim()).ok()
}
