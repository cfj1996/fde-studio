use super::*;
use rusqlite::params;
use std::collections::HashSet;
use std::fs;
use std::path::PathBuf;
use std::time::{Instant, SystemTime, UNIX_EPOCH};

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-mapdb-{name}-{}-{}",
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
fn schema_constraints_and_rtree_l2_only_enforced() {
    let dir = temp_dir("constraints");
    let db = MapDb::open_for_pack(&dir).unwrap();

    let journal: String = db
        .conn()
        .query_row("PRAGMA journal_mode;", [], |r| r.get(0))
        .unwrap();
    assert_eq!(journal.to_ascii_lowercase(), "wal");

    let bad_level = db.conn().execute(
        "INSERT INTO map_nodes(node_id, level, domain_id, title, light_state, origin, review_status, x, y, w, h, updated_at)
         VALUES ('bad.1', 3, 'dom.a', 'Bad', 'warm', 'manual', 'unreviewed', 0, 0, 100, 50, '2026-12-28T00:00:00Z')",
        [],
    );
    assert!(bad_level.is_err(), "level=3 must violate CHECK constraint");

    let bad_state = db.conn().execute(
        "INSERT INTO map_nodes(node_id, level, domain_id, title, light_state, origin, review_status, x, y, w, h, updated_at)
         VALUES ('bad.2', 2, 'dom.a', 'Bad', 'invalid', 'manual', 'unreviewed', 0, 0, 100, 50, '2026-12-28T00:00:00Z')",
        [],
    );
    assert!(bad_state.is_err(), "invalid light_state must violate CHECK constraint");

    db.conn()
        .execute(
            "INSERT INTO sources(source_id, kind, name, locator, digest, status, last_synced_at)
             VALUES ('src1', 'openapi', 'Mall API', 'api.yaml', 'abc', 'ready', '2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO source_facts(fact_id, source_id, fact_type, title, digest, payload_json)
             VALUES ('f1', 'src1', 'endpoint', 'GET /orders', 'd1', '{}')",
            [],
        )
        .unwrap();
    db.conn()
        .execute("DELETE FROM sources WHERE source_id = 'src1'", [])
        .unwrap();
    let remaining_facts: i64 = db
        .conn()
        .query_row("SELECT COUNT(*) FROM source_facts", [], |r| r.get(0))
        .unwrap();
    assert_eq!(remaining_facts, 0, "ON DELETE CASCADE must remove child facts");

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
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 0,
        x: 1000.0,
        y: 500.0,
        w: 800.0,
        h: 600.0,
        last_released_version: None,
    })
    .unwrap();

    db.upsert_node(&UpsertMapNode {
        node_id: "mod.orders.refund".into(),
        parent_id: Some("dom.orders".into()),
        level: 1,
        domain_id: "dom.orders".into(),
        title: "退款模块".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 0,
        x: 40.0,
        y: 60.0,
        w: 300.0,
        h: 220.0,
        last_released_version: None,
    })
    .unwrap();

    let l2_rowid = db
        .upsert_node(&UpsertMapNode {
            node_id: "mall.orders.refund".into(),
            parent_id: Some("mod.orders.refund".into()),
            level: 2,
            domain_id: "dom.orders".into(),
            title: "订单退款".into(),
            subtitle: Some("POST /orders/{id}/refund".into()),
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 1,
            x: 50.0,
            y: 80.0,
            w: 220.0,
            h: 96.0,
            last_released_version: None,
        })
        .unwrap();

    let rtree_count: i64 = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes_rtree", [], |r| r.get(0))
        .unwrap();
    assert_eq!(rtree_count, 1, "R-Tree must index ONLY level=2 nodes");

    let (rt_id, min_x, min_y): (i64, f64, f64) = db
        .conn()
        .query_row("SELECT id, min_x, min_y FROM map_nodes_rtree LIMIT 1", [], |r| {
            Ok((r.get(0)?, r.get(1)?, r.get(2)?))
        })
        .unwrap();
    assert_eq!(rt_id, l2_rowid);
    assert!((min_x - 1050.0).abs() < 0.01);
    assert!((min_y - 580.0).abs() < 0.01);

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn bench_50k_nodes() {
    let dir = temp_dir("bench50k");
    let mut db = MapDb::open_for_pack(&dir).unwrap();

    let seed_start = Instant::now();
    {
        let tx = db.conn_mut().transaction().unwrap();
        tx.execute(
            "INSERT INTO sources(source_id, kind, name, locator, digest, status, fact_count, last_synced_at)
             VALUES ('src_bench', 'openapi', 'Enterprise ERP', 'openapi.yaml', 'sha_bench', 'ready', 200000, '2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();

        let mut ins_node = tx
            .prepare(
                "INSERT INTO map_nodes(
                    node_id, parent_id, level, domain_id, title, subtitle,
                    light_state, excluded, origin, review_status,
                    locked_fields, missing_json, missing_count, fact_count,
                    lit_child_count, total_child_count, x, y, w, h, updated_at
                ) VALUES (?1,?2,?3,?4,?5,?6,?7,0,'extracted','unreviewed','[]','[]',0,4,?8,?9,?10,?11,?12,?13,'2026-12-28T00:00:00Z')",
            )
            .unwrap();
        let mut ins_rtree = tx
            .prepare("INSERT INTO map_nodes_rtree(id, min_x, max_x, min_y, max_y) VALUES (?1,?2,?3,?4,?5)")
            .unwrap();
        let mut ins_fts = tx
            .prepare("INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body) VALUES (?1,?2,?3,?4,?5)")
            .unwrap();
        let mut ins_fact = tx
            .prepare(
                "INSERT INTO source_facts(fact_id, source_id, fact_type, title, anchor, digest, payload_json, mapped_count, ignored)
                 VALUES (?1,'src_bench','endpoint',?2,?3,?4,'{}',1,0)",
            )
            .unwrap();

        let num_domains = 20usize;
        let mods_per_dom = 10usize;
        let caps_per_mod = 250usize;

        for d in 0..num_domains {
            let dom_id = format!("dom.d{d:02}");
            let ox = (d % 5) as f64 * 25_000.0;
            let oy = (d / 5) as f64 * 20_000.0;
            ins_node
                .execute(params![
                    dom_id,
                    Option::<String>::None,
                    0i64,
                    dom_id,
                    format!("业务域-{d:02}"),
                    "核心业务能力域",
                    "warm",
                    250i64,
                    2500i64,
                    ox,
                    oy,
                    22_000.0,
                    18_000.0
                ])
                .unwrap();
            ins_fts
                .execute(params![
                    "map_node",
                    dom_id,
                    dom_id,
                    format!("业务域-{d:02}"),
                    "核心业务域 订单 退款 结算"
                ])
                .unwrap();

            for m in 0..mods_per_dom {
                let mod_id = format!("mod.d{d:02}.m{m:02}");
                let mx = (m % 5) as f64 * 4_200.0 + 100.0;
                let my = (m / 5) as f64 * 8_500.0 + 100.0;
                ins_node
                    .execute(params![
                        mod_id,
                        dom_id,
                        1i64,
                        dom_id,
                        format!("子模块-{d:02}-{m:02}"),
                        "模块容器",
                        "warm",
                        25i64,
                        250i64,
                        mx,
                        my,
                        4_000.0,
                        8_000.0
                    ])
                    .unwrap();

                for c in 0..caps_per_mod {
                    let global_idx = (d * mods_per_dom + m) * caps_per_mod + c;
                    let cap_id = format!("erp.d{d:02}.cap_{global_idx:05}");
                    let lx = mx + (c % 10) as f64 * 320.0 + 40.0;
                    let ly = my + (c / 10) as f64 * 200.0 + 40.0;
                    let state = if c % 10 == 0 { "lit" } else { "warm" };
                    let title = if global_idx == 25_123 {
                        "跨境退款审核清算能力".to_string()
                    } else {
                        format!("能力节点-{global_idx:05}")
                    };
                    ins_node
                        .execute(params![
                            cap_id,
                            mod_id,
                            2i64,
                            dom_id,
                            title,
                            format!("POST /api/v1/d{d:02}/op/{global_idx}"),
                            state,
                            0i64,
                            0i64,
                            lx,
                            ly,
                            240.0,
                            100.0
                        ])
                        .unwrap();
                    let rowid = tx.last_insert_rowid();
                    ins_rtree
                        .execute(params![
                            rowid,
                            ox + lx,
                            ox + lx + 240.0,
                            oy + ly,
                            oy + ly + 100.0
                        ])
                        .unwrap();
                    ins_fts
                        .execute(params![
                            "map_node",
                            cap_id,
                            dom_id,
                            title,
                            format!("endpoint_op_{global_idx} domain_{d:02} refund_flow")
                        ])
                        .unwrap();
                }
            }
        }

        for f in 0..200_000usize {
            let fid = format!("fact:{f:06}");
            let ftitle = if f == 187_654 {
                "跨境退款对账规则文档".to_string()
            } else {
                format!("GET /api/v2/entity/{f}")
            };
            ins_fact
                .execute(params![
                    fid,
                    ftitle,
                    format!("openapi.yaml:L{f}"),
                    format!("dig_{f:06}")
                ])
                .unwrap();
            if f % 4 == 0 || f == 187_654 {
                ins_fts
                    .execute(params![
                        "source_fact",
                        fid,
                        format!("dom.d{:02}", f % 20),
                        ftitle,
                        format!("fact_token_{f} settlement_rule")
                    ])
                    .unwrap();
            }
        }

        drop(ins_node);
        drop(ins_rtree);
        drop(ins_fts);
        drop(ins_fact);
        tx.commit().unwrap();
    }
    let seed_ms = seed_start.elapsed().as_secs_f64() * 1000.0;

    let l2_count: i64 = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes WHERE level = 2", [], |r| r.get(0))
        .unwrap();
    let rtree_count: i64 = db
        .conn()
        .query_row("SELECT COUNT(*) FROM map_nodes_rtree", [], |r| r.get(0))
        .unwrap();
    let fact_count: i64 = db
        .conn()
        .query_row("SELECT COUNT(*) FROM source_facts", [], |r| r.get(0))
        .unwrap();
    assert_eq!(l2_count, 50_000);
    assert_eq!(rtree_count, 50_000);
    assert_eq!(fact_count, 200_000);

    let l0_start = Instant::now();
    let l0_res = db
        .query_viewport(
            ViewportBounds {
                min_x: -1000.0,
                min_y: -1000.0,
                max_x: 200_000.0,
                max_y: 200_000.0,
            },
            0.08,
            None,
            None,
            Some(1500),
        )
        .unwrap();
    let l0_ms = l0_start.elapsed().as_secs_f64() * 1000.0;
    assert_eq!(l0_res.lod_level, 0);
    assert_eq!(l0_res.nodes.len(), 20);
    assert!(l0_ms < 100.0, "L0 query took {l0_ms:.2}ms (target < 100ms)");

    let mut rtree_latencies = Vec::with_capacity(50);
    for i in 0..50usize {
        let d = i % 20;
        let ox = (d % 5) as f64 * 25_000.0 + 500.0 + (i as f64 * 37.0);
        let oy = (d / 5) as f64 * 20_000.0 + 400.0 + (i as f64 * 23.0);
        let t0 = Instant::now();
        let res = db
            .query_viewport(
                ViewportBounds {
                    min_x: ox,
                    min_y: oy,
                    max_x: ox + 1600.0,
                    max_y: oy + 1000.0,
                },
                0.85,
                None,
                None,
                Some(1500),
            )
            .unwrap();
        let ms = t0.elapsed().as_secs_f64() * 1000.0;
        assert_eq!(res.lod_level, 2);
        assert!(!res.nodes.is_empty());
        rtree_latencies.push(ms);
    }
    rtree_latencies.sort_by(|a, b| a.partial_cmp(b).unwrap());
    let rtree_p95 =
        rtree_latencies[(rtree_latencies.len() * 95 / 100).min(rtree_latencies.len() - 1)];
    assert!(
        rtree_p95 < 2.0,
        "L2 R-Tree viewport P95 took {rtree_p95:.3}ms (target < 2.0ms)"
    );

    let queries = [
        "跨境退款审核清算能力",
        "跨境退款对账规则文档",
        "endpoint_op_25123",
        "fact_token_187654",
        "能力节点-49999",
    ];
    let mut fts_latencies = Vec::with_capacity(25);
    for i in 0..25usize {
        let q = queries[i % queries.len()];
        let res = db.search_fts(q, None, Some(20)).unwrap();
        assert!(!res.hits.is_empty(), "FTS5 query '{q}' should return hits");
        fts_latencies.push(res.elapsed_ms);
    }
    fts_latencies.sort_by(|a, b| a.partial_cmp(b).unwrap());
    let fts_p95 = fts_latencies[(fts_latencies.len() * 95 / 100).min(fts_latencies.len() - 1)];
    assert!(
        fts_p95 < 10.0,
        "FTS5 search P95 took {fts_p95:.3}ms (target < 10.0ms)"
    );

    eprintln!(
        "[bench_50k_nodes] seed(50k nodes + 200k facts)={seed_ms:.1}ms | L0={l0_ms:.3}ms | L2 R-Tree P95={rtree_p95:.3}ms | FTS5 P95={fts_p95:.3}ms"
    );

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn lighting_check_codes_and_mutate_node_sync() {
    let dir = temp_dir("lighting");
    fs::write(
        dir.join("pack.yaml"),
        r#"
manifest:
  id: mall-pack
  namespace: mall
  version: 0.0.0-draft
connectors:
  order-api:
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
surfaces:
  refund-confirm:
    title: 退款确认
global_kb_refs:
  - doc_id: refund-compliance
    base_revision: 1
    override_policy: locked
    stale: true
"#,
    )
    .unwrap();

    let db = MapDb::open_for_pack(&dir).unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id, kind, name, locator, digest, status, last_synced_at)
             VALUES ('src1', 'openapi', 'Order API', 'order.yaml', 'd1', 'ready', '2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO source_facts(fact_id, source_id, fact_type, title, anchor, digest, payload_json)
             VALUES ('openapi:order:POST:/refund', 'src1', 'endpoint', 'POST /refund', 'order.yaml:L10', 'fd1', '{}')",
            [],
        )
        .unwrap();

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

    db.upsert_node(&UpsertMapNode {
        node_id: "mall.orders.refund".into(),
        parent_id: Some("dom.orders".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "订单退款".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 100.0,
        y: 120.0,
        w: 220.0,
        h: 96.0,
        last_released_version: None,
    })
    .unwrap();
    db.link_node_fact("mall.orders.refund", "openapi:order:POST:/refund", "save")
        .unwrap();

    let res1 = map_mutate_node_core(
        &dir,
        "mall.orders.refund",
        &NodePatch {
            capability: Some(serde_json::json!({
                "id": "mall.orders.refund",
                "name": "订单退款",
                "query_pipeline": { "timeout": "", "steps": [{ "id": "s1", "op": "call", "call": "order-api.unknown_ep" }] },
                "save_endpoint": { "connector_id": "order-api", "endpoint_id": "refund_order" },
                "guardrails": [{ "id": "g1", "expr": "true", "message": "ok", "source_doc_ref": "global://refund-compliance#s1" }]
            })),
            ..Default::default()
        },
        &["title".to_string()],
        Some(false),
    )
    .unwrap();

    assert_eq!(res1.node.light_state, "warm");
    let codes: HashSet<&str> = res1.node.missing.iter().map(|m| m.code.as_str()).collect();
    assert!(codes.contains(CODE_MISSING_PERMISSIONS));
    assert!(codes.contains(CODE_PIPELINE_CONTRACT_ERROR));
    assert!(codes.contains(CODE_WRITE_SAFETY_INCOMPLETE));
    assert!(codes.contains(CODE_LOCKED_GLOBAL_KB_VIOLATION));
    assert!(codes.contains(CODE_UNREVIEWED_CHANGES));

    let bad_id_eval = evaluate_node_lighting(
        "wrong_ns.refund",
        "",
        "",
        false,
        "reviewed",
        "warm",
        None,
        &LightingEvalContext {
            namespace: "mall".to_string(),
            ..Default::default()
        },
    );
    assert!(bad_id_eval
        .missing
        .iter()
        .any(|m| m.code == CODE_INVALID_ID_OR_DOMAIN));

    fs::write(
        dir.join("pack.yaml"),
        fs::read_to_string(dir.join("pack.yaml"))
            .unwrap()
            .replace("stale: true", "stale: false"),
    )
    .unwrap();

    let res2 = map_mutate_node_core(
        &dir,
        "mall.orders.refund",
        &NodePatch {
            title: Some("订单部分退款".into()),
            capability: Some(serde_json::json!({
                "id": "mall.orders.refund",
                "name": "订单部分退款",
                "required_permissions": { "keys": ["order:refund"] },
                "query_pipeline": { "timeout": "5s", "steps": [{ "id": "s1", "op": "call", "call": "order-api.get_order" }] },
                "save_endpoint": { "connector_id": "order-api", "endpoint_id": "refund_order" },
                "readback_endpoint": { "connector_id": "order-api", "endpoint_id": "get_order" },
                "surface_id": "refund-confirm",
                "guardrails": [{ "id": "g1", "expr": "true", "message": "ok", "source_doc_ref": "global://refund-compliance#s1" }]
            })),
            ..Default::default()
        },
        &["title".to_string()],
        Some(true),
    )
    .unwrap();

    assert_eq!(res2.node.light_state, "lit", "missing={:?}", res2.node.missing);
    assert_eq!(res2.domain_stats.lit_count, 1);
    assert_eq!(res2.domain_stats.total_count, 1);

    assert!(dir.join("capabilities/mall.orders.refund.yaml").is_file());
    let overrides = read_domain_overrides_jsonl(&dir, "dom.orders").unwrap();
    assert_eq!(overrides.len(), 1);
    assert_eq!(overrides[0].fact_snapshots.len(), 1);
    assert_eq!(overrides[0].fact_snapshots[0].fact_id, "openapi:order:POST:/refund");

    let res3 = map_mutate_node_core(
        &dir,
        "mall.orders.refund",
        &NodePatch {
            title: Some("订单全额退款".into()),
            ..Default::default()
        },
        &[],
        None,
    )
    .unwrap();
    assert_eq!(res3.node.light_state, "warm");
    assert_eq!(res3.node.review_status, "unreviewed");

    let res4 = map_mutate_node_core(
        &dir,
        "mall.orders.refund",
        &NodePatch {
            excluded: Some(true),
            ..Default::default()
        },
        &[],
        None,
    )
    .unwrap();
    assert_eq!(res4.node.light_state, "dark");
    assert_eq!(res4.domain_stats.total_count, 0);

    let _ = fs::remove_dir_all(&dir);
}

#[test]
fn recognition_schema_migration_is_idempotent_and_defaults_source_role_to_auto() {
    let dir = temp_dir("recog-schema");
    let db = MapDb::open_for_pack(&dir).unwrap();
    for tbl in [
        "file_inventory",
        "file_imports",
        "call_sites",
        "bsg_nodes",
        "bsg_edges",
        "feature_operations",
        "node_knowledge_links",
        "recognition_reports",
    ] {
        let exists: i64 = db
            .conn()
            .query_row(
                "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?1",
                [tbl],
                |r| r.get(0),
            )
            .unwrap();
        assert_eq!(exists, 1, "missing table {tbl}");
    }
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s1','code_repo','r','/r','d','ready',0,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    let role: String = db
        .conn()
        .query_row("SELECT role FROM sources WHERE source_id='s1'", [], |r| r.get(0))
        .unwrap();
    assert_eq!(role, "auto");
    drop(db);

    let _db2 = MapDb::open_for_pack(&dir).unwrap();
    let _ = fs::remove_dir_all(&dir);
}

fn seed_small_hierarchy_db() -> MapDb {
    let db = MapDb::open_in_memory().unwrap();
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
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 0.0,
        y: 0.0,
        w: 1000.0,
        h: 600.0,
        last_released_version: None,
    })
    .unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "mod.orders.refund".into(),
        parent_id: Some("dom.orders".into()),
        level: 1,
        domain_id: "dom.orders".into(),
        title: "售后模块".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 40.0,
        y: 60.0,
        w: 400.0,
        h: 240.0,
        last_released_version: None,
    })
    .unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "order.refund".into(),
        parent_id: Some("mod.orders.refund".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "订单退款".into(),
        subtitle: Some("POST /api/orders/refund".into()),
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 60.0,
        y: 100.0,
        w: 264.0,
        h: 116.0,
        last_released_version: None,
    })
    .unwrap();
    db
}

