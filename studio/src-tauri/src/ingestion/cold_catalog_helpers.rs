//! Helper functions for Cold Catalog unit inference, OpenAPI schema extraction, and shared path rules.

use std::collections::{HashMap, HashSet};

use crate::map_db::SourceRef;

use super::types::ExtractedFact;

pub(crate) struct AggOp {
    pub op_id: String,
    pub connector_id: String,
    pub protocol: String,
    pub method: String,
    pub norm_path: String,
    pub dispatch_key: String,
    pub encoding: String,
    pub side_effect_class: String,
    pub summary: String,
    pub evidence_tier: String,
    pub client_hint: Option<String>,
    pub request_schema: serde_json::Value,
    pub response_schema: serde_json::Value,
    pub source_refs: Vec<SourceRef>,
    pub unit_hits: HashMap<String, usize>,
    pub file_hits: HashSet<String>,
    pub provenances: Vec<(String, String, String, usize, Option<String>, Option<String>, String)>,
}

const SHARED_PATH_PREFIXES: &[&str] = &[
    "/oss/",
    "/upload",
    "/dict/",
    "/category/",
    "/auth/",
    "/common/",
    "/file/",
];

pub fn is_shared_utility_path(norm_path: &str) -> bool {
    let lower = norm_path.trim().to_ascii_lowercase();
    SHARED_PATH_PREFIXES.iter().any(|p| lower.starts_with(p))
        || lower.contains("/upload")
        || lower.contains("/dict-")
}

pub(crate) fn slugify_unit(raw: &str) -> String {
    let mut out = String::new();
    let mut prev_us = false;
    for ch in raw.chars() {
        if ch.is_ascii_alphanumeric() {
            out.push(ch.to_ascii_lowercase());
            prev_us = false;
        } else if ch == '_' || ch == '-' || ch == '/' || ch.is_whitespace() {
            if !prev_us && !out.is_empty() {
                out.push('_');
                prev_us = true;
            }
        } else if !ch.is_ascii() {
            out.push(ch);
            prev_us = false;
        }
    }
    let trimmed = out.trim_matches('_').to_string();
    if trimmed.is_empty() {
        "default".to_string()
    } else {
        trimmed
    }
}

pub(crate) fn humanize_unit_title(slug: &str) -> String {
    match slug {
        "goods" => "商品管理 (goods)".to_string(),
        "order" | "orders" => "订单管理 (order)".to_string(),
        "merchant" => "商家/分销 (merchant)".to_string(),
        "coupon" | "marketing" => "营销/优惠券 (marketing)".to_string(),
        "user" | "member" => "会员/用户 (member)".to_string(),
        other => other.to_string(),
    }
}

pub(crate) fn infer_unit_from_fact(kind: &str, f: &ExtractedFact) -> (String, String, String, String) {
    let p = &f.payload_json;
    if kind == "openapi" {
        if let Some(tag) = p
            .get("tags")
            .and_then(|v| v.as_array())
            .and_then(|a| a.first())
            .and_then(|v| v.as_str())
            .filter(|s| !s.trim().is_empty())
        {
            let slug = slugify_unit(tag);
            return (
                format!("tag:{slug}"),
                tag.trim().to_string(),
                slug,
                "openapi_tag".to_string(),
            );
        }
    }

    if let Some(file) = p.get("file").and_then(|v| v.as_str()) {
        let norm_file = file.replace('\\', "/");
        for anchor in ["src/pages/", "src/views/", "pages/", "views/"] {
            if let Some(idx) = norm_file.find(anchor) {
                let rest = &norm_file[idx + anchor.len()..];
                if let Some(seg) = rest.split('/').next().filter(|s| !s.is_empty()) {
                    let stem = seg.split('.').next().unwrap_or(seg);
                    let slug = slugify_unit(stem);
                    return (
                        format!("route:{slug}"),
                        humanize_unit_title(&slug),
                        slug,
                        "route".to_string(),
                    );
                }
            }
        }
        if norm_file.contains("/api/") || norm_file.starts_with("api/") {
            if let Some(fname) = norm_file.rsplit('/').next() {
                let stem = fname.split('.').next().unwrap_or(fname);
                let base = stem
                    .trim_end_matches("Manage")
                    .trim_end_matches("Api")
                    .trim_end_matches("API")
                    .trim_end_matches("Groups")
                    .trim_end_matches("Group");
                let slug = slugify_unit(if base.is_empty() { stem } else { base });
                return (
                    format!("dir:{slug}"),
                    humanize_unit_title(&slug),
                    slug,
                    "directory".to_string(),
                );
            }
        }
        let slug = slugify_unit(&f.domain_hint);
        return (
            format!("dir:{slug}"),
            humanize_unit_title(&slug),
            slug,
            "directory".to_string(),
        );
    }

    let slug = slugify_unit(&f.domain_hint);
    (
        format!("dir:{slug}"),
        humanize_unit_title(&slug),
        slug,
        "directory".to_string(),
    )
}

