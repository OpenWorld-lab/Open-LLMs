//! O app se atualiza sozinho: confere a ultima versao publicada no GitHub
//! (sai uma a cada commit na main), baixa o app deste sistema, confere o
//! SHA256 e troca o arquivo. A versao nova vale quando o app abre de novo.
use sha2::{Digest, Sha256};
use std::io::Read;
use std::path::PathBuf;
use std::time::Duration;

const REPO: &str = "OpenWorld-lab/Open-LLMs";

/// O endereco do GitHub (OPEN_LLMS_UPDATE_BASE troca nos testes).
fn base() -> String {
    std::env::var("OPEN_LLMS_UPDATE_BASE")
        .ok()
        .filter(|b| !b.is_empty())
        .unwrap_or_else(|| "https://github.com".into())
        .trim_end_matches('/')
        .to_string()
}

/// A versao deste app (vazia quando foi compilado a mao).
pub fn current() -> &'static str {
    option_env!("OPEN_LLMS_VERSION").unwrap_or("")
}

/// Atualizar faz sentido? Nao em copias compiladas a mao nem com OPEN_LLMS_NO_UPDATE.
pub fn possible() -> bool {
    parse(current()).is_some() && std::env::var_os("OPEN_LLMS_NO_UPDATE").is_none()
}

pub fn parse(v: &str) -> Option<[u64; 3]> {
    let f: Vec<&str> = v.trim().trim_start_matches('v').split('.').collect();
    if f.len() != 3 {
        return None;
    }
    let mut p = [0u64; 3];
    for (i, s) in f.iter().enumerate() {
        p[i] = s.parse().ok()?;
    }
    Some(p)
}

/// a e mais nova que b?
pub fn newer(a: &str, b: &str) -> bool {
    match (parse(a), parse(b)) {
        (Some(x), Some(y)) => x > y,
        _ => false,
    }
}

/// O nome do app deste sistema no release.
pub fn asset() -> String {
    let os = if cfg!(windows) {
        "windows"
    } else if cfg!(target_os = "macos") {
        "darwin"
    } else {
        "linux"
    };
    let arch = if cfg!(target_arch = "aarch64") {
        "arm64"
    } else {
        "amd64"
    };
    format!(
        "open-llms-app-{os}-{arch}{}",
        if cfg!(windows) { ".exe" } else { "" }
    )
}

fn agent() -> ureq::Agent {
    ureq::AgentBuilder::new()
        .timeout_connect(Duration::from_secs(15))
        .timeout_read(Duration::from_secs(60))
        .redirects(5)
        .user_agent("open-llms-app")
        .build()
}

/// A tag da ultima versao, lendo o redirecionamento de /releases/latest.
pub fn latest() -> Result<String, String> {
    let a = ureq::AgentBuilder::new()
        .timeout(Duration::from_secs(15))
        .redirects(0)
        .user_agent("open-llms-app")
        .build();
    let url = format!("{}/{REPO}/releases/latest", base());
    let r = match a.head(&url).call() {
        Ok(r) => r,
        Err(ureq::Error::Status(_, r)) => r,
        Err(e) => return Err(format!("sem conexão com o GitHub: {e}")),
    };
    let loc = r.header("Location").unwrap_or("");
    match loc.rfind("/tag/") {
        Some(i) => Ok(loc[i + 5..].to_string()),
        None => Err(format!("resposta inesperada do GitHub ({})", r.status())),
    }
}

fn exe() -> Result<PathBuf, String> {
    let e = std::env::current_exe().map_err(|e| e.to_string())?;
    Ok(std::fs::canonicalize(&e).unwrap_or(e))
}

/// Apaga a copia antiga que fica depois de uma troca no Windows.
pub fn cleanup() {
    if let Ok(e) = exe() {
        let _ = std::fs::remove_file(old_path(&e));
    }
}

