use rusqlite::params;
use std::collections::{HashSet, VecDeque};
use std::path::Path;

use crate::map_db::MapDb;

use super::types::{
    is_stopword_type, CallChainNode, CodeEdge, CodeGraphSubgraph, CodeSymbol,
    LowConfidenceEdgeView, NodeCallChainResponse, DEFAULT_MAX_HOPS, DEFAULT_MAX_NODES_PER_SEED,
    DEFAULT_PROMPT_TOKEN_BUDGET, HUB_NODE_IN_DEGREE_LIMIT,
};

fn load_symbol(db: &MapDb, symbol_id: &str) -> Option<CodeSymbol> {
    db.conn()
        .query_row(
            r#"
            SELECT symbol_id, source_id, file_path, language, kind, name, qualified_name,
                   signature, http_method, http_path, start_line, end_line, in_degree, meta_json
            FROM code_symbols WHERE symbol_id = ?1
            "#,
            params![symbol_id],
            |r| {
                let meta_str: String = r.get(13)?;
                Ok(CodeSymbol {
                    symbol_id: r.get(0)?,
                    source_id: r.get(1)?,
                    file_path: r.get(2)?,
                    language: r.get(3)?,
                    kind: r.get(4)?,
                    name: r.get(5)?,
                    qualified_name: r.get(6)?,
                    signature: r.get(7)?,
                    http_method: r.get(8)?,
                    http_path: r.get(9)?,
                    start_line: r.get::<_, i64>(10)? as usize,
                    end_line: r.get::<_, i64>(11)? as usize,
                    in_degree: r.get::<_, i64>(12)? as usize,
                    meta_json: serde_json::from_str(&meta_str)
                        .unwrap_or_else(|_| serde_json::json!({})),
                })
            },
        )
        .ok()
}

/// Directed downstream 2~3-hop GraphRAG subgraph builder with 3 anti-explosion gates (P1-2):
/// 1. Hub Node Blocking (`in_degree > HUB_NODE_IN_DEGREE_LIMIT` or stopword types skipped)
/// 2. Directed downstream traversal (`Controller -> Service -> Repo/DTO`, never reverse crawl)
/// 3. Hard caps: `max_hops`, `max_nodes_per_seed`, and `token_budget` (default 12,000 tokens).
pub fn build_graphrag_subgraph(
    db: &MapDb,
    seed_symbol_ids: &[String],
    max_hops: usize,
    max_nodes_per_seed: usize,
    token_budget: usize,
) -> Result<CodeGraphSubgraph, String> {
    let hops_limit = if max_hops == 0 { DEFAULT_MAX_HOPS } else { max_hops };
    let per_seed_limit = if max_nodes_per_seed == 0 {
        DEFAULT_MAX_NODES_PER_SEED
    } else {
        max_nodes_per_seed
    };
    let budget = if token_budget == 0 {
        DEFAULT_PROMPT_TOKEN_BUDGET
    } else {
        token_budget
    };

    let mut out = CodeGraphSubgraph::default();
    let mut visited: HashSet<String> = HashSet::new();
    let mut seen_edges: HashSet<String> = HashSet::new();
    let mut aligned_facts: HashSet<String> = HashSet::new();
    let mut est_tokens = 0usize;

    let mut edge_stmt = db
        .conn()
        .prepare(
            r#"
            SELECT edge_id, source_id, file_path, from_symbol_id, to_symbol_id,
                   target_name, target_qualifier, edge_kind, confidence, reason
            FROM code_edges
            WHERE from_symbol_id = ?1
              AND to_symbol_id IS NOT NULL
              AND confidence != 'rejected'
            ORDER BY CASE confidence WHEN 'verified' THEN 0 WHEN 'high' THEN 1 ELSE 2 END
            "#,
        )
        .map_err(|e| format!("prepare downstream edges: {e}"))?;

    for seed_id in seed_symbol_ids {
        if est_tokens >= budget {
            break;
        }
        let Some(seed_sym) = load_symbol(db, seed_id) else {
            continue;
        };
        out.seed_symbols.push(seed_sym.clone());
        visited.insert(seed_id.clone());

        let mut queue: VecDeque<(String, usize)> = VecDeque::new();
        queue.push_back((seed_id.clone(), 0));
        let mut seed_count = 0usize;

        while let Some((cur_id, hop)) = queue.pop_front() {
            if hop >= hops_limit || seed_count >= per_seed_limit || est_tokens >= budget {
                continue;
            }
            let edges: Vec<CodeEdge> = edge_stmt
                .query_map(params![cur_id], |r| {
                    Ok(CodeEdge {
                        edge_id: r.get(0)?,
                        source_id: r.get(1)?,
                        file_path: r.get(2)?,
                        from_symbol_id: r.get(3)?,
                        to_symbol_id: r.get(4)?,
                        target_name: r.get(5)?,
                        target_qualifier: r.get(6)?,
                        edge_kind: r.get(7)?,
                        confidence: r.get(8)?,
                        reason: r.get(9)?,
                    })
                })
                .map_err(|e| format!("query downstream edges: {e}"))?
                .flatten()
                .collect();

            for edge in edges {
                let Some(ref target_id) = edge.to_symbol_id else {
                    continue;
                };
                let Some(target_sym) = load_symbol(db, target_id) else {
                    continue;
                };
                // Gate 1: Hub Node Blocking
                if target_sym.in_degree > HUB_NODE_IN_DEGREE_LIMIT
                    || is_stopword_type(&target_sym.name)
                {
                    continue;
                }
                if seen_edges.insert(edge.edge_id.clone()) {
                    out.edges.push(edge.clone());
                }
                if visited.insert(target_id.clone()) {
                    let sym_cost = (target_sym.signature.len() + target_sym.file_path.len() + 48) / 4;
                    if est_tokens + sym_cost > budget {
                        break;
                    }
                    est_tokens += sym_cost;
                    seed_count += 1;
                    out.reachable_symbols.push(target_sym);
                    queue.push_back((target_id.clone(), hop + 1));
                }
            }
        }
    }

    // Attach aligned OpenAPI/YApi/MCP facts for any symbol in the subgraph
    let mut aln_stmt = db
        .conn()
        .prepare("SELECT fact_id FROM source_alignments WHERE symbol_id = ?1")
        .map_err(|e| format!("prepare align lookup: {e}"))?;
    for sid in &visited {
        let rows = aln_stmt
            .query_map(params![sid], |r| r.get::<_, String>(0))
            .map_err(|e| format!("query align lookup: {e}"))?;
        for fid in rows.flatten() {
            if aligned_facts.insert(fid.clone()) {
                out.aligned_fact_ids.push(fid);
            }
        }
    }

    out.estimated_tokens = est_tokens;
    Ok(out)
}

