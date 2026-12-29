//! Agent-First Studio Conversational Orchestrator (`agent_chat_turn`, Spec 008).
//!
//! Works instantaneously offline with deterministic Chinese NLU AND supports optional LLM
//! refinement when `llm_settings` or `request.llm` is configured — never errors when no API key is set.

use std::collections::HashSet;
use std::path::Path;
use std::time::Instant;

use crate::map_db::SIDE_EFFECT_MUTATION;

use super::agent_chat_actions::{
    handle_check_drift, handle_live_verify, handle_modify_policy, handle_preflight_release,
};
use super::agent_chat_revise::{handle_revise_proposal, match_requested_clauses};
use super::agent_chat_types::{empty_card, AgentActionCard, AgentChatRequest, AgentChatResponse};
use super::catalog_query::catalog_search_units_core;
use super::hydrate::enrollment_list_modules_core;
use super::patch::patch_enrollment_proposal_core;
use super::planner::start_enrollment_proposal_core;
use super::staging_auth::resolve_effective_llm_config;
use super::types::{
    AgentToolTraceItem, CatalogSearchUnitsRequest, IncludeDecision, PatchEnrollmentProposalRequest,
    SideEffectDecision, StartEnrollmentProposalRequest,
};

fn detect_intent(msg: &str, has_active_proposal: bool) -> &'static str {
    let m = msg.trim();
    let ml = m.to_ascii_lowercase();
    if m.contains("发布")
        || m.contains("门禁")
        || m.contains("打包")
        || ml.contains("release")
        || ml.contains("preflight")
    {
        return "preflight_release";
    }
    if m.contains("漂移") || m.contains("变更检查") || m.contains("上游变化") || ml.contains("drift") {
        return "check_drift";
    }
    if m.contains("试跑")
        || m.contains("测试站")
        || m.contains("实测")
        || ml.contains("live verify")
        || ml.contains("probe")
    {
        return "live_verify";
    }
    if m.contains("阈值")
        || (m.contains("把") && (m.contains("改为") || m.contains("开启脱敏")) && !has_active_proposal)
    {
        return "modify_policy";
    }
    if has_active_proposal
        && (m.contains("隐藏")
            || m.contains("脱敏")
            || m.contains("分转元")
            || m.contains("去掉")
            || m.contains("移除")
            || m.contains("加上")
            || m.contains("补上")
            || m.contains("确认只读")
            || m.contains("只保留")
            || m.contains("取消勾选")
            || m.contains("勾选")
            || ml.contains("mask")
            || ml.contains("hide"))
    {
        return "revise_proposal";
    }
    if m.contains("收录")
        || m.contains("补录")
        || m.contains("收编")
        || m.contains("核心功能")
        || m.contains("商品")
        || m.contains("订单")
        || m.contains("评价")
        || m.contains("营销")
        || ml.contains("enroll")
    {
        return "enroll_module";
    }
    "general_help"
}

fn extract_domain_query_hint(msg: &str) -> String {
    for kw in ["商品", "评价", "订单", "库存", "商家", "商户", "优惠券", "营销", "会员", "分组"] {
        if msg.contains(kw) {
            return kw.to_string();
        }
    }
    msg.trim().chars().take(12).collect()
}

