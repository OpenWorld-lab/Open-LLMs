//! Conversa com as IAs: o motor do Open-LLMs neste PC, servidores no formato
//! da API de chat (OpenAI, OpenRouter, llama.cpp...) e a API de mensagens da
//! Anthropic, com a resposta chegando pedaco por pedaco.
use crate::model::ProviderKind;
use std::io::{BufRead, BufReader};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

pub enum LlmEvent {
    Delta(String),
    /// Raciocinio (o que a IA pensa antes de responder).
    Think(String),
    /// O que esta acontecendo antes da resposta: baixando, carregando.
    Status {
        label: String,
        done: u64,
        total: u64,
    },
    /// Numeros do fim: tokens por segundo e tokens gerados.
    Stats {
        tok_s: f64,
        tokens: u64,
    },
    Done,
    Error(String),
    /// O que a IA fez por dentro para escrever uma palavra (motor do Open-LLMs).
    Brain(Box<crate::brain::Step>),
}

#[derive(Clone)]
pub struct ChatRequest {
    pub kind: ProviderKind,
    pub base_url: String,
    pub api_key: String,
    pub model: String,
    pub system: String,
    /// (role, content) with role "user" or "assistant".
    pub messages: Vec<(String, String)>,
    /// Campos a mais no pedido (o motor do Open-LLMs le "open_llms").
    pub extra: Option<serde_json::Value>,
}

fn base(url: &str) -> String {
    url.trim().trim_end_matches('/').to_string()
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(std::time::Duration::from_secs(10))
        .timeout_read(std::time::Duration::from_secs(600))
        .build()
}

fn describe(e: ureq::Error) -> String {
    match e {
        ureq::Error::Status(code, resp) => {
            let body = resp.into_string().unwrap_or_default();
            let msg = serde_json::from_str::<serde_json::Value>(&body)
                .ok()
                .and_then(|v| {
                    v.pointer("/error/message")
                        .or_else(|| v.get("error"))
                        .or_else(|| v.get("message"))
                        .map(|m| {
                            m.as_str()
                                .map(|s| s.to_string())
                                .unwrap_or_else(|| m.to_string())
                        })
                })
                .unwrap_or(body);
            format!(
                "O servidor respondeu {code}: {}",
                msg.chars().take(600).collect::<String>()
            )
        }
        ureq::Error::Transport(t) => format!("Não consegui falar com o servidor da IA: {t}"),
    }
}

