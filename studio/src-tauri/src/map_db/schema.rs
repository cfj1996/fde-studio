use rusqlite::Connection;
use std::fs;
use std::path::{Path, PathBuf};

pub struct MapDb {
    pub(crate) conn: Connection,
}

impl MapDb {
    pub fn db_path_for_pack(pack_dir: &Path) -> PathBuf {
        pack_dir.join(".fde").join("index.sqlite")
    }

    pub fn open_for_pack(pack_dir: &Path) -> Result<Self, String> {
        let path = Self::db_path_for_pack(pack_dir);
        Self::open(&path)
    }

    pub fn open(db_path: &Path) -> Result<Self, String> {
        if let Some(parent) = db_path.parent() {
            fs::create_dir_all(parent)
                .map_err(|e| format!("create sqlite dir '{}': {e}", parent.display()))?;
        }
        let conn = Connection::open(db_path)
            .map_err(|e| format!("open sqlite '{}': {e}", db_path.display()))?;
        let db = Self { conn };
        db.init_schema()?;
        Ok(db)
    }

    pub fn open_in_memory() -> Result<Self, String> {
        let conn = Connection::open_in_memory()
            .map_err(|e| format!("open in-memory sqlite: {e}"))?;
        let db = Self { conn };
        db.init_schema()?;
        Ok(db)
    }

    pub fn conn(&self) -> &Connection {
        &self.conn
    }

    pub fn conn_mut(&mut self) -> &mut Connection {
        &mut self.conn
    }

