//! Pagina Treinar. Simples: skills, integracoes e (em breve) documentos.
//! Complexo: o mapa do cerebro (o que cada camada da IA fez para escrever cada
//! palavra, medido de verdade pelo motor do Open-LLMs) e o ajuste de
//! comportamento (exemplos de dois jeitos, medidos no cerebro, que empurram a
//! IA para um lado ou para o outro).
use crate::app::{App, Bg, Section, View};
use crate::llm::{self, ChatRequest, LlmEvent};
use crate::model::ProviderKind;
use crate::theme::{self, Palette};
use eframe::egui::{
    self, pos2, vec2, Color32, CornerRadius, Margin, Rect, RichText, Sense, Stroke,
};
use serde::Deserialize;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

/// Faixas em que o motor divide o que cada bloco escreve.
pub const REGIONS: usize = 16;
/// Palavras no maximo por teste (a IA pode pensar muito).
const MAX_STEPS: usize = 300;
/// Ate essa forca o ajuste fica suave; acima de 3 a IA comeca a se perder.
const MAX_FORCE: f32 = 3.0;

/// O que a IA fez por dentro para escrever uma palavra (vem do motor).
#[derive(Deserialize, Clone, Debug, Default)]
pub struct Step {
    #[serde(default)]
    pub texto: String,
    /// por bloco: a atencao, f rede de neuronios, m memoria
    #[serde(default)]
    pub tipos: String,
    #[serde(default)]
    pub forca: Vec<f32>,
    #[serde(default)]
    pub regioes: Vec<f32>,
    #[serde(default)]
    pub olhou: Vec<Look>,
}

#[derive(Deserialize, Clone, Debug, Default)]
pub struct Look {
    #[serde(default)]
    pub texto: String,
    #[serde(default)]
    pub peso: f32,
}

/// Onde o ajuste fica no cerebro (vem do motor).
#[derive(Deserialize, Clone, Debug, Default)]
pub struct SteerInfo {
    pub camada: usize,
    pub camadas: usize,
    #[serde(default)]
    pub separacao: Vec<f32>,
}

#[derive(Default, Clone)]
pub struct Run {
    pub steps: Vec<Step>,
    pub text: String,
    pub force: Option<f32>,
}

pub struct Brain {
    pub simple: bool,
    pub model: String,
    pub prompt: String,
    pub runs: Vec<Run>,
    pub view_run: usize,
    pub running: bool,
    pub cancel: Option<Arc<AtomicBool>>,
    pub status: String,
    pub error: String,
    /// palavra escolhida; None segue ao vivo
    pub sel: Option<usize>,
    pub a_name: String,
    pub b_name: String,
    pub a: String,
    pub b: String,
    pub steer: Option<SteerInfo>,
    /// a IA em que o ajuste foi medido
    pub steer_model: String,
    pub measuring: bool,
    pub steer_err: String,
    pub force: f32,
    pub use_steer: bool,
}

impl Default for Brain {
    fn default() -> Self {
        Brain {
            simple: false,
            model: String::new(),
            prompt: "Conte em duas frases como foi o seu dia.".into(),
            runs: Vec::new(),
            view_run: 0,
            running: false,
            cancel: None,
            status: String::new(),
            error: String::new(),
            sel: None,
            a_name: String::new(),
            b_name: String::new(),
            a: String::new(),
            b: String::new(),
            steer: None,
            steer_model: String::new(),
            measuring: false,
            steer_err: String::new(),
            force: 1.5,
            use_steer: true,
        }
    }
}

/// Exemplo pronto para comecar: animado contra triste.
fn example(b: &mut Brain) {
    b.a_name = "Animado".into();
    b.b_name = "Triste".into();
    b.a = "Que dia incrível! Estou muito feliz e animado com tudo!\nUhuu, consegui! Isso é maravilhoso, estou radiante!\nQue alegria enorme, tudo deu certo hoje, que festa!\nAmei demais, estou pulando de felicidade!\nQue notícia fantástica, estou super empolgado!".into();
    b.b = "Hoje foi um dia triste e cinzento, estou desanimado.\nNada deu certo, sinto um vazio e uma tristeza profunda.\nEstou cansado e melancólico, tudo parece sem graça.\nQue dia pesado, só quero ficar quieto no escuro.\nPerdi a esperança, me sinto sozinho e abatido.".into();
}

fn lines(s: &str) -> Vec<String> {
    s.lines()
        .map(|l| l.trim().to_string())
        .filter(|l| !l.is_empty())
        .collect()
}

