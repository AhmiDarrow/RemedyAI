//! Session list: New session, search, chips, project tree, row actions.

use crate::depth::logic::{
    self, PINNED_GROUP_KEY, ordered_groups, session_delete_body, should_show_busy_badge,
};
use crate::depth::{
    ask_remove_project, assign_project, bulk_assign_project, export_active, import_session,
    move_project_order, move_session_order, pick_folder, place_session, rename_session,
};
use crate::studio::{Filter, Project, Session, Studio};
use crate::time;
use crate::tokens;
use crate::{Glyph, ROW_ACTIONS, ROW_GLYPH, ROW_TOOL, SELECT_MARK, messages, tool_button_sized};
use remedy_ui::a11y::{Action, Role, Semantics};
use remedy_ui::core::Insets;
use remedy_ui::host::{DragData, DropEffect};
use remedy_ui::input::{Key, PointerPhase};
use remedy_ui::layout::{Align, Axis, Justify, Length};
use remedy_ui::reactive::Signal;
use remedy_ui::style::StylePatch;
use remedy_ui::view::{Drag, IntoProp};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui, show};

/// Session list filling the Sessions rail body.
pub fn sidebar(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    // Along the top or bottom the rail is wide and low: the chats stand beside the controls.
    let wide = Signal::new(false);
    let root = w::column(ui);
    let turns = root.clone();
    root.on_resize(move |size| wide.set_if_changed(size.width >= WIDE_FROM))
        .bind(move || {
            let axis = if wide.get() { Axis::Row } else { Axis::Column };
            let _ = turns.clone().layout(move |l| l.axis = axis);
        })
        .style(StylePatch::new().background(colors.panel))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.height = Length::Percent(1.0);
            l.min_height = Length::Px(0.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.shrink = 1.0;
        })
        .padding(Insets {
            top: unit * 3.0,
            end: unit * 2.0,
            bottom: unit,
            start: unit * 2.0,
        })
        .gap(unit * 2.0)
        .child(chrome(ui, studio.clone(), wide))
        .child(tree(ui, studio))
}

/// A sessions rail this wide is along the top or bottom, or as good as.
const WIDE_FROM: f32 = 720.0;

fn chrome(ui: &Ui, studio: Studio, wide: Signal<bool>) -> El {
    let unit = ui.theme().spacing.unit;
    let column = w::column(ui);
    let fits = column.clone();
    column
        .gap(unit * 2.0)
        .layout(|l| l.shrink = 0.0)
        .bind(move || {
            let width = if wide.get() { Length::Px(320.0) } else { Length::Percent(1.0) };
            let _ = fits.clone().layout(move |l| l.width = width);
        })
        .child(new_session_button(ui, studio.clone()))
        .child({
            let search = studio.clone();
            w::search(ui, messages().text(ui, "search-sessions"), move |q| {
                search.query.set(q);
            })
            .layout(|l| l.width = Length::Percent(1.0))
        })
        .child(filter_row(ui, studio.clone()))
        .child(session_options(ui, studio.clone()))
        .child(selection_bar(ui, studio.clone()))
        .child(add_project(ui, studio))
}

fn new_session_button(ui: &Ui, studio: Studio) -> El {
    let colors = ui.theme().colors.clone();
    let u = ui.clone();
    let add = studio.clone();
    ui.el("button")
        .variant("quiet")
        .row()
        .align(Align::Center)
        .justify(Justify::Start)
        .gap(ui.theme().spacing.unit * 2.0)
        .padding(Insets {
            top: 8.0,
            end: 12.0,
            bottom: 8.0,
            start: 12.0,
        })
        .style(tokens::primary_button(&colors))
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_height = Length::Px(tokens::TOOL);
            l.shrink = 0.0;
        })
        .child(w::icon(ui, w::Icon::Plus, 16.0))
        .child(
            w::text(ui, "")
                .text(move || messages().text(&u, "new-session"))
                .nowrap(),
        )
        .on_click(move || add.add())
        .semantics({
            let u = ui.clone();
            move || {
                Semantics::new(Role::Button)
                    .label(messages().text(&u, "new-session"))
                    .action(Action::Click)
            }
        })
}

fn filter_row(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let u_all = ui.clone();
    let u_pin = ui.clone();
    let u_arch = ui.clone();
    w::row(ui)
        .gap(unit)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.shrink = 0.0;
        })
        .child(filter_chip(
            ui,
            move || messages().text(&u_all, "filter-all"),
            {
                let s = studio.clone();
                move || s.filter.get() == Filter::All
            },
            {
                let s = studio.clone();
                move || s.filter.set(Filter::All)
            },
        ))
        .child(filter_chip(
            ui,
            move || messages().text(&u_pin, "filter-pin"),
            {
                let s = studio.clone();
                move || s.filter.get() == Filter::Pinned
            },
            {
                let s = studio.clone();
                move || s.filter.set(Filter::Pinned)
            },
        ))
        .child(filter_chip(
            ui,
            move || messages().text(&u_arch, "filter-archive"),
            {
                let s = studio.clone();
                move || s.filter.get() == Filter::Archived
            },
            {
                let s = studio.clone();
                move || s.filter.set(Filter::Archived)
            },
        ))
}

fn filter_chip(
    ui: &Ui,
    label: impl IntoProp<String>,
    active: impl Fn() -> bool + 'static,
    on_press: impl Fn() + 'static,
) -> El {
    let colors = ui.theme().colors.clone();
    w::button(ui, label, on_press)
        .variant("quiet")
        .style(move || crate::tokens::chip(&colors, active()))
}

