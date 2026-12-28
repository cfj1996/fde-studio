use std::fs;
use std::path::{Path, PathBuf};

use super::lighting::{evaluate_node_lighting, load_lighting_context_from_pack, LightingEvaluation};
use super::schema::MapDb;
use super::types::{
    now_rfc3339, MapMutateNodeResponse, NodeOverrideRecord, NodePatch, UpsertMapNode,
};

pub fn sanitize_domain_filename(domain_id: &str) -> String {
    domain_id
        .chars()
        .map(|c| {
            if c.is_ascii_alphanumeric() || c == '-' || c == '_' || c == '.' {
                c
            } else {
                '_'
            }
        })
        .collect()
}

pub fn read_domain_overrides_jsonl(
    pack_dir: &Path,
    domain_id: &str,
) -> Result<Vec<NodeOverrideRecord>, String> {
    let file = pack_dir
        .join(".fde")
        .join("overrides")
        .join(format!("{}.jsonl", sanitize_domain_filename(domain_id)));
    if !file.is_file() {
        return Ok(vec![]);
    }
    let raw = fs::read_to_string(&file)
        .map_err(|e| format!("read overrides '{}': {e}", file.display()))?;
    let mut records = Vec::new();
    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        let rec: NodeOverrideRecord = serde_json::from_str(trimmed)
            .map_err(|e| format!("parse override line in '{}': {e}", file.display()))?;
        records.push(rec);
    }
    Ok(records)
}

pub fn upsert_domain_override_jsonl(
    pack_dir: &Path,
    record: &NodeOverrideRecord,
) -> Result<(), String> {
    let dir = pack_dir.join(".fde").join("overrides");
    fs::create_dir_all(&dir)
        .map_err(|e| format!("create overrides dir '{}': {e}", dir.display()))?;
    let file = dir.join(format!(
        "{}.jsonl",
        sanitize_domain_filename(&record.domain_id)
    ));

    let mut records = read_domain_overrides_jsonl(pack_dir, &record.domain_id)?;
    if let Some(existing) = records.iter_mut().find(|r| r.node_id == record.node_id) {
        *existing = record.clone();
    } else {
        records.push(record.clone());
    }
    records.sort_by(|a, b| a.node_id.cmp(&b.node_id));

    let mut out = String::new();
    for rec in &records {
        let line = serde_json::to_string(rec)
            .map_err(|e| format!("serialize override record: {e}"))?;
        out.push_str(&line);
        out.push('\n');
    }
    fs::write(&file, out).map_err(|e| format!("write overrides '{}': {e}", file.display()))?;
    Ok(())
}

fn capability_file_path(pack_dir: &Path, node_id: &str) -> PathBuf {
    pack_dir
        .join("capabilities")
        .join(format!("{}.yaml", sanitize_domain_filename(node_id)))
}

fn load_capability_yaml(pack_dir: &Path, node_id: &str) -> Option<serde_json::Value> {
    let raw = fs::read_to_string(capability_file_path(pack_dir, node_id)).ok()?;
    serde_yaml::from_str::<serde_json::Value>(&raw).ok()
}

fn write_capability_yaml(
    pack_dir: &Path,
    node_id: &str,
    cap: &serde_json::Value,
) -> Result<(), String> {
    let caps_dir = pack_dir.join("capabilities");
    fs::create_dir_all(&caps_dir)
        .map_err(|e| format!("create capabilities dir '{}': {e}", caps_dir.display()))?;
    let p = capability_file_path(pack_dir, node_id);
    let yaml = serde_yaml::to_string(cap)
        .map_err(|e| format!("serialize capability '{node_id}' yaml: {e}"))?;
    fs::write(&p, yaml).map_err(|e| format!("write capability '{}': {e}", p.display()))?;
    Ok(())
}

