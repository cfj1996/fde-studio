use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

use crate::map_db::{now_rfc3339, MapDb};

use super::meta::{
    ensure_studio_pack_gitignore, read_workspace_meta, tenant_dir, validate_namespace,
    validate_safe_target_dir, validate_tenant_id, write_workspace_meta,
};
use super::overrides::rebuild_hot_db_from_git_assets;
use super::releases::read_releases_json;
use super::types::{
    ProjectCardSummary, ViewportState, WorkspaceCreateProjectResponse,
    WorkspaceListProjectsResponse, WorkspaceMetadata, WorkspaceOpenProjectResponse,
    WorkspaceRemoveProjectResponse, WorkspaceRenameProjectResponse,
};

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
struct TenantProjectsRegistry {
    projects: Vec<ProjectCardSummary>,
}

fn tenant_projects_file(base_home: &Path, tenant_id: &str) -> Result<PathBuf, String> {
    Ok(tenant_dir(base_home, tenant_id)?.join("projects.json"))
}

fn load_tenant_registry(
    base_home: &Path,
    tenant_id: &str,
) -> Result<TenantProjectsRegistry, String> {
    let file = tenant_projects_file(base_home, tenant_id)?;
    if !file.is_file() {
        return Ok(TenantProjectsRegistry::default());
    }
    let raw = fs::read_to_string(&file)
        .map_err(|e| format!("read tenant projects registry '{}': {e}", file.display()))?;
    serde_json::from_str::<TenantProjectsRegistry>(&raw)
        .map_err(|e| format!("parse tenant projects registry '{}': {e}", file.display()))
}

fn save_tenant_registry(
    base_home: &Path,
    tenant_id: &str,
    reg: &TenantProjectsRegistry,
) -> Result<(), String> {
    let file = tenant_projects_file(base_home, tenant_id)?;
    if let Some(parent) = file.parent() {
        fs::create_dir_all(parent)
            .map_err(|e| format!("create tenant dir '{}': {e}", parent.display()))?;
    }
    let json = serde_json::to_string_pretty(reg)
        .map_err(|e| format!("serialize tenant projects registry: {e}"))?;
    fs::write(&file, format!("{json}\n"))
        .map_err(|e| format!("write tenant projects registry '{}': {e}", file.display()))?;
    Ok(())
}

fn derive_project_id(namespace: &str, pack_dir: &Path) -> String {
    let hash = hex::encode(Sha256::digest(pack_dir.to_string_lossy().as_bytes()));
    format!("proj_{}_{}", namespace, &hash[..8])
}

pub fn refresh_project_summary_stats(mut card: ProjectCardSummary) -> ProjectCardSummary {
    let dir = Path::new(&card.pack_dir);
    if MapDb::db_path_for_pack(dir).is_file() {
        if let Ok(db) = MapDb::open_for_pack(dir) {
            if let Ok(stats) = db.compute_stats() {
                card.lit_count = stats.lit_count;
                card.total_count = stats.total_count;
                card.pending_proposal_count = stats.pending_proposals;
            }
            if let Ok(src_cnt) = db
                .conn()
                .query_row::<i64, _, _>("SELECT COUNT(*) FROM sources", [], |r| r.get(0))
            {
                card.source_count = src_cnt.max(0) as usize;
            }
        }
    }
    if let Ok(rels) = read_releases_json(dir) {
        card.latest_release_version = rels.first().map(|r| r.version.clone());
    }
    card
}

pub fn workspace_list_projects_core(
    base_home: &Path,
    tenant_id: &str,
) -> Result<WorkspaceListProjectsResponse, String> {
    let reg = load_tenant_registry(base_home, tenant_id)?;
    let mut projects: Vec<ProjectCardSummary> = reg
        .projects
        .into_iter()
        .map(refresh_project_summary_stats)
        .collect();
    projects.sort_by(|a, b| b.updated_at.cmp(&a.updated_at));
    Ok(WorkspaceListProjectsResponse { projects })
}

pub fn register_or_update_project_in_tenant(
    base_home: &Path,
    tenant_id: &str,
    summary: ProjectCardSummary,
) -> Result<ProjectCardSummary, String> {
    let mut reg = load_tenant_registry(base_home, tenant_id)?;
    let refreshed = refresh_project_summary_stats(summary);
    if let Some(existing) = reg
        .projects
        .iter_mut()
        .find(|p| p.project_id == refreshed.project_id || p.pack_dir == refreshed.pack_dir)
    {
        *existing = refreshed.clone();
    } else {
        reg.projects.push(refreshed.clone());
    }
    save_tenant_registry(base_home, tenant_id, &reg)?;
    Ok(refreshed)
}

