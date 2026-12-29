use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::fs;
use std::path::Path;
use std::process::Command;

pub use crate::git_ops_scan::{secret_scan_pack_core, SecretFinding, SecretScanReport};

/// Required `.gitignore` entries enforced automatically whenever local overrides are written or committed.
pub const REQUIRED_GITIGNORE_ENTRIES: [&str; 3] = [
    ".fde-local.json",
    "widgets/*/dist",
    "*.secret*",
];

/// Local per-step simulation override (1:1 aligned with Go `fde-cli` `StepOverride`).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct StepOverride {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub response_json: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub status_code: Option<u16>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub delay_ms: Option<u64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub simulate_timeout: Option<bool>,
}

/// Local staging auth profile metadata (stored ONLY inside `.fde-local.json`, NEVER Git or receipts).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalStagingMeta {
    #[serde(default = "default_staging_env")]
    pub env: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub actor: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tenant_id: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub allowed_test_hosts: Vec<String>,
}

fn default_staging_env() -> String {
    "staging".to_string()
}

/// Local LLM settings (stored ONLY inside `.fde-local.json`, NEVER Git or receipts).
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalLlmSettings {
    #[serde(default = "default_llm_mode")]
    pub mode: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub base_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub api_key: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(default = "default_llm_thinking")]
    pub thinking_level: String,
}

fn default_llm_mode() -> String {
    "deterministic_only".to_string()
}

fn default_llm_thinking() -> String {
    "medium".to_string()
}

