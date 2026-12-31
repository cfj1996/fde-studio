pub mod archive_preview;
pub mod bizpack_studio;
pub mod code_graph;
pub mod diff_engine;
pub mod editor_open;
pub mod enrollment;
pub mod git_ops;
pub mod git_ops_scan;
pub mod guard;
pub mod guard_allowlist;
#[cfg(test)]
mod guard_tests;
pub mod hub_client;
pub mod ingestion;
pub mod lang_registry;
pub mod layout_engine;
pub mod live_verify;
pub mod llm;
pub mod map_db;
pub mod mcp_dev_client;
pub mod recognition;
pub mod subset_packager;
pub mod widget_build;
pub mod workspace_store;

pub mod commands {
    use serde::{Deserialize, Serialize};
    use std::collections::HashMap;
    use std::fs;
    use std::path::{Path, PathBuf};
    use std::process::Command;

    use crate::git_ops::read_local_overrides_core;
    use crate::guard::{
        build_eval_cel_args_with_kind, build_package_args, build_run_pipeline_args_with_options,
        build_validate_args_with_options, enforce_local_prod_guard_with_override,
        enforce_local_prod_mutation_guard_with_override, resolve_allowed_ide_binary,
        resolve_safe_pack_file, RunPipelineCliOptions,
    };

    #[derive(Debug, Serialize, Deserialize)]
    #[serde(rename_all = "camelCase")]
    pub struct SidecarCommandResult {
        pub exit_code: i32,
        pub stdout: String,
        pub stderr: String,
        pub binary_path: String,
    }

    #[derive(Debug, Serialize, Deserialize)]
    #[serde(rename_all = "camelCase")]
    pub struct IdeLaunchResult {
        pub launched: bool,
        pub ide: String,
        pub workspace_path: String,
        pub files_written: Vec<String>,
        pub message: String,
    }

    fn resolve_fde_cli_binary() -> String {
        if let Ok(explicit) = std::env::var("FDE_CLI_PATH") {
            if !explicit.trim().is_empty() {
                return explicit;
            }
        }
        "fde-cli".to_string()
    }

    fn execute_fde_cli(args: &[String]) -> Result<SidecarCommandResult, String> {
        let binary = resolve_fde_cli_binary();
        let output = Command::new(&binary).args(args).output().map_err(|err| {
            format!(
                "Failed to invoke local fde-cli sidecar ('{binary}'): {err}. Ensure fde-cli is installed on PATH or FDE_CLI_PATH is set."
            )
        })?;

        Ok(SidecarCommandResult {
            exit_code: output.status.code().unwrap_or(-1),
            stdout: String::from_utf8_lossy(&output.stdout).to_string(),
            stderr: String::from_utf8_lossy(&output.stderr).to_string(),
            binary_path: binary,
        })
    }

    /// Runs `fde-cli validate <packDir> [--draft] [--format json|text]` locally with zero external backend dependency.
    #[tauri::command]
    pub fn fde_cli_validate(
        pack_dir: String,
        draft: Option<bool>,
        format: Option<String>,
    ) -> Result<SidecarCommandResult, String> {
        let args = build_validate_args_with_options(
            &pack_dir,
            draft.unwrap_or(false),
            format.as_deref(),
        );
        execute_fde_cli(&args)
    }

    /// Runs `fde-cli eval-cel --expr <expr> --data <dataJson> [--kind <kind>]` locally using real google/cel-go.
    #[tauri::command]
    pub fn fde_cli_eval_cel(
        expr: String,
        data_json: String,
        kind: Option<String>,
    ) -> Result<SidecarCommandResult, String> {
        let args = build_eval_cel_args_with_kind(&expr, &data_json, kind.as_deref());
        execute_fde_cli(&args)
    }

