//! Clean view: one title-bar switch for a bare studio. The status bar goes,
//! both rails fold to thin strips (a click still opens them), and the title
//! bar keeps only the menu, the Grove/Studio switch and the window buttons.
//! Nothing is disabled: every panel stays one click away, and turning Clean
//! off puts the rails back the way they were.

use std::cell::Cell;

use remedy_ui::reactive::{Scope, Signal};

use crate::layout::RailMode;
use crate::prefs::DesktopPrefs;

thread_local! {
    static CLEAN: Cell<Option<Signal<bool>>> = const { Cell::new(None) };
}

/// The live switch, read once from `desktop.json`. Detached: the first reader
/// is often a binding in the chrome, and a signal it owned died when that part
/// of the chrome was rebuilt (the switch then crashed on its next click).
pub fn signal() -> Signal<bool> {
    CLEAN.with(|slot| {
        if let Some(s) = slot.get().filter(|s| s.is_alive()) {
            return s;
        }
        let (s, _scope) = Scope::detached(|| Signal::new(DesktopPrefs::load().clean));
        slot.set(Some(s));
        s
    })
}

/// Tracked read for bindings. The first read loads the saved choice, so a
/// Clean view left on comes back on at the next start.
pub fn on() -> bool {
    signal().get()
}

pub fn toggle() {
    let s = signal();
    let next = !s.get();
    let mut prefs = DesktopPrefs::load();
    if next {
        if let Some((l, r)) = crate::rails::fold_rails_for_clean() {
            prefs.clean_rails = encode(l, r);
        }
    } else if let Some((l, r)) = decode(&prefs.clean_rails) {
        crate::rails::restore_rails(l, r);
        prefs.clean_rails.clear();
    }
    prefs.clean = next;
    if !crate::runtime::spawn_disabled() {
        prefs.save();
    }
    s.set(next);
}

/// What `build` makes, shown unless Clean view is on and `also()` holds. The
/// element is removed, not collapsed (a collapsed node still paints its
/// children), and built again when it comes back.
pub fn unless_clean_and(
    ui: &remedy_ui::Ui,
    also: impl Fn() -> bool + 'static,
    build: impl Fn() -> remedy_ui::El + 'static,
) -> remedy_ui::El {
    remedy_ui::show(ui, move || !(on() && also()), build).el()
}

/// [`unless_clean_and`] with no further condition: gone while Clean is on.
pub fn unless_clean(ui: &remedy_ui::Ui, build: impl Fn() -> remedy_ui::El + 'static) -> remedy_ui::El {
    unless_clean_and(ui, || true, build)
}

/// Height the status dock takes under the body: none in Clean view.
pub fn dock_height() -> f32 {
    if on() { 0.0 } else { 44.0 }
}

fn encode(l: RailMode, r: RailMode) -> String {
    format!("{},{}", l.as_str(), r.as_str())
}

fn decode(s: &str) -> Option<(RailMode, RailMode)> {
    let (l, r) = s.split_once(',')?;
    Some((RailMode::parse(l)?, RailMode::parse(r)?))
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The first reader is often a binding that is later rebuilt. The switch
    /// must outlive it: a click after that once crashed the UI.
    #[test]
    fn the_switch_outlives_its_first_reader() {
        let (first, scope) = Scope::new(|| {
            let _ = on();
            signal()
        });
        scope.dispose();
        assert!(first.is_alive(), "the switch died with the scope that first read it");
        let was = signal().get();
        signal().set(!was);
        assert_eq!(on(), !was);
    }

    #[test]
    fn rail_modes_round_trip() {
        let s = encode(RailMode::Open, RailMode::Icons);
        assert_eq!(s, "open,icons");
        assert_eq!(decode(&s), Some((RailMode::Open, RailMode::Icons)));
        assert_eq!(decode(""), None);
        assert_eq!(decode("open,bogus"), None);
    }
}
