use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::path::Path;

use super::runner::JobControl;

pub const INGESTION_PROGRESS_EVENT: &str = "studio://ingestion-progress";

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceRecord {
    pub source_id: String,
    pub kind: String,
    pub name: String,
    pub locator: String,
    pub digest: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub base_revision: Option<i64>,
    pub status: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error_message: Option<String>,
    pub fact_count: usize,
    pub last_synced_at: String,
    #[serde(default = "default_auto_role")]
    pub role: String,
    #[serde(default = "default_auto_role")]
    pub effective_role: String,
}

fn default_auto_role() -> String {
    "auto".to_string()
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceFactView {
    pub fact_id: String,
    pub source_id: String,
    pub fact_type: String,
    pub title: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub anchor: Option<String>,
    pub digest: String,
    pub payload_json: serde_json::Value,
    pub mapped_count: usize,
    pub ignored: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ExtractedFact {
    pub fact_id: String,
    pub fact_type: String,
    pub title: String,
    pub anchor: Option<String>,
    pub digest: String,
    pub payload_json: serde_json::Value,
    pub domain_hint: String,
    pub body_for_fts: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct IngestionProgressPayload {
    pub job_id: String,
    pub source_id: String,
    pub status: String,
    pub processed: usize,
    pub total: usize,
    pub current_item: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceAddAndIndexResponse {
    pub source: SourceRecord,
    pub job_id: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceControlJobResponse {
    pub job_id: String,
    pub status: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceListUnmappedFactsResponse {
    pub items: Vec<SourceFactView>,
    pub total: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourcePickLocalPathsResponse {
    pub paths: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LocalPathInspection {
    pub path: String,
    pub name: String,
    pub is_dir: bool,
    pub detected_kind: String,
    pub summary: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceInspectLocalPathsResponse {
    pub items: Vec<LocalPathInspection>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct McpProbeRequest {
    pub transport: String,
    #[serde(default)]
    pub endpoint: Option<String>,
    #[serde(default)]
    pub command: Option<String>,
    #[serde(default)]
    pub args: Vec<String>,
    #[serde(default)]
    pub headers: HashMap<String, String>,
    #[serde(default)]
    pub bearer_token: Option<String>,
    #[serde(default)]
    pub env: HashMap<String, String>,
    #[serde(default)]
    pub timeout_secs: Option<u64>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct McpProbeToolSummary {
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct McpProbeResult {
    pub ok: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub server_name: Option<String>,
    pub tools_count: usize,
    pub resources_count: usize,
    pub tools: Vec<McpProbeToolSummary>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceRemoveResponse {
    pub removed: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceListResponse {
    pub sources: Vec<SourceRecord>,
}

pub struct ExtractionContext<'a> {
    pub pack_dir: &'a Path,
    pub source_id: &'a str,
    pub name: &'a str,
    pub raw_locator: &'a str,
    pub options: &'a serde_json::Value,
}

pub trait SourceExtractor: Send + Sync {
    fn kind(&self) -> &'static str;
    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String>;
}
