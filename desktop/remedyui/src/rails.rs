//! Left and right workspace rails around the chat well.
//!
//! Each rail is a thin strip, an icon rail, or an icon rail plus a panel. It
//! can be dragged to any edge of the window ([`Edge`]); "left" and "right" name
//! the two rails, and are where they start.
//! The icon rail stays on the outer edge. Width, slide, and mode persist
//! through [`crate::layout`]. A narrow window (≤ 760 px) shows one panel at
//! a time and leaves the saved layout alone.

use std::cell::{Cell, RefCell};
use std::path::PathBuf;
use std::rc::Rc;
use std::sync::atomic::{AtomicBool, Ordering};

use remedy_ui::a11y::{Action, Current, Role, Semantics};
use remedy_ui::core::{Color, Insets, Point, Size, Vec2};
use remedy_ui::input::{Buttons, Key, KeyEvent, PointerPhase};
use remedy_ui::layout::{AUTO, Align, Justify, Length, Position};
use remedy_ui::reactive::{Scope, Signal, untrack};
use remedy_ui::style::{BorderEdge, BorderSide, Shadow, StylePatch};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};

use crate::layout::{
    self, Edge, LayoutPatch, NARROW_MAX, RAIL_WIDTH_DEFAULT, RAIL_WIDTH_MAX, RAIL_WIDTH_MIN, RailMode,
    Side, SlideId, WorkspaceLayout, clamp_rail_width, layout_open_browser,
    layout_open_browser_beside_settings, layout_patch,
    layout_move, layout_swap, layout_toggle_settings, normalize,
};
use crate::{messages, sidebar, slides::Workspace, studio::Studio};

const THIN_W: f32 = 12.0;
const RAIL_W: f32 = crate::tokens::RAIL;
const HANDLE_W: f32 = 5.0;
const ICON_BTN: f32 = crate::tokens::RAIL_BTN;
const HEADER_H: f32 = 36.0;

/// A slide pulled out of its rail. Not persisted: it is window state.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct Popout {
    slide: SlideId,
    fullscreen: bool,
}

struct Built {
    key: (RailMode, SlideId, bool, bool),
    /// The panel body, so a width drag can resize it without remounting.
    body: Option<El>,
    /// Owns what the rail built, so the binding running again (a window resize)
    /// does not dispose the signals inside it: the session list kept its rows but
    /// stopped taking new ones.
    scope: Option<Scope>,
}

/// Live rails: layout signal, the temporary narrow side, and popout.
#[derive(Clone)]
pub struct WorkspaceChrome {
    layout: Signal<WorkspaceLayout>,
    /// Which side is temporarily open while the window is narrow.
    narrow_side: Signal<Option<Side>>,
    popout: Signal<Option<Popout>>,
    was_narrow: Rc<Cell<bool>>,
    previous: Rc<RefCell<WorkspaceLayout>>,
    /// `None` for previews, so goldens never write `~/.remedy`.
    persist: Option<PathBuf>,
}

impl WorkspaceChrome {
    /// Load the saved layout and write later changes back.
    pub fn load() -> Self {
        let dir = layout::layout_dir();
        let layout = layout::load_workspace_layout_from(&dir);
        Self::new(layout, Some(dir))
    }

    /// A fixed layout that is not written to disk.
    pub fn fixed(layout: WorkspaceLayout) -> Self {
        Self::new(normalize(layout), None)
    }

    fn new(layout: WorkspaceLayout, persist: Option<PathBuf>) -> Self {
        WorkspaceChrome {
            layout: Signal::new(layout),
            narrow_side: Signal::new(None),
            popout: Signal::new(None),
            was_narrow: Rc::new(Cell::new(false)),
            previous: Rc::new(RefCell::new(layout)),
            persist,
        }
    }

    /// The layout as saved, including while a narrow window is overriding it.
    pub fn layout(&self) -> WorkspaceLayout {
        self.layout.get()
    }

    fn commit(&self, layout: WorkspaceLayout) {
        let layout = normalize(layout);
        if self.layout.get() == layout {
            return;
        }
        self.layout.set(layout);
        if let Some(dir) = &self.persist {
            layout::save_workspace_layout_to(dir, &layout);
        }
    }

    fn patch(&self, patch: LayoutPatch) {
        let prev = self.layout.get();
        self.commit(layout_patch(&prev, &patch));
    }

    /// Swap slides, widths, and rail modes.
    pub fn swap(&self) {
        let prev = self.layout.get();
        self.commit(layout_swap(&prev));
    }

    /// Dock a rail at another edge of the window.
    pub fn move_rail(&self, side: Side, edge: Edge) {
        let prev = self.layout.get();
        self.commit(layout_move(&prev, side, edge));
    }

    /// Icon click. The open active tab collapses to icons. Otherwise the
    /// slide is stored on this side and the panel opens.
    pub fn select(&self, side: Side, id: SlideId) {
        let mode = self.display_mode(side);
        let layout = self.layout.get();
        if mode == RailMode::Open && layout.slide(side) == id {
            self.set_mode(side, RailMode::Icons);
            return;
        }
        let patch = match side {
            Side::Left => LayoutPatch {
                left: Some(id),
                ..LayoutPatch::default()
            },
            Side::Right => LayoutPatch {
                right: Some(id),
                ..LayoutPatch::default()
            },
        };
        self.commit(layout_patch(&layout, &patch));
        if mode != RailMode::Open {
            self.set_mode(side, RailMode::Open);
        }
    }

    /// Chevron: open becomes icons, icons becomes open.
    pub fn toggle_open(&self, side: Side) {
        let next = if self.display_mode(side) == RailMode::Open {
            RailMode::Icons
        } else {
            RailMode::Open
        };
        self.set_mode(side, next);
    }

    /// Header ✕ and the rail ✕. While narrow, thin is shown as icons.
    pub fn collapse_thin(&self, side: Side) {
        self.set_mode(side, RailMode::Thin);
    }

    /// What this side shows. Clicks use this; drawing uses the live window width.
    pub fn display_mode(&self, side: Side) -> RailMode {
        if self.was_narrow.get() {
            if self.narrow_side.get() == Some(side) {
                RailMode::Open
            } else {
                RailMode::Icons
            }
        } else {
            self.layout.get().rail(side)
        }
    }

    fn set_mode(&self, side: Side, mode: RailMode) {
        if self.was_narrow.get() {
            let next = if mode == RailMode::Open {
                Some(side)
            } else {
                None
            };
            self.narrow_side.set_if_changed(next);
            return;
        }
        let open = mode == RailMode::Open;
        let patch = match side {
            Side::Left => LayoutPatch {
                left_rail: Some(mode),
                left_open: Some(open),
                ..LayoutPatch::default()
            },
            Side::Right => LayoutPatch {
                right_rail: Some(mode),
                right_open: Some(open),
                ..LayoutPatch::default()
            },
        };
        self.patch(patch);
    }

    /// Drag, arrow keys, or a double-click reset.
    pub fn set_width(&self, side: Side, width: u32) {
        let width = clamp_rail_width(f64::from(width), width);
        if self.layout.get().width(side) == width {
            return;
        }
        let patch = match side {
            Side::Left => LayoutPatch {
                left_width: Some(width),
                ..LayoutPatch::default()
            },
            Side::Right => LayoutPatch {
                right_width: Some(width),
                ..LayoutPatch::default()
            },
        };
        self.patch(patch);
    }

