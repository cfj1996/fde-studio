use rusqlite::{params, Transaction};

use crate::lang_registry::{extract_sfc_script_blocks, ExtractorKind};
use crate::recognition::call_sites::{extract_text_fallback_call_sites, extract_ts_call_sites};
use crate::recognition::model::{CallSite, FileImport, FileInventoryEntry};

use super::lang_go::parse_go_file;
use super::lang_java::parse_java_file;
use super::lang_ts::parse_ts_file;
use super::lang_ts_imports::extract_ts_file_imports;
use super::types::ParsedFileGraph;

pub(crate) fn parse_with_extractor(
    extractor: ExtractorKind,
    source_id: &str,
    rel_path: &str,
    content: &str,
) -> (ParsedFileGraph, Vec<FileImport>, Vec<CallSite>) {
    match extractor {
        ExtractorKind::AstJava => (parse_java_file(source_id, rel_path, content), vec![], vec![]),
        ExtractorKind::AstGo => (parse_go_file(source_id, rel_path, content), vec![], vec![]),
        ExtractorKind::AstTs => {
            let graph = parse_ts_file(source_id, rel_path, content, false);
            let imports = extract_ts_file_imports(source_id, rel_path, content, false, 0);
            let sites = extract_ts_call_sites(source_id, rel_path, content, false, 0, &graph.symbols);
            (graph, imports, sites)
        }
        ExtractorKind::AstTsx => {
            let graph = parse_ts_file(source_id, rel_path, content, true);
            let imports = extract_ts_file_imports(source_id, rel_path, content, true, 0);
            let sites = extract_ts_call_sites(source_id, rel_path, content, true, 0, &graph.symbols);
            (graph, imports, sites)
        }
        ExtractorKind::Sfc => {
            let blocks = extract_sfc_script_blocks(content);
            let mut merged = ParsedFileGraph::default();
            let mut imports = Vec::new();
            let mut sites = Vec::new();
            for block in blocks {
                let is_tsx = matches!(block.lang.as_str(), "tsx" | "jsx");
                let mut g = parse_ts_file(source_id, rel_path, &block.content, is_tsx);
                for s in &mut g.symbols {
                    s.start_line += block.line_offset;
                    s.end_line += block.line_offset;
                }
                imports.extend(extract_ts_file_imports(
                    source_id,
                    rel_path,
                    &block.content,
                    is_tsx,
                    block.line_offset,
                ));
                sites.extend(extract_ts_call_sites(
                    source_id,
                    rel_path,
                    &block.content,
                    is_tsx,
                    block.line_offset,
                    &g.symbols,
                ));
                merged.symbols.extend(g.symbols);
                merged.edges.extend(g.edges);
            }
            (merged, imports, sites)
        }
        ExtractorKind::TextFallback => (
            ParsedFileGraph::default(),
            vec![],
            extract_text_fallback_call_sites(source_id, rel_path, content),
        ),
        ExtractorKind::None => (ParsedFileGraph::default(), vec![], vec![]),
    }
}

pub(crate) fn upsert_file_inventory_tx(
    tx: &Transaction<'_>,
    entry: &FileInventoryEntry,
) -> Result<(), String> {
    tx.execute(
        "INSERT OR REPLACE INTO file_inventory(source_id,file_path,ext,language,extractor,status,reason,decided_by) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)",
        params![
            entry.source_id,
            entry.file_path,
            entry.ext,
            entry.language,
            entry.extractor,
            entry.status,
            entry.reason,
            entry.decided_by
        ],
    )
    .map_err(|e| format!("upsert file_inventory '{}': {e}", entry.file_path))?;
    Ok(())
}

pub(crate) fn replace_file_imports_for_file_tx(
    tx: &Transaction<'_>,
    source_id: &str,
    rel_path: &str,
    imports: &[FileImport],
) -> Result<(), String> {
    tx.execute(
        "DELETE FROM file_imports WHERE source_id = ?1 AND from_file = ?2",
        params![source_id, rel_path],
    )
    .map_err(|e| format!("delete file_imports '{rel_path}': {e}"))?;
    for imp in imports {
        let names = serde_json::to_string(&imp.imported_names).unwrap_or_else(|_| "[]".into());
        tx.execute(
            "INSERT OR REPLACE INTO file_imports(source_id,from_file,specifier,to_file,imported_names,kind,line) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            params![
                imp.source_id,
                imp.from_file,
                imp.specifier,
                imp.to_file,
                names,
                imp.kind,
                imp.line as i64
            ],
        )
        .map_err(|e| format!("insert file_import '{}': {e}", imp.specifier))?;
    }
    Ok(())
}

pub(crate) fn replace_call_sites_for_file_tx(
    tx: &Transaction<'_>,
    source_id: &str,
    rel_path: &str,
    sites: &[CallSite],
) -> Result<(), String> {
    tx.execute(
        "DELETE FROM call_sites WHERE source_id = ?1 AND file_path = ?2",
        params![source_id, rel_path],
    )
    .map_err(|e| format!("delete call_sites '{rel_path}': {e}"))?;
    for s in sites {
        tx.execute(
            "INSERT OR REPLACE INTO call_sites(site_id,source_id,file_path,line,enclosing_symbol_id,raw_method,method,raw_url,norm_path,style,confidence) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11)",
            params![
                s.site_id,
                s.source_id,
                s.file_path,
                s.line as i64,
                s.enclosing_symbol_id,
                s.raw_method,
                s.method,
                s.raw_url,
                s.norm_path,
                s.style,
                s.confidence
            ],
        )
        .map_err(|e| format!("insert call_site '{}': {e}", s.site_id))?;
    }
    Ok(())
}

pub(crate) fn delete_recognition_for_file_tx(
    tx: &Transaction<'_>,
    source_id: &str,
    rel_path: &str,
) {
    let _ = tx.execute(
        "DELETE FROM file_inventory WHERE source_id = ?1 AND file_path = ?2",
        params![source_id, rel_path],
    );
    let _ = tx.execute(
        "DELETE FROM file_imports WHERE source_id = ?1 AND from_file = ?2",
        params![source_id, rel_path],
    );
    let _ = tx.execute(
        "DELETE FROM call_sites WHERE source_id = ?1 AND file_path = ?2",
        params![source_id, rel_path],
    );
}
