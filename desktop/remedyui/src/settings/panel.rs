//! The settings panel: mode, search, categories, and the section list.
//!
//! Closed, the shell shows this with `show`, so it takes no space. While it is
//! open, sections stay mounted and hide, so a typed API key is not thrown away.
//! Theme changes apply from here only when this is a real window (`preview` is
//! false). Studio goldens never build this panel.

use remedy_ui::core::Insets;
use remedy_ui::input::Key;
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::Effect;
use remedy_ui::style::StylePatch;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

use super::bits;
use super::form;
use super::logic;
use super::prefs;
use super::sections;
use super::state::{self, Settings};
use crate::tool_button;
use crate::settings::bits::{tx};

pub fn view(ui: &Ui, s: Settings, rail: bool) -> El {
    bits::bind_ui(ui);
    watch_appearance(s);
    watch_force(s);
    let colors = ui.theme().colors.clone();
    let root = w::column(ui)
        .gap(form::gap(ui))
        .padding(Insets::all(form::gap(ui) * 2.0))
        .style(
            StylePatch::new()
                .background(colors.panel)
                .foreground(colors.text),
        )
        .child(header(ui, s))
        .child(search_row(ui, s))
        .child(categories(ui, s))
        .child(w::text(ui, move || hint_line(s)).variant("small"))
        .child(banner(ui, s))
        .child(body(ui, s))
        .child(footer(ui, s));
    if rail {
        root.layout(|l| {
            l.width = Length::Percent(1.0);
            // Shrink to fit a tight window, but never collapse to an empty strip.
            l.min_width = Length::Px(220.0);
            l.max_width = Length::Px(320.0);
            l.height = Length::Percent(1.0);
            l.shrink = 1.0;
            l.grow = 0.0;
            l.basis = Length::Px(320.0);
        })
        .clip()
    } else {
        bits::fill(root)
    }
}

pub fn open_panel(s: Settings) {
    if crate::settings::take_open_models() {
        s.last_section.set("provider".into());
        s.category.set("models".into());
    }
    if crate::settings::take_open_privacy() {
        s.last_section.set("privacy".into());
        s.category.set("privacy".into());
    }
    let id = s.last_section.get();
    if let Some(sec) = logic::section(&id) {
        s.category.set(sec.category.to_string());
        if sec.advanced_only {
            s.mode.set("advanced".into());
        }
        s.force.set(Some(id.clone()));
        let mut open = s.open_ids.get();
        if !open.iter().any(|x| x == &id) {
            open.push(id);
            s.open_ids.set(open);
        }
    }
    s.open.set(true);
    s.ensure_loaded();
}

pub fn close_panel(s: Settings) {
    s.open.set(false);
    state::clear_search(s);
    let open: Vec<String> = s
        .open_ids
        .get()
        .into_iter()
        .filter(|id| id != "vision" && id != "rmb")
        .collect();
    s.open_ids.set(open);
    s.vision_loaded.set(false);
    s.rmb_loaded.set(false);
}

fn watch_appearance(s: Settings) {
    Effect::new(move || {
        let _ = (
            s.theme_id.get(),
            s.density.get(),
            s.workspace_style.get(),
            s.text_edges.get(),
            s.font_scale.get(),
            s.reduce_motion.get(),
            s.show_presence.get(),
            s.high_contrast.get(),
            s.custom_accent.get(),
            s.font_ui.get(),
            s.font_heading.get(),
            s.font_reading.get(),
            s.font_accent.get(),
            s.font_code.get(),
        );
        if s.preview {
            return;
        }
        prefs::apply(s);
    });
    if !s.preview {
        prefs::watch_persistence(s);
    }
}

fn watch_force(s: Settings) {
    Effect::new(move || {
        let Some(id) = s.force.get() else { return };
        let mut open = s.open_ids.get_untracked().unwrap_or_default();
        if !open.iter().any(|x| x == &id) {
            open.push(id);
            s.open_ids.set(open);
        }
    });
}

fn header(ui: &Ui, s: Settings) -> El {
    let row = w::row(ui)
        .align(Align::Center)
        .justify(Justify::SpaceBetween)
        .gap(form::gap(ui))
        .fill_width()
        .child(settings_mode_chips(ui, s));
    // The workspace rail already has a header and a collapse button.
    if super::studio_rail_owns_close() {
        row
    } else {
        row.child(tool_button(ui, w::Icon::Close, tx("close"), move || {
            close_panel(s)
        }))
    }
}

