use std::path::{Component, Path, PathBuf};

/// Hard error code aligned with Enterprise Hub & fde-cli (Spec §6.8).
pub const ERR_PROD_WRITE_FORBIDDEN: &str = "ErrProdWriteForbiddenInLocalMode";

/// Physically blocks any mutation execution targeting a `prod` connector in local FDE Studio mode.
pub fn enforce_local_prod_mutation_guard(
    connector_env: &str,
    is_mutation: bool,
) -> Result<(), String> {
    if is_mutation && connector_env.trim().eq_ignore_ascii_case("prod") {
        return Err(format!(
            "{ERR_PROD_WRITE_FORBIDDEN}: FDE Studio local simulator physically blocks mutation execution against env=\"prod\" connectors. Switch connector env to dev/staging or submit the pack to Hub Admin Console for production approval."
        ));
    }
    Ok(())
}

/// Strictly allowlists external IDE binaries so CustomWidgetSlot scaffold launching cannot be abused for arbitrary command execution.
pub fn resolve_allowed_ide_binary(ide: &str) -> Result<&'static str, String> {
    match ide.trim().to_ascii_lowercase().as_str() {
        "code" | "vscode" | "vs-code" => Ok("code"),
        "cursor" => Ok("cursor"),
        other => Err(format!(
            "Unsupported external IDE '{other}'. Allowed values: 'code' (VS Code) or 'cursor'."
        )),
    }
}

/// Resolves a relative file path inside a local Git pack root, rejecting absolute paths and `..` traversal.
pub fn resolve_safe_pack_file(root: &Path, relative_path: &str) -> Result<PathBuf, String> {
    let rel = Path::new(relative_path);
    if rel.is_absolute() || relative_path.trim().is_empty() {
        return Err(format!(
            "Invalid relative pack file path: '{relative_path}'"
        ));
    }
    for component in rel.components() {
        match component {
            Component::Normal(_) => {}
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => {
                return Err(format!(
                    "Path traversal rejected for pack file: '{relative_path}'"
                ));
            }
        }
    }
    Ok(root.join(rel))
}

/// Builds deterministic argument vectors for the local `fde-cli` sidecar.
pub fn build_validate_args(pack_dir: &str) -> Vec<String> {
    vec!["validate".to_string(), pack_dir.to_string()]
}

pub fn build_eval_cel_args(expr: &str, data_json: &str) -> Vec<String> {
    vec![
        "eval-cel".to_string(),
        "--expr".to_string(),
        expr.to_string(),
        "--data".to_string(),
        data_json.to_string(),
    ]
}

pub fn build_run_pipeline_args(
    pack_dir: &str,
    capability_id: &str,
    input_json: &str,
) -> Vec<String> {
    vec![
        "run-pipeline".to_string(),
        pack_dir.to_string(),
        capability_id.to_string(),
        "--input".to_string(),
        input_json.to_string(),
        "--trace".to_string(),
    ]
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::Path;

    #[test]
    fn blocks_prod_mutation_in_local_mode() {
        let err = enforce_local_prod_mutation_guard("prod", true).unwrap_err();
        assert!(err.contains(ERR_PROD_WRITE_FORBIDDEN));
        let err_upper = enforce_local_prod_mutation_guard("PROD", true).unwrap_err();
        assert!(err_upper.contains(ERR_PROD_WRITE_FORBIDDEN));
    }

    #[test]
    fn allows_dev_staging_mutation_and_readonly_prod_preview() {
        assert!(enforce_local_prod_mutation_guard("dev", true).is_ok());
        assert!(enforce_local_prod_mutation_guard("staging", true).is_ok());
        assert!(enforce_local_prod_mutation_guard("prod", false).is_ok());
    }

    #[test]
    fn allowlists_ide_binaries() {
        assert_eq!(resolve_allowed_ide_binary("code").unwrap(), "code");
        assert_eq!(resolve_allowed_ide_binary("vscode").unwrap(), "code");
        assert_eq!(resolve_allowed_ide_binary("cursor").unwrap(), "cursor");
        assert!(resolve_allowed_ide_binary("sh").is_err());
        assert!(resolve_allowed_ide_binary("code; rm -rf /").is_err());
    }

    #[test]
    fn rejects_path_traversal_in_git_pack() {
        let root = Path::new("/tmp/pack-a");
        assert!(resolve_safe_pack_file(root, "pack.yaml").is_ok());
        assert!(resolve_safe_pack_file(root, "capabilities/replenish.yaml").is_ok());
        assert!(resolve_safe_pack_file(root, "../secret.txt").is_err());
        assert!(resolve_safe_pack_file(root, "/etc/passwd").is_err());
        assert!(resolve_safe_pack_file(root, "").is_err());
    }

    #[test]
    fn builds_expected_fde_cli_args() {
        assert_eq!(
            build_validate_args("/packs/store"),
            vec!["validate", "/packs/store"]
        );
        assert_eq!(
            build_eval_cel_args("draft.discount >= 0.8", "{}"),
            vec![
                "eval-cel",
                "--expr",
                "draft.discount >= 0.8",
                "--data",
                "{}"
            ]
        );
        assert_eq!(
            build_run_pipeline_args("/packs/store", "store.replenish", "{\"store_id\":\"S1\"}"),
            vec![
                "run-pipeline",
                "/packs/store",
                "store.replenish",
                "--input",
                "{\"store_id\":\"S1\"}",
                "--trace"
            ]
        );
    }
}
