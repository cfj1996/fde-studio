use regex::Regex;
use sha2::{Digest, Sha256};
use std::sync::OnceLock;
use tree_sitter::{Node, Parser};

use crate::code_graph::{normalize_http_path, CodeSymbol};

use super::model::CallSite;

fn node_text<'a>(node: Node<'a>, src: &'a [u8]) -> &'a str {
    node.utf8_text(src).unwrap_or("")
}

fn make_site_id(source_id: &str, file_path: &str, line: usize, raw_url: &str) -> String {
    let digest = hex::encode(Sha256::digest(
        format!("{source_id}:{file_path}:{line}:{raw_url}").as_bytes(),
    ));
    format!("cs_{}", &digest[..16])
}

fn normalize_method(raw: &str) -> String {
    match raw.trim().to_ascii_uppercase().as_str() {
        "GET" => "GET".into(),
        "POST" => "POST".into(),
        "PUT" => "PUT".into(),
        "PATCH" => "PATCH".into(),
        "DELETE" => "DELETE".into(),
        _ => "UNKNOWN".into(),
    }
}

fn is_static_asset_url(url: &str) -> bool {
    let base = url.split('?').next().unwrap_or(url).to_ascii_lowercase();
    [
        ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico", ".css", ".js", ".woff", ".woff2",
        ".ttf", ".eot", ".mp4", ".mp3", ".pdf",
    ]
    .iter()
    .any(|ext| base.ends_with(ext))
}

fn clean_norm_path(raw: &str) -> Option<String> {
    if is_static_asset_url(raw) {
        return None;
    }
    let norm = normalize_http_path(raw);
    if norm == "/" || norm == "/{}" {
        return None;
    }
    Some(norm)
}

/// Extracts static or templated URL from an AST expression node.
/// Returns `(raw_url, Option<norm_path>, is_dynamic)`.
fn extract_url_expr(node: Node<'_>, src: &[u8]) -> Option<(String, Option<String>, bool)> {
    match node.kind() {
        "string" => {
            let raw = node_text(node, src)
                .trim()
                .trim_matches('\'')
                .trim_matches('"')
                .to_string();
            if raw.starts_with('/') || raw.starts_with("http://") || raw.starts_with("https://") {
                let norm = clean_norm_path(&raw)?;
                Some((raw, Some(norm), false))
            } else {
                None
            }
        }
        "template_string" => {
            let raw_full = node_text(node, src).trim().trim_matches('`').to_string();
            let re = tpl_interp_regex();
            let replaced = re.replace_all(&raw_full, "{}").to_string();
            let cleaned = strip_leading_placeholder(&replaced);
            if cleaned.starts_with('/') || cleaned.starts_with("http://") || cleaned.starts_with("https://") {
                if let Some(norm) = clean_norm_path(&cleaned) {
                    Some((raw_full, Some(norm), false))
                } else {
                    Some((raw_full, None, true))
                }
            } else {
                Some((raw_full, None, true))
            }
        }
        "binary_expression" => {
            let mut parts: Vec<String> = Vec::new();
            collect_concat_parts(node, src, &mut parts);
            let joined = parts.join("");
            let cleaned = strip_leading_placeholder(&joined);
            if cleaned.starts_with('/') {
                Some((node_text(node, src).trim().to_string(), Some(normalize_http_path(&cleaned)), false))
            } else {
                None
            }
        }
        "identifier" | "member_expression" | "call_expression" => {
            let raw = node_text(node, src).trim().to_string();
            Some((raw, None, true))
        }
        _ => None,
    }
}

fn strip_leading_placeholder(s: &str) -> String {
    let trimmed = s.trim();
    if let Some(rest) = trimmed.strip_prefix("{}") {
        if rest.starts_with('/') {
            return rest.to_string();
        }
    }
    trimmed.to_string()
}

fn collect_concat_parts(node: Node<'_>, src: &[u8], out: &mut Vec<String>) {
    if node.kind() == "binary_expression" {
        if let Some(left) = node.child_by_field_name("left") {
            collect_concat_parts(left, src, out);
        }
        if let Some(right) = node.child_by_field_name("right") {
            collect_concat_parts(right, src, out);
        }
    } else if node.kind() == "string" {
        let s = node_text(node, src).trim().trim_matches('\'').trim_matches('"');
        out.push(s.to_string());
    } else {
        out.push("{}".to_string());
    }
}

fn tpl_interp_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"\$\{[^}]+\}").unwrap())
}

