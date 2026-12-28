use flate2::{write::GzEncoder, Compression};
use rusqlite::params;
use sha2::{Digest, Sha256};
use std::collections::HashSet;
use std::fs::{self, File};
use std::io::Write;
use std::path::{Path, PathBuf};
use tar::Builder;

use crate::hub_client::submit_pack_bundle_core;
use crate::map_db::{now_rfc3339, sanitize_domain_filename, MapDb};
use crate::workspace_store::{append_release_record, ReleaseRecord};

use super::closure::{compute_closure, load_pack_assets, strip_dangling_edges_from_capability};
use super::gates::evaluate_five_hard_gates;
use super::types::{PackageReport, ReleasePackageResponse};

fn add_bytes_to_tar<W: Write>(
    tar: &mut Builder<W>,
    rel_path: &str,
    data: &[u8],
) -> Result<(), String> {
    let mut header = tar::Header::new_gnu();
    header.set_size(data.len() as u64);
    header.set_mode(0o644);
    header.set_cksum();
    tar.append_data(&mut header, rel_path, data)
        .map_err(|e| format!("append '{rel_path}' to tar: {e}"))
}

#[allow(clippy::too_many_arguments)]
pub fn release_package_and_record_core(
    pack_dir: &Path,
    version: &str,
    capability_ids: &[String],
    release_notes: &str,
    out_path: &str,
    submit_to_hub: bool,
    hub_url: Option<&str>,
    hub_token: Option<&str>,
) -> Result<ReleasePackageResponse, String> {
    let assets = load_pack_assets(pack_dir)?;
    let closure = compute_closure(&assets, capability_ids);
    let db = MapDb::open_for_pack(pack_dir)?;

    let gate_res = evaluate_five_hard_gates(pack_dir, version, &assets, &closure, &db)?;
    if !gate_res.errors.is_empty() {
        return Ok(ReleasePackageResponse {
            release: None,
            package_report: PackageReport {
                ok: false,
                archive_path: None,
                sha256: None,
                files_count: 0,
                checks: gate_res.checks,
                errors: gate_res.errors,
            },
            hub_submission: None,
        });
    }

    let normalized_version = gate_res
        .normalized_version
        .ok_or_else(|| format!("Invalid release SemVer '{version}'"))?;
    let included_cap_set: HashSet<&str> = closure
        .included_capabilities
        .iter()
        .map(String::as_str)
        .collect();

    let mut pruned_pack = assets.pack_yaml.clone();
    if let Some(obj) = pruned_pack.as_object_mut() {
        if let Some(manifest) = obj.get_mut("manifest").and_then(|v| v.as_object_mut()) {
            manifest.insert(
                "version".to_string(),
                serde_json::Value::String(normalized_version.clone()),
            );
        }
        let mut pruned_caps_map = serde_json::Map::new();
        for cid in &closure.included_capabilities {
            if let Some(cap) = assets.capabilities.get(cid) {
                pruned_caps_map.insert(
                    cid.clone(),
                    strip_dangling_edges_from_capability(cap, &included_cap_set),
                );
            }
        }
        obj.insert(
            "capabilities".to_string(),
            serde_json::Value::Object(pruned_caps_map),
        );

        let mut pruned_conns = serde_json::Map::new();
        for conn_id in &closure.included_connectors {
            if let Some(conn) = assets.connectors.get(conn_id) {
                pruned_conns.insert(conn_id.clone(), conn.clone());
            }
        }
        if !pruned_conns.is_empty() {
            obj.insert(
                "connectors".to_string(),
                serde_json::Value::Object(pruned_conns),
            );
        } else {
            obj.remove("connectors");
        }

        let mut pruned_surfs = serde_json::Map::new();
        for sid in &closure.included_surfaces {
            if let Some(s) = assets.surfaces.get(sid) {
                pruned_surfs.insert(sid.clone(), s.clone());
            }
        }
        if !pruned_surfs.is_empty() {
            obj.insert(
                "surfaces".to_string(),
                serde_json::Value::Object(pruned_surfs),
            );
        } else {
            obj.remove("surfaces");
        }

        if !closure.included_global_kb_refs.is_empty() {
            obj.insert(
                "global_kb_refs".to_string(),
                serde_json::to_value(&closure.included_global_kb_refs).unwrap_or_default(),
            );
        } else {
            obj.remove("global_kb_refs");
        }
    }

    let out_file_path = PathBuf::from(out_path);
    if let Some(parent) = out_file_path.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("create archive output dir '{}': {e}", parent.display()))?;
    }

    let mut files_count = 0usize;
    {
        let file = File::create(&out_file_path)
            .map_err(|e| format!("create archive '{}': {e}", out_file_path.display()))?;
        let gz = GzEncoder::new(file, Compression::default());
        let mut tar = Builder::new(gz);

        let pack_yaml_bytes = serde_yaml::to_string(&pruned_pack)
            .map_err(|e| format!("serialize pruned pack.yaml: {e}"))?
            .into_bytes();
        add_bytes_to_tar(&mut tar, "pack.yaml", &pack_yaml_bytes)?;
        files_count += 1;

        for cid in &closure.included_capabilities {
            if let Some(cap) = assets.capabilities.get(cid) {
                let clean_cap = strip_dangling_edges_from_capability(cap, &included_cap_set);
                let bytes = serde_yaml::to_string(&clean_cap)
                    .map_err(|e| format!("serialize capability '{cid}': {e}"))?
                    .into_bytes();
                let rel = format!("capabilities/{}.yaml", sanitize_domain_filename(cid));
                add_bytes_to_tar(&mut tar, &rel, &bytes)?;
                files_count += 1;
            }
        }

        for conn_id in &closure.included_connectors {
            if let Some(conn) = assets.connectors.get(conn_id) {
                let bytes = serde_yaml::to_string(conn)
                    .map_err(|e| format!("serialize connector '{conn_id}': {e}"))?
                    .into_bytes();
                let rel = format!("connectors/{}.yaml", sanitize_domain_filename(conn_id));
                add_bytes_to_tar(&mut tar, &rel, &bytes)?;
                files_count += 1;
            }
        }

        for sid in &closure.included_surfaces {
            if let Some(surf) = assets.surfaces.get(sid) {
                let bytes = serde_yaml::to_string(surf)
                    .map_err(|e| format!("serialize surface '{sid}': {e}"))?
                    .into_bytes();
                let rel = format!("surfaces/{}.yaml", sanitize_domain_filename(sid));
                add_bytes_to_tar(&mut tar, &rel, &bytes)?;
                files_count += 1;
            }
        }

        for doc_id in &closure.included_pack_docs {
            if let Some(path) = assets.pack_doc_files.get(doc_id) {
                let bytes = fs::read(path)
                    .map_err(|e| format!("read pack doc '{}': {e}", path.display()))?;
                let fname = path
                    .file_name()
                    .and_then(|n| n.to_str())
                    .unwrap_or("doc.md");
                add_bytes_to_tar(&mut tar, &format!("knowledge/{fname}"), &bytes)?;
                files_count += 1;
            }
        }

        let lock_path = pack_dir.join("pack-deps.lock.yaml");
        if lock_path.is_file() {
            let bytes =
                fs::read(&lock_path).map_err(|e| format!("read pack-deps.lock.yaml: {e}"))?;
            add_bytes_to_tar(&mut tar, "pack-deps.lock.yaml", &bytes)?;
            files_count += 1;
        }

        for (rel, bytes) in &gate_res.widget_bundles_to_pack {
            add_bytes_to_tar(&mut tar, rel, bytes)?;
            files_count += 1;
        }

        let mut gz = tar
            .into_inner()
            .map_err(|e| format!("finalize tar archive: {e}"))?;
        gz.flush()
            .map_err(|e| format!("flush gzip archive: {e}"))?;
        gz.finish()
            .map_err(|e| format!("finish gzip archive: {e}"))?;
    }

    let archive_bytes = fs::read(&out_file_path)
        .map_err(|e| format!("read generated archive '{}': {e}", out_file_path.display()))?;
    let archive_sha256 = hex::encode(Sha256::digest(&archive_bytes));

    let sources_digest = {
        let mut stmt = db
            .conn()
            .prepare("SELECT source_id, digest FROM sources ORDER BY source_id ASC")
            .map_err(|e| format!("query sources digest: {e}"))?;
        let pairs: Vec<String> = stmt
            .query_map([], |r| {
                Ok(format!("{}:{}", r.get::<_, String>(0)?, r.get::<_, String>(1)?))
            })
            .map_err(|e| format!("map sources digest: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("collect sources digest: {e}"))?;
        hex::encode(Sha256::digest(pairs.join("\n").as_bytes()))
    };

    let now = now_rfc3339();
    for cid in &closure.included_capabilities {
        db.conn()
            .execute(
                "UPDATE map_nodes SET light_state = 'released', last_released_version = ?1, updated_at = ?2 WHERE node_id = ?3",
                params![normalized_version, now, cid],
            )
            .map_err(|e| format!("mark node '{cid}' released: {e}"))?;
    }
    db.recompute_parent_aggregates(None)?;

    let mut hub_submission = None;
    if submit_to_hub {
        if let (Some(url), Some(tok)) = (hub_url, hub_token) {
            let pack_id = assets
                .pack_yaml
                .get("manifest")
                .and_then(|m| m.get("id"))
                .and_then(|v| v.as_str())
                .unwrap_or("pack");
            let sub = submit_pack_bundle_core(
                url,
                tok,
                &out_file_path,
                pack_id,
                release_notes,
                None,
            )?;
            hub_submission = Some(sub);
        }
    }

    let release_rec = ReleaseRecord {
        version: normalized_version,
        released_at: now,
        release_notes: release_notes.to_string(),
        capability_ids: closure.included_capabilities,
        sources_digest,
        archive_sha256: archive_sha256.clone(),
        archive_path: Some(out_file_path.to_string_lossy().to_string()),
        global_kb_refs: closure.included_global_kb_refs,
        hub_submission_id: hub_submission.as_ref().map(|s| s.id.clone()),
        hub_status: hub_submission.as_ref().map(|s| s.status.clone()),
        hub_review_url: hub_submission.as_ref().map(|s| s.review_url.clone()),
    };
    append_release_record(pack_dir, release_rec.clone())?;

    Ok(ReleasePackageResponse {
        release: Some(release_rec),
        package_report: PackageReport {
            ok: true,
            archive_path: Some(out_file_path.to_string_lossy().to_string()),
            sha256: Some(archive_sha256),
            files_count,
            checks: gate_res.checks,
            errors: vec![],
        },
        hub_submission,
    })
}
