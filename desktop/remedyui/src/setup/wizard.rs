//! Traditional setup wizard. The API key stays in the secret field and never enters the draft.

use std::cell::RefCell;
use std::rc::Rc;
use std::time::Duration;

use remedy_ui::layout::{Align, Length};
use remedy_ui::reactive::{waker, Signal};
use crate::presence::{self, Mood};
use remedy_ui::widgets as w;
use remedy_ui::{El, TextField, Ui};
use serde_json::{Map, Value, json};

use super::chrome;
use super::messengers::{self, Messenger};
use super::model::{self, STEP_FOLDER, STEP_PROVIDER, STEP_READY, STEP_STYLE, STEP_VISION, STEP_WELCOME};
use crate::runtime::Client;
use crate::tokens::{typo, BODY, HERO, META, SECTION, space, TITLE};
use crate::settings::bits::{tx, txf};

#[derive(Clone)]
pub struct Wizard {
    pub step: Signal<usize>,
    pub provider: Signal<String>,
    /// Legacy copy. Live keys are read from `key_field` (`value()` is empty for secrets).
    pub api_key: Signal<String>,
    pub key_field: Rc<RefCell<Option<TextField>>>,
    pub model_name: Signal<String>,
    pub base_url: Signal<String>,
    pub project_path: Signal<String>,
    pub persona: Signal<String>,
    pub user_name: Signal<String>,
    pub agent_name: Signal<String>,
    pub agent_gender: Signal<String>,
    pub language: Signal<String>,
    pub launch: Signal<bool>,
    pub xai_connected: Signal<bool>,
    pub xai_busy: Signal<bool>,
    pub xai_code: Signal<String>,
    pub xai_url: Signal<String>,
    pub xai_msg: Signal<String>,
    pub error: Signal<String>,
    pub saving: Signal<bool>,
    pub custom_name: Signal<String>,
    pub messengers: Signal<Vec<Messenger>>,
    pub ollama_models: Signal<Vec<String>>,
    pub languages: Signal<Vec<String>>,
    pub paid_index: Signal<usize>,
    pub free_options: Signal<Vec<model::FreeProviderOpt>>,
    pub free_index: Signal<usize>,
    /// Recommended path: hello → folder → name → ready (still writes full defaults).
    pub short: Signal<bool>,
    /// Provider step: "On this PC" (local default) vs explicit Ollama.
    pub on_this_pc: Signal<bool>,
    pub done: Signal<bool>,
    pub failure: Signal<String>,
    /// Shared with the gate so a token loaded after splash is the one we save with.
    pub client: Signal<Option<Client>>,
    booted: Signal<bool>,
}

impl Wizard {
    pub fn preview() -> Self {
        Self::new(None)
    }

    pub fn new(client: Option<Client>) -> Self {
        Self {
            step: Signal::new(STEP_WELCOME),
            provider: Signal::new("demo".into()),
            api_key: Signal::new(String::new()),
            key_field: Rc::new(RefCell::new(None)),
            model_name: Signal::new(String::new()),
            base_url: Signal::new(String::new()),
            project_path: Signal::new(String::new()),
            persona: Signal::new("balanced".into()),
            user_name: Signal::new(String::new()),
            agent_name: Signal::new("Remedy".into()),
            agent_gender: Signal::new("female".into()),
            language: Signal::new("auto".into()),
            launch: Signal::new(false),
            xai_connected: Signal::new(false),
            xai_busy: Signal::new(false),
            xai_code: Signal::new(String::new()),
            xai_url: Signal::new(String::new()),
            xai_msg: Signal::new(String::new()),
            error: Signal::new(String::new()),
            saving: Signal::new(false),
            custom_name: Signal::new(String::new()),
            messengers: Signal::new(messengers::fallback_list()),
            ollama_models: Signal::new(Vec::new()),
            languages: Signal::new(Vec::new()),
            paid_index: Signal::new(0),
            free_options: Signal::new(model::offline_free_options()),
            free_index: Signal::new(0),
            short: Signal::new(false),
            on_this_pc: Signal::new(false),
            done: Signal::new(false),
            failure: Signal::new(String::new()),
            client: Signal::new(client),
            booted: Signal::new(false),
        }
    }

