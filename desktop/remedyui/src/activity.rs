//! The live line under her reply: what she is doing now, in plain words, and for how long.
//! A press opens the steps and the thinking behind it. Studio and Grove share it.

use std::rc::Rc;
use std::time::Duration;

use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::layout::{Align, Length};
use remedy_ui::reactive::{untrack, Signal};
use remedy_ui::style::StylePatch;
use remedy_ui::view::AmbientLoop;
use remedy_ui::widgets as w;
use remedy_ui::{show, El, Ui};

use crate::studio::Studio;
use crate::tokens;
use crate::work::{self, StepStatus};

/// The steps listed when the line is open; older ones are in the Actions pane.
const RECENT: usize = 12;

/// "5s", "2m 14s", "1h 05m": short, and counting only what matters at that length.
pub fn elapsed_text(secs: i64) -> String {
    let s = secs.max(0);
    let (h, m, s) = (s / 3600, s / 60 % 60, s % 60);
    if h > 0 {
        crate::tr("live-time-h", &[("h", h.to_string().into()), ("m", format!("{m:02}").into())])
    } else if m > 0 {
        crate::tr("live-time-m", &[("m", m.to_string().into()), ("s", format!("{s:02}").into())])
    } else {
        crate::tr("live-time-s", &[("s", s.to_string().into())])
    }
}

/// One step as the open line lists it.
#[derive(Clone, PartialEq)]
struct Done {
    id: String,
    mark: &'static str,
    text: String,
    failed: bool,
}

/// The line for the Studio chat's live turn.
pub fn studio_line(ui: &Ui, studio: Studio) -> El {
    let (now, steps, thinking) = (studio.clone(), studio.clone(), studio.clone());
    let started = untrack(|| studio.active.get().and_then(|sid| studio.depth.job(&sid)).map(|j| j.started_secs));
    let clock = studio;
    line(
        ui,
        move || {
            let sid = now.active.get().unwrap_or_default();
            if now.depth.session_waiting(&sid) {
                return crate::tr("live-approval", &[]);
            }
            if let Some(doing) = now
                .live_steps
                .with(|s| s.iter().rev().find(|s| s.status == StepStatus::Running).map(|s| s.doing.clone()))
            {
                return doing;
            }
            let writing = now
                .partial
                .with(|text| now.live_breaks.with(|b| !work::reply_after(text, b).trim().is_empty()));
            if writing { crate::tr("live-writing", &[]) } else { thinking_text(&now.live_thinking.get()) }
        },
        move || {
            steps.live_steps.with(|all| {
                all.iter()
                    .map(|s| Done {
                        id: s.id.clone(),
                        mark: match s.status {
                            StepStatus::Running => "•",
                            StepStatus::Done => "✓",
                            StepStatus::Error => "✗",
                        },
                        text: s.doing.clone(),
                        failed: s.status == StepStatus::Error,
                    })
                    .collect()
            })
        },
        move || thinking.live_thinking.get(),
        move || started.map(|at| clock.now() - at),
    )
}

/// The line for a chat that keeps only what its calls were (Grove).
pub fn plain_line(
    ui: &Ui,
    waiting: impl Fn() -> bool + 'static,
    calls: impl Fn() -> Vec<String> + Clone + 'static,
    thinking: impl Fn() -> String + Clone + 'static,
) -> El {
    let (last, thought) = (calls.clone(), thinking.clone());
    let started = crate::time::now_secs();
    line(
        ui,
        move || {
            if waiting() {
                return crate::tr("live-approval", &[]);
            }
            last().pop().unwrap_or_else(|| thinking_text(&thought()))
        },
        move || {
            calls()
                .into_iter()
                .enumerate()
                .map(|(i, text)| Done { id: i.to_string(), mark: "•", text, failed: false })
                .collect()
        },
        thinking,
        move || Some(crate::time::now_secs() - started),
    )
}

fn thinking_text(thinking: &str) -> String {
    match work::latest_thought(thinking) {
        Some(now) => crate::tr("chat-thinking-now", &[("now", now.into())]),
        None => crate::tr("work-thinking", &[]),
    }
}

