//! A treinadora: uma IA grande (da internet) treina sozinha uma IA do PC.
//! Ela recebe o objetivo, aplica uma prova, cria as aulas (exemplos de
//! pergunta e resposta), manda o motor treinar (LoRA), aplica a prova de novo
//! e repete onde a aluna ainda erra. O app so executa as acoes que ela pede.
use crate::app::{App, Bg};
use crate::llm::{self, ChatRequest, LlmEvent};
use crate::openrouter::{self, CoachModel};
use crate::theme::{self, Palette};
use eframe::egui::{self, pos2, vec2, CornerRadius, RichText, Sense, Stroke};
use serde::Deserialize;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

const MAX_TURNS: usize = 40;
const MAX_LESSONS: usize = 2000;

#[derive(Clone, Default, Deserialize, Debug)]
#[serde(default)]
pub struct TrainState {
    pub estado: String,
    pub passo: usize,
    pub total: usize,
    pub rodada: usize,
    #[serde(deserialize_with = "list")]
    pub perdas: Vec<f32>,
    #[serde(deserialize_with = "list")]
    pub prova: Vec<f32>,
    pub exemplos: usize,
    pub restante_s: u64,
    pub erro: String,
}

/// Aceita null como lista vazia.
fn list<'de, D: serde::Deserializer<'de>>(d: D) -> Result<Vec<f32>, D::Error> {
    Ok(Option::<Vec<f32>>::deserialize(d)?.unwrap_or_default())
}

#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Kind {
    Think,
    Action,
    Result,
    Error,
}

#[derive(Clone, Debug)]
pub struct Item {
    pub kind: Kind,
    pub text: String,
}

pub enum CoachEv {
    Log(Item),
    Train(TrainState),
    Grade(String, f32),
    Lessons(usize),
    Done(Result<String, String>),
    /// Volta do login na OpenRouter (a chave).
    Login(Result<String, String>),
    /// A lista das IAs abertas da OpenRouter.
    Models(Result<Vec<CoachModel>, String>),
}

#[derive(Default)]
pub struct Coach {
    /// Chave da OpenRouter (vazia: ainda nao entrou).
    pub key: String,
    pub key_loaded: bool,
    pub logging_in: bool,
    pub models: Vec<CoachModel>,
    pub models_state: Fetch,
    pub model_filter: String,
    pub model: String,
    pub student: String,
    pub goal: String,
    pub name: String,
    pub running: bool,
    pub cancel: Option<Arc<AtomicBool>>,
    pub log: Vec<Item>,
    pub train: Option<TrainState>,
    pub grades: Vec<(String, f32)>,
    pub lessons: usize,
    pub summary: String,
    pub error: String,
    pub trained: String, // id da IA treinada ("base+nome") quando acaba
}

#[derive(Default, PartialEq)]
pub enum Fetch {
    #[default]
    Idle,
    Loading,
    Done,
    Failed(String),
}

/// Nome de arquivo a partir do objetivo: "Cibersegurança e código" -> "ciberseguranca-e-codigo".
pub fn slug(s: &str) -> String {
    let mut out = String::new();
    for c in s.to_lowercase().chars() {
        let c = match c {
            'á' | 'à' | 'â' | 'ã' => 'a',
            'é' | 'ê' => 'e',
            'í' => 'i',
            'ó' | 'ô' | 'õ' => 'o',
            'ú' | 'ü' => 'u',
            'ç' => 'c',
            c => c,
        };
        if c.is_ascii_alphanumeric() {
            out.push(c);
        } else if !out.ends_with('-') && !out.is_empty() {
            out.push('-');
        }
    }
    let mut out = out.trim_matches('-').to_string();
    if out.len() > 32 {
        // corta no fim de uma palavra
        out.truncate(32);
        if let Some(i) = out.rfind('-') {
            out.truncate(i);
        }
    }
    out
}

/// Separa o pensamento da acao: o JSON do bloco ```acao (ou o ultimo JSON do texto).
pub fn parse(text: &str) -> (String, Option<serde_json::Value>) {
    let mut thought = text.to_string();
    for fence in ["```acao", "```ação", "```json", "```"] {
        if let Some(i) = text.rfind(fence) {
            let rest = &text[i + fence.len()..];
            if let Some(j) = rest.find("```") {
                if let Ok(v) = serde_json::from_str::<serde_json::Value>(rest[..j].trim()) {
                    thought = text[..i].trim().to_string();
                    return (thought, Some(v));
                }
            }
        }
    }
    if let (Some(i), Some(j)) = (text.find('{'), text.rfind('}')) {
        if i < j {
            if let Ok(v) = serde_json::from_str::<serde_json::Value>(&text[i..=j]) {
                thought = text[..i].trim().to_string();
                return (thought, Some(v));
            }
        }
    }
    (thought.trim().to_string(), None)
}

