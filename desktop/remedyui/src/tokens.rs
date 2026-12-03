//! Shared spacing, type, surfaces and elevation for the Studio shell.

use remedy_ui::core::{Color, Insets, Vec2};
use remedy_ui::style::{
    BorderEdge, BorderSide, ColorRoles, Gradient, GradientStop, LetterSpacing, LineHeight, Shadow,
    StylePatch, TextTransform,
};
use remedy_ui::view::{motion::Pace, Transition};

use crate::theme_pack::{self, DepthTokens};

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) enum WorkspaceStyle {
    #[default]
    Workbench,
    Open,
    Notebook,
}

impl WorkspaceStyle {
    pub(crate) fn from_id(id: &str) -> Self {
        match id {
            "open" => Self::Open,
            "notebook" => Self::Notebook,
            _ => Self::Workbench,
        }
    }

    pub(crate) fn apply(self, theme: &mut remedy_ui::core::style::Theme) {
        let ([small, medium, large], unit, control) = match self {
            Self::Workbench => ([0.0, 2.0, 4.0], 4.0, 32.0),
            Self::Open => ([2.0, 4.0, 6.0], 4.5, 34.0),
            Self::Notebook => ([7.0, 12.0, 18.0], 5.0, 36.0),
        };
        theme.radii.small = small;
        theme.radii.medium = medium;
        theme.radii.large = large;
        theme.spacing.unit = unit;
        theme.spacing.control_height = control;
    }
}

pub(crate) fn workspace_style() -> WorkspaceStyle {
    remedy_ui::reactive::untrack(|| {
        crate::settings::current()
            .and_then(|s| s.workspace_style.try_with(|id| WorkspaceStyle::from_id(id)).ok())
            .unwrap_or_default()
    })
}

thread_local! {
    /// The applied look's text scale (its body size over the pack's), corner radii
    /// and spacing unit. Settings sets them with the theme ([`adopt`]); until then, the pack's own.
    static LOOK: std::cell::Cell<(f32, [f32; 3], f32)> =
        std::cell::Cell::new((1.0, pack_radii(), theme_pack::current().space.unit));
}

fn pack_radii() -> [f32; 3] {
    let r = theme_pack::current().radii;
    [r.none, r.hair, r.hair]
}

/// The look Settings applied: every size and corner on screen follows it.
pub fn adopt(theme: &remedy_ui::core::style::Theme) {
    let base = theme_pack::current().typo.body.max(1.0);
    let scale = (theme.type_scale.body / base).clamp(0.5, 3.0);
    LOOK.with(|l| l.set((scale, [theme.radii.small, theme.radii.medium, theme.radii.large], theme.spacing.unit)));
}

/// A step of the type scale at the applied text size.
pub fn size(t: Type) -> f32 {
    t.size * LOOK.with(|l| l.get().0)
}

/// Corner roles. Pill (fully round) is a shape, not style.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Corner {
    Small,
    Medium,
    Large,
    Pill,
}

/// The applied theme's radius for a corner role.
pub fn corner(c: Corner) -> f32 {
    let r = LOOK.with(|l| l.get().1);
    match c {
        Corner::Small => r[0],
        Corner::Medium => r[1],
        Corner::Large => r[2],
        Corner::Pill => 999.0,
    }
}

/// Default tool control (composer, status, title bar).
pub const TOOL: f32 = 32.0;
/// Glyph inside [`TOOL`].
pub const TOOL_GLYPH: f32 = 18.0;
/// Session-row tool (fits beside the title).
pub const ROW_TOOL: f32 = 28.0;
/// Glyph inside [`ROW_TOOL`].
pub const ROW_GLYPH: f32 = 16.0;
/// Thin icon rail width.
pub const RAIL: f32 = 44.0;
/// Hit target on the icon rail.
pub const RAIL_BTN: f32 = 36.0;
/// Glyph on the icon rail.
pub const RAIL_GLYPH: f32 = 18.0;
/// Width reserved for the three session-row actions when they are revealed.
pub const ROW_ACTIONS: f32 = ROW_TOOL * 3.0 + 8.0;

/// 4 px grid unit the shell is built on (matches the theme default).
/// The applied theme's spacing unit (Compact density makes it smaller).
pub fn space() -> f32 {
    LOOK.with(|l| l.get().2)
}

