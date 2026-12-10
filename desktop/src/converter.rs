//! Pagina Converter: o mesmo que `open-llms converter`, sem terminal. A pessoa
//! diz qual IA do Hugging Face quer (ou escolhe uma pasta), escolhe o tamanho e
//! o motor baixa e converte para o formato do Open-LLMs, mostrando o andamento.
use crate::app::{App, View};
use crate::engine;
use crate::theme::{self, Palette};
use eframe::egui::{self, Margin, RichText};
use std::io::{BufRead, BufReader, Read};
use std::process::{Child, Command, Stdio};
use std::sync::{Arc, Mutex};

#[derive(Clone, Copy, PartialEq, Eq, Default)]
pub enum Quant {
    #[default]
    Q4,
    Q4K,
    Q8,
    F16,
}

impl Quant {
    fn arg(self) -> &'static str {
        match self {
            Quant::Q4 => "q4_0",
            Quant::Q4K => "q4_k",
            Quant::Q8 => "q8_0",
            Quant::F16 => "f16",
        }
    }
}

#[derive(Clone)]
pub struct Done {
    pub id: String,
    pub file: String,
    pub gb: f64,
}

/// O andamento, escrito pela thread que le o motor e lido pela tela.
#[derive(Default)]
pub struct Progress {
    pub running: bool,
    pub stage: String,
    pub done: u64,
    pub total: u64,
    pub result: Option<Done>,
    pub error: String,
    pub canceled: bool,
}

#[derive(Default)]
pub struct Converter {
    pub src: String,
    pub quant: Quant,
    pub state: Arc<Mutex<Progress>>,
    child: Arc<Mutex<Option<Child>>>,
    /// a lista de IAs ja foi atualizada depois de terminar
    refreshed: bool,
}

/// Aceita usuario/modelo, o link da pagina ou uma pasta do PC.
fn clean_source(s: &str) -> Result<String, String> {
    let s = s.trim().trim_end_matches('/');
    if s.is_empty() {
        return Err("Diga qual IA converter.".into());
    }
    if std::path::Path::new(s).is_dir() {
        return Ok(s.to_string());
    }
    let s = s
        .trim_start_matches("https://")
        .trim_start_matches("http://")
        .trim_start_matches("www.")
        .trim_start_matches("huggingface.co/")
        .trim_start_matches("hf.co/");
    let parts: Vec<&str> = s.split('/').collect();
    if parts.len() < 2 || parts[0].is_empty() || parts[1].is_empty() {
        return Err(
            "Use o formato usuario/modelo, como Qwen/Qwen2.5-1.5B-Instruct, ou escolha uma pasta."
                .into(),
        );
    }
    Ok(format!("{}/{}", parts[0], parts[1]))
}

fn gb(b: u64) -> String {
    format!("{:.1}", b as f64 / (1u64 << 30) as f64).replace('.', ",")
}

impl Converter {
    pub fn start(&mut self, ctx: egui::Context) {
        let src = match clean_source(&self.src) {
            Ok(s) => s,
            Err(e) => {
                self.state.lock().unwrap().error = e;
                return;
            }
        };
        let Some(exe) = engine::find_exe() else {
            self.state.lock().unwrap().error =
                "Não achei o Open-LLMs neste PC. Instale pelo README e abra o app de novo.".into();
            return;
        };
        let mut cmd = Command::new(exe);
        cmd.args(["converter", &src, self.quant.arg(), "--json"])
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            cmd.creation_flags(0x0800_0000); // sem janela de terminal
        }
        let mut child = match cmd.spawn() {
            Ok(c) => c,
            Err(e) => {
                self.state.lock().unwrap().error = format!("Não consegui abrir o motor: {e}");
                return;
            }
        };
        let out = child.stdout.take();
        let err = child.stderr.take();
        *self.state.lock().unwrap() = Progress {
            running: true,
            stage: "conferindo".into(),
            ..Default::default()
        };
        *self.child.lock().unwrap() = Some(child);
        self.refreshed = false;
        let state = self.state.clone();
        let slot = self.child.clone();
        std::thread::spawn(move || {
            if let Some(out) = out {
                for line in BufReader::new(out).lines().map_while(Result::ok) {
                    let Ok(v) = serde_json::from_str::<serde_json::Value>(&line) else {
                        continue;
                    };
                    let mut s = state.lock().unwrap();
                    if let Some(e) = v.get("erro").and_then(|e| e.as_str()) {
                        s.error = e.to_string();
                    } else if v.get("pronto").is_some() {
                        s.result = Some(Done {
                            id: v["id"].as_str().unwrap_or_default().into(),
                            file: v["arquivo"].as_str().unwrap_or_default().into(),
                            gb: v["gb"].as_f64().unwrap_or(0.0),
                        });
                    } else if let Some(st) = v.get("etapa").and_then(|e| e.as_str()) {
                        if st != s.stage {
                            s.done = 0;
                            s.total = 0;
                        }
                        s.stage = st.into();
                        if let (Some(d), Some(t)) = (v["feito"].as_u64(), v["total"].as_u64()) {
                            s.done = d;
                            s.total = t;
                        }
                    }
                    drop(s);
                    ctx.request_repaint();
                }
            }
            let mut msg = String::new();
            if let Some(mut e) = err {
                let _ = e.read_to_string(&mut msg);
            }
            if let Some(mut c) = slot.lock().unwrap().take() {
                let _ = c.wait();
            }
            let mut s = state.lock().unwrap();
            s.running = false;
            if s.result.is_none() && s.error.is_empty() && !s.canceled {
                let last = msg
                    .lines()
                    .filter(|l| !l.trim().is_empty())
                    .last()
                    .unwrap_or("")
                    .trim();
                s.error = if last.is_empty() {
                    "A conversão parou sem terminar.".into()
                } else {
                    last.trim_start_matches("open-llms: ").to_string()
                };
            }
            drop(s);
            ctx.request_repaint();
        });
    }

    fn cancel(&mut self) {
        self.state.lock().unwrap().canceled = true;
        if let Some(c) = self.child.lock().unwrap().as_mut() {
            let _ = c.kill();
        }
    }
}