/// Left-aligned disclosure row: chevron, label, optional trailing count.
///
/// Project headers stay keyed by path, so the arrow and count are closures.
fn disclosure_button(
    ui: &Ui,
    label: impl Fn() -> String + Clone + 'static,
    expanded: impl Fn() -> bool + Clone + 'static,
    on_press: impl Fn() + 'static,
    count: impl Fn() -> String + Clone + 'static,
    show_count: bool,
    emphasize: bool,
) -> El {
    let colors = ui.theme().colors.clone();
    let label_color = if emphasize { colors.text } else { colors.muted };
    let weight = if emphasize { 600.0 } else { 500.0 };
    let open = expanded.clone();
    let u_open = ui.clone();
    let u_shut = ui.clone();
    let chevron = show(
        ui,
        move || open(),
        move || {
            w::icon(&u_open, w::Icon::ChevronDown, 12.0)
                .style(StylePatch::new().foreground(colors.muted))
        },
    )
    .fallback(move || {
        w::icon(&u_shut, w::Icon::ChevronRight, 12.0)
            .style(StylePatch::new().foreground(colors.muted))
    })
    .el()
    .layout(|l| {
        l.width = Length::Px(12.0);
        l.height = Length::Px(12.0);
        l.shrink = 0.0;
    });
    let label_text = w::text(ui, "")
        .text({
            let label = label.clone();
            move || label()
        })
        .nowrap()
        .style(
            StylePatch::new()
                .foreground(label_color)
                .text_size(crate::tokens::size(crate::tokens::META))
                .weight(weight),
        )
        .layout(|l| {
            l.grow = 1.0;
            l.shrink = 1.0;
            l.basis = Length::Px(0.0);
            l.min_width = Length::Px(0.0);
        });
    let mut button = ui
        .el("button")
        .variant("quiet")
        .row()
        .align(Align::Center)
        .justify(Justify::Start)
        .gap(crate::tokens::space() * 1.5)
        .padding(Insets {
            top: 4.0,
            end: 8.0,
            bottom: 4.0,
            start: 2.0,
        })
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_height = Length::Px(28.0);
            l.shrink = 0.0;
        })
        .style(StylePatch::new().foreground(colors.muted))
        .child(chevron)
        .child(label_text);
    if show_count {
        let count_text = count.clone();
        button = button.child(
            w::text(ui, "").text(move || count_text()).nowrap().style(
                StylePatch::new()
                    .foreground(colors.muted)
                    .text_size(crate::tokens::size(crate::tokens::MICRO))
                    .weight(500.0),
            ),
        );
    }
    let label_sem = label.clone();
    let count_sem = count;
    let exp_sem = expanded;
    button.on_click(on_press).semantics(move || {
        let name = if show_count {
            format!("{}, {}", label_sem(), count_sem())
        } else {
            label_sem()
        };
        Semantics::new(Role::Button)
            .label(name)
            .expanded(exp_sem())
            .action(Action::Click)
    })
}

fn selecting(studio: &Studio) -> bool {
    studio.select_mode.get() || !studio.selected_ids.get().is_empty()
}

fn visible_ids(studio: &Studio) -> Vec<String> {
    logic::visible_session_ids(
        &studio.sessions.get(),
        &studio.projects.get(),
        studio.filter.get(),
        &studio.query.get(),
        &studio.depth.project_order.get(),
        &studio.depth.session_order.get(),
    )
}

fn toggle_select_mode(studio: &Studio) {
    if studio.select_mode.get() {
        studio.select_mode.set(false);
        studio.selected_ids.set(Vec::new());
        studio.select_anchor.set(None);
    } else {
        studio.select_mode.set(true);
    }
}

fn select_visible(studio: &Studio) {
    let ids = visible_ids(studio);
    studio.select_mode.set(true);
    studio.selected_ids.set(ids);
}

fn apply_toggle(studio: &Studio, id: &str, shift: bool) {
    if shift {
        let range = logic::selected_id_range(
            &visible_ids(studio),
            studio.select_anchor.get().as_deref(),
            id,
        );
        studio.selected_ids.set(range);
    } else {
        studio
            .selected_ids
            .set(logic::toggle_selected_id(&studio.selected_ids.get(), id));
        studio.select_anchor.set(Some(id.to_string()));
    }
}

fn clear_selection(studio: &Studio) {
    studio.selected_ids.set(Vec::new());
    studio.select_anchor.set(None);
}

fn confirm_delete_selected(ui: &Ui, studio: &Studio) {
    let ids = studio.selected_ids.get();
    if ids.is_empty() {
        return;
    }
    let n = ids.len();
    let title = logic::delete_selected_title(n);
    let confirm = logic::delete_selected_confirm_label(n);
    let cancel = messages().text(ui, "cancel");
    let st = studio.clone();
    w::dialog(
        ui,
        title,
        session_delete_body(),
        vec![
            w::DialogButton::new(cancel, "quiet", || {}),
            w::DialogButton::new(confirm, "danger_solid", move || {
                for id in &ids {
                    st.close(id);
                }
                clear_selection(&st);
            }),
        ],
    );
}

