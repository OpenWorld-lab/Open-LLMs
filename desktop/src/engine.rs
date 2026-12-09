//! O motor do Open-LLMs neste PC: o app liga o `open-llms api` sozinho, numa
//! porta livre, e ele desliga junto quando o app fecha (a entrada padrao dele
//! acaba). Daqui saem as IAs do catalogo, o estado do PC e a memoria.
use serde::Deserialize;
use std::io::{BufRead, BufReader, Read};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};

/// Id do provedor embutido.
pub const PROVIDER: &str = "open-llms";

/// Uma IA do catalogo, como o /v1/models conta.
#[derive(Deserialize, Clone, Debug, Default)]
#[allow(dead_code)] // campos que o servidor manda e o app ainda nao mostra
pub struct CatModel {
    #[serde(default)]
    pub id: String,
    pub nome: String,
    #[serde(default)]
    pub familia: String,
    #[serde(default)]
    pub forte: String,
    #[serde(default)]
    pub tamanho_gb: f64,
    #[serde(default)]
    pub ram_min_gb: f64,
    /// 0 cabe, 1 apertado, 2 nao cabe
    #[serde(default)]
    pub cabe: u8,
    #[serde(default)]
    pub baixada: bool,
    #[serde(default)]
    pub motor_proprio: bool,
    #[serde(default)]
    pub convertida: bool,
    #[serde(default)]
    pub carregada: bool,
}

#[derive(Deserialize, Clone, Debug, Default)]
pub struct Pc {
    #[serde(default)]
    pub cpu: String,
    #[serde(default)]
    pub threads: u32,
    #[serde(default)]
    pub ram_gb: f64,
}

/// O que o /v1/status conta.
#[derive(Deserialize, Clone, Debug, Default)]
#[allow(dead_code)]
pub struct Status {
    #[serde(default)]
    pub versao: String,
    #[serde(default)]
    pub ativa: String,
    #[serde(default)]
    pub fazendo: String,
    #[serde(default)]
    pub pasta: String,
    #[serde(default)]
    pub pc: Pc,
    #[serde(default)]
    pub contexto_max: u32,
}

pub enum EngineEvent {
    Ready,
    Stopped(String),
}

pub struct Engine {
    child: Option<Child>,
    _stdin: Option<ChildStdin>,
    pub port: u16,
    pub exe: Option<PathBuf>,
    pub ready: bool,
    /// Por que nao esta rodando ("" se esta).
    pub error: String,
}

impl Engine {
    pub fn new() -> Engine {
        Engine {
            child: None,
            _stdin: None,
            port: 0,
            exe: find_exe(),
            ready: false,
            error: String::new(),
        }
    }

    pub fn url(&self) -> String {
        format!("http://127.0.0.1:{}/v1", self.port)
    }

    /// Liga o servidor. `event` recebe quando ele fica pronto ou para.
    pub fn start(&mut self, event: impl Fn(EngineEvent) + Send + Clone + 'static) {
        self.stop();
        self.ready = false;
        self.exe = find_exe();
        let Some(exe) = self.exe.clone() else {
            self.error = "Não achei o Open-LLMs neste PC. Instale pelo README (um comando) e abra o app de novo.".into();
            return;
        };
        let port = match std::net::TcpListener::bind("127.0.0.1:0").and_then(|l| l.local_addr()) {
            Ok(a) => a.port(),
            Err(e) => {
                self.error = format!("Não consegui reservar uma porta: {e}");
                return;
            }
        };
        let mut cmd = Command::new(&exe);
        cmd.args(["api", "--porta", &port.to_string(), "--com-o-app"])
            .stdin(Stdio::piped())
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
                self.error = format!("Não consegui abrir {}: {e}", exe.display());
                return;
            }
        };
        let out = child.stdout.take();
        let mut err = child.stderr.take();
        let ev = event.clone();
        std::thread::spawn(move || {
            if let Some(out) = out {
                for line in BufReader::new(out).lines().map_while(Result::ok) {
                    if line.contains("Open-LLMs API em") {
                        ev(EngineEvent::Ready);
                    }
                }
            }
            let mut msg = String::new();
            if let Some(e) = err.as_mut() {
                let _ = e.read_to_string(&mut msg);
            }
            let msg = msg
                .lines()
                .filter(|l| !l.trim().is_empty())
                .last()
                .unwrap_or("")
                .trim()
                .to_string();
            event(EngineEvent::Stopped(msg));
        });
        self._stdin = child.stdin.take();
        self.child = Some(child);
        self.port = port;
        self.error.clear();
    }

    pub fn stop(&mut self) {
        self._stdin = None; // fecha a entrada: o servidor desliga sozinho
        if let Some(mut c) = self.child.take() {
            let t = std::time::Instant::now();
            while t.elapsed() < std::time::Duration::from_millis(1500) {
                if matches!(c.try_wait(), Ok(Some(_))) {
                    return;
                }
                std::thread::sleep(std::time::Duration::from_millis(50));
            }
            let _ = c.kill();
            let _ = c.wait();
        }
        self.ready = false;
    }
}

impl Drop for Engine {
    fn drop(&mut self) {
        self.stop();
    }
}

fn exe_name() -> &'static str {
    if cfg!(windows) {
        "open-llms.exe"
    } else {
        "open-llms"
    }
}

fn is_file(p: &Path) -> bool {
    p.is_file()
}

