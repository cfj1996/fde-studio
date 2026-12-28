use sha2::{Digest, Sha256};
use std::fs;
use std::path::Path;

use super::{
    fetch_remote_url_text, is_http_url, ExtractedFact, ExtractionContext, JobControl,
    SourceExtractor,
};

pub struct OpenApiExtractor;

const HTTP_METHODS: [&str; 7] = ["get", "post", "put", "patch", "delete", "head", "options"];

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

/// Recursively strips external `$ref` URLs and server host URLs from OpenAPI schema objects to prevent SSRF.
fn strip_ssrf_fields(val: &serde_json::Value) -> serde_json::Value {
    match val {
        serde_json::Value::Object(map) => {
            let mut clean = serde_json::Map::new();
            for (k, v) in map {
                let kl = k.to_ascii_lowercase();
                if kl == "servers" || kl == "host" || kl == "schemes" || kl == "base_url" {
                    continue;
                }
                if k == "$ref" {
                    if let Some(s) = v.as_str() {
                        if s.starts_with("http://") || s.starts_with("https://") {
                            continue;
                        }
                    }
                }
                clean.insert(k.clone(), strip_ssrf_fields(v));
            }
            serde_json::Value::Object(clean)
        }
        serde_json::Value::Array(arr) => {
            serde_json::Value::Array(arr.iter().map(strip_ssrf_fields).collect())
        }
        other => other.clone(),
    }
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

            let clean_params = op_val
                .get("parameters")
                .map(strip_ssrf_fields)
                .unwrap_or_else(|| serde_json::json!([]));
            let clean_req_body = op_val
                .get("requestBody")
                .map(strip_ssrf_fields)
                .unwrap_or(serde_json::Value::Null);
            let clean_responses = op_val
                .get("responses")
                .map(strip_ssrf_fields)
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

    // Also extract component schemas as entity_schema facts (SSRF-stripped)
    if let Some(schemas) = doc
        .get("components")
        .and_then(|c| c.get("schemas"))
        .and_then(|s| s.as_object())
    {
        for (schema_name, schema_val) in schemas {
            control.check_point()?;
            let clean = strip_ssrf_fields(schema_val);
            let canonical = serde_json::to_string(&clean).unwrap_or_default();
            let digest = hex::encode(Sha256::digest(canonical.as_bytes()));
            facts.push(ExtractedFact {
                fact_id: format!("openapi:{source_id}:schema:{schema_name}"),
                fact_type: "entity_schema".to_string(),
                title: format!("Schema {schema_name}"),
                anchor: Some(format!("{file_label}#/components/schemas/{schema_name}")),
                digest,
                payload_json: serde_json::json!({ "name": schema_name, "schema": clean }),
                domain_hint: "schemas".to_string(),
                body_for_fts: format!("schema {schema_name} {canonical}"),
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
