use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::path::Path;

use crate::layout_engine::run_domain_layout_core;
use crate::map_db::{now_rfc3339, MapDb, UpsertMapNode};
use crate::workspace_store::read_workspace_meta;

use super::model::{BsgNode, FeatureOperation};
use super::overrides::load_structure_overrides;

#[derive(Debug, Clone, serde::Serialize, serde::Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RecognitionApplyResult {
    pub created_nodes: usize,
    pub updated_nodes: usize,
    pub preserved_manual_nodes: usize,
    pub proposals_created: usize,
    pub applied_mode: String,
}

fn slugify(raw: &str) -> String {
    let mut out = String::new();
    let mut prev_us = false;
    for ch in raw.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_us = false;
        } else if !prev_us && !out.is_empty() {
            out.push('_');
            prev_us = true;
        }
    }
    let trimmed = out.trim_matches('_').to_string();
    if trimmed.is_empty() { "node".to_string() } else { trimmed }
}

/// Deterministic stable `map_nodes.node_id` derived strictly from BSG structural key (never title).
pub fn stable_map_node_id(ns: &str, bsg_key: &str, kind: &str, used: &mut HashSet<String>) -> String {
    let after_kind = bsg_key
        .split_once(&format!(":{kind}:"))
        .map(|(_, r)| r)
        .or_else(|| bsg_key.split_once(':').map(|(_, r)| r))
        .unwrap_or(bsg_key);
    let prefix = match kind {
        "domain" => "dom",
        "module" => "mod",
        _ => "feat",
    };
    let slug = slugify(after_kind);
    let candidate = if kind == "domain" {
        format!("dom.{slug}")
    } else if kind == "module" {
        format!("mod.{slug}")
    } else {
        format!("{ns}.{prefix}.{slug}")
    };
    if used.insert(candidate.clone()) {
        return candidate;
    }
    let h = hex::encode(Sha256::digest(bsg_key.as_bytes()));
    let disamb = format!("{candidate}_{}", &h[..6]);
    used.insert(disamb.clone());
    disamb
}

pub fn summarize_feature_light_state(ops: &[&FeatureOperation]) -> String {
    if ops.is_empty() {
        return "dark".to_string();
    }
    if ops.iter().all(|o| o.light_state == "released") {
        return "released".to_string();
    }
    if ops.iter().all(|o| o.light_state == "lit" || o.light_state == "released") {
        return "lit".to_string();
    }
    if ops.iter().any(|o| o.light_state != "dark") {
        return "warm".to_string();
    }
    "dark".to_string()
}

