//! Chat column: session header, empty monogram, bubbles, composer.

use std::cell::RefCell;
use std::rc::Rc;

use crate::depth::logic::{self, reaction_label};
use crate::depth::{self, react};
use crate::icons::{glyph, Glyph};
use crate::logo;
use crate::studio::{ChatMessage, Studio, WorkMode};
use crate::tokens;
use crate::work::{self, WorkStep};
use crate::{messages, time};
use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::core::Vec2;
use remedy_ui::input::Key;
use remedy_ui::layout::{AUTO, Align, Justify, Length, Position};
use remedy_ui::reactive::Signal;
use remedy_ui::style::{BorderEdge, BorderSide, States, StylePatch};
use remedy_ui::widgets as w;
use remedy_ui::{show, El, Ui};

/// The chat well: session header, the two-pane workspace, composer.
pub fn well(ui: &Ui, studio: Studio) -> El {
    let colors = ui.theme().colors.clone();
    w::column(ui)
        .style(StylePatch::new().background(tokens::surface_base(&colors)))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.shrink = 1.0;
            l.basis = Length::Px(0.0);
            l.min_width = Length::Px(240.0);
            l.height = Length::Percent(1.0);
        })
        .child(header(ui, studio.clone()))
        .child(
            w::row(ui)
                .layout(|l| {
                    l.grow = 1.0;
                    l.basis = Length::Px(0.0);
                    l.min_height = Length::Px(0.0);
                    l.width = Length::Percent(1.0);
                })
                .child({
                    let empty_st = studio.clone();
                    let empty = move || {
                        // Plan mode always shows the plan list, even on a new session.
                        empty_st.mode.get() != WorkMode::Plan
                            && empty_st.messages.get().is_empty()
                            && empty_st.partial.get().is_empty()
                            && !empty_st.streaming.get()
                    };
                    show(ui, empty, {
                        let u = ui.clone();
                        let studio = studio.clone();
                        move || home_surface(&u, studio.clone())
                    })
                    .fallback({
                        let u = ui.clone();
                        let studio = studio.clone();
                        move || studio_workspace(&u, studio.clone())
                    })
                    .el()
                    .layout(|l| {
                        l.grow = 1.0;
                        l.basis = Length::Px(0.0);
                        l.min_width = Length::Px(0.0);
                        l.min_height = Length::Px(0.0);
                        l.width = Length::Percent(1.0);
                        l.height = Length::Percent(1.0);
                    })
                })
                .child(depth::panels::side(ui, studio.clone(), depth::SidePanel::Memory))
                .child(depth::panels::side(ui, studio.clone(), depth::SidePanel::Skills)),
        )
        .child(depth::banners::ticker(ui, studio.clone()))
        .child(depth::banners::library(ui, studio.clone()))
        .child(depth::composer::composer(ui, studio.clone()))
        .child(depth::dialogs::mount(ui, studio))
}

fn header(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let u_title = ui.clone();
    let st_title = studio.clone();
    let left = w::column(ui)
        .gap(unit * 0.4)
        .layout(|l| {
            l.grow = 1.0;
            l.shrink = 1.0;
            // A fixed basis: the chips wrap below once the title has under 160 px.
            l.basis = Length::Px(160.0);
            l.min_width = Length::Px(0.0);
        })
        .child(
            w::text(ui, "")
                .variant("strong")
                .text(move || {
                    let active = st_title.active.get();
                    let list = st_title.sessions.get();
                    match active
                        .and_then(|id| list.iter().find(|s| s.id == id).map(|s| s.title.clone()))
                    {
                        Some(title) => title,
                        None => messages().text(&u_title, "no-session"),
                    }
                })
                .truncate()
                .layout(|l| l.min_width = Length::Px(0.0))
                .style(tokens::typo(tokens::TITLE).foreground(colors.text)),
        )
        .child(crate::clean::unless_clean(ui, {
            let u = ui.clone();
            let st = studio.clone();
            move || header_subtitle(&u, st.clone())
        }));

    let live_st = studio.clone();
    let badge_st = studio.clone();
    let chips = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .child(crate::clean::unless_clean(ui, {
            let u = ui.clone();
            let st = studio.clone();
            move || memory_button(&u, st.clone())
        }))
        .child(crate::clean::unless_clean(ui, {
            let u = ui.clone();
            let st = studio.clone();
            move || skills_button(&u, st.clone())
        }))
        .child(
            show(ui, move || live_st.streaming.get(), {
                let u = ui.clone();
                let accent = colors.accent;
                move || {
                    w::row(&u)
                        .align(Align::Center)
                        .gap(crate::tokens::space() * 1.5)
                        .padding(Insets {
                            top: 4.0,
                            end: 8.0,
                            bottom: 4.0,
                            start: 8.0,
                        })
                        .style(
                            StylePatch::new()
                                .background(accent.with_alpha(0.16))
                                .foreground(accent)
                                .radius(crate::tokens::corner(crate::tokens::Corner::Pill)),
                        )
                        .child(
                            u.el("live-dot")
                                .style(StylePatch::new().background(accent).radius(crate::tokens::corner(crate::tokens::Corner::Pill)))
                                .layout(|l| {
                                    l.width = Length::Px(6.0);
                                    l.height = Length::Px(6.0);
                                    l.min_width = Length::Px(6.0);
                                    l.shrink = 0.0;
                                }),
                        )
                        .child(
                            w::text(&u, {
                                let st = badge_st.clone();
                                move || {
                                    let sid = st.active.get().unwrap_or_default();
                                    // Live while she works; Needs you while a turn waits on a card.
                                    let key = if st.depth.session_waiting(&sid) { "badge-needs-you" } else { "busy-badge" };
                                    crate::tr(key, &[])
                                }
                            })
                                .style(tokens::typo(tokens::META).foreground(accent).weight(620.0)),
                        )
                }
            })
            .el(),
        )
        .child(crate::clean::unless_clean(ui, {
            let u = ui.clone();
            let st = studio.clone();
            move || mode_switcher(&u, st.clone())
        }));

    let chips = chips.layout(|l| {
        l.shrink = 0.0;
        // Never wider than the pane: the last chips wrap rather than clip.
        l.max_width = Length::Percent(1.0);
        l.wrap = true;
    });
    w::row(ui)
        .align(Align::Center)
        .justify(Justify::SpaceBetween)
        .gap(unit)
        .padding(Insets {
            top: tokens::gutter(),
            end: tokens::gutter(),
            bottom: unit * 3.0,
            start: tokens::gutter(),
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.shrink = 1.0;
            // Narrow panes: chips drop to their own line instead of clipping.
            l.wrap = true;
        })
        .clip()
        .child(left)
        .child(chips)
}

/// "Remedy · provider / model · 12 messages" under the chat title.
fn header_subtitle(ui: &Ui, studio: Studio) -> El {
    let colors = ui.theme().colors.clone();
    let u_sub = ui.clone();
    let st_sub = studio;
    w::text(ui, "")
        .variant("muted")
        .text(move || {
            let partner = messages().text(&u_sub, "partner-name");
            let provider = st_sub.provider.get();
            let model = logic::short_model(&st_sub.model.get());
            let active = st_sub.active.get();
            let list = st_sub.sessions.get();
            let count = active
                .and_then(|id| list.iter().find(|s| s.id == id).map(|s| s.message_count))
                .unwrap_or(0);
            let mut sub = partner;
            if !provider.is_empty() || !model.is_empty() {
                sub.push_str("  ·  ");
                if !provider.is_empty() && !model.is_empty() {
                    sub.push_str(&format!("{provider} / {model}"));
                } else {
                    sub.push_str(if provider.is_empty() {
                        &model
                    } else {
                        &provider
                    });
                }
            }
            if count > 0 {
                sub.push_str("  ·  ");
                sub.push_str(&crate::tr("chat-msg-count", &[("count", count.into())]));
            }
            sub
        })
        .truncate()
        .layout(|l| l.min_width = Length::Px(0.0))
        .style(tokens::typo(tokens::META).foreground(colors.muted))
}

fn memory_button(ui: &Ui, studio: Studio) -> El {
    let mem = studio.clone();
    panel_button(
        ui,
        studio.clone(),
        "memory",
        "memory-tip",
        {
            let st = studio.clone();
            move || st.depth.panel.get() == depth::SidePanel::Memory
        },
        move || {
            let open = mem.depth.panel.get() == depth::SidePanel::Memory;
            if open {
                mem.depth.panel.set(depth::SidePanel::None);
            } else {
                mem.depth.panel.set(depth::SidePanel::Memory);
                mem.depth.panel_tab.set("memory".into());
                depth::load_memory(&mem);
            }
        },
    )
}

fn skills_button(ui: &Ui, studio: Studio) -> El {
    let skills_st = studio.clone();
    panel_button(
        ui,
        studio.clone(),
        "skills",
        "skills-tip",
        {
            let st = studio.clone();
            move || st.depth.panel.get() == depth::SidePanel::Skills
        },
        move || {
            let open = skills_st.depth.panel.get() == depth::SidePanel::Skills;
            if open {
                skills_st.depth.panel.set(depth::SidePanel::None);
            } else {
                skills_st.depth.panel.set(depth::SidePanel::Skills);
                skills_st.depth.panel_tab.set("installed".into());
                depth::load_skills(&skills_st);
            }
        },
    )
}

pub(crate) fn feed(ui: &Ui, studio: Studio) -> El {
    let st = studio.clone();
    let empty =
        move || st.messages.get().is_empty() && st.partial.get().is_empty() && !st.streaming.get();
    let u_empty = ui.clone();
    let u_list = ui.clone();
    let studio_empty = studio.clone();
    let studio_list = studio.clone();
    show(ui, empty, move || {
        empty_well(&u_empty, studio_empty.clone())
    })
    .fallback(move || message_list(&u_list, studio_list.clone()))
    .el()
    .layout(|l| {
        l.width = Length::Percent(1.0);
        l.grow = 1.0;
        l.basis = Length::Px(0.0);
        l.min_height = Length::Px(0.0);
    })
}

