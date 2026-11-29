//! Grove's conversation: the feed, starters, the attachment rail, and the talk bar.
//!
//! Enter sends. Shift+Enter breaks the line. A live turn with no attachment
//! steers instead of starting another turn. "I want to …" on Home plants a goal
//! inside `begin_send`.

use std::cell::Cell;
use std::rc::Rc;

use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::input::Key;
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::style::StylePatch;
use remedy_ui::text::{RichText, TextStylePatch};
use remedy_ui::widgets as w;
use remedy_ui::{App, El, Ui, show};

use crate::studio::Conn;

use super::api::Attachment;
use super::logic::{self, StoryMessage, TodoRow};
use super::state::Grove;

/// Which room the talk bar belongs to.
pub(super) enum RoomKind {
    /// Home plots. "I want to …" plants.
    Home,
    /// Alongside, on Home or in a goal. Home still plants.
    Alongside,
    /// A goal room. The id is read once for the placeholder.
    Goal(String),
}

pub(super) fn pane(ui: &Ui, grove: Grove, app: Option<App>, kind: RoomKind) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let notebook = crate::tokens::workspace_style() == crate::tokens::WorkspaceStyle::Notebook;
    w::column(ui)
        .gap(if notebook { unit * 2.0 } else { unit })
        .padding(Insets::all(if notebook { unit } else { 0.0 }))
        .layout(|l| {
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
            l.min_width = Length::Px(0.0);
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
        })
        .style(crate::tokens::panel_surface(&colors))
        .child(feed(ui, grove.clone(), &kind))
        .child(errors(ui, grove.clone()))
        .child(attach_rail(ui, grove.clone()))
        .child(turn_line(ui, grove.clone()))
        .child(composer(ui, grove, app, kind))
}

