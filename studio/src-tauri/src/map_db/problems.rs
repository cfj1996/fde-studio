use base64::{engine::general_purpose::URL_SAFE_NO_PAD, Engine as _};
use rusqlite::params;
use serde::{Deserialize, Serialize};
use std::collections::{HashMap, HashSet};
use std::path::Path;

use super::lighting::{
    CODE_INVALID_ID_OR_DOMAIN, CODE_LOCKED_GLOBAL_KB_VIOLATION, CODE_MISSING_PERMISSIONS,
    CODE_PIPELINE_CONTRACT_ERROR, CODE_UNREVIEWED_CHANGES, CODE_WRITE_SAFETY_INCOMPLETE,
};
use super::schema::MapDb;
use super::types::MissingCheckItem;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProblemNodeItem {
    pub node_id: String,
    pub node_title: String,
    pub domain_id: String,
    pub breadcrumb: Vec<String>,
    pub issues: Vec<MissingCheckItem>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Default)]
#[serde(rename_all = "camelCase")]
pub struct ProblemsTotals {
    pub config_missing_nodes: usize,
    pub unreviewed_only_nodes: usize,
    pub pending_proposals: usize,
    pub unmapped_facts: usize,
    pub unreleased_lit_count: usize,
    pub by_code: HashMap<String, usize>,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct ProblemsPageResponse {
    pub items: Vec<ProblemNodeItem>,
    pub next_cursor: Option<String>,
    pub totals: ProblemsTotals,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(rename_all = "camelCase")]
pub struct BatchMarkReviewedResponse {
    pub updated_count: usize,
}

fn encode_cursor(domain_id: &str, node_id: &str) -> String {
    URL_SAFE_NO_PAD.encode(format!("{domain_id}\0{node_id}"))
}

fn decode_cursor(cursor: &str) -> Option<(String, String)> {
    let raw = URL_SAFE_NO_PAD.decode(cursor).ok()?;
    let s = String::from_utf8(raw).ok()?;
    let (dom, nid) = s.split_once('\0')?;
    Some((dom.to_string(), nid.to_string()))
}

const ALL_CODES: [&str; 6] = [
    CODE_MISSING_PERMISSIONS,
    CODE_WRITE_SAFETY_INCOMPLETE,
    CODE_PIPELINE_CONTRACT_ERROR,
    CODE_INVALID_ID_OR_DOMAIN,
    CODE_LOCKED_GLOBAL_KB_VIOLATION,
    CODE_UNREVIEWED_CHANGES,
];

impl MapDb {
    /// Lazily backfills legacy warm/unreviewed L2 nodes with empty `missing_json`
    /// (e.g., created by pre-S2 skeleton recognition) without touching reviewed/released nodes.
    pub fn backfill_legacy_unreviewed_nodes(&mut self) -> Result<usize, String> {
        let has_legacy: i64 = self
            .conn
            .query_row(
                "SELECT EXISTS(SELECT 1 FROM map_nodes WHERE level = 2 AND excluded = 0 AND review_status = 'unreviewed' AND light_state = 'warm' AND missing_count = 0 LIMIT 1)",
                [],
                |r| r.get(0),
            )
            .map_err(|e| format!("check legacy unreviewed nodes: {e}"))?;
        if has_legacy == 0 {
            return Ok(0);
        }

        let with_perm_missing = serde_json::to_string(&vec![MissingCheckItem {
            code: CODE_UNREVIEWED_CHANGES.to_string(),
            message: "Node requires manual review confirmation".to_string(),
            field_path: Some("review_status".to_string()),
        }])
        .unwrap_or_else(|_| "[]".to_string());

        let default_missing = serde_json::to_string(&vec![
            MissingCheckItem {
                code: CODE_MISSING_PERMISSIONS.to_string(),
                message: "Capability requires at least one permission key".to_string(),
                field_path: Some("required_permissions".to_string()),
            },
            MissingCheckItem {
                code: CODE_UNREVIEWED_CHANGES.to_string(),
                message: "Node requires manual review confirmation".to_string(),
                field_path: Some("review_status".to_string()),
            },
        ])
        .unwrap_or_else(|_| "[]".to_string());

        let u1 = self
            .conn
            .execute(
                r#"
                UPDATE map_nodes
                SET missing_json = ?1, missing_count = 1
                WHERE level = 2 AND excluded = 0 AND review_status = 'unreviewed'
                  AND light_state = 'warm' AND missing_count = 0
                  AND EXISTS (
                    SELECT 1 FROM bsg_nodes b
                    WHERE b.permission_key IS NOT NULL AND TRIM(b.permission_key) != ''
                      AND json_extract(b.evidence_json, '$.mapNodeId') = map_nodes.node_id
                  )
                "#,
                params![with_perm_missing],
            )
            .unwrap_or(0);

        let u2 = self
            .conn
            .execute(
                "UPDATE map_nodes SET missing_json = ?1, missing_count = 2 WHERE level = 2 AND excluded = 0 AND review_status = 'unreviewed' AND light_state = 'warm' AND missing_count = 0",
                params![default_missing],
            )
            .map_err(|e| format!("backfill legacy unreviewed nodes: {e}"))?;
        Ok(u1 + u2)
    }