    pub fn ensure_booted(&self) {
        if self.booted.get() {
            return;
        }
        self.booted.set(true);
        let Some(client) = self.client.get() else {
            return;
        };
        let wiz = self.clone();
        let wake = waker().ok();
        std::thread::spawn(move || {
            let _ = super::api::begin_setup(&client, "traditional");
            if let Ok(v) = super::api::get_json(&client, "providers/free") {
                let opts = model::free_providers_or_fallback(&v);
                if let Some(wake) = wake {
                    let _ = wake.post(move || wiz.free_options.set(opts));
                }
            }
        });
    }

    fn remember_draft(&self) {
        let Some(client) = self.client.get() else {
            return;
        };
        let body = json!({
            "mode": "traditional",
            "draft": {
                "llm_provider": self.provider.get(),
                "llm_model": self.model_name.get(),
                "llm_base_url": self.base_url.get(),
                "custom_llm_name": self.custom_name.get(),
                "project_path": self.project_path.get(),
                "persona": model::persona_wire(&self.persona.get()),
                "user_name": self.user_name.get(),
                "name": self.agent_name.get(),
                "agent_gender": self.agent_gender.get(),
                "ui_language": self.language.get(),
                "launch_at_login": self.launch.get(),
            }
        });
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(400));
            let _ = super::api::put_setup(&client, &body);
        });
    }

    pub fn select_provider(&self, id: &str) {
        self.on_this_pc.set(false);
        let current = self.base_url.get();
        self.provider.set(id.into());
        self.error.set(String::new());
        if let Some(base) = model::adopt_base_url(id, &current, &[]) {
            self.base_url.set(base);
        }
        self.remember_draft();
    }

    pub fn advance(&self) {
        if self.saving.get() {
            return;
        }
        let step = self.step.get();
        if step == STEP_PROVIDER
            && model::provider_blocks_next(
                &self.provider.get(),
                &self.api_key_text(),
                &self.base_url.get(),
                self.xai_connected.get(),
            )
        {
            self.error.set(tx(model::key_error(&self.provider.get())));
            return;
        }
        self.error.set(String::new());
        if let Some(next) = model::next_step(step, self.short.get()) {
            self.step.set(next);
            self.remember_draft();
        }
    }

    pub fn back(&self) {
        if let Some(prev) = model::prev_step(self.step.get(), self.short.get()) {
            self.step.set(prev);
            self.error.set(String::new());
        }
    }

    /// Hello CTA: local default, then folder and name only.
    pub fn take_recommended(&self) {
        self.short.set(true);
        self.select_provider("ollama");
        self.on_this_pc.set(true);
        self.advance();
    }

    /// Hello quiet link: full provider list, then the rest of the form.
    pub fn take_more(&self) {
        self.short.set(false);
        self.advance();
    }

    pub fn skip(&self) {
        let Some(client) = self.client.get() else {
            self.error.set(tx(model::SERVER_UNREACHABLE));
            return;
        };
        self.saving.set(true);
        let done = self.done.clone();
        let error = self.error.clone();
        let saving = self.saving.clone();
        let Ok(waker) = remedy_ui::reactive::waker() else {
            self.saving.set(false);
            self.error.set(tx(model::SERVER_UNREACHABLE));
            return;
        };
        std::thread::spawn(move || {
            let settings = super::api::put_settings(
                &client,
                // No provider is chosen for the owner: one receives what they type,
                // so it is used only after they pick it.
                &json!({ "setup_completed": true }),
            );
            let setup = settings.and_then(|_| {
                super::api::put_setup(&client, &json!({ "action": "skip_all" }))
            });
            let _ = waker.post(move || {
                saving.set(false);
                match setup {
                    Ok(_) => { presence::set_skin_override(None); done.set(true); },
                    Err(e) => error.set(e),
                }
            });
        });
    }

    pub fn finish(&self) {
        if self.provider.get() == "ollama" {
            let model = self.model_name.get();
            let pulled = self.ollama_models.get();
            // Recommended / first-run can finish without a pulled model so
            // "On this PC" just works; Ollama can be set up after.
            if !model.is_empty() && !pulled.is_empty() && !pulled.iter().any(|m| m == &model) {
                self.error
                    .set(tx("setup-pull-that-model-in-ollama-first").into());
                return;
            }
        }
        let Some(client) = self.client.get() else {
            self.error.set(tx(model::SERVER_UNREACHABLE));
            return;
        };
        self.saving.set(true);
        let body = self.settings_body();
        let done = self.done.clone();
        let error = self.error.clone();
        let saving = self.saving.clone();
        let Ok(waker) = remedy_ui::reactive::waker() else {
            self.saving.set(false);
            self.error.set(tx(model::SERVER_UNREACHABLE));
            return;
        };
        std::thread::spawn(move || {
            // The secret field is emptied when the key is read, so a failed save must say so.
            let had_key = body.get("llm_api_key").and_then(|v| v.as_str()).is_some_and(|s| !s.is_empty());
            let saved = super::api::put_settings(&client, &body).and_then(|_| {
                super::api::put_setup(&client, &json!({ "action": "confirm" }))
            });
            let _ = waker.post(move || {
                saving.set(false);
                match saved {
                    Ok(_) => { presence::set_skin_override(None); done.set(true); },
                    Err(e) if had_key => error.set(txf("setup-enter-the-api-key-again-then", &[("e", e.to_string().into())])),
                    Err(e) => error.set(e),
                }
            });
        });
    }

    /// The key currently in the secret field, without removing it.
    ///
    /// `TextField::value` is always empty for a secret. `take_secret` would clear the
    /// field, so Continue only checks length here and the save copies it out once.
    fn api_key_text(&self) -> String {
        if let Some(field) = self.key_field.borrow().clone() {
            if !field.is_empty() {
                return "present".into();
            }
        }
        self.api_key.get()
    }

    fn take_api_key(&self) -> String {
        if let Some(field) = self.key_field.borrow().clone() {
            if !field.is_empty() {
                return field.take_secret().expose().trim().to_string();
            }
        }
        self.api_key.get()
    }

    fn settings_body(&self) -> Value {
        let mut messengers = Map::new();
        for row in self.messengers.get() {
            if row.enabled.get() {
                let mut item = Map::new();
                item.insert("enabled".into(), json!(true));
                let token = messengers::take_token(&row);
                if !token.is_empty() {
                    item.insert("bot_token".into(), json!(token));
                }
                messengers.insert(row.id, Value::Object(item));
            }
        }
        let mut body = json!({
            "llm_provider": self.provider.get(),
            "llm_model": self.model_name.get(),
            "llm_base_url": self.base_url.get(),
            "custom_llm_name": self.custom_name.get(),
            "llm_api_key": self.take_api_key(),
            "project_path": self.project_path.get(),
            "persona": model::persona_wire(&self.persona.get()),
            "user_name": self.user_name.get(),
            "name": self.agent_name.get(),
            "agent_gender": self.agent_gender.get(),
            "ui_language": self.language.get(),
            "setup_completed": true,
            "launch_at_login": self.launch.get(),
            "start_in_tray": false,
            "close_to_tray": true,
        });
        if !messengers.is_empty() {
            body["messengers"] = Value::Object(messengers);
        }
        body
    }

    pub fn xai_sign_in(&self) {
        let Some(client) = self.client.get() else {
            self.xai_msg
                .set(tx("setup-enter-code-at-xai-when-the").into());
            return;
        };
        self.xai_busy.set(true);
        self.xai_msg.set(String::new());
        let busy = self.xai_busy.clone();
        let code = self.xai_code.clone();
        let url = self.xai_url.clone();
        let msg = self.xai_msg.clone();
        let connected = self.xai_connected.clone();
        let error = self.error.clone();
        let provider = self.provider.clone();
        let Ok(waker) = remedy_ui::reactive::waker() else {
            self.xai_busy.set(false);
            return;
        };
        std::thread::spawn(move || {
            let started = super::api::xai_login(&client);
            let for_ui = started.clone();
            let _ = waker.post({
                let busy = busy.clone();
                let code = code.clone();
                let url = url.clone();
                let msg = msg.clone();
                move || match &for_ui {
                    Ok(v) => {
                        let user_code = v.get("user_code").and_then(|s| s.as_str()).unwrap_or("");
                        let verify = v
                            .get("verification_uri")
                            .or_else(|| v.get("verification_url"))
                            .and_then(|s| s.as_str())
                            .unwrap_or("");
                        code.set(user_code.into());
                        url.set(verify.into());
                        if !user_code.is_empty() {
                            msg.set(txf("setup-enter-code-at-xai", &[("user_code", user_code.to_string().into())]));
                        }
                        busy.set(user_code.is_empty());
                    }
                    Err(e) => {
                        busy.set(false);
                        msg.set(e.clone());
                    }
                }
            });
            let Ok(v) = started else {
                return;
            };
            let sid = v.get("session_id").and_then(|s| s.as_str()).unwrap_or("").to_string();
            if sid.is_empty() {
                return;
            }
            for _ in 0..40 {
                std::thread::sleep(Duration::from_secs(2));
                let Ok(st) = super::api::xai_status(&client, &sid) else {
                    continue;
                };
                let state = st.get("status").and_then(|s| s.as_str()).unwrap_or("");
                if state == "connected" || state == "success" || st.get("connected").and_then(|b| b.as_bool()) == Some(true)
                {
                    let saved = super::api::put_settings(
                        &client,
                        &json!({ "llm_provider": "xai", "setup_completed": false }),
                    );
                    let _ = waker.post(move || {
                        busy.set(false);
                        match saved {
                            Ok(_) => {
                                connected.set(true);
                                provider.set("xai".into());
                                msg.set(tx("setup-signed-in-with-xai").into());
                            }
                            Err(_) => error.set(tx(model::XAI_SAVE_FAILED)),
                        }
                    });
                    return;
                }
            }
            // Eighty seconds with no sign-in: say so instead of going quiet.
            let _ = waker.post(move || {
                busy.set(false);
                error.set(tx("setup-the-xai-sign-in-did-not").into());
            });
        });
    }
}

