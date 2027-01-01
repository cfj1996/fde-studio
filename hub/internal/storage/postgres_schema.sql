-- Enterprise Hub Greenfield PostgreSQL Schema
-- Spec references: §3.2 (Two-Layer Assets), §3.5 (Zero Business RBAC Role Table),
-- §6.3 (Version Pinning & Non-Idempotent Locks), §6.5 (Envelope-Encrypted Connector Secrets),
-- §6.8 (Monthly-Partitioned Append-Only Compliance Audit with trace_id & PII Sanitization).

-- 1. Layer-1 Reusable System Connectors (secrets stored ONLY as AES-256-GCM encrypted envelopes).
CREATE TABLE IF NOT EXISTS system_connectors (
    tenant_id           TEXT NOT NULL DEFAULT 'default',
    connector_id        TEXT NOT NULL,
    name                TEXT NOT NULL,
    env                 TEXT NOT NULL CHECK (env IN ('dev', 'staging', 'prod')),
    connector_kind      TEXT NOT NULL DEFAULT 'http_api',
    base_url            TEXT NOT NULL,
    auth_mode           TEXT NOT NULL CHECK (auth_mode IN ('oauth_obo', 'hub_signed_header', 'service_account')),
    -- EncryptedEnvelope JSON: {"key_version":"...","alg":"AES-256-GCM","wrapped_dek":"...","ciphertext":"..."}
    secret_envelope     JSONB NOT NULL DEFAULT '{}'::jsonb,
    key_version         TEXT NOT NULL DEFAULT '',
    permission_provider JSONB NOT NULL DEFAULT '{}'::jsonb,
    resilience          JSONB NOT NULL DEFAULT '{}'::jsonb,
    endpoints           JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, env, connector_id)
);

CREATE INDEX IF NOT EXISTS idx_system_connectors_env ON system_connectors (env);

-- 2. Layer-2 Installed FDE Business Packs (versioned, environment-locked, multi-version read-only retention).
CREATE TABLE IF NOT EXISTS installed_packs (
    tenant_id       TEXT NOT NULL DEFAULT 'default',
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
    PRIMARY KEY (tenant_id, env, pack_id, version)
);

CREATE INDEX IF NOT EXISTS idx_installed_packs_namespace_status ON installed_packs (namespace, status);
CREATE INDEX IF NOT EXISTS idx_installed_packs_env ON installed_packs (env);

-- 3. Legacy System Employee ID Mappings (used by hub_signed_header Mode 2 downstream delegation).
CREATE TABLE IF NOT EXISTS user_mappings (
    tenant_id      TEXT NOT NULL DEFAULT 'default',
    env            TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev', 'staging', 'prod')),
    user_id        TEXT NOT NULL,
    connector_id   TEXT NOT NULL,
    legacy_user_id TEXT NOT NULL,
    site_id        TEXT NOT NULL DEFAULT '',
    updated_by     TEXT NOT NULL DEFAULT '',
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, env, user_id, connector_id),
    CONSTRAINT fk_user_mappings_connector
        FOREIGN KEY (tenant_id, env, connector_id)
        REFERENCES system_connectors(tenant_id, env, connector_id)
        ON DELETE CASCADE
);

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

-- 9. Independent Governed Rule KB Documents (multi-tenant composite PK, decoupled from BusinessPack code versions & rollbacks).
CREATE TABLE IF NOT EXISTS rule_documents (
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    doc_id               TEXT NOT NULL,
    scope                TEXT NOT NULL DEFAULT 'global' CHECK (scope IN ('global', 'pack')),
    category             TEXT NOT NULL DEFAULT 'general',
    override_policy      TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable')),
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
    ) STORED,
    PRIMARY KEY (tenant_id, doc_id)
);

-- 10. Immutable Rule KB Revision Audit History.
CREATE TABLE IF NOT EXISTS rule_document_revisions (
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    doc_id               TEXT NOT NULL,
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
    PRIMARY KEY (tenant_id, doc_id, revision),
    CONSTRAINT fk_rule_document_revisions_doc
        FOREIGN KEY (tenant_id, doc_id)
        REFERENCES rule_documents(tenant_id, doc_id)
        ON DELETE CASCADE
);

-- Idempotent upgrade path for pre-004 databases.
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'global';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'general';
ALTER TABLE rule_documents ADD COLUMN IF NOT EXISTS override_policy TEXT NOT NULL DEFAULT 'overridable';
ALTER TABLE rule_document_revisions ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';

DO $$
DECLARE
    doc_pk_cols TEXT;
    rev_pk_cols TEXT;
    pk_name     TEXT;
    fk_rec      RECORD;
