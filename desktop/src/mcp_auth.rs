//! Login dos servidores MCP na internet (OAuth 2.1 com PKCE): acha onde o
//! servidor faz o login, se registra como app, abre o navegador, recebe a
//! autorizacao num endereco local deste PC e guarda o acesso, renovando
//! sozinho quando vence. Ninguem digita senha no app: o login e no navegador.
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::time::{Duration, Instant};

/// Comeco da mensagem de erro de quando o servidor pede login.
pub const NEEDS_LOGIN: &str = "precisa entrar";

#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct Tokens {
    pub client_id: String,
    #[serde(default)]
    pub client_secret: Option<String>,
    pub token_endpoint: String,
    pub access_token: String,
    #[serde(default)]
    pub refresh_token: Option<String>,
    /// Quando vence (segundos desde 1970); 0 = nao disse.
    #[serde(default)]
    pub expires_at: i64,
    #[serde(default)]
    pub resource: String,
}

/// O arquivo com os acessos (OPEN_LLMS_MCP_AUTH troca nos testes).
fn file() -> PathBuf {
    match std::env::var_os("OPEN_LLMS_MCP_AUTH") {
        Some(p) if !p.is_empty() => PathBuf::from(p),
        _ => crate::model::data_dir().join("mcp-acessos.json"),
    }
}

fn load_all() -> HashMap<String, Tokens> {
    std::fs::read_to_string(file())
        .ok()
        .and_then(|t| serde_json::from_str(&t).ok())
        .unwrap_or_default()
}

fn save_all(all: &HashMap<String, Tokens>) -> Result<(), String> {
    let f = file();
    if let Some(d) = f.parent() {
        let _ = std::fs::create_dir_all(d);
    }
    let t = serde_json::to_string_pretty(all).map_err(|e| e.to_string())?;
    let tmp = f.with_extension("json.tmp");
    std::fs::write(&tmp, t).map_err(|e| e.to_string())?;
    std::fs::rename(&tmp, &f).map_err(|e| e.to_string())
}

fn key(url: &str) -> String {
    url.trim().trim_end_matches('/').to_string()
}

pub fn has_login(url: &str) -> bool {
    load_all().contains_key(&key(url))
}

pub fn logout(url: &str) {
    let mut all = load_all();
    if all.remove(&key(url)).is_some() {
        let _ = save_all(&all);
    }
}

fn now() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(Duration::from_secs(15))
        .timeout(Duration::from_secs(30))
        .user_agent("open-llms-app")
        .build()
}

/// O acesso guardado para o servidor, renovado se ja venceu.
/// Ok(None) = nao tem login; Err = tinha, mas nao deu para renovar.
pub fn bearer(url: &str) -> Result<Option<String>, String> {
    let all = load_all();
    let Some(t) = all.get(&key(url)) else {
        return Ok(None);
    };
    if t.expires_at > 0 && now() >= t.expires_at - 30 {
        return refresh(url).map(Some);
    }
    Ok(Some(t.access_token.clone()))
}

/// Troca o acesso vencido por um novo, com o refresh token.
pub fn refresh(url: &str) -> Result<String, String> {
    let mut all = load_all();
    let k = key(url);
    let Some(t) = all.get(&k).cloned() else {
        return Err(format!("{NEEDS_LOGIN}: faça o login de novo"));
    };
    let Some(rt) = t.refresh_token.clone() else {
        all.remove(&k);
        let _ = save_all(&all);
        return Err(format!("{NEEDS_LOGIN}: o acesso venceu; entre de novo"));
    };
    let mut form = vec![
        ("grant_type", "refresh_token".to_string()),
        ("refresh_token", rt.clone()),
        ("client_id", t.client_id.clone()),
    ];
    if !t.resource.is_empty() {
        form.push(("resource", t.resource.clone()));
    }
    if let Some(s) = &t.client_secret {
        form.push(("client_secret", s.clone()));
    }
    match token_call(&t.token_endpoint, &form) {
        Ok(v) => {
            let mut n = t.clone();
            apply_token(&mut n, &v)?;
            if n.refresh_token.is_none() {
                n.refresh_token = Some(rt);
            }
            let tok = n.access_token.clone();
            all.insert(k, n);
            save_all(&all)?;
            Ok(tok)
        }
        Err(e) => {
            all.remove(&k);
            let _ = save_all(&all);
            Err(format!(
                "{NEEDS_LOGIN}: não deu para renovar o acesso ({e}); entre de novo"
            ))
        }
    }
}

