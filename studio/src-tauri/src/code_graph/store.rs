use ignore::WalkBuilder;
use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::Path;
use std::time::UNIX_EPOCH;

use crate::lang_registry::{detect_file, load_project_profile, ExtractorKind, ProjectProfile};
use crate::map_db::{now_rfc3339, MapDb};
use crate::recognition::model::FileInventoryEntry;

use super::store_writes::{
    delete_recognition_for_file_tx, parse_with_extractor, replace_call_sites_for_file_tx,
    replace_file_imports_for_file_tx, upsert_file_inventory_tx,
};
use super::types::{normalize_http_path, GraphIndexSummary, MAX_LOW_CONFIDENCE_FANOUT};

/// Incrementally parses repository files via `lang_registry` + Tree-sitter directly into
/// `.fde/index.sqlite` (`code_files`, `code_symbols`, `code_edges`, `file_inventory`,
/// `file_imports`, `call_sites`), skipping unchanged files.
pub fn index_repo_into_code_graph(
    db: &mut MapDb,
    source_id: &str,
    repo_dir: &Path,
) -> Result<GraphIndexSummary, String> {
    let profile = load_project_profile(repo_dir, &Default::default(), &[], &[]);
    index_repo_with_profile(db, source_id, repo_dir, &profile)
}

