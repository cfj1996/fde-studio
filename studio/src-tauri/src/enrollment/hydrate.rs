//! Offline Hot-Index Hydration from Git SSOT (`hydrate_hot_index_from_git_ssot_core`)
//! and Enrolled Modules listing (`enrollment_list_modules_core`).

use rusqlite::params;
use std::collections::HashSet;
use std::fs;
use std::path::Path;

use crate::map_db::{
    compute_capability_spec_hash, compute_object_spec_hash, compute_operation_contract_hash,
    load_capability_yaml, load_object_yaml, now_rfc3339, CapabilityIR, DepHypergraphEdge, MapDb,
    OperationIR, SourceRef, UpsertMapNode,
};

use super::ssot::{load_receipts_lock, ModuleSsotSpec};
use super::types::{
    EnrolledCapabilitySummary, EnrolledModuleView, EnrolledModulesResponse,
    HydrateHotIndexResponse,
};

/// Lists all enrolled modules with live status lights & drift summaries.
pub fn enrollment_list_modules_core(pack_dir: &Path) -> Result<EnrolledModulesResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let mut modules = Vec::new();
    let mut stmt = db
        .conn()
        .prepare("SELECT spec_json FROM enrolled_modules ORDER BY module_id ASC")
        .map_err(|e| format!("prepare enrolled_modules: {e}"))?;
    let specs: Vec<ModuleSsotSpec> = stmt
        .query_map([], |r| r.get::<_, String>(0))
        .map_err(|e| format!("query enrolled_modules: {e}"))?
        .flatten()
        .filter_map(|s| serde_json::from_str::<ModuleSsotSpec>(&s).ok())
        .collect();

    for spec in specs {
        let mut cap_summaries = Vec::new();
        let mut lit_cnt = 0usize;
        let mut drift_cnt = 0usize;
        for cid in &spec.capability_ids {
            let Ok(cap) = load_capability_yaml(pack_dir, cid) else {
                continue;
            };
            let mut all_validated = !cap.operation_dependencies.is_empty();
            let mut any_stale = false;
            for dep in &cap.operation_dependencies {
                if let Ok(Some(op)) = db.get_operation_ir(&dep.op_id) {
                    if op.evidence_tier != "runtime_validated" {
                        all_validated = false;
                    }
                    if op.upstream_stale || op.evidence_tier == "stale" {
                        any_stale = true;
                    }
                } else {
                    all_validated = false;
                }
            }
            if all_validated && !any_stale {
                lit_cnt += 1;
            }
            let cap_drift = if any_stale {
                drift_cnt += 1;
                "stale"
            } else {
                "clean"
            };
            cap_summaries.push(EnrolledCapabilitySummary {
                capability_id: cap.id.clone(),
                name: cap.name.clone(),
                action_kind: cap.action_kind.clone(),
                execution_mode: cap.execution_mode.clone(),
                evidence_tier: if any_stale {
                    "stale"
                } else if all_validated {
                    "runtime_validated"
                } else {
                    "source_confirmed"
                }
                .to_string(),
                side_effect_class: cap.side_effect_class.unwrap_or_else(|| {
                    if cap.action_kind == "mutation" {
                        "mutation".into()
                    } else {
                        "read_only".into()
                    }
                }),
                drift_status: cap_drift.to_string(),
                locked_fields: cap.locked_fields,
            });
        }
        let status_light = if !cap_summaries.is_empty() && lit_cnt == cap_summaries.len() && drift_cnt == 0 {
            "lit"
        } else if lit_cnt > 0 || !cap_summaries.is_empty() {
            "warm"
        } else {
            "dark"
        };
        modules.push(EnrolledModuleView {
            module_id: spec.module_id,
            title: spec.title,
            slug: spec.slug,
            object_id: spec.object_id,
            status_light: status_light.to_string(),
            drift_status: if drift_cnt > 0 { "stale" } else { "clean" }.to_string(),
            drift_count: drift_cnt,
            source_globs: spec.source_globs,
            connectors: spec.connectors,
            capabilities: cap_summaries,
            object_links: spec.object_links,
            shared_dependencies: spec.shared_dependencies,
            external_dependencies: spec.external_dependencies,
        });
    }

    let cold_catalog_count = db
        .conn()
        .query_row("SELECT COUNT(*) FROM cold_catalog_units", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0)
        .max(0) as usize;
    let unresolved_count = db
        .conn()
        .query_row("SELECT COUNT(*) FROM unresolved_call_sites", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0)
        .max(0) as usize;

    Ok(EnrolledModulesResponse {
        modules,
        cold_catalog_count,
        unresolved_count,
    })
}