fn feed(ui: &Ui, grove: Grove, kind: &RoomKind) -> El {
    let theme = ui.theme();
    let unit = theme.spacing.unit;
    let list = w::column(ui)
        .gap(crate::tokens::density_spacing(theme.density, 7.0, 17.0))
        .padding(Insets::symmetric(
            crate::tokens::density_spacing(theme.density, 7.0, 15.0),
            unit * 2.0,
        ))
        .layout(|l| l.width = Length::Percent(1.0));
    // Only the latest messages are built (as in Studio): a long conversation
    // cost by what was built, and every streamed word laid all of it out.
    let shown = Signal::new(crate::depth::RECENT_MESSAGES);
    let following = Signal::new(true);
    let hidden = Signal::new(0usize);
    let recent: Signal<Vec<StoryMessage>> = Signal::new(Vec::new());
    let _ = list.clone().bind({
        let (g, shown, hidden, recent) = (grove.clone(), shown.clone(), hidden.clone(), recent.clone());
        let last_session = std::cell::RefCell::new(String::new());
        let window = std::cell::RefCell::new(crate::chat::MessageWindow::default());
        move || {
            // Another conversation opens at its latest messages again.
            let session = g.session_id.get();
            if *last_session.borrow() != session {
                *last_session.borrow_mut() = session.clone();
                shown.set_if_changed(crate::depth::RECENT_MESSAGES);
            }
            let keep = shown.get().max(1);
            let following = following.get();
            let (rows, left_out) = g.messages.with(|all| {
                let cut = window.borrow_mut().start(&session, all, |row| &row.id, keep, following);
                (all[cut..].to_vec(), cut)
            });
            hidden.set_if_changed(left_out);
            let _ = recent.try_set(rows);
        }
    });
    let earlier = show(ui, {
        let hidden = hidden.clone();
        move || hidden.get() > 0
    }, {
        let (ui, shown, hidden) = (ui.clone(), shown.clone(), hidden.clone());
        move || {
            let (shown, hidden) = (shown.clone(), hidden.clone());
            w::row(&ui)
                .justify(Justify::Center)
                .layout(|l| l.width = Length::Percent(1.0))
                .child(
                    w::button(
                        &ui,
                        move || format!("Show earlier messages ({} more)", hidden.get()),
                        move || shown.update(|n| *n += crate::depth::EARLIER_STEP),
                    )
                    .variant("quiet"),
                )
        }
    })
    .el();
    w::for_each(&list, recent, |m: &StoryMessage| m.id.clone(), {
        let ui = ui.clone();
        let g = grove.clone();
        move |m| message_row(&ui, &g, m)
    });
    let partial = {
        let watch = grove.clone();
        let body = grove.clone();
        show(ui, move || watch.streaming.get(), {
            let ui = ui.clone();
            let g = body;
            move || {
                let who = g.partner();
                let (g_think, g_text) = (g.clone(), g.clone());
                her_column(&ui, &who)
                    .child(crate::chat::thinking_row(&ui, move || g_think.thinking.get(), true))
                    .child(w::text(&ui, "").selectable(true).text(move || {
                        let t = g_text.partial.get();
                        let quiet = g_text.thinking.get().trim().is_empty() && g_text.process.get().is_empty();
                        plain_rich(if t.is_empty() && quiet { "…" } else { &t })
                    }))
            }
        })
        .el()
    };
    let content = w::column(ui)
        .fill_width()
        .child(earlier)
        .child(list)
        .child(partial)
        .child(feed_extras(ui, grove.clone(), kind))
        .child(empty_state(ui, grove.clone(), kind));
    let scroll = w::scroll(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
        })
        .semantics(Semantics::new(Role::Region).label("Chat feed"));
    let (scroll, end) = crate::chat::measured_feed(ui, scroll, content, following, || true);
    let viewport = scroll.clone();
    let go_latest = move || {
        following.set_if_changed(true);
        viewport.scroll_to_exact(remedy_ui::core::Vec2::new(0.0, end.get()));
    };
    let read = grove.clone();
    let resume = go_latest.clone();
    let active = std::cell::RefCell::new(None);
    let scroll = scroll.bind(move || {
        let state = (read.session_id.get(), read.follow_chat.get());
        if active.borrow().as_ref() != Some(&state) {
            *active.borrow_mut() = Some(state);
            resume();
        }
    });
    let unread = Signal::new(0);
    let stats = std::cell::RefCell::new(crate::chat::UnreadMessages::default());
    let latest = crate::chat::latest_overlay(
        ui, move || !following.get(), unread, "latest", "latest-unread", go_latest,
    ).bind(move || {
        let session = grove.session_id.get();
        let (following, streaming) = (following.get(), grove.streaming.get());
        let next = grove.messages.with(|rows| stats.borrow_mut().observe(
            &session, rows, |row| &row.id, following, streaming,
        ));
        unread.set_if_changed(next);
    });
    w::column(ui)
        .fill_width()
        .grow(1.0)
        .layout(|l| {
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
        })
        .child(scroll)
        .child(latest)
}

fn message_row(ui: &Ui, grove: &Grove, msg: &StoryMessage) -> El {
    if msg.reverted || (msg.content.trim().is_empty() && msg.tool_calls.is_empty()) {
        return ui.el("grove-skip");
    }
    let user = msg.role == "user";
    let text = if user {
        logic::strip_about_child(&msg.content)
    } else {
        msg.content.clone()
    };
    let who = if user {
        let n = grove.studio.user_name.get();
        if n.trim().is_empty() { "You".into() } else { n }
    } else {
        grove.partner()
    };
    let row = if user {
        bubble(ui, &who, user, move || plain_rich(&text))
    } else {
        let g = grove.clone();
        let mut col = her_column(ui, &who);
        if !text.trim().is_empty() {
            col = col.child(crate::depth::blocks(ui, &text, true, move |src, image| g.studio.depth.show_image(src, image)));
        }
        col
    };
    // When it was said, on hover.
    if let Some(at) = crate::time::parse_rfc3339(&msg.created_at) {
        w::tooltip(&row, crate::time::clock(ui.local_time_at(at).local_seconds()));
    }
    row
}