fn search_row(ui: &Ui, s: Settings) -> El {
    let field = w::text_input(ui, tx("settings-search-all-settings")).placeholder(tx("settings-search-all-settings-2"));
    state::store_search(field.clone());
    let watch = field.clone();
    field.observe_text(move || {
        s.search.set_if_changed(watch.value());
    });
    let sync = field.clone();
    let input = field.el();
    input.clone().bind(move || {
        let next = s.search.get();
        if sync.value() != next {
            sync.set_value(&next);
        }
    });
    w::row(ui)
        .align(Align::Center)
        .gap(form::gap(ui))
        .fill_width()
        .child(w::icon(ui, w::Icon::Search, 16.0))
        .child(input.grow(1.0).layout(|l| {
            l.min_width = Length::Px(0.0);
            l.shrink = 1.0;
        }))
        .on_key(move |ev| {
            if ev.pressed && ev.key == Key::Escape && logic::searching(&s.search.get()) {
                state::clear_search(s);
                return true;
            }
            false
        })
}

fn categories(ui: &Ui, s: Settings) -> El {
    let mut first = w::row(ui).gap(form::gap(ui)).fill_width();
    let mut second = w::row(ui).gap(form::gap(ui)).fill_width();
    for (i, cat) in logic::CATEGORIES.iter().enumerate() {
        let (id, _, _) = *cat;
        let button = category_button(ui, s, id);
        if i < 3 {
            first = first.child(button);
        } else {
            second = second.child(button);
        }
    }
    form::stack(ui).child(first).child(second)
}

fn settings_mode_chips(ui: &Ui, s: Settings) -> El {
    w::row(ui)
        .align(Align::Center)
        .gap(crate::tokens::space() * 2.0)
        .child(mode_chip(ui, s, "simple", "bar-simple"))
        .child(mode_chip(ui, s, "advanced", "bar-advanced"))
}

fn mode_chip(ui: &Ui, s: Settings, id: &'static str, label: &'static str) -> El {
    let colors = ui.theme().colors.clone();
    w::button(ui, move || tx(label), move || s.mode.set(id.to_string()))
        .variant("quiet")
        .style(move || crate::tokens::chip(&colors, s.mode.get() == id).weight(550.0))
}

fn category_button(ui: &Ui, s: Settings, id: &'static str) -> El {
    let colors = ui.theme().colors.clone();
    w::button(ui, move || logic::category_label(id), move || {
        s.category.set(id.to_string());
        state::clear_search(s);
    })
    .variant("quiet")
    .semantics(move || {
        remedy_ui::a11y::Semantics::new(remedy_ui::a11y::Role::Button)
            .label(logic::category_label(id))
            .selected(s.category.get() == id)
            .action(remedy_ui::a11y::Action::Click)
    })
    .style(move || crate::tokens::chip(&colors, s.category.get() == id).weight(550.0))
}

fn hint_line(s: Settings) -> String {
    let q = s.search.get();
    if logic::searching(&q) {
        tx("settings-showing-matches-across-all-settings").into()
    } else {
        logic::category_hint(&s.category.get()).to_string()
    }
}

fn banner(ui: &Ui, s: Settings) -> El {
    let line = form::notice(ui, "warn", move || s.banner.get());
    bits::visible_when(line, move || !s.banner.get().trim().is_empty())
}

fn body(ui: &Ui, s: Settings) -> El {
    show(ui, move || s.phase.get() == "ready", {
        let ui = ui.clone();
        move || {
            w::scroll(&ui).child(sections::all(&ui, s)).layout(|l| {
                l.width = Length::Percent(1.0);
                l.grow = 1.0;
                l.basis = Length::Px(0.0);
                l.min_height = Length::Px(0.0);
            })
        }
    })
    .fallback({
        let ui = ui.clone();
        move || {
            show(&ui, move || s.phase.get() == "error", {
                let ui = ui.clone();
                move || {
                    form::stack(&ui)
                        .child(w::empty_state(&ui, tx("settings-settings-couldn-t-load"), move || {
                            let err = s.error.get();
                            if err.is_empty() {
                                tx("settings-settings-couldn-t-load").into()
                            } else {
                                err
                            }
                        }))
                        .child(form::action(&ui, tx("usage-retry"), "primary", move || s.retry()))
                }
            })
            .fallback({
                let ui = ui.clone();
                move || w::empty_state(&ui, tx("settings-loading-settings"), tx("settings-reading-your-preferences"))
            })
            .el()
        }
    })
    .el()
    .layout(|l| {
        l.grow = 1.0;
        l.min_height = Length::Px(0.0);
        l.width = Length::Percent(1.0);
    })
}