pub fn wizard_screen(ui: &Ui, wiz: Wizard) -> El {
    crate::settings::bits::bind_ui(ui);
    wiz.ensure_booted();
    presence::set_skin_override(Some("square"));
    let unit = ui.theme().spacing.unit;
    let pct = Signal::new(Some(model::progress_fraction(wiz.step.get(), wiz.short.get())));
    let pct2 = pct.clone();
    let step = wiz.step.clone();
    let short = wiz.short.clone();
    let ui_banner = ui.clone();
    let banner = chrome::when(
        ui,
        {
            let f = wiz.failure.clone();
            move || !f.get().trim().is_empty()
        },
        {
            let f = wiz.failure.clone();
            move || {
                w::text(&ui_banner, "").variant("muted").text(move || {
                    txf("setup-the-mind-couldn-t-start-traditional", &[("v0", f.get().to_string().into())])
                })
            }
        },
    );
    let after_hello = {
        let step = wiz.step.clone();
        move || step.get() != STEP_WELCOME
    };
    let inner = chrome::stack(
        ui,
        vec![
            banner,
            chrome::when_ui(ui, after_hello, move |ui| chrome::progress_bar(ui, pct.clone())),
            welcome(ui, wiz.clone()),
            provider_step(ui, wiz.clone()),
            folder_step(ui, wiz.clone()),
            style_step(ui, wiz.clone()),
            chat_step(ui, wiz.clone()),
            vision_step(ui, wiz.clone()),
            ready_step(ui, wiz.clone()),
            chrome::error_text(ui, wiz.error.clone()),
            nav(ui, wiz.clone()),
        ],
    );
    // The seven steps are taller than the card. Scroll the stack instead of clipping it.
    let inner = w::scroll(ui).child(inner).layout(|l| {
        l.width = Length::Percent(1.0);
        l.max_height = Length::Px(560.0);
        l.grow = 0.0;
        l.min_height = Length::Px(0.0);
    });
    let screen = chrome::center(ui, inner, 480.0);
    let screen2 = screen.clone();
    let screen = screen.bind(move || {
        pct2.set(Some(model::progress_fraction(step.get(), short.get())));
        let _ = &screen2;
        let _ = unit;
    });
    screen
}