/// `.fde-local.json` local debug overrides (strictly gitignored & excluded from `.fdepack.tar.gz`).
/// Matches Go `hub/cmd/fde-cli/overrides.go` `LocalOverrides` 1:1.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct LocalOverrides {
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub connector_urls: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub connector_headers: HashMap<String, HashMap<String, String>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub prod_domain_blocklist: Vec<String>,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub pack_mounts: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub source_mounts: HashMap<String, String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub staging_meta: Option<LocalStagingMeta>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub llm_settings: Option<LocalLlmSettings>,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub step_overrides: HashMap<String, StepOverride>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub simulated_permissions: Vec<String>,
    #[serde(default, skip_serializing_if = "HashMap::is_empty")]
    pub simulated_data_scopes: HashMap<String, serde_json::Value>,
    #[serde(default)]
    pub simulate_approver_confirm: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct GitFileStatus {
    pub path: String,
    pub status: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct GitStatusDiffReport {
    pub is_git_repo: bool,
    pub branch: String,
    pub files: Vec<GitFileStatus>,
    pub diff: String,
    pub clean: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct GitCommitPushResult {
    pub committed: bool,
    pub pushed: bool,
    pub commit_hash: String,
    pub stdout: String,
    pub stderr: String,
    pub message: String,
}

/// Ensures `.gitignore` in `pack_dir` contains `.fde-local.json`, `widgets/*/dist`, and `*.secret*`.
pub fn ensure_pack_gitignore(pack_dir: &Path) -> Result<Vec<String>, String> {
    fs::create_dir_all(pack_dir)
        .map_err(|e| format!("create pack dir '{}': {e}", pack_dir.display()))?;
    let gitignore_path = pack_dir.join(".gitignore");
    let existing = if gitignore_path.is_file() {
        fs::read_to_string(&gitignore_path)
            .map_err(|e| format!("read .gitignore '{}': {e}", gitignore_path.display()))?
    } else {
        String::new()
    };

    let existing_lines: Vec<String> = existing.lines().map(|l| l.trim().to_string()).collect();
    let mut added = Vec::new();
    let mut updated = existing;

    for entry in REQUIRED_GITIGNORE_ENTRIES {
        if !existing_lines.iter().any(|l| l == entry) {
            if !updated.is_empty() && !updated.ends_with('\n') {
                updated.push('\n');
            }
            updated.push_str(entry);
            updated.push('\n');
            added.push(entry.to_string());
        }
    }

    if !added.is_empty() || !gitignore_path.is_file() {
        fs::write(&gitignore_path, updated)
            .map_err(|e| format!("write .gitignore '{}': {e}", gitignore_path.display()))?;
    }
    Ok(added)
}

/// Reads `.fde-local.json` from `pack_dir` (returns empty default if file does not exist).
pub fn read_local_overrides_core(pack_dir: &Path) -> Result<LocalOverrides, String> {
    let path = pack_dir.join(".fde-local.json");
    if !path.is_file() {
        return Ok(LocalOverrides::default());
    }
    let raw = fs::read_to_string(&path)
        .map_err(|e| format!("read local overrides '{}': {e}", path.display()))?;
    serde_json::from_str::<LocalOverrides>(&raw)
        .map_err(|e| format!("parse local overrides '{}': {e}", path.display()))
}

/// Writes `.fde-local.json` into `pack_dir` and auto-maintains `.gitignore` so local overrides
/// are never committed to Git.
pub fn write_local_overrides_core(
    pack_dir: &Path,
    overrides: &LocalOverrides,
) -> Result<String, String> {
    ensure_pack_gitignore(pack_dir)?;
    let path = pack_dir.join(".fde-local.json");
    let json = serde_json::to_string_pretty(overrides)
        .map_err(|e| format!("serialize local overrides: {e}"))?;
    fs::write(&path, format!("{json}\n"))
        .map_err(|e| format!("write local overrides '{}': {e}", path.display()))?;
    Ok(path.to_string_lossy().to_string())
}

/// Returns Git branch, changed file statuses, and unified diff for `pack_dir`.
pub fn git_status_diff_core(pack_dir: &Path) -> Result<GitStatusDiffReport, String> {
    if !pack_dir.is_dir() {
        return Err(format!(
            "Pack directory does not exist: '{}'",
            pack_dir.display()
        ));
    }

    let status_out = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["status", "--porcelain=v1", "-b"])
        .output()
        .map_err(|e| format!("failed to run git status: {e}"))?;

    if !status_out.status.success() {
        return Ok(GitStatusDiffReport {
            is_git_repo: false,
            branch: String::new(),
            files: vec![],
            diff: String::new(),
            clean: true,
        });
    }

    let status_text = String::from_utf8_lossy(&status_out.stdout);
    let mut branch = String::from("HEAD");
    let mut files = Vec::new();
    for line in status_text.lines() {
        if let Some(rest) = line.strip_prefix("## ") {
            let b = rest.split("...").next().unwrap_or(rest).trim();
            branch = b
                .strip_prefix("No commits yet on ")
                .unwrap_or(b)
                .to_string();
        } else if line.len() >= 3 {
            let code = line[..2].trim().to_string();
            let path = line[3..].trim().to_string();
            files.push(GitFileStatus { path, status: code });
        }
    }

    let diff_work = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["diff"])
        .output()
        .map(|o| String::from_utf8_lossy(&o.stdout).to_string())
        .unwrap_or_default();

    let diff_staged = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["diff", "--cached"])
        .output()
        .map(|o| String::from_utf8_lossy(&o.stdout).to_string())
        .unwrap_or_default();

    let diff = match (diff_staged.is_empty(), diff_work.is_empty()) {
        (true, true) => String::new(),
        (false, true) => diff_staged,
        (true, false) => diff_work,
        (false, false) => format!("{diff_staged}\n{diff_work}"),
    };

    let clean = files.is_empty();
    Ok(GitStatusDiffReport {
        is_git_repo: true,
        branch,
        files,
        diff,
        clean,
    })
}

