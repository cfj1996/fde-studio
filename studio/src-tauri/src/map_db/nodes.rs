use rusqlite::{params, OptionalExtension};
use std::collections::HashMap;

use super::schema::MapDb;
use super::types::{
    now_rfc3339, DomainProgressSummary, InlineFactSnapshot, MapStatsSummary, UpsertMapNode,
};

impl MapDb {
    pub fn load_domain_origins(&self) -> Result<HashMap<String, (f64, f64)>, String> {
        let mut stmt = self
            .conn
            .prepare_cached("SELECT domain_id, x, y FROM map_nodes WHERE level = 0")
            .map_err(|e| format!("prepare domain origins: {e}"))?;
        let mut origins = HashMap::new();
        let rows = stmt
            .query_map([], |row| {
                Ok((
                    row.get::<_, String>(0)?,
                    row.get::<_, f64>(1)?,
                    row.get::<_, f64>(2)?,
                ))
            })
            .map_err(|e| format!("query domain origins: {e}"))?;
        for r in rows {
            let (dom, x, y) = r.map_err(|e| format!("read domain origin: {e}"))?;
            origins.insert(dom, (x, y));
        }
        Ok(origins)
    }

    pub fn upsert_node(&self, node: &UpsertMapNode) -> Result<i64, String> {
        let now = now_rfc3339();
        let locked_json = serde_json::to_string(&node.locked_fields)
            .map_err(|e| format!("serialize locked_fields: {e}"))?;
        let missing_json = serde_json::to_string(&node.missing)
            .map_err(|e| format!("serialize missing_json: {e}"))?;
        let missing_count = node.missing.len() as i64;

        self.conn
            .execute(
                r#"
                INSERT INTO map_nodes (
                    node_id, parent_id, level, domain_id, title, subtitle,
                    light_state, excluded, origin, review_status,
                    locked_fields, missing_json, missing_count, fact_count,
                    x, y, w, h, last_released_version, updated_at
                ) VALUES (
                    ?1, ?2, ?3, ?4, ?5, ?6,
                    ?7, ?8, ?9, ?10,
                    ?11, ?12, ?13, ?14,
                    ?15, ?16, ?17, ?18, ?19, ?20
                )
                ON CONFLICT(node_id) DO UPDATE SET
                    parent_id = excluded.parent_id,
                    level = excluded.level,
                    domain_id = excluded.domain_id,
                    title = excluded.title,
                    subtitle = excluded.subtitle,
                    light_state = excluded.light_state,
                    excluded = excluded.excluded,
                    origin = excluded.origin,
                    review_status = excluded.review_status,
                    locked_fields = excluded.locked_fields,
                    missing_json = excluded.missing_json,
                    missing_count = excluded.missing_count,
                    fact_count = excluded.fact_count,
                    x = excluded.x,
                    y = excluded.y,
                    w = excluded.w,
                    h = excluded.h,
                    last_released_version = COALESCE(excluded.last_released_version, map_nodes.last_released_version),
                    updated_at = excluded.updated_at
                "#,
                params![
                    node.node_id,
                    node.parent_id,
                    node.level as i64,
                    node.domain_id,
                    node.title,
                    node.subtitle,
                    node.light_state,
                    if node.excluded { 1i64 } else { 0i64 },
                    node.origin,
                    node.review_status,
                    locked_json,
                    missing_json,
                    missing_count,
                    node.fact_count as i64,
                    node.x,
                    node.y,
                    node.w,
                    node.h,
                    node.last_released_version,
                    now
                ],
            )
            .map_err(|e| format!("upsert map_node '{}': {e}", node.node_id))?;

        let rowid_num: i64 = self
            .conn
            .query_row(
                "SELECT rowid_num FROM map_nodes WHERE node_id = ?1",
                params![node.node_id],
                |r| r.get(0),
            )
            .map_err(|e| format!("fetch rowid_num for '{}': {e}", node.node_id))?;

        if node.level == 2 {
            let (ox, oy) = self
                .conn
                .query_row(
                    "SELECT x, y FROM map_nodes WHERE level = 0 AND domain_id = ?1 LIMIT 1",
                    params![node.domain_id],
                    |r| Ok((r.get::<_, f64>(0)?, r.get::<_, f64>(1)?)),
                )
                .optional()
                .map_err(|e| format!("lookup domain origin: {e}"))?
                .unwrap_or((0.0, 0.0));

            let min_x = ox + node.x;
            let max_x = min_x + node.w.max(1.0);
            let min_y = oy + node.y;
            let max_y = min_y + node.h.max(1.0);
            self.conn
                .execute(
                    "INSERT OR REPLACE INTO map_nodes_rtree(id, min_x, max_x, min_y, max_y) VALUES (?1, ?2, ?3, ?4, ?5)",
                    params![rowid_num, min_x, max_x, min_y, max_y],
                )
                .map_err(|e| format!("upsert rtree for '{}': {e}", node.node_id))?;
        } else {
            self.conn
                .execute("DELETE FROM map_nodes_rtree WHERE id = ?1", params![rowid_num])
                .map_err(|e| format!("cleanup rtree for L0/L1 '{}': {e}", node.node_id))?;
        }

        self.upsert_fts_entry(
            "map_node",
            &node.node_id,
            &node.domain_id,
            &node.title,
            node.subtitle.as_deref().unwrap_or(""),
        )?;

        Ok(rowid_num)
    }

