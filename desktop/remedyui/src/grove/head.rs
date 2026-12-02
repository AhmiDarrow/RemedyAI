//! Remedy at the head of the house: side jobs, routines, and what she did
//! while the owner was away. Settings and the new-routine form open from here.

use std::cell::{Cell, RefCell};
use std::rc::Rc;

use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::layout::{Align, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

use super::api::{Activity, HeadChild, HeadRoutine};
use super::logic::{self, ScheduleChoice};
use super::state::Grove;
use super::{say, sayer, tr};

pub(super) fn head_block(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let g = grove.clone();
    let phone = grove.phone;
    let panel = w::column(ui)
        .gap(unit)
        .padding(Insets {
            top: unit,
            end: unit * 3.0,
            bottom: unit,
            start: unit * 3.0,
        })
        .semantics({
            let g = grove.clone();
            let u = ui.clone();
            move || {
                Semantics::new(Role::Group)
                    .label(say(&u, "grove-head-side-jobs-label", &[("name", g.partner().into())]))
            }
        })
        .child(head_row(ui, grove.clone()))
        .child(settings_panel(ui, grove.clone()))
        .child(toast(ui, g))
        .child(children_block(ui, grove.clone()))
        .child(add_job(ui, grove));
    if phone {
        panel
    } else {
        panel
            .gap(unit * 2.0)
            .padding(Insets::all(unit * 3.0))
            .layout(|l| l.margin = Insets::all(unit * 3.0))
            .style(crate::tokens::panel_surface(&ui.theme().colors))
    }
}

pub(super) fn house_block(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let seen = ui.el("grove-seen").bind({
        let g = grove.clone();
        move || {
            let unseen = g.head.get().map(|h| h.activity_unseen).unwrap_or(0);
            if unseen > 0 {
                g.mark_seen_later();
            }
        }
    });
    w::column(ui)
        .gap(unit)
        .padding(Insets {
            top: unit * 2.0,
            end: unit * 3.0,
            bottom: unit * 2.0,
            start: unit * 3.0,
        })
        .semantics({
            let g = grove.clone();
            let u = ui.clone();
            move || {
                Semantics::new(Role::Group)
                    .label(say(&u, "grove-head-routines-label", &[("name", g.partner().into())]))
            }
        })
        .child(seen)
        .child(toast(ui, grove.clone()))
        .child(routines(ui, grove.clone()))
        .child(activity(ui, grove))
}

fn head_row(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let portrait = if grove.phone {
        let g = grove.clone();
        w::row(ui)
            .align(Align::Center)
            .gap(unit)
            .child(crate::logo::mark(ui, 26.0))
            .on_click(move || g.go_home())
            .semantics({
                let g = grove.clone();
                let u = ui.clone();
                move || {
                    Semantics::new(Role::Button)
                        .label(say(&u, "grove-head-open-own", &[("name", g.partner().into())]))
                        .action(Action::Click)
                }
            })
    } else {
        let host = w::row(ui);
        let moods: Signal<Vec<crate::presence::Mood>> = Signal::new(Vec::new());
        let studio = grove.studio.clone();
        let watcher = ui.el("grove-face-mood").bind(move || {
            let mood = crate::presence::from_studio(&studio);
            if moods.get_untracked().ok().and_then(|list| list.first().copied()) != Some(mood) {
                moods.set(vec![mood]);
            }
        });
        let face_ui = ui.clone();
        w::for_each(&host, moods, |mood| mood.key(), move |mood| {
            let mood = *mood;
            crate::presence::swap(&face_ui, move || mood, 88.0)
        });
        host.child(watcher)
    };
    let name = w::text(ui, "")
        .variant("strong")
        .text({
            let g = grove.clone();
            move || g.partner()
        })
        .style(crate::tokens::typo(if grove.phone { crate::tokens::TITLE } else { crate::tokens::HERO }))
        .layout(|l| l.min_width = Length::Px(0.0));
    let tag = w::text(ui, "")
        .variant("muted")
        .text({
            let g = grove.clone();
            let u = ui.clone();
            move || {
                if g.head.get().is_some_and(|h| h.heartbeat.enabled) {
                    tr(&u, "grove-head-always-on")
                } else {
                    tr(&u, "grove-head-on-call")
                }
            }
        })
        .nowrap()
        .layout(|l| l.shrink = 0.0);
    let status = w::text(ui, "").text({
        let g = grove.clone();
        let u = ui.clone();
        move || status_line(&u, &g)
    });
    let watch = {
        let g = grove.clone();
        let (u1, u2) = (ui.clone(), ui.clone());
        w::button(ui, move || tr(&u1, "grove-head-keep-watch"), move || {
            let on = g.head.get().is_some_and(|h| h.heartbeat.enabled);
            g.toggle_watch(!on);
        })
        .variant("quiet")
        .semantics({
            let g = grove.clone();
            move || {
                let on = g.head.get().is_some_and(|h| h.heartbeat.enabled);
                Semantics::new(Role::Switch)
                    .label(tr(&u2, "grove-head-keep-watch"))
                    .checked(on)
                    .action(Action::Click)
            }
        })
    };
    let g = grove.clone();
    let expanded = grove.settings_open;
    let (gear_u1, gear_u2) = (ui.clone(), ui.clone());
    let gear = w::button(ui, move || tr(&gear_u1, "status-settings"), move || {
        g.settings_open.update(|v| *v = !*v);
    })
    .variant("quiet")
    .semantics(move || {
        Semantics::new(Role::Button)
            .label(tr(&gear_u2, "status-settings"))
            .expanded(expanded.get())
            .action(Action::Click)
    });
    if !grove.phone {
        let identity = w::column(ui)
            .gap(unit)
            .layout(|l| {
                l.grow = 1.0;
                l.basis = Length::Px(0.0);
                l.min_width = Length::Px(0.0);
            })
            .child(name)
            .child(tag)
            .child(status.variant("muted"));
        let ask_u = ui.clone();
        let ask = w::button(ui, move || tr(&ask_u, "grove-head-ask"), move || grove.focus_composer())
            .variant("primary");
        return w::column(ui)
            .gap(unit * 2.0)
            .child(
                w::row(ui)
                    .align(Align::Center)
                    .gap(unit * 3.0)
                    .child(portrait)
                    .child(identity),
            )
            .child(w::wrap(ui).gap(unit).child(ask).child(watch).child(gear));
    }
    w::row(ui)
        .align(Align::Center)
        .gap(unit * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            // Narrow column: the buttons drop below rather than crush the status.
            l.wrap = true;
        })
        .child(portrait.layout(|l| l.shrink = 0.0))
        .child(
            w::column(ui)
                .gap(unit)
                .layout(|l| {
                    l.shrink = 1.0;
                    l.min_width = Length::Px(150.0);
                })
                .child(
                    w::row(ui)
                        .align(Align::Center)
                        .gap(unit)
                        .child(name)
                        .child(tag),
                )
                .child(status),
        )
        .child(watch.layout(|l| l.shrink = 0.0))
        .child(gear.layout(|l| l.shrink = 0.0))
}