fn bubble(ui: &Ui, who: &str, user: bool, text: impl Fn() -> RichText + 'static) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let who_owned = who.to_string();
    let body = w::column(ui)
        .gap(unit * 0.5)
        .layout(|l| {
            l.min_width = Length::Px(0.0);
            l.shrink = 1.0;
        })
        .child(w::text(ui, who_owned.clone()).variant("muted"))
        .child(w::text(ui, "").text(text).selectable(true));
    let body = crate::chat::style_message(ui, body, user);
    let row = w::row(ui)
        .align(Align::End)
        .gap(unit)
        .layout(|l| l.width = Length::Percent(1.0));
    let mark = w::avatar(ui, &who_owned, 28.0, if user { colors.accent } else { colors.card });
    if user {
        row.justify(Justify::End).child(body).child(mark)
    } else {
        row.justify(Justify::Start).child(mark).child(body)
    }
}

/// Her name and reply, using the same message style as Studio.
fn her_column(ui: &Ui, who: &str) -> El {
    let unit = ui.theme().spacing.unit;
    let column = w::column(ui)
        .gap(unit)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.shrink = 1.0;
        })
        .child(w::text(ui, who.to_string()).variant("muted"));
    crate::chat::style_message(ui, column, false)
}

fn plain_rich(text: &str) -> RichText {
    let mut rich = RichText::new();
    let mut code = TextStylePatch::default();
    code.families = Some(vec!["AhmiPrint".into()]);
    code.weight = Some(600.0);
    for (i, line) in text.split('\n').enumerate() {
        if i > 0 {
            rich.push_text("\n");
        }
        let mut is_code = false;
        for part in line.split('`') {
            if !part.is_empty() {
                if is_code {
                    rich.push_styled(part, code.clone());
                } else {
                    rich.push_text(part);
                }
            }
            is_code = !is_code;
        }
    }
    rich
}

/// Her list and the steps she is on, under the conversation. On the desktop's
/// home they are in the left column ("Right now") instead, so the chat stays
/// a conversation.
fn feed_extras(ui: &Ui, grove: Grove, kind: &RoomKind) -> El {
    if !grove.phone && matches!(kind, RoomKind::Home) {
        return w::column(ui);
    }
    w::column(ui)
        .child(todo_block(ui, grove))
}

pub(super) fn todo_block(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(
        ui,
        move || logic::todos_open(&g.todos.get()),
        {
            let ui = ui.clone();
            let grove = grove.clone();
            move || {
                let col = w::column(&ui).gap(ui.theme().spacing.unit);
                w::for_each(&col, grove.todos, |t: &TodoRow| t.id.clone(), {
                    let ui = ui.clone();
                    move |t| {
                        let mark = logic::todo_mark(&t.status);
                        let line = if mark.is_empty() {
                            t.content.clone()
                        } else {
                            format!("{mark} {}", t.content)
                        };
                        w::text(&ui, line)
                    }
                })
            }
        },
    )
    .el()
}

