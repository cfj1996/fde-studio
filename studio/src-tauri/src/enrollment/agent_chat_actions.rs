//! Execution handlers for Agent-First Studio intents:
//! `modify_policy`, `live_verify` (+ `staging_auth_prompt`), `check_drift`, and `preflight_release`.

use regex::Regex;
use std::collections::BTreeSet;
use std::path::Path;
use std::time::Instant;

use crate::diff_engine::{
    run_incremental_invalidation_core, IncrementalInvalidationRequest,
    IncrementalInvalidationResponse,
};
use crate::live_verify::{live_verify_capability_core, LiveVerifyRequest, LiveVerifyResponse};
use crate::map_db::{load_capability_yaml, GuardrailSpec, MapDb};
use crate::subset_packager::preflight_seven_gates_core;

use super::agent_chat_types::{
    AgentActionCard, AgentLiveVerifyPayload, AgentPolicyDiffPayload, AgentReleaseReadinessPayload,
    AgentStagingAuthPromptPayload, PolicyDiffChange,
};
use super::hydrate::enrollment_list_modules_core;
use super::staging_auth::{ir_save_capability_yaml_core, staging_auth_get_profile_core};
use super::types::AgentToolTraceItem;

fn find_enrolled_capability_by_message(
    pack_dir: &Path,
    message: &str,
    active_module_id: Option<&str>,
) -> Option<(String, String, Vec<String>)> {
    let mods = enrollment_list_modules_core(pack_dir).ok()?;
    let ml = message.to_ascii_lowercase();
    let mut best: Option<(i32, String, String, Vec<String>)> = None;
    for m in &mods.modules {
        let mod_bonus = if active_module_id == Some(m.module_id.as_str()) {
            5
        } else {
            0
        };
        for c in &m.capabilities {
            let mut score = mod_bonus;
            if message.contains(&c.name) || ml.contains(&c.capability_id.to_ascii_lowercase()) {
                score += 50;
            }
            for kw in ["分页", "列表", "详情", "编辑", "保存", "上下架", "删除", "查询"] {
                if message.contains(kw) && c.name.contains(kw) {
                    score += 15;
                }
            }
            if best.as_ref().map(|b| score > b.0).unwrap_or(true) {
                best = Some((score, c.capability_id.clone(), c.name.clone(), m.connectors.clone()));
            }
        }
    }
    best.map(|(_, cid, name, conns)| (cid, name, conns))
}

