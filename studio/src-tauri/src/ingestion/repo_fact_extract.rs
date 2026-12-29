use regex::Regex;
use sha2::{Digest, Sha256};
use std::sync::OnceLock;

use super::ExtractedFact;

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

pub(crate) fn infer_domain_from_rel_path(rel_path: &str) -> String {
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

pub(crate) fn detect_http_method_from_line(line: &str) -> &'static str {
    let up = line.to_ascii_uppercase();
    if up.contains("GETMAPPING") || up.contains(".GET(") || up.contains("METHOD.GET") {
        "GET"
    } else if up.contains("POSTMAPPING") || up.contains(".POST(") || up.contains("METHOD.POST") {
        "POST"
    } else if up.contains("PUTMAPPING") || up.contains(".PUT(") || up.contains("METHOD.PUT") {
        "PUT"
    } else if up.contains("PATCHMAPPING") || up.contains(".PATCH(") {
        "PATCH"
    } else if up.contains("DELETEMAPPING") || up.contains(".DELETE(") || up.contains("METHOD.DELETE")
    {
        "DELETE"
    } else {
        "UNKNOWN"
    }
}

/// Scans up to 6 preceding lines for `@Operation(summary="...")`, `@ApiOperation("...")`,
/// or `//` / `/** ... */` comments so extracted routes carry nearby descriptions.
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

pub(crate) fn extract_facts_from_source_file(
    source_id: &str,
    rel_path: &str,
    ext: &str,
    content: &str,
) -> Vec<ExtractedFact> {
    let domain_hint = infer_domain_from_rel_path(rel_path);
    let mut facts = Vec::new();

    // Frontend JS/TS/JSX/TSX/Vue files: use AST call_sites + URL constant dictionaries (FR-004 / Spec 008)
    if matches!(ext, "js" | "ts" | "jsx" | "tsx" | "mjs" | "cjs" | "vue") {
        let mut sites = Vec::new();
        let mut url_dicts = Vec::new();
        if ext == "vue" {
            for block in crate::lang_registry::extract_sfc_script_blocks(content) {
                let is_tsx = matches!(block.lang.as_str(), "tsx" | "jsx");
                sites.extend(crate::recognition::extract_ts_call_sites(
                    source_id,
                    rel_path,
                    &block.content,
                    is_tsx,
                    block.line_offset,
                    &[],
                ));
                url_dicts.extend(crate::recognition::extract_url_dict_entries(
                    &block.content,
                    is_tsx,
                    block.line_offset,
                ));
            }
        } else {
            let is_tsx = matches!(ext, "tsx" | "jsx");
            sites = crate::recognition::extract_ts_call_sites(
                source_id, rel_path, content, is_tsx, 0, &[],
            );
            url_dicts = crate::recognition::extract_url_dict_entries(content, is_tsx, 0);
        }
        let mut emitted_paths = std::collections::HashSet::new();
        for s in sites {
            let is_unresolved = s.style == "dynamic" || s.norm_path.is_none();
            let side_effect = crate::map_db::classify_side_effect(
                &s.method,
                s.norm_path.as_deref().unwrap_or(&s.raw_url),
            );
            let is_mut = side_effect != crate::map_db::SIDE_EFFECT_READ_ONLY;
            let path_val = s.norm_path.as_deref().unwrap_or(&s.raw_url);
            if !is_unresolved {
                emitted_paths.insert(path_val.to_string());
            }
            let digest = hex::encode(Sha256::digest(
                format!("{rel_path}:{}:{}:{}", s.line, s.method, s.raw_url).as_bytes(),
            ));
            facts.push(ExtractedFact {
                fact_id: format!("code:{source_id}:{ext}:{rel_path}:L{}", s.line),
                fact_type: "endpoint".to_string(),
                title: format!("{} {}", s.method, s.raw_url),
                anchor: Some(format!("{rel_path}:L{}", s.line)),
                digest,
                payload_json: serde_json::json!({
                    "language": ext,
                    "file": rel_path,
                    "line": s.line,
                    "method": s.method,
                    "kind": if is_mut { "mutation" } else { "query" },
                    "sideEffectClass": side_effect,
                    "path": path_val,
                    "rawUrl": s.raw_url,
                    "style": s.style,
                    "unresolved": is_unresolved,
                    "clientHint": s.client_hint,
                    "paramKeys": s.param_keys
                }),
                domain_hint: domain_hint.clone(),
                body_for_fts: format!("{} {} {rel_path}", s.method, s.raw_url),
            });
        }
        for d in url_dicts {
            if emitted_paths.contains(&d.norm_path) {
                continue;
            }
            let side_effect = crate::map_db::classify_side_effect(&d.inferred_method, &d.norm_path);
            let is_mut = side_effect != crate::map_db::SIDE_EFFECT_READ_ONLY;
            let digest = hex::encode(Sha256::digest(
                format!("{rel_path}:{}:{}.{}:{}", d.line, d.dict_name, d.key_name, d.raw_url)
                    .as_bytes(),
            ));
            facts.push(ExtractedFact {
                fact_id: format!(
                    "code:{source_id}:dict:{rel_path}:{}.{}",
                    d.dict_name, d.key_name
                ),
                fact_type: "endpoint".to_string(),
                title: format!("{} {} ({}.{})", d.inferred_method, d.raw_url, d.dict_name, d.key_name),
                anchor: Some(format!("{rel_path}:L{}", d.line)),
                digest,
                payload_json: serde_json::json!({
                    "language": ext,
                    "file": rel_path,
                    "line": d.line,
                    "method": d.inferred_method,
                    "kind": if is_mut { "mutation" } else { "query" },
                    "sideEffectClass": side_effect,
                    "path": d.norm_path,
                    "rawUrl": d.raw_url,
                    "style": "url_dict",
                    "unresolved": false,
                    "dictName": d.dict_name,
                    "keyName": d.key_name
                }),
                domain_hint: domain_hint.clone(),
                body_for_fts: format!(
                    "{} {} {} {} {rel_path}",
                    d.dict_name, d.key_name, d.inferred_method, d.raw_url
                ),
            });
        }
        return facts;
    }

    let pats = lang_patterns();
    let lines: Vec<&str> = content.lines().collect();

    for (line_idx, line) in lines.iter().enumerate() {
        let line_no = line_idx + 1;
        if let Some(caps) = pats.route_re.captures(line) {
            if let Some(route_m) = caps.get(1) {
                let route = route_m.as_str();
                let method = detect_http_method_from_line(line);
                let side_effect = crate::map_db::classify_side_effect(method, route);
                let is_mut = side_effect != crate::map_db::SIDE_EFFECT_READ_ONLY;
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
