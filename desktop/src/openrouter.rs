//! A IA treinadora vem da OpenRouter: login pelo navegador (sem copiar chave)
//! e a lista so das IAs abertas, que deixam usar as respostas para treinar
//! outra IA. O chat do app continua so no motor do PC.
use crate::mcp_auth::{b64url, enc, random, wait_code};
use sha2::{Digest, Sha256};

fn base() -> String {
    std::env::var("OPEN_LLMS_OPENROUTER_BASE").unwrap_or_else(|_| "https://openrouter.ai".into())
}

/// Endereco da API (formato de chat de sempre).
pub fn api() -> String {
    format!("{}/api/v1", base())
}

fn agent(secs: u64) -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(std::time::Duration::from_secs(10))
        .timeout_read(std::time::Duration::from_secs(secs))
        .build()
}

/// Entra com a conta da OpenRouter: abre o navegador na pagina de
/// autorizacao, espera a volta e troca o codigo por uma chave so deste app.
pub fn login(open: &dyn Fn(&str)) -> Result<String, String> {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let verifier = b64url(&random(48)?);
    let challenge = b64url(&Sha256::digest(verifier.as_bytes()));
    let state = b64url(&random(24)?);
    let base = base();
    open(&format!(
        "{base}/auth?callback_url={}&code_challenge={challenge}&code_challenge_method=S256&state={state}&key_label={}",
        enc(&format!("http://localhost:{port}/callback")),
        enc("Open-LLMs (treinadora)")
    ));
    let code = wait_code(listener, &state)?;
    let body = serde_json::json!({
        "code": code,
        "code_verifier": verifier,
        "code_challenge_method": "S256",
    });
    let v: serde_json::Value = match agent(30)
        .post(&format!("{base}/api/v1/auth/keys"))
        .set("Content-Type", "application/json")
        .send_string(&body.to_string())
    {
        Ok(r) => r.into_json().map_err(|e| e.to_string())?,
        Err(ureq::Error::Status(c, _)) => {
            return Err(format!("a OpenRouter recusou o login ({c}); tente de novo"))
        }
        Err(e) => return Err(format!("não consegui falar com a OpenRouter: {e}")),
    };
    v.get("key")
        .and_then(|k| k.as_str())
        .filter(|k| !k.is_empty())
        .map(str::to_string)
        .ok_or_else(|| "a OpenRouter não mandou a chave".into())
}

/// Uma IA que pode ser a treinadora.
#[derive(Clone, Debug, PartialEq)]
pub struct CoachModel {
    pub id: String,
    pub name: String,
    pub free: bool,
}

/// Da lista da OpenRouter, so as IAs abertas de texto que conversam pelo chat,
/// com contexto para as aulas. Gratuitas primeiro.
pub fn open_models(v: &serde_json::Value) -> Vec<CoachModel> {
    let mut out = Vec::new();
    for m in v
        .get("data")
        .and_then(|d| d.as_array())
        .into_iter()
        .flatten()
    {
        let s = |k: &str| m.get(k).and_then(|x| x.as_str()).unwrap_or("");
        let id = s("id");
        let open = match m.get("is_open_weight").and_then(|x| x.as_bool()) {
            Some(b) => b,
            None => !s("hugging_face_id").is_empty(),
        };
        // "~" sao apelidos que mudam de IA sozinhos; ":tee", ":batch" e outros
        // sao jeitos de rodar a mesma IA. Fica a normal e a gratuita.
        let variant = id.split_once(':').map(|x| x.1);
        if !open || id.is_empty() || id.starts_with('~') || variant.is_some_and(|v| v != "free") {
            continue;
        }
        let text_out = m
            .pointer("/architecture/output_modalities")
            .and_then(|x| x.as_array())
            .map(|a| a.iter().any(|x| x == "text"))
            .unwrap_or(true);
        let chat = m
            .get("endpoints")
            .and_then(|x| x.as_array())
            .map(|a| a.iter().any(|x| x == "/api/v1/chat/completions"))
            .unwrap_or(true);
        let ctx = m
            .get("context_length")
            .and_then(|x| x.as_u64())
            .unwrap_or(0);
        if !text_out || !chat || ctx < 16_000 {
            continue;
        }
        let price = |k: &str| {
            m.pointer(&format!("/pricing/{k}"))
                .and_then(|x| x.as_str())
                .and_then(|x| x.parse::<f64>().ok())
                .unwrap_or(1.0)
        };
        let free =
            variant == Some("free") || (price("prompt") == 0.0 && price("completion") == 0.0);
        let name = match s("name") {
            "" => id.to_string(),
            n => n.replace("(free)", "(grátis)"),
        };
        let name = if free && !name.contains("(grátis)") {
            format!("{name} (grátis)")
        } else {
            name
        };
        out.push(CoachModel {
            id: id.to_string(),
            name,
            free,
        });
    }
    out.sort_by(|a, b| {
        b.free
            .cmp(&a.free)
            .then_with(|| a.name.to_lowercase().cmp(&b.name.to_lowercase()))
    });
    out
}

/// Busca a lista da OpenRouter (aberta: nao precisa de chave).
pub fn list() -> Result<Vec<CoachModel>, String> {
    let v: serde_json::Value = agent(30)
        .get(&format!("{}/models", api()))
        .call()
        .map_err(|e| format!("não consegui buscar a lista da OpenRouter: {e}"))?
        .into_json()
        .map_err(|e| e.to_string())?;
    let l = open_models(&v);
    if l.is_empty() {
        return Err("a OpenRouter não mostrou nenhuma IA aberta agora".into());
    }
    Ok(l)
}

