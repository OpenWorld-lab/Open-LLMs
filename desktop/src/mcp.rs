//! MCP: liga servidores de ferramentas (um programa deste PC ou um endereco
//! http) e deixa o agente usar as ferramentas deles.
use crate::mcp_auth::{self, NEEDS_LOGIN};
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use std::collections::HashMap;
use std::io::{BufRead, BufReader, Read, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::mpsc::{channel, Sender};
use std::sync::{Arc, Mutex};
use std::time::Duration;

#[cfg(windows)]
use std::os::windows::process::CommandExt;

const PROTOCOL: &str = "2025-06-18";

fn yes() -> bool {
    true
}

/// Um servidor MCP como a pessoa configurou (ou como veio de um plugin).
#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
pub struct ServerCfg {
    pub name: String,
    /// O comando (ex.: `npx -y pacote pasta`) ou o endereco http(s) do servidor.
    pub command: String,
    /// Uma por linha, NOME=valor: variaveis do programa, ou cabecalhos no http.
    #[serde(default)]
    pub env: String,
    #[serde(default = "yes")]
    pub enabled: bool,
    /// Argumentos exatos (servidores de plugin); com eles, `command` e so o programa.
    #[serde(skip)]
    pub args: Option<Vec<String>>,
    /// Pasta onde o programa roda (a do plugin).
    #[serde(skip)]
    pub cwd: Option<PathBuf>,
    /// De qual plugin veio ("" quando foi a pessoa que pos).
    #[serde(skip)]
    pub plugin: String,
}

impl ServerCfg {
    pub fn new(name: &str, command: &str) -> ServerCfg {
        ServerCfg {
            name: name.into(),
            command: command.into(),
            env: String::new(),
            enabled: true,
            args: None,
            cwd: None,
            plugin: String::new(),
        }
    }
    /// O comando inteiro, para mostrar.
    pub fn display(&self) -> String {
        match &self.args {
            Some(a) => {
                let mut s = self.command.clone();
                for x in a {
                    s.push(' ');
                    if x.contains(' ') {
                        s.push_str(&format!("\"{x}\""));
                    } else {
                        s.push_str(x);
                    }
                }
                s
            }
            None => self.command.trim().to_string(),
        }
    }
    pub fn is_http(&self) -> bool {
        let c = self.command.trim();
        c.starts_with("http://") || c.starts_with("https://")
    }
}

#[derive(Clone, Debug)]
pub struct ToolInfo {
    pub name: String,
    pub description: String,
    pub schema: Value,
}

/// Separa uma linha de comando em partes, respeitando aspas.
pub fn split_args(s: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    let mut has = false;
    for c in s.chars() {
        match quote {
            Some(q) if c == q => quote = None,
            Some(_) => cur.push(c),
            None if c == '"' || c == '\'' => {
                quote = Some(c);
                has = true;
            }
            None if c.is_whitespace() => {
                if has || !cur.is_empty() {
                    out.push(std::mem::take(&mut cur));
                    has = false;
                }
            }
            None => cur.push(c),
        }
    }
    if has || !cur.is_empty() {
        out.push(cur);
    }
    out
}

/// As linhas NOME=valor (ou NOME: valor) como pares.
pub fn env_pairs(s: &str) -> Vec<(String, String)> {
    s.lines()
        .filter_map(|l| {
            let l = l.trim();
            if l.is_empty() || l.starts_with('#') {
                return None;
            }
            let i = l.find(['=', ':'])?;
            let k = l[..i].trim();
            if k.is_empty() {
                return None;
            }
            Some((k.to_string(), l[i + 1..].trim().to_string()))
        })
        .collect()
}

/// No Windows, `npx` e outros sao .cmd: acha o arquivo de verdade pelo PATH.
#[cfg(windows)]
fn resolve(prog: &str) -> PathBuf {
    let p = std::path::Path::new(prog);
    if p.components().count() > 1 || p.extension().is_some() {
        return p.to_path_buf();
    }
    let exts = std::env::var("PATHEXT").unwrap_or_else(|_| ".COM;.EXE;.BAT;.CMD".into());
    if let Some(path) = std::env::var_os("PATH") {
        for dir in std::env::split_paths(&path) {
            for e in exts.split(';').filter(|e| !e.is_empty()) {
                let c = dir.join(format!("{prog}{}", e.to_lowercase()));
                if c.is_file() {
                    return c;
                }
            }
        }
    }
    p.to_path_buf()
}

fn command_for(cfg: &ServerCfg) -> Result<Command, String> {
    let (prog, args) = match &cfg.args {
        Some(a) => (cfg.command.trim().to_string(), a.clone()),
        None => {
            let mut parts = split_args(&cfg.command);
            if parts.is_empty() {
                return Err("falta o comando".into());
            }
            let prog = parts.remove(0);
            (prog, parts)
        }
    };
    #[cfg(windows)]
    let mut c = {
        let exe = resolve(&prog);
        let ext = exe
            .extension()
            .map(|e| e.to_string_lossy().to_lowercase())
            .unwrap_or_default();
        let mut c = if ext == "cmd" || ext == "bat" {
            let mut c = Command::new("cmd");
            c.arg("/D").arg("/C").arg(&exe);
            c
        } else {
            Command::new(&exe)
        };
        c.creation_flags(0x0800_0000);
        c
    };
    #[cfg(not(windows))]
    let mut c = Command::new(&prog);
    c.args(&args);
    for (k, v) in env_pairs(&cfg.env) {
        c.env(k, v);
    }
    if let Some(d) = &cfg.cwd {
        c.current_dir(d);
    }
    Ok(c)
}

type Pending = Arc<Mutex<HashMap<u64, Sender<Value>>>>;

enum Transport {
    Stdio {
        child: Mutex<Child>,
        stdin: Arc<Mutex<Option<ChildStdin>>>,
        pending: Pending,
        stderr: Arc<Mutex<String>>,
    },
    Http {
        url: String,
        headers: Vec<(String, String)>,
        session: Mutex<Option<String>>,
        agent: ureq::Agent,
    },
    /// O formato http antigo: as respostas chegam por uma conexao de eventos aberta.
    Sse {
        url: String,
        post_url: String,
        headers: Vec<(String, String)>,
        agent: ureq::Agent,
        pending: Pending,
        closed: Arc<AtomicBool>,
    },
}

/// Comeco do erro quando o endereco parece ser do formato http antigo.
const OLD_HTTP: &str = "formato antigo";

/// A pessoa ja pos a propria chave (Authorization) nos cabecalhos?
fn own_auth(headers: &[(String, String)]) -> bool {
    headers
        .iter()
        .any(|(k, _)| k.eq_ignore_ascii_case("authorization"))
}

/// O acesso do login guardado (se a pessoa nao pos a propria chave).
fn login_token(url: &str, headers: &[(String, String)]) -> Result<Option<String>, String> {
    if own_auth(headers) {
        Ok(None)
    } else {
        mcp_auth::bearer(url)
    }
}

/// O erro de um 401/403, conforme a pessoa usa chave propria ou login.
fn denied(code: u16, headers: &[(String, String)]) -> String {
    if own_auth(headers) {
        format!("o servidor recusou o acesso ({code}); confira a chave nos cabeçalhos")
    } else {
        format!("{NEEDS_LOGIN}: este servidor pede login com a sua conta")
    }
}

/// Abre a conexao de eventos do formato antigo e espera o endereco dos pedidos.
fn connect_sse(url: &str, headers: Vec<(String, String)>) -> Result<Transport, String> {
    let agent = ureq::AgentBuilder::new()
        .timeout_connect(Duration::from_secs(15))
        .build();
    let mut req = agent.get(url).set("Accept", "text/event-stream");
    for (k, v) in &headers {
        req = req.set(k, v);
    }
    if let Some(t) = login_token(url, &headers)? {
        req = req.set("Authorization", &format!("Bearer {t}"));
    }
    let resp = match req.call() {
        Ok(r) => r,
        Err(ureq::Error::Status(c @ (401 | 403), _)) => return Err(denied(c, &headers)),
        Err(ureq::Error::Status(c, _)) => return Err(format!("o servidor respondeu {c}")),
        Err(e) => return Err(format!("não consegui falar com o servidor: {e}")),
    };
    let pending: Pending = Arc::new(Mutex::new(HashMap::new()));
    let closed = Arc::new(AtomicBool::new(false));
    let (etx, erx) = channel::<String>();
    {
        let pending = pending.clone();
        let closed = closed.clone();
        std::thread::spawn(move || {
            let mut ev = String::new();
            let mut data = String::new();
            for line in BufReader::new(resp.into_reader())
                .lines()
                .map_while(Result::ok)
            {
                if closed.load(Ordering::Relaxed) {
                    break;
                }
                let line = line.trim_end_matches('\r');
                if !line.is_empty() {
                    if let Some(e) = line.strip_prefix("event:") {
                        ev = e.trim().to_string();
                    } else if let Some(d) = line.strip_prefix("data:") {
                        if !data.is_empty() {
                            data.push('\n');
                        }
                        data.push_str(d.trim_start());
                    }
                    continue;
                }
                if ev == "endpoint" {
                    let _ = etx.send(data.trim().to_string());
                } else if let Ok(v) = serde_json::from_str::<Value>(&data) {
                    if v.get("method").is_none() {
                        if let Some(id) = v.get("id").and_then(Value::as_u64) {
                            if let Some(tx) = pending.lock().ok().and_then(|mut p| p.remove(&id)) {
                                let _ = tx.send(v);
                            }
                        }
                    }
                }
                ev.clear();
                data.clear();
            }
            if let Ok(mut p) = pending.lock() {
                p.clear();
            }
        });
    }
    let ep = erx
        .recv_timeout(Duration::from_secs(30))
        .map_err(|_| "o servidor não mandou o endereço dos pedidos".to_string())?;
    let post_url = if ep.starts_with("http://") || ep.starts_with("https://") {
        ep
    } else if ep.starts_with('/') {
        format!("{}{ep}", mcp_auth::split_url(url).0)
    } else {
        format!(
            "{}/{ep}",
            url.rsplit_once('/').map(|(a, _)| a).unwrap_or(url)
        )
    };
    Ok(Transport::Sse {
        url: url.to_string(),
        post_url,
        headers,
        agent,
        pending,
        closed,
    })
}

/// Um servidor MCP ligado.
pub struct Client {
    t: Transport,
    next: AtomicU64,
    pub tools: Vec<ToolInfo>,
}

fn write_msg(stdin: &Arc<Mutex<Option<ChildStdin>>>, v: &Value) -> Result<(), String> {
    let mut g = stdin.lock().map_err(|_| "o servidor travou".to_string())?;
    let s = g.as_mut().ok_or("o servidor já foi desligado")?;
    let line = format!("{v}\n");
    s.write_all(line.as_bytes())
        .and_then(|_| s.flush())
        .map_err(|_| "o servidor fechou".to_string())
}

/// Le as mensagens de um corpo text/event-stream e devolve a resposta do id.
fn from_sse(body: &str, id: u64) -> Option<Value> {
    let mut data = String::new();
    let mut found = None;
    let mut check = |data: &mut String| {
        if !data.is_empty() {
            if let Ok(v) = serde_json::from_str::<Value>(data) {
                if v.get("id").and_then(Value::as_u64) == Some(id) && v.get("method").is_none() {
                    found = Some(v);
                }
            }
            data.clear();
        }
    };
    for line in body.lines() {
        let line = line.trim_end_matches('\r');
        if line.is_empty() {
            check(&mut data);
        } else if let Some(d) = line.strip_prefix("data:") {
            if !data.is_empty() {
                data.push('\n');
            }
            data.push_str(d.trim_start());
        }
    }
    check(&mut data);
    found
}

fn http_post(
    agent: &ureq::Agent,
    url: &str,
    headers: &[(String, String)],
    session: &Mutex<Option<String>>,
    token: Option<&str>,
) -> ureq::Request {
    let mut req = agent
        .post(url)
        .set("Content-Type", "application/json")
        .set("Accept", "application/json, text/event-stream")
        .set("MCP-Protocol-Version", PROTOCOL);
    for (k, v) in headers {
        req = req.set(k, v);
    }
    if let Some(s) = session.lock().ok().and_then(|s| s.clone()) {
        req = req.set("Mcp-Session-Id", &s);
    }
    if let Some(t) = token {
        req = req.set("Authorization", &format!("Bearer {t}"));
    }
    req
}

impl Client {
    /// Liga o servidor, faz o aperto de mao e pega a lista de ferramentas.
    pub fn connect(cfg: &ServerCfg) -> Result<Client, String> {
        let url = cfg.command.trim();
        let t = if cfg.is_http() && mcp_auth::split_url(url).1.ends_with("/sse") {
            connect_sse(url, env_pairs(&cfg.env))?
        } else if cfg.is_http() {
            Transport::Http {
                url: cfg.command.trim().to_string(),
                headers: env_pairs(&cfg.env),
                session: Mutex::new(None),
                agent: ureq::AgentBuilder::new()
                    .timeout_connect(Duration::from_secs(15))
                    .timeout(Duration::from_secs(300))
                    .build(),
            }
        } else {
            let mut c = command_for(cfg)?;
            c.stdin(Stdio::piped())
                .stdout(Stdio::piped())
                .stderr(Stdio::piped());
            let mut child = c.spawn().map_err(|e| {
                if e.kind() == std::io::ErrorKind::NotFound {
                    format!(
                        "não achei o programa {} (confira se está instalado e no PATH)",
                        split_args(&cfg.command)
                            .first()
                            .cloned()
                            .unwrap_or_default()
                    )
                } else {
                    format!("não consegui abrir {}: {e}", cfg.command.trim())
                }
            })?;
            let stdin = Arc::new(Mutex::new(child.stdin.take()));
            let pending: Pending = Arc::new(Mutex::new(HashMap::new()));
            let stderr = Arc::new(Mutex::new(String::new()));
            if let Some(out) = child.stdout.take() {
                let pending = pending.clone();
                let stdin = stdin.clone();
                std::thread::spawn(move || {
                    for line in BufReader::new(out).lines().map_while(Result::ok) {
                        let Ok(v) = serde_json::from_str::<Value>(line.trim()) else {
                            continue;
                        };
                        let id = v.get("id").cloned();
                        if let Some(m) = v.get("method").and_then(Value::as_str) {
                            // pedido do servidor: so o ping e a lista de pastas tem resposta
                            if let Some(id) = id {
                                let reply = match m {
                                    "ping" => json!({"jsonrpc":"2.0","id":id,"result":{}}),
                                    "roots/list" => {
                                        json!({"jsonrpc":"2.0","id":id,"result":{"roots":[]}})
                                    }
                                    _ => {
                                        json!({"jsonrpc":"2.0","id":id,"error":{"code":-32601,"message":"não suportado"}})
                                    }
                                };
                                let _ = write_msg(&stdin, &reply);
                            }
                            continue;
                        }
                        if let Some(id) = id.and_then(|i| i.as_u64()) {
                            if let Some(tx) = pending.lock().ok().and_then(|mut p| p.remove(&id)) {
                                let _ = tx.send(v);
                            }
                        }
                    }
                    // fechou: quem esperava resposta fica sabendo na hora
                    if let Ok(mut p) = pending.lock() {
                        p.clear();
                    }
                });
            }
            if let Some(mut err) = child.stderr.take() {
                let stderr = stderr.clone();
                std::thread::spawn(move || {
                    let mut buf = [0u8; 4096];
                    while let Ok(n) = err.read(&mut buf) {
                        if n == 0 {
                            break;
                        }
                        if let Ok(mut s) = stderr.lock() {
                            s.push_str(&String::from_utf8_lossy(&buf[..n]));
                            if s.len() > 8000 {
                                let mut cut = s.len() - 4000;
                                while !s.is_char_boundary(cut) {
                                    cut += 1;
                                }
                                *s = s[cut..].to_string();
                            }
                        }
                    }
                });
            }
            Transport::Stdio {
                child: Mutex::new(child),
                stdin,
                pending,
                stderr,
            }
        };
        let mut c = Client {
            t,
            next: AtomicU64::new(1),
            tools: Vec::new(),
        };
        let init = json!({
            "protocolVersion": PROTOCOL,
            "capabilities": {},
            "clientInfo": {"name": "open-llms", "version": option_env!("OPEN_LLMS_VERSION").unwrap_or("dev")}
        });
        match c.request("initialize", init.clone(), Duration::from_secs(120)) {
            Ok(_) => {}
            // o endereco nao aceita o formato novo: tenta o antigo, por eventos
            Err(e) if e.starts_with(OLD_HTTP) => {
                c.t = connect_sse(url, env_pairs(&cfg.env))?;
                c.request("initialize", init, Duration::from_secs(120))?;
            }
            Err(e) => return Err(e),
        }
        c.notify("notifications/initialized", json!({}));
        let mut cursor: Option<String> = None;
        for _ in 0..20 {
            let params = match &cursor {
                Some(cur) => json!({ "cursor": cur }),
                None => json!({}),
            };
            let r = c.request("tools/list", params, Duration::from_secs(60))?;
            for t in r
                .get("tools")
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
            {
                let Some(name) = t.get("name").and_then(Value::as_str) else {
                    continue;
                };
                c.tools.push(ToolInfo {
                    name: name.to_string(),
                    description: t
                        .get("description")
                        .and_then(Value::as_str)
                        .unwrap_or("")
                        .trim()
                        .to_string(),
                    schema: t.get("inputSchema").cloned().unwrap_or(json!({})),
                });
            }
            cursor = r
                .get("nextCursor")
                .and_then(Value::as_str)
                .filter(|s| !s.is_empty())
                .map(str::to_string);
            if cursor.is_none() {
                break;
            }
        }
        Ok(c)
    }

    fn stderr_tail(&self) -> String {
        if let Transport::Stdio { stderr, .. } = &self.t {
            if let Ok(s) = stderr.lock() {
                let l: Vec<&str> = s.lines().filter(|l| !l.trim().is_empty()).collect();
                return l[l.len().saturating_sub(3)..].join(" · ");
            }
        }
        String::new()
    }

    fn request(&self, method: &str, params: Value, wait: Duration) -> Result<Value, String> {
        let id = self.next.fetch_add(1, Ordering::Relaxed);
        let msg = json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params});
        let v = match &self.t {
            Transport::Stdio {
                stdin,
                pending,
                child,
                ..
            } => {
                let (tx, rx) = channel();
                pending
                    .lock()
                    .map_err(|_| "o servidor travou".to_string())?
                    .insert(id, tx);
                if let Err(e) = write_msg(stdin, &msg) {
                    std::thread::sleep(Duration::from_millis(200));
                    let tail = self.stderr_tail();
                    return Err(if tail.is_empty() {
                        e
                    } else {
                        format!("{e}: {tail}")
                    });
                }
                match rx.recv_timeout(wait) {
                    Ok(v) => v,
                    Err(std::sync::mpsc::RecvTimeoutError::Timeout) => {
                        if let Ok(mut p) = pending.lock() {
                            p.remove(&id);
                        }
                        return Err(format!(
                            "o servidor não respondeu em {} segundos",
                            wait.as_secs()
                        ));
                    }
                    Err(_) => {
                        std::thread::sleep(Duration::from_millis(200));
                        let code = child
                            .lock()
                            .ok()
                            .and_then(|mut c| c.try_wait().ok().flatten())
                            .and_then(|s| s.code());
                        let tail = self.stderr_tail();
                        let mut e = "o servidor fechou".to_string();
                        if let Some(c) = code {
                            e.push_str(&format!(" (código {c})"));
                        }
                        if !tail.is_empty() {
                            e.push_str(&format!(": {tail}"));
                        }
                        return Err(e);
                    }
                }
            }
            Transport::Sse {
                post_url,
                headers,
                agent,
                pending,
                url,
                ..
            } => {
                let (tx, rx) = channel();
                pending
                    .lock()
                    .map_err(|_| "o servidor travou".to_string())?
                    .insert(id, tx);
                let token = login_token(url, headers)?;
                let mut req = agent
                    .post(post_url)
                    .set("Content-Type", "application/json")
                    .timeout(Duration::from_secs(60));
                for (k, v) in headers {
                    req = req.set(k, v);
                }
                if let Some(t) = &token {
                    req = req.set("Authorization", &format!("Bearer {t}"));
                }
                match req.send_string(&msg.to_string()) {
                    Ok(_) => {}
                    Err(ureq::Error::Status(c @ (401 | 403), _)) => return Err(denied(c, headers)),
                    Err(ureq::Error::Status(c, _)) => {
                        return Err(format!("o servidor respondeu {c}"))
                    }
                    Err(e) => return Err(format!("não consegui falar com o servidor: {e}")),
                }
                match rx.recv_timeout(wait) {
                    Ok(v) => v,
                    Err(std::sync::mpsc::RecvTimeoutError::Timeout) => {
                        if let Ok(mut p) = pending.lock() {
                            p.remove(&id);
                        }
                        return Err(format!(
                            "o servidor não respondeu em {} segundos",
                            wait.as_secs()
                        ));
                    }
                    Err(_) => return Err("o servidor fechou a conexão".into()),
                }
            }
            Transport::Http {
                url,
                headers,
                session,
                agent,
            } => {
                let mut token = login_token(url, headers)?;
                let mut retried = false;
                let resp = loop {
                    match http_post(agent, url, headers, session, token.as_deref())
                        .send_string(&msg.to_string())
                    {
                        Ok(r) => break r,
                        Err(ureq::Error::Status(code @ (401 | 403), _)) => {
                            // acesso vencido antes da hora: renova uma vez e tenta de novo
                            if token.is_some() && !retried && code == 401 {
                                retried = true;
                                token = Some(mcp_auth::refresh(url)?);
                                continue;
                            }
                            return Err(denied(code, headers));
                        }
                        Err(ureq::Error::Status(code, r)) => {
                            if method == "initialize" && matches!(code, 404 | 405) {
                                return Err(format!("{OLD_HTTP} ({code})"));
                            }
                            let body = r.into_string().unwrap_or_default();
                            let body: String = body.chars().take(200).collect();
                            return Err(format!("o servidor respondeu {code} {}", body.trim()));
                        }
                        Err(e) => return Err(format!("não consegui falar com o servidor: {e}")),
                    }
                };
                if let Some(s) = resp.header("Mcp-Session-Id") {
                    if let Ok(mut g) = session.lock() {
                        *g = Some(s.to_string());
                    }
                }
                let sse = resp.content_type().contains("event-stream");
                let body = resp
                    .into_string()
                    .map_err(|e| format!("resposta cortada: {e}"))?;
                if sse {
                    from_sse(&body, id).ok_or("o servidor não mandou a resposta")?
                } else {
                    serde_json::from_str(&body)
                        .map_err(|_| "o servidor mandou uma resposta que não entendi".to_string())?
                }
            }
        };
        if let Some(e) = v.get("error") {
            let m = e
                .get("message")
                .and_then(Value::as_str)
                .unwrap_or("erro sem descrição");
            return Err(format!("o servidor deu erro: {m}"));
        }
        Ok(v.get("result").cloned().unwrap_or(Value::Null))
    }

    fn notify(&self, method: &str, params: Value) {
        let msg = json!({"jsonrpc": "2.0", "method": method, "params": params});
        match &self.t {
            Transport::Stdio { stdin, .. } => {
                let _ = write_msg(stdin, &msg);
            }
            Transport::Http {
                url,
                headers,
                session,
                agent,
            } => {
                let token = login_token(url, headers).ok().flatten();
                let _ = http_post(agent, url, headers, session, token.as_deref())
                    .send_string(&msg.to_string());
            }
            Transport::Sse {
                post_url,
                headers,
                agent,
                url,
                ..
            } => {
                let mut req = agent
                    .post(post_url)
                    .set("Content-Type", "application/json")
                    .timeout(Duration::from_secs(30));
                for (k, v) in headers {
                    req = req.set(k, v);
                }
                if let Ok(Some(t)) = login_token(url, headers) {
                    req = req.set("Authorization", &format!("Bearer {t}"));
                }
                let _ = req.send_string(&msg.to_string());
            }
        }
    }

    /// Usa uma ferramenta e devolve o resultado em texto.
    pub fn call(&self, tool: &str, args: Value) -> String {
        let r = match self.request(
            "tools/call",
            json!({"name": tool, "arguments": args}),
            Duration::from_secs(300),
        ) {
            Ok(r) => r,
            Err(e) => return format!("Não deu: {e}"),
        };
        let mut out = String::new();
        for c in r
            .get("content")
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
        {
            let s = |k: &str| c.get(k).and_then(Value::as_str).unwrap_or("").to_string();
            let piece = match c.get("type").and_then(Value::as_str) {
                Some("text") => s("text"),
                Some("image") => format!("[imagem {}]", s("mimeType")),
                Some("audio") => "[áudio]".to_string(),
                Some("resource") => {
                    let res = c.get("resource").cloned().unwrap_or(Value::Null);
                    match res.get("text").and_then(Value::as_str) {
                        Some(t) => t.to_string(),
                        None => format!(
                            "[arquivo {}]",
                            res.get("uri").and_then(Value::as_str).unwrap_or("")
                        ),
                    }
                }
                Some("resource_link") => format!("[link {}]", s("uri")),
                _ => String::new(),
            };
            if !piece.is_empty() {
                if !out.is_empty() {
                    out.push('\n');
                }
                out.push_str(&piece);
            }
        }
        if out.is_empty() {
            if let Some(s) = r.get("structuredContent") {
                out = s.to_string();
            }
        }
        if r.get("isError").and_then(Value::as_bool).unwrap_or(false) {
            out = format!("A ferramenta deu erro:\n{out}");
        }
        crate::tools::clip(&out, 12_000)
    }
}

