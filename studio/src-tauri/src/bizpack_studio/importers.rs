use regex::Regex;
use serde_json::Value as JsonValue;
use std::collections::{BTreeMap, BTreeSet};

use crate::bizpack_studio::types::{
    BizOperationDraft, BizRequestDraft, ImportDraftBundle, ScopeItem,
};
use crate::bizpack_studio::workspace::slugify_id;

pub fn is_sensitive_header(name: &str) -> bool {
    let lower = name.trim().to_ascii_lowercase();
    matches!(
        lower.as_str(),
        "authorization" | "proxy-authorization" | "cookie" | "set-cookie"
            | "x-c3-token" | "x-api-key" | "x-auth-token" | "x-access-token"
            | "x-csrf-token" | "x-xsrf-token" | "api-key" | "apikey"
    ) || lower.ends_with("-token") || lower.ends_with("_token")
        || lower.ends_with("-secret") || lower.ends_with("_secret")
        || lower.contains("authorization") || lower.contains("cookie")
}

pub fn import_routes(content: &str, format: &str) -> Result<Vec<ScopeItem>, String> {
    let trimmed = content.trim();
    if trimmed.is_empty() { return Err("Route content is empty".into()); }
    let fmt = format.trim().to_ascii_lowercase();
    let use_json = fmt == "json" || (fmt != "vue" && fmt != "react" && (trimmed.starts_with('[') || trimmed.starts_with('{')));
    let items = if use_json { parse_json_menu_tree(trimmed)? } else { parse_js_ts_routes(trimmed)? };
    if items.is_empty() { return Err("No routes or menu entries found in input".into()); }
    Ok(dedupe_scopes(items))
}

fn parse_json_menu_tree(text: &str) -> Result<Vec<ScopeItem>, String> {
    let root: JsonValue = serde_json::from_str(text).or_else(|_| serde_yaml::from_str(text))
        .map_err(|e| format!("Failed to parse menu JSON/YAML: {e}"))?;
    let mut out = Vec::new();
    let nodes: Vec<&JsonValue> = if let Some(arr) = root.as_array() {
        arr.iter().collect()
    } else if let Some(arr) = ["routes", "menus", "items", "children", "data"]
        .iter().find_map(|k| root.get(*k).and_then(|v| v.as_array()))
    {
        arr.iter().collect()
    } else if root.is_object() { vec![&root] } else { vec![] };
    for node in nodes { collect_menu_node(node, "", &mut out); }
    Ok(out)
}

fn collect_menu_node(node: &JsonValue, prefix: &str, out: &mut Vec<ScopeItem>) {
    let label = node.get("meta").and_then(|m| m.get("title")).and_then(|v| v.as_str())
        .or_else(|| ["title", "label", "menu", "name"].iter().find_map(|k| node.get(*k).and_then(|v| v.as_str())))
        .unwrap_or("").trim();
    let path = node.get("path").and_then(|v| v.as_str()).map(|s| s.trim().to_string());
    let menu = match (prefix.is_empty(), label.is_empty()) {
        (true, false) => label.to_string(),
        (false, false) => format!("{prefix}/{label}"),
        (false, true) => prefix.to_string(),
        (true, true) => path.clone().unwrap_or_default(),
    };
    if let Some(kids) = node.get("children").or_else(|| node.get("items")).and_then(|v| v.as_array()) {
        if !kids.is_empty() {
            for kid in kids { collect_menu_node(kid, &menu, out); }
            return;
        }
    }
    if !menu.is_empty() {
        let raw_id = node.get("id").or_else(|| node.get("name")).and_then(|v| v.as_str()).unwrap_or(&menu);
        let status = node.get("status").and_then(|v| v.as_str()).unwrap_or("in_scope").into();
        out.push(ScopeItem {
            id: slugify_id(raw_id).replace('-', "_"), menu, path, status,
            phase: Some(1), fallback_note: None, legacy_page_path: None, object_ids: vec![],
        });
    }
}

