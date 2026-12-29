//! Unit & benchmark tests for lazy SSOT closure, Gate 6 (runtime evidence), and Gate 7 (consumer purity) (T022 · SC-003).

use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Instant;

use crate::map_db::{
    compute_operation_contract_hash, now_rfc3339, write_capability_yaml, write_object_yaml,
    ApprovalReviewSpec, BusinessObjectSpec, CapabilityIR, CapabilityOpDep, MapDb, OperationIR,
    PermissionReqSpec, ReadbackSpec, RuntimeReceipt, SourceRef,
};
use crate::subset_packager::{
    evaluate_gate_6_runtime_evidence, evaluate_gate_7_consumer_purity,
    expand_feature_ids_to_lit_operations,
};

static CTR: AtomicU64 = AtomicU64::new(1);

fn temp_pack(tag: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde_gates_v2_{}_{}_{}",
        tag,
        std::process::id(),
        CTR.fetch_add(1, Ordering::Relaxed)
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(dir.join("knowledge")).unwrap();
    dir
}

fn seed_cap(dir: &PathBuf, db: &MapDb, idx: usize, validated: bool, stale: bool) -> (CapabilityIR, OperationIR) {
    let obj_id = "wms.inventory";
    if idx == 0 {
        let obj = BusinessObjectSpec {
            object_id: obj_id.into(),
            system_id: "wms-api".into(),
            title: "库存".into(),
            primary_key: "sku_id".into(),
            state_field: None,
            states: vec![],
            default_readback_op: None,
            links: vec![],
            spec_hash: String::new(),
        };
        db.upsert_business_object(&obj).unwrap();
        write_object_yaml(dir, &obj).unwrap();
    }
    let op_id = format!("wms-api::op_{idx}");
    let mut op = OperationIR {
        op_id: op_id.clone(),
        connector_id: "wms-api".into(),
        method: "POST".into(),
        norm_path: format!("/api/wms/op/{idx}"),
        encoding: "json".into(),
        mutation: true,
        success_codes: vec!["0".into()],
        request_schema: serde_json::json!({"type":"object"}),
        response_schema: serde_json::json!({"type":"object"}),
        contract_hash: String::new(),
        evidence_tier: if validated { "runtime_validated" } else { "source_confirmed" }.into(),
        upstream_stale: stale,
        source_refs: vec![SourceRef {
            kind: "har".into(),
            locator: "seed.har".into(),
            anchor: None,
        }],
        updated_at: now_rfc3339(),
    };
    op.contract_hash = compute_operation_contract_hash(&op);
    db.upsert_operation_ir(&op).unwrap();

    let cap = CapabilityIR {
        id: format!("wms.inventory.op_{idx}"),
        name: format!("操作 {idx}"),
        description: None,
        object_id: obj_id.into(),
        domain: "inventory".into(),
        action_kind: "mutation".into(),
        execution_mode: "declarative".into(),
        operation_dependencies: vec![CapabilityOpDep {
            op_id: op_id.clone(),
            role: "save".into(),
        }],
        gate_operations: vec![op_id.clone()],
        input_schema: serde_json::json!({"type":"object"}),
        query_pipeline: Some(serde_json::json!({"steps":[]})),
        delegate: None,
        save_endpoint: None,
        readback_spec: Some(ReadbackSpec {
            op_id: op_id.clone(),
            match_fields: vec!["qty".into()],
            timeout_ms: 5000,
        }),
        guardrails: vec![],
        required_permissions: PermissionReqSpec {
            connector_id: Some("wms-api".into()),
            r#match: "ALL".into(),
            keys: vec!["wms:op".into()],
        },
        approval_review: Some(ApprovalReviewSpec {
            mode: "confirm".into(),
            highlights: vec![],
            editable_fields: vec![],
        }),
        side_effect_class: Some("mutation".into()),
        post_read_only_confirmed: false,
        locked_fields: vec![],
        output_mappings: vec![],
        spec_hash: String::new(),
    };
    let (_, written) = write_capability_yaml(dir, &cap).unwrap();
    if validated {
        db.insert_runtime_receipt(&RuntimeReceipt {
            receipt_id: format!("rcpt_{idx:016x}"),
            op_id: op.op_id.clone(),
            capability_id: written.id.clone(),
            env: "staging".into(),
            bound_contract_hash: op.contract_hash.clone(),
            bound_spec_hash: written.spec_hash.clone(),
            trace_digest: "a".repeat(64),
            readback_matched: true,
            matched_fields: vec!["qty".into()],
            scrubbed_summary: serde_json::json!({"ok":true}),
            validated_at: now_rfc3339(),
        })
        .unwrap();
    }
    (written, op)
}

