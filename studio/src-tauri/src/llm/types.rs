use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LlmConnectionConfig {
    /// "hub_gateway" | "openai_compatible" | "ollama_local" | "deterministic_only"
    pub mode: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub access_token: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub base_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub api_key: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub model: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ollama_url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ollama_model: Option<String>,
    /// Normalized platform thinking tier: "low" | "medium" | "high"
    #[serde(default = "default_thinking_level")]
    pub thinking_level: String,
}

fn default_thinking_level() -> String {
    "medium".to_string()
}

impl Default for LlmConnectionConfig {
    fn default() -> Self {
        Self {
            mode: "deterministic_only".to_string(),
            hub_url: None,
            access_token: None,
            base_url: None,
            api_key: None,
            model: None,
            ollama_url: Some("http://127.0.0.1:11434".to_string()),
            ollama_model: Some("qwen2.5-coder:7b".to_string()),
            thinking_level: "medium".to_string(),
        }
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapPlanRequest {
    pub pack_dir: String,
    #[serde(default)]
    pub source_ids: Option<Vec<String>>,
    #[serde(default)]
    pub user_intent: String,
    #[serde(default)]
    pub llm: LlmConnectionConfig,
    #[serde(default = "default_verify_edges")]
    pub verify_low_confidence_edges: bool,
}

fn default_verify_edges() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PlannedDomainSummary {
    pub domain_id: String,
    pub title: String,
    pub capability_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PlannedCapabilityDraft {
    pub node_id: String,
    pub domain_id: String,
    #[serde(default)]
    pub domain_title: Option<String>,
    pub module_id: String,
    #[serde(default)]
    pub module_title: Option<String>,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub subtitle: Option<String>,
    pub fact_ids: Vec<String>,
    pub role: String, // "query" | "save" | "rule"
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub readback_fact_id: Option<String>,
    #[serde(default)]
    pub guardrail_hints: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PlannedEdgeDraft {
    pub from_node_id: String,
    pub to_node_id: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub reason: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapPlanPreview {
    pub mode_used: String,
    pub thinking_level: String,
    pub user_intent: String,
    pub matched_facts_count: usize,
    pub graph_symbols_count: usize,
    pub aligned_routes_count: usize,
    pub verified_edges_count: usize,
    pub rejected_edges_count: usize,
    pub is_existing_map: bool,
    pub domains: Vec<PlannedDomainSummary>,
    pub capabilities: Vec<PlannedCapabilityDraft>,
    pub edges: Vec<PlannedEdgeDraft>,
    #[serde(default)]
    pub warnings: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ApplyPlanResult {
    pub created_nodes: usize,
    pub created_edges: usize,
    pub proposals_created: usize,
    pub applied_mode: String,
}
