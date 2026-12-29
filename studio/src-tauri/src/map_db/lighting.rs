use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::fs;
use std::path::Path;

use super::types::MissingCheckItem;

pub const CODE_INVALID_ID_OR_DOMAIN: &str = "INVALID_ID_OR_DOMAIN";
pub const CODE_MISSING_PERMISSIONS: &str = "MISSING_PERMISSIONS";
pub const CODE_PIPELINE_CONTRACT_ERROR: &str = "PIPELINE_CONTRACT_ERROR";
pub const CODE_WRITE_SAFETY_INCOMPLETE: &str = "WRITE_SAFETY_INCOMPLETE";
pub const CODE_LOCKED_GLOBAL_KB_VIOLATION: &str = "LOCKED_GLOBAL_KB_VIOLATION";
pub const CODE_UNREVIEWED_CHANGES: &str = "UNREVIEWED_CHANGES";
pub const CODE_RUNTIME_UNVALIDATED: &str = "RUNTIME_UNVALIDATED";
pub const CODE_UPSTREAM_STALE: &str = "UPSTREAM_STALE";

#[derive(Debug, Clone, Default)]
pub struct LightingEvalContext {
    pub namespace: String,
    pub declared_endpoints: HashSet<String>,
    pub declared_exports: HashSet<String>,
    pub declared_surfaces: HashSet<String>,
    pub locked_global_kb_conflicts: HashSet<String>,
    pub unvalidated_capabilities: HashSet<String>,
    pub stale_capabilities: HashSet<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LightingEvaluation {
    pub can_light: bool,
    pub next_state: String,
    pub missing: Vec<MissingCheckItem>,
}

fn check_pipeline_steps_for_errors(
    steps: &[serde_json::Value],
    in_loop_or_retry: bool,
    ctx: &LightingEvalContext,
    errors: &mut Vec<String>,
) {
    for step in steps {
        let op = step.get("op").and_then(|v| v.as_str()).unwrap_or("");
        let retry = step.get("retry").and_then(|v| v.as_u64()).unwrap_or(0);
        let child_in_loop =
            in_loop_or_retry || op == "for_each" || op == "paginate" || retry > 0;

        if op == "call" {
            let call_target = step
                .get("call")
                .and_then(|v| v.as_str())
                .map(String::from)
                .or_else(|| {
                    let c = step.get("connector_id").and_then(|v| v.as_str())?;
                    let e = step.get("endpoint_id").and_then(|v| v.as_str())?;
                    Some(format!("{c}.{e}"))
                });

            let pack_ref = step.get("pack_ref").and_then(|v| v.as_str());
            let export_id = step.get("export_id").and_then(|v| v.as_str());

            if let (Some(pr), Some(ex)) = (pack_ref, export_id) {
                let key = format!("{pr}::{ex}");
                if !ctx.declared_exports.is_empty() && !ctx.declared_exports.contains(&key) {
                    errors.push(format!("Undeclared cross-pack export '{key}'"));
                }
            } else if let Some(ref target) = call_target {
                if !ctx.declared_endpoints.is_empty() && !ctx.declared_endpoints.contains(target) {
                    errors.push(format!("Undeclared endpoint reference '{target}'"));
                }
            } else {
                errors.push("Call step missing endpoint or cross-pack export reference".to_string());
            }

            let is_mutation_step = step
                .get("kind")
                .and_then(|v| v.as_str())
                .map(|k| k.eq_ignore_ascii_case("mutation"))
                .unwrap_or(false)
                || step
                    .get("is_mutation")
                    .and_then(|v| v.as_bool())
                    .unwrap_or(false);
            if child_in_loop && is_mutation_step {
                errors.push("Write/mutation step is forbidden inside loop or retry".to_string());
            }
        }

        if let Some(sub) = step.get("steps").and_then(|v| v.as_array()) {
            check_pipeline_steps_for_errors(sub, child_in_loop, ctx, errors);
        }
        if let Some(cases) = step.get("cases").and_then(|v| v.as_array()) {
            for case_val in cases {
                if let Some(case_steps) = case_val.get("steps").and_then(|v| v.as_array()) {
                    check_pipeline_steps_for_errors(case_steps, child_in_loop, ctx, errors);
                }
            }
        }
        if let Some(def_steps) = step.get("default").and_then(|v| v.as_array()) {
            check_pipeline_steps_for_errors(def_steps, child_in_loop, ctx, errors);
        }
    }
}

pub fn evaluate_node_lighting(
    node_id: &str,
    domain_id: &str,
    title: &str,
    excluded: bool,
    review_status: &str,
    current_light_state: &str,
    capability: Option<&serde_json::Value>,
    ctx: &LightingEvalContext,
) -> LightingEvaluation {
    if excluded {
        return LightingEvaluation {
            can_light: false,
            next_state: "dark".to_string(),
            missing: vec![],
        };
    }

    let mut missing = Vec::new();
    let expected_prefix = if ctx.namespace.trim().is_empty() {
        String::new()
    } else {
        format!("{}.", ctx.namespace.trim())
    };
    let id_ok = !node_id.trim().is_empty()
        && (expected_prefix.is_empty() || node_id.starts_with(&expected_prefix));
    let domain_ok = !domain_id.trim().is_empty() && domain_id != "unassigned";
    let title_ok = !title.trim().is_empty();
    if !id_ok || !domain_ok || !title_ok {
        missing.push(MissingCheckItem {
            code: CODE_INVALID_ID_OR_DOMAIN.to_string(),
            message: format!(
                "Node ID must start with '{}' and have a valid domain and non-empty title",
                if expected_prefix.is_empty() {
                    "<namespace>."
                } else {
                    expected_prefix.as_str()
                }
            ),
            field_path: Some("node_id".to_string()),
        });
    }

    let perm_keys_non_empty = capability
        .and_then(|c| c.get("required_permissions"))
        .and_then(|p| p.get("keys"))
        .and_then(|k| k.as_array())
        .map(|arr| {
            arr.iter()
                .any(|v| v.as_str().map(|s| !s.trim().is_empty()).unwrap_or(false))
        })
        .unwrap_or(false);
    if !perm_keys_non_empty {
        missing.push(MissingCheckItem {
            code: CODE_MISSING_PERMISSIONS.to_string(),
            message: "required_permissions.keys must contain at least one permission key"
                .to_string(),
            field_path: Some("required_permissions.keys".to_string()),
        });
    }

    if let Some(cap) = capability {
        if let Some(qp) = cap.get("query_pipeline") {
            let mut pipe_errors = Vec::new();
            let timeout = qp
                .get("timeout")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .unwrap_or("");
            if timeout.is_empty() {
                pipe_errors.push("query_pipeline.timeout is required".to_string());
            }
            if let Some(steps) = qp.get("steps").and_then(|v| v.as_array()) {
                check_pipeline_steps_for_errors(steps, false, ctx, &mut pipe_errors);
            }
            if !pipe_errors.is_empty() {
                missing.push(MissingCheckItem {
                    code: CODE_PIPELINE_CONTRACT_ERROR.to_string(),
                    message: pipe_errors.join("; "),
                    field_path: Some("query_pipeline".to_string()),
                });
            }
        }
    }

    if let Some(cap) = capability {
        let has_save = cap
            .get("save_endpoint")
            .map(|v| !v.is_null())
            .unwrap_or(false);
        let save_endpoints_len = cap
            .get("save_endpoints")
            .and_then(|v| v.as_array())
            .map(|a| a.len())
            .unwrap_or(0);
        if has_save || save_endpoints_len > 0 {
            let mut write_errs = Vec::new();
            if save_endpoints_len > 1 || (has_save && save_endpoints_len > 0) {
                write_errs
                    .push("Strictly single write endpoint allowed (no multi-write)".to_string());
            }
            let has_readback = cap
                .get("readback_endpoint")
                .map(|v| !v.is_null())
                .unwrap_or(false);
            if !has_readback {
                write_errs.push("Write capability requires readback_endpoint".to_string());
            }
            let surface_id = cap
                .get("surface_id")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .unwrap_or("");
            if surface_id.is_empty() {
                write_errs.push("Write capability requires bound surface_id".to_string());
            } else if !ctx.declared_surfaces.is_empty()
                && !ctx.declared_surfaces.contains(surface_id)
            {
                write_errs.push(format!("Bound surface_id '{surface_id}' is not declared"));
            }
            if !write_errs.is_empty() {
                missing.push(MissingCheckItem {
                    code: CODE_WRITE_SAFETY_INCOMPLETE.to_string(),
                    message: write_errs.join("; "),
                    field_path: Some("save_endpoint".to_string()),
                });
            }
        }
    }

    if let Some(cap) = capability {
        let mut kb_violation = cap
            .get("locked_global_kb_violation")
            .and_then(|v| v.as_bool())
            .unwrap_or(false);
        if let Some(guardrails) = cap.get("guardrails").and_then(|v| v.as_array()) {
            for gr in guardrails {
                if let Some(doc_ref) = gr.get("source_doc_ref").and_then(|v| v.as_str()) {
                    if let Some(rest) = doc_ref.strip_prefix("global://") {
                        let doc_id = rest.split('#').next().unwrap_or(rest).trim();
                        if ctx.locked_global_kb_conflicts.contains(doc_id) {
                            kb_violation = true;
                        }
                    }
                }
            }
        }
        if kb_violation {
            missing.push(MissingCheckItem {
                code: CODE_LOCKED_GLOBAL_KB_VIOLATION.to_string(),
                message: "Capability conflicts with a locked company global knowledge policy or stale baseline".to_string(),
                field_path: Some("guardrails".to_string()),
            });
        }
    }

    if review_status != "reviewed" {
        missing.push(MissingCheckItem {
            code: CODE_UNREVIEWED_CHANGES.to_string(),
            message: "Node requires manual review confirmation before lighting".to_string(),
            field_path: Some("review_status".to_string()),
        });
    }
    if ctx.unvalidated_capabilities.contains(node_id) {
        missing.push(MissingCheckItem {
            code: CODE_RUNTIME_UNVALIDATED.to_string(),
            message: "Capability requires a valid live-verify runtime receipt before lighting".to_string(),
            field_path: Some("evidence_tier".to_string()),
        });
    }
    if ctx.stale_capabilities.contains(node_id) {
        missing.push(MissingCheckItem {
            code: CODE_UPSTREAM_STALE.to_string(),
            message: "Upstream dependency contract drifted; re-verify to clear stale flag".to_string(),
            field_path: Some("upstream_stale".to_string()),
        });
    }

    let can_light = missing.is_empty();
    let next_state = if can_light {
        if current_light_state == "released" {
            "released".to_string()
        } else {
            "lit".to_string()
        }
    } else {
        "warm".to_string()
    };

    LightingEvaluation {
        can_light,
        next_state,
        missing,
    }
}

pub fn load_lighting_context_from_pack(pack_dir: &Path) -> LightingEvalContext {
    let mut ctx = LightingEvalContext::default();

    if let Ok(raw) = fs::read_to_string(pack_dir.join("pack.yaml")) {
        if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
            if let Some(ns) = val
                .get("manifest")
                .and_then(|m| m.get("namespace"))
                .and_then(|v| v.as_str())
            {
                ctx.namespace = ns.to_string();
            }
            if let Some(conns) = val.get("connectors").and_then(|v| v.as_object()) {
                for (cid, conn) in conns {
                    if let Some(eps) = conn.get("endpoints").and_then(|e| e.as_object()) {
                        for eid in eps.keys() {
                            ctx.declared_endpoints.insert(format!("{cid}.{eid}"));
                            ctx.declared_endpoints.insert(eid.clone());
                        }
                    }
                }
            }
            if let Some(surfs) = val.get("surfaces").and_then(|v| v.as_object()) {
                for sid in surfs.keys() {
                    ctx.declared_surfaces.insert(sid.clone());
                }
            }
            if let Some(grefs) = val.get("global_kb_refs").and_then(|v| v.as_array()) {
                for gref in grefs {
                    let locked = gref
                        .get("override_policy")
                        .and_then(|v| v.as_str())
                        .map(|s| s == "locked")
                        .unwrap_or(false);
                    let conflict = gref
                        .get("conflict")
                        .and_then(|v| v.as_bool())
                        .unwrap_or(false)
                        || gref
                            .get("stale")
                            .and_then(|v| v.as_bool())
                            .unwrap_or(false);
                    if locked && conflict {
                        if let Some(doc_id) = gref.get("doc_id").and_then(|v| v.as_str()) {
                            ctx.locked_global_kb_conflicts.insert(doc_id.to_string());
                        }
                    }
                }
            }
        }
    }