fn empty_state(ui: &Ui, grove: Grove, kind: &RoomKind) -> El {
    let starters: &'static [(&str, &str)] = match kind {
        RoomKind::Goal(_) => logic::goal_starters(),
        _ => logic::home_starters(),
    };
    let face_in_sidebar = !grove.phone && matches!(kind, RoomKind::Home)
        && grove.visiting.get().is_none();
    let g = grove.clone();
    show(
        ui,
        move || {
            g.messages.get().is_empty() && g.partial.get().is_empty() && !g.streaming.get()
        },
        {
            let ui = ui.clone();
            let grove = grove.clone();
            move || {
                let unit = ui.theme().spacing.unit;
                let colors = ui.theme().colors.clone();
                let g = grove.clone();
                let size = crate::theme_pack::layout().presence_home;
                let title = w::text(&ui, "")
                    .text_align(remedy_ui::style::TextAlign::Center)
                    .text(move || greeting_title(&g))
                    .style(
                        crate::tokens::typo(crate::tokens::HERO)
                            .foreground(colors.text),
                    )
                    .layout(|l| {
                        l.width = Length::Percent(1.0);
                        l.min_width = Length::Px(0.0);
                    });
                let sub = w::text(
                    &ui,
                    "A goal, an errand, a receipt, a bug — tell me, and I’ll take it from here.",
                )
                .text_align(remedy_ui::style::TextAlign::Center)
                .style(crate::tokens::typo(crate::tokens::BODY).foreground(colors.muted))
                .layout(|l| {
                    l.max_width = Length::Px(400.0);
                    l.width = Length::Percent(1.0);
                    l.min_width = Length::Px(0.0);
                });
                let hints = w::text(&ui, hint_line(&grove.agent_gender.get()))
                    .text_align(remedy_ui::style::TextAlign::Center)
                    .style(crate::tokens::typo(crate::tokens::META).foreground(colors.muted))
                    .layout(|l| {
                        l.max_width = Length::Px(416.0);
                        l.width = Length::Percent(1.0);
                    });
                let mut row = w::wrap(&ui)
                    .gap(unit)
                    .justify(Justify::Center)
                    .layout(|l| l.width = Length::Percent(1.0));
                for (label, text) in starters {
                    let label = (*label).to_string();
                    let text = (*text).to_string();
                    let g = grove.clone();
                    let b = w::button(&ui, label, move || starter(&g, &text))
                        .variant("quiet")
                        .style(crate::tokens::chip(&colors, false));
                    row = row.child(b);
                }
                let mut panel = w::column(&ui)
                    .align(Align::Center)
                    .gap(unit * 3.0)
                    .padding(Insets::all(unit * 5.0))
                    .layout(|l| {
                        l.width = Length::Percent(1.0);
                        l.max_width = Length::Px(crate::tokens::BUBBLE_MAX);
                        l.min_width = Length::Px(0.0);
                    })
                    .style(crate::tokens::presence_frame(&colors));
                if !face_in_sidebar {
                    let studio = grove.studio.clone();
                    panel = panel.child(crate::presence::swap(
                        &ui,
                        move || crate::presence::from_studio(&studio),
                        size,
                    ));
                }
                let panel = panel
                    .child(title)
                    .child(sub)
                    .child(row)
                    // The hint line is keyboard shortcuts.
                    .child(if grove.phone { ui.el("grove-no-hints") } else { hints });
                w::column(&ui)
                    .align(Align::Center)
                    .justify(Justify::Center)
                    .layout(|l| {
                        l.width = Length::Percent(1.0);
                        l.grow = 1.0;
                        l.min_height = Length::Px(0.0);
                    })
                    .child(panel)
            }
        },
    )
    .el()
}

fn starter(grove: &Grove, text: &str) {
    if logic::starter_prefills(text) {
        grove.prefill.set(Some(text.to_string()));
        grove.focus_composer();
    } else {
        let _ = grove.begin_send(text.to_string());
    }
}

fn greeting_title(grove: &Grove) -> String {
    // messages().text needs a Ui, but this is a plain string helper used
    // from a text closure. The English defaults match en-US.ftl hello keys.
    let hello = match logic::hello_key(grove.hour()) {
        "grove-hello-late" => "Good evening",
        "grove-hello-morning" => "Good morning",
        "grove-hello-afternoon" => "Good afternoon",
        _ => "Good evening",
    };
    let name = grove.studio.user_name.get();
    match name.split_whitespace().next() {
        Some(first) if !first.is_empty() => format!("{hello}, {first}"),
        _ => hello.to_string(),
    }
}

fn hint_line(_gender: &str) -> String {
    "Enter send · Shift+Enter new line · Attach · Speak · Enter steers mid-work".into()
}

fn steer_label(gender: &str) -> String {
    match gender.to_ascii_lowercase().as_str() {
        "male" => "Steer — he takes it in without stopping".into(),
        "neutral" => "Steer — they take it in without stopping".into(),
        _ => "Steer — she takes it in without stopping".into(),
    }
}

fn errors(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(
        ui,
        move || {
            !g.plant_error.get().is_empty()
                || !g.mic_error.get().is_empty()
                || !g.attach_error.get().is_empty()
        },
        {
            let ui = ui.clone();
            let g = grove.clone();
            move || {
                w::text(&ui, "").variant("error").text({
                    let g = g.clone();
                    move || {
                        let plant = g.plant_error.get();
                        let mic = g.mic_error.get();
                        let attach = g.attach_error.get();
                        if !plant.is_empty() {
                            plant
                        } else if !mic.is_empty() {
                            mic
                        } else {
                            attach
                        }
                    }
                })
            }
        },
    )
    .el()
}

