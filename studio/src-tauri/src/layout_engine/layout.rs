use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::path::Path;
use std::time::Instant;

use crate::map_db::{now_rfc3339, MapDb};

const CAP_CARD_W: f64 = 264.0;
const CAP_CARD_H: f64 = 116.0;
const CAP_GAP_X: f64 = 28.0;
const CAP_GAP_Y: f64 = 24.0;
const CAP_COLS_PER_MOD: usize = 3;

const MOD_PAD_X: f64 = 24.0;
const MOD_HEADER_H: f64 = 58.0;
const MOD_PAD_BOTTOM: f64 = 24.0;
const MOD_GAP_X: f64 = 48.0;
const MOD_GAP_Y: f64 = 44.0;
const MOD_COLS_PER_DOM: usize = 3;

const DOM_PAD_X: f64 = 36.0;
const DOM_HEADER_H: f64 = 76.0;
const DOM_PAD_BOTTOM: f64 = 36.0;
const DOM_GAP_X: f64 = 100.0;
const DOM_GAP_Y: f64 = 100.0;
const DOM_COLS: usize = 4;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapLayoutResult {
    pub updated_nodes: usize,
    pub domain_ids: Vec<String>,
    pub elapsed_ms: f64,
}

#[derive(Debug, Clone)]
struct LayoutNode {
    node_id: String,
    parent_id: Option<String>,
    level: u8,
}

#[derive(Debug, Clone)]
struct ComputedRect {
    node_id: String,
    x: f64,
    y: f64,
    w: f64,
    h: f64,
}

