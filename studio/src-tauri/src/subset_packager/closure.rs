use std::collections::{BTreeMap, BTreeSet, HashSet};
use std::fs;
use std::path::Path;

use super::types::{GlobalKBRef, LoadedPackAssets, ReleaseClosurePreview, StrippedDanglingEdge};

fn load_yaml_dir(dir: &Path, into: &mut BTreeMap<String, serde_json::Value>) {
    if !dir.is_dir() {
        return;
    }
    if let Ok(entries) = fs::read_dir(dir) {
        for entry in entries.flatten() {
            let p = entry.path();
            if matches!(
                p.extension().and_then(|e| e.to_str()),
                Some("yaml") | Some("yml")
            ) {
                if let Ok(text) = fs::read_to_string(&p) {
                    if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&text) {
                        let id = val
                            .get("id")
                            .and_then(|v| v.as_str())
                            .map(String::from)
                            .unwrap_or_else(|| {
                                p.file_stem()
                                    .and_then(|s| s.to_str())
                                    .unwrap_or_default()
                                    .to_string()
                            });
                        if !id.is_empty() {
                            into.insert(id, val);
                        }
                    }
                }
            }
        }
    }
}

pub(crate) fn load_pack_assets(pack_dir: &Path) -> Result<LoadedPackAssets, String> {
    let pack_yaml_path = pack_dir.join("pack.yaml");
    let raw = fs::read_to_string(&pack_yaml_path)
        .map_err(|e| format!("read pack.yaml '{}': {e}", pack_yaml_path.display()))?;
    let pack_yaml: serde_json::Value =
        serde_yaml::from_str(&raw).map_err(|e| format!("parse pack.yaml: {e}"))?;

    let mut capabilities = BTreeMap::new();
    if let Some(map) = pack_yaml.get("capabilities").and_then(|v| v.as_object()) {
        for (k, v) in map {
            capabilities.insert(k.clone(), v.clone());
        }
    }
    load_yaml_dir(&pack_dir.join("capabilities"), &mut capabilities);

    let mut connectors = BTreeMap::new();
    if let Some(map) = pack_yaml.get("connectors").and_then(|v| v.as_object()) {
        for (k, v) in map {
            connectors.insert(k.clone(), v.clone());
        }
    }
    load_yaml_dir(&pack_dir.join("connectors"), &mut connectors);

    let mut surfaces = BTreeMap::new();
    if let Some(map) = pack_yaml.get("surfaces").and_then(|v| v.as_object()) {
        for (k, v) in map {
            surfaces.insert(k.clone(), v.clone());
        }
    }
    load_yaml_dir(&pack_dir.join("surfaces"), &mut surfaces);

    let mut pack_doc_files = BTreeMap::new();
    let kb_dir = pack_dir.join("knowledge");
    if kb_dir.is_dir() {
        if let Ok(entries) = fs::read_dir(&kb_dir) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.is_file() {
                    if let Some(stem) = p.file_stem().and_then(|s| s.to_str()) {
                        pack_doc_files.insert(stem.to_string(), p);
                    }
                }
            }
        }
    }

    let mut global_kb_refs = Vec::new();
    if let Some(arr) = pack_yaml.get("global_kb_refs").and_then(|v| v.as_array()) {
        for item in arr {
            if let Ok(gref) = serde_json::from_value::<GlobalKBRef>(item.clone()) {
                global_kb_refs.push(gref);
            }
        }
    }

    Ok(LoadedPackAssets {
        pack_yaml,
        capabilities,
        connectors,
        surfaces,
        pack_doc_files,
        global_kb_refs,
    })
}

fn collect_connectors_from_steps(steps: &[serde_json::Value], out: &mut BTreeSet<String>) {
    for step in steps {
        if let Some(cid) = step.get("connector_id").and_then(|v| v.as_str()) {
            if !cid.trim().is_empty() {
                out.insert(cid.to_string());
            }
        }
        if let Some(call) = step.get("call").and_then(|v| v.as_str()) {
            if let Some((cid, _)) = call.split_once('.') {
                if !cid.trim().is_empty() {
                    out.insert(cid.to_string());
                }
            }
        }
        if let Some(sub) = step.get("steps").and_then(|v| v.as_array()) {
            collect_connectors_from_steps(sub, out);
        }
        if let Some(cases) = step.get("cases").and_then(|v| v.as_array()) {
            for c in cases {
                if let Some(cs) = c.get("steps").and_then(|v| v.as_array()) {
                    collect_connectors_from_steps(cs, out);
                }
            }
        }
        if let Some(def) = step.get("default").and_then(|v| v.as_array()) {
            collect_connectors_from_steps(def, out);
        }
    }
}

fn collect_connector_from_ep_ref(ep: Option<&serde_json::Value>, out: &mut BTreeSet<String>) {
    let Some(obj) = ep else {
        return;
    };
    if let Some(cid) = obj.get("connector_id").and_then(|v| v.as_str()) {
        if !cid.trim().is_empty() {
            out.insert(cid.to_string());
        }
    }
    if let Some(call) = obj.get("call").and_then(|v| v.as_str()) {
        if let Some((cid, _)) = call.split_once('.') {
            if !cid.trim().is_empty() {
                out.insert(cid.to_string());
            }
        }
    }
}

