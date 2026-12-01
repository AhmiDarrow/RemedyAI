//! Clean view: one title-bar switch for a bare studio. The status bar goes,
//! both rails fold to thin strips (a click still opens them), and the title
//! bar keeps only the menu, the Grove/Studio switch and the window buttons.
//! Nothing is disabled: every panel stays one click away, and turning Clean
//! off puts the rails back the way they were.

use std::cell::OnceCell;

use remedy_ui::reactive::Signal;

use crate::layout::RailMode;
use crate::prefs::DesktopPrefs;

thread_local! {
    static CLEAN: OnceCell<Signal<bool>> = const { OnceCell::new() };
}

/// The live switch, read once from `desktop.json`.
pub fn signal() -> Signal<bool> {
    CLEAN.with(|c| *c.get_or_init(|| Signal::new(DesktopPrefs::load().clean)))
}

/// Tracked read for bindings. The first read loads the saved choice, so a
/// Clean view left on comes back on at the next start.
pub fn on() -> bool {
    signal().try_get().unwrap_or(false)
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

    #[test]
    fn rail_modes_round_trip() {
        let s = encode(RailMode::Open, RailMode::Icons);
        assert_eq!(s, "open,icons");
        assert_eq!(decode(&s), Some((RailMode::Open, RailMode::Icons)));
        assert_eq!(decode(""), None);
        assert_eq!(decode("open,bogus"), None);
    }
}
