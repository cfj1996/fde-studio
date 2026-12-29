//! Two-Stage Enrollment Proposal Patch Engine (`v1 -> v2 -> v3`, Undo, `locked_fields` preservation,
//! human `POST` read-only confirmation with destructive verb blacklist, and module split toggles).

use std::path::Path;

use crate::map_db::{confirm_post_read_only, SIDE_EFFECT_READ_ONLY_CONFIRMED, SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW};

use super::planner::{load_staged_proposal, record_to_envelope, save_staged_proposal};
use super::types::{
    EnrollmentProposal, EnrollmentProposalEnvelope, PatchEnrollmentProposalRequest,
    ProposalPatchItem,
};

fn is_path_locked(proposal: &EnrollmentProposal, patch_path: &str) -> bool {
    for cap in &proposal.capabilities {
        for locked in &cap.locked_fields {
            if patch_path == locked
                || patch_path.ends_with(locked)
                || patch_path.contains(&format!("{}/{locked}", cap.capability_id))
            {
                return true;
            }
        }
        for inp in &cap.input_mappings {
            if inp.locked && patch_path.contains(&inp.field) {
                return true;
            }
        }
        for out in &cap.output_mappings {
            if out.locked && (patch_path.contains(&out.source_field) || patch_path.contains(&out.target_field)) {
                return true;
            }
        }
    }
    false
}

fn apply_single_patch(proposal: &mut EnrollmentProposal, patch: &ProposalPatchItem) -> Result<bool, String> {
    if is_path_locked(proposal, &patch.path) {
        return Ok(false);
    }
    let path = patch.path.trim();
    if path == "/moduleTitle" {
        if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
            proposal.module_title = s.to_string();
            return Ok(true);
        }
    } else if path == "/moduleSlug" {
        if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
            proposal.module_slug = s.to_string();
            return Ok(true);
        }
    } else if path == "/primaryKey" {
        if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
            proposal.primary_key = s.to_string();
            return Ok(true);
        }
    } else if let Some(rest) = path.strip_prefix("/capabilities/") {
        let parts: Vec<&str> = rest.split('/').collect();
        if let Some(cap_key) = parts.first() {
            let cap_opt = if let Ok(idx) = cap_key.parse::<usize>() {
                proposal.capabilities.get_mut(idx)
            } else {
                proposal.capabilities.iter_mut().find(|c| c.capability_id == *cap_key)
            };
            if let Some(cap) = cap_opt {
                if parts.get(1) == Some(&"name") {
                    if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
                        cap.name = s.to_string();
                        return Ok(true);
                    }
                } else if parts.get(1) == Some(&"description") {
                    if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
                        cap.description = Some(s.to_string());
                        return Ok(true);
                    }
                } else if parts.get(1) == Some(&"included") {
                    if let Some(b) = patch.value.as_ref().and_then(|v| v.as_bool()) {
                        cap.included = b;
                        return Ok(true);
                    }
                } else if parts.get(1) == Some(&"outputMappings") {
                    if let (Some(field), Some(attr)) = (parts.get(2), parts.get(3)) {
                        if let Some(out) = cap
                            .output_mappings
                            .iter_mut()
                            .find(|m| m.source_field == *field || m.target_field == *field)
                        {
                            if out.locked {
                                return Ok(false);
                            }
                            if *attr == "visibility" {
                                if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
                                    out.visibility = s.to_string();
                                    return Ok(true);
                                }
                            } else if *attr == "label" {
                                if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
                                    out.label = s.to_string();
                                    return Ok(true);
                                }
                            }
                        }
                    }
                } else if parts.get(1) == Some(&"sideEffectClass") {
                    // AI/patch is FORBIDDEN from silently downgrading POST to read_only!
                    if let Some(s) = patch.value.as_ref().and_then(|v| v.as_str()) {
                        if s == "read_only" || s == "read_only_confirmed" {
                            return Err("AI_CANNOT_DOWNGRADE_POST: use explicit confirm_post_readonly human action".to_string());
                        }
                    }
                }
            }
        }
    }
    Ok(false)
}

