//! Spec 008 Sandboxed Enrollment AI Agent, Cold Catalog Search, Staging Auth, and Git SSOT module.

pub mod agent_chat;
pub mod agent_chat_actions;
pub mod agent_chat_revise;
pub mod agent_chat_types;
pub mod catalog_query;
pub mod hydrate;
pub mod patch;
pub mod planner;
pub mod selection;
pub mod ssot;
pub mod staging_auth;
pub mod synthesizer;
pub mod tools;
pub mod types;

#[cfg(test)]
mod tests;

pub use agent_chat::*;
pub use agent_chat_types::*;
pub use catalog_query::*;
pub use hydrate::*;
pub use patch::*;
pub use planner::*;
pub use ssot::*;
pub use staging_auth::*;
pub use tools::*;
pub use types::*;

use std::path::Path;

#[tauri::command]
pub async fn catalog_search_units(
    request: CatalogSearchUnitsRequest,
) -> Result<CatalogSearchUnitsResponse, String> {
    tauri::async_runtime::spawn_blocking(move || catalog_search_units_core(&request))
        .await
        .map_err(|e| format!("catalog_search_units join error: {e}"))?
}

#[tauri::command]
pub async fn enrollment_start_proposal(
    request: StartEnrollmentProposalRequest,
) -> Result<EnrollmentProposalEnvelope, String> {
    tauri::async_runtime::spawn_blocking(move || start_enrollment_proposal_core(&request))
        .await
        .map_err(|e| format!("enrollment_start_proposal join error: {e}"))?
}

#[tauri::command]
pub async fn enrollment_patch_proposal(
    request: PatchEnrollmentProposalRequest,
) -> Result<EnrollmentProposalEnvelope, String> {
    tauri::async_runtime::spawn_blocking(move || patch_enrollment_proposal_core(&request))
        .await
        .map_err(|e| format!("enrollment_patch_proposal join error: {e}"))?
}

#[tauri::command]
pub fn enrollment_cancel_job(job_id: String) -> CancelEnrollmentJobResponse {
    enrollment_cancel_job_core(&job_id)
}

#[tauri::command]
pub async fn enrollment_accept_proposal(
    request: AcceptEnrollmentProposalRequest,
) -> Result<AcceptEnrollmentProposalResponse, String> {
    tauri::async_runtime::spawn_blocking(move || accept_enrollment_proposal_core(&request))
        .await
        .map_err(|e| format!("enrollment_accept_proposal join error: {e}"))?
}

#[tauri::command]
pub async fn enrollment_list_modules(pack_dir: String) -> Result<EnrolledModulesResponse, String> {
    tauri::async_runtime::spawn_blocking(move || enrollment_list_modules_core(Path::new(&pack_dir)))
        .await
        .map_err(|e| format!("enrollment_list_modules join error: {e}"))?
}

#[tauri::command]
pub fn staging_auth_get_profile(pack_dir: String) -> Result<StagingAuthProfile, String> {
    staging_auth_get_profile_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn staging_auth_set_profile(
    pack_dir: String,
    profile: StagingAuthProfile,
) -> Result<StagingAuthProfile, String> {
    staging_auth_set_profile_core(Path::new(&pack_dir), &profile)
}

#[tauri::command]
pub fn ir_load_capability_yaml(
    pack_dir: String,
    capability_id: String,
) -> Result<CapabilityYamlDocument, String> {
    ir_load_capability_yaml_core(Path::new(&pack_dir), &capability_id)
}

#[tauri::command]
pub fn ir_save_capability_yaml(
    pack_dir: String,
    capability_id: String,
    yaml_text: String,
    locked_fields: Option<Vec<String>>,
) -> Result<CapabilityYamlDocument, String> {
    ir_save_capability_yaml_core(Path::new(&pack_dir), &capability_id, &yaml_text, locked_fields)
}

#[tauri::command]
pub async fn hydrate_hot_index_from_git_ssot(
    pack_dir: String,
) -> Result<HydrateHotIndexResponse, String> {
    tauri::async_runtime::spawn_blocking(move || {
        hydrate_hot_index_from_git_ssot_core(Path::new(&pack_dir))
    })
    .await
    .map_err(|e| format!("hydrate_hot_index_from_git_ssot join error: {e}"))?
}

#[tauri::command]
pub async fn agent_chat_turn(request: AgentChatRequest) -> Result<AgentChatResponse, String> {
    tauri::async_runtime::spawn_blocking(move || agent_chat_turn_core(&request))
        .await
        .map_err(|e| format!("agent_chat_turn join error: {e}"))?
}

#[tauri::command]
pub fn llm_settings_get(pack_dir: String) -> Result<LocalLlmSettingsView, String> {
    llm_settings_get_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn llm_settings_set(
    pack_dir: String,
    settings: LocalLlmSettingsUpdate,
) -> Result<LocalLlmSettingsView, String> {
    llm_settings_set_core(Path::new(&pack_dir), &settings)
}
