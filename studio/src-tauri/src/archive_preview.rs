use flate2::read::GzDecoder;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs::{self, File};
use std::path::{Component, Path, PathBuf};
use tar::Archive;

use crate::map_db::now_rfc3339;
use crate::workspace_store::{
    default_studio_home, ensure_studio_pack_gitignore, rebuild_hot_db_from_git_assets,
    register_or_update_project_in_tenant, tenant_dir, validate_safe_target_dir, validate_tenant_id,
    write_workspace_meta, ProjectCardSummary, ViewportState, WorkspaceMetadata,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct WorkspaceImportArchiveResponse {
    pub project: ProjectCardSummary,
    pub read_only: bool,
    pub viewport: ViewportState,
}

fn validate_tar_entry_path(rel: &Path) -> Result<PathBuf, String> {
    if rel.is_absolute() {
        return Err(format!(
            "Archive contains forbidden absolute path: '{}'",
            rel.display()
        ));
    }
    let mut clean = PathBuf::new();
    for comp in rel.components() {
        match comp {
            Component::Normal(p) => clean.push(p),
            Component::CurDir => {}
            Component::ParentDir | Component::RootDir | Component::Prefix(_) => {
                return Err(format!(
                    "Archive contains unsafe path traversal entry: '{}'",
                    rel.display()
                ));
            }
        }
    }
    Ok(clean)
}

/// Safely unpacks a `.fdepack.tar.gz` archive into `dest_dir`, blocking tar-slip and symlinks.
pub fn safe_extract_fdepack(archive_path: &Path, dest_dir: &Path) -> Result<Vec<String>, String> {
    if !archive_path.is_file() {
        return Err(format!(
            "Archive file does not exist: '{}'",
            archive_path.display()
        ));
    }
    let file = File::open(archive_path)
        .map_err(|e| format!("open archive '{}': {e}", archive_path.display()))?;
    let gz = GzDecoder::new(file);
    let mut archive = Archive::new(gz);

    fs::create_dir_all(dest_dir)
        .map_err(|e| format!("create extract dir '{}': {e}", dest_dir.display()))?;

    let mut extracted = Vec::new();
    let entries = archive
        .entries()
        .map_err(|e| format!("read tar entries from '{}': {e}", archive_path.display()))?;

    for entry_res in entries {
        let mut entry = entry_res.map_err(|e| format!("corrupt tar entry: {e}"))?;
        let entry_type = entry.header().entry_type();
        if entry_type.is_symlink() || entry_type.is_hard_link() {
            return Err("Archive contains forbidden symlink/hardlink entry".to_string());
        }
        let raw_path = entry
            .path()
            .map_err(|e| format!("read entry path: {e}"))?
            .into_owned();
        let clean_rel = validate_tar_entry_path(&raw_path)?;
        if clean_rel.as_os_str().is_empty() {
            continue;
        }
        let target = dest_dir.join(&clean_rel);
        if entry_type.is_dir() {
            fs::create_dir_all(&target)
                .map_err(|e| format!("create dir '{}': {e}", target.display()))?;
        } else if entry_type.is_file() {
            if let Some(parent) = target.parent() {
                fs::create_dir_all(parent)
                    .map_err(|e| format!("create parent '{}': {e}", parent.display()))?;
            }
            entry
                .unpack(&target)
                .map_err(|e| format!("unpack '{}': {e}", clean_rel.display()))?;
            extracted.push(clean_rel.to_string_lossy().replace('\\', "/"));
        }
    }

    if !dest_dir.join("pack.yaml").is_file() {
        return Err("Invalid .fdepack.tar.gz archive: missing pack.yaml at root".to_string());
    }
    Ok(extracted)
}

/// Core implementation for `workspace_import_archive` (`contracts/tauri-ipc.md §1`).
/// - `mode == "readonly_preview"`: unpacks into tenant-isolated preview dir and sets `read_only = true`
/// - `mode == "fork_new"`: unpacks into `target_dir`, initializes editable workspace & registers in tenant `projects.json`
pub fn workspace_import_archive_core(
    base_home: &Path,
    tenant_id: &str,
    archive_path: &str,
    mode: &str,
    target_dir: Option<&str>,
    new_name: Option<&str>,
) -> Result<WorkspaceImportArchiveResponse, String> {
    let tid = validate_tenant_id(tenant_id)?;
    let arch = Path::new(archive_path);
    let raw_bytes = fs::read(arch)
        .map_err(|e| format!("read archive '{}': {e}", arch.display()))?;
    let archive_hash = hex::encode(Sha256::digest(&raw_bytes));

    let read_only = match mode.trim() {
        "readonly_preview" => true,
        "fork_new" => false,
        other => {
            return Err(format!(
                "Invalid import mode '{other}': expected 'readonly_preview' or 'fork_new'"
            ))
        }
    };

    let dest_dir = if read_only {
        let preview_root = tenant_dir(base_home, &tid)?.join("previews");
        let dir = preview_root.join(format!("preview-{}", &archive_hash[..12]));
        let _ = fs::remove_dir_all(&dir);
        dir
    } else {
        let target = target_dir
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .ok_or_else(|| "fork_new mode requires targetDir".to_string())?;
        validate_safe_target_dir(target)?
    };

    safe_extract_fdepack(arch, &dest_dir)?;

    let pack_raw = fs::read_to_string(dest_dir.join("pack.yaml"))
        .map_err(|e| format!("read unpacked pack.yaml: {e}"))?;
    let parsed: serde_json::Value = serde_yaml::from_str(&pack_raw)
        .map_err(|e| format!("parse unpacked pack.yaml: {e}"))?;
    let namespace = parsed
        .get("manifest")
        .and_then(|m| m.get("namespace"))
        .and_then(|v| v.as_str())
        .unwrap_or("imported")
        .to_string();
    let version = parsed
        .get("manifest")
        .and_then(|m| m.get("version"))
        .and_then(|v| v.as_str())
        .map(String::from);
    let display_name = new_name
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(String::from)
        .or_else(|| {
            parsed
                .get("manifest")
                .and_then(|m| m.get("name"))
                .or_else(|| parsed.get("manifest").and_then(|m| m.get("id")))
                .and_then(|v| v.as_str())
                .map(String::from)
        })
        .unwrap_or_else(|| format!("{namespace} (Imported)"));

    if !read_only {
        ensure_studio_pack_gitignore(&dest_dir)?;
    }

    let now = now_rfc3339();
    let project_id = format!(
        "proj_{}_{}",
        namespace,
        &archive_hash[..8]
    );
    let meta = WorkspaceMetadata {
        schema_version: 1,
        project_id: project_id.clone(),
        tenant_id: tid.clone(),
        name: display_name.clone(),
        namespace: namespace.clone(),
        description: parsed
            .get("manifest")
            .and_then(|m| m.get("description"))
            .and_then(|v| v.as_str())
            .map(String::from),
        sources: vec![],
        created_at: now.clone(),
        updated_at: now.clone(),
    };
    write_workspace_meta(&dest_dir, &meta)?;
    rebuild_hot_db_from_git_assets(&dest_dir)?;

    let mut summary = ProjectCardSummary {
        project_id,
        tenant_id: tid.clone(),
        name: display_name,
        namespace,
        pack_dir: dest_dir.to_string_lossy().to_string(),
        source_count: 0,
        lit_count: 0,
        total_count: 0,
        pending_proposal_count: 0,
        latest_release_version: version,
        updated_at: now,
        read_only,
        description: meta.description,
    };

    if !read_only {
        summary = register_or_update_project_in_tenant(base_home, &tid, summary)?;
    } else {
        summary = crate::workspace_store::refresh_project_summary_stats(summary);
    }

    Ok(WorkspaceImportArchiveResponse {
        project: summary,
        read_only,
        viewport: ViewportState {
            x: 40.0,
            y: 40.0,
            zoom: 0.85,
        },
    })
}

/// Tauri command: imports `.fdepack.tar.gz` as readonly preview or forked new editable project (`contracts/tauri-ipc.md §1`).
#[tauri::command]
pub fn workspace_import_archive(
    tenant_id: String,
    archive_path: String,
    mode: String,
    target_dir: Option<String>,
    new_name: Option<String>,
) -> Result<WorkspaceImportArchiveResponse, String> {
    workspace_import_archive_core(
        &default_studio_home(),
        &tenant_id,
        &archive_path,
        &mode,
        target_dir.as_deref(),
        new_name.as_deref(),
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    use flate2::{write::GzEncoder, Compression};
    use std::io::Write;
    use std::time::{SystemTime, UNIX_EPOCH};
    use tar::Builder;

    fn temp_dir(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "fde-archive-{name}-{}-{}",
            std::process::id(),
            SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .unwrap()
                .as_nanos()
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn build_sample_archive(out_file: &Path) {
        let f = File::create(out_file).unwrap();
        let gz = GzEncoder::new(f, Compression::default());
        let mut tar = Builder::new(gz);

        let pack_yaml = b"manifest:\n  id: mall-pack\n  name: Mall Pack\n  namespace: mall\n  version: 1.0.0\ncapabilities: {}\n";
        let mut h1 = tar::Header::new_gnu();
        h1.set_size(pack_yaml.len() as u64);
        h1.set_mode(0o644);
        h1.set_cksum();
        tar.append_data(&mut h1, "pack.yaml", &pack_yaml[..]).unwrap();

        let cap_yaml = b"id: mall.orders.detail\nname: Order Detail\ndomain: orders\nrequired_permissions:\n  keys:\n    - order:read\n";
        let mut h2 = tar::Header::new_gnu();
        h2.set_size(cap_yaml.len() as u64);
        h2.set_mode(0o644);
        h2.set_cksum();
        tar.append_data(&mut h2, "capabilities/mall.orders.detail.yaml", &cap_yaml[..])
            .unwrap();

        let mut gz = tar.into_inner().unwrap();
        gz.flush().unwrap();
        gz.finish().unwrap();
    }

    #[test]
    fn imports_archive_in_readonly_preview_and_fork_new_modes() {
        let home = temp_dir("home");
        let work = temp_dir("work");
        let arch = work.join("mall-v1.0.0.fdepack.tar.gz");
        build_sample_archive(&arch);

        // 1. Readonly preview mode isolates into tenant preview dir and does not add to editable project registry
        let preview = workspace_import_archive_core(
            &home,
            "tenant_x",
            arch.to_str().unwrap(),
            "readonly_preview",
            None,
            None,
        )
        .unwrap();
        assert!(preview.read_only);
        assert!(preview.project.read_only);
        assert!((preview.viewport.zoom - 0.85).abs() < 0.001);
        assert!(preview
            .project
            .pack_dir
            .replace('\\', "/")
            .contains("tenants/tenant_x/previews"));
        assert_eq!(preview.project.total_count, 1);

        // 2. Fork new mode creates editable project registered in tenant_x
        let fork_dir = work.join("forked-mall");
        let forked = workspace_import_archive_core(
            &home,
            "tenant_x",
            arch.to_str().unwrap(),
            "fork_new",
            Some(fork_dir.to_str().unwrap()),
            Some("商城二开版"),
        )
        .unwrap();
        assert!(!forked.read_only);
        assert_eq!(forked.project.name, "商城二开版");
        assert!(fork_dir.join(".gitignore").is_file());
        assert!(fork_dir.join(".fde/index.sqlite").is_file());

        let list = crate::workspace_store::workspace_list_projects_core(&home, "tenant_x").unwrap();
        assert_eq!(list.projects.len(), 1);
        assert_eq!(list.projects[0].name, "商城二开版");

        let _ = fs::remove_dir_all(&home);
        let _ = fs::remove_dir_all(&work);
    }
}