fn message_list(ui: &Ui, studio: Studio) -> El {
    let theme = ui.theme();
    let unit = theme.spacing.unit;
    let feed_inset = tokens::density_spacing(theme.density, 7.0, 15.0);
    let history = crate::chat_history::History::new();
    let items: Signal<Vec<ChatMessage>> = Signal::new(Vec::new());
    let items_out = items.clone();
    let st = studio.clone();
    let col = w::column(ui)
        .gap(tokens::density_spacing(theme.density, 7.0, 17.0))
        .padding(Insets {
            top: feed_inset,
            end: tokens::gutter(),
            bottom: feed_inset,
            start: tokens::gutter(),
        })
        .layout(|l| l.width = Length::Percent(1.0));
    // Whether she has said anything yet in the live turn. The list below reads
    // this, not the text itself: reading the text made every streamed word
    // copy and re-diff the whole conversation.
    let speaking = Signal::new(false);
    let _ = col.clone().bind({
        let (st, speaking) = (studio.clone(), speaking.clone());
        move || speaking.set_if_changed(!st.partial.with(|p| p.is_empty()))
    });
    let earlier = Signal::new(0usize);
    let earlier_out = earlier.clone();
    let window = RefCell::new(MessageWindow::default());
    let _ = col.clone().bind(move || {
        let following = st.depth.stuck.get();
        if !following {
            if let Some(archive) = st.history_window.get() {
                let _ = items_out.try_set(archive);
                return;
            }
        }
        let session = st.active.get().unwrap_or_default();
        let keep = st.depth.shown.get().max(1);
        let (mut msgs, hidden) = st.messages.with(|all| {
            let start = window.borrow_mut().start(&session, all, |row| &row.id, keep, following);
            (all[start..].to_vec(), start)
        });
        earlier_out.set_if_changed(hidden);
        if hidden > 0 {
            // One row standing for everything above.
            msgs.insert(0, ChatMessage::plain("earlier", "system", ""));
        }
        let has_partial = speaking.get();
        let streaming = st.streaming.get();
        if streaming {
            if let Some(id) = st.live_message_id.get() {
                msgs.retain(|m| m.id != id);
            }
        }
        if has_partial || streaming {
            // Read without subscribing: the job record changes with every
            // word, and only its start time is wanted here.
            let started = remedy_ui::reactive::untrack(|| {
                st.active
                    .get()
                    .and_then(|sid| st.depth.job(&sid))
                    // A pinned clock (design shots) stands in for the real start.
                    .map(|j| time::rfc3339(if st.clock.get().is_some() { st.now() } else { j.started_secs }))
            });
            // The live row draws from the live text itself (`live_turn`).
            msgs.push(ChatMessage {
                streaming: true,
                created_at: started,
                ..ChatMessage::plain("live", "assistant", "…")
            });
        }
        // Sent while she works and not taken in yet: under her live reply,
        // where the conversation is, not above it.
        if let Some(sid) = st.active.get() {
            for (i, (_, text)) in st.depth.steers.get().iter().filter(|(s, _)| *s == sid).enumerate() {
                msgs.push(ChatMessage {
                    created_at: Some(time::rfc3339(st.now())),
                    ..ChatMessage::plain(format!("steer-{i}"), "user", text.clone())
                });
            }
        }
        let _ = items_out.try_set(msgs);
    });
    let u = ui.clone();
    let studio_rows = studio.clone();
    let history_rows = history.clone();
    let col = w::for_each(
        &col,
        items,
        |m| m.id.clone(),
        move |m| {
            if m.id == "earlier" {
                return earlier_row(&u, studio_rows.clone(), earlier.clone());
            }
            let day = day_heading_for(&studio_rows, m);
            let body = if m.id == "live" {
                live_turn(&u, studio_rows.clone())
            } else {
                let name = if m.role == "user" {
                    studio_rows.user_name.get()
                } else {
                    studio_rows.partner_name.get()
                };
                saved_turn(&u, studio_rows.clone(), m, &name)
            };
            let row = if let Some(label) = day {
                w::column(&u)
                    .gap(unit * 2.0)
                    .layout(|l| l.width = Length::Percent(1.0))
                    .child(day_chip(&u, &label))
                    .child(body)
            } else {
                body
            };
            if m.role == "user" {
                history_rows.anchor(row, m.id.clone())
            } else {
                row
            }
        },
    );
    let scroll = w::scroll(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.shrink = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
            l.min_width = Length::Px(0.0);
        })
        .semantics(Semantics::new(Role::Region).label(crate::tr("chat-messages-region", &[])));
    history.attach(&scroll);
    let content = w::column(ui).fill_width().child(history.follow_layout(col));
    let scroller = follow_scroll(ui, scroll, content, studio.clone());
    let latest = latest_row(ui, studio.clone());
    w::column(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
        })
        .child(
            w::row(ui)
                .layout(|l| {
                    l.width = Length::Percent(1.0);
                    l.grow = 1.0;
                    l.basis = Length::Px(0.0);
                    l.min_height = Length::Px(0.0);
                })
                .child(scroller)
                .child(history.strip(ui, studio)),
        )
        .child(latest)
}

fn studio_workspace(ui: &Ui, studio: Studio) -> El {
    let st = studio.clone();
    let u = ui.clone();
    show(ui, move || st.mode.get() == WorkMode::Plan, {
        let u = u.clone();
        let studio = studio.clone();
        move || crate::plan_dock::workspace(&u, studio.clone())
    })
    .fallback({
        let u = u.clone();
        let studio = studio.clone();
        move || crate::chat_split::workspace(&u, studio.clone())
    })
    .el()
    .layout(|l| {
        l.grow = 1.0;
        l.basis = Length::Px(0.0);
        l.min_width = Length::Px(0.0);
        l.min_height = Length::Px(0.0);
        l.width = Length::Percent(1.0);
        l.height = Length::Percent(1.0);
    })
}

/// Agent-first Home: presence, a greeting, status, and intent starters.
/// The composer below is the single clear input. Tools stay in the rails.
fn home_surface(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let name = studio.greeting_name();
    let u = ui.clone();
    let title = w::text(ui, "")
        .variant("heading")
        .text(move || messages().text(&u, "ready-named").replace("{name}", &name))
        .text_align(remedy_ui::style::TextAlign::Center)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.max_width = Length::Px(480.0);
            l.min_width = Length::Px(0.0);
        })
        .style(tokens::typo(tokens::HERO).foreground(colors.text));

    let st_status = studio.clone();
    let u_status = ui.clone();
    let status_line = w::text(ui, "")
        .text(move || match st_status.conn.get() {
            crate::studio::Conn::Ready => messages().text(&u_status, "home-status-ready"),
            crate::studio::Conn::Connecting => messages().text(&u_status, "status-connecting"),
            crate::studio::Conn::Disconnected => messages().text(&u_status, "status-disconnected"),
            crate::studio::Conn::Error(e) => e,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .style(tokens::typo(tokens::BODY).foreground(colors.text));
    let st_detail = studio.clone();
    let detail = w::text(ui, "")
        .text(move || {
            let model = st_detail.model.get();
            let provider = st_detail.provider.get();
            if model.is_empty() {
                String::new()
            } else if provider.is_empty() {
                model
            } else {
                format!("{provider} / {model}")
            }
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .style(tokens::typo(tokens::META).foreground(colors.muted));
    let status = w::column(ui)
        .gap(tokens::space())
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(status_line)
        .child(detail);

    let mut starters = w::row(ui)
        .align(Align::Center)
        .justify(Justify::Center)
        .gap(unit * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.wrap = true;
        });
    for (label_id, prompt_id) in [
        ("starter-help", "starter-help-prompt"),
        ("starter-explore", "starter-explore-prompt"),
        ("starter-review", "starter-review-prompt"),
        ("starter-plan", "starter-plan-prompt"),
    ] {
        let u = ui.clone();
        let s = studio.clone();
        let u2 = ui.clone();
        starters = starters.child(
            w::button(
                ui,
                {
                    let u = u.clone();
                    move || messages().text(&u, label_id)
                },
                move || s.send(messages().text(&u2, prompt_id)),
            )
            .variant("quiet")
            .style(
                tokens::chip(&ui.theme().colors, false)
                    .weight(550.0)
                    .padding(Insets {
                        top: 8.0,
                        end: 12.0,
                        bottom: 8.0,
                        start: 12.0,
                    }),
            ),
        );
    }

    let face_studio = studio.clone();
    let face_ui = ui.clone();
    let face = crate::presence::swap(
        &face_ui,
        move || crate::presence::from_studio(&face_studio),
        crate::theme_pack::layout().presence_home,
    );

    let status_panel = tokens::info_panel(ui, messages().text(ui, "home-status-title"), status)
        .layout(|l| {
            l.max_width = Length::Px(400.0);
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        });

    w::scroll(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.shrink = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
        })
        .semantics(Semantics::new(Role::Region).label(crate::tr("chat-home-region", &[])))
        .child(
            w::column(ui)
                .align(Align::Center)
                .justify(Justify::Center)
                .gap(tokens::gutter())
                .padding(Insets::all(tokens::gutter()))
                .layout(|l| {
                    l.width = Length::Percent(1.0);
                    l.grow = 1.0;
                    l.basis = Length::Px(0.0);
                    l.min_height = Length::Px(0.0);
                })
                .child(face)
                .child(title)
                .child(status_panel)
                .child(starters),
        )
}

fn empty_well(ui: &Ui, studio: Studio) -> El {
    home_surface(ui, studio)
}

fn mid_turn_beats(msg: &ChatMessage) -> Vec<String> {
    msg.steps
        .iter()
        .filter_map(|s| s.narration.as_deref())
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(str::to_string)
        .collect()
}

fn day_heading_for(studio: &Studio, msg: &ChatMessage) -> Option<String> {
    if msg.id == "live" {
        return None;
    }
    let label = msg
        .created_at
        .as_deref()
        .map(time::day_label)
        .filter(|s| !s.is_empty())?;
    let msgs = studio.messages.get();
    let idx = msgs.iter().position(|m| m.id == msg.id)?;
    if idx == 0 {
        return Some(label);
    }
    let prev = msgs[idx - 1]
        .created_at
        .as_deref()
        .map(time::day_label)
        .unwrap_or_default();
    if prev == label {
        None
    } else {
        Some(label)
    }
}

/// Stands for the messages above the ones built, and builds more of them.
fn earlier_row(ui: &Ui, studio: Studio, hidden: Signal<usize>) -> El {
    let label = move || match hidden.get() {
        n => crate::tr("chat-show-earlier", &[("count", n.into())]),
    };
    w::row(ui)
        .justify(Justify::Center)
        .layout(|l| l.width = Length::Percent(1.0))
        .child(
            w::button(ui, label, move || {
                studio.depth.stuck.set(false);
                studio.depth.shown.update(|n| *n += crate::depth::EARLIER_STEP);
            })
            .variant("quiet"),
        )
}

fn day_chip(ui: &Ui, label: &str) -> El {
    let colors = ui.theme().colors.clone();
    w::row(ui)
        .align(Align::Center)
        .justify(Justify::Center)
        .layout(|l| l.width = Length::Percent(1.0))
        .padding(Insets {
            top: 4.0,
            end: 0.0,
            bottom: 2.0,
            start: 0.0,
        })
        .semantics({
            let label = label.to_string();
            move || Semantics::new(Role::Label).label(label.clone())
        })
        .child(w::text(ui, label).style(tokens::section_kicker(&colors)))
}

fn bubble_card(ui: &Ui, body: El, user: bool, system: bool) -> El {
    let colors = ui.theme().colors.clone();
    let pad = Insets {
        top: tokens::space() * 2.0,
        end: tokens::space() * 2.0,
        bottom: tokens::space() * 2.0,
        start: tokens::space() * 2.0,
    };
    if system {
        return w::column(ui)
            .gap(tokens::space())
            .padding(pad)
            .layout(|l| {
                l.min_width = Length::Px(0.0);
                l.shrink = 1.0;
            })
            .style(
                StylePatch::new()
                    .background(colors.panel)
                    .foreground(colors.danger)
                    .radius(0.0)
                    .border(colors.danger)
                    .border_width(1.0),
            )
            .child(body);
    }
    let column = w::column(ui)
        .gap(tokens::space())
        .layout(|l| {
            l.shrink = 1.0;
            l.min_width = Length::Px(0.0);
        })
        .child(body);
    style_message(ui, column, user)
}

/// A paint and padding preference shared by saved and streaming messages.
pub(crate) fn style_message(ui: &Ui, message: El, user: bool) -> El {
    let theme = ui.theme();
    let colors = theme.colors.clone();
    let style = crate::settings::current().map(|s| s.message_style);
    let preference = move || style.and_then(|s| s.try_get().ok()).unwrap_or_default();
    let padding = message.clone();
    let density = theme.density;
    let card_y = tokens::density_spacing(density, 7.0, 13.0);
    let card_x = tokens::density_spacing(density, 11.0, 17.0);
    message.style(move || {
        let base = if user { colors.panel } else { colors.card };
        let tint = if user { colors.accent } else { colors.text };
        let raised = base.mix_oklab(tint, if user { 0.16 } else { 0.09 });
        let surface = if raised.contrast(colors.text) >= 4.5 { raised } else { base };
        let edge = tokens::hairline(&colors);
        let fill = match preference().as_str() {
            "rounded" => StylePatch::new()
                .background(surface)
                .background_layers([tokens::sheen(&colors)])
                .shadow(tokens::elevation(&colors))
                .border(edge)
                .border_width(1.0)
                .radius(18.0),
            "plain" => StylePatch::new()
                .background(remedy_ui::core::Color::TRANSPARENT)
                .border_width(0.0),
            _ => StylePatch::new()
                .background(surface)
                .background_layers([tokens::sheen(&colors)])
                .shadow(tokens::elevation(&colors))
                .border(edge)
                .border_width(1.0)
                .border_side(
                    if user { BorderEdge::End } else { BorderEdge::Start },
                    BorderSide::new(3.0, if user { colors.accent } else { edge.mix_oklab(colors.text, 0.33) }),
                )
                .radius(0.0),
        };
        fill.foreground(colors.text)
    }).bind(move || {
        let inset = match preference().as_str() {
            "plain" => Insets::symmetric(tokens::density_spacing(density, 0.0, 2.0), 0.0),
            "rounded" => Insets::symmetric(card_y, card_x),
            _ => Insets::symmetric(card_y, card_x + 2.0),
        };
        let _ = padding.clone().padding(inset);
    })
}

/// The thinking kept with a saved message: closed it is one line, open it is all of it.
/// While she works, the activity line carries it.
pub(crate) fn thinking_row(ui: &Ui, thinking: impl Fn() -> String + 'static) -> El {
    let colors = ui.theme().colors.clone();
    let open = Signal::new(false);
    let thinking = Rc::new(thinking);
    let (body_src, has_src) = (thinking.clone(), thinking.clone());
    let head = w::text(ui, "")
        .text(move || {
            let mark = if open.get() { "▾" } else { "▸" };
            format!("{mark} {}", crate::tr("work-thinking", &[]))
        })
        .style(tokens::typo(tokens::META).foreground(colors.muted))
        .on_click(move || open.update(|v| *v = !*v))
        .semantics(move || {
            Semantics::new(Role::Button)
                .label(crate::tr("work-thinking", &[]))
                .expanded(open.get())
                .action(Action::Click)
        });
    let u = ui.clone();
    let body = show(ui, move || open.get(), move || {
        let src = body_src.clone();
        w::text(&u, "")
            .text(move || src())
            .selectable(true)
            .style(tokens::typo(tokens::META).foreground(u.theme().colors.muted))
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
            })
    })
    .el();
    let row = w::column(ui)
        .gap(crate::tokens::space() * 1.0)
        .layout(|l| l.min_width = Length::Px(0.0))
        .child(head)
        .child(body);
    let flag = row.clone();
    row.bind(move || {
        flag.clone().hidden(has_src().trim().is_empty());
    })
}

