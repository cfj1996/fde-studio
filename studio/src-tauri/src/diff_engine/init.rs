use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, HashSet};
use std::path::Path;

use crate::layout_engine::run_domain_layout_core;
use crate::map_db::{
    evaluate_node_lighting, load_lighting_context_from_pack, MapDb, MapNodeView, UpsertMapNode,
};

use super::types::{
    infer_domain_and_slug, load_baselines, load_facts_filtered, save_baselines,
    CandidateMapNodeDraft, FactBaselineEntry, LoadedFactRow, MapGenerateOrDiffResponse,
    ProposalSummary,
};

/// Anti-hallucination FK guard: verifies every `fact_id` exists in `source_facts`.
pub fn validate_fact_ids_exist(db: &MapDb, fact_ids: &[String]) -> Result<(), String> {
    if fact_ids.is_empty() {
        return Err("Candidate node must reference at least one real source_fact".to_string());
    }
    let mut stmt = db
        .conn()
        .prepare("SELECT 1 FROM source_facts WHERE fact_id = ?1")
        .map_err(|e| format!("prepare fact FK check: {e}"))?;
    for fid in fact_ids {
        let exists = stmt
            .exists(params![fid])
            .map_err(|e| format!("execute fact FK check '{fid}': {e}"))?;
        if !exists {
            return Err(format!(
                "Anti-hallucination FK check failed: fact_id '{fid}' does not exist in source_facts"
            ));
        }
    }
    Ok(())
}

