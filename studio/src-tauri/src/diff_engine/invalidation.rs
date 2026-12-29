//! Salsa-style content-addressed Early Cutoff & selective reverse hypergraph invalidation (Spec Kit 006 · T031).

use rusqlite::params;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{BTreeSet, HashMap};
use std::path::{Path, PathBuf};

use crate::code_graph::resolve_source_mount_root;
use crate::map_db::{now_rfc3339, MapDb};

use super::field_drift::{
    detect_file_level_and_field_drifts, read_source_file_strict, DriftItemView,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct IncrementalInvalidationRequest {
    pub pack_dir: String,
    pub source_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub changed_files: Option<Vec<String>>,
    /// Optional explicit root path for the upstream source repo (falls back to `sources.locator`).
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub source_root: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct IncrementalInvalidationResponse {
    pub early_cutoff_files: usize,
    pub invalidated_ops: Vec<String>,
    pub stale_capabilities: Vec<String>,
    pub proposals_created: usize,
    #[serde(default)]
    pub changed_files: Vec<String>,
    #[serde(default)]
    pub drift_items: Vec<DriftItemView>,
}

/// Strips single-line (`//`, `#`) and block (`/* ... */`) comments plus formatting whitespace
/// outside single, double, AND JS/TS backtick template string literals, then computes a
/// deterministic SHA-256 semantic signature hash.
pub fn compute_normalized_signature_hash(source: &str) -> String {
    let bytes = source.as_bytes();
    let mut out = String::with_capacity(source.len());
    let mut i = 0usize;
    let mut in_single = false;
    let mut in_double = false;
    let mut in_backtick = false;
    let mut prev_space = true;

    while i < bytes.len() {
        let b = bytes[i];
        if in_single {
            out.push(b as char);
            if b == b'\\' && i + 1 < bytes.len() {
                i += 1;
                out.push(bytes[i] as char);
            } else if b == b'\'' {
                in_single = false;
            }
            prev_space = false;
            i += 1;
            continue;
        }
        if in_double {
            out.push(b as char);
            if b == b'\\' && i + 1 < bytes.len() {
                i += 1;
                out.push(bytes[i] as char);
            } else if b == b'"' {
                in_double = false;
            }
            prev_space = false;
            i += 1;
            continue;
        }
        if in_backtick {
            out.push(b as char);
            if b == b'\\' && i + 1 < bytes.len() {
                i += 1;
                out.push(bytes[i] as char);
            } else if b == b'`' {
                in_backtick = false;
            }
            prev_space = false;
            i += 1;
            continue;
        }
        // Line comment `//` or `#`
        if (b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'/') || b == b'#' {
            while i < bytes.len() && bytes[i] != b'\n' {
                i += 1;
            }
            continue;
        }
        // Block comment `/* ... */`
        if b == b'/' && i + 1 < bytes.len() && bytes[i + 1] == b'*' {
            i += 2;
            while i + 1 < bytes.len() && !(bytes[i] == b'*' && bytes[i + 1] == b'/') {
                i += 1;
            }
            i = (i + 2).min(bytes.len());
            continue;
        }
        if b == b'\'' {
            in_single = true;
            out.push('\'');
            prev_space = false;
            i += 1;
            continue;
        }
        if b == b'"' {
            in_double = true;
            out.push('"');
            prev_space = false;
            i += 1;
            continue;
        }
        if b == b'`' {
            in_backtick = true;
            out.push('`');
            prev_space = false;
            i += 1;
            continue;
        }
        if b.is_ascii_whitespace() {
            if !prev_space {
                out.push(' ');
                prev_space = true;
            }
            i += 1;
            continue;
        }
        out.push(b as char);
        prev_space = false;
        i += 1;
    }

    let trimmed = out.trim();
    hex::encode(Sha256::digest(trimmed.as_bytes()))
}

/// Strictly resolves source root from explicit path, `.fde-local.json`, or `sources.locator`.
/// NEVER silently falls back to `pack_dir` (returns explicit `SOURCE_UNREACHABLE` if missing).
fn resolve_source_root(
    db: &MapDb,
    pack_dir: &Path,
    source_id: &str,
    explicit: Option<&str>,
) -> Result<PathBuf, String> {
    if let Some(root) = explicit.map(str::trim).filter(|s| !s.is_empty()) {
        let pb = PathBuf::from(root);
        if pb.is_dir() {
            return Ok(pb);
        }
        return Err(format!(
            "SOURCE_UNREACHABLE: explicit sourceRoot '{root}' does not exist"
        ));
    }
    if let Ok(pb) = resolve_source_mount_root(pack_dir, Some(source_id)) {
        return Ok(pb);
    }
    let locator: Option<String> = db
        .conn()
        .query_row(
            "SELECT locator FROM sources WHERE source_id = ?1 LIMIT 1",
            params![source_id],
            |r| r.get(0),
        )
        .ok();
    if let Some(loc) = locator.filter(|s| !s.trim().is_empty()) {
        let p = PathBuf::from(&loc);
        if p.is_dir() {
            return Ok(p);
        }
    }
    Err(format!(
        "SOURCE_UNREACHABLE: local mount root for source '{source_id}' not found in .fde-local.json"
    ))
}

fn extract_file_from_symbol_id(from_id: &str) -> String {
    from_id
        .split("::")
        .next()
        .unwrap_or(from_id)
        .trim()
        .replace('\\', "/")
}

/// Runs pull-based incremental invalidation across `dep_hypergraph`:
/// - Unchanged normalized AST/signature hash -> Early Cutoff (zero invalidations).
/// - Changed signature hash -> selectively marks ONLY dependent `operations` & `capabilities` stale,
///   emits `change_proposals`, and preserves unrelated validated capabilities & `locked_fields`.
pub fn run_incremental_invalidation_core(
    req: &IncrementalInvalidationRequest,
) -> Result<IncrementalInvalidationResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;
    run_incremental_invalidation_with_db(&db, req)
}

pub fn run_incremental_invalidation_with_db(
    db: &MapDb,
    req: &IncrementalInvalidationRequest,
) -> Result<IncrementalInvalidationResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let source_root = resolve_source_root(db, pack_dir, &req.source_id, req.source_root.as_deref())?;

    // Load code_symbol -> operation edges scoped to changed_files using pure B-tree PK seeks (no OR LIKE scan).
    let mut symbol_edges: Vec<(String, String, String)> = Vec::new();
    let mut normalized_changed_files: Vec<String> = Vec::new();
    if let Some(ref files) = req.changed_files {
        let mut eq_stmt = db
            .conn()
            .prepare(
                "SELECT from_id, to_id, bound_hash FROM dep_hypergraph
                 WHERE from_kind = 'code_symbol' AND from_id = ?1 AND to_kind = 'operation'",
            )
            .map_err(|e| format!("prepare changed_files eq query: {e}"))?;
        let mut range_stmt = db
            .conn()
            .prepare(
                "SELECT from_id, to_id, bound_hash FROM dep_hypergraph
                 WHERE from_kind = 'code_symbol' AND from_id >= ?1 AND from_id < ?2 AND to_kind = 'operation'",
            )
            .map_err(|e| format!("prepare changed_files range query: {e}"))?;
        for f in files {
            let norm = f.trim().replace('\\', "/").trim_start_matches("./").to_string();
            normalized_changed_files.push(norm.clone());
            if let Ok(rows) = eq_stmt.query_map(params![norm], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
            }) {
                for row in rows.flatten() {
                    symbol_edges.push(row);
                }
            }
            let lo = format!("{norm}::");
            let hi = format!("{norm}:;");
            if let Ok(rows) = range_stmt.query_map(params![lo, hi], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
            }) {
                for row in rows.flatten() {
                    symbol_edges.push(row);
                }
            }
        }
    } else {
        let mut stmt = db
            .conn()
            .prepare(
                "SELECT from_id, to_id, bound_hash FROM dep_hypergraph
                 WHERE from_kind = 'code_symbol' AND to_kind = 'operation'",
            )
            .map_err(|e| format!("prepare all dep query: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
            })
            .map_err(|e| format!("query all dep: {e}"))?;
        for row in rows.flatten() {
            symbol_edges.push(row);
        }
    }

    let mut file_hash_cache: HashMap<String, (String, String)> = HashMap::new();
    let mut early_cutoff_set: BTreeSet<String> = BTreeSet::new();
    let mut invalidated_ops_set: BTreeSet<String> = BTreeSet::new();
    let mut stale_caps_set: BTreeSet<String> = BTreeSet::new();
    let mut drift_items: Vec<DriftItemView> = Vec::new();
    let mut inspected_files: BTreeSet<String> = BTreeSet::new();
    let mut proposals_created = 0usize;
    let now = now_rfc3339();

    for (from_id, op_id, prev_hash) in symbol_edges {
        let rel_file = extract_file_from_symbol_id(&from_id);
        inspected_files.insert(rel_file.clone());
        let (new_hash, content) = if let Some(cached) = file_hash_cache.get(&rel_file) {
            cached.clone()
        } else {
            let content = read_source_file_strict(&source_root, &rel_file)?;
            let h = compute_normalized_signature_hash(&content);
            file_hash_cache.insert(rel_file.clone(), (h.clone(), content.clone()));
            (h, content)
        };

        if new_hash == prev_hash {
            early_cutoff_set.insert(rel_file);
            continue;
        }

        // Field-level CEL drift (`mapping_broken`), `endpoint_removed`, and `endpoint_added`
        drift_items.extend(detect_file_level_and_field_drifts(
            db,
            &req.source_id,
            &rel_file,
            &content,
            &op_id,
        ));

        // Update bound_hash on code_symbol edge
        db.conn()
            .execute(
                "UPDATE dep_hypergraph SET bound_hash = ?1 WHERE from_kind = 'code_symbol' AND from_id = ?2 AND to_kind = 'operation' AND to_id = ?3",
                params![new_hash, from_id, op_id],
            )
            .map_err(|e| format!("update dep_hypergraph bound_hash: {e}"))?;

        // Mark ONLY this operation stale & update derived contract_hash
        let derived_contract = hex::encode(Sha256::digest(format!("{op_id}:{new_hash}").as_bytes()));
        db.conn()
            .execute(
                "UPDATE operations SET evidence_tier = 'stale', upstream_stale = 1, contract_hash = ?1, updated_at = ?2 WHERE op_id = ?3",
                params![derived_contract, now, op_id],
            )
            .map_err(|e| format!("mark operation stale: {e}"))?;
        invalidated_ops_set.insert(op_id.clone());
        drift_items.push(DriftItemView {
            drift_kind: "stale".to_string(),
            op_id: Some(op_id.clone()),
            capability_id: None,
            module_id: None,
            file_path: Some(rel_file.clone()),
            field_path: None,
            summary: format!("Operation '{op_id}' contract signature changed in '{rel_file}'"),
        });

        // Reverse lookup dependent capabilities via indexed dep_hypergraph & capability_operations
        let mut cap_ids: BTreeSet<String> = BTreeSet::new();
        if let Ok(mut s) = db.conn().prepare(
            "SELECT to_id FROM dep_hypergraph WHERE from_kind = 'operation' AND from_id = ?1 AND to_kind = 'capability'",
        ) {
            if let Ok(rows) = s.query_map(params![op_id], |r| r.get::<_, String>(0)) {
                for cid in rows.flatten() {
                    cap_ids.insert(cid);
                }
            }
        }
        if let Ok(mut s) = db
            .conn()
            .prepare("SELECT capability_id FROM capability_operations WHERE op_id = ?1")
        {
            if let Ok(rows) = s.query_map(params![op_id], |r| r.get::<_, String>(0)) {
                for cid in rows.flatten() {
                    cap_ids.insert(cid);
                }
            }
        }

        for cid in cap_ids {
            if stale_caps_set.insert(cid.clone()) {
                // Check if node has manual locked_fields (preserve them; never mutate locked_fields!)
                let locked_flag: i64 = db
                    .conn()
                    .query_row(
                        "SELECT CASE WHEN COALESCE(locked_fields,'[]') != '[]' THEN 1 ELSE 0 END FROM map_nodes WHERE node_id = ?1",
                        params![cid],
                        |r| r.get(0),
                    )
                    .unwrap_or(0);
                let prop_hash = hex::encode(Sha256::digest(
                    format!("{}:{}:{}:{}", req.source_id, op_id, cid, new_hash).as_bytes(),
                ));
                let proposal_id = format!("prop_stale_{}", &prop_hash[..12]);
                let summary = format!(
                    "Upstream contract signature changed in '{rel_file}' affecting operation '{op_id}'; capability '{cid}' marked stale for re-verification"
                );
                let _ = db.conn().execute(
                    r#"
                    INSERT OR REPLACE INTO change_proposals(
                        proposal_id, source_id, domain_id, kind, target_type, target_id,
                        field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                    ) VALUES (?1, ?2, 'ir.invalidation', 'modified', 'capability', ?3, 'contract_hash', ?4, ?5, ?6, ?7, 'pending', ?8)
                    "#,
                    params![
                        proposal_id,
                        req.source_id,
                        cid,
                        summary,
                        serde_json::json!({"prevHash": prev_hash, "opId": op_id}).to_string(),
                        serde_json::json!({"newHash": new_hash, "opId": op_id, "evidenceTier": "stale"}).to_string(),
                        locked_flag,
                        now
                    ],
                );
                proposals_created += 1;
            }
        }
    }

    // Also detect `endpoint_added` for changed files within `module_scope_globs` that had no prior edge
    for f in &normalized_changed_files {
        if !inspected_files.contains(f) {
            if let Ok(content) = read_source_file_strict(&source_root, f) {
                drift_items.extend(detect_file_level_and_field_drifts(
                    db,
                    &req.source_id,
                    f,
                    &content,
                    "",
                ));
            }
        }
    }

    let reported_changed: Vec<String> = if !normalized_changed_files.is_empty() {
        normalized_changed_files
    } else {
        inspected_files.into_iter().collect()
    };

    Ok(IncrementalInvalidationResponse {
        early_cutoff_files: early_cutoff_set.len(),
        invalidated_ops: invalidated_ops_set.into_iter().collect(),
        stale_capabilities: stale_caps_set.into_iter().collect(),
        proposals_created,
        changed_files: reported_changed,
        drift_items,
    })
}
