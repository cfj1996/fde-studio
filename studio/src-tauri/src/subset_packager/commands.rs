use std::path::Path;

use super::archive::release_package_and_record_core;
use super::closure::release_preview_closure_core;
use super::types::{ReleaseClosurePreview, ReleasePackageResponse};

#[tauri::command]
pub fn release_preview_closure(
    pack_dir: String,
    capability_ids: Vec<String>,
) -> Result<ReleaseClosurePreview, String> {
    release_preview_closure_core(Path::new(&pack_dir), &capability_ids)
}

#[tauri::command]
#[allow(clippy::too_many_arguments)]
pub fn release_package_and_record(
    pack_dir: String,
    version: String,
    capability_ids: Vec<String>,
    release_notes: String,
    out_path: String,
    submit_to_hub: Option<bool>,
    hub_url: Option<String>,
    hub_token: Option<String>,
) -> Result<ReleasePackageResponse, String> {
    release_package_and_record_core(
        Path::new(&pack_dir),
        &version,
        &capability_ids,
        &release_notes,
        &out_path,
        submit_to_hub.unwrap_or(false),
        hub_url.as_deref(),
        hub_token.as_deref(),
    )
}