fn status_line(ui: &Ui, grove: &Grove) -> String {
    let Some(head) = grove.head.get() else {
        return tr(ui, "grove-status-idle");
    };
    let children = grove.children.get();
    let working = children.iter().filter(|c| c.state == "working").count();
    let any = head.state == "working" || working > 0;
    if any {
        return if working > 0 {
            say(ui, "grove-status-working-jobs", &[("count", working.into())])
        } else {
            tr(ui, "grove-status-working")
        };
    }
    let need = children.iter().filter(|c| logic::needs_owner(&c.state)).count();
    if need > 0 {
        return say(ui, "grove-status-need-you", &[("count", need.into())]);
    }
    if head.heartbeat.enabled && !head.heartbeat.last_note.is_empty() {
        return head.heartbeat.last_note;
    }
    if head.heartbeat.enabled {
        tr(ui, "grove-status-watching")
    } else {
        tr(ui, "grove-status-idle")
    }
}

fn toast(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(ui, move || !g.note.get().is_empty() || !g.err.get().is_empty(), {
        let ui = ui.clone();
        let g = grove;
        move || {
            w::text(&ui, "").text(move || {
                let err = g.err.get();
                if err.is_empty() { g.note.get() } else { err }
            })
        }
    })
    .el()
}

fn resting(state: &str) -> bool {
    matches!(state, "idle" | "done" | "stopped" | "error")
}

fn children_block(ui: &Ui, grove: Grove) -> El {
    let rows: Signal<Vec<HeadChild>> = Signal::new(Vec::new());
    let watch = ui.el("grove-children").bind({
        let g = grove.clone();
        let rows = rows;
        move || {
            let mut live = Vec::new();
            let mut rest = Vec::new();
            for child in g.children.get() {
                if resting(&child.state) {
                    rest.push(child);
                } else {
                    live.push(child);
                }
            }
            live.extend(rest.into_iter().take(4));
            rows.set_if_changed(live);
        }
    });
    let col = w::column(ui).fill_width().gap(ui.theme().spacing.unit);
    w::for_each(&col, rows, |c: &HeadChild| c.child_id.clone(), {
        let ui = ui.clone();
        let g = grove.clone();
        move |c| child_row(&ui, &g, c)
    });
    w::column(ui).child(watch).child(col)
}

