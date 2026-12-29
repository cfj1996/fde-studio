//! Unit tests for live_verify runner (T021 · BDD US2).

use std::collections::VecDeque;
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;

use crate::live_verify::runner::{
    live_verify_capability_with_transport, LiveHttpCall, LiveHttpResponse, LiveTransport,
    LiveVerifyRequest,
};
use crate::map_db::{
    compute_operation_contract_hash, now_rfc3339, write_capability_yaml, write_object_yaml,
    ApprovalReviewSpec, BusinessObjectSpec, CapabilityIR, CapabilityOpDep, MapDb, OperationIR,
    PermissionReqSpec, ReadbackSpec, SourceRef,
};

static CTR: AtomicU64 = AtomicU64::new(1);

fn temp_pack(tag: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde_live_verify_{}_{}_{}",
        tag,
        std::process::id(),
        CTR.fetch_add(1, Ordering::Relaxed)
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(dir.join("connectors")).unwrap();
    fs::write(
        dir.join("connectors/wms-api.yaml"),
        "id: wms-api\nbase_url: https://test-wms.internal\nenv: staging\n",
    )
    .unwrap();
    dir
}

struct QueueTransport(Mutex<VecDeque<LiveHttpResponse>>);

impl LiveTransport for QueueTransport {
    fn execute(&self, _call: &LiveHttpCall, _allowed: &[String]) -> Result<LiveHttpResponse, String> {
        self.0
            .lock()
            .unwrap()
            .pop_front()
            .ok_or_else(|| "no queued response".to_string())
    }
}

