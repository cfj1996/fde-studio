use std::path::Path;

use super::resolve::{proposals_list_core, proposals_resolve_core};
use super::three_way::map_generate_or_diff_core;
use super::types::{
    MapGenerateOrDiffResponse, ProposalDecision, ProposalsListResponse, ProposalsResolveResponse,
};

#[tauri::command]
pub fn map_generate_or_diff(
    pack_dir: String,
    source_ids: Option<Vec<String>>,
    mode: String,
    ai_mode: String,
) -> Result<MapGenerateOrDiffResponse, String> {
    map_generate_or_diff_core(
        Path::new(&pack_dir),
        source_ids.as_deref(),
        &mode,
        &ai_mode,
    )
}

#[tauri::command]
pub fn proposals_list(
    pack_dir: String,
    domain_id: Option<String>,
    kind: Option<String>,
    status: Option<String>,
    page: usize,
    page_size: usize,
) -> Result<ProposalsListResponse, String> {
    proposals_list_core(
        Path::new(&pack_dir),
        domain_id.as_deref(),
        kind.as_deref(),
        status.as_deref(),
        page,
        page_size,
    )
}

#[tauri::command]
pub fn proposals_resolve(
    pack_dir: String,
    decisions: Vec<ProposalDecision>,
) -> Result<ProposalsResolveResponse, String> {
    proposals_resolve_core(Path::new(&pack_dir), &decisions)
}
