//! House-rules banner shown after an update. It is not the installer screen.
//!
//! Buttons clear `open`. `go` and `later` tell the gate which one was pressed.
//! The copy comes from the server when it has any, otherwise the fallback.
//! The banner lives in the Grove page flow, below the header and above the
//! composer, so it cannot cover either.

use remedy_ui::a11y::{Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::layout::{Align, Justify, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::style::StylePatch;
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

use super::chrome;
use super::model::{OFFER_BODY, OFFER_PRIMARY, OFFER_SECONDARY, OFFER_TITLE, OfferCopy};
use crate::logo;
use crate::settings::bits::{tx};

#[derive(Clone)]
pub struct Offer {
    pub open: Signal<bool>,
    pub title: Signal<String>,
    pub body: Signal<String>,
    pub primary: Signal<String>,
    pub secondary: Signal<String>,
    pub go: Signal<bool>,
    pub later: Signal<bool>,
}

impl Offer {
    pub fn closed() -> Self {
        Self::with(false)
    }

    /// Open, with the fallback that names the changes that actually ship.
    pub fn preview() -> Self {
        Self::with(true)
    }

    fn with(open: bool) -> Self {
        let copy = OfferCopy::default();
        Self {
            open: Signal::new(open),
            title: Signal::new(copy.title),
            body: Signal::new(copy.body),
            primary: Signal::new(copy.primary),
            secondary: Signal::new(copy.secondary),
            go: Signal::new(false),
            later: Signal::new(false),
        }
    }

    pub fn show(&self, copy: OfferCopy) {
        let copy = fill_blanks(copy);
        self.title.set(copy.title);
        self.body.set(copy.body);
        self.primary.set(copy.primary);
        self.secondary.set(copy.secondary);
        self.go.set(false);
        self.later.set(false);
        self.open.set(true);
    }
}

fn fill_blanks(copy: OfferCopy) -> OfferCopy {
    OfferCopy {
        title: if copy.title.trim().is_empty() {
            tx(OFFER_TITLE)
        } else {
            copy.title
        },
        body: if copy.body.trim().is_empty() {
            tx(OFFER_BODY)
        } else {
            copy.body
        },
        primary: if copy.primary.trim().is_empty() {
            tx(OFFER_PRIMARY)
        } else {
            copy.primary
        },
        secondary: if copy.secondary.trim().is_empty() {
            tx(OFFER_SECONDARY)
        } else {
            copy.secondary
        },
    }
}

/// In-flow banner for the Grove content area. Closed, it takes no space.
pub fn offer_banner(ui: &Ui, offer: Offer) -> El {
    crate::settings::bits::bind_ui(ui);
    let open = offer.open.clone();
    let ui_body = ui.clone();
    show(
        ui,
        move || open.get(),
        move || banner_card(&ui_body, offer.clone()),
    )
    .el()
    .layout(|l| {
        l.width = Length::Percent(1.0);
        l.shrink = 0.0;
    })
}

/// Standalone preview of the banner on a plain page (button tests).
pub fn offer_overlay(ui: &Ui, offer: Offer) -> El {
    crate::settings::bits::bind_ui(ui);
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    w::column(ui)
        .align(Align::Center)
        .justify(Justify::Start)
        .padding(Insets::all(unit * 3.0))
        .style(
            StylePatch::new()
                .background(colors.bg)
                .foreground(colors.text),
        )
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
        })
        .child(offer_banner(ui, offer))
}

fn banner_card(ui: &Ui, offer: Offer) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let line = colors.line.unwrap_or(colors.muted);
    let title = offer.title.clone();
    let body = w::column(ui)
        .gap(unit * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.max_width = Length::Px(640.0);
            l.shrink = 1.0;
        })
        .child(
            w::row(ui)
                .align(Align::Center)
                .gap(unit * 1.5)
                .child(logo::mark(ui, 22.0))
                .child(w::text(ui, "").variant("strong").text({
                    let title = title.clone();
                    move || title.get()
                })),
        )
        .child(w::text(ui, "").variant("muted").text({
            let body = offer.body.clone();
            move || body.get()
        }))
        .child(
            w::row(ui)
                .gap(unit)
                .align(Align::Center)
                .justify(Justify::End)
                .layout(|l| l.width = Length::Percent(1.0))
                .child(chrome::quiet(ui, offer.secondary.get(), {
                    let offer = offer.clone();
                    move || {
                        offer.later.set(true);
                        offer.open.set(false);
                    }
                }))
                .child(chrome::primary(ui, offer.primary.get(), {
                    let offer = offer.clone();
                    move || {
                        offer.go.set(true);
                        offer.open.set(false);
                    }
                })),
        );
    w::column(ui)
        .align(Align::Center)
        .padding(Insets {
            top: unit,
            end: unit * 3.0,
            bottom: unit,
            start: unit * 3.0,
        })
        .layout(|l| l.width = Length::Percent(1.0))
        .semantics({
            let title = title.clone();
            move || Semantics::new(Role::Region).label(title.get())
        })
        .child(
            w::column(ui)
                .padding(Insets::all(unit * 2.0))
                .layout(|l| {
                    l.width = Length::Percent(1.0);
                    l.max_width = Length::Px(720.0);
                })
                .style(
                    StylePatch::new()
                        .background(colors.card)
                        .radius(ui.theme().radii.large)
                        .border(line)
                        .border_width(1.0),
                )
                .child(body),
        )
}
