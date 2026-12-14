//! Models: provider, catalog, local models, vision, memory harness.

use remedy_ui::reactive::{Effect, Signal};
use remedy_ui::widgets as w;
use remedy_ui::{El, Ui};
use serde_json::{Value, json};

use super::bits;
use super::form;
use super::logic::{self, Knob};
use super::state::{self, Settings};
use crate::settings::bits::{tx, txf, tx_or};

pub fn sections(ui: &Ui, s: Settings) -> El {
    form::stack(ui)
        .child(provider(ui, s))
        .child(catalog(ui, s))
        .child(rmb(ui, s))
        .child(vision(ui, s))
        .child(harness(ui, s))
}

fn form_shows_base_url(s: Settings) -> bool {
    let id = s.provider.get();
    crate::setup::model::shows_base_url(&id)
        || s.catalog
            .get()
            .iter()
            .any(|p| p.id == id && p.show_base_url)
}

fn form_has_oauth(s: Settings) -> bool {
    let id = s.provider.get();
    crate::setup::model::has_oauth(&id)
        || s.catalog.get().iter().any(|p| p.id == id && p.has_oauth())
}

fn provider(ui: &Ui, s: Settings) -> El {
    let last_provider = Signal::new(s.provider.get_untracked().unwrap_or_default());
    Effect::new(move || {
        let id = s.provider.get();
        let catalog = s.catalog.get();
        let prev = last_provider.get_untracked().unwrap_or_default();
        if prev != id {
            if !prev.is_empty() {
                let current = s.base_url.get_untracked().unwrap_or_default();
                let urls: Vec<(String, String)> = catalog
                    .iter()
                    .map(|p| (p.id.clone(), p.base_url.clone()))
                    .collect();
                let refs: Vec<(&str, &str)> =
                    urls.iter().map(|(a, b)| (a.as_str(), b.as_str())).collect();
                if let Some(next) = crate::setup::model::adopt_base_url(&id, &current, &refs) {
                    s.base_url.set(next);
                }
                // Drop the previous provider's model list immediately so the
                // dropdown cannot show OpenRouter (or other) ids as if they
                // belonged to the newly selected provider.
                s.models.set(Vec::new());
                s.discovery.set(String::new());
            }
            last_provider.set(id.clone());
        }
        if let Some(p) = catalog.iter().find(|p| p.id == id) {
            // Filling in the provider's own defaults is not an edit of the
            // owner's: a form that was saved stays saved, so a change made in
            // another window still reaches it.
            let was_clean = remedy_ui::reactive::untrack(|| !s.has_unsaved_edits());
            if s.base_url.get_untracked().unwrap_or_default().is_empty() && !p.base_url.is_empty() {
                s.base_url.set(p.base_url.clone());
            }
            let def = p.default_model.trim();
            if s.model.get_untracked().unwrap_or_default().is_empty()
                && !def.is_empty()
                && def != "default"
            {
                s.model.set(def.to_string());
            }
            if was_clean {
                remedy_ui::reactive::untrack(|| s.mark_applied());
            }
        }
        s.discover_models();
    });
    form::block(ui, s, "provider", move |ui, s| {
        let providers = bits::rebuild_on(
            ui,
            move || {
                let _ = (s.catalog.get(), s.enabled_providers.get(), s.all_providers.get(), s.provider.get());
            },
            move |ui| provider_select(ui, s),
        );
        let models = bits::rebuild_on(
            ui,
            move || {
                let _ = (s.models.get(), s.hidden_models.get(), s.enabled_models.get(), s.provider.get(), s.model.get());
            },
            move |ui| model_select(ui, s),
        );
        let custom = bits::field(ui, tx("settings-custom-endpoint-name"), s.custom_name, "LM Studio");
        let custom = bits::visible_when(custom, move || s.provider.get() == logic::CUSTOM_PROVIDER);
        let xai = xai_block(ui, s);
        let xai = bits::visible_when(xai, move || form_has_oauth(s));
        let base = bits::field(ui, tx("settings-base-url"), s.base_url, "https://api.example/v1");
        let base = bits::visible_when(base, move || form_shows_base_url(s));
        let base_hint = form::hint(
            ui,
            tx("settings-the-catalog-fills-this-with-this"),
        );
        let base_hint = bits::visible_when(base_hint, move || form_shows_base_url(s));
        let check_ollama = form::action(ui, tx("settings-check-ollama"), "quiet", move || {
            bits::ask(s, "GET", "providers/ollama/detect", None, tx("settings-ollama-check-finished"));
        });
        let check_ollama = bits::visible_when(check_ollama, move || s.provider.get() == "ollama");
        let save_custom = form::action(ui, tx("settings-save-custom-endpoint"), "quiet", move || {
            if s.preview { return; }
            let body = json!({ "name": s.custom_name.get(), "base_url": s.base_url.get() });
            super::http::request(s, "POST", "providers/custom".into(), Some(body), move |out| {
                if out.is_ok() { s.load_catalog(); }
                s.report(out, tx("settings-custom-endpoint-saved-the-api-key"));
            });
        });
        let save_custom = bits::visible_when(save_custom, move || {
            s.provider.get() == logic::CUSTOM_PROVIDER
        });
        let sleev_warn = form::notice(
            ui,
            "warn",
            tx("settings-gateway-host-is-not-on-this"),
        );
        let sleev_warn = bits::visible_when(sleev_warn, move || logic::sleev_remote_blocked(&s.sleev_url.get(), s.sleev_allow_remote.get()));
        form::stack(ui)
            .child(providers)
            .child(custom)
            .child(base)
            .child(base_hint)
            .child(models)
            .child(bits::field(ui, tx("status-model"), s.model, tx("settings-model-id")))
            .child(w::text(ui, move || s.discovery.get()).variant("small"))
            .child(form::label(ui, tx("settings-api-key")))
            .child(form::secret_line(ui, tx("settings-api-key")))
            .child(form::hint(ui, move || -> String {
                if form_has_oauth(s) {
                    if s.api_key_set.get() {
                        tx("settings-a-key-is-saved-leave-the").into()
                    } else {
                        tx("settings-sign-in-with-xai-or-enter").into()
                    }
                } else if s.api_key_set.get() {
                    tx("settings-a-key-is-saved-leave-the-2").into()
                } else {
                    tx("settings-no-key-saved-yet").into()
                }
            }))
            .child(xai)
            .child(form::action(ui, tx("settings-test-connection"), "quiet", move || {
                bits::ask(
                    s,
                    "POST",
                    "providers/probe",
                    Some(json!({ "provider": s.provider.get(), "base_url": s.base_url.get() })),
                    tx("settings-connection-looks-good"),
                );
            }))
            .child(check_ollama)
            .child(save_custom)
            .child(form::flow(
                ui,
                tx("settings-token-savings"),
                tx("settings-optional-local-compression-gateway"),
                false,
                move |ui| {
                    form::stack(ui)
                        .child(form::toggle(ui, tx("settings-use-sleev"), tx("settings-route-chat-through-a-local-sleev"), s.sleev_enabled))
                        .child(bits::field(ui, tx("settings-sleev-gateway-url"), s.sleev_url, "http://127.0.0.1:17321"))
                        .child(form::toggle(
                            ui,
                            tx("settings-allow-a-remote-gateway"),
                            tx("settings-required-when-the-url-is-not"),
                            s.sleev_allow_remote,
                        ))
                        .child(sleev_warn.clone())
                        .child(form::action(ui, tx("settings-sleev-docs"), "quiet", || bits::open_http("https://sleev.ai/docs/quickstart")))
                },
            ))
    })
}

