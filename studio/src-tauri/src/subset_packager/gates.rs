use regex::Regex;
use std::fs;
use std::path::Path;

use crate::git_ops::secret_scan_pack_core;
use crate::map_db::{
    evaluate_node_lighting, load_lighting_context_from_pack, MapDb, CODE_INVALID_ID_OR_DOMAIN,
    CODE_LOCKED_GLOBAL_KB_VIOLATION, CODE_MISSING_PERMISSIONS, CODE_PIPELINE_CONTRACT_ERROR,
    CODE_UNREVIEWED_CHANGES, CODE_WRITE_SAFETY_INCOMPLETE,
};
use crate::widget_build::{scan_widget_bundle_security, MAX_WIDGET_GZIP_BYTES};

use super::types::{LoadedPackAssets, PackageCheck, ReleaseClosurePreview};

pub fn normalize_semver(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim().trim_start_matches('v');
    let re = Regex::new(r"^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$").unwrap();
    if trimmed == "0.0.0-draft" || !re.is_match(trimmed) {
        return Err(format!(
            "Invalid release SemVer '{raw}': expected e.g. '1.0.0' (draft sentinel forbidden)"
        ));
    }
    Ok(trimmed.to_string())
}

pub(crate) struct GateEvaluationResult {
    pub normalized_version: Option<String>,
    pub checks: Vec<PackageCheck>,
    pub errors: Vec<String>,
    pub widget_bundles_to_pack: Vec<(String, Vec<u8>)>,
}

