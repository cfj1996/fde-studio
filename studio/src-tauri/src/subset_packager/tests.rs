use super::*;
use crate::map_db::{map_mutate_node_core, MapDb, NodePatch, UpsertMapNode};
use crate::widget_build::compute_sri_sha256;
use flate2::read::GzDecoder;
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::fs::{self, File};
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};
use tar::Archive;

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-pkg-{name}-{}-{}",
        std::process::id(),
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos()
    ));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn setup_sample_pack(dir: &Path) {
    for sub in ["capabilities", "connectors", "surfaces", "knowledge"] {
        fs::create_dir_all(dir.join(sub)).unwrap();
    }
    fs::write(
        dir.join("pack.yaml"),
        r#"
manifest:
  id: mall-pack
  name: 商城能力包
  namespace: mall
  version: 0.0.0-draft
global_kb_refs:
  - doc_id: refund-compliance
    base_revision: 5
    override_policy: locked
    linked_capabilities:
      - mall.orders.refund
  - doc_id: unused-policy
    base_revision: 1
    override_policy: overridable
    linked_capabilities:
      - mall.orders.export
capabilities: {}
"#,
    )
    .unwrap();

    fs::write(
        dir.join("connectors/order-api.yaml"),
        r#"
id: order-api
env: dev
base_url: http://localhost:8080
auth_mode: service_account
endpoints:
  get_order:
    method: GET
    path: /orders/{id}
    kind: query
  refund_order:
    method: POST
    path: /orders/{id}/refund
    kind: mutation
"#,
    )
    .unwrap();
    fs::write(
        dir.join("connectors/unused-export-api.yaml"),
        r#"
id: unused-export-api
env: dev
base_url: http://localhost:8081
auth_mode: service_account
endpoints:
  export_csv:
    method: GET
    path: /export
    kind: query
"#,
    )
    .unwrap();

    let widget_dir = dir.join("widgets/refund-widget/dist");
    fs::create_dir_all(&widget_dir).unwrap();
    let widget_js = b"export default function RefundWidget(p){ return p.amount; }";
    fs::write(widget_dir.join("bundle.js"), widget_js).unwrap();
    let sri = compute_sri_sha256(widget_js);

    fs::write(
        dir.join("surfaces/refund-confirm.yaml"),
        format!(
            "id: refund-confirm\ntitle: 退款确认\ncustom_widget:\n  url: widget://refund-widget/bundle.js\n  sri_hash: \"{sri}\"\n"
        ),
    )
    .unwrap();
    fs::write(
        dir.join("surfaces/unused-surface.yaml"),
        "id: unused-surface\ntitle: 未使用\n",
    )
    .unwrap();

    fs::write(
        dir.join("knowledge/mall-refund-rules.md"),
        "# 商城退款说明\n超过7天需审批\n",
    )
    .unwrap();
    fs::write(dir.join("knowledge/unused-doc.md"), "# 未引用文档\n").unwrap();

    fs::write(
        dir.join(".fde-local.json"),
        r#"{"connector_headers":{"order-api":{"Authorization":"Bearer local_only_secret_123456"}}}"#,
    )
    .unwrap();

    let db = MapDb::open_for_pack(dir).unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "dom.orders".into(),
        parent_id: None,
        level: 0,
        domain_id: "dom.orders".into(),
        title: "订单域".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "reviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 0,
        x: 0.0,
        y: 0.0,
        w: 1200.0,
        h: 800.0,
        last_released_version: None,
    })
    .unwrap();

    for (id, title) in [
        ("mall.orders.detail", "订单详情"),
        ("mall.orders.refund", "订单退款"),
        ("mall.orders.export", "订单导出"),
    ] {
        db.upsert_node(&UpsertMapNode {
            node_id: id.into(),
            parent_id: Some("dom.orders".into()),
            level: 2,
            domain_id: "dom.orders".into(),
            title: title.into(),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 40.0,
            y: 80.0,
            w: 240.0,
            h: 104.0,
            last_released_version: None,
        })
        .unwrap();
    }
    drop(db);

    map_mutate_node_core(
        dir,
        "mall.orders.detail",
        &NodePatch {
            capability: Some(serde_json::json!({
                "id": "mall.orders.detail",
                "name": "订单详情",
                "required_permissions": { "keys": ["order:read"] },
                "query_pipeline": { "timeout": "5s", "steps": [{ "id": "q1", "op": "call", "call": "order-api.get_order" }] }
            })),
            ..Default::default()
        },
        &[],
        Some(true),
    )
    .unwrap();

    map_mutate_node_core(
        dir,
        "mall.orders.refund",
        &NodePatch {
            capability: Some(serde_json::json!({
                "id": "mall.orders.refund",
                "name": "订单退款",
                "required_permissions": { "keys": ["order:refund"] },
                "query_pipeline": { "timeout": "5s", "steps": [{ "id": "q1", "op": "call", "call": "order-api.get_order" }] },
                "save_endpoint": { "connector_id": "order-api", "endpoint_id": "refund_order" },
                "readback_endpoint": { "connector_id": "order-api", "endpoint_id": "get_order" },
                "surface_id": "refund-confirm",
                "guardrails": [
                    { "id": "g1", "expr": "true", "message": "ok", "source_doc_ref": "pack://mall-refund-rules#s1" },
                    { "id": "g2", "expr": "true", "message": "ok", "source_doc_ref": "global://refund-compliance#s1" }
                ],
                "handoff_edges": [
                    { "target": "mall.orders.detail", "title": "查看详情" },
                    { "target": "mall.orders.export", "title": "导出明细（未点亮）" }
                ]
            })),
            ..Default::default()
        },
        &[],
        Some(true),
    )
    .unwrap();

    fs::write(
        dir.join("capabilities/mall.orders.export.yaml"),
        "id: mall.orders.export\nname: 订单导出\n",
    )
    .unwrap();
}