pub fn workspace_create_project_core(
    base_home: &Path,
    tenant_id: &str,
    name: &str,
    namespace: &str,
    pack_dir: &str,
    template_id: Option<&str>,
    description: Option<&str>,
) -> Result<WorkspaceCreateProjectResponse, String> {
    let tid = validate_tenant_id(tenant_id)?;
    let ns = validate_namespace(namespace)?;
    let trimmed_name = name.trim();
    if trimmed_name.is_empty() {
        return Err("Project name must not be empty".to_string());
    }
    let dir = validate_safe_target_dir(pack_dir)?;
    fs::create_dir_all(&dir)
        .map_err(|e| format!("create project dir '{}': {e}", dir.display()))?;

    if !dir.join(".git").exists() {
        let _ = Command::new("git").args(["init"]).current_dir(&dir).output();
    }
    ensure_studio_pack_gitignore(&dir)?;

    for sub in ["capabilities", "knowledge", "surfaces", "connectors"] {
        fs::create_dir_all(dir.join(sub))
            .map_err(|e| format!("create subdir '{sub}': {e}"))?;
    }

    let now = now_rfc3339();
    let project_id = derive_project_id(&ns, &dir);
    let desc_str = description
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());

    let pack_yaml = format!(
        "manifest:\n  id: {ns}-pack\n  name: \"{}\"\n  namespace: {ns}\n  version: 0.0.0-draft\n{}capabilities: {{}}\n",
        trimmed_name.replace('"', "\\\""),
        desc_str
            .as_deref()
            .map(|d| format!("  description: \"{}\"\n", d.replace('"', "\\\"")))
            .unwrap_or_default()
    );
    fs::write(dir.join("pack.yaml"), pack_yaml)
        .map_err(|e| format!("write pack.yaml: {e}"))?;

    if let Some(tpl) = template_id
        .map(str::trim)
        .filter(|s| !s.is_empty() && *s != "blank")
    {
        let starter_conn = format!(
            "id: {ns}-api\nenv: dev\nbase_url: http://localhost:8080\nauth_mode: service_account\nendpoints:\n  get_detail:\n    method: GET\n    path: /api/v1/{ns}/detail\n    kind: query\n"
        );
        fs::write(
            dir.join("connectors").join(format!("{ns}-api.yaml")),
            starter_conn,
        )
        .map_err(|e| format!("write template connector: {e}"))?;

        let starter_cap = format!(
            "id: {ns}.core.detail\nname: \"{trimmed_name}详情查询 ({tpl})\"\ndomain: core\nrequired_permissions:\n  keys:\n    - {ns}:read\nquery_pipeline:\n  timeout: 5s\n  steps:\n    - id: fetch\n      op: call\n      call: {ns}-api.get_detail\n"
        );
        fs::write(
            dir.join("capabilities").join(format!("{ns}.core.detail.yaml")),
            starter_cap,
        )
        .map_err(|e| format!("write template capability: {e}"))?;
    }

    let meta = WorkspaceMetadata {
        schema_version: 1,
        project_id: project_id.clone(),
        tenant_id: tid.clone(),
        name: trimmed_name.to_string(),
        namespace: ns.clone(),
        description: desc_str.clone(),
        sources: vec![],
        created_at: now.clone(),
        updated_at: now.clone(),
    };
    write_workspace_meta(&dir, &meta)?;
    rebuild_hot_db_from_git_assets(&dir)?;

    let summary = ProjectCardSummary {
        project_id,
        tenant_id: tid.clone(),
        name: trimmed_name.to_string(),
        namespace: ns,
        pack_dir: dir.to_string_lossy().to_string(),
        source_count: 0,
        lit_count: 0,
        total_count: 0,
        pending_proposal_count: 0,
        latest_release_version: None,
        updated_at: now,
        read_only: false,
        description: desc_str,
    };
    let registered = register_or_update_project_in_tenant(base_home, &tid, summary)?;
    Ok(WorkspaceCreateProjectResponse {
        project: registered,
    })
}

