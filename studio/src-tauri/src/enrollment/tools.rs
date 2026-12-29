//! Bounded 6-Tool Read-Only Sandboxed Enrollment AI Agent Toolkit + Cold Catalog Search (Spec 008).
//!
//! Security & Budget Invariants:
//! 1. All 6 tools are strictly read-only.
//! 2. `search_catalog_ops` returns lightweight summaries ONLY (hard cap <= 2048 bytes, limit <= 12).
//! 3. `get_operation_schema` lazy-loads scrubbed schemas from `operation_schemas` split table.
//! 4. `read_source_slice` caps at <= 120 lines, scrubs all PII/secrets, and wraps output inside
//!    `<UNTRUSTED_EVIDENCE_<random_nonce>>...` to neutralize indirect prompt injection.
//! 5. Local source paths resolve strictly via `resolve_source_mount_root` (`SOURCE_UNREACHABLE` if missing).

use ignore::WalkBuilder;
use rusqlite::params;
use sha2::{Digest, Sha256};
use std::fs;
use std::path::Path;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{SystemTime, UNIX_EPOCH};

use crate::code_graph::{
    resolve_source_mount_root, CodeEvidenceProvider, LocalCodeEvidenceProvider,
};
use crate::ingestion::scrub_cloud_context;
use crate::map_db::MapDb;
use crate::recognition::{extract_http_client_bindings, extract_url_dict_entries};

pub const MAX_TOOL_OUTPUT_BYTES: usize = 2048;
pub const MAX_SEARCH_CATALOG_LIMIT: usize = 12;

static NONCE_COUNTER: AtomicU64 = AtomicU64::new(1);

fn next_evidence_nonce() -> String {
    let seq = NONCE_COUNTER.fetch_add(1, Ordering::Relaxed);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let digest = hex::encode(Sha256::digest(
        format!("{}:{}:{}", std::process::id(), nanos, seq).as_bytes(),
    ));
    digest[..12].to_string()
}

/// Wraps untrusted repository evidence inside a randomized nonce fence to defend against
/// indirect prompt injection embedded inside customer source comments or strings.
pub fn wrap_untrusted_evidence(scrubbed_content: &str) -> String {
    let nonce = next_evidence_nonce();
    let safe_body = scrubbed_content.replace("</UNTRUSTED_EVIDENCE", "<\\/UNTRUSTED_EVIDENCE");
    format!(
        "<UNTRUSTED_EVIDENCE_{nonce}>\n{safe_body}\n</UNTRUSTED_EVIDENCE_{nonce}>"
    )
}

fn truncate_to_budget(s: String, max_bytes: usize) -> String {
    if s.len() <= max_bytes {
        return s;
    }
    let mut end = max_bytes.saturating_sub(24);
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    format!("{}...(truncated)", &s[..end])
}

