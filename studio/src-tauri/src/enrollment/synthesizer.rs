//! Deterministic AST pre-seed synthesizer for Enrollment Proposals (Spec 008):
//! - 4 hard auto-escalation rules to `managed_mcp`
//! - Zero-JSONPath input/output mappings with unit/enum chips
//! - Cross-endpoint permission union (`match: ALL`)
//! - Module split suggestions and parallel read-enrichment / write-gate pipelines.

use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};

use crate::ingestion::JobControl;
use crate::map_db::{
    classify_side_effect_with_summary, MapDb, SIDE_EFFECT_MUTATION, SIDE_EFFECT_READ_ONLY,
    SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW,
};

use super::selection::{apply_smart_default_inclusion, build_unique_capability_id};
use super::tools::tool_get_operation_schema;
use super::types::{
    EscalationReasonView, InputFieldMappingView, ModuleSplitSuggestion, OutputFieldMappingView,
    ParamWiringView, PermissionUnionView, ProposedCapabilityDraft, ProposedPipelineStep,
};

pub(crate) struct ColdOpRow {
    pub op_id: String,
    pub connector_id: String,
    pub method: String,
    pub norm_path: String,
    pub encoding: String,
    pub side_effect_class: String,
    pub summary: String,
    pub ownership: String,
    pub target_module_id: String,
    pub fan_in_modules: usize,
}

pub(crate) fn evaluate_four_escalation_rules(
    steps: &[ProposedPipelineStep],
    encodings: &[&str],
    prompt_hint: &str,
) -> Vec<EscalationReasonView> {
    let mut reasons = Vec::new();
    let write_steps: Vec<&ProposedPipelineStep> = steps
        .iter()
        .filter(|s| s.role == "save" || matches!(s.method.as_str(), "PUT" | "PATCH" | "DELETE"))
        .collect();
    if write_steps.len() >= 2 {
        reasons.push(EscalationReasonView {
            code: "MULTI_WRITE_ORCHESTRATION".to_string(),
            message: format!(
                "Orchestrates {} write operations (>=2); auto-escalated to managed_mcp",
                write_steps.len()
            ),
            op_id: write_steps.first().map(|s| s.op_id.clone()),
        });
    }
    for (idx, enc) in encodings.iter().enumerate() {
        let path_lower = steps
            .get(idx)
            .map(|s| s.norm_path.to_ascii_lowercase())
            .unwrap_or_default();
        if *enc == "multipart"
            || path_lower.contains("upload")
            || path_lower.contains("excel")
            || path_lower.contains("export")
        {
            reasons.push(EscalationReasonView {
                code: "MULTIPART_OR_BINARY_STREAM".to_string(),
                message: format!(
                    "Multipart/binary stream endpoint '{}' requires managed_mcp",
                    steps.get(idx).map(|s| s.norm_path.as_str()).unwrap_or("")
                ),
                op_id: steps.get(idx).map(|s| s.op_id.clone()),
            });
            break;
        }
    }
    let has_large_fanout = steps
        .iter()
        .any(|s| s.max_batch_size.unwrap_or(0) > 50 || s.depends_on.len() > 2);
    if has_large_fanout || prompt_hint.to_ascii_lowercase().contains("recursive") {
        reasons.push(EscalationReasonView {
            code: "DEEP_OR_LARGE_FANOUT".to_string(),
            message: "Deep (>2 hop), recursive, or >50 batch fanout; auto-escalated to managed_mcp"
                .to_string(),
            op_id: None,
        });
    }
    let pl = prompt_hint.to_ascii_lowercase();
    if pl.contains("custom_sign") || pl.contains("hmac") || pl.contains("rsa_sign") {
        reasons.push(EscalationReasonView {
            code: "CUSTOM_SIGNING_OR_ENCODING".to_string(),
            message: "Custom cryptographic signing/encoding detected; auto-escalated to managed_mcp"
                .to_string(),
            op_id: None,
        });
    }
    reasons
}

