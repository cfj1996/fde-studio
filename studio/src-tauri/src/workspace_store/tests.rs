use super::*;
use crate::map_db::{
    now_rfc3339, upsert_domain_override_jsonl, InlineFactSnapshot, MapDb, NodeOverrideRecord,
};
use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-ws-{name}-{}-{}",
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
fn tenant_isolation_create_rename_remove_and_no_absolute_paths_in_workspace_json() {
    let home = temp_dir("home");
    let pack_a = temp_dir("pack-a");
    let pack_b = temp_dir("pack-b");

    assert!(workspace_create_project_core(
        &home,
        "tenant_a",
        "Bad NS",
        "123Bad!",
        pack_a.to_str().unwrap(),
        None,
        None
    )
    .is_err());
    assert!(workspace_create_project_core(
        &home,
        "tenant_a",
        "Bad Path",
        "mall",
        "/tmp/foo/../escape",
        None,
        None
    )
    .is_err());

    let created_a = workspace_create_project_core(
        &home,
        "tenant_a",
        "商城系统",
        "mall",
        pack_a.to_str().unwrap(),
        None,
        Some("核心商城能力"),
    )
    .unwrap();
    assert_eq!(created_a.project.tenant_id, "tenant_a");
    assert_eq!(created_a.project.namespace, "mall");

    let gi = fs::read_to_string(pack_a.join(".gitignore")).unwrap();
    assert!(gi.contains(".fde-local.json"));
    assert!(gi.contains(".fde/index.sqlite*"));

    let mut ws_meta = read_workspace_meta(&pack_a).unwrap().unwrap();
    ws_meta.sources.push(LogicalSourceMeta {
        source_id: "src_ext".into(),
        kind: "openapi".into(),
        name: "External Spec".into(),
        locator: "/Users/alice/private/secret-dir/openapi.yaml".into(),
        digest: "abc".into(),
        base_revision: None,
        last_synced_at: now_rfc3339(),
    });
    write_workspace_meta(&pack_a, &ws_meta).unwrap();
    let ws_raw = fs::read_to_string(pack_a.join(".fde/workspace.json")).unwrap();
    assert!(!ws_raw.contains("/Users/alice"));
    assert!(!ws_raw.contains(pack_a.to_str().unwrap()));

    let _ = workspace_create_project_core(
        &home,
        "tenant_b",
        "仓储系统",
        "wms",
        pack_b.to_str().unwrap(),
        None,
        None,
    )
    .unwrap();

    let list_a = workspace_list_projects_core(&home, "tenant_a").unwrap();
    let list_b = workspace_list_projects_core(&home, "tenant_b").unwrap();
    assert_eq!(list_a.projects.len(), 1);
    assert_eq!(list_a.projects[0].namespace, "mall");
    assert_eq!(list_b.projects.len(), 1);
    assert_eq!(list_b.projects[0].namespace, "wms");

    let renamed = workspace_rename_project_core(
        &home,
        "tenant_a",
        &created_a.project.project_id,
        "新商城工作台",
    )
    .unwrap();
    assert_eq!(renamed.project.name, "新商城工作台");
    assert_eq!(
        read_workspace_meta(&pack_a).unwrap().unwrap().name,
        "新商城工作台"
    );

    let removed =
        workspace_remove_project_core(&home, "tenant_a", &created_a.project.project_id).unwrap();
    assert!(removed.removed);
    assert!(pack_a.join("pack.yaml").is_file());
    assert_eq!(
        workspace_list_projects_core(&home, "tenant_a")
            .unwrap()
            .projects
            .len(),
        0
    );

    let _ = fs::remove_dir_all(&home);
    let _ = fs::remove_dir_all(&pack_a);
    let _ = fs::remove_dir_all(&pack_b);
}

#[test]
fn open_project_rebuilds_sqlite_and_inline_fact_snapshots_from_overrides_jsonl() {
    let home = temp_dir("rebuild-home");
    let pack = temp_dir("rebuild-pack");

    let _ = workspace_create_project_core(
        &home,
        "tenant_a",
        "售后系统",
        "aftersale",
        pack.to_str().unwrap(),
        None,
        None,
    )
    .unwrap();

    fs::write(
        pack.join("capabilities/aftersale.orders.refund.yaml"),
        r#"
id: aftersale.orders.refund
name: 订单退款
domain: orders
required_permissions:
  keys:
    - order:refund
"#,
    )
    .unwrap();

    upsert_domain_override_jsonl(
        &pack,
        &NodeOverrideRecord {
            node_id: "aftersale.orders.refund".into(),
            domain_id: "dom.orders".into(),
            parent_id: Some("dom.orders".into()),
            level: 2,
            title: "人工锁定退款标题".into(),
            subtitle: None,
            excluded: false,
            review_status: "reviewed".into(),
            locked_fields: vec!["title".into()],
            local_x: 120.0,
            local_y: 220.0,
            w: 240.0,
            h: 104.0,
            fact_snapshots: vec![InlineFactSnapshot {
                fact_id: "code:mall:go:refund.go:L42".into(),
                source_id: "src_repo_mall".into(),
                fact_type: "endpoint".into(),
                title: "HandleRefund".into(),
                anchor: Some("refund.go:L42".into()),
                digest: "sha_snap_1".into(),
            }],
            updated_at: now_rfc3339(),
        },
    )
    .unwrap();

    let _ = fs::remove_file(pack.join(".fde/index.sqlite"));
    let _ = fs::remove_file(pack.join(".fde/index.sqlite-wal"));
    let _ = fs::remove_file(pack.join(".fde/index.sqlite-shm"));
    assert!(!pack.join(".fde/index.sqlite").exists());

    let opened = workspace_open_project_core(&home, "tenant_a", pack.to_str().unwrap()).unwrap();
    assert_eq!(opened.project.lit_count, 1);
    assert_eq!(opened.project.total_count, 1);

    let db = MapDb::open_for_pack(&pack).unwrap();
    let node = db
        .get_node_view("aftersale.orders.refund")
        .unwrap()
        .unwrap();
    assert_eq!(node.title, "人工锁定退款标题");
    assert_eq!(node.light_state, "lit");
    assert_eq!(node.locked_fields, vec!["title".to_string()]);
    assert_eq!(node.local_x, 120.0);
    assert_eq!(node.fact_count, 1);

    let snaps = db
        .load_inline_fact_snapshots("aftersale.orders.refund")
        .unwrap();
    assert_eq!(snaps.len(), 1);
    assert_eq!(snaps[0].fact_id, "code:mall:go:refund.go:L42");

    let _ = fs::remove_dir_all(&home);
    let _ = fs::remove_dir_all(&pack);
}