/// Streams a reply, calling `emit` for every piece. Stops early when `cancel` is set.
pub fn stream_chat(req: ChatRequest, cancel: Arc<AtomicBool>, mut emit: impl FnMut(LlmEvent)) {
    if req.kind == ProviderKind::ChatGptPlan {
        return stream_responses(req, cancel, emit);
    }
    let a = agent();
    let result = match req.kind {
        ProviderKind::OpenAiCompatible => {
            let mut msgs = vec![serde_json::json!({"role": "system", "content": req.system})];
            for (r, c) in &req.messages {
                msgs.push(serde_json::json!({"role": r, "content": c}));
            }
            let mut body =
                serde_json::json!({"model": req.model, "messages": msgs, "stream": true});
            if let (Some(serde_json::Value::Object(x)), Some(b)) =
                (&req.extra, body.as_object_mut())
            {
                for (k, v) in x {
                    b.insert(k.clone(), v.clone());
                }
            }
            let mut r = a.post(&format!("{}/chat/completions", base(&req.base_url)));
            let key = match crate::hf::key_for(&req.base_url, &req.api_key) {
                Ok(k) => k,
                Err(e) => return emit(LlmEvent::Error(e)),
            };
            if !key.trim().is_empty() {
                r = r.set("Authorization", &format!("Bearer {}", key.trim()));
            }
            r.send_json(body)
        }
        ProviderKind::AnthropicMessages => {
            let msgs: Vec<_> = req
                .messages
                .iter()
                .map(|(r, c)| serde_json::json!({"role": r, "content": c}))
                .collect();
            let body = serde_json::json!({"model": req.model, "system": req.system, "messages": msgs,
                "max_tokens": 8192, "stream": true});
            a.post(&format!("{}/messages", base(&req.base_url)))
                .set("x-api-key", req.api_key.trim())
                .set("anthropic-version", "2023-06-01")
                .send_json(body)
        }
        ProviderKind::ChatGptPlan => unreachable!(),
    };
    let resp = match result {
        Ok(r) => r,
        Err(e) => return emit(LlmEvent::Error(describe(e))),
    };
    let reader = BufReader::new(resp.into_reader());
    let mut got_any = false;
    for line in reader.lines() {
        if cancel.load(Ordering::Relaxed) {
            break;
        }
        let line = match line {
            Ok(l) => l,
            Err(e) => {
                return emit(LlmEvent::Error(format!(
                    "A resposta foi cortada no meio: {e}"
                )))
            }
        };
        let Some(data) = line.strip_prefix("data:") else {
            continue;
        };
        let data = data.trim();
        if data == "[DONE]" {
            break;
        }
        let Ok(v) = serde_json::from_str::<serde_json::Value>(data) else {
            continue;
        };
        if let Some(err) = v.get("error") {
            return emit(LlmEvent::Error(
                err.get("message")
                    .and_then(|m| m.as_str())
                    .unwrap_or("A IA avisou um erro")
                    .to_string(),
            ));
        }
        if let Some(x) = v.get("open_llms") {
            if let Some(c) = x.get("cerebro") {
                if let Ok(s) = serde_json::from_value::<crate::brain::Step>(c.clone()) {
                    emit(LlmEvent::Brain(Box::new(s)));
                }
            }
            if let Some(label) = x.get("status").and_then(|s| s.as_str()) {
                let n = |k: &str| x.get(k).and_then(|v| v.as_u64()).unwrap_or(0);
                emit(LlmEvent::Status {
                    label: label.to_string(),
                    done: n("feito"),
                    total: n("total"),
                });
            }
            if let Some(t) = x.get("tok_s").and_then(|v| v.as_f64()) {
                let tokens = v
                    .pointer("/usage/completion_tokens")
                    .and_then(|v| v.as_u64())
                    .unwrap_or(0);
                emit(LlmEvent::Stats { tok_s: t, tokens });
            }
        }
        if let ProviderKind::OpenAiCompatible = req.kind {
            let think = v
                .pointer("/choices/0/delta/reasoning_content")
                .or_else(|| v.pointer("/choices/0/delta/reasoning"))
                .and_then(|c| c.as_str());
            if let Some(t) = think.filter(|t| !t.is_empty()) {
                got_any = true;
                emit(LlmEvent::Think(t.to_string()));
            }
        } else if let Some(t) = v.pointer("/delta/thinking").and_then(|c| c.as_str()) {
            got_any = true;
            emit(LlmEvent::Think(t.to_string()));
        }
        let piece = match req.kind {
            ProviderKind::OpenAiCompatible => v
                .pointer("/choices/0/delta/content")
                .and_then(|c| c.as_str()),
            ProviderKind::AnthropicMessages => v.pointer("/delta/text").and_then(|c| c.as_str()),
            ProviderKind::ChatGptPlan => None,
        };
        if let Some(p) = piece {
            if !p.is_empty() {
                got_any = true;
                emit(LlmEvent::Delta(p.to_string()));
            }
        }
    }
    let _ = got_any;
    emit(LlmEvent::Done);
}

