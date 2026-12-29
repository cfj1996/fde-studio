//! Tauri IPC commands for live verification and 7-gate preflight (Spec Kit 006 · T029).

use std::path::Path;

use crate::subset_packager::{preflight_seven_gates_core, PreflightSevenGatesResponse};

use super::runner::{live_verify_capability_core, LiveVerifyRequest, LiveVerifyResponse};

#[tauri::command]
pub async fn ir_live_verify_capability(
    request: LiveVerifyRequest,
) -> Result<LiveVerifyResponse, String> {
    tauri::async_runtime::spawn_blocking(move || live_verify_capability_core(&request))
        .await
        .map_err(|e| format!("ir_live_verify_capability join error: {e}"))?
}

#[tauri::command]
pub async fn packager_preflight_seven_gates(
    pack_dir: String,
    version: String,
    capability_ids: Vec<String>,
) -> Result<PreflightSevenGatesResponse, String> {
    tauri::async_runtime::spawn_blocking(move || {
        preflight_seven_gates_core(Path::new(&pack_dir), &version, &capability_ids)
    })
    .await
    .map_err(|e| format!("packager_preflight_seven_gates join error: {e}"))?
}