/// Acha o open-llms: quem abriu o app avisa (OPEN_LLMS_EXE); senao ao lado
/// do app, no PATH ou onde o instalador poe.
pub fn find_exe() -> Option<PathBuf> {
    if let Ok(p) = std::env::var("OPEN_LLMS_EXE") {
        let p = PathBuf::from(p);
        if is_file(&p) {
            return Some(p);
        }
    }
    if let Some(dir) = std::env::current_exe()
        .ok()
        .and_then(|e| e.parent().map(Path::to_path_buf))
    {
        let p = dir.join(exe_name());
        if is_file(&p) {
            return Some(p);
        }
    }
    if let Some(path) = std::env::var_os("PATH") {
        for d in std::env::split_paths(&path) {
            let p = d.join(exe_name());
            if is_file(&p) {
                return Some(p);
            }
        }
    }
    let mut extra = Vec::new();
    if let Some(d) = dirs::data_local_dir() {
        extra.push(d.join("Programs").join("open-llms").join(exe_name()));
    }
    if let Some(h) = dirs::home_dir() {
        extra.push(h.join(".local").join("bin").join(exe_name()));
    }
    extra.push(PathBuf::from("/usr/local/bin").join(exe_name()));
    extra.into_iter().find(|p| is_file(p))
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout(std::time::Duration::from_secs(10))
        .build()
}

pub fn models(base: &str) -> Result<Vec<CatModel>, String> {
    #[derive(Deserialize)]
    struct Item {
        id: String,
        open_llms: CatModel,
    }
    #[derive(Deserialize)]
    struct List {
        data: Vec<Item>,
    }
    let l: List = agent()
        .get(&format!("{base}/models"))
        .call()
        .map_err(|e| e.to_string())?
        .into_json()
        .map_err(|e| e.to_string())?;
    Ok(l.data
        .into_iter()
        .map(|i| {
            let mut m = i.open_llms;
            m.id = i.id;
            m
        })
        .collect())
}

pub fn status(base: &str) -> Result<Status, String> {
    agent()
        .get(&format!("{base}/status"))
        .call()
        .map_err(|e| e.to_string())?
        .into_json()
        .map_err(|e| e.to_string())
}

// ---------- memoria (o mesmo arquivo que o open-llms usa) ----------

pub fn memory_path(home: &str) -> PathBuf {
    Path::new(home).join("memoria.txt")
}

pub fn memory_load(home: &str) -> Vec<String> {
    std::fs::read_to_string(memory_path(home))
        .map(|t| {
            t.lines()
                .map(str::trim)
                .filter(|l| !l.is_empty())
                .map(String::from)
                .collect()
        })
        .unwrap_or_default()
}

pub fn memory_save(home: &str, facts: &[String]) -> Result<(), String> {
    std::fs::create_dir_all(home).map_err(|e| e.to_string())?;
    let mut text = String::new();
    for f in facts {
        let f = f.split_whitespace().collect::<Vec<_>>().join(" ");
        if !f.is_empty() {
            text.push_str(&f);
            text.push('\n');
        }
    }
    let path = memory_path(home);
    let tmp = path.with_extension("txt.tmp");
    std::fs::write(&tmp, text).map_err(|e| e.to_string())?;
    std::fs::rename(&tmp, &path).map_err(|e| e.to_string())
}

/// Guarda um fato novo (com a primeira letra maiuscula, como o open-llms faz).
pub fn memory_add(home: &str, fact: &str) -> Result<bool, String> {
    let fact = fact.split_whitespace().collect::<Vec<_>>().join(" ");
    let fact = fact.trim_end_matches(['.', ' ']).to_string();
    if fact.is_empty() {
        return Ok(false);
    }
    let mut c = fact.chars();
    let fact: String = c
        .next()
        .map(|f| f.to_uppercase().collect::<String>() + c.as_str())
        .unwrap_or_default();
    let mut facts = memory_load(home);
    if facts
        .iter()
        .any(|f| f.to_lowercase() == fact.to_lowercase())
    {
        return Ok(false);
    }
    facts.push(fact);
    memory_save(home, &facts).map(|_| true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn memoria() {
        let dir = std::env::temp_dir().join(format!("olm-mem-{}", std::process::id()));
        let home = dir.display().to_string();
        assert!(memory_add(&home, "  moro   em Recife. ").unwrap());
        assert!(!memory_add(&home, "Moro em recife").unwrap());
        assert!(memory_add(&home, "gosto de Go").unwrap());
        assert_eq!(memory_load(&home), vec!["Moro em Recife", "Gosto de Go"]);
        let mut f = memory_load(&home);
        f.remove(0);
        memory_save(&home, &f).unwrap();
        assert_eq!(memory_load(&home), vec!["Gosto de Go"]);
        let _ = std::fs::remove_dir_all(dir);
    }

    #[test]
    fn le_os_modelos() {
        let j = r#"{"object":"list","data":[{"id":"qwen3-4b","object":"model","open_llms":{"nome":"Qwen3 4B","familia":"Qwen3","tamanho_gb":2.5,"ram_min_gb":6,"cabe":0,"baixada":true,"motor_proprio":true,"convertida":false,"carregada":false,"forte":"x"}}]}"#;
        #[derive(Deserialize)]
        struct Item {
            id: String,
            open_llms: CatModel,
        }
        #[derive(Deserialize)]
        struct List {
            data: Vec<Item>,
        }
        let l: List = serde_json::from_str(j).unwrap();
        assert_eq!(l.data[0].id, "qwen3-4b");
        assert!(l.data[0].open_llms.baixada);
        assert_eq!(l.data[0].open_llms.ram_min_gb, 6.0);
    }
}
