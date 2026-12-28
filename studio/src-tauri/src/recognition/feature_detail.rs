use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashMap};
use std::path::Path;

use crate::map_db::{now_rfc3339, MapDb};

use super::operation_light::resolve_feature_key_for_map_node;
use super::overrides::{
    load_structure_overrides, upsert_structure_override, validate_permission_key, StructureOverride,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FeatureSubPageView {
    pub key: String,
    pub route_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub title: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub component_file: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CallSiteSummary {
    pub file: String,
    pub line: usize,
    pub style: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FeatureOperationView {
    pub op_key: String,
    pub method: String,
    pub path: String,
    pub relation: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub owner_feature_title: Option<String>,
    pub call_sites: Vec<CallSiteSummary>,
    pub light_state: String,
    pub contract_status: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub contract_source: Option<String>,
    pub param_skeleton: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FeatureKnowledgeView {
    pub fact_id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub anchor: Option<String>,
    pub score: f64,
    pub method: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FeatureDetail {
    pub node_id: String,
    pub key: String,
    pub title: String,
    pub title_source: String,
    pub route_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub component_file: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub permission_key: Option<String>,
    pub locked_fields: Vec<String>,
    pub sub_pages: Vec<FeatureSubPageView>,
    pub operations: Vec<FeatureOperationView>,
    pub knowledge: Vec<FeatureKnowledgeView>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PermissionKeyUpdateResult {
    pub permission_key: String,
    pub locked_fields: Vec<String>,
}

pub fn get_feature_detail_core(pack_dir: &Path, node_id: &str) -> Result<FeatureDetail, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let feat_key = resolve_feature_key_for_map_node(&db, node_id)?;
    let overrides = load_structure_overrides(pack_dir);

    let (title, title_source, perm_key, ev_str): (String, String, Option<String>, String) = db
        .conn()
        .query_row(
            "SELECT title, title_source, permission_key, evidence_json FROM bsg_nodes WHERE key = ?1",
            params![feat_key],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?)),
        )
        .map_err(|e| format!("load feature bsg_node: {e}"))?;

    let ev: serde_json::Value = serde_json::from_str(&ev_str).unwrap_or(serde_json::Value::Null);
    let route_path = ev
        .get("routePath")
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string();
    let component_file = ev
        .get("component")
        .and_then(|v| v.as_str())
        .map(String::from);

    let ov = overrides.get(&feat_key);
    let locked_fields = ov.map(|o| o.locked_fields.clone()).unwrap_or_default();
    let eff_perm = ov
        .and_then(|o| o.permission_key.clone())
        .or(perm_key)
        .filter(|s| !s.is_empty());

    // Sub-pages
    let mut sub_pages = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare("SELECT key, title, evidence_json FROM bsg_nodes WHERE kind = 'subpage' AND parent_key = ?1")
            .map_err(|e| format!("prepare subpages: {e}"))?;
        let rows = stmt
            .query_map(params![feat_key], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
            })
            .map_err(|e| format!("query subpages: {e}"))?;
        for (sk, st, sev) in rows.flatten() {
            let v: serde_json::Value = serde_json::from_str(&sev).unwrap_or(serde_json::Value::Null);
            sub_pages.push(FeatureSubPageView {
                key: sk,
                route_path: v.get("routePath").and_then(|x| x.as_str()).unwrap_or("").to_string(),
                title: Some(st),
                component_file: v.get("component").and_then(|x| x.as_str()).map(String::from),
            });
        }
    }

    // Owner titles for ref operations
    let mut owner_titles: HashMap<String, String> = HashMap::new();
    if let Ok(mut stmt) = db.conn().prepare(
        "SELECT fo.op_key, bn.title FROM feature_operations fo JOIN bsg_nodes bn ON bn.key = fo.feature_key WHERE fo.relation = 'owned'",
    ) {
        if let Ok(rows) = stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))) {
            for (ok, title) in rows.flatten() {
                owner_titles.insert(ok, title);
            }
        }
    }

    // Call sites indexed by op_key
    let mut sites_by_op: HashMap<String, Vec<CallSiteSummary>> = HashMap::new();
    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT method, norm_path, file_path, line, style FROM call_sites WHERE norm_path IS NOT NULL")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, i64>(3)?,
                r.get::<_, String>(4)?,
            ))
        }) {
            for (m, np, fp, ln, st) in rows.flatten() {
                sites_by_op
                    .entry(format!("op:{m} {np}"))
                    .or_default()
                    .push(CallSiteSummary {
                        file: fp,
                        line: ln.max(1) as usize,
                        style: st,
                    });
            }
        }
    }

    // Operations
    let mut operations = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT fo.op_key, fo.relation, fo.light_state, fo.contract_status,
                       fo.param_skeleton_json, s.name
                FROM feature_operations fo
                LEFT JOIN source_facts f ON f.fact_id = fo.contract_fact_id
                LEFT JOIN sources s ON s.source_id = f.source_id
                WHERE fo.feature_key = ?1
                ORDER BY CASE fo.relation WHEN 'owned' THEN 0 ELSE 1 END, fo.op_key
                "#,
            )
            .map_err(|e| format!("prepare feature ops: {e}"))?;
        let rows = stmt
            .query_map(params![feat_key], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                    r.get::<_, String>(3)?,
                    r.get::<_, String>(4)?,
                    r.get::<_, Option<String>>(5)?,
                ))
            })
            .map_err(|e| format!("query feature ops: {e}"))?;
        for (op_key, relation, light_state, contract_status, skel_raw, contract_source) in rows.flatten() {
            let rest = op_key.strip_prefix("op:").unwrap_or(&op_key);
            let (method, path) = rest.split_once(' ').unwrap_or(("UNKNOWN", rest));
            let owner_feature_title = if relation == "ref" {
                owner_titles.get(&op_key).cloned()
            } else {
                None
            };
            operations.push(FeatureOperationView {
                op_key: op_key.clone(),
                method: method.to_string(),
                path: path.to_string(),
                relation,
                owner_feature_title,
                call_sites: sites_by_op.get(&op_key).cloned().unwrap_or_default(),
                light_state,
                contract_status,
                contract_source,
                param_skeleton: serde_json::from_str(&skel_raw).unwrap_or_default(),
            });
        }
    }

    // Knowledge links
    let mut knowledge = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT nkl.fact_id, f.title, f.anchor, nkl.score, nkl.method
                FROM node_knowledge_links nkl
                JOIN source_facts f ON f.fact_id = nkl.fact_id
                WHERE nkl.node_key = ?1
                ORDER BY nkl.score DESC
                "#,
            )
            .map_err(|e| format!("prepare knowledge: {e}"))?;
        let rows = stmt
            .query_map(params![feat_key], |r| {
                Ok(FeatureKnowledgeView {
                    fact_id: r.get(0)?,
                    title: r.get(1)?,
                    anchor: r.get(2)?,
                    score: r.get(3)?,
                    method: r.get(4)?,
                })
            })
            .map_err(|e| format!("query knowledge: {e}"))?;
        for row in rows.flatten() {
            knowledge.push(row);
        }
    }

    Ok(FeatureDetail {
        node_id: node_id.to_string(),
        key: feat_key,
        title,
        title_source,
        route_path,
        component_file,
        permission_key: eff_perm,
        locked_fields,
        sub_pages,
        operations,
        knowledge,
    })
}

