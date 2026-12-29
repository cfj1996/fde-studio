use serde::{Deserialize, Serialize};
use std::path::{Component, Path, PathBuf};
use url::Url;

pub use crate::guard_allowlist::{
    enforce_live_verify_guard, enforce_redirect_target, is_bare_ip_or_metadata_host,
    is_http_method_mutation, matches_allowed_host, LiveGuardDecision,
};

/// Hard error code aligned with Enterprise Hub & fde-cli (Spec §6.8).
pub const ERR_PROD_WRITE_FORBIDDEN: &str = "ErrProdWriteForbiddenInLocalMode";

/// Error code emitted when a read-only call targets a prod connector/host without `--allow-prod-readonly`.
pub const ERR_PROD_READONLY_CONFIRM_REQUIRED: &str = "ErrProdReadonlyConfirmationRequired";

/// Options passed through to `fde-cli run-pipeline`.
#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RunPipelineCliOptions {
    #[serde(default)]
    pub save: bool,
    #[serde(default)]
    pub allow_prod_readonly: bool,
    #[serde(default)]
    pub override_file: Option<String>,
    #[serde(default)]
    pub perms_json: Option<String>,
    #[serde(default)]
    pub user_id: Option<String>,
    #[serde(default)]
    pub site_id: Option<String>,
}

/// Checks whether a URL's hostname matches any entry in `prod_domain_blocklist`.
/// Supports exact domain matches (`prod.corp.com`), subdomain suffixes (`.prod.corp.com`),
/// and wildcard prefixes (`*.prod.corp.com`) — aligned 1:1 with Go `fde-cli` `isProdBlocklistedURL`.
pub fn is_prod_blocklisted_url(raw_url: &str, blocklist: &[String]) -> bool {
    let trimmed = raw_url.trim();
    if blocklist.is_empty() || trimmed.is_empty() {
        return false;
    }
    let parsed = Url::parse(trimmed).or_else(|_| Url::parse(&format!("https://{trimmed}")));
    let host = match parsed.ok().and_then(|u| u.host_str().map(|h| h.to_ascii_lowercase())) {
        Some(h) if !h.trim().is_empty() => h,
        _ => return false,
    };

    for entry in blocklist {
        let pat = entry.trim().to_ascii_lowercase();
        if pat.is_empty() {
            continue;
        }
        if let Some(suffix) = pat.strip_prefix("*.") {
            if !suffix.is_empty() && (host == suffix || host.ends_with(&format!(".{suffix}"))) {
                return true;
            }
        } else if host == pat || host.ends_with(&format!(".{pat}")) {
            return true;
        }
    }
    false
}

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

/// Physically blocks local mutations when `connector_env == "prod"` OR when an override URL host
/// matches `prod_domain_blocklist` (Review Focus #2).
pub fn enforce_local_prod_mutation_guard_with_override(
    connector_env: &str,
    is_mutation: bool,
    override_url: Option<&str>,
    prod_domain_blocklist: &[String],
) -> Result<(), String> {
    enforce_local_prod_mutation_guard(connector_env, is_mutation)?;

    if is_mutation {
        if let Some(url) = override_url {
            let trimmed = url.trim();
            if !trimmed.is_empty() && is_prod_blocklisted_url(trimmed, prod_domain_blocklist) {
                return Err(format!(
                    "{ERR_PROD_WRITE_FORBIDDEN}: Override URL '{trimmed}' matches prod_domain_blocklist. Local mutations against production hosts are physically forbidden."
                ));
            }
        }
    }
    Ok(())
}