/// When a message was said, on the local clock ("2:14 PM"). The day is the
/// heading above it.
fn stamp_text(ui: &Ui, created_at: Option<&str>) -> Option<String> {
    let at = time::parse_rfc3339(created_at?)?;
    Some(time::clock(ui.local_time_at(at).local_seconds()))
}

fn speaker_meta(ui: &Ui, name: &str, created_at: Option<&str>, now: i64, user: bool) -> El {
    let colors = ui.theme().colors.clone();
    let name_el = w::text(ui, name).nowrap().style(
        tokens::typo(tokens::META)
            .weight(620.0)
            .foreground(colors.text),
    );
    let mut row = w::row(ui)
        .align(Align::Baseline)
        .gap(crate::tokens::space() * 2.0)
        .layout(|l| l.shrink = 1.0);
    let _ = now;
    let stamp = stamp_text(ui, created_at).map(|s| {
        w::text(ui, s)
            .nowrap()
            .style(tokens::typo(tokens::META).foreground(colors.muted))
    });
    if user {
        if let Some(s) = stamp {
            row = row.child(s);
        }
        row.child(name_el)
    } else {
        row = row.child(name_el);
        if let Some(s) = stamp {
            row = row.child(s);
        }
        row
    }
}

fn speaker_cluster(
    ui: &Ui,
    name: &str,
    user: bool,
    created_at: Option<&str>,
    now: i64,
    cards: El,
    meta_action: Option<El>,
    below: Option<El>,
    extras: Option<(El, f32)>,
) -> El {
    let meta = speaker_meta(ui, name, created_at, now, user);
    let head = if let Some(action) = meta_action {
        w::row(ui)
            .align(Align::Baseline)
            .gap(tokens::space())
            .layout(|l| {
                l.min_width = Length::Px(0.0);
                l.shrink = 1.0;
            })
            .child(meta)
            .child(action)
    } else {
        meta
    };
    let content = w::column(ui)
        .gap(tokens::space())
        .layout(|l| {
            l.shrink = 1.0;
            l.min_width = Length::Px(0.0);
            if !user {
                l.grow = 1.0;
                l.basis = Length::Px(0.0);
            }
        })
        .child(head)
        .child(cards);
    let content = if let Some(tr) = below {
        content.child(tr)
    } else {
        content
    };
    let avatar = if user {
        logo::persona(ui, name, true, tokens::AVATAR)
    } else {
        crate::presence::swap(ui, || crate::presence::State::Done.into(), tokens::AVATAR)
    }.layout(|l| l.shrink = 0.0);
    let mut row = w::row(ui)
        .align(Align::Start)
        .gap(tokens::space() * 2.0)
        .layout(|l| l.width = Length::Percent(1.0));
    row = if user {
        row.justify(Justify::End).child(content).child(avatar)
    } else {
        row.justify(Justify::Start).child(avatar).child(content)
    };
    if let Some((extras, width)) = extras {
        w::reveal_on_hover(row, &extras, width)
    } else {
        row
    }
}

/// Gives a card its time as a hover tip ("3:46 PM"). No time known, no tip.
fn with_time(ui: &Ui, card: El, at: Option<i64>) -> El {
    if let Some(at) = at {
        w::tooltip(&card, time::clock(ui.local_time_at(at).local_seconds()));
    }
    card
}

/// Something she said in the reply, drawn in place. No fade: a fade moved and softened the
/// text for a moment each time a piece of her reply was finished.
fn sealed_card(ui: &Ui, studio: Studio, text: &str) -> El {
    let body = depth::blocks(ui, text, true, {
        let st = studio;
        move |src, image| st.depth.show_image(src, image)
    });
    bubble_card(ui, body, false, false)
}

/// From this many notes on, what she said while working folds away once the chat moves on.
const FOLD_NOTES_FROM: usize = 3;

/// What she said on the way to a reply. Open while that reply is the newest thing in the chat;
/// after that one line ("Worked · 12m 04s · 26 steps") that opens it again.
fn folded_notes(
    ui: &Ui,
    studio: Studio,
    id: String,
    notes: Vec<(String, Option<i64>)>,
    steps: usize,
    took: Option<i64>,
) -> El {
    let open = Signal::new(false);
    let newest = {
        let studio = studio.clone();
        move || studio.messages.with(|all| all.last().is_some_and(|m| m.id == id))
    };
    let mut label = messages().text(ui, "work-worked");
    if let Some(secs) = took.filter(|s| *s > 0) {
        label.push_str(&format!(" · {}", crate::activity::elapsed_text(secs)));
    }
    label.push_str(&format!(" · {steps} {}", messages().text(ui, if steps == 1 { "work-step" } else { "work-steps" })));
    let (u, shown) = (ui.clone(), newest.clone());
    let head = show(ui, move || !shown(), move || {
        let (text, name) = (label.clone(), label.clone());
        w::text(&u, "")
            .text(move || format!("{} {text}", if open.get() { "▾" } else { "▸" }))
            .style(tokens::typo(tokens::META).foreground(u.theme().colors.muted))
            .on_click(move || open.update(|v| *v = !*v))
            .semantics(move || {
                Semantics::new(Role::Button).label(name.clone()).expanded(open.get()).action(Action::Click)
            })
    })
    .el();
    let u = ui.clone();
    let body = show(ui, move || newest() || open.get(), move || {
        let mut col = w::column(&u).gap(crate::tokens::space() * 2.0).layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        });
        for (text, at) in &notes {
            col = col.child(with_time(&u, sealed_card(&u, studio.clone(), text), *at));
        }
        col
    })
    .el();
    w::column(ui)
        .gap(crate::tokens::space() * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(head)
        .child(body)
}

