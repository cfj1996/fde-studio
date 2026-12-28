use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::path::Path;
use std::sync::{Mutex, OnceLock};

use crate::code_graph::index_repo_with_profile;
use crate::lang_registry::load_project_profile;
use crate::map_db::{now_rfc3339, MapDb};

use super::ai_patch::refine_skeleton_with_llm;
use super::binding::bind_features_to_operations;
use super::contract_align::{align_operations_with_contracts, resolve_effective_source_role};
use super::knowledge_attach::attach_knowledge_to_features;
use super::model::{BsgEdge, BsgNode, EntryReportMetrics, FeatureOperation};
use super::module_resolver::resolve_all_file_imports;
use super::overrides::{
    load_recognition_settings, load_structure_overrides, resolve_local_source_path,
};
use super::preview_dto::{
    build_preview_tree, MapRebuildResult, RecognitionPreview, RecognitionPreviewRequest,
};
use super::projection::{project_bsg_to_map, RecognitionApplyResult};
use super::report::build_full_report;
use super::router_scan::scan_project_routes;
use super::skeleton::build_skeleton_from_routes;
use super::store::{load_call_sites, replace_bsg_snapshot, save_recognition_report};

struct CachedPreview {
    pack_dir: String,
    sources_digest: String,
    nodes: Vec<BsgNode>,
    ops: Vec<FeatureOperation>,
}

fn preview_cache() -> &'static Mutex<HashMap<String, CachedPreview>> {
    static CACHE: OnceLock<Mutex<HashMap<String, CachedPreview>>> = OnceLock::new();
    CACHE.get_or_init(|| Mutex::new(HashMap::new()))
}

fn compute_sources_digest(db: &MapDb) -> String {
    let mut h = Sha256::new();
    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT source_id, COALESCE(role,'auto'), status, COALESCE(last_synced_at,'') FROM sources ORDER BY source_id")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, String>(3)?,
            ))
        }) {
            for (sid, role, st, ts) in rows.flatten() {
                h.update(format!("{sid}|{role}|{st}|{ts}\n").as_bytes());
            }
        }
    }
    hex::encode(h.finalize())
}

