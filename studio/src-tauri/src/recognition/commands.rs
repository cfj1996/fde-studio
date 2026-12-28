use std::path::PathBuf;

use super::feature_detail::{
    get_feature_detail_core, update_feature_permission_key_core, FeatureDetail,
    PermissionKeyUpdateResult,
};
use super::operation_light::{operation_set_light_core, OperationLightResult};
use super::overrides::{
    load_recognition_settings, save_recognition_settings, RecognitionSettings,
};
use super::pipeline::{apply_recognition_core, preview_recognition_core, rebuild_map_core};
use super::preview_dto::{MapRebuildResult, RecognitionPreview, RecognitionPreviewRequest};
use super::projection::RecognitionApplyResult;

#[tauri::command]
pub async fn recognition_preview(
    request: RecognitionPreviewRequest,
) -> Result<RecognitionPreview, String> {
    tauri::async_runtime::spawn_blocking(move || preview_recognition_core(&request))
        .await
        .map_err(|e| format!("recognition_preview task join error: {e}"))?
}

#[tauri::command]
pub async fn recognition_apply(
    pack_dir: String,
    preview_id: String,
) -> Result<RecognitionApplyResult, String> {
    tauri::async_runtime::spawn_blocking(move || {
        apply_recognition_core(&PathBuf::from(&pack_dir), &preview_id)
    })
    .await
    .map_err(|e| format!("recognition_apply task join error: {e}"))?
}

#[tauri::command]
pub async fn map_rebuild(pack_dir: String) -> Result<MapRebuildResult, String> {
    tauri::async_runtime::spawn_blocking(move || rebuild_map_core(&PathBuf::from(&pack_dir)))
        .await
        .map_err(|e| format!("map_rebuild task join error: {e}"))?
}

#[tauri::command]
pub fn feature_get_detail(pack_dir: String, node_id: String) -> Result<FeatureDetail, String> {
    get_feature_detail_core(&PathBuf::from(&pack_dir), &node_id)
}

#[tauri::command]
pub fn feature_update_permission_key(
    pack_dir: String,
    node_id: String,
    permission_key: String,
) -> Result<PermissionKeyUpdateResult, String> {
    update_feature_permission_key_core(&PathBuf::from(&pack_dir), &node_id, &permission_key)
}

#[tauri::command]
pub fn operation_set_light(
    pack_dir: String,
    node_id: String,
    op_key: String,
    lit: bool,
) -> Result<OperationLightResult, String> {
    operation_set_light_core(&PathBuf::from(&pack_dir), &node_id, &op_key, lit)
}

#[tauri::command]
pub fn recognition_settings_get(pack_dir: String) -> Result<RecognitionSettings, String> {
    Ok(load_recognition_settings(&PathBuf::from(&pack_dir)))
}

#[tauri::command]
pub fn recognition_settings_set(
    pack_dir: String,
    settings: RecognitionSettings,
) -> Result<RecognitionSettings, String> {
    save_recognition_settings(&PathBuf::from(&pack_dir), &settings)?;
    Ok(settings)
}