/// Explica os erros do motor em palavras do dia a dia.
fn friendly(e: &str) -> String {
    if e.contains("ainda nao suportad") {
        return format!("Essa IA ainda não dá para converter: {e}. Hoje o conversor aceita as famílias Qwen 3, Qwen 2.5, Llama e Nemotron-H.");
    }
    if e.contains("exige login") || e.contains("licenca") {
        return "Não consegui baixar essa IA. Confira se o nome está certo. Se estiver, ela pede login ou aceitar a licença no site do Hugging Face: baixe por lá e escolha a pasta aqui.".into();
    }
    e.to_string()
}

impl App {
    pub fn convert_page(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let (running, stage, done, total, result, error, canceled) = {
            let s = self.conv.state.lock().unwrap();
            (
                s.running,
                s.stage.clone(),
                s.done,
                s.total,
                s.result.clone(),
                s.error.clone(),
                s.canceled,
            )
        };
        if result.is_some() && !self.conv.refreshed {
            self.conv.refreshed = true;
            self.load_catalog(); // a IA nova aparece na lista
        }
        let mut start = false;
        let mut cancel = false;
        let mut talk: Option<String> = None;
        let mut again = false;
        egui::Frame::new()
            .inner_margin(Margin { left: 40, right: 40, top: 28, bottom: 20 })
            .show(ui, |ui| {
                ui.label(RichText::new("Converter").font(theme::strong(24.0)).color(p.text_strong));
                ui.label(
                    RichText::new("Pegue uma IA do Hugging Face e transforme no formato do Open-LLMs, sem usar o terminal.")
                        .color(p.muted)
                        .size(13.5),
                );
                ui.add_space(18.0);
                egui::ScrollArea::vertical().auto_shrink([false, false]).show(ui, |ui| {
                    ui.set_max_width(760.0);
                    // ---------- de onde vem ----------
                    crate::brain::card(p).show(ui, |ui| {
                        ui.set_width(ui.available_width());
                        ui.label(RichText::new("Qual IA").font(theme::strong(15.5)).color(p.text_strong));
                        ui.label(
                            RichText::new("O nome dela no Hugging Face ou o link da página. Também dá para escolher uma pasta do PC com os arquivos da IA.")
                                .color(p.muted)
                                .size(13.5),
                        );
                        ui.add_space(10.0);
                        ui.horizontal(|ui| {
                            let w = (ui.available_width() - 140.0).max(200.0);
                            let r = ui.add_enabled(
                                !running,
                                egui::TextEdit::singleline(&mut self.conv.src)
                                    .hint_text("Qwen/Qwen2.5-1.5B-Instruct")
                                    .desired_width(w),
                            );
                            if r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter)) {
                                start = true;
                            }
                            if theme::ghost_button(ui, p, "Escolher pasta", !running).clicked() {
                                if let Some(d) = rfd::FileDialog::new().pick_folder() {
                                    self.conv.src = d.display().to_string();
                                }
                            }
                        });
                        ui.add_space(6.0);
                        ui.label(
                            RichText::new("Aceita as famílias Qwen 3, Qwen 2.5 (e os DeepSeek R1 Distill feitos nele), Llama, Mistral, Gemma 2 e 3, e Nemotron-H.")
                                .color(p.text3)
                                .size(12.5),
                        );
                    });
                    ui.add_space(12.0);
                    // ---------- tamanho ----------
                    crate::brain::card(p).show(ui, |ui| {
                        ui.set_width(ui.available_width());
                        ui.label(RichText::new("Tamanho").font(theme::strong(15.5)).color(p.text_strong));
                        ui.label(
                            RichText::new("Quanto menor, mais rápido ela escreve e menos memória usa.")
                                .color(p.muted)
                                .size(13.5),
                        );
                        ui.add_space(8.0);
                        let opts = [
                            (Quant::Q4, "Pequena (Q4_0)", "A melhor para a maioria dos PCs. Recomendada."),
                            (Quant::Q4K, "Pequena e mais fiel (Q4_K)", "Quase o mesmo tamanho, erra menos que a Q4_0."),
                            (Quant::Q8, "Média (Q8_0)", "Quase igual à original, com o dobro do tamanho."),
                            (Quant::F16, "Original (F16)", "Sem compressão. Bem maior e mais lenta."),
                        ];
                        ui.add_enabled_ui(!running, |ui| {
                            for (q, name, text) in opts {
                                ui.horizontal(|ui| {
                                    ui.radio_value(&mut self.conv.quant, q, RichText::new(name).font(theme::strong(13.5)).color(p.text_strong));
                                    ui.label(RichText::new(text).color(p.muted).size(13.0));
                                });
                            }
                        });
                    });
                    ui.add_space(14.0);
                    ui.horizontal(|ui| {
                        if theme::primary_button(ui, p, "Converter", !running && !self.conv.src.trim().is_empty()).clicked() {
                            start = true;
                        }
                        if running && theme::ghost_button(ui, p, "Cancelar", true).clicked() {
                            cancel = true;
                        }
                    });
                    // ---------- andamento ----------
                    if running || result.is_some() || !error.is_empty() || canceled {
                        ui.add_space(14.0);
                        crate::brain::card(p).show(ui, |ui| {
                            ui.set_width(ui.available_width());
                            if running {
                                let (label, frac) = match stage.as_str() {
                                    "baixando" if total > 0 => (
                                        format!("Baixando a IA: {} de {} GB", gb(done), gb(total)),
                                        done as f32 / total as f32,
                                    ),
                                    "baixando" => ("Baixando a IA…".to_string(), -1.0),
                                    "convertendo" if total > 0 => (
                                        format!("Convertendo: {} de {} partes", done, total),
                                        done as f32 / total as f32,
                                    ),
                                    "convertendo" => ("Convertendo…".to_string(), -1.0),
                                    _ => ("Conferindo a IA no Hugging Face…".to_string(), -1.0),
                                };
                                ui.label(RichText::new(label).font(theme::strong(14.5)).color(p.text_strong));
                                ui.add_space(8.0);
                                theme::progress(ui, p, frac, 8.0);
                                ui.add_space(6.0);
                                ui.label(
                                    RichText::new("Pode continuar usando o app. Os arquivos originais são apagados no fim; fica só a versão convertida.")
                                        .color(p.muted)
                                        .size(12.5),
                                );
                            } else if let Some(d) = &result {
                                ui.label(RichText::new("Pronta!").font(theme::strong(15.5)).color(p.ok_ink));
                                ui.label(
                                    RichText::new(format!(
                                        "{} ({} GB). Ela já aparece na lista de IAs, no grupo Suas IAs.",
                                        d.file,
                                        format!("{:.1}", d.gb).replace('.', ",")
                                    ))
                                    .color(p.text)
                                    .size(13.5),
                                );
                                ui.add_space(10.0);
                                ui.horizontal(|ui| {
                                    if theme::primary_button(ui, p, "Conversar com ela", true).clicked() {
                                        talk = Some(d.id.clone());
                                    }
                                    if theme::ghost_button(ui, p, "Converter outra", true).clicked() {
                                        again = true;
                                    }
                                });
                            } else if canceled {
                                ui.label(RichText::new("Conversão cancelada.").color(p.muted).size(13.5));
                            } else {
                                ui.label(RichText::new("Não deu certo").font(theme::strong(15.5)).color(p.danger_ink));
                                ui.label(RichText::new(friendly(&error)).color(p.text).size(13.5));
                            }
                        });
                    }
                    ui.add_space(24.0);
                });
            });
        if start && !running {
            self.conv.start(ui.ctx().clone());
        }
        if cancel {
            self.conv.cancel();
        }
        if again {
            *self.conv.state.lock().unwrap() = Progress::default();
            self.conv.src.clear();
        }
        if let Some(id) = talk {
            self.st.model_provider = engine::PROVIDER.into();
            self.st.model = self
                .catalog
                .iter()
                .find(|m| m.id == id || m.id.ends_with(&id))
                .map(|m| m.id.clone())
                .unwrap_or(id);
            self.view = View::Launcher;
            self.focus_composer = true;
        }
        if running {
            ui.ctx()
                .request_repaint_after(std::time::Duration::from_millis(200));
        }
    }
}