    /// Status-bar Settings: open on the right, or collapse when it already is.
    pub fn toggle_settings(&self) {
        let prev = self.layout.get();
        self.commit(layout_toggle_settings(&prev));
    }

    /// Collapse every rail that is showing Settings. Used by Escape.
    pub fn collapse_settings(&self) {
        for side in [Side::Left, Side::Right] {
            if self.display_mode(side) == RailMode::Open
                && self.layout.get().slide(side) == SlideId::Settings
            {
                self.collapse_thin(side);
            }
        }
    }

    /// Browser on the right, never on both sides.
    pub fn open_browser(&self) {
        let prev = self.layout.get();
        self.commit(layout_open_browser(&prev));
    }

    /// OAuth: Browser beside Settings so Settings stays mounted.
    pub fn open_browser_beside_settings(&self) {
        let prev = self.layout.get();
        self.commit(layout_open_browser_beside_settings(&prev));
    }

    /// Pop Terminal, Browser, or Scratch out of the rail.
    pub fn pop_out(&self, side: Side, fullscreen: bool) {
        let slide = self.layout.get().slide(side);
        if !slide.popout() {
            return;
        }
        self.popout
            .set_if_changed(Some(Popout { slide, fullscreen }));
    }

    /// Put the slide back in its rail.
    pub fn close_popout(&self) {
        self.popout.set_if_changed(None);
    }

    /// Full window, or the floating frame.
    pub fn toggle_popout_fullscreen(&self) {
        let Some(pop) = self.popout.get() else { return };
        self.popout.set_if_changed(Some(Popout {
            fullscreen: !pop.fullscreen,
            ..pop
        }));
    }

    /// Viewport bookkeeping. `width` and `layout` are read by the caller so a
    /// bind can subscribe before this writes [`Self::narrow_side`].
    pub fn apply_narrow(&self, width: f32, layout: WorkspaceLayout) {
        let narrow = width > 0.0 && width <= NARROW_MAX;
        let crossed = narrow != self.was_narrow.get();
        if crossed {
            self.was_narrow.set(narrow);
            // Keep an already-open panel (prefer Settings) so Search stays
            // reachable at 700px. Clearing this used to collapse both sides
            // to icon rails as soon as the window crossed NARROW_MAX.
            self.narrow_side.set_if_changed(if narrow {
                preferred_narrow_side(layout)
            } else {
                None
            });
        }
        let old = *self.previous.borrow();
        if !crossed && narrow && old != layout {
            if layout.right_rail == RailMode::Open
                && (old.right_rail != RailMode::Open || old.right != layout.right)
            {
                self.narrow_side.set_if_changed(Some(Side::Right));
            } else if layout.left_rail == RailMode::Open
                && (old.left_rail != RailMode::Open || old.left != layout.left)
            {
                self.narrow_side.set_if_changed(Some(Side::Left));
            }
        }
        *self.previous.borrow_mut() = layout;
    }

}

thread_local! {
    static LIVE_CHROME: RefCell<Option<WorkspaceChrome>> = const { RefCell::new(None) };
}

static PENDING_BROWSER: AtomicBool = AtomicBool::new(false);
static PENDING_BESIDE: AtomicBool = AtomicBool::new(false);

/// Remember the Studio rails so the computer-use host can open Browser.
pub fn bind_chrome(chrome: WorkspaceChrome) {
    if PENDING_BESIDE.swap(false, Ordering::SeqCst) {
        chrome.open_browser_beside_settings();
    } else if PENDING_BROWSER.swap(false, Ordering::SeqCst) {
        chrome.open_browser();
    }
    LIVE_CHROME.with(|slot| *slot.borrow_mut() = Some(chrome));
}

/// Clear a retired shell only if a replacement has not already bound its rails.
pub fn unbind_chrome_if_current(chrome: &WorkspaceChrome) {
    LIVE_CHROME.with(|slot| {
        let mut live = slot.borrow_mut();
        if live.as_ref().is_some_and(|active| active.layout == chrome.layout) {
            *live = None;
        }
    });
}

#[cfg(test)]
pub fn unbind_chrome() {
    LIVE_CHROME.with(|slot| *slot.borrow_mut() = None);
}

/// Clean view folds both rails to thin strips (still a click from open) and
/// returns what they showed, so leaving Clean puts them back.
pub fn fold_rails_for_clean() -> Option<(RailMode, RailMode)> {
    let chrome = LIVE_CHROME.with(|slot| slot.borrow().clone())?;
    let was = (chrome.display_mode(Side::Left), chrome.display_mode(Side::Right));
    chrome.collapse_thin(Side::Left);
    chrome.collapse_thin(Side::Right);
    Some(was)
}

pub fn restore_rails(left: RailMode, right: RailMode) {
    if let Some(chrome) = LIVE_CHROME.with(|slot| slot.borrow().clone()) {
        chrome.set_mode(Side::Left, left);
        chrome.set_mode(Side::Right, right);
    }
}

#[cfg(test)]
pub fn chrome_bound() -> bool {
    LIVE_CHROME.with(|slot| slot.borrow().is_some())
}

/// Browser on the right. If Studio is not mounted yet, the next [`bind_chrome`] opens it.
pub fn request_open_browser() -> bool {
    LIVE_CHROME.with(|slot| {
        if let Some(chrome) = slot.borrow().clone() {
            chrome.open_browser();
            true
        } else {
            PENDING_BROWSER.store(true, Ordering::SeqCst);
            false
        }
    })
}

/// OAuth: Browser beside Settings, so the form stays mounted.
pub fn request_open_browser_beside_settings() -> bool {
    LIVE_CHROME.with(|slot| {
        if let Some(chrome) = slot.borrow().clone() {
            chrome.open_browser_beside_settings();
            true
        } else {
            PENDING_BESIDE.store(true, Ordering::SeqCst);
            false
        }
    })
}

#[derive(Clone)]
pub(crate) struct RailContent {
    pub studio: Studio,
    pub workspace: Workspace,
}

/// Both rails' places at `at`: whichever is docked there shows, the other takes no room.
pub(crate) fn edge(ui: &Ui, parent: El, chrome: &WorkspaceChrome, at: Edge, content: &RailContent) -> El {
    parent
        .child(side(ui, chrome.clone(), Side::Left, at, content.clone()))
        .child(side(ui, chrome.clone(), Side::Right, at, content.clone()))
}

