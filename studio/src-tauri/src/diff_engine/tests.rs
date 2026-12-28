use super::*;
use crate::ingestion::run_source_ingestion_sync;
use crate::map_db::{map_mutate_node_core, MapDb, NodePatch};
use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-diff-{name}-{}-{}",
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

#[test]
fn anti_hallucination_fk_check_blocks_nonexistent_fact_id() {
    let dir = temp_dir("fk-guard");
    let _ = MapDb::open_for_pack(&dir).unwrap();

    let bad_draft = CandidateMapNodeDraft {
        node_id: "mall.orders.hallucinated".into(),
        domain_id: "dom.orders".into(),
        domain_title: Some("订单中心".into()),
        module_id: "mod.orders.core".into(),
        module_title: Some("订单核心模块".into()),
        title: "虚构能力".into(),
        subtitle: None,
        fact_ids: vec!["openapi:fake:GET:/does-not-exist".into()],
        role: "query".into(),
    };
    let err = commit_validated_drafts(&dir, &[bad_draft], "ai_draft").unwrap_err();
    assert!(err.contains("Anti-hallucination FK check failed"));

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn three_way_diff_produces_added_modified_removed_conflict_and_preserves_manual_locks() {
    let dir = temp_dir("3way");
    fs::write(
        dir.join("pack.yaml"),
        "manifest:\n  id: mall\n  namespace: mall\n  version: 0.0.0-draft\ncapabilities: {}\n",
    )
    .unwrap();

    let spec_file = dir.join("mall-api.yaml");
    fs::write(
        &spec_file,
        r#"
openapi: 3.0.3
info: { title: Mall, version: 1.0.0 }
paths:
  /orders/refund:
    post:
      operationId: refund
      summary: 发起退款
      tags: [orders]
  /orders/detail:
    get:
      operationId: detail
      summary: 查询订单详情
      tags: [orders]
  /orders/legacy_export:
    get:
      operationId: legacyExport
      summary: 旧版导出
      tags: [orders]
"#,
    )
    .unwrap();

    run_source_ingestion_sync(
        &dir,
        "openapi",
        "Mall OpenAPI",
        spec_file.to_str().unwrap(),
        &serde_json::json!({ "sourceId": "src_mall_v1" }),
        None,
    )
    .unwrap();

    let init_res =
        map_generate_or_diff_core(&dir, None, "initialize", "deterministic_only").unwrap();
    assert_eq!(init_res.created_nodes, 3);

    map_mutate_node_core(
        &dir,
        "mall.orders.refund",
        &NodePatch {
            title: Some("人工精编：部分退款".into()),
            ..Default::default()
        },
        &["title".to_string()],
        None,
    )
    .unwrap();

    fs::write(
        &spec_file,
        r#"
openapi: 3.0.3
info: { title: Mall, version: 2.0.0 }
paths:
  /orders/refund:
    post:
      operationId: refund
      summary: 新版退款接口V2
      tags: [orders]
  /orders/detail:
    get:
      operationId: detail
      summary: 查询订单完整详情V2
      tags: [orders]
  /orders/cancel:
    post:
      operationId: cancel
      summary: 取消订单
      tags: [orders]
"#,
    )
    .unwrap();

    run_source_ingestion_sync(
        &dir,
        "openapi",
        "Mall OpenAPI",
        spec_file.to_str().unwrap(),
        &serde_json::json!({ "sourceId": "src_mall_v1" }),
        None,
    )
    .unwrap();

    let diff_res =
        map_generate_or_diff_core(&dir, None, "incremental_diff", "deterministic_only").unwrap();
    assert_eq!(diff_res.proposal_summary.added, 1);
    assert_eq!(diff_res.proposal_summary.modified, 1);
    assert_eq!(diff_res.proposal_summary.removed, 1);
    assert_eq!(diff_res.proposal_summary.conflict, 1);

    let db = MapDb::open_for_pack(&dir).unwrap();
    assert_eq!(
        db.get_node_view("mall.orders.refund").unwrap().unwrap().title,
        "人工精编：部分退款"
    );
    assert!(
        db.get_node_view("mall.orders.legacyexport").unwrap().is_some(),
        "Removed upstream fact must NEVER auto-delete map node"
    );
    drop(db);

    let list = proposals_list_core(&dir, None, None, Some("pending"), 1, 50).unwrap();
    assert_eq!(list.total, 4);

    let conflict_prop = list.items.iter().find(|p| p.kind == "conflict").unwrap();
    assert!(conflict_prop.manual_locked);
    let added_prop = list.items.iter().find(|p| p.kind == "added").unwrap();

    let res_resolve = proposals_resolve_core(
        &dir,
        &[
            ProposalDecision {
                proposal_id: conflict_prop.proposal_id.clone(),
                action: "keep_manual".into(),
            },
            ProposalDecision {
                proposal_id: added_prop.proposal_id.clone(),
                action: "accept".into(),
            },
        ],
    )
    .unwrap();
    assert_eq!(res_resolve.resolved, 2);

    let db = MapDb::open_for_pack(&dir).unwrap();
    assert_eq!(
        db.get_node_view("mall.orders.refund").unwrap().unwrap().title,
        "人工精编：部分退款"
    );
    assert!(db.get_node_view("mall.orders.cancel").unwrap().is_some());

    let _ = fs::remove_dir_all(&dir);
}
