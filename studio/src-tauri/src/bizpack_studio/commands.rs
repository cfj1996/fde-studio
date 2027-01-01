use base64::{engine::general_purpose::STANDARD as B64, Engine as _};
use reqwest::blocking::Client;
use std::collections::BTreeMap;
use std::path::Path;
use std::time::Duration;

use crate::bizpack_studio::flowlang_files::{
    list_flowlang_files, save_flowlang_file, FlowLangFileEntry, FlowLangFilesSnapshot,
};
use crate::bizpack_studio::importers::{import_har_or_curl, import_openapi, import_routes};
use crate::bizpack_studio::rescan::rescan_evidence;
use crate::bizpack_studio::secret_vault::LocalSecretVault;
use crate::bizpack_studio::types::{
    BizObjectDraft, BizOperationDraft, BizPackProjectSummary, BizPackWorkspaceSnapshot,
    ConflictRecord, HubUploadResult, ImportDraftBundle, LocalEnvView, RescanReport, ScopeItem,
};
use crate::bizpack_studio::workspace::{
    create_bizpack_project, load_bizpack_workspace, resolve_bizpack_conflict, save_bizpack_object,
    save_bizpack_operation, save_bizpack_scope,
};

const MAX_FDEPACK_BYTES: usize = 20 * 1024 * 1024;

#[tauri::command]
pub fn bizpack_create_project(
    name: String,
    pack_dir: String,
) -> Result<BizPackProjectSummary, String> {
    create_bizpack_project(&name, Path::new(&pack_dir))
}

#[tauri::command]
pub fn bizpack_load_workspace(pack_dir: String) -> Result<BizPackWorkspaceSnapshot, String> {
    let vault = LocalSecretVault::default_vault()?;
    load_bizpack_workspace(Path::new(&pack_dir), &vault)
}

#[tauri::command]
pub fn bizpack_save_scope(
    pack_dir: String,
    scopes: Vec<ScopeItem>,
) -> Result<Vec<ScopeItem>, String> {
    save_bizpack_scope(Path::new(&pack_dir), scopes)
}

#[tauri::command]
pub fn bizpack_save_object(
    pack_dir: String,
    object: BizObjectDraft,
) -> Result<BizObjectDraft, String> {
    save_bizpack_object(Path::new(&pack_dir), object)
}

#[tauri::command]
pub fn bizpack_save_operation(
    pack_dir: String,
    operation: BizOperationDraft,
) -> Result<BizOperationDraft, String> {
    save_bizpack_operation(Path::new(&pack_dir), operation)
}

#[tauri::command]
pub fn bizpack_save_ui_section(
    pack_dir: String,
    section: crate::bizpack_studio::ui_codec::BizUISectionDraft,
) -> Result<crate::bizpack_studio::ui_codec::BizUISectionDraft, String> {
    crate::bizpack_studio::workspace::save_bizpack_ui_section(Path::new(&pack_dir), section)
}

#[tauri::command]
pub fn bizpack_save_ui_view(
    pack_dir: String,
    view: crate::bizpack_studio::ui_codec::BizUIViewDraft,
) -> Result<crate::bizpack_studio::ui_codec::BizUIViewDraft, String> {
    crate::bizpack_studio::workspace::save_bizpack_ui_view(Path::new(&pack_dir), view)
}

#[tauri::command]
pub fn bizpack_resolve_conflict(
    pack_dir: String,
    conflict_id: String,
    decision: String,
    resolved_by: String,
    note: String,
) -> Result<ConflictRecord, String> {
    resolve_bizpack_conflict(Path::new(&pack_dir), &conflict_id, &decision, &resolved_by, &note)
}

#[tauri::command]
pub fn bizpack_set_local_env(
    pack_dir: String,
    base_url: String,
    context_defaults: Option<BTreeMap<String, String>>,
    token_opt: Option<String>,
) -> Result<LocalEnvView, String> {
    let vault = LocalSecretVault::default_vault()?;
    vault.save_local_env(
        &pack_dir,
        &base_url,
        context_defaults.unwrap_or_default(),
        token_opt.as_deref(),
    )
}

#[tauri::command]
pub fn bizpack_import_routes(content: String, format: String) -> Result<Vec<ScopeItem>, String> {
    import_routes(&content, &format)
}

#[tauri::command]
pub fn bizpack_import_openapi(content: String) -> Result<ImportDraftBundle, String> {
    import_openapi(&content)
}

#[tauri::command]
pub fn bizpack_import_har_or_curl(content: String) -> Result<ImportDraftBundle, String> {
    import_har_or_curl(&content)
}

#[tauri::command]
pub fn bizpack_rescan_evidence(
    pack_dir: String,
    source_root: Option<String>,
) -> Result<RescanReport, String> {
    let root = source_root
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or(&pack_dir);
    rescan_evidence(Path::new(&pack_dir), Path::new(root))
}

#[tauri::command]
pub fn bizpack_upload_to_hub(
    hub_url: String,
    auth_token: String,
    archive_base64: String,
    target_env: Option<String>,
    auto_deploy: Option<bool>,
    release_notes: Option<String>,
) -> Result<HubUploadResult, String> {
    upload_pack_to_hub_with_options(
        &hub_url,
        &auth_token,
        &archive_base64,
        target_env.as_deref(),
        auto_deploy.unwrap_or(false),
        release_notes.as_deref(),
    )
}