pub fn kind_color(k: u8) -> Color32 {
    match k {
        b'a' => Color32::from_rgb(0x3b, 0x82, 0xf6),
        b'm' => Color32::from_rgb(0xa8, 0x55, 0xf7),
        _ => Color32::from_rgb(0xf5, 0x9e, 0x0b),
    }
}

pub fn kind_name(k: u8) -> &'static str {
    match k {
        b'a' => "atenção",
        b'm' => "memória",
        _ => "rede de neurônios",
    }
}

/// 0..1 numa escala de log: 0,05 (quase nada) ate 5 (muito).
pub fn level(v: f32) -> f32 {
    let (lo, hi) = (0.05f32.ln(), 5.0f32.ln());
    ((v.max(1e-4).ln() - lo) / (hi - lo)).clamp(0.0, 1.0)
}

/// Texto de uma palavra para mostrar (espaco e quebra de linha visiveis).
fn shown(t: &str) -> String {
    let t = t.replace('\n', "↵");
    if t.trim().is_empty() {
        "␣".into()
    } else {
        t
    }
}

/// O bloco que mais agiu, fora o primeiro (que sempre muda muito, porque
/// recebe a palavra crua).
pub fn busiest(s: &Step) -> Option<usize> {
    (1..s.forca.len()).max_by(|a, b| s.forca[*a].total_cmp(&s.forca[*b]))
}
impl App {
    pub fn brain_event(&mut self, run: usize, ev: LlmEvent) {
        let b = &mut self.brain;
        while b.runs.len() <= run {
            b.runs.push(Run::default());
        }
        match ev {
            LlmEvent::Brain(s) => {
                b.status.clear();
                if b.runs[run].steps.len() < MAX_STEPS {
                    b.runs[run].steps.push(*s);
                }
                if b.sel.is_none() {
                    b.view_run = run;
                }
            }
            LlmEvent::Delta(t) => b.runs[run].text.push_str(&t),
            LlmEvent::Status { label, .. } => b.status = label,
            LlmEvent::Error(e) => {
                b.error = e;
                b.running = false;
                b.status.clear();
            }
            LlmEvent::Done => {
                if run + 1 >= b.runs.len() {
                    b.running = false;
                    b.status.clear();
                    if b.runs.iter().all(|r| r.steps.is_empty()) && b.error.is_empty() {
                        b.error = "Essa IA não mandou o que fez por dentro. O mapa só funciona nas IAs do motor do Open-LLMs.".into();
                    }
                }
            }
            _ => {}
        }
    }

    pub fn steer_result(&mut self, r: Result<SteerInfo, String>) {
        let b = &mut self.brain;
        b.measuring = false;
        match r {
            Ok(i) => {
                b.steer = Some(i);
                b.steer_err.clear();
                b.use_steer = true;
            }
            Err(e) => b.steer_err = e,
        }
    }

    fn brain_models(&self) -> Vec<(String, String)> {
        self.catalog
            .iter()
            .filter(|m| m.baixada && m.motor_proprio)
            .map(|m| (m.id.clone(), m.nome.clone()))
            .collect()
    }

    fn brain_start(&mut self) {
        if !self.engine.ready {
            self.brain.error =
                "O motor do Open-LLMs ainda está ligando. Tente de novo em alguns segundos.".into();
            return;
        }
        let b = &mut self.brain;
        let prompt = b.prompt.trim().to_string();
        if prompt.is_empty() || b.model.is_empty() {
            return;
        }
        let steer = b.steer.is_some() && b.steer_model == b.model && b.use_steer;
        b.runs = vec![Run::default()];
        if steer {
            b.runs.push(Run {
                force: Some(b.force),
                ..Default::default()
            });
        }
        b.error.clear();
        b.sel = None;
        b.view_run = 0;
        b.running = true;
        b.status = "Preparando a IA".into();
        let cancel = Arc::new(AtomicBool::new(false));
        b.cancel = Some(cancel.clone());
        let forces: Vec<Option<f32>> = b.runs.iter().map(|r| r.force).collect();
        let (base, model) = (self.engine.url(), b.model.clone());
        let (tx, ctx) = (self.tx.clone(), self.ctx.clone());
        std::thread::spawn(move || {
            let last = forces.len() - 1;
            for (run, f) in forces.into_iter().enumerate() {
                if cancel.load(Ordering::Relaxed) {
                    let _ = tx.send(Bg::Brain {
                        run: last,
                        ev: LlmEvent::Done,
                    });
                    ctx.request_repaint();
                    break;
                }
                let mut x = serde_json::json!({"cerebro": true, "motor": "proprio"});
                if let Some(f) = f {
                    x["ajuste"] = serde_json::json!(f);
                }
                let req = ChatRequest {
                    kind: ProviderKind::OpenAiCompatible,
                    base_url: base.clone(),
                    api_key: String::new(),
                    model: model.clone(),
                    system: String::new(),
                    messages: vec![("user".into(), prompt.clone())],
                    extra: Some(serde_json::json!({ "open_llms": x })),
                };
                let local = Arc::new(AtomicBool::new(false));
                let mut n = 0;
                let mut failed = false;
                llm::stream_chat(req, local.clone(), |ev| {
                    if matches!(ev, LlmEvent::Brain(_)) {
                        n += 1;
                        if n >= MAX_STEPS {
                            local.store(true, Ordering::Relaxed);
                        }
                    }
                    if cancel.load(Ordering::Relaxed) {
                        local.store(true, Ordering::Relaxed);
                    }
                    failed |= matches!(ev, LlmEvent::Error(_));
                    let _ = tx.send(Bg::Brain { run, ev });
                    ctx.request_repaint();
                });
                if failed {
                    break;
                }
            }
        });
    }