/// One rail at one edge of the shell; empty while it is docked elsewhere. The structure is
/// rebuilt when the mode, the slide, or popout changes. A size drag only updates the pixels.
pub(crate) fn side(ui: &Ui, chrome: WorkspaceChrome, which: Side, at: Edge, content: RailContent) -> El {
    let root = ui.el("workspace_side");
    let root = if at.flat() { root.column() } else { root.row() };
    let root = root.layout(move |l| {
        along(l, at, Length::Percent(1.0));
        l.shrink = 0.0;
        l.grow = 0.0;
    });
    let built: Rc<RefCell<Option<Built>>> = Rc::new(RefCell::new(None));
    let removed = built.clone();
    root.clone().on_removed(move || {
        let scope = removed.borrow_mut().take().and_then(|panel| panel.scope);
        if let Some(scope) = scope {
            scope.dispose();
        }
    });
    let ui_b = ui.clone();
    let chrome_b = chrome.clone();
    let root_b = root.clone();
    root.clone().bind(move || {
        let window = ui_b.window_size();
        let window_w = window.width;
        let layout = chrome_b.layout.get();
        let narrow_side = chrome_b.narrow_side.get();
        let popped = chrome_b.popout.get();
        let slide = layout.slide(which);
        let mut mode = shown_mode(window_w, narrow_side, layout, which);
        if slide == SlideId::Browser && mode == RailMode::Open && crate::grove::alongside_visible() {
            mode = RailMode::Icons;
        }
        let hide_body = popped.is_some_and(|p| p.slide == slide);
        let gone = layout.at(which) != at || (which == Side::Left && crate::chrome::compact_now());
        let key = (mode, slide, hide_body, gone);
        let same = built.borrow().as_ref().is_some_and(|b| b.key == key);
        if !same {
            let built = built.clone();
            let ui = ui_b.clone();
            let root = root_b.clone();
            let chrome = chrome_b.clone();
            let content = content.clone();
            untrack(move || {
                let before = built.borrow_mut().take();
                let opens = mode == RailMode::Open && !gone
                    && before.as_ref().is_some_and(|b| b.key.0 != RailMode::Open || b.key.3);
                let old = before.and_then(|b| b.scope);
                let (body, scope) = Scope::detached(|| {
                    if gone {
                        root.clear();
                        None
                    } else {
                        mount(&ui, &root, &chrome, which, at, mode, slide, hide_body, &content)
                    }
                });
                // Not when the window opens, nor when only the slide changed.
                if opens && let Some(body) = &body {
                    let from = match at {
                        Edge::Left => Vec2::new(-14.0, 0.0),
                        Edge::Right => Vec2::new(14.0, 0.0),
                        Edge::Top => Vec2::new(0.0, -14.0),
                        Edge::Bottom => Vec2::new(0.0, 14.0),
                    };
                    remedy_ui::view::play_enter(body, &crate::tokens::slide_in(&ui, from));
                }
                *built.borrow_mut() = Some(Built { key, body, scope: Some(scope) });
                if let Some(old) = old {
                    old.dispose();
                }
            });
        }
        let size = body_size(at, layout.width(which), window.height);
        let total = if gone { 0.0 } else { side_width(mode, size) };
        root_b.clone().layout(|l| {
            along(l, at, Length::Percent(1.0));
            across(l, at, total);
            l.shrink = 0.0;
        });
        if mode == RailMode::Open
            && let Some(body) = built.borrow().as_ref().and_then(|b| b.body.clone())
        {
            body.layout(|l| {
                along(l, at, Length::Percent(1.0));
                across(l, at, size as f32);
                l.grow = 0.0;
                l.basis = Length::Auto;
                l.shrink = 1.0;
            });
        }
    });
    root
}

/// A rail's length, along its edge.
fn along(l: &mut remedy_ui::layout::LayoutStyle, at: Edge, v: Length) {
    if at.flat() {
        l.width = v;
        l.min_width = Length::Px(0.0);
    } else {
        l.height = v;
        l.min_height = Length::Px(0.0);
    }
}

/// A rail's thickness, from its edge toward the chat.
fn across(l: &mut remedy_ui::layout::LayoutStyle, at: Edge, px: f32) {
    let v = Length::Px(px);
    if at.flat() {
        (l.height, l.min_height, l.max_height) = (v, v, v);
    } else {
        (l.width, l.min_width, l.max_width) = (v, v, v);
    }
}

/// The panel's size as shown. Along the top or bottom the chat keeps nearly half the window.
fn body_size(at: Edge, stored: u32, window_h: f32) -> u32 {
    if at.flat() && window_h > 0.0 { stored.min((window_h * 0.55).max(160.0) as u32) } else { stored }
}

/// The side of a rail that faces the chat.
fn inner(at: Edge) -> BorderEdge {
    match at {
        Edge::Left => BorderEdge::End,
        Edge::Right => BorderEdge::Start,
        Edge::Top => BorderEdge::Bottom,
        Edge::Bottom => BorderEdge::Top,
    }
}

/// The arrow toward the chat (`true`) or toward the window's edge.
fn arrow(at: Edge, toward_chat: bool) -> w::Icon {
    match (at, toward_chat) {
        (Edge::Left, true) | (Edge::Right, false) => w::Icon::ChevronRight,
        (Edge::Left, false) | (Edge::Right, true) => w::Icon::ChevronLeft,
        (Edge::Top, true) | (Edge::Bottom, false) => w::Icon::ChevronDown,
        (Edge::Top, false) | (Edge::Bottom, true) => w::Icon::ChevronUp,
    }
}

/// How far a press moves before it is a rail being dragged, not a click.
const RAIL_DRAG_THRESHOLD: f32 = 10.0;

/// Lets `el` (a rail) be dragged to another edge of the window. A press that does not move
/// still reaches the button under it. The edge it would land on lights up.
fn draggable(ui: &Ui, el: El, chrome: &WorkspaceChrome, side: Side) -> El {
    let from: Rc<Cell<Option<(Point, bool)>>> = Rc::new(Cell::new(None));
    let hint: Rc<RefCell<Option<El>>> = Rc::new(RefCell::new(None));
    let target = Signal::new(Edge::Left);
    let (u, chrome, gone) = (ui.clone(), chrome.clone(), hint.clone());
    let clear = move || {
        if let Some(h) = hint.borrow_mut().take() {
            h.remove();
        }
        hint.clone()
    };
    el.on_removed(move || {
        if let Some(h) = gone.borrow_mut().take() {
            h.remove();
        }
    })
    .on_pointer(move |e| match e.phase {
        PointerPhase::Down if e.buttons.contains(Buttons::PRIMARY) => {
            from.set(Some((e.position, false)));
            true
        }
        PointerPhase::Move if !e.buttons.contains(Buttons::PRIMARY) => {
            let was = from.take().is_some();
            if was {
                clear();
            }
            was
        }
        PointerPhase::Move => {
            let Some((at, started)) = from.get() else { return false };
            let (dx, dy) = (e.position.x - at.x, e.position.y - at.y);
            if started || dx.hypot(dy) >= RAIL_DRAG_THRESHOLD {
                let size = u.window_size();
                target.set_if_changed(Edge::nearest(e.position.x, e.position.y, size.width, size.height));
                if !started {
                    from.set(Some((at, true)));
                    let slot = clear();
                    let shown = drop_hint(&u, target);
                    u.overlay(shown.clone());
                    remedy_ui::view::play_enter(
                        &shown,
                        &remedy_ui::view::Transition::fade(u.motion(remedy_ui::view::motion::Pace::Quick)),
                    );
                    *slot.borrow_mut() = Some(shown);
                }
            }
            true
        }
        PointerPhase::Up | PointerPhase::Cancel => {
            let Some((_, started)) = from.take() else { return false };
            clear();
            if started && e.phase == PointerPhase::Up {
                chrome.move_rail(side, target.get());
            }
            true
        }
        _ => false,
    })
}

/// The edge a dragged rail would land on.
fn drop_hint(ui: &Ui, target: Signal<Edge>) -> El {
    let accent = ui.theme().colors.accent;
    let u = ui.clone();
    let el = ui
        .el("rail_drop_hint")
        .style(StylePatch::new().background(accent.with_alpha(0.22)).border(accent).border_width(1.0))
        .semantics(Semantics::new(Role::Group).hidden(true));
    let shown = el.clone();
    el.bind(move || {
        let size = u.window_size();
        let at = target.get();
        let (w, h) = if at.flat() { (size.width, RAIL_W) } else { (RAIL_W, size.height) };
        let x = if at == Edge::Right { size.width - w } else { 0.0 };
        let y = if at == Edge::Bottom { size.height - h } else { 0.0 };
        let _ = shown.clone().layout(|l| {
            l.position = Position::Absolute;
            l.inset = Insets { top: y, end: AUTO, bottom: AUTO, start: x };
            l.width = Length::Px(w);
            l.height = Length::Px(h);
        });
    })
}