fn prompt(goal: &str, student: &str) -> String {
    format!(
        r#"Você é a TREINADORA de uma IA pequena que roda no computador do usuário (a ALUNA: {student}).
Objetivo do usuário para a aluna: {goal}

Você trabalha sozinha, passo a passo. Em cada resposta escreva um pensamento curto (1 a 3 frases, em português) e termine com UM bloco ```acao contendo um JSON. O app executa a ação e responde com o resultado.

Ações:
- {{"acao":"perguntar","versao":"base"|"treinada","perguntas":["..."]}}  faz até 12 perguntas para a aluna e mostra as respostas ("treinada" só depois de treinar).
- {{"acao":"aulas","exemplos":[{{"pergunta":"...","resposta":"..."}}]}}  guarda até 25 aulas por vez.
- {{"acao":"treinar","rodadas":2,"taxa":0.0002,"continuar":false}}  treina a aluna com todas as aulas guardadas (pode levar de minutos a horas). Para treinar de novo depois de mais aulas, use "continuar": true.
- {{"acao":"nota","quando":"antes"|"depois","nota":0-10,"comentario":"..."}}  registra a nota da prova.
- {{"acao":"fim","resumo":"..."}}  encerra, com um resumo para o usuário.

Como trabalhar:
1. Prova inicial: crie de 8 a 12 perguntas variadas sobre o objetivo, guarde para você as respostas ideais, pergunte à aluna (versão base) e dê a nota "antes".
2. Monte um currículo com os assuntos do objetivo.
3. Crie as aulas, em lotes. Respostas corretas, claras e no tamanho que uma IA pequena consegue imitar (até umas 250 palavras), na língua do usuário. Varie o jeito de perguntar. Uns 15% das aulas devem ser de assuntos gerais (conversa comum, perguntas simples), para a aluna não esquecer o resto. Não ensine nada que você não tem certeza que está certo. Faça entre 120 e 400 aulas no primeiro treino.
4. Treine.
5. Aplique a mesma prova na versão treinada e dê a nota "depois".
6. Se ainda está fraca, veja onde errou, crie aulas sobre esses pontos e treine de novo com "continuar": true. No máximo 3 treinos.
7. Encerre com "fim".

Segurança: em assuntos de segurança ensine a entender, analisar e defender (análise de código e de binários, engenharia reversa para entender programas, CTF, correção de falhas). Não ensine a atacar sistemas de outras pessoas sem permissão nem a criar programas maliciosos prontos.

A aluna é pequena: não espere que ela vire uma IA grande. O objetivo é ela ficar claramente melhor no assunto."#
    )
}

struct Cfg {
    chat: ChatRequest,
    engine: String,
    student: String,
    name: String,
    goal: String,
}

fn agent(secs: u64) -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(std::time::Duration::from_secs(10))
        .timeout_read(std::time::Duration::from_secs(secs))
        .build()
}

fn engine_err(e: ureq::Error) -> String {
    match e {
        ureq::Error::Status(_, r) => {
            serde_json::from_str::<serde_json::Value>(&r.into_string().unwrap_or_default())
                .ok()
                .and_then(|v| {
                    v.pointer("/error/message")
                        .and_then(|m| m.as_str())
                        .map(String::from)
                })
                .unwrap_or_else(|| "o motor recusou o pedido".into())
        }
        e => format!("não consegui falar com o motor: {e}"),
    }
}

/// Uma resposta inteira da treinadora.
fn ask(cfg: &Cfg, msgs: &[(String, String)], cancel: &Arc<AtomicBool>) -> Result<String, String> {
    let mut req = cfg.chat.clone();
    req.messages = msgs.to_vec();
    let mut out = String::new();
    let mut err = None;
    llm::stream_chat(req, cancel.clone(), |ev| match ev {
        LlmEvent::Delta(t) => out.push_str(&t),
        LlmEvent::Error(e) => err = Some(e),
        _ => {}
    });
    match err {
        Some(e) => Err(e),
        None if out.trim().is_empty() => Err("A treinadora não respondeu nada.".into()),
        None => Ok(out),
    }
}

/// Pergunta para a aluna (no motor do PC).
fn ask_student(cfg: &Cfg, model: &str, q: &str) -> String {
    let body = serde_json::json!({"model": model, "stream": false,
        "messages": [{"role": "user", "content": q}], "open_llms": {"sem_memoria": true}});
    match agent(900)
        .post(&format!("{}/chat/completions", cfg.engine))
        .send_json(body)
    {
        Ok(r) => r
            .into_json::<serde_json::Value>()
            .ok()
            .and_then(|v| {
                v.pointer("/choices/0/message/content")
                    .and_then(|c| c.as_str())
                    .map(String::from)
            })
            .unwrap_or_default()
            .trim()
            .to_string(),
        Err(e) => format!("(erro: {})", engine_err(e)),
    }
}
fn short(s: &str, n: usize) -> String {
    let s = s.split_whitespace().collect::<Vec<_>>().join(" ");
    if s.chars().count() <= n {
        s
    } else {
        format!("{}…", s.chars().take(n).collect::<String>())
    }
}

fn str_of<'a>(v: &'a serde_json::Value, k: &str) -> &'a str {
    v.get(k).and_then(|x| x.as_str()).unwrap_or("").trim()
}

fn run(cfg: Cfg, cancel: Arc<AtomicBool>, send: impl Fn(CoachEv)) {
    let log = |kind, text: String| send(CoachEv::Log(Item { kind, text }));
    let mut msgs: Vec<(String, String)> =
        vec![("user".into(), format!("Comece. Objetivo: {}", cfg.goal))];
    let mut lessons: Vec<(String, String)> = Vec::new();
    let mut trained = false;
    for _ in 0..MAX_TURNS {
        if cancel.load(Ordering::Relaxed) {
            return send(CoachEv::Done(Err("Parado.".into())));
        }
        let text = match ask(&cfg, &msgs, &cancel) {
            Ok(t) => t,
            Err(e) => return send(CoachEv::Done(Err(e))),
        };
        if cancel.load(Ordering::Relaxed) {
            return send(CoachEv::Done(Err("Parado.".into())));
        }
        let (thought, action) = parse(&text);
        if !thought.is_empty() {
            log(Kind::Think, short(&thought, 700));
        }
        let mut stored = text.clone();
        let v = action.unwrap_or(serde_json::Value::Null);
        let result = match v.get("acao").and_then(|a| a.as_str()) {
            None => "Não achei a ação. Termine a resposta com um bloco ```acao contendo um JSON."
                .to_string(),
            Some("aulas") => {
                let mut added = 0;
                let mut last = None;
                for e in v
                    .get("exemplos")
                    .and_then(|x| x.as_array())
                    .into_iter()
                    .flatten()
                {
                    let (q, a) = (str_of(e, "pergunta"), str_of(e, "resposta"));
                    if q.is_empty()
                        || a.is_empty()
                        || lessons.len() >= MAX_LESSONS
                        || lessons.iter().any(|(x, _)| x == q)
                    {
                        continue;
                    }
                    lessons.push((q.to_string(), a.to_string()));
                    last = Some((q.to_string(), a.to_string()));
                    added += 1;
                }
                // as aulas ja estao guardadas: nao precisam voltar inteiras a cada passo
                stored = format!("{thought}\n\n```acao\n{{\"acao\":\"aulas\",\"exemplos\":\"[{added} aulas enviadas]\"}}\n```");
                send(CoachEv::Lessons(lessons.len()));
                log(
                    Kind::Action,
                    format!("Criou {added} aulas (total {}).", lessons.len()),
                );
                if let Some((q, a)) = last {
                    log(
                        Kind::Result,
                        format!("Exemplo: {} → {}", short(&q, 120), short(&a, 180)),
                    );
                }
                format!("Guardei {added} aulas novas. Total: {}.", lessons.len())
            }
            Some("perguntar") => {
                let base = str_of(&v, "versao") != "treinada";
                if !base && !trained {
                    "Ainda não existe versão treinada: treine antes.".to_string()
                } else {
                    let model = if base {
                        cfg.student.clone()
                    } else {
                        format!("{}+{}", cfg.student, cfg.name)
                    };
                    let qs: Vec<String> = v
                        .get("perguntas")
                        .and_then(|x| x.as_array())
                        .into_iter()
                        .flatten()
                        .filter_map(|q| q.as_str().map(|s| s.trim().to_string()))
                        .filter(|q| !q.is_empty())
                        .take(12)
                        .collect();
                    log(
                        Kind::Action,
                        format!(
                            "Fez {} perguntas à aluna ({}).",
                            qs.len(),
                            if base {
                                "antes do treino"
                            } else {
                                "depois do treino"
                            }
                        ),
                    );
                    let mut out = String::new();
                    for (i, q) in qs.iter().enumerate() {
                        if cancel.load(Ordering::Relaxed) {
                            break;
                        }
                        let a = ask_student(&cfg, &model, q);
                        log(
                            Kind::Result,
                            format!("{} → {}", short(q, 100), short(&a, 220)),
                        );
                        out.push_str(&format!(
                            "{}. Pergunta: {q}\nResposta da aluna: {}\n\n",
                            i + 1,
                            crate::tools::clip(&a, 1500)
                        ));
                    }
                    if out.is_empty() {
                        "Nenhuma pergunta veio na ação.".to_string()
                    } else {
                        out
                    }
                }
            }
            Some("treinar") => {
                if lessons.is_empty() {
                    "Não há aulas guardadas: crie aulas antes.".to_string()
                } else {
                    let cont = v
                        .get("continuar")
                        .and_then(|x| x.as_bool())
                        .unwrap_or(false)
                        && trained;
                    // 1 em cada 20 aulas fica de fora: mede se ela aprendeu ou so decorou
                    let pair = |(q, a): &(String, String)| serde_json::json!({"pergunta": q, "resposta": a});
                    let train: Vec<_> = lessons
                        .iter()
                        .enumerate()
                        .filter(|(i, _)| lessons.len() < 40 || i % 20 != 19)
                        .map(|(_, l)| pair(l))
                        .collect();
                    let test: Vec<_> = lessons
                        .iter()
                        .enumerate()
                        .filter(|(i, _)| lessons.len() >= 40 && i % 20 == 19)
                        .map(|(_, l)| pair(l))
                        .collect();
                    let body = serde_json::json!({
                        "model": cfg.student, "nome": cfg.name, "exemplos": train, "prova": test,
                        "rodadas": v.get("rodadas").and_then(|x| x.as_u64()).unwrap_or(2).clamp(1, 6),
                        "taxa": v.get("taxa").and_then(|x| x.as_f64()).unwrap_or(2e-4).clamp(1e-5, 1e-3),
                        "continuar": cont,
                    });
                    log(
                        Kind::Action,
                        format!(
                            "Mandou treinar com {} aulas{}.",
                            train.len(),
                            if cont { " (continuando o treino)" } else { "" }
                        ),
                    );
                    match train_and_wait(&cfg, body, &cancel, &send) {
                        Ok(r) => {
                            trained = true;
                            log(Kind::Result, r.clone());
                            r
                        }
                        Err(e) if cancel.load(Ordering::Relaxed) => {
                            return send(CoachEv::Done(Err(e)))
                        }
                        Err(e) => {
                            log(Kind::Error, format!("O treino falhou: {e}"));
                            format!("O treino falhou: {e}")
                        }
                    }
                }
            }
            Some("nota") => {
                let n = v
                    .get("nota")
                    .and_then(|x| x.as_f64())
                    .unwrap_or(0.0)
                    .clamp(0.0, 10.0) as f32;
                let when = if str_of(&v, "quando") == "depois" {
                    "depois"
                } else {
                    "antes"
                };
                send(CoachEv::Grade(when.to_string(), n));
                log(
                    Kind::Action,
                    format!(
                        "Nota {when} do treino: {n}/10. {}",
                        short(str_of(&v, "comentario"), 300)
                    ),
                );
                "Anotado.".to_string()
            }
            Some("fim") => return send(CoachEv::Done(Ok(str_of(&v, "resumo").to_string()))),
            Some(other) => format!("A ação \"{other}\" não existe."),
        };
        msgs.push(("assistant".into(), stored));
        msgs.push(("user".into(), format!("Resultado:\n{result}")));
    }
    send(CoachEv::Done(Err(
        "A treinadora passou do limite de passos sem encerrar.".into(),
    )))
}

