//! Telas inteiras: Busca, Salvos e Configuracoes.
use crate::app::{App, McpState, Section, UpdState, View};
use crate::engine;
use crate::model::*;
use crate::theme::{self, Palette};
use crate::tools;
use eframe::egui::{self, CornerRadius, Margin, RichText, Stroke};

fn page_frame() -> egui::Frame {
    egui::Frame::new().inner_margin(Margin {
        left: 40,
        right: 40,
        top: 28,
        bottom: 20,
    })
}

/// Cartao do Open-Build: superficie, borda fina, canto de 16px e sombra suave.
fn card(p: &Palette) -> egui::Frame {
    egui::Frame::new()
        .fill(if p.dark {
            p.raised
        } else {
            egui::Color32::WHITE
        })
        .stroke(Stroke::new(1.0_f32, p.panel_border))
        .corner_radius(CornerRadius::same(16))
        .shadow(theme::card_shadow(p))
        .inner_margin(Margin::same(20))
}

fn slug(name: &str, taken: &[String]) -> String {
    let mut s: String = name
        .to_lowercase()
        .chars()
        .map(|c| if c.is_ascii_alphanumeric() { c } else { '-' })
        .collect();
    while s.contains("--") {
        s = s.replace("--", "-");
    }
    let s = s.trim_matches('-').to_string();
    let base = if s.is_empty() {
        "provedor".to_string()
    } else {
        s
    };
    if !taken.contains(&base) {
        return base;
    }
    let mut i = 2;
    while taken.contains(&format!("{base}-{i}")) {
        i += 1;
    }
    format!("{base}-{i}")
}

impl App {
    pub fn search_page(&mut self, ui: &mut egui::Ui, p: &Palette) {
        page_frame().show(ui, |ui| {
            ui.label(
                RichText::new("Buscar")
                    .font(theme::strong(24.0))
                    .color(p.text_strong),
            );
            ui.add_space(10.0);
            let r = ui.add(
                egui::TextEdit::singleline(&mut self.search)
                    .hint_text("Buscar nas suas sessões")
                    .desired_width(f32::INFINITY)
                    .margin(Margin::symmetric(12, 9))
                    .font(theme::body(16.0)),
            );
            if self.search.is_empty() {
                r.request_focus();
            }
            ui.add_space(10.0);
            let q = self.search.to_lowercase();
            let mut open = None;
            egui::ScrollArea::vertical()
                .auto_shrink([false, false])
                .show(ui, |ui| {
                    let mut found = 0;
                    for s in self.st.sessions.iter().rev() {
                        if q.is_empty() {
                            break;
                        }
                        let hit_title = s.title.to_lowercase().contains(&q);
                        let snippet = s.messages.iter().find_map(|m| {
                            let lc = m.content.to_lowercase();
                            lc.find(&q).map(|i| {
                                let start = m
                                    .content
                                    .char_indices()
                                    .map(|(b, _)| b)
                                    .filter(|b| *b <= i)
                                    .rev()
                                    .nth(40)
                                    .unwrap_or(0);
                                m.content[start..]
                                    .chars()
                                    .take(140)
                                    .collect::<String>()
                                    .replace('\n', " ")
                            })
                        });
                        if hit_title || snippet.is_some() {
                            found += 1;
                            card(p).show(ui, |ui| {
                                ui.set_width(ui.available_width());
                                if ui
                                    .add(
                                        egui::Label::new(
                                            RichText::new(&s.title).strong().color(p.text_strong),
                                        )
                                        .sense(egui::Sense::click()),
                                    )
                                    .clicked()
                                {
                                    open = Some(s.id);
                                }
                                ui.label(
                                    RichText::new(format!("{} · {}", s.workspace, s.created))
                                        .color(p.muted)
                                        .size(12.5),
                                );
                                if let Some(sn) = snippet {
                                    ui.label(
                                        RichText::new(format!("…{sn}…")).color(p.text).size(13.5),
                                    );
                                }
                                if ui.button("Abrir").clicked() {
                                    open = Some(s.id);
                                }
                            });
                            ui.add_space(8.0);
                        }
                    }
                    if !q.is_empty() && found == 0 {
                        ui.label(RichText::new("Nenhuma sessão encontrada.").color(p.muted));
                    }
                });
            if let Some(id) = open {
                self.view = View::Session(id);
            }
        });
    }

    pub fn saved_page(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let mut open = None;
        let mut remove = None;
        let mut unbookmark = None;
        let mut copy = None;
        page_frame().show(ui, |ui| {
            ui.label(RichText::new("Salvos").font(theme::strong(24.0)).color(p.text_strong));
            ui.add_space(12.0);
            egui::ScrollArea::vertical().auto_shrink([false, false]).show(ui, |ui| {
                theme::section_label(ui, p, "Conversas marcadas");
                let marked: Vec<&Session> = self.st.sessions.iter().filter(|s| s.bookmarked).collect();
                if marked.is_empty() {
                    ui.label(RichText::new("Clique com o botão direito numa sessão do menu lateral e escolha Marcar.").color(p.faint).size(13.5));
                }
                for s in marked {
                    ui.horizontal(|ui| {
                        if ui.link(RichText::new(&s.title).color(p.text_strong)).clicked() {
                            open = Some(s.id);
                        }
                        if theme::small_button(ui, p, "Tirar").clicked() {
                            unbookmark = Some(s.id);
                        }
                    });
                }
                ui.add_space(16.0);
                theme::section_label(ui, p, "Respostas salvas");
                if self.st.saved.is_empty() {
                    ui.label(RichText::new("Use o botão de salvar embaixo de uma resposta para guardar ela aqui.").color(p.faint).size(13.5));
                }
                for (i, item) in self.st.saved.iter().enumerate().rev() {
                    card(p).show(ui, |ui| {
                        ui.set_width(ui.available_width());
                        ui.label(RichText::new(tools::clip(&item.text, 1200)).color(p.text));
                        ui.horizontal(|ui| {
                            ui.label(RichText::new(format!("De {}", item.session_title)).color(p.muted).size(12.5));
                            if theme::small_button(ui, p, "Abrir conversa").clicked() {
                                open = Some(item.session);
                            }
                            if theme::small_button(ui, p, "Copiar").clicked() {
                                copy = Some(item.text.clone());
                            }
                            if theme::small_button(ui, p, "Apagar").clicked() {
                                remove = Some(i);
                            }
                        });
                    });
                    ui.add_space(8.0);
                }
            });
        });
        if let Some(id) = open {
            if self.st.session(id).is_some() {
                self.view = View::Session(id);
            }
        }
        if let Some(i) = remove {
            self.st.saved.remove(i);
        }
        if let Some(id) = unbookmark {
            if let Some(s) = self.st.session_mut(id) {
                s.bookmarked = false;
            }
        }
        if let Some(t) = copy {
            self.ctx.copy_text(t);
            self.notify("Copiado");
        }
    }

    pub fn settings_page(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let full = ui.max_rect();
        let nav_w = if full.width() < 760.0 { 196.0 } else { 250.0 };
        let nav = egui::Rect::from_min_size(full.min, egui::vec2(nav_w, full.height()));
        let content =
            egui::Rect::from_min_max(egui::pos2(full.left() + nav_w + 1.0, full.top()), full.max);
        ui.painter().line_segment(
            [
                egui::pos2(nav.right(), full.top()),
                egui::pos2(nav.right(), full.bottom()),
            ],
            Stroke::new(1.0_f32, p.panel_border),
        );
        let mut nav_ui =
            ui.new_child(egui::UiBuilder::new().max_rect(nav.shrink2(egui::vec2(16.0, 24.0))));
        nav_ui.label(
            RichText::new("Configurações")
                .font(theme::strong(22.0))
                .color(p.text_strong),
        );
        nav_ui.add_space(14.0);
        let groups: [(&str, &[(Section, &str)]); 4] = [
            (
                "IA",
                &[
                    (Section::LocalServer, "Motor do Open-LLMs"),
                    (Section::Providers, "Contas de IA"),
                    (Section::Agents, "Agente"),
                ],
            ),
            (
                "Extensões",
                &[
                    (Section::Mcp, "Servidores MCP"),
                    (Section::Skills, "Skills"),
                    (Section::Plugins, "Plugins"),
                ],
            ),
            (
                "Geral",
                &[
                    (Section::Account, "Conta"),
                    (Section::Appearance, "Aparência"),
                    (Section::Shortcuts, "Atalhos"),
                    (Section::Cleanup, "Limpeza"),
                ],
            ),
            ("", &[(Section::About, "Sobre e licenças")]),
        ];
        for (g, items) in groups {
            if !g.is_empty() {
                theme::section_label(&mut nav_ui, p, g);
            }
            for (sec, label) in items {
                if nav_item(&mut nav_ui, p, label, self.section == *sec) {
                    self.section = *sec;
                }
            }
            nav_ui.add_space(12.0);
        }
        let mut c = ui.new_child(egui::UiBuilder::new().max_rect(content));
        egui::ScrollArea::vertical()
            .id_salt(("settings", self.section as u8))
            .auto_shrink([false, false])
            .show(&mut c, |ui| {
                let pad = if content.width() < 560.0 { 20 } else { 40 };
                egui::Frame::new()
                    .inner_margin(Margin {
                        left: pad,
                        right: pad,
                        top: 28,
                        bottom: 24,
                    })
                    .show(ui, |ui| {
                        ui.set_width(
                            (content.width() - 2.0 * pad as f32 - 12.0).clamp(240.0, 780.0),
                        );
                        match self.section {
                            Section::Account => self.s_account(ui, p),
                            Section::Appearance => self.s_appearance(ui, p),
                            Section::Providers => self.s_providers(ui, p),
                            Section::LocalServer => self.s_engine(ui, p),
                            Section::Agents => self.s_agents(ui, p),
                            Section::Shortcuts => self.s_shortcuts(ui, p),
                            Section::Cleanup => self.s_cleanup(ui, p),
                            Section::About => self.s_about(ui, p),
                            Section::Mcp => self.s_mcp(ui, p),
                            Section::Skills => self.s_skills(ui, p),
                            Section::Plugins => self.s_plugins(ui, p),
                        }
                    });
            });
    }

