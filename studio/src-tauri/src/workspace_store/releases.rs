use std::fs;
use std::path::Path;
use std::process::Command;

use crate::archive_preview::workspace_import_archive_core;

use super::types::{
    DraftCommitRecord, ReleaseCheckoutForkResponse, ReleaseHistoryResponse, ReleaseRecord,
};

pub fn read_releases_json(pack_dir: &Path) -> Result<Vec<ReleaseRecord>, String> {
    let p = pack_dir.join(".fde").join("releases.json");
    if !p.is_file() {
        return Ok(vec![]);
    }
    let raw = fs::read_to_string(&p)
        .map_err(|e| format!("read releases.json '{}': {e}", p.display()))?;
    serde_json::from_str::<Vec<ReleaseRecord>>(&raw)
        .map_err(|e| format!("parse releases.json '{}': {e}", p.display()))
}

pub fn append_release_record(
    pack_dir: &Path,
    record: ReleaseRecord,
) -> Result<Vec<ReleaseRecord>, String> {
    let dir = pack_dir.join(".fde");
    fs::create_dir_all(&dir)
        .map_err(|e| format!("create .fde dir '{}': {e}", dir.display()))?;
    let mut list = read_releases_json(pack_dir)?;
    list.retain(|r| r.version != record.version);
    list.insert(0, record);
    let json = serde_json::to_string_pretty(&list)
        .map_err(|e| format!("serialize releases.json: {e}"))?;
    fs::write(dir.join("releases.json"), format!("{json}\n"))
        .map_err(|e| format!("write releases.json: {e}"))?;
    Ok(list)
}

pub fn release_list_history_core(pack_dir: &Path) -> Result<ReleaseHistoryResponse, String> {
    let releases = read_releases_json(pack_dir)?;
    let mut drafts = Vec::new();

    if let Ok(output) = Command::new("git")
        .arg("-C")
        .arg(pack_dir)
        .args([
            "log",
            "-n",
            "30",
            "--name-only",
            "--format=__COMMIT__%H%x1f%h%x1f%s%x1f%an%x1f%cI",
        ])
        .output()
    {
        if output.status.success() {
            let stdout = String::from_utf8_lossy(&output.stdout);
            let mut current: Option<DraftCommitRecord> = None;
            for line in stdout.lines() {
                if let Some(rest) = line.strip_prefix("__COMMIT__") {
                    if let Some(rec) = current.take() {
                        drafts.push(rec);
                    }
                    let parts: Vec<&str> = rest.split('\x1f').collect();
                    if parts.len() == 5 {
                        current = Some(DraftCommitRecord {
                            snapshot_id: format!("snap_{}", parts[1]),
                            commit_hash: parts[0].to_string(),
                            short_hash: parts[1].to_string(),
                            message: parts[2].to_string(),
                            author: parts[3].to_string(),
                            created_at: parts[4].to_string(),
                            changed_files: vec![],
                        });
                    }
                } else {
                    let trimmed = line.trim();
                    if !trimmed.is_empty() {
                        if let Some(ref mut rec) = current {
                            rec.changed_files.push(trimmed.to_string());
                        }
                    }
                }
            }
            if let Some(rec) = current.take() {
                drafts.push(rec);
            }
        }
    }

    Ok(ReleaseHistoryResponse { releases, drafts })
}

pub fn release_checkout_fork_core(
    base_home: &Path,
    tenant_id: &str,
    pack_dir: &Path,
    version: &str,
    mode: &str,
    target_dir: Option<&str>,
    new_name: Option<&str>,
) -> Result<ReleaseCheckoutForkResponse, String> {
    let releases = read_releases_json(pack_dir)?;
    let rel = releases
        .into_iter()
        .find(|r| r.version == version)
        .ok_or_else(|| format!("Release version '{version}' not found in .fde/releases.json"))?;

    if let Some(ref archive_path) = rel.archive_path {
        if Path::new(archive_path).is_file() {
            let imported = workspace_import_archive_core(
                base_home,
                tenant_id,
                archive_path,
                mode,
                target_dir,
                new_name,
            )?;
            return Ok(ReleaseCheckoutForkResponse {
                project: imported.project,
                read_only: imported.read_only,
                viewport: imported.viewport,
            });
        }
    }

    Err(format!(
        "Release archive for version '{version}' is not available locally on disk"
    ))
}
