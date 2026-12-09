//! Contas de servicos de IA na internet: a lista dos servicos conhecidos, como
//! conferir a chave de cada um e o login de verdade do OpenRouter (pelo
//! navegador, sem a pessoa copiar chave nenhuma).
use crate::mcp_auth::{b64url, enc, random, wait_code};
use crate::model::ProviderKind;
use sha2::{Digest, Sha256};

pub struct Service {
    pub id: &'static str,
    pub name: &'static str,
    /// O que a pessoa ganha ao conectar.
    pub blurb: &'static str,
    pub kind: ProviderKind,
    pub base_url: &'static str,
    /// Onde a pessoa cria a chave.
    pub keys_url: &'static str,
    /// Como a chave costuma comecar (so para o texto de ajuda).
    pub key_hint: &'static str,
    /// Entra com a conta pelo navegador, sem copiar chave.
    pub login: bool,
    /// Logo da marca (SVG).
    pub logo: &'static [u8],
}

pub const SERVICES: &[Service] = &[
    Service {
        id: crate::chatgpt::PROVIDER,
        name: "ChatGPT",
        blurb: "Use o seu plano Plus ou Pro, sem chave",
        kind: ProviderKind::ChatGptPlan,
        base_url: "https://api.openai.com/v1",
        keys_url: crate::chatgpt::USAGE_URL,
        key_hint: "",
        login: true,
        logo: include_bytes!("../assets/logos/openai.svg"),
    },
    Service {
        id: "anthropic",
        name: "Anthropic",
        blurb: "Claude: Opus, Sonnet e Haiku, com chave da API",
        kind: ProviderKind::AnthropicMessages,
        base_url: "https://api.anthropic.com/v1",
        keys_url: "https://console.anthropic.com/settings/keys",
        key_hint: "sk-ant-…",
        login: false,
        logo: include_bytes!("../assets/logos/anthropic.svg"),
    },
    Service {
        id: "openai",
        name: "OpenAI",
        blurb: "API da OpenAI com chave, paga por uso",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://api.openai.com/v1",
        keys_url: "https://platform.openai.com/api-keys",
        key_hint: "sk-…",
        login: false,
        logo: include_bytes!("../assets/logos/openai.svg"),
    },
    Service {
        id: "gemini",
        name: "Google Gemini",
        blurb: "Gemini Pro e Flash, com cota grátis",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://generativelanguage.googleapis.com/v1beta/openai",
        keys_url: "https://aistudio.google.com/apikey",
        key_hint: "AIza…",
        login: false,
        logo: include_bytes!("../assets/logos/gemini.svg"),
    },
    Service {
        id: "openrouter",
        name: "OpenRouter",
        blurb: "Centenas de IAs com uma conta só",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://openrouter.ai/api/v1",
        keys_url: "https://openrouter.ai/keys",
        key_hint: "sk-or-…",
        login: true,
        logo: include_bytes!("../assets/logos/openrouter.svg"),
    },
    Service {
        id: crate::hf::PROVIDER,
        name: "Hugging Face",
        blurb: "IAs abertas (DeepSeek, Qwen, Llama…) com o crédito da conta HF",
        kind: ProviderKind::OpenAiCompatible,
        base_url: crate::hf::ROUTER,
        keys_url: "https://huggingface.co/settings/tokens",
        key_hint: "hf_…",
        login: true,
        logo: include_bytes!("../assets/logos/huggingface.svg"),
    },
    Service {
        id: "groq",
        name: "Groq",
        blurb: "Respostas muito rápidas, com cota grátis",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://api.groq.com/openai/v1",
        keys_url: "https://console.groq.com/keys",
        key_hint: "gsk_…",
        login: false,
        logo: include_bytes!("../assets/logos/groq.svg"),
    },
    Service {
        id: "deepseek",
        name: "DeepSeek",
        blurb: "DeepSeek V3 e R1, baratos e bons em código",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://api.deepseek.com/v1",
        keys_url: "https://platform.deepseek.com/api_keys",
        key_hint: "sk-…",
        login: false,
        logo: include_bytes!("../assets/logos/deepseek.svg"),
    },
    Service {
        id: "mistral",
        name: "Mistral",
        blurb: "Mistral Large, Medium e Codestral",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://api.mistral.ai/v1",
        keys_url: "https://console.mistral.ai/api-keys",
        key_hint: "",
        login: false,
        logo: include_bytes!("../assets/logos/mistral.svg"),
    },
    Service {
        id: "xai",
        name: "xAI",
        blurb: "Grok",
        kind: ProviderKind::OpenAiCompatible,
        base_url: "https://api.x.ai/v1",
        keys_url: "https://console.x.ai",
        key_hint: "xai-…",
        login: false,
        logo: include_bytes!("../assets/logos/xai.svg"),
    },
];