/// Lists low-confidence candidate edges for batch LLM verification (`scene:studio_edge_verify`).
pub fn list_low_confidence_edges(db: &MapDb, limit: usize) -> Result<Vec<LowConfidenceEdgeView>, String> {
    let lim = limit.clamp(1, 200) as i64;
    let mut stmt = db
        .conn()
        .prepare(
            r#"
            SELECT e.edge_id, e.from_symbol_id, s1.qualified_name, s1.file_path, s1.signature,
                   e.to_symbol_id, s2.qualified_name, s2.file_path, s2.signature, e.edge_kind
            FROM code_edges e
            JOIN code_symbols s1 ON s1.symbol_id = e.from_symbol_id
            JOIN code_symbols s2 ON s2.symbol_id = e.to_symbol_id
            WHERE e.confidence = 'low'
              AND s2.in_degree <= ?1
            LIMIT ?2
            "#,
        )
        .map_err(|e| format!("prepare list_low_confidence_edges: {e}"))?;
    let rows = stmt
        .query_map(params![HUB_NODE_IN_DEGREE_LIMIT as i64, lim], |r| {
            Ok(LowConfidenceEdgeView {
                edge_id: r.get(0)?,
                from_symbol_id: r.get(1)?,
                from_qualified_name: r.get(2)?,
                from_file_path: r.get(3)?,
                from_signature: r.get(4)?,
                to_symbol_id: r.get(5)?,
                to_qualified_name: r.get(6)?,
                to_file_path: r.get(7)?,
                to_signature: r.get(8)?,
                edge_kind: r.get(9)?,
            })
        })
        .map_err(|e| format!("query list_low_confidence_edges: {e}"))?;
    Ok(rows.flatten().collect())
}

/// Applies LLM edge verification verdicts (`verified` or `rejected`) back into SQLite.
pub fn update_edge_verification(
    db: &MapDb,
    verdicts: &[(String, bool, String)],
) -> Result<(usize, usize), String> {
    let mut verified = 0usize;
    let mut rejected = 0usize;
    for (edge_id, valid, reason) in verdicts {
        let conf = if *valid { "verified" } else { "rejected" };
        let changed = db
            .conn()
            .execute(
                "UPDATE code_edges SET confidence = ?1, reason = ?2 WHERE edge_id = ?3",
                params![conf, reason, edge_id],
            )
            .map_err(|e| format!("update edge verdict: {e}"))?;
        if changed > 0 {
            if *valid {
                verified += 1;
            } else {
                rejected += 1;
            }
        }
    }
    Ok((verified, rejected))
}

