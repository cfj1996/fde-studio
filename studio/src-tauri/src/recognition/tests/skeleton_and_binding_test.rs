use std::collections::BTreeMap;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use crate::ingestion::run_source_ingestion_sync;
use crate::map_db::{MapDb, ViewportBounds};
use crate::recognition::{
    apply_recognition_core, preview_recognition_core, resolve_import_specifier,
    RecognitionPreviewRequest,
};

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
fn module_resolver_handles_aliases_relative_extensions_index_and_blocks_traversal() {
    let repo = fixture_vue2_dir();
    let mut aliases = BTreeMap::new();
    aliases.insert("@".to_string(), "src".to_string());

    assert_eq!(
        resolve_import_specifier(&repo, "src/router/index.js", "./marketingRouter", &aliases)
            .as_deref(),
        Some("src/router/marketingRouter.js")
    );
    assert_eq!(
        resolve_import_specifier(
            &repo,
            "src/router/marketingRouter.js",
            "@/pages/marketing/coupon",
            &aliases
        )
        .as_deref(),
        Some("src/pages/marketing/coupon/index.vue")
    );
    assert_eq!(
        resolve_import_specifier(&repo, "src/main.js", "vue", &aliases),
        None
    );
    assert_eq!(
        resolve_import_specifier(&repo, "src/main.js", "../../../../etc/passwd", &aliases),
        None
    );
    assert_eq!(
        resolve_import_specifier(&repo, "src/main.js", "/abs/path.js", &aliases),
        None
    );
}

#[test]
fn full_preview_and_apply_builds_chinese_feature_cards_binds_owned_vs_ref_and_keeps_stable_ids() {
    let pack_dir = temp_pack_dir("us2-us3");
    let repo = fixture_vue2_dir();

    run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "vue2_admin",
        &repo.to_string_lossy(),
        &serde_json::json!({}),
        None,
    )
    .expect("ingest vue2_admin");

    let preview = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })
    .expect("preview recognition");

    assert!(!preview.domains.is_empty(), "must produce at least one domain");
    assert!(!preview.report.entry.fallback_heuristic, "must discover router from entry");
    assert_eq!(preview.report.naming.verb_only_titles, 0);

    let all_features: Vec<_> = preview
        .domains
        .iter()
        .flat_map(|d| d.modules.iter())
        .flat_map(|m| m.features.iter())
        .collect();
    assert!(
        all_features.iter().any(|f| f.title == "优惠券管理"),
        "expected Chinese route title '优惠券管理', got {:?}",
        all_features.iter().map(|f| &f.title).collect::<Vec<_>>()
    );
    assert!(
        all_features.iter().any(|f| f.title == "活动中心"),
        "expected Chinese route title '活动中心'"
    );
    // Detail + edit routes should be merged as subpages under 优惠券管理, NOT standalone cards
    let coupon_feat = all_features.iter().find(|f| f.title == "优惠券管理").unwrap();
    assert_eq!(coupon_feat.sub_pages.len(), 2, "coupon detail & edit subpages must merge");
    assert!(coupon_feat.owned_operation_count >= 2, "coupon ops must bind to 优惠券管理");

    // Shared operation must be owned by at most one feature (single-ownership invariant)
    let total_owned: usize = all_features.iter().map(|f| f.owned_operation_count).sum();
    assert!(total_owned >= 3);
    assert!(
        preview.unassigned_operations.iter().any(|o| o.path.contains("/admin/orphan/cleanup")),
        "orphan call site must land in unassigned_operations"
    );

    // Apply preview -> verify map_nodes + viewport enrichment
    let applied = apply_recognition_core(&pack_dir, &preview.preview_id).expect("apply preview");
    assert!(applied.created_nodes >= 4);
    assert_eq!(applied.applied_mode, "initialize");

    let db = MapDb::open_for_pack(&pack_dir).unwrap();
    let vp1 = db
        .query_viewport(
            ViewportBounds {
                min_x: -10000.0,
                min_y: -10000.0,
                max_x: 50000.0,
                max_y: 50000.0,
            },
            1.0,
            None,
            None,
            Some(500),
        )
        .unwrap();
    let l2_ids_1: Vec<String> = vp1
        .nodes
        .iter()
        .filter(|n| n.level == 2)
        .map(|n| n.node_id.clone())
        .collect();
    assert_eq!(l2_ids_1.len(), all_features.len());
    assert!(
        vp1.nodes
            .iter()
            .any(|n| n.title == "优惠券管理" && n.operation_count.unwrap_or(0) >= 2),
        "viewport L2 node must carry enriched operation_count"
    );
    drop(db);

    // Re-run preview + apply -> 0 ID drift
    let preview2 = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })
    .unwrap();
    let applied2 = apply_recognition_core(&pack_dir, &preview2.preview_id).unwrap();
    assert_eq!(applied2.created_nodes, 0, "re-run must create 0 new nodes (stable IDs)");

    let db2 = MapDb::open_for_pack(&pack_dir).unwrap();
    let vp2 = db2
        .query_viewport(
            ViewportBounds {
                min_x: -10000.0,
                min_y: -10000.0,
                max_x: 50000.0,
                max_y: 50000.0,
            },
            1.0,
            None,
            None,
            Some(500),
        )
        .unwrap();
    let l2_ids_2: Vec<String> = vp2
        .nodes
        .iter()
        .filter(|n| n.level == 2)
        .map(|n| n.node_id.clone())
        .collect();
    assert_eq!(l2_ids_1, l2_ids_2, "re-run must have zero map_node ID drift");

    let _ = std::fs::remove_dir_all(&pack_dir);
}
