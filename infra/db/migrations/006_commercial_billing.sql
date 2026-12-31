-- 006_commercial_billing.sql
-- Feature 012: Commercial Billing, Retail Pricing, Credit Grants, Corporate Orders & Immutable Ledger (fde_ops)
-- All monetary amounts stored as BIGINT micro-CNY (1 CNY = 1,000,000 micros) or fen (1 CNY = 100 fen).

-- 1. Customer-facing scene retail pricing rules (isolated from upstream procurement cost).
CREATE TABLE IF NOT EXISTS retail_pricing_rules (
    scene_code           TEXT PRIMARY KEY,
    title                TEXT NOT NULL,
    billing_unit         TEXT NOT NULL DEFAULT 'token',
    input_micros_per_1m  BIGINT NOT NULL DEFAULT 0 CHECK (input_micros_per_1m >= 0),
    output_micros_per_1m BIGINT NOT NULL DEFAULT 0 CHECK (output_micros_per_1m >= 0),
    unit_micros          BIGINT NOT NULL DEFAULT 0 CHECK (unit_micros >= 0),
    markup_bps           BIGINT NOT NULL DEFAULT 13000 CHECK (markup_bps > 0),
    enabled              BOOLEAN NOT NULL DEFAULT TRUE,
    updated_by           TEXT NOT NULL DEFAULT 'system',
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO retail_pricing_rules (scene_code, title, billing_unit, input_micros_per_1m, output_micros_per_1m, markup_bps) VALUES
    ('studio_map_plan',       'Studio 全能规划与建模',   'token', 12000000, 36000000, 13000),
    ('studio_edge_verify',    'Studio 代码边复核',       'token',  4000000, 12000000, 13000),
    ('studio_vision_extract', 'Studio 原型与架构图解析', 'token',  8000000, 24000000, 13000),
    ('agent_reasoning',       'Agent 业务推理',          'token', 10000000, 30000000, 13000),
    ('default',               '默认模型调用场景',        'token',  8000000, 24000000, 13000)
ON CONFLICT (scene_code) DO NOTHING;

-- 2. Official purchasable credit packages (SKUs).
CREATE TABLE IF NOT EXISTS billing_packages (
    id            TEXT PRIMARY KEY,
    code          TEXT NOT NULL UNIQUE,
    title         TEXT NOT NULL,
    description   TEXT NOT NULL DEFAULT '',
    price_fen     BIGINT NOT NULL CHECK (price_fen >= 0),
    grant_micros  BIGINT NOT NULL CHECK (grant_micros > 0),
    bonus_micros  BIGINT NOT NULL DEFAULT 0 CHECK (bonus_micros >= 0),
    valid_days    INTEGER NOT NULL DEFAULT 0 CHECK (valid_days >= 0),
    status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    sort_order    INTEGER NOT NULL DEFAULT 100,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO billing_packages (id, code, title, description, price_fen, grant_micros, bonus_micros, valid_days, status, sort_order) VALUES
    ('pkg_starter_99',     'starter-99',     '入门体验包',   '适合小团队快速试用：¥99 实充 + ¥10 赠金',           9900,    99000000,  10000000, 365, 'active', 10),
    ('pkg_pro_499',        'pro-499',        '团队标准包',   '推荐成长团队：¥499 实充 + ¥80 赠金（永不过期本金）', 49900,   499000000,  80000000,   0, 'active', 20),
    ('pkg_enterprise_1999','enterprise-1999','企业尊享包',   '高频业务首选：¥1999 实充 + ¥400 赠金，支持对公开票', 199900, 1999000000, 400000000,   0, 'active', 30)
ON CONFLICT (id) DO NOTHING;

-- 3. Per-tenant billing control & temporary enterprise credit line.
CREATE TABLE IF NOT EXISTS tenant_billing_accounts (
    tenant_id                TEXT PRIMARY KEY REFERENCES tenants (id) ON DELETE CASCADE,
    billing_mode             TEXT NOT NULL DEFAULT 'commercial' CHECK (billing_mode IN ('commercial', 'internal', 'test')),
    credit_limit_micros      BIGINT NOT NULL DEFAULT 0 CHECK (credit_limit_micros >= 0),
    credit_expires_at        TIMESTAMPTZ,
    overdraft_micros         BIGINT NOT NULL DEFAULT 0 CHECK (overdraft_micros >= 0),
    daily_alert_micros       BIGINT NOT NULL DEFAULT 0 CHECK (daily_alert_micros >= 0),
    actor_daily_limit_micros BIGINT NOT NULL DEFAULT 0 CHECK (actor_daily_limit_micros >= 0),
    onboarding_gift_granted  BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 4. Credit grant buckets (gifts with expiry vs purchased principal).
CREATE TABLE IF NOT EXISTS credit_grants (
    id                TEXT PRIMARY KEY,
    tenant_id         TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    source            TEXT NOT NULL CHECK (source IN ('onboarding_gift', 'manual_gift', 'package_purchase', 'package_bonus', 'adjustment')),
    order_id          TEXT NOT NULL DEFAULT '',
    initial_micros    BIGINT NOT NULL CHECK (initial_micros > 0),
    remaining_micros  BIGINT NOT NULL CHECK (remaining_micros >= 0),
    priority          INTEGER NOT NULL DEFAULT 100,
    invoiceable       BOOLEAN NOT NULL DEFAULT FALSE,
    expires_at        TIMESTAMPTZ,
    note              TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_credit_grants_deduct_order
    ON credit_grants (tenant_id, remaining_micros, expires_at ASC NULLS LAST, priority ASC, id ASC);

-- 5. Corporate transfer purchase orders (no third-party online payment in Phase 1).
CREATE TABLE IF NOT EXISTS billing_orders (
    order_id          TEXT PRIMARY KEY,
    tenant_id         TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    package_id        TEXT NOT NULL REFERENCES billing_packages (id),
    package_title     TEXT NOT NULL,
    amount_fen        BIGINT NOT NULL CHECK (amount_fen >= 0),
    grant_micros      BIGINT NOT NULL CHECK (grant_micros > 0),
    bonus_micros      BIGINT NOT NULL DEFAULT 0 CHECK (bonus_micros >= 0),
    valid_days        INTEGER NOT NULL DEFAULT 0,
    status            TEXT NOT NULL DEFAULT 'pending_review' CHECK (status IN ('pending_review', 'paid', 'rejected', 'cancelled')),
    transfer_voucher  TEXT NOT NULL DEFAULT '',
    transfer_note     TEXT NOT NULL DEFAULT '',
    invoice_title     TEXT NOT NULL DEFAULT '',
    created_by        TEXT NOT NULL DEFAULT '',
    reviewed_by       TEXT NOT NULL DEFAULT '',
    reviewed_at       TIMESTAMPTZ,
    reject_reason     TEXT NOT NULL DEFAULT '',
    idempotency_key   TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_orders_idempotency
    ON billing_orders (tenant_id, idempotency_key) WHERE idempotency_key <> '';
CREATE INDEX IF NOT EXISTS idx_billing_orders_tenant_time
    ON billing_orders (tenant_id, created_at DESC);

-- 6. Strict Append-Only immutable financial ledger.
CREATE TABLE IF NOT EXISTS ledger_entries (
    id                   TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    request_id           TEXT NOT NULL DEFAULT '',
    grant_id             TEXT NOT NULL DEFAULT '',
    order_id             TEXT NOT NULL DEFAULT '',
    ref_ledger_id        TEXT NOT NULL DEFAULT '',
    entry_type           TEXT NOT NULL CHECK (entry_type IN ('grant', 'purchase', 'consume', 'refund', 'adjustment', 'expire')),
    delta_micros         BIGINT NOT NULL,
    balance_after_micros BIGINT NOT NULL,
    actor                TEXT NOT NULL DEFAULT '',
    reason               TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_entries_idempotency
    ON ledger_entries (tenant_id, request_id, entry_type) WHERE request_id <> '';
CREATE INDEX IF NOT EXISTS idx_ledger_entries_tenant_time
    ON ledger_entries (tenant_id, created_at DESC);

CREATE OR REPLACE FUNCTION prevent_ledger_entries_mutation()
RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'ledger_entries is append-only: % is forbidden', TG_OP;
END;
$$ LANGUAGE plpgsql;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_trigger
        WHERE tgname = 'trg_ledger_entries_immutable'
          AND tgrelid = 'ledger_entries'::regclass
    ) THEN
        CREATE TRIGGER trg_ledger_entries_immutable
            BEFORE UPDATE OR DELETE ON ledger_entries
            FOR EACH ROW EXECUTE FUNCTION prevent_ledger_entries_mutation();
    END IF;
END $$;

-- 7. Detailed multi-dimensional usage attribution (zero raw prompts, exact integer cost + retail snapshot).
CREATE TABLE IF NOT EXISTS billing_usage_events (
    request_id              TEXT PRIMARY KEY,
    tenant_id               TEXT NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    scene_code              TEXT NOT NULL DEFAULT 'default',
    fde_user_id             TEXT NOT NULL DEFAULT '',
    actor_name              TEXT NOT NULL DEFAULT '',
    pack_id                 TEXT NOT NULL DEFAULT '',
    client_app              TEXT NOT NULL DEFAULT '',
    prompt_tokens           BIGINT NOT NULL DEFAULT 0,
    completion_tokens       BIGINT NOT NULL DEFAULT 0,
    total_tokens            BIGINT NOT NULL DEFAULT 0,
    cost_cny_micros         BIGINT NOT NULL DEFAULT 0,
    retail_cost_micros      BIGINT NOT NULL DEFAULT 0,
    fx_rate_snapshot_micros BIGINT NOT NULL DEFAULT 1000000,
    grant_pool              TEXT NOT NULL DEFAULT 'purchased',
    ledger_entry_id         TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_billing_usage_events_tenant_time
    ON billing_usage_events (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_billing_usage_events_tenant_actor
    ON billing_usage_events (tenant_id, fde_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_billing_usage_events_tenant_scene
    ON billing_usage_events (tenant_id, scene_code, created_at DESC);