#[test]
fn query_viewport_uses_l0_below_009_l1_below_030_and_l2_at_035() {
    let db = seed_small_hierarchy_db();
    let bounds = ViewportBounds {
        min_x: -1000.0,
        min_y: -1000.0,
        max_x: 5000.0,
        max_y: 5000.0,
    };
    let r0 = db.query_viewport(bounds, 0.08, None, None, None).unwrap();
    assert_eq!(r0.lod_level, 0);
    assert!(r0.nodes.iter().all(|n| n.level == 0));

    let r1 = db.query_viewport(bounds, 0.20, None, None, None).unwrap();
    assert_eq!(r1.lod_level, 1);
    assert!(r1.nodes.iter().all(|n| n.level <= 1));

    let r2 = db.query_viewport(bounds, 0.35, None, None, None).unwrap();
    assert_eq!(r2.lod_level, 2);
    assert!(r2.nodes.iter().any(|n| n.level == 2));
}

#[test]
fn query_viewport_at_zoom_035_stays_under_15ms_for_50k_nodes() {
    let mut db = MapDb::open_in_memory().unwrap();
    {
        let tx = db.conn_mut().transaction().unwrap();
        let mut ins_node = tx
            .prepare(
                "INSERT INTO map_nodes(node_id, parent_id, level, domain_id, title, subtitle, light_state, excluded, origin, review_status, locked_fields, missing_json, missing_count, fact_count, lit_child_count, total_child_count, x, y, w, h, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, NULL, 'warm', 0, 'extracted', 'unreviewed', '[]', '[]', 0, 1, 0, 0, ?6, ?7, ?8, ?9, '2026-12-28T00:00:00Z')",
            )
            .unwrap();
        let mut ins_rtree = tx
            .prepare("INSERT INTO map_nodes_rtree(id, min_x, max_x, min_y, max_y) VALUES (?1, ?2, ?3, ?4, ?5)")
            .unwrap();
        for d in 0..20usize {
            let dom_id = format!("dom.d{d:02}");
            let ox = (d % 5) as f64 * 25_000.0;
            let oy = (d / 5) as f64 * 20_000.0;
            ins_node
                .execute(params![dom_id, Option::<String>::None, 0i64, dom_id, format!("域{d}"), ox, oy, 20_000.0, 16_000.0])
                .unwrap();
            for m in 0..10usize {
                let mod_id = format!("mod.d{d:02}.m{m:02}");
                let mx = (m % 5) as f64 * 3_800.0 + 40.0;
                let my = (m / 5) as f64 * 7_500.0 + 80.0;
                ins_node
                    .execute(params![mod_id, dom_id, 1i64, dom_id, format!("模块{m}"), mx, my, 3_600.0, 7_000.0])
                    .unwrap();
                for c in 0..250usize {
                    let idx = (d * 10 + m) * 250 + c;
                    let lx = mx + (c % 10) as f64 * 320.0 + 20.0;
                    let ly = my + (c / 10) as f64 * 160.0 + 20.0;
                    ins_node
                        .execute(params![format!("cap.{idx:05}"), mod_id, 2i64, dom_id, format!("功能{idx}"), lx, ly, 264.0, 116.0])
                        .unwrap();
                    let rowid = tx.last_insert_rowid();
                    ins_rtree
                        .execute(params![rowid, ox + lx, ox + lx + 264.0, oy + ly, oy + ly + 116.0])
                        .unwrap();
                }
            }
        }
        drop(ins_node);
        drop(ins_rtree);
        tx.commit().unwrap();
    }

    let t0 = Instant::now();
    let res = db
        .query_viewport(
            ViewportBounds { min_x: 0.0, min_y: 0.0, max_x: 2400.0, max_y: 1600.0 },
            0.35,
            None,
            None,
            Some(1500),
        )
        .unwrap();
    let elapsed_ms = t0.elapsed().as_millis();
    assert_eq!(res.lod_level, 2);
    assert!(res.nodes.iter().any(|n| n.level == 2));
    assert!(elapsed_ms < 15, "zoom=0.35 50k viewport query took {elapsed_ms}ms (limit < 15ms)");
}

