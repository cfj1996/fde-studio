//! Multi-facet Cold Catalog search query (`catalog_search_units_core`) for Spec 008.

use rusqlite::params;
use std::collections::{HashMap, HashSet};
use std::path::Path;

use crate::map_db::MapDb;

use super::types::{
    CatalogSearchUnitsRequest, CatalogSearchUnitsResponse, ColdCatalogFacetCounts,
    ColdCatalogSummary, ColdCatalogUnitView, FailedFileView, UnresolvedCallSiteView,
};

/// Computes live deduplicated `(total, primary, shared, external)` op counts per `unit_id`
/// grouped by `(method, norm_path)` so UI unit badges match proposal op counts 1:1.
fn load_deduped_unit_op_counts(db: &MapDb) -> HashMap<String, (usize, usize, usize, usize)> {
    let mut per_unit: HashMap<String, HashMap<(String, String), String>> = HashMap::new();
    if let Ok(mut stmt) = db
        .conn()
        .prepare("SELECT unit_id, method, norm_path, ownership FROM cold_catalog_ops")
    {
        if let Ok(rows) = stmt.query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, String>(3)?,
            ))
        }) {
            for (uid, method, path, own) in rows.flatten() {
                let key = (method.to_ascii_uppercase(), path.to_ascii_lowercase());
                per_unit.entry(uid).or_default().entry(key).or_insert(own);
            }
        }
    }
    let mut out = HashMap::new();
    for (uid, map) in per_unit {
        let mut pri = 0usize;
        let mut shr = 0usize;
        let mut ext = 0usize;
        for own in map.values() {
            match own.as_str() {
                "shared_ref" => shr += 1,
                "external_dep" => ext += 1,
                _ => pri += 1,
            }
        }
        out.insert(uid, (map.len(), pri, shr, ext));
    }
    out
}