fn handle_enroll_module(
    req: &AgentChatRequest,
    pack_dir: &Path,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<AgentChatResponse, String> {
    let t0 = Instant::now();
    let domain_q = extract_domain_query_hint(&req.message);
    let catalog = catalog_search_units_core(&CatalogSearchUnitsRequest {
        pack_dir: req.pack_dir.clone(),
        query: Some(domain_q.clone()),
        facet: Some("all".into()),
        include_unresolved: false,
        limit: 30,
        offset: 0,
    })?;
    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "catalog_search_units".into(),
        args_summary: format!("query='{domain_q}'"),
        result_summary: format!(
            "Found {} matching units (total catalog {} units / {} ops)",
            catalog.total, catalog.summary.candidate_unit_count, catalog.summary.total_ops_count
        ),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });

    if catalog.items.is_empty() {
        return Ok(AgentChatResponse {
            reply: format!(
                "在冷底账中没有找到与「{domain_q}」匹配的模块（当前冷底账共 {} 个候选模块 / {} 个接口）。你可以换个关键词试试。",
                catalog.summary.candidate_unit_count, catalog.summary.total_ops_count
            ),
            intent: "enroll_module".into(),
            tool_trace: trace.clone(),
            card: empty_card(),
            suggested_prompts: vec!["查看冷底账概况".into(), "帮我收录商品管理的核心功能".into()],
        });
    }

    let mut seed_unit_ids = Vec::new();
    if let Some(best_tag) = catalog
        .items
        .iter()
        .find(|u| u.facet == "openapi_tag" && (u.title.contains("后台") || u.title.contains("管理")))
        .or_else(|| catalog.items.iter().find(|u| u.facet == "openapi_tag"))
    {
        seed_unit_ids.push(best_tag.unit_id.clone());
    }
    if let Some(best_code) = catalog
        .items
        .iter()
        .find(|u| matches!(u.facet.as_str(), "directory" | "route"))
    {
        if !seed_unit_ids.contains(&best_code.unit_id) {
            seed_unit_ids.push(best_code.unit_id.clone());
        }
    }
    if seed_unit_ids.is_empty() {
        seed_unit_ids.push(catalog.items[0].unit_id.clone());
    }

    let mode = if req.message.contains("补录") && req.active_module_id.is_some() {
        "incremental_add".to_string()
    } else {
        "new_module".to_string()
    };
    let llm_cfg = resolve_effective_llm_config(pack_dir, req.llm.as_ref());
    let mut env = start_enrollment_proposal_core(&StartEnrollmentProposalRequest {
        pack_dir: req.pack_dir.clone(),
        mode,
        seed_unit_ids,
        target_module_id: req.active_module_id.clone(),
        prompt: Some(req.message.clone()),
        llm: Some(llm_cfg),
    })?;
    trace.extend(env.tool_trace.clone());

    let matched_ids = match_requested_clauses(&req.message, &env.proposal.capabilities);
    if !matched_ids.is_empty() {
        let matched_set: HashSet<&str> = matched_ids.iter().map(String::as_str).collect();
        let include_decisions: Vec<IncludeDecision> = env
            .proposal
            .capabilities
            .iter()
            .map(|c| IncludeDecision {
                capability_id: c.capability_id.clone(),
                included: matched_set.contains(c.capability_id.as_str()),
            })
            .collect();
        env = patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
            pack_dir: req.pack_dir.clone(),
            proposal_id: env.proposal_id.clone(),
            action: "toggle_include".into(),
            prompt: None,
            patches: vec![],
            lock_field: None,
            post_confirmations: vec![],
            split_decisions: vec![],
            include_decisions,
            side_effect_decisions: vec![],
            llm: None,
        })?;
    }

    if req.message.contains("审批") {
        let se_decisions: Vec<SideEffectDecision> = env
            .proposal
            .capabilities
            .iter()
            .filter(|cap| {
                cap.included
                    && cap.side_effect_class != SIDE_EFFECT_MUTATION
                    && (cap.name.contains("编辑")
                        || cap.name.contains("上下架")
                        || cap.name.contains("保存")
                        || cap.name.contains("修改")
                        || cap.name.contains("删除"))
            })
            .map(|cap| SideEffectDecision {
                capability_id: cap.capability_id.clone(),
                side_effect_class: SIDE_EFFECT_MUTATION.into(),
            })
            .collect();
        if !se_decisions.is_empty() {
            env = patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
                pack_dir: req.pack_dir.clone(),
                proposal_id: env.proposal_id.clone(),
                action: "set_side_effect".into(),
                prompt: None,
                patches: vec![],
                lock_field: None,
                post_confirmations: vec![],
                split_decisions: vec![],
                include_decisions: vec![],
                side_effect_decisions: se_decisions,
                llm: None,
            })?;
        }
    }

    let inc_cnt = env.proposal.capabilities.iter().filter(|c| c.included).count();
    let total_cnt = env.proposal.capabilities.len();
    let post_pending = env
        .proposal
        .capabilities
        .iter()
        .filter(|c| c.included && c.requires_post_read_only_confirm && !c.post_read_only_confirmed)
        .count();
    let reply = if post_pending > 0 {
        format!(
            "已从「{}」冷底账（{} 个去重候选接口）中为你精选了 {} 项核心能力，已自动跳过测试/调试接口并为写操作开启审批。请在下方勾选 {} 项 POST 只读确认后即可一键收录：",
            env.proposal.module_title, total_cnt, inc_cnt, post_pending
        )
    } else {
        format!(
            "已从「{}」冷底账（{} 个去重候选接口）中为你精选了 {} 项核心能力，写操作已开启审批与回读保护。确认无误后点击下方按钮即可收录：",
            env.proposal.module_title, total_cnt, inc_cnt
        )
    };

    Ok(AgentChatResponse {
        reply,
        intent: "enroll_module".into(),
        tool_trace: trace.clone(),
        card: AgentActionCard {
            kind: "enrollment_proposal".into(),
            proposal_envelope: Some(env),
            policy_diff: None,
            live_verify: None,
            staging_auth_prompt: None,
            drift: None,
            release: None,
        },
        suggested_prompts: vec![
            "把成本价对 AI 隐藏".into(),
            "确认只读查询并准备收录".into(),
            "把价格字段按分转元映射".into(),
        ],
    })
}

