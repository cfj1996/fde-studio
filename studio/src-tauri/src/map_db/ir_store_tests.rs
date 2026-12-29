use crate::map_db::{
    compute_operation_contract_hash, load_capability_yaml, load_object_yaml, now_rfc3339,
    validate_business_object, validate_capability_ir, write_capability_yaml, write_object_yaml,
    ApprovalReviewSpec, BusinessObjectSpec, CapabilityIR, CapabilityOpDep, MapDb, OperationIR,
    PermissionReqSpec, ReadbackSpec, RuntimeReceipt, SourceRef,
};
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};

static COUNTER: AtomicU64 = AtomicU64::new(1);

fn temp_pack_dir(tag: &str) -> PathBuf {
    let n = COUNTER.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!(
        "fde_ir_store_test_{}_{}_{}",
        tag,
        std::process::id(),
        n
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn sample_object() -> BusinessObjectSpec {
    BusinessObjectSpec {
        object_id: "wms.inventory".into(),
        system_id: "wms-api".into(),
        title: "仓储库存".into(),
        primary_key: "sku_id".into(),
        state_field: Some("stock_status".into()),
        states: vec!["normal".into(), "frozen".into()],
        default_readback_op: None,
        links: vec![],
        spec_hash: String::new(),
    }
}

fn sample_operation() -> OperationIR {
    let mut op = OperationIR {
        op_id: "wms-api::inventory_adjust".into(),
        connector_id: "wms-api".into(),
        method: "POST".into(),
        norm_path: "/api/wms/inventory/adjust".into(),
        encoding: "json".into(),
        mutation: true,
        success_codes: vec!["0".into()],
        request_schema: serde_json::json!({"type":"object","properties":{"sku_id":{"type":"string"}}}),
        response_schema: serde_json::json!({"type":"object","properties":{"code":{"type":"integer"}}}),
        contract_hash: String::new(),
        evidence_tier: "source_confirmed".into(),
        upstream_stale: false,
        source_refs: vec![SourceRef {
            kind: "har".into(),
            locator: "test.har".into(),
            anchor: None,
        }],
        updated_at: now_rfc3339(),
    };
    op.contract_hash = compute_operation_contract_hash(&op);
    op
}

#[test]
fn validates_business_object_regex_and_states_limit() {
    let mut bad_id = sample_object();
    bad_id.object_id = "InvalidNoDot".into();
    assert!(validate_business_object(&bad_id).is_err());

    let mut too_many = sample_object();
    too_many.states = (0..65).map(|i| format!("s{i}")).collect();
    assert!(validate_business_object(&too_many).is_err());

    assert!(validate_business_object(&sample_object()).is_ok());
}

#[test]
fn validates_capability_mutation_invariants_and_ssot_yaml_roundtrip() {
    let dir = temp_pack_dir("yaml");
    let obj = sample_object();
    let obj_path = write_object_yaml(&dir, &obj).unwrap();
    let loaded_obj = load_object_yaml(&obj_path).unwrap();
    assert_eq!(loaded_obj.object_id, "wms.inventory");
    assert_eq!(loaded_obj.spec_hash.len(), 64);

    let mut cap = CapabilityIR {
        id: "wms.inventory.adjust".into(),
        name: "库存调账".into(),
        description: None,
        object_id: "wms.inventory".into(),
        domain: "inventory".into(),
        action_kind: "mutation".into(),
        execution_mode: "declarative".into(),
        operation_dependencies: vec![CapabilityOpDep {
            op_id: "wms-api::inventory_adjust".into(),
            role: "save".into(),
        }],
        gate_operations: vec![],
        input_schema: serde_json::json!({"type":"object"}),
        query_pipeline: Some(serde_json::json!({"steps":[]})),
        delegate: None,
        save_endpoint: None,
        readback_spec: None,
        guardrails: vec![],
        required_permissions: PermissionReqSpec {
            connector_id: Some("wms-api".into()),
            r#match: "ALL".into(),
            keys: vec!["wms:inventory:adjust".into()],
        },
        approval_review: None,
        side_effect_class: Some("mutation".into()),
        post_read_only_confirmed: false,
        locked_fields: vec![],
        output_mappings: vec![],
        spec_hash: String::new(),
    };
    // Mutation without gate_operations / readback_spec / approval_review MUST fail.
    assert!(validate_capability_ir(&cap).is_err());

    cap.gate_operations = vec!["wms-api::inventory_adjust".into()];
    cap.readback_spec = Some(ReadbackSpec {
        op_id: "wms-api::inventory_get".into(),
        match_fields: vec!["available_qty".into()],
        timeout_ms: 5000,
    });
    cap.approval_review = Some(ApprovalReviewSpec {
        mode: "confirm".into(),
        highlights: vec![],
        editable_fields: vec![],
    });
    let (_, written) = write_capability_yaml(&dir, &cap).unwrap();
    let reloaded = load_capability_yaml(&dir, &cap.id).unwrap();
    assert_eq!(reloaded.spec_hash, written.spec_hash);
    assert_eq!(reloaded.spec_hash.len(), 64);

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn enforces_capability_operations_not_null_and_receipt_env_guard() {
    let dir = temp_pack_dir("sqlite");
    let db = MapDb::open_for_pack(&dir).unwrap();
    let obj = db.upsert_business_object(&sample_object()).unwrap();
    let op = db.upsert_operation_ir(&sample_operation()).unwrap();

    // NULL object_id must be rejected by SQLite NOT NULL constraint.
    assert!(db
        .link_capability_operation("wms.inventory.adjust", None, &op.op_id, "save")
        .is_err());
    // Valid object_id succeeds.
    assert!(db
        .link_capability_operation("wms.inventory.adjust", Some(&obj.object_id), &op.op_id, "save")
        .is_ok());

    // Prod runtime_receipt MUST be rejected.
    let prod_rcpt = RuntimeReceipt {
        receipt_id: "rcpt_0123456789abcdef".into(),
        op_id: op.op_id.clone(),
        capability_id: "wms.inventory.adjust".into(),
        env: "prod".into(),
        bound_contract_hash: op.contract_hash.clone(),
        bound_spec_hash: obj.spec_hash.clone(),
        trace_digest: "a".repeat(64),
        readback_matched: true,
        matched_fields: vec!["available_qty".into()],
        scrubbed_summary: serde_json::json!({"ok":true}),
        validated_at: now_rfc3339(),
    };
    assert!(db.insert_runtime_receipt(&prod_rcpt).is_err());

    let _ = fs::remove_dir_all(&dir);
}