pub fn service(id: &str) -> Option<&'static Service> {
    SERVICES.iter().find(|s| s.id == id)
}

/// Tira da lista o que nao conversa (voz, imagem, embeddings...) e limpa os
/// nomes, para o menu de IAs mostrar so o que serve para o chat.
pub fn chat_models(service: &str, list: Vec<String>) -> Vec<String> {
    const NOT_CHAT: &[&str] = &[
        "embed",
        "tts",
        "whisper",
        "audio",
        "realtime",
        "transcribe",
        "image",
        "dall-e",
        "moderation",
        "search",
        "imagen",
        "aqa",
        "guard",
        "ocr",
        "veo",
        "babbage",
        "davinci",
    ];
    let mut out: Vec<String> = list
        .into_iter()
        .map(|m| m.strip_prefix("models/").map(str::to_string).unwrap_or(m))
        .filter(|m| {
            let l = m.to_lowercase();
            !NOT_CHAT.iter().any(|w| l.contains(w))
        })
        .filter(|m| match service {
            "openai" => {
                ["gpt-", "o1", "o3", "o4", "chatgpt-"]
                    .iter()
                    .any(|p| m.starts_with(p))
                    && !m.contains("codex")
                    && !m.contains("instruct")
            }
            "gemini" => m.starts_with("gemini") || m.starts_with("gemma"),
            _ => true,
        })
        .collect();
    out.sort();
    out.dedup();
    out
}

/// Explica em portugues o erro de quando a chave nao serve.
pub fn explain(e: &str) -> String {
    let l = e.to_lowercase();
    let bad_key = l.contains(" 400") && (l.contains("api key") || l.contains("api_key"));
    if l.contains(" 401") || l.contains(" 403") || bad_key {
        "A chave não foi aceita. Confira se copiou ela inteira, sem espaço no começo ou no fim."
            .into()
    } else if e.contains(" 429") {
        "O serviço diz que a cota acabou ou que houve pedidos demais. Veja o saldo da conta e tente de novo.".into()
    } else {
        e.to_string()
    }
}

/// Confere a chave e traz as IAs de chat que ela libera. O OpenRouter lista as
/// IAs ate sem chave, entao nele a chave e conferida antes num endereco que
/// exige login.
pub fn verify(
    id: &str,
    kind: ProviderKind,
    base_url: &str,
    key: &str,
) -> Result<Vec<String>, String> {
    if id == crate::hf::PROVIDER {
        // a lista de IAs do HF e aberta: a chave e conferida antes
        crate::hf::whoami(key).map_err(|e| explain(&e))?;
    }
    if id == "openrouter" {
        let a = ureq::AgentBuilder::new()
            .timeout(std::time::Duration::from_secs(15))
            .build();
        match a
            .get(&format!("{}/key", base_url.trim_end_matches('/')))
            .set("Authorization", &format!("Bearer {}", key.trim()))
            .call()
        {
            Ok(_) => {}
            Err(ureq::Error::Status(c, _)) => {
                return Err(explain(&format!("O servidor respondeu {c}")))
            }
            Err(e) => return Err(format!("Não consegui falar com o OpenRouter: {e}")),
        }
    }
    let list = crate::llm::list_models(kind, base_url, key).map_err(|e| explain(&e))?;
    let list = chat_models(id, list);
    if list.is_empty() {
        return Err("A conta não liberou nenhuma IA de conversa.".into());
    }
    Ok(list)
}

fn openrouter_base() -> String {
    std::env::var("OPEN_LLMS_OPENROUTER_BASE").unwrap_or_else(|_| "https://openrouter.ai".into())
}