pub(crate) fn extract_openapi_schemas(
    payload: &serde_json::Value,
) -> (serde_json::Value, serde_json::Value) {
    let mut req_props = serde_json::Map::new();
    if let Some(params) = payload.get("parameters").and_then(|v| v.as_array()) {
        for p in params {
            let in_loc = p.get("in").and_then(|v| v.as_str()).unwrap_or("query");
            // Swagger 2.0 `in == "body"`: expand `schema.properties` directly into `req_props`
            if in_loc == "body" {
                if let Some(schema) = p.get("schema") {
                    let req_set: HashSet<&str> = schema
                        .get("required")
                        .and_then(|v| v.as_array())
                        .map(|a| a.iter().filter_map(|x| x.as_str()).collect())
                        .unwrap_or_default();
                    if let Some(props) = schema.get("properties").and_then(|v| v.as_object()) {
                        for (k, v) in props {
                            let mut entry = v.clone();
                            if let Some(obj) = entry.as_object_mut() {
                                obj.insert("in".into(), serde_json::json!("body"));
                                if req_set.contains(k.as_str()) {
                                    obj.insert("required".into(), serde_json::json!(true));
                                }
                            }
                            req_props.insert(k.clone(), entry);
                        }
                        continue;
                    }
                }
            }
            if let Some(name) = p.get("name").and_then(|v| v.as_str()) {
                let ty = p
                    .get("schema")
                    .and_then(|s| s.get("type"))
                    .or_else(|| p.get("type"))
                    .and_then(|v| v.as_str())
                    .unwrap_or("string");
                let req = p.get("required").and_then(|v| v.as_bool()).unwrap_or(false);
                req_props.insert(
                    name.to_string(),
                    serde_json::json!({ "type": ty, "in": in_loc, "required": req }),
                );
            }
        }
    }
    if let Some(rb) = payload.get("requestBody") {
        if let Some(body_schema) = rb
            .pointer("/content/application~1json/schema")
            .or_else(|| rb.pointer("/content/multipart~1form-data/schema"))
            .or_else(|| rb.pointer("/content/application~1x-www-form-urlencoded/schema"))
        {
            if let Some(props) = body_schema.get("properties").and_then(|v| v.as_object()) {
                for (k, v) in props {
                    req_props.insert(k.clone(), v.clone());
                }
            }
        }
    }
    let req_schema = if req_props.is_empty() {
        serde_json::json!({})
    } else {
        serde_json::json!({ "type": "object", "properties": req_props })
    };

    let resp_schema = payload
        .pointer("/responses/200/content/application~1json/schema")
        .or_else(|| payload.pointer("/responses/default/content/application~1json/schema"))
        .or_else(|| payload.pointer("/responses/200/schema"))
        .or_else(|| payload.pointer("/responses/default/schema"))
        .cloned()
        .unwrap_or_else(|| serde_json::json!({}));

    (req_schema, resp_schema)
}

pub(crate) fn infer_encoding_from_fact(payload: &serde_json::Value, method: &str) -> String {
    if let Some(rb) = payload.get("requestBody") {
        if rb.pointer("/content/multipart~1form-data").is_some() {
            return "multipart".to_string();
        }
        if rb.pointer("/content/application~1x-www-form-urlencoded").is_some() {
            return "form".to_string();
        }
    }
    let raw = payload.to_string().to_ascii_lowercase();
    if raw.contains("multipart") || raw.contains("uploadexcel") || raw.contains("formdata") {
        return "multipart".to_string();
    }
    if matches!(method, "GET" | "HEAD" | "OPTIONS") {
        "query".to_string()
    } else {
        "json".to_string()
    }
}

pub(crate) fn extract_fact_schemas(
    source_kind: &str,
    p: &serde_json::Value,
) -> (serde_json::Value, serde_json::Value) {
    if source_kind == "openapi" {
        return extract_openapi_schemas(p);
    }
    let mut props = serde_json::Map::new();
    if let Some(keys) = p.get("paramKeys").and_then(|v| v.as_array()) {
        for k in keys {
            if let Some(ks) = k.as_str() {
                props.insert(ks.to_string(), serde_json::json!({ "type": "string" }));
            }
        }
    }
    let rs = if props.is_empty() {
        serde_json::json!({})
    } else {
        serde_json::json!({ "type": "object", "properties": props })
    };
    (rs, serde_json::json!({}))
}