    fn steer_measure(&mut self) {
        let b = &mut self.brain;
        let (a, bb) = (lines(&b.a), lines(&b.b));
        if a.is_empty() || bb.is_empty() {
            b.steer_err = "Escreva pelo menos um exemplo de cada jeito, um por linha.".into();
            return;
        }
        if !self.engine.ready {
            b.steer_err = "O motor do Open-LLMs ainda está ligando.".into();
            return;
        }
        b.measuring = true;
        b.steer_err.clear();
        b.steer_model = b.model.clone();
        let url = format!("{}/ajuste", self.engine.url().trim_end_matches('/'));
        let body = serde_json::json!({"model": b.model, "a": a, "b": bb});
        let (tx, ctx) = (self.tx.clone(), self.ctx.clone());
        std::thread::spawn(move || {
            let r = ureq::AgentBuilder::new()
                .timeout(std::time::Duration::from_secs(900))
                .build()
                .post(&url)
                .send_json(body);
            let res = match r {
                Ok(r) => r.into_json::<SteerInfo>().map_err(|e| e.to_string()),
                Err(ureq::Error::Status(_, r)) => Err(serde_json::from_str::<serde_json::Value>(
                    &r.into_string().unwrap_or_default(),
                )
                .ok()
                .and_then(|v| {
                    v.pointer("/error/message")
                        .and_then(|m| m.as_str())
                        .map(String::from)
                })
                .unwrap_or_else(|| "o motor recusou o ajuste".into())),
                Err(e) => Err(format!("não consegui falar com o motor: {e}")),
            };
            let _ = tx.send(Bg::Steer(res));
            ctx.request_repaint();
        });
    }

