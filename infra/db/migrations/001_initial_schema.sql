-- 001_initial_schema.sql
-- Idempotent initial PostgreSQL schema for FDE Studio Auth Center & Approval Center.

CREATE TABLE IF NOT EXISTS org_nodes (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  type TEXT NOT NULL CHECK (type IN ('company', 'bu', 'platform', 'team', 'user')),
  parent_id TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
  legacy_roles JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_org_nodes_parent_id
  ON org_nodes (parent_id);

CREATE TABLE IF NOT EXISTS org_grants (
  grant_id TEXT PRIMARY KEY,
  org_node_id TEXT NOT NULL REFERENCES org_nodes(id) ON DELETE CASCADE,
  module_id TEXT NOT NULL,
  actions JSONB NOT NULL,
  site_ids JSONB NOT NULL,
  granted_by TEXT NOT NULL,
  granted_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_org_grants_org_node_id
  ON org_grants (org_node_id);

CREATE INDEX IF NOT EXISTS idx_org_grants_module_id
  ON org_grants (module_id);

CREATE TABLE IF NOT EXISTS user_policy_epochs (
  user_id TEXT PRIMARY KEY,
  policy_epoch INTEGER NOT NULL DEFAULT 0 CHECK (policy_epoch >= 0),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS kill_switches (
  rule_id TEXT PRIMARY KEY,
  scope_type TEXT NOT NULL CHECK (scope_type IN ('system', 'module', 'site')),
  target_id TEXT NOT NULL,
  mode TEXT NOT NULL CHECK (mode IN ('readonly', 'disabled')),
  reason TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_kill_switches_scope_target
  ON kill_switches (scope_type, target_id);

CREATE TABLE IF NOT EXISTS change_plans (
  change_id TEXT PRIMARY KEY,
  module_id TEXT NOT NULL,
  module_version TEXT NOT NULL,
  contract_digest TEXT NOT NULL,
  actor_id TEXT NOT NULL,
  client_id TEXT NOT NULL,
  site_id TEXT NOT NULL,
  business_object_key TEXT NOT NULL,
  status TEXT NOT NULL CHECK (
    status IN (
      'awaiting_input',
      'awaiting_approval',
      'applied',
      'uncertain',
      'rejected',
      'expired',
      'manual_review'
    )
  ),
  arguments JSONB NOT NULL DEFAULT '{}'::jsonb,
  upstream_context JSONB NOT NULL DEFAULT '{}'::jsonb,
  snapshot_hash TEXT NOT NULL,
  idempotent BOOLEAN NOT NULL DEFAULT FALSE,
  approval_url TEXT,
  expires_at TIMESTAMPTZ NOT NULL,
  readback JSONB,
  decided_by TEXT,
  decided_at TIMESTAMPTZ,
  rejection_reason TEXT,
  approval_token TEXT NOT NULL,
  token_consumed BOOLEAN NOT NULL DEFAULT FALSE,
  dispatched BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_change_plans_actor_id
  ON change_plans (actor_id);

CREATE INDEX IF NOT EXISTS idx_change_plans_business_object_key
  ON change_plans (business_object_key);

CREATE INDEX IF NOT EXISTS idx_change_plans_module_id
  ON change_plans (module_id);

CREATE INDEX IF NOT EXISTS idx_change_plans_status
  ON change_plans (status);

CREATE TABLE IF NOT EXISTS business_object_locks (
  business_object_key TEXT PRIMARY KEY,
  change_id TEXT NOT NULL,
  locked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS audit_records (
  audit_id TEXT PRIMARY KEY,
  event_type TEXT NOT NULL,
  actor_id TEXT NOT NULL,
  client_id TEXT,
  site_id TEXT,
  target_id TEXT NOT NULL,
  business_object_key TEXT,
  module_id TEXT,
  timestamp TIMESTAMPTZ NOT NULL,
  detail JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX IF NOT EXISTS idx_audit_records_actor_id
  ON audit_records (actor_id);

CREATE INDEX IF NOT EXISTS idx_audit_records_business_object_key
  ON audit_records (business_object_key);

CREATE INDEX IF NOT EXISTS idx_audit_records_module_id
  ON audit_records (module_id);

CREATE INDEX IF NOT EXISTS idx_audit_records_timestamp
  ON audit_records (timestamp DESC);