fn child_row(ui: &Ui, grove: &Grove, child: &HeadChild) -> El {
    let unit = ui.theme().spacing.unit;
    let id = child.child_id.clone();
    let job = Signal::new(child.clone());
    let title = w::text(ui, move || job.with(|c| c.label.clone()))
        .variant("strong").fill_width().max_lines(2);
    w::full_text_tooltip(&title);
    let status = w::text(ui, {
        let u = ui.clone();
        move || job.with(|c| tr(&u, logic::state_key(&c.state)))
    })
        .variant("muted").truncate();
    let report = show(ui, move || job.with(|c| !c.last_report.trim().is_empty()), {
        let ui = ui.clone();
        move || {
            let text = w::text(&ui, move || job.with(|c| c.last_report.clone()))
                .variant("muted").fill_width().max_lines(2);
            w::full_text_tooltip(&text);
            text
        }
    }).el();
    let open = {
        let g = grove.clone();
        let id = id.clone();
        let (u1, u2) = (ui.clone(), ui.clone());
        w::button(ui, move || tr(&u1, "grove-open"), move || g.open_child(&id))
            .semantics(move || job.with(|c| {
                Semantics::new(Role::Button)
                    .label(say(&u2, "grove-child-open-label", &[("label", c.label.as_str().into())]))
                    .action(Action::Click)
            }))
    };
    let stop = show(ui, move || job.with(|c| matches!(
        c.state.as_str(), "working" | "queued" | "waiting" | "blocked"
    )), {
        let ui = ui.clone();
        let g = grove.clone();
        let id = id.clone();
        move || {
            let g = g.clone();
            let id = id.clone();
            let (u1, u2) = (ui.clone(), ui.clone());
            w::button(&ui, move || tr(&u1, "composer-stop"), move || g.stop_child(&id))
                .variant("quiet")
                .semantics(move || job.with(|c| {
                    Semantics::new(Role::Button)
                        .label(say(&u2, "grove-child-stop-label", &[("label", c.label.as_str().into())]))
                        .action(Action::Click)
                }))
        }
    }).el();
    let clear = show(ui, move || job.with(|c| resting(&c.state)), {
        let ui = ui.clone();
        let g = grove.clone();
        let id = id.clone();
        move || {
            let g = g.clone();
            let id = id.clone();
            let (u1, u2) = (ui.clone(), ui.clone());
            w::button(&ui, move || tr(&u1, "grove-child-clear"), move || g.forget_child(&id))
                .variant("quiet")
                .semantics(move || job.with(|c| {
                    Semantics::new(Role::Button)
                        .label(say(&u2, "grove-child-clear-label", &[("label", c.label.as_str().into())]))
                        .action(Action::Click)
                }))
        }
    }).el();
    let children = grove.children;
    w::column(ui)
        .fill_width()
        .gap(unit)
        .padding(Insets::all(unit * 2.0))
        .style(crate::tokens::well_surface(&ui.theme().colors))
        .semantics(move || job.with(|c| Semantics::new(Role::Group).label(c.label.clone())))
        .child(title)
        .child(status)
        .child(report)
        .child(w::wrap(ui).fill_width().gap(unit).child(open).child(stop).child(clear))
        .bind(move || {
            // The list keeps the same card instance by child ID across polls.
            children.with(|rows| {
                if let Some(child) = rows.iter().find(|c| c.child_id == id) {
                    job.set_if_changed(child.clone());
                }
            });
        })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::studio::Studio;
    use remedy_ui::testing::TestApp;
    use remedy_ui::{AppConfig, WindowSpec};

    #[test]
    fn grove_side_job_with_long_text_stays_compact_and_updates_in_place() {
        let label = "Verification (PUC tests, fuzz, determinism)";
        for width in [300.0, 800.0] {
            let grove = Grove::preview(Studio::preview());
            let child = HeadChild {
                child_id: "verification".into(),
                session_id: "verification-session".into(),
                label: label.into(),
                task: String::new(),
                state: "working".into(),
                last_report: "Done. ".repeat(30),
            };
            grove.children.set(vec![child]);
            let preview = grove.clone();
            let mut app = TestApp::new(AppConfig::new("Grove side jobs"), move |app| {
                app.open(WindowSpec::new("Grove").size(width, 900.0), move |ui, _| {
                    ui.root().child(head_block(ui, preview));
                });
            });
            app.frames(3);
            let card = app.find(Role::Group, label).unwrap();
            let card_bounds = card.bounds().unwrap();
            assert!(card_bounds.height() < 180.0, "{width}px: {card_bounds:?}");
            let say_en = |id: &str| {
                crate::fmt_in("en-US", id, None, &[("label", label.into())])
            };
            let open_label = say_en("grove-child-open-label");
            let open = app.find(Role::Button, &open_label).unwrap();
            let stop = app.find(Role::Button, &say_en("grove-child-stop-label")).unwrap();
            for button in [&open, &stop] {
                let bounds = button.bounds().unwrap();
                assert!(bounds.min.x >= card_bounds.min.x && bounds.max.x <= card_bounds.max.x);
                assert!(bounds.width() < 120.0, "button label took over the card");
            }
            grove.children.update(|jobs| {
                jobs[0].state = "idle".into();
                jobs[0].last_report = "Ran out of time.".into();
            });
            app.frames(3);
            assert_eq!(app.find(Role::Button, &open_label).unwrap().id(), open.id());
            assert!(app.find(Role::Button, &say_en("grove-child-stop-label")).is_none());
            assert!(app.find(Role::Button, &say_en("grove-child-clear-label")).is_some());
            assert!(app.reader_view().iter().any(|node| node.name.as_deref() == Some("Ran out of time.")));
            assert!(app.press(Role::Button, &open_label));
            assert_eq!(grove.place.get(), super::super::state::Place::Child("verification".into()));
        }
    }
}