/// The dots at the head of a rail: drag them (or the rail anywhere) to move it, press them
/// for the same choice as a menu.
fn grip(ui: &Ui, chrome: &WorkspaceChrome, side: Side, at: Edge) -> El {
    let colors = ui.theme().colors.clone();
    let dot = crate::tokens::icon_fg(&colors).with_alpha(0.6);
    let line = || {
        let l = if at.flat() { w::column(ui) } else { w::row(ui) };
        (0..3).fold(l.gap(3.0), |l, _| {
            l.child(
                ui.el("rail_grip_dot")
                    .layout(|l| {
                        l.width = Length::Px(2.0);
                        l.height = Length::Px(2.0);
                    })
                    .style(StylePatch::new().background(dot)),
            )
        })
    };
    let dots = if at.flat() { w::row(ui) } else { w::column(ui) };
    let name = msg(ui, "rail-move");
    let anchor: Rc<RefCell<Option<El>>> = Rc::new(RefCell::new(None));
    let (u, c, a) = (ui.clone(), chrome.clone(), anchor.clone());
    let btn = ui
        .el("rail_grip")
        .row()
        .align(Align::Center)
        .justify(Justify::Center)
        .layout(|l| {
            let (long, short) = (Length::Px(ICON_BTN), Length::Px(24.0));
            (l.width, l.height) = if at.flat() { (short, long) } else { (long, short) };
            l.shrink = 0.0;
        })
        .style(quiet_style(&colors))
        .cursor(remedy_ui::input::Cursor::Grab)
        .child(dots.gap(3.0).child(line()).child(line()))
        .on_click(move || {
            let Some(anchor) = a.borrow().clone() else { return };
            let items = Edge::ALL
                .into_iter()
                .map(|to| {
                    let c = c.clone();
                    let label = match to {
                        Edge::Left => "rail-at-left",
                        Edge::Right => "rail-at-right",
                        Edge::Top => "rail-at-top",
                        Edge::Bottom => "rail-at-bottom",
                    };
                    w::MenuItem::new(msg(&u, label), move || c.move_rail(side, to)).disabled(to == at)
                })
                .collect();
            w::menu(&u, &anchor, items);
        })
        .semantics(Semantics::new(Role::Button).label(name.clone()).action(Action::Click));
    *anchor.borrow_mut() = Some(btn.clone());
    w::tooltip(&btn, msg(ui, "rail-move-hint"));
    btn
}

/// Narrow-viewport sync and the popout layer. Zero size, out of the flow.
pub(crate) fn hosts(ui: &Ui, chrome: WorkspaceChrome, content: RailContent) -> El {
    let host = ui
        .el("rail_hosts")
        .layout(|l| {
            l.position = Position::Absolute;
            l.width = Length::Px(0.0);
            l.height = Length::Px(0.0);
        })
        .semantics(Semantics::new(Role::Group).hidden(true));
    narrow_watch(ui, &chrome, &host);
    popout_host(ui, &chrome, &host, content);
    host
}

fn narrow_watch(ui: &Ui, chrome: &WorkspaceChrome, host: &El) {
    let ui = ui.clone();
    let chrome = chrome.clone();
    host.clone().bind(move || {
        let width = ui.window_size().width;
        let layout = chrome.layout.get();
        untrack(|| chrome.apply_narrow(width, layout));
    });
}

fn popout_host(ui: &Ui, chrome: &WorkspaceChrome, host: &El, content: RailContent) {
    let slot: Rc<RefCell<Option<El>>> = Rc::new(RefCell::new(None));
    let ui = ui.clone();
    let chrome = chrome.clone();
    let slot_gone = slot.clone();
    host.clone().on_removed(move || {
        if let Some(el) = slot_gone.borrow_mut().take() {
            el.remove();
        }
    });
    host.clone().bind(move || {
        let pop = chrome.popout.get();
        let pop = pop.filter(|p| p.slide != SlideId::Browser || !crate::grove::alongside_visible());
        let size = ui.window_size();
        let slot = slot.clone();
        let ui = ui.clone();
        let chrome = chrome.clone();
        let content = content.clone();
        untrack(move || {
            if let Some(old) = slot.borrow_mut().take() {
                old.remove();
            }
            let Some(pop) = pop else { return };
            let el = popout_layer(&ui, &chrome, pop, size, &content);
            ui.overlay(el.clone());
            el.focus();
            *slot.borrow_mut() = Some(el);
        });
    });
}

/// Which panel stays open when the window first crosses into the narrow
/// band. Settings wins so the Search field is not replaced by two icon rails.
fn preferred_narrow_side(layout: WorkspaceLayout) -> Option<Side> {
    let left_open = layout.left_rail == RailMode::Open;
    let right_open = layout.right_rail == RailMode::Open;
    if right_open && layout.right == SlideId::Settings {
        Some(Side::Right)
    } else if left_open && layout.left == SlideId::Settings {
        Some(Side::Left)
    } else if right_open {
        Some(Side::Right)
    } else if left_open {
        Some(Side::Left)
    } else {
        None
    }
}

fn shown_mode(
    window_w: f32,
    narrow_side: Option<Side>,
    layout: WorkspaceLayout,
    side: Side,
) -> RailMode {
    let narrow = window_w > 0.0 && window_w <= NARROW_MAX;
    if narrow {
        if narrow_side == Some(side) {
            RailMode::Open
        } else {
            RailMode::Icons
        }
    } else {
        layout.rail(side)
    }
}

fn side_width(mode: RailMode, body: u32) -> f32 {
    match mode {
        RailMode::Thin => THIN_W,
        RailMode::Icons => RAIL_W,
        RailMode::Open => body as f32 + RAIL_W + HANDLE_W,
    }
}

fn mount(
    ui: &Ui,
    root: &El,
    chrome: &WorkspaceChrome,
    side: Side,
    at: Edge,
    mode: RailMode,
    slide: SlideId,
    hide_body: bool,
    content: &RailContent,
) -> Option<El> {
    root.clear();
    match mode {
        RailMode::Thin => {
            let _ = root.clone().child(thin_strip(ui, chrome, side, at));
            None
        }
        RailMode::Icons => {
            let _ = root.clone().child(icon_rail(ui, chrome, side, at, false));
            None
        }
        RailMode::Open => {
            let body = panel(ui, chrome, side, slide, hide_body, content);
            let handle = resize_handle(ui, chrome, side, at);
            let rail = icon_rail(ui, chrome, side, at, true);
            if matches!(at, Edge::Left | Edge::Top) {
                let _ = root.clone().child(rail).child(body.clone()).child(handle);
            } else {
                let _ = root.clone().child(handle).child(body.clone()).child(rail);
            }
            Some(body)
        }
    }
}

