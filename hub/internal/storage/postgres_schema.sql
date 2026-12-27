-- Enterprise Hub Greenfield PostgreSQL Schema
-- Spec references: §3.2 (Two-Layer Assets), §3.5 (Zero Business RBAC Role Table),
-- §6.3 (Version Pinning & Non-Idempotent Locks), §6.5 (Envelope-Encrypted Connector Secrets),
-- §6.8 (Monthly-Partitioned Append-Only Compliance Audit with trace_id & PII Sanitization).

-- 1. Layer-1 Reusable System Connectors (secrets stored ONLY as AES-256-GCM encrypted envelopes).
CREATE TABLE IF NOT EXISTS system_connectors (
    connector_id        TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    env                 TEXT NOT NULL CHECK (env IN ('dev', 'staging', 'prod')),
    base_url            TEXT NOT NULL,
    auth_mode           TEXT NOT NULL CHECK (auth_mode IN ('oauth_obo', 'hub_signed_header', 'service_account')),
    -- EncryptedEnvelope JSON: {"key_version":"...","alg":"AES-256-GCM","wrapped_dek":"...","ciphertext":"..."}
    secret_envelope     JSONB NOT NULL DEFAULT '{}'::jsonb,
    key_version         TEXT NOT NULL DEFAULT '',
    permission_provider JSONB NOT NULL DEFAULT '{}'::jsonb,
    resilience          JSONB NOT NULL DEFAULT '{}'::jsonb,
    endpoints           JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_system_connectors_env ON system_connectors (env);

-- 2. Layer-2 Installed FDE Business Packs (versioned, environment-locked, multi-version read-only retention).
CREATE TABLE IF NOT EXISTS installed_packs (
    pack_id         TEXT NOT NULL,
    version         TEXT NOT NULL,
    namespace       TEXT NOT NULL,
    env             TEXT NOT NULL CHECK (env IN ('dev', 'staging', 'prod')),
    status          TEXT NOT NULL CHECK (status IN ('active', 'canary', 'inactive', 'rolled_back')),
    pack_manifest   JSONB NOT NULL,
    pack_yaml       TEXT NOT NULL,
    checksum_sha256 TEXT NOT NULL,
    rollout_policy  JSONB NOT NULL DEFAULT '{}'::jsonb,
    installed_by    TEXT NOT NULL,
    installed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (pack_id, version)
);

CREATE INDEX IF NOT EXISTS idx_installed_packs_namespace_status ON installed_packs (namespace, status);
CREATE INDEX IF NOT EXISTS idx_installed_packs_env ON installed_packs (env);

-- 3. Legacy System Employee ID Mappings (used by hub_signed_header Mode 2 downstream delegation).
CREATE TABLE IF NOT EXISTS user_mappings (
    user_id        TEXT NOT NULL,
    connector_id   TEXT NOT NULL REFERENCES system_connectors(connector_id) ON DELETE CASCADE,
    legacy_user_id TEXT NOT NULL,
    site_id        TEXT NOT NULL DEFAULT '',
    updated_by     TEXT NOT NULL DEFAULT '',
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, connector_id)
);

CREATE INDEX IF NOT EXISTS idx_user_mappings_legacy_user ON user_mappings (connector_id, legacy_user_id);