pub(crate) fn handle_modify_policy(
    pack_dir: &Path,
    message: &str,
    active_module_id: Option<&str>,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<(String, AgentActionCard, Vec<String>), String> {
    let t0 = Instant::now();
    let Some((cap_id, cap_name, _)) =
        find_enrolled_capability_by_message(pack_dir, message, active_module_id)
    else {
        return Ok((
            "当前还没有已收编的能力可供修改策略。请先告诉我需要收录的业务模块，例如「帮我收录商品管理」。".into(),
            AgentActionCard {
                kind: "none".into(),
                proposal_envelope: None,
                policy_diff: None,
                live_verify: None,
                staging_auth_prompt: None,
                drift: None,
                release: None,
            },
            vec!["帮我收录商品管理的核心功能".into()],
        ));
    };

    let mut cap = load_capability_yaml(pack_dir, &cap_id)?;
    let mut changes = Vec::new();

    // Extract numeric threshold (e.g. "阈值改为 20" / "上限 50")
    let num_re = Regex::new(r"(\d+(?:\.\d+)?)").unwrap();
    if let Some(m) = num_re.find(message) {
        let num = m.as_str();
        let expr = format!("input.limit <= {num}");
        let prev = cap.guardrails.first().map(|g| g.expr.clone());
        if let Some(g) = cap.guardrails.iter_mut().find(|g| g.id == "gr_threshold") {
            g.expr = expr.clone();
            g.message = format!("单次操作阈值不得超过 {num}");
        } else {
            cap.guardrails.push(GuardrailSpec {
                id: "gr_threshold".into(),
                expr: expr.clone(),
                message: format!("单次操作阈值不得超过 {num}"),
                source_doc_ref: None,
            });
        }
        changes.push(PolicyDiffChange {
            field: "guardrails.gr_threshold".into(),
            before: prev,
            after: expr,
        });
    }

    if message.contains("脱敏") || message.to_ascii_lowercase().contains("mask") {
        let mut masked_any = false;
        for m in &mut cap.output_mappings {
            if let Some(obj) = m.as_object_mut() {
                let before = obj
                    .get("visibility")
                    .and_then(|v| v.as_str())
                    .map(String::from);
                obj.insert("visibility".into(), serde_json::json!("mask"));
                let f = obj
                    .get("sourceField")
                    .and_then(|v| v.as_str())
                    .unwrap_or("field")
                    .to_string();
                changes.push(PolicyDiffChange {
                    field: format!("outputMappings.{f}.visibility"),
                    before,
                    after: "mask".into(),
                });
                masked_any = true;
            }
        }
        if !masked_any {
            cap.output_mappings.push(serde_json::json!({
                "sourceField": "costPrice",
                "targetField": "costPrice",
                "label": "成本价",
                "visibility": "mask",
                "reversible": true,
                "locked": false
            }));
            changes.push(PolicyDiffChange {
                field: "outputMappings.costPrice.visibility".into(),
                before: None,
                after: "mask".into(),
            });
        }
    }

    if message.contains("审批") && cap.approval_review.is_none() {
        cap.approval_review = Some(crate::map_db::ApprovalReviewSpec {
            mode: "confirm".into(),
            highlights: vec![],
            editable_fields: vec![],
        });
        changes.push(PolicyDiffChange {
            field: "approval_review.mode".into(),
            before: None,
            after: "confirm".into(),
        });
    }

    let yaml_text =
        serde_yaml::to_string(&cap).map_err(|e| format!("serialize updated capability yaml: {e}"))?;
    let saved = ir_save_capability_yaml_core(pack_dir, &cap_id, &yaml_text, None)?;
    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "ir_save_capability_yaml".into(),
        args_summary: format!("capabilityId={cap_id}"),
        result_summary: format!("Updated {} policy field(s) in {}", changes.len(), saved.yaml_path),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![saved.yaml_path.clone()],
    });

    let summary = format!("已更新「{cap_name}」的 {} 项业务策略并写入 SSOT YAML", changes.len());
    Ok((
        summary.clone(),
        AgentActionCard {
            kind: "policy_diff".into(),
            proposal_envelope: None,
            policy_diff: Some(AgentPolicyDiffPayload {
                capability_id: cap_id,
                yaml_path: saved.yaml_path,
                summary,
                changes,
            }),
            live_verify: None,
            staging_auth_prompt: None,
            drift: None,
            release: None,
        },
        vec![format!("连测试站试跑{cap_name}"), "检查发布就绪".into()],
    ))
}