fn thin_strip(ui: &Ui, chrome: &WorkspaceChrome, side: Side, at: Edge) -> El {
    let colors = ui.theme().colors.clone();
    let line = hairline(&colors);
    let label_id = match at {
        Edge::Left => "rail-expand-left",
        Edge::Right => "rail-expand-right",
        Edge::Top => "rail-expand-top",
        Edge::Bottom => "rail-expand-bottom",
    };
    let edge = inner(at);
    let glyph = arrow(at, true);
    let drag_chrome = chrome.clone();
    let chrome = chrome.clone();
    let u = ui.clone();
    let btn = ui
        .el("thin_rail")
        .column()
        .align(Align::Center)
        .justify(Justify::Center)
        .layout(|l| {
            along(l, at, Length::Percent(1.0));
            across(l, at, THIN_W);
            l.shrink = 0.0;
        })
        .style(
            StylePatch::new()
                .background(colors.card)
                .foreground(crate::tokens::icon_fg(&colors))
                .border_side(edge, BorderSide::new(1.0, line)),
        )
        .child(w::icon(ui, glyph, 10.0))
        .on_click(move || chrome.set_mode(side, RailMode::Icons))
        .semantics({
            let u = u.clone();
            move || {
                Semantics::new(Role::Button)
                    .label(messages().text(&u, label_id))
                    .action(Action::Click)
            }
        });
    w::tooltip(&btn, {
        let u = ui.clone();
        move || messages().text(&u, label_id)
    });
    draggable(ui, btn, &drag_chrome, side)
}

fn icon_rail(ui: &Ui, chrome: &WorkspaceChrome, side: Side, at: Edge, open: bool) -> El {
    let colors = ui.theme().colors.clone();
    let line = hairline(&colors);
    let edge = inner(at);
    let label_id = match at {
        Edge::Left => "rail-left",
        Edge::Right => "rail-right",
        Edge::Top => "rail-top",
        Edge::Bottom => "rail-bottom",
    };
    let rail_bg = colors.card.mix_oklab(colors.bg, 0.08);
    let rail = ui.el("slide_rail");
    let (rail, pad) = if at.flat() { (rail.row(), (0.0, 8.0)) } else { (rail.column(), (8.0, 0.0)) };
    let mut rail = rail
        .align(Align::Center)
        .gap(crate::tokens::space() * 1.0)
        .padding(Insets {
            top: pad.0,
            end: pad.1,
            bottom: pad.0,
            start: pad.1,
        })
        .layout(|l| {
            along(l, at, Length::Percent(1.0));
            across(l, at, RAIL_W);
            l.shrink = 0.0;
        })
        .style(
            StylePatch::new()
                .background(rail_bg)
                .background_layers([crate::tokens::sheen(&colors)])
                .border_side(edge, BorderSide::new(1.0, line.with_alpha(0.85))),
        )
        .semantics({
            let u = ui.clone();
            move || Semantics::new(Role::Toolbar).label(messages().text(&u, label_id))
        })
        .child(grip(ui, chrome, side, at))
        .child(chevron_button(ui, chrome, side, at, open));

    let active = chrome.layout.get().slide(side);
    for id in layout::ALL_SLIDES {
        rail = rail.child(slide_button(ui, chrome, side, id, id == active, open));
        if id == SlideId::Settings {
            rail = rail.child(rail_divider(ui, &colors, at));
        }
    }
    let rail = rail.child(w::spacer(ui)).child(collapse_button(ui, chrome, side));
    draggable(ui, rail, chrome, side)
}

fn chevron_button(ui: &Ui, chrome: &WorkspaceChrome, side: Side, at: Edge, open: bool) -> El {
    let colors = ui.theme().colors.clone();
    let glyph = arrow(at, !open);
    let label_id = if open {
        "rail-collapse-panel"
    } else {
        "rail-open-panel"
    };
    let title_id = if open {
        "rail-collapse-panel-title"
    } else {
        "rail-open-panel"
    };
    let chrome = chrome.clone();
    icon_btn(
        ui,
        glyph,
        crate::tokens::RAIL_GLYPH - 2.0,
        ICON_BTN,
        msg(ui, label_id),
        msg(ui, title_id),
        quiet_style(&colors),
        false,
        move || chrome.toggle_open(side),
    )
}

fn slide_button(
    ui: &Ui,
    chrome: &WorkspaceChrome,
    side: Side,
    id: SlideId,
    on: bool,
    open: bool,
) -> El {
    let colors = ui.theme().colors.clone();
    let name = msg(ui, id.label_id());
    let chrome = chrome.clone();
    icon_btn(
        ui,
        slide_icon(id),
        crate::tokens::RAIL_GLYPH,
        ICON_BTN,
        name.clone(),
        name,
        mark_style(&colors, on, open),
        on && open,
        move || chrome.select(side, id),
    )
}

fn collapse_button(ui: &Ui, chrome: &WorkspaceChrome, side: Side) -> El {
    let colors = ui.theme().colors.clone();
    let name = msg(ui, "rail-collapse");
    let chrome = chrome.clone();
    icon_btn(
        ui,
        w::Icon::Close,
        12.0,
        ICON_BTN,
        name.clone(),
        name,
        quiet_style(&colors),
        false,
        move || chrome.collapse_thin(side),
    )
}

fn rail_divider(ui: &Ui, colors: &remedy_ui::style::ColorRoles, at: Edge) -> El {
    let line = hairline(colors).with_alpha(0.8);
    ui.el("rail_rule")
        .layout(|l| {
            let (long, short, gap) = (Length::Px(20.0), Length::Px(1.0), 4.0);
            (l.width, l.height) = if at.flat() { (short, long) } else { (long, short) };
            let (v, h) = if at.flat() { (0.0, gap) } else { (gap, 0.0) };
            l.margin = Insets {
                top: v,
                end: h,
                bottom: v,
                start: h,
            };
            l.shrink = 0.0;
        })
        .style(StylePatch::new().background(line))
}

fn panel(
    ui: &Ui,
    chrome: &WorkspaceChrome,
    side: Side,
    slide: SlideId,
    hide_body: bool,
    content: &RailContent,
) -> El {
    let colors = ui.theme().colors.clone();
    let line = hairline(&colors).with_alpha(0.8);
    let mut body = ui
        .el("panel_body")
        .column()
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
            l.min_height = Length::Px(0.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.shrink = 1.0;
        })
        .style(crate::tokens::panel_surface(&colors))
        .clip()
        .child(swap_header(ui, chrome, side, slide, &colors, line));
    if !hide_body {
        body = body.child(slide_body(ui, content, slide));
    }
    body
}

fn swap_header(
    ui: &Ui,
    chrome: &WorkspaceChrome,
    side: Side,
    slide: SlideId,
    colors: &remedy_ui::style::ColorRoles,
    line: Color,
) -> El {
    let title = msg(ui, slide.label_id());
    let height = crate::tokens::density_spacing(ui.theme().density, HEADER_H - 4.0, HEADER_H + 6.0);
    let mut header = w::row(ui)
        .align(Align::Center)
        .gap(crate::tokens::space() * 0.5)
        .padding(Insets {
            top: 0.0,
            end: 8.0,
            bottom: 0.0,
            start: 8.0,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Px(height);
            l.min_height = Length::Px(height);
            l.shrink = 0.0;
        })
        .style(
            StylePatch::new()
                .background(crate::tokens::surface_header(colors))
                .border_side(BorderEdge::Bottom, BorderSide::new(1.0, line)),
        )
        .child(
            w::text(ui, title)
                .variant("strong")
                .nowrap()
                .truncate()
                .layout(|l| {
                    l.grow = 1.0;
                    l.shrink = 1.0;
                    l.min_width = Length::Px(0.0);
                }),
        )
        .child(swap_button(ui, chrome, colors));
    if slide.popout() {
        let pop_name = msg(ui, "rail-popout");
        let full_name = msg(ui, "rail-fullscreen");
        let pop = chrome.clone();
        let full = chrome.clone();
        header = header
            .child(icon_btn(
                ui,
                w::Icon::External,
                13.0,
                24.0,
                pop_name.clone(),
                pop_name,
                quiet_style(colors),
                false,
                move || pop.pop_out(side, false),
            ))
            .child(icon_btn(
                ui,
                w::Icon::Fullscreen,
                13.0,
                24.0,
                full_name.clone(),
                full_name,
                quiet_style(colors),
                false,
                move || full.pop_out(side, true),
            ));
    }
    let close_name = msg(ui, "rail-collapse");
    let close = chrome.clone();
    header.child(icon_btn(
        ui,
        w::Icon::Close,
        12.0,
        24.0,
        close_name.clone(),
        close_name,
        quiet_style(colors),
        false,
        move || close.collapse_thin(side),
    ))
}

