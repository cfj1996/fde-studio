use rusqlite::params;
use std::path::Path;

use crate::map_db::{load_lighting_context_from_pack, map_mutate_node_core, MapDb, NodePatch};

use super::init::commit_validated_drafts;
use super::types::{
    infer_domain_and_slug, load_baselines, save_baselines, CandidateMapNodeDraft,
    ChangeProposalView, ProposalDecision, ProposalsListResponse, ProposalsResolveResponse,
};

pub fn proposals_list_core(
    pack_dir: &Path,
    domain_id: Option<&str>,
    kind: Option<&str>,
    status: Option<&str>,
    page: usize,
    page_size: usize,
) -> Result<ProposalsListResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let size = page_size.clamp(1, 200) as i64;
    let offset = (page.saturating_sub(1) as i64) * size;

    let total: i64 = db
        .conn()
        .query_row(
            r#"
            SELECT COUNT(*) FROM change_proposals
            WHERE (?1 IS NULL OR domain_id = ?1)
              AND (?2 IS NULL OR kind = ?2)
              AND (?3 IS NULL OR status = ?3)
            "#,
            params![domain_id, kind, status],
            |r| r.get(0),
        )
        .map_err(|e| format!("count change_proposals: {e}"))?;

    let mut stmt = db
        .conn()
        .prepare(
            r#"
            SELECT proposal_id, source_id, domain_id, kind, target_type, target_id,
                   field_path, summary, before_json, proposed_json, manual_locked, status, created_at
            FROM change_proposals
            WHERE (?1 IS NULL OR domain_id = ?1)
              AND (?2 IS NULL OR kind = ?2)
              AND (?3 IS NULL OR status = ?3)
            ORDER BY created_at DESC, proposal_id ASC
            LIMIT ?4 OFFSET ?5
            "#,
        )
        .map_err(|e| format!("prepare proposals_list: {e}"))?;

    let rows = stmt
        .query_map(params![domain_id, kind, status, size, offset], |r| {
            let before_s: Option<String> = r.get(8)?;
            let proposed_s: Option<String> = r.get(9)?;
            Ok(ChangeProposalView {
                proposal_id: r.get(0)?,
                source_id: r.get(1)?,
                domain_id: r.get(2)?,
                kind: r.get(3)?,
                target_type: r.get(4)?,
                target_id: r.get(5)?,
                field_path: r.get(6)?,
                summary: r.get(7)?,
                before_json: before_s.and_then(|s| serde_json::from_str(&s).ok()),
                proposed_json: proposed_s.and_then(|s| serde_json::from_str(&s).ok()),
                manual_locked: r.get::<_, i64>(10)? != 0,
                status: r.get(11)?,
                created_at: r.get(12)?,
            })
        })
        .map_err(|e| format!("query proposals_list: {e}"))?;

    let mut items = Vec::new();
    for r in rows {
        items.push(r.map_err(|e| format!("read proposal row: {e}"))?);
    }

    Ok(ProposalsListResponse {
        items,
        total: total.max(0) as usize,
    })
}