fn saved_turn(ui: &Ui, studio: Studio, msg: &ChatMessage, name: &str) -> El {
    let user = msg.role == "user";
    let system = msg.role == "system";
    let assistant = msg.role == "assistant";
    let beats = mid_turn_beats(msg);
    let show_body = !msg.content.trim().is_empty();
    let mut cards = w::column(ui).gap(crate::tokens::space() * 2.0).layout(|l| {
        l.width = Length::Percent(1.0);
        l.min_width = Length::Px(0.0);
    });
    if assistant && !msg.thinking.trim().is_empty() {
        let thinking = msg.thinking.clone();
        cards = cards.child(thinking_row(ui, move || thinking.clone()));
    }
    // What she said before a run of steps carries the time of the first of them (hover).
    // The steps themselves are in Coding / Actions: the chat is her thoughts and words.
    let notes: Vec<(String, Option<i64>)> = work::flow(&msg.steps)
        .into_iter()
        .filter_map(|(said, steps)| Some((said?, steps.first().and_then(|s| s.at))))
        .collect();
    let closing = msg
        .steps
        .last()
        .and_then(|s| s.done_at.or(s.at))
        .or_else(|| msg.created_at.as_deref().and_then(time::parse_rfc3339));
    if assistant && show_body && notes.len() >= FOLD_NOTES_FROM {
        let took = msg.steps.iter().find_map(|s| s.at).zip(closing).map(|(from, to)| to - from);
        cards = cards.child(folded_notes(ui, studio.clone(), msg.id.clone(), notes, msg.steps.len(), took));
    } else {
        for (text, at) in notes {
            cards = cards.child(with_time(ui, sealed_card(ui, studio.clone(), &text), at));
        }
    }
    if show_body {
        let body = depth::blocks(ui, &msg.content, assistant, {
            let st = studio.clone();
            move |src, image| st.depth.show_image(src, image)
        });
        cards = cards.child(with_time(ui, bubble_card(ui, body, user, system), closing));
    }
    let streaming = studio.streaming.get();
    let copy = if streaming {
        None
    } else {
        let text = logic::message_copy_text(&msg.content, &beats);
        if text.trim().is_empty() {
            None
        } else {
            Some(copy_button(ui, text))
        }
    };
    let (meta_action, below, extras) = if assistant && (show_body || !beats.is_empty()) {
        let react = reaction_bar(ui, studio.clone(), msg.id.clone());
        let regen = if streaming {
            None
        } else {
            Some(regen_button(ui, studio.clone(), msg.id.clone()))
        };
        (pack_actions(ui, copy, regen), Some(react), None)
    } else if user {
        let edit = if streaming {
            None
        } else {
            Some(edit_button(
                ui,
                studio.clone(),
                msg.id.clone(),
                msg.content.clone(),
            ))
        };
        (
            pack_actions(ui, copy, edit),
            Some(agent_reaction(ui, studio.clone(), msg.id.clone())),
            None,
        )
    } else {
        (None, None, None)
    };
    speaker_cluster(
        ui,
        name,
        user,
        msg.created_at.as_deref(),
        studio.now(),
        cards,
        meta_action,
        below,
        extras,
    )
}

fn live_turn(ui: &Ui, studio: Studio) -> El {
    let beats: Signal<Vec<(usize, String)>> = Signal::new(Vec::new());
    let beats_out = beats.clone();
    let st_beats = studio.clone();
    let sealed = w::column(ui)
        .gap(crate::tokens::space() * 2.0)
        .layout(|l| l.width = Length::Percent(1.0));
    let _ = sealed.clone().bind(move || {
        let next: Vec<(usize, String)> = st_beats.live_breaks.with(|breaks| {
            if breaks.is_empty() {
                return Vec::new();
            }
            st_beats.partial.with(|text| work::narration_beats(text, breaks))
                .into_iter()
                .enumerate()
                .collect()
        });
        match beats_out.try_get() {
            Ok(cur) if cur != next => {
                let _ = beats_out.try_set(next);
            }
            _ => {}
        }
    });
    let u_beat = ui.clone();
    let st_beat = studio.clone();
    let sealed = w::for_each(
        &sealed,
        beats,
        |b| format!("{}:{}", b.0, b.1),
        move |(i, beat)| {
            // The i-th thing she said before a call: said by the time of that call.
            let at = remedy_ui::reactive::untrack(|| {
                st_beat
                    .live_steps
                    .get()
                    .iter()
                    .filter(|s| s.narration.as_deref().is_some_and(|n| !n.trim().is_empty()))
                    .nth(*i)
                    .and_then(|s| s.at)
            });
            with_time(&u_beat, sealed_card(&u_beat, st_beat.clone(), beat), at)
        },
    );
    let doing = crate::activity::studio_line(ui, studio.clone());
    let live_id = studio.live_message_id;
    let reaction_ui = ui.clone();
    let reaction_studio = studio.clone();
    let reactions = show(ui, move || live_id.with(|id| id.as_ref().is_some_and(|id| !id.is_empty())), move || {
        reaction_bar(&reaction_ui, reaction_studio.clone(), live_id.get().unwrap_or_default())
    }).el();

    let u = ui.clone();
    let s_card = studio.clone();
    let s_body = studio.clone();
    let live = show(
        ui,
        move || live_shows_bubble(&s_card),
        move || bubble_card(&u, live_body(&u, s_body.clone()), false, false),
    )
    .el();

    let cards = w::column(ui)
        .gap(crate::tokens::space() * 2.0)
        .layout(|l| l.width = Length::Percent(1.0))
        .child(sealed)
        .child(live)
        .child(doing)
        .child(reactions);

    speaker_cluster(
        ui,
        &studio.partner_name.get(),
        false,
        None,
        studio.now(),
        cards,
        None,
        None,
        None,
    )
}

fn live_shows_bubble(studio: &Studio) -> bool {
    // Nothing said yet: the activity line below is her body until there is.
    studio.partial.with(|text| studio.live_breaks.with(|b| !work::reply_after(text, b).trim().is_empty()))
}

/// "Worked · N steps · N errors" for a turn. Hidden for a plain chat.
pub(crate) fn work_meta(
    ui: &Ui,
    steps: impl Fn() -> Vec<WorkStep> + Clone + 'static,
    thinking: impl Fn() -> String + Clone + 'static,
    live: bool,
) -> El {
    let steps_when = steps.clone();
    let think_when = thinking.clone();
    let u = ui.clone();
    show(
        ui,
        move || {
            let sum = work::summarize(&steps_when());
            work::visible(&sum, !think_when().trim().is_empty())
        },
        move || work_meta_row(&u, steps.clone(), thinking.clone(), live),
    )
    .el()
}

fn work_meta_row(
    ui: &Ui,
    steps: impl Fn() -> Vec<WorkStep> + Clone + 'static,
    thinking: impl Fn() -> String + Clone + 'static,
    live: bool,
) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let dot_color = if live { colors.accent } else { colors.muted };
    let steps_title = steps.clone();
    let think_title = thinking.clone();
    let u_title = ui.clone();
    let title = w::text(ui, "")
        .text(move || {
            let sum = work::summarize(&steps_title());
            let thought = !think_title().trim().is_empty();
            messages().text(&u_title, work::title_key(&sum, thought, live))
        })
        .nowrap()
        .style(
            tokens::typo(tokens::MONO)
                .foreground(colors.text)
                .weight(600.0),
        );
    let steps_n = steps.clone();
    let u_steps = ui.clone();
    let muted = colors.muted;
    let step_part = show(ui, move || work::summarize(&steps_n()).total > 0, {
        let steps = steps.clone();
        move || count_chip(&u_steps, steps.clone(), muted, false)
    })
    .el();
    let steps_err = steps.clone();
    let u_err = ui.clone();
    let danger = colors.danger;
    let error_part = show(ui, move || work::summarize(&steps_err()).errors > 0, {
        let steps = steps.clone();
        move || count_chip(&u_err, steps.clone(), danger, true)
    })
    .el();
    let steps_sem = steps;
    let think_sem = thinking;
    let u_sem = ui.clone();
    let dot = ui
        .el("work-dot")
        .layout(|l| {
            l.width = Length::Px(6.0);
            l.height = Length::Px(6.0);
            l.min_width = Length::Px(6.0);
            l.min_height = Length::Px(6.0);
            l.shrink = 0.0;
        })
        .style(StylePatch::new().background(dot_color).radius(crate::tokens::corner(crate::tokens::Corner::Small)));
    w::row(ui)
        .layout(|l| l.width = Length::Percent(1.0))
        .padding(Insets {
            top: 0.0,
            end: 0.0,
            bottom: 0.0,
            start: 28.0 + unit,
        })
        .child(
            w::row(ui)
                .align(Align::Center)
                .gap(crate::tokens::space() * 1.5)
                .padding(Insets {
                    top: 2.0,
                    end: 4.0,
                    bottom: 2.0,
                    start: 10.0,
                })
                .layout(|l| l.width = Length::Percent(1.0))
                .style(StylePatch::new().border_side(
                    BorderEdge::Start,
                    BorderSide::new(2.0, colors.accent.with_alpha(0.30)),
                ))
                .semantics(move || {
                    let sum = work::summarize(&steps_sem());
                    let thought = !think_sem().trim().is_empty();
                    let mut label = messages().text(&u_sem, work::title_key(&sum, thought, live));
                    if sum.total > 0 {
                        label.push_str(&format!(
                            ", {} {}",
                            sum.total,
                            messages().text(
                                &u_sem,
                                if sum.total == 1 {
                                    "work-step"
                                } else {
                                    "work-steps"
                                }
                            )
                        ));
                    }
                    if sum.errors > 0 {
                        label.push_str(&format!(
                            ", {} {}",
                            sum.errors,
                            messages().text(
                                &u_sem,
                                if sum.errors == 1 {
                                    "work-error"
                                } else {
                                    "work-errors"
                                }
                            )
                        ));
                    }
                    Semantics::new(Role::Label).label(label)
                })
                .child(dot)
                .child(title)
                .child(step_part)
                .child(error_part),
        )
}

fn count_chip(
    ui: &Ui,
    steps: impl Fn() -> Vec<WorkStep> + 'static,
    color: remedy_ui::core::Color,
    errors: bool,
) -> El {
    let u = ui.clone();
    w::text(ui, "")
        .text(move || {
            let sum = work::summarize(&steps());
            let n = if errors { sum.errors } else { sum.total };
            let key = if errors {
                if n == 1 {
                    "work-error"
                } else {
                    "work-errors"
                }
            } else if n == 1 {
                "work-step"
            } else {
                "work-steps"
            };
            format!("· {n} {}", messages().text(&u, key))
        })
        .nowrap()
        .style(tokens::typo(tokens::MONO).foreground(color))
}

fn live_body(ui: &Ui, studio: Studio) -> El {
    let chip = ui
        .theme()
        .colors
        .accent
        .mix_oklab(ui.theme().colors.bg, 0.72);
    ui.el("bubble-body")
        .text(move || {
            studio.partial.with(|text| {
                depth::inline_rich(studio.live_breaks.with(|breaks| work::reply_after(text, breaks)), chip)
            })
        })
        .selectable(true)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
}

fn mode_switcher(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let mut row = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .semantics(Semantics::new(Role::Group).label(messages().text(ui, "work-mode")));
    let modes = [
        (WorkMode::Chat, "work-mode-chat", "work-mode-chat-tip"),
        (WorkMode::Plan, "work-mode-plan", "work-mode-plan-tip"),
        (WorkMode::Build, "work-mode-build", "work-mode-build-tip"),
    ];
    for (mode, label, tip) in modes {
        let st = studio.clone();
        let u = ui.clone();
        let b = w::button(ui, move || messages().text(&u, label), {
            let st = studio.clone();
            move || st.set_mode(mode)
        })
        .variant("quiet");
        let paint = b.clone();
        let colors = ui.theme().colors.clone();
        let b = b.bind(move || {
            let on = st.mode.get() == mode;
            paint.state(States::SELECTED, on);
            let _ = paint.clone().style(mode_chip_style(&colors, on));
        });
        let u = ui.clone();
        w::tooltip(&b, move || messages().text(&u, tip));
        let st = studio.clone();
        let u = ui.clone();
        row = row.child(b.semantics(move || {
            Semantics::new(Role::Button)
                .label(messages().text(&u, label))
                .checked(st.mode.get() == mode)
                .action(Action::Click)
        }));
    }
    row
}

