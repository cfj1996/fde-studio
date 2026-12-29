//! Unit & benchmark tests for Salsa Early Cutoff and selective reverse hypergraph invalidation (T030 · SC-004 & SC-006).

use rusqlite::params;
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Instant;

use crate::diff_engine::invalidation::{
    compute_normalized_signature_hash, run_incremental_invalidation_core,
    IncrementalInvalidationRequest,
};
use crate::map_db::{
    compute_operation_contract_hash, now_rfc3339, BusinessObjectSpec, DepHypergraphEdge, MapDb,
    OperationIR, SourceRef, UpsertMapNode,
};

static CTR: AtomicU64 = AtomicU64::new(1);

fn temp_dirs(tag: &str) -> (PathBuf, PathBuf) {
    let n = CTR.fetch_add(1, Ordering::Relaxed);
    let base = std::env::temp_dir().join(format!("fde_salsa_{tag}_{}_{n}", std::process::id()));
    let _ = fs::remove_dir_all(&base);
    let pack_dir = base.join("pack");
    let repo_dir = base.join("repo");
    fs::create_dir_all(&pack_dir).unwrap();
    fs::create_dir_all(&repo_dir).unwrap();
    (pack_dir, repo_dir)
}

#[test]
fn early_cutoff_ignores_comment_only_edits_and_selectively_invalidates_contract_changes() {
    let (pack_dir, repo_dir) = temp_dirs("cutoff");
    let file_c1 = "stock_adjust.go";
    let file_c2 = "order_query.go";
    let orig_c1 = "func AdjustStock(sku string, delta int) error {\n  if delta < -50 { return errLimit }\n  return nil\n}\n";
    let orig_c2 = "func GetOrder(orderId string) error { return nil }\n";
    fs::write(repo_dir.join(file_c1), orig_c1).unwrap();
    fs::write(repo_dir.join(file_c2), orig_c2).unwrap();

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    let obj = BusinessObjectSpec {
        object_id: "wms.inventory".into(),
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

    for (op_id, cap_id, file, src) in [
        ("wms-api::adjust", "wms.inventory.adjust", file_c1, orig_c1),
        ("wms-api::order_get", "wms.order.get", file_c2, orig_c2),
    ] {
        let mut op = OperationIR {
            op_id: op_id.into(),
            connector_id: "wms-api".into(),
            method: "POST".into(),
            norm_path: format!("/api/{op_id}"),
            encoding: "json".into(),
            mutation: op_id.contains("adjust"),
            success_codes: vec!["0".into()],
            request_schema: serde_json::json!({"type":"object"}),
            response_schema: serde_json::json!({"type":"object"}),
            contract_hash: String::new(),
            evidence_tier: "runtime_validated".into(),
            upstream_stale: false,
            source_refs: vec![SourceRef {
                kind: "code_symbol".into(),
                locator: file.into(),
                anchor: None,
            }],
            updated_at: now_rfc3339(),
        };
        op.contract_hash = compute_operation_contract_hash(&op);
        db.upsert_operation_ir(&op).unwrap();
        db.link_capability_operation(cap_id, Some(&obj.object_id), op_id, "save")
            .unwrap();
        db.upsert_dep_edge(&DepHypergraphEdge {
            from_kind: "code_symbol".into(),
            from_id: file.into(),
            to_kind: "operation".into(),
            to_id: op_id.into(),
            relation: "implements".into(),
            bound_hash: compute_normalized_signature_hash(src),
        })
        .unwrap();
        db.upsert_dep_edge(&DepHypergraphEdge {
            from_kind: "operation".into(),
            from_id: op_id.into(),
            to_kind: "capability".into(),
            to_id: cap_id.into(),
            relation: "depends_on".into(),
            bound_hash: op.contract_hash.clone(),
        })
        .unwrap();
    }

    // Add manual locked field on C1 map_node to verify it is NEVER overwritten
    db.upsert_node(&UpsertMapNode {
        node_id: "wms.inventory.adjust".into(),
        parent_id: None,
        level: 2,
        domain_id: "dom.inventory".into(),
        title: "人工锁定调账标题".into(),
        subtitle: None,
        light_state: "lit".into(),
        excluded: false,
        origin: "manual".into(),
        review_status: "reviewed".into(),
        locked_fields: vec!["title".into(), "permissionKey".into()],
        missing: vec![],
        fact_count: 1,
        x: 0.0,
        y: 0.0,
        w: 200.0,
        h: 80.0,
        last_released_version: None,
    })
    .unwrap();
    drop(db);

    // 1. Comment-only + whitespace edit on C1 -> Early Cutoff (0 invalidations!)
    let comment_only = "// Updated comment 2026-12-29\n/* multi-line\n   doc comment */\nfunc AdjustStock(sku string, delta int) error {\n    if delta < -50 { return errLimit }\n    return nil\n}\n";
    fs::write(repo_dir.join(file_c1), comment_only).unwrap();

    let res_cutoff = run_incremental_invalidation_core(&IncrementalInvalidationRequest {
        pack_dir: pack_dir.to_string_lossy().into(),
        source_id: "src_repo".into(),
        changed_files: Some(vec![file_c1.into()]),
        source_root: Some(repo_dir.to_string_lossy().into()),
    })
    .unwrap();
    assert_eq!(res_cutoff.early_cutoff_files, 1);
    assert!(res_cutoff.invalidated_ops.is_empty());
    assert!(res_cutoff.stale_capabilities.is_empty());
    assert_eq!(res_cutoff.proposals_created, 0);

    // 2. Real contract change on C1 (add required parameter `warehouseId` & change limit) -> ONLY C1 stale!
    let changed_c1 = "func AdjustStock(warehouseId string, sku string, delta int) error {\n  if delta < -20 { return errLimit }\n  return nil\n}\n";
    fs::write(repo_dir.join(file_c1), changed_c1).unwrap();

    let res_stale = run_incremental_invalidation_core(&IncrementalInvalidationRequest {
        pack_dir: pack_dir.to_string_lossy().into(),
        source_id: "src_repo".into(),
        changed_files: Some(vec![file_c1.into()]),
        source_root: Some(repo_dir.to_string_lossy().into()),
    })
    .unwrap();
    assert_eq!(res_stale.early_cutoff_files, 0);
    assert_eq!(res_stale.invalidated_ops, vec!["wms-api::adjust".to_string()]);
    assert_eq!(
        res_stale.stale_capabilities,
        vec!["wms.inventory.adjust".to_string()]
    );
    assert_eq!(res_stale.proposals_created, 1);

    // Verify C1 is stale, C2 untouched, locked_fields intact, and proposal created with manual_locked=1
    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    let op1 = db.get_operation_ir("wms-api::adjust").unwrap().unwrap();
    assert_eq!(op1.evidence_tier, "stale");
    assert!(op1.upstream_stale);

    let op2 = db.get_operation_ir("wms-api::order_get").unwrap().unwrap();
    assert_eq!(op2.evidence_tier, "runtime_validated");
    assert!(!op2.upstream_stale);

    let node1 = db.get_node_view("wms.inventory.adjust").unwrap().unwrap();
    assert_eq!(node1.title, "人工锁定调账标题");
    assert!(node1.locked_fields.contains(&"permissionKey".to_string()));

    let prop_locked: i64 = db
        .conn()
        .query_row(
            "SELECT manual_locked FROM change_proposals WHERE target_id = 'wms.inventory.adjust' LIMIT 1",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(prop_locked, 1);

    let _ = fs::remove_dir_all(pack_dir.parent().unwrap());
}

#[test]
fn reverse_hypergraph_invalidation_at_10k_operations_completes_under_15ms() {
    let (pack_dir, repo_dir) = temp_dirs("bench10k");
    let target_file = "handlers/op_4242.go";
    fs::create_dir_all(repo_dir.join("handlers")).unwrap();
    fs::write(repo_dir.join(target_file), "func Op4242(id string) {}").unwrap();

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.conn().execute_batch("BEGIN IMMEDIATE;").unwrap();
    {
        let mut ins_op = db.conn().prepare(
            "INSERT INTO operations(op_id,connector_id,method,norm_path,encoding,mutation,success_codes_json,contract_hash,evidence_tier,schema_json,source_refs_json,upstream_stale,updated_at)
             VALUES (?1,'wms','POST',?2,'json',1,'[\"0\"]','h0','runtime_validated','{}','[]',0,'2026-12-29T00:00:00Z')",
        ).unwrap();
        let mut ins_dep = db.conn().prepare(
            "INSERT INTO dep_hypergraph(from_kind,from_id,to_kind,to_id,relation,bound_hash) VALUES (?1,?2,?3,?4,?5,?6)",
        ).unwrap();
        for i in 0..10_000usize {
            let op_id = format!("wms::op_{i}");
            let cap_id = format!("wms.obj.op_{i}");
            let file = format!("handlers/op_{i}.go");
            ins_op.execute(params![op_id, format!("/api/op/{i}")]).unwrap();
            ins_dep
                .execute(params!["code_symbol", file, "operation", op_id, "implements", "oldhash"])
                .unwrap();
            ins_dep
                .execute(params!["operation", op_id, "capability", cap_id, "depends_on", "h0"])
                .unwrap();
        }
    }
    db.conn().execute_batch("COMMIT;").unwrap();
    // Mutate only target_file and time incremental invalidation across 10k operations
    fs::write(repo_dir.join(target_file), "func Op4242(id string, tenant string) {}").unwrap();
    let req = IncrementalInvalidationRequest {
        pack_dir: pack_dir.to_string_lossy().into(),
        source_id: "src_10k".into(),
        changed_files: Some(vec![target_file.into()]),
        source_root: Some(repo_dir.to_string_lossy().into()),
    };
    let start = Instant::now();
    let res = crate::diff_engine::invalidation::run_incremental_invalidation_with_db(&db, &req)
        .unwrap();
    let elapsed = start.elapsed();

    assert_eq!(res.invalidated_ops, vec!["wms::op_4242".to_string()]);
    assert_eq!(res.stale_capabilities, vec!["wms.obj.op_4242".to_string()]);
    assert!(
        elapsed.as_millis() < 15,
        "10k-op incremental invalidation took {}ms (limit < 15ms)",
        elapsed.as_millis()
    );
    drop(db);
    let _ = fs::remove_dir_all(pack_dir.parent().unwrap());
}