-- 4. Platform Operations Admins ONLY (ZERO business RBAC role table per spec §3.5).
-- Business capability permissions are federated live from each legacy system's getUserPermissions API.
CREATE TABLE IF NOT EXISTS platform_admins (
    user_id      TEXT PRIMARY KEY,
    display_name TEXT NOT NULL DEFAULT '',
    role         TEXT NOT NULL CHECK (role IN ('platform_admin', 'auditor', 'operator')),
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 5. Two-Phase Approval Change Plans (version-pinned, frozen read-only snapshot, Diff, at-most-once dispatch).
CREATE TABLE IF NOT EXISTS change_plans (
    change_id           TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL,
    namespace           TEXT NOT NULL,
    pack_id             TEXT NOT NULL,
    pack_version        TEXT NOT NULL,
    surface_id          TEXT NOT NULL DEFAULT '',
    surface_version     TEXT NOT NULL DEFAULT '',
    capability_id       TEXT NOT NULL,
    actor_id            TEXT NOT NULL,
    approver_route      TEXT NOT NULL,
    site_id             TEXT NOT NULL DEFAULT '',
    business_object_key TEXT NOT NULL DEFAULT '',
    idempotent          BOOLEAN NOT NULL DEFAULT FALSE,
    status              TEXT NOT NULL CHECK (status IN (
        'pending_approval',
        'dispatching',
        'executed',
        'rejected',
        'manual_review',
        'resolved',
        'expired',
        'failed'
    )),
    dispatched          BOOLEAN NOT NULL DEFAULT FALSE,
    dispatched_at       TIMESTAMPTZ,
    frozen_snapshot     JSONB NOT NULL,
    diff                JSONB NOT NULL,
    approval_url        TEXT NOT NULL DEFAULT '',
    trace_id            TEXT NOT NULL DEFAULT '',
    write_result        JSONB,
    readback            JSONB,
    decided_by          TEXT NOT NULL DEFAULT '',
    decision_reason     TEXT NOT NULL DEFAULT '',
    decided_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at          TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_change_plans_pending_route ON change_plans (approver_route, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_plans_actor_history ON change_plans (actor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_change_plans_business_object ON change_plans (business_object_key, status);
CREATE INDEX IF NOT EXISTS idx_change_plans_workspace ON change_plans (workspace_id);

-- 6. Non-Idempotent Business Object Locks (prevents duplicate staging while a change is in manual_review).
CREATE TABLE IF NOT EXISTS business_object_locks (
    business_object_key TEXT PRIMARY KEY,
    change_id           TEXT NOT NULL REFERENCES change_plans(change_id) ON DELETE RESTRICT,
    namespace           TEXT NOT NULL,
    capability_id       TEXT NOT NULL,
    reason              TEXT NOT NULL,
    locked_by           TEXT NOT NULL,
    locked_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lock_token          TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_business_object_locks_change ON business_object_locks (change_id);

-- 7. Monthly-Partitioned Append-Only Compliance Audit Records (PII-sanitized before insert, traceable via trace_id).
CREATE TABLE IF NOT EXISTS audit_records (
    audit_id            TEXT NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    trace_id            TEXT NOT NULL,
    namespace           TEXT NOT NULL,
    pack_id             TEXT NOT NULL DEFAULT '',
    pack_version        TEXT NOT NULL DEFAULT '',
    capability_id       TEXT NOT NULL DEFAULT '',
    change_id           TEXT NOT NULL DEFAULT '',
    workspace_id        TEXT NOT NULL DEFAULT '',
    actor_id            TEXT NOT NULL,
    approver_id         TEXT NOT NULL DEFAULT '',
    action              TEXT NOT NULL,
    outcome             TEXT NOT NULL,
    business_object_key TEXT NOT NULL DEFAULT '',
    sanitized_payload   JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (audit_id, created_at)
) PARTITION BY RANGE (created_at);

CREATE INDEX IF NOT EXISTS idx_audit_records_trace_id ON audit_records (trace_id);
CREATE INDEX IF NOT EXISTS idx_audit_records_change_id ON audit_records (change_id);
CREATE INDEX IF NOT EXISTS idx_audit_records_actor_created ON audit_records (actor_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_records_namespace_created ON audit_records (namespace, created_at DESC);

-- Initial monthly partitions + fallback default partition (additional months provisioned by ops automation).
CREATE TABLE IF NOT EXISTS audit_records_2026_12 PARTITION OF audit_records
    FOR VALUES FROM ('2026-12-01 00:00:00+00') TO ('2027-01-01 00:00:00+00');

CREATE TABLE IF NOT EXISTS audit_records_2027_01 PARTITION OF audit_records
    FOR VALUES FROM ('2027-01-01 00:00:00+00') TO ('2027-02-01 00:00:00+00');

CREATE TABLE IF NOT EXISTS audit_records_default PARTITION OF audit_records DEFAULT;

-- Enforce append-only immutability on audit_records (blocks UPDATE and DELETE at the database layer).
CREATE OR REPLACE FUNCTION prevent_audit_record_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_records is strictly append-only; % is forbidden', TG_OP;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_audit_records_immutable ON audit_records;
CREATE TRIGGER trg_audit_records_immutable
    BEFORE UPDATE OR DELETE ON audit_records
    FOR EACH ROW EXECUTE FUNCTION prevent_audit_record_mutation();