    pub fn train_page(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let models = self.brain_models();
        if !models.is_empty() && !models.iter().any(|(id, _)| *id == self.brain.model) {
            let pref = models
                .iter()
                .find(|(id, _)| *id == self.st.model)
                .or(models.first());
            self.brain.model = pref.map(|m| m.0.clone()).unwrap_or_default();
        }
        egui::Frame::new()
            .inner_margin(Margin {
                left: 40,
                right: 40,
                top: 28,
                bottom: 20,
            })
            .show(ui, |ui| {
                ui.label(
                    RichText::new("Treinar")
                        .font(theme::strong(24.0))
                        .color(p.text_strong),
                );
                ui.label(
                    RichText::new("Ensine coisas novas para as suas IAs e veja como elas pensam.")
                        .color(p.muted)
                        .size(13.5),
                );
                ui.add_space(14.0);
                tabs(ui, p, &mut self.brain.simple);
                ui.add_space(16.0);
                egui::ScrollArea::vertical()
                    .auto_shrink([false, false])
                    .show(ui, |ui| {
                        if self.brain.simple {
                            self.train_simple(ui, p);
                        } else {
                            self.train_complex(ui, p, &models);
                        }
                        ui.add_space(24.0);
                    });
            });
        if self.brain.running || self.brain.measuring || self.coach.running {
            ui.ctx()
                .request_repaint_after(std::time::Duration::from_millis(250));
        }
    }
    fn train_simple(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let mut go: Option<Section> = None;
        let n_skills = self.skills.len();
        let rows: [(&str, String, Option<(Section, &str)>); 3] = [
            ("Skills", format!("Ensine passos e jeitos de fazer tarefas. A IA usa quando o pedido combina. Você tem {n_skills}."), Some((Section::Skills, "Abrir skills"))),
            ("Integrações", "Conecte ferramentas e serviços (servidores MCP) para a IA usar nas conversas.".into(), Some((Section::Mcp, "Abrir integrações"))),
            ("Documentos e teste", "Em breve: a IA responde com base nos seus arquivos, e você compara o antes e o depois lado a lado.".into(), None),
        ];
        for (title, text, action) in rows {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.horizontal(|ui| {
                    ui.vertical(|ui| {
                        ui.set_max_width((ui.available_width() - 180.0).max(200.0));
                        ui.horizontal(|ui| {
                            ui.label(
                                RichText::new(title)
                                    .font(theme::strong(15.5))
                                    .color(p.text_strong),
                            );
                            if action.is_none() {
                                theme::badge(ui, "EM BREVE", p.muted, p.chip);
                            }
                        });
                        ui.add_space(2.0);
                        ui.label(RichText::new(text).color(p.muted).size(13.5));
                    });
                    if let Some((sec, label)) = action {
                        ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                            if theme::ghost_button(ui, p, label, true).clicked() {
                                go = Some(sec);
                            }
                        });
                    }
                });
            });
            ui.add_space(10.0);
        }
        if let Some(sec) = go {
            self.view = View::Settings;
            self.section = sec;
        }
    }

    fn train_complex(&mut self, ui: &mut egui::Ui, p: &Palette, models: &[(String, String)]) {
        self.coach_card(ui, p, models);
        ui.add_space(12.0);
        if models.is_empty() && self.brain.runs.is_empty() {
            card(p).show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.label(RichText::new("Nenhuma IA do motor do Open-LLMs baixada").font(theme::strong(15.5)).color(p.text_strong));
                ui.label(RichText::new("O mapa do cérebro e o ajuste usam o motor do Open-LLMs, que mostra o que acontece dentro da IA. Baixe uma IA marcada como do motor do Open-LLMs.").color(p.muted).size(13.5));
                ui.add_space(8.0);
                if theme::primary_button(ui, p, "Ver o motor e as IAs", true).clicked() {
                    self.view = View::Settings;
                    self.section = Section::LocalServer;
                }
            });
            return;
        }
        // ---------- teste e mapa do cerebro ----------
        let mut start = false;
        let mut stop = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.label(RichText::new("Cérebro ao vivo").font(theme::strong(15.5)).color(p.text_strong));
            ui.label(RichText::new("Mande uma mensagem e veja, palavra por palavra, o que cada parte da IA fez. São as medidas reais do motor, não uma animação.").color(p.muted).size(13.5));
            ui.add_space(10.0);
            let b = &mut self.brain;
            ui.horizontal(|ui| {
                let name = models.iter().find(|m| m.0 == b.model).map(|m| m.1.clone()).unwrap_or_else(|| b.model.clone());
                egui::ComboBox::from_id_salt("brain_model")
                    .selected_text(name)
                    .width(200.0)
                    .show_ui(ui, |ui| {
                        for (id, n) in models {
                            ui.selectable_value(&mut b.model, id.clone(), n);
                        }
                    });
                let w = (ui.available_width() - 110.0).max(160.0);
                let r = ui.add(egui::TextEdit::singleline(&mut b.prompt).hint_text("Escreva uma mensagem para a IA").desired_width(w));
                let enter = r.lost_focus() && ui.input(|i| i.key_pressed(egui::Key::Enter));
                if b.running {
                    if theme::ghost_button(ui, p, "Parar", true).clicked() {
                        stop = true;
                    }
                } else if theme::primary_button(ui, p, "Rodar", !b.prompt.trim().is_empty()).clicked() || enter {
                    start = true;
                }
            });
            if b.steer.is_some() && b.steer_model == b.model {
                ui.add_space(6.0);
                let label = format!("Comparar com o ajuste ({}, força {:.2})", steer_label(b), b.force);
                theme::switch_label(ui, p, &mut b.use_steer, &label);
            }
            if !b.status.is_empty() {
                ui.add_space(6.0);
                ui.horizontal(|ui| {
                    ui.spinner();
                    ui.label(RichText::new(&b.status).color(p.muted).size(13.0));
                });
            }
            if !b.error.is_empty() {
                ui.add_space(6.0);
                ui.label(RichText::new(&b.error).color(p.danger).size(13.0));
            }
            if b.runs.iter().any(|r| !r.steps.is_empty()) {
                ui.add_space(12.0);
                brain_view(ui, p, b);
            }
        });
        if stop {
            if let Some(c) = &self.brain.cancel {
                c.store(true, Ordering::Relaxed);
            }
        }
        if start {
            self.brain_start();
        }
        ui.add_space(12.0);
        // ---------- ajuste de comportamento ----------
        let mut measure = false;
        card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.label(RichText::new("Ajuste de comportamento").font(theme::strong(15.5)).color(p.text_strong));
            ui.label(RichText::new("Dê exemplos de dois jeitos de falar. O motor mede no cérebro onde fica a diferença entre eles e, nas respostas, empurra a IA para um dos lados. Muda o jeito, o tom e o estilo; não ensina fatos novos.").color(p.muted).size(13.5));
            ui.add_space(10.0);
            let b = &mut self.brain;
            if b.a.is_empty() && b.b.is_empty() && theme::small_button(ui, p, "Usar um exemplo: animado × triste").clicked() {
                example(b);
            }
            ui.add_space(6.0);
            let half = (ui.available_width() - 16.0) / 2.0;
            ui.horizontal_top(|ui| {
                for (name, text, hint) in [(&mut b.a_name, &mut b.a, "jeito A"), (&mut b.b_name, &mut b.b, "jeito B")] {
                    ui.vertical(|ui| {
                        ui.set_width(half);
                        ui.add(egui::TextEdit::singleline(name).hint_text(format!("Nome do {hint} (ex.: Formal)")).desired_width(half));
                        ui.add_space(4.0);
                        ui.add(egui::TextEdit::multiline(text).hint_text("Exemplos, um por linha").desired_rows(5).desired_width(half));
                    });
                }
            });
            ui.add_space(8.0);
            ui.horizontal(|ui| {
                if b.measuring {
                    ui.spinner();
                    ui.label(RichText::new("Medindo no cérebro…").color(p.muted).size(13.0));
                } else if theme::primary_button(ui, p, "Medir no cérebro", !b.model.is_empty()).clicked() {
                    measure = true;
                }
            });
            if !b.steer_err.is_empty() {
                ui.label(RichText::new(&b.steer_err).color(p.danger).size(13.0));
            }
            if let Some(info) = b.steer.clone() {
                ui.add_space(12.0);
                theme::section_label(ui, p, "Onde essa diferença fica no cérebro");
                separation_chart(ui, p, &info);
                ui.label(RichText::new(format!(
                    "A camada {} de {} é onde os dois jeitos mais se separam. O ajuste é aplicado nela.",
                    info.camada + 1,
                    info.camadas
                )).color(p.muted).size(13.0));
                ui.add_space(10.0);
                ui.horizontal(|ui| {
                    ui.label(RichText::new(format!("← mais {}", name_or(&b.b_name, "B"))).color(p.muted).size(13.0));
                    ui.add(egui::Slider::new(&mut b.force, -MAX_FORCE..=MAX_FORCE).step_by(0.25).show_value(true));
                    ui.label(RichText::new(format!("mais {} →", name_or(&b.a_name, "A"))).color(p.muted).size(13.0));
                });
                ui.label(RichText::new("Até 2 é um empurrão suave. Perto de 3 a IA começa a se perder.").color(p.faint).size(12.5));
                if b.steer_model != b.model {
                    ui.label(RichText::new("Esse ajuste foi medido em outra IA. Meça de novo para usar nesta.").color(p.warn_ink).size(13.0));
                }
            }
        });
        if measure {
            self.steer_measure();
        }
    }
}