/// Safely commits (and optionally pushes) a pack repository after enforcing `.gitignore` rules,
/// secret scanning, and verifying `.fde-local.json` is never staged.
pub fn git_commit_push_core(
    pack_dir: &Path,
    message: &str,
    push: bool,
    remote: Option<&str>,
    branch: Option<&str>,
) -> Result<GitCommitPushResult, String> {
    let trimmed_msg = message.trim();
    if trimmed_msg.is_empty() {
        return Err("Commit message must not be empty.".to_string());
    }
    ensure_pack_gitignore(pack_dir)?;

    let scan = secret_scan_pack_core(pack_dir)?;
    if !scan.clean {
        let details: Vec<String> = scan.findings.iter().map(|f| f.message.clone()).collect();
        return Err(format!(
            "Secret scan blocked git commit ({} finding(s)): {}",
            scan.findings.len(),
            details.join("; ")
        ));
    }

    let add_out = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["add", "-A"])
        .output()
        .map_err(|e| format!("git add failed: {e}"))?;
    if !add_out.status.success() {
        return Err(format!(
            "git add failed: {}",
            String::from_utf8_lossy(&add_out.stderr).trim()
        ));
    }

    let _ = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["reset", "HEAD", "--", ".fde-local.json"])
        .output();

    let staged = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["diff", "--cached", "--name-only"])
        .output()
        .map_err(|e| format!("git diff --cached failed: {e}"))?;
    let staged_files = String::from_utf8_lossy(&staged.stdout);
    for line in staged_files.lines() {
        let lower = line.trim().to_ascii_lowercase();
        if lower == ".fde-local.json" || lower.contains(".secret") {
            return Err(format!(
                "Refusing to commit forbidden local/secret file: '{}'",
                line.trim()
            ));
        }
    }

    let commit_out = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["commit", "-m", trimmed_msg])
        .output()
        .map_err(|e| format!("git commit failed: {e}"))?;

    let mut stdout = String::from_utf8_lossy(&commit_out.stdout).to_string();
    let mut stderr = String::from_utf8_lossy(&commit_out.stderr).to_string();

    if !commit_out.status.success() {
        return Err(format!(
            "git commit failed: {}",
            if stderr.trim().is_empty() {
                stdout.trim()
            } else {
                stderr.trim()
            }
        ));
    }

    let rev = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args(["rev-parse", "--short", "HEAD"])
        .output()
        .map(|o| String::from_utf8_lossy(&o.stdout).trim().to_string())
        .unwrap_or_default();

    let mut pushed = false;
    if push {
        let mut push_args = vec!["push".to_string()];
        if let Some(r) = remote.map(str::trim).filter(|s| !s.is_empty()) {
            push_args.push(r.to_string());
            if let Some(b) = branch.map(str::trim).filter(|s| !s.is_empty()) {
                push_args.push(b.to_string());
            }
        }
        let push_out = Command::new("git")
            .arg("-C")
            .arg(pack_dir)
            .args(&push_args)
            .output()
            .map_err(|e| format!("git push failed: {e}"))?;

        stdout.push_str(&String::from_utf8_lossy(&push_out.stdout));
        stderr.push_str(&String::from_utf8_lossy(&push_out.stderr));
        if !push_out.status.success() {
            return Err(format!(
                "Committed {rev}, but git push failed: {}",
                stderr.trim()
            ));
        }
        pushed = true;
    }

    Ok(GitCommitPushResult {
        committed: true,
        pushed,
        commit_hash: rev.clone(),
        stdout,
        stderr,
        message: if pushed {
            format!("Committed {rev} and pushed cleanly.")
        } else {
            format!("Committed {rev} cleanly.")
        },
    })
}

#[tauri::command]
pub fn read_local_overrides(pack_dir: String) -> Result<LocalOverrides, String> {
    read_local_overrides_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn write_local_overrides(
    pack_dir: String,
    overrides: LocalOverrides,
) -> Result<String, String> {
    write_local_overrides_core(Path::new(&pack_dir), &overrides)
}

#[tauri::command]
pub fn secret_scan_pack(pack_dir: String) -> Result<SecretScanReport, String> {
    secret_scan_pack_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn git_status_diff(pack_dir: String) -> Result<GitStatusDiffReport, String> {
    git_status_diff_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn git_commit_push(
    pack_dir: String,
    message: String,
    push: Option<bool>,
    remote: Option<String>,
    branch: Option<String>,
) -> Result<GitCommitPushResult, String> {
    git_commit_push_core(
        Path::new(&pack_dir),
        &message,
        push.unwrap_or(false),
        remote.as_deref(),
        branch.as_deref(),
    )
}