fn selection_bar(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let st_when = studio.clone();
    let u = ui.clone();
    show(ui, move || selecting(&st_when), move || {
        let st = studio.clone();
        let mut row = w::row(&u)
            .align(Align::Center)
            .gap(unit)
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.wrap = true;
                l.min_width = Length::Px(0.0);
            })
            .style(StylePatch::new().foreground(colors.text))
            .child(
                w::text(&u, "")
                    .text({
                        let st = st.clone();
                        move || crate::tr("sidebar-selected-count", &[("count", st.selected_ids.get().len().into())])
                    })
                    .nowrap()
                    .style(tokens::typo(tokens::META).weight(600.0)),
            );
        let st_none = st.clone();
        let u_none = u.clone();
        row = row.child(
            w::button(
                &u,
                move || format!("→ {}", messages().text(&u_none, "no-project")),
                move || bulk_assign_project(&st_none, &st_none.selected_ids.get(), None),
            )
            .variant("quiet"),
        );
        for project in st
            .projects
            .get()
            .into_iter()
            .filter_map(|p| p.path)
            .filter(|path| path != PINNED_GROUP_KEY)
            .take(4)
        {
            let label = crate::studio::project_label(Some(&project));
            let st_p = st.clone();
            let path = project.clone();
            row = row.child(
                w::button(&u, format!("→ {label}"), move || {
                    bulk_assign_project(&st_p, &st_p.selected_ids.get(), Some(path.clone()));
                })
                .variant("quiet"),
            );
        }
        let st_del = st.clone();
        let u_del = u.clone();
        let u_dlg = u.clone();
        row = row.child(
            w::button(
                &u,
                move || messages().text(&u_del, "sidebar-delete-selected"),
                move || confirm_delete_selected(&u_dlg, &st_del),
            )
            .variant("quiet"),
        );
        let st_clear = st.clone();
        let u_clear = u.clone();
        row.child(
            w::button(
                &u,
                move || messages().text(&u_clear, "sidebar-clear-selection"),
                move || clear_selection(&st_clear),
            )
            .variant("quiet"),
        )
    })
    .el()
}

fn session_options(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let toggle = studio.clone();
    let u = ui.clone();
    let open = studio.clone();
    let header = disclosure_button(
        ui,
        move || messages().text(&u, "session-options"),
        move || open.options_open.get(),
        move || {
            toggle.options_open.update(|v| *v = !*v);
        },
        || String::new(),
        false,
        false,
    );
    let st = studio.clone();
    let u = ui.clone();
    let actions = show(
        ui,
        move || st.options_open.get(),
        move || {
            let u_in = u.clone();
            let u_ex = u.clone();
            let u_sel = u.clone();
            let u_vis = u.clone();
            let st_sel = st.clone();
            let st_vis = st.clone();
            let import_export = w::row(&u)
                .gap(unit)
                .layout(|l| l.width = Length::Percent(1.0))
                .child(
                    w::button(&u, move || messages().text(&u_in, "sidebar-import"), {
                        let st = st.clone();
                        move || import_session(&st)
                    })
                    .variant("quiet")
                    .layout(|l| {
                        l.grow = 1.0;
                        l.basis = Length::Px(0.0);
                    }),
                )
                .child(
                    w::button(&u, move || messages().text(&u_ex, "sidebar-export"), {
                        let st = st.clone();
                        move || export_active(&st)
                    })
                    .variant("quiet")
                    .layout(|l| {
                        l.grow = 1.0;
                        l.basis = Length::Px(0.0);
                    }),
                );
            w::column(&u)
                .gap(unit)
                .layout(|l| l.width = Length::Percent(1.0))
                .child(import_export)
                .child(
                    w::button(
                        &u,
                        move || {
                            messages().text(
                                &u_sel,
                                if st_sel.select_mode.get() {
                                    "sidebar-select-done"
                                } else {
                                    "sidebar-select"
                                },
                            )
                        },
                        {
                            let st = st.clone();
                            move || toggle_select_mode(&st)
                        },
                    )
                    .variant("quiet")
                    .layout(|l| l.width = Length::Percent(1.0)),
                )
                .child(
                    w::button(
                        &u,
                        move || messages().text(&u_vis, "sidebar-select-visible"),
                        move || select_visible(&st_vis),
                    )
                    .variant("quiet")
                    .layout(|l| l.width = Length::Percent(1.0)),
                )
                .child(
                    w::button(
                        &u,
                        {
                            let u_tag = u.clone();
                            move || messages().text(&u_tag, "sidebar-add-tag")
                        },
                        {
                            let st = st.clone();
                            move || {
                                if let Some(id) = st.active.get() {
                                    st.depth.tag_draft.set(String::new());
                                    st.depth.tag_id.set(Some(id));
                                }
                            }
                        },
                    )
                    .variant("quiet")
                    .layout(|l| l.width = Length::Percent(1.0)),
                )
        },
    )
    .el();
    w::column(ui)
        .gap(unit)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.shrink = 0.0;
        })
        .child(header)
        .child(actions)
        .style(StylePatch::new().foreground(colors.muted))
}

fn add_project(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let line = colors.line.unwrap_or(colors.muted);
    let radius = ui.theme().radii.small;
    let st = studio.clone();
    let u = ui.clone();
    let studio_form = studio.clone();
    show(
        ui,
        move || st.adding_project.get(),
        move || add_project_form(&u, studio_form.clone(), unit),
    )
    .fallback({
        let open = studio.clone();
        let u = ui.clone();
            move || {
            w::button(
                &u,
                {
                    let u = u.clone();
                    move || messages().text(&u, "add-project")
                },
                {
                    let open = open.clone();
                    move || {
                        open.adding_project.set(true);
                    }
                },
            )
            .variant("quiet")
            .layout(|l| l.width = Length::Percent(1.0))
            .style(
                StylePatch::new()
                    .border(line)
                    .border_width(1.0)
                    .border_style(remedy_ui::style::BorderStyle::Dashed)
                    .foreground(colors.muted)
                    .radius(radius),
            )
        }
    })
    .el()
    .layout(|l| l.width = Length::Percent(1.0))
}

fn project_path_from_field(value: String, studio: &Studio) -> String {
    if value.trim().is_empty() {
        studio.project_draft.get()
    } else {
        value
    }
}

