use std::path::Path;

use crate::code_graph::{list_low_confidence_edges, update_edge_verification};
use crate::map_db::MapDb;

use super::client::{call_studio_llm, parse_llm_json_value};
use super::types::LlmConnectionConfig;

/// Sends a batch of low-confidence static AST call edges (signatures + file paths ONLY,
/// never raw full source bodies) to `scene:studio_edge_verify` to confirm or reject them.
pub fn verify_low_confidence_edges_with_llm(
    pack_dir: &Path,
    cfg: &LlmConnectionConfig,
) -> Result<(usize, usize), String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let candidates = list_low_confidence_edges(&db, 40)?;
    if candidates.is_empty() {
        return Ok((0, 0));
    }

    let mut verify_cfg = cfg.clone();
    verify_cfg.thinking_level = "low".to_string();

    let compact_items: Vec<serde_json::Value> = candidates
        .iter()
        .map(|c| {
            serde_json::json!({
                "edge_id": c.edge_id,
                "from": c.from_qualified_name,
                "from_file": c.from_file_path,
                "from_sig": c.from_signature,
                "to": c.to_qualified_name,
                "to_file": c.to_file_path,
                "to_sig": c.to_signature,
                "kind": c.edge_kind
            })
        })
        .collect();

    let sys = "你是资深代码架构师。请判断以下静态 AST 抽取出的低置信度调用边在业务语义上是否为真实调用关系。只输出严格 JSON：{\"verdicts\":[{\"edge_id\":\"...\",\"valid\":true,\"reason\":\"简短原因\"}]}。不要编造未列出的 edge_id。";
    let user = serde_json::to_string_pretty(&serde_json::json!({ "edges": compact_items }))
        .unwrap_or_default();

    let raw_content = call_studio_llm(&verify_cfg, "studio_edge_verify", sys, &user)?;
    let parsed = parse_llm_json_value(&raw_content)?;
    let arr = parsed
        .get("verdicts")
        .and_then(|v| v.as_array())
        .cloned()
        .unwrap_or_default();

    let mut verdicts: Vec<(String, bool, String)> = Vec::new();
    for item in arr {
        let Some(eid) = item.get("edge_id").and_then(|v| v.as_str()) else {
            continue;
        };
        let valid = item.get("valid").and_then(|v| v.as_bool()).unwrap_or(false);
        let reason = item
            .get("reason")
            .and_then(|v| v.as_str())
            .unwrap_or("LLM reviewed")
            .to_string();
        verdicts.push((eid.to_string(), valid, reason));
    }

    update_edge_verification(&db, &verdicts)
}