fn old_path(e: &std::path::Path) -> PathBuf {
    let mut s = e.as_os_str().to_owned();
    s.push(".old");
    PathBuf::from(s)
}

/// Confere e, se tiver versao nova, instala. Devolve a versao instalada,
/// ou None se ja esta em dia (ou se a versao nova ainda nao tem o app deste sistema).
pub fn check_and_install() -> Result<Option<String>, String> {
    let cur = current();
    if parse(cur).is_none() {
        return Ok(None);
    }
    let tag = latest()?;
    if !newer(&tag, cur) {
        return Ok(None);
    }
    let dl = format!("{}/{REPO}/releases/download/{tag}/", base());
    let a = agent();
    let sums = a
        .get(&format!("{dl}SHA256SUMS.txt"))
        .call()
        .map_err(|e| format!("não consegui ler a lista de conferência: {e}"))?
        .into_string()
        .map_err(|e| e.to_string())?;
    let name = asset();
    let Some(want) = sums.lines().find_map(|l| {
        let mut it = l.split_whitespace();
        let h = it.next()?;
        let n = it.next()?.trim_start_matches('*');
        (n == name).then(|| h.to_lowercase())
    }) else {
        return Ok(None); // o app deste sistema ainda nao saiu nesta versao
    };
    let mut body = Vec::new();
    a.get(&format!("{dl}{name}"))
        .call()
        .map_err(|e| format!("não consegui baixar: {e}"))?
        .into_reader()
        .take(500 * 1024 * 1024)
        .read_to_end(&mut body)
        .map_err(|e| format!("o download parou: {e}"))?;
    let got = format!("{:x}", Sha256::digest(&body));
    if got != want {
        return Err("o arquivo baixado não confere (SHA256 diferente); nada foi trocado".into());
    }
    let e = exe()?;
    let mut new = e.as_os_str().to_owned();
    new.push(".new");
    let new = PathBuf::from(new);
    std::fs::write(&new, &body).map_err(|err| format!("não consegui gravar: {err}"))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&new, std::fs::Permissions::from_mode(0o755));
    }
    // no Windows o app aberto nao pode ser apagado, mas pode mudar de nome
    let old = old_path(&e);
    let _ = std::fs::remove_file(&old);
    if cfg!(windows) {
        std::fs::rename(&e, &old).map_err(|err| {
            let _ = std::fs::remove_file(&new);
            format!("não consegui trocar o app: {err}")
        })?;
    }
    if let Err(err) = std::fs::rename(&new, &e) {
        if cfg!(windows) {
            let _ = std::fs::rename(&old, &e);
        }
        let _ = std::fs::remove_file(&new);
        return Err(format!("não consegui trocar o app: {err}"));
    }
    Ok(Some(tag))
}

/// Pede ao open-llms (o motor) que se atualize tambem, sem janela.
pub fn update_engine(engine: Option<PathBuf>) {
    let Some(e) = engine else {
        return;
    };
    let mut c = std::process::Command::new(e);
    c.arg("atualizar")
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null());
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        c.creation_flags(0x0800_0000);
    }
    let _ = c.status();
}

/// Abre o app de novo (a versao nova) com os mesmos argumentos.
/// Marca a copia que acabou de ser reaberta pela atualizacao (nao reabre de novo).
pub const RESTARTED: &str = "OPEN_LLMS_REABERTO";

pub fn restart() -> Result<(), String> {
    let e = exe()?;
    std::process::Command::new(e)
        .args(std::env::args().skip(1))
        .env(RESTARTED, "1")
        .spawn()
        .map(|_| ())
        .map_err(|e| e.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compara_versoes() {
        assert!(newer("v0.6.21", "v0.6.20"));
        assert!(newer("v0.10.0", "v0.9.99"));
        assert!(!newer("v0.6.20", "v0.6.20"));
        assert!(!newer("dev", "v0.1.0"));
        assert!(!newer("v1.0.0", ""));
        assert!(asset().starts_with("open-llms-app-"));
    }
}
