-- 005_bizpack_v02_runtime.sql
-- Feature: Sub-plan 4/6 — Hub BizPack v0.2 Runtime, OAuth 2.1, Kill-Switch, Drafts & Immutable Audit
-- Idempotent 9-table DDL with append-only trigger on biz_audit_events.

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
