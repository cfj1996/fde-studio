use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};

use super::ExtractedFact;

#[derive(Debug, Clone, Serialize, Deserialize)]
pub(crate) struct CachedFileEntry {
    pub size: u64,
    pub mtime_nanos: u128,
    pub sha256: String,
    pub facts: Vec<ExtractedFact>,
}

#[derive(Debug, Default, Serialize, Deserialize)]
pub(crate) struct RepoScanCache {
    pub files: HashMap<String, CachedFileEntry>,
}

pub(crate) fn cache_file_path(pack_dir: &Path, source_id: &str) -> PathBuf {
    pack_dir
        .join(".fde")
        .join("repo-scan-cache")
        .join(format!("{source_id}.json"))
}

pub(crate) fn load_repo_cache(path: &Path) -> RepoScanCache {
    if !path.is_file() {
        return RepoScanCache::default();
    }
    fs::read_to_string(path)
        .ok()
        .and_then(|raw| serde_json::from_str::<RepoScanCache>(&raw).ok())
        .unwrap_or_default()
}

pub(crate) fn save_repo_cache(path: &Path, cache: &RepoScanCache) {
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(json) = serde_json::to_string(cache) {
        let _ = fs::write(path, json);
    }
}