pub fn update_feature_permission_key_core(
    pack_dir: &Path,
    node_id: &str,
    permission_key: &str,
) -> Result<PermissionKeyUpdateResult, String> {
    let cleaned = validate_permission_key(permission_key)?;
    let db = MapDb::open_for_pack(pack_dir)?;
    let feat_key = resolve_feature_key_for_map_node(&db, node_id)?;

    let mut overrides = load_structure_overrides(pack_dir);
    let mut rec = overrides.remove(&feat_key).unwrap_or(StructureOverride {
        key: feat_key.clone(),
        title: None,
        permission_key: None,
        move_to: None,
        locked_fields: vec![],
        updated_at: String::new(),
        extra: BTreeMap::new(),
    });

    if cleaned.is_empty() {
        rec.permission_key = None;
        rec.locked_fields.retain(|f| f != "permissionKey");
    } else {
        rec.permission_key = Some(cleaned.clone());
        if !rec.locked_fields.iter().any(|f| f == "permissionKey") {
            rec.locked_fields.push("permissionKey".to_string());
        }
    }
    rec.updated_at = now_rfc3339();
    let locked_fields = rec.locked_fields.clone();
    upsert_structure_override(pack_dir, rec)?;

    let db_val: Option<&str> = if cleaned.is_empty() { None } else { Some(cleaned.as_str()) };
    db.conn()
        .execute(
            "UPDATE bsg_nodes SET permission_key = ?1 WHERE key = ?2",
            params![db_val, feat_key],
        )
        .map_err(|e| format!("update bsg_nodes.permission_key: {e}"))?;

    // Critical #1: sync map_nodes.missing_json / missing_count / light_state immediately
    if let Ok((cur_state, review_status, missing_raw)) = db.conn().query_row(
        "SELECT light_state, review_status, missing_json FROM map_nodes WHERE node_id = ?1 AND level = 2",
        params![node_id],
        |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?)),
    ) {
        let mut missing: Vec<crate::map_db::MissingCheckItem> =
            serde_json::from_str(&missing_raw).unwrap_or_default();
        if cleaned.is_empty() {
            if !missing.iter().any(|m| m.code == crate::map_db::CODE_MISSING_PERMISSIONS) {
                missing.push(crate::map_db::MissingCheckItem {
                    code: crate::map_db::CODE_MISSING_PERMISSIONS.to_string(),
                    message: "Capability requires at least one permission key".to_string(),
                    field_path: Some("required_permissions".to_string()),
                });
            }
        } else {
            missing.retain(|m| m.code != crate::map_db::CODE_MISSING_PERMISSIONS);
        }
        let next_state = if cur_state == "dark" {
            "dark".to_string()
        } else if missing.is_empty() && review_status == "reviewed" {
            if cur_state == "released" { "released".to_string() } else { "lit".to_string() }
        } else {
            "warm".to_string()
        };
        let next_json = serde_json::to_string(&missing).unwrap_or_else(|_| "[]".to_string());
        let _ = db.conn().execute(
            "UPDATE map_nodes SET missing_json = ?1, missing_count = ?2, light_state = ?3 WHERE node_id = ?4",
            params![next_json, missing.len() as i64, next_state, node_id],
        );
        let _ = db.recompute_parent_aggregates(None);
    }

    Ok(PermissionKeyUpdateResult {
        permission_key: cleaned,
        locked_fields,
    })
}
