//! Whitelisted live verification runner & scrubbed RuntimeEvidence receipt issuer (Spec Kit 006 · T025).

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::fs;
use std::path::Path;
use std::time::Duration;

use crate::guard_allowlist::{
    enforce_live_verify_guard_with_confirmation, enforce_redirect_target,
};
use crate::ingestion::har_curl::strip_to_type_skeleton;
use crate::map_db::{
    load_capability_yaml, now_rfc3339, CapabilityIR, DepHypergraphEdge, MapDb, OperationIR,
    RuntimeReceipt,
};

use super::mapping::{
    append_signed_receipt_to_lock, build_bound_url_and_body, compute_raw_to_mapped_rows,
    resolve_connector_base_url, resolve_local_staging_headers_and_scope, RawMappedPreviewRow,
    ReceiptScopeView,
};

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LiveVerifyRequest {
    pub pack_dir: String,
    pub capability_id: String,
    pub env: String,
    pub allowed_test_hosts: Vec<String>,
    pub input_json: String,
    pub confirm_write: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub override_file: Option<String>,
    #[serde(default)]
    pub post_read_only_confirmed: bool,
    #[serde(default = "default_use_staging_profile")]
    pub use_staging_profile: bool,
}

fn default_use_staging_profile() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct LiveVerifyResponse {
    pub promoted: bool,
    pub evidence_tier: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub receipt: Option<RuntimeReceipt>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub blocking_reason: Option<String>,
    #[serde(default)]
    pub mapped_rows: Vec<RawMappedPreviewRow>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub receipt_scope: Option<ReceiptScopeView>,
}

#[derive(Debug, Clone)]
pub struct LiveHttpCall {
    pub method: String,
    pub url: String,
    pub body: serde_json::Value,
    pub headers: HashMap<String, String>,
}

#[derive(Debug, Clone)]
pub struct LiveHttpResponse {
    pub status_code: u16,
    pub body: serde_json::Value,
    pub is_mock: bool,
}

pub trait LiveTransport {
    fn execute(
        &self,
        call: &LiveHttpCall,
        allowed_test_hosts: &[String],
    ) -> Result<LiveHttpResponse, String>;
}

pub struct ReqwestLiveTransport;

impl LiveTransport for ReqwestLiveTransport {
    fn execute(
        &self,
        call: &LiveHttpCall,
        allowed_test_hosts: &[String],
    ) -> Result<LiveHttpResponse, String> {
        let client = reqwest::blocking::Client::builder()
            .timeout(Duration::from_secs(15))
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .map_err(|e| format!("build live http client: {e}"))?;

        let method = reqwest::Method::from_bytes(call.method.to_ascii_uppercase().as_bytes())
            .map_err(|e| format!("invalid http method '{}': {e}", call.method))?;
        let mut req_builder = client.request(method, &call.url);
        for (hk, hv) in &call.headers {
            if !hk.trim().is_empty() {
                req_builder = req_builder.header(hk, hv);
            }
        }
        if !matches!(call.method.to_ascii_uppercase().as_str(), "GET" | "HEAD" | "OPTIONS") {
            req_builder = req_builder.json(&call.body);
        }
        let resp = req_builder.send().map_err(|e| format!("live http send failed: {e}"))?;
        let status = resp.status();
        if status.is_redirection() {
            let loc = resp
                .headers()
                .get(reqwest::header::LOCATION)
                .and_then(|v| v.to_str().ok())
                .unwrap_or("");
            enforce_redirect_target(&call.url, loc, &call.method, allowed_test_hosts)?;
            return Err(format!("REDIRECT_NOT_FOLLOWED: status {} to '{}'", status.as_u16(), loc));
        }
        let text = resp.text().unwrap_or_default();
        let body = serde_json::from_str(&text).unwrap_or_else(|_| serde_json::json!({}));
        Ok(LiveHttpResponse {
            status_code: status.as_u16(),
            body,
            is_mock: false,
        })
    }
}