fn provider_select(ui: &Ui, s: Settings) -> El {
    let catalog = s.catalog.get();
    if catalog.is_empty() {
        return form::hint(ui, tx("settings-loading-providers"));
    }
    let pairs: Vec<(String, String)> = catalog.into_iter().filter(|p| provider_enabled(s, &p.id)).map(|p| (p.id, p.name)).collect();
    if pairs.is_empty() { return form::hint(ui, tx("settings-no-visible-providers")); }
    visibility_picker(ui, tx("usage-col-provider"), pairs, s.provider)
}

// Filtering the current selection must not silently change the active model
// or provider. The placeholder does not write back to the settings draft.
fn visibility_picker(ui: &Ui, title: String, mut pairs: Vec<(String, String)>, value: Signal<String>) -> El {
    let current = value.get();
    let initial = if pairs.iter().any(|(id, _)| id == &current) {
        current
    } else {
        pairs.insert(0, (String::new(), tx("settings-select-visible")));
        String::new()
    };
    let choice = Signal::new(initial);
    Effect::new(move || {
        let id = choice.get();
        if !id.is_empty() {
            value.set_if_changed(id);
        }
    });
    bits::picker(ui, title, &pairs, choice)
}

fn model_select(ui: &Ui, s: Settings) -> El {
    let pid = s.provider.get();
    let hidden = s.hidden_models.get();
    let removed = hidden[&pid].as_array();
    let enabled = s.enabled_models.get();
    let allowed = enabled[&pid].as_array().filter(|a| !a.is_empty());
    let pairs: Vec<_> = s.models.get().into_iter()
        .filter(|m| !removed.is_some_and(|a| a.iter().any(|v| v == m)))
        .filter(|m| allowed.is_none_or(|a| a.iter().any(|v| v == m)))
        .map(|m| (m.clone(), m)).collect();
    let mut col = form::stack(ui);
    if pairs.is_empty() {
        col = col.child(form::hint(ui, tx("settings-no-discovered-models-yet-type-an")));
    } else {
        let choices = pairs.clone();
        let remove = form::action(ui, tx("settings-hide-model"), "quiet", move || hide_model(s));
        col = col.child(visibility_picker(ui, tx("settings-discovered-models"), pairs, s.model))
            .child(bits::visible_when(remove, move || choices.iter().any(|(id, _)| id == &s.model.get())));
    }
    if removed.is_some_and(|a| !a.is_empty()) {
        col = col.child(form::action(ui, tx("settings-restore-models"), "quiet", move || {
            let mut hidden = s.hidden_models.get();
            if let Some(map) = hidden.as_object_mut() {
                map.remove(&pid);
                s.hidden_models.set(hidden);
            }
        }));
    }
    col
}

fn hide_model(s: Settings) {
    let model = s.model.get();
    let pid = s.provider.get();
    if model.is_empty() || pid.is_empty() { return; }
    let mut hidden = s.hidden_models.get();
    let mut ids = hidden[&pid].as_array().cloned().unwrap_or_default();
    if ids.iter().any(|v| v == &model) { return; }
    ids.push(json!(model));
    hidden[&pid] = Value::Array(ids);
    // Choosing a row just to hide it should not make it the new default.
    if pid == s.loaded_provider.get() {
        s.model.set_if_changed(s.loaded_model.get());
    } else {
        s.model.set(String::new());
    }
    s.hidden_models.set(hidden);
}

fn xai_block(ui: &Ui, s: Settings) -> El {
    let code = Signal::new(String::new());
    let url = Signal::new(String::new());
    let session = Signal::new(String::new());
    let line = w::text(ui, move || {
        let x = s.xai.get();
        let connected = x.get("connected").and_then(|v| v.as_bool()).unwrap_or(false);
        let method = bits::str_of(&x, "auth_method");
        if connected {
            txf("settings-xai-connected", &[("method", method.to_string().into())])
        } else if method.is_empty() {
            tx("settings-xai-is-not-connected").into()
        } else {
            txf("settings-xai-status", &[("method", method.to_string().into())])
        }
    })
    .variant("small");
    let shown = w::text(ui, move || {
        let c = code.get();
        if c.is_empty() { String::new() } else { txf("settings-code", &[("c", c.to_string().into())]) }
    })
    .variant("strong");
    form::stack(ui)
        .child(form::label(ui, tx("settings-xai-sign-in")))
        .child(line)
        .child(shown)
        .child(form::action(ui, tx("settings-sign-in-with-xai"), "primary", move || {
            if s.preview {
                s.banner.set(tx("settings-not-available-in-this-preview").into());
                return;
            }
            super::http::request(s, "POST", "auth/xai/login".into(), Some(json!({})), move |out| match out {
                Ok(v) => {
                    code.set(state::jstr(&v, "user_code", ""));
                    let link = state::jstr(&v, "verification_uri_complete", "");
                    let link = if link.is_empty() { state::jstr(&v, "verification_uri", "") } else { link };
                    url.set(link.clone());
                    session.set(state::jstr(&v, "session_id", ""));
                    s.xai.set(v);
                    if !link.is_empty() {
                        bits::open_in_browser_rail(&link);
                    }
                    s.banner.set(tx("settings-enter-the-code-in-the-browser").into());
                }
                Err(e) => s.banner.set(e),
            });
        }))
        .child(form::action(ui, tx("settings-check-sign-in"), "quiet", move || {
            let id = session.get();
            if id.is_empty() {
                bits::ask(s, "GET", "auth/xai", None, tx("settings-xai-status-refreshed"));
                return;
            }
            let path = format!("auth/xai/login/status?session_id={id}");
            if s.preview {
                s.banner.set(tx("settings-not-available-in-this-preview").into());
                return;
            }
            super::http::request(s, "GET", path, None, move |out| match out {
                Ok(v) => {
                    if let Some(c) = v.get("credentials") {
                        s.xai.set(c.clone());
                    }
                    let status = v.get("session").map(|sess| bits::str_of(sess, "status")).unwrap_or_default();
                    s.banner.set(if status.is_empty() { tx("settings-sign-in-status-updated").into() } else { txf("settings-sign-in", &[("status", status.to_string().into())]) });
                }
                Err(e) => s.banner.set(e),
            });
        }))
        .child(form::action(ui, tx("settings-open-verification-page"), "quiet", move || {
            let link = url.get();
            if link.is_empty() {
                s.banner.set(tx("settings-start-sign-in-first").into());
            } else {
                bits::open_in_browser_rail(&link);
            }
        }))
        .child(form::action(ui, tx("settings-save-api-key-to-xai"), "quiet", move || {
            let key = super::state::take_api_key();
            if key.is_empty() {
                s.banner.set(tx("settings-enter-an-api-key-first-if").into());
                return;
            }
            bits::ask(s, "POST", "auth/xai/apikey", Some(json!({ "api_key": key })), tx("settings-xai-api-key-saved"));
        }))
        .child(form::action(ui, tx("settings-sign-out-of-xai"), "danger", move || {
            bits::ask(s, "DELETE", "auth/xai", None, tx("settings-signed-out-of-xai"));
        }))
}

