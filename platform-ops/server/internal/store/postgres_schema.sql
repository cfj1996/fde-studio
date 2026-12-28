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

-- Vendor operator accounts (strictly isolated from customer tenant users).
-- Passwords are stored ONLY as bcrypt hashes; refresh tokens ONLY as SHA-256 hex digests.
CREATE TABLE IF NOT EXISTS vendor_operators (
    operator_id   TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    email         TEXT NOT NULL DEFAULT '',
    display_name  TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL CHECK (role IN ('vendor_super_admin', 'vendor_ops', 'vendor_billing')),
    status        TEXT NOT NULL CHECK (status IN ('active', 'disabled')) DEFAULT 'active',
    last_login_at TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_vendor_operators_role_status ON vendor_operators (role, status);

-- Rotating refresh token sessions for FDE Ops operators.
CREATE TABLE IF NOT EXISTS vendor_sessions (
    session_id         TEXT PRIMARY KEY,
    family_id          TEXT NOT NULL,
    operator_id        TEXT NOT NULL REFERENCES vendor_operators (operator_id) ON DELETE CASCADE,
    role               TEXT NOT NULL CHECK (role IN ('vendor_super_admin', 'vendor_ops', 'vendor_billing')),
    refresh_token_hash TEXT NOT NULL UNIQUE,
    device_name        TEXT NOT NULL DEFAULT '',
    user_agent         TEXT NOT NULL DEFAULT '',
    ip_addr            TEXT NOT NULL DEFAULT '',
    last_active_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at         TIMESTAMPTZ NOT NULL,
    rotated_at         TIMESTAMPTZ,
    revoked_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_vendor_sessions_family ON vendor_sessions (family_id);
CREATE INDEX IF NOT EXISTS idx_vendor_sessions_operator_active
    ON vendor_sessions (operator_id, revoked_at) WHERE revoked_at IS NULL;

-- ============================================================================
-- Multimodal Model Registry, Versioned Pricing (CNY Base), Scenes & Media Jobs
-- ============================================================================

-- 1. Upstream provider accounts (multi-vendor, multi-protocol, platform pool or tenant BYO-Key).
-- API keys are stored ONLY as AES-256-GCM envelope ciphertexts.
CREATE TABLE IF NOT EXISTS provider_accounts (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    vendor            TEXT NOT NULL,
    protocol          TEXT NOT NULL CHECK (protocol IN ('gemini_native', 'openai_compat', 'anthropic_native', 'openrouter', 'custom_http')),
    base_url          TEXT NOT NULL,
    region            TEXT NOT NULL DEFAULT '',
    encrypted_api_key TEXT NOT NULL,
    masked_api_key    TEXT NOT NULL,
    key_version       INTEGER NOT NULL CHECK (key_version > 0),
    extra_headers     JSONB NOT NULL DEFAULT '{}'::jsonb,
    tenant_owner_id   TEXT NOT NULL DEFAULT '',
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    sync_status       TEXT NOT NULL DEFAULT 'never' CHECK (sync_status IN ('never', 'syncing', 'ok', 'failed')),
    last_synced_at    TIMESTAMPTZ,
    last_sync_error   TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_provider_accounts_vendor_owner
    ON provider_accounts (vendor, tenant_owner_id, enabled);

-- 2. Remote-discovered model catalog (zero manual typing of model IDs).
CREATE TABLE IF NOT EXISTS model_catalog (
    id                   TEXT PRIMARY KEY,
    provider_account_id  TEXT NOT NULL REFERENCES provider_accounts (id) ON DELETE CASCADE,
    remote_model_id      TEXT NOT NULL,
    display_name         TEXT NOT NULL,
    modality             TEXT NOT NULL CHECK (modality IN ('chat', 'image', 'video', 'audio_tts', 'audio_asr', 'embedding', 'rerank')),
    source               TEXT NOT NULL DEFAULT 'remote_sync' CHECK (source IN ('remote_sync', 'manual')),
    sync_status          TEXT NOT NULL DEFAULT 'discovered' CHECK (sync_status IN ('discovered', 'active', 'deprecated', 'removed')),
    enabled              BOOLEAN NOT NULL DEFAULT FALSE,
    context_window       INTEGER,
    max_output_tokens    INTEGER,
    auto_capabilities    JSONB NOT NULL DEFAULT '{}'::jsonb,
    capability_overrides JSONB NOT NULL DEFAULT '{}'::jsonb,
    raw_metadata         JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_seen_at         TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (provider_account_id, remote_model_id)
);

CREATE INDEX IF NOT EXISTS idx_model_catalog_modality_enabled
    ON model_catalog (modality, enabled, sync_status);

-- 3. FX rates table using CNY as the base ledger currency (1 currency = X CNY).
CREATE TABLE IF NOT EXISTS fx_rates (
    currency    TEXT PRIMARY KEY CHECK (currency IN ('CNY', 'USD', 'EUR', 'GBP', 'JPY')),
    rate_to_cny DOUBLE PRECISION NOT NULL CHECK (rate_to_cny > 0),
    source      TEXT NOT NULL DEFAULT 'manual',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO fx_rates (currency, rate_to_cny, source) VALUES
    ('CNY', 1.0,  'system'),
    ('USD', 7.20, 'default'),
    ('EUR', 7.80, 'default')
ON CONFLICT (currency) DO NOTHING;

-- 4. Immutable versioned multimodal pricing table.
CREATE TABLE IF NOT EXISTS model_pricing_versions (
    id                  TEXT PRIMARY KEY,
    model_catalog_id    TEXT NOT NULL REFERENCES model_catalog (id) ON DELETE CASCADE,
    version             INTEGER NOT NULL CHECK (version > 0),
    currency            TEXT NOT NULL DEFAULT 'CNY' REFERENCES fx_rates (currency),
    billing_unit        TEXT NOT NULL CHECK (billing_unit IN ('token', 'image', 'video_second', 'audio_second', 'audio_char', 'request')),
    input_per_1m        DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (input_per_1m >= 0),
    output_per_1m       DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (output_per_1m >= 0),
    cached_input_per_1m DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cached_input_per_1m >= 0),
    cache_write_per_1m  DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (cache_write_per_1m >= 0),
    reasoning_per_1m    DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (reasoning_per_1m >= 0),
    unit_price          DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (unit_price >= 0),
    pricing_rules       JSONB NOT NULL DEFAULT '{}'::jsonb,
    source              TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'remote_sync', 'vendor_preset')),
    effective_from      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    effective_to        TIMESTAMPTZ,
    notes               TEXT NOT NULL DEFAULT '',
    created_by          TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (model_catalog_id, version)
);

CREATE INDEX IF NOT EXISTS idx_model_pricing_lookup
    ON model_pricing_versions (model_catalog_id, effective_from DESC);

-- 5. Business-facing scenes & ordered model bindings.
CREATE TABLE IF NOT EXISTS scenes (
    code                    TEXT PRIMARY KEY,
    name                    TEXT NOT NULL,
    description             TEXT NOT NULL DEFAULT '',
    modality                TEXT NOT NULL CHECK (modality IN ('chat', 'image', 'video', 'audio_tts', 'audio_asr', 'embedding', 'rerank')),
    default_params          JSONB NOT NULL DEFAULT '{}'::jsonb,
    allow_thinking_override BOOLEAN NOT NULL DEFAULT TRUE,
    allowed_thinking_levels JSONB NOT NULL DEFAULT '["none","low","medium","high"]'::jsonb,
    timeout_ms              INTEGER NOT NULL DEFAULT 30000 CHECK (timeout_ms > 0),
    failover_on_429         BOOLEAN NOT NULL DEFAULT TRUE,
    failover_on_5xx         BOOLEAN NOT NULL DEFAULT TRUE,
    enabled                 BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS scene_bindings (
    id               TEXT PRIMARY KEY,
    scene_code       TEXT NOT NULL REFERENCES scenes (code) ON DELETE CASCADE,
    model_catalog_id TEXT NOT NULL REFERENCES model_catalog (id) ON DELETE RESTRICT,
    priority         INTEGER NOT NULL DEFAULT 100,
    weight           INTEGER NOT NULL DEFAULT 100 CHECK (weight > 0),
    override_params  JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled          BOOLEAN NOT NULL DEFAULT TRUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (scene_code, model_catalog_id)
);

CREATE INDEX IF NOT EXISTS idx_scene_bindings_order
    ON scene_bindings (scene_code, enabled, priority);

-- 6. Async media jobs (video generation, long audio transcription). Zero raw prompts stored.
CREATE TABLE IF NOT EXISTS media_jobs (
    id                  TEXT PRIMARY KEY,
    tenant_id           TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    scene_code          TEXT NOT NULL,
    provider_account_id TEXT NOT NULL,
    model_catalog_id    TEXT NOT NULL,
    modality            TEXT NOT NULL CHECK (modality IN ('image', 'video', 'audio_tts', 'audio_asr')),
    remote_job_id       TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    request_meta        JSONB NOT NULL DEFAULT '{}'::jsonb,
    result_meta         JSONB NOT NULL DEFAULT '{}'::jsonb,
    error_message       TEXT NOT NULL DEFAULT '',
    usage_record_id     TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_media_jobs_tenant_status
    ON media_jobs (tenant_id, status, created_at DESC);

-- ============================================================================
-- Enterprise Self-Service & Ops-Assisted Registration + Approval Flow
--   register (company_name + email) -> register_url -> complete -> review -> active tenant + admin
-- ============================================================================
CREATE TABLE IF NOT EXISTS enterprise_registrations (
    reg_id        TEXT PRIMARY KEY,
    company_name  TEXT NOT NULL,
    email         TEXT NOT NULL,
    token_hash    TEXT NOT NULL UNIQUE,
    source        TEXT NOT NULL CHECK (source IN ('self_service', 'ops_assisted')) DEFAULT 'self_service',
    status        TEXT NOT NULL CHECK (status IN ('link_issued', 'pending_review', 'approved', 'rejected', 'revoked')) DEFAULT 'link_issued',
    display_name  TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL DEFAULT '',
    expires_at    TIMESTAMPTZ NOT NULL,
    registered_at TIMESTAMPTZ,
    reviewed_by   TEXT NOT NULL DEFAULT '',
    reviewed_at   TIMESTAMPTZ,
    reject_reason TEXT NOT NULL DEFAULT '',
    tenant_id     TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_enterprise_registrations_status
    ON enterprise_registrations (status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_enterprise_registrations_email
    ON enterprise_registrations (email);
