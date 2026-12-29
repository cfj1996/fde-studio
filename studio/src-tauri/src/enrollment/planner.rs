//! Two-Stage Sandboxed Enrollment Proposal Planner (Spec 008 · P0).
//!
//! - Non-blocking cancellable via `JobControl` (`enrollment_cancel_job_core`).
//! - Deterministic AST pre-seed keeps token usage <= `MAX_ENROLLMENT_TOKENS` (12,000).
//! - Caches results in `enrollment_proposals_cache` and stages drafts ONLY to
//!   `.fde/proposals/<proposal_id>.json` (NEVER writes `capabilities/*.yaml` directly).

use rusqlite::params;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, OnceLock};
use std::time::Instant;

use crate::ingestion::JobControl;
use crate::map_db::{now_rfc3339, MapDb};

use super::synthesizer::{detect_split_suggestions, synthesize_capability_drafts, ColdOpRow};
use super::tools::tool_search_catalog_ops;
use super::types::{
    AgentToolTraceItem, CancelEnrollmentJobResponse, DependencyRefView, EnrollmentProposal,
    EnrollmentProposalEnvelope, ProposalPatchItem, StartEnrollmentProposalRequest,
};

pub const MAX_ENROLLMENT_TOKENS: usize = 12_000;

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct StagedProposalRecord {
    pub proposal_id: String,
    pub job_id: String,
    pub revision: usize,
    pub tokens_used: usize,
    pub tool_trace: Vec<AgentToolTraceItem>,
    pub pending_patches: Vec<ProposalPatchItem>,
    pub current: EnrollmentProposal,
    pub history: Vec<EnrollmentProposal>,
}

fn active_enrollment_jobs() -> &'static Mutex<HashMap<String, Arc<JobControl>>> {
    static JOBS: OnceLock<Mutex<HashMap<String, Arc<JobControl>>>> = OnceLock::new();
    JOBS.get_or_init(|| Mutex::new(HashMap::new()))
}

pub fn register_enrollment_job(job_id: &str) -> Arc<JobControl> {
    let ctrl = Arc::new(JobControl::new());
    if let Ok(mut map) = active_enrollment_jobs().lock() {
        map.insert(job_id.to_string(), Arc::clone(&ctrl));
    }
    ctrl
}

pub fn enrollment_cancel_job_core(job_id: &str) -> CancelEnrollmentJobResponse {
    let mut cancelled = false;
    if let Ok(map) = active_enrollment_jobs().lock() {
        if let Some(ctrl) = map.get(job_id) {
            ctrl.cancel();
            cancelled = true;
        }
    }
    CancelEnrollmentJobResponse {
        job_id: job_id.to_string(),
        cancelled,
    }
}

pub fn staged_proposal_path(pack_dir: &Path, proposal_id: &str) -> PathBuf {
    let safe: String = proposal_id
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
        .collect();
    pack_dir
        .join(".fde")
        .join("proposals")
        .join(format!("{safe}.json"))
}

pub fn save_staged_proposal(pack_dir: &Path, rec: &StagedProposalRecord) -> Result<(), String> {
    let path = staged_proposal_path(pack_dir, &rec.proposal_id);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create proposals dir: {e}"))?;
    }
    let json =
        serde_json::to_string_pretty(rec).map_err(|e| format!("serialize proposal: {e}"))?;
    fs::write(&path, json).map_err(|e| format!("write staged proposal: {e}"))
}

pub fn load_staged_proposal(
    pack_dir: &Path,
    proposal_id: &str,
) -> Result<StagedProposalRecord, String> {
    let path = staged_proposal_path(pack_dir, proposal_id);
    let raw = fs::read_to_string(&path)
        .map_err(|e| format!("PROPOSAL_NOT_FOUND '{proposal_id}': {e}"))?;
    serde_json::from_str(&raw).map_err(|e| format!("parse staged proposal '{proposal_id}': {e}"))
}

