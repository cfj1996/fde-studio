use std::collections::HashSet;
use std::path::Path;

use crate::code_graph::align_code_routes_with_facts;
use crate::map_db::MapDb;
use crate::workspace_store::read_workspace_meta;

use super::client::{call_studio_llm, normalize_thinking_level, parse_llm_json_value};
use super::deterministic_plan::{
    build_deterministic_plan, load_all_active_facts, slugify, summarize_domains,
};
use super::edge_verify::verify_low_confidence_edges_with_llm;
use super::types::{MapPlanPreview, MapPlanRequest, PlannedCapabilityDraft, PlannedEdgeDraft};
use super::zh_naming::{
    humanize_capability_copy, humanize_domain_title, humanize_module_title,
    load_aligned_doc_titles,
};

fn parse_llm_plan_payload(
    val: &serde_json::Value,
    ns: &str,
    valid_fact_ids: &HashSet<&str>,
) -> (Vec<PlannedCapabilityDraft>, Vec<PlannedEdgeDraft>) {
    let mut capabilities = Vec::new();
    let mut edges = Vec::new();
    let mut valid_node_ids: HashSet<String> = HashSet::new();

    if let Some(arr) = val.get("capabilities").and_then(|v| v.as_array()) {
        for item in arr {
            let raw_fids: Vec<String> = item
                .get("fact_ids")
                .and_then(|v| v.as_array())
                .map(|a| {
                    a.iter()
                        .filter_map(|x| x.as_str())
                        .filter(|fid| valid_fact_ids.contains(fid))
                        .map(String::from)
                        .collect()
                })
                .unwrap_or_default();
            if raw_fids.is_empty() {
                continue; // Anti-hallucination FK guard: drop fabricated nodes
            }
            let raw_dom = item
                .get("domain_id")
                .and_then(|v| v.as_str())
                .unwrap_or("dom.general");
            let domain_id = if raw_dom.starts_with("dom.") {
                raw_dom.to_string()
            } else {
                format!("dom.{}", slugify(raw_dom))
            };
            let dom_slug = domain_id.trim_start_matches("dom.");
            let raw_nid = item.get("node_id").and_then(|v| v.as_str()).unwrap_or("");
            let node_id = if raw_nid.starts_with(&format!("{ns}.")) {
                raw_nid.to_string()
            } else {
                format!("{ns}.{dom_slug}.{}", slugify(raw_nid))
            };
            let module_id = item
                .get("module_id")
                .and_then(|v| v.as_str())
                .filter(|s| s.starts_with("mod."))
                .map(String::from)
                .unwrap_or_else(|| format!("mod.{dom_slug}.core"));
            let domain_title = item
                .get("domain_title")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(String::from)
                .unwrap_or_else(|| humanize_domain_title(&domain_id, None));
            let module_title = item
                .get("module_title")
                .and_then(|v| v.as_str())
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(String::from)
                .unwrap_or_else(|| humanize_module_title(&module_id, &domain_title, dom_slug));
            let role = match item.get("role").and_then(|v| v.as_str()) {
                Some("save") => "save",
                Some("rule") => "rule",
                _ => "query",
            }
            .to_string();
            let raw_title = item
                .get("title")
                .and_then(|v| v.as_str())
                .unwrap_or(&node_id);
            let raw_sub = item.get("subtitle").and_then(|v| v.as_str());
            let (title, fallback_sub) =
                humanize_capability_copy(raw_title, None, None, raw_sub, None, &role);
            let subtitle = raw_sub
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(String::from)
                .or(Some(fallback_sub));
            let readback_fact_id = item
                .get("readback_fact_id")
                .and_then(|v| v.as_str())
                .filter(|fid| valid_fact_ids.contains(fid))
                .map(String::from);
            let guardrail_hints = item
                .get("guardrail_hints")
                .and_then(|v| v.as_array())
                .map(|a| {
                    a.iter()
                        .filter_map(|x| x.as_str().map(String::from))
                        .collect()
                })
                .unwrap_or_default();
            valid_node_ids.insert(node_id.clone());
            capabilities.push(PlannedCapabilityDraft {
                node_id,
                domain_id,
                domain_title: Some(domain_title),
                module_id,
                module_title: Some(module_title),
                title,
                subtitle,
                fact_ids: raw_fids,
                role,
                readback_fact_id,
                guardrail_hints,
            });
        }
    }

    if let Some(earr) = val.get("edges").and_then(|v| v.as_array()) {
        for e in earr {
            let from = e.get("from_node_id").and_then(|v| v.as_str()).unwrap_or("");
            let to = e.get("to_node_id").and_then(|v| v.as_str()).unwrap_or("");
            if valid_node_ids.contains(from) && valid_node_ids.contains(to) && from != to {
                edges.push(PlannedEdgeDraft {
                    from_node_id: from.to_string(),
                    to_node_id: to.to_string(),
                    title: e
                        .get("title")
                        .and_then(|v| v.as_str())
                        .unwrap_or("业务流转")
                        .to_string(),
                    reason: e.get("reason").and_then(|v| v.as_str()).map(String::from),
                });
            }
        }
    }

    (capabilities, edges)
}