fn line(
    ui: &Ui,
    what: impl Fn() -> String + 'static,
    steps: impl Fn() -> Vec<Done> + 'static,
    thinking: impl Fn() -> String + 'static,
    elapsed: impl Fn() -> Option<i64> + 'static,
) -> El {
    let colors = ui.theme().colors.clone();
    let gap = tokens::space();
    let open = Signal::new(false);
    let tick = Signal::new(0u64);
    every_second(ui, tick);

    let what = Rc::new(what);
    let label = what.clone();
    let time = w::text(ui, "")
        .text(move || {
            tick.get();
            elapsed().map(elapsed_text).unwrap_or_default()
        })
        .nowrap()
        .layout(|l| l.shrink = 0.0)
        .style(tokens::typo(tokens::BODY).foreground(colors.muted));
    let head = w::row(ui)
        .align(Align::Center)
        .gap(gap * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(dots(ui, colors.accent))
        .child(
            w::text(ui, "")
                .text(move || what())
                .truncate()
                .layout(|l| {
                    l.min_width = Length::Px(0.0);
                    l.shrink = 1.0;
                })
                .style(tokens::typo(tokens::BODY).foreground(colors.text)),
        )
        .child(time)
        .child(
            w::text(ui, "")
                .text(move || if open.get() { "▾".to_string() } else { "▸".to_string() })
                .layout(|l| l.shrink = 0.0)
                .style(tokens::typo(tokens::META).foreground(colors.muted)),
        )
        .on_click(move || open.update(|v| *v = !*v))
        .semantics(move || {
            // The time is left out: a reader must not say it again every second.
            Semantics::new(Role::Button)
                .label(label())
                .description(crate::tr("live-steps", &[]))
                .expanded(open.get())
                .action(Action::Click)
        });

    let (steps, thinking) = (Rc::new(steps), Rc::new(thinking));
    let u = ui.clone();
    let body = show(ui, move || open.get(), move || details(&u, steps.clone(), thinking.clone()))
        .enter(tokens::appear(ui))
        .el();
    w::column(ui)
        .gap(gap)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(head)
        .child(body)
}

fn details(ui: &Ui, steps: Rc<impl Fn() -> Vec<Done> + 'static>, thinking: Rc<impl Fn() -> String + 'static>) -> El {
    let colors = ui.theme().colors.clone();
    let recent: Signal<Vec<Done>> = Signal::new(Vec::new());
    let list = w::column(ui).gap(tokens::space() * 0.5).bind(move || {
        let mut all = steps();
        let from = all.len().saturating_sub(RECENT);
        let _ = recent.try_set(all.split_off(from));
    });
    let u = ui.clone();
    let (muted, danger) = (colors.muted, colors.danger);
    let list = w::for_each(
        &list,
        recent,
        // A step's mark changes when it ends, so its state is part of what it is.
        |d| format!("{}{}{}", d.id, d.mark, d.text),
        move |d| {
            w::text(&u, format!("{}  {}", d.mark, d.text))
                .truncate()
                .layout(|l| l.min_width = Length::Px(0.0))
                .style(tokens::typo(tokens::META).foreground(if d.failed { danger } else { muted }))
        },
    );
    let thought = w::text(ui, "")
        .text(move || thinking().trim().to_string())
        .selectable(true)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .style(tokens::typo(tokens::META).foreground(colors.muted));
    w::column(ui)
        .gap(tokens::space() * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(list)
        .child(thought)
}

/// Three dots that take turns to fade. They rest, all shown, under reduced motion.
fn dots(ui: &Ui, color: remedy_ui::core::Color) -> El {
    let mut row = w::row(ui).align(Align::Center).gap(3.0).layout(|l| l.shrink = 0.0);
    for i in 0..3 {
        row = row.child(
            ui.el("live-activity-dot")
                .layout(|l| {
                    l.width = Length::Px(4.0);
                    l.height = Length::Px(4.0);
                    l.shrink = 0.0;
                })
                .style(StylePatch::new().background(color).radius(tokens::corner(tokens::Corner::Pill)))
                .ambient_loop(AmbientLoop::pulse(1.0, 0.25, Duration::from_millis(1200)).phase(1.0 - i as f32 / 3.0)),
        );
    }
    row
}

/// Counts seconds for as long as `tick` lives: it goes with the turn's row.
fn every_second(ui: &Ui, tick: Signal<u64>) {
    let again = ui.clone();
    ui.after(Duration::from_secs(1), move || {
        if tick.try_update(|n| *n = n.wrapping_add(1)).is_ok() {
            every_second(&again, tick);
        }
    });
}

#[cfg(test)]
mod tests {
    use super::elapsed_text;

    #[test]
    fn time_reads_at_the_length_it_is() {
        let plain = |s: i64| elapsed_text(s).replace(['\u{2068}', '\u{2069}'], "");
        assert_eq!(plain(-3), "0s");
        assert_eq!(plain(59), "59s");
        assert_eq!(plain(925), "15m 25s");
        assert_eq!(plain(3_900), "1h 05m");
    }
}
