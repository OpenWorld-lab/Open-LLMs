//! Skills: pastas com um SKILL.md (nome, descricao e as instrucoes) que o
//! agente le quando a tarefa pede. Ficam na pasta de dados do app, na pasta
//! .open-llms/skills do projeto ou dentro de um plugin.
use std::path::{Path, PathBuf};

#[derive(Clone, Debug)]
pub struct Skill {
    pub name: String,
    pub description: String,
    pub dir: PathBuf,
    /// "Suas skills", "Desta pasta" ou "Plugin nome".
    pub origin: String,
}

/// A pasta das skills da pessoa.
pub fn user_dir() -> PathBuf {
    crate::model::data_dir().join("skills")
}

/// A pasta das skills de um projeto.
pub fn project_dir(workspace: &Path) -> PathBuf {
    workspace.join(".open-llms").join("skills")
}

/// Le o cabecalho (entre linhas ---) e devolve (nome, descricao, corpo).
pub fn parse(text: &str) -> (Option<String>, Option<String>, String) {
    let t = text.trim_start_matches('\u{feff}');
    let mut name = None;
    let mut desc = None;
    let mut body = t;
    if let Some(rest) = t.strip_prefix("---") {
        if let Some(end) = rest.find("\n---") {
            let head = &rest[..end];
            body = rest[end + 4..].trim_start_matches(['-', '\r', '\n']);
            for l in head.lines() {
                if let Some((k, v)) = l.split_once(':') {
                    let v = v.trim().trim_matches(['"', '\'']).trim().to_string();
                    match k.trim() {
                        "name" | "nome" if !v.is_empty() => name = Some(v),
                        "description" | "descricao" | "descrição" if !v.is_empty() => {
                            desc = Some(v)
                        }
                        _ => {}
                    }
                }
            }
        }
    }
    if desc.is_none() {
        desc = body
            .lines()
            .map(|l| l.trim().trim_start_matches('#').trim())
            .find(|l| !l.is_empty())
            .map(|l| l.chars().take(160).collect());
    }
    (name, desc, body.trim().to_string())
}

fn skill_file(dir: &Path) -> Option<PathBuf> {
    ["SKILL.md", "skill.md", "Skill.md"]
        .iter()
        .map(|n| dir.join(n))
        .find(|p| p.is_file())
}

/// As skills de uma pasta (uma por subpasta com SKILL.md).
pub fn scan(dir: &Path, origin: &str, out: &mut Vec<Skill>) {
    let Ok(rd) = std::fs::read_dir(dir) else {
        return;
    };
    let mut found: Vec<Skill> = Vec::new();
    for e in rd.flatten() {
        let d = e.path();
        if !d.is_dir() {
            continue;
        }
        let Some(f) = skill_file(&d) else {
            continue;
        };
        let text = std::fs::read_to_string(&f).unwrap_or_default();
        let (name, desc, _) = parse(&text);
        let name = name.unwrap_or_else(|| e.file_name().to_string_lossy().to_string());
        found.push(Skill {
            name,
            description: desc.unwrap_or_default(),
            dir: d,
            origin: origin.to_string(),
        });
    }
    found.sort_by_key(|s| s.name.to_lowercase());
    for s in found {
        // o mesmo nome em dois lugares: vale o primeiro (projeto, depois a pessoa, depois plugins)
        if !out.iter().any(|o| o.name == s.name) {
            out.push(s);
        }
    }
}

/// Todas as skills que valem nesta pasta de trabalho.
pub fn all(workspace: Option<&Path>, plugins: &[crate::plugins::Plugin]) -> Vec<Skill> {
    let mut out = Vec::new();
    if let Some(w) = workspace {
        scan(&project_dir(w), "Desta pasta", &mut out);
    }
    scan(&user_dir(), "Suas skills", &mut out);
    for p in plugins.iter().filter(|p| p.enabled) {
        scan(&p.skills_dir, &format!("Plugin {}", p.name), &mut out);
    }
    out
}

/// O que o agente recebe ao pedir a skill: as instrucoes e os arquivos dela.
pub fn load(s: &Skill) -> String {
    let text = skill_file(&s.dir)
        .and_then(|f| std::fs::read_to_string(f).ok())
        .unwrap_or_default();
    let (_, _, body) = parse(&text);
    let mut files = Vec::new();
    fn walk(base: &Path, dir: &Path, out: &mut Vec<String>) {
        if let Ok(rd) = std::fs::read_dir(dir) {
            for e in rd.flatten() {
                let p = e.path();
                if out.len() >= 50 {
                    return;
                }
                if p.is_dir() {
                    walk(base, &p, out);
                } else if let Ok(r) = p.strip_prefix(base) {
                    let r = r.display().to_string().replace('\\', "/");
                    if !r.eq_ignore_ascii_case("skill.md") {
                        out.push(r);
                    }
                }
            }
        }
    }
    walk(&s.dir, &s.dir, &mut files);
    files.sort();
    let mut out = format!(
        "Instruções da skill {}:\n\n{}",
        s.name,
        crate::tools::clip(&body, 30_000)
    );
    if !files.is_empty() {
        out.push_str(&format!(
            "\n\nArquivos da skill (na pasta {}):\n{}",
            s.dir.display(),
            files
                .iter()
                .map(|f| format!("- {f}"))
                .collect::<Vec<_>>()
                .join("\n")
        ));
    }
    out.push_str("\n\nPronto: você já tem a skill. Agora faça o pedido do usuário seguindo estas instruções, sem pedir a skill de novo.");
    out
}