pub(crate) fn evaluate_five_hard_gates(
    pack_dir: &Path,
    version: &str,
    assets: &LoadedPackAssets,
    closure: &ReleaseClosurePreview,
    db: &MapDb,
) -> Result<GateEvaluationResult, String> {
    let ctx = load_lighting_context_from_pack(pack_dir);
    let mut checks: Vec<PackageCheck> = Vec::with_capacity(5);
    let mut errors: Vec<String> = Vec::new();

    // Gate 1: Static contract + SemVer + non-empty subset
    let mut g1_details = Vec::new();
    let semver_res = normalize_semver(version);
    if let Err(ref e) = semver_res {
        g1_details.push(e.clone());
    }
    if closure.included_capabilities.is_empty() {
        g1_details.push("At least one lit capability must be selected for release".to_string());
    }

    let mut g3_details = Vec::new();
    let mut g4_details = Vec::new();

    for cid in &closure.included_capabilities {
        let cap_opt = assets.capabilities.get(cid);
        if cap_opt.is_none() {
            g1_details.push(format!("Capability definition missing for '{cid}'"));
        }
        let node_opt = db.get_node_view(cid)?;
        let (domain_id, title, excluded, review_status, light_state) = match node_opt {
            Some(ref n) => (
                n.domain_id.as_str(),
                n.title.as_str(),
                n.excluded,
                n.review_status.as_str(),
                n.light_state.as_str(),
            ),
            None => (
                cap_opt
                    .and_then(|c| c.get("domain"))
                    .and_then(|v| v.as_str())
                    .unwrap_or("dom.default"),
                cap_opt
                    .and_then(|c| c.get("name"))
                    .and_then(|v| v.as_str())
                    .unwrap_or(cid.as_str()),
                false,
                "unreviewed",
                "warm",
            ),
        };

        let eval = evaluate_node_lighting(
            cid,
            domain_id,
            title,
            excluded,
            review_status,
            light_state,
            cap_opt,
            &ctx,
        );
        for item in &eval.missing {
            match item.code.as_str() {
                CODE_INVALID_ID_OR_DOMAIN
                | CODE_PIPELINE_CONTRACT_ERROR
                | CODE_WRITE_SAFETY_INCOMPLETE => {
                    g1_details.push(format!("[{cid}] {}: {}", item.code, item.message));
                }
                CODE_MISSING_PERMISSIONS | CODE_LOCKED_GLOBAL_KB_VIOLATION => {
                    g3_details.push(format!("[{cid}] {}: {}", item.code, item.message));
                }
                CODE_UNREVIEWED_CHANGES => {
                    g4_details.push(format!("[{cid}] {}: {}", item.code, item.message));
                }
                _ => {
                    g1_details.push(format!("[{cid}] {}: {}", item.code, item.message));
                }
            }
        }
        if excluded || (light_state != "lit" && light_state != "released") {
            g4_details.push(format!(
                "[{cid}] Capability light_state is '{light_state}' (must be 'lit' or 'released')"
            ));
        }
    }

    let g1_ok = g1_details.is_empty();
    if !g1_ok {
        errors.extend(g1_details.iter().cloned());
    }
    checks.push(PackageCheck {
        name: "static_contract".to_string(),
        passed: g1_ok,
        message: Some(if g1_ok {
            "All selected capabilities pass static contract & write-safety validation".to_string()
        } else {
            "Static contract / SemVer / write-safety gate failed".to_string()
        }),
        details: g1_details,
    });

    // Gate 2: Zero-Secret Scan
    let secret_scan = secret_scan_pack_core(pack_dir)?;
    let g2_details: Vec<String> = secret_scan
        .findings
        .iter()
        .filter(|f| !f.file_path.starts_with(".fde/") && !f.file_path.ends_with(".sqlite"))
        .map(|f| format!("[{}] {}", f.rule, f.message))
        .collect();
    let g2_ok = g2_details.is_empty();
    if !g2_ok {
        errors.extend(g2_details.iter().cloned());
    }
    checks.push(PackageCheck {
        name: "secret_scan".to_string(),
        passed: g2_ok,
        message: Some(if g2_ok {
            "Zero leaked secrets or dirty credential files detected".to_string()
        } else {
            "Secret scan detected forbidden credentials in pack files".to_string()
        }),
        details: g2_details,
    });

    // Gate 3: Permissions & Locked Global KB Policy
    let g3_ok = g3_details.is_empty();
    if !g3_ok {
        errors.extend(g3_details.iter().cloned());
    }
    checks.push(PackageCheck {
        name: "permissions_and_global_kb".to_string(),
        passed: g3_ok,
        message: Some(if g3_ok {
            "All permissions declared and locked company global KB policies satisfied".to_string()
        } else {
            "Permission or locked company global KB compliance gate failed".to_string()
        }),
        details: g3_details,
    });

    // Gate 4: Manual Review & Lit Status
    let g4_ok = g4_details.is_empty();
    if !g4_ok {
        errors.extend(g4_details.iter().cloned());
    }
    checks.push(PackageCheck {
        name: "manual_review".to_string(),
        passed: g4_ok,
        message: Some(if g4_ok {
            "Zero unreviewed or unlit capabilities in release subset".to_string()
        } else {
            "Unreviewed or unlit capabilities cannot be released".to_string()
        }),
        details: g4_details,
    });

    // Gate 5: Custom Widget Gzip <= 300KB + SRI + Forbidden API Scan
    let mut g5_details = Vec::new();
    let mut widget_bundles_to_pack: Vec<(String, Vec<u8>)> = Vec::new();
    for sid in &closure.included_surfaces {
        if let Some(surf) = assets.surfaces.get(sid) {
            if let Some(cw) = surf.get("custom_widget") {
                let url = cw.get("url").and_then(|v| v.as_str()).unwrap_or("");
                let declared_sri = cw.get("sri_hash").and_then(|v| v.as_str()).unwrap_or("");
                let max_gz = cw
                    .get("max_gzip_bytes")
                    .and_then(|v| v.as_u64())
                    .map(|n| (n as usize).min(MAX_WIDGET_GZIP_BYTES));

                if let Some(rest) = url.strip_prefix("widget://") {
                    let slot_id = rest.split('/').next().unwrap_or("");
                    let bundle_path = pack_dir
                        .join("widgets")
                        .join(slot_id)
                        .join("dist")
                        .join("bundle.js");
                    if !bundle_path.is_file() {
                        g5_details.push(format!(
                            "[surface:{sid}] Missing built widget bundle '{}'",
                            bundle_path.display()
                        ));
                    } else if let Ok(bytes) = fs::read(&bundle_path) {
                        let scan = scan_widget_bundle_security(&bytes, max_gz)?;
                        if !scan.passed {
                            for e in scan.errors {
                                g5_details.push(format!("[widget:{slot_id}] {e}"));
                            }
                        }
                        if !declared_sri.is_empty() && scan.sri_hash != declared_sri {
                            g5_details.push(format!(
                                "[widget:{slot_id}] SRI mismatch: declared '{declared_sri}' != computed '{}'",
                                scan.sri_hash
                            ));
                        }
                        widget_bundles_to_pack
                            .push((format!("widgets/{slot_id}/dist/bundle.js"), bytes));
                    }
                }
            }
        }
    }
    let g5_ok = g5_details.is_empty();
    if !g5_ok {
        errors.extend(g5_details.iter().cloned());
    }
    checks.push(PackageCheck {
        name: "widget_security_and_sri".to_string(),
        passed: g5_ok,
        message: Some(if g5_ok {
            if widget_bundles_to_pack.is_empty() {
                "No custom widgets referenced".to_string()
            } else {
                format!(
                    "Verified {} custom widget bundle(s) (<=300KB gzip, SRI & API sandbox)",
                    widget_bundles_to_pack.len()
                )
            }
        } else {
            "Custom widget security / gzip budget / SRI gate failed".to_string()
        }),
        details: g5_details,
    });

    Ok(GateEvaluationResult {
        normalized_version: semver_res.ok(),
        checks,
        errors,
        widget_bundles_to_pack,
    })
}
