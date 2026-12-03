//! Studio's conversation history. Build only the markers near the viewport.

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;

use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::{Insets, ScrollbarVisibility, Vec2};
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::style::{BorderEdge, BorderSide, StylePatch};
use remedy_ui::view::ElementId;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

use crate::studio::{ChatMessage, Studio};

const STRIP_WIDTH: f32 = 18.0;
const MARK_HEIGHT: f32 = 16.0;

#[derive(Clone, PartialEq, serde::Deserialize)]
struct Turn {
    id: String,
    number: usize,
    title: String,
    reply: String,
}

fn snippet(text: &str, limit: usize) -> String {
    let mut text = text
        .split_whitespace()
        .flat_map(|word| word.chars().chain(std::iter::once(' ')));
    let mut preview: String = text.by_ref().take(limit).collect();
    let trimmed = preview.trim_end().len();
    preview.truncate(trimmed);
    if text.any(|c| !c.is_whitespace()) {
        preview.push('…');
    }
    preview
}

fn turns(messages: &[ChatMessage]) -> Vec<Turn> {
    let mut turns: Vec<Turn> = Vec::new();
    for msg in messages {
        if msg.streaming {
            continue;
        }
        match msg.role.as_str() {
            "user" => turns.push(Turn {
                id: msg.id.clone(),
                number: turns.len() + 1,
                title: snippet(&msg.content, 82),
                reply: String::new(),
            }),
            "assistant" => {
                if let Some(turn) = turns.last_mut() {
                    let reply = snippet(&msg.content, 180);
                    if !reply.is_empty() {
                        turn.reply = reply;
                    }
                }
            }
            _ => {}
        }
    }
    turns.reverse();
    turns
}

#[derive(Clone)]
pub(crate) struct History {
    rows: Rc<RefCell<HashMap<String, ElementId>>>,
    viewport: Rc<Cell<Option<ElementId>>>,
    content: Rc<Cell<Option<ElementId>>>,
    pending: Rc<RefCell<Option<String>>>,
    selected: Signal<Option<String>>,
    request: Signal<u64>,
}

impl History {
    pub(crate) fn new() -> Self {
        Self {
            rows: Rc::default(),
            viewport: Rc::default(),
            content: Rc::default(),
            pending: Rc::default(),
            selected: Signal::new(None),
            request: Signal::new(0),
        }
    }

    pub(crate) fn attach(&self, viewport: &El) {
        self.viewport.set(Some(viewport.id()));
    }

    pub(crate) fn anchor(&self, row: El, id: String) -> El {
        let eid = row.id();
        self.rows.borrow_mut().insert(id.clone(), eid);
        let row = if self.pending.borrow().as_deref() == Some(id.as_str()) {
            let history = self.clone();
            let ui = row.ui().clone();
            row.on_placed(move |_| history.finish_jump(&ui))
        } else {
            row
        };
        let gone = self.rows.clone();
        row.on_removed(move || {
            let mut rows = gone.borrow_mut();
            if rows.get(&id) == Some(&eid) {
                rows.remove(&id);
            }
        })
    }

    pub(crate) fn follow_layout(&self, content: El) -> El {
        self.content.set(Some(content.id()));
        let history = self.clone();
        let ui = content.ui().clone();
        content.on_placed(move |_| history.finish_jump(&ui))
    }

    fn finish_jump(&self, ui: &Ui) {
        let target = {
            let pending = self.pending.borrow();
            pending
                .as_ref()
                .and_then(|id| self.rows.borrow().get(id).copied())
        };
        if let Some(bounds) = target.and_then(|id| ui.tree().bounds(id))
            && self.reveal(ui, bounds.min.y)
        {
            self.pending.borrow_mut().take();
        }
    }

    fn reveal(&self, ui: &Ui, top: f32) -> bool {
        let Some(port) = self.viewport.get() else {
            return false;
        };
        let Some(content) = self.content.get().and_then(|id| ui.tree().bounds(id)) else {
            return false;
        };
        // The message and its content column share the same scroll transform.
        let offset = ui.scroll_offset(port);
        ui.element(port)
            .scroll_to_exact(Vec2::new(offset.x, (top - content.min.y - 8.0).max(0.0)));
        true
    }

