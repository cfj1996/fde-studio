use rusqlite::params;
use sha2::{Digest, Sha256};
use std::path::Path;

use crate::map_db::{now_rfc3339, MapDb};
use crate::workspace_store::{read_workspace_meta, write_workspace_meta, LogicalSourceMeta};

use super::types::{
    ExtractedFact, SourceFactView, SourceListResponse, SourceListUnmappedFactsResponse,
    SourceRecord, SourceRemoveResponse,
};

pub(crate) fn compute_source_id(kind: &str, name: &str, locator: &str) -> String {
    let hash = hex::encode(Sha256::digest(
        format!("{kind}:{name}:{locator}").as_bytes(),
    ));
    let slug: String = name
        .chars()
        .filter(|c| c.is_ascii_alphanumeric() || *c == '_' || *c == '-')
        .take(16)
        .collect::<String>()
        .to_ascii_lowercase();
    if slug.is_empty() {
        format!("src_{}_{}", kind, &hash[..10])
    } else {
        format!("src_{slug}_{}", &hash[..8])
    }
}

pub(crate) fn persist_extracted_facts(
    pack_dir: &Path,
    source_id: &str,
    facts: &[ExtractedFact],
) -> Result<(usize, String), String> {
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let mut combined_digests = Vec::with_capacity(facts.len());

    let tx = db
        .conn_mut()
        .transaction()
        .map_err(|e| format!("begin facts tx: {e}"))?;

    let new_ids: std::collections::HashSet<&str> =
        facts.iter().map(|f| f.fact_id.as_str()).collect();
    let existing_ids: Vec<String> = {
        let mut stmt = tx
            .prepare("SELECT fact_id FROM source_facts WHERE source_id = ?1")
            .map_err(|e| format!("query existing facts: {e}"))?;
        let list: Vec<String> = stmt
            .query_map(params![source_id], |r| r.get(0))
            .map_err(|e| format!("map existing facts: {e}"))?
            .collect::<Result<Vec<_>, _>>()
            .map_err(|e| format!("collect existing facts: {e}"))?;
        list
    };
    for old_id in existing_ids {
        if !new_ids.contains(old_id.as_str()) {
            tx.execute("DELETE FROM source_facts WHERE fact_id = ?1", params![old_id])
                .map_err(|e| format!("delete stale fact '{old_id}': {e}"))?;
            tx.execute(
                "DELETE FROM search_fts WHERE entity_type = 'source_fact' AND entity_id = ?1",
                params![old_id],
            )
            .map_err(|e| format!("delete stale fts '{old_id}': {e}"))?;
        }
    }

    {
        let mut ins = tx
            .prepare(
                r#"
                INSERT INTO source_facts(fact_id, source_id, fact_type, title, anchor, digest, payload_json, mapped_count, ignored)
                VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, 0, 0)
                ON CONFLICT(fact_id) DO UPDATE SET
                    fact_type = excluded.fact_type,
                    title = excluded.title,
                    anchor = excluded.anchor,
                    digest = excluded.digest,
                    payload_json = excluded.payload_json
                "#,
            )
            .map_err(|e| format!("prepare fact upsert: {e}"))?;
        let mut del_fts = tx
            .prepare("DELETE FROM search_fts WHERE entity_type = 'source_fact' AND entity_id = ?1")
            .map_err(|e| format!("prepare del fts: {e}"))?;
        let mut ins_fts = tx
            .prepare(
                "INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body) VALUES ('source_fact', ?1, ?2, ?3, ?4)",
            )
            .map_err(|e| format!("prepare ins fts: {e}"))?;

        for f in facts {
            combined_digests.push(format!("{}:{}", f.fact_id, f.digest));
            let payload_str =
                serde_json::to_string(&f.payload_json).unwrap_or_else(|_| "{}".to_string());
            ins.execute(params![
                f.fact_id,
                source_id,
                f.fact_type,
                f.title,
                f.anchor,
                f.digest,
                payload_str
            ])
            .map_err(|e| format!("upsert fact '{}': {e}", f.fact_id))?;

            let dom_id = if f.domain_hint.starts_with("dom.") {
                f.domain_hint.clone()
            } else {
                format!("dom.{}", f.domain_hint)
            };
            del_fts
                .execute(params![f.fact_id])
                .map_err(|e| format!("delete old fact fts: {e}"))?;
            ins_fts
                .execute(params![f.fact_id, dom_id, f.title, f.body_for_fts])
                .map_err(|e| format!("insert fact fts: {e}"))?;
        }
    }

    combined_digests.sort();
    let overall_digest = hex::encode(Sha256::digest(combined_digests.join("\n").as_bytes()));
    tx.execute(
        "UPDATE sources SET status = 'ready', error_message = NULL, fact_count = ?1, digest = ?2, last_synced_at = ?3 WHERE source_id = ?4",
        params![facts.len() as i64, overall_digest, now_rfc3339(), source_id],
    )
    .map_err(|e| format!("update source status: {e}"))?;

    tx.commit().map_err(|e| format!("commit facts tx: {e}"))?;
    Ok((facts.len(), overall_digest))
}

