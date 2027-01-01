use regex::Regex;
use serde_yaml::Value as YamlValue;
use std::fs;
use std::path::Path;

use crate::bizpack_studio::secret_vault::{unix_timestamp_string, LocalSecretVault};
use crate::bizpack_studio::types::{
    BizObjectDraft, BizOperationDraft, BizPackManifest, BizPackProjectSummary,
    BizPackWorkspaceSnapshot, ConflictRecord, ScopeItem, BIZPACK_API_VERSION,
};
use crate::bizpack_studio::yaml_codec::{
    list_yaml_files, load_evidence_and_conflicts, load_objects, load_operations, load_requests,
    or_default, parse_conflict_doc, parse_multi_yaml, parse_scopes, scope_to_yaml,
    serialize_object_yaml, serialize_operation_yaml, ymap_of, ystr, yvec,
};

const LAYER_DIRS: &[&str] = &[
    "apis",
    "fns",
    "flows",
    "objects",
    "operations",
    "ui",
    "evidence",
    "tests",
];

const STARTER_MAIN_API: &str = r#"/// Primary service connector (never place environment URLs or secrets here)
connector main_api {
  protocol: http
}

/// Starter item record
type Item {
  id: string
  name: string
}

/// List items from primary service
endpoint main.items.list {
  connector: main_api
  effect: read
  method: GET
  path: "/items"
  input {
    keyword?: string
  }
  output: list<Item>
}
"#;

const STARTER_COMMON_FN: &str = r#"/// Normalize display label by trimming surrounding whitespace
fn format_label(name: string) -> string = trim(name)
"#;

const STARTER_MAIN_FLOW: &str = r#"import main from "api/main"
import common from "fn/common"

/// Starter read-only flow
flow main {
  inputs {
    keyword?: string
  }

  fetch items = main.items.list {
    with {
      keyword: input.keyword
    }
  }

  output items {
    derive {
      label: format_label(name)
    }
  }
}
"#;

pub fn assert_no_env_or_secrets_in_content(label: &str, content: &str) -> Result<(), String> {
    let rules: &[(&str, &str)] = &[
        (r"(?im)^\s*['\x22]?(baseUrl|base_url)['\x22]?\s*:", "environment baseUrl/base_url"),
        (r"(?i)\bbearer\s+[A-Za-z0-9._\-+/=]{6,}", "Bearer token"),
        (r"(?im)^\s*['\x22]?x-c3-token['\x22]?\s*:\s*['\x22]?\S+", "x-c3-token credential header"),
        (r"(?i)\b(access_token|refresh_token|client_secret|api_key)\b\s*[:=]", "raw secret/token field"),
        (r"(?im)^\s*['\x22]?authorization['\x22]?\s*:\s*['\x22]?\S+", "Authorization header"),
        (r"-----BEGIN [A-Z ]*PRIVATE KEY-----", "private key material"),
        (r"\b(sk-[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{12,}|fde_dev_[A-Za-z0-9_\-]{8,})\b", "raw API/dev token"),
    ];
    for (pat, desc) in rules {
        if Regex::new(pat).map_err(|e| e.to_string())?.is_match(content) {
            return Err(format!("Security redline violation in '{label}': forbidden {desc} in pack_dir"));
        }
    }
    Ok(())
}

pub fn assert_no_env_or_secrets_in_pack_dir(pack_dir: &Path) -> Result<(), String> {
    if !pack_dir.is_dir() {
        return Err(format!("Pack directory does not exist: '{}'", pack_dir.display()));
    }
    scan_dir_for_secrets(pack_dir, pack_dir)
}