fn add_project_form(ui: &Ui, studio: Studio, unit: f32) -> El {
    let field = w::text_input(ui, messages().text(ui, "project-path"));
    field.set_value(&studio.project_draft.get());
    let draft = studio.project_draft.clone();
    let f_change = field.clone();
    let field = field.on_change(move || draft.set(f_change.value()));
    let f2 = field.clone();
    let s = studio.clone();
    let field = field.on_submit(move || {
        s.add_project(project_path_from_field(f2.value(), &s), false);
    });
    let f_sync = field.clone();
    let d_sync = studio.project_draft.clone();
    let col = w::column(ui)
        .gap(unit)
        .layout(|l| l.width = Length::Percent(1.0));
    let _ = col.clone().bind(move || {
        if let Ok(v) = d_sync.try_get() {
            if f_sync.value() != v {
                f_sync.set_value(&v);
            }
        }
    });
    let s2 = studio.clone();
    col.child(field.el().layout(|l| {
        l.width = Length::Percent(1.0);
        l.min_width = Length::Px(0.0);
    }))
    .child(
        w::row(ui)
            .align(Align::Center)
            .gap(unit)
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
                l.wrap = true;
            })
            .child(
                w::button(
                    ui,
                    {
                        let u = ui.clone();
                        move || messages().text(&u, "browse-folder")
                    },
                    {
                        let s = studio.clone();
                        move || pick_folder(&s)
                    },
                )
                .variant("quiet"),
            )
            .child(
                w::button(
                    ui,
                    {
                        let u = ui.clone();
                        move || messages().text(&u, "project-add")
                    },
                    {
                        let s = studio.clone();
                        let f = field.clone();
                        move || s.add_project(project_path_from_field(f.value(), &s), false)
                    },
                )
                .variant("quiet")
                .style(tokens::primary_button(&ui.theme().colors)),
            )
            .child(
                w::button(
                    ui,
                    {
                        let u = ui.clone();
                        move || messages().text(&u, "cancel")
                    },
                    move || {
                        s2.adding_project.set(false);
                        s2.project_draft.set(String::new());
                    },
                )
                .variant("quiet"),
            ),
    )
}

fn tree(ui: &Ui, studio: Studio) -> El {
    let unit = ui.theme().spacing.unit;
    let rows: Signal<Vec<TreeItem>> = Signal::new(Vec::new());
    let rows_out = rows.clone();
    let st = studio.clone();
    // Natural height inside the scroll, so the list can overflow the rail
    // instead of stretching the viewport to fit every row.
    let col = w::column(ui).gap(unit * 1.5).layout(|l| {
        l.width = Length::Percent(1.0);
        l.grow = 0.0;
        l.shrink = 0.0;
        l.min_height = Length::Px(0.0);
    });
    let _ = col.clone().bind(move || {
        // The tree is rebuilt when a chrome overlay (Memory, Skills, …) opens;
        // the bind can still flush once after `rows` is disposed.
        let _ = rows_out.try_set(tree_items(
            &st.sessions.get(),
            &st.projects.get(),
            st.filter.get(),
            &st.query.get(),
            &st.depth.project_order.get(),
            &st.depth.session_order.get(),
        ));
    });
    let ui_rows = ui.clone();
    let studio_rows = studio.clone();
    let col = w::for_each(&col, rows, TreeItem::key, move |item| match item {
        TreeItem::Header(path) => project_header(&ui_rows, &studio_rows, path.clone()),
        TreeItem::Session { id, title, .. } => {
            let session = studio_rows
                .sessions
                .get()
                .into_iter()
                .find(|s| s.id == *id)
                .unwrap_or_else(|| Session {
                    id: id.clone(),
                    title: title.clone(),
                    ..Session::fresh("", "")
                });
            session_row(&ui_rows, &studio_rows, &session)
        }
    });
    w::scroll(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.height = Length::Percent(1.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
            l.min_height = Length::Px(0.0);
            l.max_height = Length::Percent(1.0);
        })
        .child(col)
}

#[derive(Clone)]
enum TreeItem {
    Header(Option<String>),
    Session { id: String, title: String, tags: String },
}

impl TreeItem {
    fn key(&self) -> String {
        match self {
            TreeItem::Header(path) => format!("h:{}", path.as_deref().unwrap_or("-")),
            TreeItem::Session { id, title, tags } => format!("s:{id}:{title}:{tags}"),
        }
    }
}

fn tree_items(
    sessions: &[Session],
    projects: &[Project],
    filter: Filter,
    query: &str,
    project_order: &[String],
    session_order: &[(String, Vec<String>)],
) -> Vec<TreeItem> {
    let mut out = Vec::new();
    for (project, members) in ordered_groups(
        sessions,
        projects,
        filter,
        query,
        project_order,
        session_order,
    ) {
        out.push(TreeItem::Header(project.path.clone()));
        if !project.collapsed {
            for session in members {
                out.push(TreeItem::Session {
                    id: session.id,
                    title: session.title,
                    tags: session.tags.join("\u{1f}"),
                });
            }
        }
    }
    out
}

fn project_header(ui: &Ui, studio: &Studio, path: Option<String>) -> El {
    let base_ui = ui.clone();
    let base_path = path.clone();
    let base_st = studio.clone();
    let exp_st = studio.clone();
    let exp_path = path.clone();
    let count_st = studio.clone();
    let count_path = path.clone();
    let press = studio.clone();
    let press_path = path.clone();
    let button = disclosure_button(
        ui,
        move || project_base(&base_ui, &base_st, &base_path),
        move || project_stats(&exp_st, &exp_path).1,
        move || press.toggle_collapsed(press_path.as_deref()),
        move || project_stats(&count_st, &count_path).0.to_string(),
        true,
        true,
    );
    let u = ui.clone();
    let st_drop = studio.clone();
    let st_menu = studio.clone();
    let drop_path = path.clone();
    let menu_path = path.clone();
    w::context_menu(
        &button.on_drop(
            |drag, _| {
                if drag.local::<String>().is_some() {
                    DropEffect::Move
                } else {
                    DropEffect::None
                }
            },
            move |drag, _, _| {
                let Some(id) = drag.local::<String>().cloned() else {
                    return;
                };
                match drop_path.as_deref() {
                    Some(PINNED_GROUP_KEY) => {}
                    Some(path) => assign_project(&st_drop, &id, Some(path.to_string())),
                    None => assign_project(&st_drop, &id, None),
                }
            },
        ),
        move || project_menu(&u, &st_menu, menu_path.clone()),
    )
}

