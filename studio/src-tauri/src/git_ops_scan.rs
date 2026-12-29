//! Secret & PII scanner for pack repositories (Spec 008 hardened).
//!
//! Enforces:
//! - Detection of Bearer tokens, JWTs, Cookies, DB DSNs, API keys, PEM keys, Chinese phone/ID PII.
//! - NO `${` / `{{` bypass: real secrets containing template characters are still blocked;
//!   only pure placeholder tokens (e.g. `${VAR_NAME}` or `{{VAR_NAME}}`) are ignored.

use regex::Regex;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::Path;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SecretFinding {
    pub file_path: String,
    pub rule: String,
    pub message: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SecretScanReport {
    pub clean: bool,
    pub files_scanned: usize,
    pub excluded_local_override: bool,
    pub findings: Vec<SecretFinding>,
}

fn is_widget_dist_path(slashed: &str) -> bool {
    let parts: Vec<&str> = slashed.split('/').collect();
    parts.len() >= 3 && parts[0] == "widgets" && parts[2] == "dist"
}

/// Only allows exact pure env-var placeholder values like `${API_TOKEN}` or `{{API_TOKEN}}`,
/// preventing the historical `matched.contains("${")` secret-scanner bypass.
fn is_pure_placeholder_value(matched: &str) -> bool {
    let val = matched
        .split_once(':')
        .or_else(|| matched.split_once('='))
        .map(|(_, r)| r)
        .unwrap_or(matched)
        .trim()
        .trim_start_matches("Bearer")
        .trim()
        .trim_matches('"')
        .trim_matches('\'');
    let is_env_brace = val.starts_with("${")
        && val.ends_with('}')
        && val.len() > 3
        && val[2..val.len() - 1]
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '.');
    let is_mustache = val.starts_with("{{")
        && val.ends_with("}}")
        && val.len() > 4
        && val[2..val.len() - 2]
            .trim()
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '.');
    is_env_brace || is_mustache
}

/// Scans pack repository files for leaked secrets or PII, strictly excluding
/// `.fde-local.json`, `.git/`, `node_modules/`, and `widgets/*/dist/`.
pub fn secret_scan_pack_core(pack_dir: &Path) -> Result<SecretScanReport, String> {
    if !pack_dir.is_dir() {
        return Err(format!(
            "Pack directory does not exist: '{}'",
            pack_dir.display()
        ));
    }

    let patterns: [(&str, Regex); 12] = [
        (
            "bearer_token",
            Regex::new(r#"Bearer\s+[^\s'"\x60]{8,}"#).unwrap(),
        ),
        (
            "jwt_token",
            Regex::new(r"\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{8,}\b")
                .unwrap(),
        ),
        (
            "cookie_header",
            Regex::new(r"(?im)\b(?:set-)?cookie\s*:\s*[^\r\n]{8,}").unwrap(),
        ),
        (
            "db_dsn",
            Regex::new(r#"(?i)\b(?:postgres|postgresql|mysql|mariadb|redis|rediss|mongodb|mongodb\+srv)://[^:\s'"\x60]+:[^@\s'"\x60]+@[^\s'"\x60]+"#)
                .unwrap(),
        ),
        (
            "openai_api_key",
            Regex::new(r"\bsk-[A-Za-z0-9_\-]{16,}\b").unwrap(),
        ),
        (
            "github_pat",
            Regex::new(r"\b(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b").unwrap(),
        ),
        (
            "aws_access_key",
            Regex::new(r"\bAKIA[0-9A-Z]{16}\b").unwrap(),
        ),
        (
            "private_key_pem",
            Regex::new(r"-----BEGIN (RSA |EC |DSA |OPENSSH )?PRIVATE KEY-----").unwrap(),
        ),
        (
            "inline_secret_value",
            Regex::new(
                r"(?i)\b(api_key|secret_key|access_token|client_secret|x-c3-token)\s*[:=]\s*[\x22']?[^\s\x22']{12,}[\x22']?",
            )
            .unwrap(),
        ),
        (
            "fde_dev_token",
            Regex::new(r"\bfdetok_[A-Za-z0-9_\-]{8,}\b").unwrap(),
        ),
        (
            "cn_id_card",
            Regex::new(r"\b[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b")
                .unwrap(),
        ),
        (
            "cn_phone",
            Regex::new(r"(?:^|[^0-9])1[3-9]\d{9}(?:$|[^0-9])").unwrap(),
        ),
    ];

    let mut findings = Vec::new();
    let mut files_scanned = 0usize;
    let mut excluded_local_override = false;

    fn walk(
        root: &Path,
        current: &Path,
        patterns: &[(&str, Regex); 12],
        findings: &mut Vec<SecretFinding>,
        files_scanned: &mut usize,
        excluded_local_override: &mut bool,
    ) -> Result<(), String> {
        let mut entries: Vec<_> = fs::read_dir(current)
            .map_err(|e| format!("read dir '{}': {e}", current.display()))?
            .filter_map(|e| e.ok())
            .collect();
        entries.sort_by_key(|e| e.file_name());

        for entry in entries {
            let path = entry.path();
            let rel = path
                .strip_prefix(root)
                .unwrap_or(&path)
                .to_string_lossy()
                .replace('\\', "/");
            let file_name = entry.file_name().to_string_lossy().to_string();
            let lower_name = file_name.to_ascii_lowercase();

            if path.is_dir() {
                if matches!(file_name.as_str(), ".git" | "node_modules" | ".fde")
                    || is_widget_dist_path(&rel)
                {
                    continue;
                }
                walk(
                    root,
                    &path,
                    patterns,
                    findings,
                    files_scanned,
                    excluded_local_override,
                )?;
                continue;
            }

            if lower_name == ".fde-local.json" {
                *excluded_local_override = true;
                continue;
            }
            if is_widget_dist_path(&rel) || lower_name.ends_with(".tar.gz") {
                continue;
            }

            *files_scanned += 1;

            if lower_name.contains(".secret")
                || lower_name.starts_with(".env")
                || lower_name.ends_with(".pem")
                || lower_name.ends_with(".key")
            {
                findings.push(SecretFinding {
                    file_path: rel.clone(),
                    rule: "forbidden_secret_file".to_string(),
                    message: format!("Dirty/secret file '{}' must not exist in pack repository", rel),
                });
                continue;
            }

            let Ok(raw) = fs::read(&path) else {
                continue;
            };
            if raw.contains(&0) {
                continue;
            }
            let content = String::from_utf8_lossy(&raw);
            for (rule_name, re) in patterns {
                for m in re.find_iter(&content) {
                    if is_pure_placeholder_value(m.as_str()) {
                        continue;
                    }
                    findings.push(SecretFinding {
                        file_path: rel.clone(),
                        rule: (*rule_name).to_string(),
                        message: format!("Potential secret/PII ({rule_name}) detected in '{rel}'"),
                    });
                    break;
                }
            }
        }
        Ok(())
    }

    walk(
        pack_dir,
        pack_dir,
        &patterns,
        &mut findings,
        &mut files_scanned,
        &mut excluded_local_override,
    )?;

    Ok(SecretScanReport {
        clean: findings.is_empty(),
        files_scanned,
        excluded_local_override,
        findings,
    })
}