pub(crate) fn update_job_status(
    pack_dir: &Path,
    job_id: &str,
    status: &str,
    processed: usize,
    total: usize,
    err: Option<&str>,
) {
    if let Ok(db) = MapDb::open_for_pack(pack_dir) {
        let _ = db.conn().execute(
            "UPDATE ingestion_jobs SET status = ?1, processed_items = ?2, total_items = ?3, error_message = ?4, updated_at = ?5 WHERE job_id = ?6",
            params![status, processed as i64, total as i64, err, now_rfc3339(), job_id],
        );
    }
}

pub(crate) fn sync_logical_source_to_workspace(
    pack_dir: &Path,
    source_id: &str,
    kind: &str,
    name: &str,
    logical_locator: &str,
    digest: &str,
    base_revision: Option<i64>,
) {
    if let Ok(Some(mut ws)) = read_workspace_meta(pack_dir) {
        let logical = LogicalSourceMeta {
            source_id: source_id.to_string(),
            kind: kind.to_string(),
            name: name.to_string(),
            locator: logical_locator.to_string(),
            digest: digest.to_string(),
            base_revision,
            last_synced_at: now_rfc3339(),
        };
        if let Some(ex) = ws.sources.iter_mut().find(|s| s.source_id == source_id) {
            *ex = logical;
        } else {
            ws.sources.push(logical);
        }
        ws.updated_at = now_rfc3339();
        let _ = write_workspace_meta(pack_dir, &ws);
    }
}

pub fn source_remove_core(
    pack_dir: &Path,
    source_id: &str,
) -> Result<SourceRemoveResponse, String> {
    let mut db = MapDb::open_for_pack(pack_dir)?;
    let deleted_rows = {
        let tx = db
            .conn_mut()
            .transaction()
            .map_err(|e| format!("begin source_remove tx: {e}"))?;

        let fact_ids: Vec<String> = {
            let mut stmt = tx
                .prepare("SELECT fact_id FROM source_facts WHERE source_id = ?1")
                .map_err(|e| format!("prepare source facts for delete: {e}"))?;
            let list: Vec<String> = stmt
                .query_map(params![source_id], |r| r.get(0))
                .map_err(|e| format!("query source facts for delete: {e}"))?
                .collect::<Result<Vec<_>, _>>()
                .map_err(|e| format!("collect source facts for delete: {e}"))?;
            list
        };

        for fid in &fact_ids {
            tx.execute(
                "DELETE FROM search_fts WHERE entity_type = 'source_fact' AND entity_id = ?1",
                params![fid],
            )
            .map_err(|e| format!("delete fts for fact '{fid}': {e}"))?;
        }
        tx.execute(
            "DELETE FROM ingestion_jobs WHERE source_id = ?1",
            params![source_id],
        )
        .map_err(|e| format!("delete ingestion_jobs for '{source_id}': {e}"))?;

        let rows = tx
            .execute("DELETE FROM sources WHERE source_id = ?1", params![source_id])
            .map_err(|e| format!("delete source '{source_id}': {e}"))?;
        tx.commit()
            .map_err(|e| format!("commit source_remove tx: {e}"))?;
        rows
    };

    let mut ws_removed = false;
    if let Ok(Some(mut ws)) = read_workspace_meta(pack_dir) {
        let before = ws.sources.len();
        ws.sources.retain(|s| s.source_id != source_id);
        if ws.sources.len() < before {
            ws_removed = true;
            ws.updated_at = now_rfc3339();
            write_workspace_meta(pack_dir, &ws)?;
        }
    }

    Ok(SourceRemoveResponse {
        removed: deleted_rows > 0 || ws_removed,
    })
}