BEGIN
    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO doc_pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'rule_documents'::regclass AND c.contype = 'p';

    IF doc_pk_cols IS DISTINCT FROM 'tenant_id,doc_id' THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'rule_document_revisions'::regclass
               AND confrelid = 'rule_documents'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'rule_documents'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE rule_documents DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE rule_documents ADD CONSTRAINT rule_documents_pkey PRIMARY KEY (tenant_id, doc_id);
    END IF;

    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO rev_pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'rule_document_revisions'::regclass AND c.contype = 'p';

    IF rev_pk_cols IS DISTINCT FROM 'tenant_id,doc_id,revision' THEN
        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'rule_document_revisions'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE rule_document_revisions ADD CONSTRAINT rule_document_revisions_pkey PRIMARY KEY (tenant_id, doc_id, revision);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'rule_document_revisions'::regclass
           AND conname = 'fk_rule_document_revisions_doc'
           AND contype = 'f'
    ) THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'rule_document_revisions'::regclass
               AND confrelid = 'rule_documents'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE rule_document_revisions DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        ALTER TABLE rule_document_revisions
            ADD CONSTRAINT fk_rule_document_revisions_doc
            FOREIGN KEY (tenant_id, doc_id)
            REFERENCES rule_documents(tenant_id, doc_id)
            ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_rule_documents_search_tsv ON rule_documents USING GIN (search_tsv);
CREATE INDEX IF NOT EXISTS idx_rule_documents_entities ON rule_documents USING GIN (linked_entities);
CREATE INDEX IF NOT EXISTS idx_rule_documents_capabilities ON rule_documents USING GIN (linked_capabilities);
CREATE INDEX IF NOT EXISTS idx_rule_documents_tenant_scope_cat ON rule_documents (tenant_id, scope, category);

-- 10b. Company Global Knowledge Drafts (004_global_kb_drafts_and_policy.sql).
CREATE TABLE IF NOT EXISTS rule_document_drafts (
    draft_id             TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL,
    doc_id               TEXT NOT NULL,
    base_revision        INTEGER NOT NULL DEFAULT 0,
    title                TEXT NOT NULL,
    category             TEXT NOT NULL DEFAULT 'general',
    override_policy      TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable')),
    content              TEXT NOT NULL,
    required_permissions JSONB NOT NULL,
    data_scopes          JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_entities      JSONB NOT NULL DEFAULT '[]'::jsonb,
    linked_capabilities  JSONB NOT NULL DEFAULT '[]'::jsonb,
    change_note          TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    submitted_by         TEXT NOT NULL,
    submitted_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_by          TEXT,
    reviewed_at          TIMESTAMPTZ,
    review_comment       TEXT
);

CREATE INDEX IF NOT EXISTS idx_rule_document_drafts_tenant_status
    ON rule_document_drafts (tenant_id, status, submitted_at DESC);
CREATE INDEX IF NOT EXISTS idx_rule_document_drafts_tenant_doc
    ON rule_document_drafts (tenant_id, doc_id);

-- 11. Hosted Precompiled CustomWidgetSlot Bundles (served with zero-network CSP + SHA-256 SRI).
CREATE TABLE IF NOT EXISTS widget_bundles (
    tenant_id       TEXT NOT NULL DEFAULT 'default',
    env             TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev', 'staging', 'prod')),
    pack_id         TEXT NOT NULL,
    version         TEXT NOT NULL,
    slot_id         TEXT NOT NULL,
    bundle_js       BYTEA NOT NULL,
    sri_hash        TEXT NOT NULL,
    gzip_size_bytes INTEGER NOT NULL DEFAULT 0,
    uploaded_by     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, env, pack_id, version, slot_id)
);