/// Computes domain-local coordinates for all L1 modules and L2 capabilities inside a single domain.
/// Returns `(domain_width, domain_height, child_rects)`.
fn compute_single_domain_local_layout(
    domain_id: &str,
    l1_nodes: &[LayoutNode],
    l2_nodes: &[LayoutNode],
) -> (f64, f64, Vec<ComputedRect>) {
    let mut rects = Vec::with_capacity(l1_nodes.len() + l2_nodes.len());

    let mut l2_by_parent: HashMap<String, Vec<&LayoutNode>> = HashMap::new();
    let mut orphan_l2: Vec<&LayoutNode> = Vec::new();
    let l1_set: std::collections::HashSet<&str> =
        l1_nodes.iter().map(|n| n.node_id.as_str()).collect();

    for cap in l2_nodes {
        if let Some(ref pid) = cap.parent_id {
            if l1_set.contains(pid.as_str()) {
                l2_by_parent.entry(pid.clone()).or_default().push(cap);
                continue;
            }
        }
        orphan_l2.push(cap);
    }

    let mut sorted_l1: Vec<&LayoutNode> = l1_nodes.iter().collect();
    sorted_l1.sort_by(|a, b| a.node_id.cmp(&b.node_id));
    for list in l2_by_parent.values_mut() {
        list.sort_by(|a, b| a.node_id.cmp(&b.node_id));
    }
    orphan_l2.sort_by(|a, b| a.node_id.cmp(&b.node_id));

    struct ModBox<'a> {
        node: &'a LayoutNode,
        caps: Vec<&'a LayoutNode>,
        w: f64,
        h: f64,
    }
    let mut mod_boxes: Vec<ModBox<'_>> = Vec::with_capacity(sorted_l1.len());
    for m in sorted_l1 {
        let caps = l2_by_parent.remove(&m.node_id).unwrap_or_default();
        let count = caps.len().max(1);
        let cols = count.min(CAP_COLS_PER_MOD);
        let rows = (count + CAP_COLS_PER_MOD - 1) / CAP_COLS_PER_MOD;
        let w = (MOD_PAD_X * 2.0)
            + (cols as f64) * CAP_CARD_W
            + ((cols.saturating_sub(1)) as f64) * CAP_GAP_X;
        let h = MOD_HEADER_H
            + (rows as f64) * CAP_CARD_H
            + ((rows.saturating_sub(1)) as f64) * CAP_GAP_Y
            + MOD_PAD_BOTTOM;
        mod_boxes.push(ModBox {
            node: m,
            caps,
            w,
            h,
        });
    }

    let mut cur_y = DOM_HEADER_H;
    let mut max_dom_w: f64 = 480.0;

    for row_chunk in mod_boxes.chunks(MOD_COLS_PER_DOM) {
        let mut cur_x = DOM_PAD_X;
        let mut row_max_h: f64 = 0.0;

        for mb in row_chunk {
            rects.push(ComputedRect {
                node_id: mb.node.node_id.clone(),
                x: cur_x,
                y: cur_y,
                w: mb.w,
                h: mb.h,
            });

            for (idx, cap) in mb.caps.iter().enumerate() {
                let col = idx % CAP_COLS_PER_MOD;
                let row = idx / CAP_COLS_PER_MOD;
                let cx = cur_x + MOD_PAD_X + (col as f64) * (CAP_CARD_W + CAP_GAP_X);
                let cy = cur_y + MOD_HEADER_H + (row as f64) * (CAP_CARD_H + CAP_GAP_Y);
                rects.push(ComputedRect {
                    node_id: cap.node_id.clone(),
                    x: cx,
                    y: cy,
                    w: CAP_CARD_W,
                    h: CAP_CARD_H,
                });
            }

            cur_x += mb.w + MOD_GAP_X;
            if mb.h > row_max_h {
                row_max_h = mb.h;
            }
        }
        let row_right = cur_x - MOD_GAP_X + DOM_PAD_X;
        if row_right > max_dom_w {
            max_dom_w = row_right;
        }
        cur_y += row_max_h + MOD_GAP_Y;
    }

    if !orphan_l2.is_empty() {
        let cols = orphan_l2.len().min(CAP_COLS_PER_MOD * 2);
        let rows = (orphan_l2.len() + cols - 1) / cols;
        for (idx, cap) in orphan_l2.iter().enumerate() {
            let col = idx % cols;
            let row = idx / cols;
            let cx = DOM_PAD_X + (col as f64) * (CAP_CARD_W + CAP_GAP_X);
            let cy = cur_y + (row as f64) * (CAP_CARD_H + CAP_GAP_Y);
            rects.push(ComputedRect {
                node_id: cap.node_id.clone(),
                x: cx,
                y: cy,
                w: CAP_CARD_W,
                h: CAP_CARD_H,
            });
        }
        let orphan_w = DOM_PAD_X * 2.0
            + (cols as f64) * CAP_CARD_W
            + ((cols.saturating_sub(1)) as f64) * CAP_GAP_X;
        if orphan_w > max_dom_w {
            max_dom_w = orphan_w;
        }
        cur_y += (rows as f64) * CAP_CARD_H
            + ((rows.saturating_sub(1)) as f64) * CAP_GAP_Y
            + MOD_GAP_Y;
    }

    let dom_h = (cur_y - MOD_GAP_Y + DOM_PAD_BOTTOM).max(320.0);
    let _ = domain_id;
    (max_dom_w, dom_h, rects)
}

