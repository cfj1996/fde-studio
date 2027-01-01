-- agent_db PostgreSQL schema for FDE Studio Phase 2 Cloud Agent Service (agent-web/server).
-- Strictly separated from Enterprise Hub's hub_db:
--   * Zero shared tables with hub_db
--   * Zero legacy Java system credentials or production business records
--   * Zero inline Base64 media blobs (only structured AssetRef metadata)
--   * IM channel configs strictly restricted to two-way long-connection protocols
--     (wecom_ws | dingtalk_stream | feishu_ws); one-way webhook bots are forbidden.

CREATE TABLE IF NOT EXISTS threads (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL,
    scope_kind   TEXT NOT NULL CHECK (scope_kind IN ('global', 'workspace')),
    workspace_id TEXT NOT NULL DEFAULT '',
    domain       TEXT NOT NULL DEFAULT '',
    title        TEXT NOT NULL DEFAULT '',
    summary      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT threads_scope_workspace_chk CHECK (
        (scope_kind = 'global' AND workspace_id = '') OR
        (scope_kind = 'workspace' AND workspace_id <> '')
    ),
    CONSTRAINT threads_user_scope_workspace_uniq UNIQUE (user_id, scope_kind, workspace_id)
);

CREATE INDEX IF NOT EXISTS idx_threads_user_updated
    ON threads (user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS messages (
    id             TEXT PRIMARY KEY,
    thread_id      TEXT NOT NULL REFERENCES threads (id) ON DELETE CASCADE,
    run_id         TEXT NOT NULL DEFAULT '',
    role           TEXT NOT NULL CHECK (role IN ('system', 'user', 'assistant', 'tool')),
    content        TEXT NOT NULL DEFAULT '',
    tool_calls     JSONB NOT NULL DEFAULT '[]'::jsonb,
    tool_call_id   TEXT NOT NULL DEFAULT '',
    tool_name      TEXT NOT NULL DEFAULT '',
    asset_refs     JSONB NOT NULL DEFAULT '[]'::jsonb,
    workspace_refs JSONB NOT NULL DEFAULT '[]'::jsonb,
    channel        TEXT NOT NULL DEFAULT 'web',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_messages_thread_created
    ON messages (thread_id, created_at ASC, id ASC);

CREATE INDEX IF NOT EXISTS idx_messages_run_id
    ON messages (run_id) WHERE run_id <> '';

CREATE TABLE IF NOT EXISTS stream_events (
    run_id       TEXT NOT NULL,
    seq_id       BIGINT NOT NULL,
    thread_id    TEXT NOT NULL REFERENCES threads (id) ON DELETE CASCADE,
    event_type   TEXT NOT NULL,
    delta        TEXT NOT NULL DEFAULT '',
    tool_call    JSONB,
    tool_result  TEXT NOT NULL DEFAULT '',
    workspace_id TEXT NOT NULL DEFAULT '',
    error_text   TEXT NOT NULL DEFAULT '',
    metadata     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (run_id, seq_id)
);

CREATE TABLE IF NOT EXISTS user_memories (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL,
    category         TEXT NOT NULL DEFAULT 'preference',
    content          TEXT NOT NULL,
    source_thread_id TEXT NOT NULL DEFAULT '',
    confidence       DOUBLE PRECISION NOT NULL DEFAULT 1.0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_memories_user_updated
    ON user_memories (user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS automations (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    cron_expr       TEXT NOT NULL,
    timezone        TEXT NOT NULL DEFAULT 'UTC',
    domain          TEXT NOT NULL DEFAULT '',
    prompt          TEXT NOT NULL,
    capability_hint TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'paused_revoked')),
    pause_reason    TEXT NOT NULL DEFAULT '',
    notify_channel  TEXT NOT NULL DEFAULT '' CHECK (notify_channel IN ('', 'wecom_ws', 'dingtalk_stream', 'feishu_ws')),
    last_run_at     TIMESTAMPTZ,
    next_run_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_automations_user_status
    ON automations (user_id, status);

CREATE TABLE IF NOT EXISTS automation_runs (
    id             TEXT PRIMARY KEY,
    automation_id  TEXT NOT NULL REFERENCES automations (id) ON DELETE CASCADE,
    user_id        TEXT NOT NULL,
    time_slot      TEXT NOT NULL,
    status         TEXT NOT NULL CHECK (status IN ('running', 'completed_findings', 'completed_silent', 'skipped_revoked', 'failed')),
    summary        TEXT NOT NULL DEFAULT '',
    findings_count INTEGER NOT NULL DEFAULT 0,
    workspace_id   TEXT NOT NULL DEFAULT '',
    inbox_item_id  TEXT NOT NULL DEFAULT '',
    error_message  TEXT NOT NULL DEFAULT '',
    started_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at    TIMESTAMPTZ,
    CONSTRAINT automation_runs_slot_uniq UNIQUE (automation_id, time_slot)
);

CREATE INDEX IF NOT EXISTS idx_automation_runs_auto_started
    ON automation_runs (automation_id, started_at DESC);

CREATE TABLE IF NOT EXISTS inbox_items (
    id                TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL,
    kind              TEXT NOT NULL CHECK (kind IN ('draft', 'approval', 'automation_briefing', 'anomaly_alert')),
    title             TEXT NOT NULL,
    summary           TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'unread' CHECK (status IN ('unread', 'read', 'archived', 'acted')),
    workspace_id      TEXT NOT NULL DEFAULT '',
    thread_id         TEXT NOT NULL DEFAULT '',
    automation_id     TEXT NOT NULL DEFAULT '',
    automation_run_id TEXT NOT NULL DEFAULT '',
    deep_link         TEXT NOT NULL DEFAULT '',
    payload           JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_inbox_items_user_status_created
    ON inbox_items (user_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS im_channel_configs (
    id           TEXT PRIMARY KEY,
    tenant_id    TEXT NOT NULL DEFAULT 'default',
    channel_type TEXT NOT NULL CHECK (channel_type IN ('wecom_ws', 'dingtalk_stream', 'feishu_ws')),
    name         TEXT NOT NULL,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    app_id       TEXT NOT NULL,
    bot_id       TEXT NOT NULL DEFAULT '',
    secret_ref   TEXT NOT NULL DEFAULT '',
    ws_endpoint  TEXT NOT NULL DEFAULT '',
    options      JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT im_channel_configs_tenant_type_app_uniq UNIQUE (tenant_id, channel_type, app_id)
);

CREATE INDEX IF NOT EXISTS idx_im_channel_configs_type_enabled
    ON im_channel_configs (channel_type, enabled);

CREATE TABLE IF NOT EXISTS bff_sessions (
    session_id_hash      TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL,
    tenant_id            TEXT NOT NULL DEFAULT 'default',
    display_name         TEXT NOT NULL DEFAULT '',
    role                 TEXT NOT NULL DEFAULT 'operator',
    hub_token            TEXT NOT NULL DEFAULT '',
    hub_refresh_token    TEXT NOT NULL DEFAULT '',
    hub_token_expires_at TIMESTAMPTZ,
    expires_at           TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE bff_sessions
    ADD COLUMN IF NOT EXISTS hub_refresh_token TEXT NOT NULL DEFAULT '';
ALTER TABLE bff_sessions
    ADD COLUMN IF NOT EXISTS hub_token_expires_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_bff_sessions_expires_at
    ON bff_sessions (expires_at);

CREATE TABLE IF NOT EXISTS biz_sessions (
    id         TEXT PRIMARY KEY,
    tenant_id  TEXT NOT NULL DEFAULT 'default',
    user_id    TEXT NOT NULL,
    pack_id    TEXT NOT NULL,
    version    BIGINT NOT NULL DEFAULT 1,
    snapshot   JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE biz_sessions
    ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;

CREATE INDEX IF NOT EXISTS idx_biz_sessions_tenant_user_updated
    ON biz_sessions (tenant_id, user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS distributed_locks (
    lock_key   TEXT PRIMARY KEY,
    owner_id   TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_distributed_locks_expires_at
    ON distributed_locks (expires_at);

CREATE TABLE IF NOT EXISTS im_user_bindings (
    channel_type     TEXT NOT NULL,
    external_user_id TEXT NOT NULL,
    tenant_id        TEXT NOT NULL DEFAULT 'default',
    fde_user_id      TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (channel_type, external_user_id)
);

CREATE INDEX IF NOT EXISTS idx_im_user_bindings_fde_user
    ON im_user_bindings (tenant_id, fde_user_id);

CREATE TABLE IF NOT EXISTS im_bind_challenges (
    code_hash        TEXT PRIMARY KEY,
    channel_type     TEXT NOT NULL CHECK (channel_type IN ('wecom_ws', 'dingtalk_stream', 'feishu_ws')),
    external_user_id TEXT NOT NULL,
    tenant_id        TEXT NOT NULL DEFAULT 'default',
    expires_at       TIMESTAMPTZ NOT NULL,
    consumed_at      TIMESTAMPTZ,
    consumed_by      TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_im_bind_challenges_expires_at
    ON im_bind_challenges (expires_at);

CREATE TABLE IF NOT EXISTS timelines (
    timeline_id      TEXT PRIMARY KEY,
    tenant_id        TEXT NOT NULL,
    user_id          TEXT NOT NULL,
    active_draft_ref JSONB,
    focus_by_pack    JSONB NOT NULL DEFAULT '{}'::jsonb,
    active_run_id    TEXT NOT NULL DEFAULT '',
    last_topic_seq   BIGINT NOT NULL DEFAULT 0,
    version          BIGINT NOT NULL DEFAULT 1,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT timelines_tenant_user_uniq UNIQUE (tenant_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_timelines_tenant_user
    ON timelines (tenant_id, user_id);

CREATE TABLE IF NOT EXISTS timeline_messages (
    timeline_id    TEXT NOT NULL REFERENCES timelines (timeline_id) ON DELETE CASCADE,
    seq            BIGINT NOT NULL,
    msg_id         TEXT NOT NULL,
    role           TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
    kind           TEXT NOT NULL,
    origin_channel TEXT NOT NULL DEFAULT 'web',
    pack_id        TEXT NOT NULL DEFAULT '',
    run_id         TEXT NOT NULL DEFAULT '',
    payload        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (timeline_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_timeline_messages_timeline_seq_desc
    ON timeline_messages (timeline_id, seq DESC);

CREATE INDEX IF NOT EXISTS idx_timeline_messages_run_id
    ON timeline_messages (run_id) WHERE run_id <> '';
