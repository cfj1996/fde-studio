//! HAR 1.2 & multi-line cURL whitelist schema extractor (Spec Kit 006 · FR-002 / T013).
//!
//! Security invariant:
//! - Headers keep ONLY an explicit allowlist (`Content-Type`, `Accept`).
//!   All `Authorization`, `Cookie`, `Set-Cookie`, `x-c3-token`, signature headers are dropped.
//! - Query params, JSON request bodies, and JSON response bodies have ALL real scalar values
//!   recursively stripped into pure JSON Schema type skeletons (zero PII / real business values persisted).

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::path::Path;

use crate::code_graph::normalize_http_path;
use crate::map_db::{
    compute_operation_contract_hash, now_rfc3339, sync_connector_operations_yaml, MapDb,
    OperationIR, SourceRef,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ImportTrafficRequest {
    pub pack_dir: String,
    pub connector_id: String,
    pub format: String,
    pub raw_content: String,
    pub source_name: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ImportTrafficResponse {
    pub source_id: String,
    pub imported_count: usize,
    pub merged_count: usize,
    pub skipped_static_assets: usize,
    pub scrubbed_headers_dropped: usize,
    pub operations: Vec<OperationIR>,
}

struct ParsedTrafficCall {
    method: String,
    norm_path: String,
    encoding: String,
    request_schema: serde_json::Value,
    response_schema: serde_json::Value,
    success_codes: Vec<String>,
    dropped_headers: usize,
}

fn is_static_asset_path(path: &str) -> bool {
    let base = path.split('?').next().unwrap_or(path).to_ascii_lowercase();
    [
        ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".css", ".js", ".mjs", ".map",
        ".woff", ".woff2", ".ttf", ".eot", ".mp4", ".mp3", ".pdf",
    ]
    .iter()
    .any(|ext| base.ends_with(ext))
}

fn is_allowed_header(name: &str) -> bool {
    matches!(name.trim().to_ascii_lowercase().as_str(), "content-type" | "accept")
}

/// Recursively strips ALL scalar business values into a pure JSON Schema skeleton.
pub fn strip_to_type_skeleton(val: &serde_json::Value) -> serde_json::Value {
    match val {
        serde_json::Value::Null => serde_json::json!({ "type": "null" }),
        serde_json::Value::Bool(_) => serde_json::json!({ "type": "boolean" }),
        serde_json::Value::Number(n) => {
            let t = if n.is_i64() || n.is_u64() { "integer" } else { "number" };
            serde_json::json!({ "type": t })
        }
        serde_json::Value::String(_) => serde_json::json!({ "type": "string" }),
        serde_json::Value::Array(items) => {
            let item = items.first().map(strip_to_type_skeleton).unwrap_or_else(|| serde_json::json!({ "type": "any" }));
            serde_json::json!({ "type": "array", "items": item })
        }
        serde_json::Value::Object(map) => {
            let mut props: BTreeMap<String, serde_json::Value> = BTreeMap::new();
            for (k, v) in map {
                let safe_key = if super::scrub::is_dynamic_pii_object_key(k) {
                    "<dynamic_key>".to_string()
                } else {
                    k.clone()
                };
                props.insert(safe_key, strip_to_type_skeleton(v));
            }
            serde_json::json!({
                "type": "object",
                "properties": props.into_iter().collect::<serde_json::Map<String, serde_json::Value>>()
            })
        }
    }
}

fn extract_business_code(resp_val: &serde_json::Value) -> Option<String> {
    let obj = resp_val.as_object()?;
    for key in ["code", "errcode", "errCode", "statusCode", "retCode"] {
        if let Some(v) = obj.get(key) {
            if let Some(s) = v.as_str() {
                if s.len() <= 16 && s.chars().all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-') {
                    return Some(s.to_string());
                }
            } else if let Some(n) = v.as_i64() {
                return Some(n.to_string());
            }
        }
    }
    None
}

fn merge_schema_skeletons(a: &serde_json::Value, b: &serde_json::Value) -> serde_json::Value {
    match (a.get("properties").and_then(|v| v.as_object()), b.get("properties").and_then(|v| v.as_object())) {
        (Some(pa), Some(pb)) => {
            let mut merged = BTreeMap::new();
            for (k, v) in pa {
                merged.insert(k.clone(), v.clone());
            }
            for (k, v) in pb {
                merged
                    .entry(k.clone())
                    .and_modify(|existing| *existing = merge_schema_skeletons(existing, v))
                    .or_insert_with(|| v.clone());
            }
            serde_json::json!({
                "type": "object",
                "properties": merged.into_iter().collect::<serde_json::Map<String, serde_json::Value>>()
            })
        }
        (Some(_), None) => a.clone(),
        (None, Some(_)) => b.clone(),
        (None, None) => {
            if a.is_object() && !a.as_object().map(|m| m.is_empty()).unwrap_or(true) {
                a.clone()
            } else {
                b.clone()
            }
        }
    }
}

fn parse_query_skeleton(raw_url: &str) -> serde_json::Value {
    let mut props = serde_json::Map::new();
    if let Ok(parsed) = url::Url::parse(raw_url) {
        for (k, _) in parsed.query_pairs() {
            if !k.trim().is_empty() {
                props.insert(k.into_owned(), serde_json::json!({ "type": "string" }));
            }
        }
    } else if let Some((_, q)) = raw_url.split_once('?') {
        for pair in q.split('&') {
            if let Some((k, _)) = pair.split_once('=') {
                if !k.trim().is_empty() {
                    props.insert(k.trim().to_string(), serde_json::json!({ "type": "string" }));
                }
            }
        }
    }
    if props.is_empty() {
        serde_json::json!({})
    } else {
        serde_json::json!({ "type": "object", "properties": props })
    }
}

fn infer_encoding(content_type: &str, method: &str) -> String {
    let ct = content_type.to_ascii_lowercase();
    if ct.contains("multipart/form-data") {
        "multipart".to_string()
    } else if ct.contains("application/x-www-form-urlencoded") {
        "form".to_string()
    } else if matches!(method, "GET" | "HEAD" | "OPTIONS") && ct.is_empty() {
        "query".to_string()
    } else {
        "json".to_string()
    }
}

fn parse_har_calls(raw: &str) -> Result<(Vec<ParsedTrafficCall>, usize), String> {
    let doc: serde_json::Value =
        serde_json::from_str(raw).map_err(|e| format!("INVALID_HAR_PAYLOAD: {e}"))?;
    let entries = doc
        .get("log")
        .and_then(|l| l.get("entries"))
        .and_then(|e| e.as_array())
        .ok_or_else(|| "INVALID_HAR_PAYLOAD: missing log.entries array".to_string())?;

    let mut calls = Vec::new();
    let mut skipped_static = 0usize;

    for entry in entries {
        let Some(req) = entry.get("request") else {
            continue;
        };
        let method = req
            .get("method")
            .and_then(|v| v.as_str())
            .unwrap_or("GET")
            .trim()
            .to_ascii_uppercase();
        let raw_url = req.get("url").and_then(|v| v.as_str()).unwrap_or("").trim();
        if raw_url.is_empty() {
            continue;
        }
        let path_part = url::Url::parse(raw_url)
            .map(|u| u.path().to_string())
            .unwrap_or_else(|_| raw_url.split('?').next().unwrap_or(raw_url).to_string());
        if is_static_asset_path(&path_part) {
            skipped_static += 1;
            continue;
        }
        let norm_path = normalize_http_path(&path_part);
        if norm_path == "/" {
            continue;
        }

        let mut content_type = String::new();
        let mut dropped_headers = 0usize;
        if let Some(headers) = req.get("headers").and_then(|v| v.as_array()) {
            for h in headers {
                let hname = h.get("name").and_then(|v| v.as_str()).unwrap_or("");
                if is_allowed_header(hname) {
                    if hname.eq_ignore_ascii_case("content-type") {
                        content_type = h.get("value").and_then(|v| v.as_str()).unwrap_or("").to_string();
                    }
                } else if !hname.is_empty() {
                    dropped_headers += 1;
                }
            }
        }
        if let Some(resp_headers) = entry
            .get("response")
            .and_then(|r| r.get("headers"))
            .and_then(|v| v.as_array())
        {
            for h in resp_headers {
                let hname = h.get("name").and_then(|v| v.as_str()).unwrap_or("");
                if !hname.is_empty() && !is_allowed_header(hname) {
                    dropped_headers += 1;
                }
            }
        }

        let query_schema = parse_query_skeleton(raw_url);
        let body_schema = req
            .get("postData")
            .and_then(|p| p.get("text"))
            .and_then(|v| v.as_str())
            .and_then(|txt| serde_json::from_str::<serde_json::Value>(txt).ok())
            .map(|val| strip_to_type_skeleton(&val))
            .unwrap_or_else(|| serde_json::json!({}));
        let request_schema = merge_schema_skeletons(&query_schema, &body_schema);

        let mut response_schema = serde_json::json!({});
        let mut success_codes = Vec::new();
        if let Some(resp_text) = entry
            .get("response")
            .and_then(|r| r.get("content"))
            .and_then(|c| c.get("text"))
            .and_then(|v| v.as_str())
        {
            if let Ok(resp_val) = serde_json::from_str::<serde_json::Value>(resp_text) {
                if let Some(code) = extract_business_code(&resp_val) {
                    success_codes.push(code);
                }
                response_schema = strip_to_type_skeleton(&resp_val);
            }
        }
        if success_codes.is_empty() {
            let http_status = entry
                .get("response")
                .and_then(|r| r.get("status"))
                .and_then(|s| s.as_i64())
                .unwrap_or(200);
            success_codes.push(http_status.to_string());
        }

        calls.push(ParsedTrafficCall {
            encoding: infer_encoding(&content_type, &method),
            method,
            norm_path,
            request_schema,
            response_schema,
            success_codes,
            dropped_headers,
        });
    }

    Ok((calls, skipped_static))
}

fn tokenize_shell_words(input: &str) -> Vec<String> {
    let joined = input.replace("\\\r\n", " ").replace("\\\n", " ");
    let mut tokens = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    let mut chars = joined.chars().peekable();
    while let Some(ch) = chars.next() {
        match quote {
            Some(q) if ch == q => quote = None,
            Some(_) => cur.push(ch),
            None if ch == '\'' || ch == '"' => quote = Some(ch),
            None if ch.is_whitespace() => {
                if !cur.is_empty() {
                    tokens.push(std::mem::take(&mut cur));
                }
            }
            None => cur.push(ch),
        }
    }
    if !cur.is_empty() {
        tokens.push(cur);
    }
    tokens
}

fn parse_curl_calls(raw: &str) -> Result<(Vec<ParsedTrafficCall>, usize), String> {
    let tokens = tokenize_shell_words(raw);
    if tokens.is_empty() || !tokens.iter().any(|t| t == "curl") {
        return Err("INVALID_CURL_SYNTAX: expected curl command".to_string());
    }
    let mut method: Option<String> = None;
    let mut raw_url: Option<String> = None;
    let mut content_type = String::new();
    let mut dropped_headers = 0usize;
    let mut body_raw: Option<String> = None;

    let mut i = 0usize;
    while i < tokens.len() {
        match tokens[i].as_str() {
            "-X" | "--request" if i + 1 < tokens.len() => {
                method = Some(tokens[i + 1].trim().to_ascii_uppercase());
                i += 2;
            }
            "-H" | "--header" if i + 1 < tokens.len() => {
                let hdr = &tokens[i + 1];
                if let Some((k, v)) = hdr.split_once(':') {
                    if is_allowed_header(k) {
                        if k.trim().eq_ignore_ascii_case("content-type") {
                            content_type = v.trim().to_string();
                        }
                    } else {
                        dropped_headers += 1;
                    }
                }
                i += 2;
            }
            "-b" | "--cookie" | "-u" | "--user" if i + 1 < tokens.len() => {
                dropped_headers += 1;
                i += 2;
            }
            "-d" | "--data" | "--data-raw" | "--data-binary" if i + 1 < tokens.len() => {
                body_raw = Some(tokens[i + 1].clone());
                i += 2;
            }
            tok if tok.starts_with("http://") || tok.starts_with("https://") => {
                raw_url = Some(tok.to_string());
                i += 1;
            }
            _ => i += 1,
        }
    }

    let Some(url_str) = raw_url else {
        return Err("INVALID_CURL_SYNTAX: missing HTTP URL".to_string());
    };
    let path_part = url::Url::parse(&url_str)
        .map(|u| u.path().to_string())
        .unwrap_or_else(|_| url_str.clone());
    if is_static_asset_path(&path_part) {
        return Ok((vec![], 1));
    }
    let eff_method = method.unwrap_or_else(|| if body_raw.is_some() { "POST".into() } else { "GET".into() });
    let query_schema = parse_query_skeleton(&url_str);
    let body_schema = body_raw
        .as_deref()
        .and_then(|b| serde_json::from_str::<serde_json::Value>(b).ok())
        .map(|v| strip_to_type_skeleton(&v))
        .unwrap_or_else(|| serde_json::json!({}));

    Ok((
        vec![ParsedTrafficCall {
            encoding: infer_encoding(&content_type, &eff_method),
            method: eff_method,
            norm_path: normalize_http_path(&path_part),
            request_schema: merge_schema_skeletons(&query_schema, &body_schema),
            response_schema: serde_json::json!({}),
            success_codes: vec!["200".into()],
            dropped_headers,
        }],
        0,
    ))
}

fn slugify_op_key(method: &str, norm_path: &str) -> String {
    let mut parts: Vec<String> = norm_path
        .split('/')
        .filter(|s| !s.is_empty() && !s.starts_with('{'))
        .map(|s| {
            s.chars()
                .filter(|c| c.is_ascii_alphanumeric() || *c == '_')
                .collect::<String>()
                .to_ascii_lowercase()
        })
        .filter(|s| !s.is_empty())
        .collect();
    if parts.is_empty() {
        parts.push("root".to_string());
    }
    format!("{}_{}", method.to_ascii_lowercase(), parts.join("_"))
}

pub fn import_traffic_core(req: &ImportTrafficRequest) -> Result<ImportTrafficResponse, String> {
    if req.raw_content.len() > 4 * 1024 * 1024 {
        return Err("TRAFFIC_PAYLOAD_TOO_LARGE: raw traffic exceeds 4 MiB safety limit".to_string());
    }
    let fmt = req.format.trim().to_ascii_lowercase();
    let (calls, skipped_static_assets) = match fmt.as_str() {
        "har" => parse_har_calls(&req.raw_content)?,
        "curl" => parse_curl_calls(&req.raw_content)?,
        _ => return Err(format!("INVALID_TRAFFIC_FORMAT: unsupported '{}'", req.format)),
    };
    if calls.is_empty() {
        return Err("EMPTY_TRAFFIC_AFTER_FILTER: no API calls found after filtering static assets".to_string());
    }

    let mut grouped: BTreeMap<(String, String), ParsedTrafficCall> = BTreeMap::new();
    let mut merged_count = 0usize;
    let mut scrubbed_headers_dropped = 0usize;

    for call in calls {
        scrubbed_headers_dropped += call.dropped_headers;
        let key = (call.method.clone(), call.norm_path.clone());
        if let Some(existing) = grouped.get_mut(&key) {
            merged_count += 1;
            existing.request_schema = merge_schema_skeletons(&existing.request_schema, &call.request_schema);
            existing.response_schema = merge_schema_skeletons(&existing.response_schema, &call.response_schema);
            for sc in call.success_codes {
                if !existing.success_codes.contains(&sc) {
                    existing.success_codes.push(sc);
                }
            }
        } else {
            grouped.insert(key, call);
        }
    }

    let source_hash = hex::encode(Sha256::digest(
        format!("{}:{}:{}", req.connector_id, req.source_name, grouped.len()).as_bytes(),
    ));
    let source_id = format!("src_traffic_{}", &source_hash[..12]);
    let now = now_rfc3339();

    let pack_dir = Path::new(&req.pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;
    let mut operations = Vec::new();

    for ((method, norm_path), call) in grouped {
        let mutation = !matches!(method.as_str(), "GET" | "HEAD" | "OPTIONS");
        let slug = slugify_op_key(&method, &norm_path);
        let op_id = format!("{}::{}", req.connector_id.trim(), slug);
        let mut op = OperationIR {
            op_id,
            connector_id: req.connector_id.trim().to_string(),
            method,
            norm_path,
            encoding: call.encoding,
            mutation,
            success_codes: call.success_codes,
            request_schema: call.request_schema,
            response_schema: call.response_schema,
            contract_hash: String::new(),
            evidence_tier: "source_confirmed".to_string(),
            upstream_stale: false,
            source_refs: vec![SourceRef {
                kind: fmt.clone(),
                locator: req.source_name.clone(),
                anchor: None,
            }],
            updated_at: now.clone(),
        };
        op.contract_hash = compute_operation_contract_hash(&op);
        let saved = db.upsert_operation_ir(&op)?;
        operations.push(saved);
    }
    sync_connector_operations_yaml(pack_dir, req.connector_id.trim(), &operations)?;

    Ok(ImportTrafficResponse {
        source_id,
        imported_count: operations.len(),
        merged_count,
        skipped_static_assets,
        scrubbed_headers_dropped,
        operations,
    })
}