fn check_business_success(resp: &LiveHttpResponse, success_codes: &[String]) -> Result<(), String> {
    if !(200..300).contains(&resp.status_code) {
        return Err(format!("LIVE_HTTP_STATUS_FAILED: HTTP {}", resp.status_code));
    }
    if let Some(obj) = resp.body.as_object() {
        for key in ["code", "errcode", "errCode", "statusCode", "retCode"] {
            if let Some(v) = obj.get(key) {
                let code_str = v
                    .as_str()
                    .map(String::from)
                    .or_else(|| v.as_i64().map(|n| n.to_string()));
                if let Some(c) = code_str {
                    if !success_codes.is_empty() && !success_codes.iter().any(|s| s == &c) {
                        return Err(format!(
                            "BUSINESS_CODE_MISMATCH: got '{c}', allowed {:?}",
                            success_codes
                        ));
                    }
                }
                break;
            }
        }
    }
    Ok(())
}

fn lookup_field<'a>(body: &'a serde_json::Value, field: &str) -> Option<&'a serde_json::Value> {
    body.get("data")
        .and_then(|d| d.get(field))
        .or_else(|| body.get(field))
}

fn verify_readback_fields(
    match_fields: &[String],
    input: &serde_json::Value,
    write_resp: &serde_json::Value,
    readback_resp: &serde_json::Value,
) -> Result<Vec<String>, String> {
    if match_fields.is_empty() {
        return Err("READBACK_MISMATCH: readback_spec.match_fields is empty".to_string());
    }
    let mut matched = Vec::with_capacity(match_fields.len());
    for field in match_fields {
        let actual = lookup_field(readback_resp, field).ok_or_else(|| {
            format!("READBACK_MISMATCH: field '{field}' missing from authoritative readback")
        })?;
        let expected = input
            .get("expected")
            .and_then(|e| e.get(field))
            .or_else(|| lookup_field(write_resp, field))
            .or_else(|| input.get(field));
        let Some(exp_val) = expected else {
            return Err(format!(
                "READBACK_MISMATCH: no expected value for field '{field}' to compare"
            ));
        };
        if actual != exp_val {
            return Err(format!(
                "READBACK_MISMATCH: field '{field}' expected {:?}, readback returned {:?}",
                exp_val, actual
            ));
        }
        matched.push(field.clone());
    }
    Ok(matched)
}

fn pick_primary_op<'a>(cap: &CapabilityIR, ops: &'a [OperationIR]) -> Option<&'a OperationIR> {
    let want_role = if cap.action_kind == "mutation" { "save" } else { "query" };
    if let Some(dep) = cap.operation_dependencies.iter().find(|d| d.role == want_role) {
        if let Some(found) = ops.iter().find(|o| o.op_id == dep.op_id) {
            return Some(found);
        }
    }
    ops.first()
}

fn issue_and_persist_receipt(
    pack_dir: &Path,
    db: &MapDb,
    cap: &CapabilityIR,
    primary_op: &OperationIR,
    all_ops: &[OperationIR],
    env: &str,
    status_code: u16,
    readback_matched: bool,
    matched_fields: Vec<String>,
    raw_resp_body: &serde_json::Value,
) -> Result<RuntimeReceipt, String> {
    let scrubbed_shape = strip_to_type_skeleton(raw_resp_body);
    let scrubbed_summary = serde_json::json!({
        "statusCode": status_code,
        "responseShape": scrubbed_shape,
        "readbackMatched": readback_matched,
        "matchedFieldCount": matched_fields.len(),
    });
    let validated_at = now_rfc3339();
    let digest_input = serde_json::json!({
        "capabilityId": cap.id,
        "opId": primary_op.op_id,
        "env": env,
        "boundContractHash": primary_op.contract_hash,
        "boundSpecHash": cap.spec_hash,
        "scrubbedSummary": scrubbed_summary,
    });
    let trace_digest = hex::encode(Sha256::digest(digest_input.to_string().as_bytes()));
    let receipt_id = format!("rcpt_{}", &trace_digest[..16]);

    let receipt = RuntimeReceipt {
        receipt_id: receipt_id.clone(),
        op_id: primary_op.op_id.clone(),
        capability_id: cap.id.clone(),
        env: env.to_string(),
        bound_contract_hash: primary_op.contract_hash.clone(),
        bound_spec_hash: cap.spec_hash.clone(),
        trace_digest,
        readback_matched,
        matched_fields,
        scrubbed_summary,
        validated_at,
    };

    db.insert_runtime_receipt(&receipt)?;
    for op in all_ops {
        let mut promoted_op = op.clone();
        promoted_op.evidence_tier = "runtime_validated".to_string();
        promoted_op.upstream_stale = false;
        db.upsert_operation_ir(&promoted_op)?;
        db.upsert_dep_edge(&DepHypergraphEdge {
            from_kind: "runtime_evidence".to_string(),
            from_id: receipt_id.clone(),
            to_kind: "operation".to_string(),
            to_id: op.op_id.clone(),
            relation: "attests".to_string(),
            bound_hash: op.contract_hash.clone(),
        })?;
    }
    db.upsert_dep_edge(&DepHypergraphEdge {
        from_kind: "runtime_evidence".to_string(),
        from_id: receipt_id.clone(),
        to_kind: "capability".to_string(),
        to_id: cap.id.clone(),
        relation: "attests".to_string(),
        bound_hash: cap.spec_hash.clone(),
    })?;

    let ev_dir = pack_dir.join(".fde").join("evidence");
    fs::create_dir_all(&ev_dir).map_err(|e| format!("create evidence dir: {e}"))?;
    let ev_json = serde_json::to_string_pretty(&receipt).map_err(|e| format!("serialize receipt: {e}"))?;
    fs::write(ev_dir.join(format!("{receipt_id}.json")), ev_json)
        .map_err(|e| format!("write evidence receipt file: {e}"))?;
    Ok(receipt)
}

