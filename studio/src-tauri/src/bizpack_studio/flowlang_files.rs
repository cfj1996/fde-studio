use serde::{Deserialize, Serialize};
use std::fs;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};

use crate::bizpack_studio::workspace::assert_no_env_or_secrets_in_content;
use crate::guard::resolve_safe_pack_file;

static ATOMIC_TMP_SEQ: AtomicU64 = AtomicU64::new(1);

/// Maximum path segment depth beneath each FlowLang root (`apis/`, `fns/`, `flows/`).
/// For example: `apis/a/b/c/core.api` has depth 4 (allowed); `apis/a/b/c/d/core.api` has depth 5 (rejected).
pub const MAX_FLOWLANG_DEPTH: usize = 4;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct FlowLangFileEntry {
    pub path: String,
    pub content: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct FlowLangFilesSnapshot {
    pub pack_dir: String,
    pub apis: Vec<FlowLangFileEntry>,
    pub fns: Vec<FlowLangFileEntry>,
    pub flows: Vec<FlowLangFileEntry>,
}

/// Alias kept for callers referencing the 3-root FlowLang file listing contract.
pub type FlowLangFilesListing = FlowLangFilesSnapshot;

/// Lists all `apis/**/*.api`, `fns/**/*.fn`, and `flows/**/*.flow` files inside `pack_dir`
/// (up to depth 4 beneath each root) without creating any files or directories.
pub fn list_flowlang_files(pack_dir: &Path) -> Result<FlowLangFilesSnapshot, String> {
    let root = canonical_pack_root(pack_dir)?;
    let mut apis = Vec::new();
    let mut fns = Vec::new();
    let mut flows = Vec::new();
    collect_flowlang_dir(&root, &root.join("apis"), "api", 0, &mut apis)?;
    collect_flowlang_dir(&root, &root.join("fns"), "fn", 0, &mut fns)?;
    collect_flowlang_dir(&root, &root.join("flows"), "flow", 0, &mut flows)?;
    apis.sort_by(|a, b| a.path.cmp(&b.path));
    fns.sort_by(|a, b| a.path.cmp(&b.path));
    flows.sort_by(|a, b| a.path.cmp(&b.path));
    Ok(FlowLangFilesSnapshot {
        pack_dir: root.to_string_lossy().into_owned(),
        apis,
        fns,
        flows,
    })
}

/// Validates path, depth (<= 4), symlink, and secret redlines, then atomically writes
/// an `apis/**/*.api`, `fns/**/*.fn`, or `flows/**/*.flow` file.
pub fn save_flowlang_file(
    pack_dir: &Path,
    rel_path: &str,
    content: &str,
) -> Result<FlowLangFileEntry, String> {
    let root = canonical_pack_root(pack_dir)?;
    let clean_rel = validate_flowlang_rel_path(rel_path)?;
    let target = resolve_safe_pack_file(&root, &clean_rel)?;
    assert_no_env_or_secrets_in_content(&clean_rel, content)?;

    let parent = target.parent().ok_or_else(|| format!("Invalid target path '{clean_rel}'"))?;
    ensure_safe_parent_dir(&root, parent)?;
    if let Ok(meta) = fs::symlink_metadata(&target) {
        if meta.file_type().is_symlink() {
            return Err(format!("Refusing to overwrite symbolic link '{clean_rel}'"));
        }
        if meta.is_dir() {
            return Err(format!("Refusing to overwrite directory '{clean_rel}'"));
        }
    }
    write_atomic(&target, content.as_bytes())?;
    Ok(FlowLangFileEntry { path: clean_rel, content: content.to_string() })
}

fn canonical_pack_root(pack_dir: &Path) -> Result<std::path::PathBuf, String> {
    if pack_dir.as_os_str().is_empty() || !pack_dir.is_dir() {
        return Err(format!("Pack directory does not exist: '{}'", pack_dir.display()));
    }
    fs::canonicalize(pack_dir)
        .map_err(|e| format!("Failed to resolve pack_dir '{}': {e}", pack_dir.display()))
}

fn is_ignored_system_file(name: &str, meta: &fs::Metadata) -> bool {
    meta.is_file()
        && (name == ".DS_Store" || name == ".gitkeep" || name.starts_with(".flowlang-tmp-"))
}

fn collect_flowlang_dir(
    root: &Path,
    dir: &Path,
    ext: &str,
    depth: usize,
    out: &mut Vec<FlowLangFileEntry>,
) -> Result<(), String> {
    let meta = match fs::symlink_metadata(dir) {
        Ok(m) => m,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
        Err(e) => return Err(format!("Unable to inspect '{}': {e}", dir.display())),
    };
    if meta.file_type().is_symlink() || !meta.is_dir() {
        return Err(format!("FlowLang directory '{}' must be a regular directory", dir.display()));
    }
    for entry in fs::read_dir(dir).map_err(|e| format!("Read dir '{}': {e}", dir.display()))? {
        let path = entry.map_err(|e| e.to_string())?.path();
        let em = fs::symlink_metadata(&path).map_err(|e| e.to_string())?;
        if em.file_type().is_symlink() {
            return Err(format!("Symbolic link forbidden in pack: '{}'", path.display()));
        }
        let name = path
            .file_name()
            .and_then(|n| n.to_str())
            .ok_or_else(|| format!("Invalid non-UTF-8 path in pack: '{}'", path.display()))?;
        if is_ignored_system_file(name, &em) {
            continue;
        }
        if name.starts_with('.') || name == ".." {
            return Err(format!(
                "Hidden or unsafe segment forbidden in FlowLang directory: '{}'",
                path.display()
            ));
        }
        let next_depth = depth + 1;
        if next_depth > MAX_FLOWLANG_DEPTH {
            return Err(format!(
                "FlowLang path exceeds maximum depth {MAX_FLOWLANG_DEPTH}: '{}'",
                path.display()
            ));
        }
        if em.is_dir() {
            collect_flowlang_dir(root, &path, ext, next_depth, out)?;
        } else if em.is_file() && path.extension().and_then(|e| e.to_str()) == Some(ext) {
            let resolved = fs::canonicalize(&path).map_err(|e| e.to_string())?;
            if !resolved.starts_with(root) {
                return Err(format!("Path escapes pack_dir: '{}'", path.display()));
            }
            let rel = path
                .strip_prefix(root)
                .map_err(|e| e.to_string())?
                .to_string_lossy()
                .replace('\\', "/");
            let clean_rel = validate_flowlang_rel_path(&rel)?;
            let content =
                fs::read_to_string(&resolved).map_err(|e| format!("Failed to read '{clean_rel}': {e}"))?;
            out.push(FlowLangFileEntry { path: clean_rel, content });
        }
    }
    Ok(())
}

fn validate_flowlang_rel_path(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty()
        || trimmed.starts_with('/')
        || trimmed.ends_with('/')
        || trimmed.contains('\\')
        || trimmed.contains(':')
        || trimmed.contains('\0')
    {
        return Err(format!("Invalid FlowLang relative path: '{raw}'"));
    }
    let ext_len = if trimmed.starts_with("apis/") && trimmed.ends_with(".api") {
        4
    } else if trimmed.starts_with("fns/") && trimmed.ends_with(".fn") {
        3
    } else if trimmed.starts_with("flows/") && trimmed.ends_with(".flow") {
        5
    } else {
        return Err(format!(
            "FlowLang file path '{raw}' must match apis/**/*.api, fns/**/*.fn, or flows/**/*.flow"
        ));
    };
    let segs: Vec<&str> = trimmed.split('/').collect();
    if segs.len() < 2
        || segs
            .iter()
            .any(|s| s.is_empty() || *s == "." || *s == ".." || s.starts_with('.'))
    {
        return Err(format!("Path traversal or hidden segment rejected: '{raw}'"));
    }
    let depth_under_root = segs.len() - 1;
    if depth_under_root > MAX_FLOWLANG_DEPTH {
        return Err(format!(
            "FlowLang path '{raw}' exceeds maximum depth {MAX_FLOWLANG_DEPTH} beneath root"
        ));
    }
    if segs[segs.len() - 1].len() <= ext_len {
        return Err(format!("Empty filename stem in FlowLang path: '{raw}'"));
    }
    Ok(trimmed.to_string())
}

fn ensure_safe_parent_dir(root: &Path, parent: &Path) -> Result<(), String> {
    let rel = parent.strip_prefix(root).map_err(|_| "Target parent escapes pack_dir".to_string())?;
    let mut cur = root.to_path_buf();
    for comp in rel.components() {
        cur.push(comp);
        match fs::symlink_metadata(&cur) {
            Ok(meta) if !meta.file_type().is_symlink() && meta.is_dir() => {}
            Ok(_) => return Err(format!("Unsafe directory segment '{}'", cur.display())),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                fs::create_dir(&cur).map_err(|ce| format!("Create dir '{}': {ce}", cur.display()))?;
            }
            Err(e) => return Err(e.to_string()),
        }
    }
    if !fs::canonicalize(parent).map_err(|e| e.to_string())?.starts_with(root) {
        return Err("Resolved parent escapes pack_dir".to_string());
    }
    Ok(())
}

fn write_atomic(target: &Path, data: &[u8]) -> Result<(), String> {
    let parent = target.parent().ok_or_else(|| "Missing parent dir".to_string())?;
    let seq = ATOMIC_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
    let tmp = parent.join(format!(".flowlang-tmp-{}-{seq}", std::process::id()));
    if let Err(e) = fs::write(&tmp, data) {
        let _ = fs::remove_file(&tmp);
        return Err(format!("Failed to write temp file: {e}"));
    }
    if let Err(e) = fs::rename(&tmp, target) {
        let _ = fs::remove_file(&tmp);
        return Err(format!("Failed to atomically rename '{}': {e}", target.display()));
    }
    Ok(())
}
