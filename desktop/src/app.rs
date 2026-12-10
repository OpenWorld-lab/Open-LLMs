//! A janela: barra de titulo, menu lateral, a tela de nova sessao, as sessoes e o chat do agente.
use crate::engine::{self, CatModel, EngineEvent};
use crate::llm::{self, ChatRequest, LlmEvent};
use crate::model::*;
use crate::theme::{self, body, ic, icon_font, mono, strong, Palette};
use crate::tools;
use crate::{mcp, plugins, skills, update};
use eframe::egui::{
    self, pos2, vec2, Align, Align2, Color32, CornerRadius, Id, Layout, Margin, Rect, Response,
    Sense, Stroke, StrokeKind, UiBuilder,
};
use std::collections::{HashMap, HashSet};
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{channel, Receiver, Sender};
use std::sync::Arc;

/// De quanto em quanto tempo o app confere se saiu versao nova (cada mudanca
/// no codigo publica uma).
const UPDATE_EVERY: f64 = 60.0;

pub enum Bg {
    /// Teste da pagina Treinar (run 0 sem ajuste, 1 com ajuste).
    Brain {
        run: usize,
        ev: LlmEvent,
    },
    /// Ajuste de comportamento medido no motor.
    Steer(Result<crate::brain::SteerInfo, String>),
    /// A treinadora: o que ela fez e o andamento do treino.
    Coach(crate::coach::CoachEv),
    Llm {
        sid: u64,
        ev: LlmEvent,
    },
    Cmd {
        sid: u64,
        msg: usize,
        cmd: usize,
        out: String,
    },
    Term {
        sid: u64,
        out: String,
    },
    Cell {
        sid: u64,
        id: u64,
        out: String,
    },
    Page {
        sid: u64,
        url: String,
        result: Result<(String, String), String>,
    },
    Models {
        provider: String,
        result: Result<Vec<String>, String>,
    },
    Engine(EngineEvent),
    Catalog(Result<(Vec<CatModel>, engine::Status), String>),
    Mcp {
        name: String,
        cfg: mcp::ServerCfg,
        result: Result<mcp::Client, String>,
    },
    Update {
        manual: bool,
        result: Result<Option<String>, String>,
    },
    PluginInstalled(Result<String, String>),
    McpLogin {
        name: String,
        result: Result<(), String>,
    },
    /// Login com o plano do ChatGPT: o e-mail da conta e as IAs do plano.
    ChatGpt(Result<(String, Vec<String>), String>),
    /// Conta de servico de IA conferida: a chave e as IAs que ela libera.
    Account {
        id: String,
        result: Result<(String, Vec<String>), String>,
    },
}

/// Como esta cada servidor MCP.
#[derive(Clone, PartialEq)]
pub enum McpState {
    Connecting,
    Ready(Vec<(String, String)>),
    Failed(String),
    /// O servidor pede login com a conta da pessoa.
    NeedsLogin(String),
    /// O navegador abriu e o app espera a pessoa terminar o login.
    LoggingIn,
}

/// Como esta a atualizacao do app.
#[derive(Clone, PartialEq)]
pub enum UpdState {
    Idle,
    Checking,
    Current,
    Ready(String),
    Failed(String),
}