fn catalog(ui: &Ui, s: Settings) -> El {
    let query = Signal::new(String::new());
    form::block(ui, s, "provider-catalog", move |ui, s| {
        form::flow(
                ui,
                tx("settings-provider-visibility"),
                tx("settings-choose-which-providers-and-models-appear"),
                false,
                move |ui| {
                    let list = bits::rebuild_on(ui, move || {
                        let _ = s.catalog.get();
                        let _ = (query.get(), s.phase.get());
                    }, move |ui| catalog_rows(ui, s, &query.get()));
                    form::stack(ui)
                        .child(form::hint(ui, tx("settings-provider-visibility-hint")))
                        .child(form::bound_line(ui, tx("settings-search-providers"), query, tx("settings-search-providers")))
                        .child(list)
                },
            )
    })
}

fn catalog_rows(ui: &Ui, s: Settings, query: &str) -> El {
    let q = query.trim().to_lowercase();
    let mut col = form::stack(ui);
    for p in s.catalog.get() {
        if !q.is_empty() && !p.id.to_lowercase().contains(&q) && !p.name.to_lowercase().contains(&q) {
            continue;
        }
        let id = p.id.clone();
        let on = Signal::new(provider_enabled(s, &id));
        let id_on = id.clone();
        Effect::new(move || {
            let want = on.get();
            if s.preview {
                return;
            }
            let cur = remedy_ui::reactive::untrack(|| provider_enabled(s, &id_on));
            if want == cur {
                return;
            }
            remedy_ui::reactive::untrack(|| set_provider_enabled(s, &id_on, want));
        });
        let allow = Signal::new(model_allow_text(s, &id));
        let id_allow = id.clone();
        Effect::new(move || {
            let text = allow.get();
            if s.preview {
                return;
            }
            if text == remedy_ui::reactive::untrack(|| model_allow_text(s, &id_allow)) {
                return;
            }
            remedy_ui::reactive::untrack(|| set_model_allow(s, &id_allow, &text));
        });
        let row = form::stack(ui)
            .child(form::toggle(ui, &p.name, tx("settings-blank-model-list-allows-every-model"), on))
            .child(form::bound_line(ui, txf("settings-models-for", &[("id", id.to_string().into())]), allow, tx("settings-blank-all-models")));
        col = col.child(row);
        if id.starts_with("custom-") {
            col = col.child(remove_endpoint(ui, s, id));
        }
    }
    col
}

fn remove_endpoint(ui: &Ui, s: Settings, id: String) -> El {
    let armed = Signal::new(false);
    let remove = form::action(ui, tx("settings-remove-endpoint"), "quiet", move || armed.set(true));
    let confirm = form::stack(ui)
        .child(form::hint(ui, tx("settings-remove-endpoint-warning")))
        .child(form::action(ui, tx("cancel"), "quiet", move || armed.set(false)))
        .child(form::action(ui, tx("settings-remove"), "danger", move || {
            armed.set(false);
            if s.preview { return; }
            if s.loaded_provider.get() == id || s.provider.get() == id {
                s.banner.set(tx("settings-endpoint-in-use"));
                return;
            }
            let pid = id.clone();
            super::http::request(s, "DELETE", format!("providers/custom/{pid}"), None, move |out| {
                if out.is_ok() {
                    s.enabled_providers.update(|ids| ids.retain(|p| p != &pid));
                    for field in [s.enabled_models, s.hidden_models] {
                        field.update(|v| {
                            if let Some(map) = v.as_object_mut() { map.remove(&pid); }
                        });
                    }
                    s.load_catalog();
                }
                s.report(out, tx("settings-endpoint-removed"));
            });
        }));
    form::stack(ui)
        .child(bits::visible_when(remove, move || !armed.get()))
        .child(bits::visible_when(confirm, move || armed.get()))
}

fn provider_enabled(s: Settings, id: &str) -> bool {
    s.all_providers.get() || s.enabled_providers.get().iter().any(|x| x == id)
}

fn set_provider_enabled(s: Settings, id: &str, on: bool) {
    let mut list = if s.all_providers.get() {
        s.catalog.get().into_iter().map(|p| p.id).collect()
    } else {
        s.enabled_providers.get()
    };
    if on {
        if !list.iter().any(|x| x == id) {
            list.push(id.to_string());
        }
    } else {
        list.retain(|x| x != id);
    }
    s.all_providers.set(false);
    s.enabled_providers.set(list);
    s.providers_touched.set(true);
}

fn model_allow_text(s: Settings, id: &str) -> String {
    s.enabled_models
        .get()
        .get(id)
        .and_then(|v| v.as_array())
        .map(|arr| arr.iter().filter_map(|x| x.as_str()).collect::<Vec<_>>().join(", "))
        .unwrap_or_default()
}

