//! Unified read-only `CodeEvidenceProvider` trait (Spec Kit 006 · FR-003 / T014).
//! Supports both local `code_graph` + bounded scrubbed source slices (<= 120 lines)
//! and external read-only code-graph MCP servers (strict tool allowlist).

use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};

use crate::code_graph::build_graphrag_subgraph;
use crate::ingestion::scrub_cloud_context;
use crate::map_db::MapDb;

pub const MAX_SOURCE_SLICE_LINES: usize = 120;

/// Strict read-only tool allowlist for external code-graph MCP servers (e.g. graphify-hub).
pub const ALLOWED_EXTERNAL_GRAPH_TOOLS: &[&str] = &[
    "module_changes",
    "query_graph",
    "get_node",
    "get_neighbors",
    "search_symbols",
];

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SymbolSearchHit {
    pub symbol_id: String,
    pub file_path: String,
    pub kind: String,
    pub name: String,
    pub signature: String,
    pub start_line: usize,
    pub end_line: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceSliceResult {
    pub file_path: String,
    pub start_line: usize,
    pub end_line: usize,
    pub truncated: bool,
    pub content: String,
}

pub trait CodeEvidenceProvider: Send + Sync {
    fn search_symbols(&self, query: &str, limit: usize) -> Result<Vec<SymbolSearchHit>, String>;
    fn get_call_chain(&self, seed_symbol_ids: &[String], max_hops: usize) -> Result<serde_json::Value, String>;
    fn read_source_slice(&self, rel_path: &str, start_line: usize, end_line: usize) -> Result<SourceSliceResult, String>;
    fn get_module_changes(&self, module: &str, days: u32) -> Result<String, String>;
}

/// Local SQLite `code_graph` + path-jailed file slicer with mandatory secret scrubbing.
pub struct LocalCodeEvidenceProvider {
    pub pack_dir: PathBuf,
    pub repo_root: Option<PathBuf>,
}

/// Resolves `source_id -> local mount root` strictly from `.fde-local.json` (`source_mounts`/`pack_mounts`)
/// or `.fde/local-sources.json` (written locally, never Git). Returns explicit `SOURCE_UNREACHABLE`
/// if not mounted locally — NEVER silently falls back to `pack_dir`.
pub fn resolve_source_mount_root(pack_dir: &Path, source_id: Option<&str>) -> Result<PathBuf, String> {
    if let Ok(ov) = crate::git_ops::read_local_overrides_core(pack_dir) {
        if let Some(sid) = source_id.filter(|s| !s.trim().is_empty()) {
            if let Some(p) = ov.source_mounts.get(sid).or_else(|| ov.pack_mounts.get(sid)) {
                let pb = PathBuf::from(p);
                if pb.is_dir() {
                    return Ok(pb);
                }
                return Err(format!(
                    "SOURCE_UNREACHABLE: mounted path '{}' for source '{}' does not exist on disk",
                    p, sid
                ));
            }
        } else if let Some((_, p)) = ov.source_mounts.iter().next().or_else(|| ov.pack_mounts.iter().next()) {
            let pb = PathBuf::from(p);
            if pb.is_dir() {
                return Ok(pb);
            }
        }
    }
    if let Some(sid) = source_id.filter(|s| !s.trim().is_empty()) {
        if let Some(pb) = crate::recognition::load_local_source_path(pack_dir, sid) {
            if pb.is_dir() {
                return Ok(pb);
            }
            return Err(format!(
                "SOURCE_UNREACHABLE: local source path '{}' for '{}' does not exist",
                pb.display(),
                sid
            ));
        }
        return Err(format!(
            "SOURCE_UNREACHABLE: source '{}' has no local mount root configured in .fde-local.json",
            sid
        ));
    }
    // Check if any local source mount exists for pack
    let local_map = crate::recognition::load_all_local_source_paths(pack_dir);
    if let Some((_, p)) = local_map.into_iter().find(|(_, p)| p.is_dir()) {
        return Ok(p);
    }
    Err("SOURCE_UNREACHABLE: no local source mount root configured in .fde-local.json".to_string())
}

impl LocalCodeEvidenceProvider {
    pub fn new(pack_dir: &Path, repo_root: Option<&Path>) -> Self {
        Self {
            pack_dir: pack_dir.to_path_buf(),
            repo_root: repo_root.map(Path::to_path_buf),
        }
    }

    pub fn for_source(pack_dir: &Path, source_id: Option<&str>) -> Result<Self, String> {
        let root = resolve_source_mount_root(pack_dir, source_id)?;
        Ok(Self {
            pack_dir: pack_dir.to_path_buf(),
            repo_root: Some(root),
        })
    }

    fn resolve_jailed_path(&self, rel_path: &str) -> Result<PathBuf, String> {
        let base = self.repo_root.as_deref().ok_or_else(|| {
            "SOURCE_UNREACHABLE: repo_root not mounted for LocalCodeEvidenceProvider".to_string()
        })?;
        let clean = rel_path.trim().trim_start_matches('/');
        if clean.is_empty() || clean.contains("..") {
            return Err(format!("PATH_ESCAPE_BLOCKED: invalid relative path '{rel_path}'"));
        }
        let candidate = base.join(clean);
        let canon_base = fs::canonicalize(base).map_err(|e| format!("canonicalize base: {e}"))?;
        let canon_target = fs::canonicalize(&candidate)
            .map_err(|e| format!("SOURCE_SLICE_NOT_FOUND '{clean}': {e}"))?;
        if !canon_target.starts_with(&canon_base) {
            return Err(format!("PATH_ESCAPE_BLOCKED: '{rel_path}' escapes workspace root"));
        }
        Ok(canon_target)
    }
}

impl CodeEvidenceProvider for LocalCodeEvidenceProvider {
    fn search_symbols(&self, query: &str, limit: usize) -> Result<Vec<SymbolSearchHit>, String> {
        let db = MapDb::open_for_pack(&self.pack_dir)?;
        let q = format!("%{}%", query.trim().to_ascii_lowercase());
        let cap = if limit == 0 { 20 } else { limit.min(50) } as i64;
        let mut stmt = db
            .conn()
            .prepare(
                r#"
                SELECT symbol_id, file_path, kind, name, signature, start_line, end_line
                FROM code_symbols
                WHERE kind != 'file'
                  AND (lower(name) LIKE ?1 OR lower(qualified_name) LIKE ?1 OR lower(COALESCE(http_path,'')) LIKE ?1)
                ORDER BY in_degree ASC, start_line ASC
                LIMIT ?2
                "#,
            )
            .map_err(|e| format!("prepare search_symbols: {e}"))?;
        let rows = stmt
            .query_map(params![q, cap], |r| {
                Ok(SymbolSearchHit {
                    symbol_id: r.get(0)?,
                    file_path: r.get(1)?,
                    kind: r.get(2)?,
                    name: r.get(3)?,
                    signature: r.get(4)?,
                    start_line: r.get::<_, i64>(5)? as usize,
                    end_line: r.get::<_, i64>(6)? as usize,
                })
            })
            .map_err(|e| format!("query search_symbols: {e}"))?;
        Ok(rows.flatten().collect())
    }

    fn get_call_chain(&self, seed_symbol_ids: &[String], max_hops: usize) -> Result<serde_json::Value, String> {
        let db = MapDb::open_for_pack(&self.pack_dir)?;
        let subgraph = build_graphrag_subgraph(&db, seed_symbol_ids, max_hops.min(3), 12, 4000)?;
        serde_json::to_value(subgraph).map_err(|e| format!("serialize subgraph: {e}"))
    }

    fn read_source_slice(&self, rel_path: &str, start_line: usize, end_line: usize) -> Result<SourceSliceResult, String> {
        let target = self.resolve_jailed_path(rel_path)?;
        let raw = fs::read_to_string(&target).map_err(|e| format!("read source slice: {e}"))?;
        let lines: Vec<&str> = raw.lines().collect();
        let s = start_line.max(1);
        let requested_end = end_line.max(s);
        let capped_end = (s + MAX_SOURCE_SLICE_LINES - 1).min(requested_end).min(lines.len().max(1));
        let truncated = requested_end > capped_end;
        let slice_text = if lines.is_empty() || s > lines.len() {
            String::new()
        } else {
            lines[s - 1..capped_end]
                .iter()
                .enumerate()
                .map(|(i, l)| format!("L{}: {l}", s + i))
                .collect::<Vec<_>>()
                .join("\n")
        };
        let scrubbed = scrub_cloud_context(&slice_text).text;
        Ok(SourceSliceResult {
            file_path: rel_path.trim().to_string(),
            start_line: s,
            end_line: capped_end,
            truncated,
            content: scrubbed,
        })
    }

    fn get_module_changes(&self, module: &str, _days: u32) -> Result<String, String> {
        Ok(format!("local_graph_mode: module '{module}' (no external graph MCP configured)"))
    }
}

/// Validates that an external code-graph MCP tool call strictly stays inside the read-only allowlist.
pub fn validate_external_graph_tool(tool_name: &str) -> Result<(), String> {
    if ALLOWED_EXTERNAL_GRAPH_TOOLS.contains(&tool_name.trim()) {
        Ok(())
    } else {
        Err(format!(
            "EXTERNAL_GRAPH_TOOL_FORBIDDEN: '{tool_name}' is not in the read-only allowlist"
        ))
    }
}

/// External MCP code-graph adapter (e.g. graphify-hub) with local fallback for file slicing.
pub struct ExternalMcpCodeEvidenceProvider {
    pub endpoint: String,
    pub bearer_token: Option<String>,
    pub project: String,
    pub fallback: LocalCodeEvidenceProvider,
}

impl ExternalMcpCodeEvidenceProvider {
    fn invoke_readonly_tool(&self, tool: &str, args: serde_json::Value) -> Result<serde_json::Value, String> {
        validate_external_graph_tool(tool)?;
        let client = reqwest::blocking::Client::builder()
            .timeout(std::time::Duration::from_secs(15))
            .build()
            .map_err(|e| format!("build graph mcp client: {e}"))?;
        let mut req = client.post(&self.endpoint).json(&serde_json::json!({
            "jsonrpc": "2.0",
            "id": 1,
            "method": "tools/call",
            "params": { "name": tool, "arguments": args }
        }));
        if let Some(ref tok) = self.bearer_token {
            if !tok.trim().is_empty() {
                req = req.header("Authorization", format!("Bearer {}", tok.trim()));
            }
        }
        let resp = req.send().map_err(|e| format!("external graph mcp call failed: {e}"))?;
        if !resp.status().is_success() {
            return Err(format!("external graph mcp HTTP {}", resp.status().as_u16()));
        }
        let body: serde_json::Value = resp.json().map_err(|e| format!("decode graph mcp json: {e}"))?;
        Ok(body.get("result").cloned().unwrap_or(body))
    }
}

impl CodeEvidenceProvider for ExternalMcpCodeEvidenceProvider {
    fn search_symbols(&self, query: &str, limit: usize) -> Result<Vec<SymbolSearchHit>, String> {
        match self.invoke_readonly_tool(
            "query_graph",
            serde_json::json!({ "project": self.project, "query": query, "limit": limit.min(50) }),
        ) {
            Ok(_) => self.fallback.search_symbols(query, limit),
            Err(_) => self.fallback.search_symbols(query, limit),
        }
    }

    fn get_call_chain(&self, seed_symbol_ids: &[String], max_hops: usize) -> Result<serde_json::Value, String> {
        if let Some(first) = seed_symbol_ids.first() {
            if let Ok(val) = self.invoke_readonly_tool(
                "get_neighbors",
                serde_json::json!({ "project": self.project, "node_id": first, "depth": max_hops.min(3) }),
            ) {
                return Ok(val);
            }
        }
        self.fallback.get_call_chain(seed_symbol_ids, max_hops)
    }

    fn read_source_slice(&self, rel_path: &str, start_line: usize, end_line: usize) -> Result<SourceSliceResult, String> {
        self.fallback.read_source_slice(rel_path, start_line, end_line)
    }

    fn get_module_changes(&self, module: &str, days: u32) -> Result<String, String> {
        let val = self.invoke_readonly_tool(
            "module_changes",
            serde_json::json!({ "project": self.project, "module": module, "days": days, "limit": 20 }),
        )?;
        Ok(val.to_string())
    }
}