/// Commits validated candidate node drafts into SQLite (enforcing `fact_id` FK existence).
pub fn commit_validated_drafts(
    pack_dir: &Path,
    drafts: &[CandidateMapNodeDraft],
    origin: &str,
) -> Result<usize, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    for draft in drafts {
        validate_fact_ids_exist(&db, &draft.fact_ids)?;
    }

    let ctx = load_lighting_context_from_pack(pack_dir);
    let mut baselines = load_baselines(pack_dir);
    let mut created = 0usize;
    let mut ensured_domains: HashSet<String> = HashSet::new();
    let mut ensured_modules: HashSet<String> = HashSet::new();

    let tx = db
        .conn()
        .unchecked_transaction()
        .map_err(|e| format!("begin commit drafts tx: {e}"))?;

    for draft in drafts {
        if !ensured_domains.contains(&draft.domain_id) {
            if db.get_node_view(&draft.domain_id)?.is_none() {
                let dom_title = draft
                    .domain_title
                    .as_deref()
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .map(String::from)
                    .unwrap_or_else(|| {
                        crate::llm::zh_naming::humanize_domain_title(&draft.domain_id, None)
                    });
                db.upsert_node(&UpsertMapNode {
                    node_id: draft.domain_id.clone(),
                    parent_id: None,
                    level: 0,
                    domain_id: draft.domain_id.clone(),
                    title: dom_title,
                    subtitle: Some("业务能力域".to_string()),
                    light_state: "warm".into(),
                    excluded: false,
                    origin: origin.to_string(),
                    review_status: "unreviewed".into(),
                    locked_fields: vec![],
                    missing: vec![],
                    fact_count: 0,
                    x: 0.0,
                    y: 0.0,
                    w: 1000.0,
                    h: 600.0,
                    last_released_version: None,
                })?;
            }
            ensured_domains.insert(draft.domain_id.clone());
        }

        if !ensured_modules.contains(&draft.module_id) {
            if db.get_node_view(&draft.module_id)?.is_none() {
                let dom_title = draft
                    .domain_title
                    .as_deref()
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .map(String::from)
                    .unwrap_or_else(|| {
                        crate::llm::zh_naming::humanize_domain_title(&draft.domain_id, None)
                    });
                let mod_label = draft
                    .module_title
                    .as_deref()
                    .map(str::trim)
                    .filter(|s| !s.is_empty())
                    .map(String::from)
                    .unwrap_or_else(|| {
                        crate::llm::zh_naming::humanize_module_title(
                            &draft.module_id,
                            &dom_title,
                            draft.module_id.rsplit('.').next().unwrap_or("core"),
                        )
                    });
                db.upsert_node(&UpsertMapNode {
                    node_id: draft.module_id.clone(),
                    parent_id: Some(draft.domain_id.clone()),
                    level: 1,
                    domain_id: draft.domain_id.clone(),
                    title: mod_label,
                    subtitle: None,
                    light_state: "warm".into(),
                    excluded: false,
                    origin: origin.to_string(),
                    review_status: "unreviewed".into(),
                    locked_fields: vec![],
                    missing: vec![],
                    fact_count: 0,
                    x: 40.0,
                    y: 80.0,
                    w: 400.0,
                    h: 240.0,
                    last_released_version: None,
                })?;
            }
            ensured_modules.insert(draft.module_id.clone());
        }

        let eval = evaluate_node_lighting(
            &draft.node_id,
            &draft.domain_id,
            &draft.title,
            false,
            "unreviewed",
            "warm",
            None,
            &ctx,
        );

        db.upsert_node(&UpsertMapNode {
            node_id: draft.node_id.clone(),
            parent_id: Some(draft.module_id.clone()),
            level: 2,
            domain_id: draft.domain_id.clone(),
            title: draft.title.clone(),
            subtitle: draft.subtitle.clone(),
            light_state: eval.next_state,
            excluded: false,
            origin: origin.to_string(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: eval.missing,
            fact_count: draft.fact_ids.len(),
            x: 40.0,
            y: 80.0,
            w: 240.0,
            h: 104.0,
            last_released_version: None,
        })?;
        created += 1;

        for fid in &draft.fact_ids {
            db.link_node_fact(&draft.node_id, fid, &draft.role)?;
            if let Ok((src_id, digest, title, payload_str)) = db.conn().query_row(
                "SELECT source_id, digest, title, payload_json FROM source_facts WHERE fact_id = ?1",
                params![fid],
                |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        r.get::<_, String>(2)?,
                        r.get::<_, String>(3)?,
                    ))
                },
            ) {
                baselines.entries.insert(
                    fid.clone(),
                    FactBaselineEntry {
                        fact_id: fid.clone(),
                        source_id: src_id,
                        node_id: draft.node_id.clone(),
                        domain_id: draft.domain_id.clone(),
                        digest,
                        title,
                        payload_json: serde_json::from_str(&payload_str)
                            .unwrap_or(serde_json::Value::Null),
                    },
                );
            }
        }
    }

    db.recompute_parent_aggregates(None)?;
    tx.commit().map_err(|e| format!("commit drafts tx: {e}"))?;
    save_baselines(pack_dir, &baselines)?;
    Ok(created)
}