fn on_step(wiz: &Wizard, step: usize) -> impl Fn() -> bool + 'static {
    let s = wiz.step.clone();
    move || s.get() == step
}

fn welcome(ui: &Ui, wiz: Wizard) -> El {
    let wiz_body = wiz.clone();
    chrome::when_ui(ui, on_step(&wiz, STEP_WELCOME), move |ui| {
        let langs = wiz_body.languages.clone();
        let wiz_lang = wiz_body.clone();
        let wiz_go = wiz_body.clone();
        let wiz_more = wiz_body.clone();
        let wiz_skip = wiz_body.clone();
        let face_ui = ui.clone();
        let face_mark = presence::swap(&face_ui, || Mood::Happy, 72.0);
        let face = w::column(ui)
            .gap(space())
            .align(Align::Center)
            .layout(|l| l.width = Length::Percent(1.0))
            .child(face_mark)
            .child(w::text(ui, tx("setup-i-m-remedy")).style(typo(HERO)))
            .child(
                w::text(ui, tx("setup-on-this-pc-no-account-no"))
                    .style(typo(META))
                    .variant("muted"),
            );
        chrome::stack(
            ui,
            vec![
                face,
                chrome::primary(ui, tx("setup-use-the-recommended-setup"), move || wiz_go.take_recommended()),
                chrome::quiet(ui, tx("setup-more-options"), move || wiz_more.take_more()),
                chrome::when_ui(ui, move || !langs.get().is_empty(), move |ui| {
                    language_select(ui, wiz_lang.clone())
                }),
                chrome::quiet(ui, tx("setup-skip-for-now"), move || wiz_skip.skip()),
            ],
        )
    })
}