    fn jump(&self, ui: &Ui, studio: &Studio, turn: &Turn) {
        let ticket = self.request.get().wrapping_add(1);
        self.request.set(ticket);
        studio.depth.stuck.set(false);
        self.selected.set(Some(turn.id.clone()));
        let row = self.rows.borrow().get(&turn.id).copied();
        if let Some(bounds) = row.and_then(|id| ui.tree().bounds(id))
            && self.reveal(ui, bounds.min.y)
        {
            self.pending.borrow_mut().take();
            return;
        }
        *self.pending.borrow_mut() = Some(turn.id.clone());
        if let Some(needed) = studio.messages.with(|rows| {
            rows.iter()
                .position(|row| row.id == turn.id)
                .map(|index| rows.len() - index)
        }) {
            studio.history_window.set(None);
            studio
                .depth
                .shown
                .update(|shown| *shown = (*shown).max(needed));
            return;
        }
        let (Some(client), Some(sid), Ok(wake)) = (
            studio.runtime(),
            studio.active.get(),
            remedy_ui::reactive::waker(),
        ) else {
            return;
        };
        let path = format!(
            "sessions/{}/history/{}",
            crate::runtime::encode_path_seg(&sid),
            crate::runtime::encode_path_seg(&turn.id)
        );
        let request = self.request;
        let st = studio.clone();
        let target = turn.id.clone();
        crate::depth::api::spawn_json(
            &client,
            remedy_ui::net::Request::get(&path),
            move |result| {
                let rows = result
                    .ok()
                    .map(|value| crate::runtime::parse_messages(&value));
                let _ = wake.post(move || {
                    if request.try_get().ok() != Some(ticket)
                        || st.active.get().as_deref() != Some(sid.as_str())
                        || st.depth.stuck.get()
                    {
                        return;
                    }
                    if let Some(rows) = rows.filter(|rows| rows.iter().any(|row| row.id == target))
                    {
                        st.history_window.set(Some(rows));
                    } else {
                        st.depth
                            .notice
                            .set(crate::tr("chat-history-retry", &[]));
                    }
                });
            },
        );
    }

    pub(crate) fn strip(&self, ui: &Ui, studio: Studio) -> El {
        let items = Signal::new(Vec::<Turn>::new());
        let remote = Signal::new(None::<Vec<Turn>>);
        let index_request = Signal::new(0u64);
        let host = ui.el("conversation_history").layout(|l| {
            l.height = Length::Percent(1.0);
            l.min_height = Length::Px(0.0);
            l.shrink = 0.0;
        });
        let history = self.clone();
        let read = studio.clone();
        let shown_session = RefCell::new(None);
        let last_refresh = RefCell::new(None);
        let host = host.bind(move || {
            let session = read.active.get();
            if *shown_session.borrow() != session {
                *shown_session.borrow_mut() = session.clone();
                history.selected.set(None);
                history.pending.borrow_mut().take();
                read.history_window.set(None);
                remote.set(None);
            }
            if read.depth.stuck.get() && read.history_window.with(Option::is_some) {
                read.history_window.set(None);
            }
            if let Some(saved) = remote.get() {
                items.set_if_changed(saved);
            } else {
                items.set_if_changed(read.messages.with(|messages| turns(messages)));
            }
            let refresh = Some((
                session.clone(),
                read.messages
                    .with(|rows| rows.last().map(|row| row.id.clone())),
                read.streaming.get(),
            ));
            if *last_refresh.borrow() == refresh {
                return;
            }
            let (Some(client), Some(sid), Ok(wake)) =
                (read.runtime(), session, remedy_ui::reactive::waker())
            else {
                return;
            };
            *last_refresh.borrow_mut() = refresh;
            let ticket = index_request
                .get_untracked()
                .unwrap_or_default()
                .wrapping_add(1);
            index_request.set(ticket);
            let path = format!("sessions/{}/history", crate::runtime::encode_path_seg(&sid));
            let read = read.clone();
            crate::depth::api::spawn_get_again(
                &client,
                path,
                move |result| {
                    let Ok(mut value) = result else { return };
                    let Ok(mut turns) = serde_json::from_value::<Vec<Turn>>(value["turns"].take())
                    else {
                        return;
                    };
                    for turn in &mut turns {
                        turn.title = snippet(&turn.title, 92);
                        turn.reply = snippet(&turn.reply, 190);
                    }
                    turns.reverse();
                    let _ = wake.post(move || {
                        if index_request.try_get().ok() != Some(ticket)
                            || read.active.get().as_deref() != Some(sid.as_str())
                        {
                            return;
                        }
                        remote.set(Some(turns));
                    });
                },
            );
        });
        let ui_list = ui.clone();
        let history = self.clone();
        host.child(
            show(
                ui,
                move || items.with(|list| list.len() > 1),
                move || {
                    let u = ui_list.clone();
                    let history = history.clone();
                    let studio = studio.clone();
                    let colors = ui_list.theme().colors.clone();
                    w::virtual_list(
                        &ui_list,
                        crate::tr("chat-history-label", &[]),
                        items,
                        MARK_HEIGHT,
                        move |index, turn| history.mark(&u, &studio, turn.clone(), index == 0),
                    )
                    .layout(|l| {
                        l.width = Length::Px(STRIP_WIDTH);
                        l.height = Length::Percent(1.0);
                        l.min_height = Length::Px(0.0);
                        l.shrink = 0.0;
                    })
                    .style(
                        StylePatch::new()
                            .scrollbar_visibility(ScrollbarVisibility::Never)
                            .border_side(
                                BorderEdge::Start,
                                BorderSide::new(1.0, colors.muted.with_alpha(0.16)),
                            ),
                    )
                },
            )
            .el(),
        )
    }

