use rusqlite::params;
use std::collections::BTreeMap;
use std::path::{Component, Path, PathBuf};

use crate::lang_registry::ProjectProfile;
use crate::map_db::MapDb;

const PROBE_EXTS: &[&str] = &["ts", "tsx", "js", "jsx", "vue", "mjs", "cjs"];

/// Normalizes a relative path without hitting the filesystem for missing parts,
/// strictly rejecting any traversal escaping above the repository root.
fn clean_relative_path(raw: &Path) -> Option<PathBuf> {
    let mut stack: Vec<String> = Vec::new();
    for comp in raw.components() {
        match comp {
            Component::CurDir => {}
            Component::Normal(os) => stack.push(os.to_string_lossy().to_string()),
            Component::ParentDir => {
                stack.pop()?; // Escaped above repo root -> reject!
            }
            Component::RootDir | Component::Prefix(_) => return None,
        }
    }
    if stack.is_empty() {
        return None;
    }
    let mut out = PathBuf::new();
    for part in stack {
        out.push(part);
    }
    Some(out)
}

fn probe_candidate_file(repo_dir: &Path, candidate: &Path) -> Option<String> {
    let cleaned = clean_relative_path(candidate)?;
    let full = repo_dir.join(&cleaned);
    if full.is_file() {
        return Some(cleaned.to_string_lossy().replace('\\', "/"));
    }
    // Try appending extensions
    let base_str = cleaned.to_string_lossy().replace('\\', "/");
    for ext in PROBE_EXTS {
        let with_ext = format!("{base_str}.{ext}");
        if repo_dir.join(&with_ext).is_file() {
            return Some(with_ext);
        }
    }
    // Try directory index.*
    for ext in PROBE_EXTS {
        let idx = format!("{base_str}/index.{ext}");
        if repo_dir.join(&idx).is_file() {
            return Some(idx);
        }
    }
    None
}

/// Resolves an ES/CJS/Vue import specifier from `from_file` into a repository-relative file path.
/// Returns `None` for external packages (`vue`, `axios`) or any path escaping `repo_dir`.
pub fn resolve_import_specifier(
    repo_dir: &Path,
    from_file: &str,
    specifier: &str,
    aliases: &BTreeMap<String, String>,
) -> Option<String> {
    let spec = specifier.trim().split('?').next()?.trim();
    if spec.is_empty() || spec.starts_with("http://") || spec.starts_with("https://") {
        return None;
    }
    if spec.starts_with('/') {
        return None; // Reject absolute paths
    }

    // 1. Check alias prefixes (longest prefix first)
    let mut alias_keys: Vec<&String> = aliases.keys().collect();
    alias_keys.sort_by(|a, b| b.len().cmp(&a.len()));
    for key in alias_keys {
        if spec == key.as_str() {
            let target = aliases.get(key)?;
            return probe_candidate_file(repo_dir, Path::new(target));
        }
        let prefix = format!("{key}/");
        if let Some(rest) = spec.strip_prefix(&prefix) {
            let target = aliases.get(key)?;
            let joined = Path::new(target).join(rest);
            return probe_candidate_file(repo_dir, &joined);
        }
    }

    // 2. Relative specifier (`./` or `../`)
    if spec.starts_with("./") || spec.starts_with("../") {
        let parent = Path::new(from_file).parent().unwrap_or_else(|| Path::new(""));
        let joined = parent.join(spec);
        return probe_candidate_file(repo_dir, &joined);
    }

    // 3. Bare repo-relative path like `src/...`
    if spec.starts_with("src/") {
        return probe_candidate_file(repo_dir, Path::new(spec));
    }

    // External npm package -> None
    None
}

/// Resolves all `file_imports.to_file` entries for `source_id` in a single transaction.
pub fn resolve_all_file_imports(
    db: &mut MapDb,
    source_id: &str,
    repo_dir: &Path,
    profile: &ProjectProfile,
) -> Result<usize, String> {
    let rows: Vec<(String, String, i64)> = {
        let mut stmt = db
            .conn()
            .prepare("SELECT from_file, specifier, line FROM file_imports WHERE source_id = ?1")
            .map_err(|e| format!("prepare resolve_all_file_imports: {e}"))?;
        let mapped = stmt
            .query_map(params![source_id], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, i64>(2)?))
            })
            .map_err(|e| format!("query resolve_all_file_imports: {e}"))?;
        mapped.flatten().collect()
    };

    let tx = db.conn_mut().transaction().map_err(|e| format!("tx resolve imports: {e}"))?;
    let mut resolved = 0usize;
    {
        let mut upd = tx
            .prepare("UPDATE file_imports SET to_file = ?1 WHERE source_id = ?2 AND from_file = ?3 AND specifier = ?4 AND line = ?5")
            .map_err(|e| format!("prepare update to_file: {e}"))?;
        for (from_file, specifier, line) in rows {
            if let Some(target) = resolve_import_specifier(repo_dir, &from_file, &specifier, &profile.aliases) {
                upd.execute(params![target, source_id, from_file, specifier, line])
                    .map_err(|e| format!("update to_file: {e}"))?;
                resolved += 1;
            }
        }
    }
    tx.commit().map_err(|e| format!("commit resolve imports: {e}"))?;
    Ok(resolved)
}
