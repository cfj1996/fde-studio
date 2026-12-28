use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};

use crate::map_db::MapDb;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct ProposalSummary {
    pub added: usize,
    pub modified: usize,
    pub removed: usize,
    pub conflict: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapGenerateOrDiffResponse {
    pub created_nodes: usize,
    pub proposal_summary: ProposalSummary,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ChangeProposalView {
    pub proposal_id: String,
    pub source_id: String,
    pub domain_id: String,
    pub kind: String,
    pub target_type: String,
    pub target_id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub field_path: Option<String>,
    pub summary: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub before_json: Option<serde_json::Value>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub proposed_json: Option<serde_json::Value>,
    pub manual_locked: bool,
    pub status: String,
    pub created_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposalsListResponse {
    pub items: Vec<ChangeProposalView>,
    pub total: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposalDecision {
    pub proposal_id: String,
    pub action: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProposalsResolveResponse {
    pub resolved: usize,
    pub updated_nodes: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct CandidateMapNodeDraft {
    pub node_id: String,
    pub domain_id: String,
    #[serde(default)]
    pub domain_title: Option<String>,
    pub module_id: String,
    #[serde(default)]
    pub module_title: Option<String>,
    pub title: String,
    pub subtitle: Option<String>,
    pub fact_ids: Vec<String>,
    pub role: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub(crate) struct FactBaselineEntry {
    pub fact_id: String,
    pub source_id: String,
    pub node_id: String,
    pub domain_id: String,
    pub digest: String,
    pub title: String,
    pub payload_json: serde_json::Value,
}

#[derive(Debug, Default, Serialize, Deserialize)]
pub(crate) struct FactBaselinesStore {
    pub entries: HashMap<String, FactBaselineEntry>,
}

fn baselines_path(pack_dir: &Path) -> PathBuf {
    pack_dir.join(".fde").join("fact-baselines.json")
}

pub(crate) fn load_baselines(pack_dir: &Path) -> FactBaselinesStore {
    let p = baselines_path(pack_dir);
    if !p.is_file() {
        return FactBaselinesStore::default();
    }
    fs::read_to_string(&p)
        .ok()
        .and_then(|s| serde_json::from_str::<FactBaselinesStore>(&s).ok())
        .unwrap_or_default()
}

pub(crate) fn save_baselines(pack_dir: &Path, store: &FactBaselinesStore) -> Result<(), String> {
    let p = baselines_path(pack_dir);
    if let Some(parent) = p.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("create .fde dir '{}': {e}", parent.display()))?;
    }
    let json = serde_json::to_string_pretty(store)
        .map_err(|e| format!("serialize fact-baselines.json: {e}"))?;
    fs::write(&p, format!("{json}\n"))
        .map_err(|e| format!("write fact-baselines.json: {e}"))?;
    Ok(())
}

#[derive(Debug, Clone)]
pub(crate) struct LoadedFactRow {
    pub fact_id: String,
    pub source_id: String,
    pub fact_type: String,
    pub title: String,
    pub anchor: Option<String>,
    pub digest: String,
    pub payload: serde_json::Value,
    pub mapped_count: i64,
    pub ignored: i64,
}

pub(crate) fn load_facts_filtered(
    db: &MapDb,
    source_ids: Option<&[String]>,
) -> Result<Vec<LoadedFactRow>, String> {
    let filter_set: Option<HashSet<&str>> = source_ids
        .filter(|s| !s.is_empty())
        .map(|s| s.iter().map(String::as_str).collect());

    let mut stmt = db
        .conn()
        .prepare(
            "SELECT fact_id, source_id, fact_type, title, anchor, digest, payload_json, mapped_count, ignored FROM source_facts ORDER BY fact_id ASC",
        )
        .map_err(|e| format!("prepare load_facts: {e}"))?;
    let rows = stmt
        .query_map([], |r| {
            let payload_str: String = r.get(6)?;
            Ok(LoadedFactRow {
                fact_id: r.get(0)?,
                source_id: r.get(1)?,
                fact_type: r.get(2)?,
                title: r.get(3)?,
                anchor: r.get(4)?,
                digest: r.get(5)?,
                payload: serde_json::from_str(&payload_str).unwrap_or(serde_json::Value::Null),
                mapped_count: r.get(7)?,
                ignored: r.get(8)?,
            })
        })
        .map_err(|e| format!("query load_facts: {e}"))?;

    let mut out = Vec::new();
    for r in rows {
        let f = r.map_err(|e| format!("read fact row: {e}"))?;
        if let Some(ref set) = filter_set {
            if !set.contains(f.source_id.as_str()) {
                continue;
            }
        }
        out.push(f);
    }
    Ok(out)
}

pub(crate) fn slug_token(raw: &str) -> String {
    let mut out = String::new();
    for c in raw.chars() {
        if c.is_ascii_alphanumeric() {
            out.push(c.to_ascii_lowercase());
        } else if (c == '-' || c == '_' || c == '/' || c == ' ') && !out.ends_with('_') {
            out.push('_');
        }
    }
    let trimmed = out.trim_matches('_');
    if trimmed.is_empty() {
        "op".to_string()
    } else {
        trimmed.chars().take(32).collect()
    }
}

pub(crate) fn infer_domain_and_slug(
    fact_id: &str,
    title: &str,
    payload: &serde_json::Value,
) -> (String, String) {
    let tag_dom = payload
        .get("tags")
        .and_then(|v| v.as_array())
        .and_then(|a| a.first())
        .and_then(|v| v.as_str())
        .map(slug_token)
        .filter(|s| !s.is_empty() && s != "op");

    let path_str = payload.get("path").and_then(|v| v.as_str()).unwrap_or("");
    let path_segs: Vec<&str> = path_str
        .split('/')
        .map(str::trim)
        .filter(|s| {
            !s.is_empty()
                && !s.starts_with('{')
                && !s.eq_ignore_ascii_case("api")
                && !s.eq_ignore_ascii_case("v1")
                && !s.eq_ignore_ascii_case("v2")
        })
        .collect();

    let domain = tag_dom
        .or_else(|| path_segs.first().map(|s| slug_token(s)))
        .unwrap_or_else(|| "general".to_string());

    let action = payload
        .get("operationId")
        .and_then(|v| v.as_str())
        .filter(|s| !s.trim().is_empty())
        .map(slug_token)
        .or_else(|| path_segs.last().map(|s| slug_token(s)))
        .unwrap_or_else(|| {
            let h = hex::encode(Sha256::digest(fact_id.as_bytes()));
            format!("{}_{}", slug_token(title), &h[..6])
        });

    (format!("dom.{domain}"), action)
}