pub(crate) fn compute_closure(
    assets: &LoadedPackAssets,
    capability_ids: &[String],
) -> ReleaseClosurePreview {
    let selected_set: BTreeSet<String> = capability_ids
        .iter()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .collect();

    let mut included_connectors = BTreeSet::new();
    let mut included_surfaces = BTreeSet::new();
    let mut included_pack_docs = BTreeSet::new();
    let mut referenced_global_docs = BTreeSet::new();
    let mut stripped_dangling_edges = Vec::new();

    for cid in &selected_set {
        let Some(cap) = assets.capabilities.get(cid) else {
            continue;
        };

        if let Some(perm_conn) = cap
            .get("required_permissions")
            .and_then(|p| p.get("connector_id"))
            .and_then(|v| v.as_str())
        {
            if !perm_conn.trim().is_empty() {
                included_connectors.insert(perm_conn.to_string());
            }
        }
        if let Some(steps) = cap
            .get("query_pipeline")
            .and_then(|q| q.get("steps"))
            .and_then(|v| v.as_array())
        {
            collect_connectors_from_steps(steps, &mut included_connectors);
        }
        collect_connector_from_ep_ref(cap.get("save_endpoint"), &mut included_connectors);
        collect_connector_from_ep_ref(cap.get("readback_endpoint"), &mut included_connectors);

        if let Some(sid) = cap.get("surface_id").and_then(|v| v.as_str()) {
            if !sid.trim().is_empty() {
                included_surfaces.insert(sid.to_string());
            }
        }

        if let Some(guardrails) = cap.get("guardrails").and_then(|v| v.as_array()) {
            for gr in guardrails {
                if let Some(doc_ref) = gr.get("source_doc_ref").and_then(|v| v.as_str()) {
                    if let Some(rest) = doc_ref.strip_prefix("global://") {
                        let doc_id = rest.split('#').next().unwrap_or(rest).trim();
                        if !doc_id.is_empty() {
                            referenced_global_docs.insert(doc_id.to_string());
                        }
                    } else {
                        let rest = doc_ref.strip_prefix("pack://").unwrap_or(doc_ref);
                        let doc_id = rest.split('#').next().unwrap_or(rest).trim();
                        if !doc_id.is_empty() {
                            included_pack_docs.insert(doc_id.to_string());
                        }
                    }
                }
            }
        }

        if let Some(edges) = cap.get("handoff_edges").and_then(|v| v.as_array()) {
            for edge in edges {
                if let Some(target) = edge.get("target").and_then(|v| v.as_str()) {
                    let is_cross_pack = target.contains("::");
                    if !is_cross_pack && !selected_set.contains(target) {
                        stripped_dangling_edges.push(StrippedDanglingEdge {
                            from: cid.clone(),
                            to: target.to_string(),
                            reason: "target_not_lit".to_string(),
                        });
                    }
                }
            }
        }
    }

    if let Some(kdocs) = assets
        .pack_yaml
        .get("knowledge_docs")
        .and_then(|v| v.as_object())
    {
        for (doc_id, spec) in kdocs {
            let linked = spec
                .get("linked_capabilities")
                .and_then(|v| v.as_array())
                .map(|arr| {
                    arr.iter()
                        .filter_map(|v| v.as_str())
                        .any(|c| selected_set.contains(c))
                })
                .unwrap_or(false);
            if linked {
                included_pack_docs.insert(doc_id.clone());
            }
        }
    }

    let mut included_global_kb_refs = Vec::new();
    for gref in &assets.global_kb_refs {
        let linked = gref
            .linked_capabilities
            .iter()
            .any(|c| selected_set.contains(c));
        if linked || referenced_global_docs.contains(&gref.doc_id) {
            included_global_kb_refs.push(gref.clone());
        }
    }

    ReleaseClosurePreview {
        included_capabilities: selected_set.into_iter().collect(),
        included_connectors: included_connectors.into_iter().collect(),
        included_surfaces: included_surfaces.into_iter().collect(),
        included_pack_docs: included_pack_docs.into_iter().collect(),
        included_global_kb_refs,
        stripped_dangling_edges,
        expanded_from: BTreeMap::new(),
        peer_dependencies: vec![],
    }
}

fn slugify_op_key(op_key: &str) -> String {
    let mut out = String::new();
    let mut prev_us = false;
    for ch in op_key.strip_prefix("op:").unwrap_or(op_key).chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_us = false;
        } else if !prev_us && !out.is_empty() {
            out.push('_');
            prev_us = true;
        }
    }
    let trimmed = out.trim_matches('_').to_string();
    if trimmed.is_empty() { "op".to_string() } else { trimmed }
}