/// Phase 1 (Plan -> Preview): builds an intent-driven map plan using SQLite Code Knowledge Graph
/// + aligned API facts + optional company Hub LLM (`scene:studio_map_plan` & `studio_edge_verify`).
/// Does NOT mutate the live map until user confirms via `apply_map_plan_preview_core`.
pub fn plan_map_with_ai_core(req: &MapPlanRequest) -> Result<MapPlanPreview, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let aligned_routes_count = align_code_routes_with_facts(&mut db).unwrap_or(0);
    let aligned_doc_titles = load_aligned_doc_titles(&db);
    let facts = load_all_active_facts(&db, req.source_ids.as_deref())?;
    let graph_symbols_count = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM code_symbols WHERE kind != 'file'",
            [],
            |r| r.get::<_, i64>(0),
        )
        .unwrap_or(0) as usize;
    let existing_l2_count = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes WHERE level = 2", [], |r| {
            r.get::<_, i64>(0)
        })
        .unwrap_or(0) as usize;
    drop(db);

    let ns = read_workspace_meta(pack_dir)
        .ok()
        .flatten()
        .map(|m| m.namespace)
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "pack".to_string());

    let mut warnings: Vec<String> = Vec::new();
    let mut verified_edges_count = 0usize;
    let mut rejected_edges_count = 0usize;
    let level = normalize_thinking_level(&req.llm.thinking_level).to_string();

    if facts.is_empty() {
        warnings.push(
            "当前项目尚未抽取到任何资料事实，请先在「资料源管理」拖入代码文件夹、导入 API 文档或配置 MCP。"
                .to_string(),
        );
        return Ok(MapPlanPreview {
            mode_used: req.llm.mode.clone(),
            thinking_level: level,
            user_intent: req.user_intent.clone(),
            matched_facts_count: 0,
            graph_symbols_count,
            aligned_routes_count,
            verified_edges_count: 0,
            rejected_edges_count: 0,
            is_existing_map: existing_l2_count > 0,
            domains: vec![],
            capabilities: vec![],
            edges: vec![],
            warnings,
        });
    }

    let wants_llm = req.llm.mode == "hub_gateway" || req.llm.mode == "ollama_local";
    if wants_llm && req.verify_low_confidence_edges {
        match verify_low_confidence_edges_with_llm(pack_dir, &req.llm) {
            Ok((v, r)) => {
                verified_edges_count = v;
                rejected_edges_count = r;
            }
            Err(err) => warnings.push(format!("低信度调用边复核已跳过: {err}")),
        }
    }

    let valid_fact_ids: HashSet<&str> = facts.iter().map(|f| f.fact_id.as_str()).collect();
    let mut mode_used = "deterministic_only".to_string();
    let (mut capabilities, mut edges) = (Vec::new(), Vec::new());

    if wants_llm {
        let catalog: Vec<serde_json::Value> = facts
            .iter()
            .take(120)
            .map(|f| {
                serde_json::json!({
                    "fact_id": f.fact_id,
                    "type": f.fact_type,
                    "title": f.title,
                    "anchor": f.anchor,
                    "method": f.payload.get("method"),
                    "path": f.payload.get("path"),
                    "kind": f.payload.get("kind")
                })
            })
            .collect();
        let sys = format!(
            "你是 FDE Studio 资深业务架构师。请根据用户意图与真实资料事实清单，聚合生成**面向业务人员一眼看懂的中文业务能力地图**。硬约束：1) 必须全部使用简洁中文命名 domain_title（如「订单中心」）、module_title（如「售后退款模块」）、title（如「发起订单退款」）、subtitle（一句话中文业务作用，禁止直接抄英文 URL）；2) 每个能力必须引用清单中真实存在的 fact_ids，绝不编造；3) node_id 必须以 '{ns}.' 开头，domain_id 以 'dom.' 开头，module_id 以 'mod.' 开头；4) 仅输出严格 JSON：{{\"capabilities\":[{{\"node_id\":\"{ns}.order.refund\",\"domain_id\":\"dom.order\",\"domain_title\":\"订单中心\",\"module_id\":\"mod.order.refund\",\"module_title\":\"售后退款模块\",\"title\":\"发起订单退款\",\"subtitle\":\"校验退款金额与可退状态并提交退款申请\",\"fact_ids\":[\"...\"],\"role\":\"save\",\"readback_fact_id\":null,\"guardrail_hints\":[\"...\"]}}],\"edges\":[{{\"from_node_id\":\"...\",\"to_node_id\":\"...\",\"title\":\"查单后发起退款\",\"reason\":\"原因\"}}]}}。"
        );
        let user_msg = serde_json::to_string_pretty(&serde_json::json!({
            "user_intent": req.user_intent,
            "graph_stats": { "symbols": graph_symbols_count, "aligned_routes": aligned_routes_count },
            "facts": catalog
        }))
        .unwrap_or_default();

        match call_studio_llm(&req.llm, "studio_map_plan", &sys, &user_msg)
            .and_then(|txt| parse_llm_json_value(&txt))
        {
            Ok(val) => {
                let (caps, edg) = parse_llm_plan_payload(&val, &ns, &valid_fact_ids);
                capabilities = caps;
                edges = edg;
                if !capabilities.is_empty() {
                    mode_used = req.llm.mode.clone();
                } else {
                    warnings.push(
                        "AI 输出未命中有效事实 ID，已自动切换为确定性资源归并建图".to_string(),
                    );
                }
            }
            Err(err) => {
                warnings.push(format!(
                    "AI 模型调用失败（已降级为离线确定性建图预览）: {err}"
                ));
            }
        }
    }

    if capabilities.is_empty() {
        let (det_caps, det_edges) =
            build_deterministic_plan(&ns, &facts, &req.user_intent, &aligned_doc_titles);
        capabilities = det_caps;
        edges = det_edges;
    }

    let domains = summarize_domains(&capabilities);
    Ok(MapPlanPreview {
        mode_used,
        thinking_level: level,
        user_intent: req.user_intent.clone(),
        matched_facts_count: facts.len(),
        graph_symbols_count,
        aligned_routes_count,
        verified_edges_count,
        rejected_edges_count,
        is_existing_map: existing_l2_count > 0,
        domains,
        capabilities,
        edges,
        warnings,
    })
}