fn language_select(ui: &Ui, wiz: Wizard) -> El {
    let options = wiz.languages.get();
    let index = Signal::new(0usize);
    let index2 = index.clone();
    let language = wiz.language.clone();
    let row = w::select(ui, tx("settings-language"), options, index);
    let row2 = row.clone();
    let row = row.bind(move || {
        let langs = wiz.languages.get();
        if let Some(code) = langs.get(index2.get()) {
            language.set(code.clone());
        }
        let _ = &row2;
    });
    row
}

fn provider_step(ui: &Ui, wiz: Wizard) -> El {
    let wiz_body = wiz.clone();
    chrome::when_ui(ui, on_step(&wiz, STEP_PROVIDER), move |ui| {
        let wiz = wiz_body.clone();
        let unit = ui.theme().spacing.unit;
        let on_pc = chrome::choice(
            ui,
            tx("setup-on-this-pc"),
            tx("setup-no-account-no-key-local-models"),
            {
                let flag = wiz.on_this_pc.clone();
                move || flag.get()
            },
            {
                let wiz = wiz.clone();
                move || {
                    wiz.select_provider("ollama");
                    wiz.on_this_pc.set(true);
                }
            },
        );
        let demo = chrome::choice(
            ui,
            tx("setup-demo-no-signup"),
            tx("setup-chat-immediately-on-a-rate-limited"),
            {
                let p = wiz.provider.clone();
                move || p.get() == "demo"
            },
            {
                let wiz = wiz.clone();
                move || wiz.select_provider("demo")
            },
        );
        let ollama = chrome::choice(
            ui,
            tx("setup-ollama-free-private-on-this-pc"),
            tx(model::OLLAMA_HINT),
            {
                let p = wiz.provider.clone();
                let flag = wiz.on_this_pc.clone();
                move || p.get() == "ollama" && !flag.get()
            },
            {
                let wiz = wiz.clone();
                move || wiz.select_provider("ollama")
            },
        );
        let free_keys = model::free_key_options(&wiz.free_options.get());
        let free_ids: Vec<String> = free_keys.iter().map(|o| o.id.clone()).collect();
        let free_names: Vec<String> = std::iter::once(tx("setup-choose-provider").to_string())
            .chain(free_keys.iter().map(|o| o.title.clone()))
            .collect();
        let free = w::select(ui, tx("setup-or-a-free-key"), free_names, wiz.free_index.clone());
        let free2 = free.clone();
        let wiz_free = wiz.clone();
        let free_keys_bind = free_keys.clone();
        let free = free.bind(move || {
            let i = wiz_free.free_index.get();
            if i > 0 {
                if let Some(p) = free_keys_bind.get(i - 1) {
                    if wiz_free.provider.get() != p.id {
                        wiz_free.select_provider(&p.id);
                        wiz_free.paid_index.set(0);
                    }
                }
            }
            let _ = &free2;
        });
        let paid_list = model::paid_providers_except(&free_ids);
        let paid_names: Vec<String> = std::iter::once(tx("setup-choose-provider").to_string())
            .chain(paid_list.iter().map(|p| p.name.to_string()))
            .collect();
        let paid = w::select(ui, tx("setup-or-pick-a-paid-full-provider"), paid_names, wiz.paid_index.clone());
        let paid2 = paid.clone();
        let wiz_paid = wiz.clone();
        let paid = paid.bind(move || {
            let i = wiz_paid.paid_index.get();
            if i > 0 {
                if let Some(p) = paid_list.get(i - 1) {
                    if wiz_paid.provider.get() != p.id {
                        wiz_paid.select_provider(p.id);
                        wiz_paid.free_index.set(0);
                    }
                }
            }
            let _ = &paid2;
        });
        let key = api_key_field(ui, wiz.clone());
        let model_field = model_field(ui, wiz.clone());
        chrome::stack(
            ui,
            vec![
                w::text(ui, tx("setup-recommended")).style(typo(SECTION)),
                on_pc,
                w::text(ui, tx("setup-free")).style(typo(SECTION)),
                demo,
                ollama,
                w::text(ui, tx("setup-or-a-free-key")).variant("muted"),
                free,
                w::text(ui, tx("setup-other-models")).style(typo(SECTION)),
                w::text(ui, tx("setup-or-pick-a-paid-full-provider")).variant("muted"),
                paid,
                chrome::when_ui(
                    ui,
                    {
                        let p = wiz.provider.clone();
                        move || p.get() == "demo"
                    },
                    |ui| {
                        w::text(
                            ui,
                            tx("setup-demo-is-rate-limited-and-not"),
                        )
                        .variant("muted")
                    },
                ),
                chrome::when_ui(
                    ui,
                    {
                        let p = wiz.provider.clone();
                        move || p.get() == "xai"
                    },
                    {
                        let wiz = wiz.clone();
                        move |ui| xai_box(ui, wiz.clone())
                    },
                ),
                chrome::when(
                    ui,
                    {
                        let p = wiz.provider.clone();
                        move || {
                            let id = p.get();
                            id != "demo" && id != "ollama"
                        }
                    },
                    move || key.clone(),
                ),
                model_field,
                chrome::when_ui(
                    ui,
                    {
                        let p = wiz.provider.clone();
                        move || model::shows_base_url(&p.get())
                    },
                    {
                        let wiz = wiz.clone();
                        move |ui| base_field(ui, wiz.clone())
                    },
                ),
                chrome::when_ui(
                    ui,
                    {
                        let p = wiz.provider.clone();
                        move || p.get() == "custom"
                    },
                    {
                        let wiz = wiz.clone();
                        move |ui| custom_name_field(ui, wiz.clone())
                    },
                ),
            ],
        )
        .gap(unit)
    })
}

