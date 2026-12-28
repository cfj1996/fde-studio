use std::path::{Path, PathBuf};

use super::mcp::probe_mcp_core;
use super::remote::inspect_local_paths_core;
use super::runner::{source_add_and_index_core, source_control_job_core};
use super::store::{
    source_list_core, source_list_unmapped_facts_core, source_remove_core, source_set_role_core,
};
use super::types::{
    McpProbeRequest, McpProbeResult, SourceAddAndIndexResponse, SourceControlJobResponse,
    SourceInspectLocalPathsResponse, SourceListResponse, SourceListUnmappedFactsResponse,
    SourcePickLocalPathsResponse, SourceRecord, SourceRemoveResponse,
};

#[tauri::command]
pub fn source_add_and_index(
    app: tauri::AppHandle,
    pack_dir: String,
    kind: String,
    name: String,
    locator: String,
    options: Option<serde_json::Value>,
) -> Result<SourceAddAndIndexResponse, String> {
    source_add_and_index_core(
        Some(app),
        Path::new(&pack_dir),
        &kind,
        &name,
        &locator,
        options.unwrap_or_else(|| serde_json::json!({})),
    )
}

#[tauri::command]
pub fn source_control_job(
    pack_dir: String,
    job_id: String,
    action: String,
) -> Result<SourceControlJobResponse, String> {
    source_control_job_core(Path::new(&pack_dir), &job_id, &action)
}

#[tauri::command]
pub fn source_list_unmapped_facts(
    pack_dir: String,
    source_id: Option<String>,
    query: Option<String>,
    page: usize,
    page_size: usize,
) -> Result<SourceListUnmappedFactsResponse, String> {
    source_list_unmapped_facts_core(
        Path::new(&pack_dir),
        source_id.as_deref(),
        query.as_deref(),
        page,
        page_size,
    )
}

#[tauri::command]
pub fn source_pick_local_paths(mode: String) -> Result<SourcePickLocalPathsResponse, String> {
    let picked: Vec<PathBuf> = match mode.trim().to_ascii_lowercase().as_str() {
        "folder" | "folders" | "dir" => rfd::FileDialog::new()
            .set_title("选择本地代码仓库或资料文件夹")
            .pick_folders()
            .unwrap_or_default(),
        "files" | "file" => rfd::FileDialog::new()
            .set_title("选择本地 OpenAPI / 文档 / 图片资料")
            .pick_files()
            .unwrap_or_default(),
        other => {
            return Err(format!(
                "Unsupported picker mode '{other}': expected 'folder' or 'files'"
            ))
        }
    };

    let paths = picked
        .into_iter()
        .map(|p| p.to_string_lossy().to_string())
        .collect();
    Ok(SourcePickLocalPathsResponse { paths })
}

#[tauri::command]
pub fn source_inspect_local_paths(
    paths: Vec<String>,
) -> Result<SourceInspectLocalPathsResponse, String> {
    inspect_local_paths_core(&paths)
}

#[tauri::command]
pub async fn source_probe_mcp(input: McpProbeRequest) -> Result<McpProbeResult, String> {
    tauri::async_runtime::spawn_blocking(move || probe_mcp_core(&input))
        .await
        .map_err(|e| format!("MCP probe worker panicked: {e}"))
}

#[tauri::command]
pub fn source_remove(pack_dir: String, source_id: String) -> Result<SourceRemoveResponse, String> {
    source_remove_core(Path::new(&pack_dir), &source_id)
}

#[tauri::command]
pub fn source_list(pack_dir: String) -> Result<SourceListResponse, String> {
    source_list_core(Path::new(&pack_dir))
}

#[tauri::command]
pub fn source_set_role(
    pack_dir: String,
    source_id: String,
    role: String,
) -> Result<SourceRecord, String> {
    source_set_role_core(Path::new(&pack_dir), &source_id, &role)
}
