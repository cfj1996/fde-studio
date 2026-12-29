//! Tauri IPC commands for Spec Kit 006 IR catalog, object ontology, and single-capability assembler (T017).

use serde::{Deserialize, Serialize};
use std::path::Path;

use crate::llm::capability_assembler::{
    assemble_capability_core, AssembleCapabilityRequest, AssembleCapabilityResponse,
};
use crate::map_db::{
    write_object_yaml, BusinessObjectSpec, BusinessObjectSummary, MapDb, OperationIR,
};

use super::har_curl::{import_traffic_core, ImportTrafficRequest, ImportTrafficResponse};

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ListOperationsRequest {
    pub pack_dir: String,
    #[serde(default)]
    pub connector_id: Option<String>,
    #[serde(default)]
    pub evidence_tier: Option<String>,
    #[serde(default)]
    pub query: Option<String>,
    #[serde(default)]
    pub unassigned_only: bool,
    #[serde(default)]
    pub offset: usize,
    #[serde(default)]
    pub limit: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ListOperationsResponse {
    pub items: Vec<OperationIR>,
    pub total: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct UpsertObjectRequest {
    pub pack_dir: String,
    pub object: BusinessObjectSpec,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct ListObjectsResponse {
    pub objects: Vec<BusinessObjectSummary>,
}

#[tauri::command]
pub fn ir_import_traffic(request: ImportTrafficRequest) -> Result<ImportTrafficResponse, String> {
    import_traffic_core(&request)
}

#[tauri::command]
pub fn ir_list_operations(request: ListOperationsRequest) -> Result<ListOperationsResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&request.pack_dir))?;
    let (items, total) = db.list_operations_ir(
        request.connector_id.as_deref(),
        request.evidence_tier.as_deref(),
        request.query.as_deref(),
        request.unassigned_only,
        request.offset,
        request.limit,
    )?;
    Ok(ListOperationsResponse { items, total })
}

#[tauri::command]
pub fn ir_upsert_object(request: UpsertObjectRequest) -> Result<BusinessObjectSpec, String> {
    let pack_dir = Path::new(&request.pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;
    let saved = db.upsert_business_object(&request.object)?;
    let _ = write_object_yaml(pack_dir, &saved)?;
    Ok(saved)
}

#[tauri::command]
pub fn ir_list_objects(pack_dir: String) -> Result<ListObjectsResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    let objects = db.list_business_objects()?;
    Ok(ListObjectsResponse { objects })
}

#[tauri::command]
pub fn ir_assemble_capability(
    request: AssembleCapabilityRequest,
) -> Result<AssembleCapabilityResponse, String> {
    assemble_capability_core(&request)
}