pub fn expand_feature_ids_to_lit_operations(
    pack_dir: &Path,
    capability_ids: &[String],
) -> (Vec<String>, BTreeMap<String, Vec<String>>) {
    let Ok(db) = crate::map_db::MapDb::open_for_pack(pack_dir) else {
        return (capability_ids.to_vec(), BTreeMap::new());
    };
    let mut expanded_ids: Vec<String> = Vec::new();
    let mut expanded_from: BTreeMap<String, Vec<String>> = BTreeMap::new();
    for cid in capability_ids {
        // Spec Kit 006 (T027): if a concrete SSOT capabilities/<cid>.yaml exists, keep `cid` directly
        // without synthesizing phantom `{cid}.{op}` IDs that fail Gate 1 lookup.
        let ssot_yaml = pack_dir
            .join("capabilities")
            .join(format!("{}.yaml", crate::map_db::mutate::sanitize_domain_filename(cid)));
        if ssot_yaml.is_file() {
            expanded_ids.push(cid.clone());
            continue;
        }
        if let Ok(feat_key) = crate::recognition::resolve_feature_key_for_map_node(&db, cid) {
            if let Ok(mut stmt) = db.conn().prepare(
                "SELECT op_key FROM feature_operations WHERE feature_key = ?1 AND relation = 'owned' AND light_state IN ('lit','released') ORDER BY op_key",
            ) {
                let ops: Vec<String> = stmt
                    .query_map(rusqlite::params![feat_key], |r| r.get::<_, String>(0))
                    .ok()
                    .map(|rows| rows.flatten().collect())
                    .unwrap_or_default();
                let mut mapped = Vec::new();
                for op_key in ops {
                    let cap_id = format!("{cid}.{}", slugify_op_key(&op_key));
                    mapped.push(cap_id.clone());
                    expanded_ids.push(cap_id);
                }
                expanded_from.insert(cid.clone(), mapped);
                continue;
            }
        }
        expanded_ids.push(cid.clone());
    }
    (expanded_ids, expanded_from)
}

pub fn release_preview_closure_core(
    pack_dir: &Path,
    capability_ids: &[String],
) -> Result<ReleaseClosurePreview, String> {
    let assets = load_pack_assets(pack_dir)?;
    let (expanded_ids, expanded_from) = expand_feature_ids_to_lit_operations(pack_dir, capability_ids);
    let mut preview = compute_closure(&assets, &expanded_ids);
    preview.expanded_from = expanded_from;

    // Spec 008: enrich closure from `capability_operations` + `cold_catalog_ops` 3-state ownership
    // (`primary_owner`, `shared_ref`, `external_dep`) and compute `peer_dependencies` for Domain Module Packs.
    if let Ok(db) = crate::map_db::MapDb::open_for_pack(pack_dir) {
        let mut conn_set: BTreeSet<String> = preview.included_connectors.iter().cloned().collect();
        let mut peer_set: BTreeSet<String> = BTreeSet::new();
        let mut owned_modules: BTreeSet<String> = BTreeSet::new();

        for cid in &preview.included_capabilities {
            if let Ok(mut stmt) = db.conn().prepare(
                "SELECT o.connector_id, COALESCE(c.ownership, 'primary_owner'), COALESCE(c.target_module_id, '')
                 FROM capability_operations co
                 JOIN operations o ON o.op_id = co.op_id
                 LEFT JOIN cold_catalog_ops c ON c.op_id = co.op_id
                 WHERE co.capability_id = ?1",
            ) {
                if let Ok(rows) = stmt.query_map(rusqlite::params![cid], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        r.get::<_, String>(2)?,
                    ))
                }) {
                    for (conn_id, ownership, target_mod) in rows.flatten() {
                        if !conn_id.trim().is_empty() {
                            conn_set.insert(conn_id);
                        }
                        if ownership == "primary_owner" && !target_mod.is_empty() {
                            owned_modules.insert(target_mod);
                        } else if matches!(ownership.as_str(), "shared_ref" | "external_dep")
                            && !target_mod.is_empty()
                        {
                            peer_set.insert(target_mod);
                        }
                    }
                }
            }
        }
        for own in &owned_modules {
            peer_set.remove(own);
        }
        preview.included_connectors = conn_set.into_iter().collect();
        preview.peer_dependencies = peer_set.into_iter().collect();
    }

    Ok(preview)
}

pub(crate) fn strip_dangling_edges_from_capability(
    cap: &serde_json::Value,
    included_set: &HashSet<&str>,
) -> serde_json::Value {
    let mut cloned = cap.clone();
    if let Some(obj) = cloned.as_object_mut() {
        if let Some(edges) = obj.get("handoff_edges").and_then(|v| v.as_array()) {
            let kept: Vec<serde_json::Value> = edges
                .iter()
                .filter(|e| {
                    e.get("target")
                        .and_then(|v| v.as_str())
                        .map(|t| t.contains("::") || included_set.contains(t))
                        .unwrap_or(false)
                })
                .cloned()
                .collect();
            if kept.is_empty() {
                obj.remove("handoff_edges");
            } else {
                obj.insert("handoff_edges".to_string(), serde_json::Value::Array(kept));
            }
        }
    }
    cloned
}
