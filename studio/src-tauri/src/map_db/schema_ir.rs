//! Idempotent SQLite schema for Spec Kit 006 four-layer IR:
//! `business_objects`, `operations`, `capability_operations`, `runtime_receipts`, `dep_hypergraph`.

use rusqlite::Connection;

pub fn init_ir_schema(conn: &Connection) -> Result<(), String> {
    conn.execute_batch(
        r#"
        CREATE TABLE IF NOT EXISTS business_objects (
            object_id TEXT PRIMARY KEY,
            system_id TEXT NOT NULL,
            title TEXT NOT NULL,
            primary_key TEXT NOT NULL,
            state_field TEXT NULL,
            default_readback_op TEXT NULL,
            spec_hash TEXT NOT NULL,
            spec_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
        );

        CREATE TABLE IF NOT EXISTS operations (
            op_id TEXT PRIMARY KEY,
            connector_id TEXT NOT NULL,
            method TEXT NOT NULL,
            norm_path TEXT NOT NULL,
            encoding TEXT NOT NULL DEFAULT 'json',
            mutation INTEGER NOT NULL DEFAULT 0,
            success_codes_json TEXT NOT NULL DEFAULT '["0","200"]',
            contract_hash TEXT NOT NULL,
            evidence_tier TEXT NOT NULL CHECK(evidence_tier IN ('source_confirmed','runtime_validated','stale','blocked')),
            schema_json TEXT NOT NULL DEFAULT '{}',
            source_refs_json TEXT NOT NULL DEFAULT '[]',
            upstream_stale INTEGER NOT NULL DEFAULT 0,
            updated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_ops_method_path ON operations(method, norm_path);
        CREATE INDEX IF NOT EXISTS idx_ops_tier_stale ON operations(evidence_tier, upstream_stale);

        CREATE TABLE IF NOT EXISTS capability_operations (
            capability_id TEXT NOT NULL,
            object_id TEXT NOT NULL REFERENCES business_objects(object_id) ON DELETE RESTRICT,
            op_id TEXT NOT NULL REFERENCES operations(op_id) ON DELETE CASCADE,
            role TEXT NOT NULL CHECK(role IN ('query','stage','save','readback','gate')),
            PRIMARY KEY (capability_id, op_id, role)
        );
        CREATE INDEX IF NOT EXISTS idx_cap_ops_op ON capability_operations(op_id);
        CREATE INDEX IF NOT EXISTS idx_cap_ops_obj ON capability_operations(object_id);

        CREATE TABLE IF NOT EXISTS runtime_receipts (
            receipt_id TEXT PRIMARY KEY,
            op_id TEXT NOT NULL REFERENCES operations(op_id) ON DELETE CASCADE,
            capability_id TEXT NOT NULL,
            env TEXT NOT NULL CHECK(env IN ('dev','staging')),
            bound_contract_hash TEXT NOT NULL,
            bound_spec_hash TEXT NOT NULL,
            trace_digest TEXT NOT NULL,
            readback_matched INTEGER NOT NULL DEFAULT 0,
            matched_fields_json TEXT NOT NULL DEFAULT '[]',
            scrubbed_summary_json TEXT NOT NULL,
            validated_at TEXT NOT NULL
        );
        CREATE INDEX IF NOT EXISTS idx_receipts_cap_op ON runtime_receipts(capability_id, op_id, validated_at DESC);

        CREATE TABLE IF NOT EXISTS dep_hypergraph (
            from_kind TEXT NOT NULL CHECK(from_kind IN ('code_symbol','operation','capability','runtime_evidence')),
            from_id TEXT NOT NULL,
            to_kind TEXT NOT NULL CHECK(to_kind IN ('code_symbol','operation','capability','runtime_evidence')),
            to_id TEXT NOT NULL,
            relation TEXT NOT NULL CHECK(relation IN ('implements','calls','depends_on','attests')),
            bound_hash TEXT NOT NULL,
            PRIMARY KEY (from_kind, from_id, to_kind, to_id, relation)
        );
        CREATE INDEX IF NOT EXISTS idx_dep_reverse ON dep_hypergraph(to_kind, to_id);
        "#,
    )
    .map_err(|e| format!("init map_db IR schema: {e}"))
}