fn name_or<'a>(s: &'a str, d: &'a str) -> &'a str {
    if s.trim().is_empty() {
        d
    } else {
        s.trim()
    }
}

fn steer_label(b: &Brain) -> String {
    format!("{} × {}", name_or(&b.a_name, "A"), name_or(&b.b_name, "B"))
}

pub fn card(p: &Palette) -> egui::Frame {
    egui::Frame::new()
        .fill(if p.dark { p.raised } else { Color32::WHITE })
        .stroke(Stroke::new(1.0_f32, p.panel_border))
        .corner_radius(CornerRadius::same(16))
        .shadow(theme::card_shadow(p))
        .inner_margin(Margin::same(20))
}

/// As abas Simples e Complexo.
fn tabs(ui: &mut egui::Ui, p: &Palette, simple: &mut bool) {
    ui.horizontal(|ui| {
        ui.spacing_mut().item_spacing.x = 6.0;
        for (is_simple, label) in [(true, "Simples"), (false, "Complexo")] {
            let on = *simple == is_simple;
            let text = RichText::new(label)
                .font(if on {
                    theme::strong(14.0)
                } else {
                    theme::body(14.0)
                })
                .color(if on { p.text_strong } else { p.muted });
            let r = ui.add(
                egui::Button::new(text)
                    .fill(if on { p.active } else { Color32::TRANSPARENT })
                    .stroke(if on {
                        Stroke::new(1.0_f32, p.panel_border)
                    } else {
                        Stroke::NONE
                    })
                    .corner_radius(CornerRadius::same(10))
                    .min_size(vec2(110.0, 34.0)),
            );
            if r.clicked() {
                *simple = is_simple;
            }
        }
    });
}
/// Barras de quanto os dois jeitos se separam em cada camada.
fn separation_chart(ui: &mut egui::Ui, p: &Palette, info: &SteerInfo) {
    let n = info.separacao.len().max(1);
    let (rect, resp) = ui.allocate_exact_size(vec2(ui.available_width(), 70.0), Sense::hover());
    let maxv = info.separacao.iter().cloned().fold(0.001f32, f32::max);
    let w = rect.width() / n as f32;
    let painter = ui.painter();
    for (i, v) in info.separacao.iter().enumerate() {
        let h = (v / maxv) * (rect.height() - 4.0);
        let x = rect.left() + i as f32 * w;
        let r = Rect::from_min_max(
            pos2(x + w * 0.15, rect.bottom() - h),
            pos2(x + w * 0.85, rect.bottom()),
        );
        let c = if i == info.camada { p.accent } else { p.faint };
        painter.rect_filled(r, CornerRadius::same(2), c);
    }
    if let Some(pos) = resp.hover_pos() {
        let i = (((pos.x - rect.left()) / w) as usize).min(n - 1);
        if let Some(v) = info.separacao.get(i) {
            resp.on_hover_text(format!("Camada {}: separação {:.2}", i + 1, v));
        }
    }
}

