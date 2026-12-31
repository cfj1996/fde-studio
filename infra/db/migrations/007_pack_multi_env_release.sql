-- 007_pack_multi_env_release.sql
-- Spec 013 Phase 1: Per-(tenant_id, pack_id, env_id) environment config & release rollout tables
-- plus version metadata columns (release_notes, prerelease). Fully idempotent.

-- 1. Extend biz_pack_versions with release metadata (never alters archive_bytes immutability).
ALTER TABLE biz_pack_versions
    ADD COLUMN IF NOT EXISTS release_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE biz_pack_versions
    ADD COLUMN IF NOT EXISTS prerelease BOOLEAN NOT NULL DEFAULT FALSE;

-- 2. Per-(tenant, pack, env) environment & authentication configuration (supports OAuth 2.1 & tenant_secret/custom_header).
CREATE TABLE IF NOT EXISTS biz_pack_env_configs (
    tenant_id               TEXT        NOT NULL,
    pack_id                 TEXT        NOT NULL,
    env_id                  TEXT        NOT NULL,
    env_class               TEXT        NOT NULL DEFAULT 'test'
                            CHECK (env_class IN ('test', 'sandbox', 'staging', 'prod')),
    base_url                TEXT        NOT NULL DEFAULT '',
    allowed_hosts           JSONB       NOT NULL DEFAULT '[]'::jsonb,
    auth_mode               TEXT        NOT NULL DEFAULT 'oauth2_1'
                            CHECK (auth_mode IN ('oauth2_1', 'tenant_secret', 'custom_header', 'none')),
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

-- 3. Per-(tenant, pack, env) active/previous/candidate version pointers and release metadata.
CREATE TABLE IF NOT EXISTS biz_pack_env_releases (
    tenant_id             TEXT        NOT NULL,
    pack_id               TEXT        NOT NULL,
    env_id                TEXT        NOT NULL,
    env_class             TEXT        NOT NULL DEFAULT 'test'
                          CHECK (env_class IN ('test', 'sandbox', 'staging', 'prod')),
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

-- 4. Backfill existing legacy prod env configs into biz_pack_env_configs (env_id='prod').
INSERT INTO biz_pack_env_configs (
    tenant_id, pack_id, env_id, env_class, base_url, allowed_hosts, auth_mode,
    oauth_discovery_url, oauth_client_id, oauth_client_secret_env,
    permission_keys_path, context_defaults, updated_by, updated_at
)
SELECT
    tenant_id, pack_id, 'prod', 'prod', base_url, allowed_hosts, 'oauth2_1',
    oauth_discovery_url, oauth_client_id, oauth_client_secret_env,
    permission_keys_path, context_defaults, updated_by, updated_at
FROM biz_prod_env_configs
ON CONFLICT (tenant_id, pack_id, env_id) DO NOTHING;

-- 5. Backfill existing legacy prod slots into biz_pack_env_releases (env_id='prod').
INSERT INTO biz_pack_env_releases (
    tenant_id, pack_id, env_id, env_class, active_version, prev_version,
    candidate_version, candidate_testers, updated_by, updated_at
)
SELECT
    tenant_id, pack_id, 'prod', 'prod', prod_version, prev_prod_version,
    candidate_version, candidate_testers, updated_by, updated_at
FROM biz_pack_slots
ON CONFLICT (tenant_id, pack_id, env_id) DO NOTHING;
