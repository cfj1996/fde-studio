use std::path::Path;

use crate::code_graph::{get_node_call_chain_core, NodeCallChainResponse};
use crate::map_db::MapNodeView;

use super::apply_plan::{apply_map_plan_preview_core, create_manual_node_core};
use super::map_planner::plan_map_with_ai_core;
use super::types::{ApplyPlanResult, MapPlanPreview, MapPlanRequest};

#[tauri::command]
pub async fn map_plan_with_ai(request: MapPlanRequest) -> Result<MapPlanPreview, String> {
    tauri::async_runtime::spawn_blocking(move || plan_map_with_ai_core(&request))
        .await
        .map_err(|e| format!("map_plan_with_ai join error: {e}"))?
}

#[tauri::command]
pub fn map_apply_plan_preview(
    pack_dir: String,
    preview: MapPlanPreview,
) -> Result<ApplyPlanResult, String> {
    apply_map_plan_preview_core(Path::new(&pack_dir), &preview)
}

#[tauri::command]
pub fn code_graph_get_call_chain(
    pack_dir: String,
    node_id: String,
    max_hops: Option<usize>,
) -> Result<NodeCallChainResponse, String> {
    get_node_call_chain_core(Path::new(&pack_dir), &node_id, max_hops.unwrap_or(3))
}

#[tauri::command]
pub fn map_create_manual_node(
    pack_dir: String,
    title: String,
    domain_slug: Option<String>,
) -> Result<MapNodeView, String> {
    create_manual_node_core(Path::new(&pack_dir), &title, domain_slug.as_deref())
}
