//! Entrar com a conta do Hugging Face (login oficial OAuth do HF, com PKCE)
//! para usar as IAs servidas pelo HF ("Inference Providers") com o credito
//! da conta da pessoa, sem copiar chave.
use crate::mcp_auth::{b64url, enc, random, wait_callback};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::path::PathBuf;
use std::sync::Mutex;

pub const PROVIDER: &str = "huggingface";
pub const ROUTER: &str = "https://router.huggingface.co/v1";
/// O id publico do app Open-LLMs no Hugging Face (nao e segredo).
const CLIENT_ID: &str = "86e72894-0fc1-47c9-a2e8-160e705bc946";
const SCOPE: &str = "openid profile inference-api";

fn hub() -> String {
    std::env::var("OPEN_LLMS_HF_HUB").unwrap_or_else(|_| "https://huggingface.co".into())
}

fn client_id() -> String {
    std::env::var("OPEN_LLMS_HF_CLIENT_ID").unwrap_or_else(|_| CLIENT_ID.into())
}

/// O login pelo navegador so existe quando o app esta registrado no HF.
pub fn can_login() -> bool {
    !client_id().is_empty()
}

#[derive(Serialize, Deserialize, Clone, Default)]
struct Creds {
    user: String,
    access_token: String,
    refresh_token: String,
    expires_at: i64,
}

static LOCK: Mutex<()> = Mutex::new(());

fn file() -> PathBuf {
    match std::env::var_os("OPEN_LLMS_HF_DIR").filter(|d| !d.is_empty()) {
        Some(d) => PathBuf::from(d),
        None => crate::model::data_dir(),
    }
    .join("huggingface-acesso.json")
}

fn now() -> i64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

