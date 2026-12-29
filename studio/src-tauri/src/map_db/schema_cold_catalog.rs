//! Idempotent SQLite schema & migrations for Spec 008:
//! - Cold Catalog tables (`cold_catalog_units`, `cold_catalog_ops`, `cold_operation_provenances`,
//!   `operation_schemas`, `unresolved_call_sites`, `enrollment_proposals_cache`, `enrolled_modules`)
//! - Field-level CEL dependency table (`dep_field_edges`)
//! - Migration of `code_files` PK -> `(source_id, file_path)`
//! - Migration of `search_fts` -> `tokenize='trigram'` for Chinese substring search
//! - Migration of `operations` -> `'discovered'` tier + `protocol`/`dispatch_key`/`side_effect_class`
//!
//! Strict invariant: Cold Catalog tables NEVER write to `dep_hypergraph` or `map_nodes`.

use rusqlite::Connection;

fn column_exists(conn: &Connection, table: &str, column: &str) -> Result<bool, String> {
    let mut stmt = conn
        .prepare(&format!("PRAGMA table_info({table})"))
        .map_err(|e| format!("pragma table_info({table}): {e}"))?;
    let rows = stmt
        .query_map([], |r| r.get::<_, String>(1))
        .map_err(|e| format!("query table_info({table}): {e}"))?;
    for name in rows.flatten() {
        if name == column {
            return Ok(true);
        }
    }
    Ok(false)
}

fn migrate_code_files_composite_pk(conn: &Connection) -> Result<(), String> {
    let mut stmt = conn
        .prepare("PRAGMA table_info(code_files)")
        .map_err(|e| format!("pragma code_files: {e}"))?;
    let mut source_pk = 0i64;
    let mut path_pk = 0i64;
    let rows = stmt
        .query_map([], |r| Ok((r.get::<_, String>(1)?, r.get::<_, i64>(5)?)))
        .map_err(|e| format!("read code_files info: {e}"))?;
    for (col, pk) in rows.flatten() {
        if col == "source_id" {
            source_pk = pk;
        } else if col == "file_path" {
            path_pk = pk;
        }
    }
    if source_pk > 0 && path_pk > 0 {
        return Ok(());
    }
    conn.execute_batch(
        r#"
        CREATE TABLE IF NOT EXISTS code_files_v2 (
            source_id TEXT NOT NULL,
            file_path TEXT NOT NULL,
            language TEXT NOT NULL,
            sha256 TEXT NOT NULL,
            size_bytes INTEGER NOT NULL DEFAULT 0,
            mtime_nanos TEXT NOT NULL DEFAULT '0',
            updated_at TEXT NOT NULL,
            PRIMARY KEY (source_id, file_path)
        );
        INSERT OR REPLACE INTO code_files_v2(source_id, file_path, language, sha256, size_bytes, mtime_nanos, updated_at)
        SELECT source_id, file_path, language, sha256, size_bytes, mtime_nanos, updated_at FROM code_files;
        DROP TABLE code_files;
        ALTER TABLE code_files_v2 RENAME TO code_files;
        CREATE INDEX IF NOT EXISTS idx_code_files_source ON code_files(source_id);
        "#,
    )
    .map_err(|e| format!("migrate code_files composite pk: {e}"))
}

fn migrate_search_fts_trigram(conn: &Connection) -> Result<(), String> {
    let sql: Option<String> = conn
        .query_row(
            "SELECT sql FROM sqlite_master WHERE type='table' AND name='search_fts'",
            [],
            |r| r.get(0),
        )
        .ok();
    if sql
        .as_deref()
        .map(|s| s.to_ascii_lowercase().contains("trigram"))
        .unwrap_or(false)
    {
        return Ok(());
    }
    conn.execute_batch(
        r#"
        DROP TABLE IF EXISTS search_fts;
        CREATE VIRTUAL TABLE search_fts USING fts5(
            entity_type,
            entity_id,
            domain_id,
            title,
            body,
            tokenize='trigram'
        );
        INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body)
        SELECT 'map_node', node_id, domain_id, title, COALESCE(subtitle, '') FROM map_nodes;
        INSERT INTO search_fts(entity_type, entity_id, domain_id, title, body)
        SELECT 'source_fact', fact_id, source_id, title, COALESCE(anchor, '') FROM source_facts;
        "#,
    )
    .map_err(|e| format!("migrate search_fts trigram: {e}"))
}