pub fn source_list_core(pack_dir: &Path) -> Result<SourceListResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let mut stmt = db
        .conn()
        .prepare(
            r#"
            SELECT source_id, kind, name, locator, digest, base_revision, status, error_message, fact_count, last_synced_at, COALESCE(role, 'auto')
            FROM sources
            ORDER BY last_synced_at DESC, source_id ASC
            "#,
        )
        .map_err(|e| format!("prepare source_list: {e}"))?;
    let rows = stmt
        .query_map([], |r| {
            let kind: String = r.get(1)?;
            let role: String = r.get(10)?;
            let effective_role =
                crate::recognition::resolve_effective_source_role(&kind, &role).to_string();
            Ok(SourceRecord {
                source_id: r.get(0)?,
                kind,
                name: r.get(2)?,
                locator: r.get(3)?,
                digest: r.get(4)?,
                base_revision: r.get(5)?,
                status: r.get(6)?,
                error_message: r.get(7)?,
                fact_count: r.get::<_, i64>(8)?.max(0) as usize,
                last_synced_at: r.get(9)?,
                role,
                effective_role,
            })
        })
        .map_err(|e| format!("query source_list: {e}"))?;

    let mut sources = Vec::new();
    for r in rows {
        sources.push(r.map_err(|e| format!("read source row: {e}"))?);
    }
    Ok(SourceListResponse { sources })
}

pub fn source_set_role_core(
    pack_dir: &Path,
    source_id: &str,
    role: &str,
) -> Result<SourceRecord, String> {
    let norm = role.trim().to_ascii_lowercase();
    if !matches!(
        norm.as_str(),
        "auto" | "structure" | "contract" | "knowledge" | "tooling"
    ) {
        return Err(format!(
            "INVALID_SOURCE_ROLE: unsupported role '{role}' (expected auto|structure|contract|knowledge|tooling)"
        ));
    }
    let db = MapDb::open_for_pack(pack_dir)?;
    let changed = db
        .conn()
        .execute(
            "UPDATE sources SET role = ?1 WHERE source_id = ?2",
            params![norm, source_id],
        )
        .map_err(|e| format!("update source role: {e}"))?;
    if changed == 0 {
        return Err(format!("SOURCE_NOT_FOUND: source '{source_id}' does not exist"));
    }
    let list = source_list_core(pack_dir)?;
    list.sources
        .into_iter()
        .find(|s| s.source_id == source_id)
        .ok_or_else(|| format!("SOURCE_NOT_FOUND: source '{source_id}' not found after update"))
}

pub fn source_list_unmapped_facts_core(
    pack_dir: &Path,
    source_id: Option<&str>,
    query: Option<&str>,
    page: usize,
    page_size: usize,
) -> Result<SourceListUnmappedFactsResponse, String> {
    let db = MapDb::open_for_pack(pack_dir)?;
    let size = page_size.clamp(1, 200) as i64;
    let offset = (page.saturating_sub(1) as i64) * size;
    let like_pat = query
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(|q| format!("%{}%", q.to_ascii_lowercase()));

    let total: i64 = db
        .conn()
        .query_row(
            r#"
            SELECT COUNT(*) FROM source_facts
            WHERE mapped_count = 0 AND ignored = 0
              AND (?1 IS NULL OR source_id = ?1)
              AND (?2 IS NULL OR lower(title) LIKE ?2 OR lower(fact_id) LIKE ?2)
            "#,
            params![source_id, like_pat],
            |r| r.get(0),
        )
        .map_err(|e| format!("count unmapped facts: {e}"))?;

    let mut stmt = db
        .conn()
        .prepare(
            r#"
            SELECT fact_id, source_id, fact_type, title, anchor, digest, payload_json, mapped_count, ignored
            FROM source_facts
            WHERE mapped_count = 0 AND ignored = 0
              AND (?1 IS NULL OR source_id = ?1)
              AND (?2 IS NULL OR lower(title) LIKE ?2 OR lower(fact_id) LIKE ?2)
            ORDER BY fact_id ASC
            LIMIT ?3 OFFSET ?4
            "#,
        )
        .map_err(|e| format!("prepare unmapped facts: {e}"))?;

    let rows = stmt
        .query_map(params![source_id, like_pat, size, offset], |r| {
            let payload_str: String = r.get(6)?;
            Ok(SourceFactView {
                fact_id: r.get(0)?,
                source_id: r.get(1)?,
                fact_type: r.get(2)?,
                title: r.get(3)?,
                anchor: r.get(4)?,
                digest: r.get(5)?,
                payload_json: serde_json::from_str(&payload_str)
                    .unwrap_or(serde_json::Value::Null),
                mapped_count: r.get::<_, i64>(7)?.max(0) as usize,
                ignored: r.get::<_, i64>(8)? != 0,
            })
        })
        .map_err(|e| format!("query unmapped facts: {e}"))?;

    let mut items = Vec::new();
    for r in rows {
        items.push(r.map_err(|e| format!("read unmapped fact: {e}"))?);
    }

    Ok(SourceListUnmappedFactsResponse {
        items,
        total: total.max(0) as usize,
    })
}