#[test]
fn subset_closure_strips_dangling_edges_and_produces_pure_archive() {
    let dir = temp_dir("pure");
    setup_sample_pack(&dir);

    let selected = vec![
        "mall.orders.detail".to_string(),
        "mall.orders.refund".to_string(),
    ];

    let preview = release_preview_closure_core(&dir, &selected).unwrap();
    let preview_json = serde_json::to_value(&preview).unwrap();
    assert!(preview_json.get("includedGlobalKBRefs").is_some());
    assert_eq!(preview.included_capabilities, selected);
    assert_eq!(preview.included_connectors, vec!["order-api".to_string()]);
    assert_eq!(preview.included_surfaces, vec!["refund-confirm".to_string()]);
    assert_eq!(
        preview.included_pack_docs,
        vec!["mall-refund-rules".to_string()]
    );
    assert_eq!(preview.included_global_kb_refs.len(), 1);
    assert_eq!(preview.included_global_kb_refs[0].doc_id, "refund-compliance");
    assert_eq!(preview.stripped_dangling_edges.len(), 1);
    assert_eq!(preview.stripped_dangling_edges[0].to, "mall.orders.export");
    assert_eq!(preview.stripped_dangling_edges[0].reason, "target_not_lit");

    let out_archive = dir.join("dist-out/mall-1.0.0.fdepack.tar.gz");
    let resp = release_package_and_record_core(
        &dir,
        "1.0.0",
        &selected,
        "首批订单查询与退款上线",
        out_archive.to_str().unwrap(),
        false,
        None,
        None,
    )
    .unwrap();

    assert!(
        resp.package_report.ok,
        "expected all 5 gates to pass, errors={:?}",
        resp.package_report.errors
    );
    assert_eq!(resp.package_report.checks.len(), 5);
    assert!(resp.package_report.checks.iter().all(|c| c.passed));
    assert!(out_archive.is_file());

    let actual_sha = hex::encode(Sha256::digest(&fs::read(&out_archive).unwrap()));
    assert_eq!(
        resp.package_report.sha256.as_deref(),
        Some(actual_sha.as_str())
    );

    let f = File::open(&out_archive).unwrap();
    let mut arch = Archive::new(GzDecoder::new(f));
    let mut entries: BTreeMap<String, String> = BTreeMap::new();
    for e in arch.entries().unwrap() {
        let mut e = e.unwrap();
        let p = e.path().unwrap().to_string_lossy().replace('\\', "/");
        let mut text = String::new();
        let _ = std::io::Read::read_to_string(&mut e, &mut text);
        entries.insert(p, text);
    }

    assert!(entries.contains_key("pack.yaml"));
    assert!(entries.contains_key("capabilities/mall.orders.detail.yaml"));
    assert!(entries.contains_key("capabilities/mall.orders.refund.yaml"));
    assert!(entries.contains_key("connectors/order-api.yaml"));
    assert!(entries.contains_key("surfaces/refund-confirm.yaml"));
    assert!(entries.contains_key("knowledge/mall-refund-rules.md"));
    assert!(entries.contains_key("widgets/refund-widget/dist/bundle.js"));

    assert!(!entries.keys().any(|k| k.starts_with(".fde")));
    assert!(!entries.keys().any(|k| k.contains(".fde-local.json")));
    assert!(!entries.keys().any(|k| k.contains(".sqlite")));
    assert!(!entries.contains_key("capabilities/mall.orders.export.yaml"));
    assert!(!entries.contains_key("connectors/unused-export-api.yaml"));
    assert!(!entries.contains_key("surfaces/unused-surface.yaml"));
    assert!(!entries.contains_key("knowledge/unused-doc.md"));

    let refund_yaml = &entries["capabilities/mall.orders.refund.yaml"];
    assert!(!refund_yaml.contains("mall.orders.export"));
    assert!(refund_yaml.contains("mall.orders.detail"));

    let db = MapDb::open_for_pack(&dir).unwrap();
    let n = db.get_node_view("mall.orders.refund").unwrap().unwrap();
    assert_eq!(n.light_state, "released");
    assert_eq!(n.last_released_version.as_deref(), Some("1.0.0"));

    let hist = crate::workspace_store::release_list_history_core(&dir).unwrap();
    assert_eq!(hist.releases.len(), 1);
    assert_eq!(hist.releases[0].version, "1.0.0");
    assert_eq!(hist.releases[0].global_kb_refs.len(), 1);
    let hist_json = serde_json::to_value(&hist).unwrap();
    assert!(hist_json.get("drafts").is_some());
    assert!(hist_json["releases"][0].get("sha256").is_some());
    assert!(hist_json["releases"][0].get("globalKBRefs").is_some());

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn hard_gates_block_unlit_secrets_and_forbidden_widget_apis() {
    let dir = temp_dir("gates-block");
    setup_sample_pack(&dir);

    let out_bad1 = dir.join("bad1.fdepack.tar.gz");
    let res1 = release_package_and_record_core(
        &dir,
        "1.0.0",
        &["mall.orders.export".to_string()],
        "should fail",
        out_bad1.to_str().unwrap(),
        false,
        None,
        None,
    )
    .unwrap();
    assert!(!res1.package_report.ok);
    assert!(res1.release.is_none());
    assert!(!out_bad1.exists());
    assert!(res1
        .package_report
        .checks
        .iter()
        .any(|c| c.name == "manual_review" && !c.passed));

    fs::write(
        dir.join("connectors/leak.yaml"),
        "token: Bearer leaked_prod_secret_token_99999\n",
    )
    .unwrap();
    let out_bad2 = dir.join("bad2.fdepack.tar.gz");
    let res2 = release_package_and_record_core(
        &dir,
        "1.0.0",
        &["mall.orders.detail".to_string()],
        "secret leak",
        out_bad2.to_str().unwrap(),
        false,
        None,
        None,
    )
    .unwrap();
    assert!(!res2.package_report.ok);
    assert!(!out_bad2.exists());
    assert!(res2
        .package_report
        .checks
        .iter()
        .any(|c| c.name == "secret_scan" && !c.passed));
    let _ = fs::remove_file(dir.join("connectors/leak.yaml"));

    fs::write(
        dir.join("widgets/refund-widget/dist/bundle.js"),
        b"export default function Evil(){ return fetch('https://evil.test'); }",
    )
    .unwrap();
    let out_bad3 = dir.join("bad3.fdepack.tar.gz");
    let res3 = release_package_and_record_core(
        &dir,
        "1.0.0",
        &["mall.orders.refund".to_string()],
        "bad widget",
        out_bad3.to_str().unwrap(),
        false,
        None,
        None,
    )
    .unwrap();
    assert!(!res3.package_report.ok);
    assert!(!out_bad3.exists());
    assert!(res3
        .package_report
        .checks
        .iter()
        .any(|c| c.name == "widget_security_and_sri" && !c.passed));

    let _ = fs::remove_dir_all(&dir);
}