fn train_and_wait(
    cfg: &Cfg,
    body: serde_json::Value,
    cancel: &Arc<AtomicBool>,
    send: &impl Fn(CoachEv),
) -> Result<String, String> {
    let url = format!("{}/treino", cfg.engine);
    agent(60).post(&url).send_json(body).map_err(engine_err)?;
    loop {
        for _ in 0..12 {
            std::thread::sleep(std::time::Duration::from_millis(250));
            if cancel.load(Ordering::Relaxed) {
                let _ = agent(10).delete(&url).call();
                return Err("Parado.".into());
            }
        }
        let st: TrainState = agent(30)
            .get(&url)
            .call()
            .map_err(engine_err)?
            .into_json()
            .map_err(|e| e.to_string())?;
        send(CoachEv::Train(st.clone()));
        match st.estado.as_str() {
            "pronto" => {
                let (a, b) = (
                    st.perdas.first().copied().unwrap_or(0.0),
                    st.perdas.last().copied().unwrap_or(0.0),
                );
                let mut r = format!("Treino pronto em {} passos. Erro médio nas aulas: {a:.2} no começo, {b:.2} no fim.", st.passo);
                if st.prova.len() >= 2 {
                    r.push_str(&format!(
                        " Nas aulas separadas (que ela não viu no treino) o erro foi de {:.2} para {:.2}.",
                        st.prova[0],
                        st.prova[st.prova.len() - 1]
                    ));
                }
                return Ok(r);
            }
            "erro" | "parado" => {
                return Err(if st.erro.is_empty() {
                    "o treino parou".into()
                } else {
                    st.erro
                })
            }
            _ => {}
        }
    }
}
impl App {
    pub fn coach_event(&mut self, ev: CoachEv) {
        let c = &mut self.coach;
        match ev {
            CoachEv::Log(i) => {
                c.log.push(i);
                if c.log.len() > 400 {
                    c.log.remove(0);
                }
            }
            CoachEv::Train(st) => {
                let done = st.estado == "pronto"
                    && c.train
                        .as_ref()
                        .map(|t| t.estado != "pronto")
                        .unwrap_or(true);
                c.train = Some(st);
                if done {
                    c.trained = format!("{}+{}", c.student, c.name);
                    self.load_catalog();
                }
            }
            CoachEv::Login(r) => {
                c.logging_in = false;
                match r {
                    Ok(k) => {
                        if let Err(e) = openrouter::save_key(&k) {
                            c.error = format!("Entrei, mas não consegui guardar o login: {e}");
                        } else {
                            c.error.clear();
                        }
                        c.key = k;
                    }
                    Err(e) => c.error = format!("O login na OpenRouter não deu certo: {e}"),
                }
            }
            CoachEv::Models(r) => match r {
                Ok(l) => {
                    c.models = l;
                    c.models_state = Fetch::Done;
                }
                Err(e) => c.models_state = Fetch::Failed(e),
            },
            CoachEv::Grade(when, n) => c.grades.push((when, n)),
            CoachEv::Lessons(n) => c.lessons = n,
            CoachEv::Done(r) => {
                c.running = false;
                c.cancel = None;
                match r {
                    Ok(s) => c.summary = s,
                    Err(e) => c.error = e,
                }
            }
        }
    }