/// Enforces both the physical prod mutation lock and the explicit `--allow-prod-readonly` gate
/// for read-only previews targeting `env == "prod"` or a blocklisted prod host.
pub fn enforce_local_prod_guard_with_override(
    connector_env: &str,
    is_mutation: bool,
    allow_prod_readonly: bool,
    override_url: Option<&str>,
    prod_domain_blocklist: &[String],
) -> Result<(), String> {
    enforce_local_prod_mutation_guard_with_override(
        connector_env,
        is_mutation,
        override_url,
        prod_domain_blocklist,
    )?;

    let is_prod_target = connector_env.trim().eq_ignore_ascii_case("prod")
        || override_url
            .map(|u| is_prod_blocklisted_url(u, prod_domain_blocklist))
            .unwrap_or(false);

    if is_prod_target && !is_mutation && !allow_prod_readonly {
        return Err(format!(
            "{ERR_PROD_READONLY_CONFIRM_REQUIRED}: Refusing to invoke prod read-only connector/host in local mode without explicit --allow-prod-readonly confirmation."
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

/// Builds deterministic argument vectors for `fde-cli validate <packDir>` (backward-compatible default).
pub fn build_validate_args(pack_dir: &str) -> Vec<String> {
    vec!["validate".to_string(), pack_dir.to_string()]
}

/// Builds deterministic argument vectors for `fde-cli validate <packDir> [--draft] [--format json|text]`.
pub fn build_validate_args_with_options(
    pack_dir: &str,
    draft: bool,
    format: Option<&str>,
) -> Vec<String> {
    let mut args = vec!["validate".to_string(), pack_dir.to_string()];
    if draft {
        args.push("--draft".to_string());
    }
    if let Some(fmt) = format.map(str::trim).filter(|s| !s.is_empty()) {
        args.push("--format".to_string());
        args.push(fmt.to_string());
    }
    args
}

/// Builds deterministic argument vectors for `fde-cli eval-cel`.
pub fn build_eval_cel_args(expr: &str, data_json: &str) -> Vec<String> {
    vec![
        "eval-cel".to_string(),
        "--expr".to_string(),
        expr.to_string(),
        "--data".to_string(),
        data_json.to_string(),
    ]
}

/// Builds deterministic argument vectors for `fde-cli eval-cel` with explicit `--kind`.
pub fn build_eval_cel_args_with_kind(
    expr: &str,
    data_json: &str,
    kind: Option<&str>,
) -> Vec<String> {
    let mut args = build_eval_cel_args(expr, data_json);
    if let Some(k) = kind.map(str::trim).filter(|s| !s.is_empty()) {
        args.push("--kind".to_string());
        args.push(k.to_string());
    }
    args
}

/// Builds deterministic argument vectors for `fde-cli run-pipeline` (backward-compatible default).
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

/// Builds deterministic argument vectors for `fde-cli run-pipeline` with full local-override,
/// permission simulation, save, and prod-readonly flags.
pub fn build_run_pipeline_args_with_options(
    pack_dir: &str,
    capability_id: &str,
    input_json: &str,
    opts: &RunPipelineCliOptions,
) -> Vec<String> {
    let mut args = build_run_pipeline_args(pack_dir, capability_id, input_json);
    if opts.save {
        args.push("--save".to_string());
    }
    if opts.allow_prod_readonly {
        args.push("--allow-prod-readonly".to_string());
    }
    if let Some(ref ov) = opts.override_file {
        let trimmed = ov.trim();
        if !trimmed.is_empty() {
            args.push("--override-file".to_string());
            args.push(trimmed.to_string());
        }
    }
    if let Some(ref perms) = opts.perms_json {
        let trimmed = perms.trim();
        if !trimmed.is_empty() {
            args.push("--perms".to_string());
            args.push(trimmed.to_string());
        }
    }
    if let Some(ref uid) = opts.user_id {
        let trimmed = uid.trim();
        if !trimmed.is_empty() {
            args.push("--user-id".to_string());
            args.push(trimmed.to_string());
        }
    }
    if let Some(ref sid) = opts.site_id {
        let trimmed = sid.trim();
        if !trimmed.is_empty() {
            args.push("--site-id".to_string());
            args.push(trimmed.to_string());
        }
    }
    args
}

/// Builds deterministic argument vectors for `fde-cli package <packDir> --out <tar.gz> [--widget-dist-dir <dir>]`.
pub fn build_package_args(
    pack_dir: &str,
    out_path: &str,
    widget_dist_dir: Option<&str>,
) -> Vec<String> {
    let mut args = vec![
        "package".to_string(),
        pack_dir.to_string(),
        "--out".to_string(),
        out_path.to_string(),
    ];
    if let Some(dir) = widget_dist_dir.map(str::trim).filter(|s| !s.is_empty()) {
        args.push("--widget-dist-dir".to_string());
        args.push(dir.to_string());
    }
    args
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
    fn blocks_dev_connector_mutation_when_override_url_matches_prod_blocklist() {
        let blocklist = vec![
            "*.prod.corp.internal".to_string(),
            "api.production.example.com".to_string(),
        ];

        // Review Focus #2: dev connector overridden to prod host must still trip physical prod-write lock
        let err_wild = enforce_local_prod_mutation_guard_with_override(
            "dev",
            true,
            Some("https://mall.prod.corp.internal:8443/v1"),
            &blocklist,
        )
        .unwrap_err();
        assert!(err_wild.contains(ERR_PROD_WRITE_FORBIDDEN));

        let err_exact = enforce_local_prod_mutation_guard_with_override(
            "dev",
            true,
            Some("https://api.production.example.com/orders"),
            &blocklist,
        )
        .unwrap_err();
        assert!(err_exact.contains(ERR_PROD_WRITE_FORBIDDEN));

        // Non-blocklisted localhost/dev override is allowed for mutations
        assert!(enforce_local_prod_mutation_guard_with_override(
            "dev",
            true,
            Some("http://localhost:8080"),
            &blocklist
        )
        .is_ok());

        // Read-only query to prod requires allow_prod_readonly
        let err_ro = enforce_local_prod_guard_with_override(
            "dev",
            false,
            false,
            Some("https://mall.prod.corp.internal/v1"),
            &blocklist,
        )
        .unwrap_err();
        assert!(err_ro.contains(ERR_PROD_READONLY_CONFIRM_REQUIRED));

        assert!(enforce_local_prod_guard_with_override(
            "dev",
            false,
            true,
            Some("https://mall.prod.corp.internal/v1"),
            &blocklist,
        )
        .is_ok());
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
            build_validate_args_with_options("/packs/store", true, Some("json")),
            vec!["validate", "/packs/store", "--draft", "--format", "json"]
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
            build_eval_cel_args_with_kind("draft.discount >= 0.8", "{}", Some("bool")),
            vec![
                "eval-cel",
                "--expr",
                "draft.discount >= 0.8",
                "--data",
                "{}",
                "--kind",
                "bool"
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
        assert_eq!(
            build_run_pipeline_args_with_options(
                "/packs/store",
                "order.refund",
                "{\"order_id\":\"O1\"}",
                &RunPipelineCliOptions {
                    save: true,
                    allow_prod_readonly: true,
                    override_file: Some("/packs/store/.fde-local.json".to_string()),
                    perms_json: Some("[\"mall-api::order:refund\"]".to_string()),
                    user_id: Some("fde-01".to_string()),
                    site_id: Some("SITE-1".to_string()),
                }
            ),
            vec![
                "run-pipeline",
                "/packs/store",
                "order.refund",
                "--input",
                "{\"order_id\":\"O1\"}",
                "--trace",
                "--save",
                "--allow-prod-readonly",
                "--override-file",
                "/packs/store/.fde-local.json",
                "--perms",
                "[\"mall-api::order:refund\"]",
                "--user-id",
                "fde-01",
                "--site-id",
                "SITE-1",
            ]
        );
        assert_eq!(
            build_package_args("/packs/store", "/tmp/store.fdepack.tar.gz", Some("/tmp/widgets")),
            vec![
                "package",
                "/packs/store",
                "--out",
                "/tmp/store.fdepack.tar.gz",
                "--widget-dist-dir",
                "/tmp/widgets",
            ]
        );
    }
}
