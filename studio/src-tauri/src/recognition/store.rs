use rusqlite::params;
use std::collections::HashSet;

use crate::map_db::MapDb;

use super::model::{
    BsgEdge, BsgNode, CallSite, FeatureOperation, FileImport, FileInventoryEntry,
    NodeKnowledgeLink, RecognitionReport,
};

pub fn clear_source_recognition_inputs(db: &mut MapDb, source_id: &str) -> Result<(), String> {
    let tx = db.conn_mut().transaction().map_err(|e| format!("tx clear inputs: {e}"))?;
    tx.execute("DELETE FROM file_inventory WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("clear file_inventory: {e}"))?;
    tx.execute("DELETE FROM file_imports WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("clear file_imports: {e}"))?;
    tx.execute("DELETE FROM call_sites WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("clear call_sites: {e}"))?;
    tx.commit().map_err(|e| format!("commit clear inputs: {e}"))
}

pub fn replace_file_inventory(
    db: &mut MapDb,
    source_id: &str,
    entries: &[FileInventoryEntry],
) -> Result<(), String> {
    let tx = db.conn_mut().transaction().map_err(|e| format!("tx inventory: {e}"))?;
    tx.execute("DELETE FROM file_inventory WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("delete inventory: {e}"))?;
    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO file_inventory(source_id,file_path,ext,language,extractor,status,reason,decided_by) VALUES (?1,?2,?3,?4,?5,?6,?7,?8)",
            )
            .map_err(|e| format!("prepare inventory: {e}"))?;
        for e in entries {
            stmt.execute(params![
                e.source_id, e.file_path, e.ext, e.language, e.extractor, e.status, e.reason, e.decided_by
            ])
            .map_err(|err| format!("insert inventory '{}': {err}", e.file_path))?;
        }
    }
    tx.commit().map_err(|e| format!("commit inventory: {e}"))
}

pub fn replace_file_imports(
    db: &mut MapDb,
    source_id: &str,
    imports: &[FileImport],
) -> Result<(), String> {
    let tx = db.conn_mut().transaction().map_err(|e| format!("tx imports: {e}"))?;
    tx.execute("DELETE FROM file_imports WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("delete imports: {e}"))?;
    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO file_imports(source_id,from_file,specifier,to_file,imported_names,kind,line) VALUES (?1,?2,?3,?4,?5,?6,?7)",
            )
            .map_err(|e| format!("prepare imports: {e}"))?;
        for imp in imports {
            let names_json = serde_json::to_string(&imp.imported_names).unwrap_or_else(|_| "[]".into());
            stmt.execute(params![
                imp.source_id, imp.from_file, imp.specifier, imp.to_file, names_json, imp.kind, imp.line as i64
            ])
            .map_err(|err| format!("insert import '{}': {err}", imp.specifier))?;
        }
    }
    tx.commit().map_err(|e| format!("commit imports: {e}"))
}

pub fn replace_call_sites(
    db: &mut MapDb,
    source_id: &str,
    sites: &[CallSite],
) -> Result<(), String> {
    let tx = db.conn_mut().transaction().map_err(|e| format!("tx call_sites: {e}"))?;
    tx.execute("DELETE FROM call_sites WHERE source_id = ?1", params![source_id])
        .map_err(|e| format!("delete call_sites: {e}"))?;
    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO call_sites(site_id,source_id,file_path,line,enclosing_symbol_id,raw_method,method,raw_url,norm_path,style,confidence) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11)",
            )
            .map_err(|e| format!("prepare call_sites: {e}"))?;
        for s in sites {
            stmt.execute(params![
                s.site_id, s.source_id, s.file_path, s.line as i64, s.enclosing_symbol_id,
                s.raw_method, s.method, s.raw_url, s.norm_path, s.style, s.confidence
            ])
            .map_err(|err| format!("insert call_site '{}': {err}", s.site_id))?;
        }
    }
    tx.commit().map_err(|e| format!("commit call_sites: {e}"))
}