    fn head(ui: &mut egui::Ui, p: &Palette, title: &str, desc: &str) {
        ui.label(
            RichText::new(title)
                .font(theme::strong(24.0))
                .color(p.text_strong),
        );
        ui.add_space(2.0);
        ui.label(RichText::new(desc).color(p.muted).size(14.0));
        ui.add_space(18.0);
    }

    fn card_title(ui: &mut egui::Ui, p: &Palette, title: &str) {
        ui.label(
            RichText::new(title)
                .font(theme::strong(15.0))
                .color(p.text_strong),
        );
        ui.add_space(6.0);
    }

    fn s_engine(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(ui, p, "Motor do Open-LLMs", "As IAs que rodam neste PC, sem internet depois de baixadas. O app liga o motor sozinho.");
        let mut restart = false;
        let mut open_dir = None;
        let running = self.engine.ready;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                let (txt, fg, bg) = if running {
                    ("LIGADO", p.ok_ink, p.ok_subtle)
                } else if self.engine.error.is_empty() {
                    ("LIGANDO", p.warn_ink, p.warn_subtle)
                } else {
                    ("DESLIGADO", p.danger_ink, p.danger_subtle)
                };
                theme::badge(ui, txt, fg, bg);
                if let Some(st) = &self.engine_status {
                    ui.label(
                        RichText::new(format!("versão {}", st.versao))
                            .color(p.text3)
                            .size(12.5),
                    );
                }
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    if theme::ghost_button(ui, p, "Religar o motor", true).clicked() {
                        restart = true;
                    }
                });
            });
            if !self.engine.error.is_empty() {
                ui.add_space(6.0);
                ui.label(
                    RichText::new(&self.engine.error)
                        .color(p.danger_ink)
                        .size(13.0),
                );
            }
            if let Some(st) = self.engine_status.clone() {
                ui.add_space(12.0);
                egui::Grid::new("pc")
                    .num_columns(2)
                    .spacing([24.0, 8.0])
                    .show(ui, |ui| {
                        let row = |ui: &mut egui::Ui, k: &str, v: String| {
                            ui.label(RichText::new(k).color(p.muted));
                            ui.add(egui::Label::new(RichText::new(v).color(p.text_strong)).wrap());
                            ui.end_row();
                        };
                        row(
                            ui,
                            "Processador",
                            format!("{} · {} núcleos lógicos", st.pc.cpu, st.pc.threads),
                        );
                        row(ui, "Memória RAM", format!("{:.0} GB", st.pc.ram_gb));
                        let aberta = self
                            .catalog
                            .iter()
                            .find(|m| m.id == st.ativa)
                            .map(|m| m.nome.clone())
                            .unwrap_or_else(|| {
                                if st.ativa.is_empty() {
                                    "nenhuma ainda".into()
                                } else {
                                    st.ativa.clone()
                                }
                            });
                        row(ui, "IA aberta", aberta);
                        if !st.fazendo.is_empty() {
                            row(ui, "Fazendo agora", st.fazendo.clone());
                        }
                    });
                ui.add_space(8.0);
                ui.label(RichText::new("Pasta").color(p.muted));
                ui.add(
                    egui::Label::new(
                        RichText::new(&st.pasta)
                            .font(theme::mono(12.5))
                            .color(p.text),
                    )
                    .wrap(),
                );
                ui.add_space(8.0);
                if theme::ghost_button(ui, p, "Abrir a pasta do Open-LLMs", true).clicked() {
                    open_dir = Some(st.pasta.clone());
                }
            }
        });
        ui.add_space(16.0);
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, "Como rodar as IAs");
            let before = self.st.motor;
            ui.radio_value(&mut self.st.motor, Motor::Auto, "Automático: o motor próprio do Open-LLMs quando a IA tem suporte, senão o llama.cpp");
            ui.radio_value(&mut self.st.motor, Motor::LlamaCpp, "Sempre o llama.cpp");
            if before != self.st.motor {
                self.notify("Vale a partir da próxima mensagem");
            }
        });
        ui.add_space(16.0);
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                Self::card_title(ui, p, "IAs do catálogo");
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    if !self.catalog_note.is_empty() && self.engine.error.is_empty() {
                        ui.label(RichText::new(&self.catalog_note).color(p.text3).size(12.5));
                    }
                });
            });
            ui.label(RichText::new("Escolha uma para usar nas conversas. Se ainda não estiver baixada, ela baixa sozinha na primeira mensagem.").color(p.muted).size(13.0));
            ui.add_space(8.0);
            let mut list = self.catalog.clone();
            list.sort_by_key(|m| (!m.baixada, m.cabe));
            let mut pick = None;
            for m in &list {
                let sel = self.st.model_provider == engine::PROVIDER && self.st.model == m.id;
                if self.catalog_row(ui, p, m, sel) {
                    pick = Some(m.id.clone());
                }
            }
            if let Some(id) = pick {
                self.st.model_provider = engine::PROVIDER.into();
                self.st.model = id;
                self.notify("IA escolhida");
            }
        });
        ui.add_space(16.0);
        self.memory_card(ui, p);
        if let Some(d) = open_dir {
            let _ = std::fs::create_dir_all(&d);
            tools::open_external(&d);
        }
        if restart {
            self.engine.stop();
            self.catalog.clear();
            self.engine_status = None;
            self.start_engine();
        }
    }

    /// A memoria: fatos que a IA lembra em toda conversa (o mesmo arquivo do terminal).
    fn memory_card(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let home = self
            .engine_status
            .as_ref()
            .map(|s| s.pasta.clone())
            .unwrap_or_default();
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, "Memória");
            ui.label(RichText::new("O que as IAs do Open-LLMs lembram sobre você em toda conversa. Fica só neste PC. Você também pode dizer no chat \"lembre que…\".").color(p.muted).size(13.0));
            ui.add_space(8.0);
            if home.is_empty() {
                ui.label(RichText::new("Aparece quando o motor estiver ligado.").color(p.text3).size(13.0));
                return;
            }
            let facts = engine::memory_load(&home);
            let mut del = None;
            if facts.is_empty() {
                ui.label(RichText::new("Nada guardado ainda.").color(p.text3).size(13.0));
            }
            for (i, f) in facts.iter().enumerate() {
                ui.horizontal(|ui| {
                    ui.label(RichText::new("•").color(p.text3));
                    ui.add(egui::Label::new(RichText::new(f).color(p.text)).wrap());
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        if theme::small_button(ui, p, "Esquecer").clicked() {
                            del = Some(i);
                        }
                    });
                });
            }
            ui.add_space(8.0);
            let mut add = false;
            ui.horizontal(|ui| {
                let r = ui.add(egui::TextEdit::singleline(&mut self.mem_input).margin(theme::FIELD).hint_text("Ex.: Prefiro respostas curtas").desired_width(ui.available_width() - 110.0));
                if r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter)) {
                    add = true;
                }
                if theme::primary_button(ui, p, "Guardar", !self.mem_input.trim().is_empty()).clicked() {
                    add = true;
                }
            });
            if let Some(i) = del {
                let mut f = facts.clone();
                f.remove(i);
                if let Err(e) = engine::memory_save(&home, &f) {
                    self.notify(format!("Não consegui apagar: {e}"));
                }
            }
            if add && !self.mem_input.trim().is_empty() {
                let text = std::mem::take(&mut self.mem_input);
                match engine::memory_add(&home, &text) {
                    Ok(true) => self.notify("Guardado"),
                    Ok(false) => self.notify("Isso já estava guardado"),
                    Err(e) => self.notify(format!("Não consegui guardar: {e}")),
                }
            }
        });
    }

    fn s_account(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Conta",
            "Seu nome e e-mail neste PC. O Open-LLMs não pede conta online.",
        );
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            egui::Grid::new("acct")
                .num_columns(2)
                .spacing([16.0, 10.0])
                .show(ui, |ui| {
                    ui.label("Nome");
                    ui.add(
                        egui::TextEdit::singleline(&mut self.st.user_name)
                            .margin(theme::FIELD)
                            .desired_width(320.0),
                    );
                    ui.end_row();
                    ui.label("E-mail");
                    ui.add(
                        egui::TextEdit::singleline(&mut self.st.user_email)
                            .margin(theme::FIELD)
                            .desired_width(320.0),
                    );
                    ui.end_row();
                });
        });
    }

    fn s_appearance(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(ui, p, "Aparência", "Como o Open-LLMs aparece neste PC.");
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                ui.label("Tema");
                let before = self.st.theme;
                ui.radio_value(&mut self.st.theme, ThemeChoice::Dark, "Escuro");
                ui.radio_value(&mut self.st.theme, ThemeChoice::Light, "Claro");
                if before != self.st.theme {
                    theme::apply(&self.ctx, self.st.theme == ThemeChoice::Dark);
                }
            });
            ui.add_space(6.0);
            ui.horizontal(|ui| {
                ui.label("Tamanho do texto");
                if ui
                    .add(egui::Slider::new(&mut self.st.zoom, 0.8..=1.5).step_by(0.05))
                    .changed()
                {
                    self.ctx.set_zoom_factor(self.st.zoom);
                }
            });
        });
    }

    fn s_shortcuts(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(ui, p, "Atalhos", "Teclas para ir mais rápido.");
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.label("Enviar a mensagem com");
            ui.radio_value(
                &mut self.st.send_key,
                SendKey::Enter,
                "Enter (Shift+Enter pula linha)",
            );
            ui.radio_value(
                &mut self.st.send_key,
                SendKey::CtrlEnter,
                "Ctrl+Enter (Enter pula linha)",
            );
            ui.add_space(10.0);
            egui::Grid::new("keys")
                .num_columns(2)
                .spacing([30.0, 8.0])
                .striped(true)
                .show(ui, |ui| {
                    for (k, d) in [
                        ("Ctrl+Shift+L", "Ir para a caixa de mensagem"),
                        (
                            "Shift+Tab",
                            "Trocar o modo do agente (na caixa de mensagem)",
                        ),
                        ("Ctrl+Shift+N / Ctrl+Shift+O", "Nova sessão"),
                        ("Ctrl+Shift+K", "Buscar nas sessões"),
                        ("Ctrl+Tab / Alt+↓", "Próxima sessão"),
                        ("Ctrl+Shift+Tab / Alt+↑", "Sessão anterior"),
                        ("Ctrl+Shift+S", "Mostrar ou esconder o menu lateral"),
                        ("Ctrl+,", "Abrir as Configurações"),
                        ("Ctrl+/", "Ver os atalhos"),
                        ("Ctrl+Enter", "Rodar uma célula do caderno"),
                        (
                            "/compact",
                            "Resumir a conversa para liberar espaço (também /smol e /condense)",
                        ),
                        ("@caminho", "Citar um arquivo: o conteúdo vai para o agente"),
                        ("/nome-da-skill", "Usar uma skill nesta mensagem"),
                    ] {
                        ui.label(RichText::new(k).font(theme::mono(13.0)));
                        ui.label(d);
                        ui.end_row();
                    }
                });
        });
    }

    fn s_cleanup(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(ui, p, "Limpeza", "Arquivar sessões antigas sozinho.");
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                theme::switch_label(
                    ui,
                    p,
                    &mut self.st.archive_inactive,
                    "Arquivar sessões paradas há mais de",
                );
                ui.add(egui::DragValue::new(&mut self.st.archive_after_days).range(1..=365));
                ui.label("dias");
            });
            ui.label(
                RichText::new("Confere quando o app abre.")
                    .color(p.text3)
                    .size(12.5),
            );
        });
    }

    fn s_about(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Sobre e licenças",
            "A versão do app, onde ficam os dados e quem fez as peças que ele usa.",
        );
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                let (r, _) = ui.allocate_exact_size(egui::vec2(40.0, 40.0), egui::Sense::hover());
                theme::logo(ui, r);
                ui.vertical(|ui| {
                    ui.label(
                        RichText::new(format!(
                            "Open-LLMs {}",
                            option_env!("OPEN_LLMS_VERSION").unwrap_or("(versão de teste)")
                        ))
                        .font(theme::strong(15.0))
                        .color(p.text_strong),
                    );
                    ui.label(
                        RichText::new(
                            "Código aberto, sob a licença MIT ou a Apache 2.0, à sua escolha.",
                        )
                        .color(p.muted)
                        .size(13.0),
                    );
                });
            });
            ui.add_space(10.0);
            let dir = data_dir();
            ui.label(RichText::new("Dados do app").color(p.muted).size(13.0));
            ui.add(
                egui::Label::new(
                    RichText::new(dir.display().to_string())
                        .font(theme::mono(12.5))
                        .color(p.text),
                )
                .wrap(),
            );
            ui.add_space(6.0);
            if theme::ghost_button(ui, p, "Abrir a pasta de dados", true).clicked() {
                let _ = std::fs::create_dir_all(&dir);
                tools::open_external(&dir.display().to_string());
            }
        });
        ui.add_space(16.0);
        self.updates_card(ui, p);
        ui.add_space(16.0);
        self.credits_card(ui, p);
    }

    /// Os projetos abertos que o app usa: um cartao por projeto, que abre a
    /// pagina dele; o motor das IAs vem em destaque.
    fn credits_card(&mut self, ui: &mut egui::Ui, p: &Palette) {
        struct Part {
            name: &'static str,
            what: &'static str,
            lic: &'static str,
            url: &'static str,
        }
        const fn part(
            name: &'static str,
            what: &'static str,
            lic: &'static str,
            url: &'static str,
        ) -> Part {
            Part {
                name,
                what,
                lic,
                url,
            }
        }
        let engine = part(
            "llama.cpp",
            "O motor que roda as IAs no seu PC, no formato GGUF.",
            "MIT",
            "https://github.com/ggml-org/llama.cpp",
        );
        let parts = [
            part(
                "egui e eframe",
                "A interface da janela",
                "MIT ou Apache 2.0",
                "https://github.com/emilk/egui",
            ),
            part(
                "rfd",
                "As janelas de abrir arquivo e pasta",
                "MIT",
                "https://github.com/PolyMeilex/rfd",
            ),
            part(
                "ureq",
                "As conversas com servidores e sites",
                "MIT ou Apache 2.0",
                "https://github.com/algesten/ureq",
            ),
            part(
                "serde e serde_json",
                "Guardar e ler os dados",
                "MIT ou Apache 2.0",
                "https://github.com/serde-rs/serde",
            ),
            part(
                "image",
                "A logo e as capturas de tela",
                "MIT ou Apache 2.0",
                "https://github.com/image-rs/image",
            ),
            part(
                "chrono",
                "Datas e horas",
                "MIT ou Apache 2.0",
                "https://github.com/chronotope/chrono",
            ),
            part(
                "sha2",
                "Conferir as atualizações baixadas",
                "MIT ou Apache 2.0",
                "https://github.com/RustCrypto/hashes",
            ),
            part(
                "getrandom",
                "Números aleatórios seguros para os logins",
                "MIT ou Apache 2.0",
                "https://github.com/rust-random/getrandom",
            ),
            part(
                "dirs",
                "Achar as pastas do sistema",
                "MIT ou Apache 2.0",
                "https://github.com/dirs-dev/dirs-rs",
            ),
            #[cfg(windows)]
            part(
                "Segoe UI e Segoe Fluent Icons",
                "Letras e ícones do Windows (não vêm no app)",
                "Microsoft",
                "",
            ),
            #[cfg(not(windows))]
            part(
                "Phosphor Icons",
                "Os ícones",
                "MIT",
                "https://phosphoricons.com",
            ),
        ];
        // o texto de um cartao, ja quebrado na largura: (nome, licenca, descricao)
        // a licenca cabe ao lado do nome, numa linha so?
        let fits = |ui: &egui::Ui, it: &Part, w: f32, main: bool| {
            let font = theme::strong(if main { 17.0 } else { 14.5 });
            let n = ui
                .painter()
                .layout_no_wrap(it.name.to_string(), font, p.text)
                .size()
                .x;
            let l = ui
                .painter()
                .layout_no_wrap(it.lic.to_string(), theme::strong(11.0), p.text)
                .size()
                .x;
            n + 26.0 + l + 16.0 <= w - 32.0
        };
        let texts = |ui: &egui::Ui, it: &Part, w: f32, main: bool, side: bool| {
            let lic = ui.painter().layout_no_wrap(
                it.lic.to_string(),
                theme::strong(11.0),
                if main { p.primary_ink } else { p.muted },
            );
            let inner_w = w - 32.0;
            let font = theme::strong(if main { 17.0 } else { 14.5 });
            let name = ui.painter().layout(
                it.name.to_string(),
                font,
                p.text_strong,
                if side { inner_w } else { inner_w - 22.0 },
            );
            let what = ui.painter().layout(
                it.what.to_string(),
                theme::body(if main { 13.5 } else { 12.5 }),
                if main { p.text } else { p.muted },
                inner_w,
            );
            (name, lic, what, side)
        };
        let tile_h = |ui: &egui::Ui, it: &Part, w: f32, main: bool, side: bool| {
            let (name, lic, what, side) = texts(ui, it, w, main, side);
            let below = if side { 0.0 } else { 10.0 + lic.size().y + 6.0 };
            (14.0 + name.size().y + 6.0 + what.size().y + below + 14.0).ceil()
        };
        // um cartao de projeto; devolve se foi clicado
        let tile = |ui: &mut egui::Ui, it: &Part, w: f32, h: f32, main: bool, side: bool| -> bool {
            let (rect, resp) = ui.allocate_exact_size(egui::vec2(w, h), egui::Sense::click());
            let link = !it.url.is_empty();
            let hov =
                ui.ctx()
                    .animate_bool_with_time(resp.id.with("hov"), link && resp.hovered(), 0.15);
            let painter = ui.painter_at(rect.expand(2.0));
            let fill = if main {
                p.primary_subtle
            } else {
                theme::lerp(p.chip, p.hover, hov)
            };
            let stroke = if main {
                theme::lerp(p.primary.gamma_multiply(0.45), p.primary, hov)
            } else {
                theme::lerp(p.panel_border, p.border_strong, hov)
            };
            painter.rect_filled(rect, egui::CornerRadius::same(12), fill);
            painter.rect_stroke(
                rect,
                egui::CornerRadius::same(12),
                egui::Stroke::new(1.0_f32, stroke),
                egui::StrokeKind::Inside,
            );
            let inner = rect.shrink2(egui::vec2(16.0, 14.0));
            let (name, lic, what, side) = texts(ui, it, w, main, side);
            let name_h = name.size().y;
            let what_h = what.size().y;
            // licenca: no canto, ou embaixo da descricao se nao couber ao lado do nome
            let pill_size = egui::vec2(lic.size().x + 16.0, lic.size().y + 6.0);
            let pill = if side {
                egui::Rect::from_min_size(
                    egui::pos2(inner.right() - pill_size.x, inner.top() - 1.0),
                    pill_size,
                )
            } else {
                egui::Rect::from_min_size(
                    egui::pos2(inner.left(), inner.top() + name_h + 6.0 + what_h + 10.0),
                    pill_size,
                )
            };
            painter.rect_filled(
                pill,
                egui::CornerRadius::same(255),
                if main {
                    p.primary.gamma_multiply(0.18)
                } else {
                    theme::lerp(p.chip, p.text, 0.08)
                },
            );
            if !main {
                painter.rect_stroke(
                    pill,
                    egui::CornerRadius::same(255),
                    egui::Stroke::new(1.0_f32, p.panel_border),
                    egui::StrokeKind::Inside,
                );
            }
            painter.galley(pill.center() - lic.size() / 2.0, lic, p.muted);
            // nome (e a setinha de link, ao lado da ultima linha do nome)
            let last = name
                .rows
                .last()
                .map(|r| (r.rect.width(), r.rect.center().y))
                .unwrap_or((name.size().x, name_h / 2.0));
            painter.galley(inner.left_top(), name, p.text_strong);
            if link {
                painter.text(
                    egui::pos2(inner.left() + last.0 + 6.0, inner.top() + last.1),
                    egui::Align2::LEFT_CENTER,
                    "↗",
                    theme::body(13.0),
                    p.text3.gamma_multiply(0.4 + 0.6 * hov),
                );
            }
            painter.galley(
                egui::pos2(inner.left(), inner.top() + name_h + 6.0),
                what,
                p.muted,
            );
            if link {
                resp.clone()
                    .on_hover_cursor(egui::CursorIcon::PointingHand)
                    .on_hover_text(it.url);
            }
            link && resp.clicked()
        };
        let mut open = None;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                ui.label(RichText::new("Créditos").font(theme::strong(15.0)).color(p.text_strong));
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    ui.label(RichText::new(format!("{} projetos abertos", parts.len() + 1)).color(p.text3).size(12.5));
                });
            });
            ui.add_space(2.0);
            ui.add(egui::Label::new(RichText::new("O Open-LLMs é feito em cima destes projetos. Obrigado a quem fez cada um. Clique para abrir a página do projeto.").color(p.muted).size(13.0)).wrap());
            ui.add_space(14.0);
            let full = ui.available_width();
            let side = fits(ui, &engine, full, true);
            let h = tile_h(ui, &engine, full, true, side);
            if tile(ui, &engine, full, h, true, side) {
                open = Some(engine.url);
            }
            ui.add_space(10.0);
            let gap = 10.0;
            let cols = if full > 900.0 { 3 } else if full > 440.0 { 2 } else { 1 };
            let w = ((full - gap * (cols as f32 - 1.0)) / cols as f32).floor();
            // a licenca fica no mesmo lugar em todos os cartoes da grade
            let side = parts.iter().all(|it| fits(ui, it, w, false));
            for row in parts.chunks(cols) {
                // a linha fica da altura do cartao mais alto dela
                let h = row.iter().map(|it| tile_h(ui, it, w, false, side)).fold(0.0, f32::max);
                ui.horizontal(|ui| {
                    ui.spacing_mut().item_spacing.x = gap;
                    for it in row {
                        if tile(ui, it, w, h, false, side) {
                            open = Some(it.url);
                        }
                    }
                });
                ui.add_space(gap - ui.spacing().item_spacing.y);
            }
            ui.add_space(8.0);
            ui.add(egui::Label::new(RichText::new("Cada IA tem a licença do seu fabricante; ela aparece na página da IA no catálogo.").color(p.text3).size(12.5)).wrap());
        });
        if let Some(u) = open {
            tools::open_external(u);
        }
        // --fim: a pagina ja rolada ate aqui (para as capturas de tela)
        if std::env::args().any(|a| a == "--fim") {
            ui.scroll_to_cursor(Some(egui::Align::BOTTOM));
        }
    }

    fn s_agents(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Agente",
            "As instruções com que cada modo do agente começa, e até onde ele vai sozinho.",
        );
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.horizontal(|ui| {
                ui.label("Passos seguidos antes de pausar");
                ui.add(egui::DragValue::new(&mut self.st.prompts.max_steps).range(1..=100));
            });
            for (label, text) in [
                (AgentMode::Code.label(), &mut self.st.prompts.code),
                (AgentMode::Plan.label(), &mut self.st.prompts.plan),
                (AgentMode::Ask.label(), &mut self.st.prompts.ask),
                (AgentMode::Debug.label(), &mut self.st.prompts.debug),
            ] {
                ui.add_space(10.0);
                ui.label(RichText::new(label).strong());
                ui.add(
                    egui::TextEdit::multiline(text)
                        .margin(theme::FIELD)
                        .desired_width(f32::INFINITY)
                        .desired_rows(4),
                );
            }
            ui.add_space(10.0);
            if theme::ghost_button(ui, p, "Voltar às instruções padrão", true).clicked() {
                let steps = self.st.prompts.max_steps;
                self.st.prompts = Prompts::default();
                self.st.prompts.max_steps = steps;
            }
        });
    }

    fn s_providers(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Contas de IA",
            "Conecte as suas contas de serviços de IA para usar as IAs deles nas conversas, junto com as deste PC.",
        );
        // o motor deste PC
        let mut go_engine = false;
        if let Some(pr) = self
            .st
            .providers
            .iter_mut()
            .find(|pr| pr.id == engine::PROVIDER)
        {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.horizontal(|ui| {
                    theme::switch(ui, p, &mut pr.enabled);
                    ui.label(RichText::new(&pr.name).font(theme::strong(15.0)).color(p.text_strong));
                    theme::badge(ui, "NESTE PC", p.primary_ink, p.primary_subtle);
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        if theme::ghost_button(ui, p, "Ver o motor e as IAs", true).clicked() {
                            go_engine = true;
                        }
                    });
                });
                ui.label(RichText::new("Liga sozinho com o app. As IAs ficam no seu PC e não mandam nada para a internet.").color(p.muted).size(13.0));
            });
        }
        ui.add_space(22.0);
        theme::section_label(ui, p, "Contas");
        ui.add_space(4.0);
        let mut act: Option<(&'static str, u8)> = None; // 0 abrir, 1 fechar, 2 conectar, 3 entrar, 4 desconectar, 5 pagina, 6 usar
        card(p).inner_margin(egui::Margin::symmetric(0, 6)).show(ui, |ui| {
            ui.set_width(ui.available_width());
            for (n, sv) in crate::accounts::SERVICES.iter().enumerate() {
                let Some(pr) = self.st.provider(sv.id) else { continue };
                let plan = pr.kind == ProviderKind::ChatGptPlan;
                let connected = pr.enabled
                    && if plan {
                        self.chatgpt_email.is_some()
                    } else {
                        !pr.api_key.trim().is_empty() || (sv.id == crate::hf::PROVIDER && self.hf_user.is_some())
                    };
                let models = pr.models.len();
                let busy = self.acct_busy.as_deref() == Some(sv.id);
                let open = !connected && self.acct_open.as_deref() == Some(sv.id);
                if n > 0 {
                    let r = ui.available_rect_before_wrap();
                    ui.painter().hline(r.left() + 20.0..=r.right() - 20.0, r.top(), Stroke::new(1.0_f32, p.panel_border));
                }
                egui::Frame::new().inner_margin(egui::Margin::symmetric(20, 12)).show(ui, |ui| {
                    ui.set_width(ui.available_width());
                    ui.horizontal(|ui| {
                        // a logo da marca num quadrado branco, como icone de app
                        let (r, _) = ui.allocate_exact_size(egui::vec2(38.0, 38.0), egui::Sense::hover());
                        ui.painter().rect(r, CornerRadius::same(10), egui::Color32::WHITE, Stroke::new(1.0_f32, if p.dark { egui::Color32::TRANSPARENT } else { p.panel_border }), egui::StrokeKind::Inside);
                        egui::Image::from_bytes(format!("bytes://logo-{}.svg", sv.id), sv.logo)
                            .fit_to_exact_size(egui::vec2(22.0, 22.0))
                            .paint_at(ui, egui::Rect::from_center_size(r.center(), egui::vec2(22.0, 22.0)));
                        ui.add_space(6.0);
                        ui.vertical(|ui| {
                            ui.add_space(1.0);
                            ui.label(RichText::new(sv.name).font(theme::strong(15.0)).color(p.text_strong));
                            let who = if plan { &self.chatgpt_email } else if sv.id == crate::hf::PROVIDER && pr.api_key.trim().is_empty() { &self.hf_user } else { &None };
                            let sub = match (who, connected) {
                                (Some(e), true) if !e.is_empty() => e.clone(),
                                _ => sv.blurb.to_string(),
                            };
                            ui.label(RichText::new(sub).color(p.muted).size(13.0));
                        });
                        ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                            if connected {
                                if theme::small_button(ui, p, "Desconectar").clicked() {
                                    act = Some((sv.id, 4));
                                }
                                if models > 0 && theme::small_button(ui, p, "Usar").on_hover_text("Escolher uma IA desta conta para as conversas").clicked() {
                                    act = Some((sv.id, 6));
                                }
                                ui.label(RichText::new(format!("{models} IAs")).color(p.text3).size(12.5));
                                theme::badge(ui, "CONECTADA", p.ok_ink, p.ok_subtle);
                            } else if busy {
                                ui.label(RichText::new(if sv.login { "Esperando o login no navegador…" } else { "Conferindo a chave…" }).color(p.muted).size(13.0));
                                ui.add(egui::Spinner::new().size(16.0).color(p.primary_ink));
                            } else if open {
                                if theme::small_button(ui, p, "Cancelar").clicked() {
                                    act = Some((sv.id, 1));
                                }
                            } else if theme::ghost_button(ui, p, if plan || (sv.login && (sv.id != crate::hf::PROVIDER || crate::hf::can_login())) { "Entrar" } else { "Conectar" }, true).clicked() {
                                act = Some((sv.id, 0));
                            }
                        });
                    });
                    if open || (busy && !connected) {
                        ui.add_space(10.0);
                        ui.horizontal(|ui| {
                            ui.add_space(48.0);
                            ui.vertical(|ui| {
                                if plan {
                                    ui.add(egui::Label::new(RichText::new("Você entra com a sua conta do ChatGPT e as conversas usam o limite de uso do seu plano Plus ou Pro. Sem chave e sem custo extra.").color(p.text).size(13.5)).wrap());
                                    ui.add_space(8.0);
                                    if theme::primary_button(ui, p, "Continuar com o ChatGPT  ↗", !busy).clicked() {
                                        act = Some((sv.id, 3));
                                    }
                                    if let Some(e) = self.acct_err.get(sv.id) {
                                        ui.add_space(6.0);
                                        ui.add(egui::Label::new(RichText::new(e).color(p.danger_ink).size(12.5)).wrap());
                                    }
                                    ui.add_space(6.0);
                                    ui.add(egui::Label::new(RichText::new("Vale para contas Plus e Pro. O limite é o mesmo dos outros apps em que você entra com o ChatGPT. O acesso fica guardado só neste PC.").color(p.text3).size(12.0)).wrap());
                                    return;
                                }
                                let can_login = sv.id != crate::hf::PROVIDER || crate::hf::can_login();
                                if sv.login && can_login {
                                    ui.label(RichText::new(format!("Você entra no site do {} e autoriza o Open-LLMs, sem copiar chave.", sv.name)).color(p.text).size(13.5));
                                    ui.add_space(8.0);
                                    if theme::primary_button(ui, p, &format!("Entrar com a conta {}  ↗", sv.name), !busy).clicked() {
                                        act = Some((sv.id, 3));
                                    }
                                    ui.add_space(12.0);
                                    ui.label(RichText::new("Ou, se já tiver uma chave, cole aqui:").color(p.muted).size(13.0));
                                } else {
                                    ui.label(RichText::new(format!("1. Crie uma chave na página da {}.", sv.name)).color(p.text).size(13.5));
                                    ui.add_space(6.0);
                                    if theme::ghost_button(ui, p, "Abrir a página de chaves  ↗", true).clicked() {
                                        act = Some((sv.id, 5));
                                    }
                                    ui.add_space(12.0);
                                    ui.label(RichText::new("2. Cole a chave aqui:").color(p.text).size(13.5));
                                }
                                ui.add_space(6.0);
                                ui.horizontal(|ui| {
                                    let hint = if sv.key_hint.is_empty() { "cole a chave".to_string() } else { format!("cole a chave ({})", sv.key_hint) };
                                    let field = ui.add_enabled(!busy, egui::TextEdit::singleline(&mut self.acct_key).password(true).margin(theme::FIELD).desired_width((ui.available_width() - 120.0).clamp(160.0, 360.0)).hint_text(hint));
                                    let enter = field.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter));
                                    if (theme::primary_button(ui, p, "Conectar", !busy && !self.acct_key.trim().is_empty()).clicked() || enter) && !busy {
                                        act = Some((sv.id, 2));
                                    }
                                });
                                if let Some(e) = self.acct_err.get(sv.id) {
                                    ui.add_space(6.0);
                                    ui.add(egui::Label::new(RichText::new(e).color(p.danger_ink).size(12.5)).wrap());
                                }
                                ui.add_space(6.0);
                                ui.label(RichText::new(format!("A chave fica guardada só neste PC e só é usada para falar com a {}. O uso é cobrado na sua conta {}{}.", sv.name, sv.name, if sv.id == crate::hf::PROVIDER { " (contas PRO têm US$ 2 por mês incluídos)" } else { "" })).color(p.text3).size(12.0));
                            });
                        });
                    } else if let Some(e) = self.acct_err.get(sv.id).filter(|_| !connected) {
                        ui.label(RichText::new(e).color(p.danger_ink).size(12.5));
                    }
                });
            }
        });
        if let Some((id, a)) = act {
            match a {
                0 => {
                    self.acct_open = Some(id.into());
                    self.acct_key.clear();
                    self.acct_err.remove(id);
                }
                1 => {
                    self.acct_open = None;
                    self.acct_key.clear();
                }
                2 => {
                    let k = std::mem::take(&mut self.acct_key);
                    self.connect_account(id, k);
                }
                3 if id == crate::chatgpt::PROVIDER => self.login_chatgpt(),
                3 => self.login_account(id),
                4 => self.disconnect_account(id),
                5 => {
                    if let Some(sv) = crate::accounts::service(id) {
                        crate::tools::open_external(sv.keys_url);
                    }
                }
                _ => {
                    if let Some(m) = self
                        .st
                        .provider(id)
                        .and_then(|pr| pr.models.first().cloned())
                    {
                        self.st.model_provider = id.into();
                        self.st.model = m;
                        self.notify(
                            "IA escolhida: troque quando quiser no menu de IAs da conversa",
                        );
                    }
                }
            }
        }
        ui.add_space(8.0);
        ui.add(egui::Label::new(RichText::new("A Anthropic não deixa outros apps usarem o login do Claude (planos Pro e Max): com ela, use uma chave da API. O ChatGPT tem login oficial para apps de código aberto como o Open-LLMs.").color(p.text3).size(12.0)).wrap());
        // servidores que a pessoa mesma configura
        ui.add_space(22.0);
        theme::section_label(ui, p, "Outros servidores");
        ui.add(egui::Label::new(RichText::new("Qualquer servidor no formato da API de chat da OpenAI ou da API de mensagens da Anthropic, neste PC ou na internet.").color(p.muted).size(13.0)).wrap());
        ui.add_space(8.0);
        let mut remove = None;
        let mut refresh = None;
        let mut use_it = None;
        for (i, pr) in self.st.providers.iter_mut().enumerate() {
            if pr.id == engine::PROVIDER || crate::accounts::service(&pr.id).is_some() {
                continue;
            }
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.horizontal(|ui| {
                    theme::switch(ui, p, &mut pr.enabled);
                    ui.add(
                        egui::TextEdit::singleline(&mut pr.name)
                            .margin(theme::FIELD)
                            .desired_width(220.0)
                            .font(theme::strong(15.0)),
                    );
                    egui::ComboBox::from_id_salt(("kind", i))
                        .selected_text(pr.kind.label())
                        .width(250.0)
                        .show_ui(ui, |ui| {
                            ui.selectable_value(
                                &mut pr.kind,
                                ProviderKind::OpenAiCompatible,
                                ProviderKind::OpenAiCompatible.label(),
                            );
                            ui.selectable_value(
                                &mut pr.kind,
                                ProviderKind::AnthropicMessages,
                                ProviderKind::AnthropicMessages.label(),
                            );
                        });
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        if theme::small_button(ui, p, "Apagar").clicked() {
                            remove = Some(i);
                        }
                    });
                });
                ui.add_space(4.0);
                egui::Grid::new(("prov", i))
                    .num_columns(2)
                    .spacing([12.0, 8.0])
                    .show(ui, |ui| {
                        ui.label("Endereço");
                        ui.add(
                            egui::TextEdit::singleline(&mut pr.base_url)
                                .margin(theme::FIELD)
                                .desired_width((ui.available_width() - 8.0).clamp(160.0, 420.0)),
                        );
                        ui.end_row();
                        ui.label("Chave da API");
                        ui.add(
                            egui::TextEdit::singleline(&mut pr.api_key)
                                .margin(theme::FIELD)
                                .password(true)
                                .desired_width((ui.available_width() - 8.0).clamp(160.0, 420.0))
                                .hint_text("se o servidor pedir"),
                        );
                        ui.end_row();
                    });
                let url = pr.base_url.trim();
                if !(url.starts_with("http://") || url.starts_with("https://")) {
                    ui.label(
                        RichText::new("O endereço precisa começar com http:// ou https://")
                            .color(p.danger_ink)
                            .size(12.5),
                    );
                }
                ui.add_space(4.0);
                ui.horizontal(|ui| {
                    if ui.button("Buscar IAs").clicked() {
                        refresh = Some(pr.id.clone());
                    }
                    let status = self
                        .model_status
                        .get(&pr.id)
                        .cloned()
                        .unwrap_or_else(|| format!("{} IAs conhecidas", pr.models.len()));
                    ui.label(RichText::new(status).color(p.text3).size(12.5));
                    if let Some(first) = pr.models.first() {
                        if theme::small_button(ui, p, "Usar a primeira").clicked() {
                            use_it = Some((pr.id.clone(), first.clone()));
                        }
                    }
                });
            });
            ui.add_space(12.0);
        }
        if theme::ghost_button(ui, p, "+ Adicionar servidor", true).clicked() {
            let taken: Vec<String> = self.st.providers.iter().map(|p| p.id.clone()).collect();
            let id = slug("Servidor", &taken);
            self.st.providers.push(Provider {
                id,
                name: "Meu servidor".into(),
                kind: ProviderKind::OpenAiCompatible,
                base_url: "http://localhost:8000/v1".into(),
                api_key: String::new(),
                models: Vec::new(),
                enabled: true,
            });
        }
        if let Some(i) = remove {
            self.st.providers.remove(i);
        }
        if let Some(id) = refresh {
            self.refresh_models(&id);
        }
        if let Some((pid, m)) = use_it {
            self.st.model_provider = pid;
            self.st.model = m;
            self.notify("IA escolhida");
        }
        if go_engine {
            self.section = Section::LocalServer;
        }
    }
}