/// Runs divide-and-conquer hierarchical layout:
/// - When `domain_id` is `Some(d)`: ONLY re-layouts L1/L2 inside domain `d` (domain-local relative coords)
///   and updates `d`'s bounding `(w, h)` and R-Tree entries — ZERO cross-domain cascade!
/// - When `domain_id` is `None`: re-layouts every domain internally, then packs L0 domain macro slots
///   on a non-overlapping grid and syncs R-Tree for all domains.
pub fn run_domain_layout_core(
    pack_dir: &Path,
    domain_id: Option<&str>,
) -> Result<MapLayoutResult, String> {
    let started = Instant::now();
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let now = now_rfc3339();

    let target_domains: Vec<String> = if let Some(d) = domain_id {
        vec![d.to_string()]
    } else {
        let mut stmt = db
            .conn()
            .prepare("SELECT DISTINCT domain_id FROM map_nodes WHERE level = 0 ORDER BY domain_id ASC")
            .map_err(|e| format!("list L0 domains: {e}"))?;
        let list: Vec<String> = stmt
            .query_map([], |r| r.get(0))
            .map_err(|e| format!("query L0 domains: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("collect L0 domains: {e}"))?;
        list
    };

    if target_domains.is_empty() {
        return Ok(MapLayoutResult {
            updated_nodes: 0,
            domain_ids: vec![],
            elapsed_ms: started.elapsed().as_secs_f64() * 1000.0,
        });
    }

    let mut domain_layouts: Vec<(String, f64, f64, Vec<ComputedRect>)> =
        Vec::with_capacity(target_domains.len());

    for dom in &target_domains {
        let mut stmt = db
            .conn()
            .prepare(
                "SELECT node_id, parent_id, level FROM map_nodes WHERE domain_id = ?1 AND level IN (1, 2) ORDER BY level ASC, node_id ASC",
            )
            .map_err(|e| format!("prepare domain children '{dom}': {e}"))?;
        let rows: Vec<LayoutNode> = stmt
            .query_map(params![dom], |r| {
                Ok(LayoutNode {
                    node_id: r.get(0)?,
                    parent_id: r.get(1)?,
                    level: r.get::<_, i64>(2)? as u8,
                })
            })
            .map_err(|e| format!("query domain children '{dom}': {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("collect domain children '{dom}': {e}"))?;

        let (l1, l2): (Vec<_>, Vec<_>) = rows.into_iter().partition(|n| n.level == 1);
        let (dw, dh, rects) = compute_single_domain_local_layout(dom, &l1, &l2);
        domain_layouts.push((dom.clone(), dw, dh, rects));
    }

    let mut updated_nodes = 0usize;
    let relayout_all_l0 = domain_id.is_none();

    {
        let tx = db
            .conn_mut()
            .transaction()
            .map_err(|e| format!("begin layout transaction: {e}"))?;

        if relayout_all_l0 {
            let mut cur_y = 0.0;
            for row_chunk in domain_layouts.chunks(DOM_COLS) {
                let mut cur_x = 0.0;
                let mut row_max_h: f64 = 0.0;
                for (dom, dw, dh, _) in row_chunk {
                    tx.execute(
                        "UPDATE map_nodes SET x = ?1, y = ?2, w = ?3, h = ?4, updated_at = ?5 WHERE level = 0 AND domain_id = ?6",
                        params![cur_x, cur_y, dw, dh, now, dom],
                    )
                    .map_err(|e| format!("update L0 slot '{dom}': {e}"))?;
                    updated_nodes += 1;
                    cur_x += dw + DOM_GAP_X;
                    if *dh > row_max_h {
                        row_max_h = *dh;
                    }
                }
                cur_y += row_max_h + DOM_GAP_Y;
            }
        } else {
            for (dom, dw, dh, _) in &domain_layouts {
                tx.execute(
                    "UPDATE map_nodes SET w = ?1, h = ?2, updated_at = ?3 WHERE level = 0 AND domain_id = ?4",
                    params![dw, dh, now, dom],
                )
                .map_err(|e| format!("update single L0 bounds '{dom}': {e}"))?;
                updated_nodes += 1;
            }
        }

        {
            let mut upd = tx
                .prepare(
                    "UPDATE map_nodes SET x = ?1, y = ?2, w = ?3, h = ?4, updated_at = ?5 WHERE node_id = ?6",
                )
                .map_err(|e| format!("prepare child layout update: {e}"))?;
            for (_, _, _, rects) in &domain_layouts {
                for r in rects {
                    upd.execute(params![r.x, r.y, r.w, r.h, now, r.node_id])
                        .map_err(|e| format!("update layout rect '{}': {e}", r.node_id))?;
                    updated_nodes += 1;
                }
            }
        }

        tx.commit().map_err(|e| format!("commit layout tx: {e}"))?;
    }

    for dom in &target_domains {
        db.sync_rtree_for_domain(dom)?;
    }

    Ok(MapLayoutResult {
        updated_nodes,
        domain_ids: target_domains,
        elapsed_ms: started.elapsed().as_secs_f64() * 1000.0,
    })
}

/// Tauri command: runs divide-and-conquer domain layout (`contracts/tauri-ipc.md §2`).
#[tauri::command]
pub async fn map_run_domain_layout(
    pack_dir: String,
    domain_id: Option<String>,
) -> Result<MapLayoutResult, String> {
    tauri::async_runtime::spawn_blocking(move || {
        run_domain_layout_core(Path::new(&pack_dir), domain_id.as_deref())
    })
    .await
    .map_err(|e| format!("map_run_domain_layout task join error: {e}"))?
}
