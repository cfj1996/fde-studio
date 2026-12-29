//! SSOT YAML serializer and loader for `objects/*.yaml`, `connectors/*.yaml`, and `capabilities/*.yaml`
//! enforcing `data-model.md` §1 and §2.3 (`CapabilityIR`).

use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};

use super::ir_store::{
    compute_canonical_sha256, compute_object_spec_hash, validate_business_object,
    BusinessObjectSpec, OperationIR,
};
use super::mutate::sanitize_domain_filename;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct CapabilityOpDep {
    pub op_id: String,
    pub role: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct DelegateSpec {
    pub connector_id: String,
    pub remote_tool: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub prepare_tool: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub apply_tool: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub readback_tool: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct ReadbackSpec {
    pub op_id: String,
    pub match_fields: Vec<String>,
    #[serde(default = "default_readback_timeout_ms")]
    pub timeout_ms: u64,
}

fn default_readback_timeout_ms() -> u64 {
    5000
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct GuardrailSpec {
    pub id: String,
    pub expr: String,
    pub message: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub source_doc_ref: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct PermissionReqSpec {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub connector_id: Option<String>,
    #[serde(default = "default_match_all")]
    pub r#match: String,
    pub keys: Vec<String>,
}

fn default_match_all() -> String {
    "ALL".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct ApprovalHighlight {
    pub label: String,
    pub value_expr: String,
    #[serde(default = "default_emphasis")]
    pub emphasis: String,
}

fn default_emphasis() -> String {
    "neutral".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct ApprovalEditableField {
    pub id: String,
    pub label: String,
    pub r#type: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub min: Option<f64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub max: Option<f64>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub options: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct ApprovalReviewSpec {
    #[serde(default = "default_review_mode")]
    pub mode: String,
    #[serde(default)]
    pub highlights: Vec<ApprovalHighlight>,
    #[serde(default)]
    pub editable_fields: Vec<ApprovalEditableField>,
}

fn default_review_mode() -> String {
    "confirm".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct CapabilityIR {
    pub id: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
    pub object_id: String,
    pub domain: String,
    pub action_kind: String,
    pub execution_mode: String,
    pub operation_dependencies: Vec<CapabilityOpDep>,
    #[serde(default)]
    pub gate_operations: Vec<String>,
    pub input_schema: serde_json::Value,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub query_pipeline: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub delegate: Option<DelegateSpec>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub save_endpoint: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub readback_spec: Option<ReadbackSpec>,
    #[serde(default)]
    pub guardrails: Vec<GuardrailSpec>,
    pub required_permissions: PermissionReqSpec,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub approval_review: Option<ApprovalReviewSpec>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub side_effect_class: Option<String>,
    #[serde(default)]
    pub post_read_only_confirmed: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub locked_fields: Vec<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub output_mappings: Vec<serde_json::Value>,
    #[serde(default)]
    pub spec_hash: String,
}

pub fn compute_capability_spec_hash(cap: &CapabilityIR) -> String {
    let mut clone = cap.clone();
    clone.spec_hash.clear();
    let val = serde_json::to_value(&clone).unwrap_or(serde_json::Value::Null);
    compute_canonical_sha256(&val)
}

pub fn validate_capability_ir(cap: &CapabilityIR) -> Result<(), String> {
    if cap.id.trim().is_empty() || cap.object_id.trim().is_empty() || cap.domain.trim().is_empty() {
        return Err("INVALID_CAPABILITY: id, object_id, and domain are required".to_string());
    }
    if !matches!(cap.action_kind.as_str(), "query" | "mutation") {
        return Err(format!("INVALID_CAPABILITY_KIND: '{}'", cap.action_kind));
    }
    if !matches!(cap.execution_mode.as_str(), "declarative" | "managed_mcp" | "wasm_extension") {
        return Err(format!("INVALID_EXECUTION_MODE: '{}'", cap.execution_mode));
    }
    if cap.operation_dependencies.is_empty() {
        return Err("INVALID_CAPABILITY: operation_dependencies must be non-empty".to_string());
    }
    for dep in &cap.operation_dependencies {
        if !matches!(dep.role.as_str(), "query" | "stage" | "save" | "readback" | "gate") {
            return Err(format!("INVALID_OP_DEP_ROLE: '{}'", dep.role));
        }
    }
    if cap.execution_mode == "declarative" && cap.query_pipeline.is_none() {
        return Err("INVALID_CAPABILITY: declarative mode requires query_pipeline".to_string());
    }
    if matches!(cap.execution_mode.as_str(), "managed_mcp" | "wasm_extension") && cap.delegate.is_none() {
        return Err("INVALID_CAPABILITY: managed_mcp/wasm_extension requires delegate".to_string());
    }
    if cap.required_permissions.keys.is_empty() {
        return Err("INVALID_CAPABILITY: required_permissions.keys must be non-empty".to_string());
    }
    if let Some(ref sec) = cap.side_effect_class {
        if !matches!(
            sec.as_str(),
            "read_only" | "unknown_needs_review" | "read_only_confirmed" | "mutation"
        ) {
            return Err(format!("INVALID_SIDE_EFFECT_CLASS: '{sec}'"));
        }
        if cap.action_kind == "query" && sec == "mutation" {
            return Err(
                "DISGUISED_MUTATION_BLOCKED: query capability cannot have side_effect_class=mutation"
                    .to_string(),
            );
        }
        if cap.action_kind == "query"
            && sec == "unknown_needs_review"
            && !cap.post_read_only_confirmed
        {
            return Err(
                "POST_READONLY_CONFIRM_REQUIRED: query capability with unknown_needs_review requires human post_read_only_confirmed=true"
                    .to_string(),
            );
        }
        if sec == "read_only_confirmed" && !cap.post_read_only_confirmed {
            return Err(
                "POST_READONLY_CONFIRM_REQUIRED: read_only_confirmed requires post_read_only_confirmed=true"
                    .to_string(),
            );
        }
    }
    if cap.action_kind == "mutation" {
        if cap.gate_operations.is_empty() {
            return Err("INVALID_CAPABILITY: mutation requires non-empty gate_operations".to_string());
        }
        if cap.readback_spec.as_ref().map(|r| r.match_fields.is_empty()).unwrap_or(true) {
            return Err("INVALID_CAPABILITY: mutation requires readback_spec with match_fields".to_string());
        }
        if cap.approval_review.is_none() {
            return Err("INVALID_CAPABILITY: mutation requires approval_review".to_string());
        }
    }
    Ok(())
}

pub fn write_object_yaml(pack_dir: &Path, obj: &BusinessObjectSpec) -> Result<PathBuf, String> {
    validate_business_object(obj)?;
    let mut stored = obj.clone();
    stored.spec_hash = compute_object_spec_hash(&stored);
    let dir = pack_dir.join("objects");
    fs::create_dir_all(&dir).map_err(|e| format!("create objects dir: {e}"))?;
    let path = dir.join(format!("{}.yaml", sanitize_domain_filename(&stored.object_id)));
    let yaml = serde_yaml::to_string(&stored).map_err(|e| format!("serialize object yaml: {e}"))?;
    fs::write(&path, yaml).map_err(|e| format!("write object yaml: {e}"))?;
    Ok(path)
}

pub fn load_object_yaml(path: &Path) -> Result<BusinessObjectSpec, String> {
    let raw = fs::read_to_string(path).map_err(|e| format!("read object yaml: {e}"))?;
    serde_yaml::from_str(&raw).map_err(|e| format!("parse object yaml: {e}"))
}

pub fn write_capability_yaml(pack_dir: &Path, cap: &CapabilityIR) -> Result<(PathBuf, CapabilityIR), String> {
    validate_capability_ir(cap)?;
    let mut stored = cap.clone();
    stored.spec_hash = compute_capability_spec_hash(&stored);
    let dir = pack_dir.join("capabilities");
    fs::create_dir_all(&dir).map_err(|e| format!("create capabilities dir: {e}"))?;
    let path = dir.join(format!("{}.yaml", sanitize_domain_filename(&stored.id)));
    let yaml = serde_yaml::to_string(&stored).map_err(|e| format!("serialize capability yaml: {e}"))?;
    fs::write(&path, yaml).map_err(|e| format!("write capability yaml: {e}"))?;
    Ok((path, stored))
}

pub fn load_capability_yaml(pack_dir: &Path, cap_id: &str) -> Result<CapabilityIR, String> {
    let path = pack_dir
        .join("capabilities")
        .join(format!("{}.yaml", sanitize_domain_filename(cap_id)));
    let raw = fs::read_to_string(&path).map_err(|e| format!("read capability yaml '{}': {e}", path.display()))?;
    serde_yaml::from_str(&raw).map_err(|e| format!("parse capability yaml '{cap_id}': {e}"))
}

/// Syncs discovered `OperationIR` entries into `connectors/<connector_id>.yaml` endpoints map.
pub fn sync_connector_operations_yaml(
    pack_dir: &Path,
    connector_id: &str,
    ops: &[OperationIR],
) -> Result<PathBuf, String> {
    let dir = pack_dir.join("connectors");
    fs::create_dir_all(&dir).map_err(|e| format!("create connectors dir: {e}"))?;
    let path = dir.join(format!("{}.yaml", sanitize_domain_filename(connector_id)));
    let mut doc: serde_json::Value = if path.is_file() {
        let raw = fs::read_to_string(&path).unwrap_or_default();
        serde_yaml::from_str(&raw).unwrap_or_else(|_| serde_json::json!({}))
    } else {
        serde_json::json!({
            "id": connector_id,
            "name": connector_id,
            "connector_kind": "http_api",
            "env": "dev",
            "base_url": "https://test.internal",
            "auth_mode": "hub_signed_header",
            "endpoints": {}
        })
    };
    let mut ep_map: BTreeMap<String, serde_json::Value> = doc
        .get("endpoints")
        .and_then(|v| v.as_object())
        .map(|m| m.iter().map(|(k, v)| (k.clone(), v.clone())).collect())
        .unwrap_or_default();
    for op in ops {
        let key = op.op_id.split_once("::").map(|(_, r)| r).unwrap_or(&op.op_id);
        ep_map.insert(
            key.to_string(),
            serde_json::json!({
                "id": key,
                "method": op.method,
                "path": op.norm_path,
                "kind": if op.mutation { "mutation" } else { "query" },
                "encoding": op.encoding,
                "success_codes": op.success_codes,
                "contract_hash": op.contract_hash,
                "evidence_tier": op.evidence_tier,
                "request_schema": op.request_schema,
                "response_schema": op.response_schema,
            }),
        );
    }
    if let Some(obj) = doc.as_object_mut() {
        obj.insert(
            "endpoints".to_string(),
            serde_json::Value::Object(ep_map.into_iter().collect()),
        );
    }
    let yaml = serde_yaml::to_string(&doc).map_err(|e| format!("serialize connector yaml: {e}"))?;
    fs::write(&path, yaml).map_err(|e| format!("write connector yaml: {e}"))?;
    Ok(path)
}
