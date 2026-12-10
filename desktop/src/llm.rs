//! Conversa com o motor do Open-LLMs neste PC (formato da API de chat), com a
//! resposta chegando pedaco por pedaco.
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
    pub base_url: String,
    pub model: String,
    pub system: String,
    /// (role, content) with role "user" or "assistant".
    pub messages: Vec<(String, String)>,
    /// Campos a mais no pedido (o motor do Open-LLMs le "open_llms").
    pub extra: Option<serde_json::Value>,
    /// Chave do servico (so a treinadora usa; o motor do PC nao pede).
    pub api_key: String,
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
    let mut msgs = vec![serde_json::json!({"role": "system", "content": req.system})];
    for (r, c) in &req.messages {
        msgs.push(serde_json::json!({"role": r, "content": c}));
    }
    let mut body = serde_json::json!({"model": req.model, "messages": msgs, "stream": true});
    if let (Some(serde_json::Value::Object(x)), Some(b)) = (&req.extra, body.as_object_mut()) {
        for (k, v) in x {
            b.insert(k.clone(), v.clone());
        }
    }
    let mut post = agent().post(&format!("{}/chat/completions", base(&req.base_url)));
    if !req.api_key.is_empty() {
        post = post
            .set("Authorization", &format!("Bearer {}", req.api_key.trim()))
            .set("X-Title", "Open-LLMs");
    }
    let result = post.send_json(body);
    let resp = match result {
        Ok(r) => r,
        Err(e) => return emit(LlmEvent::Error(describe(e))),
    };
    let reader = BufReader::new(resp.into_reader());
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
        let think = v
            .pointer("/choices/0/delta/reasoning_content")
            .or_else(|| v.pointer("/choices/0/delta/reasoning"))
            .and_then(|c| c.as_str());
        if let Some(t) = think.filter(|t| !t.is_empty()) {
            emit(LlmEvent::Think(t.to_string()));
        }
        if let Some(p) = v
            .pointer("/choices/0/delta/content")
            .and_then(|c| c.as_str())
        {
            if !p.is_empty() {
                emit(LlmEvent::Delta(p.to_string()));
            }
        }
    }
    emit(LlmEvent::Done);
}