/// Fast-path single-fact add: maps ONE `source_fact` into its inferred domain/module/L2 card
/// without re-running full-repository BSG recognition, then lays out only that domain.
pub fn map_add_fact_to_map_core(pack_dir: &Path, fact_id: &str) -> Result<MapNodeView, String> {
    let trimmed = fact_id.trim();
    if trimmed.is_empty() {
        return Err("fact_id must not be empty".to_string());
    }
    let db = MapDb::open_for_pack(pack_dir)?;
    let row: Option<(String, String, String, String, Option<String>, String, String)> = db
        .conn()
        .query_row(
            "SELECT fact_id, source_id, fact_type, title, anchor, digest, payload_json FROM source_facts WHERE fact_id = ?1",
            params![trimmed],
            |r| {
                Ok((
                    r.get(0)?,
                    r.get(1)?,
                    r.get(2)?,
                    r.get(3)?,
                    r.get(4)?,
                    r.get(5)?,
                    r.get(6)?,
                ))
            },
        )
        .ok();
    let Some((fid, _src_id, _fact_type, title, _anchor, _digest, payload_str)) = row else {
        return Err(format!("Fact '{trimmed}' not found in source_facts"));
    };
    let payload: serde_json::Value =
        serde_json::from_str(&payload_str).unwrap_or(serde_json::Value::Null);

    let ctx = load_lighting_context_from_pack(pack_dir);
    let ns = if ctx.namespace.trim().is_empty() {
        "pack".to_string()
    } else {
        ctx.namespace
    };
    let (dom_id, action_slug) = infer_domain_and_slug(&fid, &title, &payload);
    let dom_slug = dom_id.trim_start_matches("dom.");
    let mod_id = format!("mod.{dom_slug}.core");
    let mut node_id = format!("{ns}.{dom_slug}.{action_slug}");
    if db.get_node_view(&node_id)?.is_some() {
        let h = hex::encode(Sha256::digest(fid.as_bytes()));
        node_id = format!("{ns}.{dom_slug}.{action_slug}_{}", &h[..6]);
    }
    drop(db);

    let is_mut = payload
        .get("kind")
        .and_then(|v| v.as_str())
        .map(|k| k == "mutation")
        .unwrap_or(false);
    let role = if is_mut { "save" } else { "query" };
    let raw_tag = payload
        .get("tags")
        .and_then(|v| v.as_array())
        .and_then(|a| a.first())
        .and_then(|v| v.as_str());
    let dom_title = crate::llm::zh_naming::humanize_domain_title(&dom_id, raw_tag);
    let mod_title = crate::llm::zh_naming::humanize_module_title(&mod_id, &dom_title, role);
    let (zh_title, zh_sub) = crate::llm::zh_naming::humanize_capability_copy(
        &title,
        payload.get("method").and_then(|v| v.as_str()),
        payload.get("path").and_then(|v| v.as_str()),
        payload.get("summary").and_then(|v| v.as_str()),
        None,
        role,
    );

    let draft = CandidateMapNodeDraft {
        node_id: node_id.clone(),
        domain_id: dom_id.clone(),
        domain_title: Some(dom_title),
        module_id: mod_id,
        module_title: Some(mod_title),
        title: zh_title,
        subtitle: Some(zh_sub),
        fact_ids: vec![fid],
        role: role.to_string(),
    };

    commit_validated_drafts(pack_dir, &[draft], "extracted")?;
    let _ = run_domain_layout_core(pack_dir, Some(&dom_id));

    let db = MapDb::open_for_pack(pack_dir)?;
    db.get_node_view(&node_id)?
        .ok_or_else(|| format!("Failed to load created node '{node_id}'"))
}

pub(crate) fn run_initialize_mode(
    pack_dir: &Path,
    source_ids: Option<&[String]>,
    ns: &str,
    origin: &str,
) -> Result<MapGenerateOrDiffResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    // If the project has any structure code_repo source, delegate to the 005 BSG recognition pipeline (T070)
    let has_structure_code_repo: bool = db
        .conn()
        .prepare("SELECT source_id, kind, COALESCE(role,'auto') FROM sources WHERE kind = 'code_repo'")
        .ok()
        .and_then(|mut s| {
            s.query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                ))
            })
            .ok()
            .map(|rows| {
                rows.flatten().any(|(sid, kind, role)| {
                    let in_scope = source_ids
                        .map(|ids| ids.is_empty() || ids.iter().any(|x| x == &sid))
                        .unwrap_or(true);
                    in_scope
                        && crate::recognition::resolve_effective_source_role(&kind, &role)
                            == "structure"
                })
            })
        })
        .unwrap_or(false);
    if has_structure_code_repo {
        drop(db);
        let req = crate::recognition::RecognitionPreviewRequest {
            pack_dir: pack_dir.to_string_lossy().to_string(),
            source_ids: source_ids.map(|s| s.to_vec()),
            ai_refine: None,
        };
        if let Ok(preview) = crate::recognition::preview_recognition_core(&req) {
            if !preview.domains.is_empty() {
                let applied = crate::recognition::apply_recognition_core(pack_dir, &preview.preview_id)?;
                return Ok(MapGenerateOrDiffResponse {
                    created_nodes: applied.created_nodes + applied.updated_nodes,
                    proposal_summary: ProposalSummary::default(),
                });
            }
        }
        let db = MapDb::open_for_pack(pack_dir)?;
        let facts = load_facts_filtered(&db, source_ids)?;
        drop(db);
        return run_initialize_fallback(pack_dir, facts, ns, origin);
    }

    let facts = load_facts_filtered(&db, source_ids)?;
    drop(db);
    run_initialize_fallback(pack_dir, facts, ns, origin)
}

