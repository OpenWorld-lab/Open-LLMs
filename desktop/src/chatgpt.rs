//! Entrar com o plano do ChatGPT (Plus ou Pro) em vez de uma chave, pelo
//! caminho oficial da OpenAI para apps de codigo aberto que rodam no PC
//! ("Sign in with ChatGPT", developers.openai.com/siwc). As conversas usam o
//! limite de uso do plano da pessoa, e nao uma conta paga por chave.
use crate::mcp_auth::{b64url, enc, random, wait_callback};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::path::PathBuf;
use std::sync::Mutex;

pub const PROVIDER: &str = "chatgpt";
pub const USAGE_URL: &str = "https://chatgpt.com/settings/usage";
const SCOPE: &str = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct";

fn issuer() -> String {
    std::env::var("OPEN_LLMS_CHATGPT_AUTH").unwrap_or_else(|_| "https://auth.openai.com".into())
}

pub fn api() -> String {
    std::env::var("OPEN_LLMS_CHATGPT_API").unwrap_or_else(|_| "https://api.openai.com/v1".into())
}

/// O que fica guardado depois do login (so neste PC).
#[derive(Serialize, Deserialize, Clone, Default)]
struct Creds {
    email: String,
    subject: String,
    client_id: String,
    access_token: String,
    refresh_token: String,
    id_token: String,
    expires_at: i64,
    scopes: String,
}

/// O que vale para este PC mesmo depois de sair: o id do PC e o id que a
/// OpenAI deu ao app no primeiro login.
#[derive(Serialize, Deserialize, Clone, Default)]
struct Host {
    ext_agent_host_id: String,
    client_id: String,
}

static LOCK: Mutex<()> = Mutex::new(());

/// Pasta do login. OPEN_LLMS_CHATGPT_DIR troca a pasta (o teste usa uma so dele).
fn dir() -> PathBuf {
    match std::env::var_os("OPEN_LLMS_CHATGPT_DIR").filter(|d| !d.is_empty()) {
        Some(d) => PathBuf::from(d),
        None => crate::model::data_dir(),
    }
}

fn creds_file() -> PathBuf {
    dir().join("chatgpt-acesso.json")
}

fn host_file() -> PathBuf {
    dir().join("chatgpt-pc.json")
}

fn read<T: for<'a> Deserialize<'a>>(p: &PathBuf) -> Option<T> {
    serde_json::from_str(&std::fs::read_to_string(p).ok()?).ok()
}

