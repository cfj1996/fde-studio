//! Proposal revision & Chinese clause matching helpers for `agent_chat_turn`.

use std::collections::HashSet;
use std::path::Path;
use std::time::Instant;

use super::agent_chat_types::{AgentActionCard, AgentChatRequest, AgentChatResponse};
use super::patch::patch_enrollment_proposal_core;
use super::planner::load_staged_proposal;
use super::selection::is_junk_test_capability;
use super::types::{
    AgentToolTraceItem, IncludeDecision, PatchEnrollmentProposalRequest, PostReadOnlyConfirmation,
    ProposalPatchItem, ProposedCapabilityDraft,
};

/// Fuzzy Chinese phrase matcher aligning plain-language requests like
/// `"查商品列表、查详情合并等级价、编辑商品、商品上下架"` to Cold Catalog capabilities.
pub(crate) fn match_requested_clauses(
    msg: &str,
    caps: &[ProposedCapabilityDraft],
) -> Vec<String> {
    let mut selected = HashSet::new();
    let rules: [(&[&str], &[&str]); 7] = [
        (&["商品列表", "查列表", "分页", "查商品"], &["分页", "列表", "/page", "/list"]),
        (
            &["详情", "等级价", "合并"],
            &["详情", "聚合", "detail", "byid", "levelconf", "retaillevel"],
        ),
        (&["编辑商品", "编辑", "保存商品", "修改商品"], &["编辑", "保存", "supsave", "edit", "save"]),
        (&["上下架", "上架", "下架"], &["上下架", "上架", "下架", "onoff", "status"]),
        (&["复制商品", "复制"], &["复制", "copy"]),
        (&["删除商品", "删除"], &["删除", "delete", "remove"]),
        (&["改价", "价格", "调价"], &["改价", "价格", "调价", "price"]),
    ];

    for (req_hints, cap_hints) in rules {
        if !req_hints.iter().any(|h| msg.contains(h)) {
            continue;
        }
        let mut best: Option<(i32, String)> = None;
        for cap in caps {
            let paths: String = cap
                .pipeline_steps
                .iter()
                .map(|s| s.norm_path.as_str())
                .collect::<Vec<_>>()
                .join(" ");
            if is_junk_test_capability(&cap.name, &paths) {
                continue;
            }
            let hay = format!("{} {} {}", cap.name, cap.capability_id, paths).to_ascii_lowercase();
            let mut score = 0i32;
            for ch in cap_hints {
                if hay.contains(&ch.to_ascii_lowercase()) {
                    score += 20;
                }
            }
            if score > 0 {
                if cap.capability_id.contains("merged") && req_hints.contains(&"合并") {
                    score += 40;
                }
                if cap.name.contains("商品") {
                    score += 10;
                }
                if best.as_ref().map(|b| score > b.0).unwrap_or(true) {
                    best = Some((score, cap.capability_id.clone()));
                }
            }
        }
        if let Some((_, cid)) = best {
            selected.insert(cid);
        }
    }
    selected.into_iter().collect()
}

pub(crate) fn handle_revise_proposal(
    req: &AgentChatRequest,
    pack_dir: &Path,
    proposal_id: &str,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<AgentChatResponse, String> {
    let t0 = Instant::now();
    let rec = load_staged_proposal(pack_dir, proposal_id)?;
    let msg = req.message.as_str();
    let mut env = None;
    let mut summary = String::new();

    if msg.contains("确认只读") {
        let confs: Vec<PostReadOnlyConfirmation> = rec
            .current
            .capabilities
            .iter()
            .filter(|c| c.included && c.requires_post_read_only_confirm && !c.post_read_only_confirmed)
            .map(|c| PostReadOnlyConfirmation {
                capability_id: c.capability_id.clone(),
                confirmed: true,
            })
            .collect();
        if !confs.is_empty() {
            env = Some(patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
                pack_dir: req.pack_dir.clone(),
                proposal_id: proposal_id.into(),
                action: "confirm_post_readonly".into(),
                prompt: None,
                patches: vec![],
                lock_field: None,
                post_confirmations: confs,
                split_decisions: vec![],
                include_decisions: vec![],
                side_effect_decisions: vec![],
                llm: None,
            })?);
            summary = "已将待确认的 POST 查询能力标记为只读（read_only_confirmed），现在可以直接点击收录！".into();
        }
    } else if msg.contains("去掉") || msg.contains("移除") || msg.contains("取消勾选") {
        let mut decs = Vec::new();
        for c in &rec.current.capabilities {
            if c.included
                && (msg.contains(&c.name)
                    || (msg.contains("上下架") && c.name.contains("上下架"))
                    || (msg.contains("编辑") && c.name.contains("编辑")))
            {
                decs.push(IncludeDecision {
                    capability_id: c.capability_id.clone(),
                    included: false,
                });
            }
        }
        if !decs.is_empty() {
            let n = decs.len();
            env = Some(patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
                pack_dir: req.pack_dir.clone(),
                proposal_id: proposal_id.into(),
                action: "toggle_include".into(),
                prompt: None,
                patches: vec![],
                lock_field: None,
                post_confirmations: vec![],
                split_decisions: vec![],
                include_decisions: decs,
                side_effect_decisions: vec![],
                llm: None,
            })?);
            summary = format!("已从本次收录清单中移除 {n} 项能力。");
        }
    }

    let updated = match env {
        Some(e) => e,
        None => {
            let revised = patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
                pack_dir: req.pack_dir.clone(),
                proposal_id: proposal_id.into(),
                action: "ai_revise".into(),
                prompt: Some(req.message.clone()),
                patches: vec![],
                lock_field: None,
                post_confirmations: vec![],
                split_decisions: vec![],
                include_decisions: vec![],
                side_effect_decisions: vec![],
                llm: req.llm.clone(),
            })?;
            let patches: Vec<ProposalPatchItem> = revised
                .pending_patches
                .iter()
                .filter(|p| !p.touches_locked_field)
                .cloned()
                .collect();
            let applied = if !patches.is_empty() {
                patch_enrollment_proposal_core(&PatchEnrollmentProposalRequest {
                    pack_dir: req.pack_dir.clone(),
                    proposal_id: proposal_id.into(),
                    action: "apply_patches".into(),
                    prompt: None,
                    patches,
                    lock_field: None,
                    post_confirmations: vec![],
                    split_decisions: vec![],
                    include_decisions: vec![],
                    side_effect_decisions: vec![],
                    llm: None,
                })?
            } else {
                revised
            };
            summary = format!(
                "已按你的要求修订当前提案（v{}，自动保护人工 🔒 锁定字段）。",
                applied.revision
            );
            applied
        }
    };

    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "enrollment_patch_proposal".into(),
        args_summary: format!("proposalId={proposal_id}"),
        result_summary: format!("Updated proposal to revision v{}", updated.revision),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });

    Ok(AgentChatResponse {
        reply: summary,
        intent: "revise_proposal".into(),
        tool_trace: trace.clone(),
        card: AgentActionCard {
            kind: "enrollment_proposal".into(),
            proposal_envelope: Some(updated),
            policy_diff: None,
            live_verify: None,
            staging_auth_prompt: None,
            drift: None,
            release: None,
        },
        suggested_prompts: vec!["确认收录这些能力".into(), "查看技术细节".into()],
    })
}
