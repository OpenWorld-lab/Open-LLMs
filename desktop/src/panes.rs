//! The panes a session can open beside the agent: Terminal, Files, Notebook and Browser.
use crate::app::{icon_button, App, Bg, BrowserState, FilesState, TermState};
use crate::model::Cell;
use crate::theme::{ic, mono, Palette};
use crate::tools;
use eframe::egui::{self, CornerRadius, Margin, Stroke};
use std::path::PathBuf;

fn pane_frame(p: &Palette) -> egui::Frame {
    egui::Frame::new()
        .inner_margin(Margin::symmetric(18, 12))
        .fill(p.panel)
}

impl App {
    pub fn terminal_pane(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        let dir = self.session_dir(sid);
        let t = self.terms.entry(sid).or_insert_with(|| TermState {
            lines: vec![(
                false,
                "Terminal do Open-LLMs. Os comandos rodam na pasta de trabalho da sessão.".into(),
            )],
            input: String::new(),
            cwd: dir.clone(),
            running: false,
            history: Vec::new(),
            hist_pos: 0,
        });
        let mut run: Option<String> = None;
        pane_frame(p).show(ui, |ui| {
            let avail = ui.available_size();
            egui::Frame::new()
                .fill(p.code_bg)
                .corner_radius(CornerRadius::same(10))
                .stroke(Stroke::new(1.0_f32, p.panel_border))
                .inner_margin(Margin::same(12))
                .show(ui, |ui| {
                    ui.set_min_size(avail - egui::vec2(24.0, 24.0));
                    egui::ScrollArea::vertical()
                        .id_salt(("term", sid))
                        .stick_to_bottom(true)
                        .auto_shrink([false, false])
                        .max_height(avail.y - 70.0)
                        .show(ui, |ui| {
                            for (is_cmd, l) in &t.lines {
                                let col = if *is_cmd { p.accent } else { p.text };
                                ui.add(
                                    egui::Label::new(
                                        egui::RichText::new(l).font(mono(13.0)).color(col),
                                    )
                                    .wrap()
                                    .selectable(true),
                                );
                            }
                            if t.running {
                                ui.horizontal(|ui| {
                                    ui.spinner();
                                    ui.label(
                                        egui::RichText::new("rodando…")
                                            .font(mono(12.5))
                                            .color(p.muted),
                                    );
                                });
                            }
                        });
                    ui.separator();
                    ui.horizontal(|ui| {
                        let short = t
                            .cwd
                            .file_name()
                            .map(|n| n.to_string_lossy().to_string())
                            .unwrap_or_else(|| t.cwd.display().to_string());
                        ui.label(
                            egui::RichText::new(format!("{short}>"))
                                .font(mono(13.0))
                                .color(p.muted),
                        )
                        .on_hover_text(t.cwd.display().to_string());
                        let r = ui.add(
                            egui::TextEdit::singleline(&mut t.input)
                                .id(egui::Id::new(("term-input", sid)))
                                .font(mono(13.0))
                                .frame(false)
                                .desired_width(f32::INFINITY)
                                .hint_text("digite um comando e aperte Enter"),
                        );
                        if r.has_focus() {
                            if ui.input(|i| i.key_pressed(egui::Key::ArrowUp))
                                && !t.history.is_empty()
                            {
                                t.hist_pos = t.hist_pos.saturating_sub(1);
                                t.input = t.history[t.hist_pos].clone();
                            }
                            if ui.input(|i| i.key_pressed(egui::Key::ArrowDown))
                                && !t.history.is_empty()
                            {
                                t.hist_pos = (t.hist_pos + 1).min(t.history.len());
                                t.input = t.history.get(t.hist_pos).cloned().unwrap_or_default();
                            }
                        }
                        if r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter)) {
                            if !t.running && !t.input.trim().is_empty() {
                                run = Some(std::mem::take(&mut t.input));
                            }
                            r.request_focus();
                        }
                    });
                });
        });
        if let Some(cmd) = run {
            self.term_exec(sid, cmd);
        }
    }

    /// Roda um comando no terminal da sessao (cd e cls sao tratados aqui).
    pub fn term_exec(&mut self, sid: u64, cmd: String) {
        let Some(t) = self.terms.get_mut(&sid) else {
            return;
        };
        t.history.push(cmd.clone());
        t.hist_pos = t.history.len();
        t.lines.push((true, format!("> {cmd}")));
        let trimmed = cmd.trim();
        if trimmed == "cls" || trimmed == "clear" {
            t.lines.clear();
        } else if trimmed == "cd"
            || trimmed.starts_with("cd ")
            || trimmed.starts_with("cd\\")
            || trimmed.starts_with("cd/")
        {
            let target = trimmed[2..].trim().trim_matches('"');
            if target.is_empty() {
                t.lines.push((false, t.cwd.display().to_string()));
            } else {
                let next = if PathBuf::from(target).is_absolute() {
                    PathBuf::from(target)
                } else {
                    t.cwd.join(target)
                };
                match next.canonicalize() {
                    Ok(n) if n.is_dir() => {
                        t.cwd = PathBuf::from(n.display().to_string().trim_start_matches(r"\\?\"))
                    }
                    _ => t.lines.push((false, "Não achei essa pasta.".into())),
                }
            }
        } else {
            t.running = true;
            let cwd = t.cwd.clone();
            let tx = self.tx.clone();
            let ctx = self.ctx.clone();
            std::thread::spawn(move || {
                let out = tools::run_command(&cmd, &cwd);
                let _ = tx.send(Bg::Term { sid, out });
                ctx.request_repaint();
            });
        }
    }

    pub fn files_pane(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        let root = self.session_dir(sid);
        let f = self.files.entry(sid).or_insert_with(|| FilesState {
            dir: root.clone(),
            entries: Vec::new(),
            loaded: None,
            open: None,
            content: String::new(),
            dirty: false,
            note: String::new(),
        });
        if f.loaded.as_ref() != Some(&f.dir) {
            let mut e: Vec<(String, bool)> = std::fs::read_dir(&f.dir)
                .map(|rd| {
                    rd.flatten()
                        .map(|e| {
                            (
                                e.file_name().to_string_lossy().to_string(),
                                e.path().is_dir(),
                            )
                        })
                        .collect()
                })
                .unwrap_or_default();
            e.sort_by(|a, b| {
                b.1.cmp(&a.1)
                    .then(a.0.to_lowercase().cmp(&b.0.to_lowercase()))
            });
            f.entries = e;
            f.loaded = Some(f.dir.clone());
        }
        let mut mention: Option<String> = None;
        pane_frame(p).show(ui, |ui| {
            let h = ui.available_height();
            ui.horizontal_top(|ui| {
                ui.vertical(|ui| {
                    ui.set_width(300.0);
                    ui.horizontal(|ui| {
                        if icon_button(ui, ic::BACK, 28.0, 12.0, p.text, p.hover).on_hover_text("Subir uma pasta").clicked() {
                            if let Some(parent) = f.dir.parent() {
                                f.dir = parent.to_path_buf();
                            }
                        }
                        if icon_button(ui, ic::REFRESH, 28.0, 12.0, p.text, p.hover).on_hover_text("Atualizar").clicked() {
                            f.loaded = None;
                        }
                        if icon_button(ui, ic::OPEN, 28.0, 12.0, p.text, p.hover).on_hover_text("Abrir no Explorador de Arquivos").clicked() {
                            tools::open_external(&f.dir.display().to_string());
                        }
                    });
                    ui.label(egui::RichText::new(f.dir.display().to_string()).color(p.muted).size(12.0));
                    ui.add_space(4.0);
                    egui::ScrollArea::vertical().id_salt(("files", sid)).max_height(h - 70.0).auto_shrink([false, false]).show(ui, |ui| {
                        let mut go = None;
                        for (name, is_dir) in &f.entries {
                            let icon = if *is_dir { ic::FOLDER } else { ic::DOC };
                            let sel = f.open.as_ref().map(|o| o == &f.dir.join(name)).unwrap_or(false);
                            let r = ui.selectable_label(sel, egui::RichText::new(format!("{icon}  {name}")).size(14.0));
                            if r.clicked() {
                                go = Some((name.clone(), *is_dir));
                            }
                        }
                        if let Some((name, is_dir)) = go {
                            let path = f.dir.join(&name);
                            if f.dirty && f.open.as_ref() != Some(&path) && !is_dir {
                                // nunca jogar fora o que a pessoa escreveu sem ela pedir
                                f.note = "Há mudanças sem salvar. Salve ou descarte antes de abrir outro arquivo.".into();
                            } else if is_dir {
                                f.dir = path;
                            } else {
                                match std::fs::metadata(&path) {
                                    Ok(m) if m.len() > 2_000_000 => {
                                        f.note = "Este arquivo tem mais de 2 MB, por isso não aparece aqui.".into();
                                    }
                                    _ => match std::fs::read(&path) {
                                        // binario ou fora do UTF-8: nao abre no editor, para um
                                        // "Salvar" nunca estragar o arquivo
                                        Ok(bytes) if bytes.iter().take(8000).any(|b| *b == 0) => {
                                            f.open = None;
                                            f.dirty = false;
                                            f.content.clear();
                                            f.note = format!("{name} parece um arquivo binário, por isso não abre aqui.");
                                        }
                                        Ok(bytes) => match String::from_utf8(bytes) {
                                            Ok(text) => {
                                                f.open = Some(path);
                                                f.content = text;
                                                f.dirty = false;
                                                f.note.clear();
                                            }
                                            Err(_) => {
                                                f.open = None;
                                                f.dirty = false;
                                                f.content.clear();
                                                f.note = format!("{name} não está em UTF-8. Abra num editor pelo botão de abrir a pasta.");
                                            }
                                        },
                                        Err(e) => f.note = e.to_string(),
                                    },
                                }
                            }
                        }
                    });
                });
                ui.separator();
                ui.vertical(|ui| {
                    if let Some(path) = f.open.clone() {
                        ui.horizontal(|ui| {
                            let name = path.file_name().map(|n| n.to_string_lossy().to_string()).unwrap_or_default();
                            ui.label(egui::RichText::new(format!("{}{}", name, if f.dirty { " •" } else { "" })).strong());
                            if ui.add_enabled(f.dirty, egui::Button::new("Salvar")).clicked() {
                                match std::fs::write(&path, &f.content) {
                                    Ok(_) => {
                                        f.dirty = false;
                                        f.note = "Salvo.".into();
                                    }
                                    Err(e) => f.note = e.to_string(),
                                }
                            }
                            if f.dirty && ui.button("Descartar").on_hover_text("Volta ao que está salvo no disco").clicked() {
                                if let Ok(t) = std::fs::read_to_string(&path) {
                                    f.content = t;
                                    f.dirty = false;
                                    f.note.clear();
                                }
                            }
                            if ui.button("Citar no chat").on_hover_text("Põe @arquivo na caixa de mensagem; o conteúdo vai para o agente").clicked() {
                                let rel = path.strip_prefix(&root).map(|r| r.display().to_string()).unwrap_or_else(|_| path.display().to_string());
                                mention = Some(rel.replace('\\', "/"));
                            }
                            if ui.button("Abrir").clicked() {
                                tools::open_external(&path.display().to_string());
                            }
                        });
                    }
                    if !f.note.is_empty() {
                        ui.label(egui::RichText::new(&f.note).color(p.muted).size(12.5));
                    }
                    if f.open.is_some() {
                        egui::ScrollArea::both().id_salt(("file-edit", sid)).auto_shrink([false, false]).show(ui, |ui| {
                            let r = ui.add(egui::TextEdit::multiline(&mut f.content).code_editor().font(mono(13.0)).desired_width(f32::INFINITY).desired_rows(30));
                            if r.changed() {
                                f.dirty = true;
                            }
                        });
                    } else {
                        ui.add_space(40.0);
                        ui.label(egui::RichText::new("Escolha um arquivo à esquerda para ler ou editar.").color(p.muted));
                    }
                });
            });
        });
        if let Some(rel) = mention {
            let d = self.drafts.entry(sid).or_default();
            if !d.is_empty() && !d.ends_with(' ') {
                d.push(' ');
            }
            d.push_str(&format!("@{rel} "));
            if let Some(s) = self.st.session_mut(sid) {
                s.active_pane = 0;
            }
            self.focus_composer = true;
        }
    }

    fn run_cell(&mut self, sid: u64, cell_id: u64) {
        let Some(code) = self
            .st
            .session(sid)
            .and_then(|s| s.cells.iter().find(|c| c.id == cell_id))
            .map(|c| c.source.clone())
        else {
            return;
        };
        let alive = self
            .kernels
            .get_mut(&sid)
            .map(|k| k.alive())
            .unwrap_or(false);
        if !alive {
            let dir = self.session_dir(sid);
            let tx = self.tx.clone();
            let ctx = self.ctx.clone();
            match tools::Kernel::start(&dir, move |id, out| {
                let _ = tx.send(Bg::Cell { sid, id, out });
                ctx.request_repaint();
            }) {
                Ok(k) => {
                    self.kernels.insert(sid, k);
                }
                Err(e) => {
                    if let Some(c) = self
                        .st
                        .session_mut(sid)
                        .and_then(|s| s.cells.iter_mut().find(|c| c.id == cell_id))
                    {
                        c.output = e;
                    }
                    return;
                }
            }
        }
        let n = self.cell_counter.entry(sid).or_insert(0);
        *n += 1;
        let count = *n;
        if let Some(c) = self
            .st
            .session_mut(sid)
            .and_then(|s| s.cells.iter_mut().find(|c| c.id == cell_id))
        {
            c.count = Some(count);
            c.output.clear();
        }
        if let Some(k) = self.kernels.get_mut(&sid) {
            if let Err(e) = k.run(cell_id, &code) {
                if let Some(c) = self
                    .st
                    .session_mut(sid)
                    .and_then(|s| s.cells.iter_mut().find(|c| c.id == cell_id))
                {
                    c.output = format!("Não consegui falar com o Python: {e}");
                }
                return;
            }
        }
        self.running_cells.insert(cell_id);
    }

    /// Roda todas as celulas de codigo do caderno, em ordem.
    pub fn run_all_cells(&mut self, sid: u64) {
        let ids: Vec<u64> = self
            .st
            .session(sid)
            .map(|s| {
                s.cells
                    .iter()
                    .filter(|c| !c.markdown)
                    .map(|c| c.id)
                    .collect()
            })
            .unwrap_or_default();
        for id in ids {
            self.run_cell(sid, id);
        }
    }

    pub fn notebook_pane(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        if self
            .st
            .session(sid)
            .map(|s| s.cells.is_empty())
            .unwrap_or(false)
        {
            let id = self.st.next_id;
            self.st.next_id += 1;
            if let Some(s) = self.st.session_mut(sid) {
                s.cells.push(Cell {
                    id,
                    markdown: false,
                    source: "print(\"Olá do Open-LLMs\")".into(),
                    output: String::new(),
                    count: None,
                });
            }
        }
        enum NbAct {
            Run(u64),
            RunAll,
            Add(bool, Option<usize>),
            Del(usize),
            Up(usize),
            Down(usize),
            Restart,
        }
        let mut acts = Vec::new();
        let running = self.running_cells.clone();
        let next_id = self.st.next_id;
        let Some(s) = self.st.session_mut(sid) else {
            return;
        };
        pane_frame(p).show(ui, |ui| {
            ui.horizontal(|ui| {
                if ui.button("▶ Rodar todas").clicked() {
                    acts.push(NbAct::RunAll);
                }
                if ui.button("+ Código").clicked() {
                    acts.push(NbAct::Add(false, None));
                }
                if ui.button("+ Texto").clicked() {
                    acts.push(NbAct::Add(true, None));
                }
                if ui
                    .button("Reiniciar o Python")
                    .on_hover_text("Esquece todas as variáveis e começa do zero")
                    .clicked()
                {
                    acts.push(NbAct::Restart);
                }
            });
            ui.add_space(6.0);
            egui::ScrollArea::vertical()
                .id_salt(("nb", sid))
                .auto_shrink([false, false])
                .show(ui, |ui| {
                    let n = s.cells.len();
                    for (i, c) in s.cells.iter_mut().enumerate() {
                        egui::Frame::new()
                            .fill(if c.markdown { p.panel } else { p.chip })
                            .stroke(Stroke::new(1.0_f32, p.panel_border))
                            .corner_radius(CornerRadius::same(10))
                            .inner_margin(Margin::same(10))
                            .show(ui, |ui| {
                                ui.set_width(ui.available_width());
                                ui.horizontal(|ui| {
                                    let label = if c.markdown {
                                        "Texto".to_string()
                                    } else {
                                        format!(
                                            "[{}]",
                                            c.count
                                                .map(|n| n.to_string())
                                                .unwrap_or_else(|| " ".into())
                                        )
                                    };
                                    ui.label(
                                        egui::RichText::new(label).font(mono(12.5)).color(p.muted),
                                    );
                                    if !c.markdown {
                                        if running.contains(&c.id) {
                                            ui.spinner();
                                        } else if icon_button(
                                            ui,
                                            ic::PLAY,
                                            24.0,
                                            11.0,
                                            p.ok,
                                            p.hover,
                                        )
                                        .on_hover_text("Rodar a célula (Ctrl+Enter)")
                                        .clicked()
                                        {
                                            acts.push(NbAct::Run(c.id));
                                        }
                                    }
                                    ui.with_layout(
                                        egui::Layout::right_to_left(egui::Align::Center),
                                        |ui| {
                                            if icon_button(
                                                ui,
                                                ic::DELETE,
                                                24.0,
                                                11.0,
                                                p.muted,
                                                p.hover,
                                            )
                                            .on_hover_text("Apagar a célula")
                                            .clicked()
                                            {
                                                acts.push(NbAct::Del(i));
                                            }
                                            if i + 1 < n && ui.small_button("↓").clicked() {
                                                acts.push(NbAct::Down(i));
                                            }
                                            if i > 0 && ui.small_button("↑").clicked() {
                                                acts.push(NbAct::Up(i));
                                            }
                                            if ui.small_button("+ abaixo").clicked() {
                                                acts.push(NbAct::Add(false, Some(i + 1)));
                                            }
                                        },
                                    );
                                });
                                let te = if c.markdown {
                                    egui::TextEdit::multiline(&mut c.source)
                                        .desired_width(f32::INFINITY)
                                        .desired_rows(2)
                                        .frame(false)
                                } else {
                                    egui::TextEdit::multiline(&mut c.source)
                                        .code_editor()
                                        .font(mono(13.0))
                                        .desired_width(f32::INFINITY)
                                        .desired_rows(3)
                                };
                                let r = ui.add(te);
                                if r.has_focus()
                                    && !c.markdown
                                    && ui.input_mut(|inp| {
                                        inp.consume_key(egui::Modifiers::COMMAND, egui::Key::Enter)
                                    })
                                {
                                    acts.push(NbAct::Run(c.id));
                                }
                                if !c.output.is_empty() {
                                    egui::Frame::new()
                                        .fill(p.code_bg)
                                        .corner_radius(CornerRadius::same(6))
                                        .inner_margin(Margin::same(8))
                                        .show(ui, |ui| {
                                            ui.set_width(ui.available_width());
                                            let col = if c.output.contains("Traceback") {
                                                p.danger
                                            } else {
                                                p.text
                                            };
                                            ui.add(
                                                egui::Label::new(
                                                    egui::RichText::new(tools::clip(
                                                        &c.output, 20_000,
                                                    ))
                                                    .font(mono(12.5))
                                                    .color(col),
                                                )
                                                .wrap()
                                                .selectable(true),
                                            );
                                        });
                                }
                            });
                        ui.add_space(8.0);
                    }
                });
        });
        let mut nid = next_id;
        for a in acts {
            match a {
                NbAct::Run(id) => self.run_cell(sid, id),
                NbAct::RunAll => self.run_all_cells(sid),
                NbAct::Add(md, at) => {
                    let s = self.st.session_mut(sid).unwrap();
                    let cell = Cell {
                        id: nid,
                        markdown: md,
                        source: String::new(),
                        output: String::new(),
                        count: None,
                    };
                    nid += 1;
                    let at = at.unwrap_or(s.cells.len()).min(s.cells.len());
                    s.cells.insert(at, cell);
                }
                NbAct::Del(i) => {
                    let s = self.st.session_mut(sid).unwrap();
                    if i < s.cells.len() {
                        s.cells.remove(i);
                    }
                }
                NbAct::Up(i) => self.st.session_mut(sid).unwrap().cells.swap(i, i - 1),
                NbAct::Down(i) => self.st.session_mut(sid).unwrap().cells.swap(i, i + 1),
                NbAct::Restart => {
                    self.kernels.remove(&sid);
                    self.cell_counter.remove(&sid);
                    self.running_cells.clear();
                    self.notify("Python reiniciado");
                }
            }
        }
        self.st.next_id = self.st.next_id.max(nid);
    }

    pub fn browser_pane(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        let saved = self
            .st
            .session(sid)
            .map(|s| s.browser_url.clone())
            .unwrap_or_default();
        let b = self.browsers.entry(sid).or_insert_with(|| BrowserState {
            input: saved,
            ..Default::default()
        });
        let mut go = false;
        let mut open = false;
        pane_frame(p).show(ui, |ui| {
            ui.horizontal(|ui| {
                let r = ui.add(egui::TextEdit::singleline(&mut b.input).hint_text("Digite um endereço, por exemplo example.com").desired_width(ui.available_width() - 230.0).margin(Margin::symmetric(10, 7)));
                if r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter)) {
                    go = true;
                }
                if ui.button("Ler a página").clicked() {
                    go = true;
                }
                if ui.button("Abrir no navegador").clicked() {
                    open = true;
                }
            });
            ui.label(egui::RichText::new("As páginas aparecem como texto para ler. Use \"Abrir no navegador\" para a página completa.").color(p.muted).size(12.0));
            ui.add_space(6.0);
            if b.loading {
                ui.horizontal(|ui| {
                    ui.spinner();
                    ui.label("Carregando…");
                });
            }
            if !b.error.is_empty() {
                ui.label(egui::RichText::new(&b.error).color(p.danger));
            }
            if !b.title.is_empty() {
                ui.label(egui::RichText::new(&b.title).strong().size(18.0));
            }
            egui::ScrollArea::vertical().id_salt(("browser", sid)).auto_shrink([false, false]).show(ui, |ui| {
                ui.add(egui::Label::new(egui::RichText::new(&b.text).size(15.0)).wrap().selectable(true));
            });
        });
        let mut url = b.input.trim().to_string();
        if !url.is_empty() && !url.starts_with("http://") && !url.starts_with("https://") {
            url = format!("https://{url}");
        }
        if open && !url.is_empty() {
            tools::open_external(&url);
        }
        if go && !url.is_empty() {
            b.loading = true;
            b.error.clear();
            let tx = self.tx.clone();
            let ctx = self.ctx.clone();
            std::thread::spawn(move || {
                let result = tools::read_page(&url);
                let _ = tx.send(Bg::Page { sid, url, result });
                ctx.request_repaint();
            });
        }
    }
}