fn run_title(r: &Run) -> String {
    match r.force {
        None => "Sem ajuste".to_string(),
        Some(f) => format!("Com ajuste (força {f:.2})"),
    }
}

/// O mapa do cerebro, as palavras e para onde a atencao olhou.
fn brain_view(ui: &mut egui::Ui, p: &Palette, b: &mut Brain) {
    if b.runs.len() > 1 {
        ui.horizontal(|ui| {
            for i in 0..b.runs.len() {
                if ui
                    .selectable_label(b.view_run == i, run_title(&b.runs[i]))
                    .clicked()
                {
                    b.view_run = i;
                    b.sel = Some(b.sel.unwrap_or(usize::MAX));
                }
            }
        });
        ui.add_space(6.0);
    }
    let run = b.view_run.min(b.runs.len() - 1);
    if b.runs[run].steps.is_empty() {
        ui.label(
            RichText::new("Esperando a primeira palavra…")
                .color(p.muted)
                .size(13.0),
        );
        return;
    }
    let cur = b.sel.unwrap_or(usize::MAX).min(b.runs[run].steps.len() - 1);
    let st = b.runs[run].steps[cur].clone();

    // legenda
    let mut follow = false;
    ui.horizontal(|ui| {
        let mut kinds: Vec<u8> = st.tipos.bytes().collect();
        kinds.sort();
        kinds.dedup();
        for k in kinds {
            let (r, _) = ui.allocate_exact_size(vec2(10.0, 10.0), Sense::hover());
            ui.painter()
                .rect_filled(r, CornerRadius::same(2), kind_color(k));
            ui.label(RichText::new(kind_name(k)).color(p.muted).size(12.5));
            ui.add_space(8.0);
        }
        ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
            if b.sel.is_some()
                && b.running
                && theme::small_button(ui, p, "Seguir ao vivo").clicked()
            {
                follow = true;
            }
            ui.label(
                RichText::new(format!("{} blocos", st.forca.len()))
                    .color(p.faint)
                    .size(12.5),
            );
        });
    });
    if follow {
        b.sel = None;
    }
    ui.add_space(2.0);
    ui.label(RichText::new("Em cima, a força de cada bloco; embaixo, cada bloco dividido em faixas. Cor mais forte, mais aquela parte mudou o pensamento para escrever esta palavra (comparando com as outras partes nesta mesma palavra).").color(p.faint).size(12.0));
    ui.add_space(4.0);
    draw_map(ui, p, &st);
    ui.horizontal(|ui| {
        ui.label(RichText::new("entrada").color(p.faint).size(12.0));
        ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
            ui.label(
                RichText::new("saída → próxima palavra")
                    .color(p.faint)
                    .size(12.0),
            );
        });
    });
    ui.add_space(4.0);
    if let Some(i) = busiest(&st) {
        let k = st.tipos.as_bytes().get(i).copied().unwrap_or(b'f');
        ui.label(RichText::new(format!(
            "Para escrever «{}», a parte que mais agiu foi o bloco {} ({}). O primeiro bloco fica de fora: ele sempre muda muito porque recebe a palavra crua.",
            shown(&st.texto),
            i + 1,
            kind_name(k)
        )).color(p.text).size(13.0));
    }

    // palavras
    ui.add_space(10.0);
    theme::section_label(ui, p, "Palavras (clique para ver o cérebro em cada uma)");
    let mut pick = None;
    egui::ScrollArea::vertical()
        .id_salt("brain_words")
        .max_height(150.0)
        .show(ui, |ui| {
            ui.horizontal_wrapped(|ui| {
                ui.spacing_mut().item_spacing = vec2(2.0, 4.0);
                for (i, s) in b.runs[run].steps.iter().enumerate() {
                    let on = i == cur;
                    let t = RichText::new(shown(&s.texto)).size(13.5).color(if on {
                        p.accent_text
                    } else {
                        p.text
                    });
                    let r = ui.add(
                        egui::Button::new(t)
                            .fill(if on { p.accent } else { p.chip })
                            .stroke(Stroke::NONE)
                            .corner_radius(CornerRadius::same(5))
                            .min_size(vec2(0.0, 22.0)),
                    );
                    if r.clicked() {
                        pick = Some(i);
                    }
                }
            });
        });
    if let Some(i) = pick {
        b.sel = Some(i);
    }

    // atencao
    if !st.olhou.is_empty() {
        ui.add_space(10.0);
        theme::section_label(
            ui,
            p,
            &format!(
                "Para escrever «{}», a atenção olhou mais para",
                shown(&st.texto)
            ),
        );
        let maxw = st.olhou.iter().map(|l| l.peso).fold(0.0001f32, f32::max);
        for l in &st.olhou {
            ui.horizontal(|ui| {
                ui.add_sized(
                    vec2(120.0, 20.0),
                    egui::Label::new(
                        RichText::new(shown(&l.texto))
                            .color(p.text_strong)
                            .size(13.0),
                    )
                    .truncate(),
                );
                let (r, _) = ui.allocate_exact_size(vec2(220.0, 10.0), Sense::hover());
                ui.painter().rect_filled(r, CornerRadius::same(5), p.chip);
                let mut f = r;
                f.set_width(r.width() * (l.peso / maxw));
                ui.painter()
                    .rect_filled(f, CornerRadius::same(5), kind_color(b'a'));
                ui.label(
                    RichText::new(format!("{:.1}%", l.peso * 100.0))
                        .color(p.muted)
                        .size(12.5),
                );
            });
        }
        ui.label(RichText::new("Peso médio de todas as cabeças de atenção. Marcas internas da conversa ficam de fora.").color(p.faint).size(12.0));
    }

    // respostas lado a lado
    if b.runs.len() > 1 {
        ui.add_space(12.0);
        theme::section_label(ui, p, "Respostas");
        let half = (ui.available_width() - 16.0) / 2.0;
        ui.horizontal_top(|ui| {
            for r in &b.runs {
                ui.vertical(|ui| {
                    ui.set_width(half);
                    ui.label(
                        RichText::new(run_title(r))
                            .font(theme::strong(13.5))
                            .color(p.text_strong),
                    );
                    let t = if r.text.trim().is_empty() {
                        "…".to_string()
                    } else {
                        r.text.trim().to_string()
                    };
                    ui.label(RichText::new(t).color(p.text).size(13.5));
                });
            }
        });
    }
}