    if let Ok(entries) = fs::read_dir(pack_dir.join("connectors")) {
        for entry in entries.flatten() {
            let p = entry.path();
            if p.is_file() {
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
                        if let Some(eps) = val.get("endpoints").and_then(|e| e.as_object()) {
                            for eid in eps.keys() {
                                ctx.declared_endpoints.insert(format!("{cid}.{eid}"));
                                ctx.declared_endpoints.insert(eid.clone());
                            }
                        }
                    }
                }
            }
        }
    }

    if let Ok(entries) = fs::read_dir(pack_dir.join("surfaces")) {
        for entry in entries.flatten() {
            let p = entry.path();
            if p.is_file() {
                if let Some(stem) = p.file_stem().and_then(|s| s.to_str()) {
                    ctx.declared_surfaces.insert(stem.to_string());
                }
                if let Ok(raw) = fs::read_to_string(&p) {
                    if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
                        if let Some(id) = val.get("id").and_then(|v| v.as_str()) {
                            ctx.declared_surfaces.insert(id.to_string());
                        }
                    }
                }
            }
        }
    }

    if let Ok(raw) = fs::read_to_string(pack_dir.join("pack-deps.lock.yaml")) {
        if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
            if let Some(exports) = val.get("exports").and_then(|v| v.as_object()) {
                for key in exports.keys() {
                    ctx.declared_exports.insert(key.clone());
                }
            }
        }
    }

    ctx
}
