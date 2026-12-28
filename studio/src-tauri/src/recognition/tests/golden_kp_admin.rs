use std::path::PathBuf;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

use crate::ingestion::run_source_ingestion_sync;
use crate::map_db::{MapDb, ViewportBounds};
use crate::recognition::{
    apply_recognition_core, get_feature_detail_core, preview_recognition_core,
    RecognitionPreviewRequest,
};

#[test]
#[ignore]
fn golden_kp_admin_end_to_end_verification() {
    let repo_path = std::env::var("FDE_GOLDEN_REPO")
        .unwrap_or_else(|_| "/Users/cfj/projects/kp_admin".to_string());
    let repo = PathBuf::from(&repo_path);
    assert!(repo.is_dir(), "golden repo does not exist: {}", repo.display());

    let ts = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let pack_dir = std::env::temp_dir().join(format!("fde-golden-kp-admin-{ts}"));
    std::fs::create_dir_all(&pack_dir).unwrap();

    let t0 = Instant::now();
    run_source_ingestion_sync(
        &pack_dir,
        "code_repo",
        "kp_admin",
        &repo.to_string_lossy(),
        &serde_json::json!({}),
        None,
    )
    .expect("ingest kp_admin");

    let preview = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })
    .expect("preview kp_admin");
    let applied = apply_recognition_core(&pack_dir, &preview.preview_id).expect("apply kp_admin");
    let cold_secs = t0.elapsed().as_secs_f64();

    // Incremental re-run (0 ID drift + <= 10s)
    let t1 = Instant::now();
    let db1 = MapDb::open_for_pack(&pack_dir).unwrap();
    let ids1: Vec<String> = db1
        .query_viewport(
            ViewportBounds {
                min_x: -1e6,
                min_y: -1e6,
                max_x: 1e6,
                max_y: 1e6,
            },
            1.0,
            None,
            None,
            Some(5000),
        )
        .unwrap()
        .nodes
        .into_iter()
        .filter(|n| n.level == 2)
        .map(|n| n.node_id)
        .collect();
    drop(db1);

    let preview2 = preview_recognition_core(&RecognitionPreviewRequest {
        pack_dir: pack_dir.to_string_lossy().to_string(),
        source_ids: None,
        ai_refine: None,
    })
    .expect("re-preview kp_admin");
    let applied2 = apply_recognition_core(&pack_dir, &preview2.preview_id).expect("re-apply kp_admin");
    let incr_secs = t1.elapsed().as_secs_f64();

    let db2 = MapDb::open_for_pack(&pack_dir).unwrap();
    let ids2: Vec<String> = db2
        .query_viewport(
            ViewportBounds {
                min_x: -1e6,
                min_y: -1e6,
                max_x: 1e6,
                max_y: 1e6,
            },
            1.0,
            None,
            None,
            Some(5000),
        )
        .unwrap()
        .nodes
        .into_iter()
        .filter(|n| n.level == 2)
        .map(|n| n.node_id)
        .collect();
    drop(db2);

    println!("=== kp_admin Golden Repo Metrics ===");
    println!("cold_secs={cold_secs:.2}s, incr_secs={incr_secs:.2}s");
    println!("files={:?}", preview.report.files);
    println!("call_sites={:?}", preview.report.call_sites);
    println!("routes={:?}", preview.report.routes);
    println!("binding={:?}", preview.report.binding);
    println!("naming={:?}", preview.report.naming);
    println!("entry={:?}", preview.report.entry);
    println!("domains={}, created_nodes={}, rerun_created={}", preview.domains.len(), applied.created_nodes, applied2.created_nodes);

    // Write 20 sampled features for manual verification (SC-003)
    let mut md = String::from("# kp_admin 抽样核验（20 个功能页 → 绑定接口）\n\n");
    md.push_str(&format!(
        "- 冷启动耗时：{cold_secs:.2}s | 增量重扫耗时：{incr_secs:.2}s\n- 独立接口数：{} | 功能页数：{} | 子页合并数：{} | 归属率：{:.1}%\n\n",
        preview.report.call_sites.unique_operations,
        preview.report.routes.features,
        preview.report.routes.subpages,
        preview.report.binding.binding_rate * 100.0
    ));
    let step = (ids1.len() / 20).max(1);
    let mut sampled = 0usize;
    for nid in ids1.iter().step_by(step).take(20) {
        if let Ok(det) = get_feature_detail_core(&pack_dir, nid) {
            sampled += 1;
            let ops_str: Vec<String> = det
                .operations
                .iter()
                .take(5)
                .map(|o| format!("`{} {}` ({})", o.method, o.path, o.relation))
                .collect();
            md.push_str(&format!(
                "{sampled}. **{}** (`{}`) — {} 个接口：{}\n",
                det.title,
                det.route_path,
                det.operations.len(),
                if ops_str.is_empty() { "无".to_string() } else { ops_str.join(", ") }
            ));
        }
    }
    let out_file = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("target/golden-kp_admin-sample.md");
    let _ = std::fs::write(&out_file, &md);
    println!("Sample report written to {}", out_file.display());

    let mut ids1 = ids1;
    let mut ids2 = ids2;
    ids1.sort();
    ids2.sort();
    assert_eq!(ids1, ids2, "re-run must produce zero map_node ID drift");
    assert_eq!(applied2.created_nodes, 0);
    assert!(preview.report.call_sites.unique_operations >= 900, "recall too low: {}", preview.report.call_sites.unique_operations);
    assert!(preview.report.routes.features >= 150, "too few features: {}", preview.report.routes.features);
    assert_eq!(preview.report.naming.verb_only_titles, 0);

    let _ = std::fs::remove_dir_all(&pack_dir);
}
