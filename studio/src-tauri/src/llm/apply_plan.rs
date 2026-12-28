use rusqlite::params;
use sha2::{Digest, Sha256};
use std::path::Path;

use crate::diff_engine::{commit_validated_drafts, CandidateMapNodeDraft};
use crate::layout_engine::run_domain_layout_core;
use crate::map_db::{
    evaluate_node_lighting, load_lighting_context_from_pack, now_rfc3339,
    upsert_domain_override_jsonl, MapDb, MapNodeView, NodeOverrideRecord, UpsertMapNode,
};
use crate::workspace_store::read_workspace_meta;

use super::deterministic_plan::slugify;
use super::types::{ApplyPlanResult, MapPlanPreview};

/// Phase 2 (Apply): commits a user-confirmed `MapPlanPreview` into SQLite (nodes + real handoff
/// edges + partitioned layout). Existing maps preserve locked manual nodes via `change_proposals`.
pub fn apply_map_plan_preview_core(
    pack_dir: &Path,
    preview: &MapPlanPreview,
) -> Result<ApplyPlanResult, String> {
    let origin = if preview.mode_used == "deterministic_only" {
        "extracted"
    } else {
        "ai_draft"
    };
    let db = MapDb::open_for_pack(pack_dir)?;
    let mut to_commit: Vec<CandidateMapNodeDraft> = Vec::new();
    let mut proposals_created = 0usize;
    let now = now_rfc3339();

    for cap in &preview.capabilities {
        if let Some(existing) = db.get_node_view(&cap.node_id)? {
            if !existing.locked_fields.is_empty() {
                let prop_id = format!(
                    "prop_plan_{}",
                    &hex::encode(Sha256::digest(cap.node_id.as_bytes()))[..12]
                );
                let _ = db.conn().execute(
                    r#"
                    INSERT OR REPLACE INTO change_proposals(
                        proposal_id, source_id, domain_id, kind, target_type, target_id,
                        field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                    ) VALUES (?1, 'ai_plan', ?2, 'conflict', 'map_node', ?3, 'title', ?4, ?5, ?6, 1, 'pending', ?7)
                    "#,
                    params![
                        prop_id,
                        cap.domain_id,
                        cap.node_id,
                        format!("AI 重规划建议更新已锁定节点 '{}'", existing.title),
                        serde_json::json!({ "title": existing.title }).to_string(),
                        serde_json::json!({ "title": cap.title, "factIds": cap.fact_ids }).to_string(),
                        now
                    ],
                );
                proposals_created += 1;
                continue;
            }
        }
        to_commit.push(CandidateMapNodeDraft {
            node_id: cap.node_id.clone(),
            domain_id: cap.domain_id.clone(),
            domain_title: cap.domain_title.clone(),
            module_id: cap.module_id.clone(),
            module_title: cap.module_title.clone(),
            title: cap.title.clone(),
            subtitle: cap.subtitle.clone(),
            fact_ids: cap.fact_ids.clone(),
            role: cap.role.clone(),
        });
    }
    drop(db);

    let created_nodes = if to_commit.is_empty() {
        0
    } else {
        commit_validated_drafts(pack_dir, &to_commit, origin)?
    };

    let db = MapDb::open_for_pack(pack_dir)?;
    let mut created_edges = 0usize;
    for edge in &preview.edges {
        if db.get_node_view(&edge.from_node_id)?.is_some()
            && db.get_node_view(&edge.to_node_id)?.is_some()
        {
            let eid = format!(
                "edge_{}",
                &hex::encode(Sha256::digest(
                    format!("{}:{}", edge.from_node_id, edge.to_node_id).as_bytes()
                ))[..14]
            );
            let meta = serde_json::json!({ "title": edge.title, "reason": edge.reason });
            db.conn()
                .execute(
                    "INSERT OR REPLACE INTO map_edges(edge_id, source_node_id, target_node_id, edge_kind, level, weight, meta_json) VALUES (?1,?2,?3,'handoff',2,1.0,?4)",
                    params![eid, edge.from_node_id, edge.to_node_id, meta.to_string()],
                )
                .map_err(|e| format!("insert handoff edge: {e}"))?;
            created_edges += 1;
        }
    }
    drop(db);

    if created_nodes > 0 {
        let _ = run_domain_layout_core(pack_dir, None);
    }

    Ok(ApplyPlanResult {
        created_nodes,
        created_edges,
        proposals_created,
        applied_mode: if preview.is_existing_map {
            "merge_with_lock_protection".to_string()
        } else {
            "initialize".to_string()
        },
    })
}

