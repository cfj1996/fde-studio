use ignore::WalkBuilder;
use sha2::{Digest, Sha256};
use std::collections::HashSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::UNIX_EPOCH;

use super::docs::extract_markdown_from_str;
use super::openapi::{extract_openapi_from_str, is_openapi_text_heuristic};
use super::repo_fact_extract::extract_facts_from_source_file;
use super::repo_scan_cache::{cache_file_path, load_repo_cache, save_repo_cache, CachedFileEntry};
use super::{is_http_url, ExtractedFact, ExtractionContext, JobControl, SourceExtractor};

pub struct CodeRepoExtractor;

fn is_supported_code_ext(ext: &str) -> bool {
    matches!(
        ext,
        "go" | "rs" | "ts" | "tsx" | "js" | "jsx" | "mjs" | "cjs" | "vue" | "py" | "java" | "kt" | "proto" | "sql"
    )
}

fn is_embedded_spec_or_doc_ext(ext: &str) -> bool {
    matches!(ext, "yaml" | "yml" | "json" | "md")
}

fn is_remote_git_url(raw: &str) -> bool {
    let trimmed = raw.trim();
    is_http_url(trimmed) || trimmed.starts_with("git@") || trimmed.starts_with("ssh://")
}

/// Shallow-clones (or fast-forwards) a remote Git repository into `<pack_dir>/.fde/remote-repos/<sha256>`.
/// Optional `options.bearerToken` is passed via ephemeral `-c http.extraHeader=...` and never persisted.
fn ensure_remote_repo_cloned(
    pack_dir: &Path,
    remote_url: &str,
    options: &serde_json::Value,
) -> Result<PathBuf, String> {
    let sha = hex::encode(Sha256::digest(remote_url.trim().as_bytes()));
    let repos_root = pack_dir.join(".fde").join("remote-repos");
    fs::create_dir_all(&repos_root)
        .map_err(|e| format!("create .fde/remote-repos dir: {e}"))?;
    let target_dir = repos_root.join(&sha[..24]);

    let bearer = options
        .get("bearerToken")
        .and_then(|v| v.as_str())
        .map(str::trim)
        .filter(|s| !s.is_empty());

    if target_dir.join(".git").exists() {
        let mut cmd = Command::new("git");
        cmd.arg("-C").arg(&target_dir);
        if let Some(tok) = bearer {
            cmd.args(["-c", &format!("http.extraHeader=Authorization: Bearer {tok}")]);
        }
        let _ = cmd.args(["pull", "--ff-only", "--depth", "1"]).output();
        return Ok(target_dir);
    }

    let mut cmd = Command::new("git");
    if let Some(tok) = bearer {
        cmd.args(["-c", &format!("http.extraHeader=Authorization: Bearer {tok}")]);
    }
    let output = cmd
        .args(["clone", "--depth", "1", remote_url.trim()])
        .arg(&target_dir)
        .output()
        .map_err(|e| format!("failed to invoke git clone: {e}"))?;

    if !output.status.success() {
        let stderr = String::from_utf8_lossy(&output.stderr);
        return Err(format!(
            "git clone --depth 1 failed for '{}': {}",
            remote_url.trim(),
            stderr.trim()
        ));
    }
    Ok(target_dir)
}

