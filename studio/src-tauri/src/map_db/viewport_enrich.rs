use std::collections::HashMap;

use super::schema::MapDb;
use super::types::MapNodeView;

struct FeatureStats {
    op_count: usize,
    lit_count: usize,
    confirmed_count: usize,
    knowledge_count: usize,
    route_path: Option<String>,
    permission_key: Option<String>,
}

impl MapDb {
    /// Batch-enriches visible L2 feature nodes with operation/contract/knowledge stats,
    /// `route_path`, and `permission_key`. Returns immediately in O(1) when `bsg_nodes` is empty
    /// so the 50k-node viewport benchmark remains unaffected (< 2ms).
    pub(crate) fn enrich_feature_nodes(&self, nodes: &mut [MapNodeView]) {
        if nodes.is_empty() || !nodes.iter().any(|n| n.level == 2) {
            return;
        }
        let has_bsg: bool = self
            .conn
            .query_row("SELECT EXISTS(SELECT 1 FROM bsg_nodes WHERE kind = 'feature' LIMIT 1)", [], |r| {
                r.get::<_, i64>(0)
            })
            .unwrap_or(0)
            != 0;
        if !has_bsg {
            return;
        }

        let mut stats_by_node_id: HashMap<String, FeatureStats> = HashMap::new();
        let mut feat_key_to_node_id: HashMap<String, String> = HashMap::new();

        if let Ok(mut stmt) = self
            .conn
            .prepare("SELECT key, permission_key, evidence_json FROM bsg_nodes WHERE kind = 'feature'")
        {
            if let Ok(rows) = stmt.query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, Option<String>>(1)?,
                    r.get::<_, String>(2)?,
                ))
            }) {
                for (key, perm, ev_str) in rows.flatten() {
                    let ev: serde_json::Value =
                        serde_json::from_str(&ev_str).unwrap_or(serde_json::Value::Null);
                    let Some(nid) = ev.get("mapNodeId").and_then(|v| v.as_str()) else {
                        continue;
                    };
                    let route_path = ev.get("routePath").and_then(|v| v.as_str()).map(String::from);
                    feat_key_to_node_id.insert(key, nid.to_string());
                    stats_by_node_id.insert(
                        nid.to_string(),
                        FeatureStats {
                            op_count: 0,
                            lit_count: 0,
                            confirmed_count: 0,
                            knowledge_count: 0,
                            route_path,
                            permission_key: perm.filter(|s| !s.is_empty()),
                        },
                    );
                }
            }
        }

        if feat_key_to_node_id.is_empty() {
            return;
        }

        if let Ok(mut stmt) = self.conn.prepare(
            r#"
            SELECT feature_key,
                   COUNT(*),
                   SUM(CASE WHEN light_state IN ('lit','released') THEN 1 ELSE 0 END),
                   SUM(CASE WHEN contract_status = 'confirmed' THEN 1 ELSE 0 END)
            FROM feature_operations
            WHERE relation = 'owned'
            GROUP BY feature_key
            "#,
        ) {
            if let Ok(rows) = stmt.query_map([], |r| {
                Ok((
                    r.get::<_, String>(0)?,
                    r.get::<_, i64>(1)?,
                    r.get::<_, i64>(2)?,
                    r.get::<_, i64>(3)?,
                ))
            }) {
                for (fk, total, lit, conf) in rows.flatten() {
                    if let Some(nid) = feat_key_to_node_id.get(&fk) {
                        if let Some(st) = stats_by_node_id.get_mut(nid) {
                            st.op_count = total.max(0) as usize;
                            st.lit_count = lit.max(0) as usize;
                            st.confirmed_count = conf.max(0) as usize;
                        }
                    }
                }
            }
        }

        if let Ok(mut stmt) = self
            .conn
            .prepare("SELECT node_key, COUNT(*) FROM node_knowledge_links GROUP BY node_key")
        {
            if let Ok(rows) =
                stmt.query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?)))
            {
                for (fk, cnt) in rows.flatten() {
                    if let Some(nid) = feat_key_to_node_id.get(&fk) {
                        if let Some(st) = stats_by_node_id.get_mut(nid) {
                            st.knowledge_count = cnt.max(0) as usize;
                        }
                    }
                }
            }
        }

        for n in nodes.iter_mut() {
            if n.level == 2 {
                if let Some(st) = stats_by_node_id.get(&n.node_id) {
                    n.operation_count = Some(st.op_count);
                    n.lit_operation_count = Some(st.lit_count);
                    n.confirmed_contract_count = Some(st.confirmed_count);
                    n.knowledge_count = Some(st.knowledge_count);
                    n.route_path = st.route_path.clone();
                    n.permission_key = st.permission_key.clone();
                }
            }
        }
    }
}
