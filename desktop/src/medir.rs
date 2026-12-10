//! Teste do agente: tarefas de verdade numa pasta vazia, com o mesmo laco do
//! app (instrucoes, comandos, passos e relatorio), aprovando tudo sozinho.
//!
//! OPEN_LLMS_MEDIR_MOTOR=http://127.0.0.1:porta/v1 OPEN_LLMS_MEDIR_IAS=ia1,ia2
//! cargo test --release medir_agente -- --ignored --nocapture
//! Opcional: OPEN_LLMS_MEDIR_TAREFAS=ola,contar, OPEN_LLMS_MEDIR_SAIDA=pasta
//! (guarda cada conversa e um resultados.jsonl) e OPEN_LLMS_MEDIR_COM=llama.cpp
//! (a mesma IA pelo llama.cpp, que le o pedido mais rapido).
use crate::agent::{agent_system, chat_history, reply_commands, run_step, tool_report};
use crate::llm::{self, ChatRequest, LlmEvent};
use crate::model::{AgentMode, CmdStatus, Message, Prompts, Role};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

struct Tarefa {
    nome: &'static str,
    pedido: &'static str,
    preparar: fn(&Path),
    /// Confere a pasta e a resposta final.
    conferir: fn(&Path, &str) -> bool,
}

fn escrever(dir: &Path, nome: &str, texto: &str) {
    let p = dir.join(nome);
    if let Some(d) = p.parent() {
        std::fs::create_dir_all(d).unwrap();
    }
    std::fs::write(p, texto).unwrap();
}

fn ler(dir: &Path, nome: &str) -> String {
    std::fs::read_to_string(dir.join(nome)).unwrap_or_default()
}

fn python(dir: &Path, args: &[&str]) -> String {
    let out = std::process::Command::new("python")
        .args(args)
        .current_dir(dir)
        .env("PYTHONIOENCODING", "utf-8")
        .output();
    match out {
        Ok(o) => format!(
            "{}{}",
            String::from_utf8_lossy(&o.stdout),
            String::from_utf8_lossy(&o.stderr)
        ),
        Err(_) => String::new(),
    }
}

fn nada(_: &Path) {}

const NOMES: &str = "Marina\nCarlos\nBeatriz\nAndré\nFernanda\nDaniel\nGabriela\nEduardo\n";
const README: &str = "# Calculadora\n\nUma calculadora simples em Python.\n\n## Como usar\n\nRode `python calc.py`.\n";
const TEXTO: &str = "O vento soprava forte na praia naquela manhã de inverno e os barcos \
ficaram no porto esperando o mar acalmar enquanto os pescadores consertavam as redes \
e contavam histórias antigas sobre tempestades e viagens longas";