/// Multi-facet Cold Catalog search powering the Enrollment Drawer left panel & Empty State card.
pub fn catalog_search_units_core(
    req: &CatalogSearchUnitsRequest,
) -> Result<CatalogSearchUnitsResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&req.pack_dir))?;
    let enrolled_by_slug: HashMap<String, String> = {
        let mut map = HashMap::new();
        if let Ok(mut stmt) = db.conn().prepare("SELECT module_id, slug FROM enrolled_modules") {
            if let Ok(rows) =
                stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))
            {
                for (mid, slug) in rows.flatten() {
                    map.insert(slug, mid);
                }
            }
        }
        map
    };

    let q_trimmed = req.query.as_deref().map(str::trim).filter(|s| !s.is_empty());
    let fts_match_ids: Option<HashSet<String>> = if let Some(q) = q_trimmed {
        let hits = db
            .search_fts(
                q,
                Some(&["cold_unit".to_string(), "cold_op".to_string()]),
                Some(200),
            )
            .ok();
        let mut ids = HashSet::new();
        if let Some(res) = hits {
            for h in res.hits {
                if h.entity_type == "cold_unit" {
                    ids.insert(h.entity_id);
                } else if h.entity_type == "cold_op" {
                    if let Ok(uid) = db.conn().query_row(
                        "SELECT unit_id FROM cold_catalog_ops WHERE op_id = ?1",
                        params![h.entity_id],
                        |r| r.get::<_, String>(0),
                    ) {
                        ids.insert(uid);
                    }
                }
            }
        }
        Some(ids)
    } else {
        None
    };

    let live_counts = load_deduped_unit_op_counts(&db);
    let mut facets = ColdCatalogFacetCounts::default();
    let mut all_units = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT unit_id, title, slug, facet, source_kinds_json, source_globs_json,
                       op_count, primary_op_count, shared_op_count, external_op_count, sample_paths_json
                FROM cold_catalog_units
                ORDER BY primary_op_count DESC, op_count DESC, unit_id ASC
                "#,
            )
            .map_err(|e| format!("prepare cold_catalog_units: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                    r.get::<_, String>(3)?,
                    r.get::<_, String>(4)?,
                    r.get::<_, String>(5)?,
                    r.get::<_, i64>(6)?.max(0) as usize,
                    r.get::<_, i64>(7)?.max(0) as usize,
                    r.get::<_, i64>(8)?.max(0) as usize,
                    r.get::<_, i64>(9)?.max(0) as usize,
                    r.get::<_, String>(10)?,
                ))
            })
            .map_err(|e| format!("query cold_catalog_units: {e}"))?;

        for (uid, title, slug, facet, sk_j, sg_j, oc, pc, sc, ec, sp_j) in rows.flatten() {
            match facet.as_str() {
                "route" => facets.route += 1,
                "directory" => facets.directory += 1,
                "openapi_tag" => facets.openapi_tag += 1,
                "traffic_prefix" => facets.traffic_prefix += 1,
                _ => {}
            }
            if let Some(f_filter) = req.facet.as_deref().filter(|s| !s.is_empty() && *s != "all") {
                if facet != f_filter {
                    continue;
                }
            }
            let sample_paths: Vec<String> = serde_json::from_str(&sp_j).unwrap_or_default();
            if let Some(q) = q_trimmed {
                let ql = q.to_ascii_lowercase();
                let direct_hit = title.to_ascii_lowercase().contains(&ql)
                    || slug.to_ascii_lowercase().contains(&ql)
                    || sample_paths.iter().any(|p| p.to_ascii_lowercase().contains(&ql));
                let fts_hit = fts_match_ids
                    .as_ref()
                    .map(|set| set.contains(&uid))
                    .unwrap_or(false);
                if !direct_hit && !fts_hit {
                    continue;
                }
            }
            let enrolled_module_id = enrolled_by_slug.get(&slug).cloned();
            let (eff_oc, eff_pc, eff_sc, eff_ec) = live_counts
                .get(&uid)
                .copied()
                .unwrap_or((oc, pc, sc, ec));
            all_units.push(ColdCatalogUnitView {
                unit_id: uid,
                title,
                slug,
                facet,
                source_kinds: serde_json::from_str(&sk_j).unwrap_or_default(),
                source_globs: serde_json::from_str(&sg_j).unwrap_or_default(),
                op_count: eff_oc,
                primary_op_count: eff_pc,
                shared_op_count: eff_sc,
                external_op_count: eff_ec,
                enrolled: enrolled_module_id.is_some(),
                enrolled_module_id,
                sample_paths,
            });
        }
    }

    let total = all_units.len();
    let eff_limit = if req.limit == 0 { 50 } else { req.limit.min(200) };
    let items: Vec<ColdCatalogUnitView> = all_units
        .into_iter()
        .skip(req.offset)
        .take(eff_limit)
        .collect();

    let count_sql = |sql: &str| -> usize {
        db.conn()
            .query_row(sql, [], |r| r.get::<_, i64>(0))
            .unwrap_or(0)
            .max(0) as usize
    };
    let summary = ColdCatalogSummary {
        code_repo_count: count_sql("SELECT COUNT(*) FROM sources WHERE kind = 'code_repo'"),
        openapi_count: count_sql("SELECT COUNT(*) FROM sources WHERE kind = 'openapi'"),
        traffic_count: count_sql("SELECT COUNT(*) FROM sources WHERE kind = 'mcp_dev'"),
        candidate_unit_count: count_sql("SELECT COUNT(*) FROM cold_catalog_units"),
        total_ops_count: count_sql("SELECT COUNT(*) FROM cold_catalog_ops"),
        enrolled_module_count: count_sql("SELECT COUNT(*) FROM enrolled_modules"),
        unresolved_count: count_sql("SELECT COUNT(*) FROM unresolved_call_sites"),
        failed_files_count: count_sql("SELECT COUNT(*) FROM file_inventory WHERE status = 'failed'"),
    };

    let mut unresolved_call_sites = Vec::new();
    let mut failed_files = Vec::new();
    if req.include_unresolved {
        if let Ok(mut stmt) = db.conn().prepare(
            "SELECT site_id, source_id, file_path, line, raw_url, method, style, reason FROM unresolved_call_sites ORDER BY file_path ASC, line ASC LIMIT 100",
        ) {
            if let Ok(rows) = stmt.query_map([], |r| {
                Ok(UnresolvedCallSiteView {
                    site_id: r.get(0)?,
                    source_id: r.get(1)?,
                    file_path: r.get(2)?,
                    line: r.get::<_, i64>(3)?.max(1) as usize,
                    raw_url: r.get(4)?,
                    method: r.get(5)?,
                    style: r.get(6)?,
                    reason: r.get(7)?,
                })
            }) {
                unresolved_call_sites = rows.flatten().collect();
            }
        }
        if let Ok(mut stmt) = db.conn().prepare(
            "SELECT source_id, file_path, ext, reason FROM file_inventory WHERE status = 'failed' ORDER BY file_path ASC LIMIT 100",
        ) {
            if let Ok(rows) = stmt.query_map([], |r| {
                Ok(FailedFileView {
                    source_id: r.get(0)?,
                    file_path: r.get(1)?,
                    ext: r.get(2)?,
                    reason: r.get(3)?,
                })
            }) {
                failed_files = rows.flatten().collect();
            }
        }
    }

    Ok(CatalogSearchUnitsResponse {
        summary,
        facets,
        items,
        total,
        unresolved_call_sites,
        failed_files,
    })
}
