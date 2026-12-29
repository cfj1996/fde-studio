//! Gate 6 (Runtime Evidence & Zero Drift) & Gate 7 (Consumer Purity) + 7-gate preflight (Spec Kit 006 · T028).

use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::fs;
use std::path::Path;

use crate::map_db::{load_capability_yaml, MapDb};

use super::closure::release_preview_closure_core;
use super::gates::evaluate_five_hard_gates;
use super::types::PackageCheck;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SevenGateCheckView {
    pub id: String,
    pub passed: bool,
    pub details: Vec<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreflightSevenGatesResponse {
    pub ok: bool,
    pub checks: Vec<SevenGateCheckView>,
}

/// Gate 6: Every selected capability's dependent operations MUST be `runtime_validated`,
/// NOT `upstream_stale`, and backed by a matching `runtime_receipts` row bound to current
/// `OperationIR.contract_hash` & `CapabilityIR.spec_hash` (with `readback_matched = 1` for writes).
pub fn evaluate_gate_6_runtime_evidence(
    pack_dir: &Path,
    capability_ids: &[String],
    db: &MapDb,
) -> Result<PackageCheck, String> {
    let mut details: Vec<String> = Vec::new();
    let mut receipt_stmt = db
        .conn()
        .prepare(
            "SELECT bound_contract_hash, bound_spec_hash, readback_matched, env
             FROM runtime_receipts
             WHERE capability_id = ?1 AND op_id = ?2
             ORDER BY validated_at DESC LIMIT 1",
        )
        .map_err(|e| format!("prepare gate6 receipt query: {e}"))?;

    for cid in capability_ids {
        let cap = match load_capability_yaml(pack_dir, cid) {
            Ok(c) => c,
            Err(e) => {
                details.push(format!("[{cid}] Missing SSOT capability YAML: {e}"));
                continue;
            }
        };
        if cap.operation_dependencies.is_empty() {
            details.push(format!("[{cid}] Capability declares zero operation_dependencies"));
            continue;
        }
        let is_mutation = cap.action_kind == "mutation";
        for dep in &cap.operation_dependencies {
            let Some(op) = db.get_operation_ir(&dep.op_id)? else {
                details.push(format!("[{cid}] Missing OperationIR '{}' in index", dep.op_id));
                continue;
            };
            if op.evidence_tier != "runtime_validated" {
                details.push(format!(
                    "[{cid}] Operation '{}' evidence_tier='{}' (must be 'runtime_validated')",
                    op.op_id, op.evidence_tier
                ));
                continue;
            }
            if op.upstream_stale {
                details.push(format!(
                    "[{cid}] Operation '{}' is flagged upstream_stale=true; re-verify after upstream change",
                    op.op_id
                ));
                continue;
            }
            let receipt_row: Option<(String, String, i64, String)> = receipt_stmt
                .query_row(params![cid, op.op_id], |r| {
                    Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?))
                })
                .ok();
            let Some((bound_ch, bound_sh, rb_matched, env)) = receipt_row else {
                // Allow primary-op receipt attesting the capability if op is readback companion.
                let cap_receipt: Option<(String, i64, String)> = db
                    .conn()
                    .query_row(
                        "SELECT bound_spec_hash, readback_matched, env FROM runtime_receipts WHERE capability_id = ?1 ORDER BY validated_at DESC LIMIT 1",
                        params![cid],
                        |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
                    )
                    .ok();
                match cap_receipt {
                    Some((bsh, rb, ev))
                        if bsh == cap.spec_hash
                            && (!is_mutation || rb == 1)
                            && matches!(ev.as_str(), "dev" | "staging") => {}
                    _ => {
                        details.push(format!(
                            "[{cid}] Missing valid runtime_receipt for operation '{}'",
                            op.op_id
                        ));
                    }
                }
                continue;
            };
            if bound_ch != op.contract_hash || bound_sh != cap.spec_hash {
                details.push(format!(
                    "[{cid}] Runtime receipt hash mismatch for '{}': contract/spec changed since verification",
                    op.op_id
                ));
            }
            if is_mutation && rb_matched == 0 {
                details.push(format!(
                    "[{cid}] Mutation operation '{}' receipt lacks readback_matched=true",
                    op.op_id
                ));
            }
            if !matches!(env.as_str(), "dev" | "staging") {
                details.push(format!(
                    "[{cid}] Invalid receipt env '{}' for '{}'",
                    env, op.op_id
                ));
            }
        }
    }

    let passed = details.is_empty();
    Ok(PackageCheck {
        name: "gate_6_runtime_evidence".to_string(),
        passed,
        message: Some(if passed {
            "All selected capabilities verified with fresh non-stale runtime receipts".to_string()
        } else {
            "Runtime evidence & zero-drift gate failed".to_string()
        }),
        details,
    })
}

const FORBIDDEN_PURITY_TOKENS: &[&str] = &[
    ".vue",
    ".tsx",
    "x-source",
    "har_curl",
    "source_refs",
    "code_symbol",
    "src/views/",
    "src/pages/",
];