    fn mark(&self, ui: &Ui, studio: &Studio, turn: Turn, newest: bool) -> El {
        let title: String = if turn.title.is_empty() {
            crate::tr("chat-history-message", &[])
        } else {
            turn.title.clone()
        };
        let label = crate::tr("chat-history-turn-title", &[("number", turn.number.into()), ("title", title.as_str().into())]);
        let preview_turn = turn.clone();
        let hot = Signal::new(false);
        let selected = self.selected;
        let id = turn.id.clone();
        let colors = ui.theme().colors.clone();
        let history = self.clone();
        let studio = studio.clone();
        let jump_ui = ui.clone();
        let mark = ui
            .el("history_turn")
            .focusable(true)
            .row()
            .align(Align::Center)
            .justify(Justify::Center)
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.height = Length::Px(MARK_HEIGHT);
                l.shrink = 0.0;
            })
            .child(
                ui.el("history_tick")
                    .width(8.0)
                    .height(2.0)
                    .pass_through()
                    .style(move || {
                        let highlighted = hot.get()
                            || selected.with(|sel| sel.as_deref().map_or(newest, |sel| sel == id));
                        StylePatch::new()
                            .background(if highlighted {
                                colors.accent
                            } else {
                                colors.muted.with_alpha(0.6)
                            })
                            .radius(2.0)
                    }),
            )
            .on_hover(move |on| hot.set_if_changed(on))
            .on_focus_change(move |focused| hot.set_if_changed(focused))
            .semantics(
                Semantics::new(Role::Button)
                    .label(label)
                    .description(turn.reply.clone())
                    .action(Action::Click),
            )
            .on_click(move || history.jump(&jump_ui, &studio, &turn));
        attach_preview(ui, mark, preview_turn)
    }
}

fn attach_preview(ui: &Ui, mark: El, turn: Turn) -> El {
    let shown: Rc<RefCell<Option<El>>> = Rc::default();
    let anchor = mark.id();
    let ui = ui.clone();
    let close = shown.clone();
    let open = move |visible: bool| {
        if let Some(card) = shown.borrow_mut().take() {
            card.remove();
        }
        if !visible {
            return;
        }
        let Some(bounds) = ui.tree().bounds(anchor) else {
            return;
        };
        let colors = ui.theme().colors.clone();
        let title = if turn.title.is_empty() {
            crate::tr("chat-history-message", &[])
        } else {
            snippet(&turn.title, 58)
        };
        let mut card = w::column(&ui)
            .gap(3.0)
            .padding(Insets::all(8.0))
            .layout(|l| {
                l.width = Length::Px(192.0);
                l.max_width = Length::Percent(65.0);
            })
            .style(
                StylePatch::new()
                    .background(colors.card)
                    .foreground(colors.text)
                    .radius(crate::tokens::corner(crate::tokens::Corner::Large))
                    .border(colors.muted.with_alpha(0.32))
                    .border_width(1.0),
            )
            .pass_through()
            .semantics(Semantics::new(Role::Group).hidden(true))
            .child(
                w::text(&ui, crate::tr("chat-history-turn", &[("number", turn.number.into())]))
                    .style(crate::tokens::section_kicker(&colors))
                    .pass_through(),
            )
            .child(w::text(&ui, title).variant("strong").pass_through());
        if !turn.reply.is_empty() {
            card = card.child(
                w::text(&ui, snippet(&turn.reply, 84))
                    .variant("muted")
                    .pass_through(),
            );
        }
        *shown.borrow_mut() = Some(ui.overlay(w::place_beside(&ui, card, bounds, 4.0)));
    };
    mark.on_hover(open.clone())
        .on_focus_change(open)
        .on_removed(move || {
            if let Some(card) = close.borrow_mut().take() {
                card.remove();
            }
        })
}