fn attach_rail(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(
        ui,
        move || !g.attachments.get().is_empty() || g.uploading.get(),
        {
            let ui = ui.clone();
            let grove = grove.clone();
            move || {
                let row = w::row(&ui).gap(ui.theme().spacing.unit);
                w::for_each(&row, grove.attachments, |a: &Attachment| format!("{}:{}", a.path, a.name), {
                    let ui = ui.clone();
                    let g = grove.clone();
                    move |a| {
                        let name = a.name.clone();
                        let idx_name = name.clone();
                        let g2 = g.clone();
                        w::row(&ui)
                            .align(Align::Center)
                            .gap(crate::tokens::space() * 1.0)
                            .child(w::text(&ui, name))
                            .child(w::button(&ui, "Remove", move || {
                                let list = g2.attachments.get();
                                if let Some(i) = list.iter().position(|x| x.name == idx_name) {
                                    g2.remove_attachment(i);
                                }
                            }))
                    }
                });
                let g = grove.clone();
                let uploading = show(&ui, move || g.uploading.get(), {
                    let ui = ui.clone();
                    move || w::text(&ui, "uploading…").variant("muted")
                })
                .el();
                w::column(&ui).child(row).child(uploading)
            }
        },
    )
    .el()
}

fn turn_line(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(
        ui,
        move || g.waiting_on_you() || g.streaming.get(),
        {
            let ui = ui.clone();
            let g = grove.clone();
            move || {
                let g = g.clone();
                w::text(&ui, "").variant("muted").text(move || {
                    if g.waiting_on_you() {
                        "Waiting for you…".to_string()
                    } else {
                        "Working…".to_string()
                    }
                })
            }
        },
    )
    .el()
}

fn ready(grove: &Grove) -> bool {
    grove.local_only || matches!(grove.studio.conn.get(), Conn::Ready)
}

fn placeholder_for(grove: &Grove, kind: &RoomKind) -> String {
    match kind {
        RoomKind::Home => "Tell me anything — a goal, an errand, a receipt, a bug…".into(),
        RoomKind::Alongside => "Tell me what to do — I’ll drive, you watch.".into(),
        RoomKind::Goal(id) => {
            let title = grove
                .goal(id)
                .map(|g| g.title)
                .filter(|t| !t.is_empty())
                .unwrap_or_else(|| "this plot".into());
            format!("Talk inside “{title}” — attach anything…")
        }
    }
}