pub fn enrollment_six_tool_definitions() -> Vec<serde_json::Value> {
    vec![
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "list_module_files",
                "description": "List files under a directory prefix inside a mounted local source repo",
                "parameters": { "type": "object", "properties": { "source_id": { "type": "string" }, "dir_prefix": { "type": "string" } }, "required": ["source_id", "dir_prefix"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "resolve_constant_bindings",
                "description": "Resolve JS/TS URL constant dict bindings (e.g., goodsManageApi) in a source file via AST",
                "parameters": { "type": "object", "properties": { "source_id": { "type": "string" }, "file_path": { "type": "string" }, "symbol": { "type": "string" } }, "required": ["source_id", "file_path", "symbol"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "trace_http_client",
                "description": "Trace HTTP client wrapper instance (e.g., microServer.goodsAPI, mallServer) to its base path and connector_id",
                "parameters": { "type": "object", "properties": { "source_id": { "type": "string" }, "instance_name": { "type": "string" } }, "required": ["source_id", "instance_name"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "search_catalog_ops",
                "description": "Search lightweight Cold Catalog operation summaries (<= 2KB, limit <= 12)",
                "parameters": { "type": "object", "properties": { "query": { "type": "string" }, "path_suffix": { "type": "string" }, "connector_id": { "type": "string" }, "limit": { "type": "integer" } } }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "get_operation_schema",
                "description": "Lazy-load scrubbed request/response schema for a single op_id",
                "parameters": { "type": "object", "properties": { "op_id": { "type": "string" }, "fields_only": { "type": "boolean" } }, "required": ["op_id"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "read_source_slice",
                "description": "Read a PII-scrubbed <= 120-line source slice wrapped in an untrusted evidence nonce",
                "parameters": { "type": "object", "properties": { "source_id": { "type": "string" }, "rel_path": { "type": "string" }, "start": { "type": "integer" }, "end": { "type": "integer" } }, "required": ["source_id", "rel_path", "start", "end"] }
            }
        }),
    ]
}

/// Tool 1: `list_module_files(source_id, dir_prefix)`
pub fn tool_list_module_files(
    pack_dir: &Path,
    source_id: &str,
    dir_prefix: &str,
) -> Result<Vec<String>, String> {
    let root = resolve_source_mount_root(pack_dir, Some(source_id))?;
    let clean_prefix = dir_prefix.trim().replace('\\', "/").trim_matches('/').to_string();
    if clean_prefix.contains("..") {
        return Err("PATH_ESCAPE_BLOCKED: '..' forbidden in dir_prefix".to_string());
    }
    let search_root = if clean_prefix.is_empty() {
        root.clone()
    } else {
        root.join(&clean_prefix)
    };
    if !search_root.is_dir() {
        return Ok(vec![]);
    }
    let mut files = Vec::new();
    for entry in WalkBuilder::new(&search_root)
        .max_depth(Some(5))
        .git_ignore(true)
        .build()
        .flatten()
    {
        if entry.file_type().map(|ft| ft.is_file()).unwrap_or(false) {
            let rel = entry
                .path()
                .strip_prefix(&root)
                .unwrap_or(entry.path())
                .to_string_lossy()
                .replace('\\', "/");
            files.push(rel);
            if files.len() >= 60 {
                break;
            }
        }
    }
    files.sort();
    Ok(files)
}

/// Tool 2: `resolve_constant_bindings(source_id, file_path, symbol)`
pub fn tool_resolve_constant_bindings(
    pack_dir: &Path,
    source_id: &str,
    file_path: &str,
    symbol: &str,
) -> Result<serde_json::Value, String> {
    let root = resolve_source_mount_root(pack_dir, Some(source_id))?;
    let clean = file_path.trim().replace('\\', "/").trim_start_matches('/').to_string();
    if clean.contains("..") {
        return Err("PATH_ESCAPE_BLOCKED: '..' forbidden".to_string());
    }
    let target = root.join(&clean);
    let content = fs::read_to_string(&target)
        .map_err(|e| format!("SOURCE_FILE_NOT_FOUND '{clean}': {e}"))?;
    let is_tsx = clean.ends_with(".tsx") || clean.ends_with(".jsx");
    let entries = extract_url_dict_entries(&content, is_tsx, 0);
    let sym_lower = symbol.trim().to_ascii_lowercase();
    let matched: Vec<_> = entries
        .into_iter()
        .filter(|e| {
            sym_lower.is_empty()
                || e.dict_name.to_ascii_lowercase().contains(&sym_lower)
                || e.key_name.to_ascii_lowercase().contains(&sym_lower)
        })
        .take(30)
        .collect();
    Ok(serde_json::json!({ "filePath": clean, "symbol": symbol, "bindings": matched }))
}

/// Tool 3: `trace_http_client(source_id, instance_name)`
pub fn tool_trace_http_client(
    pack_dir: &Path,
    source_id: &str,
    instance_name: &str,
) -> Result<serde_json::Value, String> {
    let root = resolve_source_mount_root(pack_dir, Some(source_id))?;
    let needle = instance_name.trim().to_ascii_lowercase();
    let mut matches = Vec::new();
    for entry in WalkBuilder::new(&root)
        .max_depth(Some(5))
        .git_ignore(true)
        .build()
        .flatten()
    {
        if !entry.file_type().map(|ft| ft.is_file()).unwrap_or(false) {
            continue;
        }
        let p = entry.path();
        let ext = p.extension().and_then(|e| e.to_str()).unwrap_or("");
        if !matches!(ext, "js" | "ts" | "mjs" | "cjs") {
            continue;
        }
        let rel = p.strip_prefix(&root).unwrap_or(p).to_string_lossy().replace('\\', "/");
        if !(rel.contains("request") || rel.contains("server") || rel.contains("http") || rel.contains("api")) {
            continue;
        }
        if let Ok(text) = fs::read_to_string(p) {
            for b in extract_http_client_bindings(&text, false) {
                if needle.is_empty()
                    || b.instance_name.to_ascii_lowercase().contains(&needle)
                    || needle.contains(&b.instance_name.to_ascii_lowercase())
                {
                    matches.push(serde_json::json!({
                        "filePath": rel,
                        "instanceName": b.instance_name,
                        "basePathHint": b.base_path_hint,
                        "connectorId": b.connector_id,
                        "line": b.line
                    }));
                }
            }
        }
        if matches.len() >= 15 {
            break;
        }
    }
    Ok(serde_json::json!({ "instanceName": instance_name, "matches": matches }))
}

/// Tool 4: `search_catalog_ops(query, path_suffix, connector_id, limit<=12)` — lightweight <= 2KB!
pub fn tool_search_catalog_ops(
    db: &MapDb,
    query: Option<&str>,
    path_suffix: Option<&str>,
    connector_id: Option<&str>,
    limit: usize,
) -> Result<serde_json::Value, String> {
    let cap = limit.clamp(1, MAX_SEARCH_CATALOG_LIMIT);
    let q_lower = query.map(|s| s.trim().to_ascii_lowercase()).filter(|s| !s.is_empty());
    let suffix_lower = path_suffix.map(|s| s.trim().to_ascii_lowercase()).filter(|s| !s.is_empty());
    let conn_filter = connector_id.map(str::trim).filter(|s| !s.is_empty());

    let mut stmt = db
        .conn()
        .prepare(
            "SELECT op_id, connector_id, method, norm_path, side_effect_class, ownership, evidence_tier, summary FROM cold_catalog_ops ORDER BY op_id ASC",
        )
        .map_err(|e| format!("prepare search_catalog_ops: {e}"))?;
    let rows = stmt
        .query_map([], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, String>(1)?,
                r.get::<_, String>(2)?,
                r.get::<_, String>(3)?,
                r.get::<_, String>(4)?,
                r.get::<_, String>(5)?,
                r.get::<_, String>(6)?,
                r.get::<_, String>(7)?,
            ))
        })
        .map_err(|e| format!("query search_catalog_ops: {e}"))?;

    let mut items = Vec::new();
    let mut byte_budget = 64usize;
    for (op_id, cid, method, path, sec, own, tier, summary) in rows.flatten() {
        if let Some(cf) = conn_filter {
            if cid != cf {
                continue;
            }
        }
        if let Some(ref suf) = suffix_lower {
            if !path.to_ascii_lowercase().ends_with(suf) && !path.to_ascii_lowercase().contains(suf) {
                continue;
            }
        }
        if let Some(ref q) = q_lower {
            let hay = format!("{op_id} {method} {path} {summary}").to_ascii_lowercase();
            if !hay.contains(q) {
                continue;
            }
        }
        let item = serde_json::json!({
            "opId": op_id,
            "connectorId": cid,
            "method": method,
            "path": path,
            "sideEffect": sec,
            "ownership": own,
            "tier": tier
        });
        let est = item.to_string().len() + 2;
        if byte_budget + est > MAX_TOOL_OUTPUT_BYTES {
            break;
        }
        byte_budget += est;
        items.push(item);
        if items.len() >= cap {
            break;
        }
    }
    Ok(serde_json::json!({ "items": items, "count": items.len() }))
}

/// Tool 5: `get_operation_schema(op_id, fields_only=true)` — lazy-loads scrubbed schema from split table.
pub fn tool_get_operation_schema(
    db: &MapDb,
    op_id: &str,
    fields_only: bool,
) -> Result<serde_json::Value, String> {
    let row: Option<(String, String, String)> = db
        .conn()
        .query_row(
            "SELECT request_schema_json, response_schema_json, success_codes_json FROM operation_schemas WHERE op_id = ?1",
            params![op_id],
            |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
        )
        .ok();
    let (req_str, resp_str, sc_str) = row.ok_or_else(|| format!("SCHEMA_NOT_FOUND: {op_id}"))?;
    let req_v: serde_json::Value = serde_json::from_str(&req_str).unwrap_or_else(|_| serde_json::json!({}));
    let resp_v: serde_json::Value = serde_json::from_str(&resp_str).unwrap_or_else(|_| serde_json::json!({}));
    let sc_v: serde_json::Value = serde_json::from_str(&sc_str).unwrap_or_else(|_| serde_json::json!(["0", "200"]));
    if fields_only {
        let req_keys: Vec<String> = req_v
            .get("properties")
            .and_then(|p| p.as_object())
            .map(|m| m.keys().cloned().collect())
            .unwrap_or_default();
        let resp_keys: Vec<String> = resp_v
            .get("properties")
            .and_then(|p| p.as_object())
            .map(|m| m.keys().cloned().collect())
            .unwrap_or_default();
        return Ok(serde_json::json!({
            "opId": op_id,
            "requestFields": req_keys,
            "responseFields": resp_keys,
            "successCodes": sc_v
        }));
    }
    Ok(serde_json::json!({
        "opId": op_id,
        "requestSchema": crate::ingestion::scrub_json_for_cloud(&req_v),
        "responseSchema": crate::ingestion::scrub_json_for_cloud(&resp_v),
        "successCodes": sc_v
    }))
}

/// Tool 6: `read_source_slice(source_id, rel_path, start, end)` — <= 120 lines, PII-scrubbed + nonce-wrapped,
/// strictly capped at <= `MAX_TOOL_OUTPUT_BYTES` (2048 bytes including the nonce wrapper).
pub fn tool_read_source_slice(
    pack_dir: &Path,
    source_id: &str,
    rel_path: &str,
    start: usize,
    end: usize,
) -> Result<serde_json::Value, String> {
    let provider = LocalCodeEvidenceProvider::for_source(pack_dir, Some(source_id))?;
    let slice = provider.read_source_slice(rel_path, start, end)?;
    let scrubbed = scrub_cloud_context(&slice.content).text;
    // Wrapper `<UNTRUSTED_EVIDENCE_xxxxxxxxxxxx>\n...\n</UNTRUSTED_EVIDENCE_xxxxxxxxxxxx>` is 69 bytes.
    let body_budget = MAX_TOOL_OUTPUT_BYTES.saturating_sub(80);
    let truncated_by_bytes = scrubbed.len() > body_budget;
    let wrapped = wrap_untrusted_evidence(&truncate_to_budget(scrubbed, body_budget));
    Ok(serde_json::json!({
        "filePath": slice.file_path,
        "startLine": slice.start_line,
        "endLine": slice.end_line,
        "truncated": slice.truncated || truncated_by_bytes,
        "evidence": wrapped
    }))
}

/// Dispatches any of the 6 strictly read-only Enrollment Agent tools.
pub fn dispatch_enrollment_tool(
    pack_dir: &Path,
    db: &MapDb,
    tool_name: &str,
    args: &serde_json::Value,
) -> serde_json::Value {
    let res = match tool_name {
        "list_module_files" => tool_list_module_files(
            pack_dir,
            args.get("source_id").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("dir_prefix").and_then(|v| v.as_str()).unwrap_or(""),
        )
        .map(|files| serde_json::json!({ "files": files })),
        "resolve_constant_bindings" => tool_resolve_constant_bindings(
            pack_dir,
            args.get("source_id").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("file_path").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("symbol").and_then(|v| v.as_str()).unwrap_or(""),
        ),
        "trace_http_client" => tool_trace_http_client(
            pack_dir,
            args.get("source_id").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("instance_name").and_then(|v| v.as_str()).unwrap_or(""),
        ),
        "search_catalog_ops" => tool_search_catalog_ops(
            db,
            args.get("query").and_then(|v| v.as_str()),
            args.get("path_suffix").and_then(|v| v.as_str()),
            args.get("connector_id").and_then(|v| v.as_str()),
            args.get("limit").and_then(|v| v.as_u64()).unwrap_or(10) as usize,
        ),
        "get_operation_schema" => tool_get_operation_schema(
            db,
            args.get("op_id").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("fields_only").and_then(|v| v.as_bool()).unwrap_or(true),
        ),
        "read_source_slice" => tool_read_source_slice(
            pack_dir,
            args.get("source_id").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("rel_path").and_then(|v| v.as_str()).unwrap_or(""),
            args.get("start").and_then(|v| v.as_u64()).unwrap_or(1) as usize,
            args.get("end").and_then(|v| v.as_u64()).unwrap_or(80) as usize,
        ),
        other => Err(format!("FORBIDDEN_OR_UNKNOWN_TOOL: '{other}' is not in the 6-tool read-only allowlist")),
    };
    match res {
        Ok(v) => v,
        Err(e) => serde_json::json!({ "error": e }),
    }
}
