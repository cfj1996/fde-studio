//! AST resolution of JS/TS URL constant dictionaries (e.g., `export const goodsManageApi = { ... }`)
//! and HTTP client wrapper bindings (e.g., `microServer.goodsAPI`, `mallServer.request`).

use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use tree_sitter::{Node, Parser};

use crate::code_graph::normalize_http_path;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct UrlDictEntry {
    pub dict_name: String,
    pub key_name: String,
    pub raw_url: String,
    pub norm_path: String,
    pub inferred_method: String,
    pub line: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct HttpClientBinding {
    pub instance_name: String,
    pub base_path_hint: String,
    pub connector_id: String,
    pub line: usize,
}

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn strip_quotes(s: &str) -> String {
    s.trim()
        .trim_matches('\'')
        .trim_matches('"')
        .trim_matches('`')
        .to_string()
}

fn looks_like_api_path(s: &str) -> bool {
    if !(s.starts_with('/') || s.starts_with("http://") || s.starts_with("https://")) {
        return false;
    }
    let lower = s.split('?').next().unwrap_or(s).to_ascii_lowercase();
    if [
        ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".css", ".js", ".vue", ".scss",
        ".less", ".woff", ".ttf",
    ]
    .iter()
    .any(|ext| lower.ends_with(ext))
    {
        return false;
    }
    let segs: Vec<&str> = lower.split('/').filter(|p| !p.is_empty()).collect();
    !segs.is_empty()
}

/// Conservatively infers HTTP method for a URL dictionary entry; defaults to `UNKNOWN` (Fail-Closed).
fn infer_dict_entry_method(key_name: &str, raw_url: &str) -> String {
    let k = key_name.to_ascii_lowercase();
    let p = raw_url.to_ascii_lowercase();
    if k.starts_with("delete") || k.starts_with("del") || k.starts_with("remove") || p.contains("/delete") {
        "DELETE".to_string()
    } else if k.starts_with("save")
        || k.starts_with("create")
        || k.starts_with("add")
        || k.starts_with("update")
        || k.starts_with("edit")
        || k.starts_with("submit")
        || k.starts_with("copy")
        || k.starts_with("upload")
        || k.starts_with("export")
        || p.contains("save")
    {
        "POST".to_string()
    } else {
        "UNKNOWN".to_string()
    }
}

/// Extracts JS/TS URL constant dicts such as:
/// `export const goodsManageApi = { getGoodsList: '/goods/goods/page', saveGoods: '/goods/supSave' }`.
pub fn extract_url_dict_entries(
    content: &str,
    is_tsx: bool,
    line_offset: usize,
) -> Vec<UrlDictEntry> {
    let mut parser = Parser::new();
    let lang = if is_tsx {
        tree_sitter_typescript::LANGUAGE_TSX.into()
    } else {
        tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into()
    };
    if parser.set_language(&lang).is_err() {
        return vec![];
    }
    let Some(tree) = parser.parse(content, None) else {
        return vec![];
    };
    let src = content.as_bytes();
    let mut out = Vec::new();
    let mut stack = vec![tree.root_node()];

    while let Some(node) = stack.pop() {
        if node.kind() == "variable_declarator" {
            let dict_name = node
                .child_by_field_name("name")
                .map(|n| node_text(n, src).trim().to_string())
                .unwrap_or_default();
            if let Some(val) = node.child_by_field_name("value") {
                if val.kind() == "object" && !dict_name.is_empty() {
                    let mut pairs_found = Vec::new();
                    let mut cur = val.walk();
                    for ch in val.children(&mut cur) {
                        if ch.kind() == "pair" {
                            let key = ch
                                .child_by_field_name("key")
                                .map(|k| strip_quotes(node_text(k, src)))
                                .unwrap_or_default();
                            if let Some(vnode) = ch.child_by_field_name("value") {
                                if matches!(vnode.kind(), "string" | "template_string") {
                                    let raw = strip_quotes(node_text(vnode, src));
                                    if looks_like_api_path(&raw) && key != "url" && key != "path" {
                                        let norm = normalize_http_path(&raw);
                                        if norm != "/" {
                                            let line = vnode.start_position().row + 1 + line_offset;
                                            let method = infer_dict_entry_method(&key, &raw);
                                            pairs_found.push(UrlDictEntry {
                                                dict_name: dict_name.clone(),
                                                key_name: key,
                                                raw_url: raw,
                                                norm_path: norm,
                                                inferred_method: method,
                                                line,
                                            });
                                        }
                                    }
                                }
                            }
                        }
                    }
                    if !pairs_found.is_empty() {
                        out.extend(pairs_found);
                    }
                }
            }
        }
        let mut cursor = node.walk();
        for ch in node.children(&mut cursor) {
            stack.push(ch);
        }
    }
    out
}

/// Normalizes a client hint like `microServer.goodsAPI` or `mallServer.request` into a stable connector_id.
pub fn connector_id_from_client_hint(hint: Option<&str>, fallback: &str) -> String {
    let Some(raw) = hint.map(str::trim).filter(|s| !s.is_empty()) else {
        return fallback.to_string();
    };
    let cleaned = raw
        .trim_end_matches(".request")
        .trim_end_matches(".get")
        .trim_end_matches(".post")
        .trim_end_matches(".put")
        .trim_end_matches(".patch")
        .trim_end_matches(".delete");
    let parts: Vec<String> = cleaned
        .split('.')
        .filter(|p| !p.trim().is_empty())
        .map(|p| {
            let s = p
                .trim()
                .trim_end_matches("Server")
                .trim_end_matches("API")
                .trim_end_matches("Api");
            let mut slug = String::new();
            for (idx, ch) in s.chars().enumerate() {
                if ch.is_ascii_uppercase() && idx > 0 {
                    slug.push('_');
                    slug.push(ch.to_ascii_lowercase());
                } else if ch.is_ascii_alphanumeric() || ch == '_' || ch == '-' {
                    slug.push(ch.to_ascii_lowercase());
                }
            }
            slug
        })
        .filter(|s| !s.is_empty())
        .collect();
    if parts.is_empty() {
        fallback.to_string()
    } else {
        parts.join("_")
    }
}

/// Extracts HTTP client wrapper bindings such as `goodsAPI: createInstanceByServerName('/micro/goods')`
/// or `const mallServer = axios.create({ baseURL: ... })`.
pub fn extract_http_client_bindings(content: &str, is_tsx: bool) -> Vec<HttpClientBinding> {
    let mut parser = Parser::new();
    let lang = if is_tsx {
        tree_sitter_typescript::LANGUAGE_TSX.into()
    } else {
        tree_sitter_typescript::LANGUAGE_TYPESCRIPT.into()
    };
    if parser.set_language(&lang).is_err() {
        return vec![];
    }
    let Some(tree) = parser.parse(content, None) else {
        return vec![];
    };
    let src = content.as_bytes();
    let mut out = Vec::new();
    let mut stack = vec![tree.root_node()];

    while let Some(node) = stack.pop() {
        if node.kind() == "variable_declarator" {
            let var_name = node
                .child_by_field_name("name")
                .map(|n| node_text(n, src).trim().to_string())
                .unwrap_or_default();
            if let Some(val) = node.child_by_field_name("value") {
                if val.kind() == "object" {
                    let mut cur = val.walk();
                    for ch in val.children(&mut cur) {
                        if ch.kind() == "pair" {
                            let key = ch
                                .child_by_field_name("key")
                                .map(|k| strip_quotes(node_text(k, src)))
                                .unwrap_or_default();
                            if let Some(v) = ch.child_by_field_name("value") {
                                if v.kind() == "call_expression" {
                                    let txt = node_text(v, src);
                                    if txt.contains("create") || txt.contains("axios") || txt.contains("Server") {
                                        let base_hint = extract_first_string_arg(v, src).unwrap_or_default();
                                        if !key.is_empty() && !base_hint.is_empty() {
                                            let full_name = format!("{var_name}.{key}");
                                            let conn_id = connector_id_from_client_hint(Some(&full_name), &var_name);
                                            out.push(HttpClientBinding {
                                                instance_name: full_name,
                                                base_path_hint: base_hint,
                                                connector_id: conn_id,
                                                line: ch.start_position().row + 1,
                                            });
                                        }
                                    }
                                }
                            }
                        }
                    }
                } else if val.kind() == "call_expression" {
                    let txt = node_text(val, src);
                    if txt.contains("axios.create") || txt.contains("createInstance") {
                        let base_hint = extract_first_string_arg(val, src)
                            .or_else(|| {
                                if txt.contains("/mall") {
                                    Some("/mall".to_string())
                                } else {
                                    None
                                }
                            })
                            .unwrap_or_else(|| "/".to_string());
                        let conn_id = connector_id_from_client_hint(Some(&var_name), &var_name);
                        out.push(HttpClientBinding {
                            instance_name: var_name,
                            base_path_hint: base_hint,
                            connector_id: conn_id,
                            line: node.start_position().row + 1,
                        });
                    }
                }
            }
        }
        let mut cursor = node.walk();
        for ch in node.children(&mut cursor) {
            stack.push(ch);
        }
    }
    out
}

fn extract_first_string_arg(call_node: Node<'_>, src: &[u8]) -> Option<String> {
    let args = call_node.child_by_field_name("arguments")?;
    let mut cur = args.walk();
    for ch in args.children(&mut cur) {
        if ch.kind() == "string" {
            let s = strip_quotes(node_text(ch, src));
            if !s.is_empty() {
                return Some(s);
            }
        }
    }
    None
}

/// Builds a quick `dictName.keyName -> norm_path` lookup map from parsed URL dict entries.
pub fn build_url_dict_lookup(entries: &[UrlDictEntry]) -> HashMap<String, String> {
    let mut map = HashMap::with_capacity(entries.len());
    for e in entries {
        map.insert(format!("{}.{}", e.dict_name, e.key_name), e.raw_url.clone());
    }
    map
}