impl Drop for Client {
    fn drop(&mut self) {
        match &self.t {
            Transport::Stdio { child, stdin, .. } => {
                // fechar a entrada e o jeito certo de desligar; se nao sair, encerra
                if let Ok(mut s) = stdin.lock() {
                    *s = None;
                }
                if let Ok(mut c) = child.lock() {
                    for _ in 0..20 {
                        if let Ok(Some(_)) = c.try_wait() {
                            return;
                        }
                        std::thread::sleep(Duration::from_millis(50));
                    }
                    #[cfg(windows)]
                    {
                        // npx e outros abrem filhos: encerra a arvore deste processo
                        let _ = Command::new("taskkill")
                            .args(["/PID", &c.id().to_string(), "/T", "/F"])
                            .creation_flags(0x0800_0000)
                            .stdout(Stdio::null())
                            .stderr(Stdio::null())
                            .status();
                    }
                    let _ = c.kill();
                    let _ = c.wait();
                }
            }
            Transport::Http {
                url,
                headers,
                session,
                agent,
            } => {
                if let Some(s) = session.lock().ok().and_then(|s| s.clone()) {
                    let mut req = agent
                        .delete(url)
                        .set("Mcp-Session-Id", &s)
                        .timeout(Duration::from_secs(3));
                    for (k, v) in headers {
                        req = req.set(k, v);
                    }
                    if let Ok(Some(t)) = login_token(url, headers) {
                        req = req.set("Authorization", &format!("Bearer {t}"));
                    }
                    let _ = req.call();
                }
            }
            Transport::Sse { closed, .. } => closed.store(true, Ordering::Relaxed),
        }
    }
}