/// Validates and persists the full BSG snapshot atomically.
/// Enforces invariant: each `op_key` has at most one `relation = 'owned'` row.
pub fn replace_bsg_snapshot(
    db: &mut MapDb,
    nodes: &[BsgNode],
    edges: &[BsgEdge],
    ops: &[FeatureOperation],
    knowledge: &[NodeKnowledgeLink],
) -> Result<(), String> {
    let mut owned_ops: HashSet<&str> = HashSet::new();
    for op in ops {
        if op.relation == "owned" && !owned_ops.insert(op.op_key.as_str()) {
            return Err(format!(
                "BSG invariant violation: duplicate owned relation for op_key '{}'",
                op.op_key
            ));
        }
    }

    let tx = db.conn_mut().transaction().map_err(|e| format!("tx bsg: {e}"))?;
    tx.execute("DELETE FROM bsg_nodes", []).map_err(|e| format!("clear bsg_nodes: {e}"))?;
    tx.execute("DELETE FROM bsg_edges", []).map_err(|e| format!("clear bsg_edges: {e}"))?;
    tx.execute("DELETE FROM feature_operations", []).map_err(|e| format!("clear feat_ops: {e}"))?;
    tx.execute("DELETE FROM node_knowledge_links", []).map_err(|e| format!("clear nkl: {e}"))?;

    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO bsg_nodes(key,kind,parent_key,title,title_source,confidence,source_id,permission_key,evidence_json,updated_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)",
            )
            .map_err(|e| format!("prepare bsg_nodes: {e}"))?;
        for n in nodes {
            stmt.execute(params![
                n.key, n.kind, n.parent_key, n.title, n.title_source, n.confidence,
                n.source_id, n.permission_key, n.evidence_json.to_string(), n.updated_at
            ])
            .map_err(|err| format!("insert bsg_node '{}': {err}", n.key))?;
        }
    }

    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO bsg_edges(from_key,to_key,kind,confidence,evidence_json) VALUES (?1,?2,?3,?4,?5)",
            )
            .map_err(|e| format!("prepare bsg_edges: {e}"))?;
        for e in edges {
            stmt.execute(params![e.from_key, e.to_key, e.kind, e.confidence, e.evidence_json.to_string()])
                .map_err(|err| format!("insert bsg_edge: {err}"))?;
        }
    }

    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO feature_operations(feature_key,op_key,relation,call_count,import_distance,light_state,contract_status,contract_fact_id,param_skeleton_json) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9)",
            )
            .map_err(|e| format!("prepare feat_ops: {e}"))?;
        for op in ops {
            let skel = serde_json::to_string(&op.param_skeleton).unwrap_or_else(|_| "[]".into());
            stmt.execute(params![
                op.feature_key, op.op_key, op.relation, op.call_count as i64, op.import_distance as i64,
                op.light_state, op.contract_status, op.contract_fact_id, skel
            ])
            .map_err(|err| format!("insert feat_op '{}': {err}", op.op_key))?;
        }
    }

    {
        let mut stmt = tx
            .prepare(
                "INSERT OR REPLACE INTO node_knowledge_links(node_key,fact_id,score,method) VALUES (?1,?2,?3,?4)",
            )
            .map_err(|e| format!("prepare nkl: {e}"))?;
        for k in knowledge {
            stmt.execute(params![k.node_key, k.fact_id, k.score, k.method])
                .map_err(|err| format!("insert nkl: {err}"))?;
        }
    }

    tx.commit().map_err(|e| format!("commit bsg: {e}"))
}

pub fn save_recognition_report(
    db: &MapDb,
    report_id: &str,
    created_at: &str,
    report: &RecognitionReport,
) -> Result<(), String> {
    let json = serde_json::to_string(report).map_err(|e| format!("serialize report: {e}"))?;
    db.conn()
        .execute(
            "INSERT OR REPLACE INTO recognition_reports(report_id, created_at, metrics_json) VALUES (?1,?2,?3)",
            params![report_id, created_at, json],
        )
        .map_err(|e| format!("save recognition_report: {e}"))?;
    Ok(())
}

pub fn load_file_imports(db: &MapDb, source_id: &str) -> Result<Vec<FileImport>, String> {
    let mut stmt = db
        .conn()
        .prepare("SELECT source_id,from_file,specifier,to_file,imported_names,kind,line FROM file_imports WHERE source_id = ?1")
        .map_err(|e| format!("prepare load_file_imports: {e}"))?;
    let rows = stmt
        .query_map(params![source_id], |r| {
            let names_raw: String = r.get(4)?;
            Ok(FileImport {
                source_id: r.get(0)?,
                from_file: r.get(1)?,
                specifier: r.get(2)?,
                to_file: r.get(3)?,
                imported_names: serde_json::from_str(&names_raw).unwrap_or_default(),
                kind: r.get(5)?,
                line: r.get::<_, i64>(6)?.max(1) as usize,
            })
        })
        .map_err(|e| format!("query load_file_imports: {e}"))?;
    Ok(rows.flatten().collect())
}

pub fn load_call_sites(db: &MapDb, source_id: &str) -> Result<Vec<CallSite>, String> {
    let mut stmt = db
        .conn()
        .prepare("SELECT site_id,source_id,file_path,line,enclosing_symbol_id,raw_method,method,raw_url,norm_path,style,confidence FROM call_sites WHERE source_id = ?1")
        .map_err(|e| format!("prepare load_call_sites: {e}"))?;
    let rows = stmt
        .query_map(params![source_id], |r| {
            Ok(CallSite {
                site_id: r.get(0)?,
                source_id: r.get(1)?,
                file_path: r.get(2)?,
                line: r.get::<_, i64>(3)?.max(1) as usize,
                enclosing_symbol_id: r.get(4)?,
                raw_method: r.get(5)?,
                method: r.get(6)?,
                raw_url: r.get(7)?,
                norm_path: r.get(8)?,
                style: r.get(9)?,
                confidence: r.get(10)?,
                param_keys: vec![],
                client_hint: None,
            })
        })
        .map_err(|e| format!("query load_call_sites: {e}"))?;
    Ok(rows.flatten().collect())
}
