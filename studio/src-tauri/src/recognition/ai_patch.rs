use serde::{Deserialize, Serialize};
use std::collections::HashSet;

use crate::llm::client::{call_studio_llm, parse_llm_json_value};
use crate::llm::LlmConnectionConfig;

use super::model::BsgNode;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AiPatchAction {
    /// "rename" | "merge" | "move" | "describe"
    pub action: String,
    pub key: String,
    #[serde(default)]
    pub target_key: Option<String>,
    #[serde(default)]
    pub value: Option<String>,
}

/// Validates and applies LLM skeleton refinement patches with strict anti-hallucination FK guard:
/// EVERY referenced `key` (and `target_key` if present) MUST exist in `nodes`; any fabricated key
/// causes the patch item to be rejected with an error or warning (FR-018).
pub fn apply_validated_ai_patches(
    nodes: &mut [BsgNode],
    patches: &[AiPatchAction],
) -> Result<usize, String> {
    let valid_keys: HashSet<String> = nodes.iter().map(|n| n.key.clone()).collect();
    for p in patches {
        if !valid_keys.contains(&p.key) {
            return Err(format!(
                "AI_PATCH_FK_VIOLATION: fabricated key '{}' does not exist in BSG",
                p.key
            ));
        }
        if let Some(ref tk) = p.target_key {
            if !valid_keys.contains(tk) {
                return Err(format!(
                    "AI_PATCH_FK_VIOLATION: fabricated target_key '{tk}' does not exist in BSG"
                ));
            }
        }
    }

    let mut applied = 0usize;
    for p in patches {
        if let Some(node) = nodes.iter_mut().find(|n| n.key == p.key) {
            match p.action.as_str() {
                "rename" => {
                    if let Some(v) = p.value.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
                        node.title = v.to_string();
                        node.title_source = "ai".to_string();
                        applied += 1;
                    }
                }
                "move" => {
                    if let Some(tk) = p.target_key.clone() {
                        node.parent_key = Some(tk);
                        applied += 1;
                    }
                }
                "describe" => {
                    if let Some(v) = p.value.as_deref().map(str::trim).filter(|s| !s.is_empty()) {
                        if let Some(obj) = node.evidence_json.as_object_mut() {
                            obj.insert("aiDescription".to_string(), serde_json::json!(v));
                        }
                        applied += 1;
                    }
                }
                _ => {}
            }
        }
    }
    Ok(applied)
}

/// Optional LLM refinement pass per domain: sends compressed skeleton (keys + route/component hints)
/// and applies only FK-validated rename/move/describe patches.
pub fn refine_skeleton_with_llm(
    nodes: &mut [BsgNode],
    llm: &LlmConnectionConfig,
    user_intent: Option<&str>,
) -> Result<usize, String> {
    if llm.mode == "deterministic_only" || nodes.is_empty() {
        return Ok(0);
    }
    let summary: Vec<serde_json::Value> = nodes
        .iter()
        .filter(|n| matches!(n.kind.as_str(), "domain" | "module" | "feature"))
        .take(120)
        .map(|n| {
            serde_json::json!({
                "key": n.key,
                "kind": n.kind,
                "parentKey": n.parent_key,
                "title": n.title,
                "titleSource": n.title_source,
            })
        })
        .collect();

    let sys = "你是业务架构师。基于已有业务骨架（只允许引用清单中存在的 key），仅对英文或模糊的模块/功能给出中文 rename 补丁。输出严格 JSON：{\"patches\":[{\"action\":\"rename\",\"key\":\"...\",\"value\":\"中文名\"}]}。";
    let user_msg = serde_json::to_string(&serde_json::json!({
        "user_intent": user_intent.unwrap_or(""),
        "skeleton": summary,
    }))
    .unwrap_or_default();

    let txt = call_studio_llm(llm, "studio_map_plan", sys, &user_msg)?;
    let val = parse_llm_json_value(&txt)?;
    let patches: Vec<AiPatchAction> = val
        .get("patches")
        .and_then(|v| serde_json::from_value(v.clone()).ok())
        .unwrap_or_default();

    // Filter out any hallucinated keys safely and apply valid ones
    let valid_keys: HashSet<String> = nodes.iter().map(|n| n.key.clone()).collect();
    let safe_patches: Vec<AiPatchAction> = patches
        .into_iter()
        .filter(|p| {
            valid_keys.contains(&p.key)
                && p.target_key.as_ref().map(|tk| valid_keys.contains(tk)).unwrap_or(true)
        })
        .collect();
    apply_validated_ai_patches(nodes, &safe_patches)
}