/// Entra com a conta do OpenRouter: abre o navegador na pagina de
/// autorizacao, espera a volta e troca o codigo por uma chave so deste app.
pub fn openrouter_login(open: &dyn Fn(&str)) -> Result<String, String> {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let verifier = b64url(&random(48)?);
    let challenge = b64url(&Sha256::digest(verifier.as_bytes()));
    let state = b64url(&random(24)?);
    let base = openrouter_base();
    open(&format!(
        "{base}/auth?callback_url={}&code_challenge={challenge}&code_challenge_method=S256&state={state}&key_label={}",
        enc(&format!("http://localhost:{port}/callback")),
        enc("Open-LLMs")
    ));
    let code = wait_code(listener, &state)?;
    let body = serde_json::json!({
        "code": code,
        "code_verifier": verifier,
        "code_challenge_method": "S256",
    });
    let a = ureq::AgentBuilder::new()
        .timeout(std::time::Duration::from_secs(30))
        .build();
    let v: serde_json::Value = match a
        .post(&format!("{base}/api/v1/auth/keys"))
        .set("Content-Type", "application/json")
        .send_string(&body.to_string())
    {
        Ok(r) => r.into_json().map_err(|e| e.to_string())?,
        Err(ureq::Error::Status(c, _)) => {
            return Err(format!("o OpenRouter recusou o login ({c}); tente de novo"))
        }
        Err(e) => return Err(format!("não consegui falar com o OpenRouter: {e}")),
    };
    v.get("key")
        .and_then(|k| k.as_str())
        .filter(|k| !k.is_empty())
        .map(str::to_string)
        .ok_or_else(|| "o OpenRouter não mandou a chave".into())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufRead, BufReader, Read, Write};

    #[test]
    fn so_ias_de_chat() {
        let l = |v: &[&str]| v.iter().map(|s| s.to_string()).collect::<Vec<_>>();
        assert_eq!(
            chat_models(
                "openai",
                l(&[
                    "gpt-4o",
                    "text-embedding-3-small",
                    "tts-1",
                    "o3",
                    "dall-e-3",
                    "gpt-4o-realtime-preview",
                    "whisper-1"
                ])
            ),
            l(&["gpt-4o", "o3"])
        );
        assert_eq!(
            chat_models(
                "gemini",
                l(&[
                    "models/gemini-2.5-pro",
                    "models/text-embedding-004",
                    "models/imagen-3.0",
                    "models/gemini-2.5-flash"
                ])
            ),
            l(&["gemini-2.5-flash", "gemini-2.5-pro"])
        );
        assert_eq!(
            chat_models("groq", l(&["llama-3.3-70b", "whisper-large-v3"])),
            l(&["llama-3.3-70b"])
        );
    }

    #[test]
    fn todo_servico_tem_endereco_seguro() {
        for s in SERVICES {
            assert!(
                s.base_url.starts_with("https://") && s.keys_url.starts_with("https://"),
                "{}",
                s.id
            );
        }
    }

    /// Nos servicos de verdade, uma chave inventada tem que ser recusada com
    /// a explicacao em portugues (precisa de internet: cargo test -- --ignored).
    #[test]
    #[ignore]
    fn chave_errada_e_recusada_de_verdade() {
        for s in SERVICES
            .iter()
            .filter(|s| s.kind != ProviderKind::ChatGptPlan)
        {
            let e = verify(s.id, s.kind, s.base_url, "chave-inventada-123").unwrap_err();
            println!("{}: {e}", s.id);
            assert!(e.starts_with("A chave não foi aceita"), "{}: {e}", s.id);
        }
    }

    /// Um OpenRouter de mentira: /auth manda o navegador de volta com um
    /// codigo; /api/v1/auth/keys so da a chave se o verificador bater.
    #[test]
    fn login_do_openrouter() {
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
                    // o "navegador" segue para o endereco local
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
        let key = openrouter_login(&|u| {
            let u = u.to_string();
            std::thread::spawn(move || {
                let _ = ureq::get(&u).call();
            });
        })
        .unwrap();
        assert_eq!(key, "sk-or-v1-teste");
    }
}
