//! Field-level CEL dependency extraction (`steps.<id>.<field_path>`) and drift classification
//! (`stale`, `endpoint_removed`, `endpoint_added`, `mapping_broken`, `source_unreachable`) for Spec 008.

use regex::Regex;
use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::{BTreeSet, HashMap};
use std::fs;
use std::path::Path;
use std::sync::OnceLock;

use crate::map_db::{CapabilityIR, MapDb};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DriftItemView {
    pub drift_kind: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub op_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub capability_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub module_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub file_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub field_path: Option<String>,
    pub summary: String,
}

fn cel_step_field_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"\bsteps\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_.\[\]]+)").unwrap())
}

/// Extracts all `(step_id, field_path)` references matching `steps.<id>.<field_path>` from arbitrary text/JSON.
pub fn extract_cel_step_field_refs(text: &str) -> Vec<(String, String)> {
    let mut seen = BTreeSet::new();
    for caps in cel_step_field_re().captures_iter(text) {
        let step_id = caps[1].to_string();
        let field_path = caps[2].trim_end_matches('.').to_string();
        if !step_id.is_empty() && !field_path.is_empty() {
            seen.insert((step_id, field_path));
        }
    }
    seen.into_iter().collect()
}

/// Parses CEL `steps.<id>.<field_path>` across a `CapabilityIR` and persists field-level edges
/// into `dep_field_edges` for precision `mapping_broken` vs Early Cutoff drift detection.
pub fn sync_capability_cel_field_edges(db: &MapDb, cap: &CapabilityIR) -> Result<usize, String> {
    let mut step_to_op: HashMap<String, String> = HashMap::new();
    if let Some(steps) = cap
        .query_pipeline
        .as_ref()
        .and_then(|q| q.get("steps"))
        .and_then(|v| v.as_array())
    {
        for s in steps {
            let sid = s.get("id").and_then(|v| v.as_str()).unwrap_or("");
            let oid = s.get("op_id").and_then(|v| v.as_str()).unwrap_or("");
            if !sid.is_empty() && !oid.is_empty() {
                step_to_op.insert(sid.to_string(), oid.to_string());
            }
        }
    }
    let fallback_op = cap
        .operation_dependencies
        .first()
        .map(|d| d.op_id.clone())
        .unwrap_or_default();

    let raw = serde_json::to_string(cap).unwrap_or_default();
    let refs = extract_cel_step_field_refs(&raw);

    db.conn()
        .execute(
            "DELETE FROM dep_field_edges WHERE capability_id = ?1",
            params![cap.id],
        )
        .map_err(|e| format!("clear dep_field_edges: {e}"))?;

    let mut count = 0usize;
    let mut stmt = db
        .conn()
        .prepare(
            "INSERT OR REPLACE INTO dep_field_edges(capability_id, step_id, op_id, field_path, relation, bound_hash) VALUES (?1,?2,?3,?4,'reads_field',?5)",
        )
        .map_err(|e| format!("prepare dep_field_edges: {e}"))?;

    for (step_id, field_path) in refs {
        let op_id = step_to_op
            .get(&step_id)
            .cloned()
            .unwrap_or_else(|| fallback_op.clone());
        if op_id.is_empty() {
            continue;
        }
        let bound_hash = db
            .get_operation_ir(&op_id)
            .ok()
            .flatten()
            .map(|o| o.contract_hash)
            .unwrap_or_default();
        stmt.execute(params![cap.id, step_id, op_id, field_path, bound_hash])
            .map_err(|e| format!("insert dep_field_edge: {e}"))?;
        count += 1;
    }
    Ok(count)
}

/// Checks whether a glob pattern like `src/pages/goods/**` matches a normalized forward-slash file path.
pub fn glob_matches_rel_path(glob: &str, rel_path: &str) -> bool {
    let g = glob.trim().replace('\\', "/").trim_start_matches("./").to_string();
    let p = rel_path.trim().replace('\\', "/").trim_start_matches("./").to_string();
    if let Some(prefix) = g.strip_suffix("/**") {
        p == prefix || p.starts_with(&format!("{prefix}/"))
    } else if let Some(prefix) = g.strip_suffix("/*") {
        if let Some(rest) = p.strip_prefix(&format!("{prefix}/")) {
            !rest.contains('/')
        } else {
            false
        }
    } else {
        p == g
    }
}