    /// Runs `fde-cli run-pipeline <packDir> <capabilityId> --input <inputJson> --trace [...]`.
    /// Hard-blocks any mutation targeting `env == "prod"` OR any override URL matching `prod_domain_blocklist`
    /// BEFORE invoking `fde-cli` (Review Focus #2).
    #[tauri::command]
    #[allow(clippy::too_many_arguments)]
    pub fn fde_cli_run_pipeline(
        pack_dir: String,
        capability_id: String,
        input_json: String,
        connector_env: String,
        is_mutation: bool,
        save: Option<bool>,
        allow_prod_readonly: Option<bool>,
        override_file: Option<String>,
        perms_json: Option<String>,
        override_url: Option<String>,
        prod_domain_blocklist: Option<Vec<String>>,
        user_id: Option<String>,
        site_id: Option<String>,
    ) -> Result<SidecarCommandResult, String> {
        let effective_mutation = is_mutation || save.unwrap_or(false);
        let allow_ro = allow_prod_readonly.unwrap_or(false);
        let mut blocklist = prod_domain_blocklist.unwrap_or_default();

        // Load `.fde-local.json` (or explicit override_file) to enforce prod_domain_blocklist defense-in-depth in Rust.
        let mut candidate_urls: Vec<String> = Vec::new();
        if let Some(ref u) = override_url {
            if !u.trim().is_empty() {
                candidate_urls.push(u.clone());
            }
        }
        let ov_path = override_file
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(PathBuf::from)
            .unwrap_or_else(|| Path::new(&pack_dir).join(".fde-local.json"));

        if ov_path.is_file() {
            let parsed_ov = if let Some(parent) = ov_path.parent() {
                if ov_path.file_name().and_then(|n| n.to_str()) == Some(".fde-local.json") {
                    read_local_overrides_core(parent).ok()
                } else {
                    fs::read_to_string(&ov_path)
                        .ok()
                        .and_then(|s| serde_json::from_str(&s).ok())
                }
            } else {
                None
            };
            if let Some(ov) = parsed_ov {
                for pat in ov.prod_domain_blocklist {
                    if !blocklist.contains(&pat) {
                        blocklist.push(pat);
                    }
                }
                for u in ov.connector_urls.values() {
                    if !u.trim().is_empty() {
                        candidate_urls.push(u.clone());
                    }
                }
            }
        }

        if candidate_urls.is_empty() {
            enforce_local_prod_mutation_guard_with_override(
                &connector_env,
                effective_mutation,
                None,
                &blocklist,
            )?;
            if connector_env.trim().eq_ignore_ascii_case("prod") && !effective_mutation && !allow_ro
            {
                enforce_local_prod_guard_with_override(
                    &connector_env,
                    false,
                    false,
                    None,
                    &blocklist,
                )?;
            }
        } else {
            for url in &candidate_urls {
                enforce_local_prod_mutation_guard_with_override(
                    &connector_env,
                    effective_mutation,
                    Some(url),
                    &blocklist,
                )?;
                if !effective_mutation && !allow_ro {
                    enforce_local_prod_guard_with_override(
                        &connector_env,
                        false,
                        false,
                        Some(url),
                        &blocklist,
                    )?;
                }
            }
        }

        let args = build_run_pipeline_args_with_options(
            &pack_dir,
            &capability_id,
            &input_json,
            &RunPipelineCliOptions {
                save: save.unwrap_or(false),
                allow_prod_readonly: allow_ro,
                override_file,
                perms_json,
                user_id,
                site_id,
            },
        );
        execute_fde_cli(&args)
    }

