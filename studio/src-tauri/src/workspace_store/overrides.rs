use rusqlite::params;
use std::collections::HashMap;
use std::fs;
use std::path::Path;

use crate::layout_engine::run_domain_layout_core;
use crate::map_db::{
    evaluate_node_lighting, load_lighting_context_from_pack, now_rfc3339,
    read_domain_overrides_jsonl, MapDb, NodeOverrideRecord, UpsertMapNode,
};

use super::meta::read_workspace_meta;
use super::releases::read_releases_json;

/// Rebuilds `.fde/index.sqlite` cleanly from Git-tracked assets:
/// `pack.yaml`, `capabilities/*.yaml`, `.fde/workspace.json`, `.fde/overrides/*.jsonl`
/// (including inline minimal `source_fact` snapshots!), and `.fde/releases.json`.
pub fn rebuild_hot_db_from_git_assets(pack_dir: &Path) -> Result<usize, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let now = now_rfc3339();
    let ctx = load_lighting_context_from_pack(pack_dir);

    if let Ok(Some(meta)) = read_workspace_meta(pack_dir) {
        for src in &meta.sources {
            db.conn()
                .execute(
                    r#"
                    INSERT OR IGNORE INTO sources(source_id, kind, name, locator, digest, base_revision, status, fact_count, last_synced_at)
                    VALUES (?1, ?2, ?3, ?4, ?5, ?6, 'ready', 0, ?7)
                    "#,
                    params![
                        src.source_id,
                        src.kind,
                        src.name,
                        src.locator,
                        src.digest,
                        src.base_revision,
                        src.last_synced_at
                    ],
                )
                .map_err(|e| format!("restore source '{}': {e}", src.source_id))?;
        }
    }

    let mut released_cap_versions: HashMap<String, String> = HashMap::new();
    for rel in read_releases_json(pack_dir).unwrap_or_default() {
        for cid in rel.capability_ids {
            released_cap_versions
                .entry(cid)
                .or_insert_with(|| rel.version.clone());
        }
    }

    let mut overrides_by_node: HashMap<String, NodeOverrideRecord> = HashMap::new();
    let ov_dir = pack_dir.join(".fde").join("overrides");
    if ov_dir.is_dir() {
        if let Ok(entries) = fs::read_dir(&ov_dir) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.extension().and_then(|e| e.to_str()) == Some("jsonl") {
                    if let Some(stem) = p.file_stem().and_then(|s| s.to_str()) {
                        for rec in read_domain_overrides_jsonl(pack_dir, stem)? {
                            overrides_by_node.insert(rec.node_id.clone(), rec);
                        }
                    }
                }
            }
        }
    }

    let mut caps: HashMap<String, serde_json::Value> = HashMap::new();
    if let Ok(raw) = fs::read_to_string(pack_dir.join("pack.yaml")) {
        if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
            if let Some(map) = val.get("capabilities").and_then(|v| v.as_object()) {
                for (k, v) in map {
                    caps.insert(k.clone(), v.clone());
                }
            }
        }
    }
    let caps_dir = pack_dir.join("capabilities");
    if caps_dir.is_dir() {
        if let Ok(entries) = fs::read_dir(&caps_dir) {
            for entry in entries.flatten() {
                let p = entry.path();
                if matches!(
                    p.extension().and_then(|e| e.to_str()),
                    Some("yaml") | Some("yml")
                ) {
                    if let Ok(raw) = fs::read_to_string(&p) {
                        if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
                            let cid = val
                                .get("id")
                                .and_then(|v| v.as_str())
                                .map(String::from)
                                .unwrap_or_else(|| {
                                    p.file_stem()
                                        .and_then(|s| s.to_str())
                                        .unwrap_or_default()
                                        .to_string()
                                });
                            if !cid.is_empty() {
                                caps.insert(cid, val);
                            }
                        }
                    }
                }
            }
        }
    }

    let mut domains_created: HashMap<String, bool> = HashMap::new();
    let mut restored_nodes = 0usize;

    for rec in overrides_by_node.values() {
        if rec.level == 0 {
            db.upsert_node(&UpsertMapNode {
                node_id: rec.node_id.clone(),
                parent_id: None,
                level: 0,
                domain_id: rec.domain_id.clone(),
                title: rec.title.clone(),
                subtitle: rec.subtitle.clone(),
                light_state: if rec.excluded { "dark" } else { "warm" }.to_string(),
                excluded: rec.excluded,
                origin: "manual".to_string(),
                review_status: rec.review_status.clone(),
                locked_fields: rec.locked_fields.clone(),
                missing: vec![],
                fact_count: 0,
                x: rec.local_x,
                y: rec.local_y,
                w: rec.w,
                h: rec.h,
                last_released_version: None,
            })?;
            domains_created.insert(rec.domain_id.clone(), true);
            restored_nodes += 1;
        }
    }

    for rec in overrides_by_node.values() {
        if rec.level == 1 {
            if !domains_created.contains_key(&rec.domain_id) {
                db.upsert_node(&UpsertMapNode {
                    node_id: rec.domain_id.clone(),
                    parent_id: None,
                    level: 0,
                    domain_id: rec.domain_id.clone(),
                    title: rec.domain_id.clone(),
                    subtitle: None,
                    light_state: "warm".into(),
                    excluded: false,
                    origin: "extracted".into(),
                    review_status: "unreviewed".into(),
                    locked_fields: vec![],
                    missing: vec![],
                    fact_count: 0,
                    x: 0.0,
                    y: 0.0,
                    w: 1200.0,
                    h: 800.0,
                    last_released_version: None,
                })?;
                domains_created.insert(rec.domain_id.clone(), true);
            }
            db.upsert_node(&UpsertMapNode {
                node_id: rec.node_id.clone(),
                parent_id: rec.parent_id.clone().or_else(|| Some(rec.domain_id.clone())),
                level: 1,
                domain_id: rec.domain_id.clone(),
                title: rec.title.clone(),
                subtitle: rec.subtitle.clone(),
                light_state: if rec.excluded { "dark" } else { "warm" }.to_string(),
                excluded: rec.excluded,
                origin: "manual".to_string(),
                review_status: rec.review_status.clone(),
                locked_fields: rec.locked_fields.clone(),
                missing: vec![],
                fact_count: 0,
                x: rec.local_x,
                y: rec.local_y,
                w: rec.w,
                h: rec.h,
                last_released_version: None,
            })?;
            restored_nodes += 1;
        }
    }

    let mut all_l2_ids: Vec<String> = caps.keys().cloned().collect();
    for (nid, rec) in &overrides_by_node {
        if rec.level == 2 && !caps.contains_key(nid) {
            all_l2_ids.push(nid.clone());
        }
    }
    all_l2_ids.sort();
    all_l2_ids.dedup();

    for cid in &all_l2_ids {
        let cap_val = caps.get(cid);
        let ov = overrides_by_node.get(cid);
        let domain_id = ov
            .map(|r| r.domain_id.clone())
            .or_else(|| {
                cap_val
                    .and_then(|v| v.get("domain"))
                    .and_then(|v| v.as_str())
                    .map(|d| {
                        if d.starts_with("dom.") {
                            d.to_string()
                        } else {
                            format!("dom.{d}")
                        }
                    })
            })
            .unwrap_or_else(|| "dom.default".to_string());

        if !domains_created.contains_key(&domain_id) {
            db.upsert_node(&UpsertMapNode {
                node_id: domain_id.clone(),
                parent_id: None,
                level: 0,
                domain_id: domain_id.clone(),
                title: domain_id.trim_start_matches("dom.").to_string(),
                subtitle: None,
                light_state: "warm".into(),
                excluded: false,
                origin: "extracted".into(),
                review_status: "unreviewed".into(),
                locked_fields: vec![],
                missing: vec![],
                fact_count: 0,
                x: 0.0,
                y: 0.0,
                w: 1200.0,
                h: 800.0,
                last_released_version: None,
            })?;
            domains_created.insert(domain_id.clone(), true);
        }

        let title = ov
            .map(|r| r.title.clone())
            .or_else(|| {
                cap_val
                    .and_then(|v| v.get("name"))
                    .and_then(|v| v.as_str())
                    .map(String::from)
            })
            .unwrap_or_else(|| cid.clone());
        let subtitle = ov.and_then(|r| r.subtitle.clone()).or_else(|| {
            cap_val
                .and_then(|v| v.get("description"))
                .and_then(|v| v.as_str())
                .map(String::from)
        });
        let excluded = ov.map(|r| r.excluded).unwrap_or(false);
        let review_status = ov.map(|r| r.review_status.clone()).unwrap_or_else(|| {
            if released_cap_versions.contains_key(cid) {
                "reviewed".to_string()
            } else {
                "unreviewed".to_string()
            }
        });
        let locked_fields = ov.map(|r| r.locked_fields.clone()).unwrap_or_default();
        let last_released_version = released_cap_versions.get(cid).cloned();
        let current_state = if last_released_version.is_some() {
            "released"
        } else {
            "warm"
        };

        let eval = evaluate_node_lighting(
            cid,
            &domain_id,
            &title,
            excluded,
            &review_status,
            current_state,
            cap_val,
            &ctx,
        );
        let (lx, ly, w, h) = ov
            .map(|r| (r.local_x, r.local_y, r.w, r.h))
            .unwrap_or((40.0, 100.0, 240.0, 104.0));

        db.upsert_node(&UpsertMapNode {
            node_id: cid.clone(),
            parent_id: ov
                .and_then(|r| r.parent_id.clone())
                .or_else(|| Some(domain_id.clone())),
            level: 2,
            domain_id: domain_id.clone(),
            title,
            subtitle,
            light_state: eval.next_state,
            excluded,
            origin: if ov.is_some() { "manual" } else { "extracted" }.to_string(),
            review_status,
            locked_fields,
            missing: eval.missing,
            fact_count: ov.map(|r| r.fact_snapshots.len()).unwrap_or(0),
            x: lx,
            y: ly,
            w,
            h,
            last_released_version,
        })?;
        restored_nodes += 1;

        if let Some(rec) = ov {
            for snap in &rec.fact_snapshots {
                db.conn()
                    .execute(
                        r#"
                        INSERT OR IGNORE INTO sources(source_id, kind, name, locator, digest, status, fact_count, last_synced_at)
                        VALUES (?1, 'doc_file', ?1, 'snapshot:inline', ?2, 'ready', 0, ?3)
                        "#,
                        params![snap.source_id, snap.digest, now],
                    )
                    .map_err(|e| format!("restore inline source '{}': {e}", snap.source_id))?;

                let valid_ft = match snap.fact_type.as_str() {
                    "endpoint" | "rpc_method" | "mcp_tool" | "mcp_resource" | "rule_chunk"
                    | "table_dict" | "visual_flow" | "ui_form_hint" | "entity_schema" => {
                        snap.fact_type.as_str()
                    }
                    _ => "rule_chunk",
                };
                db.conn()
                    .execute(
                        r#"
                        INSERT OR IGNORE INTO source_facts(fact_id, source_id, fact_type, title, anchor, digest, payload_json, mapped_count, ignored)
                        VALUES (?1, ?2, ?3, ?4, ?5, ?6, '{}', 1, 0)
                        "#,
                        params![
                            snap.fact_id,
                            snap.source_id,
                            valid_ft,
                            snap.title,
                            snap.anchor,
                            snap.digest
                        ],
                    )
                    .map_err(|e| format!("restore inline fact '{}': {e}", snap.fact_id))?;
                db.link_node_fact(cid, &snap.fact_id, "rule")?;
                db.upsert_fts_entry(
                    "source_fact",
                    &snap.fact_id,
                    &domain_id,
                    &snap.title,
                    snap.anchor.as_deref().unwrap_or(""),
                )?;
            }
        }
    }

    for (cid, cap_val) in &caps {
        if let Some(edges) = cap_val.get("handoff_edges").and_then(|v| v.as_array()) {
            for (idx, edge) in edges.iter().enumerate() {
                if let Some(target) = edge.get("target").and_then(|v| v.as_str()) {
                    let eid = format!("handoff:{cid}->{target}:{idx}");
                    let meta = serde_json::to_string(edge).ok();
                    db.upsert_edge(&eid, cid, target, "handoff", 2, 1.0, meta.as_deref())?;
                }
            }
        }
    }

    db.recompute_parent_aggregates(None)?;
    drop(db);

    if overrides_by_node.is_empty() && !all_l2_ids.is_empty() {
        let _ = run_domain_layout_core(pack_dir, None);
    }

    Ok(restored_nodes)
}