fn token_call(endpoint: &str, form: &[(&str, String)]) -> Result<Value, String> {
    let pairs: Vec<(&str, &str)> = form.iter().map(|(k, v)| (*k, v.as_str())).collect();
    match agent()
        .post(endpoint)
        .set("Accept", "application/json")
        .send_form(&pairs)
    {
        Ok(r) => r.into_json::<Value>().map_err(|e| e.to_string()),
        Err(ureq::Error::Status(code, r)) => {
            let b = r.into_string().unwrap_or_default();
            let v: Value = serde_json::from_str(&b).unwrap_or(Value::Null);
            let d = v
                .get("error_description")
                .or_else(|| v.get("error"))
                .and_then(Value::as_str)
                .unwrap_or("");
            Err(format!("o servidor de login respondeu {code} {d}")
                .trim()
                .to_string())
        }
        Err(e) => Err(e.to_string()),
    }
}

fn apply_token(t: &mut Tokens, v: &Value) -> Result<(), String> {
    let at = v
        .get("access_token")
        .and_then(Value::as_str)
        .ok_or("o servidor de login não mandou o acesso")?;
    t.access_token = at.to_string();
    if let Some(r) = v.get("refresh_token").and_then(Value::as_str) {
        t.refresh_token = Some(r.to_string());
    }
    t.expires_at = v
        .get("expires_in")
        .and_then(Value::as_i64)
        .map(|s| now() + s)
        .unwrap_or(0);
    Ok(())
}

// ---------- descoberta ----------

/// (origem, caminho) de um endereco: https://a.com:8/x/y?z -> ("https://a.com:8", "/x/y")
pub fn split_url(url: &str) -> (String, String) {
    let u = url.trim();
    let start = u.find("://").map(|i| i + 3).unwrap_or(0);
    let rest = &u[start..];
    let cut = rest.find(['/', '?', '#']).unwrap_or(rest.len());
    let origin = u[..start + cut].to_string();
    let mut path = rest[cut..].to_string();
    if let Some(i) = path.find(['?', '#']) {
        path.truncate(i);
    }
    let path = path.trim_end_matches('/').to_string();
    (origin, path)
}

/// Le um parametro do cabecalho WWW-Authenticate (ex.: resource_metadata="...").
pub fn auth_param(header: &str, name: &str) -> Option<String> {
    let i = header.find(&format!("{name}="))?;
    let rest = &header[i + name.len() + 1..];
    if let Some(r) = rest.strip_prefix('"') {
        r.find('"').map(|j| r[..j].to_string())
    } else {
        Some(rest.split([',', ' ']).next().unwrap_or("").to_string())
    }
}

fn get_json(url: &str) -> Option<Value> {
    agent()
        .get(url)
        .set("Accept", "application/json")
        .call()
        .ok()?
        .into_json()
        .ok()
}

#[derive(Debug, Clone)]
pub struct Meta {
    pub authorize: String,
    pub token: String,
    pub register: Option<String>,
    pub scope: Option<String>,
    pub resource: String,
}

/// Acha onde o servidor faz o login.
pub fn discover(url: &str) -> Result<Meta, String> {
    let (origin, path) = split_url(url);
    let resource = key(url);
    // o servidor diz no 401 onde estao os dados dele
    let mut www = String::new();
    let probe = json!({"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"open-llms","version":"1"}}});
    if let Err(ureq::Error::Status(401, r)) = agent()
        .post(url)
        .set("Content-Type", "application/json")
        .set("Accept", "application/json, text/event-stream")
        .send_string(&probe.to_string())
    {
        www = r.header("WWW-Authenticate").unwrap_or("").to_string();
    }
    let mut prm_urls = Vec::new();
    if let Some(u) = auth_param(&www, "resource_metadata") {
        prm_urls.push(u);
    }
    if !path.is_empty() {
        prm_urls.push(format!(
            "{origin}/.well-known/oauth-protected-resource{path}"
        ));
    }
    prm_urls.push(format!("{origin}/.well-known/oauth-protected-resource"));
    let prm = prm_urls.iter().find_map(|u| get_json(u));
    let issuer = prm
        .as_ref()
        .and_then(|p| p.get("authorization_servers"))
        .and_then(Value::as_array)
        .and_then(|a| a.first())
        .and_then(Value::as_str)
        .map(|s| s.trim_end_matches('/').to_string())
        .unwrap_or_else(|| origin.clone());
    let mut scope = auth_param(&www, "scope");
    if scope.is_none() {
        scope = prm
            .as_ref()
            .and_then(|p| p.get("scopes_supported"))
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .filter_map(Value::as_str)
                    .collect::<Vec<_>>()
                    .join(" ")
            })
            .filter(|s| !s.is_empty());
    }
    let resource = prm
        .as_ref()
        .and_then(|p| p.get("resource"))
        .and_then(Value::as_str)
        .map(str::to_string)
        .unwrap_or(resource);
    let (io, ip) = split_url(&issuer);
    let mut as_urls = vec![
        format!("{io}/.well-known/oauth-authorization-server{ip}"),
        format!("{io}/.well-known/openid-configuration{ip}"),
    ];
    if !ip.is_empty() {
        as_urls.push(format!("{io}{ip}/.well-known/openid-configuration"));
    }
    let asm = as_urls.iter().find_map(|u| get_json(u));
    let s = |k: &str| {
        asm.as_ref()
            .and_then(|m| m.get(k))
            .and_then(Value::as_str)
            .map(str::to_string)
    };
    let meta = Meta {
        authorize: s("authorization_endpoint").unwrap_or_else(|| format!("{issuer}/authorize")),
        token: s("token_endpoint").unwrap_or_else(|| format!("{issuer}/token")),
        register: s("registration_endpoint")
            .or_else(|| asm.is_none().then(|| format!("{issuer}/register"))),
        scope,
        resource,
    };
    if prm.is_none() && asm.is_none() && www.is_empty() {
        return Err("este servidor não diz como fazer o login (não segue o padrão de login do MCP); use uma chave nos cabeçalhos".into());
    }
    Ok(meta)
}