fn mode_chip_style(colors: &remedy_ui::style::ColorRoles, on: bool) -> StylePatch {
    tokens::chip(colors, on).weight(550.0)
}

fn panel_button(
    ui: &Ui,
    _studio: Studio,
    label: &'static str,
    tip: &'static str,
    selected: impl Fn() -> bool + 'static,
    on_press: impl Fn() + 'static,
) -> El {
    let u = ui.clone();
    let b = w::button(ui, move || messages().text(&u, label), on_press).variant("quiet");
    let paint = b.clone();
    let colors = ui.theme().colors.clone();
    let b = b.bind(move || {
        let on = selected();
        paint.state(States::SELECTED, on);
        let _ = paint.clone().style(mode_chip_style(&colors, on));
    });
    let u = ui.clone();
    w::tooltip(&b, move || messages().text(&u, tip));
    let u = ui.clone();
    b.semantics(move || {
        Semantics::new(Role::Button)
            .label(messages().text(&u, label))
            .action(Action::Click)
    })
}

fn copy_button(ui: &Ui, text: String) -> El {
    let u = ui.clone();
    compact_icon_action(ui, w::Icon::Copy, "chat-copy", move || {
        u.copy_text(text.clone());
    })
}

fn pack_actions(ui: &Ui, first: Option<El>, second: Option<El>) -> Option<El> {
    match (first, second) {
        (Some(a), Some(b)) => Some(
            w::row(ui)
                .align(Align::Baseline)
                .gap(tokens::space())
                .child(a)
                .child(b),
        ),
        (Some(a), None) => Some(a),
        (None, Some(b)) => Some(b),
        (None, None) => None,
    }
}

fn edit_button(ui: &Ui, studio: Studio, id: String, content: String) -> El {
    compact_icon_action(ui, w::Icon::Note, "chat-edit", move || {
        depth::edit_user_message(&studio, &id, &content)
    })
}

fn regen_button(ui: &Ui, studio: Studio, id: String) -> El {
    compact_icon_action(ui, w::Icon::Refresh, "chat-regenerate", move || {
        depth::regenerate(&studio, &id)
    })
}

/// Same cap height as the speaker timestamp, so the name row does not grow
/// and clip the last line of a tight chat preview.
fn compact_icon_action(
    ui: &Ui,
    glyph: w::Icon,
    label_key: &'static str,
    on_press: impl Fn() + 'static,
) -> El {
    let colors = ui.theme().colors.clone();
    let u = ui.clone();
    let tip_ui = ui.clone();
    let btn = w::row(ui)
        .align(Align::Center)
        .child(w::icon(ui, glyph, tokens::META.size))
        .on_click(on_press)
        .style(StylePatch::new().foreground(colors.muted))
        .semantics(move || {
            Semantics::new(Role::Button)
                .label(messages().text(&u, label_key))
                .action(Action::Click)
        });
    w::tooltip(&btn, move || messages().text(&tip_ui, label_key));
    btn
}

fn current_user_reaction(studio: &Studio, id: &str) -> String {
    if let Some(reaction) = studio.saved_reaction(id, false) {
        return reaction;
    }
    if studio.live_message_id.get().as_deref() == Some(id) {
        return studio.live_user_reaction.get();
    }
    String::new()
}

fn reaction_emoji(ui: &Ui, emoji: impl Fn() -> String + 'static) -> El {
    use remedy_ui::text::{RichText, TextStylePatch};
    let mut face = TextStylePatch::default();
    face.families = Some(vec!["Remedy Emoji".into()]);
    w::text(ui, "")
        .text(move || {
            let mut text = RichText::new();
            text.push_styled(emoji().as_str(), face.clone());
            text
        })
        .nowrap()
        .style(tokens::typo(tokens::BODY))
        .semantics(Semantics::new(Role::Label).hidden(true))
}

fn open_reaction_picker(ui: &Ui, anchor: &El, studio: Studio, id: String) {
    let current = current_user_reaction(&studio, &id);
    let colors = ui.theme().colors.clone();
    let accent = colors.accent;
    let muted = colors.muted;
    let layer_slot: Rc<RefCell<Option<El>>> = Rc::new(RefCell::new(None));
    let mut list = w::column(ui).gap(crate::tokens::space() * 0.5).padding(Insets {
        top: 4.0,
        end: 4.0,
        bottom: 4.0,
        start: 4.0,
    });
    for (emoji, label) in logic::REACTIONS {
        let selected = current == *emoji;
        let label = crate::tr(label, &[]);
        let title = if selected {
            crate::tr("chat-reaction-selected", &[("label", label.clone().into())])
        } else {
            label.clone()
        };
        let symbol = *emoji;
        let st = studio.clone();
        let mid = id.clone();
        let em = (*emoji).to_string();
        let close = layer_slot.clone();
        let fg = if selected { accent } else { muted };
        let title_sem = title.clone();
        let row = w::row(ui)
            .gap(crate::tokens::space() * 2.0)
            .align(Align::Center)
            .padding(Insets {
                top: 6.0,
                end: 12.0,
                bottom: 6.0,
                start: 8.0,
            })
            .child(reaction_emoji(ui, move || symbol.into()))
            .child(
                w::text(ui, label.clone()).style(StylePatch::new().foreground(fg)),
            )
            .style(if selected {
                StylePatch::new()
                    .background(accent.with_alpha(0.14))
                    .radius(crate::tokens::corner(crate::tokens::Corner::Medium))
                    .foreground(fg)
            } else {
                StylePatch::new().radius(crate::tokens::corner(crate::tokens::Corner::Medium)).foreground(fg)
            })
            .semantics(move || {
                Semantics::new(Role::Button)
                    .label(title_sem.clone())
                    .action(Action::Click)
            })
            .focusable(true)
            .on_click(move || {
                react(&st, &mid, &em);
                if let Some(layer) = close.borrow().clone() {
                    layer.remove();
                }
            });
        list = list.child(row);
    }
    let layer = w::popover(ui, anchor, list);
    *layer_slot.borrow_mut() = Some(layer);
}

/// Keep the selected pill in sync with saved and streaming reaction changes.
fn reaction_bar(ui: &Ui, studio: Studio, id: String) -> El {
    let colors = ui.theme().colors.clone();
    let accent = colors.accent;
    let muted = colors.muted;
    let current = Signal::new(current_user_reaction(&studio, &id));

    let mut row = w::row(ui).gap(crate::tokens::space() * 1.0).align(Align::Center).padding(Insets {
        top: 2.0,
        end: 0.0,
        bottom: 0.0,
        start: 0.0,
    });

    let marker_ui = ui.clone();
    let selection = show(ui, move || !current.get().is_empty(), {
        let st = studio.clone();
        let id = id.clone();
        move || {
            let (st, id) = (st.clone(), id.clone());
            w::row(&marker_ui)
                .align(Align::Center)
                .padding(Insets { top: 2.0, end: 6.0, bottom: 2.0, start: 6.0 })
                .child(reaction_emoji(&marker_ui, move || current.get()))
                .style(StylePatch::new()
                    .foreground(accent)
                    .background(accent.with_alpha(0.14))
                    .radius(tokens::corner(tokens::Corner::Medium)))
                .focusable(true)
                .on_click(move || react(&st, &id, ""))
                .semantics(move || {
                    let selected = current.get();
                    Semantics::new(Role::Button)
                        .label(crate::tr("chat-reaction-yours", &[("label", reaction_label(&selected).into())]))
                        .action(Action::Click)
                })
        }
    }).el();
    row = row.child(selection);

    let anchor: Rc<RefCell<Option<El>>> = Rc::new(RefCell::new(None));
    let open_anchor = anchor.clone();
    let open_ui = ui.clone();
    let st_open = studio.clone();
    let id_open = id.clone();
    let add = w::row(ui)
        .align(Align::Center)
        .padding(Insets {
            top: 2.0,
            end: 4.0,
            bottom: 2.0,
            start: 4.0,
        })
        .child(glyph(ui, Glyph::AddReaction, 16.0).style(StylePatch::new().foreground(muted)))
        .focusable(true)
        .on_click(move || {
            let Some(anchor_el) = open_anchor.borrow().clone() else {
                return;
            };
            open_reaction_picker(&open_ui, &anchor_el, st_open.clone(), id_open.clone());
        })
        .style(StylePatch::new().foreground(muted).radius(crate::tokens::corner(crate::tokens::Corner::Medium)))
        .semantics(|| {
            Semantics::new(Role::Button)
                .label(crate::tr("chat-add-reaction", &[]))
                .action(Action::Click)
        });
    *anchor.borrow_mut() = Some(add.clone());
    row.child(add).bind(move || current.set_if_changed(current_user_reaction(&studio, &id)))
}

fn agent_reaction(ui: &Ui, studio: Studio, id: String) -> El {
    let st = studio.clone();
    let id_when = id.clone();
    let u = ui.clone();
    show(
        ui,
        move || st.saved_reaction(&id_when, true).is_some_and(|emoji| !emoji.is_empty()),
        move || {
            let st = studio.clone();
            let id = id.clone();
            let emoji = move || st.saved_reaction(&id, true).unwrap_or_default();
            reaction_emoji(&u, emoji.clone()).semantics(move || {
                Semantics::new(Role::Label).label(crate::tr("chat-reaction-hers", &[("label", reaction_label(&emoji()).into())]))
            })
        },
    )
    .el()
}

/// How long after a wheel turn, a key or a press a move of the feed counts as the
/// person's own.
const READ_BACK_WINDOW: std::time::Duration = std::time::Duration::from_millis(600);

/// Keeps the feed on its newest message. Only the person lets go of it: by turning the
/// wheel up, dragging the bar, or pressing Up, Page Up or Home. The feed moving because
/// it got shorter, or because new rows were not measured yet, is not them. It takes hold
/// again when they send a message, open another conversation, press End or Latest.
fn follow_scroll(ui: &Ui, scroll: El, content: El, studio: Studio) -> El {
    let following = studio.depth.stuck;
    let archive = studio.history_window;
    let (scroll, bottom) = measured_feed(
        ui, scroll, content, following, move || archive.with(Option::is_none),
    );
    let viewport = scroll.clone();
    let active = RefCell::new(None);
    scroll.bind(move || {
        let session = studio.active.get();
        let _ = studio.depth.tick.get();
        if *active.borrow() != session {
            *active.borrow_mut() = session;
            following.set_if_changed(true);
        }
        if following.get() {
            viewport.scroll_to_exact(Vec2::new(0.0, bottom.get()));
        }
    })
}