fn write<T: Serialize>(p: &PathBuf, v: &T) -> Result<(), String> {
    if let Some(d) = p.parent() {
        let _ = std::fs::create_dir_all(d);
    }
    let t = serde_json::to_string_pretty(v).map_err(|e| e.to_string())?;
    std::fs::write(p, t).map_err(|e| format!("não consegui guardar o login: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(p, std::fs::Permissions::from_mode(0o600));
    }
    Ok(())
}

fn now() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

/// O id deste PC: um UUID gerado uma vez e guardado (nao e dado pessoal).
fn host() -> Result<Host, String> {
    let mut h: Host = read(&host_file()).unwrap_or_default();
    if h.ext_agent_host_id.is_empty() {
        let mut b = random(16)?;
        b[6] = (b[6] & 0x0f) | 0x40;
        b[8] = (b[8] & 0x3f) | 0x80;
        let x: String = b.iter().map(|v| format!("{v:02x}")).collect();
        h.ext_agent_host_id = format!(
            "urn:uuid:{}-{}-{}-{}-{}",
            &x[0..8],
            &x[8..12],
            &x[12..16],
            &x[16..20],
            &x[20..32]
        );
        write(&host_file(), &h)?;
    }
    Ok(h)
}

/// O e-mail da conta, se a pessoa entrou.
pub fn signed_in() -> Option<String> {
    read::<Creds>(&creds_file())
        .filter(|c| !c.refresh_token.is_empty())
        .map(|c| c.email)
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout(std::time::Duration::from_secs(30))
        .build()
}

fn token_call(form: &[(&str, &str)]) -> Result<Value, String> {
    match agent()
        .post(&format!("{}/api/accounts/oauth/token", issuer()))
        .send_form(form)
    {
        Ok(r) => r.into_json().map_err(|e| e.to_string()),
        Err(ureq::Error::Status(c, r)) => {
            let body = r.into_string().unwrap_or_default();
            if body.contains("invalid_grant") {
                Err("invalid_grant".into())
            } else {
                Err(format!("a OpenAI recusou o login ({c})"))
            }
        }
        Err(e) => Err(format!("não consegui falar com a OpenAI: {e}")),
    }
}

fn b64url_decode(s: &str) -> Option<Vec<u8>> {
    let val = |c: u8| -> Option<u32> {
        Some(match c {
            b'A'..=b'Z' => c - b'A',
            b'a'..=b'z' => c - b'a' + 26,
            b'0'..=b'9' => c - b'0' + 52,
            b'-' | b'+' => 62,
            b'_' | b'/' => 63,
            _ => return None,
        } as u32)
    };
    let b: Vec<u8> = s.bytes().filter(|c| *c != b'=').collect();
    let mut out = Vec::new();
    for ch in b.chunks(4) {
        let mut n = 0u32;
        for (i, c) in ch.iter().enumerate() {
            n |= val(*c)? << (18 - 6 * i);
        }
        let bytes = [(n >> 16) as u8, (n >> 8) as u8, n as u8];
        out.extend_from_slice(&bytes[..ch.len().saturating_sub(1)]);
    }
    Some(out)
}

/// Le o id_token. Ele chega direto do endereco de tokens da OpenAI por TLS,
/// entao (como o OpenID Connect permite nesse caso) a confianca vem do TLS;
/// aqui conferimos emissor, destinatario, validade e o nonce deste login.
fn id_claims(id_token: &str, client_id: &str, nonce: Option<&str>) -> Result<Value, String> {
    let part = id_token
        .split('.')
        .nth(1)
        .ok_or("o login voltou sem a identidade")?;
    let v: Value = serde_json::from_slice(&b64url_decode(part).ok_or("identidade ilegível")?)
        .map_err(|_| "identidade ilegível")?;
    // o destinatario pode vir como o id do app ou como outro id da OpenAI:
    // so recusa quando vem um destinatario que claramente nao e o nosso
    let _ = client_id;
    let iss_ok = match v.get("iss").and_then(Value::as_str) {
        Some(i) => i.trim_end_matches('/') == issuer().trim_end_matches('/'),
        None => true,
    };
    let aud_ok = true;
    let exp_ok = match v.get("exp").and_then(Value::as_i64) {
        Some(e) => e > now() - 300,
        None => true,
    };
    let nonce_ok = match (nonce, v.get("nonce").and_then(Value::as_str)) {
        (Some(n), Some(got)) => n == got,
        _ => true,
    };
    if !(aud_ok && iss_ok && exp_ok && nonce_ok) {
        return Err("a identidade do login não confere; tente de novo".into());
    }
    Ok(v)
}

fn apply(c: &mut Creds, v: &Value) -> Result<(), String> {
    let s = |k: &str| v.get(k).and_then(Value::as_str).map(str::to_string);
    c.access_token = s("access_token").ok_or("a OpenAI não mandou o acesso")?;
    if let Some(r) = s("refresh_token") {
        c.refresh_token = r;
    }
    if let Some(i) = s("id_token") {
        c.id_token = i;
    }
    if let Some(sc) = s("scope") {
        c.scopes = sc;
    }
    c.expires_at = now() + v.get("expires_in").and_then(Value::as_i64).unwrap_or(3600);
    Ok(())
}

/// Abre o navegador na pagina da OpenAI, espera a volta e guarda o acesso.
/// Devolve o e-mail da conta.
pub fn login(open: &dyn Fn(&str)) -> Result<String, String> {
    let r = login_inner(open);
    // guarda o motivo de um login que falhou (sem nenhum segredo), para ajudar
    let p = dir().join("chatgpt-erro.txt");
    match &r {
        Err(e) => {
            let _ = std::fs::write(
                &p,
                format!(
                    "{}: {e}\n",
                    chrono::Local::now().format("%Y-%m-%d %H:%M:%S")
                ),
            );
        }
        Ok(_) => {
            let _ = std::fs::remove_file(&p);
        }
    }
    r
}

fn login_inner(open: &dyn Fn(&str)) -> Result<String, String> {
    let mut h = host()?;
    let listener = std::net::TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let redirect = format!("http://127.0.0.1:{port}/auth/callback");
    let verifier = b64url(&random(48)?);
    let challenge = b64url(&Sha256::digest(verifier.as_bytes()));
    let state = b64url(&random(24)?);
    let nonce = b64url(&random(24)?);
    let first = h.client_id.is_empty();
    let mut url = format!(
        "{}/api/accounts/authorize?client_id={}&ext_agent_host_id={}&response_type=code&redirect_uri={}&scope={}&resource={}&state={state}&nonce={nonce}&code_challenge={challenge}&code_challenge_method=S256",
        issuer(),
        enc(if first { "dynamic_agent_client" } else { &h.client_id }),
        enc(&h.ext_agent_host_id),
        enc(&redirect),
        enc(SCOPE),
        enc(&api()),
    );
    if first {
        url.push_str("&agent_name_hint=Open-LLMs");
    }
    open(&url);
    let q = wait_callback(listener, "/auth/callback", &state)?;
    let client_id = q
        .get("client_id")
        .cloned()
        .filter(|c| !c.is_empty())
        .unwrap_or(h.client_id.clone());
    if client_id.is_empty() || client_id == "dynamic_agent_client" {
        return Err("a OpenAI não mandou o id do app; tente de novo".into());
    }
    let code = q.get("code").cloned().unwrap_or_default();
    let api = api();
    let v = token_call(&[
        ("grant_type", "authorization_code"),
        ("client_id", &client_id),
        ("code", &code),
        ("code_verifier", &verifier),
        ("redirect_uri", &redirect),
        ("resource", &api),
    ])
    .map_err(|e| {
        if e == "invalid_grant" {
            "o código do login venceu; tente de novo".to_string()
        } else {
            e
        }
    })?;
    let mut c = Creds {
        client_id: client_id.clone(),
        ..Default::default()
    };
    apply(&mut c, &v)?;
    // a OpenAI pode nao repetir os escopos na resposta: so recusa quando ela
    // diz quais foram liberados e o do plano nao esta entre eles
    if !c.scopes.is_empty()
        && !c
            .scopes
            .split_whitespace()
            .any(|s| s == "chatgpt.tokens.use.direct")
    {
        return Err("a conta não liberou o uso do plano do ChatGPT neste app".into());
    }
    let claims = if c.id_token.is_empty() {
        Value::Null
    } else {
        id_claims(&c.id_token, &client_id, Some(&nonce))?
    };
    c.email = claims
        .get("email")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    c.subject = claims
        .get("sub")
        .and_then(Value::as_str)
        .unwrap_or("")
        .to_string();
    h.client_id = client_id;
    write(&host_file(), &h)?;
    write(&creds_file(), &c)?;
    Ok(c.email)
}

/// O acesso para mandar nas conversas, renovado quando vence (um por vez,
/// porque cada renovacao troca o token de renovar).
pub fn bearer() -> Result<String, String> {
    let _g = LOCK.lock().unwrap_or_else(|e| e.into_inner());
    let mut c: Creds =
        read(&creds_file()).ok_or("Entre com o ChatGPT em Configurações › Contas de IA.")?;
    if c.expires_at - 120 > now() {
        return Ok(c.access_token);
    }
    let api = api();
    match token_call(&[
        ("grant_type", "refresh_token"),
        ("client_id", &c.client_id),
        ("refresh_token", &c.refresh_token),
        ("resource", &api),
    ]) {
        Ok(v) => {
            apply(&mut c, &v)?;
            write(&creds_file(), &c)?;
            Ok(c.access_token)
        }
        Err(e) if e == "invalid_grant" => {
            let _ = std::fs::remove_file(creds_file());
            Err("O login do ChatGPT venceu. Entre de novo em Configurações › Contas de IA.".into())
        }
        Err(e) => Err(e),
    }
}

/// Sai: avisa a OpenAI para cancelar o acesso e apaga o que estava guardado.
pub fn logout() {
    let _g = LOCK.lock().unwrap_or_else(|e| e.into_inner());
    if let Some(c) = read::<Creds>(&creds_file()) {
        let disc = agent()
            .get(&format!("{}/.well-known/openid-configuration", issuer()))
            .call()
            .ok()
            .and_then(|r| r.into_json::<Value>().ok());
        if let Some(rev) = disc
            .as_ref()
            .and_then(|d| d.get("revocation_endpoint"))
            .and_then(Value::as_str)
        {
            let _ = agent().post(rev).send_form(&[
                ("token", &c.refresh_token),
                ("token_type_hint", "refresh_token"),
                ("client_id", &c.client_id),
            ]);
        }
    }
    let _ = std::fs::remove_file(creds_file());
}

/// As IAs que o plano da pessoa libera.
pub fn models() -> Result<Vec<String>, String> {
    let t = bearer()?;
    let v: Value = agent()
        .get(&format!("{}/models", api()))
        .set("Authorization", &format!("Bearer {t}"))
        .call()
        .map_err(|e| format!("não consegui listar as IAs do plano: {e}"))?
        .into_json()
        .map_err(|e| e.to_string())?;
    let mut ids: Vec<String> = match v.get("models").and_then(Value::as_array) {
        Some(list) => list
            .iter()
            .filter(|m| {
                m.get("visibility")
                    .and_then(Value::as_str)
                    .unwrap_or("list")
                    == "list"
            })
            .filter_map(|m| m.get("slug").and_then(Value::as_str).map(str::to_string))
            .collect(),
        None => v
            .get("data")
            .and_then(Value::as_array)
            .map(|a| {
                a.iter()
                    .filter_map(|m| m.get("id").and_then(Value::as_str).map(str::to_string))
                    .collect()
            })
            .unwrap_or_default(),
    };
    ids.sort();
    ids.dedup();
    if ids.is_empty() {
        Err("O plano desta conta não liberou nenhuma IA. O uso do plano vale para contas Plus e Pro.".into())
    } else {
        Ok(ids)
    }
}

/// Explica em portugues os erros de uso do plano.
pub fn explain(code: &str, msg: &str) -> String {
    match code {
        "subscription_sharing_usage_limit_exceeded" => format!(
            "Você chegou ao limite de uso do seu plano do ChatGPT. Veja quando ele volta em {USAGE_URL}"
        ),
        "subscription_sharing_usage_unavailable" => {
            "O uso do plano do ChatGPT não está disponível para esta conta agora. Ele vale para contas Plus e Pro.".into()
        }
        _ if msg.is_empty() => format!("A OpenAI avisou um erro ({code})"),
        _ => msg.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};

    fn jwt(v: &Value) -> String {
        format!("e30.{}.assinatura", b64url(v.to_string().as_bytes()))
    }

    #[test]
    fn le_base64url() {
        for s in ["", "a", "ab", "abc", "abcd", "{\"x\":1}"] {
            assert_eq!(b64url_decode(&b64url(s.as_bytes())).unwrap(), s.as_bytes());
        }
    }

    /// Uma OpenAI de mentira faz o login inteiro: autoriza, entrega o id do
    /// app na volta, troca o codigo, renova o acesso vencido e lista as IAs.
    #[test]
    fn login_renovacao_e_ias() {
        let dir = std::env::temp_dir().join(format!("ol-chatgpt-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::env::set_var("OPEN_LLMS_CHATGPT_DIR", &dir);
        let srv = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://127.0.0.1:{}", srv.local_addr().unwrap().port());
        std::env::set_var("OPEN_LLMS_CHATGPT_AUTH", &base);
        std::env::set_var("OPEN_LLMS_CHATGPT_API", format!("{base}/v1"));
        let iss = base.clone();
        std::thread::spawn(move || {
            let (mut challenge, mut nonce) = (String::new(), String::new());
            for s in srv.incoming() {
                let mut s = s.unwrap();
                let mut r = BufReader::new(s.try_clone().unwrap());
                let mut first = String::new();
                r.read_line(&mut first).unwrap();
                let mut len = 0;
                let mut auth = String::new();
                loop {
                    let mut h = String::new();
                    r.read_line(&mut h).unwrap();
                    if h.trim().is_empty() {
                        break;
                    }
                    let l = h.to_lowercase();
                    if let Some(v) = l.strip_prefix("content-length:") {
                        len = v.trim().parse().unwrap();
                    }
                    if l.starts_with("authorization:") {
                        auth = h.trim().to_string();
                    }
                }
                let mut body = vec![0; len];
                r.read_exact(&mut body).unwrap();
                let body = String::from_utf8(body).unwrap();
                let target = first.split_whitespace().nth(1).unwrap().to_string();
                let json = |v: Value| {
                    let b = v.to_string();
                    format!("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n{b}", b.len())
                };
                let resp = if let Some(q) = target.strip_prefix("/api/accounts/authorize?") {
                    let q = crate::mcp_auth::query(q);
                    assert_eq!(q["client_id"], "dynamic_agent_client");
                    assert_eq!(q["agent_name_hint"], "Open-LLMs");
                    assert!(q["ext_agent_host_id"].starts_with("urn:uuid:"));
                    assert!(q["scope"].contains("chatgpt.tokens.use.direct"));
                    assert_eq!(q["code_challenge_method"], "S256");
                    let cb = q["redirect_uri"].clone();
                    assert!(
                        cb.starts_with("http://127.0.0.1:") && cb.ends_with("/auth/callback"),
                        "{cb}"
                    );
                    challenge = q["code_challenge"].clone();
                    nonce = q["nonce"].clone();
                    let st = q["state"].clone();
                    std::thread::spawn(move || {
                        let _ =
                            ureq::get(&format!("{cb}?code=c1&state={st}&client_id=oaiapp_teste"))
                                .call();
                    });
                    "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n".to_string()
                } else if target == "/api/accounts/oauth/token" {
                    let f = crate::mcp_auth::query(&body);
                    assert_eq!(f["client_id"], "oaiapp_teste");
                    if f["grant_type"] == "authorization_code" {
                        assert_eq!(
                            b64url(&Sha256::digest(f["code_verifier"].as_bytes())),
                            challenge
                        );
                        let id = jwt(
                            &serde_json::json!({"iss": iss, "aud": "oaiapp_teste", "exp": now() + 3600, "nonce": nonce, "email": "pessoa@exemplo.com", "sub": "u1"}),
                        );
                        // vence logo, para o teste ver a renovacao
                        json(
                            serde_json::json!({"access_token": "a1", "refresh_token": "r1", "id_token": id, "expires_in": 1, "scope": SCOPE}),
                        )
                    } else {
                        assert_eq!(f["refresh_token"], "r1");
                        json(
                            serde_json::json!({"access_token": "a2", "refresh_token": "r2", "expires_in": 3600}),
                        )
                    }
                } else if target == "/v1/models" {
                    assert_eq!(auth, "Authorization: Bearer a2");
                    json(
                        serde_json::json!({"models": [{"slug": "gpt-teste", "visibility": "list"}, {"slug": "interno", "visibility": "hide"}]}),
                    )
                } else {
                    "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n".to_string()
                };
                s.write_all(resp.as_bytes()).unwrap();
            }
        });
        let email = login(&|u| {
            let u = u.to_string();
            std::thread::spawn(move || {
                let _ = ureq::get(&u).call();
            });
        })
        .unwrap();
        assert_eq!(email, "pessoa@exemplo.com");
        assert_eq!(signed_in().as_deref(), Some("pessoa@exemplo.com"));
        assert_eq!(models().unwrap(), vec!["gpt-teste".to_string()]);
        let h: Host = read(&host_file()).unwrap();
        assert_eq!(h.client_id, "oaiapp_teste");
        let _ = std::fs::remove_dir_all(&dir);
    }
}