fn set_model_allow(s: Settings, id: &str, text: &str) {
    let mut models = s.enabled_models.get();
    if !models.is_object() {
        models = json!({});
    }
    let ids: Vec<String> = text.split(',').map(|p| p.trim().to_string()).filter(|p| !p.is_empty()).collect();
    if let Some(map) = models.as_object_mut() {
        if ids.is_empty() {
            map.remove(id);
        } else {
            map.insert(id.to_string(), json!(ids));
        }
    }
    s.enabled_models.set(models);
    s.providers_touched.set(true);
}

fn rmb(ui: &Ui, s: Settings) -> El {
    bits::when_open(s, "rmb");
    form::block(ui, s, "rmb", move |ui, s| {
        let status = w::text(ui, move || rmb_status(&s.rmb.get())).variant("small");
        follow_rmb_loading(ui, s);
        let files = bits::rebuild_on(
            ui,
            move || {
                let _ = s.rmb.get().get("discovered_ggufs").map(|v| v.to_string());
                let _ = s.rmb.get().get("model_path").map(|v| v.to_string());
            },
            move |ui| gguf_select(ui, s),
        );
        let pick = w::wrap(ui)
            .gap(form::gap(ui))
            .child(form::action(ui, tx("settings-browse-for-a-gguf"), "primary", move || browse_gguf(s)))
            .child(form::action(ui, tx("settings-open-models-folder"), "quiet", move || open_models_folder(s)));
        let path_row = form::stack(ui)
            .child(bits::field(ui, tx("settings-or-paste-a-gguf-path"), s.rmb_path, "C:\\models\\remedy.gguf"))
            .child(form::action(ui, tx("settings-use-this-path"), "quiet", move || {
                let path = s.rmb_path.get();
                if path.trim().is_empty() {
                    s.banner.set(tx("settings-paste-the-full-path-to-a").into());
                    return;
                }
                patch_rmb(s, json!({ "model_path": path }));
            }));
        resume_hf_poll(ui, s);
        let catalog = bits::rebuild_on(
            ui,
            move || {
                let _ = s.rmb_catalog.get().to_string();
                let _ = s.rmb.get().get("catalog").map(|v| v.to_string());
            },
            move |ui| catalog_select(ui, s),
        );
        let host_actions = w::wrap(ui).gap(form::gap(ui));
        let host_actions = host_actions
            .child({
                let u = ui.clone();
                form::action(ui, tx("settings-start-host"), "quiet", move || {
                    rmb_call(s, "rmb/start", json!({}), tx("settings-local-host-started"));
                    // Start answers when the model is loaded; show the loading meanwhile.
                    let _ = u.after(std::time::Duration::from_millis(800), move || refresh_rmb_status(s));
                })
            })
            .child(form::action(ui, tx("settings-stop-host"), "danger", move || rmb_call(s, "rmb/stop", json!({}), tx("settings-local-host-stopping"))))
            .child(form::action(ui, tx("settings-use-for-chat"), "primary", move || {
                rmb_call(s, "rmb/use", json!({}), tx("settings-chat-now-uses-the-local-model"));
            }))
            .child(form::action(ui, tx("settings-refresh-list"), "quiet", move || {
                if s.preview {
                    s.banner.set(tx("settings-not-available-in-this-preview").into());
                    return;
                }
                s.refresh_rmb();
            }));
        form::stack(ui)
            .child(status)
            .child(files)
            .child(pick)
            .child(path_row)
            .child(catalog)
            .child(host_actions)
            .child(form::flow(
                ui, tx("settings-install-or-download-a-model"), tx("settings-install-llama-cpp-choose-a-gguf"),
                true, move |ui| rmb_downloads(ui, s),
            ))
            .child(form::flow(
                ui, tx("settings-engine-tuning"), tx("settings-adjust-the-profile-thinking-context-and"),
                true, move |ui| rmb_engine(ui, s),
            ))
    })
}

fn rmb_downloads(ui: &Ui, s: Settings) -> El {
    let hf_repos = bits::rebuild_on(
        ui,
        move || {
            let _ = s.hf_hits.get().to_string();
        },
        move |ui| hf_repo_select(ui, s),
    );
    let hf_files = bits::rebuild_on(
        ui,
        move || {
            let _ = s.hf_files.get().to_string();
        },
        move |ui| hf_file_select(ui, s),
    );
    let feedback = form::hint(ui, move || s.banner.get());
    form::stack(ui)
        .child(bits::visible_when(feedback, move || !s.banner.get().trim().is_empty()))
        .child(form::label(ui, tx("settings-runtime")))
        .child(form::action(ui, tx("settings-install-llama-cpp-cpu"), "quiet", move || {
            bits::ask(s, "POST", "vision/reinstall-runtime", Some(json!({ "prefer_cuda": false })), tx("settings-llama-cpp-download-started"));
        }))
        .child(form::action(ui, tx("settings-install-llama-cpp-gpu"), "quiet", move || {
            bits::ask(s, "POST", "vision/reinstall-runtime", Some(json!({ "prefer_cuda": true })), tx("settings-llama-cpp-download-started"));
        }))
        .child(form::label(ui, tx("settings-hugging-face")))
        .child(form::action(ui, tx("settings-browse-hugging-face-ggufs"), "quiet", || {
            bits::open_http("https://huggingface.co/models?library=gguf");
        }))
        .child(form::action(ui, tx("settings-open-qwen3-5-2b-model-page"), "quiet", || {
            bits::open_http("https://huggingface.co/unsloth/Qwen3.5-2B-GGUF");
        }))
        .child({
            let u = ui.clone();
            form::action(ui, tx("settings-download-qwen3-5-2b-q6-k"), "quiet", move || {
                start_pull(&u, s, json!({
                    "repo": "unsloth/Qwen3.5-2B-GGUF", "filename": "Qwen3.5-2B-Q6_K.gguf",
                }));
            })
        })
        .child(bits::field(ui, tx("settings-hugging-face-search"), s.hf_query, tx("settings-repo-model-name-or-file-link")))
        .child(form::action(ui, tx("settings-search"), "quiet", move || {
            let query = s.hf_query.get();
            if s.preview {
                s.banner.set(tx("settings-not-available-in-this-preview").into());
                return;
            }
            super::http::request(s, "POST", "rmb/hf/search".into(), Some(json!({ "query": query })), move |out| match out {
                Ok(v) => apply_hf_search(s, v),
                Err(e) => s.banner.set(e),
            });
        }))
        .child(hf_repos)
        .child(hf_files)
        .child({
            let u = ui.clone();
            form::action(ui, tx("settings-download-selected-gguf"), "primary", move || pull_selected_hf(&u, s))
        })
        .child(bits::visible_when(
            w::text(ui, move || s.hf_progress.get()).variant("small"),
            move || !s.hf_progress.get().is_empty(),
        ))
        .child(bits::visible_when(
            form::action(ui, tx("settings-cancel-download"), "danger", move || {
                bits::ask(s, "POST", "rmb/hf/cancel", Some(json!({})), tx("settings-download-cancelled"));
            }),
            move || s.hf_polling.get(),
        ))
}