    fn compute_problem_totals(&self) -> Result<ProblemsTotals, String> {
        let cfg: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM map_nodes INDEXED BY idx_nodes_problems_cfg WHERE level = 2 AND excluded = 0 AND missing_count > 0 AND NOT (missing_count = 1 AND instr(missing_json, '\"UNREVIEWED_CHANGES\"') > 0)",
                [],
                |r| r.get(0),
            )
            .map_err(|e| format!("count config_missing: {e}"))?;
        let rev: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM map_nodes INDEXED BY idx_nodes_problems_rev WHERE level = 2 AND excluded = 0 AND missing_count = 1 AND instr(missing_json, '\"UNREVIEWED_CHANGES\"') > 0",
                [],
                |r| r.get(0),
            )
            .map_err(|e| format!("count unreviewed_only: {e}"))?;
        let unreleased_lit: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM map_nodes INDEXED BY idx_nodes_unreleased_lit WHERE level = 2 AND excluded = 0 AND light_state = 'lit' AND last_released_version IS NULL",
                [],
                |r| r.get(0),
            )
            .unwrap_or(0);

        let mut by_code = HashMap::new();
        if rev > 0 {
            by_code.insert(CODE_UNREVIEWED_CHANGES.to_string(), rev as usize);
        }
        if cfg > 0 && cfg <= 10_000 {
            let (c0, c1, c2, c3, c4, c5): (i64, i64, i64, i64, i64, i64) = self
                .conn
                .query_row(
                    r#"
                    SELECT
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"MISSING_PERMISSIONS"') > 0 THEN 1 ELSE 0 END), 0),
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"WRITE_SAFETY_INCOMPLETE"') > 0 THEN 1 ELSE 0 END), 0),
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"PIPELINE_CONTRACT_ERROR"') > 0 THEN 1 ELSE 0 END), 0),
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"INVALID_ID_OR_DOMAIN"') > 0 THEN 1 ELSE 0 END), 0),
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"LOCKED_GLOBAL_KB_VIOLATION"') > 0 THEN 1 ELSE 0 END), 0),
                      COALESCE(SUM(CASE WHEN instr(missing_json, '"UNREVIEWED_CHANGES"') > 0 THEN 1 ELSE 0 END), 0)
                    FROM map_nodes
                    WHERE level = 2 AND excluded = 0 AND missing_count > 0
                      AND NOT (missing_count = 1 AND instr(missing_json, '"UNREVIEWED_CHANGES"') > 0)
                    "#,
                    [],
                    |r| Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?, r.get(5)?)),
                )
                .map_err(|e| format!("compute by_code totals: {e}"))?;
            let counts = [c0, c1, c2, c3, c4, c5 + rev];
            for (code, cnt) in ALL_CODES.iter().zip(counts.iter()) {
                if *cnt > 0 {
                    by_code.insert((*code).to_string(), *cnt as usize);
                }
            }
        }

        let pending_proposals: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM change_proposals WHERE status = 'pending'",
                [],
                |r| r.get(0),
            )
            .unwrap_or(0);
        let unmapped_facts: i64 = self
            .conn
            .query_row(
                "SELECT COUNT(*) FROM source_facts WHERE mapped_count = 0 AND ignored = 0",
                [],
                |r| r.get(0),
            )
            .unwrap_or(0);

        Ok(ProblemsTotals {
            config_missing_nodes: cfg as usize,
            unreviewed_only_nodes: rev as usize,
            pending_proposals: pending_proposals as usize,
            unmapped_facts: unmapped_facts as usize,
            unreleased_lit_count: unreleased_lit as usize,
            by_code,
        })
    }

    fn load_titles_by_id(&self, ids: &HashSet<String>) -> Result<HashMap<String, String>, String> {
        let mut out = HashMap::new();
        if ids.is_empty() {
            return Ok(out);
        }
        let mut stmt = self
            .conn
            .prepare_cached("SELECT title FROM map_nodes WHERE node_id = ?1 LIMIT 1")
            .map_err(|e| format!("prepare title lookup: {e}"))?;
        for id in ids {
            if let Ok(title) = stmt.query_row(params![id], |r| r.get::<_, String>(0)) {
                out.insert(id.clone(), title);
            }
        }
        Ok(out)
    }

    pub fn list_problems_page(
        &mut self,
        tab: &str,
        code: Option<&str>,
        domain_id: Option<&str>,
        cursor: Option<&str>,
        limit: usize,
    ) -> Result<ProblemsPageResponse, String> {
        let _ = self.backfill_legacy_unreviewed_nodes()?;
        let totals = self.compute_problem_totals()?;
        let eff_limit = limit.clamp(1, 500) as i64;
        let fetch_limit = eff_limit + 1;

        let tab_cond = if tab == "unreviewed_only" {
            "missing_count = 1 AND instr(missing_json, '\"UNREVIEWED_CHANGES\"') > 0"
        } else {
            "NOT (missing_count = 1 AND instr(missing_json, '\"UNREVIEWED_CHANGES\"') > 0)"
        };
        let code_needle = code.map(|c| format!("\"{c}\""));
        let (cur_dom, cur_nid) = cursor
            .and_then(decode_cursor)
            .map(|(d, n)| (Some(d), Some(n)))
            .unwrap_or((None, None));

        let mut conds: Vec<String> = vec![
            "level = 2".to_string(),
            "excluded = 0".to_string(),
            "missing_count > 0".to_string(),
            tab_cond.to_string(),
        ];
        let mut bind_vals: Vec<rusqlite::types::Value> = Vec::new();
        if let Some(dom) = domain_id {
            bind_vals.push(rusqlite::types::Value::Text(dom.to_string()));
            conds.push(format!("domain_id = ?{}", bind_vals.len()));
        }
        if let Some(needle) = code_needle {
            bind_vals.push(rusqlite::types::Value::Text(needle));
            conds.push(format!("instr(missing_json, ?{}) > 0", bind_vals.len()));
        }
        if let (Some(cd), Some(cn)) = (cur_dom, cur_nid) {
            bind_vals.push(rusqlite::types::Value::Text(cd));
            let p_dom = bind_vals.len();
            bind_vals.push(rusqlite::types::Value::Text(cn));
            let p_nid = bind_vals.len();
            conds.push(format!(
                "(domain_id > ?{p_dom} OR (domain_id = ?{p_dom} AND node_id > ?{p_nid}))"
            ));
        }
        bind_vals.push(rusqlite::types::Value::Integer(fetch_limit));
        let p_lim = bind_vals.len();

        let sql = format!(
            "SELECT node_id, title, domain_id, parent_id, missing_json FROM map_nodes INDEXED BY idx_nodes_problems_cover WHERE {} ORDER BY domain_id ASC, node_id ASC LIMIT ?{p_lim}",
            conds.join(" AND ")
        );

        let mut stmt = self
            .conn
            .prepare(&sql)
            .map_err(|e| format!("prepare list_problems_page: {e}"))?;
        let raw_rows: Vec<(String, String, String, Option<String>, String)> = stmt
            .query_map(rusqlite::params_from_iter(bind_vals.iter()), |r| {
                Ok((r.get(0)?, r.get(1)?, r.get(2)?, r.get(3)?, r.get(4)?))
            })
            .map_err(|e| format!("execute list_problems_page: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("read problem rows: {e}"))?;

        let has_more = raw_rows.len() as i64 > eff_limit;
        let page_rows = if has_more {
            &raw_rows[..eff_limit as usize]
        } else {
            &raw_rows[..]
        };

        let mut lookup_ids = HashSet::new();
        for (_, _, dom_id, parent_id, _) in page_rows {
            lookup_ids.insert(dom_id.clone());
            if let Some(pid) = parent_id {
                lookup_ids.insert(pid.clone());
            }
        }
        let titles = self.load_titles_by_id(&lookup_ids)?;

        let mut items = Vec::with_capacity(page_rows.len());
        for (node_id, node_title, dom_id, parent_id, missing_raw) in page_rows {
            let mut breadcrumb = Vec::new();
            breadcrumb.push(titles.get(dom_id).cloned().unwrap_or_else(|| dom_id.clone()));
            if let Some(pid) = parent_id {
                if pid != dom_id {
                    breadcrumb.push(titles.get(pid).cloned().unwrap_or_else(|| pid.clone()));
                }
            }
            let issues: Vec<MissingCheckItem> =
                serde_json::from_str(missing_raw).unwrap_or_default();
            items.push(ProblemNodeItem {
                node_id: node_id.clone(),
                node_title: node_title.clone(),
                domain_id: dom_id.clone(),
                breadcrumb,
                issues,
            });
        }

        let next_cursor = if has_more {
            items.last().map(|last| encode_cursor(&last.domain_id, &last.node_id))
        } else {
            None
        };

        Ok(ProblemsPageResponse {
            items,
            next_cursor,
            totals,
        })
    }

    pub fn batch_mark_reviewed(&mut self, node_ids: &[String]) -> Result<BatchMarkReviewedResponse, String> {
        if node_ids.is_empty() {
            return Ok(BatchMarkReviewedResponse { updated_count: 0 });
        }
        let mut updated_count = 0usize;
        {
            let tx = self
                .conn
                .transaction()
                .map_err(|e| format!("begin batch_mark_reviewed tx: {e}"))?;
            for nid in node_ids {
                let row: Option<(String, String)> = tx
                    .query_row(
                        "SELECT light_state, missing_json FROM map_nodes WHERE node_id = ?1 AND level = 2 AND excluded = 0 AND light_state != 'dark'",
                        params![nid],
                        |r| Ok((r.get(0)?, r.get(1)?)),
                    )
                    .ok();
                let Some((cur_state, missing_raw)) = row else {
                    continue;
                };
                let mut missing: Vec<MissingCheckItem> =
                    serde_json::from_str(&missing_raw).unwrap_or_default();
                missing.retain(|m| m.code != CODE_UNREVIEWED_CHANGES);
                let next_state = if missing.is_empty() {
                    if cur_state == "released" { "released" } else { "lit" }
                } else {
                    "warm"
                };
                let next_json = serde_json::to_string(&missing).unwrap_or_else(|_| "[]".to_string());
                let changed = tx
                    .execute(
                        "UPDATE map_nodes SET review_status = 'reviewed', light_state = ?1, missing_json = ?2, missing_count = ?3 WHERE node_id = ?4",
                        params![next_state, next_json, missing.len() as i64, nid],
                    )
                    .map_err(|e| format!("update reviewed node {nid}: {e}"))?;
                updated_count += changed;
            }
            tx.commit().map_err(|e| format!("commit batch_mark_reviewed: {e}"))?;
        }
        self.recompute_parent_aggregates(None)?;
        Ok(BatchMarkReviewedResponse { updated_count })
    }
}

#[tauri::command]
pub fn map_list_problems(
    pack_dir: String,
    tab: String,
    code: Option<String>,
    domain_id: Option<String>,
    cursor: Option<String>,
    limit: Option<usize>,
) -> Result<ProblemsPageResponse, String> {
    let mut db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.list_problems_page(
        &tab,
        code.as_deref(),
        domain_id.as_deref(),
        cursor.as_deref(),
        limit.unwrap_or(200),
    )
}

#[tauri::command]
pub fn map_batch_mark_reviewed(
    pack_dir: String,
    node_ids: Vec<String>,
) -> Result<BatchMarkReviewedResponse, String> {
    let mut db = MapDb::open_for_pack(Path::new(&pack_dir))?;
    db.batch_mark_reviewed(&node_ids)
}