fn footer(ui: &Ui, s: Settings) -> El {
    w::row(ui)
        .align(Align::Center)
        .justify(Justify::End)
        .fill_width()
        .child(
            w::button(
                ui,
                move || -> String {
                    if s.saving.get() {
                        tx("settings-saving").into()
                    } else {
                        tx("skill-save").into()
                    }
                },
                move || s.save(),
            )
            .variant("quiet")
            .style(crate::tokens::primary_button(&ui.theme().colors))
            .disabled(move || s.saving.get() || s.phase.get() != "ready"),
        )
}

#[cfg(test)]
mod scroll_probe {
    use super::*;
    use remedy_ui::core::Vec2;
    use remedy_ui::testing::TestApp;
    use remedy_ui::{AppConfig, WindowSpec};
    use std::time::Instant;

    thread_local! {
        static SCROLL: std::cell::RefCell<Option<El>> = const { std::cell::RefCell::new(None) };
    }

    #[test]
    #[ignore = "opens every settings section on the headless host"]
    fn settings_sections_1080p() {
        let selected = std::rc::Rc::new(std::cell::Cell::new(None));
        let out = selected.clone();
        let mut app = TestApp::new(AppConfig::new("Settings probe"), move |app| {
            app.open(WindowSpec::new("Settings").size(1920.0, 1080.0), move |ui, _| {
                let settings = super::super::install_preview(ui);
                settings.mode.set("advanced".into());
                settings.open_ids.set(Vec::new());
                out.set(Some(settings));
                ui.root().child(view(ui, settings, true));
            });
        });
        let s = selected.get().expect("settings mounted");
        for &(category, _, _) in logic::CATEGORIES {
            let start = Instant::now();
            s.category.set(category.into());
            app.frames(1);
            println!("SETTINGS category {category}: {:.2} ms", start.elapsed().as_secs_f64() * 1000.0);
            for sec in logic::SECTIONS.iter().filter(|sec| sec.category == category) {
                let title = logic::shown_title(sec);
                let header = app.reader_view().into_iter().find(|node| {
                    node.role == remedy_ui::a11y::Role::Button
                        && node.expanded.is_some()
                        && node.name.as_deref() == Some(title.as_str())
                }).unwrap_or_else(|| panic!("missing settings section {title}"));
                let ui = app.ui().expect("settings UI");
                let start = Instant::now();
                assert!(ui.accessibility_action(header.id, remedy_ui::a11y::Action::Click), "{title}");
                app.frames(1);
                let opened = start.elapsed().as_secs_f64() * 1000.0;
                assert!(s.is_open(sec.id), "{title} did not open");
                let foldouts: &[&str] = match sec.id {
                    "connect" => &["Phone permissions"],
                    "help" => &["Keyboard shortcuts"],
                    "license" => &["License text", "Third-party notices"],
                    _ => &[],
                };
                for &foldout in foldouts {
                    let start = Instant::now();
                    assert!(app.press(remedy_ui::a11y::Role::Button, foldout), "{foldout}");
                    println!("SETTINGS {foldout}: {:.2} ms", start.elapsed().as_secs_f64() * 1000.0);
                    assert!(app.press(remedy_ui::a11y::Role::Button, foldout), "{foldout}");
                }
                let dialogs: &[&str] = match sec.id {
                    "theme" => &["Theme palettes", "Fonts and accent"],
                    "rmb" => &["Install or download a model", "Engine tuning"],
                    "provider-catalog" => &["Provider visibility"],
                    _ => &[],
                };
                for &dialog in dialogs {
                    use remedy_ui::a11y::Role;
                    let start = Instant::now();
                    assert!(app.press(Role::Button, dialog), "{dialog}");
                    assert!(app.find(Role::Dialog, dialog).is_some(), "{dialog}");
                    assert!(app.press(Role::Button, "Done"), "{dialog}");
                    assert!(app.find(Role::Dialog, dialog).is_none(), "{dialog}");
                    println!("SETTINGS {dialog}: {:.2} ms", start.elapsed().as_secs_f64() * 1000.0);
                }
                let start = Instant::now();
                assert!(ui.accessibility_action(header.id, remedy_ui::a11y::Action::Click), "{title}");
                app.frames(1);
                let closed = start.elapsed().as_secs_f64() * 1000.0;
                assert!(!s.is_open(sec.id), "{title} did not close");
                println!("SETTINGS {}: open {opened:.2} ms, close {closed:.2} ms", sec.id);
            }
        }
        let start = Instant::now();
        s.search.set("renderer".into());
        app.frames(1);
        println!("SETTINGS search renderer: {:.2} ms", start.elapsed().as_secs_f64() * 1000.0);
        assert!(app.find(remedy_ui::a11y::Role::Button, "Appearance").is_some());
        assert!(!s.is_open("theme"), "filtering should leave the matching section closed");
    }

