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

/// Idempotent schema migration for 005-frontend-skeleton-recognition:
/// - adds `sources.role` column (default `'auto'`)
/// - creates 8 recognition/BSG tables & indexes
pub(crate) fn init_recognition_schema(conn: &Connection) -> Result<(), String> {
    if !column_exists(conn, "sources", "role")? {
        conn.execute(
            "ALTER TABLE sources ADD COLUMN role TEXT NOT NULL DEFAULT 'auto' CHECK(role IN ('auto','structure','contract','knowledge','tooling'))",
            [],
        )
        .map_err(|e| format!("alter sources add role: {e}"))?;
    }

    conn.execute_batch(
        r#"
        CREATE TABLE IF NOT EXISTS file_inventory (
            source_id TEXT NOT NULL,
            file_path TEXT NOT NULL,
            ext TEXT NOT NULL DEFAULT '',
            language TEXT NOT NULL DEFAULT 'unknown',
            extractor TEXT NOT NULL CHECK(extractor IN ('ast_ts','ast_tsx','sfc','ast_java','ast_go','text_fallback','none')),
            status TEXT NOT NULL CHECK(status IN ('parsed','text_fallback','excluded','failed')),
            reason TEXT NOT NULL DEFAULT '',
            decided_by TEXT NOT NULL CHECK(decided_by IN ('extension','content','project_config','user_rule')),
            PRIMARY KEY (source_id, file_path)
        );
        CREATE INDEX IF NOT EXISTS idx_file_inv_status ON file_inventory(source_id, status);
        CREATE INDEX IF NOT EXISTS idx_file_inv_ext ON file_inventory(source_id, ext);

        CREATE TABLE IF NOT EXISTS file_imports (
            source_id TEXT NOT NULL,
            from_file TEXT NOT NULL,
            specifier TEXT NOT NULL,
            to_file TEXT NULL,
            imported_names TEXT NOT NULL DEFAULT '[]',
            kind TEXT NOT NULL CHECK(kind IN ('static','dynamic_import','require','require_async')),
            line INTEGER NOT NULL DEFAULT 1,
            PRIMARY KEY (source_id, from_file, specifier, line)
        );
        CREATE INDEX IF NOT EXISTS idx_file_imports_to ON file_imports(source_id, to_file);

        CREATE TABLE IF NOT EXISTS call_sites (
            site_id TEXT PRIMARY KEY,
            source_id TEXT NOT NULL,
            file_path TEXT NOT NULL,
            line INTEGER NOT NULL DEFAULT 1,
            enclosing_symbol_id TEXT NULL,
            raw_method TEXT NULL,
            method TEXT NOT NULL CHECK(method IN ('GET','POST','PUT','PATCH','DELETE','UNKNOWN')),
            raw_url TEXT NOT NULL,
            norm_path TEXT NULL,
            style TEXT NOT NULL CHECK(style IN ('object','member','fetch','text_fallback','dynamic')),
            confidence TEXT NOT NULL CHECK(confidence IN ('high','medium','low'))
        );
        CREATE INDEX IF NOT EXISTS idx_call_sites_file ON call_sites(source_id, file_path);
        CREATE INDEX IF NOT EXISTS idx_call_sites_op ON call_sites(method, norm_path);

        CREATE TABLE IF NOT EXISTS bsg_nodes (
            key TEXT PRIMARY KEY,
            kind TEXT NOT NULL CHECK(kind IN ('domain','module','feature','subpage','operation')),
            parent_key TEXT NULL,
            title TEXT NOT NULL,
            title_source TEXT NOT NULL CHECK(title_source IN ('route_title','route_name','router_file','directory','lexicon','heuristic','ai','manual')),
            confidence REAL NOT NULL DEFAULT 0.8,
            source_id TEXT NOT NULL,
            permission_key TEXT NULL,
            evidence_json TEXT NOT NULL DEFAULT '{}',
            updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_bsg_nodes_kind ON bsg_nodes(kind, source_id);
        CREATE INDEX IF NOT EXISTS idx_bsg_nodes_parent ON bsg_nodes(parent_key);

        CREATE TABLE IF NOT EXISTS bsg_edges (
            from_key TEXT NOT NULL,
            to_key TEXT NOT NULL,
            kind TEXT NOT NULL CHECK(kind IN ('contains','page_calls','ref','aligns_with','navigates_to')),
            confidence REAL NOT NULL DEFAULT 0.8,
            evidence_json TEXT NOT NULL DEFAULT '{}',
            PRIMARY KEY (from_key, to_key, kind)
        );
        CREATE INDEX IF NOT EXISTS idx_bsg_edges_to ON bsg_edges(to_key, kind);

        CREATE TABLE IF NOT EXISTS feature_operations (
            feature_key TEXT NOT NULL,
            op_key TEXT NOT NULL,
            relation TEXT NOT NULL CHECK(relation IN ('owned','ref')),
            call_count INTEGER NOT NULL DEFAULT 1,
            import_distance INTEGER NOT NULL DEFAULT 0,
            light_state TEXT NOT NULL DEFAULT 'dark' CHECK(light_state IN ('dark','warm','lit','released')),
            contract_status TEXT NOT NULL DEFAULT 'draft' CHECK(contract_status IN ('draft','confirmed')),
            contract_fact_id TEXT NULL,
            param_skeleton_json TEXT NOT NULL DEFAULT '[]',
            PRIMARY KEY (feature_key, op_key)
        );
        CREATE INDEX IF NOT EXISTS idx_feat_ops_op ON feature_operations(op_key, relation);

        CREATE TABLE IF NOT EXISTS node_knowledge_links (
            node_key TEXT NOT NULL,
            fact_id TEXT NOT NULL,
            score REAL NOT NULL DEFAULT 0.5,
            method TEXT NOT NULL CHECK(method IN ('path_proximity','fts','both')),
            PRIMARY KEY (node_key, fact_id)
        );
        CREATE INDEX IF NOT EXISTS idx_nkl_fact ON node_knowledge_links(fact_id);

        CREATE TABLE IF NOT EXISTS recognition_reports (
            report_id TEXT PRIMARY KEY,
            created_at TEXT NOT NULL,
            metrics_json TEXT NOT NULL
        );
        "#,
    )
    .map_err(|e| format!("init recognition schema: {e}"))?;

    if !column_exists(conn, "bsg_nodes", "permission_key")? {
        conn.execute("ALTER TABLE bsg_nodes ADD COLUMN permission_key TEXT NULL", [])
            .map_err(|e| format!("alter bsg_nodes add permission_key: {e}"))?;
    }
    Ok(())
}