fn api_key_field(ui: &Ui, wiz: Wizard) -> El {
    let label = if wiz.provider.get() == "xai" {
        tx("setup-api-key-optional-if-signed-in")
    } else {
        tx("settings-api-key")
    };
    let slot = wiz.key_field.clone();
    let field = {
        let mut held = slot.borrow_mut();
        if held.is_none() {
            *held = Some(w::secret_input(ui, label));
        }
        held.clone().unwrap()
    };
    field.el()
}

fn model_field(ui: &Ui, wiz: Wizard) -> El {
    let field = w::text_input(ui, tx("status-model")).placeholder(tx("setup-or-type-a-model-name"));
    let f2 = field.clone();
    let model_name = wiz.model_name.clone();
    let field = field.on_change(move || model_name.set(f2.value()));
    field.el()
}

fn base_field(ui: &Ui, wiz: Wizard) -> El {
    let field = w::text_input(ui, tx("settings-base-url"));
    let f2 = field.clone();
    let url = wiz.base_url.clone();
    field.set_value(&wiz.base_url.get());
    let field = field.on_change(move || url.set(f2.value()));
    field.el()
}

fn custom_name_field(ui: &Ui, wiz: Wizard) -> El {
    let field = w::text_input(ui, tx("setup-name-shown-in-the-status-bar"));
    let f2 = field.clone();
    let name = wiz.custom_name.clone();
    let field = field.on_change(move || name.set(f2.value()));
    field.el()
}