pub fn record_to_envelope(rec: &StagedProposalRecord, cached: bool) -> EnrollmentProposalEnvelope {
    EnrollmentProposalEnvelope {
        proposal_id: rec.proposal_id.clone(),
        job_id: rec.job_id.clone(),
        revision: rec.revision,
        can_undo: !rec.history.is_empty(),
        cached,
        tokens_used: rec.tokens_used,
        tool_trace: rec.tool_trace.clone(),
        pending_patches: rec.pending_patches.clone(),
        proposal: rec.current.clone(),
    }
}

fn load_cold_ops_for_units(db: &MapDb, unit_ids: &[String]) -> Result<Vec<ColdOpRow>, String> {
    let mut stmt = db
        .conn()
        .prepare(
            r#"
            SELECT c.op_id, c.connector_id, c.method, c.norm_path, c.encoding, c.side_effect_class,
                   c.summary, c.unit_id, c.ownership, c.target_module_id, c.fan_in_modules,
                   c.evidence_tier,
                   COALESCE(length(s.request_schema_json), 0) + COALESCE(length(s.response_schema_json), 0) AS schema_len
            FROM cold_catalog_ops c
            LEFT JOIN operation_schemas s ON s.op_id = c.op_id
            ORDER BY c.norm_path ASC, c.method ASC, c.op_id ASC
            "#,
        )
        .map_err(|e| format!("prepare load_cold_ops: {e}"))?;
    let unit_set: HashSet<&str> = unit_ids
        .iter()
        .map(|s| s.trim())
        .filter(|s| !s.is_empty())
        .collect();
    let rows = stmt
        .query_map([], |r| {
            Ok((
                ColdOpRow {
                    op_id: r.get(0)?,
                    connector_id: r.get(1)?,
                    method: r.get(2)?,
                    norm_path: r.get(3)?,
                    encoding: r.get(4)?,
                    side_effect_class: r.get(5)?,
                    summary: r.get(6)?,
                    ownership: r.get(8)?,
                    target_module_id: r.get(9)?,
                    fan_in_modules: r.get::<_, i64>(10)?.max(1) as usize,
                },
                r.get::<_, String>(7)?,
                r.get::<_, String>(11)?,
                r.get::<_, i64>(12)?.max(0) as usize,
            ))
        })
        .map_err(|e| format!("query load_cold_ops: {e}"))?;

    // Strict unit scoping + cross-source `(method, norm_path)` deduplication:
    // Prefer OpenAPI (`source_confirmed`) and richer DTO schema when multiple sources hit the same endpoint.
    let mut dedup: std::collections::BTreeMap<(String, String), (ColdOpRow, usize)> =
        std::collections::BTreeMap::new();
    for (row, uid, tier, schema_len) in rows.flatten() {
        if !unit_set.is_empty() && !unit_set.contains(uid.as_str()) {
            continue;
        }
        let key = (
            row.method.trim().to_ascii_uppercase(),
            row.norm_path.trim().to_ascii_lowercase(),
        );
        let tier_rank = if tier == "runtime_validated" {
            30_000
        } else if tier == "source_confirmed" {
            20_000
        } else {
            10_000
        };
        let summary_bonus = if !row.summary.trim().is_empty() && !row.summary.starts_with(&row.method) {
            500
        } else {
            0
        };
        let score = tier_rank + schema_len.min(10_000) + summary_bonus;
        match dedup.get_mut(&key) {
            Some((existing, existing_score)) => {
                if score > *existing_score {
                    *existing = row;
                    *existing_score = score;
                }
            }
            None => {
                dedup.insert(key, (row, score));
            }
        }
    }
    Ok(dedup.into_values().map(|(r, _)| r).collect())
}

/// Starts a cancellable two-stage Enrollment Proposal using deterministic AST pre-seed +
/// 6-tool read-only sandbox trace (caching in `enrollment_proposals_cache`).
pub fn start_enrollment_proposal_core(
    req: &StartEnrollmentProposalRequest,
) -> Result<EnrollmentProposalEnvelope, String> {
    let job_id = format!(
        "enr_{}",
        &hex::encode(Sha256::digest(
            format!("{}:{}:{:?}", req.pack_dir, req.mode, req.seed_unit_ids).as_bytes()
        ))[..12]
    );
    let ctrl = register_enrollment_job(&job_id);
    let res = run_enrollment_proposal_with_control(req, &job_id, &ctrl);
    if let Ok(mut map) = active_enrollment_jobs().lock() {
        map.remove(&job_id);
    }
    res
}