fn swap_button(ui: &Ui, chrome: &WorkspaceChrome, colors: &remedy_ui::style::ColorRoles) -> El {
    let name = msg(ui, "rail-swap");
    let chrome = chrome.clone();
    let btn = ui
        .el("icon_button")
        .row()
        .align(Align::Center)
        .justify(Justify::Center)
        .gap(0.0)
        .layout(|l| {
            l.width = Length::Px(24.0);
            l.height = Length::Px(24.0);
            l.min_width = Length::Px(24.0);
            l.min_height = Length::Px(24.0);
            l.shrink = 0.0;
        })
        .style(quiet_style(colors))
        .child(w::icon(ui, w::Icon::ChevronLeft, 12.0))
        .child(w::icon(ui, w::Icon::ChevronRight, 12.0))
        .on_click(move || chrome.swap())
        .semantics(
            Semantics::new(Role::Button)
                .label(name.clone())
                .action(Action::Click),
        );
    w::tooltip(&btn, name);
    btn
}

/// Escape while Studio is showing. A search query clears first. Otherwise an
/// open Settings rail collapses to thin. False when Settings is not up, so a
/// popout dialog can take Escape.
pub(crate) fn dismiss_settings(chrome: &WorkspaceChrome) -> bool {
    let open = [Side::Left, Side::Right].into_iter().any(|side| {
        chrome.display_mode(side) == RailMode::Open
            && chrome.layout().slide(side) == SlideId::Settings
    });
    if !open {
        return false;
    }
    if let Some(s) = crate::settings::current()
        && crate::settings::searching(&s)
    {
        crate::settings::clear_search(s);
        return true;
    }
    chrome.collapse_settings();
    true
}

fn slide_body(ui: &Ui, content: &RailContent, slide: SlideId) -> El {
    let inner = if slide == SlideId::Sessions {
        sidebar::sidebar(ui, content.studio.clone())
    } else if slide == SlideId::Settings && crate::settings::current().is_some() {
        // Live shells, and design-review previews that installed a sample.
        // Ordinary goldens keep the blurb when no settings set is mounted.
        settings_slide(ui)
    } else if let Some(body) = crate::slides::rail_body(ui, &content.workspace, slide) {
        body
    } else {
        blurb(ui, slide)
    };
    // The header keeps its 36 px. This takes the rest, so the session list
    // does not stack on top of the header.
    ui.el("slide_fill")
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
        })
        .child(inner)
}

fn blurb(ui: &Ui, slide: SlideId) -> El {
    let u = ui.clone();
    let id = slide.blurb_id();
    w::column(ui)
        .padding(Insets {
            top: 16.0,
            end: 16.0,
            bottom: 16.0,
            start: 16.0,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
        })
        .child(w::text(ui, move || messages().text(&u, id)).variant("muted"))
}

/// Live Settings. Previews keep [`blurb`] so goldens stay about the chrome
/// and do not read or write config.
fn settings_slide(ui: &Ui) -> El {
    let Some(s) = crate::settings::current() else {
        return blurb(ui, SlideId::Settings);
    };
    crate::settings::open_for_rail(s);
    crate::settings::embedded(ui, s).on_removed(move || crate::settings::close_for_rail(s))
}

pub(crate) const RESIZE_DRAG_THRESHOLD: f32 = 4.0;

fn resize_handle(ui: &Ui, chrome: &WorkspaceChrome, side: Side, at: Edge) -> El {
    let colors = ui.theme().colors.clone();
    let line = hairline(&colors).with_alpha(0.7);
    let drag: Rc<Cell<Option<(f32, u32, bool)>>> = Rc::new(Cell::new(None));
    let start = drag.clone();
    let move_drag = drag.clone();
    let end_drag = drag.clone();
    let ui_ptr = ui.clone();
    let chrome_down = chrome.clone();
    let chrome_move = chrome.clone();
    let chrome_key = chrome.clone();
    let label_id = match at {
        Edge::Left => "rail-resize-left",
        Edge::Right => "rail-resize-right",
        Edge::Top => "rail-resize-top",
        Edge::Bottom => "rail-resize-bottom",
    };
    // Where the pointer is across the rail, growing as the panel does.
    let reach = move |p: Point| match at {
        Edge::Left => p.x,
        Edge::Right => -p.x,
        Edge::Top => p.y,
        Edge::Bottom => -p.y,
    };
    let hot = Signal::new(false);
    let grip = ui.theme().colors.accent;
    let handle = ui.el("resize_handle");
    let handle = if at.flat() { handle.column() } else { handle.row() }
        .align(Align::Stretch)
        .justify(Justify::Center)
        .layout(|l| {
            along(l, at, Length::Percent(1.0));
            across(l, at, HANDLE_W);
            l.shrink = 0.0;
        })
        .child(
            ui.el("resize_hairline")
                .layout(|l| {
                    along(l, at, Length::Percent(1.0));
                    across(l, at, 2.0);
                })
                // Lights up under the pointer: the pane edge can be dragged.
                .style(move || {
                    StylePatch::new()
                        .background(if hot.get() { grip } else { line })
                        .radius(crate::tokens::corner(crate::tokens::Corner::Small))
                }),
        )
        .cursor(if at.flat() { remedy_ui::input::Cursor::RowResize } else { remedy_ui::input::Cursor::ColResize })
        .on_hover(move |on| hot.set(on))
        .focusable(true)
        .on_pointer(move |e| match e.phase {
            PointerPhase::Down if e.buttons.contains(Buttons::PRIMARY) => {
                if ui_ptr.click_count() == 2 {
                    start.set(None);
                    chrome_down.set_width(side, RAIL_WIDTH_DEFAULT);
                } else {
                    let width = body_size(at, chrome_down.layout().width(side), ui_ptr.window_size().height);
                    start.set(Some((reach(e.position), width, false)));
                }
                true
            }
            PointerPhase::Move if !e.buttons.contains(Buttons::PRIMARY) => {
                move_drag.take().is_some()
            }
            PointerPhase::Move => match move_drag.get() {
                Some((x0, w0, started)) => {
                    let dx = reach(e.position) - x0;
                    if started || dx.abs() >= RESIZE_DRAG_THRESHOLD {
                        move_drag.set(Some((x0, w0, true)));
                        let next = f64::from(w0) + f64::from(dx);
                        chrome_move.set_width(side, clamp_rail_width(next, w0));
                    }
                    true
                }
                None => false,
            },
            PointerPhase::Up | PointerPhase::Cancel => end_drag.take().is_some(),
            _ => false,
        })
        .on_key(move |e| resize_key(e, &chrome_key, side, at))
        .semantics({
            let chrome = chrome.clone();
            let ui = ui.clone();
            move || {
                let w = f64::from(chrome.layout().width(side));
                Semantics::new(Role::Separator)
                    .label(messages().text(&ui, label_id))
                    .description(messages().text(&ui, "rail-resize-hint"))
                    .numeric(w, f64::from(RAIL_WIDTH_MIN), f64::from(RAIL_WIDTH_MAX))
            }
        });
    w::tooltip(&handle, {
        let ui = ui.clone();
        move || messages().text(&ui, "rail-resize-hint")
    });
    handle
}

