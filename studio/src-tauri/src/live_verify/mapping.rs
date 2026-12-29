//! Live verify URL parameter substitution (`PathEscape` + GET query encoding),
//! `Raw -> Mapped` preview computation, and scope-bound signed `receipts.lock.json` helper (Spec 008).

use hmac::{Hmac, Mac};
use serde::{Deserialize, Serialize};
use sha2::Sha256;
use std::collections::HashMap;
use std::path::Path;

use crate::enrollment::ssot::{load_receipts_lock, save_receipts_lock, LockedRuntimeReceipt};
use crate::enrollment::staging_auth::staging_auth_get_profile_core;
use crate::map_db::{CapabilityIR, RuntimeReceipt};

type HmacSha256 = Hmac<Sha256>;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RawMappedPreviewRow {
    pub field: String,
    pub label: String,
    pub raw_value: serde_json::Value,
    pub mapped_value: serde_json::Value,
    pub visibility: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub transform_applied: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ReceiptScopeView {
    pub actor: String,
    pub role: String,
    pub tenant_id: String,
    pub env: String,
    pub attestation_origin: String,
}

/// RFC 3986 path segment escaping (`PathEscape`) so `{id}` substitution never injects `/` or `?`.
pub fn path_escape_segment(raw: &str) -> String {
    let mut out = String::with_capacity(raw.len());
    for b in raw.as_bytes() {
        let ch = *b as char;
        if ch.is_ascii_alphanumeric() || matches!(ch, '-' | '_' | '.' | '~') {
            out.push(ch);
        } else {
            out.push_str(&format!("%{:02X}", b));
        }
    }
    out
}

fn scalar_to_string(v: &serde_json::Value) -> Option<String> {
    match v {
        serde_json::Value::String(s) => Some(s.clone()),
        serde_json::Value::Number(n) => Some(n.to_string()),
        serde_json::Value::Bool(b) => Some(b.to_string()),
        _ => None,
    }
}

/// Substitutes `{param}` path placeholders using `PathEscape` and encodes remaining scalar input fields
/// as GET query parameters (or returns remaining JSON body for POST/PUT/PATCH).
pub fn build_bound_url_and_body(
    base_url: &str,
    norm_path: &str,
    method: &str,
    input: &serde_json::Value,
) -> Result<(String, serde_json::Value), String> {
    let input_obj = input.as_object();
    let mut used_path_keys = std::collections::HashSet::new();
    let mut resolved_segs = Vec::new();
    for seg in norm_path.split('/') {
        if seg.starts_with('{') && seg.ends_with('}') && seg.len() > 2 {
            let key = &seg[1..seg.len() - 1];
            let val = input_obj
                .and_then(|m| m.get(key))
                .and_then(scalar_to_string)
                .ok_or_else(|| format!("MISSING_PATH_PARAM: required path parameter '{{{key}}}' missing in inputJson"))?;
            used_path_keys.insert(key.to_string());
            resolved_segs.push(path_escape_segment(&val));
        } else {
            resolved_segs.push(seg.to_string());
        }
    }
    let resolved_path = resolved_segs.join("/");
    let mut full_url = format!("{}{}", base_url.trim_end_matches('/'), resolved_path);

    let is_query_only = matches!(method.to_ascii_uppercase().as_str(), "GET" | "HEAD" | "OPTIONS");
    if is_query_only {
        if let Some(obj) = input_obj {
            let mut serializer = url::form_urlencoded::Serializer::new(String::new());
            let mut has_q = false;
            for (k, v) in obj {
                if used_path_keys.contains(k) || k == "expected" {
                    continue;
                }
                if let Some(s) = scalar_to_string(v) {
                    serializer.append_pair(k, &s);
                    has_q = true;
                }
            }
            if has_q {
                let qs = serializer.finish();
                if full_url.contains('?') {
                    full_url.push('&');
                } else {
                    full_url.push('?');
                }
                full_url.push_str(&qs);
            }
        }
        return Ok((full_url, serde_json::json!({})));
    }

    // For POST/PUT/PATCH: strip consumed path params from body
    let mut body_map = serde_json::Map::new();
    if let Some(obj) = input_obj {
        for (k, v) in obj {
            if !used_path_keys.contains(k) && k != "expected" {
                body_map.insert(k.clone(), v.clone());
            }
        }
    }
    Ok((full_url, serde_json::Value::Object(body_map)))
}

/// Loads connector headers (e.g. `x-c3-token`, `Cookie`) and scope metadata from local `.fde-local.json`.
/// Never persisted to Git or runtime receipts.
pub fn resolve_local_staging_headers_and_scope(
    pack_dir: &Path,
    connector_id: &str,
    env: &str,
) -> (HashMap<String, String>, ReceiptScopeView) {
    let mut headers = HashMap::new();
    let mut scope = ReceiptScopeView {
        actor: "studio_operator".to_string(),
        role: "fde".to_string(),
        tenant_id: "local".to_string(),
        env: env.to_string(),
        attestation_origin: "studio_local".to_string(),
    };
    if let Ok(profile) = staging_auth_get_profile_core(pack_dir) {
        if let Some(a) = profile.actor.filter(|s| !s.trim().is_empty()) {
            scope.actor = a;
        }
        if let Some(r) = profile.role.filter(|s| !s.trim().is_empty()) {
            scope.role = r;
        }
        if let Some(t) = profile.tenant_id.filter(|s| !s.trim().is_empty()) {
            scope.tenant_id = t;
        }
        if let Some(global_hdrs) = profile.connector_headers.get("*") {
            headers.extend(global_hdrs.clone());
        }
        if let Some(conn_hdrs) = profile.connector_headers.get(connector_id) {
            headers.extend(conn_hdrs.clone());
        }
    }
    (headers, scope)
}

/// Computes `Raw -> Mapped` preview rows applying `CapabilityIR.output_mappings` (rename, unit scale, enum map, visibility).
pub fn compute_raw_to_mapped_rows(
    cap: &CapabilityIR,
    raw_resp: &serde_json::Value,
) -> Vec<RawMappedPreviewRow> {
    let data_obj = raw_resp
        .get("data")
        .and_then(|d| d.as_object())
        .or_else(|| raw_resp.as_object());
    let Some(obj) = data_obj else {
        return vec![];
    };

    let mut rows = Vec::new();
    if !cap.output_mappings.is_empty() {
        for m in &cap.output_mappings {
            let src = m
                .get("sourceField")
                .or_else(|| m.get("source_field"))
                .and_then(|v| v.as_str())
                .unwrap_or("");
            if src.is_empty() {
                continue;
            }
            let Some(raw_val) = obj.get(src) else { continue };
            let target = m
                .get("targetField")
                .or_else(|| m.get("target_field"))
                .and_then(|v| v.as_str())
                .unwrap_or(src);
            let label = m
                .get("label")
                .and_then(|v| v.as_str())
                .unwrap_or(target);
            let visibility = m
                .get("visibility")
                .and_then(|v| v.as_str())
                .unwrap_or("show");

            let mut mapped = raw_val.clone();
            let mut transform_applied: Option<String> = None;

            if let Some(scale) = m.get("unitScale").or_else(|| m.get("unit_scale")).and_then(|v| v.as_f64()) {
                if let Some(num) = raw_val.as_f64() {
                    let scaled = (num * scale * 100.0).round() / 100.0;
                    mapped = serde_json::json!(scaled);
                    transform_applied = Some(format!("×{scale}"));
                }
            }
            if let Some(em) = m.get("enumMap").or_else(|| m.get("enum_map")).and_then(|v| v.as_object()) {
                if let Some(s) = scalar_to_string(raw_val) {
                    if let Some(lbl) = em.get(&s) {
                        mapped = lbl.clone();
                        transform_applied = Some("enum".to_string());
                    }
                }
            }
            if visibility == "mask" {
                mapped = serde_json::json!("***");
            } else if visibility == "hide_from_ai" {
                mapped = serde_json::json!("[HIDDEN]");
            }
            rows.push(RawMappedPreviewRow {
                field: target.to_string(),
                label: label.to_string(),
                raw_value: if visibility == "mask" { serde_json::json!("[MASKED]") } else { raw_val.clone() },
                mapped_value: mapped,
                visibility: visibility.to_string(),
                transform_applied,
            });
        }
        if !rows.is_empty() {
            return rows;
        }
    }

    for (k, v) in obj.iter().take(12) {
        rows.push(RawMappedPreviewRow {
            field: k.clone(),
            label: k.clone(),
            raw_value: v.clone(),
            mapped_value: v.clone(),
            visibility: "show".to_string(),
            transform_applied: None,
        });
    }
    rows
}

fn sign_scoped_receipt(receipt: &RuntimeReceipt, scope: &ReceiptScopeView) -> String {
    let key = std::env::var("FDE_STUDIO_RECEIPT_KEY")
        .unwrap_or_else(|_| "fde-studio-local-receipt-attestation-v1".to_string());
    let mut mac = HmacSha256::new_from_slice(key.as_bytes()).expect("hmac key");
    let canonical = format!(
        "{}|{}|{}|{}|{}|{}|{}|{}|{}",
        receipt.receipt_id,
        receipt.capability_id,
        receipt.op_id,
        receipt.bound_contract_hash,
        receipt.bound_spec_hash,
        scope.actor,
        scope.role,
        scope.tenant_id,
        scope.env
    );
    mac.update(canonical.as_bytes());
    hex::encode(mac.finalize().into_bytes())
}

/// Persists a scope-bound signed receipt into Git SSOT `receipts.lock.json` (zero auth headers/PII).
pub fn append_signed_receipt_to_lock(
    pack_dir: &Path,
    receipt: &RuntimeReceipt,
    scope: &ReceiptScopeView,
) -> Result<(), String> {
    let mut lock = load_receipts_lock(pack_dir);
    let sig = sign_scoped_receipt(receipt, scope);
    let locked = LockedRuntimeReceipt {
        receipt: receipt.clone(),
        actor: Some(scope.actor.clone()),
        role: Some(scope.role.clone()),
        tenant_id: Some(scope.tenant_id.clone()),
        attestation_origin: scope.attestation_origin.clone(),
        signature: sig,
    };
    lock.receipts
        .retain(|r| !(r.receipt.capability_id == receipt.capability_id && r.receipt.op_id == receipt.op_id));
    lock.receipts.push(locked);
    save_receipts_lock(pack_dir, &lock)?;
    Ok(())
}

pub(crate) fn resolve_connector_base_url(
    pack_dir: &Path,
    connector_id: &str,
    override_file: Option<&str>,
) -> String {
    if let Some(ov) = override_file.map(str::trim).filter(|s| !s.is_empty()) {
        let ov_path = pack_dir.join(ov);
        if let Ok(raw) = std::fs::read_to_string(&ov_path) {
            if let Ok(val) = serde_json::from_str::<serde_json::Value>(&raw) {
                if let Some(u) = val
                    .get("connectors")
                    .and_then(|c| c.get(connector_id))
                    .and_then(|c| c.get("base_url").or_else(|| c.get("baseUrl")))
                    .and_then(|v| v.as_str())
                {
                    if !u.trim().is_empty() {
                        return u.trim().trim_end_matches('/').to_string();
                    }
                }
            }
        }
    }
    if let Ok(ov) = crate::git_ops::read_local_overrides_core(pack_dir) {
        if let Some(u) = ov.connector_urls.get(connector_id) {
            if !u.trim().is_empty() {
                return u.trim().trim_end_matches('/').to_string();
            }
        }
    }
    let conn_path = pack_dir.join("connectors").join(format!("{connector_id}.yaml"));
    if let Ok(raw) = std::fs::read_to_string(&conn_path) {
        if let Ok(val) = serde_yaml::from_str::<serde_json::Value>(&raw) {
            if let Some(u) = val.get("base_url").and_then(|v| v.as_str()) {
                if !u.trim().is_empty() {
                    return u.trim().trim_end_matches('/').to_string();
                }
            }
        }
    }
    "https://test.internal".to_string()
}