fn parse_js_ts_routes(text: &str) -> Result<Vec<ScopeItem>, String> {
    let mut out = Vec::new();
    let path_re = Regex::new(r"\bpath\s*:\s*['\x22]([^'\x22]+)['\x22]").map_err(|e| e.to_string())?;
    let name_re = Regex::new(r"\bname\s*:\s*['\x22]([^'\x22]+)['\x22]").map_err(|e| e.to_string())?;
    let title_re = Regex::new(r"\btitle\s*:\s*['\x22]([^'\x22]+)['\x22]").map_err(|e| e.to_string())?;
    for block in extract_route_object_blocks(text) {
        let Some(path) = path_re.captures(block).and_then(|c| c.get(1)).map(|m| m.as_str().trim()) else {
            continue;
        };
        if path.is_empty() { continue; }
        let name = name_re.captures(block).and_then(|c| c.get(1)).map(|m| m.as_str().trim());
        let title = title_re.captures(block).and_then(|c| c.get(1)).map(|m| m.as_str().trim());
        out.push(ScopeItem {
            id: slugify_id(name.unwrap_or(path)).replace('-', "_"),
            menu: title.or(name).unwrap_or(path).into(),
            path: Some(path.into()), status: "in_scope".into(), phase: Some(1),
            fallback_note: None, legacy_page_path: None, object_ids: vec![],
        });
    }
    let jsx_re = Regex::new(r#"<Route\b[^>]*\bpath\s*=\s*['"]([^'"]+)['"][^>]*/?>"#).map_err(|e| e.to_string())?;
    for cap in jsx_re.captures_iter(text) {
        let path = cap.get(1).map(|m| m.as_str().trim()).unwrap_or("");
        if !path.is_empty() {
            out.push(ScopeItem {
                id: slugify_id(path).replace('-', "_"), menu: path.into(),
                path: Some(path.into()), status: "in_scope".into(), phase: Some(1),
                fallback_note: None, legacy_page_path: None, object_ids: vec![],
            });
        }
    }
    Ok(out)
}

fn extract_route_object_blocks(text: &str) -> Vec<&str> {
    let mut blocks = Vec::new();
    let bytes = text.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'{' {
            let mut depth = 0usize;
            let mut end = None;
            for (j, &b) in bytes.iter().enumerate().skip(i) {
                match b {
                    b'{' => depth += 1,
                    b'}' => {
                        depth = depth.saturating_sub(1);
                        if depth == 0 { end = Some(j); break; }
                    }
                    _ => {}
                }
            }
            if let Some(e) = end {
                let slice = &text[i..=e];
                if slice.contains("path") && !slice.contains("children") {
                    blocks.push(slice);
                    i = e + 1;
                    continue;
                }
            }
        }
        i += 1;
    }
    blocks
}

fn dedupe_scopes(items: Vec<ScopeItem>) -> Vec<ScopeItem> {
    let mut seen = BTreeSet::new();
    items.into_iter().filter(|i| seen.insert(format!("{}:{}", i.id, i.path.as_deref().unwrap_or("")))).collect()
}

pub fn import_openapi(content: &str) -> Result<ImportDraftBundle, String> {
    let doc: JsonValue = serde_json::from_str(content).or_else(|_| serde_yaml::from_str(content))
        .map_err(|e| format!("Invalid OpenAPI JSON/YAML: {e}"))?;
    let paths = doc.get("paths").and_then(|v| v.as_object())
        .ok_or_else(|| "OpenAPI document missing 'paths' object".to_string())?;
    let (mut requests, mut operations, mut stripped) = (Vec::new(), Vec::new(), BTreeSet::new());
    for (raw_path, path_item) in paths {
        let Some(methods) = path_item.as_object() else { continue };
        for method in ["get", "post", "put", "patch", "delete"] {
            if let Some(op_obj) = methods.get(method) {
                let (req, op) = build_openapi_drafts(raw_path, method, op_obj, &mut stripped);
                requests.push(req);
                operations.push(op);
            }
        }
    }
    Ok(ImportDraftBundle {
        source_format: "openapi".into(), requests, operations,
        stripped_headers: stripped.into_iter().collect(), warnings: vec![],
    })
}

fn build_openapi_drafts(
    path: &str, method: &str, op_obj: &JsonValue, stripped: &mut BTreeSet<String>,
) -> (BizRequestDraft, BizOperationDraft) {
    let upper = method.to_ascii_uppercase();
    let effect = method_to_effect(&upper);
    let op_id = op_obj.get("operationId").and_then(|v| v.as_str())
        .map(|s| slugify_id(s).replace('-', "_"))
        .unwrap_or_else(|| format!("{}_{}", method, slugify_id(path).replace('-', "_")));
    let req_id = format!("imported.{op_id}");
    let title = op_obj.get("summary").and_then(|v| v.as_str()).unwrap_or(&op_id);
    let (mut path_params, mut query, mut headers) = (BTreeMap::new(), BTreeMap::new(), BTreeMap::new());
    for p in op_obj.get("parameters").and_then(|v| v.as_array()).into_iter().flatten() {
        let pname = p.get("name").and_then(|v| v.as_str()).unwrap_or("").trim();
        let loc = p.get("in").and_then(|v| v.as_str()).unwrap_or("");
        if pname.is_empty() { continue; }
        match loc {
            "path" => { path_params.insert(pname.into(), format!("params.{pname}")); }
            "query" => { query.insert(pname.into(), format!("params.{pname}")); }
            "header" if is_sensitive_header(pname) => { stripped.insert(pname.to_ascii_lowercase()); }
            "header" => { headers.insert(pname.into(), format!("params.{pname}")); }
            _ => {}
        }
    }
    let body_fields: BTreeMap<String, String> = op_obj
        .pointer("/requestBody/content/application~1json/schema/properties")
        .and_then(|p| p.as_object()).into_iter().flatten()
        .map(|(k, _)| (k.clone(), format!("params.{k}"))).collect();
    let req = BizRequestDraft {
        id: req_id.clone(), effect: effect.into(), method: upper.clone(), path: path.into(),
        content_type: (!body_fields.is_empty()).then(|| "json".into()),
        path_params, query, headers, body_fields, evidence: vec![],
    };
    let op = build_operation_for_request(&req_id, &upper, path, title, effect);
    (req, op)
}