/// Espalha os valores entre 0 e 1 (o menor vira 0, o maior vira 1).
fn stretch(v: &[f32]) -> Vec<f32> {
    let lo = v.iter().cloned().fold(f32::INFINITY, f32::min);
    let hi = v.iter().cloned().fold(f32::NEG_INFINITY, f32::max);
    if !(hi > lo) {
        return v.iter().map(|_| 0.5).collect();
    }
    v.iter().map(|x| (x - lo) / (hi - lo)).collect()
}

/// Cada coluna e um bloco (da entrada a saida); cada linha uma faixa. Quanto
/// mais forte a cor, mais aquela parte mudou o pensamento nesta palavra.
fn draw_map(ui: &mut egui::Ui, p: &Palette, st: &Step) {
    let n = st.forca.len().max(1);
    let bar_h = 34.0;
    let cell_h = 11.0;
    let h = bar_h + 6.0 + cell_h * REGIONS as f32;
    let (rect, resp) = ui.allocate_exact_size(vec2(ui.available_width(), h), Sense::hover());
    let painter = ui.painter_at(rect);
    let base = if p.dark { p.input } else { p.chip };
    painter.rect_filled(rect, CornerRadius::same(8), base);
    let w = rect.width() / n as f32;
    let gap = if w > 5.0 { 1.0 } else { 0.0 };
    let kinds = st.tipos.as_bytes();
    // as cores sao relativas a esta palavra: do bloco/faixa que menos agiu
    // (apagado) ao que mais agiu (cor cheia)
    let bars = stretch(&st.forca.iter().map(|v| level(*v)).collect::<Vec<_>>());
    let cells = stretch(&st.regioes.iter().map(|v| level(*v)).collect::<Vec<_>>());
    for i in 0..n {
        let col = kind_color(kinds.get(i).copied().unwrap_or(b'f'));
        let x0 = rect.left() + i as f32 * w;
        let t = bars.get(i).copied().unwrap_or(0.0);
        let bh = (bar_h - 4.0) * t.max(0.04);
        painter.rect_filled(
            Rect::from_min_max(
                pos2(x0 + gap, rect.top() + bar_h - bh),
                pos2(x0 + w - gap, rect.top() + bar_h),
            ),
            CornerRadius::same(1),
            theme::lerp(base, col, 0.35 + 0.65 * t),
        );
        for r in 0..REGIONS {
            let t = cells.get(i * REGIONS + r).copied().unwrap_or(0.0);
            let y0 = rect.top() + bar_h + 6.0 + r as f32 * cell_h;
            painter.rect_filled(
                Rect::from_min_max(
                    pos2(x0 + gap, y0 + gap),
                    pos2(x0 + w - gap, y0 + cell_h - gap),
                ),
                CornerRadius::ZERO,
                theme::lerp(base, col, 0.06 + 0.94 * t),
            );
        }
    }
    if let Some(pos) = resp.hover_pos() {
        let i = (((pos.x - rect.left()) / w) as usize).min(n - 1);
        let k = kinds.get(i).copied().unwrap_or(b'f');
        resp.on_hover_text(format!(
            "Bloco {} ({}): força {:.2}",
            i + 1,
            kind_name(k),
            st.forca.get(i).copied().unwrap_or(0.0)
        ));
    }
}