impl SourceExtractor for CodeRepoExtractor {
    fn kind(&self) -> &'static str {
        "code_repo"
    }

    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String> {
        control.check_point()?;
        let repo_root: PathBuf = if is_remote_git_url(ctx.raw_locator) {
            ensure_remote_repo_cloned(ctx.pack_dir, ctx.raw_locator, ctx.options)?
        } else {
            let p = PathBuf::from(ctx.raw_locator);
            if p.is_dir() {
                p
            } else {
                ctx.pack_dir.join(ctx.raw_locator)
            }
        };

        if !repo_root.is_dir() {
            return Err(format!(
                "Code repository path is not a directory: '{}'",
                repo_root.display()
            ));
        }

        let cache_path = cache_file_path(ctx.pack_dir, ctx.source_id);
        let mut cache = load_repo_cache(&cache_path);
        let mut seen_rel_paths: HashSet<String> = HashSet::new();
        let mut all_facts: Vec<ExtractedFact> = Vec::new();

        let walker = WalkBuilder::new(&repo_root)
            .standard_filters(true)
            .git_ignore(true)
            .git_global(false)
            .git_exclude(true)
            .require_git(false)
            .build();

        let mut processed = 0usize;
        for entry_res in walker {
            control.check_point()?;
            let Ok(entry) = entry_res else {
                continue;
            };
            let path = entry.path();
            if !entry.file_type().map(|ft| ft.is_file()).unwrap_or(false) {
                continue;
            }
            let ext = match path.extension().and_then(|e| e.to_str()) {
                Some(e) => e.to_ascii_lowercase(),
                None => continue,
            };
            let is_code = is_supported_code_ext(&ext);
            let is_spec_or_doc = is_embedded_spec_or_doc_ext(&ext);
            if !is_code && !is_spec_or_doc {
                continue;
            }

            let rel_path = path
                .strip_prefix(&repo_root)
                .unwrap_or(path)
                .to_string_lossy()
                .replace('\\', "/");
            seen_rel_paths.insert(rel_path.clone());

            let Ok(meta) = entry.metadata() else {
                continue;
            };
            let size = meta.len();
            let mtime_nanos = meta
                .modified()
                .ok()
                .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                .map(|d| d.as_nanos())
                .unwrap_or(0);

            if let Some(cached) = cache.files.get(&rel_path) {
                if cached.size == size && cached.mtime_nanos == mtime_nanos {
                    all_facts.extend(cached.facts.iter().cloned());
                    processed += 1;
                    if processed % 500 == 0 {
                        on_progress(processed, processed, &rel_path);
                    }
                    continue;
                }
            }

            let Ok(bytes) = fs::read(path) else {
                continue;
            };
            if bytes.len() > 2 * 1024 * 1024 || bytes.contains(&0) {
                continue;
            }
            let sha = hex::encode(Sha256::digest(&bytes));
            if let Some(cached) = cache.files.get_mut(&rel_path) {
                if cached.sha256 == sha {
                    cached.size = size;
                    cached.mtime_nanos = mtime_nanos;
                    all_facts.extend(cached.facts.iter().cloned());
                    processed += 1;
                    continue;
                }
            }

            let text = String::from_utf8_lossy(&bytes);
            let file_facts = if is_code {
                extract_facts_from_source_file(ctx.source_id, &rel_path, &ext, &text)
            } else if ext == "md" {
                let mut noop = |_: usize, _: usize, _: &str| {};
                extract_markdown_from_str(ctx.source_id, &rel_path, &text, control, &mut noop)
                    .unwrap_or_default()
            } else if is_openapi_text_heuristic(&text) {
                let mut noop = |_: usize, _: usize, _: &str| {};
                let scoped_src = format!("{}:{}", ctx.source_id, &sha[..8]);
                extract_openapi_from_str(&scoped_src, &rel_path, &text, control, &mut noop)
                    .unwrap_or_default()
            } else {
                vec![]
            };

            all_facts.extend(file_facts.iter().cloned());
            cache.files.insert(
                rel_path.clone(),
                CachedFileEntry {
                    size,
                    mtime_nanos,
                    sha256: sha,
                    facts: file_facts,
                },
            );
            processed += 1;
            if processed % 250 == 0 {
                on_progress(processed, processed, &rel_path);
            }
        }

        cache.files.retain(|k, _| seen_rel_paths.contains(k));
        save_repo_cache(&cache_path, &cache);

        on_progress(processed, processed.max(1), "completed");
        Ok(all_facts)
    }
}
