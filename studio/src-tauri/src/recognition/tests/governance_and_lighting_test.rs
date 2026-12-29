use rusqlite::params;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::ingestion::{run_source_ingestion_sync, source_set_role_core};
use crate::map_db::{MapDb, UpsertMapNode};
use crate::recognition::{
    apply_recognition_core, apply_validated_ai_patches, get_feature_detail_core,
    operation_set_light_core, preview_recognition_core, rebuild_map_core,
    resolve_effective_source_role, update_feature_permission_key_core, AiPatchAction, BsgNode,
    RecognitionPreviewRequest,
};
use crate::subset_packager::expand_feature_ids_to_lit_operations;

fn fixture_vue2_dir() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("src/recognition/tests/fixtures/vue2_admin")
}

fn temp_pack_dir(tag: &str) -> PathBuf {
    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let dir = std::env::temp_dir().join(format!("fde-recog-{tag}-{ts}"));
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn source_roles_operation_lighting_permission_key_expansion_and_rebuild_work_end_to_end() {
    let pack_dir = temp_pack_dir("us4-us5-us6");
    let repo = fixture_vue2_dir();

    // Verify default role mappings
    assert_eq!(resolve_effective_source_role("code_repo", "auto"), "structure");
    assert_eq!(resolve_effective_source_role("openapi", "auto"), "contract");
    assert_eq!(resolve_effective_source_role("mcp_dev", "auto"), "tooling");
    assert_eq!(resolve_effective_source_role("doc_file", "auto"), "knowledge");

    run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "vue2_admin",
        &repo.to_string_lossy(),
        &serde_json::json!({}),
        None,
    )
    .expect("ingest repo");

    // Ingest a design doc + an excluded code-review doc
    run_source_ingestion_sync(
        &pack_dir,
        "doc_file",
        "coupon_doc",
        &repo.join("docs/coupon-design.md").to_string_lossy(),
        &serde_json::json!({}),
        None,
    )
    .expect("ingest coupon doc");

    // Ingest an OpenAPI spec confirming POST /admin/coupon/save
    let oa_path = pack_dir.join("coupon-openapi.json");
    std::fs::write(
        &oa_path,
        serde_json::json!({
            "openapi": "3.0.3",
            "info": { "title": "Coupon API", "version": "1.0.0" },
            "paths": {
                "/admin/coupon/save": {
                    "post": { "summary": "保存优惠券" }
                }
            }
        })
        .to_string(),
    )
    .unwrap();
    let (oa_rec, _, _) = run_source_ingestion_sync(
        &pack_dir,
        "openapi",
        "coupon_api",
        &oa_path.to_string_lossy(),
        &serde_json::json!({}),
        None,
    )
    .expect("ingest openapi");
    assert_eq!(oa_rec.effective_role, "contract");

    // Verify source_set_role_core updates role and rejects invalid roles
    let updated = source_set_role_core(&pack_dir, &oa_rec.source_id, "contract").unwrap();
    assert_eq!(updated.role, "contract");
    assert!(source_set_role_core(&pack_dir, &oa_rec.source_id, "bogus").is_err());

    // Preview + Apply
    let preview = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })
    .unwrap();
    apply_recognition_core(&pack_dir, &preview.preview_id).unwrap();

    // Find 优惠券管理 map node
    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    let coupon_node_id: String = db
        .conn()
        .query_row(
            "SELECT node_id FROM map_nodes WHERE title = '优惠券管理' AND level = 2",
            [],
            |r| r.get(0),
        )
        .expect("coupon node exists");
    // Ensure docs did NOT create standalone L2 nodes
    let doc_node_cnt: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM map_nodes WHERE title LIKE '%coupon-design%'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(doc_node_cnt, 0);
    drop(db);

    // Inspect feature detail
    let detail = get_feature_detail_core(&pack_dir, &coupon_node_id).expect("feature detail");
    assert_eq!(detail.title, "优惠券管理");
    assert!(
        detail.operations.iter().any(|o| o.path == "/admin/coupon/save" && o.contract_status == "confirmed"),
        "POST /admin/coupon/save must be confirmed by OpenAPI"
    );

    // 0. Spec Kit 006 (FR-006): Manual-click lighting without runtime_receipt MUST be rejected.
    let no_rcpt_err = operation_set_light_core(
        &pack_dir,
        &coupon_node_id,
        "op:POST /admin/coupon/save",
        true,
    )
    .unwrap_err();
    assert!(
        no_rcpt_err.starts_with("RUNTIME_RECEIPT_REQUIRED"),
        "manual click lighting without receipt must be blocked, got: {no_rcpt_err}"
    );

    // Seed a valid runtime_receipt for coupon_node_id to verify contract gates.
    let db_seed = MapDb::open_for_pack(&pack_dir).unwrap();
    db_seed
        .conn()
        .execute(
            "INSERT OR IGNORE INTO operations(op_id,connector_id,method,norm_path,encoding,mutation,success_codes_json,contract_hash,evidence_tier,schema_json,source_refs_json,upstream_stale,updated_at) VALUES ('op:POST /admin/coupon/save','c','POST','/admin/coupon/save','json',1,'[\"0\"]','h','runtime_validated','{}','[]',0,'2026-12-29T00:00:00Z')",
            [],
        )
        .unwrap();
    db_seed
        .conn()
        .execute(
            "INSERT INTO runtime_receipts(receipt_id,op_id,capability_id,env,bound_contract_hash,bound_spec_hash,trace_digest,readback_matched,matched_fields_json,scrubbed_summary_json,validated_at) VALUES ('rcpt_seed_0001','op:POST /admin/coupon/save',?1,'staging','h','s','t',1,'[]','{}','2026-12-29T00:00:00Z')",
            params![coupon_node_id],
        )
        .unwrap();
    drop(db_seed);

    // 1. Write op with confirmed contract + runtime receipt -> lights cleanly
    let write_ok = operation_set_light_core(
        &pack_dir,
        &coupon_node_id,
        "op:POST /admin/coupon/save",
        true,
    )
    .expect("confirmed write op with receipt must light");
    assert_eq!(write_ok.light_state, "lit");
    assert!(write_ok.warning.is_none());

    // 2. Read op with draft contract -> lights with warning "契约待确认"
    let read_op = detail
        .operations
        .iter()
        .find(|o| o.method == "GET" && o.relation == "owned" && o.contract_status == "draft")
        .expect("draft GET op");
    let read_ok = operation_set_light_core(&pack_dir, &coupon_node_id, &read_op.op_key, true)
        .expect("draft read op must light with warning");
    assert_eq!(read_ok.warning.as_deref(), Some("契约待确认"));

    // 3. Write op with draft contract -> BLOCKED with OPERATION_CONTRACT_REQUIRED
    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.conn()
        .execute(
            "INSERT OR REPLACE INTO feature_operations(feature_key,op_key,relation,call_count,import_distance,light_state,contract_status,contract_fact_id,param_skeleton_json) VALUES (?1,'op:DELETE /admin/coupon/remove','owned',1,1,'dark','draft',NULL,'[]')",
            params![detail.key],
        )
        .unwrap();
    drop(db);
    let write_blocked = operation_set_light_core(
        &pack_dir,
        &coupon_node_id,
        "op:DELETE /admin/coupon/remove",
        true,
    );
    assert!(
        write_blocked
            .unwrap_err()
            .starts_with("OPERATION_CONTRACT_REQUIRED"),
        "draft write op must be blocked"
    );

    // 4. Permission key edit + validation + persistence across rebuild
    assert!(update_feature_permission_key_core(&pack_dir, &coupon_node_id, "bad key!").is_err());
    let perm_res =
        update_feature_permission_key_core(&pack_dir, &coupon_node_id, "marketing:coupon:view")
            .unwrap();
    assert_eq!(perm_res.permission_key, "marketing:coupon:view");
    assert!(perm_res.locked_fields.contains(&"permissionKey".to_string()));

    // 5. Release closure expansion expands feature node_id -> owned lit operations
    let (expanded_ids, expanded_map) =
        expand_feature_ids_to_lit_operations(&pack_dir, std::slice::from_ref(&coupon_node_id));
    assert!(expanded_ids.len() >= 2);
    assert_eq!(
        expanded_map.get(&coupon_node_id).map(|v| v.len()).unwrap_or(0),
        expanded_ids.len()
    );

    // 6. Rebuild preserves manual node & keeps permission_key
    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "pack.manual.custom_card".into(),
        parent_id: None,
        level: 2,
        domain_id: "dom.marketing".into(),
        title: "人工卡片".into(),
        subtitle: None,
        light_state: "lit".into(),
        excluded: false,
        origin: "manual".into(),
        review_status: "reviewed".into(),
        locked_fields: vec!["title".into()],
        missing: vec![],
        fact_count: 0,
        x: 10.0,
        y: 10.0,
        w: 240.0,
        h: 100.0,
        last_released_version: None,
    })
    .unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "pack.legacy.ghost_card".into(),
        parent_id: None,
        level: 2,
        domain_id: "dom.legacy_ghost".into(),
        title: "历史遗留卡片".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 10.0,
        y: 10.0,
        w: 240.0,
        h: 100.0,
        last_released_version: None,
    })
    .unwrap();
    db.conn()
        .execute(
            r#"
            INSERT INTO change_proposals(
                proposal_id, source_id, domain_id, kind, target_type, target_id,
                summary, manual_locked, status, created_at
            ) VALUES ('prop_add_legacy_1', 'src_legacy', 'dom.legacy_ghost', 'added', 'source_fact', 'fact_1', 'legacy fact', 0, 'pending', '2026-01-01T00:00:00Z')
            "#,
            [],
        )
        .unwrap();
    drop(db);

    let rebuilt = rebuild_map_core(&pack_dir).expect("rebuild map");
    assert!(rebuilt.replaced_nodes > 0);
    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    assert!(
        db.get_node_view("pack.manual.custom_card").unwrap().is_some(),
        "manual node must survive rebuild"
    );
    assert!(
        db.get_node_view("pack.legacy.ghost_card").unwrap().is_none(),
        "unlocked legacy extracted node must be removed on rebuild"
    );
    let ghost_fts: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM search_fts WHERE entity_type = 'map_node' AND entity_id = 'pack.legacy.ghost_card'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(ghost_fts, 0, "deleted legacy node must be purged from search_fts");
    let orphan_rtree: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM map_nodes_rtree WHERE id NOT IN (SELECT rowid_num FROM map_nodes WHERE level = 2)",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(orphan_rtree, 0, "rtree must have no orphan entries after rebuild");
    let stale_proposals: i64 = db
        .conn()
        .query_row(
            "SELECT COUNT(*) FROM change_proposals WHERE proposal_id = 'prop_add_legacy_1'",
            [],
            |r| r.get(0),
        )
        .unwrap();
    assert_eq!(stale_proposals, 0, "stale pending source_fact proposal must be purged on rebuild");
    drop(db);
    let detail_after = get_feature_detail_core(&pack_dir, &coupon_node_id).unwrap();
    assert_eq!(
        detail_after.permission_key.as_deref(),
        Some("marketing:coupon:view"),
        "permission_key override must survive rebuild"
    );

    // 7. AI patch FK guard rejects hallucinated keys
    let mut dummy_nodes = vec![BsgNode {
        key: "src:feat:/a".into(),
        kind: "feature".into(),
        parent_key: None,
        title: "A".into(),
        title_source: "directory".into(),
        confidence: 0.6,
        source_id: "src".into(),
        permission_key: None,
        evidence_json: serde_json::json!({}),
        updated_at: String::new(),
    }];
    let bad = apply_validated_ai_patches(
        &mut dummy_nodes,
        &[AiPatchAction {
            action: "rename".into(),
            key: "src:feat:/hallucinated".into(),
            target_key: None,
            value: Some("幽灵".into()),
        }],
    );
    assert!(bad.unwrap_err().starts_with("AI_PATCH_FK_VIOLATION"));

    let _ = std::fs::remove_dir_all(&pack_dir);
}