/// Um teste gravado (para as fotos do README): o mesmo formato que o motor manda.
#[derive(Deserialize)]
struct Demo {
    modelo: String,
    pergunta: String,
    #[serde(default)]
    a_nome: String,
    #[serde(default)]
    b_nome: String,
    #[serde(default)]
    a: String,
    #[serde(default)]
    b: String,
    ajuste: Option<SteerInfo>,
    #[serde(default)]
    forca: f32,
    execucoes: Vec<DemoRun>,
    sel: Option<usize>,
}

#[derive(Deserialize)]
struct DemoRun {
    forca: Option<f32>,
    texto: String,
    passos: Vec<Step>,
}

/// --cerebro: abre a pagina com um teste gravado do motor (fotos e testes).
pub fn load_demo(b: &mut Brain, path: &str) {
    let Ok(d) = std::fs::read_to_string(path)
        .map_err(|e| e.to_string())
        .and_then(|t| serde_json::from_str::<Demo>(&t).map_err(|e| e.to_string()))
    else {
        return;
    };
    b.model = d.modelo.clone();
    b.steer_model = d.modelo;
    b.prompt = d.pergunta;
    (b.a_name, b.b_name, b.a, b.b) = (d.a_nome, d.b_nome, d.a, d.b);
    b.steer = d.ajuste;
    b.force = d.forca;
    b.sel = d.sel;
    b.runs = d
        .execucoes
        .into_iter()
        .map(|r| Run {
            steps: r.passos,
            text: r.texto,
            force: r.forca,
        })
        .collect();
    b.view_run = b.runs.len().saturating_sub(1);
}
#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn le_o_que_o_motor_manda() {
        let s: Step = serde_json::from_str(r#"{"texto":" Paris","tipos":"af","forca":[18.0,0.3],"regioes":[0.1],"olhou":[{"texto":" capital","peso":0.09}]}"#).unwrap();
        assert_eq!(s.tipos, "af");
        assert_eq!(s.olhou[0].texto, " capital");
        assert_eq!(busiest(&s), Some(1));
        let i: SteerInfo =
            serde_json::from_str(r#"{"camada":9,"camadas":36,"separacao":[0.2,0.5]}"#).unwrap();
        assert_eq!((i.camada, i.camadas), (9, 36));
    }

    #[test]
    fn escala_de_cor() {
        assert_eq!(level(0.0), 0.0);
        assert_eq!(level(100.0), 1.0);
        assert!(level(0.5) > level(0.1));
        assert_eq!(shown("\n"), "↵");
        assert_eq!(shown(" "), "␣");
        assert_eq!(lines(" a \n\n b"), vec!["a", "b"]);
        assert_eq!(stretch(&[1.0, 2.0, 3.0]), vec![0.0, 0.5, 1.0]);
        assert_eq!(stretch(&[2.0, 2.0]), vec![0.5, 0.5]);
    }
}