/// Returns the 3-hop downstream code call chain for a given capability node (for NodeInspectorDrawer).
pub fn get_node_call_chain_core(
    pack_dir: &Path,
    node_id: &str,
    max_hops: usize,
) -> Result<NodeCallChainResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let total_symbols_in_graph = db
        .conn()
        .query_row("SELECT COUNT(*) FROM code_symbols WHERE kind != 'file'", [], |r| r.get::<_, i64>(0))
        .unwrap_or(0) as usize;
    let low_confidence_count = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM code_edges WHERE to_symbol_id IS NOT NULL AND confidence = 'low'",
            [],
            |r| r.get::<_, i64>(0),
        )
        .unwrap_or(0) as usize;

    // Locate seed symbols via: (1) node_fact_links -> source_alignments, or (2) route path match
    let mut seed_ids: Vec<String> = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT DISTINCT sa.symbol_id
                FROM node_fact_links nfl
                JOIN source_alignments sa ON sa.fact_id = nfl.fact_id
                WHERE nfl.node_id = ?1
                "#,
            )
            .map_err(|e| format!("prepare seed alignment lookup: {e}"))?;
        let rows = stmt
            .query_map(params![node_id], |r| r.get::<_, String>(0))
            .map_err(|e| format!("query seed alignment lookup: {e}"))?;
        for sid in rows.flatten() {
            seed_ids.push(sid);
        }
    }

    // Fallback: match code_symbols directly by node's linked fact anchor or title keyword
    if seed_ids.is_empty() {
        let kw = node_id.rsplit('.').next().unwrap_or(node_id);
        let like = format!("%{kw}%");
        let mut stmt = db
            .conn()
            .prepare(
                "SELECT symbol_id FROM code_symbols WHERE (kind = 'route' OR kind = 'method') AND (LOWER(name) LIKE LOWER(?1) OR LOWER(COALESCE(http_path,'')) LIKE LOWER(?1)) LIMIT 5",
            )
            .map_err(|e| format!("prepare fallback seed lookup: {e}"))?;
        let rows = stmt
            .query_map(params![like], |r| r.get::<_, String>(0))
            .map_err(|e| format!("query fallback seed lookup: {e}"))?;
        for sid in rows.flatten() {
            seed_ids.push(sid);
        }
    }

    let subgraph = build_graphrag_subgraph(&db, &seed_ids, max_hops.max(1).min(4), 30, 8_000)?;
    let entry_symbols: Vec<CallChainNode> = subgraph
        .seed_symbols
        .iter()
        .map(|s| CallChainNode {
            symbol_id: s.symbol_id.clone(),
            source_id: Some(s.source_id.clone()),
            kind: s.kind.clone(),
            name: s.name.clone(),
            qualified_name: s.qualified_name.clone(),
            file_path: s.file_path.clone(),
            start_line: s.start_line,
            hop: 0,
            confidence: "high".to_string(),
            edge_kind: "ENTRY".to_string(),
            http_method: s.http_method.clone(),
            http_path: s.http_path.clone(),
            aligned_fact_title: None,
        })
        .collect();

    let mut chain: Vec<CallChainNode> = Vec::new();
    for (idx, sym) in subgraph.reachable_symbols.iter().enumerate() {
        let edge_meta = subgraph
            .edges
            .iter()
            .find(|e| e.to_symbol_id.as_deref() == Some(&sym.symbol_id));
        let aligned_title: Option<String> = db
            .conn()
            .query_row(
                "SELECT sf.title FROM source_alignments sa JOIN source_facts sf ON sf.fact_id = sa.fact_id WHERE sa.symbol_id = ?1 LIMIT 1",
                params![sym.symbol_id],
                |r| r.get(0),
            )
            .ok();
        chain.push(CallChainNode {
            symbol_id: sym.symbol_id.clone(),
            source_id: Some(sym.source_id.clone()),
            kind: sym.kind.clone(),
            name: sym.name.clone(),
            qualified_name: sym.qualified_name.clone(),
            file_path: sym.file_path.clone(),
            start_line: sym.start_line,
            hop: (idx / 4) + 1,
            confidence: edge_meta
                .map(|e| e.confidence.clone())
                .unwrap_or_else(|| "high".to_string()),
            edge_kind: edge_meta
                .map(|e| e.edge_kind.clone())
                .unwrap_or_else(|| "CALLS".to_string()),
            http_method: sym.http_method.clone(),
            http_path: sym.http_path.clone(),
            aligned_fact_title: aligned_title,
        });
    }

    Ok(NodeCallChainResponse {
        node_id: node_id.to_string(),
        entry_symbols,
        chain,
        total_symbols_in_graph,
        low_confidence_count,
    })
}