    fn coach_send(&self) -> impl Fn(CoachEv) + Send + 'static {
        let (tx, ctx) = (self.tx.clone(), self.ctx.clone());
        move |ev| {
            let _ = tx.send(Bg::Coach(ev));
            ctx.request_repaint();
        }
    }

    fn coach_login(&mut self) {
        self.coach.logging_in = true;
        self.coach.error.clear();
        let send = self.coach_send();
        std::thread::spawn(move || {
            // nos testes, OPEN_LLMS_LOGIN_SEM_NAVEGADOR segue o endereco sem abrir o navegador
            let r = if std::env::var_os("OPEN_LLMS_LOGIN_SEM_NAVEGADOR").is_some() {
                openrouter::login(&|u| {
                    let u = u.to_string();
                    std::thread::spawn(move || {
                        let _ = ureq::get(&u).call();
                    });
                })
            } else {
                openrouter::login(&|u| crate::tools::open_external(u))
            };
            send(CoachEv::Login(r));
        });
    }

    fn coach_models(&mut self) {
        self.coach.models_state = Fetch::Loading;
        let send = self.coach_send();
        std::thread::spawn(move || send(CoachEv::Models(openrouter::list())));
    }
    fn coach_start(&mut self, student_label: String) {
        let c = &mut self.coach;
        c.error.clear();
        if !self.engine.ready {
            c.error =
                "O motor do Open-LLMs ainda está ligando. Tente de novo em alguns segundos.".into();
            return;
        }
        if c.key.is_empty() {
            c.error = "Entre com a OpenRouter para ter uma treinadora.".into();
            return;
        }
        if c.model.trim().is_empty() || c.student.is_empty() || c.goal.trim().is_empty() {
            c.error = "Escolha a treinadora, a aluna e escreva o objetivo.".into();
            return;
        }
        let name = slug(if c.name.trim().is_empty() {
            &c.goal
        } else {
            &c.name
        });
        if name.is_empty() {
            c.error = "Dê um nome para o treino (letras e números).".into();
            return;
        }
        c.name = name.clone();
        let cfg = Cfg {
            chat: ChatRequest {
                base_url: openrouter::api(),
                api_key: c.key.clone(),
                model: c.model.trim().to_string(),
                system: prompt(c.goal.trim(), &student_label),
                messages: Vec::new(),
                extra: None,
            },
            engine: self.engine.url().trim_end_matches('/').to_string(),
            student: c.student.clone(),
            name,
            goal: c.goal.trim().to_string(),
        };
        let cancel = Arc::new(AtomicBool::new(false));
        c.cancel = Some(cancel.clone());
        c.running = true;
        c.log.clear();
        c.grades.clear();
        c.train = None;
        c.lessons = 0;
        c.summary.clear();
        c.trained.clear();
        let send = self.coach_send();
        std::thread::spawn(move || run(cfg, cancel, send));
    }

    /// O cartao da treinadora (primeiro da aba Complexo).
    pub fn coach_card(&mut self, ui: &mut egui::Ui, p: &Palette, models: &[(String, String)]) {
        if !self.coach.key_loaded {
            self.coach.key_loaded = true;
            if self.coach.key.is_empty() {
                self.coach.key = openrouter::saved_key();
            }
        }
        if !self.coach.key.is_empty() && self.coach.models_state == Fetch::Idle {
            self.coach_models();
        }
        let students: Vec<(String, String)> = models
            .iter()
            .filter(|m| !m.0.contains('+'))
            .cloned()
            .collect();
        {
            let c = &mut self.coach;
            if !c.models.is_empty() && !c.models.iter().any(|m| m.id == c.model) {
                c.model = c.models[0].id.clone();
            }
            if !students.iter().any(|m| m.0 == c.student) {
                c.student = students
                    .iter()
                    .find(|m| m.0.contains("llama3.2-3b"))
                    .or(students.first())
                    .map(|m| m.0.clone())
                    .unwrap_or_default();
            }
        }
        let mut start = false;
        let mut stop = false;
        let mut login = false;
        let mut logout = false;
        let mut retry = false;
        crate::brain::card(p).show(ui, |ui| {
            ui.set_width(ui.available_width());
            ui.label(RichText::new("Treinar com uma IA treinadora").font(theme::strong(15.5)).color(p.text_strong));
            ui.label(RichText::new("Uma IA grande da OpenRouter treina uma IA do seu PC sozinha: aplica uma prova, cria as aulas, treina e repete onde a aluna ainda erra. Você só escreve o objetivo.").color(p.muted).size(13.5));
            ui.add_space(10.0);
            let c = &mut self.coach;
            if c.key.is_empty() {
                ui.label(RichText::new("Entre com a sua conta da OpenRouter. O login abre no navegador e o app não vê a sua senha. Criar a conta é grátis, e as IAs marcadas como grátis não custam nada (têm um limite de uso por dia).").color(p.text).size(13.5));
                ui.add_space(8.0);
                ui.horizontal(|ui| {
                    if c.logging_in {
                        ui.spinner();
                        ui.label(RichText::new("Esperando você entrar no navegador…").color(p.muted).size(13.0));
                    } else if theme::primary_button(ui, p, "Entrar com a OpenRouter", true).clicked() {
                        login = true;
                    }
                });
                if !c.error.is_empty() {
                    ui.add_space(6.0);
                    ui.label(RichText::new(&c.error).color(p.danger).size(13.0));
                }
                return;
            }
            let busy = c.running;
            egui::Grid::new("coach_grid").num_columns(2).spacing(vec2(12.0, 8.0)).show(ui, |ui| {
                ui.label(RichText::new("Treinadora").color(p.muted).size(13.0));
                ui.horizontal(|ui| {
                    ui.add_enabled_ui(!busy, |ui| match &c.models_state {
                        Fetch::Failed(e) => {
                            ui.label(RichText::new(e).color(p.danger).size(13.0));
                            if theme::ghost_button(ui, p, "Tentar de novo", true).clicked() {
                                retry = true;
                            }
                        }
                        Fetch::Done => {
                            let sel = c.models.iter().find(|m| m.id == c.model).map(|m| m.name.clone()).unwrap_or_else(|| c.model.clone());
                            egui::ComboBox::from_id_salt("coach_model").selected_text(sel).width(320.0).height(360.0).show_ui(ui, |ui| {
                                ui.add(egui::TextEdit::singleline(&mut c.model_filter).hint_text("Procurar (ex.: qwen, deepseek, grátis)").desired_width(300.0));
                                let f = c.model_filter.trim().to_lowercase();
                                for m in &c.models {
                                    if f.is_empty() || m.name.to_lowercase().contains(&f) || m.id.contains(&f) {
                                        ui.selectable_value(&mut c.model, m.id.clone(), &m.name);
                                    }
                                }
                            });
                        }
                        _ => {
                            ui.spinner();
                            ui.label(RichText::new("Buscando as IAs abertas…").color(p.muted).size(13.0));
                        }
                    });
                    if !busy && theme::ghost_button(ui, p, "Sair da OpenRouter", true).clicked() {
                        logout = true;
                    }
                });
                ui.end_row();
                ui.label(RichText::new("Aluna").color(p.muted).size(13.0));
                ui.add_enabled_ui(!busy, |ui| {
                    if students.is_empty() {
                        ui.label(RichText::new("Baixe uma IA do motor do Open-LLMs (por exemplo Llama 3.2 3B).").color(p.muted).size(13.0));
                    } else {
                        let sname = students.iter().find(|m| m.0 == c.student).map(|m| m.1.clone()).unwrap_or_default();
                        egui::ComboBox::from_id_salt("coach_student").selected_text(sname).width(200.0).show_ui(ui, |ui| {
                            for (id, n) in &students {
                                ui.selectable_value(&mut c.student, id.clone(), n);
                            }
                        });
                    }
                });
                ui.end_row();
                ui.label(RichText::new("Objetivo").color(p.muted).size(13.0));
                ui.add_enabled(!busy, egui::TextEdit::multiline(&mut c.goal).hint_text("Ex.: especialista em cibersegurança, código e engenharia reversa").desired_rows(2).desired_width(ui.available_width()));
                ui.end_row();
                ui.label(RichText::new("Nome").color(p.muted).size(13.0));
                ui.add_enabled(!busy, egui::TextEdit::singleline(&mut c.name).hint_text(if c.goal.trim().is_empty() { "nome do treino".to_string() } else { slug(&c.goal) }).desired_width(260.0));
                ui.end_row();
            });
            ui.add_space(4.0);
            let paid = c.models.iter().any(|m| m.id == c.model && !m.free);
            let note = if paid {
                "Só aparecem IAs abertas, que permitem usar as respostas para treinar outra IA. Esta cobra pelo uso na sua conta da OpenRouter; as marcadas como grátis não custam nada."
            } else {
                "Só aparecem IAs abertas, que permitem usar as respostas para treinar outra IA."
            };
            ui.label(RichText::new(note).color(p.muted).size(12.5));
            ui.add_space(10.0);
            ui.horizontal(|ui| {
                if busy {
                    if theme::ghost_button(ui, p, "Parar", true).clicked() {
                        stop = true;
                    }
                    ui.spinner();
                    ui.label(RichText::new("A treinadora está trabalhando. Pode levar de minutos a horas, e o processador fica no máximo nesse tempo; o app pode ficar aberto em outra página.").color(p.muted).size(13.0));
                } else if theme::primary_button(ui, p, "Começar o treino", !c.goal.trim().is_empty() && !c.student.is_empty() && !c.model.is_empty()).clicked() {
                    start = true;
                }
            });
            if !c.error.is_empty() {
                ui.add_space(6.0);
                let col = if c.error == "Parado." { p.muted } else { p.danger };
                ui.label(RichText::new(&c.error).color(col).size(13.0));
            }
            coach_progress(ui, p, c);
        });
        if login {
            self.coach_login();
        }
        if logout {
            openrouter::forget_key();
            let c = &mut self.coach;
            c.key.clear();
            c.models.clear();
            c.model.clear();
            c.models_state = Fetch::Idle;
        }
        if retry {
            self.coach_models();
        }
        if stop {
            if let Some(x) = &self.coach.cancel {
                x.store(true, Ordering::Relaxed);
            }
        }
        if start {
            let label = students
                .iter()
                .find(|m| m.0 == self.coach.student)
                .map(|m| m.1.clone())
                .unwrap_or_default();
            self.coach_start(label);
        }
    }
}
fn coach_progress(ui: &mut egui::Ui, p: &Palette, c: &Coach) {
    if c.log.is_empty() && c.train.is_none() && c.summary.is_empty() {
        return;
    }
    ui.add_space(12.0);
    // numeros principais
    ui.horizontal_wrapped(|ui| {
        ui.spacing_mut().item_spacing.x = 18.0;
        stat(ui, p, "Aulas", &c.lessons.to_string());
        let before = c.grades.iter().find(|g| g.0 == "antes").map(|g| g.1);
        let after = c.grades.iter().rev().find(|g| g.0 == "depois").map(|g| g.1);
        if let Some(b) = before {
            stat(ui, p, "Nota antes", &format!("{b:.0}/10"));
        }
        if let Some(a) = after {
            stat(ui, p, "Nota depois", &format!("{a:.0}/10"));
        }
        if let Some(t) = &c.train {
            if !t.perdas.is_empty() {
                stat(
                    ui,
                    p,
                    "Erro nas aulas",
                    &format!("{:.2}", t.perdas[t.perdas.len() - 1]),
                );
            }
        }
    });
    if let Some(t) = &c.train {
        if t.estado == "treinando" || t.estado == "preparando" {
            ui.add_space(8.0);
            let frac = if t.total > 0 {
                t.passo as f32 / t.total as f32
            } else {
                0.0
            };
            theme::progress(ui, p, frac, 6.0);
            let left = if t.restante_s > 0 {
                format!(" · faltam uns {} min", t.restante_s.div_ceil(60))
            } else {
                String::new()
            };
            let label = if t.estado == "preparando" {
                "Preparando os exemplos…".to_string()
            } else {
                format!("Treinando: passo {} de {}{left}", t.passo, t.total)
            };
            ui.label(RichText::new(label).color(p.muted).size(12.5));
        }
        if t.perdas.len() >= 2 {
            ui.add_space(8.0);
            theme::section_label(ui, p, "Erro da aluna nas aulas (quanto menor, melhor)");
            loss_chart(ui, p, &t.perdas);
        }
    }
    if !c.summary.is_empty() {
        ui.add_space(10.0);
        ui.label(
            RichText::new("Pronto")
                .font(theme::strong(14.0))
                .color(p.text_strong),
        );
        ui.label(RichText::new(&c.summary).color(p.text).size(13.5));
        if !c.trained.is_empty() {
            ui.label(RichText::new("A IA treinada já aparece na lista de IAs do chat, com o nome do treino no fim.").color(p.muted).size(13.0));
        }
    }
    if !c.log.is_empty() {
        ui.add_space(10.0);
        theme::section_label(ui, p, "O que a treinadora está fazendo");
        egui::Frame::new()
            .fill(if p.dark { p.input } else { p.chip })
            .corner_radius(CornerRadius::same(10))
            .inner_margin(egui::Margin::same(12))
            .show(ui, |ui| {
                ui.set_width(ui.available_width());
                egui::ScrollArea::vertical()
                    .max_height(280.0)
                    .stick_to_bottom(true)
                    .show(ui, |ui| {
                        for it in &c.log {
                            let (col, prefix) = match it.kind {
                                Kind::Think => (p.muted, ""),
                                Kind::Action => (p.text_strong, "▸ "),
                                Kind::Result => (p.text, "   "),
                                Kind::Error => (p.danger, "! "),
                            };
                            ui.label(
                                RichText::new(format!("{prefix}{}", it.text))
                                    .color(col)
                                    .size(12.5),
                            );
                            ui.add_space(2.0);
                        }
                    });
            });
    }
}