/// Inspects an updated source file against previously indexed paths and CEL `dep_field_edges`:
/// - `endpoint_removed`: op's `norm_path` is no longer present in the updated source file.
/// - `mapping_broken`: a CEL-referenced `field_path` leaf identifier is no longer present in the file.
/// - `endpoint_added`: new endpoint discovered inside an enrolled module's `module_scope_globs`.
pub fn detect_file_level_and_field_drifts(
    db: &MapDb,
    source_id: &str,
    rel_file: &str,
    updated_content: &str,
    affected_op_id: &str,
) -> Vec<DriftItemView> {
    let mut drifts = Vec::new();
    let norm_file = rel_file.replace('\\', "/");
    let content_lower = updated_content.to_ascii_lowercase();

    if !affected_op_id.is_empty() {
        if let Ok(Some(op)) = db.get_operation_ir(affected_op_id) {
            let static_anchor = op
                .norm_path
                .split("/{")
                .next()
                .unwrap_or(&op.norm_path)
                .to_ascii_lowercase();
            if !static_anchor.is_empty() && static_anchor != "/" && !content_lower.contains(&static_anchor) {
                drifts.push(DriftItemView {
                    drift_kind: "endpoint_removed".to_string(),
                    op_id: Some(op.op_id.clone()),
                    capability_id: None,
                    module_id: None,
                    file_path: Some(norm_file.clone()),
                    field_path: None,
                    summary: format!(
                        "Endpoint '{}' no longer found in updated source '{}'",
                        op.norm_path, norm_file
                    ),
                });
            }
        }

        // Check CEL field-level dependencies in `dep_field_edges`
        if let Ok(mut stmt) = db.conn().prepare(
            "SELECT capability_id, field_path FROM dep_field_edges WHERE op_id = ?1",
        ) {
            if let Ok(rows) = stmt.query_map(params![affected_op_id], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))
            }) {
                for (cap_id, field_path) in rows.flatten() {
                    let leaf = field_path.rsplit('.').next().unwrap_or(&field_path);
                    let leaf_clean = leaf.split('[').next().unwrap_or(leaf);
                    if !leaf_clean.is_empty() && !updated_content.contains(leaf_clean) {
                        drifts.push(DriftItemView {
                            drift_kind: "mapping_broken".to_string(),
                            op_id: Some(affected_op_id.to_string()),
                            capability_id: Some(cap_id.clone()),
                            module_id: None,
                            file_path: Some(norm_file.clone()),
                            field_path: Some(field_path.clone()),
                            summary: format!(
                                "CEL field reference 'steps.*.{}' (leaf '{}') missing in '{}'; mapping broken for '{}'",
                                field_path, leaf_clean, norm_file, cap_id
                            ),
                        });
                    }
                }
            }
        }
    }

    // Detect `endpoint_added` ONLY when an enrolled module's `module_scope_globs` matches `norm_file`
    let matching_modules: Vec<String> = {
        let mut mods = Vec::new();
        if let Ok(mut s) = db
            .conn()
            .prepare("SELECT module_id, source_globs_json FROM enrolled_modules")
        {
            if let Ok(rows) = s.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?))) {
                for (mid, globs_j) in rows.flatten() {
                    let globs: Vec<String> = serde_json::from_str(&globs_j).unwrap_or_default();
                    if globs.iter().any(|g| glob_matches_rel_path(g, &norm_file)) {
                        mods.push(mid);
                    }
                }
            }
        }
        mods
    };
    if !matching_modules.is_empty() {
        let ext = Path::new(&norm_file)
            .extension()
            .and_then(|e| e.to_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        if matches!(ext.as_str(), "js" | "ts" | "jsx" | "tsx" | "vue" | "go" | "java") {
            let extracted = crate::ingestion::repo_fact_extract::extract_facts_from_source_file(
                source_id,
                &norm_file,
                &ext,
                updated_content,
            );
            let mut known_paths: BTreeSet<String> = BTreeSet::new();
            if let Ok(mut s) = db.conn().prepare("SELECT norm_path FROM operations") {
                if let Ok(rows) = s.query_map([], |r| r.get::<_, String>(0)) {
                    known_paths.extend(rows.flatten());
                }
            }
            for f in extracted {
                if f.fact_type == "endpoint" {
                    if let Some(p) = f.payload_json.get("path").and_then(|v| v.as_str()) {
                        let np = crate::code_graph::normalize_http_path(p);
                        if np != "/" && !known_paths.contains(&np) {
                            for mid in &matching_modules {
                                drifts.push(DriftItemView {
                                    drift_kind: "endpoint_added".to_string(),
                                    op_id: None,
                                    capability_id: None,
                                    module_id: Some(mid.clone()),
                                    file_path: Some(norm_file.clone()),
                                    field_path: None,
                                    summary: format!(
                                        "New endpoint '{}' discovered inside enrolled module '{}' scope ({})",
                                        np, mid, norm_file
                                    ),
                                });
                            }
                        }
                    }
                }
            }
        }
    }

    drifts
}

/// Checks if a file exists inside `source_root`; returns explicit `SOURCE_UNREACHABLE` if `source_root` missing.
pub fn read_source_file_strict(source_root: &Path, rel_file: &str) -> Result<String, String> {
    if !source_root.is_dir() {
        return Err(format!(
            "SOURCE_UNREACHABLE: source root '{}' does not exist",
            source_root.display()
        ));
    }
    let norm = rel_file.replace('\\', "/");
    let full = source_root.join(&norm);
    Ok(fs::read_to_string(&full).unwrap_or_default())
}