fn add_job(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    let button = show(ui, move || !g.job_open.get(), {
        let ui = ui.clone();
        let g = grove.clone();
        move || {
            let cap = w::text(&ui, "").variant("muted").text({
                let g = g.clone();
                let u = ui.clone();
                move || {
                    g.head
                        .get()
                        .map(|h| {
                            if h.capacity.paused {
                                tr(&u, "grove-cap-busy")
                            } else {
                                let free = (h.capacity.slots - h.capacity.busy).max(0);
                                say(&u, "grove-cap-free", &[("free", free.into()), ("total", h.capacity.slots.into())])
                            }
                        })
                        .unwrap_or_default()
                }
            });
            w::wrap(&ui)
                .align(Align::Center)
                .gap(ui.theme().spacing.unit)
                .child(w::button(&ui, {
                    let g = g.clone();
                    let u = ui.clone();
                    move || say(&u, "grove-add-job", &[("name", g.partner().into())])
                }, {
                    let g = g.clone();
                    move || g.job_open.set(true)
                }).variant("quiet"))
                .child(cap)
        }
    })
    .el();
    let g = grove.clone();
    let form = show(ui, move || g.job_open.get(), {
        let ui = ui.clone();
        let grove = grove.clone();
        move || job_form(&ui, grove.clone())
    })
    .el();
    w::column(ui).child(button).child(form)
}

fn job_form(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let task = w::text_area(ui, tr(ui, "grove-job-field")).placeholder(tr(ui, "grove-job-placeholder"));
    let label = w::text_input(ui, tr(ui, "grove-job-name"))
        .placeholder(tr(ui, "grove-job-name-hint"))
        .max_length(60);
    let t = task.clone();
    let l = label.clone();
    let g = grove.clone();
    let start = w::button(ui, tr(ui, "grove-job-start"), move || g.spawn_job(&t.value(), &l.value()));
    let g = grove.clone();
    let cancel = w::button(ui, tr(ui, "cancel"), move || g.job_open.set(false)).variant("quiet");
    w::column(ui)
        .gap(unit)
        .child(task.el())
        .child(
            w::row(ui)
                .align(Align::Center)
                .gap(unit)
                .child(label.el().layout(|l| {
                    l.grow = 1.0;
                    l.min_width = Length::Px(0.0);
                }))
                .child(cancel)
                .child(start),
        )
}

fn settings_panel(ui: &Ui, grove: Grove) -> El {
    let g = grove.clone();
    show(ui, move || g.settings_open.get(), {
        let ui = ui.clone();
        let grove = grove.clone();
        move || settings(&ui, grove.clone())
    })
    .el()
}

