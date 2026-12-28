use std::collections::{HashMap, HashSet, VecDeque};

use crate::map_db::{now_rfc3339, MapDb};

use super::model::{BsgEdge, BsgNode, CallSite, FeatureOperation, FileImport};
use super::store::{load_call_sites, load_file_imports};

const MAX_BINDING_BFS_DEPTH: usize = 4;

struct SymbolSpan {
    symbol_id: String,
    name: String,
}

fn load_file_symbol_names(db: &MapDb, source_id: &str) -> HashMap<String, Vec<SymbolSpan>> {
    let mut map: HashMap<String, Vec<SymbolSpan>> = HashMap::new();
    let Ok(mut stmt) = db.conn().prepare(
        "SELECT file_path, symbol_id, name FROM code_symbols WHERE source_id = ?1 AND kind IN ('function','method')",
    ) else {
        return map;
    };
    let Ok(rows) = stmt.query_map([source_id], |r| {
        Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?, r.get::<_, String>(2)?))
    }) else {
        return map;
    };
    for (fp, sid, name) in rows.flatten() {
        map.entry(fp).or_default().push(SymbolSpan { symbol_id: sid, name });
    }
    map
}

/// Binds feature pages (and merged subpages) to HTTP operations via `file_imports` BFS (depth <= 4).
/// Enforces single-ownership (`owned` vs `ref`) and routes unreachable operations to `unassigned`.
pub fn bind_features_to_operations(
    db: &MapDb,
    source_id: &str,
    skeleton_nodes: &[BsgNode],
) -> Result<(Vec<BsgNode>, Vec<BsgEdge>, Vec<FeatureOperation>), String> {
    let imports = load_file_imports(db, source_id)?;
    let call_sites = load_call_sites(db, source_id)?;
    let sym_names_by_file = load_file_symbol_names(db, source_id);

    let mut adj: HashMap<String, Vec<FileImport>> = HashMap::new();
    for imp in imports {
        if imp.to_file.is_some() {
            adj.entry(imp.from_file.clone()).or_default().push(imp);
        }
    }

    let mut sites_by_file: HashMap<String, Vec<&CallSite>> = HashMap::new();
    let mut all_valid_ops: HashMap<String, Vec<&CallSite>> = HashMap::new();
    for cs in &call_sites {
        if cs.style == "dynamic" || cs.norm_path.is_none() {
            continue;
        }
        let op_key = format!("op:{} {}", cs.method, cs.norm_path.as_deref().unwrap_or(""));
        sites_by_file.entry(cs.file_path.clone()).or_default().push(cs);
        all_valid_ops.entry(op_key).or_default().push(cs);
    }

    // Map each feature_key -> its own component file + all merged subpages' component files
    let mut feature_roots: HashMap<String, Vec<String>> = HashMap::new();
    for n in skeleton_nodes {
        if n.kind == "feature" {
            let entry = feature_roots.entry(n.key.clone()).or_default();
            if let Some(comp) = n.evidence_json.get("component").and_then(|v| v.as_str()) {
                entry.push(comp.to_string());
            }
        } else if n.kind == "subpage" {
            if let (Some(pfk), Some(comp)) = (
                n.parent_key.as_ref(),
                n.evidence_json.get("component").and_then(|v| v.as_str()),
            ) {
                feature_roots
                    .entry(pfk.clone())
                    .or_default()
                    .push(comp.to_string());
            }
        }
    }

    // Track (op_key -> Vec<(feature_key, call_count, min_dist, site_ids, param_keys)>)
    struct HitInfo {
        feature_key: String,
        call_count: usize,
        min_dist: usize,
        site_ids: Vec<String>,
    }
    let mut hits_by_op: HashMap<String, Vec<HitInfo>> = HashMap::new();

    for (feat_key, root_files) in &feature_roots {
        // BFS: file -> (min_dist, optional named imports filter; None = all symbols)
        let mut visited: HashMap<String, (usize, Option<HashSet<String>>)> = HashMap::new();
        let mut queue: VecDeque<(String, usize)> = VecDeque::new();
        for rf in root_files {
            if !visited.contains_key(rf) {
                visited.insert(rf.clone(), (0, None));
                queue.push_back((rf.clone(), 0));
            }
        }

        while let Some((cur_file, dist)) = queue.pop_front() {
            if dist >= MAX_BINDING_BFS_DEPTH {
                continue;
            }
            if let Some(edges) = adj.get(&cur_file) {
                for imp in edges {
                    let Some(target) = imp.to_file.as_ref() else {
                        continue;
                    };
                    let is_wildcard = imp
                        .imported_names
                        .iter()
                        .any(|n| n == "*" || n == "default");
                    let next_dist = dist + 1;
                    match visited.get_mut(target) {
                        None => {
                            let filter = if is_wildcard {
                                None
                            } else {
                                Some(imp.imported_names.iter().cloned().collect())
                            };
                            visited.insert(target.clone(), (next_dist, filter));
                            queue.push_back((target.clone(), next_dist));
                        }
                        Some((prev_d, prev_filter)) => {
                            if next_dist < *prev_d {
                                *prev_d = next_dist;
                            }
                            if is_wildcard {
                                *prev_filter = None;
                            } else if let Some(set) = prev_filter {
                                for n in &imp.imported_names {
                                    set.insert(n.clone());
                                }
                            }
                        }
                    }
                }
            }
        }

        // Collect call_sites in all visited files
        let mut per_op: HashMap<String, (usize, usize, Vec<String>)> = HashMap::new();
        for (file, (dist, name_filter)) in &visited {
            let Some(file_sites) = sites_by_file.get(file) else {
                continue;
            };
            let allowed_sym_ids: Option<HashSet<&str>> = name_filter.as_ref().map(|names| {
                sym_names_by_file
                    .get(file)
                    .map(|spans| {
                        spans
                            .iter()
                            .filter(|sp| names.contains(&sp.name))
                            .map(|sp| sp.symbol_id.as_str())
                            .collect()
                    })
                    .unwrap_or_default()
            });

            for cs in file_sites {
                if let Some(ref allowed) = allowed_sym_ids {
                    if !allowed.is_empty() {
                        if let Some(ref enc) = cs.enclosing_symbol_id {
                            if !allowed.contains(enc.as_str()) {
                                continue;
                            }
                        }
                    }
                }
                let op_key = format!("op:{} {}", cs.method, cs.norm_path.as_deref().unwrap_or(""));
                let entry = per_op.entry(op_key).or_insert((0, *dist, Vec::new()));
                entry.0 += 1;
                if *dist < entry.1 {
                    entry.1 = *dist;
                }
                entry.2.push(cs.site_id.clone());
            }
        }

        for (op_key, (cnt, dist, site_ids)) in per_op {
            hits_by_op.entry(op_key).or_default().push(HitInfo {
                feature_key: feat_key.clone(),
                call_count: cnt,
                min_dist: dist,
                site_ids,
            });
        }
    }

    let now = now_rfc3339();
    let mut op_nodes: Vec<BsgNode> = Vec::new();
    let mut op_edges: Vec<BsgEdge> = Vec::new();
    let mut feat_ops: Vec<FeatureOperation> = Vec::new();

    for (op_key, sites) in &all_valid_ops {
        let first = sites[0];
        let mut param_keys: Vec<String> = Vec::new();
        for s in sites {
            for pk in &s.param_keys {
                if !param_keys.contains(pk) {
                    param_keys.push(pk.clone());
                }
            }
        }

        if let Some(mut hits) = hits_by_op.remove(op_key) {
            // Deterministic single-ownership ranking: call_count DESC -> min_dist ASC -> feature_key ASC
            hits.sort_by(|a, b| {
                b.call_count
                    .cmp(&a.call_count)
                    .then_with(|| a.min_dist.cmp(&b.min_dist))
                    .then_with(|| a.feature_key.cmp(&b.feature_key))
            });
            let owner = &hits[0];
            op_nodes.push(BsgNode {
                key: op_key.clone(),
                kind: "operation".to_string(),
                parent_key: Some(owner.feature_key.clone()),
                title: format!("{} {}", first.method, first.norm_path.as_deref().unwrap_or(&first.raw_url)),
                title_source: "route_name".to_string(),
                confidence: if first.confidence == "high" { 0.9 } else { 0.6 },
                source_id: source_id.to_string(),
                permission_key: None,
                evidence_json: serde_json::json!({
                    "method": first.method,
                    "path": first.norm_path,
                    "sampleFile": first.file_path,
                    "sampleLine": first.line
                }),
                updated_at: now.clone(),
            });

            for (idx, h) in hits.iter().enumerate() {
                let rel = if idx == 0 { "owned" } else { "ref" };
                let edge_kind = if idx == 0 { "page_calls" } else { "ref" };
                feat_ops.push(FeatureOperation {
                    feature_key: h.feature_key.clone(),
                    op_key: op_key.clone(),
                    relation: rel.to_string(),
                    call_count: h.call_count,
                    import_distance: h.min_dist,
                    light_state: "dark".to_string(),
                    contract_status: "draft".to_string(),
                    contract_fact_id: None,
                    param_skeleton: param_keys.clone(),
                });
                op_edges.push(BsgEdge {
                    from_key: h.feature_key.clone(),
                    to_key: op_key.clone(),
                    kind: edge_kind.to_string(),
                    confidence: if h.min_dist <= 2 { 0.9 } else { 0.7 },
                    evidence_json: serde_json::json!({
                        "callSites": h.site_ids,
                        "importDistance": h.min_dist
                    }),
                });
            }
        } else {
            // Unreachable from entry/features -> unassigned pool
            feat_ops.push(FeatureOperation {
                feature_key: "unassigned".to_string(),
                op_key: op_key.clone(),
                relation: "owned".to_string(),
                call_count: sites.len(),
                import_distance: 99,
                light_state: "dark".to_string(),
                contract_status: "draft".to_string(),
                contract_fact_id: None,
                param_skeleton: param_keys,
            });
        }
    }

    Ok((op_nodes, op_edges, feat_ops))
}
