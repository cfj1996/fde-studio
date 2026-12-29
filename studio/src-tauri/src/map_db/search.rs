//! FTS5 `trigram` search supporting Chinese substring queries and fallback for < 3 char queries.

use rusqlite::params;
use std::collections::HashSet;
use std::time::Instant;

use super::schema::MapDb;
use super::types::{MapSearchFtsResponse, Point2D, SearchHitView};

impl MapDb {
    fn build_trigram_fts_query(raw: &str) -> Option<String> {
        let tokens: Vec<String> = raw
            .split_whitespace()
            .map(str::trim)
            .filter(|s| s.chars().count() >= 3)
            .map(|tok| format!("\"{}\"", tok.replace('"', "")))
            .collect();
        if tokens.is_empty() {
            None
        } else {
            Some(tokens.join(" AND "))
        }
    }

    pub fn search_fts(
        &self,
        query: &str,
        entity_types: Option<&[String]>,
        limit: Option<usize>,
    ) -> Result<MapSearchFtsResponse, String> {
        let started = Instant::now();
        let trimmed = query.trim();
        if trimmed.is_empty() {
            return Ok(MapSearchFtsResponse {
                hits: vec![],
                elapsed_ms: started.elapsed().as_secs_f64() * 1000.0,
            });
        }

        let max_hits = limit.unwrap_or(30).clamp(1, 200) as i64;
        let type_filter: Option<HashSet<&str>> = entity_types
            .filter(|t| !t.is_empty())
            .map(|t| t.iter().map(String::as_str).collect());

        let origins = self.load_domain_origins()?;
        let mut raw_rows: Vec<(
            String,
            String,
            String,
            String,
            String,
            Option<i64>,
            Option<f64>,
            Option<f64>,
        )> = Vec::new();

        if let Some(fts_query) = Self::build_trigram_fts_query(trimmed) {
            let mut stmt = self
                .conn
                .prepare(
                    r#"
                    SELECT f.entity_type, f.entity_id, f.domain_id, f.title,
                           snippet(search_fts, 4, '[', ']', '...', 12) AS snip,
                           n.level, n.x, n.y
                    FROM search_fts f
                    LEFT JOIN map_nodes n ON (f.entity_type = 'map_node' AND n.node_id = f.entity_id)
                    WHERE search_fts MATCH ?1
                    ORDER BY bm25(search_fts)
                    LIMIT ?2
                    "#,
                )
                .map_err(|e| format!("prepare fts5 trigram search: {e}"))?;
            let rows = stmt
                .query_map(params![fts_query, max_hits * 2], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        r.get::<_, String>(2)?,
                        r.get::<_, String>(3)?,
                        r.get::<_, Option<String>>(4)?.unwrap_or_default(),
                        r.get::<_, Option<i64>>(5)?,
                        r.get::<_, Option<f64>>(6)?,
                        r.get::<_, Option<f64>>(7)?,
                    ))
                })
                .map_err(|e| format!("execute fts5 trigram search: {e}"))?;
            for r in rows {
                raw_rows.push(r.map_err(|e| format!("read fts hit: {e}"))?);
            }
        } else {
            // Trigram FTS5 requires >= 3 characters; support 1-2 char CJK/ASCII substring queries seamlessly.
            let like_pat = format!("%{}%", trimmed.to_ascii_lowercase());
            let mut stmt = self
                .conn
                .prepare(
                    r#"
                    SELECT f.entity_type, f.entity_id, f.domain_id, f.title,
                           substr(f.body, 1, 120) AS snip,
                           n.level, n.x, n.y
                    FROM search_fts f
                    LEFT JOIN map_nodes n ON (f.entity_type = 'map_node' AND n.node_id = f.entity_id)
                    WHERE lower(f.title) LIKE ?1 OR lower(f.body) LIKE ?1 OR lower(f.entity_id) LIKE ?1
                    LIMIT ?2
                    "#,
                )
                .map_err(|e| format!("prepare short substring search: {e}"))?;
            let rows = stmt
                .query_map(params![like_pat, max_hits * 2], |r| {
                    Ok((
                        r.get::<_, String>(0)?,
                        r.get::<_, String>(1)?,
                        r.get::<_, String>(2)?,
                        r.get::<_, String>(3)?,
                        r.get::<_, Option<String>>(4)?.unwrap_or_default(),
                        r.get::<_, Option<i64>>(5)?,
                        r.get::<_, Option<f64>>(6)?,
                        r.get::<_, Option<f64>>(7)?,
                    ))
                })
                .map_err(|e| format!("execute short substring search: {e}"))?;
            for r in rows {
                raw_rows.push(r.map_err(|e| format!("read short hit: {e}"))?);
            }
        }

        let mut hits = Vec::new();
        for (entity_type, entity_id, domain_id, title, snippet, level, lx, ly) in raw_rows {
            if let Some(ref tf) = type_filter {
                if !tf.contains(entity_type.as_str()) {
                    continue;
                }
            }
            let position = match (level, lx, ly) {
                (Some(lv), Some(x), Some(y)) => {
                    let (ox, oy) = if lv == 0 {
                        (0.0, 0.0)
                    } else {
                        origins.get(&domain_id).copied().unwrap_or((0.0, 0.0))
                    };
                    Some(Point2D {
                        x: ox + x,
                        y: oy + y,
                    })
                }
                _ => None,
            };
            hits.push(SearchHitView {
                entity_type,
                entity_id,
                domain_id,
                title,
                snippet,
                position,
            });
            if hits.len() >= max_hits as usize {
                break;
            }
        }

        Ok(MapSearchFtsResponse {
            hits,
            elapsed_ms: started.elapsed().as_secs_f64() * 1000.0,
        })
    }
}