fn scan_dir_for_secrets(root: &Path, current: &Path) -> Result<(), String> {
    for entry in fs::read_dir(current).map_err(|e| e.to_string())? {
        let path = entry.map_err(|e| e.to_string())?.path();
        let name = path.file_name().and_then(|n| n.to_str()).unwrap_or("");
        if path.is_dir() {
            if name != ".git" && name != "node_modules" { scan_dir_for_secrets(root, &path)?; }
        } else if path.is_file() {
            let rel = path.strip_prefix(root).unwrap_or(&path).to_string_lossy().to_string();
            if name.eq_ignore_ascii_case(".fde-local.json") {
                let lower = fs::read_to_string(&path).unwrap_or_default().to_ascii_lowercase();
                if lower.contains("token") || lower.contains("secret") || lower.contains("bearer") {
                    return Err(format!("Security redline violation: plaintext token/secret in '{rel}'"));
                }
            } else if let Ok(text) = fs::read_to_string(&path) {
                assert_no_env_or_secrets_in_content(&rel, &text)?;
            }
        }
    }
    Ok(())
}

pub fn create_bizpack_project(name: &str, pack_dir: &Path) -> Result<BizPackProjectSummary, String> {
    let title = name.trim();
    if title.is_empty() || pack_dir.as_os_str().is_empty() {
        return Err("Project name and pack_dir are required".into());
    }
    fs::create_dir_all(pack_dir).map_err(|e| format!("Failed to create pack_dir: {e}"))?;
    let mut created_files = Vec::new();
    for dir in LAYER_DIRS {
        fs::create_dir_all(pack_dir.join(dir)).map_err(|e| e.to_string())?;
        created_files.push(format!("{dir}/"));
    }
    let id = slugify_id(title);
    let pack_yaml = format!(
        "apiVersion: {BIZPACK_API_VERSION}\nkind: pack\nid: {id}\nversion: 0.1.0\nsecurity_epoch: 1\ntitle: {}\nflowlang:\n  roots:\n    api: apis\n    fn: fns\n    flow: flows\nincludes: []\nscope: []\nlimits:\n  compose_max_depth: 2\n  foreach_max: 50\n  max_writes_per_confirm: 50\n  query_page_max: 100\n",
        yaml_quote_if_needed(title)
    );
    let starter_files: &[(&str, &str)] = &[
        ("pack.yaml", &pack_yaml),
        ("apis/main.api", STARTER_MAIN_API),
        ("fns/common.fn", STARTER_COMMON_FN),
        ("flows/main.flow", STARTER_MAIN_FLOW),
    ];
    for (rel, content) in starter_files {
        assert_no_env_or_secrets_in_content(rel, content)?;
        fs::write(pack_dir.join(rel), content).map_err(|e| e.to_string())?;
        created_files.push((*rel).into());
    }
    assert_no_env_or_secrets_in_pack_dir(pack_dir)?;
    Ok(BizPackProjectSummary {
        id, name: title.into(), pack_dir: pack_dir.to_string_lossy().into(),
        version: "0.1.0".into(), current_prod_version: String::new(),
        in_scope_count: 0, total_scope_count: 0, unresolved_conflicts: 0, drifted_count: 0,
        updated_at: unix_timestamp_string(), created_files,
    })
}

pub fn load_bizpack_workspace(
    pack_dir: &Path,
    vault: &LocalSecretVault,
) -> Result<BizPackWorkspaceSnapshot, String> {
    let text = fs::read_to_string(pack_dir.join("pack.yaml")).map_err(|e| format!("Failed to read pack.yaml: {e}"))?;
    let root: YamlValue = serde_yaml::from_str(&text).map_err(|e| format!("Invalid pack.yaml: {e}"))?;
    let id = ystr(&root, "id");
    let manifest = BizPackManifest {
        api_version: or_default(ystr(&root, "apiVersion"), BIZPACK_API_VERSION),
        title: or_default(ystr(&root, "title"), &id), id,
        version: or_default(ystr(&root, "version"), "0.1.0"),
        security_epoch: root.get("security_epoch").and_then(|v| v.as_u64()).unwrap_or(1) as u32,
        includes: yvec(&root, "includes"),
    };
    let scopes = parse_scopes(&root);
    let objects = load_objects(&pack_dir.join("objects"))?;
    let requests = load_requests(&pack_dir.join("requests"))?;
    let operations = load_operations(&pack_dir.join("operations"))?;
    let (evidence, conflicts) = load_evidence_and_conflicts(&pack_dir.join("evidence"))?;
    let (ui_sections, ui_views) = crate::bizpack_studio::ui_codec::load_ui_files(&pack_dir.join("ui"))?;
    let pack_dir_str = pack_dir.to_string_lossy().to_string();
    let local_env = vault.load_local_env_view(&pack_dir_str)?;
    Ok(BizPackWorkspaceSnapshot {
        pack_dir: pack_dir_str, manifest, scopes, objects, requests, operations,
        conflicts, evidence, local_env, materials: vec![], proposals: vec![],
        ui_sections, ui_views,
    })
}

