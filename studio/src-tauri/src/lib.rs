pub mod app_state_store;
pub mod bizpack_studio;
pub mod git_ops;
pub mod git_ops_scan;
pub mod guard;
pub mod guard_allowlist;
#[cfg(test)]
mod guard_tests;
pub mod hub_client;

pub mod commands {
    use serde::{Deserialize, Serialize};
    use std::collections::HashMap;
    use std::fs;
    use std::path::{Path, PathBuf};
    use std::process::Command;

    use crate::guard::{resolve_allowed_ide_binary, resolve_safe_pack_file};

    #[derive(Debug, Serialize, Deserialize)]
    #[serde(rename_all = "camelCase")]
    pub struct IdeLaunchResult {
        pub launched: bool,
        pub ide: String,
        pub workspace_path: String,
        pub files_written: Vec<String>,
        pub message: String,
    }

    fn collect_pack_files(
        root: &Path,
        current: &Path,
        out: &mut HashMap<String, String>,
    ) -> Result<(), String> {
        let entries = fs::read_dir(current)
            .map_err(|e| format!("Unable to read pack directory '{}': {e}", current.display()))?;
        for entry in entries {
            let entry = entry.map_err(|e| format!("Directory entry error: {e}"))?;
            let path = entry.path();
            let file_name = path.file_name().and_then(|n| n.to_str()).unwrap_or("");
            if path.is_dir() {
                if file_name == ".git" || file_name == "node_modules" {
                    continue;
                }
                collect_pack_files(root, &path, out)?;
            } else if path.is_file() {
                if file_name.eq_ignore_ascii_case(".fde-local.json") {
                    continue;
                }
                let rel = path
                    .strip_prefix(root)
                    .map_err(|e| format!("Failed to relativize path: {e}"))?;
                let rel_str = rel.to_string_lossy().replace('\\', "/");
                if let Ok(contents) = fs::read_to_string(&path) {
                    out.insert(rel_str, contents);
                }
            }
        }
        Ok(())
    }

    /// Reads all text YAML/FlowLang/JSON/Markdown files in a local Git pack directory.
    #[tauri::command]
    pub fn read_local_git_pack(pack_dir: String) -> Result<HashMap<String, String>, String> {
        let root = PathBuf::from(&pack_dir);
        if !root.exists() || !root.is_dir() {
            return Err(format!("Pack directory does not exist: '{pack_dir}'"));
        }
        let mut files = HashMap::new();
        collect_pack_files(&root, &root, &mut files)?;
        Ok(files)
    }

    /// Writes Git-friendly text pack files to a local workspace directory.
    #[tauri::command]
    pub fn write_local_git_pack(
        pack_dir: String,
        files: HashMap<String, String>,
    ) -> Result<Vec<String>, String> {
        let root = PathBuf::from(&pack_dir);
        fs::create_dir_all(&root)
            .map_err(|e| format!("Failed to create pack directory '{}': {e}", root.display()))?;

        let mut written = Vec::with_capacity(files.len());
        for (relative_path, contents) in files {
            let target = resolve_safe_pack_file(&root, &relative_path)?;
            if let Some(parent) = target.parent() {
                fs::create_dir_all(parent).map_err(|e| {
                    format!("Failed to create parent dir '{}': {e}", parent.display())
                })?;
            }
            fs::write(&target, contents)
                .map_err(|e| format!("Failed to write pack file '{}': {e}", target.display()))?;
            written.push(relative_path);
        }
        written.sort();
        Ok(written)
    }

    /// Opens a local workspace folder in an allowlisted external IDE (`code` / `cursor`).
    #[tauri::command]
    pub fn launch_external_ide(
        ide: String,
        workspace_path: String,
        scaffold_files: HashMap<String, String>,
    ) -> Result<IdeLaunchResult, String> {
        let binary = resolve_allowed_ide_binary(&ide)?;
        let root = PathBuf::from(&workspace_path);
        fs::create_dir_all(&root)
            .map_err(|e| format!("Failed to create workspace directory: {e}"))?;

        let mut files_written = Vec::with_capacity(scaffold_files.len());
        for (relative_path, contents) in scaffold_files {
            let target = resolve_safe_pack_file(&root, &relative_path)?;
            if let Some(parent) = target.parent() {
                fs::create_dir_all(parent)
                    .map_err(|e| format!("Failed to create scaffold subdir: {e}"))?;
            }
            fs::write(&target, contents)
                .map_err(|e| format!("Failed to write scaffold file '{}': {e}", relative_path))?;
            files_written.push(relative_path);
        }
        files_written.sort();

        match Command::new(binary).arg(&root).spawn() {
            Ok(_) => Ok(IdeLaunchResult {
                launched: true,
                ide: binary.to_string(),
                workspace_path,
                files_written,
                message: format!("Opened workspace in external IDE '{binary}'."),
            }),
            Err(err) => Ok(IdeLaunchResult {
                launched: false,
                ide: binary.to_string(),
                workspace_path,
                files_written,
                message: format!(
                    "Files written locally, but '{binary}' was not found on PATH ({err})."
                ),
            }),
        }
    }
}

pub use commands::IdeLaunchResult;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![
            commands::read_local_git_pack,
            commands::write_local_git_pack,
            commands::launch_external_ide,
            git_ops::read_local_overrides,
            git_ops::write_local_overrides,
            git_ops::secret_scan_pack,
            git_ops::git_status_diff,
            git_ops::git_commit_push,
            hub_client::sync_hub_catalog,
            hub_client::get_cached_studio_policy,
            hub_client::submit_pack_bundle,
            bizpack_studio::commands::bizpack_create_project,
            bizpack_studio::commands::bizpack_load_workspace,
            bizpack_studio::commands::bizpack_save_scope,
            bizpack_studio::commands::bizpack_save_object,
            bizpack_studio::commands::bizpack_save_operation,
            bizpack_studio::commands::bizpack_save_ui_section,
            bizpack_studio::commands::bizpack_save_ui_view,
            bizpack_studio::commands::bizpack_resolve_conflict,
            bizpack_studio::commands::bizpack_set_local_env,
            bizpack_studio::commands::bizpack_import_routes,
            bizpack_studio::commands::bizpack_import_openapi,
            bizpack_studio::commands::bizpack_import_har_or_curl,
            bizpack_studio::commands::bizpack_rescan_evidence,
            bizpack_studio::commands::bizpack_upload_to_hub,
            bizpack_studio::commands::bizpack_list_flowlang_files,
            bizpack_studio::commands::bizpack_save_flowlang_file,
            app_state_store::studio_load_app_state,
            app_state_store::studio_save_app_state
        ])
        .run(tauri::generate_context!())
        .expect("error while running FDE Studio Tauri application");
}
