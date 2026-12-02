//! The shell's theme package: the layout and type tokens every theme uses,
//! and the colours of the Mecha theme. Dark Forest, the default theme, and the
//! other palettes come from RemedyUI's shared theme set (`remedy_ui::themes`).
//!
//! The declarative source lives in `theme/mecha.toml`. This module is the
//! typed form the shell reads. A later RemedyUI loader can parse a user pack
//! over this default (unknown keys ignored, missing keys inherited). Custom
//! panels and behavior belong in RemedyLua, not in the theme file.

/// Color tokens as hex strings (no `#` prefix required, but ours include it).
#[derive(Clone, Copy, Debug)]
pub struct ColorTokens {
    pub bg: &'static str,
    pub panel: &'static str,
    pub card: &'static str,
    pub line: &'static str,
    pub text: &'static str,
    pub muted: &'static str,
    pub accent: &'static str,
    pub on_accent: &'static str,
    pub ok: &'static str,
}

/// Stepped planes, bevel edges, and hard-shadow ink. No blur or glow.
#[derive(Clone, Copy, Debug)]
pub struct DepthTokens {
    /// Raised cards and presence frames, a step above panel.
    pub raised: &'static str,
    /// Menus, popovers, and other overlay planes.
    pub overlay: &'static str,
    /// Top and start hairline on raised surfaces.
    pub highlight: &'static str,
    /// Inner top and start edge of sunken wells.
    pub well: &'static str,
    /// Earth accent for selected / hover edges.
    pub earth: &'static str,
    /// Solid hard-shadow ink (used at 2px offset, zero blur).
    pub shadow: &'static str,
}

/// Type scale in px. Font *families* stay on the three config-driven roles.
#[derive(Clone, Copy, Debug)]
pub struct TypeTokens {
    pub small: f32,
    pub body: f32,
    pub title: f32,
}

/// Spacing grid.
#[derive(Clone, Copy, Debug)]
pub struct SpaceTokens {
    pub unit: f32,
    pub gutter: f32,
    pub control_height: f32,
}

/// Stepped, not rounded. Chip and hairline stay sharp.
#[derive(Clone, Copy, Debug)]
pub struct RadiiTokens {
    pub none: f32,
    pub hair: f32,
}

/// Chrome measures that themes may retune.
#[derive(Clone, Copy, Debug)]
pub struct ChromeTokens {
    pub elevation_blur: f32,
    pub elevation_offset: f32,
}

/// Which bundled face skin the presence draws.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum PresenceKind {
    Square,
}

/// Layout: pane placement, docks, rails, sizes, and the face.
#[derive(Clone, Copy, Debug)]
pub struct LayoutSpec {
    pub connected_mark: f32,
    pub presence_home: f32,
    pub presence_avatar: f32,
    pub presence_review: f32,
    pub bubble_max: f32,
    pub presence_kind: PresenceKind,
    pub presence_grid: f32,
    pub presence_enabled_default: bool,
    pub select_mark: f32,
    pub pane_radius: f32,
}

/// One complete theme package.
#[derive(Clone, Copy, Debug)]
pub struct ThemePack {
    pub name: &'static str,
    pub colors: ColorTokens,
    pub typo: TypeTokens,
    pub space: SpaceTokens,
    pub radii: RadiiTokens,
    pub chrome: ChromeTokens,
    pub layout: LayoutSpec,
    pub depth: DepthTokens,
}

/// The shell package, matching `theme/mecha.toml`.
pub const MECHA: ThemePack = ThemePack {
    name: "Mecha",
    colors: ColorTokens {
        bg: "#040a09",
        panel: "#071412",
        card: "#0b1a17",
        line: "#24504a",
        text: "#e2f3ee",
        muted: "#86a39c",
        accent: "#6fdc86",
        on_accent: "#040a09",
        ok: "#6fdc86",
    },
    depth: DepthTokens {
        raised: "#0b1a17",
        overlay: "#122821",
        highlight: "#3a6d66",
        well: "#020807",
        earth: "#C4A36A",
        shadow: "#010403",
    },
    typo: TypeTokens {
        small: 12.0,
        body: 15.0,
        title: 16.0,
    },
    space: SpaceTokens {
        unit: 4.0,
        gutter: 16.0,
        control_height: 32.0,
    },
    radii: RadiiTokens {
        none: 0.0,
        hair: 2.0,
    },
    chrome: ChromeTokens {
        elevation_blur: 0.0,
        elevation_offset: 2.0,
    },
    layout: LayoutSpec {
        connected_mark: 6.0,
        presence_home: 72.0,
        presence_avatar: 24.0,
        presence_review: 72.0,
        bubble_max: 560.0,
        presence_kind: PresenceKind::Square,
        presence_grid: 24.0,
        presence_enabled_default: true,
        select_mark: 4.0,
        pane_radius: 2.0,
    },
};