#[test]
fn list_problems_splits_config_missing_and_unreviewed_only_with_cursor_pagination() {
    let mut db = seed_small_hierarchy_db();
    // Replace seeded order.refund and add 5 L2 nodes: 3 config_missing, 2 unreviewed_only
    db.conn().execute("DELETE FROM map_nodes WHERE level = 2", []).unwrap();
    for i in 1..=3 {
        db.upsert_node(&UpsertMapNode {
            node_id: format!("order.cfg_{i}"),
            parent_id: Some("mod.orders.refund".into()),
            level: 2,
            domain_id: "dom.orders".into(),
            title: format!("缺配置节点{i}"),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![
                MissingCheckItem { code: CODE_MISSING_PERMISSIONS.into(), message: "缺权限".into(), field_path: Some("required_permissions".into()) },
                MissingCheckItem { code: CODE_UNREVIEWED_CHANGES.into(), message: "待确认".into(), field_path: Some("review_status".into()) },
            ],
            fact_count: 1,
            x: 60.0 * i as f64,
            y: 100.0,
            w: 264.0,
            h: 116.0,
            last_released_version: None,
        })
        .unwrap();
    }
    for i in 1..=2 {
        db.upsert_node(&UpsertMapNode {
            node_id: format!("order.rev_{i}"),
            parent_id: Some("mod.orders.refund".into()),
            level: 2,
            domain_id: "dom.orders".into(),
            title: format!("待确认节点{i}"),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![MissingCheckItem {
                code: CODE_UNREVIEWED_CHANGES.into(),
                message: "待确认".into(),
                field_path: Some("review_status".into()),
            }],
            fact_count: 1,
            x: 300.0 + 60.0 * i as f64,
            y: 100.0,
            w: 264.0,
            h: 116.0,
            last_released_version: None,
        })
        .unwrap();
    }
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s1','openapi','api','a.yaml','d','ready',12,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    for f in 0..12 {
        db.conn()
            .execute(
                "INSERT INTO source_facts(fact_id,source_id,fact_type,title,digest,payload_json,mapped_count,ignored) VALUES (?1,'s1','endpoint','GET /x','d','{}',0,0)",
                params![format!("f{f}")],
            )
            .unwrap();
    }
    db.conn()
        .execute(
            "INSERT INTO change_proposals(proposal_id,source_id,domain_id,kind,target_type,target_id,summary,proposed_json,status,created_at) VALUES ('p1','s1','dom.orders','added','map_node','order.cfg_1','新增','{}','pending','2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();

    let page1 = db
        .list_problems_page("config_missing", None, None, None, 2)
        .unwrap();
    assert_eq!(page1.totals.config_missing_nodes, 3);
    assert_eq!(page1.totals.unreviewed_only_nodes, 2);
    assert_eq!(page1.totals.pending_proposals, 1);
    assert_eq!(page1.totals.unmapped_facts, 12);
    assert_eq!(page1.items.len(), 2);
    assert_eq!(page1.items[0].breadcrumb, vec!["订单域".to_string(), "售后模块".to_string()]);
    assert_eq!(page1.items[0].issues.len(), 2);
    assert!(page1.next_cursor.is_some());

    let page2 = db
        .list_problems_page("config_missing", None, None, page1.next_cursor.as_deref(), 2)
        .unwrap();
    assert_eq!(page2.items.len(), 1);
    assert!(page2.next_cursor.is_none());

    let rev_page = db
        .list_problems_page("unreviewed_only", None, None, None, 10)
        .unwrap();
    assert_eq!(rev_page.items.len(), 2);

    let batch = db
        .batch_mark_reviewed(&["order.rev_1".into(), "order.rev_2".into()])
        .unwrap();
    assert_eq!(batch.updated_count, 2);
    let rev_after = db
        .list_problems_page("unreviewed_only", None, None, None, 10)
        .unwrap();
    assert_eq!(rev_after.totals.unreviewed_only_nodes, 0);
}