fn xai_box(ui: &Ui, wiz: Wizard) -> El {
    let unit = ui.theme().spacing.unit;
    let connected = wiz.xai_connected.clone();
    let signed_out = wiz.xai_connected.clone();
    let busy = wiz.xai_busy.clone();
    let code_on = wiz.xai_code.clone();
    let wiz_sign = wiz.clone();
    let wiz_code = wiz.clone();
    chrome::stack(
        ui,
        vec![
            chrome::when_ui(ui, move || connected.get(), |ui| {
                w::text(ui, tx("setup-signed-in-with-xai")).variant("strong")
            }),
            chrome::when_ui(ui, move || !signed_out.get(), move |ui| {
                let wiz_sign = wiz_sign.clone();
                chrome::primary(ui, tx("settings-sign-in-with-xai"), move || wiz_sign.xai_sign_in())
            }),
            chrome::when_ui(ui, move || busy.get(), |ui| w::text(ui, tx("setup-waiting")).variant("muted")),
            chrome::when_ui(ui, move || !code_on.get().is_empty(), move |ui| {
                let wiz = wiz_code.clone();
                w::text(ui, "").variant("muted").text(move || {
                    let code = wiz.xai_code.get();
                    let url = wiz.xai_url.get();
                    if url.is_empty() {
                        txf("setup-enter-code-at-xai-2", &[("code", code.to_string().into())])
                    } else {
                        format!("{}\n{url}", txf("setup-enter-code-at-xai-2", &[("code", code.to_string().into())]))
                    }
                })
            }),
            chrome::error_text(ui, wiz.xai_msg.clone()),
        ],
    )
    .gap(unit)
}

fn folder_step(ui: &Ui, wiz: Wizard) -> El {
    let path_sig = wiz.project_path.clone();
    chrome::when_ui(ui, on_step(&wiz, STEP_FOLDER), move |ui| {
        let field = w::text_input(ui, tx("setup-default-project-folder")).placeholder(model::WORKSPACE_PLACEHOLDER);
        field.set_value(&path_sig.get());
        let f2 = field.clone();
        let path = path_sig.clone();
        let field = field.on_change(move || path.set(f2.value()));
        let f_sync = field.clone();
        let p_sync = path_sig.clone();
        let path_row = w::row(ui)
            .align(Align::Center)
            .gap(space())
            .layout(|l| {
                l.width = Length::Percent(1.0);
                l.min_width = Length::Px(0.0);
                l.wrap = true;
            })
            .child(field.el().layout(|l| {
                l.grow = 1.0;
                l.min_width = Length::Px(0.0);
                l.width = Length::Percent(1.0);
            }))
            .child(w::button(ui, tx("browse-folder"), {
                let path = path_sig.clone();
                move || {
                    crate::slides::pick_folder(move |out| {
                        if let Ok(Some(chosen)) = out {
                            path.set(chosen);
                        }
                    });
                }
            }).variant("quiet"));
        let _ = path_row.clone().bind(move || {
            if let Ok(v) = p_sync.try_get() {
                if f_sync.value() != v {
                    f_sync.set_value(&v);
                }
            }
        });
        chrome::stack(
            ui,
            vec![
                w::text(ui, tx("setup-where-should-we-work")).style(typo(TITLE)),
                w::text(ui, tx("setup-default-project-folder-for-tools-and"))
                    .style(typo(META))
                    .variant("muted"),
                path_row,
            ],
        )
    })
}

fn style_step(ui: &Ui, wiz: Wizard) -> El {
    let wiz_body = wiz.clone();
    chrome::when_ui(ui, on_step(&wiz, STEP_STYLE), move |ui| {
        let wiz = wiz_body.clone();
        let name = labeled_input(ui, tx("settings-your-name"), tx("setup-e-g-alex"), wiz.user_name.clone());
        let agent = labeled_input(ui, tx("settings-partner-name"), "Remedy", wiz.agent_name.clone());
        let genders = chrome::stack(
            ui,
            vec![
                gender(ui, wiz.clone(), "female", tx("settings-female"), "she/her"),
                gender(ui, wiz.clone(), "male", tx("settings-male"), "he/him"),
                gender(ui, wiz.clone(), "neutral", tx("setup-neither-ai"), "they/them"),
            ],
        );
        let styles = chrome::stack(
            ui,
            vec![
                style_card(ui, wiz.clone(), "balanced", tx("settings-balanced"), tx("setup-a-trusted-colleague-warm-plain-and")),
                style_card(ui, wiz.clone(), "warm", tx("settings-warm"), tx("setup-an-encouraging-friend-honest-all-the")),
                style_card(ui, wiz.clone(), "candid", tx("settings-candid"), tx("setup-tells-it-straight-and-pushes-back")),
                style_card(ui, wiz.clone(), "efficient", tx("settings-efficient"), tx("setup-the-answer-first-few-words")),
                style_card(ui, wiz.clone(), "detailed", tx("settings-detailed"), tx("setup-context-options-trade-offs-and-why")),
                style_card(ui, wiz.clone(), "playful", tx("settings-playful"), tx("setup-casual-with-light-humour")),
            ],
        );
        if wiz.short.get() {
            chrome::stack(
                ui,
                vec![
                    w::text(ui, tx("setup-what-should-i-call-you")).style(typo(TITLE)),
                    name,
                ],
            )
        } else {
            chrome::stack(
                ui,
                vec![
                    w::text(ui, tx("setup-what-should-i-call-you")).style(typo(TITLE)),
                    name,
                    agent,
                    w::text(ui, tx("setup-partner-gender")).variant("strong"),
                    genders,
                    w::text(ui, tx("setup-style")).variant("strong"),
                    styles,
                ],
            )
        }
    })
}