fn synthesize_ai_revision_patches(
    proposal: &EnrollmentProposal,
    prompt: &str,
) -> Vec<ProposalPatchItem> {
    let lower = prompt.to_ascii_lowercase();
    let mut patches = Vec::new();
    let mut idx = 1usize;

    if lower.contains("只保留") || lower.contains("仅保留") || lower.contains("勾选") || lower.contains("select only") {
        let terms: Vec<String> = prompt
            .split(|c: char| matches!(c, '、' | ',' | '，' | ';' | '；' | ' ' | ':' | '：'))
            .map(|s| s.trim().trim_start_matches("只保留").trim_start_matches("仅保留").trim_start_matches("勾选").trim())
            .filter(|s| s.chars().count() >= 2)
            .map(|s| s.to_ascii_lowercase())
            .collect();
        if !terms.is_empty() {
            for cap in &proposal.capabilities {
                let hay = format!(
                    "{} {} {}",
                    cap.name,
                    cap.capability_id,
                    cap.pipeline_steps
                        .iter()
                        .map(|s| s.norm_path.as_str())
                        .collect::<Vec<_>>()
                        .join(" ")
                )
                .to_ascii_lowercase();
                let want = terms.iter().any(|t| hay.contains(t));
                if want != cap.included {
                    patches.push(ProposalPatchItem {
                        patch_id: format!("patch_{idx}"),
                        op: "replace".to_string(),
                        path: format!("/capabilities/{}/included", cap.capability_id),
                        value: Some(serde_json::json!(want)),
                        summary: format!(
                            "{} '{}'",
                            if want { "勾选收录" } else { "取消收录" },
                            cap.name
                        ),
                        touches_locked_field: false,
                    });
                    idx += 1;
                }
            }
        }
    }

    if lower.contains("脱敏") || lower.contains("mask") || lower.contains("隐藏") || lower.contains("hide") {
        let vis = if lower.contains("隐藏") || lower.contains("hide") {
            "hide_from_ai"
        } else {
            "mask"
        };
        for cap in &proposal.capabilities {
            for out in &cap.output_mappings {
                let p = format!("/capabilities/{}/outputMappings/{}/visibility", cap.capability_id, out.source_field);
                let locked = out.locked || is_path_locked(proposal, &p);
                patches.push(ProposalPatchItem {
                    patch_id: format!("patch_{idx}"),
                    op: "replace".to_string(),
                    path: p,
                    value: Some(serde_json::json!(vis)),
                    summary: format!("Set {}.{} visibility -> {vis}", cap.capability_id, out.source_field),
                    touches_locked_field: locked,
                });
                idx += 1;
                if patches.len() >= 4 {
                    break;
                }
            }
        }
    }

    if patches.is_empty() && !prompt.trim().is_empty() {
        if let Some(first) = proposal.capabilities.first() {
            let p = format!("/capabilities/{}/description", first.capability_id);
            let locked = is_path_locked(proposal, &p);
            patches.push(ProposalPatchItem {
                patch_id: format!("patch_{idx}"),
                op: "replace".to_string(),
                path: p,
                value: Some(serde_json::json!(prompt.trim())),
                summary: format!("Update {} description per instruction", first.capability_id),
                touches_locked_field: locked,
            });
        }
    }
    patches
}