fn settings(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let head = grove.head.get();
    let every_now = head.as_ref().map(|h| h.heartbeat.every_minutes).unwrap_or(60);
    let choices = [15_i64, 30, 60, 120, 240];
    let selected = Signal::new(
        choices
            .iter()
            .position(|m| *m == every_now)
            .unwrap_or(2),
    );
    let labels: Vec<String> = choices
        .iter()
        .map(|m| {
            if *m < 60 {
                say(ui, "grove-set-every-minutes", &[("count", (*m).into())])
            } else {
                say(ui, "grove-set-every-hours", &[("count", (m / 60).into())])
            }
        })
        .collect();
    let every = w::select(ui, tr(ui, "grove-set-how-often"), labels, selected);
    let qs = w::text_input(ui, tr(ui, "grove-set-quiet-from"));
    let qe = w::text_input(ui, tr(ui, "grove-set-quiet-until"));
    if let Some(h) = &head {
        qs.set_value(&h.heartbeat.quiet_start);
        qe.set_value(&h.heartbeat.quiet_end);
    }
    let recent = head.as_ref().map(|h| h.recent_channels.clone()).unwrap_or_default();
    let mut channel_labels = vec![tr(ui, "grove-set-grove-only")];
    for c in &recent {
        let who = if c.username.is_empty() { c.chat_id.as_str() } else { c.username.as_str() };
        channel_labels.push(say(ui, "grove-set-channel", &[("channel", c.channel.as_str().into()), ("who", who.into())]));
    }
    let current = head.as_ref().and_then(|h| h.owner_channel.clone());
    let channel_index = current
        .as_ref()
        .and_then(|c| recent.iter().position(|r| r.channel == c.channel && r.chat_id == c.chat_id))
        .map(|i| i + 1)
        .unwrap_or(0);
    let channel_sel = Signal::new(channel_index);
    let channel = w::select(ui, tr(ui, "grove-set-send-to"), channel_labels, channel_sel);
    let seen = Rc::new(Cell::new(channel_index));
    let recent_c = recent.clone();
    let g = grove.clone();
    let channel = channel.bind(move || {
        let i = channel_sel.get();
        if i == seen.get() {
            return;
        }
        seen.set(i);
        if i == 0 {
            g.set_channel(None);
        } else if let Some(c) = recent_c.get(i - 1) {
            g.set_channel(Some(c.clone()));
        }
    });
    let note = head
        .as_ref()
        .map(|h| {
            if h.capacity.memory_known {
                say(
                    ui,
                    "grove-set-pc-memory",
                    &[("note", h.capacity_note.as_str().into()), ("pct", h.capacity.free_mem_pct.into())],
                )
            } else {
                say(ui, "grove-set-pc", &[("note", h.capacity_note.as_str().into())])
            }
        })
        .unwrap_or_default();
    let qs_f = qs.clone();
    let qe_f = qe.clone();
    let g = grove.clone();
    let save = w::button(ui, tr(ui, "grove-save"), move || {
        let idx = selected.get().min(choices.len() - 1);
        g.save_heartbeat(choices[idx], qs_f.value(), qe_f.value());
    });
    let g = grove.clone();
    let close = w::button(ui, tr(ui, "close"), move || g.settings_open.set(false)).variant("quiet");
    let mut col = w::column(ui)
        .gap(unit)
        .semantics(Semantics::new(Role::Group).label(tr(ui, "grove-set-label")))
        .child(w::text(ui, tr(ui, "grove-set-look")))
        .child(every)
        .child(w::text(ui, tr(ui, "grove-set-quiet-hours")))
        .child(qs.el())
        .child(w::text(ui, tr(ui, "grove-set-to")))
        .child(qe.el())
        .child(w::text(ui, tr(ui, "grove-set-send-to")))
        .child(channel);
    if recent.is_empty() {
        col = col.child(w::text(ui, tr(ui, "grove-set-phone-hint")).variant("muted"));
    }
    // Her nights: off until the owner turns them on. The check follows the
    // runtime's state, and a click asks the runtime to change it.
    let nights = Signal::new(grove.vigil_on.get());
    let night_check = w::check(ui, tr(ui, "grove-set-nights"), nights).bind({
        let g = grove.clone();
        move || {
            let (want, have) = (nights.get(), g.vigil_on.get());
            if want != have {
                g.set_vigil(want, nights);
            }
        }
    });
    let follow = ui.el("vigil-follow").bind({
        let g = grove.clone();
        move || nights.set_if_changed(g.vigil_on.get())
    });
    col.child(night_check)
        .child(follow)
        .child(
            w::text(ui, tr(ui, "grove-set-nights-note"))
            .variant("muted")
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
            }),
        )
        .child(w::text(ui, note).variant("muted"))
        .child(w::row(ui).gap(unit).child(close).child(save))
}

fn routines(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let header = w::row(ui)
        .align(Align::Center)
        .justify(remedy_ui::layout::Justify::SpaceBetween)
        .child(w::heading(ui, 3, tr(ui, "grove-routines")))
        .child(w::button(ui, tr(ui, "grove-routine-new"), {
            let ui = ui.clone();
            let g = grove.clone();
            move || open_routine(&ui, g.clone(), None)
        }));
    let empty = {
        let g = grove.clone();
        show(ui, move || g.routines.get().is_empty(), {
            let ui = ui.clone();
            let g = grove.clone();
            move || {
                w::text(&ui, say(&ui, "grove-routines-empty", &[("name", g.partner().into())]))
                .variant("muted")
            }
        })
        .el()
    };
    let col = w::column(ui).gap(unit);
    w::for_each(&col, grove.routines, |r: &HeadRoutine| {
        // Rebuild a row when anything it shows changes.
        format!(
            "{}:{}:{}:{}:{}:{}:{}",
            r.routine_id, r.enabled, r.title, r.when, r.next_run, r.last_run, r.runs
        )
    }, {
        let ui = ui.clone();
        let g = grove.clone();
        move |r| routine_row(&ui, &g, r)
    });
    w::column(ui).gap(unit).child(header).child(empty).child(col)
}