/// Fixes empty-canvas manual node creation directly in SQLite + overrides (no fake `pack_kb` detour).
pub fn create_manual_node_core(
    pack_dir: &Path,
    title: &str,
    domain_slug: Option<&str>,
) -> Result<MapNodeView, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let ns = read_workspace_meta(pack_dir)
        .ok()
        .flatten()
        .map(|m| m.namespace)
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "pack".to_string());
    let dslug = domain_slug
        .map(slugify)
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| ns.clone());
    let dom_id = format!("dom.{dslug}");
    let mod_id = format!("mod.{dslug}.core");
    let base_slug = slugify(title);
    let mut node_id = format!("{ns}.{dslug}.{base_slug}");
    if db.get_node_view(&node_id)?.is_some() {
        let h = hex::encode(Sha256::digest(now_rfc3339().as_bytes()));
        node_id = format!("{ns}.{dslug}.{base_slug}_{}", &h[..6]);
    }

    if db.get_node_view(&dom_id)?.is_none() {
        db.upsert_node(&UpsertMapNode {
            node_id: dom_id.clone(),
            parent_id: None,
            level: 0,
            domain_id: dom_id.clone(),
            title: dslug.clone(),
            subtitle: Some("业务能力域".to_string()),
            light_state: "warm".into(),
            excluded: false,
            origin: "manual".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 0.0,
            y: 0.0,
            w: 1000.0,
            h: 600.0,
            last_released_version: None,
        })?;
    }
    if db.get_node_view(&mod_id)?.is_none() {
        db.upsert_node(&UpsertMapNode {
            node_id: mod_id.clone(),
            parent_id: Some(dom_id.clone()),
            level: 1,
            domain_id: dom_id.clone(),
            title: "core".to_string(),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "manual".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 40.0,
            y: 80.0,
            w: 400.0,
            h: 240.0,
            last_released_version: None,
        })?;
    }

    let ctx = load_lighting_context_from_pack(pack_dir);
    let eval = evaluate_node_lighting(&node_id, &dom_id, title, false, "unreviewed", "warm", None, &ctx);
    db.upsert_node(&UpsertMapNode {
        node_id: node_id.clone(),
        parent_id: Some(mod_id),
        level: 2,
        domain_id: dom_id.clone(),
        title: title.trim().to_string(),
        subtitle: Some("手动创建的能力节点".to_string()),
        light_state: eval.next_state,
        excluded: false,
        origin: "manual".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec!["title".to_string()],
        missing: eval.missing,
        fact_count: 0,
        x: 60.0,
        y: 120.0,
        w: 240.0,
        h: 104.0,
        last_released_version: None,
    })?;
    db.recompute_parent_aggregates(Some(&dom_id))?;
    drop(db);

    let _ = run_domain_layout_core(pack_dir, Some(&dom_id));
    let _ = upsert_domain_override_jsonl(
        pack_dir,
        &NodeOverrideRecord {
            node_id: node_id.clone(),
            domain_id: dom_id,
            parent_id: Some(format!("mod.{dslug}.core")),
            level: 2,
            title: title.trim().to_string(),
            subtitle: Some("手动创建的能力节点".to_string()),
            excluded: false,
            review_status: "unreviewed".to_string(),
            locked_fields: vec!["title".to_string()],
            local_x: 60.0,
            local_y: 120.0,
            w: 240.0,
            h: 104.0,
            fact_snapshots: vec![],
            updated_at: now_rfc3339(),
        },
    );

    let db = MapDb::open_for_pack(pack_dir)?;
    db.get_node_view(&node_id)?
        .ok_or_else(|| "created manual node missing".to_string())
}