/// Projects BSG `domain / module / feature` nodes into `map_nodes` with stable IDs,
/// overlaying `.fde/structure-overrides.jsonl` and protecting locked manual nodes.
pub fn project_bsg_to_map(
    pack_dir: &Path,
    nodes: &[BsgNode],
    ops: &[FeatureOperation],
    is_rebuild: bool,
) -> Result<RecognitionApplyResult, String> {
    let ns = read_workspace_meta(pack_dir)
        .ok()
        .flatten()
        .map(|m| m.namespace)
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "pack".to_string());
    let overrides = load_structure_overrides(pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;
    let existing_l2: usize = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes WHERE level = 2", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0) as usize;

    let mut owned_by_feat: HashMap<&str, Vec<&FeatureOperation>> = HashMap::new();
    for op in ops {
        if op.relation == "owned" && op.feature_key != "unassigned" {
            owned_by_feat.entry(op.feature_key.as_str()).or_default().push(op);
        }
    }

    let mut used_ids: HashSet<String> = HashSet::new();
    let mut key_to_node_id: HashMap<String, String> = HashMap::new();
    let mut key_to_dom_id: HashMap<String, String> = HashMap::new();

    for n in nodes.iter().filter(|n| n.kind == "domain") {
        let nid = stable_map_node_id(&ns, &n.key, "domain", &mut used_ids);
        key_to_node_id.insert(n.key.clone(), nid.clone());
        key_to_dom_id.insert(n.key.clone(), nid);
    }
    for n in nodes.iter().filter(|n| n.kind == "module") {
        let nid = stable_map_node_id(&ns, &n.key, "module", &mut used_ids);
        let dom_id = n
            .parent_key
            .as_ref()
            .and_then(|pk| key_to_dom_id.get(pk))
            .cloned()
            .unwrap_or_else(|| "dom.general".to_string());
        key_to_node_id.insert(n.key.clone(), nid);
        key_to_dom_id.insert(n.key.clone(), dom_id);
    }
    for n in nodes.iter().filter(|n| n.kind == "feature") {
        let nid = stable_map_node_id(&ns, &n.key, "feature", &mut used_ids);
        let mod_key = overrides
            .get(&n.key)
            .and_then(|o| o.move_to.clone())
            .or_else(|| n.parent_key.clone())
            .unwrap_or_default();
        let dom_id = key_to_dom_id
            .get(&mod_key)
            .cloned()
            .unwrap_or_else(|| "dom.general".to_string());
        key_to_node_id.insert(n.key.clone(), nid);
        key_to_dom_id.insert(n.key.clone(), dom_id);
    }

    let mut created_nodes = 0usize;
    let mut updated_nodes = 0usize;
    let mut preserved_manual_nodes = 0usize;
    let mut proposals_created = 0usize;
    let now = now_rfc3339();

    let tx = db
        .conn()
        .unchecked_transaction()
        .map_err(|e| format!("begin projection tx: {e}"))?;

    // Persist `node_id` back into `bsg_nodes.evidence_json` + sync `permission_key`
    for n in nodes.iter().filter(|n| matches!(n.kind.as_str(), "domain" | "module" | "feature")) {
        let node_id = key_to_node_id.get(&n.key).cloned().unwrap();
        let dom_id = key_to_dom_id.get(&n.key).cloned().unwrap_or_else(|| "dom.general".into());
        let ov = overrides.get(&n.key);
        let eff_title = ov
            .and_then(|o| o.title.clone())
            .unwrap_or_else(|| n.title.clone());
        let eff_locked = ov.map(|o| o.locked_fields.clone()).unwrap_or_default();
        let eff_perm = ov.and_then(|o| o.permission_key.clone()).or_else(|| n.permission_key.clone());

        let mut ev = n.evidence_json.clone();
        if let Some(obj) = ev.as_object_mut() {
            obj.insert("mapNodeId".to_string(), serde_json::json!(node_id));
        }
        let _ = db.conn().execute(
            "UPDATE bsg_nodes SET permission_key = ?1, evidence_json = ?2 WHERE key = ?3",
            params![eff_perm, ev.to_string(), n.key],
        );

        let level: u8 = match n.kind.as_str() {
            "domain" => 0,
            "module" => 1,
            _ => 2,
        };
        let parent_id = if level == 0 {
            None
        } else {
            let pkey = ov
                .and_then(|o| o.move_to.as_ref())
                .or(n.parent_key.as_ref());
            pkey.and_then(|k| key_to_node_id.get(k)).cloned()
        };

        if let Some(existing) = db.get_node_view(&node_id)? {
            if !existing.locked_fields.is_empty() && existing.title != eff_title {
                let prop_id = format!(
                    "prop_recog_{}",
                    &hex::encode(Sha256::digest(node_id.as_bytes()))[..12]
                );
                let _ = db.conn().execute(
                    r#"
                    INSERT OR REPLACE INTO change_proposals(
                        proposal_id, source_id, domain_id, kind, target_type, target_id,
                        field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                    ) VALUES (?1, 'recognition', ?2, 'conflict', 'map_node', ?3, 'title', ?4, ?5, ?6, 1, 'pending', ?7)
                    "#,
                    params![
                        prop_id,
                        dom_id,
                        node_id,
                        format!("识别结果建议更新已锁定节点 '{}'", existing.title),
                        serde_json::json!({ "title": existing.title }).to_string(),
                        serde_json::json!({ "title": eff_title }).to_string(),
                        now
                    ],
                );
                preserved_manual_nodes += 1;
                proposals_created += 1;
                continue;
            }
            updated_nodes += 1;
        } else {
            created_nodes += 1;
        }

        let feat_ops = owned_by_feat.get(n.key.as_str()).map(|v| v.as_slice()).unwrap_or(&[]);
        let raw_light_state = if level == 2 {
            summarize_feature_light_state(feat_ops)
        } else {
            "warm".to_string()
        };
        let missing = if level == 2 && raw_light_state != "dark" {
            let has_perm = eff_perm
                .as_deref()
                .map(|s| !s.trim().is_empty())
                .unwrap_or(false);
            let mut items = Vec::new();
            if !has_perm {
                items.push(crate::map_db::MissingCheckItem {
                    code: crate::map_db::CODE_MISSING_PERMISSIONS.to_string(),
                    message: "Capability requires at least one permission key".to_string(),
                    field_path: Some("required_permissions".to_string()),
                });
            }
            items.push(crate::map_db::MissingCheckItem {
                code: crate::map_db::CODE_UNREVIEWED_CHANGES.to_string(),
                message: "Node requires manual review confirmation".to_string(),
                field_path: Some("review_status".to_string()),
            });
            items
        } else {
            vec![]
        };
        let light_state = if level == 2 && !missing.is_empty() {
            "warm".to_string()
        } else {
            raw_light_state
        };
        let subtitle = if level == 2 {
            n.evidence_json
                .get("routePath")
                .and_then(|v| v.as_str())
                .map(String::from)
        } else if level == 0 {
            Some("业务能力域".to_string())
        } else {
            None
        };

        db.upsert_node(&UpsertMapNode {
            node_id,
            parent_id,
            level,
            domain_id: dom_id,
            title: eff_title,
            subtitle,
            light_state,
            excluded: false,
            origin: "extracted".to_string(),
            review_status: "unreviewed".to_string(),
            locked_fields: eff_locked,
            missing,
            fact_count: feat_ops.len(),
            x: 40.0,
            y: 80.0,
            w: if level == 0 { 1000.0 } else if level == 1 { 400.0 } else { 264.0 },
            h: if level == 0 { 600.0 } else if level == 1 { 240.0 } else { 116.0 },
            last_released_version: None,
        })?;
    }

    db.recompute_parent_aggregates(None)?;
    tx.commit().map_err(|e| format!("commit projection tx: {e}"))?;
    drop(db);

    let _ = run_domain_layout_core(pack_dir, None);

    Ok(RecognitionApplyResult {
        created_nodes,
        updated_nodes,
        preserved_manual_nodes,
        proposals_created,
        applied_mode: if existing_l2 > 0 && !is_rebuild {
            "merge_with_lock_protection".to_string()
        } else {
            "initialize".to_string()
        },
    })
}