#[cfg(test)]
mod tests {
    use super::*;
    use remedy_ui::core::Point;
    use remedy_ui::host::HostEvent;
    use remedy_ui::input::{Buttons, PointerEvent, PointerPhase};
    use remedy_ui::testing::TestApp;

    #[test]
    fn history_marker_pointer_click_reveals_the_message() {
        let history = History::new();
        let view = history.clone();
        let mut app = TestApp::window(move |ui, _| {
            let studio = Studio::preview();
            let messages: Vec<_> = (1..=80)
                .map(|i| ChatMessage::plain(format!("message-{i}"), "user", format!("Prompt {i}")))
                .collect();
            studio.messages.set(messages.clone());
            let mut column = w::column(ui);
            for message in messages {
                let row = w::text(ui, message.content).height(40.0);
                column = column.child(view.anchor(row, message.id));
            }
            let viewport = w::scroll(ui)
                .layout(|l| {
                    l.grow = 1.0;
                    l.height = Length::Percent(1.0);
                })
                .semantics(Semantics::new(Role::Region).label("Transcript"))
                .child(view.follow_layout(column));
            view.attach(&viewport);
            ui.root().child(
                w::row(ui)
                    .height(500.0)
                    .child(viewport)
                    .child(view.strip(ui, studio)),
            );
        });
        app.frames(4);
        let viewport = app.find(Role::Region, "Transcript").unwrap();
        viewport.scroll_to_exact(Vec2::new(0.0, 1.0e9));
        app.frames(3);
        let ui = app.ui().unwrap();
        let row = history.rows.borrow()["message-60"];
        let before = ui.tree().bounds(row).unwrap().min.y;
        let marker = app
            .find(Role::Button, "Turn 60 · Prompt 60")
            .unwrap()
            .bounds()
            .unwrap();
        let point = Point::new(marker.max.x - 3.0, marker.center().y);
        let window = app.host().window_ids()[0];
        app.host().send(HostEvent::Pointer(
            window,
            PointerEvent::new(PointerPhase::Move, point),
        ));
        app.frames(2);
        app.host().send(HostEvent::Pointer(
            window,
            PointerEvent::new(PointerPhase::Down, point).with_buttons(Buttons::PRIMARY),
        ));
        app.host().send(HostEvent::Pointer(
            window,
            PointerEvent::new(PointerPhase::Up, point),
        ));
        app.frames(4);
        let expected = viewport.bounds().unwrap().min.y + 8.0;
        let actual = ui.tree().bounds(row).unwrap().min.y;
        assert!((before - expected).abs() > 100.0);
        assert!(
            (actual - expected).abs() < 2.0,
            "expected {expected}, got {actual}"
        );
        assert_eq!(history.selected.get().as_deref(), Some("message-60"));
    }

