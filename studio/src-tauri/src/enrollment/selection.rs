//! Deterministic unique `capabilityId` generation, junk test endpoint filtering,
//! and smart default selective inclusion (`included: bool`) for Enrollment Proposals (Spec 008).

use sha2::{Digest, Sha256};
use std::collections::HashSet;

use super::types::ProposedCapabilityDraft;

fn sanitize_seg(seg: &str) -> String {
    seg.chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() {
                c.to_ascii_lowercase()
            } else {
                '_'
            }
        })
        .collect::<String>()
        .trim_matches('_')
        .to_string()
}

/// Builds a deterministic, 100%-unique `capabilityId` from the last 2-3 meaningful path segments,
/// appending a 4-hex SHA-256 disambiguator if any collision still occurs within the proposal.
pub(crate) fn build_unique_capability_id(
    module_prefix: &str,
    method: &str,
    norm_path: &str,
    op_id: &str,
    used: &mut HashSet<String>,
) -> String {
    let segs: Vec<String> = norm_path
        .split('/')
        .map(str::trim)
        .filter(|s| {
            !s.is_empty()
                && !s.starts_with('{')
                && !matches!(
                    s.to_ascii_lowercase().as_str(),
                    "api" | "v1" | "v2" | "v3" | "admin"
                )
        })
        .map(sanitize_seg)
        .filter(|s| !s.is_empty())
        .collect();

    let tail_len = segs.len().min(3);
    let tail = if tail_len == 0 {
        "op".to_string()
    } else {
        segs[segs.len() - tail_len..].join("_")
    };
    let base = format!("{module_prefix}.{}_{}", method.to_ascii_lowercase(), tail);
    if used.insert(base.clone()) {
        return base;
    }

    let hex4 = &hex::encode(Sha256::digest(op_id.as_bytes()))[..4];
    let candidate = format!("{base}_{hex4}");
    if used.insert(candidate.clone()) {
        return candidate;
    }
    let mut seq = 2usize;
    loop {
        let next = format!("{base}_{hex4}_{seq}");
        if used.insert(next.clone()) {
            return next;
        }
        seq += 1;
    }
}

/// Detects junk test/debug/flush endpoints that should default to `included = false`.
pub(crate) fn is_junk_test_capability(name: &str, norm_path: &str) -> bool {
    let nl = name.trim().to_ascii_lowercase();
    let pl = norm_path.trim().to_ascii_lowercase();
    let last_seg = pl
        .rsplit('/')
        .find(|s| !s.is_empty() && !s.starts_with('{'))
        .unwrap_or("");
    let junk_exact = |s: &str| {
        matches!(
            s,
            "test"
                | "test1"
                | "test2"
                | "test3"
                | "test-get"
                | "test-post"
                | "test-put"
                | "test-delete"
                | "flush"
                | "debug"
                | "demo"
                | "ping"
                | "health"
        )
    };
    if junk_exact(&nl) || junk_exact(last_seg) {
        return true;
    }
    if pl.contains("/test/")
        || pl.ends_with("/test")
        || pl.contains("/flush")
        || nl.starts_with("test-")
        || nl.starts_with("test_")
        || (nl.starts_with("test") && nl[4..].chars().all(|c| c.is_ascii_digit()))
    {
        return true;
    }
    false
}

fn core_business_priority(cap: &ProposedCapabilityDraft) -> i32 {
    let paths: String = cap
        .pipeline_steps
        .iter()
        .map(|s| s.norm_path.as_str())
        .collect::<Vec<_>>()
        .join(" ");
    if is_junk_test_capability(&cap.name, &paths) {
        return -1000;
    }
    let hay = format!("{} {}", cap.name, paths).to_ascii_lowercase();
    let mut score = 0i32;
    if cap.execution_mode == "declarative" {
        score += 20;
    }
    if cap.action_kind == "query" && !cap.requires_post_read_only_confirm {
        score += 35;
    }
    if hay.contains("page")
        || hay.contains("list")
        || hay.contains("分页")
        || hay.contains("列表")
    {
        score += 40;
    }
    if hay.contains("detail")
        || hay.contains("byid")
        || hay.contains("info")
        || hay.contains("详情")
        || hay.contains("查询")
    {
        score += 35;
    }
    if hay.contains("save")
        || hay.contains("edit")
        || hay.contains("update")
        || hay.contains("编辑")
        || hay.contains("保存")
        || hay.contains("上下架")
        || hay.contains("status")
        || hay.contains("onoff")
    {
        score += 25;
    }
    if hay.contains("delete") || hay.contains("remove") || hay.contains("删除") {
        score -= 10;
    }
    score
}

