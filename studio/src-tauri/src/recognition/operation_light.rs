use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::path::Path;

use crate::map_db::MapDb;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct OperationLightResult {
    pub op_key: String,
    pub light_state: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub warning: Option<String>,
    pub feature_light_state: String,
    pub feature_lit_count: usize,
    pub feature_total_count: usize,
}

fn is_write_op_key(op_key: &str) -> bool {
    let upper = op_key.to_ascii_uppercase();
    upper.starts_with("OP:POST ")
        || upper.starts_with("OP:PUT ")
        || upper.starts_with("OP:PATCH ")
        || upper.starts_with("OP:DELETE ")
}

/// Checks operation-level lighting gate (FR-014):
/// - Write operations (`POST/PUT/PATCH/DELETE`) REQUIRE `contract_status == 'confirmed'`.
/// - Read operations (`GET/UNKNOWN`) allow `draft` with a warning (`契约待确认`).
pub fn check_operation_light_gate(
    op_key: &str,
    relation: &str,
    contract_status: &str,
    want_lit: bool,
) -> Result<Option<String>, String> {
    if relation != "owned" {
        return Err(format!(
            "OPERATION_NOT_OWNED: operation '{op_key}' is a reference; light it on its owning feature"
        ));
    }
    if !want_lit {
        return Ok(None);
    }
    if is_write_op_key(op_key) && contract_status != "confirmed" {
        return Err(format!(
            "OPERATION_CONTRACT_REQUIRED: 写操作接口 '{op_key}' 必须先对齐后端或 YApi 契约后才能点亮"
        ));
    }
    if contract_status != "confirmed" {
        return Ok(Some("契约待确认".to_string()));
    }
    Ok(None)
}

pub fn resolve_feature_key_for_map_node(db: &MapDb, node_id: &str) -> Result<String, String> {
    let mut stmt = db
        .conn()
        .prepare("SELECT key, evidence_json FROM bsg_nodes WHERE kind = 'feature'")
        .map_err(|e| format!("prepare resolve_feature_key: {e}"))?;
    let rows = stmt
        .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))
        .map_err(|e| format!("query resolve_feature_key: {e}"))?;
    for (k, ev_str) in rows.flatten() {
        if let Ok(v) = serde_json::from_str::<serde_json::Value>(&ev_str) {
            if v.get("mapNodeId").and_then(|x| x.as_str()) == Some(node_id) {
                return Ok(k);
            }
        }
        if k == node_id {
            return Ok(k);
        }
    }
    Err(format!("FEATURE_NOT_FOUND: no BSG feature linked to map node '{node_id}'"))
}

pub fn operation_set_light_core(
    pack_dir: &Path,
    node_id: &str,
    op_key: &str,
    lit: bool,
) -> Result<OperationLightResult, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let feat_key = resolve_feature_key_for_map_node(&db, node_id)?;

    let (relation, contract_status): (String, String) = db
        .conn()
        .query_row(
            "SELECT relation, contract_status FROM feature_operations WHERE feature_key = ?1 AND op_key = ?2",
            params![feat_key, op_key],
            |r| Ok((r.get(0)?, r.get(1)?)),
        )
        .map_err(|_| format!("OPERATION_NOT_FOUND: '{op_key}' not linked to '{feat_key}'"))?;

    if lit {
        let receipt_cnt: i64 = db
            .conn()
            .query_row(
                "SELECT COUNT(*) FROM runtime_receipts WHERE op_id = ?1 OR capability_id = ?2",
                params![op_key, node_id],
                |r| r.get(0),
            )
            .unwrap_or(0);
        if receipt_cnt == 0 {
            return Err(format!(
                "RUNTIME_RECEIPT_REQUIRED: manual-click lighting is disabled for '{op_key}'; run whitelisted live verification to issue a RuntimeEvidence receipt"
            ));
        }
    }

    let warning = check_operation_light_gate(op_key, &relation, &contract_status, lit)?;
    let next_state = if lit { "lit" } else { "dark" };

    db.conn()
        .execute(
            "UPDATE feature_operations SET light_state = ?1 WHERE feature_key = ?2 AND op_key = ?3",
            params![next_state, feat_key, op_key],
        )
        .map_err(|e| format!("update operation light_state: {e}"))?;

    // Recompute owning feature summary
    let mut stmt = db
        .conn()
        .prepare("SELECT light_state FROM feature_operations WHERE feature_key = ?1 AND relation = 'owned'")
        .map_err(|e| format!("prepare feature ops states: {e}"))?;
    let states: Vec<String> = stmt
        .query_map(params![feat_key], |r| r.get(0))
        .map_err(|e| format!("query feature ops states: {e}"))?
        .flatten()
        .collect();

    let total = states.len();
    let lit_count = states
        .iter()
        .filter(|s| s.as_str() == "lit" || s.as_str() == "released")
        .count();
    let feat_state = if total == 0 || lit_count == 0 {
        "dark"
    } else if lit_count == total {
        "lit"
    } else {
        "warm"
    };

    let _ = db.conn().execute(
        "UPDATE map_nodes SET light_state = ?1, lit_child_count = ?2, total_child_count = ?3 WHERE node_id = ?4",
        params![feat_state, lit_count as i64, total as i64, node_id],
    );
    let _ = db.recompute_parent_aggregates(None);

    Ok(OperationLightResult {
        op_key: op_key.to_string(),
        light_state: next_state.to_string(),
        warning,
        feature_light_state: feat_state.to_string(),
        feature_lit_count: lit_count,
        feature_total_count: total,
    })
}
