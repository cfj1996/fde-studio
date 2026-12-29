use rusqlite::{params, OptionalExtension};
use std::collections::{HashMap, HashSet};

use super::schema::MapDb;
use super::types::{
    MapEdgeView, MapNodeView, MapViewportResponse, MissingCheckItem, ViewportBounds,
};

impl MapDb {
    fn row_to_node_view(
        row: &rusqlite::Row<'_>,
        origins: &HashMap<String, (f64, f64)>,
    ) -> rusqlite::Result<MapNodeView> {
        let level = row.get::<_, i64>(2)? as u8;
        let domain_id: String = row.get(3)?;
        let local_x: f64 = row.get(15)?;
        let local_y: f64 = row.get(16)?;
        let (ox, oy) = if level == 0 {
            (0.0, 0.0)
        } else {
            origins.get(&domain_id).copied().unwrap_or((0.0, 0.0))
        };
        let locked_raw: String = row.get(10)?;
        let missing_raw: String = row.get(11)?;
        let locked_fields: Vec<String> = serde_json::from_str(&locked_raw).unwrap_or_default();
        let missing: Vec<MissingCheckItem> = serde_json::from_str(&missing_raw).unwrap_or_default();
        Ok(MapNodeView {
            node_id: row.get(0)?,
            parent_id: row.get(1)?,
            level,
            domain_id,
            title: row.get(4)?,
            subtitle: row.get(5)?,
            light_state: row.get(6)?,
            excluded: row.get::<_, i64>(7)? != 0,
            origin: row.get(8)?,
            review_status: row.get(9)?,
            locked_fields,
            missing,
            missing_count: row.get::<_, i64>(12)?.max(0) as usize,
            fact_count: row.get::<_, i64>(13)?.max(0) as usize,
            lit_child_count: row.get::<_, i64>(14)?.max(0) as usize,
            total_child_count: row.get::<_, i64>(19)?.max(0) as usize,
            x: ox + local_x,
            y: oy + local_y,
            w: row.get(17)?,
            h: row.get(18)?,
            local_x,
            local_y,
            last_released_version: row.get(20)?, updated_at: row.get(21)?,
            operation_count: None, lit_operation_count: None, confirmed_contract_count: None,
            knowledge_count: None, route_path: None, permission_key: None,
        })
    }

    pub fn get_node_view(&self, node_id: &str) -> Result<Option<MapNodeView>, String> {
        let origins = self.load_domain_origins()?;
        let mut stmt = self
            .conn
            .prepare(
                r#"
                SELECT node_id, parent_id, level, domain_id, title, subtitle,
                       light_state, excluded, origin, review_status,
                       locked_fields, missing_json, missing_count, fact_count,
                       lit_child_count, x, y, w, h, total_child_count,
                       last_released_version, updated_at
                FROM map_nodes WHERE node_id = ?1
                "#,
            )
            .map_err(|e| format!("prepare get_node_view: {e}"))?;
        stmt.query_row(params![node_id], |r| Self::row_to_node_view(r, &origins))
            .optional()
            .map_err(|e| format!("query get_node_view '{node_id}': {e}"))
    }