fn stat(ui: &mut egui::Ui, p: &Palette, label: &str, value: &str) {
    ui.vertical(|ui| {
        ui.label(RichText::new(label).color(p.faint).size(11.5));
        ui.label(
            RichText::new(value)
                .font(theme::strong(18.0))
                .color(p.text_strong),
        );
    });
}

/// Linha do erro a cada passo do treino.
fn loss_chart(ui: &mut egui::Ui, p: &Palette, v: &[f32]) {
    let (rect, resp) = ui.allocate_exact_size(vec2(ui.available_width(), 80.0), Sense::hover());
    let painter = ui.painter_at(rect);
    painter.rect_filled(
        rect,
        CornerRadius::same(8),
        if p.dark { p.input } else { p.chip },
    );
    let hi = v.iter().cloned().fold(0.01f32, f32::max);
    let inner = rect.shrink(8.0);
    let pt = |i: usize, y: f32| {
        pos2(
            inner.left() + inner.width() * i as f32 / (v.len() - 1).max(1) as f32,
            inner.bottom() - inner.height() * (y / hi).clamp(0.0, 1.0),
        )
    };
    let pts: Vec<_> = v.iter().enumerate().map(|(i, y)| pt(i, *y)).collect();
    painter.add(egui::Shape::line(pts, Stroke::new(2.0_f32, p.accent)));
    if let Some(pos) = resp.hover_pos() {
        let i = (((pos.x - inner.left()) / inner.width() * (v.len() - 1) as f32)
            .round()
            .max(0.0) as usize)
            .min(v.len() - 1);
        painter.circle_filled(pt(i, v[i]), 3.5, p.accent);
        resp.on_hover_text(format!("Passo {}: erro {:.3}", i + 1, v[i]));
    }
}