    fn init_schema(&self) -> Result<(), String> {
        self.conn
            .execute_batch(
                r#"
                PRAGMA journal_mode = WAL;
                PRAGMA synchronous = NORMAL;
                PRAGMA foreign_keys = ON;
                PRAGMA temp_store = MEMORY;
                PRAGMA cache_size = -32000;

                CREATE TABLE IF NOT EXISTS sources (
                    source_id TEXT PRIMARY KEY,
                    kind TEXT NOT NULL CHECK(kind IN ('openapi','mcp_dev','code_repo','doc_file','image','pack_kb','global_kb_ref')),
                    name TEXT NOT NULL,
                    locator TEXT NOT NULL,
                    digest TEXT NOT NULL,
                    base_revision INTEGER NULL,
                    status TEXT NOT NULL CHECK(status IN ('ready','indexing','paused','error')),
                    error_message TEXT NULL,
                    fact_count INTEGER NOT NULL DEFAULT 0,
                    last_synced_at TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS source_facts (
                    fact_id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL REFERENCES sources(source_id) ON DELETE CASCADE,
                    fact_type TEXT NOT NULL CHECK(fact_type IN ('endpoint','rpc_method','mcp_tool','mcp_resource','rule_chunk','table_dict','visual_flow','ui_form_hint','entity_schema')),
                    title TEXT NOT NULL,
                    anchor TEXT NULL,
                    digest TEXT NOT NULL,
                    payload_json TEXT NOT NULL,
                    mapped_count INTEGER NOT NULL DEFAULT 0,
                    ignored INTEGER NOT NULL DEFAULT 0
                );
                CREATE INDEX IF NOT EXISTS idx_facts_source ON source_facts(source_id);
                CREATE INDEX IF NOT EXISTS idx_facts_unmapped ON source_facts(mapped_count, ignored);
                CREATE INDEX IF NOT EXISTS idx_facts_type ON source_facts(fact_type);

                CREATE TABLE IF NOT EXISTS map_nodes (
                    rowid_num INTEGER PRIMARY KEY AUTOINCREMENT,
                    node_id TEXT UNIQUE NOT NULL,
                    parent_id TEXT NULL,
                    level INTEGER NOT NULL CHECK(level IN (0,1,2)),
                    domain_id TEXT NOT NULL,
                    title TEXT NOT NULL,
                    subtitle TEXT NULL,
                    light_state TEXT NOT NULL CHECK(light_state IN ('dark','warm','lit','released')),
                    excluded INTEGER NOT NULL DEFAULT 0,
                    origin TEXT NOT NULL CHECK(origin IN ('extracted','ai_draft','manual')),
                    review_status TEXT NOT NULL CHECK(review_status IN ('unreviewed','reviewed')),
                    locked_fields TEXT NOT NULL DEFAULT '[]',
                    missing_json TEXT NOT NULL DEFAULT '[]',
                    missing_count INTEGER NOT NULL DEFAULT 0,
                    fact_count INTEGER NOT NULL DEFAULT 0,
                    lit_child_count INTEGER NOT NULL DEFAULT 0,
                    total_child_count INTEGER NOT NULL DEFAULT 0,
                    x REAL NOT NULL,
                    y REAL NOT NULL,
                    w REAL NOT NULL,
                    h REAL NOT NULL,
                    last_released_version TEXT NULL,
                    updated_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_nodes_parent_level ON map_nodes(parent_id, level);
                CREATE INDEX IF NOT EXISTS idx_nodes_domain_state ON map_nodes(domain_id, light_state);
                CREATE INDEX IF NOT EXISTS idx_nodes_level_state ON map_nodes(level, light_state);
                CREATE INDEX IF NOT EXISTS idx_nodes_level_excl_state ON map_nodes(level, excluded, light_state);
                CREATE INDEX IF NOT EXISTS idx_nodes_problems_cover ON map_nodes(domain_id, node_id, missing_count, review_status) WHERE level = 2 AND excluded = 0 AND missing_count > 0;
                CREATE INDEX IF NOT EXISTS idx_nodes_problems_cfg ON map_nodes(missing_count) WHERE level = 2 AND excluded = 0 AND missing_count > 0 AND NOT (missing_count = 1 AND instr(missing_json, '"UNREVIEWED_CHANGES"') > 0);
                CREATE INDEX IF NOT EXISTS idx_nodes_problems_rev ON map_nodes(missing_count) WHERE level = 2 AND excluded = 0 AND missing_count = 1 AND instr(missing_json, '"UNREVIEWED_CHANGES"') > 0;
                CREATE INDEX IF NOT EXISTS idx_nodes_unreleased_lit ON map_nodes(level) WHERE level = 2 AND excluded = 0 AND light_state = 'lit' AND last_released_version IS NULL;
                CREATE INDEX IF NOT EXISTS idx_nodes_problems_by_domain ON map_nodes(domain_id) WHERE level = 2 AND excluded = 0 AND missing_count > 0;
                CREATE INDEX IF NOT EXISTS idx_nodes_problems_by_parent ON map_nodes(domain_id, parent_id) WHERE level = 2 AND excluded = 0 AND missing_count > 0;
                CREATE INDEX IF NOT EXISTS idx_nodes_legacy_unreviewed ON map_nodes(level) WHERE level = 2 AND excluded = 0 AND review_status = 'unreviewed' AND light_state = 'warm' AND missing_count = 0;

                CREATE VIRTUAL TABLE IF NOT EXISTS map_nodes_rtree USING rtree(
                    id, min_x, max_x, min_y, max_y
                );

                CREATE TABLE IF NOT EXISTS map_edges (
                    edge_id TEXT PRIMARY KEY,
                    source_node_id TEXT NOT NULL,
                    target_node_id TEXT NOT NULL,
                    edge_kind TEXT NOT NULL CHECK(edge_kind IN ('handoff','dependency','domain_agg','module_agg')),
                    level INTEGER NOT NULL CHECK(level IN (0,1,2)),
                    weight REAL NOT NULL DEFAULT 1.0,
                    meta_json TEXT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_edges_level_source ON map_edges(level, source_node_id);
                CREATE INDEX IF NOT EXISTS idx_edges_level_target ON map_edges(level, target_node_id);

                CREATE TABLE IF NOT EXISTS node_fact_links (
                    node_id TEXT NOT NULL,
                    fact_id TEXT NOT NULL,
                    role TEXT NOT NULL CHECK(role IN ('query','save','readback','rule','visual_ref')),
                    PRIMARY KEY (node_id, fact_id, role)
                );
                CREATE INDEX IF NOT EXISTS idx_nfl_fact ON node_fact_links(fact_id);

                CREATE VIRTUAL TABLE IF NOT EXISTS search_fts USING fts5(
                    entity_type,
                    entity_id,
                    domain_id,
                    title,
                    body,
                    tokenize='trigram'
                );

                CREATE TABLE IF NOT EXISTS change_proposals (
                    proposal_id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL,
                    domain_id TEXT NOT NULL,
                    kind TEXT NOT NULL CHECK(kind IN ('added','modified','removed','conflict')),
                    target_type TEXT NOT NULL,
                    target_id TEXT NOT NULL,
                    field_path TEXT NULL,
                    summary TEXT NOT NULL,
                    before_json TEXT NULL,
                    proposed_json TEXT NULL,
                    manual_locked INTEGER NOT NULL DEFAULT 0,
                    status TEXT NOT NULL CHECK(status IN ('pending','accepted','rejected')),
                    created_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_proposals_status_domain ON change_proposals(status, domain_id);

                CREATE TABLE IF NOT EXISTS ingestion_jobs (
                    job_id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL,
                    status TEXT NOT NULL CHECK(status IN ('queued','running','paused','completed','cancelled','failed')),
                    processed_items INTEGER NOT NULL DEFAULT 0,
                    total_items INTEGER NOT NULL DEFAULT 0,
                    cursor_json TEXT NULL,
                    error_message TEXT NULL,
                    updated_at TEXT NOT NULL
                );

                CREATE TABLE IF NOT EXISTS code_files (
                    source_id TEXT NOT NULL,
                    file_path TEXT NOT NULL,
                    language TEXT NOT NULL,
                    sha256 TEXT NOT NULL,
                    size_bytes INTEGER NOT NULL DEFAULT 0,
                    mtime_nanos TEXT NOT NULL DEFAULT '0',
                    updated_at TEXT NOT NULL,
                    PRIMARY KEY (source_id, file_path)
                );
                CREATE INDEX IF NOT EXISTS idx_code_files_source ON code_files(source_id);

                CREATE TABLE IF NOT EXISTS code_symbols (
                    symbol_id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL,
                    file_path TEXT NOT NULL,
                    language TEXT NOT NULL,
                    kind TEXT NOT NULL CHECK(kind IN ('file','class','interface','struct','method','function','route','dto','entity')),
                    name TEXT NOT NULL,
                    qualified_name TEXT NOT NULL,
                    signature TEXT NOT NULL DEFAULT '',
                    http_method TEXT NULL,
                    http_path TEXT NULL,
                    start_line INTEGER NOT NULL DEFAULT 1,
                    end_line INTEGER NOT NULL DEFAULT 1,
                    in_degree INTEGER NOT NULL DEFAULT 0,
                    meta_json TEXT NOT NULL DEFAULT '{}'
                );
                CREATE INDEX IF NOT EXISTS idx_code_symbols_file ON code_symbols(file_path);
                CREATE INDEX IF NOT EXISTS idx_code_symbols_name ON code_symbols(name);
                CREATE INDEX IF NOT EXISTS idx_code_symbols_route ON code_symbols(http_method, http_path);

                CREATE TABLE IF NOT EXISTS code_edges (
                    edge_id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL,
                    file_path TEXT NOT NULL,
                    from_symbol_id TEXT NOT NULL,
                    to_symbol_id TEXT NULL,
                    target_name TEXT NOT NULL,
                    target_qualifier TEXT NULL,
                    edge_kind TEXT NOT NULL CHECK(edge_kind IN ('EXPOSES_HTTP','FILE_IMPORTS','IMPLEMENTS','METHOD_USES_TYPE','CALLS','ALIGNS_WITH')),
                    confidence TEXT NOT NULL CHECK(confidence IN ('high','low','verified','rejected')),
                    reason TEXT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_code_edges_file ON code_edges(file_path);
                CREATE INDEX IF NOT EXISTS idx_code_edges_from ON code_edges(from_symbol_id, confidence);
                CREATE INDEX IF NOT EXISTS idx_code_edges_to ON code_edges(to_symbol_id, confidence);
                CREATE INDEX IF NOT EXISTS idx_code_edges_conf ON code_edges(confidence);

                CREATE TABLE IF NOT EXISTS source_alignments (
                    alignment_id TEXT PRIMARY KEY,
                    symbol_id TEXT NOT NULL,
                    fact_id TEXT NOT NULL,
                    http_method TEXT NOT NULL,
                    normalized_path TEXT NOT NULL,
                    confidence TEXT NOT NULL DEFAULT 'high',
                    created_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_align_symbol ON source_alignments(symbol_id);
                CREATE INDEX IF NOT EXISTS idx_align_fact ON source_alignments(fact_id);
                "#,
            )
            .map_err(|e| format!("init map_db schema: {e}"))?;
        super::schema_recognition::init_recognition_schema(&self.conn)?;
        super::schema_ir::init_ir_schema(&self.conn)?;
        super::schema_cold_catalog::init_cold_catalog_schema(&self.conn)?;
        Ok(())
    }
}
