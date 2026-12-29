//! Canonical 4-layer IR entities (`BusinessObject`, `OperationIR`, `RuntimeEvidence`, `DepHypergraph`)
//! and SQLite CRUD store for Spec Kit 006 (`data-model.md` §2).

use regex::Regex;
use rusqlite::{params, OptionalExtension};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::sync::OnceLock;

use super::schema::MapDb;
use super::types::now_rfc3339;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ObjectLink {
    pub name: String,
    pub target_object: String,
    pub join_key: String,
    pub cardinality: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BusinessObjectSpec {
    pub object_id: String,
    pub system_id: String,
    pub title: String,
    pub primary_key: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub state_field: Option<String>,
    #[serde(default)]
    pub states: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub default_readback_op: Option<String>,
    #[serde(default)]
    pub links: Vec<ObjectLink>,
    #[serde(default)]
    pub spec_hash: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BusinessObjectSummary {
    #[serde(flatten)]
    pub spec: BusinessObjectSpec,
    pub capability_count: usize,
    pub validated_count: usize,
    pub stale_count: usize,
    pub updated_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct SourceRef {
    pub kind: String,
    pub locator: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub anchor: Option<String>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct OperationIR {
    pub op_id: String,
    pub connector_id: String,
    pub method: String,
    pub norm_path: String,
    pub encoding: String,
    pub mutation: bool,
    pub success_codes: Vec<String>,
    pub request_schema: serde_json::Value,
    pub response_schema: serde_json::Value,
    pub contract_hash: String,
    pub evidence_tier: String,
    pub upstream_stale: bool,
    pub source_refs: Vec<SourceRef>,
    pub updated_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeReceipt {
    pub receipt_id: String,
    pub op_id: String,
    pub capability_id: String,
    pub env: String,
    pub bound_contract_hash: String,
    pub bound_spec_hash: String,
    pub trace_digest: String,
    pub readback_matched: bool,
    pub matched_fields: Vec<String>,
    pub scrubbed_summary: serde_json::Value,
    pub validated_at: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct DepHypergraphEdge {
    pub from_kind: String,
    pub from_id: String,
    pub to_kind: String,
    pub to_id: String,
    pub relation: String,
    pub bound_hash: String,
}

pub fn canonical_json_value(v: &serde_json::Value) -> serde_json::Value {
    match v {
        serde_json::Value::Object(map) => {
            let mut sorted = BTreeMap::new();
            for (k, val) in map {
                sorted.insert(k.clone(), canonical_json_value(val));
            }
            let mut out = serde_json::Map::new();
            for (k, val) in sorted {
                out.insert(k, val);
            }
            serde_json::Value::Object(out)
        }
        serde_json::Value::Array(arr) => {
            serde_json::Value::Array(arr.iter().map(canonical_json_value).collect())
        }
        _ => v.clone(),
    }
}

pub fn compute_canonical_sha256(v: &serde_json::Value) -> String {
    let norm = canonical_json_value(v);
    let raw = serde_json::to_string(&norm).unwrap_or_default();
    hex::encode(Sha256::digest(raw.as_bytes()))
}

pub fn compute_operation_contract_hash(op: &OperationIR) -> String {
    let payload = serde_json::json!({
        "method": op.method.to_ascii_uppercase(),
        "normPath": op.norm_path,
        "encoding": op.encoding,
        "mutation": op.mutation,
        "successCodes": op.success_codes,
        "requestSchema": op.request_schema,
        "responseSchema": op.response_schema,
    });
    compute_canonical_sha256(&payload)
}

pub fn compute_object_spec_hash(obj: &BusinessObjectSpec) -> String {
    let payload = serde_json::json!({
        "objectId": obj.object_id,
        "systemId": obj.system_id,
        "title": obj.title,
        "primaryKey": obj.primary_key,
        "stateField": obj.state_field,
        "states": obj.states,
        "defaultReadbackOp": obj.default_readback_op,
        "links": obj.links,
    });
    compute_canonical_sha256(&payload)
}

fn object_id_regex() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[a-z][a-z0-9_-]*\.[a-z][a-z0-9_-]*$").unwrap())
}

pub fn validate_business_object(obj: &BusinessObjectSpec) -> Result<(), String> {
    if !object_id_regex().is_match(&obj.object_id) {
        return Err(format!("INVALID_OBJECT_ID: '{}' must match <system>.<entity>", obj.object_id));
    }
    if obj.system_id.trim().is_empty() || obj.primary_key.trim().is_empty() {
        return Err("INVALID_OBJECT: systemId and primaryKey are required".to_string());
    }
    if obj.title.trim().is_empty() || obj.title.chars().count() > 64 {
        return Err("INVALID_OBJECT: title must be 1..=64 chars".to_string());
    }
    if obj.states.len() > 64 {
        return Err("INVALID_OBJECT: states max length is 64".to_string());
    }
    for link in &obj.links {
        if !matches!(link.cardinality.as_str(), "one_to_one" | "one_to_many" | "many_to_one") {
            return Err(format!("INVALID_OBJECT_LINK: unsupported cardinality '{}'", link.cardinality));
        }
    }
    Ok(())
}

pub fn validate_operation_ir(op: &OperationIR) -> Result<(), String> {
    if op.op_id.trim().is_empty() || op.connector_id.trim().is_empty() {
        return Err("INVALID_OPERATION: opId and connectorId are required".to_string());
    }
    if !matches!(
        op.method.as_str(),
        "GET" | "POST" | "PUT" | "PATCH" | "DELETE" | "HEAD" | "OPTIONS" | "MCP_TOOL" | "UNKNOWN"
    ) {
        return Err(format!("INVALID_OPERATION_METHOD: '{}'", op.method));
    }
    if !matches!(op.encoding.as_str(), "json" | "form" | "multipart" | "query" | "mcp") {
        return Err(format!("INVALID_OPERATION_ENCODING: '{}'", op.encoding));
    }
    if !matches!(
        op.evidence_tier.as_str(),
        "discovered" | "source_confirmed" | "runtime_validated" | "stale" | "blocked"
    ) {
        return Err(format!("INVALID_EVIDENCE_TIER: '{}'", op.evidence_tier));
    }
    if op.success_codes.is_empty() || op.source_refs.is_empty() {
        return Err("INVALID_OPERATION: successCodes and sourceRefs must be non-empty".to_string());
    }
    Ok(())
}

impl MapDb {
    pub fn upsert_business_object(&self, obj: &BusinessObjectSpec) -> Result<BusinessObjectSpec, String> {
        validate_business_object(obj)?;
        let mut stored = obj.clone();
        stored.spec_hash = compute_object_spec_hash(&stored);
        let now = now_rfc3339();
        let spec_json = serde_json::to_string(&stored).map_err(|e| format!("serialize object: {e}"))?;
        self.conn()
            .execute(
                "INSERT INTO business_objects(object_id, system_id, title, primary_key, state_field, default_readback_op, spec_hash, spec_json, updated_at) \
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9) \
                 ON CONFLICT(object_id) DO UPDATE SET system_id=excluded.system_id, title=excluded.title, primary_key=excluded.primary_key, \
                 state_field=excluded.state_field, default_readback_op=excluded.default_readback_op, spec_hash=excluded.spec_hash, \
                 spec_json=excluded.spec_json, updated_at=excluded.updated_at",
                params![
                    stored.object_id,
                    stored.system_id,
                    stored.title,
                    stored.primary_key,
                    stored.state_field,
                    stored.default_readback_op,
                    stored.spec_hash,
                    spec_json,
                    now
                ],
            )
            .map_err(|e| format!("upsert business_object: {e}"))?;
        Ok(stored)
    }

    pub fn list_business_objects(&self) -> Result<Vec<BusinessObjectSummary>, String> {
        let mut stmt = self
            .conn()
            .prepare("SELECT spec_json, updated_at FROM business_objects ORDER BY object_id ASC")
            .map_err(|e| format!("prepare list_business_objects: {e}"))?;
        let rows = stmt
            .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))
            .map_err(|e| format!("query list_business_objects: {e}"))?;
        let mut out = Vec::new();
        for (spec_str, updated_at) in rows.flatten() {
            let Ok(spec) = serde_json::from_str::<BusinessObjectSpec>(&spec_str) else {
                continue;
            };
            let (cap_cnt, val_cnt, stale_cnt): (i64, i64, i64) = self
                .conn()
                .query_row(
                    r#"
                    SELECT
                        COUNT(DISTINCT co.capability_id),
                        COUNT(DISTINCT CASE WHEN o.evidence_tier = 'runtime_validated' AND o.upstream_stale = 0 THEN co.capability_id END),
                        COUNT(DISTINCT CASE WHEN o.evidence_tier = 'stale' OR o.upstream_stale = 1 THEN co.capability_id END)
                    FROM capability_operations co
                    JOIN operations o ON o.op_id = co.op_id
                    WHERE co.object_id = ?1
                    "#,
                    params![spec.object_id],
                    |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)),
                )
                .unwrap_or((0, 0, 0));
            out.push(BusinessObjectSummary {
                spec,
                capability_count: cap_cnt.max(0) as usize,
                validated_count: val_cnt.max(0) as usize,
                stale_count: stale_cnt.max(0) as usize,
                updated_at,
            });
        }
        Ok(out)
    }

    pub fn upsert_operation_ir(&self, op: &OperationIR) -> Result<OperationIR, String> {
        validate_operation_ir(op)?;
        let mut stored = op.clone();
        stored.method = stored.method.to_ascii_uppercase();
        if stored.contract_hash.trim().is_empty() {
            stored.contract_hash = compute_operation_contract_hash(&stored);
        }
        if stored.updated_at.trim().is_empty() {
            stored.updated_at = now_rfc3339();
        }
        let schema_json = serde_json::json!({
            "request": stored.request_schema,
            "response": stored.response_schema,
        })
        .to_string();
        let sc_json = serde_json::to_string(&stored.success_codes).unwrap_or_else(|_| "[\"0\"]".into());
        let refs_json = serde_json::to_string(&stored.source_refs).unwrap_or_else(|_| "[]".into());
        self.conn()
            .execute(
                r#"
                INSERT INTO operations(
                    op_id, connector_id, method, norm_path, encoding, mutation, success_codes_json,
                    contract_hash, evidence_tier, schema_json, source_refs_json, upstream_stale, updated_at
                ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13)
                ON CONFLICT(op_id) DO UPDATE SET
                    connector_id = excluded.connector_id,
                    method = excluded.method,
                    norm_path = excluded.norm_path,
                    encoding = excluded.encoding,
                    mutation = excluded.mutation,
                    success_codes_json = excluded.success_codes_json,
                    contract_hash = excluded.contract_hash,
                    evidence_tier = excluded.evidence_tier,
                    schema_json = excluded.schema_json,
                    source_refs_json = excluded.source_refs_json,
                    upstream_stale = excluded.upstream_stale,
                    updated_at = excluded.updated_at
                "#,
                params![
                    stored.op_id,
                    stored.connector_id,
                    stored.method,
                    stored.norm_path,
                    stored.encoding,
                    if stored.mutation { 1i64 } else { 0i64 },
                    sc_json,
                    stored.contract_hash,
                    stored.evidence_tier,
                    schema_json,
                    refs_json,
                    if stored.upstream_stale { 1i64 } else { 0i64 },
                    stored.updated_at
                ],
            )
            .map_err(|e| format!("upsert operation_ir: {e}"))?;
        Ok(stored)
    }

    pub fn get_operation_ir(&self, op_id: &str) -> Result<Option<OperationIR>, String> {
        self.conn()
            .query_row(
                r#"
                SELECT op_id, connector_id, method, norm_path, encoding, mutation, success_codes_json,
                       contract_hash, evidence_tier, schema_json, source_refs_json, upstream_stale, updated_at
                FROM operations WHERE op_id = ?1
                "#,
                params![op_id],
                row_to_operation_ir,
            )
            .optional()
            .map_err(|e| format!("get operation_ir: {e}"))
    }

    pub fn list_operations_ir(
        &self,
        connector_id: Option<&str>,
        evidence_tier: Option<&str>,
        query: Option<&str>,
        unassigned_only: bool,
        offset: usize,
        limit: usize,
    ) -> Result<(Vec<OperationIR>, usize), String> {
        let mut stmt = self
            .conn()
            .prepare(
                r#"
                SELECT o.op_id, o.connector_id, o.method, o.norm_path, o.encoding, o.mutation,
                       o.success_codes_json, o.contract_hash, o.evidence_tier, o.schema_json,
                       o.source_refs_json, o.upstream_stale, o.updated_at,
                       (SELECT COUNT(*) FROM capability_operations co WHERE co.op_id = o.op_id) AS assigned_cnt
                FROM operations o
                ORDER BY o.connector_id ASC, o.norm_path ASC, o.method ASC
                "#,
            )
            .map_err(|e| format!("prepare list_operations_ir: {e}"))?;
        let q_lower = query.map(|s| s.trim().to_ascii_lowercase()).filter(|s| !s.is_empty());
        let rows = stmt
            .query_map([], |r| Ok((row_to_operation_ir(r)?, r.get::<_, i64>(13)?)))
            .map_err(|e| format!("query list_operations_ir: {e}"))?;
        let mut filtered: Vec<OperationIR> = Vec::new();
        for (op, assigned_cnt) in rows.flatten() {
            if let Some(cid) = connector_id.filter(|s| !s.trim().is_empty()) {
                if op.connector_id != cid {
                    continue;
                }
            }
            if let Some(tier) = evidence_tier.filter(|s| !s.trim().is_empty()) {
                if op.evidence_tier != tier {
                    continue;
                }
            }
            if unassigned_only && assigned_cnt > 0 {
                continue;
            }
            if let Some(ref q) = q_lower {
                let hay = format!("{} {} {}", op.op_id, op.method, op.norm_path).to_ascii_lowercase();
                if !hay.contains(q) {
                    continue;
                }
            }
            filtered.push(op);
        }
        let total = filtered.len();
        let eff_limit = if limit == 0 { 50 } else { limit.min(500) };
        let items = filtered.into_iter().skip(offset).take(eff_limit).collect();
        Ok((items, total))
    }

    pub fn link_capability_operation(
        &self,
        capability_id: &str,
        object_id: Option<&str>,
        op_id: &str,
        role: &str,
    ) -> Result<(), String> {
        self.conn()
            .execute(
                "INSERT OR REPLACE INTO capability_operations(capability_id, object_id, op_id, role) VALUES (?1, ?2, ?3, ?4)",
                params![capability_id, object_id, op_id, role],
            )
            .map_err(|e| format!("link_capability_operation: {e}"))?;
        Ok(())
    }

    pub fn upsert_dep_edge(&self, edge: &DepHypergraphEdge) -> Result<(), String> {
        self.conn()
            .execute(
                r#"
                INSERT OR REPLACE INTO dep_hypergraph(from_kind, from_id, to_kind, to_id, relation, bound_hash)
                VALUES (?1, ?2, ?3, ?4, ?5, ?6)
                "#,
                params![edge.from_kind, edge.from_id, edge.to_kind, edge.to_id, edge.relation, edge.bound_hash],
            )
            .map_err(|e| format!("upsert_dep_edge: {e}"))?;
        Ok(())
    }

    pub fn insert_runtime_receipt(&self, r: &RuntimeReceipt) -> Result<(), String> {
        if !matches!(r.env.as_str(), "dev" | "staging") {
            return Err(format!("PROD_ENV_FORBIDDEN: runtime_receipt env '{}' not permitted", r.env));
        }
        let mf_json = serde_json::to_string(&r.matched_fields).unwrap_or_else(|_| "[]".into());
        let sum_json = serde_json::to_string(&r.scrubbed_summary).unwrap_or_else(|_| "{}".into());
        self.conn()
            .execute(
                r#"
                INSERT OR REPLACE INTO runtime_receipts(
                    receipt_id, op_id, capability_id, env, bound_contract_hash, bound_spec_hash,
                    trace_digest, readback_matched, matched_fields_json, scrubbed_summary_json, validated_at
                ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
                "#,
                params![
                    r.receipt_id,
                    r.op_id,
                    r.capability_id,
                    r.env,
                    r.bound_contract_hash,
                    r.bound_spec_hash,
                    r.trace_digest,
                    if r.readback_matched { 1i64 } else { 0i64 },
                    mf_json,
                    sum_json,
                    r.validated_at
                ],
            )
            .map_err(|e| format!("insert_runtime_receipt: {e}"))?;
        Ok(())
    }
}

fn row_to_operation_ir(r: &rusqlite::Row<'_>) -> rusqlite::Result<OperationIR> {
    let sc_str: String = r.get(6)?;
    let schema_str: String = r.get(9)?;
    let refs_str: String = r.get(10)?;
    let schema_val: serde_json::Value =
        serde_json::from_str(&schema_str).unwrap_or_else(|_| serde_json::json!({}));
    Ok(OperationIR {
        op_id: r.get(0)?,
        connector_id: r.get(1)?,
        method: r.get(2)?,
        norm_path: r.get(3)?,
        encoding: r.get(4)?,
        mutation: r.get::<_, i64>(5)? != 0,
        success_codes: serde_json::from_str(&sc_str).unwrap_or_else(|_| vec!["0".into()]),
        request_schema: schema_val.get("request").cloned().unwrap_or_else(|| serde_json::json!({})),
        response_schema: schema_val.get("response").cloned().unwrap_or_else(|| serde_json::json!({})),
        contract_hash: r.get(7)?,
        evidence_tier: r.get(8)?,
        upstream_stale: r.get::<_, i64>(11)? != 0,
        source_refs: serde_json::from_str(&refs_str).unwrap_or_default(),
        updated_at: r.get(12)?,
    })
}