fn run_initialize_fallback(
    pack_dir: &Path,
    facts: Vec<LoadedFactRow>,
    ns: &str,
    origin: &str,
) -> Result<MapGenerateOrDiffResponse, String> {

    let mut buckets: BTreeMap<String, Vec<LoadedFactRow>> = BTreeMap::new();
    for f in facts {
        if f.mapped_count > 0 || f.ignored != 0 {
            continue;
        }
        if !matches!(f.fact_type.as_str(), "endpoint" | "rpc_method" | "mcp_tool") {
            continue;
        }
        let (dom_id, _) = infer_domain_and_slug(&f.fact_id, &f.title, &f.payload);
        buckets.entry(dom_id).or_default().push(f);
    }

    let mut drafts = Vec::new();
    let mut used_node_ids: HashSet<String> = HashSet::new();

    for (dom_id, dom_facts) in buckets {
        let dom_slug = dom_id.trim_start_matches("dom.");
        for (chunk_idx, chunk) in dom_facts.chunks(40).enumerate() {
            let mod_id = if chunk_idx == 0 {
                format!("mod.{dom_slug}.core")
            } else {
                format!("mod.{dom_slug}.group_{}", chunk_idx + 1)
            };
            for f in chunk {
                let (_, action_slug) = infer_domain_and_slug(&f.fact_id, &f.title, &f.payload);
                let mut node_id = format!("{ns}.{dom_slug}.{action_slug}");
                if !used_node_ids.insert(node_id.clone()) {
                    let h = hex::encode(Sha256::digest(f.fact_id.as_bytes()));
                    node_id = format!("{ns}.{dom_slug}.{action_slug}_{}", &h[..6]);
                    used_node_ids.insert(node_id.clone());
                }
                let is_mut = f
                    .payload
                    .get("kind")
                    .and_then(|v| v.as_str())
                    .map(|k| k == "mutation")
                    .unwrap_or(false);
                let role = if is_mut { "save" } else { "query" };
                let raw_tag = f
                    .payload
                    .get("tags")
                    .and_then(|v| v.as_array())
                    .and_then(|a| a.first())
                    .and_then(|v| v.as_str());
                let dom_title = crate::llm::zh_naming::humanize_domain_title(&dom_id, raw_tag);
                let mod_title = crate::llm::zh_naming::humanize_module_title(&mod_id, &dom_title, role);
                let (zh_title, zh_sub) = crate::llm::zh_naming::humanize_capability_copy(
                    &f.title,
                    f.payload.get("method").and_then(|v| v.as_str()),
                    f.payload.get("path").and_then(|v| v.as_str()),
                    f.payload.get("summary").and_then(|v| v.as_str()),
                    None,
                    role,
                );
                drafts.push(CandidateMapNodeDraft {
                    node_id,
                    domain_id: dom_id.clone(),
                    domain_title: Some(dom_title),
                    module_id: mod_id.clone(),
                    module_title: Some(mod_title),
                    title: zh_title,
                    subtitle: Some(zh_sub),
                    fact_ids: vec![f.fact_id.clone()],
                    role: role.to_string(),
                });
            }
        }
    }

    let created_nodes = if drafts.is_empty() {
        0
    } else {
        let count = commit_validated_drafts(pack_dir, &drafts, origin)?;
        let _ = run_domain_layout_core(pack_dir, None);
        count
    };

    Ok(MapGenerateOrDiffResponse {
        created_nodes,
        proposal_summary: ProposalSummary::default(),
    })
}