/// Major layout intervals follow density without scaling text.
pub(crate) fn density_spacing(density: remedy_ui::style::Density, compact: f32, cozy: f32) -> f32 {
    if density == remedy_ui::style::Density::Compact { compact } else { cozy }
}

/// Shared gutter for headers, feeds, the composer and the sidebar.
/// The gutter, at the applied theme's spacing.
pub fn gutter() -> f32 {
    let pack = theme_pack::current().space;
    pack.gutter * space() / pack.unit.max(1.0)
}
/// Persona badge (square, hairline).
pub const AVATAR: f32 = crate::theme_pack::MECHA.layout.presence_avatar;
/// Chat bubble cap, inside a split pane.
pub const BUBBLE_MAX: f32 = crate::theme_pack::MECHA.layout.bubble_max;

/// A named step on the type scale: size, weight, leading and tracking.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Type {
    /// Size in logical pixels.
    pub size: f32,
    /// Font weight (400 regular, 600 semibold).
    pub weight: f32,
    /// Line height as a multiple of size.
    pub leading: f32,
    /// Tracking, in em. Negative tightens titles.
    pub tracking: f32,
    /// Monospace (the theme's code family) when true.
    pub mono: bool,
    /// Display / heading family (the theme's heading token) when true.
    pub display: bool,
}

/// Home greeting and other display headlines. 24 is a multiple of 8 (Ahmi Pixel is sharp there).
pub const HERO: Type = Type {
    size: 24.0,
    weight: 600.0,
    leading: 1.15,
    tracking: 0.0,
    mono: false,
    display: true,
};
/// Smaller display titles (presence state names, compact headings).
pub const TITLE: Type = Type {
    size: 16.0,
    weight: 600.0,
    leading: 1.25,
    tracking: 0.0,
    mono: false,
    display: true,
};
/// Section kickers (CODING / ACTIONS, day stamps). UI face, small caps — not the display font.
pub const SECTION: Type = Type {
    size: 12.0,
    weight: 600.0,
    leading: 1.2,
    tracking: 0.08,
    mono: false,
    display: false,
};
/// Chat body and readable prose.
pub const BODY: Type = Type {
    size: 15.0,
    weight: 450.0,
    leading: 1.55,
    tracking: 0.0,
    mono: false,
    display: false,
};
/// Timestamps, helper lines, session ages.
pub const META: Type = Type {
    size: 12.0,
    weight: 500.0,
    leading: 1.35,
    tracking: 0.02,
    mono: false,
    display: false,
};
/// Tool names, arguments, and other code-like rows.
pub const MONO: Type = Type {
    size: 12.0,
    weight: 500.0,
    leading: 1.45,
    tracking: 0.0,
    mono: true,
    display: false,
};
/// Thinking paragraphs: a half-step quieter than body.
pub const THINKING: Type = Type {
    size: 14.0,
    weight: 430.0,
    leading: 1.5,
    tracking: 0.0,
    mono: false,
    display: false,
};

/// Badges and counters.
pub const MICRO: Type = Type {
    size: 10.0,
    weight: 600.0,
    leading: 1.2,
    tracking: 0.02,
    mono: false,
    display: false,
};
/// Captions under controls.
pub const CAPTION: Type = Type {
    size: 11.0,
    weight: 500.0,
    leading: 1.3,
    tracking: 0.02,
    mono: false,
    display: false,
};
/// Labels on chips, tabs and small buttons.
pub const LABEL: Type = Type {
    size: 13.0,
    weight: 500.0,
    leading: 1.35,
    tracking: 0.0,
    mono: false,
    display: false,
};

/// Style for one step on the type scale.
pub fn typo(t: Type) -> StylePatch {
    let mut p = StylePatch::new()
        .text_size(size(t))
        .weight(t.weight)
        .line_height(LineHeight::Relative(t.leading));
    if t.tracking != 0.0 {
        p = p.letter_spacing(LetterSpacing::Em(t.tracking));
    }
    if t.mono {
        p = p.mono(true);
    }
    if t.display {
        p = p.heading(true);
    }
    p
}

/// Uppercase section kicker in the muted color.
pub fn section_kicker(colors: &ColorRoles) -> StylePatch {
    typo(SECTION)
        .text_transform(TextTransform::Upper)
        .foreground(colors.muted)
}

/// Icon color with more contrast than `muted`, for rails and toolbars at rest.
pub fn icon_fg(colors: &ColorRoles) -> Color {
    colors.text.mix_oklab(colors.muted, 0.28)
}

