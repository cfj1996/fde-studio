use sha2::{Digest, Sha256};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::path::Path;

use super::{
    fetch_remote_url_text, is_http_url, ExtractedFact, ExtractionContext, JobControl,
    SourceExtractor,
};

pub struct OpenApiExtractor;

const HTTP_METHODS: [&str; 7] = ["get", "post", "put", "patch", "delete", "head", "options"];
const MAX_OP_SCHEMA_BYTES: usize = 16 * 1024;
const MAX_REF_DEPTH: usize = 2;

/// Heuristic check for whether a YAML/JSON snippet looks like an OpenAPI / Swagger specification.
pub fn is_openapi_text_heuristic(text: &str) -> bool {
    let prefix: String = text.chars().take(8192).collect();
    let lower = prefix.to_ascii_lowercase();
    (lower.contains("openapi") || lower.contains("swagger")) && lower.contains("paths")
}

/// Strips any scheme/host/port/SSRF target and normalizes to a safe relative API path starting with `/`.
fn sanitize_relative_api_path(raw: &str) -> String {
    let trimmed = raw.trim();
    if let Ok(parsed) = url::Url::parse(trimmed) {
        let p = parsed.path();
        return if p.starts_with('/') {
            p.to_string()
        } else {
            format!("/{p}")
        };
    }
    let without_query = trimmed.split('?').next().unwrap_or(trimmed);
    if without_query.starts_with('/') {
        without_query.to_string()
    } else {
        format!("/{without_query}")
    }
}

/// Collects local `#/definitions/<Name>` (Swagger 2.0) and `#/components/schemas/<Name>` (OpenAPI 3.0)
/// for shallow, cycle-safe `$ref` resolution.
fn collect_local_schema_defs(doc: &serde_json::Value) -> HashMap<String, &serde_json::Value> {
    let mut map = HashMap::new();
    if let Some(defs) = doc.get("definitions").and_then(|v| v.as_object()) {
        for (k, v) in defs {
            map.insert(format!("#/definitions/{k}"), v);
        }
    }
    if let Some(schemas) = doc
        .get("components")
        .and_then(|c| c.get("schemas"))
        .and_then(|s| s.as_object())
    {
        for (k, v) in schemas {
            map.insert(format!("#/components/schemas/{k}"), v);
        }
    }
    map
}

/// Recursively strips external `$ref` URLs, server host URLs (SSRF), and `example`/`examples`/`default`
/// payload values (PII/token hygiene — Spec 008), while performing shallow (`depth <= 2`), cycle-safe
/// local `$ref` resolution against Swagger 2.0 `definitions` & OpenAPI 3.0 `components.schemas`.
fn resolve_and_scrub_schema(
    val: &serde_json::Value,
    defs: &HashMap<String, &serde_json::Value>,
    depth: usize,
    visited: &mut HashSet<String>,
) -> serde_json::Value {
    match val {
        serde_json::Value::Object(map) => {
            if let Some(ref_str) = map.get("$ref").and_then(|v| v.as_str()) {
                if ref_str.starts_with("http://") || ref_str.starts_with("https://") {
                    return serde_json::json!({});
                }
                if depth < MAX_REF_DEPTH && !visited.contains(ref_str) {
                    if let Some(target) = defs.get(ref_str) {
                        visited.insert(ref_str.to_string());
                        let resolved = resolve_and_scrub_schema(target, defs, depth + 1, visited);
                        visited.remove(ref_str);
                        return resolved;
                    }
                }
            }
            let mut clean = serde_json::Map::new();
            for (k, v) in map {
                let kl = k.to_ascii_lowercase();
                if matches!(
                    kl.as_str(),
                    "servers"
                        | "host"
                        | "schemes"
                        | "base_url"
                        | "example"
                        | "examples"
                        | "default"
                        | "x-example"
                        | "x-examples"
                        | "$schema"
                ) {
                    continue;
                }
                if k == "$ref" {
                    if let Some(s) = v.as_str() {
                        if s.starts_with("http://") || s.starts_with("https://") {
                            continue;
                        }
                    }
                }
                clean.insert(k.clone(), resolve_and_scrub_schema(v, defs, depth, visited));
            }
            serde_json::Value::Object(clean)
        }
        serde_json::Value::Array(arr) => serde_json::Value::Array(
            arr.iter()
                .map(|item| resolve_and_scrub_schema(item, defs, depth, visited))
                .collect(),
        ),
        serde_json::Value::String(s) => {
            serde_json::Value::String(super::scrub::scrub_cloud_context(s).text)
        }
        other => other.clone(),
    }
}

