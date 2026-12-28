use ignore::WalkBuilder;
use regex::Regex;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::OnceLock;
use std::time::UNIX_EPOCH;

use super::docs::extract_markdown_from_str;
use super::openapi::{extract_openapi_from_str, is_openapi_text_heuristic};
use super::{is_http_url, ExtractedFact, ExtractionContext, JobControl, SourceExtractor};

pub struct CodeRepoExtractor;

#[derive(Debug, Clone, Serialize, Deserialize)]
struct CachedFileEntry {
    size: u64,
    mtime_nanos: u128,
    sha256: String,
    facts: Vec<ExtractedFact>,
}

#[derive(Debug, Default, Serialize, Deserialize)]
struct RepoScanCache {
    files: HashMap<String, CachedFileEntry>,
}

struct LangPatterns {
    route_re: Regex,
    rpc_re: Regex,
    entity_re: Regex,
}

fn lang_patterns() -> &'static LangPatterns {
    static PATS: OnceLock<LangPatterns> = OnceLock::new();
    PATS.get_or_init(|| LangPatterns {
        route_re: Regex::new(
            r#"(?i)\b(?:HandleFunc|Handle|GET|POST|PUT|PATCH|DELETE|GetMapping|PostMapping|PutMapping|DeleteMapping|RequestMapping|route)\s*\(\s*["'](/[A-Za-z0-9_/\-:{}.]+)["']"#,
        )
        .unwrap(),
        rpc_re: Regex::new(
            r"\b(?:rpc\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(|@GrpcMethod\([^)]*\))",
        )
        .unwrap(),
        entity_re: Regex::new(
            r"\b(?:type\s+([A-Z][A-Za-z0-9_]*)\s+struct|struct\s+([A-Z][A-Za-z0-9_]*)\s*\{|interface\s+([A-Z][A-Za-z0-9_]*)\s*\{|class\s+([A-Z][A-Za-z0-9_]*(?:Entity|Order|Model|DTO))\b)",
        )
        .unwrap(),
    })
}

