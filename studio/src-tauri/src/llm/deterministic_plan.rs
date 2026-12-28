use std::collections::{BTreeMap, HashMap, HashSet};

use crate::map_db::MapDb;

use super::types::{PlannedCapabilityDraft, PlannedDomainSummary, PlannedEdgeDraft};
use super::zh_naming::{
    humanize_capability_copy, humanize_domain_title, humanize_module_title,
};

#[derive(Debug, Clone)]
pub(crate) struct FactEntry {
    pub fact_id: String,
    pub source_id: String,
    pub fact_type: String,
    pub title: String,
    pub anchor: Option<String>,
    pub payload: serde_json::Value,
}

pub(crate) fn load_all_active_facts(
    db: &MapDb,
    source_ids: Option<&[String]>,
) -> Result<Vec<FactEntry>, String> {
    let mut stmt = db
        .conn()
        .prepare("SELECT fact_id, source_id, fact_type, title, anchor, payload_json FROM source_facts WHERE ignored = 0")
        .map_err(|e| format!("prepare load_all_active_facts: {e}"))?;
    let filter: Option<HashSet<&str>> = source_ids
        .filter(|s| !s.is_empty())
        .map(|s| s.iter().map(String::as_str).collect());

    let rows = stmt
        .query_map([], |r| {
            let p_str: String = r.get(5)?;
            Ok(FactEntry {
                fact_id: r.get(0)?,
                source_id: r.get(1)?,
                fact_type: r.get(2)?,
                title: r.get(3)?,
                anchor: r.get(4)?,
                payload: serde_json::from_str(&p_str).unwrap_or(serde_json::Value::Null),
            })
        })
        .map_err(|e| format!("query load_all_active_facts: {e}"))?;

    Ok(rows
        .flatten()
        .filter(|f| {
            filter
                .as_ref()
                .map(|set| set.contains(f.source_id.as_str()))
                .unwrap_or(true)
        })
        .collect())
}

pub(crate) fn slugify(raw: &str) -> String {
    let mut out = String::new();
    let mut prev_us = false;
    for ch in raw.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_us = false;
        } else if !prev_us && !out.is_empty() {
            out.push('_');
            prev_us = true;
        }
    }
    let trimmed = out.trim_matches('_').to_string();
    if trimmed.is_empty() {
        "item".to_string()
    } else {
        trimmed
    }
}

fn infer_resource_group(f: &FactEntry) -> (String, String, Option<String>) {
    let raw_tag = f
        .payload
        .get("tags")
        .and_then(|v| v.as_array())
        .and_then(|a| a.first())
        .and_then(|v| v.as_str())
        .map(String::from);

    if let Some(path) = f.payload.get("path").and_then(|v| v.as_str()) {
        let segs: Vec<&str> = path
            .split('/')
            .filter(|s| !s.is_empty() && !s.starts_with('{') && !s.starts_with(':'))
            .filter(|s| {
                !matches!(
                    s.to_ascii_lowercase().as_str(),
                    "api" | "v1" | "v2" | "v3" | "internal" | "open"
                )
            })
            .collect();
        if let Some(first) = segs.first() {
            let dom = slugify(first);
            let sub = segs
                .get(1)
                .map(|s| slugify(s))
                .unwrap_or_else(|| dom.clone());
            return (format!("dom.{dom}"), sub, raw_tag);
        }
    }
    if let Some(ref tag) = raw_tag {
        let dom = slugify(tag);
        return (format!("dom.{dom}"), slugify(&f.title), raw_tag);
    }
    let dom = match f.fact_type.as_str() {
        "rule_chunk" | "table_dict" => "dom.rules".to_string(),
        "visual_flow" | "ui_form_hint" => "dom.ui_flows".to_string(),
        _ => "dom.general".to_string(),
    };
    (dom, slugify(&f.title), raw_tag)
}