/// Applies JSON Patch revisions (`v1 -> v2 -> v3`), Undo, field locks, human `POST` read-only
/// confirmation (enforcing destructive verb blacklist), or module split toggles on a staged proposal.
pub fn patch_enrollment_proposal_core(
    req: &PatchEnrollmentProposalRequest,
) -> Result<EnrollmentProposalEnvelope, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let mut rec = load_staged_proposal(pack_dir, &req.proposal_id)?;

    match req.action.trim() {
        "undo" => {
            if let Some(prev) = rec.history.pop() {
                rec.current = prev;
                rec.revision = rec.revision.saturating_sub(1).max(1);
                rec.pending_patches.clear();
            }
        }
        "toggle_lock" => {
            let lock = req
                .lock_field
                .as_ref()
                .ok_or_else(|| "MISSING_LOCK_FIELD: lockField is required".to_string())?;
            let cap = rec
                .current
                .capabilities
                .iter_mut()
                .find(|c| c.capability_id == lock.capability_id)
                .ok_or_else(|| format!("CAPABILITY_NOT_FOUND: '{}'", lock.capability_id))?;
            if lock.locked {
                if !cap.locked_fields.contains(&lock.field_path) {
                    cap.locked_fields.push(lock.field_path.clone());
                }
            } else {
                cap.locked_fields.retain(|f| f != &lock.field_path);
            }
            for inp in &mut cap.input_mappings {
                if inp.field == lock.field_path || lock.field_path.ends_with(&inp.field) {
                    inp.locked = lock.locked;
                }
            }
            for out in &mut cap.output_mappings {
                if out.source_field == lock.field_path
                    || out.target_field == lock.field_path
                    || lock.field_path.ends_with(&out.source_field)
                {
                    out.locked = lock.locked;
                }
            }
        }
        "confirm_post_readonly" => {
            rec.history.push(rec.current.clone());
            for conf in &req.post_confirmations {
                let cap = rec
                    .current
                    .capabilities
                    .iter_mut()
                    .find(|c| c.capability_id == conf.capability_id)
                    .ok_or_else(|| format!("CAPABILITY_NOT_FOUND: '{}'", conf.capability_id))?;
                if conf.confirmed {
                    for step in &cap.pipeline_steps {
                        if step.method.eq_ignore_ascii_case("POST") {
                            confirm_post_read_only(&step.method, &step.norm_path, true)?;
                        }
                    }
                    cap.post_read_only_confirmed = true;
                    cap.side_effect_class = SIDE_EFFECT_READ_ONLY_CONFIRMED.to_string();
                    cap.requires_post_read_only_confirm = false;
                } else {
                    cap.post_read_only_confirmed = false;
                    cap.side_effect_class = SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW.to_string();
                    cap.requires_post_read_only_confirm = true;
                }
            }
            rec.revision += 1;
        }
        "toggle_split" => {
            rec.history.push(rec.current.clone());
            for dec in &req.split_decisions {
                if let Some(sp) = rec
                    .current
                    .split_suggestions
                    .iter_mut()
                    .find(|s| s.suggested_module_id == dec.suggested_module_id)
                {
                    sp.accepted = dec.accepted;
                }
            }
            rec.revision += 1;
        }
        "toggle_include" => {
            if !req.include_decisions.is_empty() {
                rec.history.push(rec.current.clone());
                let mut changed = false;
                for dec in &req.include_decisions {
                    if let Some(cap) = rec
                        .current
                        .capabilities
                        .iter_mut()
                        .find(|c| c.capability_id == dec.capability_id)
                    {
                        if cap.included != dec.included {
                            cap.included = dec.included;
                            changed = true;
                        }
                    }
                }
                if changed {
                    rec.revision += 1;
                } else {
                    let _ = rec.history.pop();
                }
            }
        }
        "set_side_effect" => {
            if !req.side_effect_decisions.is_empty() {
                rec.history.push(rec.current.clone());
                let mut changed = false;
                for dec in &req.side_effect_decisions {
                    let sec = dec.side_effect_class.trim();
                    if !matches!(
                        sec,
                        "read_only" | "unknown_needs_review" | "read_only_confirmed" | "mutation"
                    ) {
                        return Err(format!("INVALID_SIDE_EFFECT_CLASS: '{sec}'"));
                    }
                    if let Some(cap) = rec
                        .current
                        .capabilities
                        .iter_mut()
                        .find(|c| c.capability_id == dec.capability_id)
                    {
                        if sec == SIDE_EFFECT_READ_ONLY_CONFIRMED {
                            for step in &cap.pipeline_steps {
                                if step.method.eq_ignore_ascii_case("POST") {
                                    confirm_post_read_only(&step.method, &step.norm_path, true)?;
                                }
                            }
                        }
                        cap.side_effect_class = sec.to_string();
                        cap.action_kind = if sec == "mutation" { "mutation" } else { "query" }.to_string();
                        cap.approval_required = sec == "mutation";
                        cap.post_read_only_confirmed = sec == SIDE_EFFECT_READ_ONLY_CONFIRMED;
                        cap.requires_post_read_only_confirm = sec == SIDE_EFFECT_UNKNOWN_NEEDS_REVIEW;
                        changed = true;
                    }
                }
                if changed {
                    rec.revision += 1;
                } else {
                    let _ = rec.history.pop();
                }
            }
        }
        "ai_revise" => {
            let prompt = req.prompt.as_deref().unwrap_or("");
            rec.pending_patches = synthesize_ai_revision_patches(&rec.current, prompt);
        }
        "apply_patches" => {
            let patches_to_apply = if req.patches.is_empty() {
                std::mem::take(&mut rec.pending_patches)
            } else {
                req.patches.clone()
            };
            rec.history.push(rec.current.clone());
            let mut applied_any = false;
            for p in &patches_to_apply {
                if apply_single_patch(&mut rec.current, p)? {
                    applied_any = true;
                }
            }
            if applied_any {
                rec.revision += 1;
            } else {
                let _ = rec.history.pop();
            }
            rec.pending_patches
                .retain(|pp| !patches_to_apply.iter().any(|ap| ap.patch_id == pp.patch_id));
        }
        other => {
            return Err(format!("UNSUPPORTED_PATCH_ACTION: '{other}'"));
        }
    }

    save_staged_proposal(pack_dir, &rec)?;
    Ok(record_to_envelope(&rec, false))
}