pub fn save_bizpack_scope(pack_dir: &Path, scopes: Vec<ScopeItem>) -> Result<Vec<ScopeItem>, String> {
    let pack_path = pack_dir.join("pack.yaml");
    let mut doc: YamlValue = serde_yaml::from_str(&fs::read_to_string(&pack_path).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    if let Some(map) = doc.as_mapping_mut() {
        map.insert("scope".into(), YamlValue::Sequence(scopes.iter().map(scope_to_yaml).collect()));
    }
    let out = serde_yaml::to_string(&doc).map_err(|e| e.to_string())?;
    assert_no_env_or_secrets_in_content("pack.yaml", &out)?;
    fs::write(&pack_path, out).map_err(|e| e.to_string())?;
    Ok(scopes)
}

pub fn save_bizpack_object(pack_dir: &Path, object: BizObjectDraft) -> Result<BizObjectDraft, String> {
    let rel = format!("objects/{}.yaml", safe_yaml_stem(&object.id)?);
    write_checked_layer_file(pack_dir, &rel, &serialize_object_yaml(&object)?)?;
    Ok(object)
}

pub fn save_bizpack_operation(pack_dir: &Path, operation: BizOperationDraft) -> Result<BizOperationDraft, String> {
    let rel = format!("operations/{}.yaml", safe_yaml_stem(&operation.id)?);
    write_checked_layer_file(pack_dir, &rel, &serialize_operation_yaml(&operation)?)?;
    Ok(operation)
}

pub fn save_bizpack_ui_section(
    pack_dir: &Path,
    section: crate::bizpack_studio::ui_codec::BizUISectionDraft,
) -> Result<crate::bizpack_studio::ui_codec::BizUISectionDraft, String> {
    let rel = format!("ui/{}.yaml", safe_yaml_stem(&section.id)?);
    let yaml_text = crate::bizpack_studio::ui_codec::serialize_ui_section_yaml(&section)?;
    write_checked_layer_file(pack_dir, &rel, &yaml_text)?;
    Ok(section)
}

pub fn save_bizpack_ui_view(
    pack_dir: &Path,
    view: crate::bizpack_studio::ui_codec::BizUIViewDraft,
) -> Result<crate::bizpack_studio::ui_codec::BizUIViewDraft, String> {
    let rel = format!("ui/{}.yaml", safe_yaml_stem(&view.id)?);
    let yaml_text = crate::bizpack_studio::ui_codec::serialize_ui_view_yaml(&view)?;
    write_checked_layer_file(pack_dir, &rel, &yaml_text)?;
    Ok(view)
}

fn write_checked_layer_file(pack_dir: &Path, rel: &str, yaml_text: &str) -> Result<(), String> {
    assert_no_env_or_secrets_in_content(rel, yaml_text)?;
    let full = pack_dir.join(rel);
    if let Some(parent) = full.parent() { fs::create_dir_all(parent).map_err(|e| e.to_string())?; }
    fs::write(&full, yaml_text).map_err(|e| e.to_string())?;
    let pack_path = pack_dir.join("pack.yaml");
    if !pack_path.is_file() { return Ok(()); }
    let mut doc: YamlValue = serde_yaml::from_str(&fs::read_to_string(&pack_path).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    if let Some(seq) = doc.as_mapping_mut()
        .and_then(|m| m.entry("includes".into()).or_insert_with(|| YamlValue::Sequence(vec![])).as_sequence_mut())
    {
        let needle = YamlValue::String(rel.into());
        if !seq.contains(&needle) {
            seq.push(needle);
            let out = serde_yaml::to_string(&doc).map_err(|e| e.to_string())?;
            assert_no_env_or_secrets_in_content("pack.yaml", &out)?;
            fs::write(&pack_path, out).map_err(|e| e.to_string())?;
        }
    }
    Ok(())
}

pub fn resolve_bizpack_conflict(
    pack_dir: &Path, conflict_id: &str, decision: &str, resolved_by: &str, note: &str,
) -> Result<ConflictRecord, String> {
    let adopted = match decision.trim().to_ascii_lowercase().as_str() {
        "code" => "code",
        "doc" => "doc",
        "custom" | "manual" => "custom",
        other => return Err(format!("Unsupported conflict decision '{other}'")),
    };
    for file in list_yaml_files(&pack_dir.join("evidence"))? {
        let mut docs = parse_multi_yaml(&fs::read_to_string(&file).map_err(|e| e.to_string())?)?;
        let mut found = None;
        for doc in &mut docs {
            if ystr(doc, "kind") == "conflict" && ystr(doc, "id") == conflict_id {
                if let Some(map) = doc.as_mapping_mut() {
                    map.insert("status".into(), "resolved".into());
                    let res = ymap_of(&[
                        ("adopted", adopted.into()), ("resolved_by", resolved_by.trim().into()),
                        ("resolved_at", unix_timestamp_string().into()), ("note", note.trim().into()),
                    ]);
                    map.insert("resolution".into(), YamlValue::Mapping(res));
                }
                found = Some(parse_conflict_doc(doc));
                break;
            }
        }
        if let Some(record) = found {
            let chunks: Vec<String> = docs.iter()
                .map(|d| serde_yaml::to_string(d).map(|s| s.trim_end().to_string()).map_err(|e| e.to_string()))
                .collect::<Result<_, _>>()?;
            let rendered = format!("{}\n", chunks.join("\n---\n"));
            assert_no_env_or_secrets_in_content(&file.to_string_lossy(), &rendered)?;
            fs::write(&file, rendered).map_err(|e| e.to_string())?;
            return Ok(record);
        }
    }
    Err(format!("Conflict '{conflict_id}' not found in evidence/"))
}

pub(crate) fn slugify_id(input: &str) -> String {
    let (mut out, mut prev_dash) = (String::new(), false);
    for ch in input.trim().chars() {
        if ch.is_ascii_alphanumeric() { out.push(ch.to_ascii_lowercase()); prev_dash = false; }
        else if !prev_dash && !out.is_empty() { out.push('-'); prev_dash = true; }
    }
    let t = out.trim_matches('-');
    if t.is_empty() { "bizpack-project".into() } else { t.into() }
}

fn safe_yaml_stem(id: &str) -> Result<String, String> {
    let t = id.trim();
    if t.is_empty() || t.contains('/') || t.contains('\\') || t.contains("..") {
        return Err(format!("Invalid BizPack identifier '{id}'"));
    }
    Ok(t.chars().map(|c| if c.is_ascii_alphanumeric() || c == '_' || c == '-' { c.to_ascii_lowercase() } else { '_' })
        .collect::<String>().trim_matches('_').to_string())
}

fn yaml_quote_if_needed(s: &str) -> String {
    if s.contains(':') || s.contains('#') || s.contains('"') || s.contains('\'') {
        serde_json::to_string(s).unwrap_or_else(|_| format!("\"{s}\""))
    } else { s.to_string() }
}