/// Nome de pasta seguro a partir de um nome qualquer.
pub fn slug(name: &str) -> String {
    let mut s: String = name
        .trim()
        .to_lowercase()
        .chars()
        .map(|c| if c.is_alphanumeric() { c } else { '-' })
        .collect();
    while s.contains("--") {
        s = s.replace("--", "-");
    }
    let s = s.trim_matches('-').to_string();
    if s.is_empty() {
        "skill".into()
    } else {
        s
    }
}

/// Cria uma skill nova com um modelo para a pessoa preencher.
pub fn create(name: &str) -> Result<PathBuf, String> {
    let base = user_dir();
    let mut n = slug(name);
    let mut i = 2;
    while base.join(&n).exists() {
        n = format!("{}-{i}", slug(name));
        i += 1;
    }
    let dir = base.join(&n);
    std::fs::create_dir_all(&dir).map_err(|e| e.to_string())?;
    let text = format!("---\nname: {n}\ndescription: Diga aqui, em uma frase, quando o agente deve usar esta skill.\n---\n\n# {n}\n\nEscreva aqui os passos e as regras que o agente deve seguir.\n");
    std::fs::write(dir.join("SKILL.md"), text).map_err(|e| e.to_string())?;
    Ok(dir)
}

/// Copia uma pasta inteira (sem .git), para instalar skills e plugins.
pub fn copy_dir(src: &Path, dst: &Path) -> std::io::Result<()> {
    std::fs::create_dir_all(dst)?;
    for e in std::fs::read_dir(src)?.flatten() {
        let name = e.file_name();
        if name == ".git" {
            continue;
        }
        let p = e.path();
        let to = dst.join(&name);
        let ft = e.file_type()?;
        if ft.is_dir() {
            copy_dir(&p, &to)?;
        } else if ft.is_file() {
            std::fs::copy(&p, &to)?;
        }
    }
    Ok(())
}

/// Copia uma pasta com SKILL.md para as skills da pessoa. Devolve o nome.
pub fn import(src: &Path) -> Result<String, String> {
    let f = skill_file(src).ok_or("Essa pasta não tem um SKILL.md.")?;
    let text = std::fs::read_to_string(f).map_err(|e| e.to_string())?;
    let (name, _, _) = parse(&text);
    let folder = src
        .file_name()
        .map(|n| n.to_string_lossy().to_string())
        .unwrap_or_default();
    let name = name.unwrap_or(folder);
    let dst = user_dir().join(slug(&name));
    if dst.exists() {
        return Err(format!("Já existe uma skill chamada {name}."));
    }
    copy_dir(src, &dst).map_err(|e| format!("Não consegui copiar: {e}"))?;
    Ok(name)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn le_o_cabecalho_da_skill() {
        let (n, d, b) = parse("---\nname: revisar-pr\ndescription: \"Revisa um PR com cuidado\"\n---\n\n# Passos\n1. Ler\n");
        assert_eq!(n.as_deref(), Some("revisar-pr"));
        assert_eq!(d.as_deref(), Some("Revisa um PR com cuidado"));
        assert_eq!(b, "# Passos\n1. Ler");
        let (n, d, _) = parse("# Fazer café\nPasso a passo.");
        assert!(n.is_none());
        assert_eq!(d.as_deref(), Some("Fazer café"));
    }

    #[test]
    fn acha_e_carrega_skills() {
        let base = std::env::temp_dir().join(format!("open-llms-skills-{}", std::process::id()));
        let a = base.join("a");
        let b = base.join("b");
        std::fs::create_dir_all(a.join("cafe").join("extras")).unwrap();
        std::fs::create_dir_all(b.join("cafe")).unwrap();
        std::fs::create_dir_all(b.join("sem-arquivo")).unwrap();
        std::fs::write(
            a.join("cafe").join("SKILL.md"),
            "---\nname: cafe\ndescription: faz café\n---\nMoa o grão.",
        )
        .unwrap();
        std::fs::write(a.join("cafe").join("extras").join("receita.txt"), "x").unwrap();
        std::fs::write(
            b.join("cafe").join("SKILL.md"),
            "---\nname: cafe\ndescription: outro\n---\nx",
        )
        .unwrap();
        let mut out = Vec::new();
        scan(&a, "Desta pasta", &mut out);
        scan(&b, "Suas skills", &mut out);
        assert_eq!(out.len(), 1, "o mesmo nome vale uma vez só");
        assert_eq!(out[0].description, "faz café");
        let t = load(&out[0]);
        assert!(t.contains("Moa o grão."), "{t}");
        assert!(t.contains("sem pedir a skill de novo"), "{t}");
        assert!(t.contains("- extras/receita.txt"), "{t}");
        let _ = std::fs::remove_dir_all(&base);
    }
}