    pub fn sync_rtree_for_domain(&self, domain_id: &str) -> Result<usize, String> {
        let (ox, oy) = self
            .conn
            .query_row(
                "SELECT x, y FROM map_nodes WHERE level = 0 AND domain_id = ?1 LIMIT 1",
                params![domain_id],
                |r| Ok((r.get::<_, f64>(0)?, r.get::<_, f64>(1)?)),
            )
            .optional()
            .map_err(|e| format!("lookup domain origin '{domain_id}': {e}"))?
            .unwrap_or((0.0, 0.0));

        let mut stmt = self
            .conn
            .prepare(
                "SELECT rowid_num, x, y, w, h FROM map_nodes WHERE domain_id = ?1 AND level = 2",
            )
            .map_err(|e| format!("prepare domain rtree sync: {e}"))?;
        let rows: Vec<(i64, f64, f64, f64, f64)> = stmt
            .query_map(params![domain_id], |r| {
                Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?))
            })
            .map_err(|e| format!("query domain L2 nodes: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("collect domain L2 nodes: {e}"))?;

        self.conn
            .execute_batch("SAVEPOINT sync_rtree_dom")
            .map_err(|e| format!("begin rtree savepoint: {e}"))?;
        let res = (|| -> Result<usize, String> {
            let mut ins = self
                .conn
                .prepare(
                    "INSERT OR REPLACE INTO map_nodes_rtree(id, min_x, max_x, min_y, max_y) VALUES (?1, ?2, ?3, ?4, ?5)",
                )
                .map_err(|e| format!("prepare rtree replace: {e}"))?;
            for (rowid, lx, ly, w, h) in &rows {
                let min_x = ox + lx;
                let min_y = oy + ly;
                ins.execute(params![rowid, min_x, min_x + w.max(1.0), min_y, min_y + h.max(1.0)])
                    .map_err(|e| format!("update rtree row {rowid}: {e}"))?;
            }
            Ok(rows.len())
        })();
        match res {
            Ok(count) => {
                self.conn
                    .execute_batch("RELEASE SAVEPOINT sync_rtree_dom")
                    .map_err(|e| format!("release rtree savepoint: {e}"))?;
                Ok(count)
            }
            Err(err) => {
                let _ = self
                    .conn
                    .execute_batch("ROLLBACK TO SAVEPOINT sync_rtree_dom; RELEASE SAVEPOINT sync_rtree_dom");
                Err(err)
            }
        }
    }

    pub fn upsert_fts_entry(
        &self,
        entity_type: &str,
        entity_id: &str,
        domain_id: &str,
        title: &str,
        body: &str,
    ) -> Result<(), String> {
        self.conn
            .execute(
                "DELETE FROM search_fts WHERE entity_type = ?1 AND entity_id = ?2",
                params![entity_type, entity_id],
            )
            .map_err(|e| format!("delete old fts entry: {e}"))?;
        self.conn
            .execute(
                "INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body) VALUES (?1, ?2, ?3, ?4, ?5)",
                params![entity_type, entity_id, domain_id, title, body],
            )
            .map_err(|e| format!("insert fts entry: {e}"))?;
        Ok(())
    }

    pub fn upsert_edge(
        &self,
        edge_id: &str,
        source_node_id: &str,
        target_node_id: &str,
        edge_kind: &str,
        level: u8,
        weight: f64,
        meta_json: Option<&str>,
    ) -> Result<(), String> {
        self.conn
            .execute(
                r#"
                INSERT INTO map_edges(edge_id, source_node_id, target_node_id, edge_kind, level, weight, meta_json)
                VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)
                ON CONFLICT(edge_id) DO UPDATE SET
                    source_node_id = excluded.source_node_id,
                    target_node_id = excluded.target_node_id,
                    edge_kind = excluded.edge_kind,
                    level = excluded.level,
                    weight = excluded.weight,
                    meta_json = excluded.meta_json
                "#,
                params![
                    edge_id,
                    source_node_id,
                    target_node_id,
                    edge_kind,
                    level as i64,
                    weight,
                    meta_json
                ],
            )
            .map_err(|e| format!("upsert edge '{edge_id}': {e}"))?;
        Ok(())
    }

    pub fn link_node_fact(&self, node_id: &str, fact_id: &str, role: &str) -> Result<(), String> {
        self.conn
            .execute(
                "INSERT OR IGNORE INTO node_fact_links(node_id, fact_id, role) VALUES (?1, ?2, ?3)",
                params![node_id, fact_id, role],
            )
            .map_err(|e| format!("link node '{node_id}' fact '{fact_id}': {e}"))?;
        self.conn
            .execute(
                "UPDATE source_facts SET mapped_count = (SELECT COUNT(*) FROM node_fact_links WHERE fact_id = ?1) WHERE fact_id = ?1",
                params![fact_id],
            )
            .map_err(|e| format!("update fact mapped_count '{fact_id}': {e}"))?;
        self.conn
            .execute(
                "UPDATE map_nodes SET fact_count = (SELECT COUNT(DISTINCT fact_id) FROM node_fact_links WHERE node_id = ?1) WHERE node_id = ?1",
                params![node_id],
            )
            .map_err(|e| format!("update node fact_count '{node_id}': {e}"))?;
        Ok(())
    }

    pub fn recompute_parent_aggregates(&self, domain_id: Option<&str>) -> Result<(), String> {
        if let Some(dom) = domain_id {
            self.conn
                .execute(
                    r#"
                    UPDATE map_nodes
                    SET lit_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.parent_id = map_nodes.node_id AND c.level = 2
                              AND c.excluded = 0 AND c.light_state IN ('lit','released')
                        ),
                        total_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.parent_id = map_nodes.node_id AND c.level = 2
                              AND c.excluded = 0
                        )
                    WHERE level = 1 AND domain_id = ?1
                    "#,
                    params![dom],
                )
                .map_err(|e| format!("recompute L1 aggregates for '{dom}': {e}"))?;

            self.conn
                .execute(
                    r#"
                    UPDATE map_nodes
                    SET lit_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.domain_id = map_nodes.domain_id AND c.level = 2
                              AND c.excluded = 0 AND c.light_state IN ('lit','released')
                        ),
                        total_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.domain_id = map_nodes.domain_id AND c.level = 2
                              AND c.excluded = 0
                        )
                    WHERE level = 0 AND domain_id = ?1
                    "#,
                    params![dom],
                )
                .map_err(|e| format!("recompute L0 aggregates for '{dom}': {e}"))?;
        } else {
            self.conn
                .execute_batch(
                    r#"
                    UPDATE map_nodes
                    SET lit_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.parent_id = map_nodes.node_id AND c.level = 2
                              AND c.excluded = 0 AND c.light_state IN ('lit','released')
                        ),
                        total_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.parent_id = map_nodes.node_id AND c.level = 2
                              AND c.excluded = 0
                        )
                    WHERE level = 1;

                    UPDATE map_nodes
                    SET lit_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.domain_id = map_nodes.domain_id AND c.level = 2
                              AND c.excluded = 0 AND c.light_state IN ('lit','released')
                        ),
                        total_child_count = (
                            SELECT COUNT(*) FROM map_nodes c
                            WHERE c.domain_id = map_nodes.domain_id AND c.level = 2
                              AND c.excluded = 0
                        )
                    WHERE level = 0;
                    "#,
                )
                .map_err(|e| format!("recompute all parent aggregates: {e}"))?;
        }
        Ok(())
    }

    pub fn compute_stats(&self) -> Result<MapStatsSummary, String> {
        let mut stats = MapStatsSummary::default();

        let l0_agg: (i64, i64, i64) = self
            .conn
            .prepare_cached(
                "SELECT COUNT(*), COALESCE(SUM(total_child_count), 0), COALESCE(SUM(lit_child_count), 0) FROM map_nodes WHERE level = 0",
            )
            .map_err(|e| format!("prepare L0 stats: {e}"))?
            .query_row([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?)))
            .map_err(|e| format!("query L0 stats: {e}"))?;

        if l0_agg.0 > 0 {
            stats.total_count = l0_agg.1.max(0) as usize;
            stats.lit_count = l0_agg.2.max(0) as usize;
            let released: i64 = self
                .conn
                .prepare_cached(
                    "SELECT COUNT(*) FROM map_nodes WHERE level = 2 AND excluded = 0 AND light_state = 'released'",
                )
                .ok()
                .and_then(|mut s| s.query_row([], |r| r.get(0)).ok())
                .unwrap_or(0);
            stats.released_count = released.max(0) as usize;
        } else {
            let mut stmt = self
                .conn
                .prepare(
                    "SELECT light_state, COUNT(*) FROM map_nodes WHERE level = 2 AND excluded = 0 GROUP BY light_state",
                )
                .map_err(|e| format!("prepare stats: {e}"))?;
            let rows = stmt
                .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?)))
                .map_err(|e| format!("query stats: {e}"))?;
            for r in rows {
                let (state, count) = r.map_err(|e| format!("read stats: {e}"))?;
                let c = count.max(0) as usize;
                stats.total_count += c;
                if state == "lit" || state == "released" {
                    stats.lit_count += c;
                }
                if state == "released" {
                    stats.released_count += c;
                }
            }
        }

        let pending: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM change_proposals WHERE status = 'pending'",
                [],
                |r| r.get(0),
            )
            .unwrap_or(0);
        stats.pending_proposals = pending.max(0) as usize;
        Ok(stats)
    }

    pub fn domain_progress(&self, domain_id: &str) -> Result<DomainProgressSummary, String> {
        let mut lit_count = 0usize;
        let mut total_count = 0usize;
        let mut released_count = 0usize;
        let mut stmt = self
            .conn
            .prepare(
                "SELECT light_state, COUNT(*) FROM map_nodes WHERE level = 2 AND domain_id = ?1 AND excluded = 0 GROUP BY light_state",
            )
            .map_err(|e| format!("prepare domain progress: {e}"))?;
        let rows = stmt
            .query_map(params![domain_id], |r| {
                Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?))
            })
            .map_err(|e| format!("query domain progress: {e}"))?;
        for r in rows {
            let (st, cnt) = r.map_err(|e| format!("read domain progress: {e}"))?;
            let c = cnt.max(0) as usize;
            total_count += c;
            if st == "lit" || st == "released" {
                lit_count += c;
            }
            if st == "released" {
                released_count += c;
            }
        }
        Ok(DomainProgressSummary {
            domain_id: domain_id.to_string(),
            lit_count,
            total_count,
            released_count,
        })
    }

    pub fn load_inline_fact_snapshots(&self, node_id: &str) -> Result<Vec<InlineFactSnapshot>, String> {
        let mut stmt = self
            .conn
            .prepare(
                r#"
                SELECT DISTINCT f.fact_id, f.source_id, f.fact_type, f.title, f.anchor, f.digest
                FROM node_fact_links l
                JOIN source_facts f ON f.fact_id = l.fact_id
                WHERE l.node_id = ?1
                ORDER BY f.fact_id ASC
                "#,
            )
            .map_err(|e| format!("prepare inline snapshots: {e}"))?;
        let rows = stmt
            .query_map(params![node_id], |r| {
                Ok(InlineFactSnapshot {
                    fact_id: r.get(0)?,
                    source_id: r.get(1)?,
                    fact_type: r.get(2)?,
                    title: r.get(3)?,
                    anchor: r.get(4)?,
                    digest: r.get(5)?,
                })
            })
            .map_err(|e| format!("query inline snapshots: {e}"))?;
        let mut out = Vec::new();
        for r in rows {
            out.push(r.map_err(|e| format!("read inline snapshot: {e}"))?);
        }
        Ok(out)
    }
}