fn project_base(ui: &Ui, studio: &Studio, path: &Option<String>) -> String {
    match path.as_deref() {
        None => messages().text(ui, "no-project"),
        Some(PINNED_GROUP_KEY) => messages().text(ui, "pinned-strip"),
        Some(p) => {
            let label = crate::studio::project_label(path.as_deref());
            // The runtime checked the folder when it listed the sessions.
            let gone = studio.sessions.get().iter().any(|s| s.project_missing && s.project_path.as_deref() == Some(p));
            if gone { crate::tr("sidebar-folder-missing", &[("label", label.into())]) } else { label }
        }
    }
}

fn project_stats(studio: &Studio, path: &Option<String>) -> (usize, bool) {
    let groups = ordered_groups(
        &studio.sessions.get(),
        &studio.projects.get(),
        studio.filter.get(),
        &studio.query.get(),
        &studio.depth.project_order.get(),
        &studio.depth.session_order.get(),
    );
    let found = groups.iter().find(|(p, _)| &p.path == path);
    (
        found.map(|(_, members)| members.len()).unwrap_or(0),
        found.map(|(project, _)| !project.collapsed).unwrap_or(true),
    )
}

fn session_row(ui: &Ui, studio: &Studio, session: &Session) -> El {
    let unit = ui.theme().spacing.unit;
    let colors = ui.theme().colors.clone();
    let id = session.id.clone();
    let title = session.title.clone();
    let now = studio.now();
    let age = session
        .updated_at
        .as_deref()
        .map(|t| time::relative(t, now))
        .filter(|s| !s.is_empty());
    let count = session.message_count;
    let project_path = session.project_path.clone();

    let close_label = {
        let title = title.clone();
        let u = ui.clone();
        move || format!("{} {title}", messages().text(&u, "close"))
    };
    let studio_sel = studio.clone();
    let sid = id.clone();
    let studio_sem = studio.clone();
    let sem_title = title.clone();
    let sem_id = id.clone();

    let text_col = w::column(ui)
        .gap(crate::tokens::space() * 0.5)
        .layout(|l| {
            l.grow = 1.0;
            l.shrink = 1.0;
            l.basis = Length::Px(0.0);
            l.min_width = Length::Px(0.0);
        })
        .clip()
        .child(session_title(ui, studio, &id, &title))
        .child(session_sub(ui, studio, &id, count, age));

    let pin = studio.clone();
    let pin_id = id.clone();
    let pin_lookup = studio.clone();
    let colors_pin = colors.clone();
    let pin_btn = tool_button_sized(
        ui,
        Glyph::Star,
        {
            let u = ui.clone();
            let st = pin_lookup.clone();
            let pin_id = id.clone();
            move || {
                let pinned = st
                    .sessions
                    .get()
                    .iter()
                    .find(|s| s.id == pin_id)
                    .map(|s| s.pinned)
                    .unwrap_or(false);
                messages().text(&u, if pinned { "unpin" } else { "pin" })
            }
        },
        move || pin.toggle_pin(&pin_id),
        ROW_TOOL,
        ROW_GLYPH,
    )
    .style({
        let st = pin_lookup;
        let pin_id = id.clone();
        move || {
            let pinned = st
                .sessions
                .get()
                .iter()
                .find(|s| s.id == pin_id)
                .map(|s| s.pinned)
                .unwrap_or(false);
            StylePatch::new().foreground(if pinned {
                colors_pin.accent
            } else {
                colors_pin.muted
            })
        }
    });

    let arch = studio.clone();
    let arch_id = id.clone();
    let arch_btn = {
        let u = ui.clone();
        let st = studio.clone();
        let aid = id.clone();
        tool_button_sized(
            ui,
            w::Icon::Download,
            move || {
                let archived = st
                    .sessions
                    .get()
                    .iter()
                    .find(|s| s.id == aid)
                    .map(|s| s.archived)
                    .unwrap_or(false);
                messages().text(&u, if archived { "unarchive" } else { "archive" })
            },
            move || arch.toggle_archive(&arch_id),
            ROW_TOOL,
            ROW_GLYPH,
        )
    };

    let folder_slot: std::rc::Rc<std::cell::RefCell<Option<El>>> =
        std::rc::Rc::new(std::cell::RefCell::new(None));
    let folder_btn = {
        let u = ui.clone();
        let st = studio.clone();
        let sid = id.clone();
        let slot = folder_slot.clone();
        let ui_menu = ui.clone();
        tool_button_sized(
            ui,
            w::Icon::Folder,
            move || messages().text(&u, "move-project"),
            move || {
                let Some(anchor) = slot.borrow().clone() else {
                    return;
                };
                w::menu(&ui_menu, &anchor, project_move_menu(&ui_menu, &st, &sid));
            },
            ROW_TOOL,
            ROW_GLYPH,
        )
    };
    *folder_slot.borrow_mut() = Some(folder_btn.clone());

    let check_id = id.clone();
    let check_title = title.clone();
    let check_studio = studio.clone();
    let check_ui = ui.clone();
    let st_when = studio.clone();
    let checkbox = show(
        ui,
        move || selecting(&st_when),
        move || select_checkbox(&check_ui, &check_studio, &check_id, &check_title),
    )
    .el();

    let studio_close = studio.clone();
    let close_id = id.clone();

    let skip_click = std::rc::Rc::new(std::cell::Cell::new(false));
    let row_toggle = studio.clone();
    let row_id = id.clone();
    let skip_ptr = skip_click.clone();
    let density = ui.theme().density;
    let row_inset = tokens::density_spacing(density, 3.0, 9.0);
    let row_min = tokens::density_spacing(density, 34.0, 48.0);
    let row = w::row(ui)
        .align(Align::Center)
        .gap(unit)
        .padding(Insets {
            top: row_inset,
            end: 8.0,
            bottom: row_inset,
            start: 0.0,
        })
        .layout(move |l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.min_height = Length::Px(row_min);
            l.shrink = 0.0;
            l.wrap = false;
        })
        .style({
            let st = studio.clone();
            let sid = id.clone();
            let colors = colors.clone();
            move || {
                let selected = st.active.get().as_deref() == Some(sid.as_str());
                let checked = st.selected_ids.get().iter().any(|s| s == &sid);
                let mut p = StylePatch::new().radius(0.0);
                if selected {
                    p = p.background(tokens::selected_fill(&colors));
                } else if checked {
                    p = p.background(colors.accent.with_alpha(0.12));
                } else {
                    p = p.background(colors.panel.with_alpha(0.0));
                }
                p
            }
        })
        .on_pointer(move |e| {
            if e.phase == PointerPhase::Down && e.modifiers.shift {
                skip_ptr.set(true);
                apply_toggle(&row_toggle, &row_id, true);
                return true;
            }
            false
        })
        .on_click({
            let skip_click = skip_click.clone();
            move || {
                if skip_click.replace(false) {
                    return;
                }
                studio_sel.select(&sid);
            }
        })
        .semantics(move || {
            Semantics::new(Role::Button)
                .label(sem_title.clone())
                .selected(studio_sem.active.get().as_deref() == Some(sem_id.as_str()))
                .action(Action::Click)
        })
        .child(
            ui.el("selection-mark")
                .style({
                    let st = studio.clone();
                    let sid = id.clone();
                    let colors = colors.clone();
                    move || {
                        let selected = st.active.get().as_deref() == Some(sid.as_str());
                        let mark = if selected {
                            colors.accent
                        } else {
                            colors.accent.with_alpha(0.0)
                        };
                        StylePatch::new().background(mark)
                    }
                })
                .layout(|l| {
                    l.width = Length::Px(SELECT_MARK);
                    l.min_width = Length::Px(SELECT_MARK);
                    l.height = Length::Percent(1.0);
                    l.shrink = 0.0;
                }),
        )
        .child(checkbox)
        .child(pin_btn)
        .child(text_col);
    let actions = w::row(ui)
        .align(Align::Center)
        .gap(crate::tokens::space() * 0.5)
        .layout(|l| {
            l.shrink = 0.0;
            l.min_width = Length::Px(0.0);
        })
        .child(arch_btn)
        .child(folder_btn)
        .child(tool_button_sized(
            ui,
            w::Icon::Close,
            close_label,
            move || {
                studio_close.close(&close_id);
            },
            ROW_TOOL,
            ROW_GLYPH,
        ));
    let row = w::reveal_on_hover(row.child(actions.clone()), &actions, ROW_ACTIONS);

    let drag_id = id.clone();
    let row = row.draggable(
        move || {
            Some(
                Drag::new(DragData::default())
                    .with_local(drag_id.clone())
                    .allow(&[DropEffect::Move]),
            )
        },
        |_| {},
    );
    let drop_id = id.clone();
    let st_place = studio.clone();
    let row = row.on_drop(
        |drag, _| {
            if drag.local::<String>().is_some() {
                DropEffect::Move
            } else {
                DropEffect::None
            }
        },
        move |drag, _, _| {
            let Some(from) = drag.local::<String>().cloned() else {
                return;
            };
            place_session(&st_place, &from, Some(&drop_id));
        },
    );
    let u_menu = ui.clone();
    let st_menu = studio.clone();
    let menu_id = id.clone();
    let menu_project = project_path;
    let u_keys = ui.clone();
    let row = w::context_menu(&row, move || {
        session_menu(&u_menu, &st_menu, &menu_id, menu_project.clone())
    })
    .keyboard_alternative(move || messages().text(&u_keys, "keyboard-reorder"));
    let st_when = studio.clone();
    let id_when = id.clone();
    let st_field = studio.clone();
    let id_field = id.clone();
    let u_tag = ui.clone();
    w::column(ui)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(row)
        .child(show(
            ui,
            move || st_when.depth.tag_id.get().as_deref() == Some(id_when.as_str()),
            move || tag_field(&u_tag, &st_field, &id_field),
        )
        .el())
}