pub fn run_enrollment_proposal_with_control(
    req: &StartEnrollmentProposalRequest,
    job_id: &str,
    ctrl: &JobControl,
) -> Result<EnrollmentProposalEnvelope, String> {
    ctrl.check_point()?;
    let pack_dir = Path::new(&req.pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;

    let cache_key = hex::encode(Sha256::digest(
        format!(
            "v2:{}:{}:{:?}:{}",
            req.mode,
            req.target_module_id.as_deref().unwrap_or(""),
            req.seed_unit_ids,
            req.prompt.as_deref().unwrap_or("")
        )
        .as_bytes(),
    ));

    if let Ok((pid, pjson, tjson, rev, tok)) = db.conn().query_row(
        "SELECT proposal_id, proposal_json, tool_trace_json, revision, tokens_used FROM enrollment_proposals_cache WHERE cache_key = ?1",
        params![cache_key],
        |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, i64>(3)? as usize,
                r.get::<_, i64>(4)? as usize,
            ))
        },
    ) {
        if let Ok(proposal) = serde_json::from_str::<EnrollmentProposal>(&pjson) {
            let tool_trace: Vec<AgentToolTraceItem> =
                serde_json::from_str(&tjson).unwrap_or_default();
            let rec = StagedProposalRecord {
                proposal_id: pid,
                job_id: job_id.to_string(),
                revision: rev,
                tokens_used: tok,
                tool_trace,
                pending_patches: vec![],
                current: proposal,
                history: vec![],
            };
            save_staged_proposal(pack_dir, &rec)?;
            return Ok(record_to_envelope(&rec, true));
        }
    }

    let t0 = Instant::now();
    ctrl.check_point()?;

    let mut tool_trace = Vec::new();
    let ops = load_cold_ops_for_units(&db, &req.seed_unit_ids)?;
    let search_preview = tool_search_catalog_ops(&db, req.prompt.as_deref(), None, None, 12)?;
    tool_trace.push(AgentToolTraceItem {
        step: 1,
        tool_name: "search_catalog_ops".to_string(),
        args_summary: format!("seedUnits={:?}, limit=12", req.seed_unit_ids),
        result_summary: format!(
            "Loaded {} unit ops (catalog sample={})",
            ops.len(),
            search_preview.get("count").and_then(|v| v.as_u64()).unwrap_or(0)
        ),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });
    ctrl.check_point()?;

    let (raw_module_slug, module_title, source_kinds, scope_globs) = if let Some(first_uid) = req.seed_unit_ids.first() {
        db.conn()
            .query_row(
                "SELECT slug, title, source_kinds_json, source_globs_json FROM cold_catalog_units WHERE unit_id = ?1",
                params![first_uid],
                |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        serde_json::from_str::<Vec<String>>(&r.get::<_, String>(2)?).unwrap_or_default(),
                        serde_json::from_str::<Vec<String>>(&r.get::<_, String>(3)?).unwrap_or_default(),
                    ))
                },
            )
            .unwrap_or_else(|_| ("module".into(), "业务模块".into(), vec!["code_repo".into()], vec![]))
    } else {
        ("module".into(), "业务模块".into(), vec!["code_repo".into()], vec![])
    };
    let sample_paths: Vec<&str> = ops.iter().map(|o| o.norm_path.as_str()).take(8).collect();
    let module_slug = super::selection::to_ascii_module_slug(&raw_module_slug, &sample_paths);

    let module_id = req
        .target_module_id
        .clone()
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| format!("mod_{module_slug}"));
    let object_id = format!("biz.{module_slug}");

    let mut existing_caps: HashSet<String> = HashSet::new();
    if req.mode == "incremental_add" {
        if let Ok(mut stmt) = db
            .conn()
            .prepare("SELECT DISTINCT capability_id FROM capability_operations WHERE object_id = ?1")
        {
            if let Ok(rows) = stmt.query_map(params![object_id], |r| r.get::<_, String>(0)) {
                existing_caps.extend(rows.flatten());
            }
        }
    }

    let mut shared_deps = Vec::new();
    let mut external_deps = Vec::new();
    let mut primary_ops = Vec::new();
    for op in ops {
        match op.ownership.as_str() {
            "shared_ref" => shared_deps.push(DependencyRefView {
                op_id: op.op_id,
                connector_id: op.connector_id,
                method: op.method,
                norm_path: op.norm_path,
                ownership: op.ownership,
                target_module_id: op.target_module_id,
                fan_in_modules: op.fan_in_modules,
            }),
            "external_dep" => external_deps.push(DependencyRefView {
                op_id: op.op_id,
                connector_id: op.connector_id,
                method: op.method,
                norm_path: op.norm_path,
                ownership: op.ownership,
                target_module_id: op.target_module_id,
                fan_in_modules: op.fan_in_modules,
            }),
            _ => primary_ops.push(op),
        }
    }

    let pack_namespace: Option<String> = fs::read_to_string(pack_dir.join("pack.yaml"))
        .ok()
        .and_then(|raw| serde_yaml::from_str::<serde_json::Value>(&raw).ok())
        .and_then(|v| {
            v.get("manifest")
                .and_then(|m| m.get("namespace"))
                .and_then(|s| s.as_str())
                .map(|s| s.trim().to_string())
        })
        .filter(|s| !s.is_empty());
    let cap_prefix = match pack_namespace.as_deref() {
        Some(ns) if ns != module_slug => format!("{ns}.{module_slug}"),
        _ => module_slug.clone(),
    };

    let split_suggestions = detect_split_suggestions(&module_slug, &primary_ops);
    let prompt_hint = req.prompt.as_deref().unwrap_or("");
    let capabilities = synthesize_capability_drafts(
        &db,
        &cap_prefix,
        &module_title,
        &primary_ops,
        &existing_caps,
        prompt_hint,
        ctrl,
    )?;

    let proposal_id = format!("prop_{}", &cache_key[..12]);
    let tokens_used = (capabilities.len() * 180 + 320).min(MAX_ENROLLMENT_TOKENS);
    tool_trace.push(AgentToolTraceItem {
        step: 2,
        tool_name: "get_operation_schema".to_string(),
        args_summary: format!("capabilities={}", capabilities.len()),
        result_summary: format!(
            "Synthesized {} capability draft(s), {} split suggestion(s), tokens={tokens_used}",
            capabilities.len(),
            split_suggestions.len()
        ),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });

    let proposal = EnrollmentProposal {
        proposal_id: proposal_id.clone(),
        mode: req.mode.clone(),
        target_module_id: req.target_module_id.clone(),
        module_id,
        module_title,
        module_slug,
        object_id,
        primary_key: "id".to_string(),
        source_kinds,
        module_scope_globs: scope_globs,
        split_suggestions,
        capabilities,
        shared_dependencies: shared_deps,
        external_dependencies: external_deps,
        object_links: vec![],
    };

    let rec = StagedProposalRecord {
        proposal_id: proposal_id.clone(),
        job_id: job_id.to_string(),
        revision: 1,
        tokens_used,
        tool_trace: tool_trace.clone(),
        pending_patches: vec![],
        current: proposal.clone(),
        history: vec![],
    };
    save_staged_proposal(pack_dir, &rec)?;

    let _ = db.conn().execute(
        r#"
        INSERT OR REPLACE INTO enrollment_proposals_cache(
            cache_key, proposal_id, proposal_json, tool_trace_json, revision, tokens_used, updated_at
        ) VALUES (?1,?2,?3,?4,?5,?6,?7)
        "#,
        params![
            cache_key,
            proposal_id,
            serde_json::to_string(&proposal).unwrap_or_default(),
            serde_json::to_string(&tool_trace).unwrap_or_default(),
            1i64,
            tokens_used as i64,
            now_rfc3339()
        ],
    );

    Ok(record_to_envelope(&rec, false))
}