/// Applies smart default selective inclusion (`included: bool`):
/// - If `prompt_hint` names specific actions, selects matching non-junk capabilities.
/// - Otherwise, when `caps.len() > 8`, selects only the top 7 high-value core non-junk
///   capabilities (skipping junk `test`/`flush` endpoints) so the user isn't flooded.
pub(crate) fn apply_smart_default_inclusion(
    caps: &mut [ProposedCapabilityDraft],
    prompt_hint: &str,
) {
    if caps.is_empty() {
        return;
    }
    let terms: Vec<String> = prompt_hint
        .split(|c: char| matches!(c, '、' | ',' | '，' | ';' | '；' | ' ' | '\n' | ':' | '：'))
        .map(str::trim)
        .filter(|s| s.chars().count() >= 2)
        .map(|s| s.to_ascii_lowercase())
        .collect();

    if !terms.is_empty() {
        let mut matched_any = false;
        for cap in caps.iter_mut() {
            let paths: String = cap
                .pipeline_steps
                .iter()
                .map(|s| s.norm_path.as_str())
                .collect::<Vec<_>>()
                .join(" ");
            if is_junk_test_capability(&cap.name, &paths) {
                cap.included = false;
                continue;
            }
            let hay = format!("{} {} {}", cap.name, cap.capability_id, paths).to_ascii_lowercase();
            let hit = terms.iter().any(|t| hay.contains(t));
            cap.included = hit;
            if hit {
                matched_any = true;
            }
        }
        if matched_any {
            return;
        }
    }

    if caps.len() <= 8 {
        let mut any_included = false;
        for cap in caps.iter_mut() {
            let paths: String = cap
                .pipeline_steps
                .iter()
                .map(|s| s.norm_path.as_str())
                .collect::<Vec<_>>()
                .join(" ");
            cap.included = !is_junk_test_capability(&cap.name, &paths);
            if cap.included {
                any_included = true;
            }
        }
        if !any_included {
            caps[0].included = true;
        }
        return;
    }

    // > 8 capabilities: select top 7 non-junk core capabilities
    let mut ranked: Vec<(usize, i32)> = caps
        .iter()
        .enumerate()
        .map(|(i, c)| (i, core_business_priority(c)))
        .collect();
    ranked.sort_by(|a, b| b.1.cmp(&a.1).then_with(|| a.0.cmp(&b.0)));

    for cap in caps.iter_mut() {
        cap.included = false;
    }
    let mut selected = 0usize;
    for (idx, score) in ranked {
        if score <= -500 && selected > 0 {
            break;
        }
        caps[idx].included = true;
        selected += 1;
        if selected >= 7 {
            break;
        }
    }
}

/// Converts a potentially Chinese unit slug (e.g. `后台商品管理相关接口`) into a valid ASCII
/// identifier matching `^[a-z][a-z0-9_-]*$` so `object_id`, `module_id`, and `capability_id`
/// always satisfy strict IR & Gate 1 validation.
pub(crate) fn to_ascii_module_slug(raw_slug: &str, sample_paths: &[&str]) -> String {
    let ascii_direct: String = raw_slug
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() {
                c.to_ascii_lowercase()
            } else if c == '_' || c == '-' {
                '_'
            } else {
                ' '
            }
        })
        .collect::<String>()
        .split_whitespace()
        .collect::<Vec<_>>()
        .join("_")
        .trim_matches('_')
        .to_string();
    if ascii_direct
        .chars()
        .next()
        .map(|c| c.is_ascii_alphabetic())
        .unwrap_or(false)
        && ascii_direct.len() >= 2
    {
        return ascii_direct;
    }

    let mut tokens = Vec::new();
    for (zh, en) in [
        ("商品分组", "goods_group"),
        ("商品分类", "goods_category"),
        ("商品", "goods"),
        ("评价", "review"),
        ("订单", "order"),
        ("库存", "stock"),
        ("商家", "merchant"),
        ("商户", "merchant"),
        ("模板", "template"),
        ("分组", "group"),
        ("营销", "marketing"),
        ("优惠券", "coupon"),
        ("会员", "member"),
    ] {
        if raw_slug.contains(zh) && !tokens.contains(&en) {
            tokens.push(en);
            if tokens.len() >= 2 {
                break;
            }
        }
    }
    if !tokens.is_empty() {
        return tokens.join("_");
    }

    for p in sample_paths {
        for seg in p.split('/') {
            let clean = sanitize_seg(seg);
            if clean
                .chars()
                .next()
                .map(|c| c.is_ascii_alphabetic())
                .unwrap_or(false)
                && !matches!(clean.as_str(), "api" | "v1" | "v2" | "admin" | "front")
            {
                return clean;
            }
        }
    }

    let hex6 = &hex::encode(Sha256::digest(raw_slug.as_bytes()))[..6];
    format!("mod_{hex6}")
}
