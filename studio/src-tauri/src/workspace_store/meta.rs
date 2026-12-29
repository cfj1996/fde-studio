use regex::Regex;
use sha2::{Digest, Sha256};
use std::fs;
use std::path::{Component, Path, PathBuf};

use crate::git_ops::ensure_pack_gitignore;

use super::types::{WorkspaceMetadata, REQUIRED_STUDIO_GITIGNORE_ENTRIES};

pub fn default_studio_home() -> PathBuf {
    if let Ok(custom) = std::env::var("FDE_STUDIO_HOME") {
        if !custom.trim().is_empty() {
            return PathBuf::from(custom);
        }
    }
    let base = std::env::var("HOME")
        .or_else(|_| std::env::var("USERPROFILE"))
        .map(PathBuf::from)
        .unwrap_or_else(|_| std::env::temp_dir());
    base.join(".fde-studio")
}

pub fn validate_tenant_id(tenant_id: &str) -> Result<String, String> {
    let trimmed = tenant_id.trim();
    if trimmed.is_empty()
        || trimmed.contains('/')
        || trimmed.contains('\\')
        || trimmed.contains("..")
    {
        return Err(format!("Invalid tenant_id: '{tenant_id}'"));
    }
    Ok(trimmed.to_string())
}

pub fn validate_namespace(namespace: &str) -> Result<String, String> {
    let trimmed = namespace.trim();
    let re = Regex::new(r"^[a-z][a-z0-9_-]*$").unwrap();
    if !re.is_match(trimmed) {
        return Err(format!(
            "Invalid namespace '{namespace}': must match ^[a-z][a-z0-9_-]*$"
        ));
    }
    Ok(trimmed.to_string())
}

pub fn validate_safe_target_dir(dir: &str) -> Result<PathBuf, String> {
    let trimmed = dir.trim();
    if trimmed.is_empty() {
        return Err("Project directory path must not be empty".to_string());
    }
    let p = PathBuf::from(trimmed);
    for comp in p.components() {
        if matches!(comp, Component::ParentDir) {
            return Err(format!(
                "Path traversal ('..') rejected in directory path: '{dir}'"
            ));
        }
    }
    Ok(p)
}

pub fn tenant_dir(base_home: &Path, tenant_id: &str) -> Result<PathBuf, String> {
    let tid = validate_tenant_id(tenant_id)?;
    Ok(base_home.join("tenants").join(tid))
}

pub fn ensure_studio_pack_gitignore(pack_dir: &Path) -> Result<(), String> {
    ensure_pack_gitignore(pack_dir)?;
    let gitignore_path = pack_dir.join(".gitignore");
    let existing = fs::read_to_string(&gitignore_path).unwrap_or_default();
    let lines: Vec<String> = existing.lines().map(|l| l.trim().to_string()).collect();
    let mut updated = existing;
    let mut changed = false;
    for entry in REQUIRED_STUDIO_GITIGNORE_ENTRIES {
        if !lines.iter().any(|l| l == entry) {
            if !updated.is_empty() && !updated.ends_with('\n') {
                updated.push('\n');
            }
            updated.push_str(entry);
            updated.push('\n');
            changed = true;
        }
    }
    if changed {
        fs::write(&gitignore_path, updated)
            .map_err(|e| format!("write .gitignore '{}': {e}", gitignore_path.display()))?;
    }
    Ok(())
}

pub fn read_workspace_meta(pack_dir: &Path) -> Result<Option<WorkspaceMetadata>, String> {
    let p = pack_dir.join(".fde").join("workspace.json");
    if !p.is_file() {
        return Ok(None);
    }
    let raw = fs::read_to_string(&p)
        .map_err(|e| format!("read workspace.json '{}': {e}", p.display()))?;
    let meta: WorkspaceMetadata = serde_json::from_str(&raw)
        .map_err(|e| format!("parse workspace.json '{}': {e}", p.display()))?;
    Ok(Some(meta))
}