#[test]
fn gate_6_blocks_unvalidated_stale_and_hash_mismatched_and_passes_valid_receipt() {
    let dir = temp_pack("g6");
    let db = MapDb::open_for_pack(&dir).unwrap();

    let (cap_ok, _) = seed_cap(&dir, &db, 0, true, false);
    let (cap_unval, _) = seed_cap(&dir, &db, 1, false, false);
    let (cap_stale, _) = seed_cap(&dir, &db, 2, true, true);
    let (cap_mismatch, mut op_m) = seed_cap(&dir, &db, 3, true, false);
    // Mutate op contract_hash after receipt issuance
    op_m.norm_path = "/api/wms/op/3/v2".into();
    op_m.contract_hash = compute_operation_contract_hash(&op_m);
    db.upsert_operation_ir(&op_m).unwrap();

    // Closure must preserve SSOT capability ID directly without synthesizing {cid}.{op}.
    let (expanded, _) = expand_feature_ids_to_lit_operations(&dir, &[cap_ok.id.clone()]);
    assert_eq!(expanded, vec![cap_ok.id.clone()]);

    let pass = evaluate_gate_6_runtime_evidence(&dir, &[cap_ok.id.clone()], &db).unwrap();
    assert!(pass.passed, "expected valid receipt to pass Gate 6: {:?}", pass.details);

    for bad_id in [&cap_unval.id, &cap_stale.id, &cap_mismatch.id] {
        let res = evaluate_gate_6_runtime_evidence(&dir, &[bad_id.clone()], &db).unwrap();
        assert!(!res.passed, "expected Gate 6 to block {bad_id}");
    }
    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn gate_7_blocks_internal_source_tokens_har_jsonl_and_symlinks() {
    let dir = temp_pack("g7");
    fs::write(
        dir.join("knowledge/guide.md"),
        "# 调账指南\n参考前端 src/views/Inventory.vue 与 x-source 采集锚点。\n",
    )
    .unwrap();
    fs::write(dir.join("capture.har"), "{}").unwrap();
    fs::write(dir.join("knowledge/trace.jsonl"), "{}\n").unwrap();
    #[cfg(unix)]
    std::os::unix::fs::symlink(dir.join("knowledge/guide.md"), dir.join("knowledge/link.md")).unwrap();

    let res = evaluate_gate_7_consumer_purity(&dir, &[]);
    assert!(!res.passed);
    let joined = res.details.join("\n");
    assert!(joined.contains(".vue"), "missing .vue violation: {joined}");
    assert!(joined.contains("x-source"), "missing x-source violation: {joined}");
    assert!(joined.contains(".har"), "missing .har violation: {joined}");
    assert!(joined.contains(".jsonl"), "missing .jsonl violation: {joined}");
    #[cfg(unix)]
    assert!(joined.contains("Symlink"), "missing symlink violation: {joined}");

    // Clean pack passes Gate 7
    let clean = temp_pack("g7_clean");
    fs::write(clean.join("knowledge/guide.md"), "# 调账指南\n支持按仓库与 SKU 调整库存。\n").unwrap();
    let ok = evaluate_gate_7_consumer_purity(&clean, &[]);
    assert!(ok.passed, "clean pack failed Gate 7: {:?}", ok.details);

    let _ = fs::remove_dir_all(&dir);
    let _ = fs::remove_dir_all(&clean);
}

#[test]
fn gate_6_and_gate_7_handle_1000_capabilities_under_1500ms() {
    let dir = temp_pack("bench_1k");
    let db = MapDb::open_for_pack(&dir).unwrap();
    let mut ids = Vec::with_capacity(1000);
    for i in 0..1000 {
        let (cap, _) = seed_cap(&dir, &db, i, true, false);
        ids.push(cap.id);
    }
    let start = Instant::now();
    let g6 = evaluate_gate_6_runtime_evidence(&dir, &ids, &db).unwrap();
    let g7 = evaluate_gate_7_consumer_purity(&dir, &ids);
    let elapsed = start.elapsed();
    assert!(g6.passed, "1k Gate 6 failed: {:?}", g6.details);
    assert!(g7.passed, "1k Gate 7 failed: {:?}", g7.details);
    assert!(
        elapsed.as_millis() < 1500,
        "1,000-capability Gate 6+7 took {}ms (limit < 1500ms)",
        elapsed.as_millis()
    );
    let _ = fs::remove_dir_all(&dir);
}
