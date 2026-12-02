//! Shared shell chrome: backdrop, card, chips, choice rows, buttons.

use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::style::StylePatch;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

use crate::settings::bits::{tx};

pub fn when(ui: &Ui, on: impl Fn() -> bool + 'static, body: impl Fn() -> El + 'static) -> El {
    let u = ui.clone();
    show(ui, on, body).fallback(move || u.el("off")).el()
}

/// `when`, but the body receives its own `Ui`. A `'static` closure cannot borrow the caller's.
pub fn when_ui(ui: &Ui, on: impl Fn() -> bool + 'static, body: impl Fn(&Ui) -> El + 'static) -> El {
    let ui_body = ui.clone();
    when(ui, on, move || body(&ui_body))
}

/// Centered card on the setup wash.
pub fn center(ui: &Ui, inner: El, width: f32) -> El {
    crate::fonts::prepare_theme(ui, &crate::fonts::Fonts::load());
    let colors = ui.theme().colors.clone();
    w::column(ui)
        .align(Align::Center)
        .justify(Justify::Center)
        .padding(Insets::all(ui.theme().spacing.unit * 3.0))
        .style(StylePatch::new().background(crate::tokens::surface_base(&colors)))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
        })
        .child(card(ui, inner, width))
}

pub fn card(ui: &Ui, inner: El, width: f32) -> El {
    let colors = ui.theme().colors.clone();
    let unit = ui.theme().spacing.unit;
    w::column(ui)
        .gap(unit * 2.0)
        .padding(Insets::all(unit * 4.0))
        .style(crate::tokens::raised_surface(&colors))
        .layout(|l| {
            l.width = Length::Px(width);
            l.max_width = Length::Percent(1.0);
            l.shrink = 1.0;
        })
        .child(inner)
}

pub fn progress_bar(ui: &Ui, fraction: Signal<Option<f32>>) -> El {
    w::progress(ui, tx("setup-setup-progress"), fraction).layout(|l| {
        l.width = Length::Percent(1.0);
        l.height = Length::Px(8.0);
    })
}

/// A multi-line choice. The button label is the title, so tests can find it.
pub fn choice(
    ui: &Ui,
    title: impl Into<String>,
    body: impl Into<String>,
    selected: impl Fn() -> bool + 'static,
    on_press: impl Fn() + 'static,
) -> El {
    let title: String = title.into();
    let body: String = body.into();
    let colors = ui.theme().colors.clone();
    let unit = ui.theme().spacing.unit;
    let el = w::column(ui)
        .gap(unit * 0.4)
        .align(Align::Start)
        .padding(Insets::all(unit * 2.0))
        .layout(|l| l.width = Length::Percent(1.0))
        .child(w::text(ui, title.clone()).variant("strong"))
        .child(w::text(ui, body).variant("muted"))
        .on_click(on_press)
        .semantics(Semantics::new(Role::Button).label(title).action(Action::Click));
    let el2 = el.clone();
    let radius = ui.theme().radii.medium;
    el.bind(move || {
        let on = selected();
        let bg = if on {
            colors.accent.mix_oklab(colors.bg, 0.82)
        } else {
            colors.panel
        };
        let border = if on { colors.accent } else { colors.line.unwrap_or(colors.muted) };
        el2.clone().style(
            StylePatch::new()
                .background(bg)
                .border(border)
                .border_width(if on { 1.5 } else { 1.0 })
                .radius(radius),
        );
    })
}

pub fn primary(ui: &Ui, label: impl Into<String>, on_press: impl Fn() + 'static) -> El {
    w::button(ui, label.into(), on_press).variant("primary")
}

pub fn quiet(ui: &Ui, label: impl Into<String>, on_press: impl Fn() + 'static) -> El {
    w::button(ui, label.into(), on_press).variant("quiet")
}

pub fn actions(ui: &Ui, children: Vec<El>) -> El {
    let mut row = w::row(ui)
        .gap(ui.theme().spacing.unit)
        .align(Align::Center)
        .justify(Justify::End)
        .layout(|l| l.width = Length::Percent(1.0));
    for child in children {
        row = row.child(child);
    }
    row
}

pub fn stack(ui: &Ui, children: Vec<El>) -> El {
    let unit = ui.theme().spacing.unit;
    let mut col = w::column(ui)
        .gap(unit * 1.5)
        .layout(|l| l.width = Length::Percent(1.0));
    for child in children {
        col = col.child(child);
    }
    col
}

pub fn heading(ui: &Ui, text: &str) -> El {
    w::text(ui, text.to_string()).variant("heading")
}

pub fn sub(ui: &Ui, text: &str) -> El {
    w::text(ui, text.to_string()).variant("muted")
}

pub fn error_text(ui: &Ui, text: Signal<String>) -> El {
    let colors = ui.theme().colors.clone();
    let ui_body = ui.clone();
    when(
        ui,
        {
            let text = text.clone();
            move || !text.get().trim().is_empty()
        },
        move || {
            w::text(&ui_body, "")
                .variant("muted")
                .text({
                    let text = text.clone();
                    move || text.get()
                })
                .style(StylePatch::new().foreground(colors.danger))
        },
    )
}