fn seed_mutation_pack(dir: &PathBuf) {
    let db = MapDb::open_for_pack(dir).unwrap();
    let obj = BusinessObjectSpec {
        object_id: "wms.inventory".into(),
        system_id: "wms-api".into(),
        title: "仓储库存".into(),
        primary_key: "sku_id".into(),
        state_field: None,
        states: vec![],
        default_readback_op: Some("wms-api::inventory_get".into()),
        links: vec![],
        spec_hash: String::new(),
    };
    db.upsert_business_object(&obj).unwrap();
    write_object_yaml(dir, &obj).unwrap();

    for (op_id, method, path, mutation) in [
        ("wms-api::inventory_get", "GET", "/api/wms/inventory/get", false),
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
            request_schema: serde_json::json!({"type":"object"}),
            response_schema: serde_json::json!({"type":"object"}),
            contract_hash: String::new(),
            evidence_tier: "source_confirmed".into(),
            upstream_stale: false,
            source_refs: vec![SourceRef {
                kind: "har".into(),
                locator: "seed.har".into(),
                anchor: None,
            }],
            updated_at: now_rfc3339(),
        };
        op.contract_hash = compute_operation_contract_hash(&op);
        db.upsert_operation_ir(&op).unwrap();
    }

    let cap = CapabilityIR {
        id: "wms.inventory.adjust".into(),
        name: "库存调账".into(),
        description: None,
        object_id: "wms.inventory".into(),
        domain: "inventory".into(),
        action_kind: "mutation".into(),
        execution_mode: "declarative".into(),
        operation_dependencies: vec![
            CapabilityOpDep { op_id: "wms-api::inventory_adjust".into(), role: "save".into() },
            CapabilityOpDep { op_id: "wms-api::inventory_get".into(), role: "readback".into() },
        ],
        gate_operations: vec!["wms-api::inventory_adjust".into()],
        input_schema: serde_json::json!({"type":"object"}),
        query_pipeline: Some(serde_json::json!({"steps":[]})),
        delegate: None,
        save_endpoint: None,
        readback_spec: Some(ReadbackSpec {
            op_id: "wms-api::inventory_get".into(),
            match_fields: vec!["available_qty".into()],
            timeout_ms: 5000,
        }),
        guardrails: vec![],
        required_permissions: PermissionReqSpec {
            connector_id: Some("wms-api".into()),
            r#match: "ALL".into(),
            keys: vec!["wms:inventory:adjust".into()],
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
    write_capability_yaml(dir, &cap).unwrap();
}

#[test]
fn write_promotion_succeeds_only_on_authoritative_readback_full_key_match_with_zero_pii() {
    let dir = temp_pack("write_ok");
    seed_mutation_pack(&dir);

    let transport = QueueTransport(Mutex::new(VecDeque::from([
        LiveHttpResponse {
            status_code: 200,
            body: serde_json::json!({"code":"0","data":{"available_qty":95,"operatorPhone":"13800138000"}}),
            is_mock: false,
        },
        LiveHttpResponse {
            status_code: 200,
            body: serde_json::json!({"code":"0","data":{"available_qty":95,"operatorPhone":"13800138000"}}),
            is_mock: false,
        },
    ])));

    let res = live_verify_capability_with_transport(
        &LiveVerifyRequest {
            pack_dir: dir.to_string_lossy().into(),
            capability_id: "wms.inventory.adjust".into(),
            env: "staging".into(),
            allowed_test_hosts: vec!["test-wms.internal".into()],
            input_json: r#"{"sku_id":"sku_100","expected":{"available_qty":95}}"#.into(),
            confirm_write: true,
            override_file: None,
            post_read_only_confirmed: false,
            use_staging_profile: false,
        },
        &transport,
    )
    .expect("live verify should return response");

    assert!(res.promoted);
    assert_eq!(res.evidence_tier, "runtime_validated");
    let rcpt = res.receipt.expect("receipt issued");
    assert!(rcpt.readback_matched);
    assert_eq!(rcpt.matched_fields, vec!["available_qty".to_string()]);
    let raw = serde_json::to_string(&rcpt).unwrap();
    assert!(!raw.contains("13800138000"), "PII leaked into runtime receipt: {raw}");

    let db = MapDb::open_for_pack(&dir).unwrap();
    let op = db.get_operation_ir("wms-api::inventory_adjust").unwrap().unwrap();
    assert_eq!(op.evidence_tier, "runtime_validated");
    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn write_promotion_blocked_on_readback_mismatch_and_mock_responses() {
    let dir = temp_pack("write_fail");
    seed_mutation_pack(&dir);

    // 1. Readback mismatch (expected 95, actual still 100)
    let mismatch_transport = QueueTransport(Mutex::new(VecDeque::from([
        LiveHttpResponse {
            status_code: 200,
            body: serde_json::json!({"code":"0","data":{"available_qty":95}}),
            is_mock: false,
        },
        LiveHttpResponse {
            status_code: 200,
            body: serde_json::json!({"code":"0","data":{"available_qty":100}}),
            is_mock: false,
        },
    ])));
    let res = live_verify_capability_with_transport(
        &LiveVerifyRequest {
            pack_dir: dir.to_string_lossy().into(),
            capability_id: "wms.inventory.adjust".into(),
            env: "staging".into(),
            allowed_test_hosts: vec!["test-wms.internal".into()],
            input_json: r#"{"sku_id":"sku_100","expected":{"available_qty":95}}"#.into(),
            confirm_write: true,
            override_file: None,
            post_read_only_confirmed: false,
            use_staging_profile: false,
        },
        &mismatch_transport,
    )
    .unwrap();
    assert!(!res.promoted);
    assert!(res.blocking_reason.unwrap().contains("READBACK_MISMATCH"));

    // 2. Mock response MUST NOT promote
    let mock_transport = QueueTransport(Mutex::new(VecDeque::from([LiveHttpResponse {
        status_code: 200,
        body: serde_json::json!({"code":"0","data":{"available_qty":95}}),
        is_mock: true,
    }])));
    let mock_res = live_verify_capability_with_transport(
        &LiveVerifyRequest {
            pack_dir: dir.to_string_lossy().into(),
            capability_id: "wms.inventory.adjust".into(),
            env: "staging".into(),
            allowed_test_hosts: vec!["test-wms.internal".into()],
            input_json: r#"{"sku_id":"sku_100","expected":{"available_qty":95}}"#.into(),
            confirm_write: true,
            override_file: None,
            post_read_only_confirmed: false,
            use_staging_profile: false,
        },
        &mock_transport,
    )
    .unwrap();
    assert!(!mock_res.promoted);
    assert!(mock_res.blocking_reason.unwrap().contains("MOCK_RESULT_CANNOT_PROMOTE"));

    let db = MapDb::open_for_pack(&dir).unwrap();
    let op = db.get_operation_ir("wms-api::inventory_adjust").unwrap().unwrap();
    assert_eq!(op.evidence_tier, "source_confirmed");
    let _ = fs::remove_dir_all(&dir);
}
