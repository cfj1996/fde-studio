pub mod guard;

use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

use guard::{
    build_eval_cel_args, build_run_pipeline_args, build_validate_args,
    enforce_local_prod_mutation_guard, resolve_allowed_ide_binary, resolve_safe_pack_file,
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

/// Runs `fde-cli validate <packDir>` locally with zero external backend dependency.
#[tauri::command]
pub fn fde_cli_validate(pack_dir: String) -> Result<SidecarCommandResult, String> {
    let args = build_validate_args(&pack_dir);
    execute_fde_cli(&args)
}

/// Runs `fde-cli eval-cel --expr <expr> --data <dataJson>` locally using real google/cel-go.
#[tauri::command]
pub fn fde_cli_eval_cel(expr: String, data_json: String) -> Result<SidecarCommandResult, String> {
    let args = build_eval_cel_args(&expr, &data_json);
    execute_fde_cli(&args)
}

/// Runs `fde-cli run-pipeline <packDir> <capabilityId> --input <inputJson> --trace`.
/// Hard-blocks any mutation execution targeting an `env == "prod"` connector BEFORE invoking fde-cli.
#[tauri::command]
pub fn fde_cli_run_pipeline(
    pack_dir: String,
    capability_id: String,
    input_json: String,
    connector_env: String,
    is_mutation: bool,
) -> Result<SidecarCommandResult, String> {
    enforce_local_prod_mutation_guard(&connector_env, is_mutation)?;
    let args = build_run_pipeline_args(&pack_dir, &capability_id, &input_json);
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
        if path.is_dir() {
            if path.file_name().and_then(|n| n.to_str()) == Some(".git") {
                continue;
            }
            collect_pack_files(root, &path, out)?;
        } else if path.is_file() {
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

/// Reads all text YAML/JSON files in a local Git pack directory.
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
            fs::create_dir_all(parent)
                .map_err(|e| format!("Failed to create parent dir '{}': {e}", parent.display()))?;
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

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![
            fde_cli_validate,
            fde_cli_eval_cel,
            fde_cli_run_pipeline,
            read_local_git_pack,
            write_local_git_pack,
            launch_external_ide
        ])
        .run(tauri::generate_context!())
        .expect("error while running FDE Studio Tauri application");
}