/// Guards SQLite & memory against giant resolved Swagger schemas (> 16KB per op) by pruning
/// deeply nested subtrees while preserving top-level DTO field keys and types.
fn prune_schema_to_budget(val: serde_json::Value, max_depth: usize) -> serde_json::Value {
    let raw_len = serde_json::to_string(&val).map(|s| s.len()).unwrap_or(0);
    if raw_len <= MAX_OP_SCHEMA_BYTES {
        return val;
    }
    fn trim_depth(v: &serde_json::Value, depth: usize, limit: usize) -> serde_json::Value {
        match v {
            serde_json::Value::Object(map) => {
                if depth >= limit {
                    let ty = map
                        .get("type")
                        .and_then(|t| t.as_str())
                        .unwrap_or("object");
                    return serde_json::json!({ "type": ty, "truncated": true });
                }
                let mut out = serde_json::Map::new();
                for (k, child) in map.iter().take(80) {
                    if k == "description" {
                        if let Some(s) = child.as_str() {
                            let short: String = s.chars().take(64).collect();
                            out.insert(k.clone(), serde_json::Value::String(short));
                            continue;
                        }
                    }
                    out.insert(k.clone(), trim_depth(child, depth + 1, limit));
                }
                serde_json::Value::Object(out)
            }
            serde_json::Value::Array(arr) => serde_json::Value::Array(
                arr.iter()
                    .take(40)
                    .map(|item| trim_depth(item, depth + 1, limit))
                    .collect(),
            ),
            other => other.clone(),
        }
    }
    let pruned = trim_depth(&val, 0, max_depth);
    if serde_json::to_string(&pruned).map(|s| s.len()).unwrap_or(0) <= MAX_OP_SCHEMA_BYTES {
        pruned
    } else {
        trim_depth(&val, 0, 2)
    }
}

fn strip_ssrf_fields(val: &serde_json::Value) -> serde_json::Value {
    let empty = HashMap::new();
    let mut visited = HashSet::new();
    resolve_and_scrub_schema(val, &empty, MAX_REF_DEPTH, &mut visited)
}

fn infer_domain_from_operation(tags: &[String], rel_path: &str) -> String {
    if let Some(first_tag) = tags.first() {
        let slug: String = first_tag
            .chars()
            .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
            .collect::<String>()
            .to_ascii_lowercase();
        if !slug.is_empty() {
            return slug;
        }
    }
    for seg in rel_path.split('/') {
        let s = seg.trim();
        if s.is_empty()
            || s.starts_with('{')
            || s.eq_ignore_ascii_case("api")
            || s.eq_ignore_ascii_case("v1")
            || s.eq_ignore_ascii_case("v2")
            || s.eq_ignore_ascii_case("v3")
        {
            continue;
        }
        let slug: String = s
            .chars()
            .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
            .collect::<String>()
            .to_ascii_lowercase();
        if !slug.is_empty() {
            return slug;
        }
    }
    "default".to_string()
}