/// --treinadora: abre a pagina com um treino gravado (fotos e testes).
pub fn load_demo(app: &mut App, path: &str) {
    let Ok(v) = std::fs::read_to_string(path)
        .map_err(|e| e.to_string())
        .and_then(|t| serde_json::from_str::<serde_json::Value>(&t).map_err(|e| e.to_string()))
    else {
        return;
    };
    let s = |k: &str| v.get(k).and_then(|x| x.as_str()).unwrap_or("").to_string();
    let c = &mut app.coach;
    // a foto mostra a tela ja com o login feito (a chave nao e guardada)
    c.key = "demo".into();
    c.key_loaded = true;
    c.models_state = Fetch::Done;
    c.models = vec![CoachModel {
        id: s("modelo"),
        name: s("modelo_nome"),
        free: v.get("gratis").and_then(|x| x.as_bool()).unwrap_or(false),
    }];
    c.model = s("modelo");
    c.student = s("aluna");
    c.goal = s("objetivo");
    c.name = s("nome");
    c.summary = s("resumo");
    c.lessons = v.get("aulas").and_then(|x| x.as_u64()).unwrap_or(0) as usize;
    c.log = v
        .get("log")
        .and_then(|x| x.as_array())
        .into_iter()
        .flatten()
        .filter_map(|it| {
            let kind = match it.get(0)?.as_str()? {
                "Think" => Kind::Think,
                "Action" => Kind::Action,
                "Error" => Kind::Error,
                _ => Kind::Result,
            };
            Some(Item {
                kind,
                text: it.get(1)?.as_str()?.to_string(),
            })
        })
        .collect();
    c.grades = v
        .get("notas")
        .and_then(|x| x.as_array())
        .into_iter()
        .flatten()
        .filter_map(|g| Some((g.get(0)?.as_str()?.to_string(), g.get(1)?.as_f64()? as f32)))
        .collect();
    c.train = v
        .get("treino")
        .and_then(|t| serde_json::from_value(t.clone()).ok());
    if !c.summary.is_empty() {
        c.trained = format!("{}+{}", c.student, c.name);
    }
}
#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn le_a_acao_da_treinadora() {
        let (t, v) = parse("Vou testar.\n\n```acao\n{\"acao\":\"perguntar\",\"versao\":\"base\",\"perguntas\":[\"oi\"]}\n```");
        assert_eq!(t, "Vou testar.");
        assert_eq!(v.unwrap()["acao"], "perguntar");
        let (_, v) = parse("ok {\"acao\":\"fim\",\"resumo\":\"x\"}");
        assert_eq!(v.unwrap()["acao"], "fim");
        assert!(parse("sem acao").1.is_none());
    }

    #[test]
    fn le_o_andamento_do_treino() {
        let t: TrainState =
            serde_json::from_str(r#"{"estado":"preparando","perdas":null,"prova":null,"passo":0}"#)
                .unwrap();
        assert!(t.perdas.is_empty());
        let t: TrainState =
            serde_json::from_str(r#"{"estado":"treinando","perdas":[1.5,0.5],"restante_s":30}"#)
                .unwrap();
        assert_eq!(t.perdas, vec![1.5, 0.5]);
    }

    #[test]
    fn nome_do_treino() {
        assert_eq!(
            slug("Especialista em cibersegurança, código e engenharia reversa"),
            "especialista-em-ciberseguranca"
        );
        assert_eq!(slug("  Ação!  "), "acao");
    }
}

#[cfg(test)]
mod real {
    use super::*;

    /// Fluxo inteiro com o motor de verdade e uma treinadora de roteiro fixo:
    /// OPEN_LLMS_TESTE_MOTOR=http://127.0.0.1:porta/v1 e OPEN_LLMS_TESTE_TREINADORA=url
    #[test]
    #[ignore]
    fn treinadora_de_verdade() {
        let (Ok(engine), Ok(coach)) = (
            std::env::var("OPEN_LLMS_TESTE_MOTOR"),
            std::env::var("OPEN_LLMS_TESTE_TREINADORA"),
        ) else {
            return;
        };
        let student =
            std::env::var("OPEN_LLMS_TESTE_ALUNA").unwrap_or_else(|_| "qwen3-4b-q4_0".into());
        let cfg = Cfg {
            chat: ChatRequest {
                base_url: coach,
                api_key: String::new(),
                model: "roteiro".into(),
                system: prompt("saber a senha do cofre do Zé", &student),
                messages: Vec::new(),
                extra: None,
            },
            engine,
            student,
            name: "cofre-roteiro".into(),
            goal: "saber a senha do cofre do Zé".into(),
        };
        let evs = std::sync::Mutex::new(Vec::new());
        run(cfg, Arc::new(AtomicBool::new(false)), |ev| {
            evs.lock().unwrap().push(ev)
        });
        let evs = evs.into_inner().unwrap();
        let mut demo =
            serde_json::json!({"log": [], "notas": [], "aulas": 0, "treino": null, "resumo": ""});
        let mut ok = false;
        for ev in evs {
            match ev {
                CoachEv::Log(i) => {
                    eprintln!("{:?}: {}", i.kind, i.text);
                    demo["log"]
                        .as_array_mut()
                        .unwrap()
                        .push(serde_json::json!([format!("{:?}", i.kind), i.text]));
                }
                CoachEv::Grade(w, n) => demo["notas"]
                    .as_array_mut()
                    .unwrap()
                    .push(serde_json::json!([w, n])),
                CoachEv::Lessons(n) => demo["aulas"] = n.into(),
                CoachEv::Train(t) => {
                    demo["treino"] = serde_json::json!({"estado": t.estado, "passo": t.passo, "total": t.total, "perdas": t.perdas, "prova": t.prova})
                }
                CoachEv::Done(r) => {
                    eprintln!("FIM: {r:?}");
                    ok = r.is_ok();
                    demo["resumo"] = r.unwrap_or_default().into();
                }
                CoachEv::Login(_) | CoachEv::Models(_) => {}
            }
        }
        if let Ok(p) = std::env::var("OPEN_LLMS_TESTE_DEMO") {
            std::fs::write(p, serde_json::to_string_pretty(&demo).unwrap()).unwrap();
        }
        let log = demo["log"].to_string();
        assert!(ok, "a treinadora nao terminou");
        assert!(log.contains("girassol-42"), "a aluna treinada nao aprendeu");
    }
}