pub fn preview_recognition_core(
    req: &RecognitionPreviewRequest,
) -> Result<RecognitionPreview, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let settings = load_recognition_settings(pack_dir);
    let overrides = load_structure_overrides(pack_dir);

    let mut src_rows: Vec<(String, String, String, String, String)> = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare("SELECT source_id, kind, COALESCE(role,'auto'), locator, status FROM sources ORDER BY last_synced_at DESC")
            .map_err(|e| format!("prepare sources: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                    r.get::<_, String>(3)?,
                    r.get::<_, String>(4)?,
                ))
            })
            .map_err(|e| format!("query sources: {e}"))?;
        for row in rows.flatten() {
            if let Some(ref filter) = req.source_ids {
                if !filter.is_empty() && !filter.contains(&row.0) {
                    continue;
                }
            }
            if resolve_effective_source_role(&row.1, &row.2) == "structure" && row.1 == "code_repo" {
                src_rows.push(row);
            }
        }
    }

    if src_rows.is_empty() {
        return Err("RECOGNITION_NO_CODE_SOURCE: 当前项目未配置可识别的代码仓库资料".to_string());
    }
    for (sid, _, _, _, status) in &src_rows {
        if status == "indexing" {
            return Err(format!(
                "RECOGNITION_SOURCE_NOT_READY: 资料 '{sid}' 仍在索引中，请稍后重试"
            ));
        }
    }

    let mut existing_light: HashMap<(String, String), String> = HashMap::new();
    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT feature_key, op_key, light_state FROM feature_operations")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
        }) {
            for (fk, ok, ls) in rows.flatten() {
                existing_light.insert((fk, ok), ls);
            }
        }
    }

    let mut all_nodes: Vec<BsgNode> = Vec::new();
    let mut all_edges: Vec<BsgEdge> = Vec::new();
    let mut all_ops: Vec<FeatureOperation> = Vec::new();
    let mut entry_metrics = EntryReportMetrics::default();
    let mut dup_conflicts = 0usize;
    let mut warnings: Vec<String> = Vec::new();
    let mut used_source_ids: Vec<String> = Vec::new();
    let mut sample_site_by_op: HashMap<String, String> = HashMap::new();

    for (source_id, _, _, location, _) in &src_rows {
        let repo_dir = resolve_local_source_path(pack_dir, source_id, location);
        if !repo_dir.is_dir() {
            warnings.push(format!("代码仓库目录不存在：{location}"));
            continue;
        }
        used_source_ids.push(source_id.clone());
        let profile = load_project_profile(
            &repo_dir,
            &settings.aliases,
            &settings.entry_files,
            &settings.lang_rules,
        );

        let inv_count: i64 = db
            .conn()
            .query_row(
                "SELECT COUNT(*) FROM file_inventory WHERE source_id = ?1",
                params![source_id],
                |r| r.get(0),
            )
            .unwrap_or(0);
        if inv_count == 0 {
            let _ = index_repo_with_profile(&mut db, source_id, &repo_dir, &profile)?;
        }

        let _ = resolve_all_file_imports(&mut db, source_id, &repo_dir, &profile)?;
        let scan = scan_project_routes(&db, source_id, &repo_dir, &profile)?;
        entry_metrics.entry_files.extend(scan.entry.entry_files);
        entry_metrics.router_files.extend(scan.entry.router_files);
        entry_metrics.fallback_heuristic |= scan.entry.fallback_heuristic;
        dup_conflicts += scan.duplicate_conflicts;
        warnings.extend(scan.warnings);

        let (skel_nodes, skel_edges) = build_skeleton_from_routes(source_id, &scan.routes);
        let (op_nodes, bind_edges, feat_ops) =
            bind_features_to_operations(&db, source_id, &skel_nodes)?;

        for cs in load_call_sites(&db, source_id).unwrap_or_default() {
            if let Some(np) = cs.norm_path {
                let key = format!("op:{} {}", cs.method, np);
                sample_site_by_op
                    .entry(key)
                    .or_insert_with(|| format!("{}:{}", cs.file_path, cs.line));
            }
        }

        all_nodes.extend(skel_nodes);
        all_nodes.extend(op_nodes);
        all_edges.extend(skel_edges);
        all_edges.extend(bind_edges);
        all_ops.extend(feat_ops);
    }

    for op in &mut all_ops {
        if let Some(prev) = existing_light.get(&(op.feature_key.clone(), op.op_key.clone())) {
            op.light_state = prev.clone();
        }
    }

    let _ = align_operations_with_contracts(&db, &mut all_ops, &mut all_edges)?;
    let knowledge_links = attach_knowledge_to_features(&db, &all_nodes, &settings)?;

    if let Some(ref ai) = req.ai_refine {
        if let Err(err) = refine_skeleton_with_llm(&mut all_nodes, &ai.llm, ai.user_intent.as_deref()) {
            warnings.push(format!("AI 语义精修已降级为确定性识别：{err}"));
        }
    }

    for n in &mut all_nodes {
        if let Some(ov) = overrides.get(&n.key) {
            if let Some(ref t) = ov.title {
                n.title = t.clone();
                n.title_source = "manual".to_string();
            }
            if let Some(ref pk) = ov.permission_key {
                n.permission_key = Some(pk.clone());
            }
        }
    }

    let report = build_full_report(
        &db,
        &used_source_ids,
        &all_nodes,
        &all_ops,
        entry_metrics,
        dup_conflicts,
    );

    let sources_digest = compute_sources_digest(&db);
    let preview_id = format!(
        "prev_{}",
        &hex::encode(Sha256::digest(
            format!("{}:{}:{}", req.pack_dir, sources_digest, all_nodes.len()).as_bytes()
        ))[..12]
    );
    replace_bsg_snapshot(&mut db, &all_nodes, &all_edges, &all_ops, &knowledge_links)?;
    save_recognition_report(&db, &preview_id, &now_rfc3339(), &report)?;

    let is_existing_map: bool = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes WHERE level = 2", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0)
        > 0;

    let mut k_counts: HashMap<String, usize> = HashMap::new();
    for k in &knowledge_links {
        *k_counts.entry(k.node_key.clone()).or_insert(0) += 1;
    }
    let (domains, unassigned_operations) =
        build_preview_tree(&all_nodes, &all_ops, &k_counts, &sample_site_by_op);

    if let Ok(mut guard) = preview_cache().lock() {
        guard.insert(
            preview_id.clone(),
            CachedPreview {
                pack_dir: req.pack_dir.clone(),
                sources_digest,
                nodes: all_nodes,
                ops: all_ops,
            },
        );
    }

    Ok(RecognitionPreview {
        preview_id,
        domains,
        unassigned_operations,
        report,
        warnings,
        is_existing_map,
    })
}