/// Unified Agent-First conversational turn handler.
pub fn agent_chat_turn_core(req: &AgentChatRequest) -> Result<AgentChatResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let mut trace = Vec::new();
    let has_active_proposal = req
        .active_proposal_id
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .is_some();
    let intent = detect_intent(&req.message, has_active_proposal);

    match intent {
        "enroll_module" => handle_enroll_module(req, pack_dir, &mut trace),
        "revise_proposal" => {
            let pid = req.active_proposal_id.as_deref().unwrap_or("");
            handle_revise_proposal(req, pack_dir, pid, &mut trace)
        }
        "modify_policy" => {
            let (reply, card, prompts) =
                handle_modify_policy(pack_dir, &req.message, req.active_module_id.as_deref(), &mut trace)?;
            Ok(AgentChatResponse {
                reply,
                intent: intent.into(),
                tool_trace: trace,
                card,
                suggested_prompts: prompts,
            })
        }
        "live_verify" => {
            let (eff_intent, reply, card, prompts) =
                handle_live_verify(pack_dir, &req.message, req.active_module_id.as_deref(), &mut trace)?;
            Ok(AgentChatResponse {
                reply,
                intent: eff_intent,
                tool_trace: trace,
                card,
                suggested_prompts: prompts,
            })
        }
        "check_drift" => {
            let (reply, card, prompts) = handle_check_drift(pack_dir, &mut trace)?;
            Ok(AgentChatResponse {
                reply,
                intent: intent.into(),
                tool_trace: trace,
                card,
                suggested_prompts: prompts,
            })
        }
        "preflight_release" => {
            let (reply, card, prompts) = handle_preflight_release(pack_dir, &mut trace)?;
            Ok(AgentChatResponse {
                reply,
                intent: intent.into(),
                tool_trace: trace,
                card,
                suggested_prompts: prompts,
            })
        }
        _ => {
            let mods = enrollment_list_modules_core(pack_dir)?;
            let cat = catalog_search_units_core(&CatalogSearchUnitsRequest {
                pack_dir: req.pack_dir.clone(),
                query: None,
                facet: Some("all".into()),
                include_unresolved: false,
                limit: 5,
                offset: 0,
            })?;
            Ok(AgentChatResponse {
                reply: format!(
                    "当前工作区已索引 {} 个冷底账候选模块（{} 个接口），已收编 {} 个业务模块。直接告诉我你想收录、调整策略、测试站试跑或发布什么能力即可！",
                    cat.summary.candidate_unit_count,
                    cat.summary.total_ops_count,
                    mods.modules.len()
                ),
                intent: "general_help".into(),
                tool_trace: trace,
                card: empty_card(),
                suggested_prompts: vec![
                    "帮我收录商品管理的核心功能：查商品列表、查详情合并等级价、编辑商品、商品上下架，跳过 test 接口，编辑和上下架需要审批".into(),
                    "连测试站试跑商品分页查询".into(),
                    "检查上游代码漂移".into(),
                    "检查发布就绪".into(),
                ],
            })
        }
    }
}