pub(crate) fn handle_live_verify(
    pack_dir: &Path,
    message: &str,
    active_module_id: Option<&str>,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<(String, String, AgentActionCard, Vec<String>), String> {
    let t0 = Instant::now();
    let profile = staging_auth_get_profile_core(pack_dir)?;
    let target = find_enrolled_capability_by_message(pack_dir, message, active_module_id);
    let (cap_id, cap_name, connectors) = match target {
        Some(t) => t,
        None => {
            return Ok((
                "live_verify".into(),
                "当前还没有已收编的能力可供试跑。请先收录一个业务模块后再试跑。".into(),
                AgentActionCard {
                    kind: "none".into(),
                    proposal_envelope: None,
                    policy_diff: None,
                    live_verify: None,
                    staging_auth_prompt: None,
                    drift: None,
                    release: None,
                },
                vec!["帮我收录商品管理的核心功能".into()],
            ));
        }
    };

    if profile.allowed_test_hosts.is_empty() {
        trace.push(AgentToolTraceItem {
            step: trace.len() + 1,
            tool_name: "staging_auth_get_profile".into(),
            args_summary: "packDir".into(),
            result_summary: "No allowed_test_hosts configured; requesting inline staging auth".into(),
            duration_ms: t0.elapsed().as_millis() as u64,
            evidence_refs: vec![],
        });
        return Ok((
            "need_staging_auth".into(),
            format!("试跑「{cap_name}」前，请先填写测试站域名和本机鉴权 Header（仅存本机，不入 Git）："),
            AgentActionCard {
                kind: "staging_auth_prompt".into(),
                proposal_envelope: None,
                policy_diff: None,
                live_verify: None,
                staging_auth_prompt: Some(AgentStagingAuthPromptPayload {
                    capability_id: Some(cap_id),
                    connector_ids: connectors,
                    reason: "尚未配置测试站允许域名与鉴权凭据".into(),
                }),
                drift: None,
                release: None,
            },
            vec![format!("连测试站试跑{cap_name}")],
        ));
    }

    let lv_res = live_verify_capability_core(&LiveVerifyRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        capability_id: cap_id.clone(),
        env: profile.env.clone(),
        allowed_test_hosts: profile.allowed_test_hosts.clone(),
        input_json: r#"{"page":1,"pageSize":5,"id":"1001"}"#.into(),
        confirm_write: false,
        override_file: None,
        post_read_only_confirmed: false,
        use_staging_profile: true,
    });
    let resp = match lv_res {
        Ok(r) => r,
        Err(err) => LiveVerifyResponse {
            promoted: false,
            evidence_tier: "source_confirmed".into(),
            receipt: None,
            blocking_reason: Some(err),
            mapped_rows: vec![],
            receipt_scope: None,
        },
    };
    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "ir_live_verify_capability".into(),
        args_summary: format!("capabilityId={cap_id}, env={}", profile.env),
        result_summary: if resp.promoted {
            "Promoted to runtime_validated with signed receipt".into()
        } else {
            format!("Blocked: {}", resp.blocking_reason.as_deref().unwrap_or("unknown"))
        },
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });
    let reply = if resp.promoted {
        format!("「{cap_name}」测试站试跑通过，已签发实测凭证并点亮！")
    } else {
        format!(
            "「{cap_name}」试跑未通过：{}",
            resp.blocking_reason.as_deref().unwrap_or("请检查测试站连通性或参数")
        )
    };
    Ok((
        "live_verify".into(),
        reply,
        AgentActionCard {
            kind: "live_verify_result".into(),
            proposal_envelope: None,
            policy_diff: None,
            live_verify: Some(AgentLiveVerifyPayload {
                capability_id: cap_id,
                capability_name: cap_name,
                response: resp,
            }),
            staging_auth_prompt: None,
            drift: None,
            release: None,
        },
        vec!["检查发布就绪".into(), "检查上游代码漂移".into()],
    ))
}