    /// How long a frame takes while the Settings page scrolls with Appearance open.
    /// Run with --ignored --nocapture; it measures, it does not assert.
    #[test]
    #[ignore]
    fn settings_scroll_probe() {
        for (width, height, scale) in [(1100.0, 700.0, 1.0), (1706.0, 960.0, 1.5)] {
            let mut app = TestApp::at_scale(scale, AppConfig::new("Settings scroll probe"), move |app| {
                app.open(WindowSpec::new("Settings").size(width, height), |ui, _| {
                    let s = super::super::install_preview(ui);
                    s.open_ids.set(vec!["you-agent".into(), "theme".into(), "voice".into()]);
                    let scroll = w::scroll(ui).child(sections::all(ui, s)).layout(|l| {
                        l.width = Length::Percent(1.0);
                        l.height = Length::Percent(1.0);
                    });
                    SCROLL.with(|c| *c.borrow_mut() = Some(scroll.clone()));
                    ui.root().child(scroll);
                });
            });
            app.frames(3);
            let scroll = SCROLL.with(|c| c.borrow_mut().take()).expect("mounted");
            let ui = app.ui().expect("window");
            scroll.scroll_to_exact(Vec2::new(0.0, 40.0));
            app.frames(1);
            let offset = ui.scroll_offset(scroll.id()).y;
            assert!(offset > 0.0, "Settings must overflow to measure scrolling");
            let mut times = Vec::new();
            let (mut restyled, mut laid_out, mut repainted, mut layers) = (0usize, 0usize, 0usize, 0usize);
            for i in 0..60 {
                let target = if i % 2 == 0 { 0.0 } else { offset };
                scroll.scroll_to_exact(Vec2::new(0.0, target));
                let t = Instant::now();
                app.frames(1);
                times.push(t.elapsed().as_secs_f64() * 1000.0);
                assert_eq!(ui.scroll_offset(scroll.id()).y, target);
                let st = ui.last_frame_stats();
                restyled += st.restyled;
                laid_out += st.laid_out;
                repainted += st.repainted.len();
                layers += usize::from(st.layers);
            }
            println!(
                "PROBE per scroll frame {width}x{height} @{scale}: restyled {:.0}, laid out {:.0}, repainted {:.0}, layers rebuilt {layers}/60",
                restyled as f64 / 60.0,
                laid_out as f64 / 60.0,
                repainted as f64 / 60.0,
            );
            times.sort_by(f64::total_cmp);
            println!(
                "PROBE CPU scroll {width}x{height} @{scale}: median {:.2} ms, p95 {:.2} ms, worst {:.2} ms",
                times[30], times[56], times[59]
            );
        }
    }
}

#[cfg(test)]
mod raster_probe {
    use std::time::Instant;

    /// Processor-renderer cost of a whole Settings frame (build, layout, paint, raster) at
    /// a small window and at a large high-density one. Measures; does not assert.
    #[test]
    #[ignore]
    fn settings_raster_probe() {
        for (w, h, scale) in [(1100.0f32, 700.0f32, 1.0f32), (1706.0, 960.0, 1.5)] {
            let mut p = remedy_ui::devtools::Preview::new("probe", crate::preview_appearance).sizes(&[(w, h)]);
            p.scale = scale;
            let v = p.variations().into_iter().next().expect("one variation");
            let _ = p.render(&v);
            let t = Instant::now();
            for _ in 0..5 {
                let _ = p.render(&v);
            }
            println!("PROBE raster {w}x{h} @{scale}: {:.1} ms a frame", t.elapsed().as_secs_f64() * 1000.0 / 5.0);
        }
    }
}