#[tauri::command]
pub fn bizpack_list_flowlang_files(pack_dir: String) -> Result<FlowLangFilesSnapshot, String> {
    list_flowlang_files(Path::new(&pack_dir))
}

#[tauri::command]
pub fn bizpack_save_flowlang_file(
    pack_dir: String,
    rel_path: String,
    content: String,
) -> Result<FlowLangFileEntry, String> {
    save_flowlang_file(Path::new(&pack_dir), &rel_path, &content)
}

/// Posts raw `.fdepack` bytes (`application/octet-stream` + `Authorization: Bearer`)
/// to `<hub_url>/control/v2/bizruntime/packs/upload`.
pub fn upload_pack_to_hub(
    hub_url: &str,
    auth_token: &str,
    archive_base64: &str,
) -> Result<HubUploadResult, String> {
    upload_pack_to_hub_with_options(hub_url, auth_token, archive_base64, None, false, None)
}

pub fn upload_pack_to_hub_with_options(
    hub_url: &str,
    auth_token: &str,
    archive_base64: &str,
    target_env: Option<&str>,
    auto_deploy: bool,
    release_notes: Option<&str>,
) -> Result<HubUploadResult, String> {
    let base = hub_url.trim().trim_end_matches('/');
    let parsed = url::Url::parse(base).map_err(|e| format!("Invalid hub_url '{hub_url}': {e}"))?;
    if parsed.scheme() != "http" && parsed.scheme() != "https" {
        return Err("hub_url must start with http:// or https://".to_string());
    }
    let host = parsed.host_str().unwrap_or_default();
    let is_loopback = host == "127.0.0.1" || host.eq_ignore_ascii_case("localhost") || host == "::1";
    if parsed.scheme() == "http" && !is_loopback {
        return Err("Remote hub_url must use https:// to protect auth tokens in transit".to_string());
    }
    let norm_env = target_env.map(|s| s.trim().to_ascii_lowercase()).filter(|s| !s.is_empty());
    if let Some(ref env_id) = norm_env {
        if env_id == "local" || env_id.starts_with("local-") || env_id.starts_with("local_") {
            return Err("Local environment cannot be published to Hub".to_string());
        }
        if auto_deploy && (env_id == "prod" || env_id.starts_with("prod")) {
            return Err("Auto-deploy directly to prod is forbidden; approve release in FDE Hub".to_string());
        }
    }
    let token = auth_token.trim();
    if token.is_empty() {
        return Err("Hub auth_token is required".to_string());
    }
    let archive_bytes = B64
        .decode(archive_base64.trim())
        .map_err(|e| format!("Invalid archive_base64 payload: {e}"))?;
    if archive_bytes.is_empty() {
        return Err("Archive payload is empty".to_string());
    }
    if archive_bytes.len() > MAX_FDEPACK_BYTES {
        return Err(format!(
            "Archive size {} exceeds maximum {} bytes",
            archive_bytes.len(),
            MAX_FDEPACK_BYTES
        ));
    }
    let mut endpoint_url = url::Url::parse(&format!("{base}/control/v2/bizruntime/packs/upload"))
        .map_err(|e| format!("Invalid upload endpoint: {e}"))?;
    let notes_trimmed = release_notes.map(str::trim).filter(|s| !s.is_empty());
    if norm_env.is_some() || auto_deploy || notes_trimmed.is_some() {
        let mut qp = endpoint_url.query_pairs_mut();
        if let Some(ref env_id) = norm_env {
            qp.append_pair("target_env", env_id);
        }
        if auto_deploy {
            qp.append_pair("auto_deploy", "true");
        }
        if let Some(notes) = notes_trimmed {
            qp.append_pair("release_notes", notes);
        }
    }
    let endpoint = endpoint_url.to_string();
    let client = Client::builder()
        .timeout(Duration::from_secs(30))
        .build()
        .map_err(|e| format!("Failed to create HTTP client: {e}"))?;
    let resp = client
        .post(&endpoint)
        .header("Content-Type", "application/octet-stream")
        .header("Authorization", format!("Bearer {token}"))
        .body(archive_bytes)
        .send()
        .map_err(|e| format!("Failed to upload .fdepack to Hub '{endpoint}': {e}"))?;
    let status = resp.status();
    let body = resp.text().unwrap_or_default();
    if !status.is_success() {
        return Err(format!("Hub upload failed with HTTP {}: {}", status.as_u16(), body.trim()));
    }
    let parsed_json: serde_json::Value = serde_json::from_str(&body).unwrap_or_default();
    let pack_id = parsed_json.get("pack_id").and_then(|v| v.as_str()).unwrap_or("").to_string();
    let version = parsed_json.get("version").and_then(|v| v.as_str()).unwrap_or("").to_string();
    Ok(HubUploadResult {
        uploaded: true,
        pack_id: pack_id.clone(),
        version: version.clone(),
        hub_url: base.to_string(),
        bundle_sha256: parsed_json
            .get("bundle_sha256")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string(),
        security_epoch: parsed_json
            .get("security_epoch")
            .and_then(|v| v.as_u64())
            .unwrap_or(1) as u32,
        uploaded_by: parsed_json
            .get("uploaded_by")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string(),
        uploaded_at: parsed_json
            .get("uploaded_at")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string(),
        message: format!("Uploaded {pack_id}@{version} to Hub"),
    })
}
