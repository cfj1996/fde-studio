use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

pub const BIZPACK_API_VERSION: &str = "bizpack.fde.dev/v0.2";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizPackProjectSummary {
    pub id: String,
    pub name: String,
    pub pack_dir: String,
    pub version: String,
    pub current_prod_version: String,
    pub in_scope_count: usize,
    pub total_scope_count: usize,
    pub unresolved_conflicts: usize,
    pub drifted_count: usize,
    pub updated_at: String,
    #[serde(default)]
    pub created_files: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizPackManifest {
    pub api_version: String,
    pub id: String,
    pub title: String,
    pub version: String,
    pub security_epoch: u32,
    #[serde(default)]
    pub includes: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ScopeItem {
    pub id: String,
    pub menu: String,
    #[serde(default, alias = "routePath", skip_serializing_if = "Option::is_none")]
    pub path: Option<String>,
    #[serde(default = "default_in_scope")]
    pub status: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub phase: Option<u32>,
    #[serde(default, alias = "fallbackHint", skip_serializing_if = "Option::is_none")]
    pub fallback_note: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub legacy_page_path: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub object_ids: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizFieldDraft {
    pub name: String,
    #[serde(default)]
    pub title: String,
    #[serde(rename = "type", alias = "fieldType", default = "default_str_type")]
    pub field_type: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub wire: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub codec: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub r#ref: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub enum_values: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sensitivity: Option<String>,
    #[serde(default)]
    pub opaque_to_llm: bool,
    #[serde(default)]
    pub required: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizRelationDraft {
    pub name: String,
    pub to: String,
    #[serde(default = "default_one")]
    pub cardinality: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub load_request: Option<String>,
    #[serde(default)]
    pub out_of_scope: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub fallback_hint: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub legacy_page_path: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizRuleDraft {
    pub id: String,
    pub expr: String,
    pub message: String,
    #[serde(default)]
    pub evidence: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub confirmed_by: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizRequestDraft {
    pub id: String,
    pub effect: String,
    pub method: String,
    pub path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub content_type: Option<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub path_params: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub query: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub headers: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub body_fields: BTreeMap<String, String>,
    #[serde(default)]
    pub evidence: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizOperationDraft {
    pub id: String,
    pub object: String,
    pub role: String,
    #[serde(default)]
    pub aspect: String,
    pub title: String,
    #[serde(default)]
    pub when_to_use: String,
    #[serde(default)]
    pub permission_keys: Vec<String>,
    #[serde(default = "default_required")]
    pub confirm: String,
    #[serde(default = "default_direct")]
    pub commit_mode: String,
    #[serde(default)]
    pub commit_call: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub merge_group: Option<String>,
    #[serde(default)]
    pub rules: Vec<BizRuleDraft>,
    #[serde(default)]
    pub evidence: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct BizObjectValidation {
    pub structure_ok: bool,
    pub evidence_ok: bool,
    pub tested_ok: bool,
    #[serde(default)]
    pub issues: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizObjectDraft {
    pub id: String,
    #[serde(default)]
    pub scope_ref: String,
    pub title: String,
    #[serde(default = "default_id")]
    pub identity_key: String,
    #[serde(default = "default_name")]
    pub identity_display: String,
    #[serde(default)]
    pub summary_fields: Vec<String>,
    #[serde(default)]
    pub mapping_id: String,
    #[serde(default)]
    pub fields: Vec<BizFieldDraft>,
    #[serde(default)]
    pub relations: Vec<BizRelationDraft>,
    #[serde(default)]
    pub evidence: Vec<String>,
    #[serde(default)]
    pub validation: BizObjectValidation,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EvidenceItem {
    pub id: String,
    pub source_type: String,
    pub material: String,
    pub file: String,
    pub symbol: String,
    pub lines: String,
    pub content_hash: String,
    #[serde(default = "default_ok")]
    pub status: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ConflictClaim {
    pub text: String,
    pub evidence: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ConflictResolution {
    pub adopted: String,
    pub resolved_by: String,
    pub resolved_at: String,
    pub note: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ConflictRecord {
    pub id: String,
    pub subject: String,
    pub code_says: ConflictClaim,
    pub doc_says: ConflictClaim,
    pub status: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub resolution: Option<ConflictResolution>,
}

/// Safe read-only projection of local test environment settings.
/// SECURITY REDLINE: NEVER includes or exposes any raw token value.
#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct LocalEnvView {
    pub base_url: String,
    #[serde(default)]
    pub context_defaults: BTreeMap<String, String>,
    pub has_token: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub updated_at: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BizPackWorkspaceSnapshot {
    pub pack_dir: String,
    pub manifest: BizPackManifest,
    pub scopes: Vec<ScopeItem>,
    pub objects: Vec<BizObjectDraft>,
    pub requests: Vec<BizRequestDraft>,
    pub operations: Vec<BizOperationDraft>,
    pub conflicts: Vec<ConflictRecord>,
    pub evidence: Vec<EvidenceItem>,
    pub local_env: LocalEnvView,
    #[serde(default)]
    pub materials: Vec<serde_json::Value>,
    #[serde(default)]
    pub proposals: Vec<serde_json::Value>,
    #[serde(default)]
    pub ui_sections: Vec<crate::bizpack_studio::ui_codec::BizUISectionDraft>,
    #[serde(default)]
    pub ui_views: Vec<crate::bizpack_studio::ui_codec::BizUIViewDraft>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ImportDraftBundle {
    pub source_format: String,
    pub requests: Vec<BizRequestDraft>,
    pub operations: Vec<BizOperationDraft>,
    pub stripped_headers: Vec<String>,
    #[serde(default)]
    pub warnings: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct RescanEntry {
    pub evidence_id: String,
    pub file: String,
    pub symbol: String,
    pub lines: String,
    pub status: String,
    pub expected_hash: String,
    pub actual_hash: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct RescanReport {
    pub scanned_at: String,
    pub total_evidence: usize,
    pub drifted_count: usize,
    pub shifted_count: usize,
    pub missing_count: usize,
    pub unresolved_conflicts: usize,
    pub entries: Vec<RescanEntry>,
    pub affected_objects: Vec<String>,
    pub affected_operations: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct HubUploadResult {
    pub uploaded: bool,
    pub pack_id: String,
    pub version: String,
    pub hub_url: String,
    #[serde(default)]
    pub bundle_sha256: String,
    #[serde(default)]
    pub security_epoch: u32,
    #[serde(default)]
    pub uploaded_by: String,
    #[serde(default)]
    pub uploaded_at: String,
    pub message: String,
}

fn default_in_scope() -> String { "in_scope".into() }
fn default_str_type() -> String { "string".into() }
fn default_one() -> String { "one".into() }
fn default_required() -> String { "required".into() }
fn default_direct() -> String { "direct".into() }
fn default_id() -> String { "id".into() }
fn default_name() -> String { "name".into() }
fn default_ok() -> String { "ok".into() }