fn select_checkbox(ui: &Ui, studio: &Studio, id: &str, title: &str) -> El {
    let colors = ui.theme().colors.clone();
    let label = crate::tr("sidebar-select-session", &[("title", title.into())]);
    let skip = std::rc::Rc::new(std::cell::Cell::new(false));
    ui.el("button")
        .layout(|l| {
            l.width = Length::Px(16.0);
            l.height = Length::Px(16.0);
            l.min_width = Length::Px(16.0);
            l.min_height = Length::Px(16.0);
            l.shrink = 0.0;
        })
        .style({
            let colors = colors.clone();
            let st = studio.clone();
            let sid = id.to_string();
            move || {
                let on = st.selected_ids.get().iter().any(|s| s == &sid);
                let mut p = StylePatch::new().radius(crate::tokens::corner(crate::tokens::Corner::Small));
                if on {
                    p = p.background(colors.accent).foreground(colors.on_accent);
                } else {
                    p = p
                        .background(colors.panel)
                        .foreground(colors.muted)
                        .border(colors.line.unwrap_or(colors.muted))
                        .border_width(1.0);
                }
                p
            }
        })
        .semantics({
            let st = studio.clone();
            let sid = id.to_string();
            let label = label.clone();
            move || {
                Semantics::new(Role::Check)
                    .label(label.clone())
                    .selected(st.selected_ids.get().iter().any(|s| s == &sid))
                    .action(Action::Click)
            }
        })
        .on_pointer({
            let st = studio.clone();
            let sid = id.to_string();
            let skip = skip.clone();
            move |e| {
                // Click is dispatched before pointer Up, so Shift+range
                // has to run on Down and skip the later click.
                if e.phase == PointerPhase::Down && e.modifiers.shift {
                    skip.set(true);
                    apply_toggle(&st, &sid, true);
                    return true;
                }
                false
            }
        })
        .on_click({
            let st = studio.clone();
            let sid = id.to_string();
            let skip = skip.clone();
            move || {
                if skip.replace(false) {
                    return;
                }
                apply_toggle(&st, &sid, false);
            }
        })
}