    #[test]
    fn history_opens_a_remote_turn_and_latest_restores_the_current_chat() {
        use std::io::{BufRead, BufReader, Write};
        use std::net::TcpListener;
        use std::time::{Duration, Instant};

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        listener.set_nonblocking(true).unwrap();
        let stop = std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false));
        let worker_stop = stop.clone();
        let server = std::thread::spawn(move || {
            let deadline = Instant::now() + Duration::from_secs(60);
            let mut lost = false;
            while !worker_stop.load(std::sync::atomic::Ordering::Relaxed)
                && Instant::now() < deadline
            {
                let Ok((mut stream, _)) = listener.accept() else {
                    std::thread::sleep(Duration::from_millis(5));
                    continue;
                };
                // A listener can pass nonblocking mode to its accepted socket on Windows.
                // Wait for the local client to write the request before reading it.
                stream.set_nonblocking(false).unwrap();
                stream.set_read_timeout(Some(Duration::from_secs(3))).unwrap();
                // Finish reading the request before closing the socket. A
                // partial read can cause Windows to reset the test response.
                let mut reader = BufReader::new(&mut stream);
                let mut line = String::new();
                if !matches!(reader.read_line(&mut line), Ok(n) if n > 0) {
                    continue;
                }
                let mut header = String::new();
                loop {
                    header.clear();
                    if !matches!(reader.read_line(&mut header), Ok(n) if n > 0)
                        || header == "\r\n"
                    {
                        break;
                    }
                }
                let (status, body) = if line.contains("/history/older ") {
                    (
                        "200 OK",
                        r#"{"messages":[{"id":"older","role":"user","content":"Older prompt"},{"id":"old-reply","role":"assistant","content":"Older reply","reactions":{"user":"❤️"}}]}"#,
                    )
                } else if line.contains("/history ") && !lost {
                    // The first request is lost; the strip asks again.
                    lost = true;
                    continue;
                } else if line.contains("/history ") {
                    (
                        "200 OK",
                        r#"{"turns":[{"id":"older","number":1,"title":"Older prompt","reply":"Older reply"},{"id":"new","number":2,"title":"Recent prompt","reply":""}]}"#,
                    )
                } else {
                    ("503 Service Unavailable", "{}")
                };
                let _ = write!(
                    stream,
                    "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
            }
        });

        let studio = Studio::new();
        let wire = studio.clone();
        let mut app = TestApp::window(move |ui, _| {
            wire.active.set(Some("session".into()));
            wire.messages
                .set(vec![ChatMessage::plain("new", "user", "Recent prompt")]);
            wire.attach_client(crate::runtime::Client::new(&format!("http://{addr}"), None));
            ui.root()
                .child(crate::chat::feed(ui, wire).layout(|l| l.height = Length::Percent(1.0)));
        });
        let wait_until = |app: &mut TestApp, done: &dyn Fn(&TestApp) -> bool| {
            let deadline = Instant::now() + Duration::from_secs(30);
            while !done(app) && Instant::now() < deadline {
                std::thread::sleep(Duration::from_millis(8));
                app.frames(2);
            }
            done(app)
        };
        assert!(wait_until(&mut app, &|app| app
            .find(Role::Button, "Turn 1 · Older prompt")
            .is_some()));
        assert!(app.press(Role::Button, "Turn 1 · Older prompt"));
        assert!(wait_until(&mut app, &|app| app
            .find(Role::Button, "You reacted Heart. Press to remove.")
            .is_some()));
        assert_eq!(studio.messages.with(|rows| rows[0].id.clone()), "new");
        assert!(app.press(Role::Button, "Latest"));
        app.frames(2);
        assert!(studio.history_window.get().is_none());
        assert!(
            app.find(Role::Button, "You reacted Heart. Press to remove.")
                .is_none()
        );
        stop.store(true, std::sync::atomic::Ordering::Relaxed);
        server.join().unwrap();
    }

    #[test]
    fn history_jumps_to_an_older_prompt_without_resuming_follow() {
        let saved = Rc::new(RefCell::new(None));
        let handle = saved.clone();
        let mut app = TestApp::new(remedy_ui::AppConfig::new("History test"), move |app| {
            app.open(
                remedy_ui::WindowSpec::new("History").size(1280.0, 720.0),
                move |ui, _| {
                    let studio = Studio::preview();
                    let mut transcript =
                        vec![ChatMessage::plain("one", "user", "First checkpoint")];
                    for i in 0..90 {
                        transcript.push(ChatMessage::plain(
                            format!("reply-{i}"),
                            "assistant",
                            "Progress",
                        ));
                    }
                    transcript.push(ChatMessage::plain("two", "user", "Recent checkpoint"));
                    studio.messages.set(transcript);
                    studio.depth.shown.set(22);
                    ui.root()
                        .child(crate::chat::feed(ui, studio.clone()).layout(|l| {
                            l.width = Length::Percent(1.0);
                            l.height = Length::Percent(1.0);
                        }));
                    *handle.borrow_mut() = Some(studio);
                },
            );
        });
        app.frames(3);
        let studio = saved.borrow().clone().expect("studio");
        assert_eq!(studio.depth.shown.get(), 22);
        let scroll = app.find(Role::Region, "Chat messages").expect("chat");
        scroll.scroll_to_exact(Vec2::new(0.0, 300.0));
        app.frames(2);
        assert!(app.ui().expect("window").scroll_offset(scroll.id()).y > 120.0);
        assert!(app.press(Role::Button, "Turn 1 · First checkpoint"));
        app.frames(4);
        assert_eq!(studio.depth.shown.get(), 92);
        assert!(!studio.depth.stuck.get());
        assert!(app.ui().expect("window").scroll_offset(scroll.id()).y < 120.0);
    }
}