// ---------- pequenas ajudas ----------

pub fn b64url(data: &[u8]) -> String {
    const T: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    let mut out = String::new();
    for c in data.chunks(3) {
        let n = (c[0] as u32) << 16
            | (*c.get(1).unwrap_or(&0) as u32) << 8
            | *c.get(2).unwrap_or(&0) as u32;
        let k = c.len() + 1;
        for i in 0..k {
            out.push(T[(n >> (18 - 6 * i) & 63) as usize] as char);
        }
    }
    out
}

pub fn enc(s: &str) -> String {
    let mut o = String::new();
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || b"-._~".contains(&b) {
            o.push(b as char);
        } else {
            o.push_str(&format!("%{b:02X}"));
        }
    }
    o
}

fn dec(s: &str) -> String {
    let b = s.as_bytes();
    let mut out = Vec::new();
    let mut i = 0;
    while i < b.len() {
        match b[i] {
            b'+' => out.push(b' '),
            b'%' if i + 2 < b.len() => {
                let h = std::str::from_utf8(&b[i + 1..i + 3]).ok();
                match h.and_then(|h| u8::from_str_radix(h, 16).ok()) {
                    Some(v) => {
                        out.push(v);
                        i += 2;
                    }
                    None => out.push(b'%'),
                }
            }
            c => out.push(c),
        }
        i += 1;
    }
    String::from_utf8_lossy(&out).to_string()
}

pub fn query(q: &str) -> HashMap<String, String> {
    q.split('&')
        .filter_map(|p| p.split_once('=').map(|(k, v)| (dec(k), dec(v))))
        .collect()
}

pub fn random(n: usize) -> Result<Vec<u8>, String> {
    let mut b = vec![0u8; n];
    getrandom::getrandom(&mut b).map_err(|e| e.to_string())?;
    Ok(b)
}

const DONE_PAGE: &str = "<!doctype html><meta charset=utf-8><title>Open-LLMs</title><body style=\"font-family:system-ui,sans-serif;background:#0f1115;color:#e8eaed;display:grid;place-items:center;height:100vh;margin:0\"><div style=\"text-align:center\"><h2 style=\"font-weight:600\">Pronto, você entrou.</h2><p>Pode fechar esta aba e voltar ao Open-LLMs.</p></div>";

/// Espera o navegador voltar para o endereco local (/callback) com o codigo
/// do login, por ate 5 minutos. Confere o `state` para nao aceitar respostas
/// de outro login.
pub fn wait_code(listener: std::net::TcpListener, state: &str) -> Result<String, String> {
    let q = wait_callback(listener, "/callback", state)?;
    q.get("code")
        .cloned()
        .ok_or_else(|| "o login voltou sem o código".into())
}

/// Como `wait_code`, num caminho escolhido, devolvendo tudo o que voltou.
pub fn wait_callback(
    listener: std::net::TcpListener,
    path: &str,
    state: &str,
) -> Result<HashMap<String, String>, String> {
    let prefix = format!("{path}?");
    listener.set_nonblocking(true).map_err(|e| e.to_string())?;
    let deadline = Instant::now() + Duration::from_secs(300);
    loop {
        if Instant::now() > deadline {
            return Err("o login não terminou em 5 minutos; tente de novo".into());
        }
        let (mut s, _) = match listener.accept() {
            Ok(c) => c,
            Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                std::thread::sleep(Duration::from_millis(100));
                continue;
            }
            Err(e) => return Err(e.to_string()),
        };
        let _ = s.set_nonblocking(false);
        let _ = s.set_read_timeout(Some(Duration::from_secs(5)));
        let mut line = String::new();
        let _ = BufReader::new(&s).read_line(&mut line);
        let target = line.split_whitespace().nth(1).unwrap_or("");
        let Some(q) = target.strip_prefix(prefix.as_str()) else {
            let _ = s.write_all(
                b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
            );
            continue;
        };
        let q = query(q);
        let ok = q.get("state").map(String::as_str) == Some(state);
        let page = if ok && q.contains_key("code") {
            DONE_PAGE.to_string()
        } else {
            DONE_PAGE.replace("Pronto, você entrou.", "O login não deu certo.")
        };
        let _ = s.write_all(
            format!(
                "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{page}",
                page.len()
            )
            .as_bytes(),
        );
        if let Some(e) = q.get("error") {
            let d = q.get("error_description").cloned().unwrap_or_default();
            return Err(format!("o login foi recusado: {e} {d}").trim().to_string());
        }
        if !ok {
            return Err("a resposta do login não confere (state diferente); tente de novo".into());
        }
        if !q.contains_key("code") {
            return Err("o login voltou sem o código".into());
        }
        return Ok(q);
    }
}

