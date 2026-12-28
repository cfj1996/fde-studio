use crate::lang_registry::glob_matches;
use crate::map_db::MapDb;

use super::contract_align::resolve_effective_source_role;
use super::model::{BsgNode, NodeKnowledgeLink};
use super::overrides::RecognitionSettings;

struct DocFact {
    fact_id: String,
    title: String,
    anchor: String,
    file_path: String,
}

fn common_dir_prefix_score(doc_path: &str, comp_path: &str) -> f64 {
    let d_parts: Vec<&str> = doc_path.split('/').filter(|s| !s.is_empty()).collect();
    let c_parts: Vec<&str> = comp_path.split('/').filter(|s| !s.is_empty()).collect();
    let mut shared = 0usize;
    for (a, b) in d_parts.iter().zip(c_parts.iter()) {
        if a.eq_ignore_ascii_case(b) {
            shared += 1;
        } else {
            break;
        }
    }
    if shared >= 2 {
        0.7
    } else if shared == 1 {
        0.35
    } else {
        0.0
    }
}

/// Attaches `knowledge` documents to `feature` nodes via directory proximity + title/name overlap,
/// excluding developer process docs matching `settings.doc_exclude_globs` (FR-011).
pub fn attach_knowledge_to_features(
    db: &MapDb,
    nodes: &[BsgNode],
    settings: &RecognitionSettings,
) -> Result<Vec<NodeKnowledgeLink>, String> {
    let mut docs: Vec<DocFact> = Vec::new();
    {
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT f.fact_id, f.title, COALESCE(f.anchor, ''), s.kind, s.role
                FROM source_facts f
                JOIN sources s ON s.source_id = f.source_id
                WHERE f.ignored = 0 AND f.fact_type IN ('rule_chunk', 'table_dict', 'visual_flow')
                "#,
            )
            .map_err(|e| format!("prepare knowledge facts: {e}"))?;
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
            .map_err(|e| format!("query knowledge facts: {e}"))?;
        for (fact_id, title, anchor, kind, role) in rows.flatten() {
            let eff = resolve_effective_source_role(&kind, &role);
            if eff != "knowledge" && eff != "structure" {
                continue;
            }
            let file_path = anchor.split('#').next().unwrap_or(&anchor).to_string();
            if settings
                .doc_exclude_globs
                .iter()
                .any(|g| glob_matches(g, &file_path))
            {
                continue;
            }
            docs.push(DocFact {
                fact_id,
                title,
                anchor,
                file_path,
            });
        }
    }

    let mut links: Vec<NodeKnowledgeLink> = Vec::new();
    for feat in nodes.iter().filter(|n| n.kind == "feature") {
        let comp = feat
            .evidence_json
            .get("component")
            .and_then(|v| v.as_str())
            .unwrap_or("");
        let route_name = feat
            .evidence_json
            .get("routeName")
            .and_then(|v| v.as_str())
            .unwrap_or("")
            .to_ascii_lowercase();
        let feat_title = feat.title.trim();

        for d in &docs {
            let prox = if !comp.is_empty() && !d.file_path.is_empty() {
                common_dir_prefix_score(&d.file_path, comp)
            } else {
                0.0
            };
            let doc_hay = format!("{} {} {}", d.title, d.anchor, d.file_path).to_ascii_lowercase();
            let text_hit = (!feat_title.is_empty() && doc_hay.contains(&feat_title.to_ascii_lowercase()))
                || (!route_name.is_empty() && route_name.len() >= 4 && doc_hay.contains(&route_name));
            let fts_score = if text_hit { 0.6 } else { 0.0 };
            let total = prox + fts_score;
            if total >= 0.55 {
                let method = match (prox > 0.0, text_hit) {
                    (true, true) => "both",
                    (true, false) => "path_proximity",
                    _ => "fts",
                };
                links.push(NodeKnowledgeLink {
                    node_key: feat.key.clone(),
                    fact_id: d.fact_id.clone(),
                    score: total.min(1.0),
                    method: method.to_string(),
                });
            }
        }
    }

    Ok(links)
}