#[test]
fn lazy_backfill_evaluates_legacy_unreviewed_empty_missing_nodes_without_touching_reviewed() {
    let mut db = seed_small_hierarchy_db();
    // Seeded order.refund is warm + unreviewed + missing=[] (legacy recognition projection)
    db.upsert_node(&UpsertMapNode {
        node_id: "order.ok".into(),
        parent_id: Some("mod.orders.refund".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "已确认节点".into(),
        subtitle: None,
        light_state: "lit".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "reviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 400.0,
        y: 100.0,
        w: 264.0,
        h: 116.0,
        last_released_version: None,
    })
    .unwrap();

    let page = db.list_problems_page("config_missing", None, None, None, 50).unwrap();
    assert_eq!(page.totals.config_missing_nodes, 1);
    assert_eq!(page.items[0].node_id, "order.refund");

    let ok_state: String = db
        .conn()
        .query_row("SELECT light_state FROM map_nodes WHERE node_id = 'order.ok'", [], |r| r.get(0))
        .unwrap();
    assert_eq!(ok_state, "lit");
}

#[test]
fn list_problems_50k_worst_case_under_20ms() {
    let mut db = MapDb::open_in_memory().unwrap();
    let missing_json = serde_json::to_string(&vec![
        MissingCheckItem { code: CODE_MISSING_PERMISSIONS.into(), message: "缺权限".into(), field_path: None },
        MissingCheckItem { code: CODE_UNREVIEWED_CHANGES.into(), message: "待确认".into(), field_path: None },
    ])
    .unwrap();
    {
        let tx = db.conn_mut().transaction().unwrap();
        let mut ins = tx
            .prepare(
                "INSERT INTO map_nodes(node_id, parent_id, level, domain_id, title, light_state, excluded, origin, review_status, locked_fields, missing_json, missing_count, fact_count, lit_child_count, total_child_count, x, y, w, h, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, 'warm', 0, 'extracted', 'unreviewed', '[]', ?6, ?7, 1, 0, 0, 0, 0, 264, 116, '2026-12-28T00:00:00Z')",
            )
            .unwrap();
        for d in 0..20usize {
            let dom_id = format!("dom.d{d:02}");
            ins.execute(params![dom_id, Option::<String>::None, 0i64, dom_id, format!("域{d}"), "[]", 0i64]).unwrap();
            for m in 0..10usize {
                let mod_id = format!("mod.d{d:02}.m{m:02}");
                ins.execute(params![mod_id, dom_id, 1i64, dom_id, format!("模块{m}"), "[]", 0i64]).unwrap();
                for c in 0..250usize {
                    let idx = (d * 10 + m) * 250 + c;
                    ins.execute(params![format!("cap.{idx:05}"), mod_id, 2i64, dom_id, format!("功能{idx}"), missing_json, 2i64]).unwrap();
                }
            }
        }
        drop(ins);
        tx.commit().unwrap();
    }

    let t0 = Instant::now();
    let res = db.list_problems_page("config_missing", None, None, None, 200).unwrap();
    let elapsed_ms = t0.elapsed().as_millis();
    assert_eq!(res.items.len(), 200);
    assert!(res.next_cursor.is_some());
    assert_eq!(res.totals.config_missing_nodes, 50_000);
    assert!(elapsed_ms < 20, "50k worst-case list_problems took {elapsed_ms}ms (limit < 20ms)");
}

#[test]
fn list_children_loads_l0_l1_l2_lazily_with_accurate_problem_counts() {
    let db = seed_small_hierarchy_db();
    db.conn()
        .execute(
            "UPDATE map_nodes SET missing_json = '[{\"code\":\"MISSING_PERMISSIONS\",\"message\":\"x\"}]', missing_count = 1 WHERE node_id = 'order.refund'",
            [],
        )
        .unwrap();

    let l0 = db.list_children(None, None).unwrap();
    assert_eq!(l0.items.len(), 1);
    assert_eq!(l0.items[0].node_id, "dom.orders");
    assert_eq!(l0.items[0].problem_count, 1);
    assert_eq!(l0.items[0].child_count, 1);

    let l1 = db.list_children(Some("dom.orders"), None).unwrap();
    assert_eq!(l1.items.len(), 1);
    assert_eq!(l1.items[0].node_id, "mod.orders.refund");
    assert_eq!(l1.items[0].problem_count, 1);
    assert_eq!(l1.items[0].child_count, 1);

    let l2 = db.list_children(Some("mod.orders.refund"), None).unwrap();
    assert_eq!(l2.items.len(), 1);
    assert_eq!(l2.items[0].node_id, "order.refund");
    assert_eq!(l2.items[0].problem_count, 1);
    assert_eq!(l2.items[0].child_count, 0);
}

#[test]
fn list_children_50k_root_under_5ms_and_module_under_10ms() {
    let mut db = MapDb::open_in_memory().unwrap();
    {
        let tx = db.conn_mut().transaction().unwrap();
        let mut ins = tx
            .prepare(
                "INSERT INTO map_nodes(node_id, parent_id, level, domain_id, title, light_state, excluded, origin, review_status, locked_fields, missing_json, missing_count, fact_count, lit_child_count, total_child_count, x, y, w, h, updated_at)
                 VALUES (?1, ?2, ?3, ?4, ?5, 'warm', 0, 'extracted', 'unreviewed', '[]', ?6, ?7, 1, 0, 0, 0, 0, 264, 116, '2026-12-28T00:00:00Z')",
            )
            .unwrap();
        for d in 0..20usize {
            let dom_id = format!("dom.d{d:02}");
            ins.execute(params![dom_id, Option::<String>::None, 0i64, dom_id, format!("域{d:02}"), "[]", 0i64]).unwrap();
            for m in 0..10usize {
                let mod_id = format!("mod.d{d:02}.m{m:02}");
                ins.execute(params![mod_id, dom_id, 1i64, dom_id, format!("模块{m:02}"), "[]", 0i64]).unwrap();
                for c in 0..250usize {
                    let idx = (d * 10 + m) * 250 + c;
                    let mc = if c % 10 == 0 { 1i64 } else { 0i64 };
                    let mj = if mc > 0 { "[{\"code\":\"MISSING_PERMISSIONS\",\"message\":\"x\"}]" } else { "[]" };
                    ins.execute(params![format!("cap.{idx:05}"), mod_id, 2i64, dom_id, format!("功能{idx:05}"), mj, mc]).unwrap();
                }
            }
        }
        drop(ins);
        tx.commit().unwrap();
    }

    let t_root = Instant::now();
    let roots = db.list_children(None, None).unwrap();
    let root_ms = t_root.elapsed().as_millis();
    assert_eq!(roots.items.len(), 20);
    assert_eq!(roots.items[0].problem_count, 250);
    assert!(root_ms < 5, "list_children(None) took {root_ms}ms (limit < 5ms)");

    let t_mod = Instant::now();
    let mods = db.list_children(Some("dom.d00"), None).unwrap();
    let mod_ms = t_mod.elapsed().as_millis();
    assert_eq!(mods.items.len(), 10);
    assert_eq!(mods.items[0].problem_count, 25);
    assert!(mod_ms < 10, "list_children(dom.d00) took {mod_ms}ms (limit < 10ms)");

    let t_caps = Instant::now();
    let caps = db.list_children(Some("mod.d00.m00"), None).unwrap();
    let caps_ms = t_caps.elapsed().as_millis();
    assert_eq!(caps.items.len(), 250);
    assert!(caps_ms < 10, "list_children(mod.d00.m00) took {caps_ms}ms (limit < 10ms)");
}

#[test]
fn critical_3_single_missing_permission_on_unreviewed_node_stays_in_config_missing() {
    let mut db = seed_small_hierarchy_db();
    db.conn().execute("DELETE FROM map_nodes WHERE level = 2", []).unwrap();
    // Node has missing_count=1 and review_status='unreviewed', but its ONLY item is MISSING_PERMISSIONS (NOT UNREVIEWED_CHANGES)
    db.upsert_node(&UpsertMapNode {
        node_id: "order.only_perm".into(),
        parent_id: Some("mod.orders.refund".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "仅缺权限未审".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![MissingCheckItem {
            code: CODE_MISSING_PERMISSIONS.into(),
            message: "缺权限".into(),
            field_path: Some("required_permissions".into()),
        }],
        fact_count: 1,
        x: 60.0,
        y: 100.0,
        w: 264.0,
        h: 116.0,
        last_released_version: None,
    })
    .unwrap();

    let cfg = db.list_problems_page("config_missing", None, None, None, 20).unwrap();
    let rev = db.list_problems_page("unreviewed_only", None, None, None, 20).unwrap();
    assert_eq!(cfg.totals.config_missing_nodes, 1);
    assert_eq!(cfg.totals.unreviewed_only_nodes, 0);
    assert_eq!(cfg.items.len(), 1);
    assert_eq!(rev.items.len(), 0);
}

#[test]
fn critical_1_and_2_permission_key_update_syncs_missing_json_and_backfill_respects_bsg_perm() {
    let dir = temp_dir("perm-sync");
    let mut db = MapDb::open_for_pack(&dir).unwrap();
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
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 0.0,
        y: 0.0,
        w: 1000.0,
        h: 600.0,
        last_released_version: None,
    })
    .unwrap();
    db.upsert_node(&UpsertMapNode {
        node_id: "order.refund".into(),
        parent_id: Some("dom.orders".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "退款".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![
            MissingCheckItem { code: CODE_MISSING_PERMISSIONS.into(), message: "缺权限".into(), field_path: None },
            MissingCheckItem { code: CODE_UNREVIEWED_CHANGES.into(), message: "待确认".into(), field_path: None },
        ],
        fact_count: 1,
        x: 80.0,
        y: 80.0,
        w: 264.0,
        h: 116.0,
        last_released_version: None,
    })
    .unwrap();
    // Legacy node with existing bsg_nodes.permission_key and empty missing_json
    db.upsert_node(&UpsertMapNode {
        node_id: "order.has_perm_legacy".into(),
        parent_id: Some("dom.orders".into()),
        level: 2,
        domain_id: "dom.orders".into(),
        title: "已有权限旧节点".into(),
        subtitle: None,
        light_state: "warm".into(),
        excluded: false,
        origin: "extracted".into(),
        review_status: "unreviewed".into(),
        locked_fields: vec![],
        missing: vec![],
        fact_count: 1,
        x: 380.0,
        y: 80.0,
        w: 264.0,
        h: 116.0,
        last_released_version: None,
    })
    .unwrap();
    db.conn()
        .execute(
            "INSERT INTO sources(source_id,kind,name,locator,digest,status,fact_count,last_synced_at) VALUES ('s1','code_repo','repo','/tmp/r','d','ready',1,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO bsg_nodes(key,kind,title,title_source,parent_key,source_id,permission_key,evidence_json,confidence,updated_at) VALUES ('feat:/refund','feature','退款','route_title',NULL,'s1',NULL,'{\"mapNodeId\":\"order.refund\"}',0.9,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();
    db.conn()
        .execute(
            "INSERT INTO bsg_nodes(key,kind,title,title_source,parent_key,source_id,permission_key,evidence_json,confidence,updated_at) VALUES ('feat:/legacy','feature','已有权限旧节点','route_title',NULL,'s1','order:view','{\"mapNodeId\":\"order.has_perm_legacy\"}',0.9,'2026-12-28T00:00:00Z')",
            [],
        )
        .unwrap();

    // Critical #2: backfill should only assign UNREVIEWED_CHANGES to order.has_perm_legacy (not MISSING_PERMISSIONS)
    let page_before = db.list_problems_page("unreviewed_only", None, None, None, 20).unwrap();
    assert!(page_before.items.iter().any(|i| i.node_id == "order.has_perm_legacy"));
    drop(db);

    // Critical #1: updating permission_key on order.refund removes MISSING_PERMISSIONS from map_nodes
    crate::recognition::feature_detail::update_feature_permission_key_core(
        &dir,
        "order.refund",
        "order:refund",
    )
    .unwrap();

    let mut db2 = MapDb::open_for_pack(&dir).unwrap();
    let cfg_after = db2.list_problems_page("config_missing", None, None, None, 20).unwrap();
    assert_eq!(cfg_after.totals.config_missing_nodes, 0);
    let rev_after = db2.list_problems_page("unreviewed_only", None, None, None, 20).unwrap();
    assert_eq!(rev_after.totals.unreviewed_only_nodes, 2);

    let _ = fs::remove_dir_all(&dir);
}