fn session_title(ui: &Ui, studio: &Studio, id: &str, title: &str) -> El {
    let st_when = studio.clone();
    let id_when = id.to_string();
    let u_edit = ui.clone();
    let st_edit = studio.clone();
    let id_edit = id.to_string();
    let seed = title.to_string();
    let u_show = ui.clone();
    let shown = title.to_string();
    show(
        ui,
        move || st_when.depth.rename_id.get().as_deref() == Some(id_when.as_str()),
        move || rename_field(&u_edit, &st_edit, &id_edit, &seed),
    )
    .fallback(move || {
        w::text(&u_show, shown.clone())
            .nowrap()
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
            })
            .style(tokens::typo(tokens::BODY).weight(600.0))
    })
    .el()
}

fn rename_field(ui: &Ui, studio: &Studio, id: &str, seed: &str) -> El {
    let field = w::text_input(ui, messages().text(ui, "rename-session"));
    field.set_value(seed);
    let submitted = field.clone();
    let st_sub = studio.clone();
    let id_sub = id.to_string();
    let field = field.on_submit(move || {
        rename_session(&st_sub, &id_sub, &submitted.value());
    });
    let st_esc = studio.clone();
    field
        .el()
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .on_key(move |e| {
            if e.pressed && e.key == Key::Escape {
                st_esc.depth.rename_id.set(None);
                true
            } else {
                false
            }
        })
}

fn session_sub(ui: &Ui, studio: &Studio, id: &str, count: u32, age: Option<String>) -> El {
    let line = match age {
        Some(a) => format!("{a}  ·  {}", crate::tr("chat-msg-count", &[("count", count.into())])),
        None => crate::tr("chat-msg-count", &[("count", count.into())]),
    };
    let st = studio.clone();
    let sid = id.to_string();
    let st_badge = studio.clone();
    let sid_badge = id.to_string();
    let u = ui.clone();
    w::row(ui)
        .align(Align::Center)
        .gap(tokens::space() * 2.0)
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(
            w::text(ui, line)
                .variant("muted")
                .nowrap()
                .layout(|l| {
                    l.shrink = 1.0;
                    l.min_width = Length::Px(0.0);
                })
                .style(tokens::meta_caps(&ui.theme().colors)),
        )
        .child(
            show(
                ui,
                move || {
                    st.depth.session_waiting(&sid)
                        || (should_show_busy_badge(st.depth.running_count()) && st.depth.session_running(&sid))
                },
                move || {
                    let st = st_badge.clone();
                    let sid = sid_badge.clone();
                    let u2 = u.clone();
                    w::text(&u, move || {
                        // A chat waiting on an approval says so from anywhere in the list.
                        let key = if st.depth.session_waiting(&sid) { "badge-needs-you" } else { "busy-badge" };
                        messages().text(&u2, key)
                    })
                        .variant("small")
                        .nowrap()
                },
            )
            .el(),
        )
        .child(session_tag_chips(ui, studio, id))
}

fn session_tag_chips(ui: &Ui, studio: &Studio, id: &str) -> El {
    let colors = ui.theme().colors.clone();
    let tags: Signal<Vec<String>> = Signal::new(Vec::new());
    let tags_out = tags.clone();
    let st = studio.clone();
    let sid = id.to_string();
    let row = w::row(ui)
        .align(Align::Center)
        .gap(tokens::space())
        .layout(|l| l.shrink = 1.0);
    let _ = row.clone().bind(move || {
        let next = st
            .sessions
            .get()
            .iter()
            .find(|s| s.id == sid)
            .map(|s| s.tags.iter().take(2).cloned().collect())
            .unwrap_or_default();
        let _ = tags_out.try_set(next);
    });
    let st_btn = studio.clone();
    let colors_btn = colors;
    let ui_btn = ui.clone();
    w::for_each(&row, tags, |tag: &String| tag.clone(), move |tag| {
        let st = st_btn.clone();
        let label = tag.clone();
        w::button(&ui_btn, tag.clone(), move || st.query.set(label.clone()))
            .variant("quiet")
            .style(
                StylePatch::new()
                    .background(colors_btn.accent.with_alpha(0.15))
                    .foreground(colors_btn.accent)
                    .radius(crate::tokens::corner(crate::tokens::Corner::Small)),
            )
    })
}