/// Item do menu das configuracoes: fundo azul suave e texto azul quando aberto.
fn nav_item(ui: &mut egui::Ui, p: &Palette, label: &str, selected: bool) -> bool {
    let (rect, resp) =
        ui.allocate_exact_size(egui::vec2(ui.available_width(), 34.0), egui::Sense::click());
    let hov = ui
        .ctx()
        .animate_bool_with_time(resp.id, resp.hovered(), 0.15);
    let fill = if selected {
        p.primary_subtle
    } else {
        theme::lerp(egui::Color32::TRANSPARENT, p.hover, hov)
    };
    ui.painter().rect_filled(rect, CornerRadius::same(8), fill);
    let (font, col) = if selected {
        (theme::strong(14.0), p.primary_ink)
    } else {
        (theme::body(14.0), p.text)
    };
    ui.painter().text(
        egui::pos2(rect.left() + 12.0, rect.center().y),
        egui::Align2::LEFT_CENTER,
        label,
        font,
        col,
    );
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
        .clicked()
}

/// Nome de servidor MCP sem espacos nem barra (a barra separa servidor/ferramenta).
fn server_name(s: &str) -> String {
    s.trim()
        .chars()
        .map(|c| {
            if c.is_whitespace() || c == '/' {
                '-'
            } else {
                c
            }
        })
        .collect()
}