pub(crate) fn build_mappings_for_op(
    db: &MapDb,
    op: &ColdOpRow,
    anchor: Option<String>,
) -> (Vec<InputFieldMappingView>, Vec<OutputFieldMappingView>, usize) {
    let mut inputs = Vec::new();
    let mut outputs = Vec::new();
    let mut pruned = 0usize;

    for seg in op.norm_path.split('/') {
        if seg.starts_with('{') && seg.ends_with('}') && seg.len() > 2 {
            let name = seg[1..seg.len() - 1].to_string();
            inputs.push(InputFieldMappingView {
                field: name,
                target: "path".to_string(),
                encoding: "uri_component".to_string(),
                required: true,
                evidence_anchor: anchor.clone(),
                locked: false,
            });
        }
    }

    if let Ok(schema) = tool_get_operation_schema(db, &op.op_id, true) {
        if let Some(req_fields) = schema.get("requestFields").and_then(|v| v.as_array()) {
            for f in req_fields.iter().filter_map(|v| v.as_str()) {
                if inputs.iter().any(|i| i.field == f) {
                    continue;
                }
                let is_uri_comp = f == "template" && op.norm_path.contains("goodsGroup");
                let target = if op.method == "GET" || f == "sjid" || is_uri_comp {
                    "query"
                } else {
                    "body"
                };
                let encoding = if is_uri_comp {
                    "uri_component"
                } else {
                    op.encoding.as_str()
                };
                inputs.push(InputFieldMappingView {
                    field: f.to_string(),
                    target: target.to_string(),
                    encoding: encoding.to_string(),
                    required: matches!(f, "id" | "numId" | "numIid" | "sjid" | "goodsId"),
                    evidence_anchor: anchor.clone(),
                    locked: false,
                });
            }
        }
        if let Some(resp_fields) = schema.get("responseFields").and_then(|v| v.as_array()) {
            let total_resp = resp_fields.len();
            for (idx, f) in resp_fields.iter().filter_map(|v| v.as_str()).enumerate() {
                if idx >= 12 {
                    pruned += 1;
                    continue;
                }
                let fl = f.to_ascii_lowercase();
                let visibility = if fl.contains("phone") || fl.contains("mobile") || fl.contains("idcard") {
                    "mask"
                } else if fl.contains("secret") || fl.contains("internal") || fl.contains("trace") {
                    "hide_from_ai"
                } else {
                    "show"
                };
                let (t_kind, t_label, enum_map, unit_scale) = if fl.contains("price") || fl.contains("amount") {
                    (
                        Some("unit".to_string()),
                        Some("分 ↔ 元 (÷100)".to_string()),
                        None,
                        Some(0.01),
                    )
                } else if fl.contains("status") || fl == "onoff" {
                    let mut em = HashMap::new();
                    em.insert("1".to_string(), "启用".to_string());
                    em.insert("0".to_string(), "停用".to_string());
                    (
                        Some("enum".to_string()),
                        Some("状态枚举映射".to_string()),
                        Some(em),
                        None,
                    )
                } else {
                    (None, None, None, None)
                };
                outputs.push(OutputFieldMappingView {
                    source_field: f.to_string(),
                    target_field: f.to_string(),
                    label: f.to_string(),
                    visibility: visibility.to_string(),
                    transform_kind: t_kind,
                    transform_label: t_label,
                    enum_map,
                    unit_scale,
                    reversible: true,
                    evidence_anchor: anchor.clone(),
                    locked: false,
                });
            }
            if total_resp > 12 {
                pruned = total_resp - 12;
            }
        }
    }
    (inputs, outputs, pruned)
}

pub(crate) fn compute_permission_union(
    steps: &[ProposedPipelineStep],
    module_slug: &str,
) -> PermissionUnionView {
    let mut keys = BTreeSet::new();
    let mut connectors = BTreeSet::new();
    for s in steps {
        connectors.insert(s.connector_id.clone());
        let verb = if s.role == "save" || matches!(s.method.as_str(), "PUT" | "PATCH" | "DELETE") {
            "write"
        } else {
            "read"
        };
        keys.insert(format!("{}:{}:{}", s.connector_id, module_slug, verb));
    }
    if keys.is_empty() {
        keys.insert(format!("{module_slug}:read"));
    }
    PermissionUnionView {
        r#match: "ALL".to_string(),
        keys: keys.into_iter().collect(),
        connectors: connectors.into_iter().collect(),
    }
}