fn extract_object_keys(node: Node<'_>, src: &[u8]) -> Vec<String> {
    if node.kind() != "object" {
        return vec![];
    }
    let mut keys = Vec::new();
    let mut cursor = node.walk();
    for ch in node.children(&mut cursor) {
        if ch.kind() == "pair" {
            if let Some(k) = ch.child_by_field_name("key") {
                let name = node_text(k, src).trim().trim_matches('\'').trim_matches('"');
                if !name.is_empty() && name.len() <= 64 {
                    keys.push(name.to_string());
                }
            }
        } else if ch.kind() == "shorthand_property_identifier" {
            let name = node_text(ch, src).trim();
            if !name.is_empty() {
                keys.push(name.to_string());
            }
        }
    }
    keys
}

fn find_enclosing_symbol(line: usize, symbols: &[CodeSymbol]) -> Option<String> {
    symbols
        .iter()
        .filter(|s| matches!(s.kind.as_str(), "function" | "method") && s.start_line <= line && line <= s.end_line)
        .min_by_key(|s| s.end_line.saturating_sub(s.start_line))
        .map(|s| s.symbol_id.clone())
}

fn parent_http_call_hint(obj_node: Node<'_>, src: &[u8]) -> Option<String> {
    let args = obj_node.parent()?;
    if args.kind() != "arguments" {
        return None;
    }
    let call = args.parent()?;
    if call.kind() != "call_expression" {
        return None;
    }
    let func = call
        .child_by_field_name("function")
        .map(|n| node_text(n, src).trim().to_string())
        .unwrap_or_default();
    let fl = func.to_ascii_lowercase();
    if fl.contains("request")
        || fl.contains("axios")
        || fl.contains("http")
        || fl.contains("service")
        || fl.contains("server")
        || fl.contains("api")
        || fl.contains("fetch")
    {
        Some(func)
    } else {
        None
    }
}

fn parent_is_http_call(obj_node: Node<'_>, src: &[u8]) -> bool {
    parent_http_call_hint(obj_node, src).is_some()
}

