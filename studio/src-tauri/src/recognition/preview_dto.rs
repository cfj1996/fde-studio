use serde::{Deserialize, Serialize};
use std::collections::HashMap;

use crate::llm::LlmConnectionConfig;

use super::model::{BsgNode, FeatureOperation, RecognitionReport};

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AiRefineOption {
    pub llm: LlmConnectionConfig,
    #[serde(default)]
    pub user_intent: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct RecognitionPreviewRequest {
    pub pack_dir: String,
    #[serde(default)]
    pub source_ids: Option<Vec<String>>,
    #[serde(default)]
    pub ai_refine: Option<AiRefineOption>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreviewSubPage {
    pub key: String,
    pub route_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub title: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreviewFeature {
    pub key: String,
    pub title: String,
    pub title_source: String,
    pub confidence: f64,
    pub route_path: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub component_file: Option<String>,
    pub sub_pages: Vec<PreviewSubPage>,
    pub owned_operation_count: usize,
    pub ref_operation_count: usize,
    pub knowledge_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreviewModule {
    pub key: String,
    pub title: String,
    pub title_source: String,
    pub confidence: f64,
    pub features: Vec<PreviewFeature>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreviewDomain {
    pub key: String,
    pub title: String,
    pub title_source: String,
    pub confidence: f64,
    pub modules: Vec<PreviewModule>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct PreviewOperation {
    pub key: String,
    pub method: String,
    pub path: String,
    pub call_site_count: usize,
    pub sample_site: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RecognitionPreview {
    pub preview_id: String,
    pub domains: Vec<PreviewDomain>,
    pub unassigned_operations: Vec<PreviewOperation>,
    pub report: RecognitionReport,
    pub warnings: Vec<String>,
    pub is_existing_map: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapRebuildResult {
    pub replaced_nodes: usize,
    pub preserved_manual_nodes: usize,
    pub proposals_created: usize,
    pub report: RecognitionReport,
}

pub(crate) fn build_preview_tree(
    nodes: &[BsgNode],
    ops: &[FeatureOperation],
    knowledge_counts: &HashMap<String, usize>,
    sample_site_by_op: &HashMap<String, String>,
) -> (Vec<PreviewDomain>, Vec<PreviewOperation>) {
    let mut subpages_by_feat: HashMap<&str, Vec<PreviewSubPage>> = HashMap::new();
    for n in nodes.iter().filter(|n| n.kind == "subpage") {
        if let Some(pk) = n.parent_key.as_deref() {
            subpages_by_feat.entry(pk).or_default().push(PreviewSubPage {
                key: n.key.clone(),
                route_path: n
                    .evidence_json
                    .get("routePath")
                    .and_then(|v| v.as_str())
                    .unwrap_or("")
                    .to_string(),
                title: Some(n.title.clone()),
            });
        }
    }

    let mut owned_cnt: HashMap<&str, usize> = HashMap::new();
    let mut ref_cnt: HashMap<&str, usize> = HashMap::new();
    let mut unassigned: Vec<PreviewOperation> = Vec::new();
    for op in ops {
        if op.feature_key == "unassigned" {
            let rest = op.op_key.strip_prefix("op:").unwrap_or(&op.op_key);
            let (m, p) = rest.split_once(' ').unwrap_or(("UNKNOWN", rest));
            unassigned.push(PreviewOperation {
                key: op.op_key.clone(),
                method: m.to_string(),
                path: p.to_string(),
                call_site_count: op.call_count,
                sample_site: sample_site_by_op.get(&op.op_key).cloned().unwrap_or_default(),
            });
        } else if op.relation == "owned" {
            *owned_cnt.entry(op.feature_key.as_str()).or_insert(0) += 1;
        } else {
            *ref_cnt.entry(op.feature_key.as_str()).or_insert(0) += 1;
        }
    }

    let mut features_by_mod: HashMap<&str, Vec<PreviewFeature>> = HashMap::new();
    for n in nodes.iter().filter(|n| n.kind == "feature") {
        let mk = n.parent_key.as_deref().unwrap_or("");
        features_by_mod.entry(mk).or_default().push(PreviewFeature {
            key: n.key.clone(),
            title: n.title.clone(),
            title_source: n.title_source.clone(),
            confidence: n.confidence,
            route_path: n
                .evidence_json
                .get("routePath")
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .to_string(),
            component_file: n
                .evidence_json
                .get("component")
                .and_then(|v| v.as_str())
                .map(String::from),
            sub_pages: subpages_by_feat.remove(n.key.as_str()).unwrap_or_default(),
            owned_operation_count: *owned_cnt.get(n.key.as_str()).unwrap_or(&0),
            ref_operation_count: *ref_cnt.get(n.key.as_str()).unwrap_or(&0),
            knowledge_count: *knowledge_counts.get(&n.key).unwrap_or(&0),
        });
    }

    let mut mods_by_dom: HashMap<&str, Vec<PreviewModule>> = HashMap::new();
    for n in nodes.iter().filter(|n| n.kind == "module") {
        let dk = n.parent_key.as_deref().unwrap_or("");
        mods_by_dom.entry(dk).or_default().push(PreviewModule {
            key: n.key.clone(),
            title: n.title.clone(),
            title_source: n.title_source.clone(),
            confidence: n.confidence,
            features: features_by_mod.remove(n.key.as_str()).unwrap_or_default(),
        });
    }

    let domains: Vec<PreviewDomain> = nodes
        .iter()
        .filter(|n| n.kind == "domain")
        .map(|n| PreviewDomain {
            key: n.key.clone(),
            title: n.title.clone(),
            title_source: n.title_source.clone(),
            confidence: n.confidence,
            modules: mods_by_dom.remove(n.key.as_str()).unwrap_or_default(),
        })
        .collect();

    (domains, unassigned)
}
