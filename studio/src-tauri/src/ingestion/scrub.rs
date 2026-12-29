use regex::Regex;
use serde::{Deserialize, Serialize};
use std::sync::OnceLock;

use crate::hub_client::{
    default_policy_cache_path, verify_cached_studio_policy, EffectiveStudioPolicy,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ScrubbedResult {
    pub text: String,
    pub redaction_count: usize,
    pub redacted_categories: Vec<String>,
}

fn scrub_rules() -> &'static [(&'static str, Regex, &'static str); 14] {
    static RULES: OnceLock<[(&'static str, Regex, &'static str); 14]> = OnceLock::new();
    RULES.get_or_init(|| {
        [
            (
                "private_key_pem",
                Regex::new(r"(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----")
                    .unwrap(),
                "[REDACTED_PRIVATE_KEY]",
            ),
            (
                "db_dsn",
                Regex::new(r#"(?i)\b(postgres|postgresql|mysql|mariadb|redis|rediss|mongodb|mongodb\+srv)://[^\s'"\x60<>]+"#)
                    .unwrap(),
                "[REDACTED_DSN]",
            ),
            (
                "jwt_token",
                Regex::new(r"\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{8,}\b")
                    .unwrap(),
                "[REDACTED_JWT]",
            ),
            (
                "cookie_header",
                Regex::new(r"(?im)\b((?:set-)?cookie)\s*:\s*[^\r\n]+").unwrap(),
                "$1: [REDACTED_COOKIE]",
            ),
            (
                "bearer_token",
                Regex::new(r"Bearer\s+[A-Za-z0-9._\-]{8,}").unwrap(),
                "Bearer [REDACTED_TOKEN]",
            ),
            (
                "fde_dev_token",
                Regex::new(r"\bfdetok_[A-Za-z0-9_\-]{8,}\b").unwrap(),
                "[REDACTED_FDE_TOKEN]",
            ),
            (
                "openai_api_key",
                Regex::new(r"\bsk-[A-Za-z0-9_\-]{16,}\b").unwrap(),
                "[REDACTED_API_KEY]",
            ),
            (
                "github_pat",
                Regex::new(r"\b(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b").unwrap(),
                "[REDACTED_GH_TOKEN]",
            ),
            (
                "aws_access_key",
                Regex::new(r"\bAKIA[0-9A-Z]{16}\b").unwrap(),
                "[REDACTED_AWS_KEY]",
            ),
            (
                "inline_secret_kv",
                Regex::new(
                    r#"(?i)\b(api_key|secret_key|access_token|client_secret|password|passwd|private_token|x-c3-token)\s*([:=])\s*["']?[A-Za-z0-9_\-\./+=]{8,}["']?"#,
                )
                .unwrap(),
                "$1$2[REDACTED_SECRET]",
            ),
            (
                "cn_id_card",
                Regex::new(r"\b[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b")
                    .unwrap(),
                "[REDACTED_ID_CARD]",
            ),
            (
                "cn_phone",
                Regex::new(r"(?:^|[^0-9])(1[3-9]\d{9})(?:$|[^0-9])").unwrap(),
                " [REDACTED_PHONE] ",
            ),
            (
                "rfc1918_ip",
                Regex::new(
                    r"\b(?:10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|127\.0\.0\.1)\b",
                )
                .unwrap(),
                "[REDACTED_INTERNAL_IP]",
            ),
            (
                "cloud_metadata_ip",
                Regex::new(r"\b169\.254\.169\.254\b").unwrap(),
                "[REDACTED_METADATA_IP]",
            ),
        ]
    })
}

pub fn scrub_cloud_context(input: &str) -> ScrubbedResult {
    let rules = scrub_rules();
    let mut current = input.to_string();
    let mut redaction_count = 0usize;
    let mut categories = Vec::new();

    for (cat, re, replacement) in rules {
        if re.is_match(&current) {
            let matches = re.find_iter(&current).count();
            redaction_count += matches;
            categories.push((*cat).to_string());
            current = re.replace_all(&current, *replacement).to_string();
        }
    }

    ScrubbedResult {
        text: current,
        redaction_count,
        redacted_categories: categories,
    }
}

/// Detects dynamic PII/identifier JSON object keys (phone numbers, emails, UUIDs, pure numeric IDs,
/// Chinese resident IDs) so traffic schema extraction collapses them instead of leaking PII keys.
pub fn is_dynamic_pii_object_key(key: &str) -> bool {
    let k = key.trim();
    if k.is_empty() {
        return false;
    }
    if k.contains('@') && k.contains('.') {
        return true;
    }
    if k.len() >= 6 && k.chars().all(|c| c.is_ascii_digit()) {
        return true;
    }
    if k.len() == 18 && k[..17].chars().all(|c| c.is_ascii_digit()) {
        return true;
    }
    if k.len() == 36
        && k.as_bytes()[8] == b'-'
        && k.as_bytes()[13] == b'-'
        && k.as_bytes()[18] == b'-'
        && k.as_bytes()[23] == b'-'
    {
        return true;
    }
    false
}

pub fn scrub_json_for_cloud(val: &serde_json::Value) -> serde_json::Value {
    match val {
        serde_json::Value::String(s) => serde_json::Value::String(scrub_cloud_context(s).text),
        serde_json::Value::Array(arr) => {
            serde_json::Value::Array(arr.iter().map(scrub_json_for_cloud).collect())
        }
        serde_json::Value::Object(map) => {
            let mut out = serde_json::Map::new();
            for (k, v) in map {
                out.insert(k.clone(), scrub_json_for_cloud(v));
            }
            serde_json::Value::Object(out)
        }
        other => other.clone(),
    }
}

pub fn enforce_cloud_ai_policy(
    using_personal_byo_key: bool,
    policy_override: Option<&EffectiveStudioPolicy>,
) -> Result<(), String> {
    if !using_personal_byo_key {
        return Ok(());
    }
    let policy = match policy_override {
        Some(p) => p.clone(),
        None => {
            let key = std::env::var("FDE_STUDIO_POLICY_KEY").unwrap_or_else(|_| {
                let user = std::env::var("USER")
                    .or_else(|_| std::env::var("USERNAME"))
                    .unwrap_or_else(|_| "fde-studio-local".to_string());
                format!("fde-studio-offline-policy-seal-v1::{user}")
            });
            verify_cached_studio_policy(&default_policy_cache_path(), &key)
        }
    };
    if !policy.allow_personal_byo_key {
        return Err(format!(
            "Enterprise studio_policy blocks personal BYO cloud AI key: {}",
            policy.reason
        ));
    }
    Ok(())
}