fn tarefas() -> Vec<Tarefa> {
    vec![
        Tarefa {
            nome: "ola",
            pedido: "Crie um arquivo ola.py que imprime exatamente: Olá, mundo! Depois rode ele para conferir.",
            preparar: nada,
            conferir: |d, _| python(d, &["ola.py"]).contains("Olá, mundo!"),
        },
        Tarefa {
            nome: "contar",
            pedido: "Quantas linhas tem o arquivo dados.txt? Responda com o número.",
            preparar: |d| {
                let t: String = (1..=137).map(|i| format!("registro {i}\n")).collect();
                escrever(d, "dados.txt", &t)
            },
            conferir: |_, r| r.contains("137"),
        },
        Tarefa {
            nome: "corrigir",
            pedido: "O teste.py está falhando. Ache o erro em soma.py e corrija; rode o teste para conferir.",
            preparar: |d| {
                escrever(d, "soma.py", "def soma(a, b):\n    return a - b\n");
                escrever(d, "teste.py", "from soma import soma\n\nassert soma(2, 3) == 5\nassert soma(-1, 1) == 0\nprint(\"ok\")\n");
            },
            conferir: |d, _| {
                ler(d, "teste.py").contains("assert soma(2, 3) == 5")
                    && python(d, &["teste.py"]).trim() == "ok"
            },
        },
        Tarefa {
            nome: "pastas",
            pedido: "Crie a pasta notas com três arquivos: a.txt, b.txt e c.txt. Cada um contém só a própria letra (a, b ou c).",
            preparar: nada,
            conferir: |d, _| {
                ["a", "b", "c"]
                    .iter()
                    .all(|l| ler(d, &format!("notas/{l}.txt")).trim() == *l)
            },
        },
        Tarefa {
            nome: "ordenar",
            pedido: "Crie o arquivo ordenados.txt com os nomes de nomes.txt em ordem alfabética, um por linha.",
            preparar: |d| escrever(d, "nomes.txt", NOMES),
            conferir: |d, _| {
                let mut v: Vec<&str> = NOMES.lines().collect();
                v.sort();
                let got: Vec<String> = ler(d, "ordenados.txt")
                    .lines()
                    .map(|l| l.trim().to_string())
                    .filter(|l| !l.is_empty())
                    .collect();
                got == v
            },
        },
        Tarefa {
            nome: "json",
            pedido: "Em que porta o servidor está configurado no config.json?",
            preparar: |d| {
                escrever(
                    d,
                    "config.json",
                    "{\n  \"nome\": \"loja\",\n  \"servidor\": {\n    \"host\": \"0.0.0.0\",\n    \"porta\": 8443,\n    \"tls\": true\n  },\n  \"banco\": {\n    \"porta\": 5432\n  }\n}\n",
                )
            },
            conferir: |_, r| r.contains("8443"),
        },
        Tarefa {
            nome: "maior",
            pedido: "Qual é o maior arquivo da pasta relatorios? Diga o nome dele.",
            preparar: |d| {
                escrever(d, "relatorios/janeiro.txt", &"x".repeat(1200));
                escrever(d, "relatorios/fevereiro.txt", &"x".repeat(5300));
                escrever(d, "relatorios/marco.txt", &"x".repeat(800));
                escrever(d, "relatorios/abril.txt", &"x".repeat(2100));
            },
            conferir: |_, r| r.to_lowercase().contains("fevereiro"),
        },
        Tarefa {
            nome: "editar",
            pedido: "Acrescente no fim do README.md uma seção \"## Licença\" com o texto MIT. Não mude o resto do arquivo.",
            preparar: |d| escrever(d, "README.md", README),
            conferir: |d, _| {
                let t = ler(d, "README.md").replace("\r\n", "\n");
                t.starts_with(README.trim_end()) && t.contains("## Licença") && t.contains("MIT")
            },
        },
        Tarefa {
            nome: "csv",
            pedido: "Some a coluna valor do vendas.csv e me diga o total.",
            preparar: |d| {
                escrever(
                    d,
                    "vendas.csv",
                    "produto,quantidade,valor\ncaneta,3,12.50\ncaderno,2,48.00\nmochila,1,189.90\nlápis,10,15.00\nborracha,4,8.60\n",
                )
            },
            // 274,00
            conferir: |_, r| {
                let r = r.replace(['.', ' '], "").replace(',', "");
                r.contains("27400") || r.contains("274")
            },
        },
        Tarefa {
            nome: "script",
            pedido: "Escreva um script contar_palavras.py que recebe o nome de um arquivo e imprime quantas palavras ele tem. Teste com texto.txt.",
            preparar: |d| escrever(d, "texto.txt", TEXTO),
            conferir: |d, _| {
                let n = TEXTO.split_whitespace().count().to_string();
                python(d, &["contar_palavras.py", "texto.txt"]).contains(&n)
            },
        },
    ]
}

struct Resultado {
    ok: bool,
    passos: usize,
    comandos: usize,
    /// Respostas com bloco de codigo que nao virou comando nenhum.
    fora_do_formato: usize,
    segundos: f64,
    parou: String,
}

fn perguntar(
    engine: &str,
    ia: &str,
    system: &str,
    msgs: &[Message],
    limite: Duration,
) -> Result<String, String> {
    let req = ChatRequest {
        base_url: engine.to_string(),
        model: ia.to_string(),
        system: system.to_string(),
        messages: chat_history(msgs),
        extra: std::env::var("OPEN_LLMS_MEDIR_COM")
            .ok()
            .filter(|m| !m.is_empty())
            .map(|m| serde_json::json!({"open_llms": {"motor": m}})),
        api_key: String::new(),
    };
    let cancel = Arc::new(AtomicBool::new(false));
    let c2 = cancel.clone();
    let fim = Arc::new(AtomicBool::new(false));
    let f2 = fim.clone();
    std::thread::spawn(move || {
        let t = Instant::now();
        while t.elapsed() < limite && !f2.load(Ordering::Relaxed) {
            std::thread::sleep(Duration::from_millis(200));
        }
        c2.store(true, Ordering::Relaxed);
    });
    let mut text = String::new();
    let mut err = None;
    llm::stream_chat(req, cancel.clone(), |ev| match ev {
        LlmEvent::Delta(t) => text.push_str(&t),
        LlmEvent::Error(e) => err = Some(e),
        _ => {}
    });
    let cortada = cancel.load(Ordering::Relaxed);
    fim.store(true, Ordering::Relaxed);
    match err {
        Some(e) => Err(e),
        None if cortada => Err(format!("passou de {} s numa resposta", limite.as_secs())),
        None => Ok(text),
    }
}

