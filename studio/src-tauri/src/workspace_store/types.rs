use serde::{Deserialize, Serialize};

pub const REQUIRED_STUDIO_GITIGNORE_ENTRIES: [&str; 5] = [
    ".fde-local.json",
    ".fde/index.sqlite*",
    ".fde/remote-repos/",
    "widgets/*/dist",
    "*.secret*",
];

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProjectCardSummary {
    pub project_id: String,
    pub tenant_id: String,
    pub name: String,
    pub namespace: String,
    pub pack_dir: String,
    pub source_count: usize,
    pub lit_count: usize,
    pub total_count: usize,
    pub pending_proposal_count: usize,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub latest_release_version: Option<String>,
    pub updated_at: String,
    #[serde(default)]
    pub read_only: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ViewportState {
    pub x: f64,
    pub y: f64,
    pub zoom: f64,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceListProjectsResponse {
    pub projects: Vec<ProjectCardSummary>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceCreateProjectResponse {
    pub project: ProjectCardSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceOpenProjectResponse {
    pub project: ProjectCardSummary,
    pub viewport: ViewportState,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceRenameProjectResponse {
    pub project: ProjectCardSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceRemoveProjectResponse {
    pub removed: bool,
    pub project_id: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LogicalSourceMeta {
    pub source_id: String,
    pub kind: String,
    pub name: String,
    pub locator: String,
    pub digest: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub base_revision: Option<i64>,
    pub last_synced_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceMetadata {
    pub schema_version: u32,
    pub project_id: String,
    pub tenant_id: String,
    pub name: String,
    pub namespace: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub description: Option<String>,
    #[serde(default)]
    pub sources: Vec<LogicalSourceMeta>,
    pub created_at: String,
    pub updated_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReleaseRecord {
    pub version: String,
    pub released_at: String,
    pub release_notes: String,
    pub capability_ids: Vec<String>,
    pub sources_digest: String,
    #[serde(rename = "sha256", alias = "archiveSha256")]
    pub archive_sha256: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub archive_path: Option<String>,
    #[serde(default, rename = "globalKBRefs")]
    pub global_kb_refs: Vec<crate::subset_packager::GlobalKBRef>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub_submission_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub_status: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub hub_review_url: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DraftCommitRecord {
    pub snapshot_id: String,
    pub commit_hash: String,
    pub short_hash: String,
    pub message: String,
    pub author: String,
    #[serde(rename = "createdAt", alias = "committedAt")]
    pub created_at: String,
    #[serde(default)]
    pub changed_files: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReleaseHistoryResponse {
    pub releases: Vec<ReleaseRecord>,
    pub drafts: Vec<DraftCommitRecord>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReleaseCheckoutForkResponse {
    pub project: ProjectCardSummary,
    pub read_only: bool,
    pub viewport: ViewportState,
}