/// Use the measured content height to follow new rows without delayed retries.
pub(crate) fn measured_feed(
    ui: &Ui,
    scroll: El,
    content: El,
    following: Signal<bool>,
    can_resume: impl Fn() -> bool + 'static,
) -> (El, Rc<std::cell::Cell<f32>>) {
    use std::cell::Cell;
    let end = Rc::new(Cell::new(0.0f32));
    let own_target = Rc::new(Cell::new(None::<f32>));
    let content = {
        let (ui, viewport, end, own_target) =
            (ui.clone(), scroll.clone(), end.clone(), own_target.clone());
        content.on_placed(move |placement| {
            let (Some(content), Some(port)) = (placement, ui.tree().bounds(viewport.id())) else {
                return;
            };
            let bottom = (content.bounds.height() - port.height()).max(0.0);
            if bottom != end.replace(bottom) && following.try_get().unwrap_or(false) {
                own_target.set(Some(bottom));
                viewport.scroll_to_exact(Vec2::new(0.0, bottom));
            }
        })
    };
    let read_back = Rc::new(Cell::new(None::<std::time::Instant>));
    let wheel = read_back.clone();
    let press = read_back.clone();
    let last_y = Cell::new(0.0f32);
    let from_end = end.clone();
    let tail = scroll.clone();
    let scroll = scroll
        .on_wheel(move |_| {
            wheel.set(Some(std::time::Instant::now()));
            false
        })
        .on_pointer(move |event| {
            if event.phase == remedy_ui::input::PointerPhase::Down {
                press.set(Some(std::time::Instant::now()));
            }
            false
        })
        .on_scroll(move |offset| {
            let previous = last_y.replace(offset.y);
            if own_target.take().is_some_and(|target| (target - offset.y).abs() <= 2.0) {
                return;
            }
            if !read_back.get().is_some_and(|at| at.elapsed() < READ_BACK_WINDOW) {
                return;
            }
            if offset.y + 2.0 < previous {
                following.set_if_changed(false);
            } else if offset.y > previous && from_end.get() - offset.y <= 2.0 && can_resume() {
                following.set_if_changed(true);
            }
        })
        .on_key(move |event| {
            if !event.pressed || event.composing {
                return false;
            }
            match event.key {
                Key::Home | Key::PageUp | Key::ArrowUp => {
                    following.set_if_changed(false);
                    false
                }
                Key::End => {
                    following.set_if_changed(true);
                    tail.scroll_to_exact(Vec2::new(0.0, 1.0e9));
                    true
                }
                _ => false,
            }
        })
        .child(content);
    (scroll, end)
}

/// Keep the first mounted row while the user reads back. This lets a new
/// reply append without evicting a row in view from the recent message window.
#[derive(Default)]
pub(crate) struct MessageWindow {
    session: String,
    first: Option<String>,
}

impl MessageWindow {
    pub(crate) fn start<T>(
        &mut self,
        session: &str,
        rows: &[T],
        id: impl Fn(&T) -> &str,
        keep: usize,
        following: bool,
    ) -> usize {
        let preferred = rows.len().saturating_sub(keep);
        let mut start = preferred;
        if !following && self.session == session
            && let Some(first) = &self.first
            && let Some(index) = rows.iter().position(|row| id(row) == first)
        {
            start = index.min(preferred);
        }
        self.first = rows.get(start).map(|row| id(row).to_owned());
        if self.session != session {
            self.session = session.to_owned();
        }
        start
    }
}

/// Count appended messages by ID so loading earlier rows or repainting a
/// streaming reply never adds false unread messages.
#[derive(Default)]
pub(crate) struct UnreadMessages {
    session: String,
    tail: Option<String>,
    settled: usize,
    was_reading: bool,
}

impl UnreadMessages {
    pub(crate) fn observe<T>(
        &mut self,
        session: &str,
        rows: &[T],
        id: impl Fn(&T) -> &str,
        following: bool,
        streaming: bool,
    ) -> usize {
        let same = self.session == session;
        if following || !same || !self.was_reading {
            self.settled = 0;
        } else if let Some(tail) = &self.tail {
            if rows.last().is_some_and(|row| id(row) != tail)
                && let Some(index) = rows.iter().rposition(|row| id(row) == tail)
            {
                self.settled += rows.len() - index - 1;
            }
        } else {
            self.settled += rows.len();
        }
        self.tail = rows.last().map(|row| id(row).to_owned());
        if !same {
            self.session = session.to_owned();
        }
        self.was_reading = !following;
        if following { 0 } else { self.settled + usize::from(streaming) }
    }
}

pub(crate) fn latest_overlay(
    ui: &Ui,
    show_latest: impl Fn() -> bool + 'static,
    count: Signal<usize>,
    idle_label: &'static str,
    count_label: &'static str,
    go: impl Fn() + Clone + 'static,
) -> El {
    let button_ui = ui.clone();
    let colors = ui.theme().colors.clone();
    let button = show(ui, show_latest, move || {
        let label_ui = button_ui.clone();
        w::button(&button_ui, move || {
            let n = count.get();
            if n == 0 {
                messages().text(&label_ui, idle_label)
            } else {
                crate::fmt_ui(&label_ui, count_label, &[("count", (n as i64).into())])
            }
        }, go.clone())
        .variant("quiet")
        .style(tokens::overlay_surface(&colors))
    })
    .enter(tokens::appear(ui))
    .exit(remedy_ui::view::Transition::fade(ui.motion(remedy_ui::view::motion::Pace::Quick)))
    .el();
    w::row(ui)
        .justify(Justify::Center)
        .layout(|l| {
            l.position = Position::Absolute;
            l.inset = Insets { top: AUTO, end: 0.0, bottom: 6.0, start: 0.0 };
        })
        .pass_through()
        .child(button)
}

