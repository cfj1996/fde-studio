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
    role         TEXT NOT NULL CHECK (role IN ('platform_admin', 'auditor', 'operator', 'pack_submitter')),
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

-- 8. FDE Studio Draft Pack Submissions (pending Admin Console review & formal Semver stamping).
CREATE TABLE IF NOT EXISTS pack_submissions (
    submission_id      TEXT PRIMARY KEY,
    pack_id            TEXT NOT NULL,
    namespace          TEXT NOT NULL,
    draft_version      TEXT NOT NULL DEFAULT '0.0.0-draft',
    status             TEXT NOT NULL CHECK (status IN ('pending_review', 'approved', 'rejected')),
    submitted_by       TEXT NOT NULL,
    submitted_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    change_notes       TEXT NOT NULL DEFAULT '',
    archive_sha256     TEXT NOT NULL,
    archive_size_bytes BIGINT NOT NULL DEFAULT 0,
    archive_bytes      BYTEA,
    pack_json          JSONB NOT NULL DEFAULT '{}'::jsonb,
    widgets_json       JSONB NOT NULL DEFAULT '[]'::jsonb,
    simulation_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    knowledge_conflicts JSONB NOT NULL DEFAULT '[]'::jsonb,
    formal_version     TEXT NOT NULL DEFAULT '',
    target_env         TEXT NOT NULL DEFAULT '',
    reviewed_by        TEXT NOT NULL DEFAULT '',
    review_reason      TEXT NOT NULL DEFAULT '',
    reviewed_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_pack_submissions_status_submitted ON pack_submissions (status, submitted_at DESC);
CREATE INDEX IF NOT EXISTS idx_pack_submissions_pack_id ON pack_submissions (pack_id, submitted_at DESC);

-- 9. Independent Governed Rule KB Documents (decoupled from BusinessPack code versions & rollbacks).
CREATE TABLE IF NOT EXISTS rule_documents (
    doc_id               TEXT PRIMARY KEY,
    title                TEXT NOT NULL DEFAULT '',
    revision             INTEGER NOT NULL DEFAULT 1,
    content              TEXT NOT NULL DEFAULT '',
    required_permissions JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    anchors              JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_pack_id       TEXT NOT NULL DEFAULT '',
    updated_by           TEXT NOT NULL DEFAULT '',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    search_tsv           TSVECTOR GENERATED ALWAYS AS (
        to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, ''))
    ) STORED
);

CREATE INDEX IF NOT EXISTS idx_rule_documents_search_tsv ON rule_documents USING GIN (search_tsv);
CREATE INDEX IF NOT EXISTS idx_rule_documents_entities ON rule_documents USING GIN (linked_entities);
CREATE INDEX IF NOT EXISTS idx_rule_documents_capabilities ON rule_documents USING GIN (linked_capabilities);

-- 10. Immutable Rule KB Revision Audit History.
CREATE TABLE IF NOT EXISTS rule_document_revisions (
    doc_id               TEXT NOT NULL REFERENCES rule_documents(doc_id) ON DELETE CASCADE,
    revision             INTEGER NOT NULL,
    title                TEXT NOT NULL DEFAULT '',
    content              TEXT NOT NULL DEFAULT '',
    required_permissions JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    anchors              JSONB NOT NULL DEFAULT '[]'::jsonb,
    source               TEXT NOT NULL DEFAULT 'online_hot_edit',
    change_note          TEXT NOT NULL DEFAULT '',
    updated_by           TEXT NOT NULL DEFAULT '',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (doc_id, revision)
);

-- 11. Hosted Precompiled CustomWidgetSlot Bundles (served with zero-network CSP + SHA-256 SRI).
CREATE TABLE IF NOT EXISTS widget_bundles (
    pack_id         TEXT NOT NULL,
    version         TEXT NOT NULL,
    slot_id         TEXT NOT NULL,
    bundle_js       BYTEA NOT NULL,
    sri_hash        TEXT NOT NULL,
    gzip_size_bytes INTEGER NOT NULL DEFAULT 0,
    uploaded_by     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (pack_id, version, slot_id)
);

-- 12. Signed Hub-to-Studio Compliance Policies (e.g., offline-enforced allow_personal_byo_key ban).
CREATE TABLE IF NOT EXISTS studio_policies (
    policy_id              TEXT PRIMARY KEY DEFAULT 'default',
    allow_personal_byo_key BOOLEAN NOT NULL DEFAULT TRUE,
    signature              TEXT NOT NULL DEFAULT '',
    updated_by             TEXT NOT NULL DEFAULT '',
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

