use std::path::Path;

use super::mutate::map_mutate_node_core;
use super::schema::MapDb;
use super::types::{
    MapMutateNodeResponse, MapNodeView, MapSearchFtsResponse, MapViewportResponse, NodePatch,
    ViewportBounds,
};

#[tauri::command]
pub fn map_get_node(pack_dir: String, node_id: String) -> Result<Option<MapNodeView>, String> {
    let db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.get_node_view(&node_id)
}

#[tauri::command]
pub fn map_query_viewport(
    pack_dir: String,
    bounds: ViewportBounds,
    zoom: f64,
    state_filter: Option<Vec<String>>,
    domain_id: Option<String>,
    max_nodes: Option<usize>,
) -> Result<MapViewportResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.query_viewport(
        bounds,
        zoom,
        state_filter.as_deref(),
        domain_id.as_deref(),
        max_nodes,
    )
}

#[tauri::command]
pub fn map_search_fts(
    pack_dir: String,
    query: String,
    entity_types: Option<Vec<String>>,
    limit: Option<usize>,
) -> Result<MapSearchFtsResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.search_fts(&query, entity_types.as_deref(), limit)
}

#[tauri::command]
pub fn map_mutate_node(
    pack_dir: String,
    node_id: String,
    patch: NodePatch,
    lock_fields: Option<Vec<String>>,
    mark_reviewed: Option<bool>,
) -> Result<MapMutateNodeResponse, String> {
    map_mutate_node_core(
        Path::new(&pack_dir),
        &node_id,
        &patch,
        &lock_fields.unwrap_or_default(),
        mark_reviewed,
    )
}