pub fn index_repo_with_profile(
    db: &mut MapDb,
    source_id: &str,
    repo_dir: &Path,
    profile: &ProjectProfile,
) -> Result<GraphIndexSummary, String> {
    if !repo_dir.exists() {
        return Err(format!("repo_dir does not exist: {}", repo_dir.display()));
    }

    let mut existing_files: HashMap<String, (u64, String, String)> = HashMap::new();
    {
        let mut stmt = db
            .conn()
            .prepare("SELECT file_path, size_bytes, mtime_nanos, sha256 FROM code_files WHERE source_id = ?1")
            .map_err(|e| format!("prepare existing code_files: {e}"))?;
        let rows = stmt
            .query_map(params![source_id], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, i64>(1)? as u64,
                    r.get::<_, String>(2)?,
                    r.get::<_, String>(3)?,
                ))
            })
            .map_err(|e| format!("query existing code_files: {e}"))?;
        for row in rows.flatten() {
            existing_files.insert(row.0, (row.1, row.2, row.3));
        }
    }

    let mut summary = GraphIndexSummary::default();
    let mut seen_paths: HashSet<String> = HashSet::new();
    let now = now_rfc3339();

    let walker = WalkBuilder::new(repo_dir)
        .hidden(true)
        .git_ignore(true)
        .git_global(true)
        .git_exclude(true)
        .filter_entry(|entry| {
            let name = entry.file_name().to_str().unwrap_or("");
            !matches!(name, ".git" | "node_modules" | "target" | "dist" | "build" | ".fde")
        })
        .build();

    let tx = db
        .conn_mut()
        .transaction()
        .map_err(|e| format!("begin code_graph tx: {e}"))?;

    for entry in walker.flatten() {
        if !entry.file_type().map(|ft| ft.is_file()).unwrap_or(false) {
            continue;
        }
        let path = entry.path();
        let rel = path
            .strip_prefix(repo_dir)
            .unwrap_or(path)
            .to_string_lossy()
            .replace('\\', "/");
        let ext = path
            .extension()
            .and_then(|e| e.to_str())
            .map(|s| s.to_ascii_lowercase())
            .unwrap_or_default();
        seen_paths.insert(rel.clone());
        summary.files_scanned += 1;

        let meta = match fs::metadata(path) {
            Ok(m) => m,
            Err(_) => continue,
        };
        let size = meta.len();
        let mtime_nanos = meta
            .modified()
            .ok()
            .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
            .map(|d| d.as_nanos().to_string())
            .unwrap_or_else(|| "0".to_string());

        if let Some((prev_size, prev_mtime, _)) = existing_files.get(&rel) {
            if *prev_size == size && *prev_mtime == mtime_nanos {
                summary.files_skipped += 1;
                continue;
            }
        }

        let raw_bytes = if size > (2 * 1024 * 1024) as u64 {
            vec![0u8; 2 * 1024 * 1024 + 1]
        } else {
            match fs::read(path) {
                Ok(b) => b,
                Err(_) => continue,
            }
        };
        let decision = detect_file(&rel, &raw_bytes, profile);
        let inv_entry = FileInventoryEntry {
            source_id: source_id.to_string(),
            file_path: rel.clone(),
            ext,
            language: decision.language.as_str().to_string(),
            extractor: decision.extractor.as_str().to_string(),
            status: decision.status.clone(),
            reason: decision.reason.clone(),
            decided_by: decision.decided_by.clone(),
        };
        upsert_file_inventory_tx(&tx, &inv_entry)?;

        if decision.status == "excluded" || decision.extractor == ExtractorKind::None {
            continue;
        }

        let content = String::from_utf8_lossy(&raw_bytes);
        let sha = hex::encode(Sha256::digest(&raw_bytes));
        if let Some((_, _, prev_sha)) = existing_files.get(&rel) {
            if *prev_sha == sha {
                let _ = tx.execute(
                    "UPDATE code_files SET mtime_nanos = ?1, size_bytes = ?2, updated_at = ?3 WHERE source_id = ?4 AND file_path = ?5",
                    params![mtime_nanos, size as i64, now, source_id, rel],
                );
                summary.files_skipped += 1;
                continue;
            }
        }

        // Atomic per-file replacement (zero JSON full-file rewrite)
        tx.execute("DELETE FROM code_symbols WHERE file_path = ?1 AND source_id = ?2", params![rel, source_id])
            .map_err(|e| format!("delete old symbols: {e}"))?;
        tx.execute("DELETE FROM code_edges WHERE file_path = ?1 AND source_id = ?2", params![rel, source_id])
            .map_err(|e| format!("delete old edges: {e}"))?;

        let (parsed, file_imports, call_sites) =
            parse_with_extractor(decision.extractor, source_id, &rel, &content);
        replace_file_imports_for_file_tx(&tx, source_id, &rel, &file_imports)?;
        replace_call_sites_for_file_tx(&tx, source_id, &rel, &call_sites)?;
        let lang = decision.language.as_str();
        for sym in &parsed.symbols {
            tx.execute(
                r#"
                INSERT OR REPLACE INTO code_symbols(
                    symbol_id, source_id, file_path, language, kind, name, qualified_name,
                    signature, http_method, http_path, start_line, end_line, in_degree, meta_json
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,0,?13)
                "#,
                params![
                    sym.symbol_id,
                    sym.source_id,
                    sym.file_path,
                    sym.language,
                    sym.kind,
                    sym.name,
                    sym.qualified_name,
                    sym.signature,
                    sym.http_method,
                    sym.http_path,
                    sym.start_line as i64,
                    sym.end_line as i64,
                    sym.meta_json.to_string(),
                ],
            )
            .map_err(|e| format!("insert code_symbol: {e}"))?;
        }

        for edge in &parsed.edges {
            tx.execute(
                r#"
                INSERT OR REPLACE INTO code_edges(
                    edge_id, source_id, file_path, from_symbol_id, to_symbol_id,
                    target_name, target_qualifier, edge_kind, confidence, reason
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)
                "#,
                params![
                    edge.edge_id,
                    edge.source_id,
                    edge.file_path,
                    edge.from_symbol_id,
                    edge.to_symbol_id,
                    edge.target_name,
                    edge.target_qualifier,
                    edge.edge_kind,
                    edge.confidence,
                    edge.reason,
                ],
            )
            .map_err(|e| format!("insert code_edge: {e}"))?;
        }

        tx.execute(
            r#"
            INSERT OR REPLACE INTO code_files(file_path, source_id, language, sha256, size_bytes, mtime_nanos, updated_at)
            VALUES (?1,?2,?3,?4,?5,?6,?7)
            "#,
            params![rel, source_id, lang, sha, size as i64, mtime_nanos, now],
        )
        .map_err(|e| format!("upsert code_files: {e}"))?;
        summary.files_updated += 1;
    }

    // Remove deleted files
    for old_path in existing_files.keys() {
        if !seen_paths.contains(old_path) {
            let _ = tx.execute("DELETE FROM code_files WHERE file_path = ?1 AND source_id = ?2", params![old_path, source_id]);
            let _ = tx.execute("DELETE FROM code_symbols WHERE file_path = ?1 AND source_id = ?2", params![old_path, source_id]);
            let _ = tx.execute("DELETE FROM code_edges WHERE file_path = ?1 AND source_id = ?2", params![old_path, source_id]);
            delete_recognition_for_file_tx(&tx, source_id, old_path);
        }
    }

    tx.commit().map_err(|e| format!("commit code_graph tx: {e}"))?;

    resolve_edges_and_degrees(db, source_id)?;
    summary.aligned_routes = align_code_routes_with_facts(db)?;

    summary.symbols_count = db
        .conn()
        .query_row("SELECT COUNT(*) FROM code_symbols", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0) as usize;
    summary.edges_count = db
        .conn()
        .query_row("SELECT COUNT(*) FROM code_edges WHERE to_symbol_id IS NOT NULL", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0) as usize;
    summary.low_confidence_edges = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM code_edges WHERE to_symbol_id IS NOT NULL AND confidence = 'low'",
            [],
            |r| r.get::<_, i64>(0),
        )
        .unwrap_or(0) as usize;

    Ok(summary)
}

