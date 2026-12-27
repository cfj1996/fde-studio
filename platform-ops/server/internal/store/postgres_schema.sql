-- FDE Studio Vendor / Platform Operator Control Plane (platform_db)
-- Physically isolated from customer admin-console databases.
-- Security Red Lines:
--   1. Zero customer business data, zero raw LLM prompts/responses, zero customer intranet Java keys.
--   2. Upstream LLM API keys & enterprise BYO-Keys are stored ONLY as AES-256-GCM envelope ciphertexts
--      with key_version tracking and a safe masked preview (e.g. sk-...9a2f).
--   3. Tenant gateway keys and customer admin invite tokens are stored ONLY as SHA-256 digests.

CREATE TABLE IF NOT EXISTS tenants (
    id                 TEXT PRIMARY KEY,
    name               TEXT NOT NULL,
    status             TEXT NOT NULL CHECK (status IN ('active', 'suspended', 'expired')),
    plan               TEXT NOT NULL CHECK (plan IN ('starter', 'pro', 'enterprise')),
    seat_limit         INTEGER NOT NULL CHECK (seat_limit > 0),
    active_seats       INTEGER NOT NULL DEFAULT 0 CHECK (active_seats >= 0),
    key_mode           TEXT NOT NULL CHECK (key_mode IN ('platform_managed', 'byo_key')),
    daily_budget_usd   DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (daily_budget_usd >= 0),
    monthly_budget_usd DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (monthly_budget_usd >= 0),
    daily_token_limit  BIGINT NOT NULL DEFAULT 0 CHECK (daily_token_limit >= 0),
    gateway_key_hash   TEXT NOT NULL UNIQUE,
    gateway_key_masked TEXT NOT NULL DEFAULT '',
    expires_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tenants_status ON tenants (status);

CREATE TABLE IF NOT EXISTS tenant_admin_invites (
    invite_id  TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    email      TEXT NOT NULL,
    role       TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    status     TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'expired', 'revoked')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tenant_admin_invites_tenant ON tenant_admin_invites (tenant_id);

CREATE TABLE IF NOT EXISTS llm_providers (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    vendor            TEXT NOT NULL CHECK (vendor IN ('openai', 'gemini', 'qwen', 'deepseek', 'vllm_private')),
    base_url          TEXT NOT NULL,
    model             TEXT NOT NULL,
    tier              TEXT NOT NULL CHECK (tier IN ('strong', 'fast', 'private')),
    priority          INTEGER NOT NULL DEFAULT 100,
    encrypted_api_key TEXT NOT NULL,
    masked_api_key    TEXT NOT NULL,
    key_version       INTEGER NOT NULL CHECK (key_version > 0),
    input_cost_per1k  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (input_cost_per1k >= 0),
    output_cost_per1k DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (output_cost_per1k >= 0),
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    tenant_owner_id   TEXT NOT NULL DEFAULT '', -- empty = platform shared pool; non-empty = enterprise BYO-Key
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_llm_providers_tier_owner ON llm_providers (tier, tenant_owner_id, enabled, priority);

CREATE TABLE IF NOT EXISTS routing_policies (
    id              TEXT PRIMARY KEY,
    tier            TEXT NOT NULL UNIQUE CHECK (tier IN ('strong', 'fast', 'private')),
    provider_order  JSONB NOT NULL DEFAULT '[]'::jsonb,
    timeout_ms      INTEGER NOT NULL DEFAULT 30000 CHECK (timeout_ms > 0),
    failover_on_429 BOOLEAN NOT NULL DEFAULT TRUE,
    failover_on_5xx BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Strictly aggregated token & USD metering ONLY. Zero raw user prompts or model responses.
CREATE TABLE IF NOT EXISTS usage_records (
    id                TEXT PRIMARY KEY,
    tenant_id         TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    provider_id       TEXT NOT NULL,
    vendor            TEXT NOT NULL,
    model             TEXT NOT NULL,
    tier              TEXT NOT NULL,
    prompt_tokens     BIGINT NOT NULL DEFAULT 0 CHECK (prompt_tokens >= 0),
    completion_tokens BIGINT NOT NULL DEFAULT 0 CHECK (completion_tokens >= 0),
    total_tokens      BIGINT NOT NULL DEFAULT 0 CHECK (total_tokens >= 0),
    cost_usd          DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cost_usd >= 0),
    latency_ms        BIGINT NOT NULL DEFAULT 0 CHECK (latency_ms >= 0),
    status_code       INTEGER NOT NULL,
    failover_used     BOOLEAN NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_usage_records_tenant_created ON usage_records (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_records_provider_created ON usage_records (provider_id, created_at DESC);

CREATE TABLE IF NOT EXISTS official_pack_releases (
    pack_id         TEXT NOT NULL,
    version         TEXT NOT NULL,
    name            TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    sha256          TEXT NOT NULL,
    min_hub_version TEXT NOT NULL,
    release_notes   TEXT NOT NULL DEFAULT '',
    published_by    TEXT NOT NULL DEFAULT '',
    published_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (pack_id, version)
);

CREATE TABLE IF NOT EXISTS tenant_pack_entitlements (
    tenant_id  TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    pack_id    TEXT NOT NULL,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    granted_by TEXT NOT NULL DEFAULT '',
    granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, pack_id)
);

-- Append-only vendor operator audit trail.
CREATE TABLE IF NOT EXISTS vendor_audit_logs (
    id            TEXT PRIMARY KEY,
    actor         TEXT NOT NULL,
    role          TEXT NOT NULL,
    action        TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id   TEXT NOT NULL,
    summary       TEXT NOT NULL,
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_vendor_audit_logs_created ON vendor_audit_logs (created_at DESC);
CREATE INDEX IF NOT EXISTS idx_vendor_audit_logs_resource ON vendor_audit_logs (resource_type, resource_id);