/// Faz o login: abre o navegador (com `open`) e espera a volta por ate 5 minutos.
pub fn login(url: &str, open: &dyn Fn(&str)) -> Result<(), String> {
    let meta = discover(url)?;
    let listener = std::net::TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let redirect = format!("http://127.0.0.1:{port}/callback");
    // registra o app no servidor de login (registro dinamico)
    let reg = meta
        .register
        .clone()
        .ok_or("o servidor de login não aceita registrar apps novos; ele precisa de um cadastro feito à mão")?;
    let body = json!({
        "client_name": "Open-LLMs",
        "redirect_uris": [redirect],
        "grant_types": ["authorization_code", "refresh_token"],
        "response_types": ["code"],
        "token_endpoint_auth_method": "none"
    });
    let client: Value = match agent()
        .post(&reg)
        .set("Content-Type", "application/json")
        .send_string(&body.to_string())
    {
        Ok(r) => r.into_json().map_err(|e| e.to_string())?,
        Err(ureq::Error::Status(c, _)) => {
            return Err(format!(
                "o servidor de login recusou o registro do app ({c})"
            ))
        }
        Err(e) => return Err(format!("não consegui falar com o servidor de login: {e}")),
    };
    let client_id = client
        .get("client_id")
        .and_then(Value::as_str)
        .ok_or("o servidor de login não mandou o id do app")?
        .to_string();
    let client_secret = client
        .get("client_secret")
        .and_then(Value::as_str)
        .map(str::to_string);
    let verifier = b64url(&random(48)?);
    let challenge = b64url(&Sha256::digest(verifier.as_bytes()));
    let state = b64url(&random(24)?);
    let mut auth = format!(
        "{}{}response_type=code&client_id={}&redirect_uri={}&code_challenge={}&code_challenge_method=S256&state={}&resource={}",
        meta.authorize,
        if meta.authorize.contains('?') { "&" } else { "?" },
        enc(&client_id),
        enc(&redirect),
        challenge,
        state,
        enc(&meta.resource)
    );
    if let Some(s) = &meta.scope {
        auth.push_str(&format!("&scope={}", enc(s)));
    }
    open(&auth);
    let code = wait_code(listener, &state)?;
    let mut form = vec![
        ("grant_type", "authorization_code".to_string()),
        ("code", code),
        ("redirect_uri", redirect),
        ("client_id", client_id.clone()),
        ("code_verifier", verifier),
        ("resource", meta.resource.clone()),
    ];
    if let Some(s) = &client_secret {
        form.push(("client_secret", s.clone()));
    }
    let v = token_call(&meta.token, &form)?;
    let mut t = Tokens {
        client_id,
        client_secret,
        token_endpoint: meta.token.clone(),
        access_token: String::new(),
        refresh_token: None,
        expires_at: 0,
        resource: meta.resource.clone(),
    };
    apply_token(&mut t, &v)?;
    let mut all = load_all();
    all.insert(key(url), t);
    save_all(&all)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ajudas() {
        assert_eq!(
            split_url("https://a.com:8/x/y/?z=1"),
            ("https://a.com:8".to_string(), "/x/y".to_string())
        );
        assert_eq!(split_url("http://h").1, "");
        assert_eq!(
            auth_param(
                r#"Bearer error="invalid_token", resource_metadata="https://a/b", scope="r w""#,
                "resource_metadata"
            )
            .unwrap(),
            "https://a/b"
        );
        assert_eq!(auth_param(r#"Bearer scope="r w""#, "scope").unwrap(), "r w");
        assert_eq!(b64url(b"hello?"), "aGVsbG8_");
        assert_eq!(b64url(b"ab"), "YWI");
        assert_eq!(enc("a b/c"), "a%20b%2Fc");
        assert_eq!(dec("a%20b+c%2F"), "a b c/");
    }
}