pub fn workspace_open_project_core(
    base_home: &Path,
    tenant_id: &str,
    pack_dir: &str,
) -> Result<WorkspaceOpenProjectResponse, String> {
    let tid = validate_tenant_id(tenant_id)?;
    let dir = validate_safe_target_dir(pack_dir)?;
    let pack_yaml_path = dir.join("pack.yaml");
    if !pack_yaml_path.is_file() {
        return Err(format!(
            "Not a valid FDE pack directory (missing pack.yaml): '{}'",
            dir.display()
        ));
    }

    let raw_pack =
        fs::read_to_string(&pack_yaml_path).map_err(|e| format!("read pack.yaml: {e}"))?;
    let parsed: serde_json::Value =
        serde_yaml::from_str(&raw_pack).map_err(|e| format!("parse pack.yaml: {e}"))?;
    let namespace = parsed
        .get("manifest")
        .and_then(|m| m.get("namespace"))
        .and_then(|v| v.as_str())
        .unwrap_or("default")
        .to_string();
    let manifest_name = parsed
        .get("manifest")
        .and_then(|m| m.get("name"))
        .or_else(|| parsed.get("manifest").and_then(|m| m.get("id")))
        .and_then(|v| v.as_str())
        .unwrap_or(&namespace)
        .to_string();

    if !MapDb::db_path_for_pack(&dir).is_file() {
        rebuild_hot_db_from_git_assets(&dir)?;
    } else {
        let _ = MapDb::open_for_pack(&dir)?;
    }

    let now = now_rfc3339();
    let ws_meta = match read_workspace_meta(&dir)? {
        Some(m) => m,
        None => {
            let m = WorkspaceMetadata {
                schema_version: 1,
                project_id: derive_project_id(&namespace, &dir),
                tenant_id: tid.clone(),
                name: manifest_name,
                namespace,
                description: parsed
                    .get("manifest")
                    .and_then(|m| m.get("description"))
                    .and_then(|v| v.as_str())
                    .map(String::from),
                sources: vec![],
                created_at: now.clone(),
                updated_at: now.clone(),
            };
            let _ = write_workspace_meta(&dir, &m);
            m
        }
    };

    let summary = ProjectCardSummary {
        project_id: ws_meta.project_id,
        tenant_id: tid.clone(),
        name: ws_meta.name,
        namespace: ws_meta.namespace,
        pack_dir: dir.to_string_lossy().to_string(),
        source_count: 0,
        lit_count: 0,
        total_count: 0,
        pending_proposal_count: 0,
        latest_release_version: None,
        updated_at: now,
        read_only: false,
        description: ws_meta.description,
    };
    let registered = register_or_update_project_in_tenant(base_home, &tid, summary)?;

    Ok(WorkspaceOpenProjectResponse {
        project: registered,
        viewport: ViewportState {
            x: 0.0,
            y: 0.0,
            zoom: 0.65,
        },
    })
}

pub fn workspace_rename_project_core(
    base_home: &Path,
    tenant_id: &str,
    project_id: &str,
    new_name: &str,
) -> Result<WorkspaceRenameProjectResponse, String> {
    let tid = validate_tenant_id(tenant_id)?;
    let trimmed = new_name.trim();
    if trimmed.is_empty() {
        return Err("New project name must not be empty".to_string());
    }
    let mut reg = load_tenant_registry(base_home, &tid)?;
    let entry = reg
        .projects
        .iter_mut()
        .find(|p| p.project_id == project_id)
        .ok_or_else(|| format!("Project '{project_id}' not found in tenant '{tid}'"))?;

    entry.name = trimmed.to_string();
    entry.updated_at = now_rfc3339();

    let dir = PathBuf::from(&entry.pack_dir);
    if let Ok(Some(mut meta)) = read_workspace_meta(&dir) {
        meta.name = trimmed.to_string();
        meta.updated_at = entry.updated_at.clone();
        write_workspace_meta(&dir, &meta)?;
    }

    let updated = refresh_project_summary_stats(entry.clone());
    *entry = updated.clone();
    save_tenant_registry(base_home, &tid, &reg)?;
    Ok(WorkspaceRenameProjectResponse { project: updated })
}

pub fn workspace_remove_project_core(
    base_home: &Path,
    tenant_id: &str,
    project_id: &str,
) -> Result<WorkspaceRemoveProjectResponse, String> {
    let tid = validate_tenant_id(tenant_id)?;
    let mut reg = load_tenant_registry(base_home, &tid)?;
    let before = reg.projects.len();
    reg.projects.retain(|p| p.project_id != project_id);
    let removed = reg.projects.len() < before;
    save_tenant_registry(base_home, &tid, &reg)?;
    Ok(WorkspaceRemoveProjectResponse {
        removed,
        project_id: project_id.to_string(),
    })
}
