use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::path::Path;

use crate::map_db::{load_lighting_context_from_pack, now_rfc3339, MapDb};

use super::init::run_initialize_mode;
use super::types::{
    infer_domain_and_slug, load_baselines, load_facts_filtered, LoadedFactRow,
    MapGenerateOrDiffResponse, ProposalSummary,
};

fn run_incremental_diff_mode(
    pack_dir: &Path,
    source_ids: Option<&[String]>,
) -> Result<MapGenerateOrDiffResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let current_facts = load_facts_filtered(&db, source_ids)?;
    let baselines = load_baselines(pack_dir);
    let now = now_rfc3339();

    let current_by_id: HashMap<&str, &LoadedFactRow> = current_facts
        .iter()
        .map(|f| (f.fact_id.as_str(), f))
        .collect();

    let filter_sources: Option<HashSet<&str>> = source_ids
        .filter(|s| !s.is_empty())
        .map(|s| s.iter().map(String::as_str).collect());

    let mut summary = ProposalSummary::default();

    // 1. Detect ADDED
    for f in &current_facts {
        if f.mapped_count == 0
            && f.ignored == 0
            && !baselines.entries.contains_key(&f.fact_id)
        {
            let (dom_id, _) = infer_domain_and_slug(&f.fact_id, &f.title, &f.payload);
            let prop_id = format!(
                "prop_add_{}",
                &hex::encode(Sha256::digest(f.fact_id.as_bytes()))[..12]
            );
            let proposed_json = serde_json::json!({
                "factId": f.fact_id,
                "title": f.title,
                "anchor": f.anchor,
                "payload": f.payload
            });
            db.conn()
                .execute(
                    r#"
                    INSERT OR REPLACE INTO change_proposals(
                        proposal_id, source_id, domain_id, kind, target_type, target_id,
                        field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                    ) VALUES (?1, ?2, ?3, 'added', 'source_fact', ?4, NULL, ?5, NULL, ?6, 0, 'pending', ?7)
                    "#,
                    params![
                        prop_id,
                        f.source_id,
                        dom_id,
                        f.fact_id,
                        format!("新增资料事实: {}", f.title),
                        serde_json::to_string(&proposed_json).unwrap_or_default(),
                        now
                    ],
                )
                .map_err(|e| format!("insert added proposal: {e}"))?;
            summary.added += 1;
        }
    }

    // 2. Detect MODIFIED / CONFLICT / REMOVED
    for baseline in baselines.entries.values() {
        if let Some(ref fs_set) = filter_sources {
            if !fs_set.contains(baseline.source_id.as_str()) {
                continue;
            }
        }

        let Some(node) = db.get_node_view(&baseline.node_id)? else {
            continue;
        };

        match current_by_id.get(baseline.fact_id.as_str()) {
            None => {
                let prop_id = format!(
                    "prop_rem_{}",
                    &hex::encode(Sha256::digest(
                        format!("{}:{}", baseline.node_id, baseline.fact_id).as_bytes()
                    ))[..12]
                );
                let before_json = serde_json::json!({
                    "nodeId": node.node_id,
                    "title": node.title,
                    "factId": baseline.fact_id
                });
                db.conn()
                    .execute(
                        r#"
                        INSERT OR REPLACE INTO change_proposals(
                            proposal_id, source_id, domain_id, kind, target_type, target_id,
                            field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                        ) VALUES (?1, ?2, ?3, 'removed', 'map_node', ?4, 'fact_link', ?5, ?6, NULL, 0, 'pending', ?7)
                        "#,
                        params![
                            prop_id,
                            baseline.source_id,
                            node.domain_id,
                            node.node_id,
                            format!("上游资料已移除 '{}'（节点未自动删除）", baseline.title),
                            serde_json::to_string(&before_json).unwrap_or_default(),
                            now
                        ],
                    )
                    .map_err(|e| format!("insert removed proposal: {e}"))?;
                summary.removed += 1;
            }
            Some(cur) if cur.digest != baseline.digest => {
                let title_changed = cur.title != baseline.title;
                let field_path = if title_changed { "title" } else { "payload" };
                let is_locked = node.locked_fields.iter().any(|lf| {
                    lf == field_path || lf == "title" || lf == "guardrails" || lf == "*"
                });

                let kind = if is_locked { "conflict" } else { "modified" };
                let prop_id = format!(
                    "prop_{}_{}",
                    if is_locked { "conf" } else { "mod" },
                    &hex::encode(Sha256::digest(
                        format!("{}:{}:{}", node.node_id, cur.fact_id, cur.digest).as_bytes()
                    ))[..12]
                );
                let before_json = serde_json::json!({
                    "title": node.title,
                    "subtitle": node.subtitle,
                    "lockedFields": node.locked_fields,
                    "baselineTitle": baseline.title,
                    "baselineDigest": baseline.digest
                });
                let proposed_json = serde_json::json!({
                    "title": cur.title,
                    "anchor": cur.anchor,
                    "factId": cur.fact_id,
                    "digest": cur.digest,
                    "payload": cur.payload
                });

                db.conn()
                    .execute(
                        r#"
                        INSERT OR REPLACE INTO change_proposals(
                            proposal_id, source_id, domain_id, kind, target_type, target_id,
                            field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                        ) VALUES (?1, ?2, ?3, ?4, 'map_node', ?5, ?6, ?7, ?8, ?9, ?10, 'pending', ?11)
                        "#,
                        params![
                            prop_id,
                            cur.source_id,
                            node.domain_id,
                            kind,
                            node.node_id,
                            field_path,
                            if is_locked {
                                format!(
                                    "人工锁定字段冲突: '{}' vs 新资料 '{}'",
                                    node.title, cur.title
                                )
                            } else {
                                format!("上游资料变更: '{}' -> '{}'", baseline.title, cur.title)
                            },
                            serde_json::to_string(&before_json).unwrap_or_default(),
                            serde_json::to_string(&proposed_json).unwrap_or_default(),
                            if is_locked { 1i64 } else { 0i64 },
                            now
                        ],
                    )
                    .map_err(|e| format!("insert modified/conflict proposal: {e}"))?;

                if is_locked {
                    summary.conflict += 1;
                } else {
                    summary.modified += 1;
                }
            }
            Some(_) => {}
        }
    }

    Ok(MapGenerateOrDiffResponse {
        created_nodes: 0,
        proposal_summary: summary,
    })
}

pub fn map_generate_or_diff_core(
    pack_dir: &Path,
    source_ids: Option<&[String]>,
    mode: &str,
    ai_mode: &str,
) -> Result<MapGenerateOrDiffResponse, String> {
    let origin = if ai_mode == "ai_assisted" {
        "ai_draft"
    } else {
        "extracted"
    };
    let ctx = load_lighting_context_from_pack(pack_dir);
    let ns = if ctx.namespace.trim().is_empty() {
        "pack".to_string()
    } else {
        ctx.namespace
    };

    match mode.trim() {
        "initialize" => run_initialize_mode(pack_dir, source_ids, &ns, origin),
        "incremental_diff" => run_incremental_diff_mode(pack_dir, source_ids),
        other => Err(format!(
            "Unsupported mode '{other}': expected 'initialize' or 'incremental_diff'"
        )),
    }
}
