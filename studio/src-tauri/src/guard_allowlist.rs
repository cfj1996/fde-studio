//! Strict local live-verify guard (Spec Kit 006 · FR-007 / T023).
//! Enforces explicit `allowed_test_hosts` allowlist, rejects bare IPs & cloud metadata ranges,
//! rejects `prod` env, blocks cross-origin write redirects, and classifies mutations by real HTTP method.

use serde::{Deserialize, Serialize};
use std::net::IpAddr;
use url::Url;

pub const ERR_HOST_NOT_IN_ALLOWLIST: &str = "HOST_NOT_IN_ALLOWLIST";
pub const ERR_BARE_IP_FORBIDDEN: &str = "BARE_IP_FORBIDDEN";
pub const ERR_CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED: &str = "CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED";
pub const ERR_DISGUISED_MUTATION_BLOCKED: &str = "DISGUISED_MUTATION_BLOCKED";
pub const ERR_PROD_ENV_FORBIDDEN: &str = "PROD_ENV_FORBIDDEN";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LiveGuardDecision {
    pub normalized_host: String,
    pub is_mutation: bool,
}

/// Real HTTP method classification: anything other than `GET | HEAD | OPTIONS` is a mutation.
pub fn is_http_method_mutation(method: &str) -> bool {
    !matches!(
        method.trim().to_ascii_uppercase().as_str(),
        "GET" | "HEAD" | "OPTIONS"
    )
}

fn extract_host_lower(raw_url: &str) -> Option<String> {
    let trimmed = raw_url.trim();
    if trimmed.is_empty() {
        return None;
    }
    let parsed = Url::parse(trimmed).or_else(|_| Url::parse(&format!("https://{trimmed}")));
    let host = parsed.ok()?.host_str()?.trim().to_ascii_lowercase();
    if host.is_empty() {
        None
    } else {
        Some(host)
    }
}

/// Detects bare IPv4/IPv6 addresses (including bracketed IPv6) and cloud metadata hostnames.
pub fn is_bare_ip_or_metadata_host(raw_url: &str) -> bool {
    let Some(host) = extract_host_lower(raw_url) else {
        return true;
    };
    let unbracketed = host.trim_start_matches('[').trim_end_matches(']');
    if unbracketed.parse::<IpAddr>().is_ok() {
        return true;
    }
    if matches!(
        unbracketed,
        "localhost"
            | "metadata.google.internal"
            | "metadata"
            | "instance-data"
            | "instance-data.ec2.internal"
    ) {
        return true;
    }
    // Block integer/hex/octal IPv4 obfuscation (e.g. http://2130706433 or 0x7f000001)
    if unbracketed.chars().all(|c| c.is_ascii_digit())
        || unbracketed.starts_with("0x") && unbracketed[2..].chars().all(|c| c.is_ascii_hexdigit())
    {
        return true;
    }
    false
}

/// Matches a host against `allowed_test_hosts` supporting exact domain and `*.suffix` wildcard.
pub fn matches_allowed_host(host: &str, allowed_hosts: &[String]) -> bool {
    let h = host.trim().to_ascii_lowercase();
    if h.is_empty() || allowed_hosts.is_empty() {
        return false;
    }
    for entry in allowed_hosts {
        let pat = entry.trim().to_ascii_lowercase();
        if pat.is_empty() {
            continue;
        }
        if let Some(suffix) = pat.strip_prefix("*.") {
            if !suffix.is_empty() && h.ends_with(&format!(".{suffix}")) {
                return true;
            }
        } else if h == pat {
            return true;
        }
    }
    false
}

/// Enforces all iron-gate invariants before any local live verification HTTP call executes.
pub fn enforce_live_verify_guard(
    env: &str,
    target_url: &str,
    http_method: &str,
    declared_kind: &str,
    allowed_test_hosts: &[String],
) -> Result<LiveGuardDecision, String> {
    enforce_live_verify_guard_with_confirmation(
        env,
        target_url,
        http_method,
        declared_kind,
        allowed_test_hosts,
        false,
    )
}

