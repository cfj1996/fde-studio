use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Component, Path, PathBuf};
use std::process::Command;

use crate::map_db::MapDb;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct OpenInEditorResponse {
    pub opened: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub resolved_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub fallback: Option<String>,
}

fn has_traversal_or_absolute(rel: &Path) -> bool {
    if rel.is_absolute() {
        return true;
    }
    for comp in rel.components() {
        if matches!(comp, Component::ParentDir | Component::RootDir | Component::Prefix(_)) {
            return true;
        }
    }
    false
}

fn strip_windows_verbatim_prefix(path: &Path) -> String {
    let raw = path.to_string_lossy().to_string();
    #[cfg(target_os = "windows")]
    {
        if let Some(stripped) = raw.strip_prefix(r"\\?\UNC\") {
            return format!(r"\\{stripped}");
        }
        if let Some(stripped) = raw.strip_prefix(r"\\?\") {
            return stripped.to_string();
        }
    }
    raw
}

fn collect_allowed_roots(pack_dir: &Path, source_id: Option<&str>) -> Result<Vec<PathBuf>, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let mut roots: Vec<PathBuf> = Vec::new();
    let explicit_sid = source_id.map(str::trim).filter(|s| !s.is_empty());

    if let Some(sid) = explicit_sid {
        if let Ok(loc) = db.conn().query_row(
            "SELECT locator FROM sources WHERE source_id = ?1 LIMIT 1",
            params![sid],
            |r| r.get::<_, String>(0),
        ) {
            let p = PathBuf::from(&loc);
            if p.is_dir() {
                if let Ok(canon) = fs::canonicalize(&p) {
                    roots.push(canon);
                    // Explicit local source matched: do NOT widen to unrelated remote-repos
                    return Ok(roots);
                }
            }
        }
    } else {
        let mut stmt = db
            .conn()
            .prepare("SELECT locator FROM sources")
            .map_err(|e| format!("query sources: {e}"))?;
        let locs: Vec<String> = stmt
            .query_map([], |r| r.get::<_, String>(0))
            .map_err(|e| format!("read sources: {e}"))?
            .flatten()
            .collect();
        for loc in locs {
            let p = PathBuf::from(&loc);
            if p.is_dir() {
                if let Ok(canon) = fs::canonicalize(&p) {
                    if !roots.contains(&canon) {
                        roots.push(canon);
                    }
                }
            }
        }
    }

    // Registered remote git clone directories under <pack>/.fde/remote-repos/<sha>
    // Security: each child must canonicalize strictly inside canonical remote_base (prevents symlink escape)
    let remote_base = pack_dir.join(".fde").join("remote-repos");
    if remote_base.is_dir() {
        if let Ok(canon_remote_base) = fs::canonicalize(&remote_base) {
            if let Ok(entries) = fs::read_dir(&canon_remote_base) {
                for entry in entries.flatten() {
                    let p = entry.path();
                    if p.is_dir() {
                        if let Ok(canon) = fs::canonicalize(&p) {
                            if canon.starts_with(&canon_remote_base) && !roots.contains(&canon) {
                                roots.push(canon);
                            }
                        }
                    }
                }
            }
        }
    }

    Ok(roots)
}

/// Resolves and canonicalizes a source file strictly inside registered local source roots
/// or `<pack>/.fde/remote-repos/<sha>`. Rejects `..`, absolute escapes, and symlink escapes.
pub fn resolve_safe_editor_target(
    pack_dir: &Path,
    source_id: Option<&str>,
    file_path: &str,
) -> Result<PathBuf, String> {
    let trimmed = file_path.trim();
    if trimmed.is_empty() {
        return Err("filePath must not be empty".to_string());
    }
    let normalized = trimmed.replace('\\', "/");
    let rel = Path::new(&normalized);
    if has_traversal_or_absolute(rel) {
        return Err(format!("unsafe filePath rejected: '{file_path}'"));
    }

    let roots = collect_allowed_roots(pack_dir, source_id)?;
    for root in &roots {
        let candidate = root.join(rel);
        if !candidate.exists() {
            continue;
        }
        let canon = fs::canonicalize(&candidate)
            .map_err(|e| format!("canonicalize target '{}': {e}", candidate.display()))?;
        if !canon.starts_with(root) {
            return Err(format!(
                "path escape detected outside registered root: '{file_path}'"
            ));
        }
        if canon.is_file() {
            return Ok(canon);
        }
    }

    Err(format!(
        "source file '{file_path}' not found inside any registered source root"
    ))
}

/// Maps a fixed preset name to `(binary, args)` without shell interpolation.
pub fn build_editor_command_spec(
    preset: &str,
    target: &Path,
    line: Option<usize>,
) -> Result<(&'static str, Vec<String>), String> {
    let path_str = strip_windows_verbatim_prefix(target);
    match preset.trim().to_ascii_lowercase().as_str() {
        "vscode" => {
            let loc = match line.filter(|&l| l > 0) {
                Some(l) => format!("{path_str}:{l}"),
                None => path_str,
            };
            Ok(("code", vec!["-g".to_string(), loc]))
        }
        "cursor" => {
            let loc = match line.filter(|&l| l > 0) {
                Some(l) => format!("{path_str}:{l}"),
                None => path_str,
            };
            Ok(("cursor", vec!["-g".to_string(), loc]))
        }
        "jetbrains" => {
            let mut args = Vec::new();
            if let Some(l) = line.filter(|&l| l > 0) {
                args.push("--line".to_string());
                args.push(l.to_string());
            }
            args.push(path_str);
            Ok(("idea", args))
        }
        "system" => {
            #[cfg(target_os = "macos")]
            {
                Ok(("open", vec![path_str]))
            }
            #[cfg(target_os = "windows")]
            {
                Ok(("explorer", vec![path_str]))
            }
            #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
            {
                Ok(("xdg-open", vec![path_str]))
            }
        }
        other => Err(format!("unsupported editor preset: '{other}'")),
    }
}

pub fn open_in_editor_core(
    pack_dir: &Path,
    source_id: Option<&str>,
    file_path: &str,
    line: Option<usize>,
    editor: Option<&str>,
    binary_override_for_test: Option<&str>,
) -> Result<OpenInEditorResponse, String> {
    let target = resolve_safe_editor_target(pack_dir, source_id, file_path)?;
    let preset = editor.unwrap_or("vscode");
    let (default_bin, args) = build_editor_command_spec(preset, &target, line)?;
    let bin = binary_override_for_test.unwrap_or(default_bin);
    let clean_path = strip_windows_verbatim_prefix(&target);
    let display_path = match line.filter(|&l| l > 0) {
        Some(l) => format!("{clean_path}:{l}"),
        None => clean_path,
    };

    match Command::new(bin).args(&args).spawn() {
        Ok(_) => Ok(OpenInEditorResponse {
            opened: true,
            resolved_path: Some(display_path),
            fallback: None,
        }),
        Err(err) if err.kind() == std::io::ErrorKind::NotFound => Ok(OpenInEditorResponse {
            opened: false,
            resolved_path: Some(display_path),
            fallback: Some("copied_to_clipboard".to_string()),
        }),
        Err(err) => Err(format!("failed to launch editor '{bin}': {err}")),
    }
}

#[tauri::command]
pub fn open_in_editor(
    pack_dir: String,
    source_id: Option<String>,
    file_path: String,
    line: Option<usize>,
    editor: Option<String>,
) -> Result<OpenInEditorResponse, String> {
    open_in_editor_core(
        Path::new(&pack_dir),
        source_id.as_deref(),
        &file_path,
        line,
        editor.as_deref(),
        None,
    )
}