    /// Runs `fde-cli package <packDir> --out <outPath> [--widget-dist-dir <dir>]`.
    #[tauri::command]
    pub fn fde_cli_package(
        pack_dir: String,
        out_path: String,
        widget_dist_dir: Option<String>,
    ) -> Result<SidecarCommandResult, String> {
        let args = build_package_args(&pack_dir, &out_path, widget_dist_dir.as_deref());
        execute_fde_cli(&args)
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

    /// Reads all text YAML/JSON/Markdown files in a local Git pack directory (excluding `.fde-local.json`).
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

    /// Writes Git-friendly text pack files to a local workspace directory (zero external backend).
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

    /// Scaffolds a CustomWidgetSlot package locally and opens it in external VS Code (`code`) or `cursor`.
    #[tauri::command]
    pub fn launch_external_ide(
        ide: String,
        workspace_path: String,
        scaffold_files: HashMap<String, String>,
    ) -> Result<IdeLaunchResult, String> {
        let binary = resolve_allowed_ide_binary(&ide)?;
        let root = PathBuf::from(&workspace_path);
        fs::create_dir_all(&root)
            .map_err(|e| format!("Failed to create widget scaffold directory: {e}"))?;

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

        let spawn_result = Command::new(binary).arg(&root).spawn();
        match spawn_result {
            Ok(_) => Ok(IdeLaunchResult {
                launched: true,
                ide: binary.to_string(),
                workspace_path,
                files_written,
                message: format!("Scaffold written and opened in external IDE '{binary}'."),
            }),
            Err(err) => Ok(IdeLaunchResult {
                launched: false,
                ide: binary.to_string(),
                workspace_path,
                files_written,
                message: format!(
                    "Scaffold written locally, but '{binary}' was not found on PATH ({err}). Open the folder manually."
                ),
            }),
        }
    }
}

pub use commands::{IdeLaunchResult, SidecarCommandResult};

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![
            commands::fde_cli_validate,
            commands::fde_cli_eval_cel,
            commands::fde_cli_run_pipeline,
            commands::fde_cli_package,
            commands::read_local_git_pack,
            commands::write_local_git_pack,
            commands::launch_external_ide,
            widget_build::build_custom_widget,
            widget_build::watch_widget_dir,
            git_ops::read_local_overrides,
            git_ops::write_local_overrides,
            git_ops::secret_scan_pack,
            git_ops::git_status_diff,
            git_ops::git_commit_push,
            hub_client::sync_hub_catalog,
            hub_client::get_cached_studio_policy,
            hub_client::submit_pack_bundle,
            mcp_dev_client::mcp_dev_query,
            workspace_store::workspace_list_projects,
            workspace_store::workspace_create_project,
            workspace_store::workspace_open_project,
            archive_preview::workspace_import_archive,
            workspace_store::workspace_rename_project,
            workspace_store::workspace_remove_project,
            map_db::map_query_viewport,
            map_db::map_get_node,
            map_db::map_search_fts,
            map_db::map_mutate_node,
            map_db::map_list_problems,
            map_db::map_batch_mark_reviewed,
            map_db::map_list_children,
            layout_engine::map_run_domain_layout,
            ingestion::source_add_and_index,
            ingestion::source_control_job,
            ingestion::source_list_unmapped_facts,
            ingestion::source_pick_local_paths,
            ingestion::source_inspect_local_paths,
            ingestion::source_probe_mcp,
            ingestion::source_remove,
            ingestion::source_list,
            ingestion::source_set_role,
            ingestion::ir_import_traffic,
            ingestion::ir_list_operations,
            ingestion::ir_upsert_object,
            ingestion::ir_list_objects,
            ingestion::ir_assemble_capability,
            enrollment::catalog_search_units,
            enrollment::enrollment_start_proposal,
            enrollment::enrollment_patch_proposal,
            enrollment::enrollment_cancel_job,
            enrollment::enrollment_accept_proposal,
            enrollment::enrollment_list_modules,
            enrollment::staging_auth_get_profile,
            enrollment::staging_auth_set_profile,
            enrollment::ir_load_capability_yaml,
            enrollment::ir_save_capability_yaml,
            enrollment::hydrate_hot_index_from_git_ssot,
            enrollment::agent_chat_turn,
            enrollment::llm_settings_get,
            enrollment::llm_settings_set,
            recognition::recognition_preview,
            recognition::feature_get_detail,
            recognition::feature_update_permission_key,
            recognition::recognition_settings_get,
            recognition::recognition_settings_set,
            diff_engine::map_add_fact_to_map,
            diff_engine::proposals_list,
            diff_engine::proposals_resolve,
            diff_engine::ir_run_incremental_invalidation,
            subset_packager::release_preview_closure,
            subset_packager::release_package_and_record,
            live_verify::ir_live_verify_capability,
            live_verify::packager_preflight_seven_gates,
            workspace_store::release_list_history,
            workspace_store::release_checkout_fork,
            llm::code_graph_get_call_chain,
            llm::map_create_manual_node,
            editor_open::open_in_editor,
            bizpack_studio::commands::bizpack_create_project,
            bizpack_studio::commands::bizpack_load_workspace,
            bizpack_studio::commands::bizpack_save_scope,
            bizpack_studio::commands::bizpack_save_object,
            bizpack_studio::commands::bizpack_save_operation,
            bizpack_studio::commands::bizpack_resolve_conflict,
            bizpack_studio::commands::bizpack_set_local_env,
            bizpack_studio::commands::bizpack_import_routes,
            bizpack_studio::commands::bizpack_import_openapi,
            bizpack_studio::commands::bizpack_import_har_or_curl,
            bizpack_studio::commands::bizpack_rescan_evidence,
            bizpack_studio::commands::bizpack_upload_to_hub
        ])
        .run(tauri::generate_context!())
        .expect("error while running FDE Studio Tauri application");
}