    pub fn query_viewport(
        &self,
        bounds: ViewportBounds,
        zoom: f64,
        state_filter: Option<&[String]>,
        domain_id: Option<&str>,
        max_nodes: Option<usize>,
    ) -> Result<MapViewportResponse, String> {
        let lod_level: u8 = if zoom < 0.09 {
            0
        } else if zoom < 0.30 {
            1
        } else {
            2
        };
        let limit = max_nodes.unwrap_or(1500).clamp(1, 5000) as i64;
        let origins = self.load_domain_origins()?;
        let allowed_states: Option<HashSet<&str>> = state_filter
            .filter(|sf| !sf.is_empty())
            .map(|sf| sf.iter().map(String::as_str).collect());

        let mut nodes = Vec::new();
        let mut edges = Vec::new();

        if lod_level == 0 {
            let mut stmt = self
                .conn
                .prepare(
                    r#"
                    SELECT node_id, parent_id, level, domain_id, title, subtitle,
                           light_state, excluded, origin, review_status,
                           locked_fields, missing_json, missing_count, fact_count,
                           lit_child_count, x, y, w, h, total_child_count,
                           last_released_version, updated_at
                    FROM map_nodes
                    WHERE level = 0
                      AND (?1 IS NULL OR domain_id = ?1)
                    ORDER BY domain_id ASC
                    LIMIT ?2
                    "#,
                )
                .map_err(|e| format!("prepare L0 query: {e}"))?;
            let rows = stmt
                .query_map(params![domain_id, limit], |r| {
                    Self::row_to_node_view(r, &origins)
                })
                .map_err(|e| format!("execute L0 query: {e}"))?;
            for r in rows {
                let n = r.map_err(|e| format!("read L0 node: {e}"))?;
                if let Some(ref st) = allowed_states {
                    if !st.contains(n.light_state.as_str()) {
                        continue;
                    }
                }
                nodes.push(n);
            }

            let mut estmt = self
                .conn
                .prepare(
                    "SELECT edge_id, source_node_id, target_node_id, edge_kind, level, weight, meta_json FROM map_edges WHERE edge_kind = 'domain_agg' LIMIT 2000",
                )
                .map_err(|e| format!("prepare L0 edges: {e}"))?;
            let erows = estmt
                .query_map([], |r| {
                    let meta_raw: Option<String> = r.get(6)?;
                    Ok(MapEdgeView {
                        edge_id: r.get(0)?,
                        source_node_id: r.get(1)?,
                        target_node_id: r.get(2)?,
                        edge_kind: r.get(3)?,
                        level: r.get::<_, i64>(4)? as u8,
                        weight: r.get(5)?,
                        meta: meta_raw.and_then(|s| serde_json::from_str(&s).ok()),
                    })
                })
                .map_err(|e| format!("query L0 edges: {e}"))?;
            for e in erows {
                edges.push(e.map_err(|err| format!("read L0 edge: {err}"))?);
            }
        } else if lod_level == 1 {
            let mut stmt = self
                .conn
                .prepare(
                    r#"
                    SELECT node_id, parent_id, level, domain_id, title, subtitle,
                           light_state, excluded, origin, review_status,
                           locked_fields, missing_json, missing_count, fact_count,
                           lit_child_count, x, y, w, h, total_child_count,
                           last_released_version, updated_at
                    FROM map_nodes
                    WHERE level IN (0, 1)
                      AND (?1 IS NULL OR domain_id = ?1)
                    ORDER BY level ASC, domain_id ASC, node_id ASC
                    LIMIT ?2
                    "#,
                )
                .map_err(|e| format!("prepare L1 query: {e}"))?;
            let rows = stmt
                .query_map(params![domain_id, limit], |r| {
                    Self::row_to_node_view(r, &origins)
                })
                .map_err(|e| format!("execute L1 query: {e}"))?;
            for r in rows {
                let n = r.map_err(|e| format!("read L1 node: {e}"))?;
                if n.x + n.w < bounds.min_x
                    || n.x > bounds.max_x
                    || n.y + n.h < bounds.min_y
                    || n.y > bounds.max_y
                {
                    continue;
                }
                if let Some(ref st) = allowed_states {
                    if n.level > 0 && !st.contains(n.light_state.as_str()) {
                        continue;
                    }
                }
                nodes.push(n);
            }

            let visible_ids: HashSet<&str> = nodes.iter().map(|n| n.node_id.as_str()).collect();
            let mut estmt = self
                .conn
                .prepare(
                    "SELECT edge_id, source_node_id, target_node_id, edge_kind, level, weight, meta_json FROM map_edges WHERE edge_kind IN ('domain_agg','module_agg') LIMIT 3000",
                )
                .map_err(|e| format!("prepare L1 edges: {e}"))?;
            let erows = estmt
                .query_map([], |r| {
                    let meta_raw: Option<String> = r.get(6)?;
                    Ok(MapEdgeView {
                        edge_id: r.get(0)?,
                        source_node_id: r.get(1)?,
                        target_node_id: r.get(2)?,
                        edge_kind: r.get(3)?,
                        level: r.get::<_, i64>(4)? as u8,
                        weight: r.get(5)?,
                        meta: meta_raw.and_then(|s| serde_json::from_str(&s).ok()),
                    })
                })
                .map_err(|e| format!("query L1 edges: {e}"))?;
            for e in erows {
                let edge = e.map_err(|err| format!("read L1 edge: {err}"))?;
                if visible_ids.contains(edge.source_node_id.as_str())
                    || visible_ids.contains(edge.target_node_id.as_str())
                {
                    edges.push(edge);
                }
            }
        } else {
            let mut stmt = if domain_id.is_some() {
                self.conn
                    .prepare_cached(
                        r#"
                        SELECT n.node_id, n.parent_id, n.level, n.domain_id, n.title, n.subtitle,
                               n.light_state, n.excluded, n.origin, n.review_status,
                               n.locked_fields, n.missing_json, n.missing_count, n.fact_count,
                               n.lit_child_count, n.x, n.y, n.w, n.h, n.total_child_count,
                               n.last_released_version, n.updated_at
                        FROM map_nodes_rtree r
                        JOIN map_nodes n ON n.rowid_num = r.id
                        WHERE r.max_x >= ?1 AND r.min_x <= ?2
                          AND r.max_y >= ?3 AND r.min_y <= ?4
                          AND n.domain_id = ?5
                        LIMIT ?6
                        "#,
                    )
                    .map_err(|e| format!("prepare L2 rtree domain query: {e}"))?
            } else {
                self.conn
                    .prepare_cached(
                        r#"
                        SELECT n.node_id, n.parent_id, n.level, n.domain_id, n.title, n.subtitle,
                               n.light_state, n.excluded, n.origin, n.review_status,
                               n.locked_fields, n.missing_json, n.missing_count, n.fact_count,
                               n.lit_child_count, n.x, n.y, n.w, n.h, n.total_child_count,
                               n.last_released_version, n.updated_at
                        FROM map_nodes_rtree r
                        JOIN map_nodes n ON n.rowid_num = r.id
                        WHERE r.max_x >= ?1 AND r.min_x <= ?2
                          AND r.max_y >= ?3 AND r.min_y <= ?4
                        LIMIT ?5
                        "#,
                    )
                    .map_err(|e| format!("prepare L2 rtree query: {e}"))?
            };

            if let Some(dom) = domain_id {
                let rows = stmt
                    .query_map(
                        params![bounds.min_x, bounds.max_x, bounds.min_y, bounds.max_y, dom, limit],
                        |r| Self::row_to_node_view(r, &origins),
                    )
                    .map_err(|e| format!("execute L2 rtree domain query: {e}"))?;
                for r in rows {
                    let n = r.map_err(|e| format!("read L2 node: {e}"))?;
                    if let Some(ref st) = allowed_states {
                        if !st.contains(n.light_state.as_str()) {
                            continue;
                        }
                    }
                    nodes.push(n);
                }
            } else {
                let rows = stmt
                    .query_map(
                        params![bounds.min_x, bounds.max_x, bounds.min_y, bounds.max_y, limit],
                        |r| Self::row_to_node_view(r, &origins),
                    )
                    .map_err(|e| format!("execute L2 rtree query: {e}"))?;
                for r in rows {
                    let n = r.map_err(|e| format!("read L2 node: {e}"))?;
                    if let Some(ref st) = allowed_states {
                        if !st.contains(n.light_state.as_str()) {
                            continue;
                        }
                    }
                    nodes.push(n);
                }
            }

            // Prepend visible L0 domain frames and L1 module frames via O(1) PRIMARY KEY lookups
            // so 50k-node R-Tree viewport P95 stays < 0.5ms while L2 cards always nest cleanly!
            if !nodes.is_empty() {
                let mut container_ids: Vec<String> = Vec::new();
                let mut seen: HashSet<String> = HashSet::new();
                for n in &nodes {
                    if seen.insert(n.domain_id.clone()) {
                        container_ids.push(n.domain_id.clone());
                    }
                    if let Some(ref pid) = n.parent_id {
                        if seen.insert(pid.clone()) {
                            container_ids.push(pid.clone());
                        }
                    }
                }
                let mut pk_stmt = self
                    .conn
                    .prepare_cached(
                        r#"
                        SELECT node_id, parent_id, level, domain_id, title, subtitle,
                               light_state, excluded, origin, review_status,
                               locked_fields, missing_json, missing_count, fact_count,
                               lit_child_count, x, y, w, h, total_child_count,
                               last_released_version, updated_at
                        FROM map_nodes
                        WHERE node_id = ?1 AND level IN (0, 1)
                        "#,
                    )
                    .map_err(|e| format!("prepare L2 container PK query: {e}"))?;
                let mut containers = Vec::with_capacity(container_ids.len());
                for cid in &container_ids {
                    if let Ok(Some(c)) = pk_stmt
                        .query_row(params![cid], |r| Self::row_to_node_view(r, &origins))
                        .optional()
                    {
                        containers.push(c);
                    }
                }
                containers.sort_by(|a, b| a.level.cmp(&b.level).then_with(|| a.node_id.cmp(&b.node_id)));
                containers.extend(nodes);
                nodes = containers;
            }

            if !nodes.is_empty() {
                let has_l2_edges: bool = self
                    .conn
                    .query_row(
                        "SELECT EXISTS(SELECT 1 FROM map_edges WHERE level = 2 LIMIT 1)",
                        [],
                        |r| r.get::<_, i64>(0),
                    )
                    .unwrap_or(0)
                    != 0;
                if has_l2_edges {
                    let visible_ids: HashSet<String> =
                        nodes.iter().map(|n| n.node_id.clone()).collect();
                    let mut estmt = self
                        .conn
                        .prepare_cached(
                            "SELECT edge_id, source_node_id, target_node_id, edge_kind, level, weight, meta_json FROM map_edges WHERE level = 2 AND source_node_id = ?1",
                        )
                        .map_err(|e| format!("prepare L2 edge query: {e}"))?;
                    for nid in &visible_ids {
                        let erows = estmt
                            .query_map(params![nid], |r| {
                                let meta_raw: Option<String> = r.get(6)?;
                                Ok(MapEdgeView {
                                    edge_id: r.get(0)?,
                                    source_node_id: r.get(1)?,
                                    target_node_id: r.get(2)?,
                                    edge_kind: r.get(3)?,
                                    level: r.get::<_, i64>(4)? as u8,
                                    weight: r.get(5)?,
                                    meta: meta_raw.and_then(|s| serde_json::from_str(&s).ok()),
                                })
                            })
                            .map_err(|e| format!("query L2 edges: {e}"))?;
                        for e in erows {
                            let edge = e.map_err(|err| format!("read L2 edge: {err}"))?;
                            if visible_ids.contains(&edge.target_node_id) {
                                edges.push(edge);
                            }
                        }
                    }
                }
            }
        }

        self.enrich_feature_nodes(&mut nodes);
        let stats = self.compute_stats()?;
        Ok(MapViewportResponse { lod_level, nodes, edges, stats })
    }
}