/// Crisp 1px hairline between surfaces.
pub fn hairline(colors: &ColorRoles) -> Color {
    colors
        .line
        .unwrap_or_else(|| colors.muted.mix_oklab(colors.bg, 0.35))
}

/// Parsed depth colors of the Mecha theme.
pub fn depth() -> DepthColors {
    DepthColors::from_pack(theme_pack::depth())
}

fn is_mecha(colors: &ColorRoles) -> bool {
    matches!(
        colors.bg.to_hex().to_ascii_uppercase().as_str(),
        "#040A09"
    )
}

/// Mecha uses the pack; other palettes derive planes and bevels from the theme.
pub fn depth_for(colors: &ColorRoles) -> DepthColors {
    if is_mecha(colors) {
        return depth();
    }
    let line = hairline(colors);
    DepthColors {
        raised: colors.card,
        overlay: colors.card.mix_oklab(colors.text, 0.08),
        highlight: line.mix_oklab(colors.text, 0.28),
        well: colors.bg.mix_oklab(Color::BLACK, 0.28),
        earth: colors.accent,
        shadow: colors.bg.mix_oklab(Color::BLACK, 0.45),
    }
}

/// Solid hex colors for planes, bevels, and hard shadows.
#[derive(Clone, Copy, Debug)]
pub struct DepthColors {
    pub raised: Color,
    pub overlay: Color,
    pub highlight: Color,
    pub well: Color,
    pub earth: Color,
    pub shadow: Color,
}

impl DepthColors {
    fn from_pack(pack: &DepthTokens) -> Self {
        Self {
            raised: Color::from_hex(pack.raised).unwrap_or(Color::BLACK),
            overlay: Color::from_hex(pack.overlay).unwrap_or(Color::BLACK),
            highlight: Color::from_hex(pack.highlight).unwrap_or(Color::BLACK),
            well: Color::from_hex(pack.well).unwrap_or(Color::BLACK),
            earth: Color::from_hex(pack.earth).unwrap_or(Color::BLACK),
            shadow: Color::from_hex(pack.shadow).unwrap_or(Color::BLACK),
        }
    }
}

/// Window / void background.
pub fn surface_base(colors: &ColorRoles) -> Color {
    colors.bg
}

/// Recessed panels and sidebars, one step above the void.
pub fn surface_panel(colors: &ColorRoles) -> Color {
    colors.panel
}

/// Raised cards, presence frames, and settings blocks.
pub fn surface_raised(colors: &ColorRoles) -> Color {
    depth_for(colors).raised.mix_oklab(colors.text, 0.04)
}

/// Overlay cards, menus, and popovers.
pub fn surface_overlay(colors: &ColorRoles) -> Color {
    depth_for(colors).overlay
}

/// A visible step between the content well and the controls above it.
pub fn surface_header(colors: &ColorRoles) -> Color {
    match workspace_style() {
        WorkspaceStyle::Workbench => colors.panel.mix_oklab(surface_raised(colors), 0.65),
        WorkspaceStyle::Open => colors.bg,
        WorkspaceStyle::Notebook => readable_tint(colors.card, colors, 0.12),
    }
}

pub(crate) fn pane_corner(framed: f32) -> f32 {
    match workspace_style() {
        WorkspaceStyle::Workbench => framed,
        WorkspaceStyle::Open => 0.0,
        WorkspaceStyle::Notebook => 16.0,
    }
}

pub(crate) fn pane_header_rule(colors: &ColorRoles) -> Color {
    if workspace_style() == WorkspaceStyle::Notebook {
        hairline(colors).mix_oklab(colors.accent, 0.55)
    } else {
        hairline(colors)
    }
}

/// Fill for the rounded Actions and Chat panes, sitting on the well.
pub fn pane_fill(colors: &ColorRoles) -> Color {
    match workspace_style() {
        WorkspaceStyle::Workbench => colors.panel,
        WorkspaceStyle::Open => colors.bg,
        WorkspaceStyle::Notebook => readable_tint(surface_raised(colors), colors, 0.05),
    }
}

fn readable_tint(base: Color, colors: &ColorRoles, strength: f32) -> Color {
    let tinted = base.mix_oklab(colors.accent, strength);
    if tinted.contrast(colors.text) >= 4.5 && tinted.contrast(colors.muted) >= 4.5 {
        tinted
    } else {
        base
    }
}