/// Os servidores ligados, por nome. Fica com o app e vai para as threads.
pub type Registry = Arc<Mutex<HashMap<String, Arc<Client>>>>;

/// Usa `servidor/ferramenta` com os argumentos em JSON (o bloco ```mcp do agente).
pub fn call(reg: &Registry, spec: &str) -> String {
    let (head, body) = spec.split_once('\n').unwrap_or((spec, ""));
    let Some((server, tool)) = head.trim().split_once('/') else {
        return "Escreva servidor/ferramenta na primeira linha do bloco mcp.".into();
    };
    let (server, tool) = (server.trim(), tool.trim());
    let body = body.trim();
    let args: Value = if body.is_empty() {
        json!({})
    } else {
        match serde_json::from_str(body) {
            Ok(v @ Value::Object(_)) => v,
            Ok(_) => {
                return "Os argumentos precisam ser um objeto JSON, como {\"nome\": \"valor\"}."
                    .into()
            }
            Err(e) => return format!("Os argumentos não são um JSON válido: {e}"),
        }
    };
    let client = reg.lock().ok().and_then(|r| r.get(server).cloned());
    let Some(c) = client else {
        let mut names: Vec<String> = reg
            .lock()
            .map(|r| r.keys().cloned().collect())
            .unwrap_or_default();
        names.sort();
        return format!(
            "Não tem servidor MCP ligado com o nome {server}. Ligados: {}.",
            if names.is_empty() {
                "nenhum".into()
            } else {
                names.join(", ")
            }
        );
    };
    if !c.tools.iter().any(|t| t.name == tool) {
        let names: Vec<&str> = c.tools.iter().map(|t| t.name.as_str()).collect();
        return format!(
            "O servidor {server} não tem a ferramenta {tool}. Ele tem: {}.",
            names.join(", ")
        );
    }
    c.call(tool, args)
}

