use std::path::PathBuf;

use crate::code_graph::index_repo_into_code_graph;
use crate::map_db::MapDb;
use crate::recognition::build_file_and_callsite_metrics;

fn vue2_fixture_dir() -> PathBuf {
    PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("src/recognition/tests/fixtures/vue2_admin")
}

#[test]
fn us1_indexes_vue2_fixture_sfc_call_sites_exclusions_and_text_fallback() {
    let mut db = MapDb::open_in_memory().unwrap();
    let repo = vue2_fixture_dir();
    index_repo_into_code_graph(&mut db, "src_vue2", &repo).unwrap();

    let (files, cs) = build_file_and_callsite_metrics(&db, &["src_vue2".to_string()]);
    assert!(files.parsed >= 8, "expected parsed JS/Vue files, got {:?}", files);
    assert!(files.excluded >= 1, "expected lib.min.js excluded, got {:?}", files);
    assert_eq!(files.text_fallback, 1, "expected view.tpl as text_fallback");
    assert_eq!(files.unparsed_by_ext.get("tpl"), Some(&1));

    // 5 static/templated coupon ops + 1 shared + 1 orphan + 1 text_fallback = 8 unique ops, plus 1 dynamic
    assert!(cs.unique_operations >= 7, "got {:?}", cs);
    assert_eq!(cs.dynamic, 1, "expected 1 dynamic call site");
}