/// Conversa usando o plano do ChatGPT: API Responses da OpenAI com o acesso
/// do login, sempre em pedacos e sem guardar nada la (store: false).
fn stream_responses(req: ChatRequest, cancel: Arc<AtomicBool>, mut emit: impl FnMut(LlmEvent)) {
    let token = match crate::chatgpt::bearer() {
        Ok(t) => t,
        Err(e) => return emit(LlmEvent::Error(e)),
    };
    let input: Vec<_> = req
        .messages
        .iter()
        .map(|(r, c)| serde_json::json!({"role": r, "content": c}))
        .collect();
    let mut body =
        serde_json::json!({"model": req.model, "input": input, "store": false, "stream": true});
    if !req.system.trim().is_empty() {
        body["instructions"] = serde_json::Value::String(req.system.clone());
    }
    let resp = match agent()
        .post(&format!("{}/responses", base(&req.base_url)))
        .set("Authorization", &format!("Bearer {token}"))
        .send_json(body)
    {
        Ok(r) => r,
        Err(e) => return emit(LlmEvent::Error(describe(e))),
    };
    for line in BufReader::new(resp.into_reader()).lines() {
        if cancel.load(Ordering::Relaxed) {
            break;
        }
        let line = match line {
            Ok(l) => l,
            Err(e) => {
                return emit(LlmEvent::Error(format!(
                    "A resposta foi cortada no meio: {e}"
                )))
            }
        };
        let Some(data) = line.strip_prefix("data:") else {
            continue;
        };
        let Ok(v) = serde_json::from_str::<serde_json::Value>(data.trim()) else {
            continue;
        };
        let s = |p: &str| {
            v.pointer(p)
                .and_then(|x| x.as_str())
                .unwrap_or("")
                .to_string()
        };
        match v.get("type").and_then(|t| t.as_str()).unwrap_or("") {
            "response.output_text.delta" => emit(LlmEvent::Delta(s("/delta"))),
            "response.reasoning_summary_text.delta" | "response.reasoning_text.delta" => {
                emit(LlmEvent::Think(s("/delta")))
            }
            "response.completed" => {
                let tokens = v
                    .pointer("/response/usage/output_tokens")
                    .and_then(|x| x.as_u64())
                    .unwrap_or(0);
                if tokens > 0 {
                    emit(LlmEvent::Stats { tok_s: 0.0, tokens });
                }
                break;
            }
            "response.failed" => {
                return emit(LlmEvent::Error(crate::chatgpt::explain(
                    &s("/response/error/code"),
                    &s("/response/error/message"),
                )))
            }
            "response.incomplete" => {
                emit(LlmEvent::Delta(
                    "\n\n_(a resposta parou antes do fim)_".into(),
                ));
                break;
            }
            "error" => {
                let code = if s("/code").is_empty() {
                    s("/error/code")
                } else {
                    s("/code")
                };
                let msg = if s("/message").is_empty() {
                    s("/error/message")
                } else {
                    s("/message")
                };
                return emit(LlmEvent::Error(crate::chatgpt::explain(&code, &msg)));
            }
            _ => {}
        }
    }
    emit(LlmEvent::Done);
}

/// Asks a provider which models it offers.
pub fn list_models(
    kind: ProviderKind,
    base_url: &str,
    api_key: &str,
) -> Result<Vec<String>, String> {
    if kind == ProviderKind::ChatGptPlan {
        return crate::chatgpt::models();
    }
    let a = ureq::AgentBuilder::new()
        .timeout(std::time::Duration::from_secs(15))
        .build();
    let url = match kind {
        // a Anthropic manda de 20 em 20 se ninguem pedir mais
        ProviderKind::AnthropicMessages => format!("{}/models?limit=1000", base(base_url)),
        _ => format!("{}/models", base(base_url)),
    };
    let mut r = a.get(&url);
    match kind {
        ProviderKind::OpenAiCompatible => {
            let key = crate::hf::key_for(base_url, api_key)?;
            if !key.trim().is_empty() {
                r = r.set("Authorization", &format!("Bearer {}", key.trim()));
            }
        }
        ProviderKind::AnthropicMessages => {
            r = r
                .set("x-api-key", api_key.trim())
                .set("anthropic-version", "2023-06-01");
        }
        ProviderKind::ChatGptPlan => {}
    }
    let v: serde_json::Value = r
        .call()
        .map_err(describe)?
        .into_json()
        .map_err(|e| e.to_string())?;
    let mut ids: Vec<String> = v
        .get("data")
        .and_then(|d| d.as_array())
        .map(|a| {
            a.iter()
                .filter_map(|m| m.get("id").and_then(|i| i.as_str()).map(String::from))
                .collect()
        })
        .unwrap_or_default();
    ids.sort();
    ids.dedup();
    if ids.is_empty() {
        Err("O servidor não listou nenhuma IA.".into())
    } else {
        Ok(ids)
    }
}
