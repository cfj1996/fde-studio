//! Unit tests for HAR 1.2 & cURL whitelist schema extraction (T010 · BDD #1).

use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::ingestion::har_curl::{import_traffic_core, ImportTrafficRequest};
use crate::map_db::MapDb;

fn make_temp_dir(tag: &str) -> PathBuf {
    let nanos = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos();
    let dir = std::env::temp_dir().join(format!("fde_006_{tag}_{nanos}"));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn har_import_strips_all_secrets_headers_and_pii_scalars() {
    let tmp = make_temp_dir("har_scrub");
    let har = serde_json::json!({
        "log": {
            "version": "1.2",
            "entries": [
                {
                    "request": {
                        "method": "GET",
                        "url": "https://test-wms.internal/static/logo.png",
                        "headers": []
                    },
                    "response": { "status": 200, "headers": [], "content": { "text": "" } }
                },
                {
                    "request": {
                        "method": "POST",
                        "url": "https://test-wms.internal/api/wms/inventory/10042/adjust?sign=TOPSECRET_SIG_999&token=TOK_LEAK",
                        "headers": [
                            { "name": "Content-Type", "value": "application/json" },
                            { "name": "Authorization", "value": "Bearer SUPER_SECRET_BEARER_XYZ" },
                            { "name": "Cookie", "value": "SESSIONID=COOKIE_LEAK_888" },
                            { "name": "x-c3-token", "value": "C3_SECRET_777" }
                        ],
                        "postData": {
                            "text": "{\"phone\":\"13800138000\",\"idCard\":\"110101199001011234\",\"amount\":998.50,\"delta\":-10}"
                        }
                    },
                    "response": {
                        "status": 200,
                        "headers": [
                            { "name": "Set-Cookie", "value": "SID=RESP_COOKIE_LEAK" }
                        ],
                        "content": {
                            "text": "{\"code\":\"0000\",\"data\":{\"availableQty\":110,\"ownerName\":\"张三\"}}"
                        }
                    }
                }
            ]
        }
    })
    .to_string();

    let res = import_traffic_core(&ImportTrafficRequest {
        pack_dir: tmp.to_string_lossy().to_string(),
        connector_id: "wms-api".to_string(),
        format: "har".to_string(),
        raw_content: har,
        source_name: "wms-adjust.har".to_string(),
    })
    .expect("HAR import should succeed");

    assert_eq!(res.imported_count, 1);
    assert_eq!(res.skipped_static_assets, 1);
    assert!(res.scrubbed_headers_dropped >= 4);

    let op = &res.operations[0];
    assert_eq!(op.method, "POST");
    assert!(op.mutation);
    assert_eq!(op.evidence_tier, "source_confirmed");
    assert_eq!(op.success_codes, vec!["0000".to_string()]);

    let serialized_all = serde_json::to_string(&res).unwrap();
    for forbidden in [
        "SUPER_SECRET_BEARER_XYZ",
        "COOKIE_LEAK_888",
        "C3_SECRET_777",
        "RESP_COOKIE_LEAK",
        "TOPSECRET_SIG_999",
        "TOK_LEAK",
        "13800138000",
        "110101199001011234",
        "998.5",
        "张三",
    ] {
        assert!(
            !serialized_all.contains(forbidden),
            "forbidden secret/PII leaked into operation IR: {forbidden}"
        );
    }

    // Verify DB + connector YAML also contain zero leaked values
    let db = MapDb::open_for_pack(&tmp).unwrap();
    let (items, total) = db.list_operations_ir(Some("wms-api"), None, None, false, 0, 50).unwrap();
    assert_eq!(total, 1);
    assert_eq!(items[0].op_id, op.op_id);
    let conn_yaml = std::fs::read_to_string(tmp.join("connectors/wms-api.yaml")).unwrap();
    assert!(!conn_yaml.contains("13800138000"));
    assert!(!conn_yaml.contains("C3_SECRET_777"));
    let _ = std::fs::remove_dir_all(&tmp);
}

#[test]
fn curl_multiline_import_drops_cookies_and_infers_post_schema() {
    let tmp = make_temp_dir("curl_scrub");
    let curl = r#"curl -X POST 'https://test-wms.internal/api/wms/orders/refund' \
      -H 'Content-Type: application/json' \
      -H 'x-c3-token: SECRET_C3' \
      -b 'sid=SECRET_SID' \
      --data-raw '{"orderId":"ORD999111","reason":"damaged","refundCents":12000}'"#;

    let res = import_traffic_core(&ImportTrafficRequest {
        pack_dir: tmp.to_string_lossy().to_string(),
        connector_id: "wms-api".to_string(),
        format: "curl".to_string(),
        raw_content: curl.to_string(),
        source_name: "refund-curl".to_string(),
    })
    .expect("cURL import should succeed");

    assert_eq!(res.imported_count, 1);
    assert_eq!(res.scrubbed_headers_dropped, 2);
    let op = &res.operations[0];
    assert_eq!(op.method, "POST");
    assert_eq!(op.norm_path, "/api/wms/orders/refund");
    let raw = serde_json::to_string(op).unwrap();
    assert!(!raw.contains("SECRET_C3"));
    assert!(!raw.contains("SECRET_SID"));
    assert!(!raw.contains("ORD999111"));
    assert!(!raw.contains("12000"));
    assert_eq!(op.request_schema["properties"]["refundCents"]["type"], "integer");
    let _ = std::fs::remove_dir_all(&tmp);
}

#[test]
fn rejects_oversized_traffic_payload_before_parsing() {
    let tmp = make_temp_dir("oversized");
    let huge = "a".repeat(4 * 1024 * 1024 + 16);
    let err = import_traffic_core(&ImportTrafficRequest {
        pack_dir: tmp.to_string_lossy().to_string(),
        connector_id: "wms-api".to_string(),
        format: "har".to_string(),
        raw_content: huge,
        source_name: "huge.har".to_string(),
    })
    .unwrap_err();
    assert!(err.contains("TRAFFIC_PAYLOAD_TOO_LARGE"), "unexpected err: {err}");
    let _ = std::fs::remove_dir_all(&tmp);
}