fn save(c: &Creds) -> Result<(), String> {
    let p = file();
    if let Some(d) = p.parent() {
        let _ = std::fs::create_dir_all(d);
    }
    let t = serde_json::to_string_pretty(c).map_err(|e| e.to_string())?;
    std::fs::write(&p, t).map_err(|e| format!("não consegui guardar o login: {e}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o600));
    }
    Ok(())
}

fn load() -> Option<Creds> {
    serde_json::from_str(&std::fs::read_to_string(file()).ok()?).ok()
}

/// O nome da conta, se a pessoa entrou.
pub fn signed_in() -> Option<String> {
    load()
        .filter(|c| !c.access_token.is_empty())
        .map(|c| c.user)
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout(std::time::Duration::from_secs(30))
        .build()
}

fn token_call(form: &[(&str, &str)]) -> Result<Value, String> {
    match agent()
        .post(&format!("{}/oauth/token", hub()))
        .send_form(form)
    {
        Ok(r) => r.into_json().map_err(|e| e.to_string()),
        Err(ureq::Error::Status(c, r)) => {
            let body = r.into_string().unwrap_or_default();
            if body.contains("invalid_grant") {
                Err("invalid_grant".into())
            } else {
                Err(format!("o Hugging Face recusou o login ({c})"))
            }
        }
        Err(e) => Err(format!("não consegui falar com o Hugging Face: {e}")),
    }
}

fn apply(c: &mut Creds, v: &Value) -> Result<(), String> {
    let s = |k: &str| v.get(k).and_then(Value::as_str).map(str::to_string);
    c.access_token = s("access_token").ok_or("o Hugging Face não mandou o acesso")?;
    if let Some(r) = s("refresh_token") {
        c.refresh_token = r;
    }
    c.expires_at = match v.get("expires_in").and_then(Value::as_i64) {
        Some(e) => now() + e,
        None => 0, // sem validade informada
    };
    Ok(())
}

/// O nome da conta dona do acesso (tambem confere se o acesso vale).
pub fn whoami(token: &str) -> Result<String, String> {
    match agent()
        .get(&format!("{}/api/whoami-v2", hub()))
        .set("Authorization", &format!("Bearer {}", token.trim()))
        .call()
    {
        Ok(r) => {
            let v: Value = r.into_json().map_err(|e| e.to_string())?;
            Ok(v.get("name")
                .and_then(Value::as_str)
                .unwrap_or("")
                .to_string())
        }
        Err(ureq::Error::Status(c, _)) => Err(format!("O servidor respondeu {c}")),
        Err(e) => Err(format!("Não consegui falar com o Hugging Face: {e}")),
    }
}

/// Abre o navegador no login do Hugging Face, espera a volta e guarda o acesso.
/// Devolve o nome da conta.
pub fn login(open: &dyn Fn(&str)) -> Result<String, String> {
    let cid = client_id();
    if cid.is_empty() {
        return Err(
            "o login pelo Hugging Face ainda não está liberado neste app; cole uma chave".into(),
        );
    }
    let listener = std::net::TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let redirect = format!("http://127.0.0.1:{port}/callback");
    let verifier = b64url(&random(48)?);
    let challenge = b64url(&Sha256::digest(verifier.as_bytes()));
    let state = b64url(&random(24)?);
    open(&format!(
        "{}/oauth/authorize?client_id={}&redirect_uri={}&response_type=code&scope={}&state={state}&code_challenge={challenge}&code_challenge_method=S256",
        hub(),
        enc(&cid),
        enc(&redirect),
        enc(SCOPE),
    ));
    let q = wait_callback(listener, "/callback", &state)?;
    let code = q.get("code").cloned().unwrap_or_default();
    let v = token_call(&[
        ("grant_type", "authorization_code"),
        ("client_id", &cid),
        ("code", &code),
        ("code_verifier", &verifier),
        ("redirect_uri", &redirect),
    ])
    .map_err(|e| {
        if e == "invalid_grant" {
            "o código do login venceu; tente de novo".into()
        } else {
            e
        }
    })?;
    let mut c = Creds::default();
    apply(&mut c, &v)?;
    c.user = whoami(&c.access_token).unwrap_or_default();
    let _g = LOCK.lock().unwrap_or_else(|e| e.into_inner());
    save(&c)?;
    Ok(c.user)
}

/// O acesso para as conversas, renovado quando vence.
pub fn bearer() -> Result<String, String> {
    let _g = LOCK.lock().unwrap_or_else(|e| e.into_inner());
    let mut c = load().ok_or("Entre com o Hugging Face em Configurações › Contas de IA.")?;
    if c.expires_at == 0 || c.expires_at - 120 > now() {
        return Ok(c.access_token);
    }
    let expired = "O login do Hugging Face venceu. Entre de novo em Configurações › Contas de IA.";
    if c.refresh_token.is_empty() {
        return Err(expired.into());
    }
    let cid = client_id();
    match token_call(&[
        ("grant_type", "refresh_token"),
        ("client_id", &cid),
        ("refresh_token", &c.refresh_token),
    ]) {
        Ok(v) => {
            apply(&mut c, &v)?;
            save(&c)?;
            Ok(c.access_token)
        }
        Err(e) if e == "invalid_grant" => {
            let _ = std::fs::remove_file(file());
            Err(expired.into())
        }
        Err(e) => Err(e),
    }
}

/// A chave para mandar ao servidor: a colada, ou o acesso do login do HF.
pub fn key_for(base_url: &str, api_key: &str) -> Result<String, String> {
    if api_key.trim().is_empty() && base_url.trim_end_matches('/') == ROUTER {
        bearer()
    } else {
        Ok(api_key.to_string())
    }
}

/// Sai: apaga o acesso guardado.
pub fn logout() {
    let _g = LOCK.lock().unwrap_or_else(|e| e.into_inner());
    let _ = std::fs::remove_file(file());
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};

    /// Um Hugging Face de mentira: autoriza, troca o codigo (conferindo o
    /// PKCE), renova o acesso vencido e diz de quem e a conta.
    #[test]
    fn login_e_renovacao() {
        let dir = std::env::temp_dir().join(format!("ol-hf-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::env::set_var("OPEN_LLMS_HF_DIR", &dir);
        std::env::set_var("OPEN_LLMS_HF_CLIENT_ID", "app-teste");
        let srv = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        std::env::set_var(
            "OPEN_LLMS_HF_HUB",
            format!("http://127.0.0.1:{}", srv.local_addr().unwrap().port()),
        );
        std::thread::spawn(move || {
            let mut challenge = String::new();
            for s in srv.incoming() {
                let mut s = s.unwrap();
                let mut r = BufReader::new(s.try_clone().unwrap());
                let mut first = String::new();
                r.read_line(&mut first).unwrap();
                let (mut len, mut auth) = (0, String::new());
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
                let resp = if let Some(q) = target.strip_prefix("/oauth/authorize?") {
                    let q = crate::mcp_auth::query(q);
                    assert_eq!(q["client_id"], "app-teste");
                    assert!(q["scope"].contains("inference-api"));
                    challenge = q["code_challenge"].clone();
                    let (cb, st) = (q["redirect_uri"].clone(), q["state"].clone());
                    std::thread::spawn(move || {
                        let _ = ureq::get(&format!("{cb}?code=c1&state={st}")).call();
                    });
                    "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n".to_string()
                } else if target == "/oauth/token" {
                    let f = crate::mcp_auth::query(&body);
                    if f["grant_type"] == "authorization_code" {
                        assert_eq!(
                            b64url(&Sha256::digest(f["code_verifier"].as_bytes())),
                            challenge
                        );
                        json(
                            serde_json::json!({"access_token": "h1", "refresh_token": "r1", "expires_in": 1}),
                        )
                    } else {
                        assert_eq!(f["refresh_token"], "r1");
                        json(
                            serde_json::json!({"access_token": "h2", "refresh_token": "r2", "expires_in": 3600}),
                        )
                    }
                } else if target == "/api/whoami-v2" {
                    assert!(
                        auth.ends_with("Bearer h1") || auth.ends_with("Bearer h2"),
                        "{auth}"
                    );
                    json(serde_json::json!({"name": "pessoa-teste"}))
                } else {
                    "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n".to_string()
                };
                s.write_all(resp.as_bytes()).unwrap();
            }
        });
        let user = login(&|u| {
            let u = u.to_string();
            std::thread::spawn(move || {
                let _ = ureq::get(&u).call();
            });
        })
        .unwrap();
        assert_eq!(user, "pessoa-teste");
        assert_eq!(signed_in().as_deref(), Some("pessoa-teste"));
        // o acesso venceu: renova sozinho
        assert_eq!(key_for(ROUTER, "").unwrap(), "h2");
        // chave colada passa direto
        assert_eq!(key_for(ROUTER, "hf_colada").unwrap(), "hf_colada");
        logout();
        assert!(signed_in().is_none());
        let _ = std::fs::remove_dir_all(&dir);
    }
}