fn migrate_operations_table_for_spec008(conn: &Connection) -> Result<(), String> {
    let sql: Option<String> = conn
        .query_row(
            "SELECT sql FROM sqlite_master WHERE type='table' AND name='operations'",
            [],
            |r| r.get(0),
        )
        .ok();
    let needs_tier_upgrade = sql
        .as_deref()
        .map(|s| !s.contains("'discovered'"))
        .unwrap_or(false);

    if needs_tier_upgrade {
        conn.execute_batch(
            r#"
            PRAGMA foreign_keys = OFF;
            CREATE TABLE operations_v2 (
                op_id TEXT PRIMARY KEY,
                connector_id TEXT NOT NULL,
                protocol TEXT NOT NULL DEFAULT 'http',
                method TEXT NOT NULL,
                norm_path TEXT NOT NULL,
                dispatch_key TEXT NOT NULL DEFAULT '',
                encoding TEXT NOT NULL DEFAULT 'json',
                mutation INTEGER NOT NULL DEFAULT 0,
                side_effect_class TEXT NOT NULL DEFAULT 'unknown_needs_review'
                    CHECK(side_effect_class IN ('read_only','unknown_needs_review','read_only_confirmed','mutation')),
                post_read_only_confirmed INTEGER NOT NULL DEFAULT 0,
                success_codes_json TEXT NOT NULL DEFAULT '["0","200"]',
                contract_hash TEXT NOT NULL,
                evidence_tier TEXT NOT NULL CHECK(evidence_tier IN ('discovered','source_confirmed','runtime_validated','stale','blocked')),
                schema_json TEXT NOT NULL DEFAULT '{}',
                source_refs_json TEXT NOT NULL DEFAULT '[]',
                upstream_stale INTEGER NOT NULL DEFAULT 0,
                updated_at TEXT NOT NULL
            );
            INSERT OR REPLACE INTO operations_v2(
                op_id, connector_id, method, norm_path, encoding, mutation,
                side_effect_class, success_codes_json, contract_hash, evidence_tier,
                schema_json, source_refs_json, upstream_stale, updated_at
            )
            SELECT
                op_id, connector_id, method, norm_path, encoding, mutation,
                CASE
                    WHEN upper(method) IN ('GET','HEAD','OPTIONS') THEN 'read_only'
                    WHEN upper(method) = 'POST' THEN 'unknown_needs_review'
                    ELSE 'mutation'
                END,
                success_codes_json, contract_hash, evidence_tier,
                schema_json, source_refs_json, upstream_stale, updated_at
            FROM operations;
            DROP TABLE operations;
            ALTER TABLE operations_v2 RENAME TO operations;
            CREATE INDEX IF NOT EXISTS idx_ops_method_path ON operations(method, norm_path);
            CREATE INDEX IF NOT EXISTS idx_ops_tier_stale ON operations(evidence_tier, upstream_stale);
            PRAGMA foreign_keys = ON;
            "#,
        )
        .map_err(|e| format!("migrate operations v2: {e}"))?;
        return Ok(());
    }

    for (col, ddl) in [
        ("protocol", "ALTER TABLE operations ADD COLUMN protocol TEXT NOT NULL DEFAULT 'http'"),
        ("dispatch_key", "ALTER TABLE operations ADD COLUMN dispatch_key TEXT NOT NULL DEFAULT ''"),
        (
            "side_effect_class",
            "ALTER TABLE operations ADD COLUMN side_effect_class TEXT NOT NULL DEFAULT 'unknown_needs_review'",
        ),
        (
            "post_read_only_confirmed",
            "ALTER TABLE operations ADD COLUMN post_read_only_confirmed INTEGER NOT NULL DEFAULT 0",
        ),
    ] {
        if !column_exists(conn, "operations", col)? {
            conn.execute(ddl, [])
                .map_err(|e| format!("alter operations add {col}: {e}"))?;
        }
    }
    Ok(())
}