fn routine_row(ui: &Ui, grove: &Grove, routine: &HeadRoutine) -> El {
    let unit = ui.theme().spacing.unit;
    let next = if routine.enabled {
        logic::relative_when(&sayer(ui), Some(&routine.next_run), now_ms())
    } else {
        String::new()
    };
    let join = |head: String, tail: &str| say(ui, "grove-joined", &[("head", head.into()), ("tail", tail.into())]);
    let mut sub = routine.when.clone();
    if !next.is_empty() {
        sub = say(ui, "grove-routine-next", &[("head", sub.into()), ("when", next.as_str().into())]);
    }
    if !routine.last_state.is_empty() && routine.last_state != "done" {
        sub = join(sub, &tr(ui, logic::state_key(&routine.last_state)));
    }
    // Run history as the server keeps it: last run, count, and what it came to.
    let mut history = String::new();
    if routine.runs > 0 {
        let last = logic::relative_when(&sayer(ui), Some(&routine.last_run), now_ms());
        history = say(ui, "grove-routine-ran", &[("count", routine.runs.into())]);
        if !last.is_empty() {
            history = say(ui, "grove-routine-last", &[("head", history.into()), ("when", last.as_str().into())]);
        }
        if !routine.last_summary.is_empty() {
            history = join(history, &routine.last_summary);
        }
    }
    let edit = w::button(ui, say(ui, "grove-routine-edit", &[("title", routine.title.as_str().into())]), {
        let (ui, g, r) = (ui.clone(), grove.clone(), routine.clone());
        move || open_routine(&ui, g.clone(), Some(r.clone()))
    })
    .variant("quiet");
    let id = routine.routine_id.clone();
    let title = routine.title.clone();
    let g = grove.clone();
    let session = grove.head.get().map(|h| h.session_id).unwrap_or_default();
    let open = if routine.target == "head" && !session.is_empty() {
        let g = grove.clone();
        w::button(ui, title.clone(), move || g.open_linked(&session))
    } else {
        w::text(ui, title.clone()).variant("strong")
    };
    let on = routine.enabled;
    let g_sw = grove.clone();
    let id_sw = id.clone();
    let switch = w::button(ui, tr(ui, if on { "grove-routine-pause" } else { "grove-routine-resume" }), move || {
        g_sw.toggle_routine(&id_sw, !on);
    });
    let g_run = grove.clone();
    let id_run = id.clone();
    let title_run = title.clone();
    let run = w::button(ui, say(ui, "grove-routine-run", &[("title", title.as_str().into())]), move || {
        g_run.run_routine(&id_run, &title_run);
    })
    .variant("quiet");
    let g_del = g;
    let id_del = id;
    let title_del = title;
    let ui_d = ui.clone();
    let retire_label = say(ui, "grove-routine-retire", &[("title", title_del.as_str().into())]);
    let retire = w::button(ui, retire_label, move || {
        let g = g_del.clone();
        let id = id_del.clone();
        let title = title_del.clone();
        w::dialog(
            &ui_d,
            tr(&ui_d, "grove-routine-retire-title"),
            say(&ui_d, "grove-routine-retire-ask", &[("title", title.as_str().into())]),
            vec![
                w::DialogButton::new(tr(&ui_d, "cancel"), "quiet", || {}),
                w::DialogButton::new(tr(&ui_d, "grove-routine-retire-button"), "danger", move || g.retire_routine(&id)),
            ],
        );
    })
    .variant("quiet");
    let row = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .child(w::text(ui, tr(ui, if routine.mode == "remind" { "grove-routine-remind" } else { "grove-routine-task" })).variant("muted"))
        .child(open)
        .child(w::text(ui, sub).variant("muted"))
        .child(switch)
        .child(run)
        .child(edit)
        .child(retire);
    if history.is_empty() {
        return row;
    }
    w::column(ui)
        .child(row)
        .child(w::text(ui, history).variant("muted").layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        }))
}