pub fn import_har_or_curl(content: &str) -> Result<ImportDraftBundle, String> {
    let trimmed = content.trim();
    if trimmed.is_empty() { return Err("HAR or curl content is empty".into()); }
    if trimmed.starts_with('{') { parse_har(trimmed) } else { parse_curl(trimmed) }
}

fn parse_har(content: &str) -> Result<ImportDraftBundle, String> {
    let root: JsonValue = serde_json::from_str(content).map_err(|e| format!("Invalid HAR JSON: {e}"))?;
    let entries = root.pointer("/log/entries").and_then(|e| e.as_array())
        .ok_or_else(|| "HAR JSON missing 'log.entries' array".to_string())?;
    let (mut requests, mut operations, mut stripped) = (Vec::new(), Vec::new(), BTreeSet::new());
    for (idx, entry) in entries.iter().enumerate() {
        let Some(req_val) = entry.get("request") else { continue };
        let method = req_val.get("method").and_then(|v| v.as_str()).unwrap_or("GET").to_ascii_uppercase();
        let (path, mut query) = split_url_path_and_query(req_val.get("url").and_then(|v| v.as_str()).unwrap_or("/"));
        for q in req_val.get("queryString").and_then(|v| v.as_array()).into_iter().flatten() {
            if let Some(n) = q.get("name").and_then(|v| v.as_str()) { query.insert(n.into(), format!("params.{n}")); }
        }
        let mut headers = BTreeMap::new();
        for h in req_val.get("headers").and_then(|v| v.as_array()).into_iter().flatten() {
            let (name, val) = (h.get("name").and_then(|v| v.as_str()).unwrap_or("").trim(), h.get("value").and_then(|v| v.as_str()).unwrap_or("").trim());
            if name.is_empty() || name.starts_with(':') { continue; }
            if is_sensitive_header(name) { stripped.insert(name.to_ascii_lowercase()); }
            else { headers.insert(name.into(), val.into()); }
        }
        let body_fields = req_val.pointer("/postData/text").and_then(|v| v.as_str()).map(extract_json_body_keys).unwrap_or_default();
        let effect = method_to_effect(&method);
        let req_id = format!("har.{}_{}_{}", method.to_ascii_lowercase(), slugify_id(&path).replace('-', "_"), idx + 1);
        requests.push(BizRequestDraft {
            id: req_id.clone(), effect: effect.into(), method: method.clone(), path: path.clone(),
            content_type: (!body_fields.is_empty()).then(|| "json".into()),
            path_params: BTreeMap::new(), query, headers, body_fields, evidence: vec![],
        });
        operations.push(build_operation_for_request(&req_id, &method, &path, &format!("{method} {path}"), effect));
    }
    Ok(ImportDraftBundle {
        source_format: "har".into(), requests, operations,
        stripped_headers: stripped.into_iter().collect(), warnings: vec![],
    })
}

