use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::path::PathBuf;

use crate::hub_client::HubSubmissionResult;
use crate::workspace_store::ReleaseRecord;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct GlobalKBRef {
    pub doc_id: String,
    pub base_revision: i64,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub override_policy: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub linked_capabilities: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct StrippedDanglingEdge {
    pub from: String,
    pub to: String,
    pub reason: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReleaseClosurePreview {
    pub included_capabilities: Vec<String>,
    pub included_connectors: Vec<String>,
    pub included_surfaces: Vec<String>,
    pub included_pack_docs: Vec<String>,
    #[serde(rename = "includedGlobalKBRefs")]
    pub included_global_kb_refs: Vec<GlobalKBRef>,
    pub stripped_dangling_edges: Vec<StrippedDanglingEdge>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub expanded_from: BTreeMap<String, Vec<String>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub peer_dependencies: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct PackageCheck {
    pub name: String,
    pub passed: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub message: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub details: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct PackageReport {
    pub ok: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub archive_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sha256: Option<String>,
    pub files_count: usize,
    pub checks: Vec<PackageCheck>,
    pub errors: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReleasePackageResponse {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub release: Option<ReleaseRecord>,
    pub package_report: PackageReport,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub_submission: Option<HubSubmissionResult>,
}

pub(crate) struct LoadedPackAssets {
    pub pack_yaml: serde_json::Value,
    pub capabilities: BTreeMap<String, serde_json::Value>,
    pub connectors: BTreeMap<String, serde_json::Value>,
    pub surfaces: BTreeMap<String, serde_json::Value>,
    pub pack_doc_files: BTreeMap<String, PathBuf>,
    pub global_kb_refs: Vec<GlobalKBRef>,
}