/// O formulario de servidor MCP nas configuracoes: (nome, comando, variaveis, editando).
#[derive(Default)]
pub struct McpForm {
    pub name: String,
    pub command: String,
    pub env: String,
    pub editing: Option<String>,
    pub error: String,
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum View {
    Launcher,
    Session(u64),
    Search,
    Saved,
    Settings,
    Train,
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Section {
    Account,
    Appearance,
    Providers,
    LocalServer,
    Agents,
    Shortcuts,
    Cleanup,
    About,
    Mcp,
    Skills,
    Plugins,
}

pub struct TermState {
    pub lines: Vec<(bool, String)>,
    pub input: String,
    pub cwd: PathBuf,
    pub running: bool,
    pub history: Vec<String>,
    pub hist_pos: usize,
}

pub struct FilesState {
    pub dir: PathBuf,
    pub entries: Vec<(String, bool)>,
    pub loaded: Option<PathBuf>,
    pub open: Option<PathBuf>,
    pub content: String,
    pub dirty: bool,
    pub note: String,
}

#[derive(Default)]
pub struct BrowserState {
    pub input: String,
    pub title: String,
    pub text: String,
    pub loading: bool,
    pub error: String,
}

enum Act {
    RunCmd(usize, usize),
    RejectCmd(usize, usize),
    RunAll(usize),
    Copy(String),
    Save(String),
    Retry,
}

pub struct ChipStyle {
    pub fill: Color32,
    pub hover: Color32,
    pub text: Color32,
    pub icon: Color32,
    pub height: f32,
    pub font: f32,
    pub strong: bool,
    pub chevron: bool,
    pub radius: u8,
    pub min_width: f32,
}

impl ChipStyle {
    pub fn flat(p: &Palette) -> ChipStyle {
        ChipStyle {
            fill: Color32::TRANSPARENT,
            hover: p.hover,
            text: p.text,
            icon: p.text,
            height: 34.0,
            font: 14.5,
            strong: true,
            chevron: true,
            radius: 8,
            min_width: 0.0,
        }
    }
}

pub fn chip(
    ui: &mut egui::Ui,
    prefix: Option<&str>,
    icon: Option<char>,
    label: &str,
    st: &ChipStyle,
) -> Response {
    let font = if st.strong {
        strong(st.font)
    } else {
        body(st.font)
    };
    let galley = ui
        .painter()
        .layout_no_wrap(label.to_string(), font, st.text);
    let pre = prefix.map(|t| {
        ui.painter()
            .layout_no_wrap(t.to_string(), body(st.font), Color32::GRAY)
    });
    let mut w = 12.0 + galley.size().x + 12.0;
    if let Some(p) = &pre {
        w += p.size().x + 16.0;
    }
    if icon.is_some() {
        w += st.font + 8.0;
    }
    if st.chevron {
        w += 20.0;
    }
    let w = w.max(st.min_width);
    let (rect, resp) = ui.allocate_exact_size(vec2(w, st.height), Sense::click());
    let fill = if resp.hovered() { st.hover } else { st.fill };
    ui.painter()
        .rect_filled(rect, CornerRadius::same(st.radius), fill);
    let cy = rect.center().y;
    let mut x = rect.left() + 12.0;
    if let Some(pg) = pre {
        let muted = ui
            .visuals()
            .widgets
            .noninteractive
            .fg_stroke
            .color
            .linear_multiply(0.62);
        ui.painter()
            .galley(pos2(x, cy - pg.size().y / 2.0), pg, muted);
        x += ui
            .painter()
            .layout_no_wrap(prefix.unwrap().to_string(), body(st.font), muted)
            .size()
            .x
            + 16.0;
    }
    if let Some(c) = icon {
        ui.painter().text(
            pos2(x, cy),
            Align2::LEFT_CENTER,
            c,
            icon_font(st.font - 1.0),
            st.icon,
        );
        x += st.font + 8.0;
    }
    let gh = galley.size().y;
    ui.painter().galley(pos2(x, cy - gh / 2.0), galley, st.text);
    if st.chevron {
        ui.painter().text(
            pos2(rect.right() - 12.0, cy + 1.0),
            Align2::RIGHT_CENTER,
            ic::CHEVRON,
            icon_font(10.0),
            st.text,
        );
    }
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
}

pub fn icon_button(
    ui: &mut egui::Ui,
    icon: char,
    size: f32,
    icon_size: f32,
    color: Color32,
    hover: Color32,
) -> Response {
    let (rect, resp) = ui.allocate_exact_size(vec2(size, size), Sense::click());
    if resp.hovered() {
        ui.painter().rect_filled(rect, CornerRadius::same(6), hover);
    }
    ui.painter().text(
        rect.center(),
        Align2::CENTER_CENTER,
        icon,
        icon_font(icon_size),
        color,
    );
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
}

pub fn menu_item(
    ui: &mut egui::Ui,
    p: &Palette,
    icon: Option<(char, Color32)>,
    label: &str,
    detail: Option<&str>,
    selected: bool,
) -> bool {
    let w = ui.available_width().max(220.0);
    let h = if detail.is_some() { 46.0 } else { 32.0 };
    let (rect, resp) = ui.allocate_exact_size(vec2(w, h), Sense::click());
    if resp.hovered() || selected {
        ui.painter().rect_filled(
            rect,
            CornerRadius::same(6),
            if resp.hovered() { p.hover } else { p.chip },
        );
    }
    let mut x = rect.left() + 10.0;
    let ty = if detail.is_some() {
        rect.top() + 15.0
    } else {
        rect.center().y
    };
    if let Some((c, col)) = icon {
        ui.painter()
            .text(pos2(x, ty), Align2::LEFT_CENTER, c, icon_font(14.0), col);
        x += 24.0;
    }
    ui.painter().text(
        pos2(x, ty),
        Align2::LEFT_CENTER,
        label,
        body(14.5),
        p.text_strong,
    );
    if let Some(d) = detail {
        ui.painter().text(
            pos2(x, rect.top() + 33.0),
            Align2::LEFT_CENTER,
            d,
            body(12.5),
            p.muted,
        );
    }
    if selected {
        ui.painter().text(
            pos2(rect.right() - 10.0, ty),
            Align2::RIGHT_CENTER,
            ic::CHECK,
            icon_font(12.0),
            p.text,
        );
    }
    resp.on_hover_cursor(egui::CursorIcon::PointingHand)
        .clicked()
}

fn truncate(s: &str, n: usize) -> String {
    let s = s.lines().next().unwrap_or("");
    if s.chars().count() > n {
        format!("{}…", s.chars().take(n).collect::<String>())
    } else {
        s.to_string()
    }
}

/// Tira o "\boxed{...}" que algumas IAs usam na resposta final e deixa so o conteudo.
fn unbox(s: &str) -> String {
    let mut out = String::new();
    let mut rest = s;
    while let Some(i) = rest.find("\\boxed{") {
        out.push_str(&rest[..i]);
        let after = &rest[i + 7..];
        let mut depth = 1;
        let mut end = None;
        for (j, c) in after.char_indices() {
            match c {
                '{' => depth += 1,
                '}' => {
                    depth -= 1;
                    if depth == 0 {
                        end = Some(j);
                        break;
                    }
                }
                _ => {}
            }
        }
        match end {
            Some(j) => {
                out.push_str(&after[..j]);
                rest = &after[j + 1..];
            }
            None => {
                out.push_str(&rest[i..]);
                rest = "";
            }
        }
    }
    out.push_str(rest);
    out
}

#[cfg(test)]
mod tests {
    #[test]
    fn tira_o_boxed() {
        assert_eq!(super::unbox("Resposta: \\boxed{391}."), "Resposta: 391.");
        assert_eq!(super::unbox("\\boxed{\\frac{1}{2}}"), "\\frac{1}{2}");
        assert_eq!(super::unbox("sem nada"), "sem nada");
        assert_eq!(super::unbox("\\boxed{aberto"), "\\boxed{aberto");
    }
}

pub fn now_ts() -> i64 {
    chrono::Local::now().timestamp()
}

pub struct App {
    pub ctx: egui::Context,
    pub st: State,
    pub view: View,
    pub sidebar_open: bool,
    /// Em janela estreita o menu lateral fica escondido ate a pessoa abrir.
    pub sidebar_narrow_open: bool,
    pub draft: String,
    pub drafts: HashMap<u64, String>,
    pub attachments: Vec<PathBuf>,
    pub tx: Sender<Bg>,
    rx: Receiver<Bg>,
    pub streams: HashMap<u64, Arc<AtomicBool>>,
    pub queued: HashMap<u64, Vec<String>>,
    steps: HashMap<u64, u32>,
    compacting: HashSet<u64>,
    pub terms: HashMap<u64, TermState>,
    pub files: HashMap<u64, FilesState>,
    pub kernels: HashMap<u64, tools::Kernel>,
    pub running_cells: HashSet<u64>,
    pub cell_counter: HashMap<u64, u32>,
    pub browsers: HashMap<u64, BrowserState>,
    pub model_status: HashMap<String, String>,
    /// Conta que esta aberta para conectar, a chave digitada, a que esta
    /// sendo conferida e o ultimo erro de cada uma.
    pub acct_open: Option<String>,
    pub acct_key: String,
    pub acct_busy: Option<String>,
    pub acct_err: HashMap<String, String>,
    /// Conta do ChatGPT em que a pessoa entrou e o aviso de boas-vindas.
    pub chatgpt_email: Option<String>,
    /// Conta do Hugging Face em que a pessoa entrou pelo navegador.
    pub hf_user: Option<String>,
    pub chatgpt_welcome: bool,
    /// O motor do Open-LLMs (o `open-llms api` que o app liga sozinho).
    pub engine: engine::Engine,
    pub catalog: Vec<CatModel>,
    pub engine_status: Option<engine::Status>,
    pub catalog_note: String,
    /// O que cada sessao esta esperando antes da resposta: (rotulo, feito, total).
    pub live: HashMap<u64, (String, u64, u64)>,
    pub mem_input: String,
    pub search: String,
    pub model_filter: String,
    pub section: Section,
    /// Pagina Treinar: o teste, o mapa do cerebro e o ajuste.
    pub brain: crate::brain::Brain,
    pub coach: crate::coach::Coach,
    pub rename: Option<(u64, String)>,
    pub sort_by_name: bool,
    pub show_archived: bool,
    pub ws_filter: Option<String>,
    pub toast: Option<(String, f64)>,
    pub focus_composer: bool,
    shot: Option<PathBuf>,
    /// --enviar: mensagem que o app manda sozinho quando o motor liga (testes).
    pending_send: Option<String>,
    /// --entrar: servidor MCP cujo login o app abre assim que ele pedir.
    pending_login: Option<String>,
    /// --rodar: comando do terminal ou "todas" no caderno, para os testes
    pending_run: Option<String>,
    frames: u32,
    shot_requested: bool,
    dirty: bool,
    last_save: f64,
    /// Os servidores MCP ligados, as configuracoes com que foram ligados e como estao.
    pub mcp: mcp::Registry,
    pub mcp_cfgs: HashMap<String, mcp::ServerCfg>,
    pub mcp_status: HashMap<String, McpState>,
    pub mcp_form: McpForm,
    pub plugins: Vec<plugins::Plugin>,
    pub skills: Vec<skills::Skill>,
    pub ext_scanned: f64,
    pub plugin_url: String,
    pub plugin_busy: bool,
    pub plugin_note: String,
    pub confirm_remove: Option<String>,
    pub new_skill: String,
    pub upd: UpdState,
    last_upd_check: f64,
    /// A pessoa ja mexeu no app nesta vez (tecla, clique)? Se nao, uma versao
    /// nova achada ao abrir e aplicada na hora, reabrindo sozinho.
    touched: bool,
}

impl App {
    pub fn new(cc: &eframe::CreationContext<'_>, shot: Option<PathBuf>) -> App {
        theme::install_fonts(&cc.egui_ctx);
        egui_extras::install_image_loaders(&cc.egui_ctx);
        let mut st = State::load();
        // arquiva sessoes paradas ha mais dias que o limite escolhido
        if st.archive_inactive {
            let limit = now_ts() - st.archive_after_days.clamp(1, 365) as i64 * 86_400;
            for s in st.sessions.iter_mut() {
                if s.updated > 0 && s.updated < limit {
                    s.archived = true;
                }
            }
        }
        let args: Vec<String> = std::env::args().collect();
        let arg = |k: &str| {
            args.iter()
                .position(|a| a == k)
                .and_then(|i| args.get(i + 1))
                .cloned()
        };
        if let Some(t) = arg("--tema") {
            st.theme = if t == "claro" {
                ThemeChoice::Light
            } else {
                ThemeChoice::Dark
            };
        }
        theme::apply(&cc.egui_ctx, st.theme == ThemeChoice::Dark);
        cc.egui_ctx.set_zoom_factor(st.zoom.clamp(0.7, 1.6));
        let (tx, rx) = channel();
        let mut app = App {
            ctx: cc.egui_ctx.clone(),
            st,
            view: View::Launcher,
            sidebar_open: true,
            sidebar_narrow_open: false,
            draft: String::new(),
            drafts: HashMap::new(),
            attachments: Vec::new(),
            tx,
            rx,
            streams: HashMap::new(),
            queued: HashMap::new(),
            steps: HashMap::new(),
            compacting: HashSet::new(),
            terms: HashMap::new(),
            files: HashMap::new(),
            kernels: HashMap::new(),
            running_cells: HashSet::new(),
            cell_counter: HashMap::new(),
            browsers: HashMap::new(),
            model_status: HashMap::new(),
            acct_open: None,
            acct_key: String::new(),
            acct_busy: None,
            acct_err: HashMap::new(),
            chatgpt_email: crate::chatgpt::signed_in(),
            hf_user: crate::hf::signed_in(),
            chatgpt_welcome: false,
            engine: engine::Engine::new(),
            catalog: Vec::new(),
            engine_status: None,
            catalog_note: String::new(),
            live: HashMap::new(),
            mem_input: String::new(),
            search: String::new(),
            model_filter: String::new(),
            section: Section::Providers,
            brain: Default::default(),
            coach: Default::default(),
            rename: None,
            sort_by_name: false,
            show_archived: false,
            ws_filter: None,
            toast: None,
            focus_composer: false,
            shot,
            pending_send: arg("--enviar"),
            pending_login: arg("--entrar"),
            pending_run: arg("--rodar"),
            frames: 0,
            shot_requested: false,
            dirty: false,
            last_save: 0.0,
            mcp: Default::default(),
            mcp_cfgs: HashMap::new(),
            mcp_status: HashMap::new(),
            mcp_form: McpForm::default(),
            plugins: Vec::new(),
            skills: Vec::new(),
            ext_scanned: 0.0,
            plugin_url: String::new(),
            plugin_busy: false,
            plugin_note: String::new(),
            confirm_remove: None,
            new_skill: String::new(),
            upd: UpdState::Idle,
            last_upd_check: 0.0,
            touched: false,
        };
        // --tela: abre direto numa tela (para as fotos do README e os testes)
        match arg("--tela").as_deref() {
            Some("busca") => app.view = View::Search,
            Some("salvos") => app.view = View::Saved,
            Some(t) if t.starts_with("treinar") => {
                app.view = View::Train;
                app.brain.simple = t.ends_with(":simples");
            }
            Some(t) if t.starts_with("config") => {
                app.view = View::Settings;
                app.section = match t.split(':').nth(1).unwrap_or("") {
                    "conta" => Section::Account,
                    "aparencia" => Section::Appearance,
                    "atalhos" => Section::Shortcuts,
                    "limpeza" => Section::Cleanup,
                    "provedores" | "contas" => Section::Providers,
                    "agente" => Section::Agents,
                    "sobre" => Section::About,
                    "mcp" => Section::Mcp,
                    "skills" => Section::Skills,
                    "plugins" => Section::Plugins,
                    _ => Section::LocalServer,
                };
            }
            Some("sessao") => {
                if let Some(s) = app.st.sessions.iter().find(|s| !s.archived) {
                    app.view = View::Session(s.id);
                }
            }
            _ => {}
        }
        if let Some(f) = arg("--treinadora") {
            crate::coach::load_demo(&mut app, &f);
            app.view = View::Train;
        }
        if let Some(f) = arg("--cerebro") {
            crate::brain::load_demo(&mut app.brain, &f);
            app.view = View::Train;
        }
        // --conectar: abre a conta ja no passo de colar a chave (fotos e testes)
        app.acct_open = arg("--conectar");
        app.chatgpt_welcome = arg("--aviso-chatgpt").is_some();
        app.start_engine();
        app.refresh_ext();
        app.sync_mcp();
        // nas fotos de teste so confere com um servidor de teste (OPEN_LLMS_UPDATE_BASE)
        let test_server = std::env::var_os("OPEN_LLMS_UPDATE_BASE").is_some();
        if (app.shot.is_none() || test_server) && app.st.auto_update && update::possible() {
            app.check_update(false);
        }
        app
    }

    // ---------- extensoes: MCP, skills, plugins e atualizacao ----------

    /// Rele os plugins e as skills do disco.
    pub fn refresh_ext(&mut self) {
        self.plugins = plugins::list(&self.st.plugins_off);
        let ws = PathBuf::from(&self.st.workspace().path);
        self.skills = skills::all(Some(&ws), &self.plugins);
        self.ext_scanned = self.ctx.input(|i| i.time);
    }

    /// Os servidores MCP de todos os lugares: os da pessoa e os dos plugins ligados.
    pub fn mcp_all(&self) -> Vec<mcp::ServerCfg> {
        let mut v = self.st.mcp_servers.clone();
        for p in self
            .plugins
            .iter()
            .filter(|p| p.enabled && p.error.is_empty())
        {
            for s in &p.servers {
                let mut s = s.clone();
                if v.iter().any(|o| o.name == s.name) {
                    s.name = format!("{}-{}", p.id, s.name);
                }
                v.push(s);
            }
        }
        v
    }

    /// Liga os servidores que faltam e desliga os que sairam ou mudaram.
    pub fn sync_mcp(&mut self) {
        let want: Vec<mcp::ServerCfg> = self
            .mcp_all()
            .into_iter()
            .filter(|s| s.enabled && !s.name.trim().is_empty() && !s.command.trim().is_empty())
            .collect();
        let stale: Vec<String> = self
            .mcp_cfgs
            .iter()
            .filter(|(n, c)| !want.iter().any(|w| w.name == **n && w == *c))
            .map(|(n, _)| n.clone())
            .collect();
        for n in stale {
            self.drop_mcp(&n);
        }
        for w in want {
            if !self.mcp_cfgs.contains_key(&w.name) {
                self.connect_mcp(w);
            }
        }
    }

    fn drop_mcp(&mut self, name: &str) {
        self.mcp_cfgs.remove(name);
        self.mcp_status.remove(name);
        let c = self.mcp.lock().ok().and_then(|mut r| r.remove(name));
        if let Some(c) = c {
            std::thread::spawn(move || drop(c)); // desligar pode levar um segundo
        }
    }

    fn connect_mcp(&mut self, cfg: mcp::ServerCfg) {
        let name = cfg.name.clone();
        self.mcp_cfgs.insert(name.clone(), cfg.clone());
        self.mcp_status.insert(name.clone(), McpState::Connecting);
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        std::thread::spawn(move || {
            let result = mcp::Client::connect(&cfg);
            let _ = tx.send(Bg::Mcp { name, cfg, result });
            ctx.request_repaint();
        });
    }

    pub fn drop_mcp_pub(&mut self, name: &str) {
        self.drop_mcp(name);
    }

    /// Marca que o estado mudou (grava em seguida).
    pub fn dirty_save(&mut self) {
        self.dirty = true;
    }

    /// Abre o login do servidor no navegador e espera a volta.
    pub fn mcp_login(&mut self, name: &str) {
        let Some(cfg) = self.mcp_all().into_iter().find(|s| s.name == name) else {
            return;
        };
        self.mcp_status
            .insert(name.to_string(), McpState::LoggingIn);
        let url = cfg.command.trim().to_string();
        let name = name.to_string();
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        std::thread::spawn(move || {
            // nos testes, OPEN_LLMS_LOGIN_SEM_NAVEGADOR segue o endereco sem abrir o navegador
            let result = if std::env::var_os("OPEN_LLMS_LOGIN_SEM_NAVEGADOR").is_some() {
                crate::mcp_auth::login(&url, &|u| {
                    let u = u.to_string();
                    std::thread::spawn(move || {
                        let _ = ureq::get(&u).call();
                    });
                })
            } else {
                crate::mcp_auth::login(&url, &|u| tools::open_external(u))
            };
            let _ = tx.send(Bg::McpLogin { name, result });
            ctx.request_repaint();
        });
    }

    /// Esquece o login do servidor e religa (sem acesso).
    pub fn mcp_logout(&mut self, name: &str) {
        if let Some(cfg) = self.mcp_all().into_iter().find(|s| s.name == name) {
            crate::mcp_auth::logout(cfg.command.trim());
        }
        self.reconnect_mcp(name);
    }

    pub fn reconnect_mcp(&mut self, name: &str) {
        self.drop_mcp(name);
        self.sync_mcp();
    }

    /// As skills que valem para a pasta desta sessao (sem as desligadas).
    pub fn session_skills(&self, sid: u64) -> Vec<skills::Skill> {
        skills::all(Some(&self.session_dir(sid)), &self.plugins)
            .into_iter()
            .filter(|s| !self.st.skills_off.contains(&s.name))
            .collect()
    }

    /// O pedaco das instrucoes do agente que fala das ferramentas MCP e das skills.
    fn ext_prompt(&self, sid: u64) -> String {
        let mut out = String::new();
        let mut servers: Vec<(String, Vec<mcp::ToolInfo>)> = self
            .mcp
            .lock()
            .map(|r| {
                r.iter()
                    .map(|(n, c)| (n.clone(), c.tools.clone()))
                    .collect()
            })
            .unwrap_or_default();
        servers.sort_by(|a, b| a.0.cmp(&b.0));
        if servers.iter().any(|(_, t)| !t.is_empty()) {
            out.push_str("\n\nVocê também tem ferramentas MCP. Para usar uma, escreva num bloco cuja linguagem é `mcp` seguida de servidor/ferramenta, com os argumentos em JSON embaixo, exatamente assim:\n```mcp servidor/ferramenta\n{\"argumento\": \"valor\"}\n```\nO app usa a ferramenta (com a aprovação do usuário) e te devolve o resultado. Ferramentas ligadas:");
            let mut n = 0;
            'all: for (srv, tools) in &servers {
                for t in tools {
                    if out.len() > 14_000 || n >= 80 {
                        out.push_str("\n- (e mais algumas)");
                        break 'all;
                    }
                    let d: String = t.description.chars().take(200).collect();
                    let d = d.replace('\n', " ");
                    out.push_str(&format!(
                        "\n- {srv}/{}: {}{}Argumentos: {}",
                        t.name,
                        d,
                        if d.is_empty() || d.ends_with('.') {
                            " "
                        } else {
                            ". "
                        },
                        mcp::args_summary(&t.schema)
                    ));
                    n += 1;
                }
            }
        }
        let sk = self.session_skills(sid);
        if !sk.is_empty() {
            out.push_str("\n\nVocê tem skills: instruções prontas para certas tarefas. Quando uma servir para o pedido, leia ela antes de começar, com um bloco cuja linguagem é `skill`, assim:\n```skill\nnome-da-skill\n```\nSkills disponíveis:");
            for s in sk.iter().take(60) {
                let d: String = s.description.chars().take(200).collect();
                out.push_str(&format!("\n- {}: {}", s.name, d.replace('\n', " ")));
            }
        }
        out
    }

    /// Confere se tem versao nova (e instala, se tiver).
    pub fn check_update(&mut self, manual: bool) {
        if self.upd == UpdState::Checking || matches!(self.upd, UpdState::Ready(_)) {
            return;
        }
        self.upd = UpdState::Checking;
        self.last_upd_check = self.ctx.input(|i| i.time);
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        let engine = self.engine.exe.clone();
        std::thread::spawn(move || {
            let result = update::check_and_install();
            if let Ok(Some(_)) = result {
                update::update_engine(engine);
            }
            let _ = tx.send(Bg::Update { manual, result });
            ctx.request_repaint();
        });
    }

    /// Fecha e abre de novo, ja na versao nova.
    pub fn restart_now(&mut self) {
        self.st.save();
        match update::restart() {
            Ok(()) => self.ctx.send_viewport_cmd(egui::ViewportCommand::Close),
            Err(e) => self.notify(format!(
                "Não consegui abrir de novo: {e}. Feche e abra o app."
            )),
        }
    }

    /// Liga o motor do Open-LLMs; quando ele fica pronto, busca o catalogo.
    pub fn start_engine(&mut self) {
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        self.catalog_note = "Ligando o motor…".into();
        self.engine.start(move |ev| {
            let _ = tx.send(Bg::Engine(ev));
            ctx.request_repaint();
        });
        if !self.engine.error.is_empty() {
            self.catalog_note = self.engine.error.clone();
        }
    }

    pub fn load_catalog(&mut self) {
        if !self.engine.ready {
            return;
        }
        let base = self.engine.url();
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        std::thread::spawn(move || {
            let r = engine::models(&base).and_then(|m| engine::status(&base).map(|s| (m, s)));
            let _ = tx.send(Bg::Catalog(r));
            ctx.request_repaint();
        });
    }

    /// Nome curto da IA escolhida, para o chip do modelo.
    pub fn model_label(&self) -> String {
        if self.st.model_provider == engine::PROVIDER {
            if let Some(m) = self.catalog.iter().find(|m| m.id == self.st.model) {
                return m.nome.clone();
            }
        }
        self.st
            .model
            .rsplit('/')
            .next()
            .unwrap_or(&self.st.model)
            .to_string()
    }

    /// Janela estreita (menos de 1100 pontos de largura).
    pub fn narrow(&self) -> bool {
        self.ctx.screen_rect().width() < 1100.0
    }

    pub fn sidebar_visible(&self) -> bool {
        if self.narrow() {
            self.sidebar_narrow_open
        } else {
            self.sidebar_open
        }
    }

    pub fn toggle_sidebar(&mut self) {
        if self.narrow() {
            self.sidebar_narrow_open = !self.sidebar_narrow_open;
        } else {
            self.sidebar_open = !self.sidebar_open;
        }
    }

    pub fn pal(&self) -> Palette {
        theme::palette(self.st.theme == ThemeChoice::Dark)
    }

    pub fn notify(&mut self, text: impl Into<String>) {
        let t = self.ctx.input(|i| i.time);
        self.toast = Some((text.into(), t + 2.2));
    }

    pub fn session_dir(&self, sid: u64) -> PathBuf {
        let ws = self
            .st
            .session(sid)
            .map(|s| s.workspace.clone())
            .unwrap_or_default();
        self.st.workspace_path(&ws)
    }

    // ---------- sessions ----------

    pub fn new_session(&mut self, pane: PaneKind) -> u64 {
        let id = self.st.next_id;
        self.st.next_id += 1;
        let ws = self.st.workspace().name.clone();
        let mut panes = vec![PaneKind::Agent];
        if pane != PaneKind::Agent {
            panes.push(pane);
        }
        let active = panes.len() - 1;
        self.st.sessions.push(Session {
            id,
            title: format!(
                "Nova sessão - {}",
                chrono::Utc::now().format("%Y-%m-%dT%H:%M:%S%.3fZ")
            ),
            created: chrono::Local::now().format("%Y-%m-%d %H:%M").to_string(),
            workspace: ws,
            messages: Vec::new(),
            panes,
            active_pane: active,
            archived: false,
            bookmarked: false,
            context_start: 0,
            cells: Vec::new(),
            browser_url: String::new(),
            updated: now_ts(),
        });
        self.view = View::Session(id);
        self.dirty = true;
        id
    }

    pub fn delete_session(&mut self, sid: u64) {
        if let Some(c) = self.streams.remove(&sid) {
            c.store(true, Ordering::Relaxed);
        }
        self.st.sessions.retain(|s| s.id != sid);
        self.kernels.remove(&sid);
        self.terms.remove(&sid);
        self.files.remove(&sid);
        if self.view == View::Session(sid) {
            self.view = View::Launcher;
        }
        self.dirty = true;
    }

    fn submit(&mut self, sid: Option<u64>) {
        let text = match sid {
            Some(id) => self.drafts.remove(&id).unwrap_or_default(),
            None => std::mem::take(&mut self.draft),
        };
        if text.trim().is_empty() && self.attachments.is_empty() {
            if let Some(id) = sid {
                self.drafts.insert(id, text);
            }
            return;
        }
        let id = match sid {
            Some(id) => id,
            None => self.new_session(PaneKind::Agent),
        };
        self.send_prompt(id, text);
    }

    pub fn send_prompt(&mut self, sid: u64, text: String) {
        if self.streams.contains_key(&sid) || self.has_open_commands(sid) {
            self.queued.entry(sid).or_default().push(text);
            self.notify("Na fila: vai quando o agente terminar");
            return;
        }
        let cmd = text.trim();
        if ["/compact", "/smol", "/condense"].contains(&cmd) {
            self.compact(sid);
            return;
        }
        let dir = self.session_dir(sid);
        let mut context = String::new();
        // /nome-da-skill no comeco: a skill vai junto com a mensagem
        if let Some(name) = cmd
            .strip_prefix('/')
            .and_then(|c| c.split_whitespace().next())
        {
            if let Some(sk) = self
                .session_skills(sid)
                .into_iter()
                .find(|s| s.name == name)
            {
                context.push_str(&format!(
                    "\n\n<skill name=\"{}\">\n{}\n</skill>\nSiga as instruções desta skill.",
                    sk.name,
                    skills::load(&sk)
                ));
            }
        }
        for word in text.split_whitespace() {
            if let Some(rel) = word.strip_prefix('@') {
                let rel = rel.trim_end_matches([',', '.', ';', ':', '?', '!']);
                let path = dir.join(rel);
                if path.is_file() {
                    if let Ok(body) = std::fs::read_to_string(&path) {
                        context.push_str(&format!(
                            "\n\n<file path=\"{rel}\">\n{}\n</file>",
                            tools::clip(&body, 50_000)
                        ));
                    }
                }
            }
        }
        let mut shown = text.clone();
        for a in std::mem::take(&mut self.attachments) {
            let body = std::fs::read_to_string(&a);
            if body.is_err() {
                let name = a
                    .file_name()
                    .map(|n| n.to_string_lossy().to_string())
                    .unwrap_or_default();
                self.notify(&format!("Não anexei {name}: só arquivos de texto (UTF-8)"));
            }
            if let Ok(body) = body {
                context.push_str(&format!(
                    "\n\n<attachment name=\"{}\">\n{}\n</attachment>",
                    a.display(),
                    tools::clip(&body, 50_000)
                ));
                shown.push_str(&format!(
                    "\n📎 {}",
                    a.file_name()
                        .map(|n| n.to_string_lossy().to_string())
                        .unwrap_or_default()
                ));
            }
        }
        let mode = self.st.mode;
        if let Some(s) = self.st.session_mut(sid) {
            if s.messages.iter().all(|m| m.role != Role::User)
                && s.title.starts_with("Nova sessão")
                && !text.trim().is_empty()
            {
                s.title = truncate(text.trim(), 48);
            }
            let mut m = Message::new(Role::User, shown);
            m.mode = mode;
            m.context = context;
            s.messages.push(m);
            s.updated = now_ts();
        }
        self.steps.insert(sid, 0);
        self.start_llm(sid, None);
    }

    fn has_open_commands(&self, sid: u64) -> bool {
        self.st
            .session(sid)
            .and_then(|s| s.messages.last())
            .map(|m| {
                m.commands
                    .iter()
                    .any(|c| matches!(c.status, CmdStatus::Waiting | CmdStatus::Running))
            })
            .unwrap_or(false)
    }

    fn compact(&mut self, sid: u64) {
        if self
            .st
            .session(sid)
            .map(|s| s.messages.len() <= s.context_start)
            .unwrap_or(true)
        {
            self.notify("Ainda não tem o que resumir");
            return;
        }
        self.compacting.insert(sid);
        self.start_llm(
            sid,
            Some("Resuma a nossa conversa até aqui de forma compacta, guardando cada decisão, nome de arquivo, comando e tarefa em aberto, para continuarmos só a partir do resumo.".into()),
        );
    }

    fn system_prompt(&self, sid: u64, mode: AgentMode) -> String {
        let pr = &self.st.prompts;
        let base = match mode {
            AgentMode::Code => &pr.code,
            AgentMode::Plan => &pr.plan,
            AgentMode::Ask => &pr.ask,
            AgentMode::Debug => &pr.debug,
        };
        format!(
            "{base}{}\n\nPasta de trabalho: {}\nSistema: {}\nData de hoje: {}",
            self.ext_prompt(sid),
            self.session_dir(sid).display(),
            if cfg!(windows) {
                "Windows (o terminal é o PowerShell)"
            } else if cfg!(target_os = "macos") {
                "macOS (o terminal é o sh)"
            } else {
                "Linux (o terminal é o sh)"
            },
            chrono::Local::now().format("%Y-%m-%d")
        )
    }

    pub fn start_llm(&mut self, sid: u64, extra: Option<String>) {
        let Some(mut provider) = self.st.provider(&self.st.model_provider).cloned() else {
            self.push_note(
                sid,
                "Escolha uma IA primeiro, no menu de IA embaixo da caixa de mensagem.",
                true,
            );
            return;
        };
        if self.st.model.trim().is_empty() {
            self.push_note(
                sid,
                "Escolha uma IA primeiro, no menu de IA embaixo da caixa de mensagem.",
                true,
            );
            return;
        }
        let mut extra_body = None;
        if provider.id == engine::PROVIDER {
            if !self.engine.ready {
                let why = if self.engine.error.is_empty() {
                    "O motor do Open-LLMs ainda está ligando. Tente de novo em alguns segundos."
                        .to_string()
                } else {
                    self.engine.error.clone()
                };
                self.push_note(sid, &why, true);
                return;
            }
            provider.base_url = self.engine.url();
            if self.st.motor == Motor::LlamaCpp {
                extra_body = Some(serde_json::json!({"open_llms": {"motor": "llama.cpp"}}));
            }
        }
        let mode = self.st.mode;
        let system = self.system_prompt(sid, mode);
        let Some(s) = self.st.session(sid) else {
            return;
        };
        let mut msgs: Vec<(String, String)> = Vec::new();
        for m in s.messages.iter().skip(s.context_start) {
            if m.error {
                continue;
            }
            let (role, content) = match m.role {
                Role::User => ("user", format!("{}{}", m.content, m.context)),
                Role::Assistant => ("assistant", m.content.clone()),
                Role::Tool => ("user", format!("Resultado dos comandos:\n{}", m.content)),
                Role::Note => continue,
            };
            if content.trim().is_empty() {
                continue;
            }
            match msgs.last_mut() {
                Some(last) if last.0 == role => {
                    last.1.push_str("\n\n");
                    last.1.push_str(&content);
                }
                _ => msgs.push((role.to_string(), content)),
            }
        }
        if let Some(x) = extra {
            match msgs.last_mut() {
                Some(last) if last.0 == "user" => {
                    last.1.push_str("\n\n");
                    last.1.push_str(&x);
                }
                _ => msgs.push(("user".into(), x)),
            }
        }
        if msgs.is_empty() {
            return;
        }
        let req = ChatRequest {
            kind: provider.kind,
            base_url: provider.base_url.clone(),
            api_key: provider.api_key.clone(),
            model: self.st.model.clone(),
            system,
            messages: msgs,
            extra: extra_body,
        };
        let label = self.model_label();
        if let Some(s) = self.st.session_mut(sid) {
            let mut m = Message::new(Role::Assistant, "");
            m.model = label;
            m.mode = mode;
            s.messages.push(m);
        }
        let cancel = Arc::new(AtomicBool::new(false));
        self.streams.insert(sid, cancel.clone());
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        std::thread::spawn(move || {
            llm::stream_chat(req, cancel, |ev| {
                let _ = tx.send(Bg::Llm { sid, ev });
                ctx.request_repaint();
            });
        });
    }

    fn push_note(&mut self, sid: u64, text: &str, error: bool) {
        if let Some(s) = self.st.session_mut(sid) {
            let mut m = Message::new(Role::Note, text);
            m.error = error;
            s.messages.push(m);
        }
    }

    pub fn stop(&mut self, sid: u64) {
        if let Some(c) = self.streams.get(&sid) {
            c.store(true, Ordering::Relaxed);
        }
        if let Some(s) = self.st.session_mut(sid) {
            if let Some(m) = s.messages.last_mut() {
                for c in m.commands.iter_mut() {
                    if c.status == CmdStatus::Waiting {
                        c.status = CmdStatus::Rejected;
                    }
                }
                m.followed_up = true;
            }
        }
        self.queued.remove(&sid);
    }

    fn finish_reply(&mut self, sid: u64) {
        self.streams.remove(&sid);
        if self.compacting.remove(&sid) {
            if let Some(s) = self.st.session_mut(sid) {
                let idx = s.messages.len() - 1;
                let m = &mut s.messages[idx];
                m.content = format!("Resumo da conversa até aqui:\n\n{}", m.content);
                s.context_start = idx;
            }
            self.push_note(
                sid,
                "Conversa resumida: as mensagens anteriores não vão mais para a IA.",
                false,
            );
            return self.next_queued(sid);
        }
        let auto = self.st.approval == Approval::Auto;
        let mut run_now = None;
        if let Some(s) = self.st.session_mut(sid) {
            s.updated = now_ts();
            let idx = s.messages.len() - 1;
            let m = &mut s.messages[idx];
            if !m.error {
                // Codigo e Depurar rodam comandos; todos os modos podem abrir paginas e pesquisar
                let runs = m.mode.runs_commands();
                m.commands = extract_commands(&m.content)
                    .into_iter()
                    .filter(|(k, _)| runs || (k != "run" && k != "arquivo"))
                    .map(|(kind, cmd)| Command {
                        cmd,
                        status: CmdStatus::Waiting,
                        kind,
                    })
                    .collect();
                // ler uma skill nao muda nada: vai sem pedir aprovacao
                let only_skills = m.commands.iter().all(|c| c.kind == "skill");
                if !m.commands.is_empty() && (auto || only_skills) {
                    run_now = Some(idx);
                }
            }
            if m.commands.is_empty() {
                run_now = None;
            }
        }
        if let Some(idx) = run_now {
            self.run_commands(sid, idx, None);
        } else if !self.has_open_commands(sid) {
            self.next_queued(sid);
        }
    }

    fn next_queued(&mut self, sid: u64) {
        if let Some(q) = self.queued.get_mut(&sid) {
            if !q.is_empty() {
                let t = q.remove(0);
                self.send_prompt(sid, t);
            }
        }
    }

    fn run_commands(&mut self, sid: u64, msg: usize, only: Option<usize>) {
        let dir = self.session_dir(sid);
        let mut todo = Vec::new();
        if let Some(s) = self.st.session_mut(sid) {
            if let Some(m) = s.messages.get_mut(msg) {
                for (i, c) in m.commands.iter_mut().enumerate() {
                    if c.status == CmdStatus::Waiting && only.map(|o| o == i).unwrap_or(true) {
                        c.status = CmdStatus::Running;
                        todo.push((i, c.kind.clone(), c.cmd.clone()));
                    }
                }
            }
        }
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        let reg = self.mcp.clone();
        let sk = self.session_skills(sid);
        // skills ja lidas nesta conversa: pedir de novo so faz o agente andar em circulo
        let read: Vec<String> = self
            .st
            .session(sid)
            .map(|s| {
                s.messages
                    .iter()
                    .skip(s.context_start)
                    .filter(|m| m.role == Role::Tool)
                    .flat_map(|m| m.content.lines())
                    .filter_map(|l| l.strip_prefix("[skill ").and_then(|r| r.strip_suffix(']')))
                    .map(str::to_string)
                    .collect()
            })
            .unwrap_or_default();
        std::thread::spawn(move || {
            for (i, kind, cmd) in todo {
                let tx2 = tx.clone();
                // uma falha inesperada vira texto de erro, para o agente nunca ficar parado
                let run = std::panic::AssertUnwindSafe(|| {
                    match kind.as_str() {
                    "web" => {
                        // a pagina tambem aparece no painel Navegador da sessao
                        let url = tools::normalize_url(&cmd);
                        let page = tools::read_page(&url);
                        let out = match &page {
                            Ok((title, text)) => format!(
                                "Título: {title}{nl}{nl}{}",
                                tools::clip(text, 12_000),
                                nl = "\n"
                            ),
                            Err(e) => format!("Não consegui abrir {url}: {e}"),
                        };
                        let _ = tx2.send(Bg::Page {
                            sid,
                            url,
                            result: page,
                        });
                        out
                    }
                    "busca" => tools::web_search(&cmd),
                    "arquivo" => tools::write_file(&dir, &cmd),
                    "mcp" => mcp::call(&reg, &cmd),
                    "skill" => match sk.iter().find(|s| s.name == cmd.trim()) {
                        Some(s) if read.contains(&s.name) => format!(
                            "Você já leu a skill {} (as instruções estão mais acima). Não peça de novo: faça agora o pedido do usuário seguindo essas instruções.",
                            s.name
                        ),
                        Some(s) => skills::load(s),
                        None => format!(
                            "Não achei a skill {}. Disponíveis: {}.",
                            cmd.trim(),
                            if sk.is_empty() {
                                "nenhuma".to_string()
                            } else {
                                sk.iter().map(|s| s.name.as_str()).collect::<Vec<_>>().join(", ")
                            }
                        ),
                    },
                    _ => tools::run_command(&cmd, &dir),
                }
                });
                let out = std::panic::catch_unwind(run)
                    .unwrap_or_else(|_| "Deu um erro inesperado ao fazer este passo.".to_string());
                let _ = tx.send(Bg::Cmd {
                    sid,
                    msg,
                    cmd: i,
                    out,
                });
                ctx.request_repaint();
            }
        });
    }

    fn check_continue(&mut self, sid: u64, msg: usize) {
        let max = self.st.prompts.max_steps.max(1);
        let mut report = None;
        if let Some(s) = self.st.session_mut(sid) {
            if let Some(m) = s.messages.get_mut(msg) {
                let open = m
                    .commands
                    .iter()
                    .any(|c| matches!(c.status, CmdStatus::Waiting | CmdStatus::Running));
                if !open && !m.followed_up && !m.commands.is_empty() {
                    m.followed_up = true;
                    let mut r = String::new();
                    for c in &m.commands {
                        match &c.status {
                            CmdStatus::Done(out) => {
                                let head = match c.kind.as_str() {
                                    "web" => format!("[página {}]", c.cmd),
                                    "busca" => format!("[busca: {}]", c.cmd),
                                    "arquivo" => {
                                        format!("[arquivo {}]", c.cmd.lines().next().unwrap_or(""))
                                    }
                                    "mcp" => {
                                        format!(
                                            "[ferramenta {}]",
                                            c.cmd.lines().next().unwrap_or("")
                                        )
                                    }
                                    "skill" => format!("[skill {}]", c.cmd),
                                    _ => format!("$ {}", c.cmd),
                                };
                                r.push_str(&format!(
                                    "{head}\n{}\n\n",
                                    if out.is_empty() { "(sem saída)" } else { out }
                                ))
                            }
                            _ => r.push_str(&format!(
                                "$ {}\n(o usuário preferiu não rodar este comando)\n\n",
                                c.cmd
                            )),
                        }
                    }
                    report = Some(r.trim_end().to_string());
                }
            }
        }
        if let Some(r) = report {
            if let Some(s) = self.st.session_mut(sid) {
                s.messages.push(Message::new(Role::Tool, r));
            }
            let n = self.steps.entry(sid).or_insert(0);
            *n += 1;
            if *n >= max {
                self.push_note(sid, &format!("Pausei depois de {max} passos. Mande uma mensagem para o agente continuar."), false);
                self.next_queued(sid);
            } else {
                self.start_llm(sid, None);
            }
        }
    }

    // ---------- background results ----------

    fn poll(&mut self) {
        while let Ok(ev) = self.rx.try_recv() {
            self.dirty = true;
            match ev {
                Bg::Brain { run, ev } => self.brain_event(run, ev),
                Bg::Steer(r) => self.steer_result(r),
                Bg::Coach(ev) => self.coach_event(ev),
                Bg::Llm { sid, ev } => match ev {
                    LlmEvent::Brain(_) => {}
                    LlmEvent::Delta(t) => {
                        self.live.remove(&sid);
                        if let Some(m) =
                            self.st.session_mut(sid).and_then(|s| s.messages.last_mut())
                        {
                            m.content.push_str(&t);
                        }
                    }
                    LlmEvent::Think(t) => {
                        self.live.remove(&sid);
                        if let Some(m) =
                            self.st.session_mut(sid).and_then(|s| s.messages.last_mut())
                        {
                            m.thinking.push_str(&t);
                        }
                    }
                    LlmEvent::Status { label, done, total } => {
                        self.live.insert(sid, (label, done, total));
                    }
                    LlmEvent::Stats { tok_s, tokens } => {
                        if let Some(m) =
                            self.st.session_mut(sid).and_then(|s| s.messages.last_mut())
                        {
                            m.stats = format!("{} tokens · {:.1} tokens/s", tokens, tok_s)
                                .replace('.', ",");
                        }
                    }
                    LlmEvent::Done => {
                        self.live.remove(&sid);
                        if self.st.model_provider == engine::PROVIDER {
                            self.load_catalog();
                        }
                        if self
                            .st
                            .session(sid)
                            .and_then(|s| s.messages.last())
                            .map(|m| m.content.trim().is_empty())
                            .unwrap_or(false)
                        {
                            if let Some(m) =
                                self.st.session_mut(sid).and_then(|s| s.messages.last_mut())
                            {
                                m.content = "(A IA mandou uma resposta vazia.)".into();
                                m.error = true;
                            }
                        }
                        self.finish_reply(sid);
                    }
                    LlmEvent::Error(e) => {
                        self.live.remove(&sid);
                        self.compacting.remove(&sid);
                        if let Some(m) =
                            self.st.session_mut(sid).and_then(|s| s.messages.last_mut())
                        {
                            if m.content.is_empty() {
                                m.content = e;
                            } else {
                                m.content.push_str(&format!("\n\n{e}"));
                            }
                            m.error = true;
                        }
                        self.streams.remove(&sid);
                    }
                },
                Bg::Cmd { sid, msg, cmd, out } => {
                    if let Some(c) = self
                        .st
                        .session_mut(sid)
                        .and_then(|s| s.messages.get_mut(msg))
                        .and_then(|m| m.commands.get_mut(cmd))
                    {
                        c.status = CmdStatus::Done(out);
                    }
                    self.check_continue(sid, msg);
                }
                Bg::Term { sid, out } => {
                    if let Some(t) = self.terms.get_mut(&sid) {
                        t.running = false;
                        if !out.is_empty() {
                            t.lines.push((false, out));
                        }
                    }
                }
                Bg::Cell { sid, id, out } => {
                    self.running_cells.remove(&id);
                    if let Some(c) = self
                        .st
                        .session_mut(sid)
                        .and_then(|s| s.cells.iter_mut().find(|c| c.id == id))
                    {
                        c.output = out;
                    }
                }
                Bg::Page { sid, url, result } => {
                    let b = self.browsers.entry(sid).or_default();
                    b.loading = false;
                    match result {
                        Ok((title, text)) => {
                            b.input = url.clone();
                            b.title = title;
                            b.text = text;
                            b.error.clear();
                            if let Some(s) = self.st.session_mut(sid) {
                                s.browser_url = url;
                            }
                        }
                        Err(e) => b.error = e,
                    }
                }
                Bg::Engine(EngineEvent::Ready) => {
                    self.engine.ready = true;
                    self.catalog_note = "Buscando as IAs…".into();
                    self.load_catalog();
                }
                Bg::Engine(EngineEvent::Stopped(why)) => {
                    self.engine.ready = false;
                    self.catalog_note = if why.is_empty() {
                        "O motor do Open-LLMs parou.".into()
                    } else {
                        format!("O motor do Open-LLMs parou: {why}")
                    };
                    self.engine.error = self.catalog_note.clone();
                }
                Bg::Catalog(r) => match r {
                    Ok((list, status)) => {
                        self.catalog_note.clear();
                        if self.st.model_provider == engine::PROVIDER
                            && (self.st.model.is_empty()
                                || !list.iter().any(|m| m.id == self.st.model))
                        {
                            // escolhe sozinho: a IA ja baixada que cabe; senao a primeira que cabe
                            let pick = list
                                .iter()
                                .find(|m| m.baixada && m.cabe == 0)
                                .or_else(|| list.iter().find(|m| m.cabe == 0));
                            if let Some(m) = pick {
                                self.st.model = m.id.clone();
                            }
                        }
                        self.catalog = list;
                        self.engine_status = Some(status);
                    }
                    Err(e) => self.catalog_note = format!("Não consegui listar as IAs: {e}"),
                },
                Bg::Mcp { name, cfg, result } => {
                    if self.mcp_cfgs.get(&name) == Some(&cfg) {
                        match result {
                            Ok(c) => {
                                let tools = c
                                    .tools
                                    .iter()
                                    .map(|t| (t.name.clone(), t.description.clone()))
                                    .collect();
                                self.mcp_status.insert(name.clone(), McpState::Ready(tools));
                                if let Ok(mut r) = self.mcp.lock() {
                                    r.insert(name, Arc::new(c));
                                }
                            }
                            Err(e) if e.starts_with(crate::mcp_auth::NEEDS_LOGIN) => {
                                let now = self.pending_login.as_deref() == Some(name.as_str());
                                self.mcp_status
                                    .insert(name.clone(), McpState::NeedsLogin(e));
                                if now {
                                    self.pending_login = None;
                                    self.mcp_login(&name);
                                }
                            }
                            Err(e) => {
                                self.mcp_status.insert(name, McpState::Failed(e));
                            }
                        }
                    } else if let Ok(c) = result {
                        std::thread::spawn(move || drop(c)); // mudou enquanto ligava
                    }
                }
                Bg::Update { manual, result } => match result {
                    Ok(Some(v)) => {
                        // acabou de abrir e ninguem mexeu ainda: ja abre na versao nova
                        let fresh = !manual
                            && !self.touched
                            && self.shot.is_none()
                            && self.streams.is_empty()
                            && self.pending_send.is_none()
                            && std::env::var_os(update::RESTARTED).is_none();
                        self.upd = UpdState::Ready(v.clone());
                        if fresh {
                            self.restart_now();
                        } else {
                            self.notify(format!(
                                "A versão {v} foi instalada. Reinicie o app para usar."
                            ));
                        }
                    }
                    Ok(None) => {
                        if manual {
                            self.notify("Você já está na última versão.");
                        }
                        self.upd = UpdState::Current;
                    }
                    Err(e) => {
                        if manual {
                            self.notify(format!("Não consegui atualizar: {e}"));
                        }
                        self.upd = UpdState::Failed(e);
                    }
                },
                Bg::ChatGpt(result) => {
                    self.acct_busy = None;
                    let id = crate::chatgpt::PROVIDER.to_string();
                    match result {
                        Ok((email, models)) => {
                            let n = models.len();
                            if let Some(p) = self.st.providers.iter_mut().find(|p| p.id == id) {
                                p.models = models;
                                p.enabled = true;
                            }
                            self.chatgpt_email = Some(email);
                            self.acct_err.remove(&id);
                            self.acct_open = None;
                            self.model_status.insert(id, format!("{n} IAs"));
                            if !self.st.chatgpt_welcome_seen {
                                self.chatgpt_welcome = true;
                            }
                            self.st.save();
                        }
                        Err(e) => {
                            self.acct_err.insert(id, e);
                        }
                    }
                }
                Bg::Account { id, result } => {
                    self.acct_busy = None;
                    match result {
                        Ok((key, models)) => {
                            let n = models.len();
                            if id == crate::hf::PROVIDER {
                                self.hf_user = if key.is_empty() {
                                    crate::hf::signed_in()
                                } else {
                                    None
                                };
                            }
                            let mut name = id.clone();
                            if let Some(p) = self.st.providers.iter_mut().find(|p| p.id == id) {
                                p.api_key = key;
                                p.models = models;
                                p.enabled = true;
                                name = p.name.clone();
                            }
                            self.acct_err.remove(&id);
                            self.acct_open = None;
                            self.acct_key.clear();
                            self.model_status.insert(id, format!("{n} IAs"));
                            self.st.save();
                            self.notify(format!("{name} conectada: {n} IAs no menu"));
                        }
                        Err(e) => {
                            self.acct_err.insert(id, e);
                        }
                    }
                }
                Bg::McpLogin { name, result } => match result {
                    Ok(()) => {
                        self.notify(format!("Login feito: ligando {name}"));
                        self.reconnect_mcp(&name);
                    }
                    Err(e) => {
                        self.mcp_status
                            .insert(name, McpState::Failed(format!("o login não deu: {e}")));
                    }
                },
                Bg::PluginInstalled(r) => {
                    self.plugin_busy = false;
                    match r {
                        Ok(name) => {
                            self.plugin_note.clear();
                            self.plugin_url.clear();
                            self.notify(format!("Plugin {name} instalado"));
                            self.refresh_ext();
                            self.sync_mcp();
                        }
                        Err(e) => self.plugin_note = e,
                    }
                }
                Bg::Models { provider, result } => match result {
                    Ok(list) => {
                        self.model_status
                            .insert(provider.clone(), format!("{} IAs", list.len()));
                        if let Some(p) = self.st.providers.iter_mut().find(|p| p.id == provider) {
                            p.models = list;
                        }
                    }
                    Err(e) => {
                        self.model_status.insert(provider, e);
                    }
                },
            }
        }
    }

    /// Confere a chave pedindo a lista de IAs; se der certo, a conta fica conectada.
    pub fn connect_account(&mut self, id: &str, key: String) {
        let Some(p) = self.st.provider(id).cloned() else {
            return;
        };
        let key = key.trim().to_string();
        if key.is_empty() {
            self.acct_err
                .insert(id.into(), "Cole a chave primeiro.".into());
            return;
        }
        self.acct_busy = Some(id.into());
        self.acct_err.remove(id);
        let (tx, ctx, id) = (self.tx.clone(), self.ctx.clone(), id.to_string());
        std::thread::spawn(move || {
            let result = crate::accounts::verify(&id, p.kind, &p.base_url, &key).map(|m| (key, m));
            let _ = tx.send(Bg::Account { id, result });
            ctx.request_repaint();
        });
    }

    /// Entra com a conta pelo navegador (OpenRouter) e ja confere a chave.
    pub fn login_account(&mut self, id: &str) {
        let Some(p) = self.st.provider(id).cloned() else {
            return;
        };
        self.acct_busy = Some(id.into());
        self.acct_err.remove(id);
        let (tx, ctx, id) = (self.tx.clone(), self.ctx.clone(), id.to_string());
        std::thread::spawn(move || {
            // nos testes, OPEN_LLMS_LOGIN_SEM_NAVEGADOR segue o endereco sem abrir o navegador
            let open = |u: &str| {
                if std::env::var_os("OPEN_LLMS_LOGIN_SEM_NAVEGADOR").is_some() {
                    let u = u.to_string();
                    std::thread::spawn(move || {
                        let _ = ureq::get(&u).call();
                    });
                } else {
                    tools::open_external(u)
                }
            };
            let result = if id == crate::hf::PROVIDER {
                // o acesso fica com o modulo do HF (que renova sozinho): a chave fica vazia
                crate::hf::login(&open).and_then(|_| {
                    let token = crate::hf::bearer()?;
                    crate::accounts::verify(&id, p.kind, &p.base_url, &token)
                        .map(|m| (String::new(), m))
                })
            } else {
                crate::accounts::openrouter_login(&open).and_then(|key| {
                    crate::accounts::verify(&id, p.kind, &p.base_url, &key).map(|m| (key, m))
                })
            };
            let _ = tx.send(Bg::Account { id, result });
            ctx.request_repaint();
        });
    }

    /// Entra com o plano do ChatGPT pelo navegador e traz as IAs do plano.
    pub fn login_chatgpt(&mut self) {
        let id = crate::chatgpt::PROVIDER;
        self.acct_busy = Some(id.into());
        self.acct_err.remove(id);
        let (tx, ctx) = (self.tx.clone(), self.ctx.clone());
        std::thread::spawn(move || {
            let open = |u: &str| {
                if std::env::var_os("OPEN_LLMS_LOGIN_SEM_NAVEGADOR").is_some() {
                    let u = u.to_string();
                    std::thread::spawn(move || {
                        let _ = ureq::get(&u).call();
                    });
                } else {
                    tools::open_external(u)
                }
            };
            let result = crate::chatgpt::login(&open)
                .and_then(|email| crate::chatgpt::models().map(|m| (email, m)));
            let _ = tx.send(Bg::ChatGpt(result));
            ctx.request_repaint();
        });
    }

    /// Aviso de uma vez so: as conversas por aqui usam o plano do ChatGPT.
    fn chatgpt_welcome_ui(&mut self, ctx: &egui::Context, p: &Palette) {
        if !self.chatgpt_welcome {
            return;
        }
        let mut close = false;
        let frame = egui::Frame::new()
            .fill(if p.dark {
                p.raised
            } else {
                egui::Color32::WHITE
            })
            .stroke(Stroke::new(1.0_f32, p.panel_border))
            .corner_radius(CornerRadius::same(16))
            .inner_margin(Margin::same(28))
            .shadow(theme::popover_shadow(p));
        egui::Modal::new(Id::new("chatgpt-boas-vindas")).frame(frame).show(ctx, |ui| {
            ui.set_width(420.0);
            ui.label(
                egui::RichText::new("Você está usando o seu plano do ChatGPT")
                    .font(theme::strong(18.0))
                    .color(p.text_strong),
            );
            ui.add_space(12.0);
            ui.add(
                egui::Label::new(
                    egui::RichText::new("As conversas com as IAs da OpenAI por aqui usam o limite de uso do seu plano Plus ou Pro, o mesmo dos outros apps em que você entra com o ChatGPT. O Open-LLMs não cobra nada por isso.")
                        .color(p.text)
                        .size(14.0),
                )
                .wrap(),
            );
            ui.add_space(22.0);
            ui.horizontal(|ui| {
                if theme::primary_button(ui, p, "Entendi", true).clicked() {
                    close = true;
                }
                if theme::ghost_button(ui, p, "Gerenciar uso  ↗", true).clicked() {
                    tools::open_external(crate::chatgpt::USAGE_URL);
                }
            });
        });
        if close {
            self.chatgpt_welcome = false;
            self.st.chatgpt_welcome_seen = true;
            self.st.save();
        }
    }

    /// Desconecta: apaga a chave guardada e tira as IAs do menu.
    pub fn disconnect_account(&mut self, id: &str) {
        if id == crate::chatgpt::PROVIDER {
            self.chatgpt_email = None;
            std::thread::spawn(crate::chatgpt::logout);
        }
        if id == crate::hf::PROVIDER {
            self.hf_user = None;
            crate::hf::logout();
        }
        if let Some(p) = self.st.providers.iter_mut().find(|p| p.id == id) {
            p.api_key.clear();
            p.models.clear();
            p.enabled = false;
        }
        if self.st.model_provider == id {
            self.st.model_provider = engine::PROVIDER.into();
            self.st.model.clear();
        }
        self.model_status.remove(id);
        self.st.save();
    }

    pub fn refresh_models(&mut self, provider: &str) {
        let Some(p) = self.st.provider(provider).cloned() else {
            return;
        };
        if p.id == engine::PROVIDER {
            self.load_catalog();
            return;
        }
        self.model_status
            .insert(p.id.clone(), "Procurando IAs…".into());
        let tx = self.tx.clone();
        let ctx = self.ctx.clone();
        std::thread::spawn(move || {
            let result = llm::list_models(p.kind, &p.base_url, &p.api_key).map(|m| {
                if crate::accounts::service(&p.id).is_some() {
                    crate::accounts::chat_models(&p.id, m)
                } else {
                    m
                }
            });
            let _ = tx.send(Bg::Models {
                provider: p.id,
                result,
            });
            ctx.request_repaint();
        });
    }

    // ---------- keyboard ----------

    fn shortcuts(&mut self, ctx: &egui::Context) {
        use egui::{Key, KeyboardShortcut, Modifiers};
        let cs = |k| KeyboardShortcut::new(Modifiers::COMMAND | Modifiers::SHIFT, k);
        if ctx.input_mut(|i| i.consume_shortcut(&cs(Key::L))) {
            self.focus_composer = true;
        }
        // nova sessao, menu lateral e busca
        if ctx.input_mut(|i| i.consume_shortcut(&cs(Key::N)) || i.consume_shortcut(&cs(Key::O))) {
            self.view = View::Launcher;
            self.focus_composer = true;
        }
        if ctx.input_mut(|i| i.consume_shortcut(&cs(Key::S))) {
            self.toggle_sidebar();
        }
        if ctx.input_mut(|i| i.consume_shortcut(&cs(Key::K))) {
            self.view = View::Search;
        }
        if ctx.input_mut(|i| {
            i.consume_shortcut(&KeyboardShortcut::new(Modifiers::COMMAND, Key::Comma))
        }) {
            self.view = View::Settings;
        }
        if ctx.input_mut(|i| {
            i.consume_shortcut(&KeyboardShortcut::new(Modifiers::COMMAND, Key::Slash))
        }) {
            self.view = View::Settings;
            self.section = Section::Shortcuts;
        }
        let next = ctx.input_mut(|i| {
            i.consume_shortcut(&KeyboardShortcut::new(Modifiers::CTRL, Key::Tab))
                || i.consume_shortcut(&KeyboardShortcut::new(Modifiers::ALT, Key::ArrowDown))
        });
        let prev = ctx.input_mut(|i| {
            i.consume_shortcut(&KeyboardShortcut::new(
                Modifiers::CTRL | Modifiers::SHIFT,
                Key::Tab,
            )) || i.consume_shortcut(&KeyboardShortcut::new(Modifiers::ALT, Key::ArrowUp))
        });
        if next || prev {
            let mut list: Vec<(u64, i64)> = self
                .st
                .sessions
                .iter()
                .filter(|s| !s.archived)
                .map(|s| (s.id, s.updated))
                .collect();
            list.sort_by(|a, b| b.1.cmp(&a.1).then(b.0.cmp(&a.0)));
            if !list.is_empty() {
                let cur = match self.view {
                    View::Session(id) => list.iter().position(|x| x.0 == id),
                    _ => None,
                };
                let n = list.len();
                let i = match (cur, next) {
                    (Some(c), true) => (c + 1) % n,
                    (Some(c), false) => (c + n - 1) % n,
                    (None, true) => 0,
                    (None, false) => n - 1,
                };
                self.view = View::Session(list[i].0);
            }
        }
    }

    // ---------- chrome ----------

    fn title_bar(&mut self, ctx: &egui::Context, p: &Palette) {
        egui::TopBottomPanel::top("title")
            .exact_height(58.0)
            .show_separator_line(false)
            .frame(egui::Frame::new().fill(p.window))
            .show(ctx, |ui| {
                let rect = ui.max_rect();
                let drag = ui.interact(rect, Id::new("drag"), Sense::click_and_drag());
                if drag.drag_started() {
                    ctx.send_viewport_cmd(egui::ViewportCommand::StartDrag);
                }
                let maximized = ctx.input(|i| i.viewport().maximized.unwrap_or(false));
                if drag.double_clicked() {
                    ctx.send_viewport_cmd(egui::ViewportCommand::Maximized(!maximized));
                }
                let t = Rect::from_center_size(
                    pos2(rect.left() + 34.0, rect.top() + 29.0),
                    vec2(34.0, 34.0),
                );
                let r = ui.put(t, |ui: &mut egui::Ui| {
                    icon_button(ui, ic::SIDEBAR, 34.0, 16.0, p.text, p.hover)
                });
                if r.on_hover_text("Mostrar ou esconder o menu lateral (Ctrl+Shift+S)")
                    .clicked()
                {
                    self.toggle_sidebar();
                }
                // a marca: o anel em degrade e o nome
                theme::logo(
                    ui,
                    Rect::from_center_size(
                        pos2(rect.left() + 76.0, rect.top() + 29.0),
                        vec2(22.0, 22.0),
                    ),
                );
                ui.painter().text(
                    pos2(rect.left() + 94.0, rect.top() + 29.0),
                    Align2::LEFT_CENTER,
                    "Open-LLMs",
                    strong(15.0),
                    p.text_strong,
                );
                if let UpdState::Ready(v) = self.upd.clone() {
                    let r = Rect::from_min_size(
                        pos2(rect.right() - 168.0 - 214.0, rect.top() + 12.0),
                        vec2(200.0, 34.0),
                    );
                    let resp = ui.put(r, |ui: &mut egui::Ui| {
                        theme::primary_button(ui, p, "Reiniciar para atualizar", true)
                    });
                    if resp
                        .on_hover_text(format!("A versão {v} já foi baixada"))
                        .clicked()
                    {
                        self.restart_now();
                    }
                }
                let buttons = [
                    (ic::CLOSE, 0),
                    (if maximized { ic::RESTORE } else { ic::MAX }, 1),
                    (ic::MIN, 2),
                ];
                for (icon, k) in buttons {
                    let x1 = rect.right() - 56.0 * k as f32;
                    let br = Rect::from_min_max(
                        pos2(x1 - 56.0, rect.top()),
                        pos2(x1, rect.top() + 57.0),
                    );
                    let resp = ui.interact(br, Id::new(("winbtn", k)), Sense::click());
                    if resp.hovered() {
                        let fill = if k == 0 { p.danger } else { p.hover };
                        ui.painter().rect_filled(br, CornerRadius::ZERO, fill);
                    }
                    let col = if k == 0 && resp.hovered() {
                        Color32::WHITE
                    } else {
                        p.text
                    };
                    ui.painter().text(
                        br.center(),
                        Align2::CENTER_CENTER,
                        icon,
                        icon_font(11.0),
                        col,
                    );
                    if resp.clicked() {
                        match k {
                            0 => ctx.send_viewport_cmd(egui::ViewportCommand::Close),
                            1 => {
                                ctx.send_viewport_cmd(egui::ViewportCommand::Maximized(!maximized))
                            }
                            _ => ctx.send_viewport_cmd(egui::ViewportCommand::Minimized(true)),
                        }
                    }
                }
            });
    }

    fn nav_item(
        ui: &mut egui::Ui,
        p: &Palette,
        icon: char,
        label: &str,
        selected: bool,
    ) -> Response {
        let w = ui.available_width();
        let (rect, resp) = ui.allocate_exact_size(vec2(w, 40.0), Sense::click());
        let r = Rect::from_min_max(
            pos2(rect.left() + 10.0, rect.top() + 2.0),
            pos2(rect.right() - 10.0, rect.bottom() - 2.0),
        );
        let hov = ui
            .ctx()
            .animate_bool_with_time(resp.id, resp.hovered(), 0.15);
        let fill = if selected {
            p.primary_subtle
        } else {
            theme::lerp(Color32::TRANSPARENT, p.hover, hov)
        };
        ui.painter().rect_filled(r, CornerRadius::same(8), fill);
        let col = if selected { p.primary_ink } else { p.text };
        ui.painter().text(
            pos2(rect.left() + 30.0, rect.center().y),
            Align2::CENTER_CENTER,
            icon,
            icon_font(15.0),
            col,
        );
        ui.painter().text(
            pos2(rect.left() + 48.0, rect.center().y),
            Align2::LEFT_CENTER,
            label,
            if selected { strong(14.5) } else { body(14.5) },
            col,
        );
        resp.on_hover_cursor(egui::CursorIcon::PointingHand)
    }

    fn sidebar(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let full = ui.max_rect();
        ui.add_space(12.0);
        if Self::nav_item(ui, p, ic::CHAT, "Nova sessão", false).clicked() {
            self.view = View::Launcher;
            self.focus_composer = true;
        }
        if Self::nav_item(ui, p, ic::SEARCH, "Buscar", self.view == View::Search).clicked() {
            self.view = View::Search;
        }
        if Self::nav_item(ui, p, ic::BOOKMARK, "Salvos", self.view == View::Saved).clicked() {
            self.view = View::Saved;
        }
        if Self::nav_item(ui, p, ic::TRAIN, "Treinar", self.view == View::Train).clicked() {
            self.view = View::Train;
        }
        ui.add_space(13.0);
        // Workspace filter row.
        let (row, _) = ui.allocate_exact_size(vec2(full.width(), 42.0), Sense::hover());
        let ws_label = self
            .ws_filter
            .clone()
            .unwrap_or_else(|| "Todas as pastas".into());
        let wrect = Rect::from_min_max(
            pos2(row.left() + 10.0, row.top() + 2.0),
            pos2(row.left() + 240.0, row.bottom() - 2.0),
        );
        let wresp = ui.interact(wrect, Id::new("wsfilter"), Sense::click());
        if wresp.hovered() {
            ui.painter()
                .rect_filled(wrect, CornerRadius::same(8), p.hover.linear_multiply(0.7));
        }
        ui.painter().text(
            pos2(row.left() + 30.0, row.center().y),
            Align2::CENTER_CENTER,
            ic::GRID,
            icon_font(14.0),
            p.text_strong,
        );
        ui.painter().text(
            pos2(row.left() + 49.0, row.center().y),
            Align2::LEFT_CENTER,
            truncate(&ws_label, 18),
            strong(14.5),
            p.text_strong,
        );
        ui.painter().text(
            pos2(row.left() + 223.0, row.center().y + 1.0),
            Align2::CENTER_CENTER,
            ic::CHEVRON,
            icon_font(11.0),
            p.text,
        );
        let pid = Id::new("wsfilter-pop");
        if wresp.clicked() {
            ui.memory_mut(|m| m.toggle_popup(pid));
        }
        let names: Vec<String> = self.st.workspaces.iter().map(|w| w.name.clone()).collect();
        egui::popup::popup_below_widget(
            ui,
            pid,
            &wresp,
            egui::PopupCloseBehavior::CloseOnClick,
            |ui| {
                ui.set_min_width(230.0);
                if menu_item(
                    ui,
                    p,
                    Some((ic::GRID, p.text)),
                    "Todas as pastas",
                    None,
                    self.ws_filter.is_none(),
                ) {
                    self.ws_filter = None;
                }
                for n in names {
                    let sel = self.ws_filter.as_deref() == Some(n.as_str());
                    if menu_item(ui, p, Some((ic::FOLDER, p.text)), &n, None, sel) {
                        self.ws_filter = Some(n);
                    }
                }
            },
        );
        let fr = Rect::from_center_size(pos2(row.left() + 258.0, row.center().y), vec2(30.0, 30.0));
        let fresp = ui.put(fr, |ui: &mut egui::Ui| {
            icon_button(ui, ic::FILTER, 30.0, 13.0, p.text, p.hover)
        });
        let fid = Id::new("sort-pop");
        if fresp.clicked() {
            ui.memory_mut(|m| m.toggle_popup(fid));
        }
        egui::popup::popup_below_widget(
            ui,
            fid,
            &fresp,
            egui::PopupCloseBehavior::CloseOnClick,
            |ui| {
                ui.set_min_width(200.0);
                if menu_item(
                    ui,
                    p,
                    None,
                    "Mais recentes primeiro",
                    None,
                    !self.sort_by_name,
                ) {
                    self.sort_by_name = false;
                }
                if menu_item(ui, p, None, "Por nome", None, self.sort_by_name) {
                    self.sort_by_name = true;
                }
            },
        );
        let ar = Rect::from_center_size(pos2(row.left() + 291.0, row.center().y), vec2(30.0, 30.0));
        let aresp = ui.put(ar, |ui: &mut egui::Ui| {
            icon_button(
                ui,
                ic::ARCHIVE,
                30.0,
                13.0,
                if self.show_archived { p.accent } else { p.text },
                p.hover,
            )
        });
        if aresp
            .on_hover_text(if self.show_archived {
                "Esconder as arquivadas"
            } else {
                "Mostrar as arquivadas"
            })
            .clicked()
        {
            self.show_archived = !self.show_archived;
        }

        // Session list.
        let footer_h = 62.0;
        let list_h = (full.bottom() - ui.cursor().top() - footer_h).max(40.0);
        let mut items: Vec<(u64, String, bool, i64)> = self
            .st
            .sessions
            .iter()
            .filter(|s| {
                self.ws_filter
                    .as_ref()
                    .map(|w| &s.workspace == w)
                    .unwrap_or(true)
            })
            .map(|s| (s.id, s.title.clone(), s.archived, s.updated))
            .collect();
        if self.sort_by_name {
            items.sort_by(|a, b| a.1.to_lowercase().cmp(&b.1.to_lowercase()));
        } else {
            items.sort_by(|a, b| b.3.cmp(&a.3).then(b.0.cmp(&a.0)));
        }
        let mut action: Option<(u64, &'static str)> = None;
        egui::ScrollArea::vertical()
            .max_height(list_h)
            .auto_shrink([false, false])
            .show(ui, |ui| {
                let groups: &[(bool, &str)] = if self.show_archived {
                    &[(false, "Ativas"), (true, "Arquivadas")]
                } else {
                    &[(false, "Ativas")]
                };
                for (archived, label) in groups {
                    ui.add_space(4.0);
                    let (lr, _) =
                        ui.allocate_exact_size(vec2(ui.available_width(), 30.0), Sense::hover());
                    ui.painter().text(
                        pos2(lr.left() + 22.0, lr.center().y),
                        Align2::LEFT_CENTER,
                        label.to_uppercase(),
                        strong(11.0),
                        p.text3,
                    );
                    for (id, title, arch, _) in items.iter().filter(|i| i.2 == *archived) {
                        let _ = arch;
                        if let Some((rid, text)) = &mut self.rename {
                            if rid == id {
                                let r = ui.add(
                                    egui::TextEdit::singleline(text)
                                        .desired_width(250.0)
                                        .margin(Margin::symmetric(8, 6)),
                                );
                                r.request_focus();
                                if r.lost_focus() {
                                    action = Some((*id, "rename-done"));
                                }
                                continue;
                            }
                        }
                        let (rect, resp) = ui
                            .allocate_exact_size(vec2(ui.available_width(), 37.0), Sense::click());
                        let sel = self.view == View::Session(*id);
                        let r = Rect::from_min_max(
                            pos2(rect.left() + 10.0, rect.top() + 1.0),
                            pos2(rect.right() - 10.0, rect.bottom() - 1.0),
                        );
                        if sel || resp.hovered() {
                            ui.painter().rect_filled(
                                r,
                                CornerRadius::same(8),
                                if sel {
                                    p.chip
                                } else {
                                    p.hover.linear_multiply(0.7)
                                },
                            );
                        }
                        if self.streams.contains_key(id) {
                            ui.painter().circle_filled(
                                pos2(rect.left() + 34.0, rect.center().y),
                                3.5,
                                p.accent,
                            );
                        }
                        ui.painter().text(
                            pos2(rect.left() + 50.0, rect.center().y),
                            Align2::LEFT_CENTER,
                            truncate(title, 25),
                            body(14.0),
                            p.text,
                        );
                        if resp.clicked() {
                            action = Some((*id, "open"));
                        }
                        resp.context_menu(|ui| {
                            if ui.button("Renomear").clicked() {
                                action = Some((*id, "rename"));
                                ui.close_menu();
                            }
                            let bm = self.st.session(*id).map(|s| s.bookmarked).unwrap_or(false);
                            if ui.button(if bm { "Desmarcar" } else { "Marcar" }).clicked() {
                                action = Some((*id, "bookmark"));
                                ui.close_menu();
                            }
                            if ui
                                .button(if *archived { "Desarquivar" } else { "Arquivar" })
                                .clicked()
                            {
                                action = Some((*id, "archive"));
                                ui.close_menu();
                            }
                            if ui.button("Apagar").clicked() {
                                action = Some((*id, "delete"));
                                ui.close_menu();
                            }
                        });
                    }
                }
            });
        if let Some((id, what)) = action {
            self.dirty = true;
            match what {
                "open" => self.view = View::Session(id),
                "rename" => self.rename = self.st.session(id).map(|s| (id, s.title.clone())),
                "rename-done" => {
                    if let Some((_, t)) = self.rename.take() {
                        if let Some(s) = self.st.session_mut(id) {
                            if !t.trim().is_empty() {
                                s.title = t.trim().to_string();
                            }
                        }
                    }
                }
                "bookmark" => {
                    if let Some(s) = self.st.session_mut(id) {
                        s.bookmarked = !s.bookmarked;
                    }
                }
                "archive" => {
                    if let Some(s) = self.st.session_mut(id) {
                        s.archived = !s.archived;
                    }
                }
                "delete" => self.delete_session(id),
                _ => {}
            }
        }

        // Account footer.
        let fy = full.bottom() - 31.0;
        let initials: String = {
            let src = if self.st.user_name.trim().is_empty() {
                "Você".to_string()
            } else {
                self.st.user_name.clone()
            };
            let parts: Vec<&str> = src.split_whitespace().collect();
            let s: String = if parts.len() >= 2 {
                parts
                    .iter()
                    .take(2)
                    .filter_map(|w| w.chars().next())
                    .collect()
            } else {
                src.chars().take(2).collect()
            };
            s.to_uppercase()
        };
        ui.painter()
            .circle_filled(pos2(full.left() + 34.0, fy), 14.0, p.primary_subtle);
        ui.painter().text(
            pos2(full.left() + 34.0, fy),
            Align2::CENTER_CENTER,
            initials,
            strong(11.5),
            p.primary_ink,
        );
        let who = if self.st.user_email.trim().is_empty() {
            self.st.user_name.clone()
        } else {
            self.st.user_email.clone()
        };
        ui.painter().text(
            pos2(full.left() + 58.0, fy),
            Align2::LEFT_CENTER,
            truncate(&who, 24),
            body(14.5),
            p.text_strong,
        );
        let gr = Rect::from_center_size(pos2(full.left() + 291.0, fy), vec2(30.0, 30.0));
        let g = ui.put(gr, |ui: &mut egui::Ui| {
            icon_button(ui, ic::SETTINGS, 30.0, 14.0, p.text, p.hover)
        });
        if g.on_hover_text("Configurações (Ctrl+,)").clicked() {
            self.view = View::Settings;
        }
    }

    // ---------- New session page ----------

    fn logo(ui: &egui::Ui, center: egui::Pos2, _p: &Palette) {
        theme::logo(ui, Rect::from_center_size(center, vec2(64.0, 64.0)));
    }

    fn launcher(&mut self, ui: &mut egui::Ui, p: &Palette) {
        let panel = ui.max_rect();
        let w = (panel.width() - 80.0).min(958.0);
        let left = panel.center().x - w / 2.0;
        let top = (panel.center().y - 202.0).max(panel.top() + 20.0);
        Self::logo(ui, pos2(panel.center().x, top + 30.0), p);
        let ws = self.st.workspace().name.clone();
        let heading = format!("No que vamos trabalhar em {ws}?");
        ui.painter().text(
            pos2(panel.center().x, top + 99.0),
            Align2::CENTER_CENTER,
            heading,
            strong(25.0),
            p.text_strong,
        );
        self.context_bar(ui, p, pos2(panel.center().x, top + 172.0));
        let comp = Rect::from_min_size(pos2(left, top + 210.0), vec2(w, 124.0));
        self.composer(ui, p, comp, None, false);
        let tiles = [
            (ic::TERMINAL, PaneKind::Terminal),
            (ic::NOTEBOOK, PaneKind::Notebook),
            (ic::GLOBE, PaneKind::Browser),
            (ic::FILES, PaneKind::Files),
        ];
        let tw = (w - 30.0) / 4.0;
        for (i, (icon, kind)) in tiles.iter().enumerate() {
            let r = Rect::from_min_size(
                pos2(left + i as f32 * (tw + 10.0), top + 350.0),
                vec2(tw, 55.0),
            );
            let resp = ui
                .interact(r, Id::new(("tile", i)), Sense::click())
                .on_hover_cursor(egui::CursorIcon::PointingHand);
            // cartao que sobe 2px com o mouse, com a sombra do Open-Build
            let hov = ui
                .ctx()
                .animate_bool_with_time(resp.id, resp.hovered(), 0.15);
            let r = r.translate(vec2(0.0, -2.0 * hov));
            ui.painter()
                .add(theme::card_shadow(p).as_shape(r, CornerRadius::same(12)));
            ui.painter().rect(
                r,
                CornerRadius::same(12),
                theme::lerp(p.raised, p.hover, hov),
                Stroke::new(1.0_f32, theme::lerp(p.panel_border, p.border_strong, hov)),
                StrokeKind::Inside,
            );
            ui.painter().text(
                pos2(r.left() + 23.0, r.center().y),
                Align2::CENTER_CENTER,
                *icon,
                icon_font(15.0),
                p.primary_ink,
            );
            ui.painter().text(
                pos2(r.left() + 42.0, r.center().y),
                Align2::LEFT_CENTER,
                kind.label(),
                strong(14.5),
                p.text_strong,
            );
            if resp.clicked() {
                self.new_session(*kind);
            }
        }
    }

    fn context_bar(&mut self, ui: &mut egui::Ui, p: &Palette, center: egui::Pos2) {
        let ws = self.st.workspace().clone();
        let git = git_info(&ws.path);
        let mut st = ChipStyle::flat(p);
        st.font = 14.5;
        // Measure, then centre.
        let measure = |ui: &egui::Ui, prefix: &str, label: &str| {
            let a = ui
                .painter()
                .layout_no_wrap(prefix.into(), body(14.5), p.muted)
                .size()
                .x;
            let b = ui
                .painter()
                .layout_no_wrap(label.into(), strong(14.5), p.text)
                .size()
                .x;
            12.0 + a + 16.0 + 24.0 + b + 12.0 + 20.0
        };
        let branch = git
            .as_ref()
            .map(|g| g.0.clone())
            .unwrap_or_else(|| "nenhuma".into());
        let total = measure(ui, "Pasta", &ws.name)
            + measure(ui, "Usar", "Repositório local")
            + measure(ui, "Branch", &branch)
            + 2.0 * 17.0
            + 8.0;
        let bar = Rect::from_center_size(center, vec2(total, 42.0));
        ui.painter()
            .rect_filled(bar, CornerRadius::same(10), p.chip);
        let inner = bar.shrink2(vec2(4.0, 4.0));
        let names: Vec<(usize, String, String)> = self
            .st
            .workspaces
            .iter()
            .enumerate()
            .map(|(i, w)| (i, w.name.clone(), w.path.clone()))
            .collect();
        ui.scope_builder(
            UiBuilder::new()
                .max_rect(inner)
                .layout(Layout::left_to_right(Align::Center)),
            |ui| {
                ui.spacing_mut().item_spacing.x = 0.0;
                let r = chip(ui, Some("Pasta"), Some(ic::FOLDER), &ws.name, &st);
                let id = Id::new("ws-pop");
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_below_widget(
                    ui,
                    id,
                    &r,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(280.0);
                        for (i, n, path) in &names {
                            if menu_item(
                                ui,
                                p,
                                Some((ic::FOLDER, p.text)),
                                n,
                                Some(&truncate(path, 40)),
                                *i == self.st.current_workspace,
                            ) {
                                self.st.current_workspace = *i;
                                self.dirty = true;
                            }
                        }
                        ui.separator();
                        if menu_item(
                            ui,
                            p,
                            Some((ic::ADD, p.text)),
                            "Adicionar uma pasta…",
                            None,
                            false,
                        ) {
                            self.add_workspace();
                        }
                    },
                );
                Self::separator(ui, p);
                let r = chip(ui, Some("Usar"), Some(ic::LAPTOP), "Repositório local", &st);
                let id = Id::new("use-pop");
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_below_widget(
                    ui,
                    id,
                    &r,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(280.0);
                        menu_item(
                            ui,
                            p,
                            Some((ic::LAPTOP, p.text)),
                            "Repositório local",
                            Some("Trabalhar direto na pasta"),
                            true,
                        );
                    },
                );
                Self::separator(ui, p);
                let r = chip(ui, Some("Branch"), Some(ic::BRANCH), &branch, &st);
                let id = Id::new("branch-pop");
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_below_widget(
                    ui,
                    id,
                    &r,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(240.0);
                        match &git {
                            Some((cur, list)) => {
                                for b in list {
                                    if menu_item(
                                        ui,
                                        p,
                                        Some((ic::BRANCH, p.text)),
                                        b,
                                        None,
                                        b == cur,
                                    ) && b != cur
                                    {
                                        let out = tools::run_command(
                                            &format!("git checkout {b}"),
                                            std::path::Path::new(&ws.path),
                                        );
                                        self.notify(truncate(&out, 80));
                                    }
                                }
                            }
                            None => {
                                ui.label(
                                    egui::RichText::new("Esta pasta não é um repositório git.")
                                        .color(p.muted),
                                );
                            }
                        }
                    },
                );
            },
        );
    }

    fn separator(ui: &mut egui::Ui, p: &Palette) {
        let (r, _) = ui.allocate_exact_size(vec2(17.0, 26.0), Sense::hover());
        ui.painter().line_segment(
            [pos2(r.center().x, r.top()), pos2(r.center().x, r.bottom())],
            Stroke::new(1.0_f32, p.faint),
        );
    }

    pub fn add_workspace(&mut self) {
        if let Some(dir) = rfd::FileDialog::new()
            .set_title("Escolha a pasta de trabalho")
            .pick_folder()
        {
            let name = dir
                .file_name()
                .map(|n| n.to_string_lossy().to_string())
                .unwrap_or_else(|| dir.display().to_string());
            let path = dir.display().to_string();
            if let Some(i) = self.st.workspaces.iter().position(|w| w.path == path) {
                self.st.current_workspace = i;
            } else {
                let mut unique = name.clone();
                let mut n = 2;
                while self.st.workspaces.iter().any(|w| w.name == unique) {
                    unique = format!("{name} {n}");
                    n += 1;
                }
                self.st.workspaces.push(Workspace { name: unique, path });
                self.st.current_workspace = self.st.workspaces.len() - 1;
            }
            self.dirty = true;
        }
    }

    // ---------- composer ----------

    fn mode_style(mode: AgentMode, p: &Palette) -> (char, Color32) {
        match mode {
            AgentMode::Code => (ic::CODE, p.primary_ink),
            AgentMode::Plan => (ic::PLAN, p.high),
            AgentMode::Ask => (ic::ASK, p.ok),
            AgentMode::Debug => (ic::DEBUG, p.danger),
        }
    }

    fn composer(
        &mut self,
        ui: &mut egui::Ui,
        p: &Palette,
        rect: Rect,
        sid: Option<u64>,
        above: bool,
    ) {
        ui.painter()
            .add(theme::card_shadow(p).as_shape(rect, CornerRadius::same(16)));
        ui.painter().rect(
            rect,
            CornerRadius::same(16),
            if p.dark { p.raised } else { Color32::WHITE },
            Stroke::new(1.0_f32, p.panel_border),
            StrokeKind::Inside,
        );
        let key = sid.map(|s| s as i64).unwrap_or(-1);
        let edit_id = Id::new(("composer", key));
        // Enter sends (or Ctrl+Enter, from Settings); Shift+Tab changes the agent mode.
        let focused = ui.memory(|m| m.has_focus(edit_id));
        let mut send = false;
        if focused {
            use egui::{Key, Modifiers};
            let (send_mods, _) = match self.st.send_key {
                SendKey::Enter => (Modifiers::NONE, ()),
                SendKey::CtrlEnter => (Modifiers::COMMAND, ()),
            };
            if ui.input_mut(|i| i.consume_key(send_mods, Key::Enter)) {
                send = true;
            }
            if ui.input_mut(|i| i.consume_key(Modifiers::SHIFT, Key::Tab)) {
                self.st.mode = self.st.mode.next();
            }
        }
        let streaming = sid.map(|s| self.streams.contains_key(&s)).unwrap_or(false);
        let text_rect = Rect::from_min_max(
            pos2(rect.left() + 4.0, rect.top() + 6.0),
            pos2(rect.right() - 4.0, rect.bottom() - 52.0),
        );
        {
            let buf: &mut String = match sid {
                Some(id) => self.drafts.entry(id).or_default(),
                None => &mut self.draft,
            };
            let te = egui::TextEdit::multiline(buf)
                .id(edit_id)
                .hint_text(
                    egui::RichText::new(
                        "Escreva uma mensagem, @ para citar arquivos ou / para comandos…",
                    )
                    .color(p.muted),
                )
                .font(body(15.0))
                .frame(false)
                .margin(Margin::symmetric(10, 8))
                .desired_width(text_rect.width())
                .text_color(p.text_strong);
            let mut child = ui.new_child(UiBuilder::new().max_rect(text_rect));
            egui::ScrollArea::vertical()
                .id_salt(("composer-scroll", key))
                .max_height(text_rect.height())
                .show(&mut child, |ui| {
                    ui.add_sized([text_rect.width() - 10.0, text_rect.height()], te);
                });
        }
        if self.focus_composer && (sid.is_none() == matches!(self.view, View::Launcher)) {
            ui.memory_mut(|m| m.request_focus(edit_id));
            self.focus_composer = false;
        }
        let cy = rect.bottom() - 29.0;
        // Attachments line.
        if !self.attachments.is_empty() {
            let names: Vec<String> = self
                .attachments
                .iter()
                .map(|a| {
                    a.file_name()
                        .map(|n| n.to_string_lossy().to_string())
                        .unwrap_or_default()
                })
                .collect();
            let line = format!("📎 {}   (click × to clear)", names.join(", "));
            let r = ui.painter().text(
                pos2(rect.left() + 16.0, cy - 30.0),
                Align2::LEFT_CENTER,
                truncate(&line, 90),
                body(12.5),
                p.muted,
            );
            let x = Rect::from_center_size(pos2(r.right() + 14.0, r.center().y), vec2(18.0, 18.0));
            if ui
                .put(x, |ui: &mut egui::Ui| {
                    icon_button(ui, ic::CANCEL, 18.0, 9.0, p.muted, p.hover)
                })
                .clicked()
            {
                self.attachments.clear();
            }
        }
        // + attachment
        let plus = Rect::from_center_size(pos2(rect.left() + 27.0, cy), vec2(34.0, 34.0));
        let pr = ui
            .interact(plus, Id::new(("attach", key)), Sense::click())
            .on_hover_text("Anexar arquivo");
        ui.painter().circle_filled(
            plus.center(),
            17.0,
            if pr.hovered() {
                p.hover
            } else {
                Color32::TRANSPARENT
            },
        );
        ui.painter()
            .circle_stroke(plus.center(), 16.5, Stroke::new(1.0_f32, p.border_strong));
        ui.painter().text(
            plus.center(),
            Align2::CENTER_CENTER,
            ic::ADD,
            icon_font(13.0),
            p.text,
        );
        if pr.clicked() {
            if let Some(files) = rfd::FileDialog::new()
                .set_title("Anexar arquivo")
                .pick_files()
            {
                self.attachments.extend(files);
            }
        }
        let row = Rect::from_min_max(
            pos2(rect.left() + 50.0, cy - 17.0),
            pos2(rect.right() - 50.0, cy + 17.0),
        );
        let mut st = ChipStyle::flat(p);
        st.strong = false;
        st.font = 14.5;
        let behaviour = if above {
            egui::AboveOrBelow::Above
        } else {
            egui::AboveOrBelow::Below
        };
        ui.scope_builder(
            UiBuilder::new()
                .max_rect(row)
                .layout(Layout::left_to_right(Align::Center)),
            |ui| {
                ui.spacing_mut().item_spacing.x = 4.0;
                let (icon, col) = Self::mode_style(self.st.mode, p);
                let mut ms = ChipStyle::flat(p);
                ms.strong = false;
                ms.icon = col;
                ms.text = if self.st.mode == AgentMode::Code {
                    p.text_strong
                } else {
                    col
                };
                let r = chip(ui, None, Some(icon), self.st.mode.label(), &ms)
                    .on_hover_text("Modo do agente (Shift+Tab troca)");
                let id = Id::new(("mode-pop", key));
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_above_or_below_widget(
                    ui,
                    id,
                    &r,
                    behaviour,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(240.0);
                        for m in AgentMode::ALL {
                            let (i, c) = Self::mode_style(m, p);
                            let detail = match m {
                                AgentMode::Code => "Escreve, altera e roda código",
                                AgentMode::Plan => "Propõe um plano sem mexer em nada",
                                AgentMode::Ask => "Responde perguntas",
                                AgentMode::Debug => "Acha e corrige a causa de um problema",
                            };
                            if menu_item(
                                ui,
                                p,
                                Some((i, c)),
                                m.label(),
                                Some(detail),
                                m == self.st.mode,
                            ) {
                                self.st.mode = m;
                            }
                        }
                    },
                );
                let model_label = if self.st.model.is_empty() {
                    "Escolher IA".to_string()
                } else {
                    truncate(&self.model_label(), 22)
                };
                let mut mst = ChipStyle::flat(p);
                mst.strong = true;
                mst.text = p.text_strong;
                let r = chip(ui, None, Some(ic::ROBOT), &model_label, &mst)
                    .on_hover_text(format!("IA: {}", self.st.model));
                let id = Id::new(("model-pop", key));
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_above_or_below_widget(
                    ui,
                    id,
                    &r,
                    behaviour,
                    egui::PopupCloseBehavior::CloseOnClickOutside,
                    |ui| {
                        self.model_menu(ui, p);
                    },
                );
            },
        );
        // Right side: approval + send.
        let send_c = pos2(rect.right() - 27.0, cy);
        let appr = Rect::from_min_max(
            pos2(rect.right() - 210.0, cy - 17.0),
            pos2(rect.right() - 50.0, cy + 17.0),
        );
        ui.scope_builder(
            UiBuilder::new()
                .max_rect(appr)
                .layout(Layout::right_to_left(Align::Center)),
            |ui| {
                let (icon, label) = match self.st.approval {
                    Approval::Manual => (ic::HAND, "Manual"),
                    Approval::Auto => (ic::AUTO, "Automático"),
                };
                let r = chip(ui, None, Some(icon), label, &st)
                    .on_hover_text(format!("Aprovação: {label}"));
                let id = Id::new(("appr-pop", key));
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_above_or_below_widget(
                    ui,
                    id,
                    &r,
                    behaviour,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(260.0);
                        if menu_item(
                            ui,
                            p,
                            Some((ic::HAND, p.text)),
                            "Aprovar cada comando",
                            Some("Pergunta antes de rodar cada comando"),
                            self.st.approval == Approval::Manual,
                        ) {
                            self.st.approval = Approval::Manual;
                        }
                        if menu_item(
                            ui,
                            p,
                            Some((ic::AUTO, p.text)),
                            "Aprovar sozinho",
                            Some("Roda os comandos do agente sem perguntar"),
                            self.st.approval == Approval::Auto,
                        ) {
                            self.st.approval = Approval::Auto;
                        }
                    },
                );
            },
        );
        let sr = Rect::from_center_size(send_c, vec2(34.0, 34.0));
        let resp = ui
            .interact(sr, Id::new(("send", key)), Sense::click())
            .on_hover_cursor(egui::CursorIcon::PointingHand);
        // botao de enviar: o azul de acao com o brilho azul embaixo
        let hov = ui
            .ctx()
            .animate_bool_with_time(resp.id, resp.hovered(), 0.2);
        let glow = egui::epaint::Shadow {
            offset: [0, (4.0 + 4.0 * hov) as i8],
            blur: (12.0 + 8.0 * hov) as u8,
            spread: 0,
            color: p.primary.gamma_multiply(0.35 + 0.3 * hov),
        };
        ui.painter().add(glow.as_shape(
            Rect::from_center_size(send_c, vec2(28.0, 28.0)),
            CornerRadius::same(14),
        ));
        ui.painter().circle_filled(
            send_c,
            17.0,
            theme::lerp(p.accent, Color32::WHITE, 0.10 * hov),
        );
        if streaming {
            ui.painter().rect_filled(
                Rect::from_center_size(send_c, vec2(11.0, 11.0)),
                CornerRadius::same(2),
                p.accent_text,
            );
        } else {
            let c = p.accent_text;
            ui.painter().line_segment(
                [
                    pos2(send_c.x, send_c.y + 7.0),
                    pos2(send_c.x, send_c.y - 7.0),
                ],
                Stroke::new(2.0_f32, c),
            );
            ui.painter().line_segment(
                [
                    pos2(send_c.x - 6.0, send_c.y - 1.0),
                    pos2(send_c.x, send_c.y - 7.0),
                ],
                Stroke::new(2.0_f32, c),
            );
            ui.painter().line_segment(
                [
                    pos2(send_c.x + 6.0, send_c.y - 1.0),
                    pos2(send_c.x, send_c.y - 7.0),
                ],
                Stroke::new(2.0_f32, c),
            );
        }
        if resp.clicked() {
            if streaming {
                if let Some(id) = sid {
                    self.stop(id);
                }
            } else {
                send = true;
            }
        }
        if send {
            self.submit(sid);
            self.dirty = true;
        }
    }

    /// Uma linha do catalogo: nome, familia e tamanho, e um selo de estado.
    pub fn catalog_row(
        &self,
        ui: &mut egui::Ui,
        p: &Palette,
        m: &CatModel,
        selected: bool,
    ) -> bool {
        let w = ui.available_width().max(260.0);
        let (rect, resp) = ui.allocate_exact_size(vec2(w, 48.0), Sense::click());
        let hov = ui
            .ctx()
            .animate_bool_with_time(resp.id, resp.hovered(), 0.15);
        let fill = if selected {
            p.primary_subtle
        } else {
            theme::lerp(Color32::TRANSPARENT, p.hover, hov)
        };
        ui.painter().rect_filled(rect, CornerRadius::same(10), fill);
        let x = rect.left() + 12.0;
        let name_col = if m.cabe == 2 { p.faint } else { p.text_strong };
        ui.painter().text(
            pos2(x, rect.top() + 16.0),
            Align2::LEFT_CENTER,
            &m.nome,
            strong(14.0),
            name_col,
        );
        let sub = format!(
            "{} · {:.1} GB · pede {} GB de RAM",
            m.familia, m.tamanho_gb, m.ram_min_gb
        )
        .replace(".0 GB", " GB")
        .replace('.', ",");
        ui.painter().text(
            pos2(x, rect.top() + 33.0),
            Align2::LEFT_CENTER,
            sub,
            body(12.0),
            p.text3,
        );
        let (txt, fg, bg) = if m.carregada {
            ("ABERTA", p.primary_ink, p.primary_subtle)
        } else if m.baixada {
            ("BAIXADA", p.ok_ink, p.ok_subtle)
        } else if m.cabe == 2 {
            ("NÃO CABE", p.danger_ink, p.danger_subtle)
        } else if m.cabe == 1 {
            ("APERTADO", p.warn_ink, p.warn_subtle)
        } else {
            ("BAIXAR", p.muted, if p.dark { p.active } else { p.chip })
        };
        let g = ui
            .painter()
            .layout_no_wrap(txt.to_string(), strong(10.5), fg);
        let br = Rect::from_min_size(
            pos2(
                rect.right() - 12.0 - g.size().x - 14.0,
                rect.center().y - 11.0,
            ),
            vec2(g.size().x + 14.0, 22.0),
        );
        ui.painter().rect_filled(br, CornerRadius::same(6), bg);
        ui.painter().galley(br.center() - g.size() / 2.0, g, fg);
        let resp = resp.on_hover_cursor(egui::CursorIcon::PointingHand);
        let resp = if m.forte.is_empty() {
            resp
        } else {
            resp.on_hover_text(&m.forte)
        };
        resp.clicked()
    }

    fn model_menu(&mut self, ui: &mut egui::Ui, p: &Palette) {
        ui.set_min_width(380.0);
        ui.set_max_width(400.0);
        ui.add(
            egui::TextEdit::singleline(&mut self.model_filter)
                .hint_text("Buscar IA")
                .margin(theme::FIELD)
                .desired_width(f32::INFINITY),
        );
        ui.add_space(6.0);
        let filter = self.model_filter.to_lowercase();
        let providers: Vec<Provider> = self
            .st
            .providers
            .iter()
            .filter(|p| p.enabled)
            .cloned()
            .collect();
        let mut refresh = None;
        let mut pick: Option<(String, String)> = None;
        egui::ScrollArea::vertical()
            .max_height(420.0)
            .show(ui, |ui| {
                if !self.st.favourites.is_empty() {
                    theme::section_label(ui, p, "Favoritas");
                    for f in self.st.favourites.clone() {
                        if let Some((pid, m)) = f.split_once('/') {
                            let sel = self.st.model_provider == pid && self.st.model == m;
                            let name = self
                                .catalog
                                .iter()
                                .find(|c| pid == engine::PROVIDER && c.id == m)
                                .map(|c| c.nome.clone())
                                .unwrap_or_else(|| m.to_string());
                            if menu_item(ui, p, Some((ic::STAR, p.warn_ink)), &name, None, sel) {
                                pick = Some((pid.into(), m.into()));
                            }
                        }
                    }
                    ui.add_space(6.0);
                }
                for prov in &providers {
                    ui.horizontal(|ui| {
                        theme::section_label(ui, p, &prov.name);
                        ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                            if icon_button(ui, ic::REFRESH, 22.0, 10.0, p.muted, p.hover)
                                .on_hover_text("Atualizar a lista")
                                .clicked()
                            {
                                refresh = Some(prov.id.clone());
                            }
                            let note = if prov.id == engine::PROVIDER {
                                Some(&self.catalog_note)
                            } else {
                                self.model_status.get(&prov.id)
                            };
                            if let Some(s) = note.filter(|s| !s.is_empty()) {
                                ui.label(
                                    egui::RichText::new(truncate(s, 40))
                                        .color(p.text3)
                                        .size(11.5),
                                )
                                .on_hover_text(s.as_str());
                            }
                        });
                    });
                    if prov.id == engine::PROVIDER {
                        let mut list: Vec<&CatModel> = self
                            .catalog
                            .iter()
                            .filter(|m| {
                                filter.is_empty()
                                    || m.nome.to_lowercase().contains(&filter)
                                    || m.id.contains(&filter)
                                    || m.familia.to_lowercase().contains(&filter)
                            })
                            .collect();
                        // baixadas primeiro, depois as que cabem, por ultimo as que nao cabem
                        list.sort_by_key(|m| (!m.baixada, m.cabe));
                        for m in list {
                            let sel = self.st.model_provider == prov.id && self.st.model == m.id;
                            if self.catalog_row(ui, p, m, sel) {
                                pick = Some((prov.id.clone(), m.id.clone()));
                            }
                        }
                        ui.add_space(6.0);
                        continue;
                    }
                    if prov.models.is_empty() {
                        ui.label(
                            egui::RichText::new("Nenhuma IA listada ainda: aperte ↻")
                                .color(p.text3)
                                .size(12.5),
                        );
                    }
                    for m in prov
                        .models
                        .iter()
                        .filter(|m| filter.is_empty() || m.to_lowercase().contains(&filter))
                    {
                        let sel = self.st.model_provider == prov.id && &self.st.model == m;
                        if menu_item(ui, p, None, &truncate(m, 40), None, sel) {
                            pick = Some((prov.id.clone(), m.clone()));
                        }
                    }
                    ui.add_space(6.0);
                }
            });
        if let Some((pid, m)) = pick {
            self.st.model_provider = pid;
            self.st.model = m;
            ui.memory_mut(|mm| mm.close_popup());
        }
        ui.separator();
        if self.st.model_provider == crate::chatgpt::PROVIDER {
            ui.horizontal(|ui| {
                ui.label(
                    egui::RichText::new("Usando o plano do ChatGPT")
                        .color(p.muted)
                        .size(12.5),
                );
                if ui.link("Gerenciar uso ↗").clicked() {
                    tools::open_external(crate::chatgpt::USAGE_URL);
                }
            });
            ui.separator();
        }
        ui.horizontal(|ui| {
            let key = format!("{}/{}", self.st.model_provider, self.st.model);
            let fav = self.st.favourites.contains(&key);
            if !self.st.model.is_empty()
                && ui
                    .button(if fav {
                        "★ Tirar das favoritas"
                    } else {
                        "☆ Favoritar"
                    })
                    .clicked()
            {
                if fav {
                    self.st.favourites.retain(|f| f != &key);
                } else {
                    self.st.favourites.push(key);
                }
            }
            if ui.button("Conectar contas…").clicked() {
                self.view = View::Settings;
                self.section = Section::Providers;
                ui.memory_mut(|mm| mm.close_popup());
            }
        });
        if let Some(id) = refresh {
            self.refresh_models(&id);
        }
    }

    // ---------- session page ----------

    fn session_page(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        let Some(s) = self.st.session(sid) else {
            self.view = View::Launcher;
            return;
        };
        let panes = s.panes.clone();
        let active = s.active_pane.min(panes.len().saturating_sub(1));
        let title = s.title.clone();
        let panel = ui.max_rect();
        // Tab bar.
        let bar = Rect::from_min_size(
            panel.min + vec2(12.0, 8.0),
            vec2(panel.width() - 24.0, 38.0),
        );
        let mut set_active = None;
        let mut close = None;
        let mut add = None;
        ui.scope_builder(
            UiBuilder::new()
                .max_rect(bar)
                .layout(Layout::left_to_right(Align::Center)),
            |ui| {
                ui.spacing_mut().item_spacing.x = 6.0;
                for (i, k) in panes.iter().enumerate() {
                    let icon = match k {
                        PaneKind::Agent => ic::CHAT,
                        PaneKind::Terminal => ic::TERMINAL,
                        PaneKind::Notebook => ic::NOTEBOOK,
                        PaneKind::Browser => ic::GLOBE,
                        PaneKind::Files => ic::FILES,
                    };
                    let mut st = ChipStyle::flat(p);
                    st.chevron = false;
                    st.strong = i == active;
                    st.font = 14.5;
                    st.height = 32.0;
                    st.fill = if i == active {
                        p.raised
                    } else {
                        Color32::TRANSPARENT
                    };
                    st.text = if i == active { p.text_strong } else { p.muted };
                    st.icon = st.text;
                    let r = chip(ui, None, Some(icon), k.label(), &st);
                    if r.clicked() {
                        set_active = Some(i);
                    }
                    if *k != PaneKind::Agent && r.middle_clicked() {
                        close = Some(i);
                    }
                    if *k != PaneKind::Agent
                        && icon_button(ui, ic::CANCEL, 20.0, 8.0, p.muted, p.hover)
                            .on_hover_text("Fechar painel")
                            .clicked()
                    {
                        close = Some(i);
                    }
                }
                let r = icon_button(ui, ic::ADD, 30.0, 12.0, p.text, p.hover)
                    .on_hover_text("Abrir um painel");
                let id = Id::new(("addpane", sid));
                if r.clicked() {
                    ui.memory_mut(|m| m.toggle_popup(id));
                }
                egui::popup::popup_below_widget(
                    ui,
                    id,
                    &r,
                    egui::PopupCloseBehavior::CloseOnClick,
                    |ui| {
                        ui.set_min_width(200.0);
                        for (k, icon) in [
                            (PaneKind::Terminal, ic::TERMINAL),
                            (PaneKind::Notebook, ic::NOTEBOOK),
                            (PaneKind::Browser, ic::GLOBE),
                            (PaneKind::Files, ic::FILES),
                        ] {
                            if menu_item(ui, p, Some((icon, p.text)), k.label(), None, false) {
                                add = Some(k);
                            }
                        }
                    },
                );
                ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                    ui.add_space(6.0);
                    ui.label(
                        egui::RichText::new(truncate(&title, 60))
                            .color(p.muted)
                            .size(14.0),
                    );
                });
            },
        );
        if let Some(s) = self.st.session_mut(sid) {
            if let Some(i) = set_active {
                s.active_pane = i;
            }
            if let Some(i) = close {
                s.panes.remove(i);
                if s.active_pane >= s.panes.len() {
                    s.active_pane = s.panes.len() - 1;
                }
            }
            if let Some(k) = add {
                s.panes.push(k);
                s.active_pane = s.panes.len() - 1;
            }
        }
        ui.painter().line_segment(
            [
                pos2(panel.left(), bar.bottom() + 8.0),
                pos2(panel.right(), bar.bottom() + 8.0),
            ],
            Stroke::new(1.0_f32, p.panel_border),
        );
        let body_rect = Rect::from_min_max(pos2(panel.left(), bar.bottom() + 9.0), panel.max);
        let kind = self
            .st
            .session(sid)
            .and_then(|s| s.panes.get(s.active_pane).copied())
            .unwrap_or(PaneKind::Agent);
        let mut child = ui.new_child(
            UiBuilder::new()
                .max_rect(body_rect)
                .layout(Layout::top_down(Align::Min)),
        );
        child.set_clip_rect(body_rect);
        match kind {
            PaneKind::Agent => self.agent_pane(&mut child, p, sid),
            PaneKind::Terminal => self.terminal_pane(&mut child, p, sid),
            PaneKind::Notebook => self.notebook_pane(&mut child, p, sid),
            PaneKind::Browser => self.browser_pane(&mut child, p, sid),
            PaneKind::Files => self.files_pane(&mut child, p, sid),
        }
    }

    fn agent_pane(&mut self, ui: &mut egui::Ui, p: &Palette, sid: u64) {
        let area = ui.max_rect();
        let w = (area.width() - 60.0).min(958.0);
        let left = area.center().x - w / 2.0;
        let comp = Rect::from_min_size(pos2(left, area.bottom() - 124.0 - 18.0), vec2(w, 124.0));
        let empty = self
            .st
            .session(sid)
            .map(|s| s.messages.is_empty())
            .unwrap_or(true);
        if empty {
            let ws = self
                .st
                .session(sid)
                .map(|s| s.workspace.clone())
                .unwrap_or_default();
            Self::logo(ui, pos2(area.center().x, comp.top() - 150.0), p);
            ui.painter().text(
                pos2(area.center().x, comp.top() - 70.0),
                Align2::CENTER_CENTER,
                format!("No que vamos trabalhar em {ws}?"),
                strong(25.0),
                p.text_strong,
            );
        } else {
            let tr = Rect::from_min_max(
                pos2(area.left(), area.top()),
                pos2(area.right(), comp.top() - 8.0),
            );
            let mut child = ui.new_child(UiBuilder::new().max_rect(tr));
            let acts = egui::ScrollArea::vertical()
                .id_salt(("transcript", sid))
                .stick_to_bottom(true)
                .auto_shrink([false, false])
                .show(&mut child, |ui| {
                    let mw = (tr.width() - 60.0).min(860.0);
                    let pad = ((tr.width() - mw) / 2.0).max(0.0);
                    let mut acts = Vec::new();
                    ui.horizontal(|ui| {
                        ui.add_space(pad);
                        ui.vertical(|ui| {
                            ui.set_width(mw);
                            ui.add_space(16.0);
                            acts = self.transcript(ui, p, sid, mw);
                            ui.add_space(20.0);
                        });
                    });
                    acts
                })
                .inner;
            self.apply_acts(sid, acts);
        }
        if let Some(q) = self.queued.get(&sid) {
            if !q.is_empty() {
                ui.painter().text(
                    pos2(comp.left() + 12.0, comp.top() - 12.0),
                    Align2::LEFT_CENTER,
                    format!(
                        "{} mensagem(ns) na fila, vão quando o agente terminar",
                        q.len()
                    ),
                    body(12.5),
                    p.muted,
                );
            }
        }
        self.composer(ui, p, comp, Some(sid), true);
    }

    fn apply_acts(&mut self, sid: u64, acts: Vec<Act>) {
        for a in acts {
            self.dirty = true;
            match a {
                Act::RunCmd(m, c) => self.run_commands(sid, m, Some(c)),
                Act::RunAll(m) => self.run_commands(sid, m, None),
                Act::RejectCmd(m, c) => {
                    if let Some(cmd) = self
                        .st
                        .session_mut(sid)
                        .and_then(|s| s.messages.get_mut(m))
                        .and_then(|mm| mm.commands.get_mut(c))
                    {
                        cmd.status = CmdStatus::Rejected;
                    }
                    self.check_continue(sid, m);
                }
                Act::Copy(t) => {
                    self.ctx.copy_text(t);
                    self.notify("Copiado");
                }
                Act::Save(t) => {
                    let title = self
                        .st
                        .session(sid)
                        .map(|s| s.title.clone())
                        .unwrap_or_default();
                    self.st.saved.push(SavedItem {
                        text: t,
                        session: sid,
                        session_title: title,
                    });
                    self.notify("Salvos");
                }
                Act::Retry => {
                    if let Some(s) = self.st.session_mut(sid) {
                        while matches!(s.messages.last(), Some(m) if m.role != Role::User) {
                            s.messages.pop();
                        }
                    }
                    self.start_llm(sid, None);
                }
            }
        }
    }

    fn transcript(&self, ui: &mut egui::Ui, p: &Palette, sid: u64, width: f32) -> Vec<Act> {
        let mut acts = Vec::new();
        let Some(s) = self.st.session(sid) else {
            return acts;
        };
        let streaming = self.streams.contains_key(&sid);
        let n = s.messages.len();
        for (mi, m) in s.messages.iter().enumerate() {
            match m.role {
                Role::User => {
                    let max_w = width * 0.78;
                    let galley = ui.painter().layout(
                        m.content.clone(),
                        body(15.5),
                        p.text_strong,
                        max_w - 28.0,
                    );
                    let size = galley.size() + vec2(28.0, 20.0);
                    let (row, resp) = ui.allocate_exact_size(vec2(width, size.y), Sense::hover());
                    let r = Rect::from_min_size(pos2(row.right() - size.x, row.top()), size);
                    ui.painter()
                        .rect_filled(r, CornerRadius::same(14), p.raised);
                    ui.painter()
                        .galley(r.min + vec2(14.0, 10.0), galley, p.text_strong);
                    if resp.hovered() {
                        let cr = Rect::from_center_size(
                            pos2(r.left() - 18.0, r.top() + 14.0),
                            vec2(24.0, 24.0),
                        );
                        if ui
                            .put(cr, |ui: &mut egui::Ui| {
                                icon_button(ui, ic::COPY, 24.0, 11.0, p.muted, p.hover)
                            })
                            .clicked()
                        {
                            acts.push(Act::Copy(m.content.clone()));
                        }
                    }
                    ui.add_space(14.0);
                }
                Role::Assistant => {
                    let (icon, col) = Self::mode_style(m.mode, p);
                    ui.horizontal(|ui| {
                        ui.label(
                            egui::RichText::new(icon.to_string())
                                .font(icon_font(12.0))
                                .color(col),
                        );
                        ui.label(
                            egui::RichText::new(format!("{} · {}", m.mode.label(), m.model))
                                .color(p.muted)
                                .size(12.5),
                        );
                    });
                    if m.error {
                        ui.label(egui::RichText::new(&m.content).color(p.danger));
                        if mi == n - 1 && !streaming && ui.button("Tentar de novo").clicked() {
                            acts.push(Act::Retry);
                        }
                    } else {
                        let last_live = streaming && mi == n - 1;
                        if !m.thinking.trim().is_empty() {
                            let thinking_now = last_live && m.content.is_empty();
                            let head = if thinking_now {
                                "Pensando…"
                            } else {
                                "Pensou antes de responder"
                            };
                            egui::CollapsingHeader::new(
                                egui::RichText::new(head).color(p.text3).size(13.0),
                            )
                            .id_salt(("think", sid, mi))
                            .default_open(false)
                            .show(ui, |ui| {
                                egui::Frame::new()
                                    .fill(p.code_bg)
                                    .corner_radius(CornerRadius::same(10))
                                    .inner_margin(Margin::same(12))
                                    .show(ui, |ui| {
                                        ui.set_width(width - 30.0);
                                        ui.add(
                                            egui::Label::new(
                                                egui::RichText::new(m.thinking.trim())
                                                    .color(p.muted)
                                                    .size(13.5),
                                            )
                                            .wrap()
                                            .selectable(true),
                                        );
                                    });
                            });
                        }
                        self.markdown(ui, p, &m.content, mi, &m.commands, &mut acts);
                        if last_live {
                            if let Some((label, done, total)) = self.live.get(&sid) {
                                ui.add_space(4.0);
                                let pct = if *total > 0 {
                                    format!("  {}%", done * 100 / total)
                                } else {
                                    String::new()
                                };
                                ui.label(
                                    egui::RichText::new(format!("{label}{pct}"))
                                        .color(p.muted)
                                        .size(13.0),
                                );
                                ui.scope(|ui| {
                                    ui.set_max_width(360.0);
                                    theme::progress(
                                        ui,
                                        p,
                                        if *total > 0 {
                                            *done as f32 / *total as f32
                                        } else {
                                            -1.0
                                        },
                                        6.0,
                                    );
                                });
                            } else if m.content.is_empty() && m.thinking.is_empty() {
                                ui.horizontal(|ui| {
                                    ui.spinner();
                                    ui.label(
                                        egui::RichText::new("Pensando…").color(p.muted).size(13.0),
                                    );
                                });
                            } else {
                                ui.horizontal(|ui| {
                                    ui.spinner();
                                    ui.label(
                                        egui::RichText::new("Escrevendo…")
                                            .color(p.muted)
                                            .size(13.0),
                                    );
                                });
                            }
                        }
                        let waiting = m
                            .commands
                            .iter()
                            .filter(|c| c.status == CmdStatus::Waiting)
                            .count();
                        if waiting > 1
                            && ui
                                .add(
                                    egui::Button::new(
                                        egui::RichText::new(format!("Rodar os {waiting} comandos"))
                                            .color(p.accent_text),
                                    )
                                    .fill(p.accent),
                                )
                                .clicked()
                        {
                            acts.push(Act::RunAll(mi));
                        }
                        if !(streaming && mi == n - 1) {
                            ui.horizontal(|ui| {
                                if icon_button(ui, ic::COPY, 24.0, 11.0, p.muted, p.hover)
                                    .on_hover_text("Copiar")
                                    .clicked()
                                {
                                    acts.push(Act::Copy(m.content.clone()));
                                }
                                if icon_button(ui, ic::BOOKMARK, 24.0, 11.0, p.muted, p.hover)
                                    .on_hover_text("Salvar esta resposta")
                                    .clicked()
                                {
                                    acts.push(Act::Save(m.content.clone()));
                                }
                                if !m.stats.is_empty() {
                                    ui.add_space(6.0);
                                    ui.label(
                                        egui::RichText::new(&m.stats).color(p.text3).size(12.0),
                                    );
                                }
                            });
                        }
                    }
                    ui.add_space(14.0);
                }
                Role::Tool => {
                    egui::CollapsingHeader::new(
                        egui::RichText::new("Resultado dos comandos enviado ao agente")
                            .color(p.muted)
                            .size(13.0),
                    )
                    .id_salt(("tool", sid, mi))
                    .show(ui, |ui| {
                        egui::Frame::new()
                            .fill(p.code_bg)
                            .corner_radius(CornerRadius::same(8))
                            .inner_margin(Margin::same(10))
                            .show(ui, |ui| {
                                ui.set_width(width - 30.0);
                                ui.label(
                                    egui::RichText::new(tools::clip(&m.content, 6000))
                                        .font(mono(12.5))
                                        .color(p.text),
                                );
                            });
                    });
                    ui.add_space(10.0);
                }
                Role::Note => {
                    ui.vertical_centered(|ui| {
                        ui.label(
                            egui::RichText::new(&m.content)
                                .color(if m.error { p.danger } else { p.muted })
                                .size(13.5),
                        );
                    });
                    ui.add_space(10.0);
                }
            }
        }
        acts
    }

    fn markdown(
        &self,
        ui: &mut egui::Ui,
        p: &Palette,
        text: &str,
        mi: usize,
        cmds: &[Command],
        acts: &mut Vec<Act>,
    ) {
        let mut lines = text.lines().peekable();
        let mut next_cmd = 0;
        let mut para = String::new();
        let flush = |ui: &mut egui::Ui, para: &mut String| {
            if !para.trim().is_empty() {
                let text = unbox(&para.trim_end().replace("**", ""));
                ui.add(
                    egui::Label::new(egui::RichText::new(text).color(p.text).size(15.5))
                        .wrap()
                        .selectable(true),
                );
                ui.add_space(4.0);
            }
            para.clear();
        };
        while let Some(line) = lines.next() {
            let t = line.trim_start();
            if let Some(fence) = t.strip_prefix("```") {
                flush(ui, &mut para);
                let mut body = Vec::new();
                for l in lines.by_ref() {
                    if l.trim_start().starts_with("```") {
                        break;
                    }
                    body.push(l);
                }
                let block = crate::model::tool_block(fence, &body);
                let mut lang = fence.trim().to_lowercase();
                let mut code = body.join("\n");
                let mut file_path = String::new();
                if let Some((kind, text)) = &block {
                    lang = kind.clone();
                    if kind == "arquivo" || kind == "mcp" {
                        let (path, content) = text.split_once('\n').unwrap_or((text, ""));
                        file_path = path.to_string();
                        code = content.to_string();
                    } else if kind == "skill" {
                        file_path = text.clone();
                    }
                }
                // liga o bloco ao comando extraido (na mesma ordem, mesmo tipo e texto)
                let ci = next_cmd;
                let cmd = cmds.get(ci).filter(|c| {
                    block
                        .as_ref()
                        .map(|(k, t)| &c.kind == k && &c.cmd == t)
                        .unwrap_or(false)
                });
                if cmd.is_some() {
                    next_cmd += 1;
                }
                let is_run = cmd.is_some();
                egui::Frame::new()
                    .fill(p.code_bg)
                    .stroke(Stroke::new(1.0_f32, p.panel_border))
                    .corner_radius(CornerRadius::same(10))
                    .inner_margin(Margin::same(10))
                    .show(ui, |ui| {
                        ui.set_width(ui.available_width());
                        ui.horizontal(|ui| {
                            let label = match (is_run, lang.as_str()) {
                                (true, "web") => "Abrir página".to_string(),
                                (true, "busca") => "Pesquisar na web".to_string(),
                                (true, "arquivo") => format!("Criar arquivo · {file_path}"),
                                (true, "mcp") => format!("Ferramenta MCP · {file_path}"),
                                (true, "skill") => format!("Ler a skill · {file_path}"),
                                (true, _) => "Comando".to_string(),
                                (false, "") => "código".into(),
                                _ => lang.clone(),
                            };
                            ui.label(egui::RichText::new(label).color(p.muted).size(12.0));
                            ui.with_layout(Layout::right_to_left(Align::Center), |ui| {
                                if icon_button(ui, ic::COPY, 22.0, 10.0, p.muted, p.hover)
                                    .on_hover_text("Copiar")
                                    .clicked()
                                {
                                    acts.push(Act::Copy(code.clone()));
                                }
                            });
                        });
                        ui.add(
                            egui::Label::new(
                                egui::RichText::new(&code)
                                    .font(mono(13.0))
                                    .color(p.text_strong),
                            )
                            .wrap()
                            .selectable(true),
                        );
                        if let Some(c) = cmd {
                            ui.add_space(4.0);
                            match &c.status {
                                CmdStatus::Waiting => {
                                    ui.horizontal(|ui| {
                                        if ui
                                            .add(
                                                egui::Button::new(
                                                    egui::RichText::new(if c.kind == "mcp" {
                                                        "Usar"
                                                    } else {
                                                        "Rodar"
                                                    })
                                                    .color(p.accent_text),
                                                )
                                                .fill(p.accent),
                                            )
                                            .clicked()
                                        {
                                            acts.push(Act::RunCmd(mi, ci));
                                        }
                                        if ui.button("Recusar").clicked() {
                                            acts.push(Act::RejectCmd(mi, ci));
                                        }
                                        ui.label(
                                            egui::RichText::new("Esperando você aprovar")
                                                .color(p.muted)
                                                .size(12.5),
                                        );
                                    });
                                }
                                CmdStatus::Running => {
                                    ui.horizontal(|ui| {
                                        ui.spinner();
                                        ui.label(
                                            egui::RichText::new("Rodando…")
                                                .color(p.muted)
                                                .size(12.5),
                                        );
                                    });
                                }
                                CmdStatus::Done(out) => {
                                    egui::CollapsingHeader::new(
                                        egui::RichText::new("Saída").color(p.ok).size(12.5),
                                    )
                                    .id_salt(("out", mi, ci))
                                    .show(ui, |ui| {
                                        ui.add(
                                            egui::Label::new(
                                                egui::RichText::new(if out.is_empty() {
                                                    "(sem saída)"
                                                } else {
                                                    out
                                                })
                                                .font(mono(12.0))
                                                .color(p.text),
                                            )
                                            .wrap()
                                            .selectable(true),
                                        );
                                    });
                                }
                                CmdStatus::Rejected => {
                                    ui.label(
                                        egui::RichText::new("Não rodou").color(p.muted).size(12.5),
                                    );
                                }
                            }
                        }
                    });
                ui.add_space(6.0);
                continue;
            }
            if let Some(h) = t
                .strip_prefix("### ")
                .or_else(|| t.strip_prefix("## "))
                .or_else(|| t.strip_prefix("# "))
            {
                flush(ui, &mut para);
                let size = if t.starts_with("# ") {
                    20.0
                } else if t.starts_with("## ") {
                    18.0
                } else {
                    16.5
                };
                ui.label(
                    egui::RichText::new(h.replace("**", ""))
                        .font(strong(size))
                        .color(p.text_strong),
                );
                ui.add_space(2.0);
                continue;
            }
            if let Some(b) = t.strip_prefix("- ").or_else(|| t.strip_prefix("* ")) {
                para.push_str(&format!(
                    "{}•  {}\n",
                    " ".repeat((line.len() - t.len()).min(8)),
                    b
                ));
                continue;
            }
            if t.is_empty() {
                flush(ui, &mut para);
                continue;
            }
            para.push_str(line);
            para.push('\n');
        }
        flush(ui, &mut para);
    }

    fn screenshot(&mut self, ctx: &egui::Context) {
        let Some(path) = self.shot.clone() else {
            return;
        };
        self.frames += 1;
        ctx.request_repaint();
        let now = ctx.input(|i| i.time);
        let busy = self.pending_send.is_some()
            || self.pending_run.is_some()
            || !self.running_cells.is_empty()
            || self.terms.values().any(|t| t.running)
            || !self.streams.is_empty()
            || self
                .st
                .sessions
                .iter()
                .any(|s| self.has_open_commands(s.id));
        let connecting = self
            .mcp_status
            .values()
            .any(|s| matches!(s, McpState::Connecting | McpState::LoggingIn))
            || self.upd == UpdState::Checking;
        let waiting = (self.catalog.is_empty() && self.engine.error.is_empty() && now < 20.0)
            || (connecting && now < 90.0)
            || (busy && now < 600.0);
        if self.frames >= 120 && !waiting && !self.shot_requested {
            self.shot_requested = true;
            ctx.send_viewport_cmd(egui::ViewportCommand::Screenshot(egui::UserData::default()));
        }
        let shots: Vec<Arc<egui::ColorImage>> = ctx.input(|i| {
            i.raw
                .events
                .iter()
                .filter_map(|e| {
                    if let egui::Event::Screenshot { image, .. } = e {
                        Some(image.clone())
                    } else {
                        None
                    }
                })
                .collect()
        });
        if let Some(img) = shots.into_iter().next() {
            let [w, h] = img.size;
            let mut buf = Vec::with_capacity(w * h * 4);
            for px in &img.pixels {
                let [r, g, b, _] = px.to_array();
                buf.extend_from_slice(&[r, g, b, 255]);
            }
            if let Some(dir) = path.parent() {
                let _ = std::fs::create_dir_all(dir);
            }
            if let Some(im) = image::RgbaImage::from_raw(w as u32, h as u32, buf) {
                let _ = im.save(&path);
            }
            // junto da foto vai a conversa, para os testes conferirem cada passo
            if let Ok(t) = serde_json::to_string_pretty(&self.st.sessions) {
                let _ = std::fs::write(path.with_extension("json"), t);
            }
            ctx.send_viewport_cmd(egui::ViewportCommand::Close);
        }
        if now > 620.0 {
            ctx.send_viewport_cmd(egui::ViewportCommand::Close);
        }
    }
}