pub(crate) fn handle_check_drift(
    pack_dir: &Path,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<(String, AgentActionCard, Vec<String>), String> {
    let t0 = Instant::now();
    let db = MapDb::open_for_pack(pack_dir)?;
    let source_id: Option<String> = db
        .conn()
        .query_row(
            "SELECT source_id FROM sources WHERE kind = 'code_repo' ORDER BY last_synced_at DESC LIMIT 1",
            [],
            |r| r.get(0),
        )
        .ok();
    let Some(sid) = source_id else {
        return Ok((
            "当前工作区未接入代码仓，暂无上游代码漂移可检查。".into(),
            AgentActionCard {
                kind: "none".into(),
                proposal_envelope: None,
                policy_diff: None,
                live_verify: None,
                staging_auth_prompt: None,
                drift: None,
                release: None,
            },
            vec!["检查发布就绪".into()],
        ));
    };

    let drift = match run_incremental_invalidation_core(&IncrementalInvalidationRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_id: sid.clone(),
        changed_files: None,
        source_root: None,
    }) {
        Ok(d) => d,
        Err(err) => IncrementalInvalidationResponse {
            early_cutoff_files: 0,
            invalidated_ops: vec![],
            stale_capabilities: vec![],
            proposals_created: 0,
            changed_files: vec![],
            drift_items: vec![crate::diff_engine::DriftItemView {
                drift_kind: "source_unreachable".into(),
                op_id: None,
                capability_id: None,
                module_id: None,
                file_path: None,
                field_path: None,
                summary: err,
            }],
        },
    };
    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "ir_run_incremental_invalidation".into(),
        args_summary: format!("sourceId={sid}"),
        result_summary: format!(
            "earlyCutoff={}, staleCaps={}, driftItems={}",
            drift.early_cutoff_files,
            drift.stale_capabilities.len(),
            drift.drift_items.len()
        ),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });
    let reply = if drift.drift_items.is_empty() {
        format!(
            "上游代码检查完成，零破坏性漂移（Early Cutoff 跳过 {} 个未变文件）。",
            drift.early_cutoff_files
        )
    } else {
        format!(
            "检测到 {} 条上游变化（影响 {} 个能力），请查看下方漂移摘要。",
            drift.drift_items.len(),
            drift.stale_capabilities.len()
        )
    };
    Ok((
        reply,
        AgentActionCard {
            kind: "drift_summary".into(),
            proposal_envelope: None,
            policy_diff: None,
            live_verify: None,
            staging_auth_prompt: None,
            drift: Some(drift),
            release: None,
        },
        vec!["检查发布就绪".into()],
    ))
}

pub(crate) fn handle_preflight_release(
    pack_dir: &Path,
    trace: &mut Vec<AgentToolTraceItem>,
) -> Result<(String, AgentActionCard, Vec<String>), String> {
    let t0 = Instant::now();
    let mods = enrollment_list_modules_core(pack_dir)?;
    let mut cap_ids = BTreeSet::new();
    for m in &mods.modules {
        for c in &m.capabilities {
            cap_ids.insert(c.capability_id.clone());
        }
    }
    let cap_vec: Vec<String> = cap_ids.into_iter().collect();
    if cap_vec.is_empty() {
        return Ok((
            "当前还没有已收编的能力，请先收录至少一个业务模块后再检查发布就绪。".into(),
            AgentActionCard {
                kind: "none".into(),
                proposal_envelope: None,
                policy_diff: None,
                live_verify: None,
                staging_auth_prompt: None,
                drift: None,
                release: None,
            },
            vec!["帮我收录商品管理的核心功能".into()],
        ));
    }

    let version = "1.0.0".to_string();
    let preflight = preflight_seven_gates_core(pack_dir, &version, &cap_vec)?;
    let passed_cnt = preflight.checks.iter().filter(|c| c.passed).count();
    trace.push(AgentToolTraceItem {
        step: trace.len() + 1,
        tool_name: "packager_preflight_seven_gates".into(),
        args_summary: format!("capabilities={}", cap_vec.len()),
        result_summary: format!("Passed {passed_cnt}/{} hard gates", preflight.checks.len()),
        duration_ms: t0.elapsed().as_millis() as u64,
        evidence_refs: vec![],
    });
    let reply = if preflight.ok {
        format!("全部 7 道发布门禁已通过（共 {} 项能力），可以立即发布能力包！", cap_vec.len())
    } else {
        format!(
            "发布预检完成：{passed_cnt}/{} 道门禁通过，请先完成未通过项（如测试站试跑点亮）。",
            preflight.checks.len()
        )
    };
    Ok((
        reply,
        AgentActionCard {
            kind: "release_readiness".into(),
            proposal_envelope: None,
            policy_diff: None,
            live_verify: None,
            staging_auth_prompt: None,
            drift: None,
            release: Some(AgentReleaseReadinessPayload {
                version,
                capability_ids: cap_vec,
                preflight,
            }),
        },
        vec!["连测试站试跑商品分页查询".into()],
    ))
}
