//! O(1) single-capability Tool-Use assembler (Spec Kit 006 · FR-003 / T016).
//!
//! Replaces `.take(120)` full-map planning with bounded per-capability synthesis:
//! - Hard budget caps: `MAX_ASSEMBLER_TURNS = 8`, `MAX_ASSEMBLER_TOKENS = 16_000`.
//! - Exposes 4 read-only local tools (`search_symbols`, `get_call_chain`, `read_source_slice`, `lookup_operation_contract`).
//! - Enforces anti-hallucination FK guard against `operations.op_id` before writing SSOT `capabilities/*.yaml`
//!   and `dep_hypergraph` edges.

use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::path::Path;

use crate::code_graph::{CodeEvidenceProvider, LocalCodeEvidenceProvider};
use crate::map_db::{
    validate_capability_ir, write_capability_yaml, CapabilityIR, DepHypergraphEdge, MapDb,
};

use super::client::{call_studio_llm_with_tools, parse_llm_json_value, LlmTurnResponse};
use super::types::LlmConnectionConfig;

pub const MAX_ASSEMBLER_TURNS: usize = 8;
pub const MAX_ASSEMBLER_TOKENS: usize = 16_000;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AssembleCapabilityRequest {
    pub pack_dir: String,
    pub object_id: String,
    pub intent: String,
    #[serde(default)]
    pub seed_op_ids: Vec<String>,
    #[serde(default)]
    pub code_evidence_source: Option<String>,
    pub llm: LlmConnectionConfig,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct AssembleCapabilityResponse {
    pub capability_id: String,
    pub yaml_path: String,
    pub spec_hash: String,
    pub tool_turns_used: usize,
    pub tokens_used: usize,
    pub evidence_refs: Vec<String>,
    pub validation_passed: bool,
    pub warnings: Vec<String>,
}

pub fn assembler_tool_definitions() -> Vec<serde_json::Value> {
    vec![
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "search_symbols",
                "description": "Search code symbols (handlers, services, validators, DTOs) by keyword",
                "parameters": { "type": "object", "properties": { "query": { "type": "string" }, "limit": { "type": "integer" } }, "required": ["query"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "get_call_chain",
                "description": "Fetch 2-3 hop downstream call graph from seed symbol IDs",
                "parameters": { "type": "object", "properties": { "seed_symbol_ids": { "type": "array", "items": { "type": "string" } }, "max_hops": { "type": "integer" } }, "required": ["seed_symbol_ids"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "read_source_slice",
                "description": "Read a scrubbed <=120-line source slice by relative file path and line range",
                "parameters": { "type": "object", "properties": { "rel_path": { "type": "string" }, "start_line": { "type": "integer" }, "end_line": { "type": "integer" } }, "required": ["rel_path", "start_line", "end_line"] }
            }
        }),
        serde_json::json!({
            "type": "function",
            "function": {
                "name": "lookup_operation_contract",
                "description": "Inspect canonical OperationIR contract (method, norm_path, request/response schema, success_codes) by op_id",
                "parameters": { "type": "object", "properties": { "op_id": { "type": "string" } }, "required": ["op_id"] }
            }
        }),
    ]
}

fn dispatch_tool_call(
    db: &MapDb,
    provider: &dyn CodeEvidenceProvider,
    name: &str,
    args: &serde_json::Value,
    evidence_refs: &mut Vec<String>,
) -> serde_json::Value {
    match name {
        "search_symbols" => {
            let q = args.get("query").and_then(|v| v.as_str()).unwrap_or("");
            let lim = args.get("limit").and_then(|v| v.as_u64()).unwrap_or(15) as usize;
            match provider.search_symbols(q, lim) {
                Ok(hits) => serde_json::to_value(hits).unwrap_or_else(|_| serde_json::json!([])),
                Err(e) => serde_json::json!({ "error": e }),
            }
        }
        "get_call_chain" => {
            let seeds: Vec<String> = args
                .get("seed_symbol_ids")
                .and_then(|v| v.as_array())
                .map(|a| a.iter().filter_map(|x| x.as_str().map(String::from)).collect())
                .unwrap_or_default();
            let hops = args.get("max_hops").and_then(|v| v.as_u64()).unwrap_or(2) as usize;
            provider
                .get_call_chain(&seeds, hops)
                .unwrap_or_else(|e| serde_json::json!({ "error": e }))
        }
        "read_source_slice" => {
            let rel = args.get("rel_path").and_then(|v| v.as_str()).unwrap_or("");
            let s = args.get("start_line").and_then(|v| v.as_u64()).unwrap_or(1) as usize;
            let e = args.get("end_line").and_then(|v| v.as_u64()).unwrap_or(s as u64 + 60) as usize;
            match provider.read_source_slice(rel, s, e) {
                Ok(slice) => {
                    let anchor = format!("{}:L{}-L{}", slice.file_path, slice.start_line, slice.end_line);
                    if !evidence_refs.contains(&anchor) {
                        evidence_refs.push(anchor);
                    }
                    serde_json::to_value(slice).unwrap_or_else(|_| serde_json::json!({}))
                }
                Err(err) => serde_json::json!({ "error": err }),
            }
        }
        "lookup_operation_contract" => {
            let op_id = args.get("op_id").and_then(|v| v.as_str()).unwrap_or("");
            match db.get_operation_ir(op_id) {
                Ok(Some(op)) => serde_json::to_value(op).unwrap_or_else(|_| serde_json::json!({})),
                Ok(None) => serde_json::json!({ "error": format!("OPERATION_NOT_FOUND: {op_id}") }),
                Err(err) => serde_json::json!({ "error": err }),
            }
        }
        other => serde_json::json!({ "error": format!("UNKNOWN_TOOL: {other}") }),
    }
}

/// Core testable assembler parameterized by a turn invoker so tests can deterministically verify
/// budget limits (8 turns / 16k tokens), anti-hallucination FK checks, and SSOT YAML + hypergraph writes.
pub fn assemble_capability_with_invoker<F>(
    req: &AssembleCapabilityRequest,
    provider: &dyn CodeEvidenceProvider,
    mut invoke_turn: F,
) -> Result<AssembleCapabilityResponse, String>
where
    F: FnMut(&[serde_json::Value], &[serde_json::Value]) -> Result<LlmTurnResponse, String>,
{
    let pack_dir = Path::new(&req.pack_dir);
    let db = MapDb::open_for_pack(pack_dir)?;
    let tools = assembler_tool_definitions();

    let mut seed_ops = Vec::new();
    for oid in &req.seed_op_ids {
        if let Some(op) = db.get_operation_ir(oid)? {
            seed_ops.push(op);
        }
    }

    let sys = "你是 FDE Studio 能力编译器。围绕单一业务对象与用户目标，按需调用只读工具核实代码校验规则、状态机与权限，最终仅输出一个严格符合 CapabilityIR Schema 的 JSON 对象。绝不编造不存在的 op_id。";
    let user_init = serde_json::to_string(&serde_json::json!({
        "object_id": req.object_id,
        "intent": req.intent,
        "seed_operations": seed_ops,
    }))
    .unwrap_or_default();

    let mut messages = vec![
        serde_json::json!({ "role": "system", "content": sys }),
        serde_json::json!({ "role": "user", "content": user_init }),
    ];

    let mut turns_used = 0usize;
    let mut tokens_used = 0usize;
    let mut evidence_refs: Vec<String> = Vec::new();
    let mut final_json: Option<serde_json::Value> = None;

    for _ in 0..MAX_ASSEMBLER_TURNS {
        let turn = invoke_turn(&messages, &tools)?;
        turns_used += 1;
        tokens_used += turn.estimated_tokens;
        if tokens_used > MAX_ASSEMBLER_TOKENS {
            return Err(format!(
                "ASSEMBLER_BUDGET_EXCEEDED: tokens {tokens_used} exceeded cap {MAX_ASSEMBLER_TOKENS}"
            ));
        }
        if turn.tool_calls.is_empty() {
            let txt = turn
                .content
                .ok_or_else(|| "ASSEMBLER_EMPTY_OUTPUT: LLM returned neither tool_calls nor content".to_string())?;
            final_json = Some(parse_llm_json_value(&txt)?);
            break;
        }
        let tc_json: Vec<serde_json::Value> = turn
            .tool_calls
            .iter()
            .map(|tc| {
                serde_json::json!({
                    "id": tc.id,
                    "type": "function",
                    "function": { "name": tc.name, "arguments": tc.arguments.to_string() }
                })
            })
            .collect();
        messages.push(serde_json::json!({
            "role": "assistant",
            "content": turn.content.unwrap_or_default(),
            "tool_calls": tc_json
        }));
        for tc in &turn.tool_calls {
            let out = dispatch_tool_call(&db, provider, &tc.name, &tc.arguments, &mut evidence_refs);
            messages.push(serde_json::json!({
                "role": "tool",
                "tool_call_id": tc.id,
                "name": tc.name,
                "content": out.to_string()
            }));
        }
    }

    let Some(val) = final_json else {
        return Err(format!(
            "ASSEMBLER_BUDGET_EXCEEDED: reached max {MAX_ASSEMBLER_TURNS} turns without final CapabilityIR"
        ));
    };

    let mut cap: CapabilityIR =
        serde_json::from_value(val).map_err(|e| format!("DRAFT_VALIDATION_FAILED: parse CapabilityIR: {e}"))?;
    if cap.object_id.trim().is_empty() {
        cap.object_id = req.object_id.clone();
    }
    validate_capability_ir(&cap).map_err(|e| format!("DRAFT_VALIDATION_FAILED: {e}"))?;

    // Strict Anti-Hallucination FK Guard: every referenced op_id MUST exist in `operations`.
    let mut verified_ops: HashSet<String> = HashSet::new();
    for dep in &cap.operation_dependencies {
        if db.get_operation_ir(&dep.op_id)?.is_none() {
            return Err(format!(
                "ASSEMBLER_FK_VIOLATION: op_id '{}' does not exist in operations catalog",
                dep.op_id
            ));
        }
        verified_ops.insert(dep.op_id.clone());
    }
    for gate_op in &cap.gate_operations {
        if !verified_ops.contains(gate_op) && db.get_operation_ir(gate_op)?.is_none() {
            return Err(format!(
                "ASSEMBLER_FK_VIOLATION: gate_operation '{}' does not exist in operations catalog",
                gate_op
            ));
        }
    }

    // Atomic SSOT YAML write + SQLite capability_operations + dep_hypergraph persistence
    let (yaml_path, saved_cap) = write_capability_yaml(pack_dir, &cap)?;
    for dep in &saved_cap.operation_dependencies {
        db.link_capability_operation(&saved_cap.id, Some(&saved_cap.object_id), &dep.op_id, &dep.role)?;
        if let Some(op) = db.get_operation_ir(&dep.op_id)? {
            db.upsert_dep_edge(&DepHypergraphEdge {
                from_kind: "operation".to_string(),
                from_id: op.op_id,
                to_kind: "capability".to_string(),
                to_id: saved_cap.id.clone(),
                relation: "depends_on".to_string(),
                bound_hash: op.contract_hash,
            })?;
        }
    }

    let rel_yaml = yaml_path
        .strip_prefix(pack_dir)
        .unwrap_or(&yaml_path)
        .to_string_lossy()
        .replace('\\', "/");

    Ok(AssembleCapabilityResponse {
        capability_id: saved_cap.id,
        yaml_path: rel_yaml,
        spec_hash: saved_cap.spec_hash,
        tool_turns_used: turns_used,
        tokens_used,
        evidence_refs,
        validation_passed: true,
        warnings: vec![],
    })
}

pub fn assemble_capability_core(
    req: &AssembleCapabilityRequest,
) -> Result<AssembleCapabilityResponse, String> {
    let pack_dir = Path::new(&req.pack_dir);
    let resolved_root = crate::code_graph::resolve_source_mount_root(pack_dir, None).ok();
    let provider = LocalCodeEvidenceProvider::new(pack_dir, resolved_root.as_deref());
    let llm_cfg = req.llm.clone();
    assemble_capability_with_invoker(req, &provider, |msgs, tools| {
        call_studio_llm_with_tools(&llm_cfg, "studio_capability_assemble", msgs, tools)
    })
}