/// Enhanced deterministic planner: groups ALL fact types into human-readable Chinese
/// Business Domains -> Modules -> Capabilities, inheriting aligned YApi/OpenAPI titles.
pub(crate) fn build_deterministic_plan(
    ns: &str,
    facts: &[FactEntry],
    _user_intent: &str,
    aligned_doc_titles: &HashMap<String, String>,
) -> (Vec<PlannedCapabilityDraft>, Vec<PlannedEdgeDraft>) {
    let mut grouped: BTreeMap<(String, String, String), Vec<&FactEntry>> = BTreeMap::new();
    let mut domain_raw_tags: HashMap<String, String> = HashMap::new();

    for f in facts {
        let (dom_id, resource, raw_tag) = infer_resource_group(f);
        if let Some(t) = raw_tag {
            domain_raw_tags.entry(dom_id.clone()).or_insert(t);
        }
        let is_mut = f
            .payload
            .get("kind")
            .and_then(|v| v.as_str())
            .map(|k| k == "mutation")
            .unwrap_or(false)
            || f.payload
                .get("method")
                .and_then(|v| v.as_str())
                .map(|m| {
                    matches!(
                        m.to_ascii_uppercase().as_str(),
                        "POST" | "PUT" | "PATCH" | "DELETE"
                    )
                })
                .unwrap_or(false);
        let role_bucket = if f.fact_type == "rule_chunk" {
            "rule"
        } else if is_mut {
            "save"
        } else {
            "query"
        };
        grouped
            .entry((dom_id, resource, role_bucket.to_string()))
            .or_default()
            .push(f);
    }

    let mut capabilities: Vec<PlannedCapabilityDraft> = Vec::new();
    let mut query_by_domain: HashMap<String, String> = HashMap::new();
    let mut save_nodes: Vec<(String, String)> = Vec::new();

    for ((dom_id, resource, role), group_facts) in grouped {
        let dom_slug = dom_id.trim_start_matches("dom.");
        let dom_title =
            humanize_domain_title(&dom_id, domain_raw_tags.get(&dom_id).map(String::as_str));
        let mod_slug = if resource.is_empty() || resource == dom_slug {
            role.clone()
        } else {
            resource.clone()
        };
        let module_id = format!("mod.{dom_slug}.{mod_slug}");
        let module_title = humanize_module_title(&module_id, &dom_title, &mod_slug);

        let first = group_facts[0];
        let aligned_title = first
            .anchor
            .as_deref()
            .and_then(|a| aligned_doc_titles.get(a))
            .map(String::as_str);

        let (base_title, base_sub) = humanize_capability_copy(
            &first.title,
            first.payload.get("method").and_then(|v| v.as_str()),
            first.payload.get("path").and_then(|v| v.as_str()),
            first.payload.get("summary").and_then(|v| v.as_str()),
            aligned_title,
            &role,
        );

        let title = if group_facts.len() == 1 {
            base_title
        } else {
            format!("{base_title}等 {} 项能力", group_facts.len())
        };
        let subtitle = if group_facts.len() == 1 {
            Some(base_sub)
        } else {
            Some(format!("聚合 {} 条关联接口/文档事实 · {base_sub}", group_facts.len()))
        };

        let key = format!("{resource}_{role}");
        let node_id = format!("{ns}.{dom_slug}.{}", slugify(&key));
        if role == "query" {
            query_by_domain
                .entry(dom_id.clone())
                .or_insert_with(|| node_id.clone());
        } else if role == "save" {
            save_nodes.push((dom_id.clone(), node_id.clone()));
        }

        capabilities.push(PlannedCapabilityDraft {
            node_id,
            domain_id: dom_id.clone(),
            domain_title: Some(dom_title),
            module_id,
            module_title: Some(module_title),
            title,
            subtitle,
            fact_ids: group_facts.iter().map(|f| f.fact_id.clone()).collect(),
            role,
            readback_fact_id: None,
            guardrail_hints: vec![],
        });
    }

    let mut edges: Vec<PlannedEdgeDraft> = Vec::new();
    for (dom_id, save_id) in save_nodes {
        if let Some(query_id) = query_by_domain.get(&dom_id) {
            if query_id != &save_id {
                edges.push(PlannedEdgeDraft {
                    from_node_id: query_id.clone(),
                    to_node_id: save_id,
                    title: "查单 → 业务变更".to_string(),
                    reason: Some("同业务域读写能力自动关联".to_string()),
                });
            }
        }
    }

    (capabilities, edges)
}

pub(crate) fn summarize_domains(caps: &[PlannedCapabilityDraft]) -> Vec<PlannedDomainSummary> {
    let mut counts: BTreeMap<String, (String, usize)> = BTreeMap::new();
    for c in caps {
        let entry = counts.entry(c.domain_id.clone()).or_insert_with(|| {
            let title = c
                .domain_title
                .clone()
                .filter(|s| !s.trim().is_empty())
                .unwrap_or_else(|| humanize_domain_title(&c.domain_id, None));
            (title, 0)
        });
        entry.1 += 1;
    }
    counts
        .into_iter()
        .map(|(domain_id, (title, capability_count))| PlannedDomainSummary {
            domain_id,
            title,
            capability_count,
        })
        .collect()
}