/// Selected row or chip, accent used sparingly.
pub fn selected_fill(colors: &ColorRoles) -> Color {
    colors.card.mix_oklab(colors.accent, 0.16)
}

pub(crate) fn navigation_style(colors: &ColorRoles, selected: bool) -> StylePatch {
    let ink = if selected { colors.text } else { colors.muted };
    match workspace_style() {
        WorkspaceStyle::Workbench => chip(colors, selected).radius(0.0),
        WorkspaceStyle::Open => StylePatch::new()
            .foreground(ink)
            .background(Color::TRANSPARENT)
            .radius(0.0)
            .border_width(0.0)
            .border_side(BorderEdge::Bottom, BorderSide::new(2.0,
                if selected { colors.accent } else { Color::TRANSPARENT })),
        WorkspaceStyle::Notebook => StylePatch::new()
            .foreground(ink)
            .radius(corner(Corner::Pill))
            .background(if selected { readable_tint(colors.card, colors, 0.16) } else { Color::TRANSPARENT })
            .border(if selected { hairline(colors) } else { Color::TRANSPARENT })
            .border_width(1.0),
    }
}

/// A theme whose surfaces are lighter than its text.
fn is_light(colors: &ColorRoles) -> bool {
    colors.bg.contrast(Color::BLACK) > colors.bg.contrast(Color::WHITE)
}

/// What a raised control casts: close and soft, straight down.
pub fn elevation(colors: &ColorRoles) -> Shadow {
    let chrome = theme_pack::current().chrome;
    let ink = if is_light(colors) { 0.16 } else { 0.55 };
    Shadow::new(0.0, chrome.elevation_offset, chrome.elevation_blur, Color::BLACK.with_alpha(ink))
}

/// What a menu or popover casts: it floats well above the page.
pub fn elevation_overlay(colors: &ColorRoles) -> Shadow {
    let ink = if is_light(colors) { 0.20 } else { 0.50 };
    Shadow::new(0.0, 10.0, 30.0, Color::BLACK.with_alpha(ink))
}

/// Light falling on a raised surface from above: barely there, over the surface's own color.
pub fn sheen(colors: &ColorRoles) -> Gradient {
    let (light, shade) = if is_light(colors) { (0.45, 0.025) } else { (0.045, 0.07) };
    Gradient::linear(180.0, [
        GradientStop::new(Color::WHITE).alpha(light).at(0.0),
        GradientStop::new(Color::WHITE).alpha(0.0).at(0.5),
        GradientStop::new(Color::BLACK).alpha(0.0).at(0.5),
        GradientStop::new(Color::BLACK).alpha(shade).at(1.0),
    ])
}

/// The shade the rim of a sunken field throws into it.
fn sunk(colors: &ColorRoles) -> Gradient {
    let shade = if is_light(colors) { 0.05 } else { 0.22 };
    Gradient::linear(180.0, [
        GradientStop::new(Color::BLACK).alpha(shade).at(0.0),
        GradientStop::new(Color::BLACK).alpha(0.0).at(0.3),
    ])
}

/// How something new comes into view: up a few pixels, and out of nothing.
pub fn appear(ui: &remedy_ui::Ui) -> Transition {
    Transition::slide(Vec2::new(0.0, 6.0), ui.motion(Pace::Standard))
}

/// How a panel comes into view from the side it belongs to.
pub fn slide_in(ui: &remedy_ui::Ui, from: Vec2) -> Transition {
    Transition::slide(from, ui.motion(Pace::Standard))
}

fn bevel_edges(highlight: Color, shade: Color) -> StylePatch {
    StylePatch::new()
        .border_width(1.0)
        .border_side(BorderEdge::Top, BorderSide::new(1.0, highlight))
        .border_side(BorderEdge::Start, BorderSide::new(1.0, highlight))
        .border_side(BorderEdge::Bottom, BorderSide::new(1.0, shade))
        .border_side(BorderEdge::End, BorderSide::new(1.0, shade))
}

/// Raised plane: line box, lit top/start, shaded bottom/end, hard shadow.
pub fn raised_surface(colors: &ColorRoles) -> StylePatch {
    match workspace_style() {
        WorkspaceStyle::Open => return StylePatch::new()
            .background(colors.panel)
            .border_side(BorderEdge::Bottom, BorderSide::new(1.0, hairline(colors))),
        WorkspaceStyle::Notebook => return StylePatch::new()
            .background(readable_tint(surface_raised(colors), colors, 0.05))
            .radius(12.0)
            .border_side(BorderEdge::Start, BorderSide::new(2.0, pane_header_rule(colors))),
        WorkspaceStyle::Workbench => {}
    }
    let d = depth_for(colors);
    bevel_edges(d.highlight, d.well)
        .background(surface_raised(colors))
        .background_layers([sheen(colors)])
        .border(hairline(colors))
        .shadow(elevation(colors))
        .radius(corner(Corner::Small))
}