/// Extracts frontend HTTP call sites from JS/TS/JSX/TSX source (or SFC script block) via Tree-sitter.
pub fn extract_ts_call_sites(
    source_id: &str,
    file_path: &str,
    content: &str,
    is_tsx: bool,
    line_offset: usize,
    file_symbols: &[CodeSymbol],
) -> Vec<CallSite> {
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
    let local_dicts = super::url_dicts::build_url_dict_lookup(&super::url_dicts::extract_url_dict_entries(
        content,
        is_tsx,
        line_offset,
    ));
    let mut sites = Vec::new();
    let mut stack = vec![tree.root_node()];

    while let Some(node) = stack.pop() {
        match node.kind() {
            "object" => {
                let mut url_node: Option<Node<'_>> = None;
                let mut raw_method: Option<String> = None;
                let mut param_keys: Vec<String> = Vec::new();

                let mut cur = node.walk();
                for ch in node.children(&mut cur) {
                    if ch.kind() == "pair" {
                        let k = ch
                            .child_by_field_name("key")
                            .map(|n| node_text(n, src).trim().trim_matches('\'').trim_matches('"'))
                            .unwrap_or("");
                        let val = ch.child_by_field_name("value");
                        if k == "url" {
                            url_node = val;
                        } else if k == "method" {
                            if let Some(v) = val {
                                raw_method = Some(
                                    node_text(v, src)
                                        .trim()
                                        .trim_matches('\'')
                                        .trim_matches('"')
                                        .to_string(),
                                );
                            }
                        } else if (k == "data" || k == "params") && val.is_some() {
                            param_keys.extend(extract_object_keys(val.unwrap(), src));
                        }
                    }
                }

                if let Some(unode) = url_node {
                    if let Some((mut raw_url, mut norm_path, mut is_dyn)) = extract_url_expr(unode, src) {
                        if is_dyn {
                            if let Some(resolved) = local_dicts.get(raw_url.trim()) {
                                raw_url = resolved.clone();
                                norm_path = clean_norm_path(resolved);
                                is_dyn = norm_path.is_none();
                            }
                        }
                        let client_hint = parent_http_call_hint(node, src);
                        let line = unode.start_position().row + 1 + line_offset;
                        let method = match &raw_method {
                            Some(m) => normalize_method(m),
                            None if parent_is_http_call(node, src) => "GET".to_string(),
                            None => "UNKNOWN".to_string(),
                        };
                        let style = if is_dyn { "dynamic" } else { "object" };
                        let confidence = if is_dyn { "low" } else if method == "UNKNOWN" { "medium" } else { "high" };
                        sites.push(CallSite {
                            site_id: make_site_id(source_id, file_path, line, &raw_url),
                            source_id: source_id.to_string(),
                            file_path: file_path.to_string(),
                            line,
                            enclosing_symbol_id: find_enclosing_symbol(line, file_symbols),
                            raw_method,
                            method,
                            raw_url,
                            norm_path,
                            style: style.to_string(),
                            confidence: confidence.to_string(),
                            param_keys,
                            client_hint,
                        });
                    }
                }
            }
            "call_expression" => {
                let func_txt = node
                    .child_by_field_name("function")
                    .map(|n| node_text(n, src).trim().to_string())
                    .unwrap_or_default();
                let fn_last = func_txt.rsplit('.').next().unwrap_or(&func_txt).to_ascii_lowercase();
                let is_member_http = func_txt.contains('.')
                    && matches!(fn_last.as_str(), "get" | "post" | "put" | "patch" | "delete");
                let is_fetch = fn_last == "fetch";

                if is_member_http || is_fetch {
                    if let Some(args) = node.child_by_field_name("arguments") {
                        let mut acur = args.walk();
                        let arg_nodes: Vec<Node<'_>> = args
                            .children(&mut acur)
                            .filter(|c| !matches!(c.kind(), "(" | ")" | ","))
                            .collect();
                        if let Some(first) = arg_nodes.first() {
                            if let Some((mut raw_url, mut norm_path, mut is_dyn)) = extract_url_expr(*first, src)
                            {
                                if is_dyn {
                                    if let Some(resolved) = local_dicts.get(raw_url.trim()) {
                                        raw_url = resolved.clone();
                                        norm_path = clean_norm_path(resolved);
                                        is_dyn = norm_path.is_none();
                                    }
                                }
                                // Only treat member call as HTTP if URL looks like a path/http URL or template
                                if !is_dyn || is_fetch || is_member_http {
                                    let line = node.start_position().row + 1 + line_offset;
                                    let mut raw_method = if is_member_http {
                                        Some(fn_last.to_ascii_uppercase())
                                    } else {
                                        Some("GET".to_string())
                                    };
                                    let mut param_keys = Vec::new();
                                    if let Some(second) = arg_nodes.get(1) {
                                        if is_fetch && second.kind() == "object" {
                                            let mut ocur = second.walk();
                                            for ch in second.children(&mut ocur) {
                                                if ch.kind() == "pair" {
                                                    let k = ch.child_by_field_name("key").map(|n| node_text(n, src).trim()).unwrap_or("");
                                                    if k == "method" {
                                                        if let Some(v) = ch.child_by_field_name("value") {
                                                            raw_method = Some(node_text(v, src).trim().trim_matches('\'').trim_matches('"').to_string());
                                                        }
                                                    }
                                                }
                                            }
                                        } else {
                                            param_keys = extract_object_keys(*second, src);
                                        }
                                    }
                                    let method = raw_method.as_deref().map(normalize_method).unwrap_or_else(|| "UNKNOWN".into());
                                    let style = if is_dyn { "dynamic" } else if is_fetch { "fetch" } else { "member" };
                                    sites.push(CallSite {
                                        site_id: make_site_id(source_id, file_path, line, &raw_url),
                                        source_id: source_id.to_string(),
                                        file_path: file_path.to_string(),
                                        line,
                                        enclosing_symbol_id: find_enclosing_symbol(line, file_symbols),
                                        raw_method,
                                        method,
                                        raw_url,
                                        norm_path,
                                        style: style.to_string(),
                                        confidence: if is_dyn { "low" } else { "high" }.to_string(),
                                        param_keys,
                                        client_hint: Some(func_txt.clone()),
                                    });
                                }
                            }
                        }
                    }
                }
            }
            _ => {}
        }

        let mut cursor = node.walk();
        for ch in node.children(&mut cursor) {
            stack.push(ch);
        }
    }

    sites
}

/// Low-confidence text fallback URL scanner for unrecognized text files (FR-005).
pub fn extract_text_fallback_call_sites(
    source_id: &str,
    file_path: &str,
    content: &str,
) -> Vec<CallSite> {
    static URL_RE: OnceLock<Regex> = OnceLock::new();
    let re = URL_RE.get_or_init(|| {
        Regex::new(r#"(?:['"`\s(>])(/[A-Za-z][A-Za-z0-9_/-]{2,80})"#).unwrap()
    });
    let mut sites = Vec::new();
    for (idx, line) in content.lines().enumerate() {
        let line_no = idx + 1;
        for cap in re.captures_iter(line) {
            let raw_url = cap[1].to_string();
            // Skip obvious closing HTML tags or file paths
            if raw_url.ends_with(".js") || raw_url.ends_with(".css") || raw_url.ends_with(".png") {
                continue;
            }
            sites.push(CallSite {
                site_id: make_site_id(source_id, file_path, line_no, &raw_url),
                source_id: source_id.to_string(),
                file_path: file_path.to_string(),
                line: line_no,
                enclosing_symbol_id: None,
                raw_method: None,
                method: "UNKNOWN".to_string(),
                raw_url: raw_url.clone(),
                norm_path: Some(normalize_http_path(&raw_url)),
                style: "text_fallback".to_string(),
                confidence: "low".to_string(),
                param_keys: vec![],
                client_hint: None,
            });
        }
    }
    sites
}