pub(crate) fn detect_split_suggestions(
    module_slug: &str,
    ops: &[ColdOpRow],
) -> Vec<ModuleSplitSuggestion> {
    let mut by_first_seg: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for op in ops {
        if op.ownership != "primary_owner" {
            continue;
        }
        let seg = op
            .norm_path
            .split('/')
            .find(|s| !s.is_empty() && !matches!(*s, "api" | "v1" | "v2" | "admin-goods"))
            .unwrap_or(module_slug)
            .to_string();
        by_first_seg.entry(seg).or_default().push(op.op_id.clone());
    }
    let mut splits = Vec::new();
    for (seg, op_ids) in by_first_seg {
        let seg_low = seg.to_ascii_lowercase();
        if seg_low != module_slug && seg_low.contains("group") && !op_ids.is_empty() {
            splits.push(ModuleSplitSuggestion {
                suggested_module_id: format!("mod_{}", seg_low.replace('-', "_")),
                title: format!("{seg} (独立子对象)"),
                reason: format!(
                    "Detected distinct resource prefix '/{seg}/*' ({} ops); recommend splitting into sibling module",
                    op_ids.len()
                ),
                op_ids,
                accepted: false,
            });
        }
    }
    splits
}

pub(crate) fn synthesize_capability_drafts(
    db: &MapDb,
    module_slug: &str,
    module_title: &str,
    primary_ops: &[ColdOpRow],
    existing_caps: &HashSet<String>,
    prompt_hint: &str,
    ctrl: &JobControl,
) -> Result<Vec<ProposedCapabilityDraft>, String> {
    let mut capabilities = Vec::new();
    let mut used_cap_ids: HashSet<String> = HashSet::new();
    // Collect genuinely DISTINCT `(method, norm_path)` detail ops (NEVER merge an endpoint with itself!)
    let mut seen_detail_keys: HashSet<(String, String)> = HashSet::new();
    let detail_ops: Vec<&ColdOpRow> = primary_ops
        .iter()
        .filter(|o| {
            let p = o.norm_path.to_ascii_lowercase();
            let is_detail = o.side_effect_class == SIDE_EFFECT_READ_ONLY
                && (p.contains("byid")
                    || p.contains("levelconf")
                    || p.contains("retaillevel")
                    || p.contains("detail"));
            if !is_detail {
                return false;
            }
            seen_detail_keys.insert((o.method.to_ascii_uppercase(), p))
        })
        .collect();
    let mut merged_op_ids: HashSet<String> = HashSet::new();
    if detail_ops.len() >= 2 {
        let mut steps = Vec::new();
        let mut encodings = Vec::new();
        for (idx, op) in detail_ops.iter().enumerate() {
            merged_op_ids.insert(op.op_id.clone());
            encodings.push(op.encoding.as_str());
            steps.push(ProposedPipelineStep {
                step_id: format!("step_{}", idx + 1),
                op_id: op.op_id.clone(),
                connector_id: op.connector_id.clone(),
                method: op.method.clone(),
                norm_path: op.norm_path.clone(),
                role: "query".to_string(),
                parallel_group: if idx > 0 { Some("enrich_fanout".into()) } else { None },
                depends_on: if idx > 0 { vec!["step_1".into()] } else { vec![] },
                required: idx == 0,
                fallback_value: if idx > 0 { Some(serde_json::json!([])) } else { None },
                param_wiring: if idx > 0 {
                    vec![ParamWiringView {
                        target_param: "numIid".to_string(),
                        source_expr: "steps.step_1.numIid".to_string(),
                    }]
                } else {
                    vec![]
                },
                for_each_field: None,
                max_batch_size: None,
            });
        }
        let esc = evaluate_four_escalation_rules(&steps, &encodings, prompt_hint);
        let perm_union = compute_permission_union(&steps, module_slug);
        let (in_maps, out_maps, pruned) = build_mappings_for_op(db, detail_ops[0], None);
        let cap_id = format!("{module_slug}.get_detail_merged");
        used_cap_ids.insert(cap_id.clone());
        capabilities.push(ProposedCapabilityDraft {
            already_enrolled: existing_caps.contains(&cap_id),
            included: true,
            capability_id: cap_id,
            name: format!("{module_title} 详情聚合查询"),
            description: Some("Parallel Fan-out Join aggregating primary detail & companion endpoints".into()),
            action_kind: "query".to_string(),
            execution_mode: if esc.is_empty() { "declarative" } else { "managed_mcp" }.to_string(),
            escalation_reasons: esc,
            side_effect_class: SIDE_EFFECT_READ_ONLY.to_string(),
            requires_post_read_only_confirm: false,
            post_read_only_confirmed: false,
            approval_required: false,
            pipeline_steps: steps,
            permission_union: perm_union,
            input_mappings: in_maps,
            output_mappings: out_maps,
            pruned_field_count: pruned,
            write_blockers: vec![],
            locked_fields: vec![],
        });
    }

    let readback_op = primary_ops
        .iter()
        .find(|o| o.side_effect_class == SIDE_EFFECT_READ_ONLY);

    for op in primary_ops {
        ctrl.check_point()?;
        if merged_op_ids.contains(&op.op_id) {
            continue;
        }
        let sec = classify_side_effect_with_summary(&op.method, &op.norm_path, &op.summary);
        let is_post_unknown = op.method == "POST" && sec == SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW;
        let action_kind = if sec == SIDE_EFFECT_MUTATION { "mutation" } else { "query" };

        let mut steps = Vec::new();
        let mut encodings = vec![op.encoding.as_str()];
        if action_kind == "mutation" {
            if let Some(rb) = readback_op {
                steps.push(ProposedPipelineStep {
                    step_id: "gate_1".into(),
                    op_id: rb.op_id.clone(),
                    connector_id: rb.connector_id.clone(),
                    method: rb.method.clone(),
                    norm_path: rb.norm_path.clone(),
                    role: "gate".into(),
                    parallel_group: None,
                    depends_on: vec![],
                    required: true,
                    fallback_value: None,
                    param_wiring: vec![],
                    for_each_field: None,
                    max_batch_size: None,
                });
            }
            steps.push(ProposedPipelineStep {
                step_id: "save_1".into(),
                op_id: op.op_id.clone(),
                connector_id: op.connector_id.clone(),
                method: op.method.clone(),
                norm_path: op.norm_path.clone(),
                role: "save".into(),
                parallel_group: None,
                depends_on: if readback_op.is_some() { vec!["gate_1".into()] } else { vec![] },
                required: true,
                fallback_value: None,
                param_wiring: vec![],
                for_each_field: None,
                max_batch_size: None,
            });
            if let Some(rb) = readback_op {
                steps.push(ProposedPipelineStep {
                    step_id: "readback_1".into(),
                    op_id: rb.op_id.clone(),
                    connector_id: rb.connector_id.clone(),
                    method: rb.method.clone(),
                    norm_path: rb.norm_path.clone(),
                    role: "readback".into(),
                    parallel_group: None,
                    depends_on: vec!["save_1".into()],
                    required: true,
                    fallback_value: None,
                    param_wiring: vec![],
                    for_each_field: None,
                    max_batch_size: None,
                });
                encodings.push(rb.encoding.as_str());
            }
        } else {
            steps.push(ProposedPipelineStep {
                step_id: "step_1".into(),
                op_id: op.op_id.clone(),
                connector_id: op.connector_id.clone(),
                method: op.method.clone(),
                norm_path: op.norm_path.clone(),
                role: "query".into(),
                parallel_group: None,
                depends_on: vec![],
                required: true,
                fallback_value: None,
                param_wiring: vec![],
                for_each_field: None,
                max_batch_size: None,
            });
        }

        let esc = evaluate_four_escalation_rules(&steps, &encodings, prompt_hint);
        let perm_union = compute_permission_union(&steps, module_slug);
        let (in_maps, out_maps, pruned) = build_mappings_for_op(db, op, None);
        let cap_id = build_unique_capability_id(
            module_slug,
            &op.method,
            &op.norm_path,
            &op.op_id,
            &mut used_cap_ids,
        );
        capabilities.push(ProposedCapabilityDraft {
            already_enrolled: existing_caps.contains(&cap_id),
            included: true,
            capability_id: cap_id,
            name: if op.summary.trim().is_empty() {
                format!("{} {}", op.method, op.norm_path)
            } else {
                op.summary.clone()
            },
            description: None,
            action_kind: action_kind.to_string(),
            execution_mode: if esc.is_empty() { "declarative" } else { "managed_mcp" }.to_string(),
            escalation_reasons: esc,
            side_effect_class: sec.to_string(),
            requires_post_read_only_confirm: is_post_unknown,
            post_read_only_confirmed: false,
            approval_required: action_kind == "mutation",
            pipeline_steps: steps,
            permission_union: perm_union,
            input_mappings: in_maps,
            output_mappings: out_maps,
            pruned_field_count: pruned,
            write_blockers: vec![],
            locked_fields: vec![],
        });
    }
    apply_smart_default_inclusion(&mut capabilities, prompt_hint);
    Ok(capabilities)
}
