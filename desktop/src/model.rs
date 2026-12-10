//! Tudo o que o app guarda entre um uso e outro, num JSON na pasta de dados do usuario.
use serde::{Deserialize, Serialize};
use std::path::PathBuf;

/// De onde vem a IA. Hoje so existe o motor do Open-LLMs neste PC.
#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Provider {
    pub id: String,
    pub name: String,
    #[serde(default)]
    pub base_url: String,
    #[serde(default)]
    pub models: Vec<String>,
    #[serde(default = "yes")]
    pub enabled: bool,
}

fn yes() -> bool {
    true
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum AgentMode {
    #[default]
    Code,
    Plan,
    Ask,
    Debug,
}

impl AgentMode {
    pub const ALL: [AgentMode; 4] = [
        AgentMode::Code,
        AgentMode::Plan,
        AgentMode::Ask,
        AgentMode::Debug,
    ];
    pub fn label(self) -> &'static str {
        match self {
            AgentMode::Code => "Código",
            AgentMode::Plan => "Planejar",
            AgentMode::Ask => "Perguntar",
            AgentMode::Debug => "Depurar",
        }
    }
    pub fn next(self) -> AgentMode {
        match self {
            AgentMode::Code => AgentMode::Plan,
            AgentMode::Plan => AgentMode::Ask,
            AgentMode::Ask => AgentMode::Debug,
            AgentMode::Debug => AgentMode::Code,
        }
    }
    pub fn runs_commands(self) -> bool {
        matches!(self, AgentMode::Code | AgentMode::Debug)
    }
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum Approval {
    #[default]
    Manual,
    Auto,
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug)]
pub enum Role {
    User,
    Assistant,
    Tool,
    Note,
}

#[derive(Serialize, Deserialize, Clone, PartialEq, Debug)]
pub enum CmdStatus {
    Waiting,
    Running,
    Done(String),
    Rejected,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Command {
    pub cmd: String,
    pub status: CmdStatus,
    /// "run" (comando de terminal), "web" (abrir uma pagina) ou "busca" (pesquisar na web).
    #[serde(default = "run_kind")]
    pub kind: String,
}

fn run_kind() -> String {
    "run".into()
}

/// Os blocos que o agente usa para agir.
/// Sobe quando os textos padrao do agente mudam.
pub const PROMPTS_VERSION: u32 = 2;

pub const TOOL_BLOCKS: [&str; 6] = ["run", "arquivo", "web", "busca", "mcp", "skill"];

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Message {
    pub role: Role,
    pub content: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub mode: AgentMode,
    #[serde(default)]
    pub commands: Vec<Command>,
    #[serde(default)]
    pub followed_up: bool,
    #[serde(default)]
    pub error: bool,
    /// Text sent to the model but not shown (mentioned files and attachments).
    #[serde(default)]
    pub context: String,
    /// O raciocinio da IA antes da resposta (mostrado fechado).
    #[serde(default)]
    pub thinking: String,
    /// Numeros do fim da resposta, como "12,4 tokens/s".
    #[serde(default)]
    pub stats: String,
}

impl Message {
    pub fn new(role: Role, content: impl Into<String>) -> Self {
        Message {
            role,
            content: content.into(),
            model: String::new(),
            mode: AgentMode::Code,
            commands: Vec::new(),
            followed_up: false,
            error: false,
            context: String::new(),
            thinking: String::new(),
            stats: String::new(),
        }
    }
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug)]
pub enum PaneKind {
    Agent,
    Terminal,
    Notebook,
    Browser,
    Files,
}