fn parse_curl(content: &str) -> Result<ImportDraftBundle, String> {
    let tokens = shell_split(&content.replace("\\\r\n", " ").replace("\\\n", " "));
    let (mut method, mut raw_url, mut body_raw) = (None, None, None);
    let (mut headers, mut stripped, mut i) = (BTreeMap::new(), BTreeSet::new(), 0);
    while i < tokens.len() {
        match tokens[i].as_str() {
            "-X" | "--request" if i + 1 < tokens.len() => { i += 1; method = Some(tokens[i].to_ascii_uppercase()); }
            "-H" | "--header" if i + 1 < tokens.len() => {
                i += 1;
                if let Some((k, v)) = tokens[i].split_once(':') {
                    let key = k.trim();
                    if is_sensitive_header(key) { stripped.insert(key.to_ascii_lowercase()); }
                    else if !key.is_empty() { headers.insert(key.into(), v.trim().into()); }
                }
            }
            "-b" | "--cookie" if i + 1 < tokens.len() => { i += 1; stripped.insert("cookie".into()); }
            "-u" | "--user" if i + 1 < tokens.len() => { i += 1; stripped.insert("authorization".into()); }
            "-d" | "--data" | "--data-raw" | "--data-binary" | "--data-urlencode" if i + 1 < tokens.len() => {
                i += 1; body_raw = Some(tokens[i].clone());
            }
            s if s.starts_with("http://") || s.starts_with("https://") || s.starts_with('/') => raw_url = Some(s.to_string()),
            _ => {}
        }
        i += 1;
    }
    let url_str = raw_url.ok_or_else(|| "No URL found in curl command".to_string())?;
    let final_method = method.unwrap_or_else(|| if body_raw.is_some() { "POST".into() } else { "GET".into() });
    let (path, query) = split_url_path_and_query(&url_str);
    let body_fields = body_raw.as_deref().map(extract_json_body_keys).unwrap_or_default();
    let effect = method_to_effect(&final_method);
    let req_id = format!("curl.{}_{}", final_method.to_ascii_lowercase(), slugify_id(&path).replace('-', "_"));
    let req = BizRequestDraft {
        id: req_id.clone(), effect: effect.into(), method: final_method.clone(), path: path.clone(),
        content_type: (!body_fields.is_empty()).then(|| "json".into()),
        path_params: BTreeMap::new(), query, headers, body_fields, evidence: vec![],
    };
    let op = build_operation_for_request(&req_id, &final_method, &path, &format!("{final_method} {path}"), effect);
    Ok(ImportDraftBundle {
        source_format: "curl".into(), requests: vec![req], operations: vec![op],
        stripped_headers: stripped.into_iter().collect(), warnings: vec![],
    })
}

fn split_url_path_and_query(raw: &str) -> (String, BTreeMap<String, String>) {
    let mut query = BTreeMap::new();
    if let Ok(u) = url::Url::parse(raw) {
        for (k, _) in u.query_pairs() { query.insert(k.to_string(), format!("params.{k}")); }
        return (u.path().to_string(), query);
    }
    let (p, q) = raw.split_once('?').unwrap_or((raw, ""));
    for pair in q.split('&').filter(|s| !s.is_empty()) {
        if let Some(k) = pair.split('=').next().filter(|s| !s.is_empty()) {
            query.insert(k.into(), format!("params.{k}"));
        }
    }
    (p.to_string(), query)
}

fn extract_json_body_keys(raw: &str) -> BTreeMap<String, String> {
    serde_json::from_str::<JsonValue>(raw).ok().and_then(|v| v.as_object().cloned())
        .into_iter().flatten().map(|(k, _)| (k.clone(), format!("params.{k}"))).collect()
}

fn method_to_effect(method: &str) -> &'static str {
    match method { "GET" | "HEAD" | "OPTIONS" => "read", "DELETE" => "destructive", _ => "write" }
}

fn build_operation_for_request(req_id: &str, method: &str, path: &str, title: &str, effect: &str) -> BizOperationDraft {
    let role = match method { "GET" => "query", "POST" => "create", "PUT" | "PATCH" => "update", "DELETE" => "delete", _ => "action" };
    let object = path.split('/')
        .find(|s| !s.is_empty() && !s.starts_with('{') && !matches!(*s, "api" | "admin" | "v1" | "v2"))
        .map(slugify_id).unwrap_or_else(|| "resource".into());
    BizOperationDraft {
        id: format!("op.{req_id}"), object, role: role.into(), aspect: role.into(), title: title.into(),
        when_to_use: format!("Imported from {method} {path}"), permission_keys: vec![],
        confirm: if effect == "read" { "none".into() } else { "required".into() },
        commit_mode: "direct".into(), commit_call: req_id.into(), merge_group: None, rules: vec![], evidence: vec![],
    }
}

fn shell_split(input: &str) -> Vec<String> {
    let (mut out, mut cur, mut quote, mut chars) = (Vec::new(), String::new(), None, input.chars().peekable());
    while let Some(c) = chars.next() {
        match quote {
            Some(q) if c == q => quote = None,
            Some('"') if c == '\\' => { if let Some(n) = chars.next() { cur.push(n); } }
            Some(_) => cur.push(c),
            None if c == '\'' || c == '"' => quote = Some(c),
            None if c == '\\' => { if let Some(n) = chars.next() { cur.push(n); } }
            None if c.is_whitespace() => { if !cur.is_empty() { out.push(std::mem::take(&mut cur)); } }
            None => cur.push(c),
        }
    }
    if !cur.is_empty() { out.push(cur); }
    out
}