/// Rebuilds SQLite hot index purely from Git SSOT files (`modules/*.yaml`, `objects/*.yaml`,
/// `capabilities/*.yaml`, `connectors/*.yaml`, `receipts.lock.json`) so cloning onto a clean
/// machine with empty `.fde/index.sqlite` and NO source repo still passes Gates 1-7!
pub fn hydrate_hot_index_from_git_ssot_core(
    pack_dir: &Path,
) -> Result<HydrateHotIndexResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let now = now_rfc3339();
    let mut res = HydrateHotIndexResponse {
        modules_loaded: 0,
        objects_loaded: 0,
        operations_loaded: 0,
        capabilities_loaded: 0,
        receipts_loaded: 0,
    };

    let obj_dir = pack_dir.join("objects");
    if obj_dir.is_dir() {
        for entry in fs::read_dir(&obj_dir).into_iter().flatten().flatten() {
            let p = entry.path();
            if matches!(p.extension().and_then(|e| e.to_str()), Some("yaml" | "yml")) {
                if let Ok(mut obj) = load_object_yaml(&p) {
                    if obj.spec_hash.is_empty() {
                        obj.spec_hash = compute_object_spec_hash(&obj);
                    }
                    db.upsert_business_object(&obj)?;
                    res.objects_loaded += 1;
                }
            }
        }
    }

    let conn_dir = pack_dir.join("connectors");
    if conn_dir.is_dir() {
        for entry in fs::read_dir(&conn_dir).into_iter().flatten().flatten() {
            let p = entry.path();
            if !matches!(p.extension().and_then(|e| e.to_str()), Some("yaml" | "yml")) {
                continue;
            }
            let Ok(raw) = fs::read_to_string(&p) else { continue };
            let Ok(doc) = serde_yaml::from_str::<serde_json::Value>(&raw) else { continue };
            let connector_id = doc
                .get("id")
                .and_then(|v| v.as_str())
                .unwrap_or("default")
                .to_string();
            let Some(eps) = doc.get("endpoints").and_then(|v| v.as_object()) else {
                continue;
            };
            for (key, ep) in eps {
                let prefix = format!("{connector_id}::");
                let op_id = if key.starts_with(&prefix) {
                    key.clone()
                } else {
                    format!("{prefix}{key}")
                };
                let method = ep
                    .get("method")
                    .and_then(|v| v.as_str())
                    .unwrap_or("GET")
                    .to_ascii_uppercase();
                let norm_path = ep
                    .get("path")
                    .and_then(|v| v.as_str())
                    .unwrap_or("/")
                    .to_string();
                let encoding = ep
                    .get("encoding")
                    .and_then(|v| v.as_str())
                    .unwrap_or("json")
                    .to_string();
                let mutation = ep.get("kind").and_then(|v| v.as_str()) == Some("mutation");
                let success_codes: Vec<String> = ep
                    .get("success_codes")
                    .and_then(|v| serde_json::from_value(v.clone()).ok())
                    .filter(|v: &Vec<String>| !v.is_empty())
                    .unwrap_or_else(|| vec!["0".into(), "200".into()]);
                let req_schema = ep
                    .get("request_schema")
                    .cloned()
                    .unwrap_or_else(|| serde_json::json!({}));
                let resp_schema = ep
                    .get("response_schema")
                    .cloned()
                    .unwrap_or_else(|| serde_json::json!({}));
                let mut op = OperationIR {
                    op_id,
                    connector_id: connector_id.clone(),
                    method,
                    norm_path,
                    encoding,
                    mutation,
                    success_codes,
                    request_schema: req_schema,
                    response_schema: resp_schema,
                    contract_hash: ep
                        .get("contract_hash")
                        .and_then(|v| v.as_str())
                        .unwrap_or("")
                        .to_string(),
                    evidence_tier: ep
                        .get("evidence_tier")
                        .and_then(|v| v.as_str())
                        .unwrap_or("source_confirmed")
                        .to_string(),
                    upstream_stale: false,
                    source_refs: vec![SourceRef {
                        kind: "openapi".to_string(),
                        locator: format!("connectors/{connector_id}.yaml"),
                        anchor: Some(key.clone()),
                    }],
                    updated_at: now.clone(),
                };
                if op.contract_hash.is_empty() {
                    op.contract_hash = compute_operation_contract_hash(&op);
                }
                db.upsert_operation_ir(&op)?;
                res.operations_loaded += 1;
            }
        }
    }

    let cap_dir = pack_dir.join("capabilities");
    let mut valid_cap_ids: HashSet<String> = HashSet::new();
    if cap_dir.is_dir() {
        for entry in fs::read_dir(&cap_dir).into_iter().flatten().flatten() {
            let p = entry.path();
            if !matches!(p.extension().and_then(|e| e.to_str()), Some("yaml" | "yml")) {
                continue;
            }
            let Ok(raw) = fs::read_to_string(&p) else { continue };
            let Ok(mut cap) = serde_yaml::from_str::<CapabilityIR>(&raw) else { continue };
            if cap.spec_hash.is_empty() {
                cap.spec_hash = compute_capability_spec_hash(&cap);
            }
            for dep in &cap.operation_dependencies {
                if let Some(op) = db.get_operation_ir(&dep.op_id)? {
                    db.link_capability_operation(&cap.id, Some(&cap.object_id), &dep.op_id, &dep.role)?;
                    db.upsert_dep_edge(&DepHypergraphEdge {
                        from_kind: "operation".to_string(),
                        from_id: op.op_id.clone(),
                        to_kind: "capability".to_string(),
                        to_id: cap.id.clone(),
                        relation: "depends_on".to_string(),
                        bound_hash: op.contract_hash,
                    })?;
                }
            }
            let _ = crate::diff_engine::sync_capability_cel_field_edges(&db, &cap);
            let _ = db.upsert_node(&UpsertMapNode {
                node_id: cap.id.clone(),
                parent_id: None,
                level: 2,
                domain_id: format!("dom.{}", cap.domain),
                title: cap.name.clone(),
                subtitle: cap.description.clone(),
                light_state: "lit".to_string(),
                excluded: false,
                origin: "extracted".to_string(),
                review_status: "reviewed".to_string(),
                locked_fields: cap.locked_fields.clone(),
                missing: vec![],
                fact_count: cap.operation_dependencies.len(),
                x: 0.0,
                y: 0.0,
                w: 220.0,
                h: 96.0,
                last_released_version: None,
            });
            valid_cap_ids.insert(cap.id.clone());
            res.capabilities_loaded += 1;
        }
    }

    let mod_dir = pack_dir.join("modules");
    if mod_dir.is_dir() {
        for entry in fs::read_dir(&mod_dir).into_iter().flatten().flatten() {
            let p = entry.path();
            if !matches!(p.extension().and_then(|e| e.to_str()), Some("yaml" | "yml")) {
                continue;
            }
            let Ok(raw) = fs::read_to_string(&p) else { continue };
            let Ok(spec) = serde_yaml::from_str::<ModuleSsotSpec>(&raw) else { continue };
            db.conn()
                .execute(
                    "INSERT INTO enrolled_modules(module_id, title, slug, object_id, primary_key, source_globs_json, connectors_json, spec_json, updated_at) \
                     VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9) \
                     ON CONFLICT(module_id) DO UPDATE SET title=excluded.title, slug=excluded.slug, object_id=excluded.object_id, \
                     primary_key=excluded.primary_key, source_globs_json=excluded.source_globs_json, connectors_json=excluded.connectors_json, \
                     spec_json=excluded.spec_json, updated_at=excluded.updated_at",
                    params![
                        spec.module_id,
                        spec.title,
                        spec.slug,
                        spec.object_id,
                        spec.primary_key,
                        serde_json::to_string(&spec.source_globs).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&spec.connectors).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&spec).unwrap_or_else(|_| "{}".into()),
                        now
                    ],
                )
                .map_err(|e| format!("hydrate enrolled_module: {e}"))?;
            res.modules_loaded += 1;
        }
    }

    let lock = load_receipts_lock(pack_dir);
    for lr in &lock.receipts {
        if let Some(mut op) = db.get_operation_ir(&lr.receipt.op_id)? {
            if op.contract_hash == lr.receipt.bound_contract_hash {
                op.evidence_tier = "runtime_validated".to_string();
                op.upstream_stale = false;
                db.upsert_operation_ir(&op)?;
            }
            db.insert_runtime_receipt(&lr.receipt)?;
            db.upsert_dep_edge(&DepHypergraphEdge {
                from_kind: "runtime_evidence".to_string(),
                from_id: lr.receipt.receipt_id.clone(),
                to_kind: "operation".to_string(),
                to_id: lr.receipt.op_id.clone(),
                relation: "attests".to_string(),
                bound_hash: lr.receipt.bound_contract_hash.clone(),
            })?;
            if valid_cap_ids.contains(&lr.receipt.capability_id) {
                db.upsert_dep_edge(&DepHypergraphEdge {
                    from_kind: "runtime_evidence".to_string(),
                    from_id: lr.receipt.receipt_id.clone(),
                    to_kind: "capability".to_string(),
                    to_id: lr.receipt.capability_id.clone(),
                    relation: "attests".to_string(),
                    bound_hash: lr.receipt.bound_spec_hash.clone(),
                })?;
            }
            res.receipts_loaded += 1;
        }
    }

    Ok(res)
}