/// Deterministic OpenAPI/Swagger parser reusable by both standalone `OpenApiExtractor` and folder `CodeRepoExtractor`.
pub fn extract_openapi_from_str(
    source_id: &str,
    file_label: &str,
    raw: &str,
    control: &JobControl,
    on_progress: &mut dyn FnMut(usize, usize, &str),
) -> Result<Vec<ExtractedFact>, String> {
    let doc: serde_json::Value = if raw.trim_start().starts_with('{') {
        serde_json::from_str(raw).map_err(|e| format!("parse OpenAPI JSON: {e}"))?
    } else {
        serde_yaml::from_str(raw).map_err(|e| format!("parse OpenAPI YAML: {e}"))?
    };

    let paths = doc
        .get("paths")
        .and_then(|v| v.as_object())
        .ok_or_else(|| "OpenAPI spec missing 'paths' object".to_string())?;

    let mut total_ops = 0usize;
    for (_, item) in paths {
        if let Some(obj) = item.as_object() {
            for m in HTTP_METHODS {
                if obj.contains_key(m) {
                    total_ops += 1;
                }
            }
        }
    }
    let total_ops = total_ops.max(1);

    let defs = collect_local_schema_defs(&doc);
    let mut facts = Vec::new();
    let mut processed = 0usize;

    for (raw_path, path_item) in paths {
        let Some(item_obj) = path_item.as_object() else {
            continue;
        };
        let rel_path = sanitize_relative_api_path(raw_path);

        for method in HTTP_METHODS {
            let Some(op_val) = item_obj.get(method) else {
                continue;
            };
            control.check_point()?;

            let method_upper = method.to_ascii_uppercase();
            let operation_id = op_val
                .get("operationId")
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .to_string();
            let summary = op_val
                .get("summary")
                .or_else(|| op_val.get("description"))
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .trim()
                .to_string();
            let tags: Vec<String> = op_val
                .get("tags")
                .and_then(|v| v.as_array())
                .map(|arr| {
                    arr.iter()
                        .filter_map(|v| v.as_str().map(String::from))
                        .collect()
                })
                .unwrap_or_default();

            let is_mutation = matches!(method, "post" | "put" | "patch" | "delete");
            let domain_hint = infer_domain_from_operation(&tags, &rel_path);

            let mut visited = HashSet::new();
            let clean_params = op_val
                .get("parameters")
                .map(|v| prune_schema_to_budget(resolve_and_scrub_schema(v, &defs, 0, &mut visited), 5))
                .unwrap_or_else(|| serde_json::json!([]));
            visited.clear();
            let clean_req_body = op_val
                .get("requestBody")
                .map(|v| prune_schema_to_budget(resolve_and_scrub_schema(v, &defs, 0, &mut visited), 5))
                .unwrap_or(serde_json::Value::Null);
            visited.clear();
            let clean_responses = op_val
                .get("responses")
                .map(|v| prune_schema_to_budget(resolve_and_scrub_schema(v, &defs, 0, &mut visited), 5))
                .unwrap_or_else(|| serde_json::json!({}));

            let payload = serde_json::json!({
                "method": method_upper,
                "path": rel_path,
                "kind": if is_mutation { "mutation" } else { "query" },
                "operationId": operation_id,
                "summary": summary,
                "tags": tags,
                "parameters": clean_params,
                "requestBody": clean_req_body,
                "responses": clean_responses
            });

            let canonical = serde_json::to_string(&payload).unwrap_or_default();
            let digest = hex::encode(Sha256::digest(canonical.as_bytes()));
            let title = if !summary.is_empty() {
                summary.clone()
            } else if !operation_id.is_empty() {
                operation_id.clone()
            } else {
                format!("{method_upper} {rel_path}")
            };

            let fact_id = format!("openapi:{source_id}:{method_upper}:{rel_path}");
            let anchor = format!("{file_label}#{method_upper} {rel_path}");

            facts.push(ExtractedFact {
                fact_id,
                fact_type: "endpoint".to_string(),
                title: title.clone(),
                anchor: Some(anchor),
                digest,
                payload_json: payload,
                domain_hint,
                body_for_fts: format!("{method_upper} {rel_path} {operation_id} {summary}"),
            });

            processed += 1;
            on_progress(processed, total_ops, &format!("{method_upper} {rel_path}"));
        }
    }

    // Also extract OpenAPI 3.0 `components.schemas` & Swagger 2.0 `definitions` as entity_schema facts (SSRF/PII-scrubbed)
    let schema_sources: [(&str, Option<&serde_json::Map<String, serde_json::Value>>); 2] = [
        (
            "#/components/schemas",
            doc.get("components")
                .and_then(|c| c.get("schemas"))
                .and_then(|s| s.as_object()),
        ),
        (
            "#/definitions",
            doc.get("definitions").and_then(|s| s.as_object()),
        ),
    ];
    for (ref_prefix, maybe_map) in schema_sources {
        let Some(schemas) = maybe_map else { continue };
        for (schema_name, schema_val) in schemas {
            control.check_point()?;
            let clean = prune_schema_to_budget(strip_ssrf_fields(schema_val), 4);
            let canonical = serde_json::to_string(&clean).unwrap_or_default();
            let digest = hex::encode(Sha256::digest(canonical.as_bytes()));
            facts.push(ExtractedFact {
                fact_id: format!("openapi:{source_id}:schema:{schema_name}"),
                fact_type: "entity_schema".to_string(),
                title: format!("Schema {schema_name}"),
                anchor: Some(format!("{file_label}{ref_prefix}/{schema_name}")),
                digest,
                payload_json: serde_json::json!({ "name": schema_name, "schema": clean }),
                domain_hint: "schemas".to_string(),
                body_for_fts: format!("schema {schema_name}"),
            });
        }
    }

    Ok(facts)
}

impl SourceExtractor for OpenApiExtractor {
    fn kind(&self) -> &'static str {
        "openapi"
    }

    fn extract(
        &self,
        ctx: &ExtractionContext<'_>,
        control: &JobControl,
        on_progress: &mut dyn FnMut(usize, usize, &str),
    ) -> Result<Vec<ExtractedFact>, String> {
        control.check_point()?;

        let (raw, file_label) = if is_http_url(ctx.raw_locator) {
            let body = fetch_remote_url_text(ctx.raw_locator, ctx.options)?;
            let label = url::Url::parse(ctx.raw_locator)
                .ok()
                .and_then(|u| {
                    u.path_segments()
                        .and_then(|mut s| s.next_back())
                        .filter(|s| !s.is_empty())
                        .map(String::from)
                })
                .unwrap_or_else(|| "remote-openapi.yaml".to_string());
            (body, label)
        } else {
            let path = if Path::new(ctx.raw_locator).is_file() {
                Path::new(ctx.raw_locator).to_path_buf()
            } else {
                ctx.pack_dir.join(ctx.raw_locator)
            };
            let body = fs::read_to_string(&path)
                .map_err(|e| format!("read OpenAPI file '{}': {e}", path.display()))?;
            let label = path
                .file_name()
                .and_then(|n| n.to_str())
                .unwrap_or("openapi.yaml")
                .to_string();
            (body, label)
        };

        extract_openapi_from_str(ctx.source_id, &file_label, &raw, control, on_progress)
    }
}
