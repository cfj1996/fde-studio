use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FileInventoryEntry {
    pub source_id: String,
    pub file_path: String,
    pub ext: String,
    pub language: String,
    pub extractor: String,
    pub status: String,
    pub reason: String,
    pub decided_by: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FileImport {
    pub source_id: String,
    pub from_file: String,
    pub specifier: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub to_file: Option<String>,
    pub imported_names: Vec<String>,
    pub kind: String,
    pub line: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CallSite {
    pub site_id: String,
    pub source_id: String,
    pub file_path: String,
    pub line: usize,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub enclosing_symbol_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub raw_method: Option<String>,
    pub method: String,
    pub raw_url: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub norm_path: Option<String>,
    pub style: String,
    pub confidence: String,
    #[serde(default)]
    pub param_keys: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub client_hint: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RouteDef {
    pub path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub title: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub component_specifier: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub component_file: Option<String>,
    pub router_file: String,
    pub line: usize,
    #[serde(default)]
    pub hidden: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub redirect: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent_title: Option<String>,
    #[serde(default)]
    pub heuristic: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BsgNode {
    pub key: String,
    pub kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub parent_key: Option<String>,
    pub title: String,
    pub title_source: String,
    pub confidence: f64,
    pub source_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub permission_key: Option<String>,
    #[serde(default)]
    pub evidence_json: serde_json::Value,
    pub updated_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BsgEdge {
    pub from_key: String,
    pub to_key: String,
    pub kind: String,
    pub confidence: f64,
    #[serde(default)]
    pub evidence_json: serde_json::Value,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FeatureOperation {
    pub feature_key: String,
    pub op_key: String,
    pub relation: String,
    pub call_count: usize,
    pub import_distance: usize,
    pub light_state: String,
    pub contract_status: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub contract_fact_id: Option<String>,
    #[serde(default)]
    pub param_skeleton: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct NodeKnowledgeLink {
    pub node_key: String,
    pub fact_id: String,
    pub score: f64,
    pub method: String,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct FileReportMetrics {
    pub parsed: usize,
    pub text_fallback: usize,
    pub excluded: usize,
    pub failed: usize,
    pub unparsed_by_ext: BTreeMap<String, usize>,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct CallSiteReportMetrics {
    pub total: usize,
    pub unique_operations: usize,
    pub dynamic: usize,
    pub method_unknown: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RouteReportMetrics {
    pub total: usize,
    pub features: usize,
    pub subpages: usize,
    pub title_from_route: usize,
    pub duplicate_conflicts: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BindingReportMetrics {
    pub owned_operations: usize,
    pub unassigned_operations: usize,
    pub binding_rate: f64,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct NamingReportMetrics {
    pub duplicate_title_rate: f64,
    pub verb_only_titles: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ContractReportMetrics {
    pub confirmed: usize,
    pub draft: usize,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct EntryReportMetrics {
    pub entry_files: Vec<String>,
    pub router_files: Vec<String>,
    pub fallback_heuristic: bool,
}

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RecognitionReport {
    pub files: FileReportMetrics,
    pub call_sites: CallSiteReportMetrics,
    pub routes: RouteReportMetrics,
    pub binding: BindingReportMetrics,
    pub naming: NamingReportMetrics,
    pub contracts: ContractReportMetrics,
    pub entry: EntryReportMetrics,
}