/// Fail-closed live-verify guard supporting human-confirmed read-only `POST` probes (Spec 008):
/// - `POST` declared as `query` is BLOCKED unless `post_read_only_confirmed == true` AND path passes
///   destructive verb blacklist.
/// - Dangerous `GET` paths (`/delete`, `/remove`, `/destroy`) are classified as mutations and blocked
///   from being treated as `query`.
pub fn enforce_live_verify_guard_with_confirmation(
    env: &str,
    target_url: &str,
    http_method: &str,
    declared_kind: &str,
    allowed_test_hosts: &[String],
    post_read_only_confirmed: bool,
) -> Result<LiveGuardDecision, String> {
    let norm_env = env.trim().to_ascii_lowercase();
    if !matches!(norm_env.as_str(), "dev" | "staging") {
        return Err(format!(
            "{ERR_PROD_ENV_FORBIDDEN}: live verification is restricted to dev/staging, got '{env}'"
        ));
    }
    if allowed_test_hosts.is_empty() {
        return Err(format!(
            "{ERR_HOST_NOT_IN_ALLOWLIST}: allowed_test_hosts must be explicitly configured"
        ));
    }
    let Some(host) = extract_host_lower(target_url) else {
        return Err(format!(
            "{ERR_HOST_NOT_IN_ALLOWLIST}: invalid target URL '{target_url}'"
        ));
    };
    if is_bare_ip_or_metadata_host(target_url) {
        return Err(format!(
            "{ERR_BARE_IP_FORBIDDEN}: bare IP or metadata host '{host}' is forbidden in live verification"
        ));
    }
    if !matches_allowed_host(&host, allowed_test_hosts) {
        return Err(format!(
            "{ERR_HOST_NOT_IN_ALLOWLIST}: target host '{host}' is not in allowed_test_hosts"
        ));
    }
    let path_part = Url::parse(target_url)
        .map(|u| u.path().to_string())
        .unwrap_or_else(|_| target_url.to_string());
    let upper_method = http_method.trim().to_ascii_uppercase();
    let is_dangerous_get = upper_method == "GET" && is_dangerous_get_path(&path_part);
    if is_dangerous_get && declared_kind.trim().eq_ignore_ascii_case("query") {
        return Err(format!(
            "{ERR_DISGUISED_MUTATION_BLOCKED}: dangerous GET path '{path_part}' is flagged as mutation"
        ));
    }
    let mut is_mutation = is_http_method_mutation(&upper_method) || is_dangerous_get;
    if upper_method == "POST" && declared_kind.trim().eq_ignore_ascii_case("query") {
        if post_read_only_confirmed {
            confirm_post_read_only_path(&path_part).map_err(|e| {
                format!("{ERR_DISGUISED_MUTATION_BLOCKED}: {e}")
            })?;
            is_mutation = false;
        } else {
            return Err(format!(
                "{ERR_DISGUISED_MUTATION_BLOCKED}: HTTP method 'POST' cannot be declared as query without human read_only_confirmed sign-off"
            ));
        }
    } else if is_mutation && declared_kind.trim().eq_ignore_ascii_case("query") {
        return Err(format!(
            "{ERR_DISGUISED_MUTATION_BLOCKED}: HTTP method '{http_method}' cannot be declared as query"
        ));
    }
    Ok(LiveGuardDecision {
        normalized_host: host,
        is_mutation,
    })
}

fn is_dangerous_get_path(norm_path: &str) -> bool {
    static RE: std::sync::OnceLock<regex::Regex> = std::sync::OnceLock::new();
    let re = RE.get_or_init(|| {
        regex::Regex::new(
            r"(?i)(?:^|[/_\-.])(delete|remove|destroy|drop|purge|cancel|refund|pay)(?:$|[/_\-.0-9])|(?:Delete|Remove|Destroy|Cancel|Refund)\b",
        )
        .unwrap()
    });
    re.is_match(norm_path.trim())
}

fn confirm_post_read_only_path(norm_path: &str) -> Result<(), String> {
    static RE: std::sync::OnceLock<regex::Regex> = std::sync::OnceLock::new();
    let re = RE.get_or_init(|| {
        regex::Regex::new(
            r"(?i)(?:^|[/_\-.])(delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch|destroy|drop|purge|upload|import)(?:$|[/_\-.0-9]|[A-Z])|(?:delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch|destroy|upload|import)(?:$|[/_\-.0-9])",
        )
        .unwrap()
    });
    if let Some(m) = re.find(norm_path.trim()) {
        let verb = m.as_str().trim_matches(|c| c == '/' || c == '_' || c == '-');
        return Err(format!(
            "DESTRUCTIVE_VERB_BLOCKED: POST '{norm_path}' matches destructive verb '{verb}' and cannot be confirmed as read_only"
        ));
    }
    Ok(())
}

/// Validates redirect responses (301/302/303/307/308), hard-blocking cross-origin write redirects
/// and any redirect toward bare IPs or hosts outside `allowed_test_hosts`.
pub fn enforce_redirect_target(
    origin_url: &str,
    redirect_location: &str,
    http_method: &str,
    allowed_test_hosts: &[String],
) -> Result<(), String> {
    let origin = Url::parse(origin_url).map_err(|e| format!("invalid origin URL: {e}"))?;
    let next = origin
        .join(redirect_location.trim())
        .map_err(|e| format!("invalid redirect location: {e}"))?;

    let is_mutation = is_http_method_mutation(http_method);
    let same_origin = origin.scheme() == next.scheme()
        && origin.host_str() == next.host_str()
        && origin.port_or_known_default() == next.port_or_known_default();

    if is_mutation && !same_origin {
        return Err(format!(
            "{ERR_CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED}: cross-origin write redirect from '{}' to '{}' blocked",
            origin.host_str().unwrap_or(""),
            next.host_str().unwrap_or("")
        ));
    }
    let next_str = next.as_str();
    if is_bare_ip_or_metadata_host(next_str) {
        return Err(format!(
            "{ERR_BARE_IP_FORBIDDEN}: redirect target '{}' is bare IP or metadata host",
            next.host_str().unwrap_or("")
        ));
    }
    let next_host = next.host_str().unwrap_or("").to_ascii_lowercase();
    if !matches_allowed_host(&next_host, allowed_test_hosts) {
        return Err(format!(
            "{ERR_HOST_NOT_IN_ALLOWLIST}: redirect host '{next_host}' is outside allowed_test_hosts"
        ));
    }
    Ok(())
}
