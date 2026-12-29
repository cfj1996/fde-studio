//! Fail-Closed 3-state `side_effect_class`, destructive verb blacklist, and canonical `op_id`
//! builder for Spec 008.
//!
//! Security invariants:
//! - Unmatched HTTP method MUST be `UNKNOWN` (never `GET`).
//! - `POST` defaults to `unknown_needs_review` (AI is forbidden from downgrading to `read_only`).
//! - Explicit human confirmation promotes `POST` -> `read_only_confirmed` ONLY if path does NOT
//!   match the destructive verb blacklist.
//! - Dangerous `GET` paths (e.g. `/delete`, `/remove`, `/destroy`) are flagged `mutation`.

use regex::Regex;
use std::sync::OnceLock;

pub const SIDE_EFFECT_READ_ONLY: &str = "read_only";
pub const SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW: &str = "unknown_needs_review";
pub const SIDE_EFFECT_READ_ONLY_CONFIRMED: &str = "read_only_confirmed";
pub const SIDE_EFFECT_MUTATION: &str = "mutation";

fn destructive_verb_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|[/_\-.])(delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch|destroy|drop|purge|upload|import)(?:$|[/_\-.0-9]|[A-Z])|(?:delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch|destroy|upload|import)(?:$|[/_\-.0-9])",
        )
        .unwrap()
    })
}

fn destructive_camel_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|[/_\-.])(?:sup|sub|batch|do|force|soft|hard|logic)?(?:delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch|destroy|upload|import)\b",
        )
        .unwrap()
    })
}

pub fn path_matches_destructive_verb(norm_path: &str) -> Option<String> {
    let p = norm_path.trim();
    if let Some(m) = destructive_verb_re().find(p) {
        return Some(m.as_str().trim_matches(|c| c == '/' || c == '_' || c == '-').to_string());
    }
    if let Some(m) = destructive_camel_re().find(p) {
        return Some(m.as_str().trim_matches(|c| c == '/' || c == '_' || c == '-').to_string());
    }
    None
}

fn dangerous_get_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| {
        Regex::new(
            r"(?i)(?:^|[/_\-.])(delete|remove|destroy|drop|purge|cancel|refund|pay)(?:$|[/_\-.0-9])|(?:Delete|Remove|Destroy|Cancel|Refund)\b",
        )
        .unwrap()
    })
}

pub fn is_dangerous_get_path(norm_path: &str) -> bool {
    dangerous_get_re().is_match(norm_path.trim())
}

/// Fail-closed 3-state classifier for HTTP/RPC operations.
pub fn classify_side_effect(method: &str, norm_path: &str) -> &'static str {
    classify_side_effect_with_summary(method, norm_path, "")
}

const ZH_WRITE_VERBS: &[&str] = &[
    "编辑", "修改", "保存", "新增", "新建", "创建", "添加", "删除", "复制", "设置", "上下架",
    "上架", "下架", "增减", "导入", "更新", "审核", "提交", "取消", "退款", "绑定", "解绑",
    "改价", "调价", "发布", "同步", "清空", "刷新", "作废", "启用", "停用", "禁用",
];

const EN_WRITE_PATH_TOKENS: &[&str] = &[
    "copy", "set", "edit", "save", "add", "del", "update", "publish", "sync", "import", "apply",
    "flush", "create", "remove", "bind", "unbind", "upload", "onoff", "delete", "cancel",
    "refund", "audit", "approve", "submit", "batch",
];

const QUERY_HINTS: &[&str] = &[
    "分页", "查询", "列表", "搜索", "详情", "回显", "统计", "数量", "验证", "校验", "检查",
    "/page", "/list", "/query", "/search", "/detail", "/get", "/info", "/count", "/esbypage",
    "bypage", "find",
];

fn path_has_en_write_token(norm_path: &str) -> bool {
    let lower = norm_path.trim().to_ascii_lowercase();
    for seg in lower.split(['/', '_', '-', '.']) {
        if seg.is_empty() || seg.starts_with('{') {
            continue;
        }
        if EN_WRITE_PATH_TOKENS
            .iter()
            .any(|tok| seg == *tok || seg.starts_with(tok) || seg.ends_with(tok))
        {
            return true;
        }
    }
    false
}