/// Os argumentos de uma ferramenta em uma linha: nome (tipo, obrigatório).
pub fn args_summary(schema: &Value) -> String {
    let req: Vec<&str> = schema
        .get("required")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).collect())
        .unwrap_or_default();
    let mut parts = Vec::new();
    if let Some(props) = schema.get("properties").and_then(Value::as_object) {
        for (k, v) in props {
            let ty = v.get("type").and_then(Value::as_str).unwrap_or("valor");
            let mut s = format!("{k} ({ty}");
            if req.contains(&k.as_str()) {
                s.push_str(", obrigatório");
            }
            s.push(')');
            if let Some(d) = v.get("description").and_then(Value::as_str) {
                let d: String = d.chars().take(80).collect();
                s.push_str(&format!(": {d}"));
            }
            parts.push(s);
        }
    }
    if parts.is_empty() {
        "sem argumentos".into()
    } else {
        parts.join("; ")
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn separa_o_comando() {
        assert_eq!(
            split_args(r#"npx -y "@pacote/servidor" "C:\Minha Pasta" ''"#),
            vec!["npx", "-y", "@pacote/servidor", "C:\\Minha Pasta", ""]
        );
        assert_eq!(
            env_pairs("A=1\n# nota\nAuthorization: Bearer x\n\n"),
            vec![
                ("A".to_string(), "1".to_string()),
                ("Authorization".to_string(), "Bearer x".to_string())
            ]
        );
    }

    #[test]
    fn le_a_resposta_em_eventos() {
        let body = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"ok\":true}}\n\n";
        assert_eq!(from_sse(body, 3).unwrap()["result"]["ok"], true);
        assert!(from_sse(body, 4).is_none());
    }

    fn has_node() -> bool {
        Command::new("node").arg("--version").output().is_ok()
    }

    fn script(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("open-llms-mcp-{tag}-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let f = dir.join("servidor_mcp.js");
        std::fs::write(&f, include_str!("testdata/servidor_mcp.js")).unwrap();
        f
    }

    fn check(reg: &Registry, name: &str, eco: &str) {
        assert_eq!(
            call(reg, &format!("{name}/somar\n{{\"a\": 2, \"b\": 40}}")),
            "42"
        );
        assert_eq!(
            call(reg, &format!("{name}/eco\n{{\"texto\": \"oi\"}}")),
            eco
        );
        assert!(call(reg, &format!("{name}/nada\n{{}}")).contains("não tem a ferramenta"));
        assert!(call(reg, "outro/somar\n{}").contains("Não tem servidor"));
        assert!(call(reg, &format!("{name}/somar\n[1]")).contains("objeto JSON"));
    }

    #[test]
    fn conversa_pelo_terminal() {
        if !has_node() {
            eprintln!("sem Node: teste pulado");
            return;
        }
        let f = script("stdio");
        let mut cfg = ServerCfg::new("teste", &format!("node \"{}\"", f.display()));
        cfg.env = "SAUDACAO=olá".into();
        let c = Client::connect(&cfg).expect("deveria ligar");
        let names: Vec<&str> = c.tools.iter().map(|t| t.name.as_str()).collect();
        assert_eq!(names, ["somar", "eco"], "as duas páginas da lista");
        assert!(args_summary(&c.tools[0].schema).contains("a (number, obrigatório)"));
        let reg: Registry = Arc::new(Mutex::new(HashMap::new()));
        reg.lock().unwrap().insert("teste".into(), Arc::new(c));
        check(&reg, "teste", "eco: oi olá");
        reg.lock().unwrap().clear(); // desliga o servidor
        let _ = std::fs::remove_dir_all(f.parent().unwrap());
    }

    #[test]
    fn conversa_por_http() {
        if !has_node() {
            eprintln!("sem Node: teste pulado");
            return;
        }
        let f = script("http");
        let port = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap()
            .port();
        let mut srv = Command::new("node")
            .arg(&f)
            .args(["--http", &port.to_string()])
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let mut line = String::new();
        BufReader::new(srv.stdout.take().unwrap())
            .read_line(&mut line)
            .unwrap();
        let url = format!("http://127.0.0.1:{port}/mcp");
        let sem = Client::connect(&ServerCfg::new("web", &url));
        assert!(sem.err().unwrap().starts_with(NEEDS_LOGIN));
        // sem o padrao de login: explica que precisa de uma chave
        let e = mcp_auth::login(&url, &|_| {}).err().unwrap();
        assert!(e.contains("use uma chave nos cabeçalhos"), "{e}");
        let mut ruim = ServerCfg::new("web", &url);
        ruim.env = "Authorization: Bearer errada".into();
        assert!(Client::connect(&ruim)
            .err()
            .unwrap()
            .contains("confira a chave"));
        let mut cfg = ServerCfg::new("web", &url);
        cfg.env = "Authorization: Bearer segredo-de-teste".into();
        let c = Client::connect(&cfg).expect("deveria ligar com a chave");
        assert_eq!(c.tools.len(), 2);
        let reg: Registry = Arc::new(Mutex::new(HashMap::new()));
        reg.lock().unwrap().insert("web".into(), Arc::new(c));
        check(&reg, "web", "eco: oi");
        reg.lock().unwrap().clear();
        let _ = srv.kill();
        let _ = srv.wait();
        let _ = std::fs::remove_dir_all(f.parent().unwrap());
    }

    // os testes com servidor de teste rodam um de cada vez: em paralelo, dois
    // podiam pegar a mesma porta livre e um conectava no servidor do outro
    static SERVERS: Mutex<()> = Mutex::new(());

    fn one_at_a_time() -> std::sync::MutexGuard<'static, ()> {
        SERVERS.lock().unwrap_or_else(|e| e.into_inner())
    }
    fn start(f: &std::path::Path, mode: &str) -> (std::process::Child, u16) {
        let port = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap()
            .port();
        let mut srv = Command::new("node")
            .arg(f)
            .args([mode, &port.to_string()])
            .stdout(Stdio::piped())
            .spawn()
            .unwrap();
        let mut line = String::new();
        BufReader::new(srv.stdout.take().unwrap())
            .read_line(&mut line)
            .unwrap();
        (srv, port)
    }

    #[test]
    fn login_pelo_navegador() {
        let _vez = one_at_a_time();
        if !has_node() {
            eprintln!("sem Node: teste pulado");
            return;
        }
        let f = script("oauth");
        let auth = f.parent().unwrap().join("acessos.json");
        std::env::set_var("OPEN_LLMS_MCP_AUTH", &auth);
        let (mut srv, port) = start(&f, "--oauth");
        let url = format!("http://127.0.0.1:{port}/mcp");
        let cfg = ServerCfg::new("drive", &url);
        let e = Client::connect(&cfg).err().unwrap();
        assert!(e.starts_with(NEEDS_LOGIN), "{e}");
        // o "navegador" aqui so segue o endereco (o servidor aprova sozinho)
        mcp_auth::login(&url, &|u| {
            let u = u.to_string();
            std::thread::spawn(move || {
                let _ = ureq::get(&u).call();
            });
        })
        .expect("o login deveria dar certo");
        assert!(mcp_auth::has_login(&url));
        let c = Client::connect(&cfg).expect("deveria ligar depois do login");
        assert_eq!(c.tools.len(), 2);
        let reg: Registry = Arc::new(Mutex::new(HashMap::new()));
        reg.lock().unwrap().insert("drive".into(), Arc::new(c));
        check(&reg, "drive", "eco: oi");
        // o acesso venceu: o app renova sozinho com o refresh token
        let t = std::fs::read_to_string(&auth).unwrap();
        let mut v: Value = serde_json::from_str(&t).unwrap();
        let k = v.as_object().unwrap().keys().next().unwrap().clone();
        let velho = v[&k]["access_token"].clone();
        v[&k]["expires_at"] = json!(1);
        std::fs::write(&auth, v.to_string()).unwrap();
        assert_eq!(call(&reg, "drive/somar\n{\"a\": 1, \"b\": 1}"), "2");
        let v: Value = serde_json::from_str(&std::fs::read_to_string(&auth).unwrap()).unwrap();
        assert_ne!(v[&k]["access_token"], velho, "deveria ter renovado");
        // sair da conta: volta a pedir login
        reg.lock().unwrap().clear();
        mcp_auth::logout(&url);
        assert!(!mcp_auth::has_login(&url));
        assert!(Client::connect(&cfg)
            .err()
            .unwrap()
            .starts_with(NEEDS_LOGIN));
        let _ = srv.kill();
        let _ = srv.wait();
        let _ = std::fs::remove_dir_all(f.parent().unwrap());
    }

    #[test]
    fn formato_http_antigo() {
        let _vez = one_at_a_time();
        if !has_node() {
            eprintln!("sem Node: teste pulado");
            return;
        }
        let f = script("sse");
        for path in ["sse", "eventos"] {
            let (mut srv, port) = start(&f, "--sse");
            let url = format!("http://127.0.0.1:{port}/{path}");
            let c = Client::connect(&ServerCfg::new("velho", &url))
                .unwrap_or_else(|e| panic!("{path}: {e}"));
            assert_eq!(c.tools.len(), 2);
            let reg: Registry = Arc::new(Mutex::new(HashMap::new()));
            reg.lock().unwrap().insert("velho".into(), Arc::new(c));
            check(&reg, "velho", "eco: oi");
            reg.lock().unwrap().clear();
            let _ = srv.kill();
            let _ = srv.wait();
        }
        let _ = std::fs::remove_dir_all(f.parent().unwrap());
    }

    #[test]
    fn servidor_que_nao_existe_da_erro_claro() {
        let cfg = ServerCfg::new("x", "programa-que-nao-existe-123");
        let e = Client::connect(&cfg).err().expect("deveria falhar");
        assert!(
            e.contains("não achei o programa programa-que-nao-existe-123"),
            "{e}"
        );
    }
}