impl PaneKind {
    pub fn label(self) -> &'static str {
        match self {
            PaneKind::Agent => "Agente",
            PaneKind::Terminal => "Terminal",
            PaneKind::Notebook => "Caderno",
            PaneKind::Browser => "Navegador",
            PaneKind::Files => "Arquivos",
        }
    }
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Cell {
    pub id: u64,
    pub markdown: bool,
    pub source: String,
    #[serde(default)]
    pub output: String,
    #[serde(default)]
    pub count: Option<u32>,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Session {
    pub id: u64,
    pub title: String,
    pub created: String,
    pub workspace: String,
    pub messages: Vec<Message>,
    #[serde(default)]
    pub panes: Vec<PaneKind>,
    #[serde(default)]
    pub active_pane: usize,
    #[serde(default)]
    pub archived: bool,
    #[serde(default)]
    pub bookmarked: bool,
    #[serde(default)]
    pub context_start: usize,
    #[serde(default)]
    pub cells: Vec<Cell>,
    #[serde(default)]
    pub browser_url: String,
    #[serde(default)]
    pub updated: i64,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Workspace {
    pub name: String,
    pub path: String,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct SavedItem {
    pub text: String,
    pub session: u64,
    pub session_title: String,
}

/// Qual motor o Open-LLMs usa para rodar as IAs deste PC.
#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum Motor {
    /// O motor proprio quando a IA tem suporte; senao o llama.cpp.
    #[default]
    Auto,
    LlamaCpp,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Prompts {
    pub code: String,
    pub plan: String,
    pub ask: String,
    pub debug: String,
    pub max_steps: u32,
}

impl Default for Prompts {
    fn default() -> Self {
        let web = "Você também tem acesso à internet.\n\nPara pesquisar, escreva o que procurar num bloco de código cuja linguagem é `busca`, exatamente assim:\n```busca\npreço do dólar hoje\n```\n\nPara ler uma página, escreva o endereço num bloco de código cuja linguagem é `web`, exatamente assim:\n```web\nhttps://example.com\n```\n\nSempre com as três crases antes e depois. O app te devolve os resultados ou o texto da página; espere por eles antes de responder.";
        let tools = format!("Você trabalha na pasta do usuário com duas ferramentas.\n\nPara criar ou reescrever um arquivo, escreva o conteúdo inteiro num bloco cuja linguagem é `arquivo` seguida do caminho, exatamente assim:\n```arquivo ola.py\nprint(\"olá\")\n```\n\nPara rodar um comando de terminal, escreva o comando sozinho num bloco cuja linguagem é `run`, por exemplo:\n```run\npython ola.py\n```\n\nUse as ferramentas em vez de só mostrar o código: só o que estiver nesses blocos acontece de verdade. O app mostra cada passo ao usuário, faz se ele aprovar e te devolve o resultado. Faça um passo de cada vez e espere a saída antes de seguir. Quando terminar a tarefa, responda sem blocos `run` nem `arquivo`. {web}");
        Prompts {
            code: format!("Você é o Open-LLMs, um agente de programação cuidadoso trabalhando na pasta do usuário. Escreva, altere e rode código para concluir a tarefa. Responda em português do Brasil. {tools}"),
            plan: format!("Você é o Open-LLMs no modo Planejar. Estude o pedido e proponha um plano claro e numerado dos passos que faria. Não rode comandos nem altere arquivos; termine com o plano. Responda em português do Brasil. {web}"),
            ask: format!("Você é o Open-LLMs no modo Perguntar. Responda as perguntas do usuário de forma clara e direta. Não rode comandos nem altere arquivos. Responda em português do Brasil. {web}"),
            debug: format!("Você é o Open-LLMs no modo Depurar. Ache a causa do problema do usuário levantando hipóteses e conferindo com comandos pequenos; depois proponha ou faça a correção. Responda em português do Brasil. {tools}"),
            max_steps: 10,
        }
    }
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum ThemeChoice {
    #[default]
    Dark,
    Light,
}

#[derive(Serialize, Deserialize, Clone, Copy, PartialEq, Eq, Debug, Default)]
pub enum SendKey {
    #[default]
    Enter,
    CtrlEnter,
}

#[derive(Serialize, Deserialize, Clone, Debug)]
#[serde(default)] // campo que faltar (arquivo de versao antiga) vem do padrao
pub struct State {
    pub providers: Vec<Provider>,
    pub model_provider: String,
    pub model: String,
    #[serde(default)]
    pub favourites: Vec<String>,
    pub mode: AgentMode,
    pub approval: Approval,
    pub workspaces: Vec<Workspace>,
    pub current_workspace: usize,
    pub sessions: Vec<Session>,
    #[serde(default)]
    pub saved: Vec<SavedItem>,
    pub next_id: u64,
    #[serde(default)]
    pub motor: Motor,
    #[serde(default)]
    pub prompts: Prompts,
    /// versao dos textos padrao do agente; abaixo de PROMPTS_VERSION, troca pelos novos
    #[serde(default)]
    pub prompts_version: u32,
    #[serde(default)]
    pub theme: ThemeChoice,
    #[serde(default = "one")]
    pub zoom: f32,
    #[serde(default)]
    pub send_key: SendKey,
    pub user_name: String,
    #[serde(default)]
    pub user_email: String,
    #[serde(default)]
    pub notify_sound: bool,
    #[serde(default = "seven")]
    pub archive_after_days: u32,
    #[serde(default)]
    pub archive_inactive: bool,
    /// Servidores MCP que a pessoa pos (os de plugins vem dos plugins).
    pub mcp_servers: Vec<crate::mcp::ServerCfg>,
    /// Skills e plugins desligados (pelo nome).
    pub skills_off: Vec<String>,
    pub plugins_off: Vec<String>,
    /// Baixar e instalar as versoes novas sozinho.
    pub auto_update: bool,
    /// A IA guarda sozinha na memoria o que a pessoa conta de si.
    pub memory_auto: bool,
}

fn one() -> f32 {
    1.0
}
fn seven() -> u32 {
    7
}

pub fn default_providers() -> Vec<Provider> {
    vec![Provider {
        id: crate::engine::PROVIDER.into(),
        name: "Open-LLMs (neste PC)".into(),
        base_url: String::new(),
        models: Vec::new(),
        enabled: true,
    }]
}

impl Default for State {
    fn default() -> Self {
        let docs = dirs::document_dir()
            .or_else(dirs::home_dir)
            .unwrap_or_else(|| PathBuf::from("."));
        let name = docs
            .file_name()
            .map(|n| n.to_string_lossy().to_string())
            .unwrap_or_else(|| "Workspace".into());
        State {
            providers: default_providers(),
            model_provider: crate::engine::PROVIDER.into(),
            model: String::new(),
            favourites: Vec::new(),
            mode: AgentMode::Code,
            approval: Approval::Manual,
            workspaces: vec![Workspace {
                name,
                path: docs.display().to_string(),
            }],
            current_workspace: 0,
            sessions: Vec::new(),
            saved: Vec::new(),
            next_id: 1,
            motor: Motor::Auto,
            prompts: Prompts::default(),
            prompts_version: PROMPTS_VERSION,
            theme: ThemeChoice::Dark,
            zoom: 1.0,
            send_key: SendKey::Enter,
            user_name: std::env::var("USERNAME")
                .or_else(|_| std::env::var("USER"))
                .unwrap_or_else(|_| "Você".into()),
            user_email: String::new(),
            notify_sound: false,
            archive_after_days: 7,
            archive_inactive: false,
            mcp_servers: Vec::new(),
            skills_off: Vec::new(),
            plugins_off: Vec::new(),
            auto_update: true,
            memory_auto: true,
        }
    }
}

/// Pasta dos dados do app. OPEN_LLMS_APP_DATA troca a pasta (os testes usam
/// uma pasta deles, sem tocar nos dados de verdade).
pub fn data_dir() -> PathBuf {
    if let Some(d) = std::env::var_os("OPEN_LLMS_APP_DATA").filter(|d| !d.is_empty()) {
        return PathBuf::from(d);
    }
    // nos testes, nunca a pasta de verdade da pessoa (mesmo se um teste
    // apagar a variavel enquanto outro roda)
    if cfg!(test) {
        return std::env::temp_dir().join(format!("open-llms-testes-{}", std::process::id()));
    }
    dirs::data_dir()
        .unwrap_or_else(|| PathBuf::from("."))
        .join("Open-LLMs")
}

fn state_path() -> PathBuf {
    data_dir().join("state.json")
}

impl State {
    pub fn load() -> State {
        let path = state_path();
        let mut s: State = match std::fs::read_to_string(&path) {
            Ok(t) => match serde_json::from_str(&t) {
                Ok(s) => s,
                Err(_) => {
                    // arquivo estragado: guarda uma copia antes de comecar do zero,
                    // para nunca perder as sessoes sem aviso
                    let bak = path.with_extension(format!(
                        "json.estragado-{}",
                        chrono::Local::now().format("%Y%m%d-%H%M%S")
                    ));
                    let _ = std::fs::copy(&path, bak);
                    State::default()
                }
            },
            Err(_) => State::default(),
        };
        if s.prompts_version < PROMPTS_VERSION {
            s.prompts = Prompts::default();
            s.prompts_version = PROMPTS_VERSION;
        }
        if s.workspaces.is_empty() {
            s.workspaces = State::default().workspaces;
        }
        if s.current_workspace >= s.workspaces.len() {
            s.current_workspace = 0;
        }
        if s.only_engine() {
            // os logins guardados das contas de IA que sairam do app
            for f in [
                "chatgpt-acesso.json",
                "chatgpt-pc.json",
                "huggingface-acesso.json",
            ] {
                let _ = std::fs::remove_file(data_dir().join(f));
            }
        }
        s
    }

    /// So o motor do Open-LLMs: as contas de IA da internet sairam do app,
    /// junto com as chaves delas. Diz se havia contas para tirar.
    fn only_engine(&mut self) -> bool {
        let had = self.providers.len() != 1 || self.providers[0].id != crate::engine::PROVIDER;
        if had {
            self.providers = default_providers();
        }
        self.providers[0].enabled = true;
        let engine_fav = format!("{}/", crate::engine::PROVIDER);
        self.favourites.retain(|f| f.starts_with(&engine_fav));
        if self.model_provider != crate::engine::PROVIDER {
            self.model_provider = crate::engine::PROVIDER.into();
            self.model.clear();
        }
        had
    }

    pub fn save(&self) {
        let dir = data_dir();
        let _ = std::fs::create_dir_all(&dir);
        if let Ok(t) = serde_json::to_string_pretty(self) {
            let tmp = dir.join("state.json.tmp");
            if std::fs::write(&tmp, t).is_ok() {
                let _ = std::fs::rename(&tmp, state_path());
            }
        }
    }

    pub fn provider(&self, id: &str) -> Option<&Provider> {
        self.providers.iter().find(|p| p.id == id)
    }

    pub fn workspace(&self) -> &Workspace {
        &self.workspaces[self.current_workspace.min(self.workspaces.len() - 1)]
    }

    pub fn workspace_path(&self, name: &str) -> PathBuf {
        self.workspaces
            .iter()
            .find(|w| w.name == name)
            .map(|w| PathBuf::from(&w.path))
            .unwrap_or_else(|| PathBuf::from(&self.workspace().path))
    }

    pub fn session(&self, id: u64) -> Option<&Session> {
        self.sessions.iter().find(|s| s.id == id)
    }
    pub fn session_mut(&mut self, id: u64) -> Option<&mut Session> {
        self.sessions.iter_mut().find(|s| s.id == id)
    }
}

/// Finds ```run blocks in a reply: the commands the agent wants to run.
/// Um bloco de codigo que e ferramenta do agente: (tipo, conteudo).
/// `arquivo` leva o caminho na linha da abertura (```arquivo pasta/nome.py)
/// ou na primeira linha; o conteudo guardado e "caminho\nconteudo".
pub fn tool_block(fence: &str, body: &[&str]) -> Option<(String, String)> {
    let fence = fence.trim();
    let (lang, rest) = match fence.find(char::is_whitespace) {
        Some(i) => (&fence[..i], fence[i..].trim()),
        None => (fence, ""),
    };
    let lang = lang.to_lowercase();
    if lang == "skill" {
        let name = if rest.is_empty() {
            body.join(" ").trim().to_string()
        } else {
            rest.to_string()
        };
        let name = name.trim_matches(['`', '"', '\'', ' ', '/']).to_string();
        return (!name.is_empty() && !name.contains('\n')).then_some((lang, name));
    }
    if lang == "mcp" {
        // ```mcp servidor/ferramenta  e os argumentos em JSON embaixo
        let mut body: Vec<&str> = body.to_vec();
        let mut head = rest.to_string();
        if head.is_empty() {
            while body.first().map(|l| l.trim().is_empty()).unwrap_or(false) {
                body.remove(0);
            }
            if body
                .first()
                .map(|l| l.contains('/') && !l.trim_start().starts_with('{'))
                != Some(true)
            {
                return None;
            }
            head = body.remove(0).trim().to_string();
        }
        let head = head.trim_matches(['`', '"', '\'', ' ']).to_string();
        if !head.contains('/') {
            return None;
        }
        return Some((lang, format!("{head}\n{}", body.join("\n").trim())));
    }
    // IAs pequenas as vezes abrem um bloco comum (``` ou ```python) e poem
    // "arquivo nome.py" na primeira linha: vale como bloco de arquivo
    if lang != "arquivo" && !TOOL_BLOCKS.contains(&lang.as_str()) {
        let first = body.iter().position(|l| !l.trim().is_empty())?;
        let line = body[first].trim();
        let path = line
            .strip_prefix("arquivo:")
            .or_else(|| line.strip_prefix("arquivo "))
            .map(|p| p.trim().trim_matches(['`', '"', '\'']))?;
        if path.is_empty() || path.contains(char::is_whitespace) {
            return None;
        }
        return tool_block(&format!("arquivo {path}"), &body[first + 1..]);
    }
    if lang == "arquivo" {
        let mut body: Vec<&str> = body.to_vec();
        let mut path = rest.to_string();
        if path.is_empty() {
            while body.first().map(|l| l.trim().is_empty()).unwrap_or(false) {
                body.remove(0);
            }
            if body.is_empty() {
                return None;
            }
            path = body.remove(0).trim().to_string();
        }
        let path = path
            .trim_start_matches("caminho:")
            .trim()
            .trim_matches(['`', '"', '\'', ' '])
            .to_string();
        if path.is_empty() {
            return None;
        }
        let content = body.join("\n").trim_end().to_string();
        return Some((lang, format!("{path}\n{content}")));
    }
    if TOOL_BLOCKS.contains(&lang.as_str()) && rest.is_empty() {
        let cmd = body.join("\n").trim().to_string();
        if !cmd.is_empty() {
            return Some((lang, cmd));
        }
    }
    None
}

pub fn extract_commands(text: &str) -> Vec<(String, String)> {
    let mut out = Vec::new();
    let mut lines = text.lines();
    while let Some(l) = lines.next() {
        let t = l.trim_start();
        if let Some(fence) = t.strip_prefix("```") {
            let mut body = Vec::new();
            for l2 in lines.by_ref() {
                if l2.trim_start().starts_with("```") {
                    break;
                }
                body.push(l2);
            }
            if let Some(b) = tool_block(fence, &body) {
                out.push(b);
            }
        }
    }
    out
}

/// Reads the current git branch and the local branches of a folder, without running git.
pub fn git_info(path: &str) -> Option<(String, Vec<String>)> {
    let git = PathBuf::from(path).join(".git");
    let head = std::fs::read_to_string(git.join("HEAD")).ok()?;
    let current = head
        .trim()
        .strip_prefix("ref: refs/heads/")
        .map(|s| s.to_string())
        .unwrap_or_else(|| head.trim().chars().take(7).collect());
    let mut branches = Vec::new();
    fn walk(dir: &std::path::Path, prefix: &str, out: &mut Vec<String>) {
        if let Ok(rd) = std::fs::read_dir(dir) {
            for e in rd.flatten() {
                let name = e.file_name().to_string_lossy().to_string();
                let p = e.path();
                if p.is_dir() {
                    walk(&p, &format!("{prefix}{name}/"), out);
                } else {
                    out.push(format!("{prefix}{name}"));
                }
            }
        }
    }
    walk(&git.join("refs").join("heads"), "", &mut branches);
    if let Ok(packed) = std::fs::read_to_string(git.join("packed-refs")) {
        for l in packed.lines() {
            if let Some(i) = l.find(" refs/heads/") {
                let b = l[i + 12..].to_string();
                if !branches.contains(&b) {
                    branches.push(b);
                }
            }
        }
    }
    if !branches.contains(&current) {
        branches.push(current.clone());
    }
    branches.sort();
    Some((current, branches))
}

#[cfg(test)]
mod tests_estado {
    use super::*;

    #[test]
    fn le_os_blocos_de_ferramenta() {
        let t = "Vou criar:\n```arquivo ola.py\n    print('olá')\n```\ne rodar:\n```run\npython ola.py\n```\n```python\nx=1\n```\n```arquivo\nsrc/a.txt\noi\n```";
        let b = extract_commands(t);
        assert_eq!(b.len(), 3, "{b:?}");
        assert_eq!(b[0], ("arquivo".into(), "ola.py\n    print('olá')".into()));
        assert_eq!(b[1], ("run".into(), "python ola.py".into()));
        assert_eq!(b[2], ("arquivo".into(), "src/a.txt\noi".into()));
        // bloco comum com "arquivo nome" na primeira linha (erro comum de IA pequena)
        let t = "```\narquivo ola.py\nprint(\"Olá, mundo!\")\n```\n```python\narquivo: b.py\nx = 1\n```\n```\nnao e arquivo\n```";
        let b = extract_commands(t);
        assert_eq!(
            b,
            vec![
                (
                    "arquivo".to_string(),
                    "ola.py\nprint(\"Olá, mundo!\")".to_string()
                ),
                ("arquivo".to_string(), "b.py\nx = 1".to_string()),
            ]
        );
        let t = "```mcp notas/buscar\n{\"q\": \"x\"}\n```\n```mcp\ncalc/somar\n{}\n```\n```skill\nrevisar-pr\n```\n```skill cafe\n```";
        let b = extract_commands(t);
        assert_eq!(b.len(), 4, "{b:?}");
        assert_eq!(b[0], ("mcp".into(), "notas/buscar\n{\"q\": \"x\"}".into()));
        assert_eq!(b[1], ("mcp".into(), "calc/somar\n{}".into()));
        assert_eq!(b[2], ("skill".into(), "revisar-pr".into()));
        assert_eq!(b[3], ("skill".into(), "cafe".into()));
    }

    #[test]
    fn estado_antigo_nao_perde_as_sessoes() {
        // so com algumas chaves, como um arquivo de versao antiga
        let t = r#"{"sessions":[{"id":7,"title":"Minha sessão","created":"2026-01-01","workspace":"C:/x","messages":[]}],"user_name":"Pessoa"}"#;
        let s: State = serde_json::from_str(t).expect("deveria ler o estado parcial");
        assert_eq!(s.sessions.len(), 1);
        assert_eq!(s.sessions[0].title, "Minha sessão");
        assert!(!s.providers.is_empty());
        assert_eq!(s.zoom, 1.0);
    }

    #[test]
    fn tira_as_contas_de_ia_sem_perder_o_resto() {
        let t = r#"{"providers":[
            {"id":"open-llms","name":"Open-LLMs (neste PC)","kind":"OpenAiCompatible","base_url":"","enabled":true},
            {"id":"openrouter","name":"OpenRouter","kind":"OpenAiCompatible","base_url":"https://openrouter.ai/api/v1","api_key":"sk-or-teste","models":["x"],"enabled":true},
            {"id":"chatgpt","name":"ChatGPT","kind":"ChatGptPlan","base_url":"https://chatgpt.com/backend-api/codex","enabled":true}],
          "model_provider":"chatgpt","model":"gpt-5","favourites":["chatgpt/gpt-5","open-llms/qwen3-4b-q4_0"],
          "sessions":[{"id":3,"title":"Fica","created":"2026-01-01","workspace":"C:/x","messages":[]}],
          "chatgpt_welcome_seen":true}"#;
        let mut s: State = serde_json::from_str(t).expect("deveria ler o estado com contas");
        assert!(s.only_engine());
        assert_eq!(s.providers.len(), 1);
        assert_eq!(s.providers[0].id, crate::engine::PROVIDER);
        assert_eq!(s.model_provider, crate::engine::PROVIDER);
        assert!(s.model.is_empty());
        assert_eq!(s.favourites, vec!["open-llms/qwen3-4b-q4_0".to_string()]);
        assert_eq!(s.sessions[0].title, "Fica");
        let saved = serde_json::to_string(&s).unwrap();
        assert!(
            !saved.contains("sk-or-teste") && !saved.contains("chatgpt"),
            "{saved}"
        );
        assert!(!s.only_engine());
    }
}