fn is_supported_code_ext(ext: &str) -> bool {
    matches!(
        ext,
        "go" | "rs" | "ts" | "tsx" | "js" | "jsx" | "py" | "java" | "kt" | "proto" | "sql"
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

fn cache_file_path(pack_dir: &Path, source_id: &str) -> PathBuf {
    pack_dir
        .join(".fde")
        .join("repo-scan-cache")
        .join(format!("{source_id}.json"))
}

fn load_repo_cache(path: &Path) -> RepoScanCache {
    if !path.is_file() {
        return RepoScanCache::default();
    }
    fs::read_to_string(path)
        .ok()
        .and_then(|raw| serde_json::from_str::<RepoScanCache>(&raw).ok())
        .unwrap_or_default()
}

fn save_repo_cache(path: &Path, cache: &RepoScanCache) {
    if let Some(parent) = path.parent() {
        let _ = fs::create_dir_all(parent);
    }
    if let Ok(json) = serde_json::to_string(cache) {
        let _ = fs::write(path, json);
    }
}

fn infer_domain_from_rel_path(rel_path: &str) -> String {
    for part in rel_path.split('/') {
        let p = part.trim();
        if p.is_empty()
            || matches!(
                p,
                "src" | "internal" | "pkg" | "app" | "cmd" | "api" | "services" | "modules"
            )
        {
            continue;
        }
        let stem = p.split('.').next().unwrap_or(p);
        let slug: String = stem
            .chars()
            .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
            .collect::<String>()
            .to_ascii_lowercase();
        if !slug.is_empty() {
            return slug;
        }
    }
    "repo".to_string()
}

fn detect_http_method_from_line(line: &str) -> &'static str {
    let up = line.to_ascii_uppercase();
    if up.contains("POSTMAPPING") || up.contains(".POST(") || up.contains("METHOD.POST") {
        "POST"
    } else if up.contains("PUTMAPPING") || up.contains(".PUT(") || up.contains("METHOD.PUT") {
        "PUT"
    } else if up.contains("PATCHMAPPING") || up.contains(".PATCH(") {
        "PATCH"
    } else if up.contains("DELETEMAPPING") || up.contains(".DELETE(") || up.contains("METHOD.DELETE") {
        "DELETE"
    } else {
        "GET"
    }
}

/// Scans up to 6 preceding lines for `@Operation(summary="...")`, `@ApiOperation("...")`,
/// or `//` / `/** ... */` comments so extracted routes carry real Chinese descriptions.
fn extract_nearby_summary(lines: &[&str], idx: usize) -> Option<String> {
    let start = idx.saturating_sub(6);
    for i in (start..=idx).rev() {
        let l = lines[i].trim();
        for key in ["summary =", "summary=", "value =", "value=", "@ApiOperation(\""] {
            if let Some(pos) = l.find(key) {
                let rest = &l[pos + key.len()..];
                let q = rest.trim_start_matches(|c: char| c.is_whitespace() || c == '"');
                if let Some(end) = q.find('"') {
                    let s = q[..end].trim();
                    if !s.is_empty() && !s.starts_with('/') {
                        return Some(s.to_string());
                    }
                }
            }
        }
        if i < idx {
            let cleaned = l
                .trim_start_matches("///")
                .trim_start_matches("//")
                .trim_start_matches("/**")
                .trim_start_matches("/*")
                .trim_start_matches('*')
                .trim_end_matches("*/")
                .trim();
            if !cleaned.is_empty()
                && !cleaned.starts_with('@')
                && !cleaned.starts_with("http")
                && cleaned.chars().count() <= 60
            {
                return Some(cleaned.to_string());
            }
        }
    }
    None
}

fn extract_facts_from_source_file(
    source_id: &str,
    rel_path: &str,
    ext: &str,
    content: &str,
) -> Vec<ExtractedFact> {
    let pats = lang_patterns();
    let domain_hint = infer_domain_from_rel_path(rel_path);
    let mut facts = Vec::new();
    let lines: Vec<&str> = content.lines().collect();

    for (line_idx, line) in lines.iter().enumerate() {
        let line_no = line_idx + 1;
        if let Some(caps) = pats.route_re.captures(line) {
            if let Some(route_m) = caps.get(1) {
                let route = route_m.as_str();
                let method = detect_http_method_from_line(line);
                let is_mut = matches!(method, "POST" | "PUT" | "PATCH" | "DELETE");
                let summary = extract_nearby_summary(&lines, line_idx);
                let anchor = format!("{rel_path}:L{line_no}");
                let (title, _) = crate::llm::zh_naming::humanize_capability_copy(
                    &format!("{method} {route}"),
                    Some(method),
                    Some(route),
                    summary.as_deref(),
                    None,
                    if is_mut { "save" } else { "query" },
                );
                let payload = serde_json::json!({
                    "language": ext,
                    "file": rel_path,
                    "line": line_no,
                    "method": method,
                    "kind": if is_mut { "mutation" } else { "query" },
                    "path": route,
                    "summary": summary,
                    "signature": line.trim()
                });
                let digest = hex::encode(Sha256::digest(
                    format!("{rel_path}:{route}:{}", line.trim()).as_bytes(),
                ));
                facts.push(ExtractedFact {
                    fact_id: format!("code:{source_id}:{ext}:{rel_path}:L{line_no}"),
                    fact_type: "endpoint".to_string(),
                    title,
                    anchor: Some(anchor),
                    digest,
                    payload_json: payload,
                    domain_hint: domain_hint.clone(),
                    body_for_fts: format!(
                        "{route} {} {rel_path} {}",
                        summary.as_deref().unwrap_or(""),
                        line.trim()
                    ),
                });
            }
        } else if let Some(caps) = pats.rpc_re.captures(line) {
            let name = caps.get(1).map(|m| m.as_str()).unwrap_or("RpcMethod");
            let anchor = format!("{rel_path}:L{line_no}");
            let digest = hex::encode(Sha256::digest(
                format!("{rel_path}:rpc:{name}:{}", line.trim()).as_bytes(),
            ));
            facts.push(ExtractedFact {
                fact_id: format!("code:{source_id}:rpc:{rel_path}:L{line_no}"),
                fact_type: "rpc_method".to_string(),
                title: format!("RPC {name}"),
                anchor: Some(anchor),
                digest,
                payload_json: serde_json::json!({
                    "language": ext,
                    "file": rel_path,
                    "line": line_no,
                    "method": name
                }),
                domain_hint: domain_hint.clone(),
                body_for_fts: format!("rpc {name} {rel_path}"),
            });
        } else if let Some(caps) = pats.entity_re.captures(line) {
            let entity = caps
                .get(1)
                .or_else(|| caps.get(2))
                .or_else(|| caps.get(3))
                .or_else(|| caps.get(4))
                .map(|m| m.as_str())
                .unwrap_or("Entity");
            let anchor = format!("{rel_path}:L{line_no}");
            let digest = hex::encode(Sha256::digest(
                format!("{rel_path}:entity:{entity}").as_bytes(),
            ));
            facts.push(ExtractedFact {
                fact_id: format!("code:{source_id}:entity:{rel_path}:{entity}"),
                fact_type: "entity_schema".to_string(),
                title: format!("Entity {entity}"),
                anchor: Some(anchor),
                digest,
                payload_json: serde_json::json!({
                    "language": ext,
                    "file": rel_path,
                    "line": line_no,
                    "entity": entity
                }),
                domain_hint: domain_hint.clone(),
                body_for_fts: format!("entity {entity} {rel_path}"),
            });
        }
    }

    facts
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

        // `.gitignore`-aware fast traversal using `ignore::WalkBuilder`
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

            // Fast O(1) incremental skip when (size, mtime_nanos) match cached fingerprint!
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

            // Changed or newly added file: read, hash, and extract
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