/// Resolves unresolved edges against known symbols with strict fanout guard (P0-1):
/// - Exact qualified match (`Qualifier.method`) -> `high`
/// - Unique global name match -> `high`
/// - 2..=MAX_LOW_CONFIDENCE_FANOUT candidates -> `low` (candidates for LLM `studio_edge_verify`)
/// - > MAX_LOW_CONFIDENCE_FANOUT ambiguous matches -> dropped (prevents false-positive hairball)
fn resolve_edges_and_degrees(db: &mut MapDb, source_id: &str) -> Result<(), String> {
    let mut by_name: HashMap<String, Vec<(String, String)>> = HashMap::new();
    let mut by_qname: HashMap<String, String> = HashMap::new();
    {
        let mut stmt = db
            .conn()
            .prepare("SELECT symbol_id, name, qualified_name FROM code_symbols WHERE kind != 'file'")
            .map_err(|e| format!("prepare symbol index: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                ))
            })
            .map_err(|e| format!("query symbol index: {e}"))?;
        for (sid, name, qname) in rows.flatten() {
            by_qname.insert(qname.clone(), sid.clone());
            by_name.entry(name).or_default().push((sid, qname));
        }
    }

    let pending: Vec<(String, String, String, Option<String>, String)> = {
        let mut stmt = db
            .conn()
            .prepare(
                "SELECT edge_id, from_symbol_id, target_name, target_qualifier, confidence FROM code_edges WHERE source_id = ?1 AND to_symbol_id IS NULL",
            )
            .map_err(|e| format!("prepare unresolved edges: {e}"))?;
        let rows = stmt
            .query_map(params![source_id], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                    r.get::<_, Option<String>>(3)?,
                    r.get::<_, String>(4)?,
                ))
            })
            .map_err(|e| format!("query unresolved edges: {e}"))?;
        rows.flatten().collect()
    };

    let tx = db.conn_mut().transaction().map_err(|e| format!("begin resolve tx: {e}"))?;
    for (edge_id, from_id, tname, tqual, orig_conf) in pending {
        let mut resolved: Option<(String, String)> = None;
        if let Some(q) = tqual.as_deref().filter(|s| !s.is_empty()) {
            let candidate_q = format!("{q}.{tname}");
            if let Some(sid) = by_qname.get(&candidate_q) {
                if sid != &from_id {
                    resolved = Some((sid.clone(), "high".to_string()));
                }
            }
        }
        if resolved.is_none() {
            if let Some(cands) = by_name.get(&tname) {
                let filtered: Vec<&(String, String)> =
                    cands.iter().filter(|(sid, _)| sid != &from_id).collect();
                if filtered.len() == 1 {
                    let conf = if orig_conf == "low" { "low" } else { "high" };
                    resolved = Some((filtered[0].0.clone(), conf.to_string()));
                } else if filtered.len() >= 2 && filtered.len() <= MAX_LOW_CONFIDENCE_FANOUT {
                    resolved = Some((filtered[0].0.clone(), "low".to_string()));
                }
                // > MAX_LOW_CONFIDENCE_FANOUT: intentionally left unresolved (noise drop)
            }
        }
        if let Some((to_id, conf)) = resolved {
            let _ = tx.execute(
                "UPDATE code_edges SET to_symbol_id = ?1, confidence = ?2 WHERE edge_id = ?3",
                params![to_id, conf, edge_id],
            );
        }
    }

    // Recompute in_degree for Hub Node Blocking (in_degree > 80)
    tx.execute("UPDATE code_symbols SET in_degree = 0", [])
        .map_err(|e| format!("reset in_degree: {e}"))?;
    tx.execute(
        r#"
        UPDATE code_symbols
        SET in_degree = (
            SELECT COUNT(*) FROM code_edges
            WHERE code_edges.to_symbol_id = code_symbols.symbol_id
              AND code_edges.confidence != 'rejected'
        )
        "#,
        [],
    )
    .map_err(|e| format!("recompute in_degree: {e}"))?;
    tx.commit().map_err(|e| format!("commit resolve tx: {e}"))?;
    Ok(())
}