fn resize_key(e: &KeyEvent, chrome: &WorkspaceChrome, side: Side, at: Edge) -> bool {
    if e.composing || !e.pressed {
        return false;
    }
    let current = chrome.layout().width(side) as i32;
    let step: i32 = if e.modifiers.shift { 40 } else { 10 };
    let next = match e.key {
        Key::Home => RAIL_WIDTH_MIN as i32,
        Key::End => RAIL_WIDTH_MAX as i32,
        Key::ArrowLeft if !at.flat() => current + if at == Edge::Left { -step } else { step },
        Key::ArrowRight if !at.flat() => current + if at == Edge::Left { step } else { -step },
        Key::ArrowUp if at.flat() => current + if at == Edge::Top { -step } else { step },
        Key::ArrowDown if at.flat() => current + if at == Edge::Top { step } else { -step },
        _ => return false,
    };
    chrome.set_width(side, clamp_rail_width(f64::from(next), current as u32));
    true
}

fn popout_layer(ui: &Ui, chrome: &WorkspaceChrome, pop: Popout, size: Size, content: &RailContent) -> El {
    let colors = ui.theme().colors.clone();
    let line = hairline(&colors);
    let title = msg(ui, pop.slide.label_id());
    let mut layer = ui
        .el("popout")
        .column()
        .clip()
        .focusable(true)
        .layout(|l| {
            l.position = Position::Absolute;
            if pop.fullscreen || size.width <= 0.0 || size.height <= 0.0 {
                l.inset = Insets::ZERO;
                l.width = Length::Percent(1.0);
                l.height = Length::Percent(1.0);
            } else {
                l.inset = Insets {
                    top: size.height * 0.08,
                    start: size.width * 0.12,
                    end: AUTO,
                    bottom: AUTO,
                };
                l.width = Length::Px(size.width * 0.76);
                l.height = Length::Px(size.height * 0.80);
            }
        })
        .style({
            let mut s = StylePatch::new()
                .background(colors.bg)
                .foreground(colors.text);
            if pop.fullscreen {
                s = s.radius(0.0);
            } else {
                s = s
                    .radius(crate::tokens::corner(crate::tokens::Corner::Large))
                    .border(line)
                    .border_width(1.0)
                    .shadow(Shadow::new(0.0, 24.0, 64.0, Color::rgba8(0, 0, 0, 115)));
            }
            s
        })
        .semantics(
            Semantics::new(Role::Dialog)
                .label(title.clone())
                .modal(true),
        )
        .on_key({
            let chrome = chrome.clone();
            move |e| {
                if e.composing || !e.pressed || e.key != Key::Escape {
                    return false;
                }
                if chrome.popout.get().is_some_and(|p| p.fullscreen) {
                    chrome.toggle_popout_fullscreen();
                } else {
                    chrome.close_popout();
                }
                true
            }
        });
    layer = layer.child(popout_chrome(ui, chrome, pop, &title, &colors, line));
    layer.child(slide_body(ui, content, pop.slide))
}

fn popout_chrome(
    ui: &Ui,
    chrome: &WorkspaceChrome,
    pop: Popout,
    title: &str,
    colors: &remedy_ui::style::ColorRoles,
    line: Color,
) -> El {
    let hint = msg(
        ui,
        if pop.fullscreen {
            "popout-esc-exit"
        } else {
            "popout-esc-close"
        },
    );
    let full_label = msg(
        ui,
        if pop.fullscreen {
            "popout-exit-fullscreen"
        } else {
            "popout-fullscreen"
        },
    );
    let close_title = msg(ui, "popout-close-title");
    let close_label = msg(ui, "popout-close");
    let toggle = chrome.clone();
    let close = chrome.clone();
    w::row(ui)
        .align(Align::Center)
        .gap(crate::tokens::space() * 2.0)
        .padding(Insets {
            top: 0.0,
            end: 12.0,
            bottom: 0.0,
            start: 12.0,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Px(44.0);
            l.min_height = Length::Px(44.0);
            l.shrink = 0.0;
        })
        .style(
            StylePatch::new()
                .background(colors.panel)
                .border_side(BorderEdge::Bottom, BorderSide::new(1.0, line)),
        )
        .child(
            w::text(ui, title.to_string())
                .variant("strong")
                .nowrap()
                .truncate()
                .layout(|l| {
                    l.grow = 1.0;
                    l.shrink = 1.0;
                    l.min_width = Length::Px(0.0);
                }),
        )
        .child(w::text(ui, hint).variant("muted"))
        .child(text_btn(
            ui,
            &full_label,
            &full_label,
            colors.text,
            colors.card,
            colors.line,
            move || {
                toggle.toggle_popout_fullscreen();
            },
        ))
        .child(text_btn(
            ui,
            &close_label,
            &close_title,
            crate::tokens::on_color(colors.danger),
            colors.danger,
            None,
            move || {
                close.close_popout();
            },
        ))
}

fn text_btn(
    ui: &Ui,
    label: &str,
    title: &str,
    fg: Color,
    bg: Color,
    border: Option<Color>,
    on_press: impl Fn() + 'static,
) -> El {
    let mut style = StylePatch::new().background(bg).foreground(fg).radius(crate::tokens::corner(crate::tokens::Corner::Medium));
    if let Some(c) = border {
        style = style.border(c).border_width(1.0);
    }
    let btn = ui
        .el("button")
        .row()
        .align(Align::Center)
        .justify(Justify::Center)
        .padding(Insets {
            top: 6.0,
            end: 12.0,
            bottom: 6.0,
            start: 12.0,
        })
        .style(style)
        .child(w::text(ui, label.to_string()))
        .on_click(on_press)
        .semantics(
            Semantics::new(Role::Button)
                .label(title.to_string())
                .action(Action::Click),
        );
    w::tooltip(&btn, title.to_string());
    btn
}

fn slide_icon(id: SlideId) -> Glyph {
    Glyph::Icon(match id {
        // A globe: the monitor read as "this computer", not the web.
        SlideId::Browser => return Glyph::Globe,
        SlideId::Sessions => w::Icon::Menu,
        SlideId::Settings => w::Icon::Settings,
        SlideId::Files => w::Icon::Folder,
        SlideId::Terminal => w::Icon::Code,
        SlideId::Scratch => w::Icon::Note,
        SlideId::Automations => w::Icon::ListTask,
    })
}

/// What a rail button shows: one of the engine's icons, or the globe drawn here.
enum Glyph {
    Icon(w::Icon),
    Globe,
}

impl From<w::Icon> for Glyph {
    fn from(icon: w::Icon) -> Self {
        Glyph::Icon(icon)
    }
}