/// Overlay plane for menus and popovers.
pub fn overlay_surface(colors: &ColorRoles) -> StylePatch {
    let d = depth_for(colors);
    match workspace_style() {
        WorkspaceStyle::Open => return StylePatch::new()
            .background(colors.card)
            .border(hairline(colors))
            .border_width(1.0)
            .radius(4.0),
        WorkspaceStyle::Notebook => return StylePatch::new()
            .background(readable_tint(colors.card, colors, 0.06))
            .border(hairline(colors))
            .border_width(1.0)
            .radius(16.0)
            .shadow(Shadow::new(0.0, 6.0, 18.0, Color::BLACK.with_alpha(0.22))),
        WorkspaceStyle::Workbench => {}
    }
    bevel_edges(d.highlight, d.well)
        .background(surface_overlay(colors))
        .background_layers([sheen(colors)])
        .border(hairline(colors))
        .shadow(elevation_overlay(colors))
        .radius(corner(Corner::Small))
}

/// Panel sitting on the void: hairline only, no drop shadow.
pub fn panel_surface(colors: &ColorRoles) -> StylePatch {
    match workspace_style() {
        WorkspaceStyle::Open => return StylePatch::new().background(colors.bg),
        WorkspaceStyle::Notebook => return StylePatch::new()
            .background(pane_fill(colors))
            .border(hairline(colors))
            .border_width(1.0)
            .radius(16.0),
        WorkspaceStyle::Workbench => {}
    }
    StylePatch::new()
        .background(surface_panel(colors))
        .border(hairline(colors))
        .border_width(1.0)
        .border_side(BorderEdge::Top, BorderSide::new(1.0, hairline(colors).mix_oklab(colors.text, 0.13)))
        .radius(corner(Corner::Small))
}

/// Sunken well for inputs, code, and the chat composer.
pub fn well_surface(colors: &ColorRoles) -> StylePatch {
    match workspace_style() {
        WorkspaceStyle::Open => return StylePatch::new()
            .background(colors.bg)
            .border_side(BorderEdge::Bottom, BorderSide::new(1.0, hairline(colors))),
        WorkspaceStyle::Notebook => return StylePatch::new()
            .background(colors.panel)
            .border(hairline(colors))
            .border_width(1.0)
            .radius(12.0),
        WorkspaceStyle::Workbench => {}
    }
    let d = depth_for(colors);
    // One quiet line all round, a little darker where the light does not reach and lighter
    // where it does: at full strength only half of the box had an edge.
    let line = hairline(colors);
    bevel_edges(line.mix_oklab(d.well, 0.3), line.mix_oklab(d.highlight, 0.3))
        .background(colors.bg)
        .background_layers([sunk(colors)])
        .border(hairline(colors))
        .radius(corner(Corner::Small))
}

/// The composer in Clean view: one soft rounded field. Every edge is set, so
/// it replaces the bevelled well's per-edge colours when Clean is switched on.
pub fn clean_well(colors: &ColorRoles) -> StylePatch {
    let edge = BorderSide::new(1.0, hairline(colors).mix_oklab(colors.bg, 0.35));
    StylePatch::new()
        .background(colors.panel)
        .border_side(BorderEdge::Top, edge)
        .border_side(BorderEdge::End, edge)
        .border_side(BorderEdge::Bottom, edge)
        .border_side(BorderEdge::Start, edge)
        .radius(14.0)
}

/// Selected: green accent edge on a raised plane (earth for hover).
pub fn selected_surface(colors: &ColorRoles) -> StylePatch {
    raised_surface(colors).border(colors.accent)
}

/// Presence / face frame in Grove.
pub fn presence_frame(colors: &ColorRoles) -> StylePatch {
    raised_surface(colors)
}


