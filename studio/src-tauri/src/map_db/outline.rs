use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::{HashMap, HashSet};
use std::path::Path;

use super::schema::MapDb;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct OutlineChildItem {
    pub node_id: String,
    pub level: u8,
    pub title: String,
    pub light_state: String,
    pub problem_count: usize,
    pub child_count: usize,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct MapListChildrenResponse {
    pub items: Vec<OutlineChildItem>,
}

impl MapDb {
    fn child_counts_for_parents(&self, parent_ids: &[String]) -> Result<HashMap<String, usize>, String> {
        let mut counts = HashMap::new();
        if parent_ids.is_empty() {
            return Ok(counts);
        }
        let mut stmt = self
            .conn
            .prepare_cached("SELECT COUNT(*) FROM map_nodes WHERE parent_id = ?1")
            .map_err(|e| format!("prepare child count: {e}"))?;
        for pid in parent_ids {
            let c: i64 = stmt.query_row(params![pid], |r| r.get(0)).unwrap_or(0);
            counts.insert(pid.clone(), c as usize);
        }
        Ok(counts)
    }

    pub fn list_children(
        &self,
        parent_id: Option<&str>,
        state_filter: Option<&[String]>,
    ) -> Result<MapListChildrenResponse, String> {
        let allowed: Option<HashSet<&str>> = state_filter
            .filter(|sf| !sf.is_empty())
            .map(|sf| sf.iter().map(String::as_str).collect());

        if parent_id.is_none() {
            let mut prob_by_dom: HashMap<String, usize> = HashMap::new();
            {
                let mut pstmt = self
                    .conn
                    .prepare_cached(
                        "SELECT domain_id, COUNT(*) FROM map_nodes INDEXED BY idx_nodes_problems_by_domain WHERE level = 2 AND excluded = 0 AND missing_count > 0 GROUP BY domain_id",
                    )
                    .map_err(|e| format!("prepare domain problem agg: {e}"))?;
                let rows = pstmt
                    .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, i64>(1)?)))
                    .map_err(|e| format!("query domain problem agg: {e}"))?;
                for r in rows {
                    let (dom, cnt) = r.map_err(|e| format!("read domain agg: {e}"))?;
                    prob_by_dom.insert(dom, cnt as usize);
                }
            }

            let mut stmt = self
                .conn
                .prepare_cached(
                    "SELECT node_id, domain_id, title, light_state FROM map_nodes WHERE level = 0 ORDER BY title ASC",
                )
                .map_err(|e| format!("prepare L0 outline: {e}"))?;
            let raw: Vec<(String, String, String, String)> = stmt
                .query_map([], |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?)))
                .map_err(|e| format!("query L0 outline: {e}"))?
                .collect::<Result<Vec<_>, _>>()
                .map_err(|e| format!("read L0 outline: {e}"))?;
            let ids: Vec<String> = raw.iter().map(|r| r.0.clone()).collect();
            let child_counts = self.child_counts_for_parents(&ids)?;

            let items = raw
                .into_iter()
                .map(|(node_id, dom_id, title, light_state)| OutlineChildItem {
                    problem_count: *prob_by_dom.get(&dom_id).unwrap_or(&0),
                    child_count: *child_counts.get(&node_id).unwrap_or(&0),
                    node_id,
                    level: 0,
                    title,
                    light_state,
                })
                .collect();
            return Ok(MapListChildrenResponse { items });
        }

        let pid = parent_id.unwrap();
        let parent_meta: Option<(i64, String)> = self
            .conn
            .query_row(
                "SELECT level, domain_id FROM map_nodes WHERE node_id = ?1 LIMIT 1",
                params![pid],
                |r| Ok((r.get(0)?, r.get(1)?)),
            )
            .ok();

        let mut stmt = self
            .conn
            .prepare_cached(
                "SELECT node_id, level, title, light_state, missing_count FROM map_nodes WHERE parent_id = ?1 ORDER BY level ASC, title ASC",
            )
            .map_err(|e| format!("prepare children query: {e}"))?;
        let raw: Vec<(String, i64, String, String, i64)> = stmt
            .query_map(params![pid], |r| {
                Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?))
            })
            .map_err(|e| format!("query children: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("read children: {e}"))?;

        let mut prob_by_parent: HashMap<String, usize> = HashMap::new();
        if let Some((0, ref dom_id)) = parent_meta {
            let mut pstmt = self
                .conn
                .prepare_cached(
                    "SELECT parent_id, COUNT(*) FROM map_nodes INDEXED BY idx_nodes_problems_by_parent WHERE level = 2 AND domain_id = ?1 AND excluded = 0 AND missing_count > 0 GROUP BY parent_id",
                )
                .map_err(|e| format!("prepare module problem agg: {e}"))?;
            let rows = pstmt
                .query_map(params![dom_id], |r| {
                    Ok((r.get::<_, Option<String>>(0)?, r.get::<_, i64>(1)?))
                })
                .map_err(|e| format!("query module problem agg: {e}"))?;
            for r in rows {
                let (mp, cnt) = r.map_err(|e| format!("read module agg: {e}"))?;
                if let Some(mod_id) = mp {
                    prob_by_parent.insert(mod_id, cnt as usize);
                }
            }
        }

        let l1_ids: Vec<String> = raw
            .iter()
            .filter(|r| r.1 == 1)
            .map(|r| r.0.clone())
            .collect();
        let child_counts = self.child_counts_for_parents(&l1_ids)?;

        let mut items = Vec::with_capacity(raw.len());
        for (node_id, lvl, title, light_state, mc) in raw {
            let level = lvl as u8;
            if level == 2 {
                if let Some(ref st) = allowed {
                    if !st.contains(light_state.as_str()) {
                        continue;
                    }
                }
            }
            let problem_count = if level == 2 {
                mc.max(0) as usize
            } else {
                *prob_by_parent.get(&node_id).unwrap_or(&0)
            };
            let child_count = if level == 2 {
                0
            } else {
                *child_counts.get(&node_id).unwrap_or(&0)
            };
            items.push(OutlineChildItem {
                node_id,
                level,
                title,
                light_state,
                problem_count,
                child_count,
            });
        }
        Ok(MapListChildrenResponse { items })
    }
}

#[tauri::command]
pub fn map_list_children(
    pack_dir: String,
    parent_id: Option<String>,
    state_filter: Option<Vec<String>>,
) -> Result<MapListChildrenResponse, String> {
    let db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.list_children(parent_id.as_deref(), state_filter.as_deref())
}
