//! Spec 008 Enrollment Agent, Cold Catalog Search, Staging Auth, and Git SSOT DTOs.
//! All IPC payloads use camelCase JSON 1:1 aligned with `studio/src/ipc/bridge/irClient.ts`.

use serde::{Deserialize, Serialize};
use std::collections::HashMap;

use crate::llm::LlmConnectionConfig;
use crate::map_db::ObjectLink;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CatalogSearchUnitsRequest {
    pub pack_dir: String,
    #[serde(default)]
    pub query: Option<String>,
    #[serde(default)]
    pub facet: Option<String>,
    #[serde(default)]
    pub include_unresolved: bool,
    #[serde(default)]
    pub limit: usize,
    #[serde(default)]
    pub offset: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ColdCatalogSummary {
    pub code_repo_count: usize,
    pub openapi_count: usize,
    pub traffic_count: usize,
    pub candidate_unit_count: usize,
    pub total_ops_count: usize,
    pub enrolled_module_count: usize,
    pub unresolved_count: usize,
    pub failed_files_count: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ColdCatalogFacetCounts {
    pub route: usize,
    pub directory: usize,
    pub openapi_tag: usize,
    pub traffic_prefix: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ColdCatalogUnitView {
    pub unit_id: String,
    pub title: String,
    pub slug: String,
    pub facet: String,
    pub source_kinds: Vec<String>,
    pub source_globs: Vec<String>,
    pub op_count: usize,
    pub primary_op_count: usize,
    pub shared_op_count: usize,
    pub external_op_count: usize,
    pub enrolled: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub enrolled_module_id: Option<String>,
    pub sample_paths: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct UnresolvedCallSiteView {
    pub site_id: String,
    pub source_id: String,
    pub file_path: String,
    pub line: usize,
    pub raw_url: String,
    pub method: String,
    pub style: String,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FailedFileView {
    pub source_id: String,
    pub file_path: String,
    pub ext: String,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CatalogSearchUnitsResponse {
    pub summary: ColdCatalogSummary,
    pub facets: ColdCatalogFacetCounts,
    pub items: Vec<ColdCatalogUnitView>,
    pub total: usize,
    pub unresolved_call_sites: Vec<UnresolvedCallSiteView>,
    pub failed_files: Vec<FailedFileView>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct StartEnrollmentProposalRequest {
    pub pack_dir: String,
    pub mode: String,
    #[serde(default)]
    pub seed_unit_ids: Vec<String>,
    #[serde(default)]
    pub target_module_id: Option<String>,
    #[serde(default)]
    pub prompt: Option<String>,
    #[serde(default)]
    pub llm: Option<LlmConnectionConfig>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentToolTraceItem {
    pub step: usize,
    pub tool_name: String,
    pub args_summary: String,
    pub result_summary: String,
    pub duration_ms: u64,
    #[serde(default)]
    pub evidence_refs: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EscalationReasonView {
    pub code: String,
    pub message: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub op_id: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ParamWiringView {
    pub target_param: String,
    pub source_expr: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposedPipelineStep {
    pub step_id: String,
    pub op_id: String,
    pub connector_id: String,
    pub method: String,
    pub norm_path: String,
    pub role: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parallel_group: Option<String>,
    #[serde(default)]
    pub depends_on: Vec<String>,
    pub required: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub fallback_value: Option<serde_json::Value>,
    #[serde(default)]
    pub param_wiring: Vec<ParamWiringView>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub for_each_field: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub max_batch_size: Option<usize>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PermissionUnionView {
    pub r#match: String,
    pub keys: Vec<String>,
    pub connectors: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct InputFieldMappingView {
    pub field: String,
    pub target: String,
    pub encoding: String,
    pub required: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub evidence_anchor: Option<String>,
    #[serde(default)]
    pub locked: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct OutputFieldMappingView {
    pub source_field: String,
    pub target_field: String,
    pub label: String,
    pub visibility: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub transform_kind: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub transform_label: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub enum_map: Option<HashMap<String, String>>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub unit_scale: Option<f64>,
    pub reversible: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub evidence_anchor: Option<String>,
    #[serde(default)]
    pub locked: bool,
}

fn default_included_true() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposedCapabilityDraft {
    pub capability_id: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
    pub action_kind: String,
    pub execution_mode: String,
    #[serde(default)]
    pub escalation_reasons: Vec<EscalationReasonView>,
    pub side_effect_class: String,
    pub requires_post_read_only_confirm: bool,
    pub post_read_only_confirmed: bool,
    #[serde(default)]
    pub approval_required: bool,
    #[serde(default = "default_included_true")]
    pub included: bool,
    #[serde(default)]
    pub already_enrolled: bool,
    pub pipeline_steps: Vec<ProposedPipelineStep>,
    pub permission_union: PermissionUnionView,
    pub input_mappings: Vec<InputFieldMappingView>,
    pub output_mappings: Vec<OutputFieldMappingView>,
    pub pruned_field_count: usize,
    #[serde(default)]
    pub write_blockers: Vec<String>,
    #[serde(default)]
    pub locked_fields: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ModuleSplitSuggestion {
    pub suggested_module_id: String,
    pub title: String,
    pub reason: String,
    pub op_ids: Vec<String>,
    pub accepted: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DependencyRefView {
    pub op_id: String,
    pub connector_id: String,
    pub method: String,
    pub norm_path: String,
    pub ownership: String,
    pub target_module_id: String,
    pub fan_in_modules: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EnrollmentProposal {
    pub proposal_id: String,
    pub mode: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub target_module_id: Option<String>,
    pub module_id: String,
    pub module_title: String,
    pub module_slug: String,
    pub object_id: String,
    pub primary_key: String,
    pub source_kinds: Vec<String>,
    pub module_scope_globs: Vec<String>,
    #[serde(default)]
    pub split_suggestions: Vec<ModuleSplitSuggestion>,
    pub capabilities: Vec<ProposedCapabilityDraft>,
    #[serde(default)]
    pub shared_dependencies: Vec<DependencyRefView>,
    #[serde(default)]
    pub external_dependencies: Vec<DependencyRefView>,
    #[serde(default)]
    pub object_links: Vec<ObjectLink>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposalPatchItem {
    pub patch_id: String,
    pub op: String,
    pub path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub value: Option<serde_json::Value>,
    pub summary: String,
    #[serde(default)]
    pub touches_locked_field: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EnrollmentProposalEnvelope {
    pub proposal_id: String,
    pub job_id: String,
    pub revision: usize,
    pub can_undo: bool,
    pub cached: bool,
    pub tokens_used: usize,
    pub tool_trace: Vec<AgentToolTraceItem>,
    #[serde(default)]
    pub pending_patches: Vec<ProposalPatchItem>,
    pub proposal: EnrollmentProposal,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FieldLockUpdate {
    pub capability_id: String,
    pub field_path: String,
    pub locked: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PostReadOnlyConfirmation {
    pub capability_id: String,
    pub confirmed: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SplitDecision {
    pub suggested_module_id: String,
    pub accepted: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct IncludeDecision {
    pub capability_id: String,
    pub included: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SideEffectDecision {
    pub capability_id: String,
    pub side_effect_class: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PatchEnrollmentProposalRequest {
    pub pack_dir: String,
    pub proposal_id: String,
    pub action: String,
    #[serde(default)]
    pub prompt: Option<String>,
    #[serde(default)]
    pub patches: Vec<ProposalPatchItem>,
    #[serde(default)]
    pub lock_field: Option<FieldLockUpdate>,
    #[serde(default)]
    pub post_confirmations: Vec<PostReadOnlyConfirmation>,
    #[serde(default)]
    pub split_decisions: Vec<SplitDecision>,
    #[serde(default)]
    pub include_decisions: Vec<IncludeDecision>,
    #[serde(default)]
    pub side_effect_decisions: Vec<SideEffectDecision>,
    #[serde(default)]
    pub llm: Option<LlmConnectionConfig>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CancelEnrollmentJobResponse {
    pub job_id: String,
    pub cancelled: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AcceptEnrollmentProposalRequest {
    pub pack_dir: String,
    pub proposal_id: String,
    #[serde(default)]
    pub post_read_only_confirmations: Vec<PostReadOnlyConfirmation>,
    #[serde(default)]
    pub accepted_split_module_ids: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AcceptEnrollmentProposalResponse {
    pub module_id: String,
    pub module_yaml_path: String,
    pub written_capabilities: Vec<String>,
    pub written_connectors: Vec<String>,
    pub written_objects: Vec<String>,
    pub workspace_json_updated: bool,
    pub receipts_lock_path: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EnrolledCapabilitySummary {
    pub capability_id: String,
    pub name: String,
    pub action_kind: String,
    pub execution_mode: String,
    pub evidence_tier: String,
    pub side_effect_class: String,
    pub drift_status: String,
    pub locked_fields: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EnrolledModuleView {
    pub module_id: String,
    pub title: String,
    pub slug: String,
    pub object_id: String,
    pub status_light: String,
    pub drift_status: String,
    pub drift_count: usize,
    pub source_globs: Vec<String>,
    pub connectors: Vec<String>,
    pub capabilities: Vec<EnrolledCapabilitySummary>,
    pub object_links: Vec<ObjectLink>,
    pub shared_dependencies: Vec<DependencyRefView>,
    pub external_dependencies: Vec<DependencyRefView>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EnrolledModulesResponse {
    pub modules: Vec<EnrolledModuleView>,
    pub cold_catalog_count: usize,
    pub unresolved_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct StagingAuthProfile {
    pub env: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub actor: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub role: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub tenant_id: Option<String>,
    #[serde(default)]
    pub allowed_test_hosts: Vec<String>,
    #[serde(default)]
    pub connector_urls: HashMap<String, String>,
    #[serde(default)]
    pub connector_headers: HashMap<String, HashMap<String, String>>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CapabilityYamlDocument {
    pub capability_id: String,
    pub yaml_path: String,
    pub yaml_text: String,
    pub spec_hash: String,
    pub parsed: serde_json::Value,
    pub locked_fields: Vec<String>,
    pub side_effect_class: String,
    pub post_read_only_confirmed: bool,
    pub escalation_reasons: Vec<EscalationReasonView>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct HydrateHotIndexResponse {
    pub modules_loaded: usize,
    pub objects_loaded: usize,
    pub operations_loaded: usize,
    pub capabilities_loaded: usize,
    pub receipts_loaded: usize,
}