/// Selected chip: accent hairline and text, no fill. Unselected: quiet hairline.
pub fn chip(colors: &ColorRoles, on: bool) -> StylePatch {
    let line = hairline(colors);
    let p = StylePatch::new()
        .radius(0.0)
        .border_width(1.0)
        .background(colors.bg.with_alpha(0.0));
    if on {
        p.foreground(colors.accent).border(colors.accent)
    } else {
        p.foreground(colors.text).border(line)
    }
}

/// A primary action in the hairline system: accent stroke and text, no fill.
pub fn primary_button(colors: &ColorRoles) -> StylePatch {
    chip(colors, true).weight(600.0).padding(Insets {
        top: space() * 2.0,
        end: space() * 3.0,
        bottom: space() * 2.0,
        start: space() * 3.0,
    })
}

/// Session metadata and similar quiet lines: muted small caps.
pub fn meta_caps(colors: &ColorRoles) -> StylePatch {
    typo(META)
        .text_transform(TextTransform::Upper)
        .letter_spacing(LetterSpacing::Em(0.06))
        .foreground(colors.muted)
}

/// A flat, hairline info panel. Title uses the UI kicker, not the display face.
pub fn info_panel(ui: &remedy_ui::Ui, title: impl Into<String>, body: remedy_ui::El) -> remedy_ui::El {
    use remedy_ui::layout::Length;
    use remedy_ui::widgets as w;
    let colors = ui.theme().colors.clone();
    let title = title.into();
    w::column(ui)
        .gap(space() * 2.0)
        .padding(Insets::all(space() * 3.0))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .style(raised_surface(&colors))
        .child(
            w::text(ui, title).style(section_kicker(&colors)).layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
            }),
        )
        .child(body)
}

#[cfg(test)]
mod tests {
    use super::*;

/// Sizes and corners follow the theme Settings applied: its text size and its radii.
    #[test]
    fn sizes_and_corners_follow_the_applied_theme() {
        let mut theme = remedy_ui::core::style::Theme::dark_forest();
        let base = theme_pack::current().typo.body;
        theme.type_scale.body = base * 1.3;
        theme.radii.small = 6.0;
        theme.radii.medium = 10.0;
        theme.radii.large = 14.0;
        adopt(&theme);
        assert!((size(META) - META.size * 1.3).abs() < 0.01, "every role scales with the text size");
        assert!((size(MICRO) - MICRO.size * 1.3).abs() < 0.01);
        assert_eq!((corner(Corner::Small), corner(Corner::Medium), corner(Corner::Large)), (6.0, 10.0, 14.0));
        assert_eq!(corner(Corner::Pill), 999.0);
        theme.type_scale.body = base;
        adopt(&theme);
        assert!((size(BODY) - BODY.size).abs() < 0.01);
    }

    #[test]
    fn workspace_themes_own_distinct_shapes_and_spacing() {
        let mut theme = remedy_ui::core::style::Theme::dark_forest();
        let metrics = [WorkspaceStyle::Workbench, WorkspaceStyle::Open, WorkspaceStyle::Notebook]
            .map(|workspace| {
                workspace.apply(&mut theme);
                (theme.radii.large, theme.spacing.control_height, theme.spacing.unit)
            });
        assert!(metrics.windows(2).all(|pair| {
            pair[0].0 < pair[1].0 && pair[0].1 < pair[1].1 && pair[0].2 < pair[1].2
        }));
        assert_eq!(WorkspaceStyle::from_id("old-id"), WorkspaceStyle::Workbench);
    }

    #[test]
    fn scale_steps_are_distinct() {
        assert_eq!(HERO.size, 24.0);
        assert_eq!(TITLE.size, 16.0);
        assert_eq!(META.size, 12.0);
        assert_eq!(MONO.size, 12.0);
        assert_eq!(THINKING.size, 14.0);
        assert!(HERO.size > TITLE.size);
        assert!(TITLE.size > BODY.size);
        assert!(BODY.size > THINKING.size);
        assert!(THINKING.size > MONO.size);
        assert!(HERO.display && TITLE.display);
        assert!(!SECTION.display && !BODY.display && !MONO.display);
        assert_eq!(HERO.size % 8.0, 0.0);
        assert_eq!(TITLE.size % 8.0, 0.0);
        assert!(TITLE.weight > BODY.weight);
    }
}

/// Readable text on a filled colour (an accent, a danger button): dark on light, light on dark.
pub fn on_color(c: Color) -> Color {
    let y = 0.2126 * c.r + 0.7152 * c.g + 0.0722 * c.b;
    if y > 0.62 { Color::BLACK } else { Color::WHITE }
}