pub fn map_mutate_node_core(
    pack_dir: &Path,
    node_id: &str,
    patch: &NodePatch,
    lock_fields: &[String],
    mark_reviewed: Option<bool>,
) -> Result<MapMutateNodeResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let existing = db
        .get_node_view(node_id)?
        .ok_or_else(|| format!("Map node not found: '{node_id}'"))?;

    let mut title = patch.title.clone().unwrap_or_else(|| existing.title.clone());
    let subtitle = if patch.subtitle.is_some() {
        patch.subtitle.clone()
    } else {
        existing.subtitle.clone()
    };
    let excluded = patch.excluded.unwrap_or(existing.excluded);
    let domain_id = patch
        .domain_id
        .clone()
        .unwrap_or_else(|| existing.domain_id.clone());
    let parent_id = if patch.parent_id.is_some() {
        patch.parent_id.clone()
    } else {
        existing.parent_id.clone()
    };
    let (local_x, local_y) = if let Some(pos) = patch.position {
        (pos.x, pos.y)
    } else {
        (existing.local_x, existing.local_y)
    };

    let mut locked_fields = existing.locked_fields.clone();
    for f in lock_fields {
        let trimmed = f.trim();
        if !trimmed.is_empty() && !locked_fields.iter().any(|x| x == trimmed) {
            locked_fields.push(trimmed.to_string());
        }
    }

    let mut cap_val = load_capability_yaml(pack_dir, node_id);
    if let Some(ref cap_patch) = patch.capability {
        match (&mut cap_val, cap_patch) {
            (Some(serde_json::Value::Object(base)), serde_json::Value::Object(delta)) => {
                for (k, v) in delta {
                    base.insert(k.clone(), v.clone());
                }
            }
            _ => {
                cap_val = Some(cap_patch.clone());
            }
        }
    }
    if let Some(serde_json::Value::Object(ref mut obj)) = cap_val {
        obj.entry("id".to_string())
            .or_insert_with(|| serde_json::Value::String(node_id.to_string()));
        if patch.title.is_some() {
            obj.insert("name".to_string(), serde_json::Value::String(title.clone()));
        } else if let Some(cap_name) = obj.get("name").and_then(|v| v.as_str()) {
            if title.is_empty() {
                title = cap_name.to_string();
            }
        }
        obj.insert(
            "domain".to_string(),
            serde_json::Value::String(domain_id.clone()),
        );
        if existing.level == 2 {
            write_capability_yaml(pack_dir, node_id, &serde_json::Value::Object(obj.clone()))?;
        }
    }

    let core_changed = patch.title.is_some()
        || patch.subtitle.is_some()
        || patch.domain_id.is_some()
        || patch.capability.is_some();

    let review_status = match mark_reviewed {
        Some(true) => "reviewed".to_string(),
        Some(false) => "unreviewed".to_string(),
        None => {
            if core_changed {
                "unreviewed".to_string()
            } else {
                existing.review_status.clone()
            }
        }
    };

    let eval = if existing.level == 2 {
        let ctx = load_lighting_context_from_pack(pack_dir);
        let base_state = if core_changed && mark_reviewed != Some(true) {
            "warm"
        } else {
            existing.light_state.as_str()
        };
        evaluate_node_lighting(
            node_id,
            &domain_id,
            &title,
            excluded,
            &review_status,
            base_state,
            cap_val.as_ref(),
            &ctx,
        )
    } else {
        LightingEvaluation {
            can_light: !excluded,
            next_state: if excluded {
                "dark".to_string()
            } else {
                existing.light_state.clone()
            },
            missing: vec![],
        }
    };

    db.upsert_node(&UpsertMapNode {
        node_id: node_id.to_string(),
        parent_id: parent_id.clone(),
        level: existing.level,
        domain_id: domain_id.clone(),
        title: title.clone(),
        subtitle: subtitle.clone(),
        light_state: eval.next_state,
        excluded,
        origin: existing.origin.clone(),
        review_status: review_status.clone(),
        locked_fields: locked_fields.clone(),
        missing: eval.missing,
        fact_count: existing.fact_count,
        x: local_x,
        y: local_y,
        w: existing.w,
        h: existing.h,
        last_released_version: existing.last_released_version.clone(),
    })?;

    if existing.level == 0 {
        db.sync_rtree_for_domain(&domain_id)?;
    }
    db.recompute_parent_aggregates(Some(&domain_id))?;
    if domain_id != existing.domain_id {
        db.recompute_parent_aggregates(Some(&existing.domain_id))?;
    }

    let fact_snapshots = db.load_inline_fact_snapshots(node_id)?;
    upsert_domain_override_jsonl(
        pack_dir,
        &NodeOverrideRecord {
            node_id: node_id.to_string(),
            domain_id: domain_id.clone(),
            parent_id,
            level: existing.level,
            title,
            subtitle,
            excluded,
            review_status,
            locked_fields,
            local_x,
            local_y,
            w: existing.w,
            h: existing.h,
            fact_snapshots,
            updated_at: now_rfc3339(),
        },
    )?;

    let updated = db
        .get_node_view(node_id)?
        .ok_or_else(|| format!("Updated node disappeared: '{node_id}'"))?;
    let domain_stats = db.domain_progress(&domain_id)?;
    Ok(MapMutateNodeResponse {
        node: updated,
        domain_stats,
    })
}