impl App {
    fn s_mcp(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Servidores MCP",
            "Ferramentas de outros programas para o agente usar: um programa deste PC ou um endereço na internet.",
        );
        let all = self.mcp_all();
        let mut toggle = None;
        let mut reconnect = None;
        let mut edit = None;
        let mut remove = None;
        let mut login = None;
        let mut logout = None;
        if all.is_empty() {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.label(RichText::new("Nenhum servidor ainda.").color(p.text_strong).strong());
                ui.add(egui::Label::new(RichText::new("Adicione um embaixo, ou instale um plugin que já traga servidores. Quando um servidor está ligado, o agente vê as ferramentas dele e pode usá-las com a sua aprovação.").color(p.muted).size(13.0)).wrap());
            });
            ui.add_space(12.0);
        }
        for s in &all {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.horizontal(|ui| {
                    if s.plugin.is_empty() {
                        let mut on = s.enabled;
                        if theme::switch(ui, p, &mut on)
                            .on_hover_text("Ligar ou desligar")
                            .changed()
                        {
                            toggle = Some((s.name.clone(), on));
                        }
                    }
                    ui.label(
                        RichText::new(&s.name)
                            .font(theme::strong(15.0))
                            .color(p.text_strong),
                    );
                    if !s.plugin.is_empty() {
                        theme::badge(
                            ui,
                            &format!("PLUGIN {}", s.plugin.to_uppercase()),
                            p.primary_ink,
                            p.primary_subtle,
                        );
                    }
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        match self.mcp_status.get(&s.name) {
                            Some(McpState::Ready(_)) => {
                                theme::badge(ui, "LIGADO", p.ok_ink, p.ok_subtle)
                            }
                            Some(McpState::Connecting) => {
                                theme::badge(ui, "LIGANDO", p.warn_ink, p.warn_subtle)
                            }
                            Some(McpState::Failed(_)) => {
                                theme::badge(ui, "ERRO", p.danger_ink, p.danger_subtle)
                            }
                            Some(McpState::NeedsLogin(_)) | Some(McpState::LoggingIn) => {
                                theme::badge(ui, "PRECISA ENTRAR", p.warn_ink, p.warn_subtle)
                            }
                            None => theme::badge(ui, "DESLIGADO", p.muted, p.chip),
                        };
                    });
                });
                ui.add(
                    egui::Label::new(
                        RichText::new(s.display())
                            .font(theme::mono(12.5))
                            .color(p.text),
                    )
                    .wrap(),
                );
                let n = crate::mcp::env_pairs(&s.env).len();
                if n > 0 {
                    let what = match (s.is_http(), n == 1) {
                        (true, true) => "cabeçalho",
                        (true, false) => "cabeçalhos",
                        (false, true) => "variável",
                        (false, false) => "variáveis",
                    };
                    ui.label(
                        RichText::new(format!("{n} {what} (os valores ficam escondidos)"))
                            .color(p.text3)
                            .size(12.5),
                    );
                }
                match self.mcp_status.get(&s.name) {
                    Some(McpState::Ready(tools)) => {
                        egui::CollapsingHeader::new(
                            RichText::new(format!(
                                "{} ferramenta{}",
                                tools.len(),
                                if tools.len() == 1 { "" } else { "s" }
                            ))
                            .color(p.ok_ink)
                            .size(13.0),
                        )
                        .id_salt(("mcp-tools", &s.name))
                        .show(ui, |ui| {
                            for (t, d) in tools {
                                ui.horizontal_wrapped(|ui| {
                                    ui.label(
                                        RichText::new(t)
                                            .font(theme::mono(12.5))
                                            .color(p.text_strong),
                                    );
                                    if !d.is_empty() {
                                        let d: String = d.chars().take(160).collect();
                                        ui.label(RichText::new(d).color(p.muted).size(12.5));
                                    }
                                });
                            }
                        });
                    }
                    Some(McpState::Connecting) => {
                        ui.horizontal(|ui| {
                            ui.spinner();
                            ui.label(
                                RichText::new("Ligando… (na primeira vez pode baixar o programa)")
                                    .color(p.muted)
                                    .size(12.5),
                            );
                        });
                    }
                    Some(McpState::NeedsLogin(_)) => {
                        ui.add(
                            egui::Label::new(
                                RichText::new("Este servidor pede login com a sua conta. O login abre no navegador; o app só guarda, neste PC, o acesso que o servidor devolve.")
                                    .color(p.muted)
                                    .size(12.5),
                            )
                            .wrap(),
                        );
                        ui.add_space(6.0);
                        if theme::primary_button(ui, p, "Entrar com a sua conta", true).clicked() {
                            login = Some(s.name.clone());
                        }
                    }
                    Some(McpState::LoggingIn) => {
                        ui.horizontal(|ui| {
                            ui.spinner();
                            ui.label(
                                RichText::new("Termine o login no navegador que abriu (até 5 minutos)…")
                                    .color(p.muted)
                                    .size(12.5),
                            );
                        });
                    }
                    Some(McpState::Failed(e)) => {
                        ui.add(
                            egui::Label::new(
                                RichText::new(format!("Não ligou: {e}"))
                                    .color(p.danger_ink)
                                    .size(12.5),
                            )
                            .wrap(),
                        );
                    }
                    None => {}
                }
                ui.add_space(4.0);
                ui.horizontal(|ui| {
                    if s.enabled && theme::small_button(ui, p, "Religar").clicked() {
                        reconnect = Some(s.name.clone());
                    }
                    if s.is_http()
                        && crate::mcp_auth::has_login(&s.command)
                        && theme::small_button(ui, p, "Sair da conta").clicked()
                    {
                        logout = Some(s.name.clone());
                    }
                    if s.plugin.is_empty() {
                        if theme::small_button(ui, p, "Editar").clicked() {
                            edit = Some(s.clone());
                        }
                        if theme::small_button(ui, p, "Apagar").clicked() {
                            remove = Some(s.name.clone());
                        }
                    } else {
                        ui.label(
                            RichText::new("Vem do plugin: ligue ou desligue em Plugins.")
                                .color(p.text3)
                                .size(12.5),
                        );
                    }
                });
            });
            ui.add_space(12.0);
        }
        if let Some((name, on)) = toggle {
            if let Some(s) = self.st.mcp_servers.iter_mut().find(|s| s.name == name) {
                s.enabled = on;
            }
            self.dirty_save();
            self.sync_mcp();
        }
        if let Some(n) = reconnect {
            self.reconnect_mcp(&n);
        }
        if let Some(n) = login {
            self.mcp_login(&n);
        }
        if let Some(n) = logout {
            self.mcp_logout(&n);
            self.notify(format!("Saí da conta em {n}"));
        }
        if let Some(s) = edit {
            self.mcp_form = crate::app::McpForm {
                name: s.name.clone(),
                command: s.command.clone(),
                env: s.env.clone(),
                editing: Some(s.name),
                error: String::new(),
            };
        }
        if let Some(n) = remove {
            self.st.mcp_servers.retain(|s| s.name != n);
            self.dirty_save();
            self.sync_mcp();
            self.notify(format!("Servidor {n} apagado"));
        }
        self.mcp_form_card(ui, p);
    }

    fn mcp_form_card(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let editing = self.mcp_form.editing.clone();
        let mut save = false;
        let mut cancel = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, if editing.is_some() { "Editar servidor" } else { "Adicionar servidor" });
            let w = (ui.available_width() - 150.0).clamp(160.0, 520.0);
            let f = &mut self.mcp_form;
            egui::Grid::new("mcp-form").num_columns(2).spacing([12.0, 8.0]).show(ui, |ui| {
                ui.label("Nome");
                ui.add(egui::TextEdit::singleline(&mut f.name).margin(theme::FIELD).desired_width(w).hint_text("arquivos"));
                ui.end_row();
                ui.label("Comando ou endereço");
                ui.add(egui::TextEdit::singleline(&mut f.command).margin(theme::FIELD).desired_width(w).font(theme::mono(13.0)).hint_text("npx -y @modelcontextprotocol/server-filesystem C:\\pasta"));
                ui.end_row();
                ui.label("Variáveis");
                ui.add(egui::TextEdit::multiline(&mut f.env).margin(theme::FIELD).desired_width(w).desired_rows(2).font(theme::mono(13.0)).hint_text("NOME=valor, uma por linha (opcional)"));
                ui.end_row();
            });
            ui.add_space(4.0);
            ui.add(egui::Label::new(RichText::new("Um programa deste PC fala com o app pelo terminal; um endereço http(s) fala pela internet, e aí as variáveis viram cabeçalhos (ex.: Authorization: Bearer sua-chave). Tudo fica guardado só neste PC.").color(p.text3).size(12.5)).wrap());
            if !f.error.is_empty() {
                ui.label(RichText::new(&f.error).color(p.danger_ink).size(12.5));
            }
            ui.add_space(6.0);
            ui.horizontal(|ui| {
                if theme::primary_button(ui, p, if editing.is_some() { "Salvar e religar" } else { "Adicionar e ligar" }, true).clicked() {
                    save = true;
                }
                if editing.is_some() && theme::ghost_button(ui, p, "Cancelar", true).clicked() {
                    cancel = true;
                }
            });
        });
        if cancel {
            self.mcp_form = Default::default();
        }
        if save {
            let name = server_name(&self.mcp_form.name);
            let command = self.mcp_form.command.trim().to_string();
            let taken = self
                .mcp_all()
                .iter()
                .any(|s| s.name == name && Some(&s.name) != editing.as_ref());
            self.mcp_form.error = if name.is_empty() {
                "Dê um nome ao servidor.".into()
            } else if command.is_empty() {
                "Falta o comando ou o endereço.".into()
            } else if taken {
                format!("Já existe um servidor chamado {name}.")
            } else {
                String::new()
            };
            if self.mcp_form.error.is_empty() {
                let mut cfg = crate::mcp::ServerCfg::new(&name, &command);
                cfg.env = self.mcp_form.env.trim().to_string();
                match &editing {
                    Some(old) => {
                        if let Some(s) = self.st.mcp_servers.iter_mut().find(|s| &s.name == old) {
                            *s = cfg;
                        }
                        self.drop_mcp_pub(old);
                    }
                    None => self.st.mcp_servers.push(cfg),
                }
                self.mcp_form = Default::default();
                self.dirty_save();
                self.sync_mcp();
            }
        }
    }

    fn s_skills(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Skills",
            "Instruções prontas que o agente lê quando a tarefa pede. Cada skill é uma pasta com um arquivo SKILL.md.",
        );
        if self.ctx.input(|i| i.time) - self.ext_scanned > 2.0 {
            self.refresh_ext();
        }
        let mut toggle = None;
        let mut open = None;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            if self.skills.is_empty() {
                ui.label(RichText::new("Nenhuma skill ainda.").color(p.text_strong).strong());
                ui.add(egui::Label::new(RichText::new("Crie uma embaixo, importe uma pasta ou instale um plugin que traga skills.").color(p.muted).size(13.0)).wrap());
            }
            for (i, s) in self.skills.iter().enumerate() {
                if i > 0 {
                    ui.add_space(6.0);
                    ui.separator();
                    ui.add_space(6.0);
                }
                ui.horizontal(|ui| {
                    let mut on = !self.st.skills_off.contains(&s.name);
                    if theme::switch(ui, p, &mut on).on_hover_text("Ligar ou desligar").changed() {
                        toggle = Some((s.name.clone(), on));
                    }
                    ui.label(RichText::new(&s.name).font(theme::strong(14.5)).color(p.text_strong));
                    theme::badge(ui, &s.origin.to_uppercase(), p.primary_ink, p.primary_subtle);
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        if theme::small_button(ui, p, "Abrir pasta").clicked() {
                            open = Some(s.dir.clone());
                        }
                    });
                });
                if !s.description.is_empty() {
                    ui.add(egui::Label::new(RichText::new(&s.description).color(p.muted).size(13.0)).wrap());
                }
            }
        });
        if let Some((name, on)) = toggle {
            self.st.skills_off.retain(|n| n != &name);
            if !on {
                self.st.skills_off.push(name);
            }
            self.dirty_save();
        }
        if let Some(d) = open {
            tools::open_external(&d.display().to_string());
        }
        ui.add_space(16.0);
        let mut create = false;
        let mut import = false;
        let mut open_dir = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, "Nova skill");
            ui.horizontal(|ui| {
                let w = (ui.available_width() - 90.0).clamp(160.0, 460.0);
                let r = ui.add(egui::TextEdit::singleline(&mut self.new_skill).margin(theme::FIELD).desired_width(w).hint_text("nome da skill, ex.: revisar-texto"));
                let enter = r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter));
                let ok = !self.new_skill.trim().is_empty();
                if theme::primary_button(ui, p, "Criar", ok).clicked() || (enter && ok) {
                    create = true;
                }
            });
            ui.add_space(8.0);
            ui.horizontal_wrapped(|ui| {
                if theme::ghost_button(ui, p, "Importar uma pasta…", true).clicked() {
                    import = true;
                }
                if theme::ghost_button(ui, p, "Abrir a pasta das skills", true).clicked() {
                    open_dir = true;
                }
            });
            ui.add_space(6.0);
            ui.add(egui::Label::new(RichText::new("Também valem as skills da pasta .open-llms/skills de cada projeto. No chat, escreva /nome-da-skill no começo da mensagem para usar uma de propósito.").color(p.text3).size(12.5)).wrap());
        });
        if create {
            match crate::skills::create(&self.new_skill) {
                Ok(d) => {
                    self.new_skill.clear();
                    tools::open_external(&d.join("SKILL.md").display().to_string());
                    self.notify("Skill criada: preencha o SKILL.md que abriu");
                    self.refresh_ext();
                }
                Err(e) => self.notify(format!("Não consegui criar: {e}")),
            }
        }
        if import {
            if let Some(d) = rfd::FileDialog::new()
                .set_title("Pasta da skill (com SKILL.md)")
                .pick_folder()
            {
                match crate::skills::import(&d) {
                    Ok(n) => {
                        self.notify(format!("Skill {n} importada"));
                        self.refresh_ext();
                    }
                    Err(e) => self.notify(e),
                }
            }
        }
        if open_dir {
            let d = crate::skills::user_dir();
            let _ = std::fs::create_dir_all(&d);
            tools::open_external(&d.display().to_string());
        }
    }

    fn s_plugins(&mut self, ui: &mut egui::Ui, p: &Palette) {
        Self::head(
            ui,
            p,
            "Plugins",
            "Pacotes que juntam skills e servidores MCP. Instale de um repositório Git ou de uma pasta.",
        );
        if self.ctx.input(|i| i.time) - self.ext_scanned > 2.0 {
            self.refresh_ext();
        }
        let mut from_git = false;
        let mut from_folder = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, "Instalar");
            ui.horizontal(|ui| {
                ui.add(
                    egui::TextEdit::singleline(&mut self.plugin_url)
                        .margin(theme::FIELD)
                        .desired_width((ui.available_width() - 150.0).clamp(180.0, 460.0))
                        .hint_text("https://github.com/pessoa/plugin"),
                );
                if self.plugin_busy {
                    ui.spinner();
                    ui.label(RichText::new("Baixando…").color(p.muted));
                } else if theme::primary_button(
                    ui,
                    p,
                    "Instalar do Git",
                    !self.plugin_url.trim().is_empty(),
                )
                .clicked()
                {
                    from_git = true;
                }
            });
            ui.add_space(8.0);
            if theme::ghost_button(ui, p, "Instalar de uma pasta…", !self.plugin_busy).clicked() {
                from_folder = true;
            }
            if !self.plugin_note.is_empty() {
                ui.add_space(4.0);
                ui.add(
                    egui::Label::new(
                        RichText::new(&self.plugin_note)
                            .color(p.danger_ink)
                            .size(12.5),
                    )
                    .wrap(),
                );
            }
        });
        if from_git {
            self.plugin_busy = true;
            self.plugin_note.clear();
            let url = self.plugin_url.clone();
            let tx = self.tx.clone();
            let ctx = self.ctx.clone();
            std::thread::spawn(move || {
                let r = crate::plugins::install_git(&url);
                let _ = tx.send(crate::app::Bg::PluginInstalled(r));
                ctx.request_repaint();
            });
        }
        if from_folder {
            if let Some(d) = rfd::FileDialog::new()
                .set_title("Pasta do plugin")
                .pick_folder()
            {
                let r = crate::plugins::install_folder(&d);
                let _ = self.tx.send(crate::app::Bg::PluginInstalled(r));
            }
        }
        ui.add_space(16.0);
        let mut toggle = None;
        let mut remove = None;
        let mut open = None;
        if self.plugins.is_empty() {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.label(RichText::new("Nenhum plugin instalado.").color(p.text_strong).strong());
                ui.add(egui::Label::new(RichText::new("Um plugin é uma pasta com um plugin.json, uma pasta skills/ e, se quiser, servidores MCP:").color(p.muted).size(13.0)).wrap());
                ui.add_space(4.0);
                ui.label(RichText::new("{\n  \"name\": \"meu-plugin\",\n  \"version\": \"1.0\",\n  \"description\": \"O que ele faz\",\n  \"mcpServers\": {\n    \"notas\": { \"command\": \"node\", \"args\": [\"${PLUGIN_DIR}/servidor.js\"] }\n  }\n}").font(theme::mono(12.5)).color(p.text));
            });
        }
        for pl in &self.plugins {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.horizontal(|ui| {
                    let mut on = pl.enabled;
                    if theme::switch(ui, p, &mut on)
                        .on_hover_text("Ligar ou desligar")
                        .changed()
                    {
                        toggle = Some((pl.id.clone(), on));
                    }
                    ui.label(
                        RichText::new(&pl.name)
                            .font(theme::strong(15.0))
                            .color(p.text_strong),
                    );
                    if !pl.version.is_empty() {
                        ui.label(
                            RichText::new(format!("v{}", pl.version.trim_start_matches('v')))
                                .color(p.text3)
                                .size(12.5),
                        );
                    }
                });
                if !pl.description.is_empty() {
                    ui.add(
                        egui::Label::new(RichText::new(&pl.description).color(p.muted).size(13.0))
                            .wrap(),
                    );
                }
                let mut sk = Vec::new();
                crate::skills::scan(&pl.skills_dir, "", &mut sk);
                ui.label(
                    RichText::new(format!(
                        "{} skill{} · {} servidor{} MCP",
                        sk.len(),
                        if sk.len() == 1 { "" } else { "s" },
                        pl.servers.len(),
                        if pl.servers.len() == 1 { "" } else { "es" }
                    ))
                    .color(p.text3)
                    .size(12.5),
                );
                if !pl.error.is_empty() {
                    ui.add(
                        egui::Label::new(RichText::new(&pl.error).color(p.danger_ink).size(12.5))
                            .wrap(),
                    );
                }
                ui.add_space(4.0);
                ui.horizontal(|ui| {
                    if theme::small_button(ui, p, "Abrir pasta").clicked() {
                        open = Some(pl.dir.clone());
                    }
                    let confirming = self.confirm_remove.as_deref() == Some(pl.id.as_str());
                    if theme::small_button(
                        ui,
                        p,
                        if confirming {
                            "Confirmar: remover"
                        } else {
                            "Remover"
                        },
                    )
                    .clicked()
                    {
                        remove = Some((pl.id.clone(), confirming));
                    }
                    if confirming {
                        ui.label(
                            RichText::new("Apaga a cópia do plugin neste PC.")
                                .color(p.danger_ink)
                                .size(12.5),
                        );
                    }
                });
            });
            ui.add_space(12.0);
        }
        if let Some((id, on)) = toggle {
            self.st.plugins_off.retain(|n| n != &id);
            if !on {
                self.st.plugins_off.push(id);
            }
            self.dirty_save();
            self.refresh_ext();
            self.sync_mcp();
        }
        if let Some(d) = open {
            tools::open_external(&d.display().to_string());
        }
        if let Some((id, confirmed)) = remove {
            if confirmed {
                self.confirm_remove = None;
                match crate::plugins::remove(&id) {
                    Ok(()) => {
                        self.st.plugins_off.retain(|n| n != &id);
                        self.notify("Plugin removido");
                        self.refresh_ext();
                        self.sync_mcp();
                    }
                    Err(e) => self.notify(e),
                }
            } else {
                self.confirm_remove = Some(id);
            }
        }
    }

    fn updates_card(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let mut check = false;
        let mut restart = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            Self::card_title(ui, p, "Atualizações");
            if !crate::update::possible() {
                ui.add(egui::Label::new(RichText::new("Esta cópia foi compilada a mão, então não se atualiza sozinha. As versões publicadas (uma a cada mudança no código) se atualizam.").color(p.muted).size(13.0)).wrap());
                return;
            }
            theme::switch_label(ui, p, &mut self.st.auto_update, "Atualizar sozinho (confere ao abrir e a cada minuto)");
            ui.add_space(6.0);
            ui.horizontal_wrapped(|ui| match &self.upd {
                UpdState::Ready(v) => {
                    if theme::primary_button(ui, p, "Reiniciar agora", true).clicked() {
                        restart = true;
                    }
                    ui.label(RichText::new(format!("A versão {v} já foi baixada e vale quando o app abrir de novo.")).color(p.ok_ink).size(13.0));
                }
                UpdState::Checking => {
                    ui.spinner();
                    ui.label(RichText::new("Procurando e baixando…").color(p.muted).size(13.0));
                }
                st => {
                    if theme::ghost_button(ui, p, "Procurar agora", true).clicked() {
                        check = true;
                    }
                    let (t, c) = match st {
                        UpdState::Current => ("Você está na última versão.".to_string(), p.muted),
                        UpdState::Failed(e) => (format!("Não deu da última vez: {e}"), p.danger_ink),
                        _ => (String::new(), p.muted),
                    };
                    ui.label(RichText::new(t).color(c).size(13.0));
                }
            });
        });
        if check {
            self.check_update(true);
        }
        if restart {
            self.restart_now();
        }
    }
}