pub fn apply_recognition_core(
    pack_dir: &Path,
    preview_id: &str,
) -> Result<RecognitionApplyResult, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let current_digest = compute_sources_digest(&db);
    drop(db);

    let (nodes, ops) = {
        let guard = preview_cache()
            .lock()
            .map_err(|_| "preview cache poisoned".to_string())?;
        let Some(cached) = guard.get(preview_id) else {
            return Err("RECOGNITION_PREVIEW_EXPIRED: 预览不存在或已过期，请重新扫描预览".to_string());
        };
        if cached.pack_dir != pack_dir.to_string_lossy() || cached.sources_digest != current_digest {
            return Err("RECOGNITION_PREVIEW_EXPIRED: 资料已变更，请重新扫描预览".to_string());
        }
        (cached.nodes.clone(), cached.ops.clone())
    };

    project_bsg_to_map(pack_dir, &nodes, &ops, false)
}

pub fn rebuild_map_core(pack_dir: &Path) -> Result<MapRebuildResult, String> {
    let preview = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })?;

    let db = MapDb::open_for_pack(pack_dir)?;
    let replaced_nodes = db
        .conn()
        .execute(
            "DELETE FROM map_nodes WHERE origin != 'manual' AND (locked_fields IS NULL OR locked_fields = '[]' OR locked_fields = '')",
            [],
        )
        .map_err(|e| format!("clear auto map_nodes on rebuild: {e}"))?;
    let _ = db.conn().execute(
        "DELETE FROM map_nodes_rtree WHERE id NOT IN (SELECT rowid_num FROM map_nodes WHERE level = 2)",
        [],
    );
    let _ = db.conn().execute(
        "DELETE FROM search_fts WHERE entity_type = 'map_node' AND entity_id NOT IN (SELECT node_id FROM map_nodes)",
        [],
    );
    let _ = db.conn().execute(
        "DELETE FROM node_fact_links WHERE node_id NOT IN (SELECT node_id FROM map_nodes)",
        [],
    );
    let _ = db.conn().execute(
        "DELETE FROM change_proposals WHERE status = 'pending' AND (target_type = 'source_fact' OR (target_type = 'map_node' AND target_id NOT IN (SELECT node_id FROM map_nodes)))",
        [],
    );
    drop(db);

    let (nodes, ops) = {
        let guard = preview_cache()
            .lock()
            .map_err(|_| "preview cache poisoned".to_string())?;
        let cached = guard
            .get(&preview.preview_id)
            .ok_or_else(|| "RECOGNITION_PREVIEW_EXPIRED: rebuild cache miss".to_string())?;
        (cached.nodes.clone(), cached.ops.clone())
    };

    let applied = project_bsg_to_map(pack_dir, &nodes, &ops, true)?;
    Ok(MapRebuildResult {
        replaced_nodes,
        preserved_manual_nodes: applied.preserved_manual_nodes,
        proposals_created: applied.proposals_created,
        report: preview.report,
    })
}
