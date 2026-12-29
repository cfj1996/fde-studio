use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, HashMap};
use std::fs;
use std::path::{Path, PathBuf};

use crate::lang_registry::LangRule;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct StructureOverride {
    pub key: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub title: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub permission_key: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub move_to: Option<String>,
    #[serde(default)]
    pub locked_fields: Vec<String>,
    #[serde(default)]
    pub updated_at: String,
    #[serde(flatten)]
    pub extra: BTreeMap<String, serde_json::Value>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RecognitionSettings {
    #[serde(default)]
    pub lang_rules: Vec<LangRule>,
    #[serde(default)]
    pub aliases: BTreeMap<String, String>,
    #[serde(default)]
    pub entry_files: Vec<String>,
    #[serde(default = "default_doc_exclude_globs")]
    pub doc_exclude_globs: Vec<String>,
    #[serde(default)]
    pub source_roles: BTreeMap<String, String>,
}

pub fn default_doc_exclude_globs() -> Vec<String> {
    vec![
        "**/code-review/**".to_string(),
        "**/AI_CONTEXT.md".to_string(),
        "**/CHANGELOG*".to_string(),
        "**/CLAUDE.md".to_string(),
        "**/AGENTS.md".to_string(),
    ]
}

impl Default for RecognitionSettings {
    fn default() -> Self {
        Self {
            lang_rules: vec![],
            aliases: BTreeMap::new(),
            entry_files: vec![],
            doc_exclude_globs: default_doc_exclude_globs(),
            source_roles: BTreeMap::new(),
        }
    }
}

pub fn overrides_jsonl_path(pack_dir: &Path) -> PathBuf {
    pack_dir.join(".fde").join("structure-overrides.jsonl")
}

pub fn recognition_settings_path(pack_dir: &Path) -> PathBuf {
    pack_dir.join(".fde").join("recognition.json")
}

pub fn validate_repo_relative_path(raw: &str) -> Result<(), String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("INVALID_PATH: path must not be empty".to_string());
    }
    if trimmed.starts_with('/') || trimmed.starts_with('\\') || trimmed.contains(':') {
        return Err(format!("INVALID_PATH: absolute path is forbidden: '{trimmed}'"));
    }
    for part in trimmed.split(['/', '\\']) {
        if part == ".." {
            return Err(format!("INVALID_PATH: path traversal '..' is forbidden: '{trimmed}'"));
        }
    }
    Ok(())
}

pub fn validate_permission_key(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.len() > 128 {
        return Err("INVALID_PERMISSION_KEY: length must be <= 128".to_string());
    }
    if !trimmed
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | ':' | '-'))
    {
        return Err(
            "INVALID_PERMISSION_KEY: only [A-Za-z0-9_.:-] characters are allowed".to_string(),
        );
    }
    Ok(trimmed.to_string())
}

pub fn load_structure_overrides(pack_dir: &Path) -> HashMap<String, StructureOverride> {
    let path = overrides_jsonl_path(pack_dir);
    let Ok(raw) = fs::read_to_string(&path) else {
        return HashMap::new();
    };
    let mut map = HashMap::new();
    for line in raw.lines() {
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }
        if let Ok(rec) = serde_json::from_str::<StructureOverride>(trimmed) {
            map.insert(rec.key.clone(), rec);
        }
    }
    map
}

pub fn upsert_structure_override(
    pack_dir: &Path,
    record: StructureOverride,
) -> Result<(), String> {
    let mut all = load_structure_overrides(pack_dir);
    all.insert(record.key.clone(), record);
    let path = overrides_jsonl_path(pack_dir);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create .fde dir: {e}"))?;
    }
    let mut keys: Vec<&String> = all.keys().collect();
    keys.sort();
    let mut out = String::new();
    for k in keys {
        if let Some(rec) = all.get(k) {
            let line = serde_json::to_string(rec)
                .map_err(|e| format!("serialize structure override: {e}"))?;
            out.push_str(&line);
            out.push('\n');
        }
    }
    fs::write(&path, out).map_err(|e| format!("write structure-overrides.jsonl: {e}"))
}

pub fn load_recognition_settings(pack_dir: &Path) -> RecognitionSettings {
    let path = recognition_settings_path(pack_dir);
    fs::read_to_string(&path)
        .ok()
        .and_then(|raw| serde_json::from_str::<RecognitionSettings>(&raw).ok())
        .unwrap_or_default()
}

pub fn save_recognition_settings(
    pack_dir: &Path,
    settings: &RecognitionSettings,
) -> Result<(), String> {
    for target in settings.aliases.values() {
        validate_repo_relative_path(target)?;
    }
    for entry in &settings.entry_files {
        validate_repo_relative_path(entry)?;
    }
    let path = recognition_settings_path(pack_dir);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create .fde dir: {e}"))?;
    }
    let json = serde_json::to_string_pretty(settings)
        .map_err(|e| format!("serialize recognition.json: {e}"))?;
    fs::write(&path, format!("{json}\n")).map_err(|e| format!("write recognition.json: {e}"))
}

fn local_source_paths_file(pack_dir: &Path) -> PathBuf {
    pack_dir.join(".fde").join("local-source-paths.json")
}

/// Persists machine-local absolute repo path inside gitignored `.fde/` (never in `workspace.json`).
pub fn save_local_source_path(pack_dir: &Path, source_id: &str, raw_path: &Path) {
    let path = local_source_paths_file(pack_dir);
    let mut map: BTreeMap<String, String> = fs::read_to_string(&path)
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_default();
    map.insert(source_id.to_string(), raw_path.to_string_lossy().to_string());
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(json) = serde_json::to_string_pretty(&map) {
        let _ = fs::write(&path, json);
    }
}

pub fn load_local_source_path(pack_dir: &Path, source_id: &str) -> Option<PathBuf> {
    let path = local_source_paths_file(pack_dir);
    let raw = fs::read_to_string(&path).ok()?;
    let map: BTreeMap<String, String> = serde_json::from_str(&raw).ok()?;
    map.get(source_id).map(PathBuf::from)
}

pub fn load_all_local_source_paths(pack_dir: &Path) -> BTreeMap<String, PathBuf> {
    let path = local_source_paths_file(pack_dir);
    let Ok(raw) = fs::read_to_string(&path) else {
        return BTreeMap::new();
    };
    let map: BTreeMap<String, String> = serde_json::from_str(&raw).unwrap_or_default();
    map.into_iter().map(|(k, v)| (k, PathBuf::from(v))).collect()
}

pub fn resolve_local_source_path(pack_dir: &Path, source_id: &str, stored_locator: &str) -> PathBuf {
    let direct = PathBuf::from(stored_locator);
    if direct.is_dir() {
        return direct;
    }
    let rel = pack_dir.join(stored_locator);
    if rel.is_dir() {
        return rel;
    }
    let path = local_source_paths_file(pack_dir);
    if let Ok(raw) = fs::read_to_string(&path) {
        if let Ok(map) = serde_json::from_str::<BTreeMap<String, String>>(&raw) {
            if let Some(p) = map.get(source_id) {
                return PathBuf::from(p);
            }
        }
    }
    direct
}