impl eframe::App for App {
    fn update(&mut self, ctx: &egui::Context, _frame: &mut eframe::Frame) {
        self.poll();
        if self.engine.ready && !self.catalog.is_empty() {
            if let Some(t) = self.pending_send.take() {
                let sid = self.new_session(PaneKind::Agent);
                self.send_prompt(sid, t);
            }
        }
        if self.frames > 10 {
            if let View::Session(sid) = self.view {
                if let Some(cmd) = self.pending_run.take() {
                    let pane = self
                        .st
                        .session(sid)
                        .and_then(|s| s.panes.get(s.active_pane).copied());
                    match pane {
                        Some(PaneKind::Terminal) => self.term_exec(sid, cmd),
                        Some(PaneKind::Notebook) => self.run_all_cells(sid),
                        _ => {}
                    }
                }
            } else {
                self.pending_run = None;
            }
        }
        let now = ctx.input(|i| i.time);
        if self.shot.is_none()
            && self.st.auto_update
            && update::possible()
            && now - self.last_upd_check > UPDATE_EVERY
        {
            self.check_update(false);
        }
        // acorda a janela para conferir mesmo sem ninguem mexer nela
        if self.shot.is_none() && self.st.auto_update && update::possible() {
            let left = (UPDATE_EVERY - (now - self.last_upd_check)).max(1.0);
            ctx.request_repaint_after(std::time::Duration::from_secs_f64(left));
        }
        if !self.touched
            && ctx.input(|i| {
                i.events.iter().any(|e| {
                    matches!(
                        e,
                        egui::Event::Key { pressed: true, .. }
                            | egui::Event::Text(_)
                            | egui::Event::PointerButton { pressed: true, .. }
                    )
                })
            })
        {
            self.touched = true;
        }
        self.shortcuts(ctx);
        if ctx.input(|i| !i.events.is_empty()) {
            self.dirty = true;
        }
        let p = self.pal();
        self.title_bar(ctx, &p);
        self.chatgpt_welcome_ui(ctx, &p);
        let show_side = self.sidebar_visible();
        if show_side {
            egui::SidePanel::left("side")
                .exact_width(330.0)
                .resizable(false)
                .show_separator_line(false)
                .frame(egui::Frame::new().fill(p.window))
                .show(ctx, |ui| self.sidebar(ui, &p));
        }
        let left = if show_side { 0 } else { 10 };
        egui::CentralPanel::default()
            .frame(egui::Frame::new().fill(p.window).inner_margin(Margin {
                left,
                right: 2,
                top: 0,
                bottom: 10,
            }))
            .show(ctx, |ui| {
                let rect = ui.max_rect();
                ui.painter().rect(
                    rect,
                    CornerRadius::same(12),
                    p.panel,
                    Stroke::new(1.0_f32, p.panel_border),
                    StrokeKind::Inside,
                );
                let inner = rect.shrink(1.0);
                let mut child = ui.new_child(
                    UiBuilder::new()
                        .max_rect(inner)
                        .layout(Layout::top_down(Align::Min)),
                );
                child.set_clip_rect(inner);
                match self.view {
                    View::Launcher => self.launcher(&mut child, &p),
                    View::Session(id) => self.session_page(&mut child, &p, id),
                    View::Search => self.search_page(&mut child, &p),
                    View::Saved => self.saved_page(&mut child, &p),
                    View::Train => self.train_page(&mut child, &p),
                    View::Settings => self.settings_page(&mut child, &p),
                }
            });
        if let Some((t, until)) = self.toast.clone() {
            let now = ctx.input(|i| i.time);
            if now > until {
                self.toast = None;
            } else {
                egui::Area::new(Id::new("toast"))
                    .anchor(Align2::CENTER_BOTTOM, vec2(0.0, -40.0))
                    .order(egui::Order::Tooltip)
                    .show(ctx, |ui| {
                        egui::Frame::new()
                            .fill(p.raised)
                            .stroke(Stroke::new(1.0_f32, p.faint))
                            .corner_radius(CornerRadius::same(10))
                            .inner_margin(Margin::symmetric(16, 10))
                            .show(ui, |ui| {
                                ui.label(egui::RichText::new(t).color(p.text_strong));
                            });
                    });
                ctx.request_repaint_after(std::time::Duration::from_millis(200));
            }
        }
        if !self.streams.is_empty() || !self.running_cells.is_empty() || !self.live.is_empty() {
            ctx.request_repaint_after(std::time::Duration::from_millis(100));
        }
        self.screenshot(ctx);
        let now = ctx.input(|i| i.time);
        if self.dirty && now - self.last_save > 3.0 && self.shot.is_none() {
            self.st.save();
            self.dirty = false;
            self.last_save = now;
        }
    }

    fn on_exit(&mut self, _gl: Option<&eframe::glow::Context>) {
        if self.shot.is_none() {
            self.st.save();
        }
        // desliga os servidores MCP que o app abriu
        let all: Vec<Arc<mcp::Client>> = self
            .mcp
            .lock()
            .map(|mut r| r.drain().map(|(_, c)| c).collect())
            .unwrap_or_default();
        drop(all);
    }
}