fn try_resolve_git_logical_locator(dir: &Path) -> Option<String> {
    if !dir.is_dir() {
        return None;
    }
    let remote_out = std::process::Command::new("git")
        .arg("-C")
        .arg(dir)
        .args(["config", "--get", "remote.origin.url"])
        .output()
        .ok()?;
    if !remote_out.status.success() {
        return None;
    }
    let raw_remote = String::from_utf8_lossy(&remote_out.stdout).trim().to_string();
    if raw_remote.is_empty() {
        return None;
    }
    let clean_remote = if let Ok(mut u) = url::Url::parse(&raw_remote) {
        let _ = u.set_username("");
        let _ = u.set_password(None);
        u.to_string()
    } else {
        raw_remote
    };
    let sha_out = std::process::Command::new("git")
        .arg("-C")
        .arg(dir)
        .args(["rev-parse", "HEAD"])
        .output()
        .ok();
    let commit = sha_out
        .filter(|o| o.status.success())
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "HEAD".to_string());
    Some(format!("git:{clean_remote}@{commit}"))
}

pub fn to_logical_locator(pack_dir: &Path, raw_locator: &str) -> String {
    let trimmed = raw_locator.trim();
    if trimmed.starts_with("blob:")
        || trimmed.starts_with("global://")
        || trimmed.starts_with("mcp://")
        || trimmed.starts_with("pack://")
        || trimmed.starts_with("stdio://")
        || trimmed.starts_with("git:")
        || trimmed.starts_with("local-ref:")
    {
        return trimmed.to_string();
    }
    if trimmed.starts_with("http://") || trimmed.starts_with("https://") {
        if let Ok(mut parsed) = url::Url::parse(trimmed) {
            let _ = parsed.set_username("");
            let _ = parsed.set_password(None);
            return parsed.to_string();
        }
        return trimmed.to_string();
    }
    if trimmed.starts_with("git@") || trimmed.starts_with("ssh://") {
        return trimmed.to_string();
    }
    let p = Path::new(trimmed);
    let looks_unix_abs = trimmed.starts_with('/');
    let looks_win_abs = trimmed.len() >= 3
        && trimmed.as_bytes()[0].is_ascii_alphabetic()
        && trimmed.as_bytes()[1] == b':'
        && matches!(trimmed.as_bytes()[2], b'\\' | b'/');
    if p.is_absolute() || looks_unix_abs || looks_win_abs {
        if let Ok(rel) = p.strip_prefix(pack_dir) {
            return rel.to_string_lossy().replace('\\', "/");
        }
        if let Some(git_loc) = try_resolve_git_logical_locator(p) {
            return git_loc;
        }
        let norm_slashed = trimmed.replace('\\', "/");
        let fname = norm_slashed
            .rsplit('/')
            .find(|s| !s.is_empty())
            .unwrap_or("external-source");
        let hash = hex::encode(Sha256::digest(norm_slashed.as_bytes()));
        return format!("local-ref:{}:{}", &hash[..12], fname);
    }
    trimmed.replace('\\', "/")
}

pub fn write_workspace_meta(pack_dir: &Path, meta: &WorkspaceMetadata) -> Result<(), String> {
    let mut sanitized = meta.clone();
    for src in &mut sanitized.sources {
        src.locator = to_logical_locator(pack_dir, &src.locator);
    }

    let dir = pack_dir.join(".fde");
    fs::create_dir_all(&dir)
        .map_err(|e| format!("create .fde dir '{}': {e}", dir.display()))?;
    let p = dir.join("workspace.json");
    let json = serde_json::to_string_pretty(&sanitized)
        .map_err(|e| format!("serialize workspace.json: {e}"))?;
    fs::write(&p, format!("{json}\n"))
        .map_err(|e| format!("write workspace.json '{}': {e}", p.display()))?;
    Ok(())
}
