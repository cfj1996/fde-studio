use std::path::Path;

use super::meta::default_studio_home;
use super::registry::{
    workspace_create_project_core, workspace_list_projects_core, workspace_open_project_core,
    workspace_remove_project_core, workspace_rename_project_core,
};
use super::releases::{release_checkout_fork_core, release_list_history_core};
use super::types::{
    ReleaseCheckoutForkResponse, ReleaseHistoryResponse, WorkspaceCreateProjectResponse,
    WorkspaceListProjectsResponse, WorkspaceOpenProjectResponse, WorkspaceRemoveProjectResponse,
    WorkspaceRenameProjectResponse,
};

#[tauri::command]
pub fn workspace_list_projects(
    tenant_id: String,
) -> Result<WorkspaceListProjectsResponse, String> {
    workspace_list_projects_core(&default_studio_home(), &tenant_id)
}

#[tauri::command]
pub fn workspace_create_project(
    tenant_id: String,
    name: String,
    namespace: String,
    pack_dir: String,
    template_id: Option<String>,
    description: Option<String>,
) -> Result<WorkspaceCreateProjectResponse, String> {
    workspace_create_project_core(
        &default_studio_home(),
        &tenant_id,
        &name,
        &namespace,
        &pack_dir,
        template_id.as_deref(),
        description.as_deref(),
    )
}

#[tauri::command]
pub fn workspace_open_project(
    tenant_id: String,
    pack_dir: String,
) -> Result<WorkspaceOpenProjectResponse, String> {
    workspace_open_project_core(&default_studio_home(), &tenant_id, &pack_dir)
}

#[tauri::command]
pub fn workspace_rename_project(
    tenant_id: String,
    project_id: String,
    new_name: String,
) -> Result<WorkspaceRenameProjectResponse, String> {
    workspace_rename_project_core(&default_studio_home(), &tenant_id, &project_id, &new_name)
}

#[tauri::command]
pub fn workspace_remove_project(
    tenant_id: String,
    project_id: String,
) -> Result<WorkspaceRemoveProjectResponse, String> {
    workspace_remove_project_core(&default_studio_home(), &tenant_id, &project_id)
}

#[tauri::command]
pub fn release_list_history(pack_dir: String) -> Result<ReleaseHistoryResponse, String> {
    release_list_history_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn release_checkout_fork(
    tenant_id: String,
    pack_dir: String,
    version: String,
    mode: String,
    target_dir: Option<String>,
    new_name: Option<String>,
) -> Result<ReleaseCheckoutForkResponse, String> {
    release_checkout_fork_core(
        &default_studio_home(),
        &tenant_id,
        Path::new(&pack_dir),
        &version,
        &mode,
        target_dir.as_deref(),
        new_name.as_deref(),
    )
}