fn tag_field(ui: &Ui, studio: &Studio, id: &str) -> El {
    let field = w::text_input(ui, messages().text(ui, "sidebar-tag-name"));
    field.set_value(&studio.depth.tag_draft.get());
    let draft = field.clone();
    let st_draft = studio.clone();
    let field = field.on_change(move || st_draft.depth.tag_draft.set(draft.value()));
    let submitted = studio.clone();
    let sid = id.to_string();
    let field = field.on_submit({
        let st = submitted.clone();
        let sid = sid.clone();
        move || {
            let tag = st.depth.tag_draft.get();
            if !tag.trim().is_empty() {
                st.add_tag(&sid, &tag);
            } else {
                st.depth.tag_id.set(None);
            }
        }
    });
    let st_esc = studio.clone();
    let input = field
        .el()
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
            l.grow = 1.0;
            l.basis = Length::Px(0.0);
        })
        .on_key(move |e| {
            if e.pressed && e.key == Key::Escape {
                st_esc.depth.tag_id.set(None);
                true
            } else {
                false
            }
        });
    let _ = input.clone().focus();
    let st_add = studio.clone();
    let id_add = id.to_string();
    let u_add = ui.clone();
    w::row(ui)
        .align(Align::Center)
        .gap(tokens::space())
        .layout(|l| {
            l.width = Length::Percent(1.0);
            l.min_width = Length::Px(0.0);
        })
        .child(input)
        .child(
            w::button(
                ui,
                move || messages().text(&u_add, "sidebar-add-this-tag"),
                move || {
                    let tag = st_add.depth.tag_draft.get();
                    if !tag.trim().is_empty() {
                        st_add.add_tag(&id_add, &tag);
                    }
                },
            )
            .variant("quiet"),
        )
}

fn project_menu(ui: &Ui, studio: &Studio, path: Option<String>) -> Vec<w::MenuItem> {
    let Some(path) = path else {
        return Vec::new();
    };
    if path == PINNED_GROUP_KEY {
        return Vec::new();
    }
    let st_up = studio.clone();
    let path_up = path.clone();
    let st_down = studio.clone();
    let path_down = path.clone();
    let st_rm = studio.clone();
    vec![
        w::MenuItem::new(messages().text(ui, "move-up"), move || {
            move_project_order(&st_up, &path_up, -1);
        }),
        w::MenuItem::new(messages().text(ui, "move-down"), move || {
            move_project_order(&st_down, &path_down, 1);
        }),
        w::MenuItem::separator(),
        w::MenuItem::new(messages().text(ui, "remove-project"), move || {
            ask_remove_project(&st_rm, &path);
        }),
    ]
}

fn project_move_menu(ui: &Ui, studio: &Studio, id: &str) -> Vec<w::MenuItem> {
    let st_none = studio.clone();
    let id_none = id.to_string();
    let mut items = vec![w::MenuItem::new(
        messages().text(ui, "no-project"),
        move || {
            assign_project(&st_none, &id_none, None);
        },
    )];
    for project in studio.projects.get() {
        let Some(path) = project.path else {
            continue;
        };
        if path == PINNED_GROUP_KEY {
            continue;
        }
        let label = crate::studio::project_label(Some(&path));
        let st = studio.clone();
        let sid = id.to_string();
        items.push(w::MenuItem::new(label, move || {
            assign_project(&st, &sid, Some(path.clone()));
        }));
    }
    items
}

fn session_menu(ui: &Ui, studio: &Studio, id: &str, project: Option<String>) -> Vec<w::MenuItem> {
    let st_ren = studio.clone();
    let id_ren = id.to_string();
    let st_up = studio.clone();
    let id_up = id.to_string();
    let st_down = studio.clone();
    let id_down = id.to_string();
    let mut items = vec![
        w::MenuItem::new(messages().text(ui, "rename"), move || {
            st_ren.depth.rename_id.set(Some(id_ren.clone()));
        }),
        w::MenuItem::new(messages().text(ui, "move-up"), move || {
            move_session_order(&st_up, &id_up, -1);
        }),
        w::MenuItem::new(messages().text(ui, "move-down"), move || {
            move_session_order(&st_down, &id_down, 1);
        }),
    ];
    if project.is_some() {
        let st = studio.clone();
        let sid = id.to_string();
        items.push(w::MenuItem::new(
            messages().text(ui, "remove-from-project"),
            move || assign_project(&st, &sid, None),
        ));
    }
    let st_tag = studio.clone();
    let id_tag = id.to_string();
    items.push(w::MenuItem::new(
        messages().text(ui, "sidebar-add-tag"),
        move || {
            st_tag.depth.tag_draft.set(String::new());
            st_tag.depth.tag_id.set(Some(id_tag.clone()));
        },
    ));
    let archived = studio.sessions.with(|all| all.iter().any(|s| s.id == id && s.archived));
    let (st_arch, id_arch) = (studio.clone(), id.to_string());
    items.push(w::MenuItem::new(
        messages().text(ui, if archived { "unarchive" } else { "archive" }),
        move || st_arch.toggle_archive(&id_arch),
    ));
    items.push(w::MenuItem::separator());
    let st_del = studio.clone();
    let id_del = id.to_string();
    let u = ui.clone();
    items.push(w::MenuItem::new(
        messages().text(ui, "delete-session"),
        move || {
            let title = messages().text(&u, "delete-session");
            let cancel = messages().text(&u, "cancel");
            let st_yes = st_del.clone();
            let sid = id_del.clone();
            w::dialog(
                &u,
                title.clone(),
                session_delete_body(),
                vec![
                    w::DialogButton::new(cancel, "quiet", || {}),
                    w::DialogButton::new(title, "danger_solid", move || st_yes.close(&sid)),
                ],
            );
        },
    ));
    items
}