fn rodar(engine: &str, ia: &str, t: &Tarefa, dir: &Path, log: &mut String) -> Resultado {
    let _ = std::fs::remove_dir_all(dir);
    std::fs::create_dir_all(dir).unwrap();
    (t.preparar)(dir);
    let pr = Prompts::default();
    let system = agent_system(&pr.code, "", dir);
    let mut msgs = vec![Message::new(Role::User, t.pedido)];
    log.push_str(&format!(
        "# {} · {}\n\n## pedido\n{}\n",
        ia, t.nome, t.pedido
    ));
    let start = Instant::now();
    let mut r = Resultado {
        ok: false,
        passos: 0,
        comandos: 0,
        fora_do_formato: 0,
        segundos: 0.0,
        parou: String::new(),
    };
    let mut last = String::new();
    loop {
        let reply = match perguntar(engine, ia, &system, &msgs, Duration::from_secs(600)) {
            Ok(x) => x,
            Err(e) => {
                r.parou = e;
                break;
            }
        };
        log.push_str(&format!("\n## IA\n{reply}\n"));
        let mut m = Message::new(Role::Assistant, &reply);
        m.mode = AgentMode::Code;
        let mut cmds = reply_commands(&reply, AgentMode::Code);
        msgs.push(m);
        last = reply.clone();
        if cmds.is_empty() {
            if reply.contains("```") {
                r.fora_do_formato += 1;
            }
            r.parou = "respondeu".into();
            break;
        }
        if r.passos >= pr.max_steps as usize {
            r.parou = format!("parou em {} passos", pr.max_steps);
            break;
        }
        r.passos += 1;
        r.comandos += cmds.len();
        for c in cmds.iter_mut() {
            let out = if c.kind == "web" {
                match crate::tools::read_page(&crate::tools::normalize_url(&c.cmd)) {
                    Ok((title, text)) => {
                        format!("Título: {title}\n\n{}", crate::tools::clip(&text, 12_000))
                    }
                    Err(e) => format!("Não consegui abrir {}: {e}", c.cmd),
                }
            } else {
                run_step(&c.kind, &c.cmd, dir, &Default::default(), &[], &[])
            };
            c.status = CmdStatus::Done(out);
        }
        let rep = tool_report(&cmds);
        log.push_str(&format!("\n## resultado\n{rep}\n"));
        msgs.push(Message::new(Role::Tool, rep));
    }
    r.segundos = start.elapsed().as_secs_f64();
    r.ok = (t.conferir)(dir, &last);
    log.push_str(&format!(
        "\n## conferido: {}\n",
        if r.ok { "certo" } else { "errado" }
    ));
    r
}

#[test]
#[ignore]
fn medir_agente() {
    let (Ok(engine), Ok(ias)) = (
        std::env::var("OPEN_LLMS_MEDIR_MOTOR"),
        std::env::var("OPEN_LLMS_MEDIR_IAS"),
    ) else {
        return;
    };
    let so: Vec<String> = std::env::var("OPEN_LLMS_MEDIR_TAREFAS")
        .unwrap_or_default()
        .split(',')
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();
    let saida = std::env::var("OPEN_LLMS_MEDIR_SAIDA")
        .ok()
        .map(PathBuf::from);
    if let Some(s) = &saida {
        std::fs::create_dir_all(s).unwrap();
    }
    let base = std::env::temp_dir().join(format!("open-llms-medir-{}", std::process::id()));
    for ia in ias.split(',').filter(|s| !s.is_empty()) {
        let mut certas = 0;
        let mut total = 0;
        for t in tarefas()
            .iter()
            .filter(|t| so.is_empty() || so.iter().any(|s| s == t.nome))
        {
            let dir = base.join(format!("{ia}-{}", t.nome));
            let mut log = String::new();
            let r = rodar(&engine, ia, t, &dir, &mut log);
            total += 1;
            certas += r.ok as usize;
            let linha = serde_json::json!({
                "ia": ia, "tarefa": t.nome, "certo": r.ok, "passos": r.passos, "comandos": r.comandos,
                "fora_do_formato": r.fora_do_formato, "segundos": (r.segundos * 10.0).round() / 10.0, "fim": r.parou,
            });
            eprintln!("{linha}");
            if let Some(s) = &saida {
                std::fs::write(s.join(format!("{ia}-{}.md", t.nome)), &log).unwrap();
                use std::io::Write;
                let mut f = std::fs::OpenOptions::new()
                    .create(true)
                    .append(true)
                    .open(s.join("resultados.jsonl"))
                    .unwrap();
                writeln!(f, "{linha}").unwrap();
            }
        }
        eprintln!("== {ia}: {certas} de {total} certas");
    }
    let _ = std::fs::remove_dir_all(&base);
}