fn activity(ui: &Ui, grove: Grove) -> El {
    let unit = ui.theme().spacing.unit;
    let g = grove.clone();
    show(ui, move || !g.activity.get().is_empty(), {
        let ui = ui.clone();
        let grove = grove.clone();
        move || {
            let shown: Signal<Vec<Activity>> = Signal::new(Vec::new());
            let watch = ui.el("grove-activity").bind({
                let g = grove.clone();
                let shown = shown;
                move || {
                    let all = g.activity.get();
                    let list = if g.show_all.get() {
                        all
                    } else {
                        all.into_iter().take(5).collect()
                    };
                    shown.set(list);
                }
            });
            let col = w::column(&ui).gap(unit);
            w::for_each(&col, shown, |a: &Activity| a.id.clone(), {
                let ui = ui.clone();
                let g = grove.clone();
                move |a| activity_row(&ui, &g, a)
            });
            let more = show(&ui, {
                let g = grove.clone();
                move || g.activity.get().len() > 5
            }, {
                let ui = ui.clone();
                let g = grove.clone();
                move || {
                    w::button(&ui, {
                        let g = g.clone();
                        let u = ui.clone();
                        move || {
                            let n = g.activity.get().len();
                            if g.show_all.get() {
                                tr(&u, "grove-show-less")
                            } else {
                                say(&u, "grove-show-all", &[("count", n.into())])
                            }
                        }
                    }, move || g.show_all.update(|v| *v = !*v))
                }
            })
            .el();
            let unseen = w::text(&ui, "").text({
                let g = grove.clone();
                let u = ui.clone();
                move || {
                    let n = g.head.get().map(|h| h.activity_unseen).unwrap_or(0);
                    if n > 99 {
                        say(&u, "grove-away-count", &[("count", "99+".into())])
                    } else if n > 0 {
                        say(&u, "grove-away-count", &[("count", n.into())])
                    } else {
                        tr(&u, "grove-away")
                    }
                }
            });
            let g = grove.clone();
            w::column(&ui)
                .gap(unit)
                .child(
                    w::row(&ui)
                        .align(Align::Center)
                        .child(unseen)
                        .child(w::button(&ui, tr(&ui, "grove-check-now"), move || g.check_now())),
                )
                .child(watch)
                .child(col)
                .child(more)
        }
    })
    .el()
}

fn activity_row(ui: &Ui, grove: &Grove, item: &Activity) -> El {
    let when = logic::relative_when(&sayer(ui), Some(&item.ts), now_ms());
    let title = if !item.state.is_empty() && logic::needs_owner(&item.state) {
        say(ui, "grove-activity-needs-you", &[("title", item.title.as_str().into())])
    } else {
        item.title.clone()
    };
    let text = if item.detail.is_empty() {
        say(ui, "grove-activity-line", &[("title", title.into()), ("when", when.into())])
    } else {
        say(
            ui,
            "grove-activity-line-detail",
            &[("title", title.into()), ("detail", item.detail.as_str().into()), ("when", when.into())],
        )
    };
    if item.session_id.is_empty() {
        w::text(ui, text)
    } else {
        let g = grove.clone();
        let sid = item.session_id.clone();
        w::button(ui, text, move || g.open_linked(&sid)).variant("quiet")
    }
}