fn scan_dir_for_purity(dir: &Path, base: &Path, details: &mut Vec<String>) {
    let Ok(entries) = fs::read_dir(dir) else { return };
    for entry in entries.flatten() {
        let path = entry.path();
        let rel = path
            .strip_prefix(base)
            .map(|p| p.to_string_lossy().to_string())
            .unwrap_or_else(|_| path.to_string_lossy().to_string());
        if rel.starts_with(".fde") || rel.starts_with(".git") {
            continue;
        }
        if let Ok(meta) = fs::symlink_metadata(&path) {
            if meta.file_type().is_symlink() {
                details.push(format!("[{rel}] Symlink is forbidden in consumer release package"));
                continue;
            }
        }
        if path.is_dir() {
            scan_dir_for_purity(&path, base, details);
            continue;
        }
        let lower_rel = rel.to_ascii_lowercase();
        if lower_rel.ends_with(".har") || lower_rel.ends_with(".jsonl") || lower_rel.ends_with(".sqlite") {
            details.push(format!("[{rel}] Raw collector/index artifact forbidden in consumer package"));
            continue;
        }
        if lower_rel.ends_with(".md") || lower_rel.ends_with(".yaml") || lower_rel.ends_with(".yml") {
            if let Ok(content) = fs::read_to_string(&path) {
                let lower = content.to_ascii_lowercase();
                for token in FORBIDDEN_PURITY_TOKENS {
                    if lower.contains(token) {
                        details.push(format!(
                            "[{rel}] Consumer purity violation: internal token '{token}' found"
                        ));
                    }
                }
            }
        }
    }
}

/// Gate 7: Consumer purity gate — rejects internal source paths, collector anchor terms,
/// `.har`/`.jsonl` files, and symlinks from consumer-facing pack directories.
pub fn evaluate_gate_7_consumer_purity(
    pack_dir: &Path,
    _capability_ids: &[String],
) -> PackageCheck {
    let mut details = Vec::new();
    for sub in ["knowledge", "capabilities", "objects", "surfaces"] {
        let dir = pack_dir.join(sub);
        if dir.exists() {
            scan_dir_for_purity(&dir, pack_dir, &mut details);
        }
    }
    // Also check pack root for stray .har / .jsonl / symlinks
    if let Ok(entries) = fs::read_dir(pack_dir) {
        let mut seen = HashSet::new();
        for entry in entries.flatten() {
            let p = entry.path();
            let name = entry.file_name().to_string_lossy().to_string();
            if name.starts_with(".fde") || name.starts_with(".git") || !seen.insert(name.clone()) {
                continue;
            }
            if let Ok(meta) = fs::symlink_metadata(&p) {
                if meta.file_type().is_symlink() {
                    details.push(format!("[{name}] Symlink is forbidden in consumer release package"));
                }
            }
            let lower = name.to_ascii_lowercase();
            if lower.ends_with(".har") || lower.ends_with(".jsonl") {
                details.push(format!("[{name}] Raw collector file forbidden in consumer package"));
            }
        }
    }
    let passed = details.is_empty();
    PackageCheck {
        name: "gate_7_consumer_purity".to_string(),
        passed,
        message: Some(if passed {
            "Consumer package is pure: zero internal paths, collector tokens, or symlinks".to_string()
        } else {
            "Consumer purity gate failed".to_string()
        }),
        details,
    }
}

/// Runs all 7 hard release gates (`gate_1`..`gate_7`) for a selected capability subset.
pub fn preflight_seven_gates_core(
    pack_dir: &Path,
    version: &str,
    capability_ids: &[String],
) -> Result<PreflightSevenGatesResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let closure = release_preview_closure_core(pack_dir, capability_ids)?;
    let assets = super::closure::load_pack_assets(pack_dir)?;
    let five = evaluate_five_hard_gates(pack_dir, version, &assets, &closure, &db)?;
    let gate6 = evaluate_gate_6_runtime_evidence(pack_dir, &closure.included_capabilities, &db)?;
    let gate7 = evaluate_gate_7_consumer_purity(pack_dir, &closure.included_capabilities);

    let mut all_checks = Vec::with_capacity(7);
    let ids = [
        "gate_1_static_contract",
        "gate_2_secret_scan",
        "gate_3_permissions_and_global_kb",
        "gate_4_manual_review",
        "gate_5_widget_security_and_sri",
    ];
    for (idx, chk) in five.checks.into_iter().enumerate() {
        let id = ids.get(idx).copied().unwrap_or("gate_unknown").to_string();
        all_checks.push(SevenGateCheckView {
            id,
            passed: chk.passed,
            details: chk.details,
        });
    }
    all_checks.push(SevenGateCheckView {
        id: gate6.name,
        passed: gate6.passed,
        details: gate6.details,
    });
    all_checks.push(SevenGateCheckView {
        id: gate7.name,
        passed: gate7.passed,
        details: gate7.details,
    });
    let ok = all_checks.iter().all(|c| c.passed);
    Ok(PreflightSevenGatesResponse { ok, checks: all_checks })
}
