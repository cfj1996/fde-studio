//! Deterministic Git SSOT Acceptance, Incremental Re-Enrollment, Module Listing,
//! and Offline Hot-Index Hydration (`hydrate_hot_index_from_git_ssot`).
//!
//! Git SSOT files written cleanly for cross-machine portability:
//! - `modules/<module_id>.yaml`
//! - `objects/<object_id>.yaml`
//! - `capabilities/<capability_id>.yaml`
//! - `connectors/<connector_id>.yaml`
//! - `receipts.lock.json`
//! - `.fde/workspace.json` (logical `git_remote@commit_sha`, ZERO local absolute paths)

use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, BTreeSet, HashMap};
use std::fs;
use std::path::Path;

use crate::map_db::{
    compute_capability_spec_hash, confirm_post_read_only, mutate::sanitize_domain_filename,
    now_rfc3339, sync_connector_operations_yaml, write_capability_yaml, write_object_yaml,
    ApprovalReviewSpec, BusinessObjectSpec, CapabilityIR, CapabilityOpDep, DelegateSpec,
    DepHypergraphEdge, MapDb, ObjectLink, OperationIR, PermissionReqSpec, ReadbackSpec,
    RuntimeReceipt, SIDE_EFFECT_READ_ONLY_CONFIRMED, SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW,
};
use crate::workspace_store::{read_workspace_meta, write_workspace_meta};