/// Cross-source alignment (`ALIGNS_WITH`, P1-1): links code HTTP route symbols with
/// OpenAPI / YApi / MCP `source_facts` sharing the same normalized `(HTTP Method, Path)`.
pub fn align_code_routes_with_facts(db: &mut MapDb) -> Result<usize, String> {
    let mut route_syms: HashMap<(String, String), Vec<String>> = HashMap::new();
    {
        let mut stmt = db
            .conn()
            .prepare("SELECT symbol_id, http_method, http_path FROM code_symbols WHERE http_method IS NOT NULL AND http_path IS NOT NULL")
            .map_err(|e| format!("prepare route_syms: {e}"))?;
        let rows = stmt
            .query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, String>(1)?,
                    r.get::<_, String>(2)?,
                ))
            })
            .map_err(|e| format!("query route_syms: {e}"))?;
        for (sid, m, p) in rows.flatten() {
            route_syms
                .entry((m.to_ascii_uppercase(), normalize_http_path(&p)))
                .or_default()
                .push(sid);
        }
    }

    if route_syms.is_empty() {
        return Ok(0);
    }

    let facts: Vec<(String, String)> = {
        let mut stmt = db
            .conn()
            .prepare("SELECT fact_id, payload_json FROM source_facts WHERE fact_type IN ('endpoint','mcp_tool') AND ignored = 0")
            .map_err(|e| format!("prepare endpoint facts: {e}"))?;
        let rows = stmt
            .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))
            .map_err(|e| format!("query endpoint facts: {e}"))?;
        rows.flatten().collect()
    };

    let now = now_rfc3339();
    let tx = db.conn_mut().transaction().map_err(|e| format!("begin align tx: {e}"))?;
    tx.execute("DELETE FROM source_alignments", [])
        .map_err(|e| format!("clear source_alignments: {e}"))?;

    let mut aligned = 0usize;
    for (fact_id, payload_str) in facts {
        let Ok(val) = serde_json::from_str::<serde_json::Value>(&payload_str) else {
            continue;
        };
        let method = val
            .get("method")
            .and_then(|v| v.as_str())
            .map(|s| s.to_ascii_uppercase())
            .unwrap_or_else(|| "GET".to_string());
        let Some(raw_path) = val.get("path").and_then(|v| v.as_str()) else {
            continue;
        };
        let norm_path = normalize_http_path(raw_path);
        if let Some(sids) = route_syms.get(&(method.clone(), norm_path.clone())) {
            for sid in sids {
                let aid = format!(
                    "aln_{}",
                    &hex::encode(Sha256::digest(format!("{sid}:{fact_id}").as_bytes()))[..16]
                );
                let _ = tx.execute(
                    "INSERT OR REPLACE INTO source_alignments(alignment_id, symbol_id, fact_id, http_method, normalized_path, confidence, created_at) VALUES (?1,?2,?3,?4,?5,'high',?6)",
                    params![aid, sid, fact_id, method, norm_path, now],
                );
                aligned += 1;
            }
        }
    }

    tx.commit().map_err(|e| format!("commit align tx: {e}"))?;
    Ok(aligned)
}

/// Best-effort post-ingestion hook: indexes code_repo into SQLite AST graph, and refreshes
/// cross-source `ALIGNS_WITH` whenever OpenAPI / MCP / code sources finish indexing.
pub fn post_ingest_code_graph_hook(pack_dir: &Path, source_id: &str, kind: &str, raw_locator: &str) {
    let Ok(mut db) = MapDb::open_for_pack(pack_dir) else {
        return;
    };
    if kind == "code_repo" {
        let p = Path::new(raw_locator);
        let target = if p.is_absolute() { p.to_path_buf() } else { pack_dir.join(p) };
        if target.is_dir() {
            crate::recognition::save_local_source_path(pack_dir, source_id, &target);
            let _ = index_repo_into_code_graph(&mut db, source_id, &target);
        }
    } else if matches!(kind, "openapi" | "mcp_dev") {
        let _ = align_code_routes_with_facts(&mut db);
    }
}