-- 12. Signed Hub-to-Studio Compliance Policies (e.g., offline-enforced allow_personal_byo_key ban).
CREATE TABLE IF NOT EXISTS studio_policies (
    policy_id              TEXT PRIMARY KEY DEFAULT 'default',
    allow_personal_byo_key BOOLEAN NOT NULL DEFAULT TRUE,
    signature              TEXT NOT NULL DEFAULT '',
    updated_by             TEXT NOT NULL DEFAULT '',
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 13. Enterprise Organization Tree & Module Grants (merged from 001_initial_schema.sql).
CREATE TABLE IF NOT EXISTS org_nodes (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('company', 'bu', 'platform', 'team', 'user')),
    parent_id    TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
    legacy_roles JSONB,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_org_nodes_parent_id ON org_nodes (parent_id);

CREATE TABLE IF NOT EXISTS org_grants (
    grant_id    TEXT PRIMARY KEY,
    org_node_id TEXT NOT NULL REFERENCES org_nodes(id) ON DELETE CASCADE,
    module_id   TEXT NOT NULL,
    actions     JSONB NOT NULL,
    site_ids    JSONB NOT NULL,
    granted_by  TEXT NOT NULL,
    granted_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_org_grants_org_node_id ON org_grants (org_node_id);
CREATE INDEX IF NOT EXISTS idx_org_grants_module_id ON org_grants (module_id);

CREATE TABLE IF NOT EXISTS user_policy_epochs (
    user_id      TEXT PRIMARY KEY,
    policy_epoch INTEGER NOT NULL DEFAULT 0 CHECK (policy_epoch >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS kill_switches (
    rule_id    TEXT PRIMARY KEY,
    scope_type TEXT NOT NULL CHECK (scope_type IN ('system', 'module', 'site')),
    target_id  TEXT NOT NULL,
    mode       TEXT NOT NULL CHECK (mode IN ('readonly', 'disabled')),
    reason     TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kill_switches_scope_target ON kill_switches (scope_type, target_id);

-- 14. Tenant-Scoped Identity, Invitations, Developer Tokens, Access Requests & Sessions
--     (merged from 003_identity_accounts.sql; passwords as bcrypt, tokens as SHA-256 hex digests).
CREATE TABLE IF NOT EXISTS users (
    user_id       TEXT PRIMARY KEY,
    tenant_id     TEXT NOT NULL,
    email         TEXT NOT NULL,
    display_name  TEXT NOT NULL,
    password_hash TEXT,
    role          TEXT NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
    status        TEXT NOT NULL CHECK (status IN ('invited', 'active', 'disabled')) DEFAULT 'active',
    auth_source   TEXT NOT NULL CHECK (auth_source IN ('local', 'oidc', 'wecom', 'dingtalk', 'feishu')) DEFAULT 'local',
    external_sub  TEXT,
    org_node_id   TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, email)
);

CREATE INDEX IF NOT EXISTS idx_users_tenant_role ON users (tenant_id, role);
CREATE INDEX IF NOT EXISTS idx_users_tenant_status ON users (tenant_id, status);

CREATE TABLE IF NOT EXISTS user_invites (
    invite_id    TEXT PRIMARY KEY,
    tenant_id    TEXT NOT NULL,
    email        TEXT NOT NULL,
    display_name TEXT,
    role         TEXT NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
    org_node_id  TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    invited_by   TEXT NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    accepted_at  TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_invites_tenant ON user_invites (tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS developer_tokens (
    token_id     TEXT PRIMARY KEY,
    tenant_id    TEXT NOT NULL,
    user_id      TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    scopes       JSONB NOT NULL DEFAULT '["pack:submit","catalog:read"]'::jsonb,
    expires_at   TIMESTAMPTZ NOT NULL,
    last_used_at TIMESTAMPTZ,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_developer_tokens_user ON developer_tokens (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS access_requests (
    request_id        TEXT PRIMARY KEY,
    tenant_id         TEXT NOT NULL,
    user_id           TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    module_id         TEXT NOT NULL,
    requested_actions JSONB NOT NULL DEFAULT '["read"]'::jsonb,
    reason            TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')) DEFAULT 'pending',
    decided_by        TEXT,
    decided_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_access_requests_tenant_status ON access_requests (tenant_id, status);

CREATE TABLE IF NOT EXISTS user_sessions (
    session_id         TEXT PRIMARY KEY,
    family_id          TEXT NOT NULL,
    tenant_id          TEXT NOT NULL,
    user_id            TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    role               TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
    refresh_token_hash TEXT NOT NULL UNIQUE,
    device_name        TEXT,
    user_agent         TEXT,
    ip_addr            TEXT,
    last_active_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at         TIMESTAMPTZ NOT NULL,
    rotated_at         TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_sessions_family ON user_sessions (family_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_user_active
    ON user_sessions (user_id, revoked_at) WHERE revoked_at IS NULL;

-- One-time password reset tokens (SHA-256 digest ONLY, never plaintext).
CREATE TABLE IF NOT EXISTS password_reset_tokens (
    reset_id   TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL,
    user_id    TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    issued_by  TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_password_reset_tokens_tenant_user
    ON password_reset_tokens (tenant_id, user_id);

-- ============================================================================
-- Spec Kit 006: Full-Stack (tenant_id, env) Hard Isolation & CAP v1 Columns
-- ============================================================================
ALTER TABLE system_connectors ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE system_connectors ADD COLUMN IF NOT EXISTS connector_kind TEXT NOT NULL DEFAULT 'http_api';
CREATE INDEX IF NOT EXISTS idx_system_connectors_tenant_env ON system_connectors (tenant_id, env, connector_id);

ALTER TABLE installed_packs ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX IF NOT EXISTS idx_installed_packs_tenant_env ON installed_packs (tenant_id, env, pack_id, version);

ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS snapshot_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS review_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS review_json JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS revision_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS bound_pack_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE change_plans ADD COLUMN IF NOT EXISTS bound_spec_hash TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_change_plans_tenant_env_id ON change_plans (tenant_id, env, change_id);
CREATE INDEX IF NOT EXISTS idx_change_plans_tenant_env_obj ON change_plans (tenant_id, env, business_object_key, status);

ALTER TABLE business_object_locks ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE business_object_locks ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';
CREATE INDEX IF NOT EXISTS idx_business_object_locks_tenant_env ON business_object_locks (tenant_id, env, business_object_key);

ALTER TABLE audit_records ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE audit_records ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';
CREATE INDEX IF NOT EXISTS idx_audit_records_tenant_env_created ON audit_records (tenant_id, env, created_at DESC);

ALTER TABLE kill_switches ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE kill_switches ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';
CREATE INDEX IF NOT EXISTS idx_kill_switches_tenant_env ON kill_switches (tenant_id, env, scope_type, target_id);

ALTER TABLE pack_submissions ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
CREATE INDEX IF NOT EXISTS idx_pack_submissions_tenant_status ON pack_submissions (tenant_id, status, submitted_at DESC);

DO $$
DECLARE
    tbl TEXT;
    cname TEXT;
BEGIN
    FOREACH tbl IN ARRAY ARRAY['system_connectors','installed_packs','change_plans','business_object_locks','audit_records','kill_switches']
    LOOP
        cname := format('chk_%s_env_enum', tbl);
        IF NOT EXISTS (
            SELECT 1 FROM pg_constraint WHERE conrelid = tbl::regclass AND conname = cname
        ) THEN
            EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I CHECK (env IN (''dev'',''staging'',''prod''))', tbl, cname);
        END IF;
    END LOOP;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = 'system_connectors'::regclass AND conname = 'chk_system_connectors_kind_enum'
    ) THEN
        ALTER TABLE system_connectors
            ADD CONSTRAINT chk_system_connectors_kind_enum
            CHECK (connector_kind IN ('http_api','managed_mcp','wasm_extension'));
    END IF;
END $$;

-- ============================================================================
-- Spec Kit 007: Idempotent 4-Table Composite PK Upgrade
--   1. system_connectors(tenant_id, env, connector_id)
--   2. user_mappings(tenant_id, env, user_id, connector_id) + composite FK
--   3. installed_packs(tenant_id, env, pack_id, version)
--   4. widget_bundles(tenant_id, env, pack_id, version, slot_id)
-- ============================================================================
ALTER TABLE user_mappings ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE user_mappings ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';
ALTER TABLE widget_bundles ADD COLUMN IF NOT EXISTS tenant_id TEXT NOT NULL DEFAULT 'default';
ALTER TABLE widget_bundles ADD COLUMN IF NOT EXISTS env TEXT NOT NULL DEFAULT 'prod';

DO $$
DECLARE
    pk_cols TEXT;
    pk_name TEXT;
    fk_rec  RECORD;
BEGIN
    -- 1. Upgrade system_connectors PK to (tenant_id, env, connector_id)
    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'system_connectors'::regclass AND c.contype = 'p';

    IF pk_cols IS DISTINCT FROM 'tenant_id,env,connector_id' THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'user_mappings'::regclass
               AND confrelid = 'system_connectors'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE user_mappings DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'system_connectors'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE system_connectors DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE system_connectors
            ADD CONSTRAINT system_connectors_pkey PRIMARY KEY (tenant_id, env, connector_id);
    END IF;

    -- Backfill user_mappings (tenant_id, env) from matching system_connectors rows on upgraded pre-007 DBs.
    UPDATE user_mappings um
       SET tenant_id = sc.tenant_id,
           env = sc.env
      FROM system_connectors sc
     WHERE um.connector_id = sc.connector_id
       AND (um.tenant_id <> sc.tenant_id OR um.env <> sc.env)
       AND NOT EXISTS (
           SELECT 1 FROM system_connectors sc2
            WHERE sc2.tenant_id = um.tenant_id
              AND sc2.env = um.env
              AND sc2.connector_id = um.connector_id
       );

    -- 2. Upgrade user_mappings PK to (tenant_id, env, user_id, connector_id) + composite FK
    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'user_mappings'::regclass AND c.contype = 'p';

    IF pk_cols IS DISTINCT FROM 'tenant_id,env,user_id,connector_id' THEN
        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'user_mappings'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE user_mappings DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE user_mappings
            ADD CONSTRAINT user_mappings_pkey PRIMARY KEY (tenant_id, env, user_id, connector_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'user_mappings'::regclass
           AND conname = 'fk_user_mappings_connector'
           AND contype = 'f'
    ) THEN
        FOR fk_rec IN
            SELECT conname FROM pg_constraint
             WHERE conrelid = 'user_mappings'::regclass
               AND confrelid = 'system_connectors'::regclass
               AND contype = 'f'
        LOOP
            EXECUTE format('ALTER TABLE user_mappings DROP CONSTRAINT IF EXISTS %I', fk_rec.conname);
        END LOOP;

        ALTER TABLE user_mappings
            ADD CONSTRAINT fk_user_mappings_connector
            FOREIGN KEY (tenant_id, env, connector_id)
            REFERENCES system_connectors(tenant_id, env, connector_id)
            ON DELETE CASCADE;
    END IF;

    -- 3. Upgrade installed_packs PK to (tenant_id, env, pack_id, version)
    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'installed_packs'::regclass AND c.contype = 'p';

    IF pk_cols IS DISTINCT FROM 'tenant_id,env,pack_id,version' THEN
        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'installed_packs'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE installed_packs DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE installed_packs
            ADD CONSTRAINT installed_packs_pkey PRIMARY KEY (tenant_id, env, pack_id, version);
    END IF;

    -- 4. Upgrade widget_bundles PK to (tenant_id, env, pack_id, version, slot_id)
    SELECT string_agg(a.attname, ',' ORDER BY u.ord)
      INTO pk_cols
      FROM pg_constraint c
      CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
      JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum
     WHERE c.conrelid = 'widget_bundles'::regclass AND c.contype = 'p';

    IF pk_cols IS DISTINCT FROM 'tenant_id,env,pack_id,version,slot_id' THEN
        SELECT conname INTO pk_name
          FROM pg_constraint
         WHERE conrelid = 'widget_bundles'::regclass AND contype = 'p'
         LIMIT 1;
        IF pk_name IS NOT NULL THEN
            EXECUTE format('ALTER TABLE widget_bundles DROP CONSTRAINT %I', pk_name);
        END IF;

        ALTER TABLE widget_bundles
            ADD CONSTRAINT widget_bundles_pkey PRIMARY KEY (tenant_id, env, pack_id, version, slot_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = 'user_mappings'::regclass AND conname = 'chk_user_mappings_env_enum'
    ) THEN
        ALTER TABLE user_mappings
            ADD CONSTRAINT chk_user_mappings_env_enum CHECK (env IN ('dev','staging','prod'));
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = 'widget_bundles'::regclass AND conname = 'chk_widget_bundles_env_enum'
    ) THEN
        ALTER TABLE widget_bundles
            ADD CONSTRAINT chk_widget_bundles_env_enum CHECK (env IN ('dev','staging','prod'));
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_user_mappings_legacy_user ON user_mappings (tenant_id, env, connector_id, legacy_user_id);
CREATE INDEX IF NOT EXISTS idx_user_mappings_tenant_env_legacy_user ON user_mappings (tenant_id, env, connector_id, legacy_user_id);
CREATE INDEX IF NOT EXISTS idx_widget_bundles_tenant_env ON widget_bundles (tenant_id, env, pack_id, version, slot_id);

-- =============================================================================
-- 005_bizpack_v02_runtime.sql
-- Feature: Sub-plan 4/6 — Hub BizPack v0.2 Runtime, OAuth 2.1, Kill-Switch, Drafts & Immutable Audit
-- Idempotent 9-table DDL with append-only trigger on biz_audit_events.
-- =============================================================================

-- 1. Immutable signed .fdepack archive versions (scoped by tenant_id, pack_id, version).
CREATE TABLE IF NOT EXISTS biz_pack_versions (
    tenant_id        TEXT        NOT NULL,
    pack_id          TEXT        NOT NULL,
    version          TEXT        NOT NULL,
    archive_bytes    BYTEA       NOT NULL,
    bundle_sha256    TEXT        NOT NULL,
    security_epoch   INTEGER     NOT NULL DEFAULT 1,
    manifest_json    JSONB       NOT NULL DEFAULT '{}'::jsonb,
    attestation_json JSONB       NOT NULL DEFAULT '{}'::jsonb,
    uploaded_by      TEXT        NOT NULL DEFAULT '',
    uploaded_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id, version)
);

CREATE INDEX IF NOT EXISTS idx_biz_pack_versions_tenant_pack
    ON biz_pack_versions (tenant_id, pack_id, uploaded_at DESC);

-- 2. Per-tenant, per-pack prod/candidate rollout slots and tester allowlist.
CREATE TABLE IF NOT EXISTS biz_pack_slots (
    tenant_id         TEXT        NOT NULL,
    pack_id           TEXT        NOT NULL,
    prod_version      TEXT        NOT NULL DEFAULT '',
    prev_prod_version TEXT        NOT NULL DEFAULT '',
    candidate_version TEXT        NOT NULL DEFAULT '',
    candidate_testers JSONB       NOT NULL DEFAULT '[]'::jsonb,
    updated_by        TEXT        NOT NULL DEFAULT '',
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id)
);

-- 3. Per-tenant production environment & OAuth 2.1 client configuration (secrets stored encrypted only).
CREATE TABLE IF NOT EXISTS biz_prod_env_configs (
    tenant_id               TEXT        NOT NULL,
    pack_id                 TEXT        NOT NULL,
    base_url                TEXT        NOT NULL DEFAULT '',
    allowed_hosts           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    oauth_discovery_url     TEXT        NOT NULL DEFAULT '',
    oauth_client_id         TEXT        NOT NULL DEFAULT '',
    oauth_client_secret_env JSONB,
    permission_keys_path    TEXT        NOT NULL DEFAULT '',
    context_defaults        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    allow_private_net       BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by              TEXT        NOT NULL DEFAULT '',
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id)
);

-- 4. Single-use OAuth 2.1 PKCE state records (CSRF & Mix-Up protection).
CREATE TABLE IF NOT EXISTS biz_oauth_states (
    state_hash        TEXT        PRIMARY KEY,
    tenant_id         TEXT        NOT NULL,
    fde_user_id       TEXT        NOT NULL,
    pack_id           TEXT        NOT NULL,
    code_verifier_env JSONB       NOT NULL,
    redirect_uri      TEXT        NOT NULL DEFAULT '',
    issuer            TEXT        NOT NULL DEFAULT '',
    resource          TEXT        NOT NULL DEFAULT '',
    expires_at        TIMESTAMPTZ NOT NULL,
    consumed_at       TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_biz_oauth_states_expires
    ON biz_oauth_states (expires_at);
CREATE INDEX IF NOT EXISTS idx_biz_oauth_states_user
    ON biz_oauth_states (tenant_id, fde_user_id, pack_id);

-- 5. Employee OAuth 2.1 token bindings (AES-256-GCM envelope encrypted at rest).
CREATE TABLE IF NOT EXISTS biz_employee_oauth_bindings (
    tenant_id         TEXT        NOT NULL,
    fde_user_id       TEXT        NOT NULL,
    pack_id           TEXT        NOT NULL,
    upstream_user_id  TEXT        NOT NULL DEFAULT '',
    issuer            TEXT        NOT NULL DEFAULT '',
    resource          TEXT        NOT NULL DEFAULT '',
    access_token_env  JSONB,
    refresh_token_env JSONB,
    expires_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status            TEXT        NOT NULL DEFAULT 'active'
                      CHECK (status IN ('active', 'revoked', 'expired')),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, fde_user_id, pack_id)
);

CREATE INDEX IF NOT EXISTS idx_biz_employee_oauth_bindings_status
    ON biz_employee_oauth_bindings (tenant_id, pack_id, status);

-- 6. Pack-wide (op_id = '') and operation-level kill-switch / drift auto-disable rules.
CREATE TABLE IF NOT EXISTS biz_kill_switches (
    tenant_id  TEXT        NOT NULL,
    pack_id    TEXT        NOT NULL,
    op_id      TEXT        NOT NULL DEFAULT '',
    mode       TEXT        NOT NULL CHECK (mode IN ('readonly', 'disabled')),
    source     TEXT        NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'drift_auto')),
    reason     TEXT        NOT NULL DEFAULT '',
    updated_by TEXT        NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id, op_id)
);

CREATE INDEX IF NOT EXISTS idx_biz_kill_switches_tenant_pack
    ON biz_kill_switches (tenant_id, pack_id);

-- 7. Single-use confirm_token CAS table implementing engine.ConfirmStore.
CREATE TABLE IF NOT EXISTS biz_confirm_tokens (
    token_id    TEXT        PRIMARY KEY,
    tenant_id   TEXT        NOT NULL,
    fde_user_id TEXT        NOT NULL,
    draft_id    TEXT        NOT NULL,
    status      TEXT        NOT NULL DEFAULT 'PENDING'
                CHECK (status IN ('PENDING', 'EXECUTING', 'FINISHED')),
    expires_at  TIMESTAMPTZ NOT NULL,
    record_json JSONB       NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_biz_confirm_tokens_draft
    ON biz_confirm_tokens (tenant_id, draft_id);
CREATE INDEX IF NOT EXISTS idx_biz_confirm_tokens_expires
    ON biz_confirm_tokens (expires_at);

-- 8. Versioned SessionPlanDraft persistence with optimistic revision CAS.
CREATE TABLE IF NOT EXISTS biz_session_drafts (
    tenant_id    TEXT        NOT NULL,
    draft_id     TEXT        NOT NULL,
    fde_user_id  TEXT        NOT NULL,
    pack_id      TEXT        NOT NULL,
    pack_version TEXT        NOT NULL DEFAULT '',
    revision     INTEGER     NOT NULL DEFAULT 1,
    draft_json   JSONB       NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, draft_id)
);

CREATE INDEX IF NOT EXISTS idx_biz_session_drafts_user
    ON biz_session_drafts (tenant_id, fde_user_id, updated_at DESC);

-- 9. Strict append-only two-phase write & readback audit log.
CREATE TABLE IF NOT EXISTS biz_audit_events (
    audit_id          TEXT        PRIMARY KEY,
    kind              TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    tenant_id         TEXT        NOT NULL,
    fde_user_id       TEXT        NOT NULL DEFAULT '',
    upstream_user_id  TEXT        NOT NULL DEFAULT '',
    session_id        TEXT        NOT NULL DEFAULT '',
    pack_id           TEXT        NOT NULL DEFAULT '',
    pack_version      TEXT        NOT NULL DEFAULT '',
    pack_digest       TEXT        NOT NULL DEFAULT '',
    policy_epoch      BIGINT      NOT NULL DEFAULT 0,
    draft_id          TEXT        NOT NULL DEFAULT '',
    confirm_token_id  TEXT        NOT NULL DEFAULT '',
    op_id             TEXT        NOT NULL DEFAULT '',
    step_id           TEXT        NOT NULL DEFAULT '',
    idempotency_key   TEXT        NOT NULL DEFAULT '',
    sanitized_input   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    status            TEXT        NOT NULL DEFAULT '',
    readback_verified BOOLEAN,
    error_message     TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_biz_audit_events_tenant_time
    ON biz_audit_events (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_audit_events_pack_op
    ON biz_audit_events (tenant_id, pack_id, op_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_audit_events_user
    ON biz_audit_events (tenant_id, fde_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_audit_events_confirm
    ON biz_audit_events (tenant_id, confirm_token_id)
    WHERE confirm_token_id <> '';

CREATE OR REPLACE FUNCTION prevent_biz_audit_events_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'biz_audit_events is append-only: % is forbidden', TG_OP;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_trigger
         WHERE tgname = 'trg_biz_audit_events_immutable'
           AND tgrelid = 'biz_audit_events'::regclass
    ) THEN
        CREATE TRIGGER trg_biz_audit_events_immutable
            BEFORE UPDATE OR DELETE ON biz_audit_events
            FOR EACH ROW
            EXECUTE FUNCTION prevent_biz_audit_events_mutation();
    END IF;
END $$;

-- =============================================================================
-- Module A: Hub FDE Asset Release Approval Workflow (SoD), Version Lifecycle,
-- Multi-Env Config/Release Slots & Append-Only Release Audit Trail
-- =============================================================================

-- 1. Extend biz_pack_versions with release notes, prerelease flag, and revocation lifecycle.
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS release_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS prerelease BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'uploaded';
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS revoked_by TEXT NOT NULL DEFAULT '';
ALTER TABLE biz_pack_versions ADD COLUMN IF NOT EXISTS revoked_reason TEXT NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'biz_pack_versions'::regclass
           AND conname = 'chk_biz_pack_versions_status_enum'
    ) THEN
        ALTER TABLE biz_pack_versions
            ADD CONSTRAINT chk_biz_pack_versions_status_enum
            CHECK (status IN ('uploaded', 'revoked'));
    END IF;
END $$;

-- 2. Multi-environment per-(tenant_id, pack_id, env_id) upstream & auth configurations.
CREATE TABLE IF NOT EXISTS biz_pack_env_configs (
    tenant_id               TEXT        NOT NULL,
    pack_id                 TEXT        NOT NULL,
    env_id                  TEXT        NOT NULL,
    env_class               TEXT        NOT NULL DEFAULT 'test',
    base_url                TEXT        NOT NULL DEFAULT '',
    allowed_hosts           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    auth_mode               TEXT        NOT NULL DEFAULT 'oauth2_1',
    oauth_discovery_url     TEXT        NOT NULL DEFAULT '',
    oauth_client_id         TEXT        NOT NULL DEFAULT '',
    oauth_client_secret_env JSONB,
    auth_header_name        TEXT        NOT NULL DEFAULT '',
    auth_prefix             TEXT        NOT NULL DEFAULT '',
    tenant_secret_env       JSONB,
    permission_keys_path    TEXT        NOT NULL DEFAULT '',
    context_defaults        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    updated_by              TEXT        NOT NULL DEFAULT '',
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id, env_id)
);

CREATE INDEX IF NOT EXISTS idx_biz_pack_env_configs_tenant_pack
    ON biz_pack_env_configs (tenant_id, pack_id);

-- 3. Multi-environment per-(tenant_id, pack_id, env_id) active/previous/candidate release slots.
CREATE TABLE IF NOT EXISTS biz_pack_env_releases (
    tenant_id             TEXT        NOT NULL,
    pack_id               TEXT        NOT NULL,
    env_id                TEXT        NOT NULL,
    env_class             TEXT        NOT NULL DEFAULT 'test',
    active_version        TEXT        NOT NULL DEFAULT '',
    prev_version          TEXT        NOT NULL DEFAULT '',
    candidate_version     TEXT        NOT NULL DEFAULT '',
    candidate_testers     JSONB       NOT NULL DEFAULT '[]'::jsonb,
    release_notes         TEXT        NOT NULL DEFAULT '',
    breaking_acknowledged BOOLEAN     NOT NULL DEFAULT FALSE,
    updated_by            TEXT        NOT NULL DEFAULT '',
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id, env_id)
);

CREATE INDEX IF NOT EXISTS idx_biz_pack_env_releases_tenant_pack
    ON biz_pack_env_releases (tenant_id, pack_id);

-- 4. Release approval workflow requests (SoD, staging promotion gate, high-risk semantic diff).
CREATE TABLE IF NOT EXISTS biz_release_requests (
    id                     TEXT        PRIMARY KEY,
    tenant_id              TEXT        NOT NULL,
    pack_id                TEXT        NOT NULL,
    version                TEXT        NOT NULL,
    env_id                 TEXT        NOT NULL,
    bundle_sha256          TEXT        NOT NULL DEFAULT '',
    status                 TEXT        NOT NULL DEFAULT 'pending_review'
                           CHECK (status IN ('pending_review', 'approved', 'rejected', 'active', 'superseded', 'cancelled')),
    candidate_only         BOOLEAN     NOT NULL DEFAULT FALSE,
    candidate_testers_json JSONB       NOT NULL DEFAULT '[]'::jsonb,
    release_notes          TEXT        NOT NULL DEFAULT '',
    risk_level             TEXT        NOT NULL DEFAULT 'low',
    diff_summary_json      JSONB       NOT NULL DEFAULT '{}'::jsonb,
    staging_verified       BOOLEAN     NOT NULL DEFAULT FALSE,
    emergency_override     BOOLEAN     NOT NULL DEFAULT FALSE,
    override_reason        TEXT        NOT NULL DEFAULT '',
    requested_by           TEXT        NOT NULL DEFAULT '',
    requested_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_by            TEXT        NOT NULL DEFAULT '',
    reviewed_at            TIMESTAMPTZ,
    decision_note          TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_biz_release_requests_tenant_status
    ON biz_release_requests (tenant_id, status, requested_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_release_requests_pack_env
    ON biz_release_requests (tenant_id, pack_id, env_id, requested_at DESC);

-- 5. Strict append-only release governance audit trail.
CREATE TABLE IF NOT EXISTS biz_release_audit_events (
    event_id      TEXT        PRIMARY KEY,
    tenant_id     TEXT        NOT NULL,
    pack_id       TEXT        NOT NULL,
    version       TEXT        NOT NULL DEFAULT '',
    env_id        TEXT        NOT NULL DEFAULT '',
    request_id    TEXT        NOT NULL DEFAULT '',
    action        TEXT        NOT NULL
                  CHECK (action IN (
                      'upload', 'submit_review', 'approve', 'reject', 'deploy', 'rollback', 'revoke',
                      'capability_grant', 'capability_revoke', 'capability_preview'
                  )),
    actor         TEXT        NOT NULL DEFAULT '',
    bundle_sha256 TEXT        NOT NULL DEFAULT '',
    risk_level    TEXT        NOT NULL DEFAULT '',
    detail_json   JSONB       NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_biz_release_audit_tenant_time
    ON biz_release_audit_events (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_release_audit_tenant_pack
    ON biz_release_audit_events (tenant_id, pack_id, created_at DESC);

CREATE OR REPLACE FUNCTION prevent_biz_release_audit_events_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'biz_release_audit_events is append-only: % is forbidden', TG_OP;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_trigger
         WHERE tgname = 'trg_biz_release_audit_events_immutable'
           AND tgrelid = 'biz_release_audit_events'::regclass
    ) THEN
        CREATE TRIGGER trg_biz_release_audit_events_immutable
            BEFORE UPDATE OR DELETE ON biz_release_audit_events
            FOR EACH ROW
            EXECUTE FUNCTION prevent_biz_release_audit_events_mutation();
    END IF;
END $$;

-- =============================================================================
-- SaaS Zero-Source Cross-Pack Capability Grants & Audit Actions
-- =============================================================================

CREATE TABLE IF NOT EXISTS biz_pack_capability_grants (
    id                   TEXT        PRIMARY KEY,
    tenant_id            TEXT        NOT NULL,
    consumer_pack_id     TEXT        NOT NULL,
    provider_pack_id     TEXT        NOT NULL,
    provider_version     TEXT        NOT NULL DEFAULT '',
    allowed_exports_json JSONB       NOT NULL DEFAULT '[]'::jsonb,
    granted_by           TEXT        NOT NULL,
    granted_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at           TIMESTAMPTZ,
    revoked_by           TEXT        NOT NULL DEFAULT '',
    revoked_reason       TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_biz_pack_capability_grants_lookup
    ON biz_pack_capability_grants (tenant_id, consumer_pack_id, provider_pack_id);
CREATE INDEX IF NOT EXISTS idx_biz_pack_capability_grants_tenant_active
    ON biz_pack_capability_grants (tenant_id, revoked_at)
    WHERE revoked_at IS NULL;

DO $$
DECLARE
    rec RECORD;
BEGIN
    FOR rec IN
        SELECT conname
          FROM pg_constraint
         WHERE conrelid = 'biz_release_audit_events'::regclass
           AND contype = 'c'
           AND conname <> 'chk_biz_release_audit_events_action_enum'
           AND pg_get_constraintdef(oid) LIKE '%action%'
    LOOP
        EXECUTE format('ALTER TABLE biz_release_audit_events DROP CONSTRAINT IF EXISTS %I', rec.conname);
    END LOOP;
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = 'biz_release_audit_events'::regclass
           AND conname = 'chk_biz_release_audit_events_action_enum'
    ) THEN
        ALTER TABLE biz_release_audit_events
            ADD CONSTRAINT chk_biz_release_audit_events_action_enum
            CHECK (action IN (
                'upload', 'submit_review', 'approve', 'reject', 'deploy', 'rollback', 'revoke',
                'capability_grant', 'capability_revoke', 'capability_preview'
            ));
    END IF;
END $$;

-- =============================================================================
-- Spec 016: CAP v1.5 Multi-Actor Approval Plans
-- =============================================================================

CREATE TABLE IF NOT EXISTS biz_approval_plans (
    approval_id          TEXT        PRIMARY KEY,
    tenant_id            TEXT        NOT NULL,
    env                  TEXT        NOT NULL DEFAULT 'prod',
    pack_id              TEXT        NOT NULL,
    pack_version         TEXT        NOT NULL,
    pack_digest          TEXT        NOT NULL,
    session_id           TEXT        NOT NULL DEFAULT '',
    draft_id             TEXT        NOT NULL,
    draft_revision       BIGINT      NOT NULL,
    operation_id         TEXT        NOT NULL,
    initiator_user_id    TEXT        NOT NULL,
    approver_route       JSONB       NOT NULL DEFAULT '[]'::jsonb,
    status               TEXT        NOT NULL
                         CHECK (status IN (
                             'pending_approval',
                             'dispatching',
                             'executed',
                             'rejected',
                             'manual_review',
                             'expired_by_upgrade',
                             'withdrawn',
                             'oauth_pending'
                         )),
    plan_digest          TEXT        NOT NULL,
    before_json          JSONB       NOT NULL DEFAULT '{}'::jsonb,
    proposed_json        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    diff_json            JSONB       NOT NULL DEFAULT '[]'::jsonb,
    editable_fields_json JSONB       NOT NULL DEFAULT '[]'::jsonb,
    decided_by           TEXT        NOT NULL DEFAULT '',
    decision_reason      TEXT        NOT NULL DEFAULT '',
    audit_id             TEXT        NOT NULL DEFAULT '',
    readback_json        JSONB,
    policy_epoch         BIGINT      NOT NULL DEFAULT 0,
    used_jti             TEXT        NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at           TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_biz_approval_plans_tenant_status
    ON biz_approval_plans (tenant_id, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_biz_approval_plans_tenant_initiator
    ON biz_approval_plans (tenant_id, initiator_user_id, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_biz_approval_plans_used_jti
    ON biz_approval_plans (tenant_id, used_jti)
    WHERE used_jti <> '';