fn composer(ui: &Ui, grove: Grove, app: Option<App>, kind: RoomKind) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let line = colors.line.unwrap_or(colors.accent.mix_oklab(colors.bg, 0.65));
    let placeholder = placeholder_for(&grove, &kind);
    let field = w::text_area(ui, "Talk to Remedy")
        .placeholder(placeholder)
        .submit_on_enter(true);
    let f_change = field.clone();
    let g_change = grove.clone();
    let field = field.on_change(move || {
        let text = f_change.value();
        g_change.draft_empty.set(text.trim().is_empty());
        crate::presence::note_typing(&g_change.studio, !text.trim().is_empty());
        g_change.composer_value.set(text);
    });
    // Enter sends. Shift+Enter stays a newline (the field keeps it). A composing
    // Enter is an IME confirm, not a send.
    let f_key = field.clone();
    let g_key = grove.clone();
    field.intercept_keys(move |e| {
        if !e.pressed || e.composing || e.key != Key::Enter {
            return false;
        }
        if e.modifiers.shift {
            return false;
        }
        send_field(&g_key, &f_key);
        true
    });

    let seen = Rc::new(Cell::new(grove.focus_nonce.get()));
    let el = field.el();
    let el_bind = el.clone();
    let f_bind = field.clone();
    let g_bind = grove.clone();
    let el = el.bind(move || {
        if let Some(text) = g_bind.prefill.get() {
            f_bind.set_value(&text);
            g_bind.prefill.set(None);
            g_bind.draft_empty.set(text.trim().is_empty());
            el_bind.focus();
        }
        let n = g_bind.focus_nonce.get();
        if n != seen.get() {
            seen.set(n);
            if n > 0 {
                el_bind.focus();
            }
        }
    });
    let g_dis = grove.clone();
    let el = el.disabled(move || !ready(&g_dis));

    // Idle copy lives in the field's placeholder. This line is only the
    // connecting and steer states, which replace that placeholder on desktop.
    let hint = show(
        ui,
        {
            let g = grove.clone();
            move || !ready(&g) || g.streaming.get()
        },
        {
            let ui = ui.clone();
            let g = grove.clone();
            move || {
                let g = g.clone();
                w::text(&ui, "").variant("muted").text(move || {
                    if !ready(&g) {
                        "Connecting…".to_string()
                    } else {
                        "Steer me — say it and I fold it in as I go".to_string()
                    }
                })
            }
        },
    )
    .el();

    let g_att = grove.clone();
    let app_att = app.clone();
    let attach = w::button(ui, "Attach", move || {
        if let Some(app) = &app_att {
            g_att.pick_files(app);
        } else {
            g_att
                .attach_error
                .set("The file picker is not available in this preview.".into());
        }
    })
    .semantics(Semantics::new(Role::Button).label("Attach a file, receipt, or image").action(Action::Click));

    let g_mic = grove.clone();
    let mic = w::button(
        ui,
        {
            let g = grove.clone();
            move || {
                if g.mic_on.get() {
                    "Stop".to_string()
                } else {
                    "Speak".to_string()
                }
            }
        },
        move || g_mic.mic(),
    )
        .semantics({
            let g = grove.clone();
            move || {
                let label = if g.mic_on.get() {
                    "Stop listening"
                } else {
                    "Speak instead of typing"
                };
                Semantics::new(Role::Button).label(label).action(Action::Click)
            }
        });

    let g_stop = grove.clone();
    let stop = show(ui, move || g_stop.streaming.get(), {
        let ui = ui.clone();
        let g = grove.clone();
        move || {
            let g = g.clone();
            w::button(&ui, "Stop reply", move || g.stop())
        }
    })
    .el();

    let g_go = grove.clone();
    let f_go = field.clone();
    let send = w::button(
        ui,
        {
            let g = grove.clone();
            move || {
                if g.streaming.get() {
                    "Steer".to_string()
                } else {
                    "Send".to_string()
                }
            }
        },
        move || send_field(&g_go, &f_go),
    )
    .disabled({
        let g = grove.clone();
        move || {
            let no_files = g.attachments.get().is_empty();
            g.busy_ui.get() || g.uploading.get() || (g.draft_empty.get() && no_files)
        }
    })
    .semantics({
        let g = grove.clone();
        move || {
            let label = if g.streaming.get() {
                steer_label(&g.agent_gender.get())
            } else {
                "Send".into()
            };
            Semantics::new(Role::Button).label(label).action(Action::Click)
        }
    });

    let shell = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .padding(Insets::all(unit * 1.5))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_height = Length::Px(52.0);
            l.shrink = 0.0;
        })
        .style(match crate::tokens::workspace_style() {
            crate::tokens::WorkspaceStyle::Workbench => StylePatch::new()
                .background(colors.panel)
                .radius(ui.theme().radii.large)
                .border(line)
                .border_width(1.0),
            crate::tokens::WorkspaceStyle::Open => StylePatch::new().border_side(
                remedy_ui::style::BorderEdge::Top,
                remedy_ui::style::BorderSide::new(1.0, line),
            ),
            crate::tokens::WorkspaceStyle::Notebook => crate::tokens::raised_surface(&colors),
        })
        // Files and the microphone belong to the PC Remedy runs on. The
        // phone's own keyboard already takes dictation.
        .child(if grove.phone { ui.el("grove-no-attach") } else { attach })
        .child(el.layout(|l| {
            l.grow = 1.0;
            l.shrink = 1.0;
            l.min_width = Length::Px(0.0);
        }))
        .child(if grove.phone { ui.el("grove-no-mic") } else { mic })
        .child(stop)
        .child(send);

    w::column(ui)
        .gap(unit)
        .padding(Insets {
            top: unit,
            end: unit * 2.0,
            bottom: unit * 2.0,
            start: unit * 2.0,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.shrink = 0.0;
        })
        .child(hint)
        .child(shell)
}

fn send_field(grove: &Grove, field: &remedy_ui::TextField) {
    let text = field.value();
    if grove.begin_send(text) {
        field.set_value("");
        grove.draft_empty.set(true);
        grove.composer_value.set(String::new());
    }
}