/// New routine, or an edit of `existing` with its fields filled in.
fn open_routine(ui: &Ui, grove: Grove, existing: Option<HeadRoutine>) -> () {
    let unit = ui.theme().spacing.unit;
    let name = grove.partner();
    let hours = [2_i64, 3, 4, 6, 8, 12];
    let old = existing.clone().unwrap_or_default();
    let edit_id = existing.as_ref().map(|r| r.routine_id.clone());
    let heading = tr(ui, if existing.is_some() { "grove-routine-edit-heading" } else { "grove-routine-new-heading" });
    // weekdays, daily, weekly, hourly, every, once
    let (choice0, hours0) = match (old.kind.as_str(), old.every_minutes) {
        ("daily", _) => (1, 0),
        ("weekly", _) => (2, 0),
        ("every", 60) => (3, 0),
        ("every", m) => (4, hours.iter().position(|h| h * 60 == m).unwrap_or(0)),
        ("once", _) => (5, 0),
        _ => (0, 0),
    };
    let was_once = choice0 == 5;
    let task_mode = Signal::new(old.mode != "remind");
    let choice = Signal::new(choice0);
    let every_hours = Signal::new(hours0); // 2, 3, 4, 6, 8, 12
    let days: Signal<Vec<String>> = Signal::new(if old.days.is_empty() {
        vec!["mon".into()]
    } else {
        old.days.clone()
    });
    let phone = Signal::new(matches!(old.deliver.as_str(), "both" | "messenger"));
    let what = w::text_area(ui, tr(ui, "grove-rf-what")).placeholder(tr(ui, "grove-rf-what-hint"));
    what.set_value(&old.what);
    let title = w::text_input(ui, tr(ui, "grove-rf-name"))
        .placeholder(tr(ui, "grove-rf-name-hint"))
        .max_length(120);
    title.set_value(&old.title);
    let at = w::text_input(ui, tr(ui, "grove-rf-at")).placeholder("08:00");
    at.set_value(if old.at.is_empty() { "08:00" } else { &old.at });
    let once = w::text_input(ui, tr(ui, "grove-rf-datetime")).placeholder(tr(
        ui,
        if was_once { "grove-rf-once-keep" } else { "grove-rf-once-hint" },
    ));
    let hour_labels: Vec<String> = hours
        .iter()
        .map(|h| say(ui, "grove-rf-hours-option", &[("count", (*h).into())]))
        .collect();
    let when_labels: Vec<String> = [
        "grove-when-weekdays",
        "grove-when-daily",
        "grove-when-days",
        "grove-when-hourly",
        "grove-when-every",
        "grove-when-once",
    ]
    .iter()
    .map(|id| tr(ui, id))
    .collect();
    let can_phone = grove.head.get().is_some_and(|h| h.owner_channel.is_some());
    let slot: Rc<RefCell<Option<w::Modal>>> = Rc::new(RefCell::new(None));
    let err = Signal::new(String::new());
    let what_f = what.clone();
    let title_f = title.clone();
    let at_f = at.clone();
    let once_f = once.clone();
    let g = grove.clone();
    // Turns true when the server has the routine; only then does the dialog close.
    let saved = Signal::new(false);
    let save_ui = ui.clone();
    let save = w::button(ui, tr(ui, "grove-rf-save"), move || {
        let body_text = what_f.value().trim().to_string();
        if body_text.is_empty() {
            err.set(tr(&save_ui, "grove-rf-err-empty"));
            return;
        }
        let picked = match choice.get() {
            1 => ScheduleChoice::Daily,
            2 => ScheduleChoice::Weekly,
            3 => ScheduleChoice::Hourly,
            4 => ScheduleChoice::Every,
            5 => ScheduleChoice::Once,
            _ => ScheduleChoice::Weekdays,
        };
        let hour = hours.get(every_hours.get()).copied().unwrap_or(2) as f64;
        let day_list = days.get();
        let schedule = logic::schedule_from_choice(
            picked,
            Some(&at_f.value()),
            Some(hour),
            &day_list,
            Some(&once_f.value()),
            now_ms(),
        );
        let mut body = serde_json::json!({
            "what": body_text,
            "mode": if task_mode.get() { "task" } else { "remind" },
            "schedule": {
                "kind": schedule.kind,
                "every_minutes": schedule.every_minutes,
                "at": schedule.at,
                "days": schedule.days,
                "once_at": schedule.once_at,
            },
            "deliver": if phone.get() { "both" } else { "grove" },
        });
        let named = title_f.value().trim().to_string();
        if !named.is_empty() {
            body["title"] = serde_json::Value::String(named);
        }
        // An edited one-off with no new time keeps the time it has.
        if was_once && picked == ScheduleChoice::Once && once_f.value().trim().is_empty() {
            if let Some(map) = body.as_object_mut() {
                map.remove("schedule");
            }
        }
        err.set(String::new());
        g.save_routine(edit_id.clone(), body, saved, err);
    });
    let slot_c = slot.clone();
    let cancel = w::button(ui, tr(ui, "cancel"), move || {
        if let Some(m) = slot_c.borrow().clone() {
            m.close();
        }
    })
    .variant("quiet");
    let mut form = w::column(ui)
        .gap(unit)
        .child(w::heading(ui, 2, heading.clone()))
        .child(w::button(ui, say(ui, "grove-rf-does-it", &[("name", name.as_str().into())]), move || task_mode.set(true)))
        .child(w::button(ui, tr(ui, "grove-rf-remind"), move || task_mode.set(false)))
        .child(what.el())
        .child(title.el())
        .child(w::text(ui, tr(ui, "grove-rf-when")))
        .child(w::select(ui, tr(ui, "grove-rf-when"), when_labels, choice))
        .child(at.el())
        .child(w::select(ui, tr(ui, "grove-rf-hours"), hour_labels, every_hours))
        .child(once.el())
        .child(day_row(ui, days))
        .child(w::text(ui, "").variant("muted").text({
            let name = name.clone();
            let u = ui.clone();
            move || {
                if task_mode.get() {
                    say(&u, "grove-rf-task-note", &[("name", name.as_str().into())])
                } else {
                    tr(&u, "grove-rf-remind-note")
                }
            }
        }));
    if can_phone {
        form = form.child(w::check(ui, tr(ui, "grove-rf-phone"), phone));
    }
    form = form
        .child(w::text(ui, "").variant("error").text(move || err.get()))
        .child(w::row(ui).gap(unit).child(cancel).child(save));
    let slot_w = slot.clone();
    let form = form.child(ui.el("routine-saved").bind(move || {
        if saved.get() {
            if let Some(m) = slot_w.borrow().clone() {
                m.close();
            }
        }
    }));
    let modal = w::modal(ui, heading.as_str(), form, true);
    *slot.borrow_mut() = Some(modal);
}

fn day_row(ui: &Ui, days: Signal<Vec<String>>) -> El {
    let codes = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
    let mut row = w::row(ui).gap(ui.theme().spacing.unit);
    for code in codes {
        let code = code.to_string();
        let label = tr(ui, &format!("grove-day-{code}"));
        let days_b = days;
        let code_b = code.clone();
        row = row.child(w::button(ui, label, move || {
            days_b.update(|list| {
                if list.iter().any(|d| d == &code_b) {
                    list.retain(|d| d != &code_b);
                } else {
                    list.push(code_b.clone());
                }
            });
        }));
    }
    row
}

fn now_ms() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}