/// Fail-closed 3-state classifier using HTTP method + normalized path + Chinese/English summary.
/// - Write verbs in path or summary on POST/PUT/PATCH/DELETE -> `mutation` (requires approval + readback).
/// - Query-like POST endpoints (e.g. `/page`, `查询`, `列表`, `详情`) -> `unknown_needs_review` (requires human POST read-only sign-off).
/// - Dangerous GET paths (`/delete`, `/remove`) -> `mutation`.
pub fn classify_side_effect_with_summary(
    method: &str,
    norm_path: &str,
    summary: &str,
) -> &'static str {
    let upper = method.trim().to_ascii_uppercase();
    let sum_trim = summary.trim();
    let sum_lower = sum_trim.to_ascii_lowercase();
    let path_lower = norm_path.trim().to_ascii_lowercase();

    match upper.as_str() {
        "GET" | "HEAD" | "OPTIONS" => {
            if is_dangerous_get_path(norm_path) {
                SIDE_EFFECT_MUTATION
            } else {
                SIDE_EFFECT_READ_ONLY
            }
        }
        "PUT" | "PATCH" | "DELETE" => SIDE_EFFECT_MUTATION,
        "POST" => {
            let has_zh_write = ZH_WRITE_VERBS.iter().any(|v| sum_trim.contains(v));
            let has_en_write = path_matches_destructive_verb(norm_path).is_some()
                || path_has_en_write_token(norm_path)
                || EN_WRITE_PATH_TOKENS
                    .iter()
                    .any(|tok| sum_lower.split(|c: char| !c.is_ascii_alphanumeric()).any(|w| w == *tok));
            let has_query_hint = QUERY_HINTS
                .iter()
                .any(|q| path_lower.contains(q) || sum_trim.contains(q) || sum_lower.contains(q));

            if has_zh_write || (has_en_write && !has_query_hint) {
                SIDE_EFFECT_MUTATION
            } else if has_query_hint {
                SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW
            } else if has_en_write {
                SIDE_EFFECT_MUTATION
            } else {
                SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW
            }
        }
        _ => SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW,
    }
}

/// Validates human confirmation attempting to mark a `POST` endpoint as `read_only_confirmed`.
/// Rejects if the path matches any destructive verb in the blacklist.
pub fn confirm_post_read_only(
    method: &str,
    norm_path: &str,
    human_confirmed: bool,
) -> Result<&'static str, String> {
    let upper = method.trim().to_ascii_uppercase();
    if upper != "POST" {
        return Ok(classify_side_effect(&upper, norm_path));
    }
    if let Some(verb) = path_matches_destructive_verb(norm_path) {
        return Err(format!(
            "DESTRUCTIVE_VERB_BLOCKED: POST '{norm_path}' matches destructive verb '{verb}' and cannot be confirmed as read_only"
        ));
    }
    if !human_confirmed {
        return Err(format!(
            "POST_READONLY_CONFIRM_REQUIRED: POST '{norm_path}' requires explicit human confirmation to treat as read_only_confirmed"
        ));
    }
    Ok(SIDE_EFFECT_READ_ONLY_CONFIRMED)
}

pub fn is_side_effect_read_safe(side_effect_class: &str) -> bool {
    matches!(
        side_effect_class,
        SIDE_EFFECT_READ_ONLY | SIDE_EFFECT_READ_ONLY_CONFIRMED
    )
}

/// Canonical operation ID key: `(connector_id, protocol, method, norm_path, dispatch_key)`.
/// Supports REST as well as GraphQL/RPC single-endpoint dispatches cleanly without collisions.
pub fn build_canonical_op_id(
    connector_id: &str,
    protocol: &str,
    method: &str,
    norm_path: &str,
    dispatch_key: Option<&str>,
) -> String {
    let conn = connector_id.trim();
    let proto = if protocol.trim().is_empty() {
        "http".to_string()
    } else {
        protocol.trim().to_ascii_lowercase()
    };
    let meth = if method.trim().is_empty() {
        "UNKNOWN".to_string()
    } else {
        method.trim().to_ascii_uppercase()
    };
    let path = if norm_path.trim().is_empty() {
        "/".to_string()
    } else {
        norm_path.trim().to_string()
    };
    match dispatch_key.map(str::trim).filter(|s| !s.is_empty()) {
        Some(dk) => format!("{conn}::{proto}::{meth}::{path}::{dk}"),
        None => format!("{conn}::{proto}::{meth}::{path}"),
    }
}