pub fn init_cold_catalog_schema(conn: &Connection) -> Result<(), String> {
    migrate_code_files_composite_pk(conn)?;
    migrate_search_fts_trigram(conn)?;
    migrate_operations_table_for_spec008(conn)?;

    conn.execute_batch(
        r#"
        CREATE TABLE IF NOT EXISTS cold_catalog_units (
            unit_id TEXT PRIMARY KEY,
            title TEXT NOT NULL,
            slug TEXT NOT NULL,
            facet TEXT NOT NULL CHECK(facet IN ('route','directory','openapi_tag','traffic_prefix')),
            source_kinds_json TEXT NOT NULL DEFAULT '[]',
            source_globs_json TEXT NOT NULL DEFAULT '[]',
            op_count INTEGER NOT NULL DEFAULT 0,
            primary_op_count INTEGER NOT NULL DEFAULT 0,
            shared_op_count INTEGER NOT NULL DEFAULT 0,
            external_op_count INTEGER NOT NULL DEFAULT 0,
            sample_paths_json TEXT NOT NULL DEFAULT '[]',
            updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_cc_units_facet ON cold_catalog_units(facet, op_count DESC);

        CREATE TABLE IF NOT EXISTS cold_catalog_ops (
            op_id TEXT PRIMARY KEY,
            connector_id TEXT NOT NULL,
            protocol TEXT NOT NULL DEFAULT 'http',
            method TEXT NOT NULL,
            norm_path TEXT NOT NULL,
            dispatch_key TEXT NOT NULL DEFAULT '',
            encoding TEXT NOT NULL DEFAULT 'json',
            side_effect_class TEXT NOT NULL DEFAULT 'unknown_needs_review'
                CHECK(side_effect_class IN ('read_only','unknown_needs_review','read_only_confirmed','mutation')),
            summary TEXT NOT NULL DEFAULT '',
            unit_id TEXT NOT NULL,
            ownership TEXT NOT NULL CHECK(ownership IN ('primary_owner','shared_ref','external_dep')),
            target_module_id TEXT NOT NULL,
            fan_in_modules INTEGER NOT NULL DEFAULT 1,
            evidence_tier TEXT NOT NULL CHECK(evidence_tier IN ('discovered','source_confirmed','runtime_validated','stale','blocked')),
            contract_hash TEXT NOT NULL,
            client_hint TEXT NULL,
            updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_cc_ops_unit ON cold_catalog_ops(unit_id, ownership);
        CREATE INDEX IF NOT EXISTS idx_cc_ops_conn_path ON cold_catalog_ops(connector_id, norm_path);

        CREATE TABLE IF NOT EXISTS cold_operation_provenances (
            op_id TEXT NOT NULL,
            source_id TEXT NOT NULL,
            source_kind TEXT NOT NULL,
            file_path TEXT NOT NULL,
            line INTEGER NOT NULL DEFAULT 1,
            symbol_name TEXT NULL,
            client_hint TEXT NULL,
            raw_url TEXT NOT NULL,
            PRIMARY KEY (op_id, source_id, file_path, line)
        );
        CREATE INDEX IF NOT EXISTS idx_cc_prov_source ON cold_operation_provenances(source_id, file_path);

        CREATE TABLE IF NOT EXISTS operation_schemas (
            op_id TEXT PRIMARY KEY,
            request_schema_json TEXT NOT NULL DEFAULT '{}',
            response_schema_json TEXT NOT NULL DEFAULT '{}',
            success_codes_json TEXT NOT NULL DEFAULT '["0","200"]',
            updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS unresolved_call_sites (
            site_id TEXT PRIMARY KEY,
            source_id TEXT NOT NULL,
            file_path TEXT NOT NULL,
            line INTEGER NOT NULL DEFAULT 1,
            raw_url TEXT NOT NULL,
            method TEXT NOT NULL DEFAULT 'UNKNOWN',
            style TEXT NOT NULL DEFAULT 'dynamic',
            reason TEXT NOT NULL DEFAULT '',
            updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_unresolved_source ON unresolved_call_sites(source_id, file_path);

        CREATE TABLE IF NOT EXISTS enrollment_proposals_cache (
            cache_key TEXT PRIMARY KEY,
            proposal_id TEXT NOT NULL,
            proposal_json TEXT NOT NULL,
            tool_trace_json TEXT NOT NULL DEFAULT '[]',
            revision INTEGER NOT NULL DEFAULT 1,
            tokens_used INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS enrolled_modules (
            module_id TEXT PRIMARY KEY,
            title TEXT NOT NULL,
            slug TEXT NOT NULL,
            object_id TEXT NOT NULL,
            primary_key TEXT NOT NULL DEFAULT 'id',
            source_globs_json TEXT NOT NULL DEFAULT '[]',
            connectors_json TEXT NOT NULL DEFAULT '[]',
            spec_json TEXT NOT NULL DEFAULT '{}',
            updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS dep_field_edges (
            capability_id TEXT NOT NULL,
            step_id TEXT NOT NULL,
            op_id TEXT NOT NULL,
            field_path TEXT NOT NULL,
            relation TEXT NOT NULL DEFAULT 'reads_field',
            bound_hash TEXT NOT NULL DEFAULT '',
            PRIMARY KEY (capability_id, step_id, op_id, field_path)
        );
        CREATE INDEX IF NOT EXISTS idx_dep_field_op ON dep_field_edges(op_id, field_path);
        "#,
    )
    .map_err(|e| format!("init cold catalog schema: {e}"))
}