fn key_file() -> std::path::PathBuf {
    crate::model::data_dir().join("openrouter-treinadora.json")
}

/// A chave guardada do login (vazia se nao entrou).
pub fn saved_key() -> String {
    std::fs::read_to_string(key_file())
        .ok()
        .and_then(|t| serde_json::from_str::<serde_json::Value>(&t).ok())
        .and_then(|v| v.get("chave").and_then(|k| k.as_str()).map(String::from))
        .unwrap_or_default()
}

pub fn save_key(key: &str) -> Result<(), String> {
    let p = key_file();
    if let Some(d) = p.parent() {
        std::fs::create_dir_all(d).map_err(|e| e.to_string())?;
    }
    std::fs::write(p, serde_json::json!({ "chave": key }).to_string()).map_err(|e| e.to_string())
}

pub fn forget_key() {
    let _ = std::fs::remove_file(key_file());
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};

    #[test]
    fn so_ias_abertas_de_texto() {
        let v = serde_json::json!({"data": [
            {"id": "qwen/qwen4-35b-a3b", "name": "Qwen: Qwen4 35B", "is_open_weight": true, "context_length": 131072,
             "pricing": {"prompt": "0.00000002", "completion": "0.0000001"},
             "architecture": {"output_modalities": ["text"]}, "endpoints": ["/api/v1/chat/completions"]},
            {"id": "qwen/qwen4-35b-a3b:tee", "is_open_weight": true, "context_length": 131072},
            {"id": "liquid/lfm-3-1.7b:free", "name": "LiquidAI: LFM3 1.7B (free)", "is_open_weight": true, "context_length": 32768,
             "pricing": {"prompt": "0", "completion": "0"}},
            {"id": "anthropic/claude-fable-5.2", "is_open_weight": false, "context_length": 200000},
            {"id": "google/imagem", "is_open_weight": true, "context_length": 32768,
             "architecture": {"output_modalities": ["image"]}},
            {"id": "velha/sem-campo", "hugging_face_id": "velha/IA", "name": "Velha", "context_length": 32768},
            {"id": "~qwen/qwen-latest", "is_open_weight": true, "context_length": 131072},
            {"id": "pequena/ctx", "is_open_weight": true, "context_length": 4096}
        ]});
        let l = open_models(&v);
        let ids: Vec<_> = l.iter().map(|m| m.id.as_str()).collect();
        assert_eq!(
            ids,
            [
                "liquid/lfm-3-1.7b:free",
                "qwen/qwen4-35b-a3b",
                "velha/sem-campo"
            ]
        );
        assert!(l[0].free && !l[1].free);
        assert_eq!(l[0].name, "LiquidAI: LFM3 1.7B (grátis)");
    }

    /// Uma OpenRouter de mentira: /auth manda o navegador de volta com um
    /// codigo; /api/v1/auth/keys so da a chave se o verificador bater.
    #[test]
    fn login_da_openrouter() {
        let srv = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://127.0.0.1:{}", srv.local_addr().unwrap().port());
        std::env::set_var("OPEN_LLMS_OPENROUTER_BASE", &base);
        std::thread::spawn(move || {
            let mut challenge = String::new();
            for s in srv.incoming().take(2) {
                let mut s = s.unwrap();
                let mut r = BufReader::new(s.try_clone().unwrap());
                let mut first = String::new();
                r.read_line(&mut first).unwrap();
                let mut len = 0;
                loop {
                    let mut h = String::new();
                    r.read_line(&mut h).unwrap();
                    if h.trim().is_empty() {
                        break;
                    }
                    if let Some(v) = h.to_lowercase().strip_prefix("content-length:") {
                        len = v.trim().parse().unwrap();
                    }
                }
                let mut body = vec![0; len];
                r.read_exact(&mut body).unwrap();
                let resp = if first.starts_with("GET /auth?") {
                    let q: std::collections::HashMap<_, _> =
                        first.split_whitespace().nth(1).unwrap()[6..]
                            .split('&')
                            .filter_map(|p| p.split_once('='))
                            .map(|(k, v)| (k.to_string(), v.to_string()))
                            .collect();
                    challenge = q["code_challenge"].clone();
                    assert_eq!(q["code_challenge_method"], "S256");
                    let cb = q["callback_url"].replace("%3A", ":").replace("%2F", "/");
                    assert!(cb.starts_with("http://localhost:"), "{cb}");
                    let cb = cb.replace("localhost", "127.0.0.1");
                    let st = q["state"].clone();
                    std::thread::spawn(move || {
                        let _ = ureq::get(&format!("{cb}?code=abc&state={st}")).call();
                    });
                    "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n".to_string()
                } else {
                    let v: serde_json::Value = serde_json::from_slice(&body).unwrap();
                    assert_eq!(v["code"], "abc");
                    let ver = v["code_verifier"].as_str().unwrap();
                    assert_eq!(b64url(&Sha256::digest(ver.as_bytes())), challenge);
                    let b = r#"{"key":"sk-or-v1-teste"}"#;
                    format!("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\n\r\n{b}", b.len())
                };
                s.write_all(resp.as_bytes()).unwrap();
            }
        });
        let key = login(&|u| {
            let u = u.to_string();
            std::thread::spawn(move || {
                let _ = ureq::get(&u).call();
            });
        })
        .unwrap();
        assert_eq!(key, "sk-or-v1-teste");
    }
}