pub fn live_verify_capability_with_transport(
    req: &LiveVerifyRequest,
    transport: &dyn LiveTransport,
) -> Result<LiveVerifyResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let cap = load_capability_yaml(pack_dir, &req.capability_id)?;
    let db = MapDb::open_for_pack(pack_dir)?;

    let mut dep_ops = Vec::new();
    for dep in &cap.operation_dependencies {
        if let Some(op) = db.get_operation_ir(&dep.op_id)? {
            dep_ops.push(op);
        }
    }
    let primary_op = pick_primary_op(&cap, &dep_ops)
        .cloned()
        .ok_or_else(|| format!("OPERATION_NOT_FOUND: no registered operations for '{}'", cap.id))?;

    let input_val: serde_json::Value =
        serde_json::from_str(&req.input_json).map_err(|e| format!("INVALID_INPUT_JSON: {e}"))?;

    let base_url = resolve_connector_base_url(pack_dir, &primary_op.connector_id, req.override_file.as_deref());
    let (target_url, req_body) =
        build_bound_url_and_body(&base_url, &primary_op.norm_path, &primary_op.method, &input_val)?;
    let eff_post_confirmed = cap.post_read_only_confirmed || req.post_read_only_confirmed;
    enforce_live_verify_guard_with_confirmation(
        &req.env,
        &target_url,
        &primary_op.method,
        &cap.action_kind,
        &req.allowed_test_hosts,
        eff_post_confirmed,
    )?;

    let (local_headers, scope) = if req.use_staging_profile {
        resolve_local_staging_headers_and_scope(pack_dir, &primary_op.connector_id, &req.env)
    } else {
        (
            HashMap::new(),
            ReceiptScopeView {
                actor: "studio_operator".into(),
                role: "fde".into(),
                tenant_id: "local".into(),
                env: req.env.clone(),
                attestation_origin: "studio_local".into(),
            },
        )
    };

    if cap.action_kind == "query" {
        let resp = transport.execute(
            &LiveHttpCall {
                method: primary_op.method.clone(),
                url: target_url,
                body: req_body,
                headers: local_headers,
            },
            &req.allowed_test_hosts,
        )?;
        if resp.is_mock {
            return Ok(LiveVerifyResponse {
                promoted: false,
                evidence_tier: primary_op.evidence_tier.clone(),
                receipt: None,
                blocking_reason: Some("MOCK_RESULT_CANNOT_PROMOTE: mock responses cannot promote runtime_validated".into()),
                mapped_rows: vec![],
                receipt_scope: Some(scope),
            });
        }
        check_business_success(&resp, &primary_op.success_codes)?;
        let mapped_rows = compute_raw_to_mapped_rows(&cap, &resp.body);
        let receipt = issue_and_persist_receipt(
            pack_dir, &db, &cap, &primary_op, &dep_ops, &req.env, resp.status_code, true, vec![], &resp.body,
        )?;
        append_signed_receipt_to_lock(pack_dir, &receipt, &scope)?;
        return Ok(LiveVerifyResponse {
            promoted: true,
            evidence_tier: "runtime_validated".to_string(),
            receipt: Some(receipt),
            blocking_reason: None,
            mapped_rows,
            receipt_scope: Some(scope),
        });
    }

    // Mutation: require confirm_write + readback_spec + authoritative readback full-key match.
    if !req.confirm_write {
        return Ok(LiveVerifyResponse {
            promoted: false,
            evidence_tier: primary_op.evidence_tier.clone(),
            receipt: None,
            blocking_reason: Some("WRITE_CONFIRMATION_REQUIRED: confirmWrite must be true to execute staging write".into()),
            mapped_rows: vec![],
            receipt_scope: Some(scope),
        });
    }
    let rb_spec = cap.readback_spec.as_ref().ok_or_else(|| {
        "READBACK_SPEC_REQUIRED: mutation capability must declare readback_spec".to_string()
    })?;
    let rb_op = db
        .get_operation_ir(&rb_spec.op_id)?
        .ok_or_else(|| format!("READBACK_OP_NOT_FOUND: '{}'", rb_spec.op_id))?;
    let rb_base = resolve_connector_base_url(pack_dir, &rb_op.connector_id, req.override_file.as_deref());
    let (rb_url, rb_body) =
        build_bound_url_and_body(&rb_base, &rb_op.norm_path, &rb_op.method, &input_val)?;
    enforce_live_verify_guard_with_confirmation(
        &req.env,
        &rb_url,
        &rb_op.method,
        "query",
        &req.allowed_test_hosts,
        eff_post_confirmed,
    )?;

    let write_resp = transport.execute(
        &LiveHttpCall {
            method: primary_op.method.clone(),
            url: target_url,
            body: req_body,
            headers: local_headers.clone(),
        },
        &req.allowed_test_hosts,
    )?;
    if write_resp.is_mock {
        return Ok(LiveVerifyResponse {
            promoted: false,
            evidence_tier: primary_op.evidence_tier.clone(),
            receipt: None,
            blocking_reason: Some("MOCK_RESULT_CANNOT_PROMOTE: mock write cannot promote runtime_validated".into()),
            mapped_rows: vec![],
            receipt_scope: Some(scope),
        });
    }
    check_business_success(&write_resp, &primary_op.success_codes)?;

    let (rb_headers, _) = if req.use_staging_profile {
        resolve_local_staging_headers_and_scope(pack_dir, &rb_op.connector_id, &req.env)
    } else {
        (HashMap::new(), scope.clone())
    };
    let rb_resp = transport.execute(
        &LiveHttpCall {
            method: rb_op.method.clone(),
            url: rb_url,
            body: rb_body,
            headers: rb_headers,
        },
        &req.allowed_test_hosts,
    )?;
    if rb_resp.is_mock {
        return Ok(LiveVerifyResponse {
            promoted: false,
            evidence_tier: primary_op.evidence_tier.clone(),
            receipt: None,
            blocking_reason: Some("MOCK_RESULT_CANNOT_PROMOTE: mock readback cannot promote".into()),
            mapped_rows: vec![],
            receipt_scope: Some(scope),
        });
    }
    check_business_success(&rb_resp, &rb_op.success_codes)?;

    match verify_readback_fields(&rb_spec.match_fields, &input_val, &write_resp.body, &rb_resp.body) {
        Ok(matched_fields) => {
            if !dep_ops.iter().any(|o| o.op_id == rb_op.op_id) {
                dep_ops.push(rb_op);
            }
            let mapped_rows = compute_raw_to_mapped_rows(&cap, &rb_resp.body);
            let receipt = issue_and_persist_receipt(
                pack_dir, &db, &cap, &primary_op, &dep_ops, &req.env, write_resp.status_code, true, matched_fields, &rb_resp.body,
            )?;
            append_signed_receipt_to_lock(pack_dir, &receipt, &scope)?;
            Ok(LiveVerifyResponse {
                promoted: true,
                evidence_tier: "runtime_validated".to_string(),
                receipt: Some(receipt),
                blocking_reason: None,
                mapped_rows,
                receipt_scope: Some(scope),
            })
        }
        Err(reason) => Ok(LiveVerifyResponse {
            promoted: false,
            evidence_tier: primary_op.evidence_tier.clone(),
            receipt: None,
            blocking_reason: Some(reason),
            mapped_rows: vec![],
            receipt_scope: Some(scope),
        }),
    }
}

pub fn live_verify_capability_core(req: &LiveVerifyRequest) -> Result<LiveVerifyResponse, String> {
    live_verify_capability_with_transport(req, &ReqwestLiveTransport)
}
