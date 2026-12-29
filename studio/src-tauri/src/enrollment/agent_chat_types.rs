//! Shared camelCase DTOs for `agent_chat_turn` (Spec 008 Agent-First Studio).

use serde::{Deserialize, Serialize};

use crate::diff_engine::IncrementalInvalidationResponse;
use crate::live_verify::LiveVerifyResponse;
use crate::llm::LlmConnectionConfig;
use crate::subset_packager::PreflightSevenGatesResponse;

use super::types::{AgentToolTraceItem, EnrollmentProposalEnvelope};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentChatRequest {
    pub pack_dir: String,
    pub message: String,
    #[serde(default)]
    pub active_proposal_id: Option<String>,
    #[serde(default)]
    pub active_module_id: Option<String>,
    #[serde(default)]
    pub llm: Option<LlmConnectionConfig>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentChatResponse {
    pub reply: String,
    pub intent: String,
    pub tool_trace: Vec<AgentToolTraceItem>,
    pub card: AgentActionCard,
    pub suggested_prompts: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PolicyDiffChange {
    pub field: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub before: Option<String>,
    pub after: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentPolicyDiffPayload {
    pub capability_id: String,
    pub yaml_path: String,
    pub summary: String,
    pub changes: Vec<PolicyDiffChange>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentLiveVerifyPayload {
    pub capability_id: String,
    pub capability_name: String,
    pub response: LiveVerifyResponse,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentStagingAuthPromptPayload {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub capability_id: Option<String>,
    pub connector_ids: Vec<String>,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentReleaseReadinessPayload {
    pub version: String,
    pub capability_ids: Vec<String>,
    pub preflight: PreflightSevenGatesResponse,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AgentActionCard {
    pub kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proposal_envelope: Option<EnrollmentProposalEnvelope>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub policy_diff: Option<AgentPolicyDiffPayload>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub live_verify: Option<AgentLiveVerifyPayload>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub staging_auth_prompt: Option<AgentStagingAuthPromptPayload>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub drift: Option<IncrementalInvalidationResponse>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub release: Option<AgentReleaseReadinessPayload>,
}

pub(crate) fn empty_card() -> AgentActionCard {
    AgentActionCard {
        kind: "none".into(),
        proposal_envelope: None,
        policy_diff: None,
        live_verify: None,
        staging_auth_prompt: None,
        drift: None,
        release: None,
    }
}