fn labeled_input(ui: &Ui, label: impl Into<String>, placeholder: impl Into<String>, value: Signal<String>) -> El {
    let field = w::text_input(ui, label).placeholder(placeholder);
    field.set_value(&value.get());
    let f2 = field.clone();
    let field = field.on_change(move || value.set(f2.value()));
    field.el()
}

fn gender(ui: &Ui, wiz: Wizard, id: &'static str, title: impl Into<String>, hint: impl Into<String>) -> El {
    chrome::choice(
        ui,
        title,
        hint,
        {
            let g = wiz.agent_gender.clone();
            move || g.get() == id
        },
        move || {
            wiz.agent_gender.set(id.into());
            wiz.remember_draft();
        },
    )
}

fn style_card(ui: &Ui, wiz: Wizard, id: &'static str, title: impl Into<String>, hint: impl Into<String>) -> El {
    chrome::choice(
        ui,
        title,
        hint,
        {
            let p = wiz.persona.clone();
            move || p.get() == id
        },
        move || {
            wiz.persona.set(id.into());
            wiz.remember_draft();
        },
    )
}

fn chat_step(ui: &Ui, wiz: Wizard) -> El {
    let rows = wiz.messengers.clone();
    chrome::when_ui(ui, on_step(&wiz, model::STEP_CHAT), move |ui| {
        messengers::view(ui, rows.clone())
    })
}

fn vision_step(ui: &Ui, wiz: Wizard) -> El {
    chrome::when_ui(ui, on_step(&wiz, STEP_VISION), move |ui| {
        chrome::stack(
            ui,
            vec![
                w::text(ui, tx("setup-optional-local-models")).variant("strong"),
                w::text(
                    ui,
                    tx("setup-after-setup-open-settings-local-models"),
                )
                .variant("muted"),
            ],
        )
    })
}

fn ready_step(ui: &Ui, wiz: Wizard) -> El {
    let wiz_body = wiz.clone();
    chrome::when_ui(ui, on_step(&wiz, STEP_READY), move |ui| {
        let wiz = wiz_body.clone();
        chrome::stack(
            ui,
            vec![
                w::text(ui, tx("setup-we-re-ready")).style(typo(TITLE)),
                w::text(ui, tx("setup-i-ll-meet-you-in-the")).style(typo(BODY)).variant("muted"),
                w::check(ui, tx("setup-start-with-windows-optional-tray-warm"), wiz.launch.clone()),
                chrome::primary(ui, tx("setup-open-grove"), move || wiz.finish()),
            ],
        )
    })
}

fn nav(ui: &Ui, wiz: Wizard) -> El {
    let step = wiz.step.clone();
    let wiz_body = wiz.clone();
    chrome::when_ui(
        ui,
        move || {
            let step = step.get();
            step != STEP_WELCOME && step != STEP_READY
        },
        move |ui| {
            let wiz_back = wiz_body.clone();
            let wiz_next = wiz_body.clone();
            let wiz_skip = wiz_body.clone();
            chrome::stack(
                ui,
                vec![
                    chrome::actions(
                        ui,
                        vec![
                            chrome::quiet(ui, tx("browser-back"), move || wiz_back.back()),
                            chrome::primary(ui, tx("concurrent-continue"), move || wiz_next.advance()),
                        ],
                    ),
                    chrome::quiet(ui, tx("setup-skip-remaining"), move || wiz_skip.skip()),
                ],
            )
        },
    )
}