/// The shell package: its layout and type tokens hold for every theme, its
/// colours are the Mecha theme's.
pub fn current() -> &'static ThemePack {
    &MECHA
}

pub fn layout() -> &'static LayoutSpec {
    &MECHA.layout
}

pub fn presence_skin() -> &'static str {
    match MECHA.layout.presence_kind {
        PresenceKind::Square => "square",
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_shell_pack_is_mecha() {
        let pack = current();
        assert_eq!(pack.colors.accent, "#6fdc86");
        assert_eq!(pack.layout.connected_mark, 6.0);
        assert!(pack.layout.presence_enabled_default);
        assert_eq!(pack.depth.raised, "#0b1a17");
        assert_eq!(pack.depth.earth, "#C4A36A");
        assert_eq!(pack.chrome.elevation_blur, 0.0);
        assert_eq!(pack.chrome.elevation_offset, 2.0);
    }

    #[test]
    fn palette_ink_reflects_the_theme_without_lowering_readability() {
        use remedy_ui::themes::{ThemeChoice, PALETTES};
        for palette in PALETTES {
            let picked = theme_for_id(palette.id, None, false);
            let original = ThemeChoice::Palette(palette.id.into()).resolve(None, false);
            assert_ne!(picked.colors.text, original.colors.text, "{} text did not change", palette.id);
            for surface in [picked.colors.bg, picked.colors.panel, picked.colors.card] {
                assert!(picked.colors.text.contrast(surface) >= 4.5, "{} body text", palette.id);
                assert!(picked.colors.muted.contrast(surface) >= 4.5, "{} muted text", palette.id);
            }
        }
    }
}

/// The id of the Mecha theme in `[appearance] theme` and the theme menu.
pub const MECHA_ID: &str = "mecha";

/// The Mecha theme: RemedyUI's base theme with this pack's colours.
pub fn mecha_theme() -> remedy_ui::core::style::Theme {
    let hex = |s: &str| remedy_ui::core::Color::from_hex(s).unwrap_or(remedy_ui::core::Color::BLACK);
    let mut t = remedy_ui::core::style::Theme::dark_forest();
    t.name = MECHA.name.to_owned();
    let c = &MECHA.colors;
    t.colors.bg = hex(c.bg);
    t.colors.panel = hex(c.panel);
    t.colors.card = hex(c.card);
    t.colors.line = Some(hex(c.line));
    t.colors.text = hex(c.text);
    t.colors.muted = hex(c.muted);
    t.colors.accent = hex(c.accent);
    t.colors.on_accent = hex(c.on_accent);
    t.colors.ok = hex(c.ok);
    t
}

/// The theme for a saved theme id: Mecha, `system` (Dark or Light with the
/// platform) or one of RemedyUI's palettes. An unknown id is Dark Forest.
pub fn theme_for_id(id: &str, system_dark: Option<bool>, high: bool) -> remedy_ui::core::style::Theme {
    use remedy_ui::themes::{ThemeChoice, high_contrast};
    if id == MECHA_ID {
        let t = mecha_theme();
        return if high { high_contrast(&t) } else { t };
    }
    let choice = if id == "system" { ThemeChoice::System } else { ThemeChoice::Palette(id.to_string()) };
    let mut theme = choice.resolve(system_dark, high);
    if !high {
        let colors = &mut theme.colors;
        let accent = colors.accent;
        let tint_plane = |plane: remedy_ui::core::Color, weight| {
            let tinted = plane.mix_oklab(accent, weight);
            let readable = |ink: remedy_ui::core::Color| {
                tinted.contrast(ink) >= 4.5_f32.min(plane.contrast(ink))
            };
            if readable(colors.text) && readable(colors.muted) { tinted } else { plane }
        };
        let panel = tint_plane(colors.panel, 0.06);
        let card = tint_plane(colors.card, 0.10);
        colors.panel = panel;
        colors.card = card;
        let surfaces = [colors.bg, colors.panel, colors.card];
        let tint = |ink: remedy_ui::core::Color, weight| {
            let tinted = ink.mix_oklab(accent, weight);
            if surfaces.into_iter().all(|surface| tinted.contrast(surface) >= 4.5) {
                tinted
            } else {
                ink
            }
        };
        colors.text = tint(colors.text, 0.16);
        colors.muted = tint(colors.muted, 0.18);
    }
    theme
}

/// Depth tokens from the active pack.
pub fn depth() -> &'static DepthTokens {
    &current().depth
}
