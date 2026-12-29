//! Unit tests for single-capability Tool-Use assembler (T012 · BDD #2).

use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::code_graph::LocalCodeEvidenceProvider;
use crate::llm::capability_assembler::{
    assemble_capability_with_invoker, AssembleCapabilityRequest, MAX_ASSEMBLER_TOKENS,
    MAX_ASSEMBLER_TURNS,
};
use crate::llm::client::{LlmToolCall, LlmTurnResponse};
use crate::llm::types::LlmConnectionConfig;
use crate::map_db::{
    compute_operation_contract_hash, load_capability_yaml, BusinessObjectSpec, MapDb, OperationIR,
    SourceRef,
};

fn make_temp_dir(tag: &str) -> PathBuf {
    let nanos = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos();
    let dir = std::env::temp_dir().join(format!("fde_006_{tag}_{nanos}"));
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn seed_wms_pack(dir: &std::path::Path) -> MapDb {
    let db = MapDb::open_for_pack(dir).unwrap();
    db.upsert_business_object(&BusinessObjectSpec {
        object_id: "wms.inventory".into(),
        system_id: "wms-api".into(),
        title: "仓储库存".into(),
        primary_key: "sku_id".into(),
        state_field: Some("stock_status".into()),
        states: vec!["normal".into(), "frozen".into()],
        default_readback_op: Some("wms-api::inventory_get".into()),
        links: vec![],
        spec_hash: String::new(),
    })
    .unwrap();
    for (op_id, method, path, mutation) in [
        ("wms-api::inventory_get", "GET", "/api/wms/inventory/{}", false),
        ("wms-api::inventory_adjust", "POST", "/api/wms/inventory/adjust", true),
    ] {
        let mut op = OperationIR {
            op_id: op_id.into(),
            connector_id: "wms-api".into(),
            method: method.into(),
            norm_path: path.into(),
            encoding: "json".into(),
            mutation,
            success_codes: vec!["0".into()],
            request_schema: serde_json::json!({ "type": "object", "properties": { "sku_id": { "type": "string" } } }),
            response_schema: serde_json::json!({ "type": "object", "properties": { "available_qty": { "type": "integer" } } }),
            contract_hash: String::new(),
            evidence_tier: "source_confirmed".into(),
            upstream_stale: false,
            source_refs: vec![SourceRef { kind: "har".into(), locator: "wms.har".into(), anchor: None }],
            updated_at: "2026-12-29T00:00:00Z".into(),
        };
        op.contract_hash = compute_operation_contract_hash(&op);
        db.upsert_operation_ir(&op).unwrap();
    }
    db
}

fn valid_capability_json(op_id: &str) -> String {
    serde_json::json!({
        "id": "wms.inventory.adjust",
        "name": "调整仓储可用库存",
        "description": "校验单次调减不超 50 件后提交调账并回读可用库存",
        "object_id": "wms.inventory",
        "domain": "inventory",
        "action_kind": "mutation",
        "execution_mode": "declarative",
        "operation_dependencies": [
            { "op_id": "wms-api::inventory_get", "role": "readback" },
            { "op_id": op_id, "role": "gate" }
        ],
        "gate_operations": [op_id],
        "input_schema": { "type": "object", "properties": { "sku_id": { "type": "string" }, "delta": { "type": "integer" } } },
        "query_pipeline": { "timeout": "10s", "steps": [{ "id": "get_stock", "op": "call", "connector_id": "wms-api", "endpoint_id": "inventory_get" }] },
        "readback_spec": { "op_id": "wms-api::inventory_get", "match_fields": ["available_qty"], "timeout_ms": 5000 },
        "guardrails": [{ "id": "max_delta", "expr": "input.delta >= -50 && input.delta <= 50", "message": "单次调账不可超过 50 件" }],
        "required_permissions": { "match": "ALL", "keys": ["wms:inventory:adjust"] },
        "approval_review": {
            "mode": "confirm",
            "highlights": [{ "label": "调账数量", "value_expr": "input.delta", "emphasis": "warning" }],
            "editable_fields": [{ "id": "delta", "label": "调账数量", "type": "number", "min": -50, "max": 50 }]
        }
    })
    .to_string()
}

#[test]
fn assembler_runs_bounded_tool_use_and_persists_ssot_yaml_and_hypergraph() {
    let tmp = make_temp_dir("assembler_ok");
    let repo = tmp.join("repo");
    fs::create_dir_all(&repo).unwrap();
    fs::write(repo.join("adjust.go"), "package stock\n// max delta 50\nfunc Adjust(delta int) error { return nil }\n").unwrap();
    let _db = seed_wms_pack(&tmp);

    let provider = LocalCodeEvidenceProvider::new(&tmp, Some(&repo));
    let req = AssembleCapabilityRequest {
        pack_dir: tmp.to_string_lossy().to_string(),
        object_id: "wms.inventory".into(),
        intent: "调整仓库可用库存".into(),
        seed_op_ids: vec!["wms-api::inventory_get".into(), "wms-api::inventory_adjust".into()],
        code_evidence_source: Some("local_graph".into()),
        llm: LlmConnectionConfig::default(),
    };

    let mut step = 0usize;
    let res = assemble_capability_with_invoker(&req, &provider, |_msgs, _tools| {
        step += 1;
        if step == 1 {
            Ok(LlmTurnResponse {
                content: None,
                tool_calls: vec![
                    LlmToolCall {
                        id: "tc1".into(),
                        name: "read_source_slice".into(),
                        arguments: serde_json::json!({ "rel_path": "adjust.go", "start_line": 1, "end_line": 20 }),
                    },
                    LlmToolCall {
                        id: "tc2".into(),
                        name: "lookup_operation_contract".into(),
                        arguments: serde_json::json!({ "op_id": "wms-api::inventory_adjust" }),
                    },
                ],
                estimated_tokens: 1200,
            })
        } else {
            Ok(LlmTurnResponse {
                content: Some(valid_capability_json("wms-api::inventory_adjust")),
                tool_calls: vec![],
                estimated_tokens: 1400,
            })
        }
    })
    .expect("assembly should succeed");

    assert_eq!(res.capability_id, "wms.inventory.adjust");
    assert_eq!(res.tool_turns_used, 2);
    assert!(res.tokens_used <= MAX_ASSEMBLER_TOKENS);
    assert!(res.evidence_refs.iter().any(|r| r.contains("adjust.go")));
    let loaded = load_capability_yaml(&tmp, "wms.inventory.adjust").unwrap();
    assert_eq!(loaded.object_id, "wms.inventory");
    assert_eq!(loaded.spec_hash, res.spec_hash);
    let _ = fs::remove_dir_all(&tmp);
}

#[test]
fn assembler_rejects_fabricated_op_id_and_enforces_turn_and_token_caps() {
    let tmp = make_temp_dir("assembler_guard");
    let _db = seed_wms_pack(&tmp);
    let provider = LocalCodeEvidenceProvider::new(&tmp, None);
    let req = AssembleCapabilityRequest {
        pack_dir: tmp.to_string_lossy().to_string(),
        object_id: "wms.inventory".into(),
        intent: "test".into(),
        seed_op_ids: vec![],
        code_evidence_source: None,
        llm: LlmConnectionConfig::default(),
    };

    // 1. Hallucinated op_id -> FK violation
    let fk_err = assemble_capability_with_invoker(&req, &provider, |_, _| {
        Ok(LlmTurnResponse {
            content: Some(valid_capability_json("wms-api::fabricated_op")),
            tool_calls: vec![],
            estimated_tokens: 500,
        })
    })
    .unwrap_err();
    assert!(fk_err.contains("ASSEMBLER_FK_VIOLATION"), "got: {fk_err}");

    // 2. Exceeds 16k token cap
    let tok_err = assemble_capability_with_invoker(&req, &provider, |_, _| {
        Ok(LlmTurnResponse {
            content: Some(valid_capability_json("wms-api::inventory_adjust")),
            tool_calls: vec![],
            estimated_tokens: MAX_ASSEMBLER_TOKENS + 1,
        })
    })
    .unwrap_err();
    assert!(tok_err.contains("ASSEMBLER_BUDGET_EXCEEDED"), "got: {tok_err}");

    // 3. Loops past MAX_ASSEMBLER_TURNS (8)
    let mut loop_cnt = 0usize;
    let turn_err = assemble_capability_with_invoker(&req, &provider, |_, _| {
        loop_cnt += 1;
        Ok(LlmTurnResponse {
            content: None,
            tool_calls: vec![LlmToolCall {
                id: format!("tc_{loop_cnt}"),
                name: "lookup_operation_contract".into(),
                arguments: serde_json::json!({ "op_id": "wms-api::inventory_get" }),
            }],
            estimated_tokens: 100,
        })
    })
    .unwrap_err();
    assert_eq!(loop_cnt, MAX_ASSEMBLER_TURNS);
    assert!(turn_err.contains("ASSEMBLER_BUDGET_EXCEEDED"), "got: {turn_err}");
    let _ = fs::remove_dir_all(&tmp);
}