fn latest_row(ui: &Ui, studio: Studio) -> El {
    let count = Signal::new(0);
    let check = studio.clone();
    let action = studio.clone();
    let stats = RefCell::new(UnreadMessages::default());
    latest_overlay(ui, move || {
        !check.depth.stuck.get()
            && (!check.messages.with(Vec::is_empty) || check.streaming.get())
    }, count, "latest", "latest-unread", move || {
        action.depth.stuck.set_if_changed(true);
        action.depth.tick.update(|n| *n = n.wrapping_add(1));
    }).bind(move || {
        let session = studio.active.get().unwrap_or_default();
        let (following, streaming) = (studio.depth.stuck.get(), studio.streaming.get());
        let unread = studio.messages.with(|rows| stats.borrow_mut().observe(
            &session, rows, |row| &row.id, following, streaming,
        ));
        count.set_if_changed(unread);
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unread_counts_appends_and_a_live_reply_once() {
        let mut stats = UnreadMessages::default();
        fn id<'a>(row: &'a &'static str) -> &'a str { row }
        assert_eq!(stats.observe("s", &["a", "b"], id, true, false), 0);
        assert_eq!(stats.observe("s", &["a", "b"], id, false, false), 0);
        assert_eq!(stats.observe("s", &["old", "a", "b"], id, false, true), 1);
        assert_eq!(stats.observe("s", &["old", "a", "b"], id, false, true), 1);
        assert_eq!(stats.observe("s", &["a", "b", "c", "d"], id, false, false), 2);
        assert_eq!(stats.observe("s", &["a", "b", "c", "d"], id, true, false), 0);
        assert_eq!(stats.observe("other", &["e"], id, false, false), 0);
    }

    #[test]
    fn new_reply_does_not_take_over_while_reading_back() {
        use remedy_ui::testing::TestApp;
        let studio = Studio::preview_chat();
        let preview = studio.clone();
        let mut app = TestApp::window(move |ui, _| {
            ui.root().child(message_list(ui, preview).height(420.0));
        });
        let scroll = app.find(Role::Region, "Chat messages").unwrap();
        studio.depth.stuck.set(false);
        scroll.scroll_to_exact(Vec2::ZERO);
        app.frames(2);
        studio.streaming.set(true);
        studio.partial.set("A live reply".into());
        app.frames(2);
        assert!(!studio.depth.stuck.get());
        assert_eq!(app.ui().unwrap().scroll_offset(scroll.id()).y, 0.0);
        assert!(app.press(Role::Button, "1 new message"));
        app.frames(2);
        assert!(studio.depth.stuck.get());
        assert!(app.find(Role::Button, "1 new message").is_none());
    }

    #[test]
    fn long_numbered_markdown_mounts_every_accessible_item() {
        use remedy_ui::testing::TestApp;

        let body = "Check **the workspace**, compare the output, and read `results.txt`. ".repeat(4);
        let source = (1..=60).map(|n| format!("{n}. {body}")).collect::<Vec<_>>().join("\n");
        let expected_tail = format!("60. {}", body.replace(['*', '`'], "").trim_end());
        let mut app = TestApp::window(move |ui, _| {
            ui.root().child(w::scroll(ui).child(depth::blocks(ui, &source, true, |_, _| {})));
        });
        assert!(app.find_all(Role::ListItem).len() < 60);
        app.frames(36);
        assert_eq!(app.find_all(Role::ListItem).len(), 60);
        assert!(app.find(Role::ListItem, &expected_tail).is_some());
    }

    #[test]
    fn notes_on_the_way_fold_once_the_chat_moves_on() {
        let studio = Studio::preview();
        let mut reply = ChatMessage::plain("r1", "assistant", "All done.");
        reply.steps = (0..3)
            .map(|n| {
                let mut step = crate::work::WorkStep::done(&format!("c{n}"), "bash");
                step.narration = Some(format!("Note number {n}"));
                (step.at, step.done_at) = (Some(1000 + n * 60), Some(1060 + n * 60));
                step
            })
            .collect();
        studio.messages.set(vec![ChatMessage::plain("q1", "user", "Do it"), reply]);
        let preview = studio.clone();
        let mut app = remedy_ui::testing::TestApp::window(move |ui, _| {
            ui.root().child(feed(ui, preview).height(600.0));
        });
        app.frames(3);
        let says = |app: &remedy_ui::testing::TestApp, text: &str| {
            app.reader_view().iter().any(|n| n.name.as_deref().is_some_and(|name| name.contains(text)))
        };
        let line = "Worked · 3m 00s · 3 steps";
        assert!(says(&app, "Note number 1") && !says(&app, line), "open while it is the newest");
        studio.messages.update(|m| m.push(ChatMessage::plain("q2", "user", "Thanks")));
        app.frames(3);
        assert!(!says(&app, "Note number 1") && says(&app, "All done."), "folded, the answer stays");
        assert!(app.press(Role::Button, line));
        app.frames(3);
        assert!(says(&app, "Note number 1"), "a press opens them");
    }

    #[test]
    fn latest_overlay_does_not_move_the_chat_viewport() {
        let studio = Studio::preview();
        studio.messages.set(vec![ChatMessage::plain("one", "user", "First turn")]);
        let preview = studio.clone();
        let mut app = remedy_ui::testing::TestApp::window(move |ui, _| {
            ui.root().child(feed(ui, preview).height(480.0));
        });
        let view = app.find(Role::Region, "Chat messages").unwrap();
        let bounds = view.bounds().unwrap();
        studio.depth.stuck.set(false);
        app.frames(2);
        assert!(app.find(Role::Button, "Latest").is_some());
        assert_eq!(view.bounds().unwrap(), bounds);
        assert!(app.press(Role::Button, "Latest"));
        app.frames(2);
        assert_eq!(view.bounds().unwrap(), bounds);
    }

    #[test]
    fn square_cards_have_room_around_text_and_compact_reduces_it() {
        use remedy_ui::style::Density;
        use remedy_ui::testing::TestApp;

        let bounds = |density| {
            let nodes = Rc::new(RefCell::new(Vec::new()));
            let saved = nodes.clone();
            let mut app = TestApp::window(move |ui, _| {
                let settings = crate::settings::install_preview(ui);
                settings.message_style.set("square".into());
                let mut theme = ui.theme();
                theme.density = density;
                ui.set_theme(theme.clone(), remedy_ui::themes::sheet(&theme));
                let text = w::text(ui, "One message");
                let card = style_message(ui, w::column(ui).child(text.clone()), false);
                ui.root().child(card.clone());
                saved.borrow_mut().extend([card, text]);
            });
            app.frames(2);
            let get = || {
                let nodes = nodes.borrow();
                (nodes[0].bounds().unwrap(), nodes[1].bounds().unwrap())
            };
            let (card, text) = get();
            let inset = text.min.x - card.min.x;
            crate::settings::current().unwrap().message_style.set("plain".into());
            app.frames(2);
            let (plain, plain_text) = get();
            assert!((plain_text.min.x - plain.min.x).abs() < 1.0);
            assert!(card.height() > plain.height() + 9.0);
            crate::settings::forget_current();
            (inset, card.height())
        };
        let cozy = bounds(Density::Comfortable);
        let compact = bounds(Density::Compact);
        assert!(cozy.0 > compact.0 && compact.0 > 8.0);
        assert!(cozy.1 > compact.1 + 9.0);
    }

    #[test]
    fn reactions_update_the_existing_message_and_can_be_replaced_or_removed() {
        let studio = Studio::preview();
        studio.messages.set(vec![ChatMessage::plain("reply", "assistant", "Hello.")]);
        let st = studio.clone();
        let mut app = remedy_ui::testing::TestApp::window(move |ui, _| {
            ui.root().child(reaction_bar(ui, st, "reply".into()));
        });
        for (emoji, name) in [("👍", "Thumbs up"), ("👎", "Thumbs down"), ("❤️", "Heart"), ("💔", "Broken heart")] {
            assert!(app.press(Role::Button, "Add reaction"));
            assert!(app.press(Role::Button, name), "select {name}");
            app.frames(2);
            assert_eq!(current_user_reaction(&studio, "reply"), emoji);
            assert!(app.find(Role::Button, &format!("You reacted {name}. Press to remove.")).is_some());
        }
        assert!(app.press(Role::Button, "You reacted Broken heart. Press to remove."));
        app.frames(2);
        assert_eq!(current_user_reaction(&studio, "reply"), "");
        assert!(app.find(Role::Button, "You reacted Broken heart. Press to remove.").is_none());
    }

    #[test]
    fn both_speakers_can_use_a_wide_chat_pane() {
        use remedy_ui::testing::TestApp;
        use remedy_ui::{AppConfig, WindowSpec};

        let parts = Rc::new(RefCell::new(Vec::new()));
        let output = parts.clone();
        let mut app = TestApp::new(AppConfig::new("Chat widths"), |app| {
            app.open(WindowSpec::new("Chat").size(1225.0, 760.0), move |ui, _| {
                crate::settings::install_preview(ui);
                let studio = Studio::preview();
                for role in ["assistant", "user"] {
                    let text = "A long message can make use of the available chat width. ".repeat(5);
                    let msg = ChatMessage::plain(role, role, text);
                    let row = saved_turn(ui, studio.clone(), &msg, role);
                    let index = usize::from(role == "assistant");
                    let content = ui.tree().children(row.id())[index];
                    output.borrow_mut().push((row.id(), content));
                    ui.root().child(row);
                }
            });
        });
        let ui = app.ui().expect("window");
        let settings = crate::settings::current().expect("settings");
        for style in ["square", "rounded", "plain"] {
            settings.message_style.set(style.into());
            app.frames(3);
            for (row, item) in parts.borrow().iter().copied() {
                let row = ui.tree().bounds(row).expect("chat row");
                let item = ui.tree().bounds(item).expect("speaker content");
                assert!(item.width() > row.width() * 0.9, "{style} used only {item:?} in {row:?}");
                assert!(item.min.x >= row.min.x && item.max.x <= row.max.x + 1.0);
            }
        }
        crate::settings::forget_current();
    }

    #[test]
    #[ignore = "CPU frame timing probe"]
    fn chat_scroll_probe_1080p() {
        use remedy_ui::testing::TestApp;
        use remedy_ui::{AppConfig, WindowSpec};
        use std::time::Instant;

        let studio = Studio::new();
        let follow_latest = studio.depth.stuck.clone();
        let paragraph = "The renderer keeps tiles across scroll frames. **Bold**, `code`, and plain text. ";
        studio.messages.set(
            (0..40)
                .map(|i| {
                    let role = if i % 2 == 0 { "user" } else { "assistant" };
                    ChatMessage::plain(format!("probe-{i}"), role, paragraph.repeat(6))
                })
                .collect(),
        );
        let mut app = TestApp::new(AppConfig::new("Chat scroll probe"), move |app| {
            app.open(WindowSpec::new("Chat").size(1920.0, 1080.0), move |ui, _| {
                ui.root().child(message_list(ui, studio));
            });
        });
        app.frames(3);
        follow_latest.set(false);
        app.frames(1);
        let ui = app.ui().expect("chat window");
        let scroll = app.find(Role::Region, "Chat messages").expect("chat scroller");
        scroll.scroll_to_exact(Vec2::ZERO);
        app.frames(1);
        assert_eq!(ui.scroll_offset(scroll.id()).y, 0.0);
        let mut times = Vec::new();
        for i in 0..60 {
            let target = if i % 2 == 0 { 40.0 } else { 0.0 };
            scroll.scroll_to_exact(Vec2::new(0.0, target));
            let t = Instant::now();
            app.frames(1);
            times.push(t.elapsed().as_secs_f64() * 1000.0);
            assert_eq!(ui.scroll_offset(scroll.id()).y, target);
        }
        times.sort_by(f64::total_cmp);
        println!("1080p CPU chat scroll: median {:.2} ms, p95 {:.2} ms", times[30], times[56]);
        let recorder = remedy_ui::devtools::Recorder::install().expect("trace recorder");
        recorder.start_capture();
        for i in 0..10 {
            let target = if i % 2 == 0 { 40.0 } else { 0.0 };
            scroll.scroll_to_exact(Vec2::new(0.0, target));
            app.frames(1);
            assert_eq!(ui.scroll_offset(scroll.id()).y, target);
        }
        let trace = recorder.stop_capture();
        for phase in ["frame", "layout", "paint", "composite", "raster", "present"] {
            let nanos: u64 =
                trace.slices.iter().filter(|s| s.name == phase).filter_map(|s| s.dur_ns).sum();
            println!("  {phase}: {:.2} ms per sampled frame", nanos as f64 / 10_000_000.0);
        }
    }

    #[test]
    #[ignore = "CPU reply completion timing probe"]
    fn chat_completion_probe_1080p() {
        use remedy_ui::testing::TestApp;
        use remedy_ui::{AppConfig, WindowSpec};
        use std::time::Instant;

        let studio = Studio::new();
        let reply = (1..=40)
            .map(|item| format!("{item}. Remedy performance check item {item}."))
            .collect::<Vec<_>>()
            .join("\n");
        studio.streaming.set(true);
        studio.partial.set(reply.clone());
        let rendered = studio.clone();
        let mut app = TestApp::new(AppConfig::new("Chat completion probe"), move |app| {
            app.open(WindowSpec::new("Chat").size(1920.0, 1080.0), move |ui, _| {
                ui.root().child(message_list(ui, rendered));
            });
        });
        app.frames(3);

        let recorder = remedy_ui::devtools::Recorder::install().expect("trace recorder");
        recorder.start_capture();
        let start = Instant::now();
        studio.finish_assistant(None);
        let finish_ms = start.elapsed().as_secs_f64() * 1000.0;
        let start = Instant::now();
        app.frames(1);
        let frame_ms = start.elapsed().as_secs_f64() * 1000.0;
        let trace = recorder.stop_capture();

        assert!(!studio.streaming.get());
        let items = app.find_all(Role::ListItem);
        assert_eq!(items.len(), 40);
        assert!(studio.messages.with(|messages| messages.last().is_some_and(|m| m.content == reply)));
        println!("1080p CPU completion: state update {finish_ms:.2} ms, next frame {frame_ms:.2} ms");
        for phase in ["frame", "layout", "paint", "composite", "raster", "present"] {
            let nanos: u64 =
                trace.slices.iter().filter(|s| s.name == phase).filter_map(|s| s.dur_ns).sum();
            println!("  {phase}: {:.2} ms", nanos as f64 / 1_000_000.0);
        }
    }

    #[test]
    #[ignore = "repeatable 1080p CPU/GPU latency probe"]
    fn studio_interaction_probe_1080p() {
        use remedy_ui::core::{Size, input::ScrollPhysics};
        use remedy_ui::input::{Buttons, PointerEvent, PointerPhase, WheelEvent};
        use remedy_ui::testing::TestApp;
        use remedy_ui::{AppConfig, WindowSpec};
        use remedy_ui_engine::compositor::Compositor;
        use remedy_ui_engine::render_cpu::CpuCompositor;
        use remedy_ui_engine::render_gpu::{GpuCompositor, GpuContext, GpuRenderer, LadderOptions, Rung};
        use std::time::Instant;

        let mode = std::env::var("REMEDY_TRACE_RENDERER").unwrap_or_else(|_| "cpu".into());
        let mut cpu = CpuCompositor::new();
        let mut gpu = match mode.as_str() {
            "cpu" => None,
            "gpu" => {
                let ladder = LadderOptions::default().rungs(vec![Rung::Primary]);
                let ctx = GpuContext::new(&ladder).expect("hardware GPU adapter");
                let adapter = ctx.adapter.get_info();
                println!("GPU {:?} {}", adapter.backend, adapter.name);
                Some(GpuCompositor::new(GpuRenderer::new(ctx, None), ladder))
            }
            _ => panic!("REMEDY_TRACE_RENDERER must be cpu or gpu"),
        };
        let studio = Studio::preview_chat();
        let text = "This reply has **bold text**, a `code span`, and a paragraph. ".repeat(4);
        studio.messages.set((0..24).map(|n| {
            ChatMessage::plain(format!("probe-{n}"), if n % 2 == 0 { "user" } else { "assistant" }, &text)
        }).collect());
        studio.streaming.set(true);
        let rendered = studio.clone();
        let app = TestApp::new(AppConfig::new("Studio interaction probe"), move |app| {
            app.open(WindowSpec::new("Studio").size(1920.0, 1080.0), move |ui, _| {
                let layout = crate::layout::WorkspaceLayout {
                    right: crate::layout::SlideId::Settings,
                    right_rail: crate::layout::RailMode::Open,
                    right_open: true,
                    right_width: 440,
                    ..crate::layout::WorkspaceLayout::default()
                };
                ui.root().child(crate::shell_with(ui, rendered, crate::rails::WorkspaceChrome::fixed(layout)));
            });
        });
        let ui = app.ui().unwrap();
        let scroll = app.find(Role::Region, "Chat messages").expect("fixture chat");
        let mut comp = Compositor::new(1920, 1080, 1.0, ScrollPhysics::CLAMPED);
        let clock = Instant::now();
        let bg = ui.theme().colors.bg;
        let mut draw = |wheel: Option<WheelEvent>| {
            let now = clock.elapsed();
            let moved = wheel.is_some_and(|wheel| {
                if ui.wheel(&wheel) {
                    return true;
                }
                if let Some(layer) = comp.wheel_at(wheel.position, wheel.delta)
                    && let Some(offset) = comp.scroll_offset(layer)
                {
                    ui.set_scroll_offset(scroll.id(), offset);
                    return true;
                }
                false
            });
            ui.set_frame_time(now);
            if let Some(layers) = ui.frame(Size::new(1920.0, 1080.0), 1.0).layers {
                comp.commit(layers);
            }
            let plan = comp.frame(now);
            if let Some(gpu) = gpu.as_mut() {
                gpu.present_to_kept(&plan, 1920, 1080, bg).expect("GPU frame submission");
            } else {
                cpu.present_frame(&plan, 1920, 1080, bg).expect("CPU frame");
            }
            moved
        };
        for _ in 0..4 { draw(None); }
        let at = scroll.bounds().unwrap().center();
        let mut stream_frames = Vec::new();
        let mut wheel_frames = Vec::new();
        let mut settings_frames = Vec::new();
        let mut reply = String::from("Here are the local checks.\n\n");
        for n in 1..=60 {
            let start = Instant::now();
            reply.push_str(&format!("{n}. {text}\n"));
            studio.partial.set(reply.clone());
            draw(None);
            stream_frames.push(start.elapsed().as_secs_f64() * 1_000.0);
            if n % 5 == 0 {
                let start = Instant::now();
                let delta = if n % 10 == 0 { -96.0 } else { 96.0 };
                let wheel = WheelEvent::new(at, Vec2::new(0.0, delta)).with_precise(true);
                if draw(Some(wheel)) {
                    wheel_frames.push(start.elapsed().as_secs_f64() * 1_000.0);
                }
                let name = if n % 10 == 0 { "General" } else { "Models" };
                let el = app.find(Role::Button, name).expect("settings category");
                let at = el.bounds().unwrap().center();
                let start = Instant::now();
                ui.pointer(&PointerEvent::new(PointerPhase::Down, at).with_buttons(Buttons::PRIMARY));
                ui.pointer(&PointerEvent::new(PointerPhase::Up, at));
                draw(None);
                assert_eq!(crate::settings::current().unwrap().category.get(), name.to_lowercase());
                settings_frames.push(start.elapsed().as_secs_f64() * 1_000.0);
            }
        }
        let mut completion_frames = Vec::new();
        for i in 0..6 {
            let replay = format!("{reply}\nPass {}.", i + 1);
            studio.streaming.set(true);
            studio.partial.set(replay.clone());
            draw(None);
            let start = Instant::now();
            studio.finish_assistant(None);
            draw(None);
            assert!(studio.messages.with(|rows| rows.last().is_some_and(|row| row.content == replay)));
            completion_frames.push(start.elapsed().as_secs_f64() * 1_000.0);
        }
        assert!(wheel_frames.len() >= 10, "fixture must actually scroll");
        let stats = |mut samples: Vec<f64>| {
            samples.sort_by(f64::total_cmp);
            let n = samples.len();
            serde_json::json!({
                "samples": n,
                "p50_ms": samples[n.div_ceil(2) - 1],
                "p95_ms": samples[(n * 95).div_ceil(100) - 1],
                "max_ms": samples[n - 1],
                "over_16_7_ms": samples.iter().filter(|&&ms| ms > 16.7).count(),
            })
        };
        println!("STUDIO_1080P {}", serde_json::json!({
            "renderer": mode,
            "stream": stats(stream_frames),
            "wheel_to_frame": stats(wheel_frames),
            "settings_click_to_frame": stats(settings_frames),
            "markdown_completion": stats(completion_frames),
        }));
        crate::settings::forget_current();
    }

    #[test]
    #[ignore = "requires an explicitly configured loopback RMB runtime"]
    fn rmb_renderer_probe_1080p() {
        use remedy_ui::core::{Size, input::ScrollPhysics};
        use remedy_ui::testing::TestApp;
        use remedy_ui::{AppConfig, WindowSpec};
        use remedy_ui_engine::compositor::Compositor;
        use remedy_ui_engine::render_cpu::CpuCompositor;
        use remedy_ui_engine::render_gpu::{GpuCompositor, GpuContext, GpuRenderer, LadderOptions, Rung};
        use std::sync::mpsc;
        use std::time::{Duration, Instant};

        let origin = std::env::var("REMEDY_API").expect("isolated runtime");
        let url = url::Url::parse(&origin).expect("valid loopback URL");
        assert!(matches!(url.host_str(), Some("127.0.0.1" | "[::1]" | "localhost")));
        let token = std::env::var("REMEDY_API_KEY").expect("isolated runtime token");
        let model = std::env::var("REMEDY_TRACE_RMB_MODEL").expect("local model id");
        let client = crate::runtime::Client::new(&origin, Some(&token));
        let (session_tx, session_rx) = mpsc::channel();
        crate::runtime::create_session(&client, None, move |session| { let _ = session_tx.send(session); });
        let sid = session_rx.recv_timeout(Duration::from_secs(10)).unwrap().unwrap().id;
        let mut cpu = CpuCompositor::new();
        let mut gpu = if std::env::var("REMEDY_TRACE_RENDERER").as_deref() == Ok("gpu") {
            let ladder = LadderOptions::default().rungs(vec![Rung::Primary]);
            let ctx = GpuContext::new(&ladder).expect("hardware GPU");
            let adapter = ctx.adapter.get_info();
            println!("RMB_GPU {:?} {}", adapter.backend, adapter.name);
            Some(GpuCompositor::new(GpuRenderer::new(ctx, None), ladder))
        } else {
            None
        };
        let prompt = "Output exactly 40 numbered lines, one per line, like 1. Remedy performance check item 1. Number the items 1 through 40. No introduction or code block.";
        let studio = Studio::new();
        studio.active.set(Some(sid.clone()));
        studio.streaming.set(true);
        studio.messages.set(vec![ChatMessage::plain("probe-question", "user", prompt)]);
        let rendered = studio.clone();
        let app = TestApp::new(AppConfig::new("RMB rendering probe"), move |app| {
            app.open(WindowSpec::new("Chat").size(1920.0, 1080.0), move |ui, _| {
                ui.root().child(message_list(ui, rendered));
            });
        });
        let ui = app.ui().expect("headless chat");
        let mut comp = Compositor::new(1920, 1080, 1.0, ScrollPhysics::CLAMPED);
        let background = ui.theme().colors.bg;
        let clock = Instant::now();
        let mut draw = || {
            let start = Instant::now();
            let now = clock.elapsed();
            ui.set_frame_time(now);
            if let Some(layers) = ui.frame(Size::new(1920.0, 1080.0), 1.0).layers {
                comp.commit(layers);
            }
            let plan = comp.frame(now);
            let prepared = start.elapsed();
            if let Some(gpu) = gpu.as_mut() {
                gpu.present_to_kept(&plan, 1920, 1080, background).expect("GPU frame");
            } else {
                let _ = cpu.present_frame(&plan, 1920, 1080, background).expect("CPU frame");
            }
            (prepared, start.elapsed() - prepared)
        };
        draw();
        let (tx, rx) = mpsc::channel();
        crate::runtime::stream_message(&client, &sid, prompt, &model, "rmb", WorkMode::Chat, &[], move |kind, data| {
            let _ = tx.send((kind, data));
        });
        let mut frames = Vec::new();
        let finished;
        let completion_phases;
        loop {
            let event = rx.recv_timeout(Duration::from_secs(45)).expect("RMB stream frame");
            let started = Instant::now();
            let mut done = false;
            remedy_ui::reactive::batch(|| {
                for (kind, data) in std::iter::once(event).chain(rx.try_iter()) {
                    assert_ne!(kind, "error", "{data}");
                    studio.on_frame_for(&sid, &kind, &data);
                    done |= kind == "done" || kind == "end";
                }
            });
            let phases = draw();
            let ms = started.elapsed().as_secs_f64() * 1000.0;
            if done {
                finished = ms;
                completion_phases = phases;
                break;
            }
            frames.push(ms);
        }
        let text = studio.messages.with(|items| {
            items.iter().rev().find(|row| row.role == "assistant").expect("finished RMB reply").content.clone()
        });
        frames.sort_by(f64::total_cmp);
        let p95 = frames.get((frames.len().saturating_sub(1) * 95) / 100).copied().unwrap_or_default();
        println!("RMB_1080P frames={} p95={p95:.2} max={:.2} completion={finished:.2} lines={} elapsed={:.2}s",
            frames.len(), frames.last().copied().unwrap_or_default(), text.lines().count(), clock.elapsed().as_secs_f64());
        println!("RMB_COMPLETION prepare={:.2} ms render={:.2} ms",
            completion_phases.0.as_secs_f64() * 1000.0, completion_phases.1.as_secs_f64() * 1000.0);
        assert!(!text.is_empty());
    }

    #[test]
    fn an_empty_live_bubble_gives_way_to_the_activity_line() {
        let studio = Studio::preview_chat_live();
        assert!(live_shows_bubble(&studio), "what she is writing shows");
        studio.partial.set(String::new());
        studio.live_breaks.set(Vec::new());
        assert!(
            !studio.live_steps.get().is_empty(),
            "preview live turn has a running step"
        );
        assert!(!live_shows_bubble(&studio), "no empty bubble while a step runs");
    }
}
