//! Cold Catalog Multi-Source Projection (Spec 008 · P0).
//!
//! Projects `code_repo` (including frontend routes, URL dicts, dual HTTP clients) and `openapi`
//! facts directly into Cold Catalog SQLite tables (`cold_catalog_units`, `cold_catalog_ops`,
//! `cold_operation_provenances`, `operation_schemas`, `unresolved_call_sites`) and `operations`
//! (`evidence_tier = 'discovered' | 'source_confirmed'`).
//!
//! Strict invariant: Cold Catalog NEVER writes to `dep_hypergraph` or `map_nodes`.

use rusqlite::params;
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
use std::path::Path;

use crate::code_graph::normalize_http_path;
use crate::map_db::{
    build_canonical_op_id, classify_side_effect, compute_operation_contract_hash, now_rfc3339,
    MapDb, OperationIR, SourceRef, SIDE_EFFECT_READ_ONLY,
};
use crate::recognition::connector_id_from_client_hint;

use super::cold_catalog_helpers::{
    extract_fact_schemas, infer_encoding_from_fact, infer_unit_from_fact, is_shared_utility_path,
    slugify_unit, AggOp,
};
use super::types::ExtractedFact;

/// Projects extracted facts for a source into Cold Catalog tables & `operations` in a single transaction.
/// NEVER writes to `dep_hypergraph` or `map_nodes`.
pub fn project_cold_catalog_for_source(
    pack_dir: &Path,
    source_id: &str,
    source_kind: &str,
    facts: &[ExtractedFact],
) -> Result<usize, String> {
    if !matches!(source_kind, "code_repo" | "openapi" | "mcp_dev") {
        return Ok(0);
    }
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let now = now_rfc3339();
    let default_connector = format!("conn_{}", slugify_unit(source_id));

    let mut unit_meta: BTreeMap<String, (String, String, String, BTreeSet<String>, BTreeSet<String>)> =
        BTreeMap::new();
    let mut ops_map: BTreeMap<String, AggOp> = BTreeMap::new();
    let mut unresolved_rows: Vec<(String, String, usize, String, String, String, String)> = Vec::new();

    for f in facts {
        if f.fact_type != "endpoint" {
            continue;
        }
        let p = &f.payload_json;
        let is_unresolved = p.get("unresolved").and_then(|v| v.as_bool()).unwrap_or(false)
            || p.get("style").and_then(|v| v.as_str()) == Some("dynamic");
        let file_path = p
            .get("file")
            .and_then(|v| v.as_str())
            .unwrap_or(f.anchor.as_deref().unwrap_or(""))
            .replace('\\', "/");
        let line = p.get("line").and_then(|v| v.as_u64()).unwrap_or(1) as usize;
        let method = p
            .get("method")
            .and_then(|v| v.as_str())
            .unwrap_or("UNKNOWN")
            .trim()
            .to_ascii_uppercase();
        let raw_url = p
            .get("rawUrl")
            .or_else(|| p.get("path"))
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .trim()
            .to_string();

        if is_unresolved {
            let site_id = format!("unres:{source_id}:{file_path}:L{line}");
            let style = p
                .get("style")
                .and_then(|v| v.as_str())
                .unwrap_or("dynamic")
                .to_string();
            unresolved_rows.push((
                site_id,
                file_path,
                line,
                raw_url,
                method,
                style,
                "dynamic_or_unresolvable_url".to_string(),
            ));
            continue;
        }

        let Some(raw_path) = p.get("path").and_then(|v| v.as_str()) else {
            continue;
        };
        let norm_path = normalize_http_path(raw_path);
        if norm_path == "/" {
            continue;
        }

        let client_hint = p
            .get("clientHint")
            .and_then(|v| v.as_str())
            .map(String::from);
        let connector_id = connector_id_from_client_hint(client_hint.as_deref(), &default_connector);
        let protocol = if norm_path.contains("graphql") {
            "graphql".to_string()
        } else {
            "http".to_string()
        };
        let dispatch_key = p
            .get("dispatchKey")
            .or_else(|| p.get("operationId"))
            .filter(|_| protocol != "http")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_string();
        let op_id = build_canonical_op_id(
            &connector_id,
            &protocol,
            &method,
            &norm_path,
            if dispatch_key.is_empty() { None } else { Some(&dispatch_key) },
        );

        let (unit_id, unit_title, unit_slug, facet) = infer_unit_from_fact(source_kind, f);
        let entry = unit_meta.entry(unit_id.clone()).or_insert_with(|| {
            (
                unit_title,
                unit_slug,
                facet,
                BTreeSet::new(),
                BTreeSet::new(),
            )
        });
        entry.3.insert(source_kind.to_string());
        if !file_path.is_empty() {
            if let Some(dir) = file_path.rsplit_once('/').map(|(d, _)| format!("{d}/**")) {
                entry.4.insert(dir);
            }
        }

        let (req_schema, resp_schema) = extract_fact_schemas(source_kind, p);

        let tier = if source_kind == "openapi" {
            "source_confirmed".to_string()
        } else {
            "discovered".to_string()
        };
        let encoding = infer_encoding_from_fact(p, &method);
        let side_effect = classify_side_effect(&method, &norm_path).to_string();
        let symbol_name = p
            .get("dictName")
            .and_then(|d| d.as_str())
            .and_then(|dn| p.get("keyName").and_then(|k| k.as_str()).map(|kn| format!("{dn}.{kn}")));

        let agg = ops_map.entry(op_id.clone()).or_insert_with(|| AggOp {
            op_id: op_id.clone(),
            connector_id: connector_id.clone(),
            protocol: protocol.clone(),
            method: method.clone(),
            norm_path: norm_path.clone(),
            dispatch_key: dispatch_key.clone(),
            encoding,
            side_effect_class: side_effect,
            summary: f.title.clone(),
            evidence_tier: tier.clone(),
            client_hint: client_hint.clone(),
            request_schema: req_schema.clone(),
            response_schema: resp_schema.clone(),
            source_refs: vec![],
            unit_hits: HashMap::new(),
            file_hits: HashSet::new(),
            provenances: vec![],
        });
        if tier == "source_confirmed" {
            agg.evidence_tier = "source_confirmed".to_string();
            if !req_schema.as_object().map(|m| m.is_empty()).unwrap_or(true) {
                agg.request_schema = req_schema;
            }
            if !resp_schema.as_object().map(|m| m.is_empty()).unwrap_or(true) {
                agg.response_schema = resp_schema;
            }
        }
        *agg.unit_hits.entry(unit_id).or_insert(0) += 1;
        if !file_path.is_empty() {
            agg.file_hits.insert(file_path.clone());
        }
        agg.source_refs.push(SourceRef {
            kind: if source_kind == "openapi" {
                "openapi".to_string()
            } else {
                "code_symbol".to_string()
            },
            locator: if file_path.is_empty() {
                source_id.to_string()
            } else {
                file_path.clone()
            },
            anchor: f.anchor.clone(),
        });
        agg.provenances.push((
            source_id.to_string(),
            source_kind.to_string(),
            file_path,
            line,
            symbol_name,
            client_hint,
            if raw_url.is_empty() { norm_path } else { raw_url },
        ));
    }

    // Deterministic 3-state ownership + unit counters
    let mut unit_counts: HashMap<String, (usize, usize, usize, usize, Vec<String>)> = HashMap::new();

    let tx = db
        .conn_mut()
        .transaction()
        .map_err(|e| format!("begin cold_catalog tx: {e}"))?;

    tx.execute(
        "DELETE FROM unresolved_call_sites WHERE source_id = ?1",
        params![source_id],
    )
    .map_err(|e| format!("clear unresolved_call_sites: {e}"))?;
    tx.execute(
        "DELETE FROM cold_operation_provenances WHERE source_id = ?1",
        params![source_id],
    )
    .map_err(|e| format!("clear cold_operation_provenances: {e}"))?;

    // Batch clear cold catalog FTS rows for updated ops/units
    tx.execute(
        "DELETE FROM search_fts WHERE entity_type IN ('cold_unit','cold_op') AND domain_id = ?1",
        params![source_id],
    )
    .map_err(|e| format!("clear cold catalog fts: {e}"))?;

    {
        let mut unres_stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO unresolved_call_sites(site_id, source_id, file_path, line, raw_url, method, style, reason, updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)",
            )
            .map_err(|e| format!("prepare unresolved insert: {e}"))?;
        for (sid, fp, ln, raw_u, meth, style, reason) in &unresolved_rows {
            unres_stmt
                .execute(params![sid, source_id, fp, *ln as i64, raw_u, meth, style, reason, now])
                .map_err(|e| format!("insert unresolved '{sid}': {e}"))?;
        }
    }

    let mut ops_written = 0usize;
    {
        let mut ins_cc_op = tx
            .prepare(
                r#"
                INSERT OR REPLACE INTO cold_catalog_ops(
                    op_id, connector_id, protocol, method, norm_path, dispatch_key, encoding,
                    side_effect_class, summary, unit_id, ownership, target_module_id,
                    fan_in_modules, evidence_tier, contract_hash, client_hint, updated_at
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17)
                "#,
            )
            .map_err(|e| format!("prepare cold_catalog_ops: {e}"))?;
        let mut ins_prov = tx
            .prepare(
                "INSERT OR REPLACE INTO cold_operation_provenances(op_id, source_id, source_kind, file_path, line, symbol_name, client_hint, raw_url) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)",
            )
            .map_err(|e| format!("prepare cold_operation_provenances: {e}"))?;
        let mut ins_schema = tx
            .prepare(
                "INSERT OR REPLACE INTO operation_schemas(op_id, request_schema_json, response_schema_json, success_codes_json, updated_at) VALUES (?1,?2,?3,?4,?5)",
            )
            .map_err(|e| format!("prepare operation_schemas: {e}"))?;
        let mut ins_op = tx
            .prepare(
                r#"
                INSERT INTO operations(
                    op_id, connector_id, protocol, method, norm_path, dispatch_key, encoding,
                    mutation, side_effect_class, post_read_only_confirmed, success_codes_json,
                    contract_hash, evidence_tier, schema_json, source_refs_json, upstream_stale, updated_at
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,0,?10,?11,?12,?13,?14,0,?15)
                ON CONFLICT(op_id) DO UPDATE SET
                    evidence_tier = CASE
                        WHEN operations.evidence_tier = 'runtime_validated' THEN 'runtime_validated'
                        WHEN excluded.evidence_tier = 'source_confirmed' THEN 'source_confirmed'
                        ELSE operations.evidence_tier
                    END,
                    contract_hash = excluded.contract_hash,
                    schema_json = excluded.schema_json,
                    source_refs_json = excluded.source_refs_json,
                    updated_at = excluded.updated_at
                "#,
            )
            .map_err(|e| format!("prepare operations bridge: {e}"))?;
        let mut ins_fts = tx
            .prepare(
                "INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body) VALUES (?1,?2,?3,?4,?5)",
            )
            .map_err(|e| format!("prepare cold fts: {e}"))?;

        for agg in ops_map.values() {
            let fan_in_modules = agg.unit_hits.len().max(1);
            let fan_in_pages = agg.file_hits.len();
            let primary_unit = agg
                .unit_hits
                .iter()
                .max_by(|(ua, ca), (ub, cb)| ca.cmp(cb).then_with(|| ub.cmp(ua)))
                .map(|(u, _)| u.clone())
                .unwrap_or_else(|| "dir:default".to_string());

            let (ownership, target_module_id) =
                if fan_in_modules >= 3 || fan_in_pages >= 5 || is_shared_utility_path(&agg.norm_path)
                {
                    ("shared_ref".to_string(), "common.shared".to_string())
                } else {
                    ("primary_owner".to_string(), primary_unit.clone())
                };

            let op_ir = OperationIR {
                op_id: agg.op_id.clone(),
                connector_id: agg.connector_id.clone(),
                method: agg.method.clone(),
                norm_path: agg.norm_path.clone(),
                encoding: agg.encoding.clone(),
                mutation: agg.side_effect_class != SIDE_EFFECT_READ_ONLY,
                success_codes: vec!["0".into(), "200".into()],
                request_schema: agg.request_schema.clone(),
                response_schema: agg.response_schema.clone(),
                contract_hash: String::new(),
                evidence_tier: agg.evidence_tier.clone(),
                upstream_stale: false,
                source_refs: agg.source_refs.clone(),
                updated_at: now.clone(),
            };
            let contract_hash = compute_operation_contract_hash(&op_ir);
            let req_s = serde_json::to_string(&agg.request_schema).unwrap_or_else(|_| "{}".into());
            let resp_s = serde_json::to_string(&agg.response_schema).unwrap_or_else(|_| "{}".into());
            let sc_s = r#"["0","200"]"#;
            let schema_combined = serde_json::json!({
                "request": agg.request_schema,
                "response": agg.response_schema
            })
            .to_string();
            let refs_s = serde_json::to_string(&agg.source_refs).unwrap_or_else(|_| "[]".into());

            ins_cc_op
                .execute(params![
                    agg.op_id,
                    agg.connector_id,
                    agg.protocol,
                    agg.method,
                    agg.norm_path,
                    agg.dispatch_key,
                    agg.encoding,
                    agg.side_effect_class,
                    agg.summary,
                    primary_unit,
                    ownership,
                    target_module_id,
                    fan_in_modules as i64,
                    agg.evidence_tier,
                    contract_hash,
                    agg.client_hint,
                    now
                ])
                .map_err(|e| format!("insert cold_catalog_op '{}': {e}", agg.op_id))?;

            ins_schema
                .execute(params![agg.op_id, req_s, resp_s, sc_s, now])
                .map_err(|e| format!("insert operation_schemas '{}': {e}", agg.op_id))?;

            ins_op
                .execute(params![
                    agg.op_id,
                    agg.connector_id,
                    agg.protocol,
                    agg.method,
                    agg.norm_path,
                    agg.dispatch_key,
                    agg.encoding,
                    if op_ir.mutation { 1i64 } else { 0i64 },
                    agg.side_effect_class,
                    sc_s,
                    contract_hash,
                    agg.evidence_tier,
                    schema_combined,
                    refs_s,
                    now
                ])
                .map_err(|e| format!("bridge operation '{}': {e}", agg.op_id))?;

            for (sid, sk, fp, ln, sym, ch, ru) in &agg.provenances {
                let _ = ins_prov.execute(params![
                    agg.op_id,
                    sid,
                    sk,
                    fp,
                    *ln as i64,
                    sym,
                    ch,
                    ru
                ]);
            }

            ins_fts
                .execute(params![
                    "cold_op",
                    agg.op_id,
                    source_id,
                    agg.summary,
                    format!("{} {} {} {}", agg.connector_id, agg.method, agg.norm_path, primary_unit)
                ])
                .map_err(|e| format!("insert cold_op fts: {e}"))?;

            // Accumulate unit counts across all referencing units (marking non-primary refs as external_dep or shared_ref)
            for ref_unit in agg.unit_hits.keys() {
                let c = unit_counts
                    .entry(ref_unit.clone())
                    .or_insert_with(|| (0, 0, 0, 0, Vec::new()));
                c.0 += 1;
                if ownership == "shared_ref" {
                    c.2 += 1;
                } else if ref_unit == &primary_unit {
                    c.1 += 1;
                } else {
                    c.3 += 1;
                }
                if c.4.len() < 5 && !c.4.contains(&agg.norm_path) {
                    c.4.push(agg.norm_path.clone());
                }
            }
            ops_written += 1;
        }

        let mut ins_unit = tx
            .prepare(
                r#"
                INSERT INTO cold_catalog_units(
                    unit_id, title, slug, facet, source_kinds_json, source_globs_json,
                    op_count, primary_op_count, shared_op_count, external_op_count,
                    sample_paths_json, updated_at
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12)
                ON CONFLICT(unit_id) DO UPDATE SET
                    title = excluded.title,
                    source_kinds_json = excluded.source_kinds_json,
                    source_globs_json = excluded.source_globs_json,
                    op_count = excluded.op_count,
                    primary_op_count = excluded.primary_op_count,
                    shared_op_count = excluded.shared_op_count,
                    external_op_count = excluded.external_op_count,
                    sample_paths_json = excluded.sample_paths_json,
                    updated_at = excluded.updated_at
                "#,
            )
            .map_err(|e| format!("prepare cold_catalog_units: {e}"))?;

        for (uid, (title, slug, facet, kinds, globs)) in &unit_meta {
            let (total_c, pri_c, shr_c, ext_c, samples) = unit_counts
                .get(uid)
                .cloned()
                .unwrap_or((0, 0, 0, 0, vec![]));
            let kinds_vec: Vec<String> = kinds.iter().cloned().collect();
            let globs_vec: Vec<String> = globs.iter().cloned().collect();
            ins_unit
                .execute(params![
                    uid,
                    title,
                    slug,
                    facet,
                    serde_json::to_string(&kinds_vec).unwrap_or_else(|_| "[]".into()),
                    serde_json::to_string(&globs_vec).unwrap_or_else(|_| "[]".into()),
                    total_c as i64,
                    pri_c as i64,
                    shr_c as i64,
                    ext_c as i64,
                    serde_json::to_string(&samples).unwrap_or_else(|_| "[]".into()),
                    now
                ])
                .map_err(|e| format!("upsert cold_catalog_unit '{uid}': {e}"))?;

            ins_fts
                .execute(params![
                    "cold_unit",
                    uid,
                    source_id,
                    title,
                    format!("{} {} {}", slug, facet, samples.join(" "))
                ])
                .map_err(|e| format!("insert cold_unit fts: {e}"))?;
        }
    }

    tx.commit()
        .map_err(|e| format!("commit cold_catalog tx: {e}"))?;
    Ok(ops_written)
}