pub fn proposals_resolve_core(
    pack_dir: &Path,
    decisions: &[ProposalDecision],
) -> Result<ProposalsResolveResponse, String> {
    let mut resolved = 0usize;
    let mut updated_nodes = 0usize;
    let mut baselines = load_baselines(pack_dir);
    let ctx = load_lighting_context_from_pack(pack_dir);
    let ns = if ctx.namespace.trim().is_empty() {
        "pack".to_string()
    } else {
        ctx.namespace
    };

    for dec in decisions {
        let proposal: Option<ChangeProposalView> = {
            let db = MapDb::open_for_pack(pack_dir)?;
            let mut stmt = db
                .conn()
                .prepare(
                    "SELECT proposal_id, source_id, domain_id, kind, target_type, target_id,
                            field_path, summary, before_json, proposed_json, manual_locked, status, created_at
                     FROM change_proposals WHERE proposal_id = ?1",
                )
                .map_err(|e| format!("prepare lookup proposal: {e}"))?;
            stmt.query_row(params![dec.proposal_id], |r| {
                let before_s: Option<String> = r.get(8)?;
                let proposed_s: Option<String> = r.get(9)?;
                Ok(ChangeProposalView {
                    proposal_id: r.get(0)?,
                    source_id: r.get(1)?,
                    domain_id: r.get(2)?,
                    kind: r.get(3)?,
                    target_type: r.get(4)?,
                    target_id: r.get(5)?,
                    field_path: r.get(6)?,
                    summary: r.get(7)?,
                    before_json: before_s.and_then(|s| serde_json::from_str(&s).ok()),
                    proposed_json: proposed_s.and_then(|s| serde_json::from_str(&s).ok()),
                    manual_locked: r.get::<_, i64>(10)? != 0,
                    status: r.get(11)?,
                    created_at: r.get(12)?,
                })
            })
            .ok()
        };

        let Some(prop) = proposal else {
            continue;
        };

        let new_status = match dec.action.trim() {
            "accept" => {
                if prop.kind == "added" {
                    let title = prop
                        .proposed_json
                        .as_ref()
                        .and_then(|v| v.get("title"))
                        .and_then(|v| v.as_str())
                        .unwrap_or(&prop.target_id)
                        .to_string();
                    let payload = prop
                        .proposed_json
                        .as_ref()
                        .and_then(|v| v.get("payload"))
                        .cloned()
                        .unwrap_or(serde_json::Value::Null);
                    let (dom_id, action) = infer_domain_and_slug(&prop.target_id, &title, &payload);
                    let dom_slug = dom_id.trim_start_matches("dom.").to_string();
                    let dom_title = crate::llm::zh_naming::humanize_domain_title(&dom_id, None);
                    let mod_id = format!("mod.{dom_slug}.core");
                    let mod_title =
                        crate::llm::zh_naming::humanize_module_title(&mod_id, &dom_title, "core");
                    let (zh_title, zh_sub) = crate::llm::zh_naming::humanize_capability_copy(
                        &title,
                        payload.get("method").and_then(|v| v.as_str()),
                        payload.get("path").and_then(|v| v.as_str()),
                        payload.get("summary").and_then(|v| v.as_str()),
                        None,
                        "query",
                    );
                    let draft = CandidateMapNodeDraft {
                        node_id: format!("{ns}.{dom_slug}.{action}"),
                        domain_id: dom_id,
                        domain_title: Some(dom_title),
                        module_id: mod_id,
                        module_title: Some(mod_title),
                        title: zh_title,
                        subtitle: Some(zh_sub),
                        fact_ids: vec![prop.target_id.clone()],
                        role: "query".to_string(),
                    };
                    updated_nodes += commit_validated_drafts(pack_dir, &[draft], "extracted")?;
                } else if prop.kind == "modified" || prop.kind == "conflict" {
                    let new_title = prop
                        .proposed_json
                        .as_ref()
                        .and_then(|v| v.get("title"))
                        .and_then(|v| v.as_str())
                        .map(String::from);
                    let new_anchor = prop
                        .proposed_json
                        .as_ref()
                        .and_then(|v| v.get("anchor"))
                        .and_then(|v| v.as_str())
                        .map(String::from);
                    let _ = map_mutate_node_core(
                        pack_dir,
                        &prop.target_id,
                        &NodePatch {
                            title: new_title.clone(),
                            subtitle: new_anchor,
                            ..Default::default()
                        },
                        &[],
                        Some(false),
                    )?;
                    updated_nodes += 1;
                    if let Some(fid) = prop
                        .proposed_json
                        .as_ref()
                        .and_then(|v| v.get("factId"))
                        .and_then(|v| v.as_str())
                    {
                        if let Some(entry) = baselines.entries.get_mut(fid) {
                            if let Some(d) = prop
                                .proposed_json
                                .as_ref()
                                .and_then(|v| v.get("digest"))
                                .and_then(|v| v.as_str())
                            {
                                entry.digest = d.to_string();
                            }
                            if let Some(t) = new_title {
                                entry.title = t;
                            }
                        }
                    }
                } else if prop.kind == "removed" {
                    let _ = map_mutate_node_core(
                        pack_dir,
                        &prop.target_id,
                        &NodePatch {
                            excluded: Some(true),
                            ..Default::default()
                        },
                        &[],
                        None,
                    )?;
                    updated_nodes += 1;
                    if let Some(fid) = prop
                        .before_json
                        .as_ref()
                        .and_then(|v| v.get("factId"))
                        .and_then(|v| v.as_str())
                    {
                        baselines.entries.remove(fid);
                    }
                }
                "accepted"
            }
            "keep_manual" => {
                if prop.target_type == "map_node" {
                    let lock = prop
                        .field_path
                        .clone()
                        .unwrap_or_else(|| "title".to_string());
                    let _ = map_mutate_node_core(
                        pack_dir,
                        &prop.target_id,
                        &NodePatch::default(),
                        &[lock],
                        None,
                    )?;
                    updated_nodes += 1;
                }
                if let Some(fid) = prop
                    .proposed_json
                    .as_ref()
                    .and_then(|v| v.get("factId"))
                    .and_then(|v| v.as_str())
                {
                    if let Some(entry) = baselines.entries.get_mut(fid) {
                        if let Some(d) = prop
                            .proposed_json
                            .as_ref()
                            .and_then(|v| v.get("digest"))
                            .and_then(|v| v.as_str())
                        {
                            entry.digest = d.to_string();
                        }
                    }
                }
                "rejected"
            }
            "reject" | "move_unmapped" => {
                if dec.action.trim() == "move_unmapped" && prop.target_type == "source_fact" {
                    let db = MapDb::open_for_pack(pack_dir)?;
                    let _ = db.conn().execute(
                        "UPDATE source_facts SET mapped_count = 0, ignored = 0 WHERE fact_id = ?1",
                        params![prop.target_id],
                    );
                }
                "rejected"
            }
            other => {
                return Err(format!(
                    "Unsupported proposal decision action '{other}': expected accept | reject | keep_manual | move_unmapped"
                ))
            }
        };

        let db = MapDb::open_for_pack(pack_dir)?;
        db.conn()
            .execute(
                "UPDATE change_proposals SET status = ?1 WHERE proposal_id = ?2",
                params![new_status, prop.proposal_id],
            )
            .map_err(|e| format!("update proposal status: {e}"))?;
        resolved += 1;
    }

    save_baselines(pack_dir, &baselines)?;
    Ok(ProposalsResolveResponse {
        resolved,
        updated_nodes,
    })
}