use super::planner::load_staged_proposal;
use super::types::{
    AcceptEnrollmentProposalRequest, AcceptEnrollmentProposalResponse, DependencyRefView,
    ProposedCapabilityDraft,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ModuleSsotSpec {
    pub module_id: String,
    pub title: String,
    pub slug: String,
    pub object_id: String,
    pub primary_key: String,
    #[serde(default)]
    pub source_globs: Vec<String>,
    #[serde(default)]
    pub connectors: Vec<String>,
    #[serde(default)]
    pub capability_ids: Vec<String>,
    #[serde(default)]
    pub object_links: Vec<ObjectLink>,
    #[serde(default)]
    pub shared_dependencies: Vec<DependencyRefView>,
    #[serde(default)]
    pub external_dependencies: Vec<DependencyRefView>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReceiptsLockFile {
    pub schema_version: u32,
    #[serde(default)]
    pub receipts: Vec<LockedRuntimeReceipt>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LockedRuntimeReceipt {
    #[serde(flatten)]
    pub receipt: RuntimeReceipt,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub actor: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tenant_id: Option<String>,
    #[serde(default = "default_attestation_origin")]
    pub attestation_origin: String,
    #[serde(default)]
    pub signature: String,
}

fn default_attestation_origin() -> String {
    "studio_local".to_string()
}

pub fn load_receipts_lock(pack_dir: &Path) -> ReceiptsLockFile {
    let path = pack_dir.join("receipts.lock.json");
    if let Ok(raw) = fs::read_to_string(&path) {
        if let Ok(parsed) = serde_json::from_str::<ReceiptsLockFile>(&raw) {
            return parsed;
        }
    }
    ReceiptsLockFile {
        schema_version: 1,
        receipts: vec![],
    }
}

pub fn save_receipts_lock(pack_dir: &Path, lock: &ReceiptsLockFile) -> Result<String, String> {
    let path = pack_dir.join("receipts.lock.json");
    let json =
        serde_json::to_string_pretty(lock).map_err(|e| format!("serialize receipts.lock.json: {e}"))?;
    fs::write(&path, format!("{json}\n"))
        .map_err(|e| format!("write receipts.lock.json: {e}"))?;
    Ok("receipts.lock.json".to_string())
}

fn draft_to_capability_ir(
    draft: &ProposedCapabilityDraft,
    object_id: &str,
    module_slug: &str,
) -> Result<CapabilityIR, String> {
    let deps: Vec<CapabilityOpDep> = draft
        .pipeline_steps
        .iter()
        .map(|s| CapabilityOpDep {
            op_id: s.op_id.clone(),
            role: s.role.clone(),
        })
        .collect();
    let gate_ops: Vec<String> = draft
        .pipeline_steps
        .iter()
        .filter(|s| s.role == "gate")
        .map(|s| s.op_id.clone())
        .collect();
    let mut input_props = serde_json::Map::new();
    for inp in &draft.input_mappings {
        input_props.insert(
            inp.field.clone(),
            serde_json::json!({
                "type": "string",
                "target": inp.target,
                "encoding": inp.encoding,
                "required": inp.required
            }),
        );
    }
    let steps_json: Vec<serde_json::Value> = draft
        .pipeline_steps
        .iter()
        .map(|s| {
            let mut m = serde_json::Map::new();
            m.insert("id".into(), serde_json::json!(s.step_id));
            m.insert("op_id".into(), serde_json::json!(s.op_id));
            m.insert("connector_id".into(), serde_json::json!(s.connector_id));
            m.insert("method".into(), serde_json::json!(s.method));
            m.insert("path".into(), serde_json::json!(s.norm_path));
            m.insert("role".into(), serde_json::json!(s.role));
            if let Some(ref pg) = s.parallel_group {
                m.insert("parallel_group".into(), serde_json::json!(pg));
            }
            if !s.param_wiring.is_empty() {
                m.insert("param_wiring".into(), serde_json::to_value(&s.param_wiring).unwrap_or_default());
            }
            serde_json::Value::Object(m)
        })
        .collect();

    let is_mcp = draft.execution_mode == "managed_mcp";
    let first_conn = draft
        .pipeline_steps
        .first()
        .map(|s| s.connector_id.clone())
        .unwrap_or_else(|| "default".to_string());

    let readback_spec = if draft.action_kind == "mutation" {
        let rb_op = draft
            .pipeline_steps
            .iter()
            .find(|s| s.role == "readback")
            .or_else(|| draft.pipeline_steps.first())
            .map(|s| s.op_id.clone())
            .unwrap_or_default();
        Some(ReadbackSpec {
            op_id: rb_op,
            match_fields: vec!["id".to_string()],
            timeout_ms: 5000,
        })
    } else {
        None
    };

    let approval_review = if draft.action_kind == "mutation" {
        Some(ApprovalReviewSpec {
            mode: "confirm".to_string(),
            highlights: vec![],
            editable_fields: vec![],
        })
    } else {
        None
    };

    let save_endpoint = if draft.action_kind == "mutation" {
        draft
            .pipeline_steps
            .iter()
            .find(|s| s.role == "save")
            .map(|s| {
                serde_json::json!({
                    "connector_id": s.connector_id,
                    "op_id": s.op_id,
                    "method": s.method,
                    "path": s.norm_path
                })
            })
    } else {
        None
    };

    let mut eff_gates = gate_ops;
    if draft.action_kind == "mutation" && eff_gates.is_empty() {
        if let Some(first) = draft.pipeline_steps.first() {
            eff_gates.push(first.op_id.clone());
        }
    }

    let mut cap = CapabilityIR {
        id: draft.capability_id.clone(),
        name: draft.name.clone(),
        description: draft.description.clone(),
        object_id: object_id.to_string(),
        domain: module_slug.to_string(),
        action_kind: draft.action_kind.clone(),
        execution_mode: draft.execution_mode.clone(),
        operation_dependencies: deps,
        gate_operations: eff_gates,
        input_schema: serde_json::json!({ "type": "object", "properties": input_props }),
        query_pipeline: if is_mcp {
            None
        } else {
            Some(serde_json::json!({ "timeout": "15s", "steps": steps_json }))
        },
        delegate: if is_mcp {
            Some(DelegateSpec {
                connector_id: first_conn.clone(),
                remote_tool: draft.capability_id.clone(),
                prepare_tool: None,
                apply_tool: None,
                readback_tool: None,
            })
        } else {
            None
        },
        save_endpoint,
        readback_spec,
        guardrails: vec![],
        required_permissions: PermissionReqSpec {
            connector_id: Some(first_conn),
            r#match: draft.permission_union.r#match.clone(),
            keys: draft.permission_union.keys.clone(),
        },
        approval_review,
        side_effect_class: Some(draft.side_effect_class.clone()),
        post_read_only_confirmed: draft.post_read_only_confirmed,
        locked_fields: draft.locked_fields.clone(),
        output_mappings: draft
            .output_mappings
            .iter()
            .filter_map(|m| serde_json::to_value(m).ok())
            .collect(),
        spec_hash: String::new(),
    };
    cap.spec_hash = compute_capability_spec_hash(&cap);
    Ok(cap)
}

/// Deterministic Git SSOT enrollment writer supporting both New Module and Incremental Re-Enrollment.
pub fn accept_enrollment_proposal_core(
    req: &AcceptEnrollmentProposalRequest,
) -> Result<AcceptEnrollmentProposalResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let mut rec = load_staged_proposal(pack_dir, &req.proposal_id)?;
    let confirm_map: HashMap<String, bool> = req
        .post_read_only_confirmations
        .iter()
        .map(|c| (c.capability_id.clone(), c.confirmed))
        .collect();

    let mut included_count = 0usize;
    for cap in &mut rec.current.capabilities {
        if !cap.included {
            continue;
        }
        included_count += 1;
        if let Some(&confirmed) = confirm_map.get(&cap.capability_id) {
            if confirmed {
                for step in &cap.pipeline_steps {
                    if step.method.eq_ignore_ascii_case("POST") {
                        confirm_post_read_only(&step.method, &step.norm_path, true)?;
                    }
                }
                cap.post_read_only_confirmed = true;
                cap.side_effect_class = SIDE_EFFECT_READ_ONLY_CONFIRMED.to_string();
                cap.requires_post_read_only_confirm = false;
            }
        }
        if cap.action_kind == "query"
            && cap.side_effect_class == SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW
            && !cap.post_read_only_confirmed
        {
            return Err(format!(
                "POST_READONLY_CONFIRM_REQUIRED: capability '{}' uses POST and requires human read-only confirmation before acceptance",
                cap.capability_id
            ));
        }
    }
    if included_count == 0 {
        return Err(
            "NO_CAPABILITIES_INCLUDED: select at least 1 capability to enroll".to_string(),
        );
    }

    let db = MapDb::open_for_pack(pack_dir)?;
    let proposal = &rec.current;

    // 1. Write BusinessObject SSOT YAML & SQLite row
    let obj = BusinessObjectSpec {
        object_id: proposal.object_id.clone(),
        system_id: proposal.module_slug.clone(),
        title: proposal.module_title.clone(),
        primary_key: proposal.primary_key.clone(),
        state_field: None,
        states: vec![],
        default_readback_op: None,
        links: proposal.object_links.clone(),
        spec_hash: String::new(),
    };
    let saved_obj = db.upsert_business_object(&obj)?;
    let obj_yaml_path = write_object_yaml(pack_dir, &saved_obj)?;

    // 2. Write Capabilities SSOT YAML (preserving already-enrolled capabilities in incremental_add mode)
    let mut written_capabilities = Vec::new();
    let mut ops_by_connector: BTreeMap<String, Vec<OperationIR>> = BTreeMap::new();
    let mut cap_ids_set: BTreeSet<String> = BTreeSet::new();

    // Load existing module spec if incremental_add
    let mod_fname = format!("{}.yaml", sanitize_domain_filename(&proposal.module_id));
    let mod_path = pack_dir.join("modules").join(&mod_fname);
    if proposal.mode == "incremental_add" && mod_path.is_file() {
        if let Ok(raw) = fs::read_to_string(&mod_path) {
            if let Ok(existing) = serde_yaml::from_str::<ModuleSsotSpec>(&raw) {
                for cid in existing.capability_ids {
                    cap_ids_set.insert(cid);
                }
            }
        }
    }

    for draft in &proposal.capabilities {
        if !draft.included {
            continue;
        }
        if draft.already_enrolled && proposal.mode == "incremental_add" {
            cap_ids_set.insert(draft.capability_id.clone());
            continue;
        }
        let cap_ir = draft_to_capability_ir(draft, &saved_obj.object_id, &proposal.module_slug)?;
        let (yaml_path, saved_cap) = write_capability_yaml(pack_dir, &cap_ir)?;
        let rel_cap = yaml_path
            .strip_prefix(pack_dir)
            .unwrap_or(&yaml_path)
            .to_string_lossy()
            .replace('\\', "/");
        written_capabilities.push(rel_cap);
        cap_ids_set.insert(saved_cap.id.clone());

        for dep in &saved_cap.operation_dependencies {
            if let Some(op) = db.get_operation_ir(&dep.op_id)? {
                db.link_capability_operation(&saved_cap.id, Some(&saved_cap.object_id), &dep.op_id, &dep.role)?;
                db.upsert_dep_edge(&DepHypergraphEdge {
                    from_kind: "operation".to_string(),
                    from_id: op.op_id.clone(),
                    to_kind: "capability".to_string(),
                    to_id: saved_cap.id.clone(),
                    relation: "depends_on".to_string(),
                    bound_hash: op.contract_hash.clone(),
                })?;
                ops_by_connector
                    .entry(op.connector_id.clone())
                    .or_default()
                    .push(op);
            }
        }
        let _ = crate::diff_engine::sync_capability_cel_field_edges(&db, &saved_cap);
    }

    // 3. Write Connectors SSOT YAML
    let mut written_connectors = Vec::new();
    let mut connector_names = Vec::new();
    for (cid, ops) in &ops_by_connector {
        let p = sync_connector_operations_yaml(pack_dir, cid, ops)?;
        written_connectors.push(
            p.strip_prefix(pack_dir)
                .unwrap_or(&p)
                .to_string_lossy()
                .replace('\\', "/"),
        );
        connector_names.push(cid.clone());
    }

    // 4. Write Module SSOT YAML (`modules/<module_id>.yaml`) + SQLite `enrolled_modules`
    let mod_spec = ModuleSsotSpec {
        module_id: proposal.module_id.clone(),
        title: proposal.module_title.clone(),
        slug: proposal.module_slug.clone(),
        object_id: saved_obj.object_id.clone(),
        primary_key: saved_obj.primary_key.clone(),
        source_globs: proposal.module_scope_globs.clone(),
        connectors: connector_names.clone(),
        capability_ids: cap_ids_set.into_iter().collect(),
        object_links: proposal.object_links.clone(),
        shared_dependencies: proposal.shared_dependencies.clone(),
        external_dependencies: proposal.external_dependencies.clone(),
    };
    fs::create_dir_all(pack_dir.join("modules")).map_err(|e| format!("create modules dir: {e}"))?;
    let mod_yaml =
        serde_yaml::to_string(&mod_spec).map_err(|e| format!("serialize module yaml: {e}"))?;
    fs::write(&mod_path, mod_yaml).map_err(|e| format!("write module yaml: {e}"))?;

    db.conn()
        .execute(
            "INSERT INTO enrolled_modules(module_id, title, slug, object_id, primary_key, source_globs_json, connectors_json, spec_json, updated_at) \
             VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9) \
             ON CONFLICT(module_id) DO UPDATE SET title=excluded.title, slug=excluded.slug, object_id=excluded.object_id, \
             primary_key=excluded.primary_key, source_globs_json=excluded.source_globs_json, connectors_json=excluded.connectors_json, \
             spec_json=excluded.spec_json, updated_at=excluded.updated_at",
            params![
                mod_spec.module_id,
                mod_spec.title,
                mod_spec.slug,
                mod_spec.object_id,
                mod_spec.primary_key,
                serde_json::to_string(&mod_spec.source_globs).unwrap_or_else(|_| "[]".into()),
                serde_json::to_string(&mod_spec.connectors).unwrap_or_else(|_| "[]".into()),
                serde_json::to_string(&mod_spec).unwrap_or_else(|_| "{}".into()),
                now_rfc3339()
            ],
        )
        .map_err(|e| format!("upsert enrolled_modules: {e}"))?;

    // 5. Ensure `receipts.lock.json` exists & `.fde/workspace.json` stays sanitized
    let lock = load_receipts_lock(pack_dir);
    let receipts_lock_path = save_receipts_lock(pack_dir, &lock)?;
    let mut ws_updated = false;
    if let Ok(Some(mut ws)) = read_workspace_meta(pack_dir) {
        ws.updated_at = now_rfc3339();
        write_workspace_meta(pack_dir, &ws)?;
        ws_updated = true;
    }

    Ok(AcceptEnrollmentProposalResponse {
        module_id: mod_spec.module_id,
        module_yaml_path: format!("modules/{mod_fname}"),
        written_capabilities,
        written_connectors,
        written_objects: vec![obj_yaml_path
            .strip_prefix(pack_dir)
            .unwrap_or(&obj_yaml_path)
            .to_string_lossy()
            .replace('\\', "/")],
        workspace_json_updated: ws_updated,
        receipts_lock_path,
    })
}