/// Starts a Hugging Face pull and follows it until it ends.
fn start_pull(ui: &Ui, s: Settings, body: Value) {
    if s.preview {
        s.banner.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    let u = ui.clone();
    super::http::request(s, "POST", "rmb/hf/pull".into(), Some(body), move |out| {
        let ok = out.is_ok();
        s.report(out, tx("settings-download-started"));
        if ok {
            s.hf_progress.set(tx("settings-starting-download").into());
        }
    });
    // The poll starts at once instead of after the POST answers; a refused pull
    // ends it on the first tick. A new chain replaces any older one.
    s.hf_polling.set(true);
    s.hf_poll_gen.update(|g| *g += 1);
    hf_tick(u, s, s.hf_poll_gen.get());
}

/// On opening the section, pick up a download that is already running.
fn resume_hf_poll(ui: &Ui, s: Settings) {
    if s.preview || s.hf_polling.get() {
        return;
    }
    s.hf_polling.set(true);
    s.hf_poll_gen.update(|g| *g += 1);
    hf_tick(ui.clone(), s, s.hf_poll_gen.get());
}

fn hf_tick(ui: Ui, s: Settings, chain: u64) {
    let u = ui.clone();
    let _ = ui.after(std::time::Duration::from_millis(1500), move || {
        if !s.hf_polling.get() || s.hf_poll_gen.get() != chain {
            return; // stopped, or a newer poll took over
        }
        super::http::request(s, "GET", "rmb/hf/progress".into(), None, move |out| {
            let p = match out {
                Ok(v) => v.get("progress").cloned().unwrap_or(Value::Null),
                Err(e) => {
                    s.hf_polling.set(false);
                    s.hf_progress.set(txf("settings-download-status-unavailable", &[("e", e.to_string().into())]));
                    return;
                }
            };
            let phase = bits::str_of(&p, "phase");
            s.hf_progress.set(logic::hf_progress_line(&p));
            if phase != "downloading" && phase != "loading" {
                s.hf_polling.set(false);
                if phase == "done" {
                    s.refresh_rmb();
                }
            }
        });
        hf_tick(u, s, chain);
    });
}

fn browse_gguf(s: Settings) {
    let Some(app) = super::prefs::host() else {
        s.banner.set(tx("settings-file-picker-is-not-available-in").into());
        return;
    };
    let mut dialog = remedy_ui::host::FileDialog::default();
    dialog.title = tx("settings-choose-a-gguf-model").into();
    dialog.filters = vec![(tx("settings-gguf-model").into(), vec!["gguf".into()])];
    let current = bits::str_of(&s.rmb.get(), "model_path");
    dialog.directory = std::path::Path::new(&current).parent().filter(|p| p.is_dir()).map(|p| p.to_path_buf());
    app.file_dialog(crate::prefs::main_window().as_ref(), dialog, move |paths| {
        if let Some(path) = paths.into_iter().next() {
            let path = path.display().to_string();
            s.rmb_path.set(path.clone());
            patch_rmb(s, json!({ "model_path": path }));
        }
    });
}

fn open_models_folder(s: Settings) {
    let dir = crate::runtime::remedy_home().join("rmb").join("models");
    let _ = std::fs::create_dir_all(&dir);
    if !crate::prefs::reveal(&dir) {
        s.banner.set(txf("settings-models-folder", &[("v0", dir.display().to_string().into())]));
    }
}

/// While the host is starting or loading a model, look again every 2 s, so the
/// status line moves to Ready (or the reason it failed) by itself. Each new
/// status schedules at most one look; the chain ends once it settles.
fn follow_rmb_loading(ui: &Ui, s: Settings) {
    let u = ui.clone();
    Effect::new(move || {
        let v = s.rmb.get();
        let busy = ["starting", "loading"].iter().any(|k| v.get(*k).and_then(Value::as_bool).unwrap_or(false));
        // One look at a time, however often the status changes meanwhile.
        if busy && !s.preview && !s.rmb_follow_pending.get_untracked().unwrap_or(false) {
            s.rmb_follow_pending.set(true);
            let _ = u.after(std::time::Duration::from_secs(2), move || {
                s.rmb_follow_pending.set(false);
                refresh_rmb_status(s);
            });
        }
    });
}

fn refresh_rmb_status(s: Settings) {
    if s.preview {
        return;
    }
    super::http::request(s, "GET", "rmb/status".into(), None, move |out| {
        if let Ok(v) = out {
            s.rmb.set(v);
        }
    });
}

/// Posts to the local host, then reloads its status so the section shows the result.
fn rmb_call(s: Settings, path: &str, body: Value, ok: impl AsRef<str>) {
    if s.preview {
        s.banner.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    let ok = ok.as_ref().to_string();
    super::http::request(s, "POST", path.to_string(), Some(body), move |out| {
        s.report(out, &ok);
        s.refresh_rmb();
    });
}

fn rmb_engine(ui: &Ui, s: Settings) -> El {
    let profile = Signal::new(rmb_profile(&s.rmb.get()));
    let thinking = Signal::new(rmb_thinking(&s.rmb.get()));
    // Follow the host's value only while the owner has not changed it here: a
    // status refresh must never undo an unsaved choice.
    let mut last_server = (profile.get(), thinking.get());
    Effect::new(move || {
        let v = s.rmb.get();
        let now = (rmb_profile(&v), rmb_thinking(&v));
        if profile.get() == last_server.0 {
            profile.set_if_changed(now.0.clone());
        }
        if thinking.get() == last_server.1 {
            thinking.set_if_changed(now.1.clone());
        }
        last_server = now;
    });
    let mut col = form::stack(ui)
        .child(form::hint(ui, tx("settings-change-what-you-need-then-apply")))
        .child(bits::choice(
            ui,
            tx("settings-profile"),
            &[("autofit", tx("settings-autofit")), ("agent", tx("settings-agent")), ("turbo", tx("settings-turbo")), ("quality", tx("settings-quality"))],
            profile,
        ))
        .child(bits::choice(ui, tx("work-thinking"), &[("on", tx("settings-on")), ("off", tx("settings-off"))], thinking))
        .child(form::label(ui, tx("settings-engine")));
    let mut reads: Vec<KnobRead> = Vec::new();
    for knob in logic::RMB_KNOBS {
        let (el, read) = knob_row(ui, s, *knob);
        col = col.child(el);
        reads.push(read);
    }
    let apply = move || {
        // "Changed" means different from what the host has now, not from what
        // it had when this opened: an earlier Apply moved that.
        let server = s.rmb.get();
        let mut patch = json!({});
        if profile.get() != rmb_profile(&server) {
            patch["profile"] = json!(profile.get());
        }
        if thinking.get() != rmb_thinking(&server) {
            patch["thinking"] = json!(thinking.get());
        }
        for read in &reads {
            if let Some((k, v)) = read() {
                patch[k] = v;
            }
        }
        if patch.as_object().map_or(true, |m| m.is_empty()) {
            s.banner.set(tx("settings-nothing-changed").into());
            return;
        }
        patch_rmb(s, patch);
    };
    col.child(form::action(ui, tx("settings-apply-engine-settings"), "primary", apply))
}

fn catalog_select(ui: &Ui, s: Settings) -> El {
    let models = logic::rmb_catalog_models(&s.rmb_catalog.get(), &s.rmb.get());
    if models.is_empty() {
        return form::stack(ui);
    }
    let current = bits::str_of(&s.rmb.get(), "model_id");
    let default = bits::str_of(&s.rmb_catalog.get(), "default_model_id");
    let start = if !current.is_empty() {
        current
    } else if !default.is_empty() {
        default
    } else {
        bits::str_of(&models[0], "id")
    };
    let selected = Signal::new(start);
    let pairs: Vec<(String, String)> = models
        .iter()
        .map(|m| {
            let id = bits::str_of(m, "id");
            (id.clone(), logic::rmb_catalog_label(m))
        })
        .filter(|(id, _)| !id.is_empty())
        .collect();
    if pairs.is_empty() {
        return form::stack(ui);
    }
    form::stack(ui)
        .child(bits::picker(ui, tx("settings-catalog-shortcut"), &pairs, selected))
        .child(form::action(ui, tx("settings-use-catalog-model"), "primary", move || {
            let id = selected.get();
            if id.trim().is_empty() {
                s.banner.set(tx("settings-pick-a-catalog-model-first").into());
                return;
            }
            patch_rmb(s, logic::rmb_catalog_patch(&id));
        }))
}

fn hf_repo_select(ui: &Ui, s: Settings) -> El {
    let rows = s.hf_hits.get().as_array().cloned().unwrap_or_default();
    if rows.is_empty() {
        return w::text(ui, move || hf_line(&s.hf_hits.get())).variant("small");
    }
    let pairs: Vec<(String, String)> = rows
        .iter()
        .map(|row| {
            let id = bits::str_of(row, "id");
            (id.clone(), logic::hf_repo_label(row))
        })
        .filter(|(id, _)| !id.is_empty())
        .collect();
    if pairs.is_empty() {
        return w::text(ui, tx("settings-no-matching-repos")).variant("small");
    }
    form::stack(ui)
        .child(bits::picker(ui, tx("settings-hugging-face-repo"), &pairs, s.hf_repo))
        .child(form::action(ui, tx("settings-list-files"), "quiet", move || list_hf_files(s, s.hf_repo.get())))
}

fn hf_file_select(ui: &Ui, s: Settings) -> El {
    let rows = s.hf_files.get().as_array().cloned().unwrap_or_default();
    if rows.is_empty() {
        return form::stack(ui);
    }
    let pairs: Vec<(String, String)> = rows
        .iter()
        .map(|row| {
            let path = logic::hf_file_path(row);
            (path.clone(), logic::hf_file_label(row))
        })
        .filter(|(path, _)| !path.is_empty())
        .collect();
    if pairs.is_empty() {
        return form::stack(ui);
    }
    form::stack(ui).child(bits::picker(ui, tx("settings-gguf-file"), &pairs, s.hf_file))
}

fn apply_hf_search(s: Settings, v: Value) {
    s.hf_hits.set(v.get("repos").cloned().unwrap_or(json!([])));
    s.hf_files.set(json!([]));
    s.hf_repo.set(String::new());
    s.hf_file.set(String::new());
    let files = v.get("files").cloned().unwrap_or(json!([]));
    let repos = s.hf_hits.get();
    let repo_rows = repos.as_array().cloned().unwrap_or_default();
    if files.as_array().map(|rows| !rows.is_empty()).unwrap_or(false) {
        s.hf_files.set(files.clone());
        if let Some(repo) = v.get("hint").and_then(|h| h.get("repo")).and_then(|r| r.as_str()) {
            s.hf_repo.set(repo.to_string());
        } else if let Some(only) = repo_rows.first() {
            s.hf_repo.set(bits::str_of(only, "id"));
        }
        if let Some(f) = logic::recommended_hf_file(&files) {
            s.hf_file.set(logic::hf_file_path(&f));
        }
        s.report(Ok(v), tx("settings-search-finished"));
        return;
    }
    if repo_rows.len() == 1 {
        let repo = bits::str_of(&repo_rows[0], "id");
        s.hf_repo.set(repo.clone());
        list_hf_files(s, repo);
        return;
    }
    if repo_rows.is_empty() {
        let msg = v.get("error").and_then(|e| e.as_str()).map(str::to_string).unwrap_or_else(|| tx("settings-no-gguf-repos-matched"));
        s.report(Ok(v), &msg);
        return;
    }
    s.report(Ok(v), tx("settings-search-finished"));
}

fn list_hf_files(s: Settings, repo: String) {
    if s.preview {
        s.banner.set(tx("settings-not-available-in-this-preview").into());
        return;
    }
    if repo.trim().is_empty() {
        s.banner.set(tx("settings-pick-a-hugging-face-repo-first").into());
        return;
    }
    s.hf_repo.set(repo.clone());
    super::http::request(s, "POST", "rmb/hf/files".into(), Some(json!({ "repo": repo })), move |out| match out {
        Ok(v) => {
            let files = v.get("files").cloned().unwrap_or(json!([]));
            s.hf_files.set(files.clone());
            if let Some(f) = logic::recommended_hf_file(&files) {
                s.hf_file.set(logic::hf_file_path(&f));
            } else {
                s.hf_file.set(String::new());
            }
            let n = files.as_array().map(|a| a.len()).unwrap_or(0);
            let ok = if n == 0 {
                v.get("error")
                    .and_then(|e| e.as_str())
                    .map(str::to_string)
                    .unwrap_or_else(|| tx("settings-no-gguf-files-in-this-repo"))
            } else {
                txf("settings-gguf-files-in-repo", &[("count", n.into()), ("repo", repo.to_string().into())])
            };
            s.report(Ok(v), &ok);
        }
        Err(e) => s.banner.set(e),
    });
}

fn pull_selected_hf(ui: &Ui, s: Settings) {
    let repo = s.hf_repo.get();
    let filename = s.hf_file.get();
    if repo.trim().is_empty() || filename.trim().is_empty() {
        s.banner.set(tx("settings-pick-a-hugging-face-repo-and").into());
        return;
    }
    let mut body = json!({ "repo": repo, "filename": filename });
    if let Some(file) = s.hf_files.get().as_array().and_then(|rows| {
        rows.iter().find(|f| logic::hf_file_path(f) == filename).cloned()
    }) {
        if let Some(url) = file.get("url").and_then(|u| u.as_str()).filter(|u| !u.is_empty()) {
            body["url"] = json!(url);
        }
        if let Some(size) = file.get("size") {
            body["expected_size"] = size.clone();
        }
    }
    start_pull(ui, s, body);
}

fn rmb_status(v: &Value) -> String {
    if v.is_null() {
        return tx("settings-local-model-status-loads-when-this").into();
    }
    if v.get("runtime_present").and_then(Value::as_bool) == Some(false) {
        return tx("settings-install-llama-cpp-to-start-a").into();
    }
    if v.get("model_present").and_then(Value::as_bool) == Some(false) {
        return tx("settings-llama-cpp-installed-choose-a-gguf").into();
    }
    let flag = |k: &str| v.get(k).and_then(Value::as_bool).unwrap_or(false);
    let state = if flag("ready") {
        tx("browser-ready")
    } else if flag("loading") {
        tx("settings-loading-model")
    } else if flag("starting") {
        tx("settings-starting")
    } else if flag("running") {
        tx("settings-host-running")
    } else if flag("user_stopped") {
        tx("life-task-blocked")
    } else {
        tx("settings-host-stopped")
    };
    let path = bits::str_of(v, "model_path");
    let model = if path.is_empty() { bits::str_of(v, "model_id") } else { file_name(&path).to_string() };
    let profile = bits::str_of(v, "profile");
    let ctx = v.get("ctx_size").and_then(|n| n.as_i64()).unwrap_or(0);
    let mut line = txf("settings-tok", &[("state", state.to_string().into()), ("model", if model.is_empty() { tx("settings-no-model") } else { model.clone() }.into()), ("ctx", ctx.to_string().into()), ("profile", if profile.is_empty() { "autofit".to_string() } else { profile.clone() }.into())]);
    let hint = bits::str_of(v, "not_ready_hint");
    if !flag("ready") && !hint.is_empty() {
        line.push_str("\n");
        line.push_str(&hint);
    }
    line
}

fn rmb_profile(v: &Value) -> String {
    let p = bits::str_of(v, "profile");
    if p.is_empty() { "autofit".into() } else { p }
}

fn rmb_thinking(v: &Value) -> String {
    let raw = v.get("engine").and_then(|e| e.get("thinking")).and_then(|t| t.as_str()).unwrap_or("on");
    if raw == "off" { "off".into() } else { "on".into() }
}

fn gguf_select(ui: &Ui, s: Settings) -> El {
    let rows = s.rmb.get().get("discovered_ggufs").and_then(|v| v.as_array()).cloned().unwrap_or_default();
    let current = bits::str_of(&s.rmb.get(), "model_path");
    let mut col = form::stack(ui).child(form::label(ui, tx("settings-model-file")));
    if !current.is_empty() {
        col = col.child(form::hint(ui, txf("settings-in-use", &[("current", current.to_string().into())])));
    }
    if rows.is_empty() {
        return col.child(form::hint(ui, tx("settings-no-gguf-files-in-the-remedy")));
    }
    for row in rows {
        let path = if let Some(text) = row.as_str() {
            text.to_string()
        } else {
            bits::str_of(&row, "path")
        };
        if path.is_empty() {
            continue;
        }
        let name = row.as_str().map(|p| file_name(p).to_string()).unwrap_or_else(|| {
            let name = bits::str_of(&row, "name");
            if name.is_empty() { file_name(&path).to_string() } else { name }
        });
        let mut label = logic::gguf_label(&name, row.get("size_gb").and_then(Value::as_f64), same_path(&path, &current));
        if bits::str_of(&row, "folder") == "downloads" {
            label.push_str(&format!(" · {}", tx("settings-downloads")));
        }
        let in_use = same_path(&path, &current);
        let path_btn = path.clone();
        col = col.child(form::action(ui, label, if in_use { "primary" } else { "quiet" }, move || {
            patch_rmb(s, json!({ "model_path": path_btn, "enabled": true }));
        }));
    }
    col
}

fn file_name(path: &str) -> &str {
    path.rsplit(['/', '\\']).next().unwrap_or(path)
}

/// Windows paths compare without case and either slash.
fn same_path(a: &str, b: &str) -> bool {
    !a.is_empty() && a.replace('\\', "/").eq_ignore_ascii_case(&b.replace('\\', "/"))
}

fn patch_rmb(s: Settings, extra: Value) {
    let mut body = json!({ "enabled": true });
    if let (Some(dst), Some(src)) = (body.as_object_mut(), extra.as_object()) {
        for (k, v) in src {
            dst.insert(k.clone(), v.clone());
        }
    }
    rmb_call(s, "rmb/settings", body, tx("settings-local-model-settings-applied"));
}

type KnobRead = Box<dyn Fn() -> Option<(&'static str, Value)>>;

/// A knob's control, and a reader that yields its value only once changed.
fn knob_row(ui: &Ui, s: Settings, knob: Knob) -> (El, KnobRead) {
    let key = knob.key;
    // Each reader compares with the host's value at Apply time, so a second
    // Apply after changing a knob back still sends it.
    if knob.kind == "bool" {
        let on = Signal::new(engine_bool(&s.rmb.get(), key));
        let read: KnobRead = Box::new(move || (on.get() != engine_bool(&s.rmb.get(), key)).then(|| (key, json!(on.get()))));
        return (form::toggle(ui, tx_or(knob.label), "", on), read);
    }
    if knob.kind == "text" || logic::knob_wants_field(&knob) {
        let text = Signal::new(engine_text(&s.rmb.get(), key));
        let read: KnobRead = Box::new(move || {
            let now = text.get();
            if now.trim() == engine_text(&s.rmb.get(), key).trim() {
                return None;
            }
            if knob.kind == "text" {
                return Some((key, json!(now)));
            }
            let n = logic::clamp_knob(&knob, now.trim().parse::<f64>().ok()?);
            Some((key, if knob.kind == "int" { json!(n as i64) } else { json!(n) }))
        });
        return (bits::field(ui, tx_or(knob.label), text, ""), read);
    }
    let value = Signal::new(engine_num(&s.rmb.get(), key, knob.min));
    let read: KnobRead = Box::new(move || {
        let n = logic::clamp_knob(&knob, value.get());
        let server = logic::clamp_knob(&knob, engine_num(&s.rmb.get(), key, knob.min));
        (n != server).then(|| (key, if knob.kind == "int" { json!(n as i64) } else { json!(n) }))
    });
    let el = form::stack(ui)
        .child(w::text(ui, move || {
            let n = logic::clamp_knob(&knob, value.get());
            if knob.kind == "int" { format!("{} · {}", tx_or(knob.label), n as i64) } else { format!("{} · {n:.2}", tx_or(knob.label)) }
        }))
        .child(w::slider(ui, tx_or(knob.label), value, knob.min, knob.max, knob.step));
    (el, read)
}

fn engine_bool(v: &Value, key: &str) -> bool {
    v.get("engine").and_then(|e| e.get(key)).and_then(|x| x.as_bool()).unwrap_or(false)
}

fn engine_text(v: &Value, key: &str) -> String {
    v.get("engine").and_then(|e| e.get(key)).map(|x| x.as_str().map(|s| s.to_string()).unwrap_or_else(|| x.to_string())).unwrap_or_default()
}

fn engine_num(v: &Value, key: &str, default: f64) -> f64 {
    v.get("engine").and_then(|e| e.get(key)).and_then(|x| x.as_f64()).unwrap_or(default)
}

fn hf_line(v: &Value) -> String {
    let Some(rows) = v.as_array() else {
        return tx("settings-no-hugging-face-results-yet").into();
    };
    if rows.is_empty() {
        return tx("settings-no-matching-repos").into();
    }
    rows.iter().take(5).map(|row| bits::str_of(row, "id")).filter(|id| !id.is_empty()).collect::<Vec<_>>().join("\n")
}

fn vision(ui: &Ui, s: Settings) -> El {
    bits::when_open(s, "vision");
    let mut arm_enabled = false;
    Effect::new(move || {
        let on = s.vision_enabled.get();
        if !arm_enabled {
            arm_enabled = true;
            return;
        }
        if s.preview {
            return;
        }
        s.put_patch(json!({ "vision_enabled": on }));
    });
    form::block(ui, s, "vision", move |ui, s| {
        let status = w::text(ui, move || {
            let info = s.vision.get();
            match info.pointer("/model/name").and_then(Value::as_str) {
                Some(name) => txf("settings-rmb-image-descriptions-available", &[("name", name.to_string().into())]),
                None => tx("settings-connect-an-rmb-model-with-an").into(),
            }
        }).variant("small");
        form::stack(ui)
            .child(form::hint(ui, tx("settings-remedy-reads-text-from-the-source")))
            .child(status)
            .child(form::toggle(ui, tx("settings-enable-rmb-image-descriptions"), tx("settings-uses-the-image-projector-of-the"), s.vision_enabled))
    })
}

fn harness(ui: &Ui, s: Settings) -> El {
    Effect::new(move || {
        let min = s.harness_min.get();
        let max = s.harness_max.get_untracked().unwrap_or(0.92);
        if let Some(next) = logic::couple_harness_min(min, max) {
            s.harness_max.set_if_changed(next);
        }
    });
    Effect::new(move || {
        let max = s.harness_max.get();
        let min = s.harness_min.get_untracked().unwrap_or(0.75);
        if let Some(next) = logic::couple_harness_max(min, max) {
            s.harness_min.set_if_changed(next);
        }
    });
    form::block(ui, s, "memory-harness", move |ui, s| {
        form::stack(ui)
            .child(bits::choice(ui, tx("settings-mode"), &[("auto", tx("bar-approval-auto")), ("off", tx("settings-off"))], s.harness_mode))
            .child(form::hint(ui, tx("settings-auto-keeps-a-long-conversation-inside")))
            .child(form::label(ui, tx("settings-trim-old-tool-output-from")))
            .child(w::slider(ui, tx("settings-harness-minimum"), s.harness_min, 0.05, 0.90, 0.01))
            .child(w::text(ui, move || txf("settings-of-the-window", &[("v0", format!("{:.0}", s.harness_min.get() * 100.0).into())])).variant("small"))
            .child(form::label(ui, tx("settings-compact-before")))
            .child(w::slider(ui, tx("settings-harness-maximum"), s.harness_max, 0.10, 0.99, 0.01))
            .child(w::text(ui, move || txf("settings-of-the-window", &[("v0", format!("{:.0}", s.harness_max.get() * 100.0).into())])).variant("small"))
            .child(form::hint(ui, tx("settings-if-the-floor-meets-the-ceiling")))
            .child(form::label(ui, tx("settings-tools")))
            .child(bits::choice(ui, tx("settings-tools"), &[("scripts", tx("settings-tools-scripts")), ("direct", tx("settings-tools-direct"))], s.tool_surface))
            .child(form::hint(ui, tx("settings-tools-hint")))
    })
}

#[cfg(test)]
mod visibility_tests {
    use super::*;

    #[test]
    fn hiding_models_keeps_the_saved_default_and_demo_can_stay_off() {
        let s = Settings::sample();
        s.model.set("grok-4-fast".into());
        hide_model(s);
        assert_eq!(s.model.get(), "grok-4");
        assert_eq!(s.hidden_models.get()["xai"], json!(["grok-4-fast"]));
        set_provider_enabled(s, "demo", false);
        set_provider_enabled(s, "ollama", false);
        assert!(!provider_enabled(s, "demo"));
        let body = logic::save_body(&s.gather()).unwrap();
        assert_eq!(body["hidden_models"]["xai"], json!(["grok-4-fast"]));
        assert!(body.get("llm_model").is_none());
        set_provider_enabled(s, "xai", false);
        set_provider_enabled(s, "custom", false);
        assert!(!provider_enabled(s, "demo"));
        assert_eq!(logic::save_body(&s.gather()).unwrap()["enabled_providers"], json!([]));
        set_provider_enabled(s, "xai", true);
        assert_eq!(s.enabled_providers.get(), vec!["xai"]);
    }
}