impl Glyph {
    fn el(self, ui: &Ui, size: f32) -> El {
        match self {
            Glyph::Icon(icon) => w::icon(ui, icon, size),
            Glyph::Globe => globe(ui, size),
        }
    }
}

/// A globe in the engine icons' own terms: a 24-unit box, a 2-unit round
/// stroke, the element's text color.
fn globe(ui: &Ui, size: f32) -> El {
    use remedy_ui::core::Point;
    use remedy_ui::paint::{Brush, Item, Path, Stroke, StrokeCap, StrokeJoin};
    ui.el("icon")
        .width(size)
        .height(size)
        .layout(|l| l.shrink = 0.0)
        .paint(|cx| {
            let k = cx.size.width.min(cx.size.height) / 24.0;
            let (ox, oy) = ((cx.size.width - 24.0 * k) / 2.0, (cx.size.height - 24.0 * k) / 2.0);
            let at = |x: f32, y: f32| Point::new(ox + x * k, oy + y * k);
            let mut path = Path::new();
            // The outline, then a meridian: the same circle, narrowed.
            for rx in [9.0f32, 3.6] {
                for i in 0..=32 {
                    let a = i as f32 / 32.0 * std::f32::consts::TAU;
                    let pt = at(12.0 + rx * a.cos(), 12.0 + 9.0 * a.sin());
                    if i == 0 {
                        path.move_to(pt);
                    } else {
                        path.line_to(pt);
                    }
                }
            }
            // The equator.
            path.move_to(at(3.0, 12.0));
            path.line_to(at(21.0, 12.0));
            cx.list.push(Item::StrokePath {
                path,
                stroke: Stroke {
                    width: (2.0 * k).max(1.0),
                    cap: StrokeCap::Round,
                    join: StrokeJoin::Round,
                    dashes: Vec::new(),
                },
                brush: Brush::Solid(cx.style.foreground),
            });
        })
        .semantics(Semantics::new(Role::Image).hidden(true))
}

fn icon_btn(
    ui: &Ui,
    glyph: impl Into<Glyph>,
    glyph_size: f32,
    box_size: f32,
    label: String,
    title: String,
    style: StylePatch,
    current: bool,
    on_press: impl Fn() + 'static,
) -> El {
    let mut sem = Semantics::new(Role::Button)
        .label(label)
        .action(Action::Click);
    if current {
        sem = sem.selected(true).current(Current::Page);
    }
    let btn = ui
        .el("icon_button")
        .row()
        .align(Align::Center)
        .justify(Justify::Center)
        .layout(|l| {
            l.width = Length::Px(box_size);
            l.height = Length::Px(box_size);
            l.min_width = Length::Px(box_size);
            l.min_height = Length::Px(box_size);
            l.shrink = 0.0;
        })
        .style(style)
        .child(glyph.into().el(ui, glyph_size))
        .on_click(on_press)
        .semantics(sem);
    w::tooltip(&btn, title);
    btn
}

fn quiet_style(colors: &remedy_ui::style::ColorRoles) -> StylePatch {
    StylePatch::new()
        .background(Color::TRANSPARENT)
        .foreground(crate::tokens::icon_fg(colors))
        .border(Color::TRANSPARENT)
        .border_width(1.0)
        .radius(crate::tokens::corner(crate::tokens::Corner::Medium))
}

fn mark_style(colors: &remedy_ui::style::ColorRoles, current: bool, open: bool) -> StylePatch {
    if current && crate::tokens::workspace_style() != crate::tokens::WorkspaceStyle::Workbench {
        return crate::tokens::navigation_style(colors, true);
    }
    if current && open {
        StylePatch::new()
            .background(colors.accent.mix_oklab(colors.panel, 0.78))
            .foreground(colors.accent)
            .border(colors.accent.with_alpha(0.45))
            .border_width(1.0)
            .radius(crate::tokens::corner(crate::tokens::Corner::Medium))
    } else if current {
        StylePatch::new()
            .background(colors.accent.with_alpha(0.14))
            .foreground(colors.accent)
            .border(colors.accent.with_alpha(0.30))
            .border_width(1.0)
            .radius(crate::tokens::corner(crate::tokens::Corner::Medium))
    } else {
        quiet_style(colors)
    }
}

fn hairline(colors: &remedy_ui::style::ColorRoles) -> Color {
    colors.line.unwrap_or(colors.muted)
}

fn msg(ui: &Ui, id: &'static str) -> String {
    messages().text(ui, id)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tool_rails_keep_their_controls_after_the_shell_is_replaced() {
        use remedy_ui::testing::TestApp;

        let chrome = Rc::new(RefCell::new(None));
        let show_chrome = chrome.clone();
        let mut app = TestApp::new(remedy_ui::AppConfig::new("Tool rails test"), move |app| {
            app.open(remedy_ui::WindowSpec::new("Tool rails").size(1920.0, 1080.0), move |ui, _| {
                let studio = Studio::preview();
                let layout = WorkspaceLayout {
                    right: SlideId::Files,
                    right_rail: RailMode::Open,
                    right_width: 560,
                    ..WorkspaceLayout::default()
                };
                let rail = WorkspaceChrome::fixed(layout);
                let old = crate::shell_with(ui, studio.clone(), WorkspaceChrome::fixed(layout));
                ui.root().child(old.clone());
                ui.root().child(crate::shell_with(ui, studio, rail.clone()));
                old.remove();
                *show_chrome.borrow_mut() = Some(rail);
            });
        });
        let chrome = chrome.borrow().clone().expect("replacement shell");
        assert!(app.find(Role::ListBox, "Files").is_some(), "Files list");
        for (slide, control) in [
            (SlideId::Terminal, "Clear terminal"),
            (SlideId::Browser, "Back"),
            (SlideId::Scratch, "Save as…"),
            (SlideId::Automations, "Start task"),
        ] {
            chrome.select(Side::Right, slide);
            app.frames(2);
            assert!(
                app.find(Role::Button, control).is_some(),
                "{slide:?} control {control} is missing",
            );
        }
        chrome.select(Side::Right, SlideId::Terminal);
        app.frames(2);
        chrome.pop_out(Side::Right, true);
        app.frames(2);
        assert!(app.find(Role::Dialog, "Terminal").is_some());
        assert!(app.find(Role::Button, "Clear terminal").is_some());
    }

    #[test]
    fn retiring_old_rails_keeps_the_current_browser_route() {
        let old = WorkspaceChrome::fixed(WorkspaceLayout::default());
        let current = WorkspaceChrome::fixed(WorkspaceLayout::default());
        LIVE_CHROME.with(|slot| *slot.borrow_mut() = Some(current.clone()));
        unbind_chrome_if_current(&old);
        assert!(request_open_browser());
        assert_eq!(current.layout().right, SlideId::Browser);
        unbind_chrome_if_current(&current);
        assert!(!chrome_bound());
    }

    #[test]
    fn browser_requested_before_studio_opens_when_the_rails_mount() {
        unbind_chrome();
        PENDING_BROWSER.store(false, Ordering::SeqCst);
        PENDING_BESIDE.store(false, Ordering::SeqCst);
        assert!(!request_open_browser());
        let chrome = WorkspaceChrome::fixed(WorkspaceLayout::default());
        bind_chrome(chrome.clone());
        assert_eq!(chrome.layout().right, SlideId::Browser);
        assert!(chrome.layout().right_rail == RailMode::Open);
        unbind_chrome();
        PENDING_BROWSER.store(false, Ordering::SeqCst);
    }
}
