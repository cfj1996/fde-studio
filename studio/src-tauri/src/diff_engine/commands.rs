use std::path::PathBuf;

use crate::map_db::MapNodeView;

use super::init::map_add_fact_to_map_core;
use super::resolve::{proposals_list_core, proposals_resolve_core};
use super::three_way::map_generate_or_diff_core;
use super::types::{
    MapGenerateOrDiffResponse, ProposalDecision, ProposalsListResponse, ProposalsResolveResponse,
};

#[tauri::command]
pub async fn map_generate_or_diff(
    pack_dir: String,
    source_ids: Option<Vec<String>>,
    mode: String,
    ai_mode: String,
) -> Result<MapGenerateOrDiffResponse, String> {
    tauri::async_runtime::spawn_blocking(move || {
        map_generate_or_diff_core(
            &PathBuf::from(&pack_dir),
            source_ids.as_deref(),
            &mode,
            &ai_mode,
        )
    })
    .await
    .map_err(|e| format!("map_generate_or_diff task join error: {e}"))?
}

#[tauri::command]
pub async fn map_add_fact_to_map(
    pack_dir: String,
    fact_id: String,
) -> Result<MapNodeView, String> {
    tauri::async_runtime::spawn_blocking(move || {
        map_add_fact_to_map_core(&PathBuf::from(&pack_dir), &fact_id)
    })
    .await
    .map_err(|e| format!("map_add_fact_to_map task join error: {e}"))?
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
        &PathBuf::from(&pack_dir),
        domain_id.as_deref(),
        kind.as_deref(),
        status.as_deref(),
        page,
        page_size,
    )
}

#[tauri::command]
pub async fn proposals_resolve(
    pack_dir: String,
    decisions: Vec<ProposalDecision>,
) -> Result<ProposalsResolveResponse, String> {
    tauri::async_runtime::spawn_blocking(move || {
        proposals_resolve_core(&PathBuf::from(&pack_dir), &decisions)
    })
    .await
    .map_err(|e| format!("proposals_resolve task join error: {e}"))?
}

#[tauri::command]
pub async fn ir_run_incremental_invalidation(
    request: super::invalidation::IncrementalInvalidationRequest,
) -> Result<super::invalidation::IncrementalInvalidationResponse, String> {
    tauri::async_runtime::spawn_blocking(move || {
        super::invalidation::run_incremental_invalidation_core(&request)
    })
    .await
    .map_err(|e| format!("ir_run_incremental_invalidation task join error: {e}"))?
}
