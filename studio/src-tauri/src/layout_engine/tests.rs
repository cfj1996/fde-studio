use super::*;
use crate::map_db::{MapDb, UpsertMapNode, ViewportBounds};
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

fn temp_dir(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!(
        "fde-layout-{name}-{}-{}",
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

fn seed_two_domains(dir: &Path) {
    let db = MapDb::open_for_pack(dir).unwrap();
    for (dom_idx, dom) in ["dom.orders", "dom.inventory"].iter().enumerate() {
        db.upsert_node(&UpsertMapNode {
            node_id: (*dom).into(),
            parent_id: None,
            level: 0,
            domain_id: (*dom).into(),
            title: format!("Domain {dom_idx}"),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 0.0,
            y: 0.0,
            w: 400.0,
            h: 300.0,
            last_released_version: None,
        })
        .unwrap();

        let mod_id = format!("mod.{dom}.core");
        db.upsert_node(&UpsertMapNode {
            node_id: mod_id.clone(),
            parent_id: Some((*dom).into()),
            level: 1,
            domain_id: (*dom).into(),
            title: "Core Module".into(),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 0.0,
            y: 0.0,
            w: 300.0,
            h: 200.0,
            last_released_version: None,
        })
        .unwrap();

        for i in 0..4 {
            db.upsert_node(&UpsertMapNode {
                node_id: format!("mall.{dom_idx}.cap_{i}"),
                parent_id: Some(mod_id.clone()),
                level: 2,
                domain_id: (*dom).into(),
                title: format!("Cap {i}"),
                subtitle: None,
                light_state: "warm".into(),
                excluded: false,
                origin: "extracted".into(),
                review_status: "unreviewed".into(),
                locked_fields: vec![],
                missing: vec![],
                fact_count: 0,
                x: 0.0,
                y: 0.0,
                w: 240.0,
                h: 104.0,
                last_released_version: None,
            })
            .unwrap();
        }
    }
}

#[test]
fn full_layout_packs_l0_slots_without_overlap_and_single_domain_has_zero_cascade() {
    let dir = temp_dir("cascade");
    seed_two_domains(&dir);

    let res_all = run_domain_layout_core(&dir, None).unwrap();
    assert_eq!(res_all.domain_ids.len(), 2);

    let db = MapDb::open_for_pack(&dir).unwrap();
    let d_inv_before = db.get_node_view("dom.inventory").unwrap().unwrap();
    let d_ord_before = db.get_node_view("dom.orders").unwrap().unwrap();
    let inv_cap_before = db.get_node_view("mall.1.cap_0").unwrap().unwrap();

    assert!(
        d_ord_before.x >= d_inv_before.x + d_inv_before.w
            || d_inv_before.x >= d_ord_before.x + d_ord_before.w,
        "L0 domain boxes must not overlap: inv=({}, w={}), ord=({}, w={})",
        d_inv_before.x,
        d_inv_before.w,
        d_ord_before.x,
        d_ord_before.w
    );

    for i in 4..9 {
        db.upsert_node(&UpsertMapNode {
            node_id: format!("mall.0.cap_{i}"),
            parent_id: Some("mod.dom.orders.core".into()),
            level: 2,
            domain_id: "dom.orders".into(),
            title: format!("Extra Cap {i}"),
            subtitle: None,
            light_state: "warm".into(),
            excluded: false,
            origin: "extracted".into(),
            review_status: "unreviewed".into(),
            locked_fields: vec![],
            missing: vec![],
            fact_count: 0,
            x: 0.0,
            y: 0.0,
            w: 240.0,
            h: 104.0,
            last_released_version: None,
        })
        .unwrap();
    }
    drop(db);

    let res_single = run_domain_layout_core(&dir, Some("dom.orders")).unwrap();
    assert_eq!(res_single.domain_ids, vec!["dom.orders".to_string()]);

    let db = MapDb::open_for_pack(&dir).unwrap();
    let d_inv_after = db.get_node_view("dom.inventory").unwrap().unwrap();
    let inv_cap_after = db.get_node_view("mall.1.cap_0").unwrap().unwrap();

    assert_eq!(d_inv_before.x, d_inv_after.x);
    assert_eq!(d_inv_before.y, d_inv_after.y);
    assert_eq!(inv_cap_before.x, inv_cap_after.x);
    assert_eq!(inv_cap_before.y, inv_cap_after.y);

    let lod0 = db
        .query_viewport(
            ViewportBounds {
                min_x: -1000.0,
                min_y: -1000.0,
                max_x: 10000.0,
                max_y: 10000.0,
            },
            0.08,
            None,
            None,
            None,
        )
        .unwrap();
    assert_eq!(lod0.lod_level, 0);
    assert_eq!(lod0.nodes.len(), 2);

    let lod1 = db
        .query_viewport(
            ViewportBounds {
                min_x: -1000.0,
                min_y: -1000.0,
                max_x: 10000.0,
                max_y: 10000.0,
            },
            0.20,
            None,
            None,
            None,
        )
        .unwrap();
    assert_eq!(lod1.lod_level, 1);
    assert!(lod1.nodes.iter().any(|n| n.level == 1));

    let lod2 = db
        .query_viewport(
            ViewportBounds {
                min_x: d_ord_before.x - 10.0,
                min_y: d_ord_before.y - 10.0,
                max_x: d_ord_before.x + 5000.0,
                max_y: d_ord_before.y + 5000.0,
            },
            0.80,
            None,
            Some("dom.orders"),
            None,
        )
        .unwrap();
    assert_eq!(lod2.lod_level, 2);
    assert_eq!(lod2.nodes.iter().filter(|n| n.level == 2).count(), 9);
    assert!(lod2.nodes.iter().any(|n| n.level == 0));
    assert!(lod2.nodes.iter().any(|n| n.level == 1));

    let _ = fs::remove_dir_all(&dir);
}
