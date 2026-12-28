-- 003_identity_accounts.sql
-- Tenant-scoped identity, invitation, Studio developer tokens, and member access requests.
-- Design reference: docs/identity-and-accounts.md
-- Security invariants:
--   1. Raw invite tokens (invtok_*) and developer tokens (fdetok_*) are NEVER persisted; only SHA-256 hex digests.
--   2. Passwords are stored strictly as strong salted hashes (bcrypt / Argon2id).
--   3. Disabling a user MUST bump user_policy_epochs.policy_epoch so existing JWTs expire immediately.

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
  invite_id     TEXT PRIMARY KEY,
  tenant_id     TEXT NOT NULL,
  email         TEXT NOT NULL,
  display_name  TEXT,
  role          TEXT NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
  org_node_id   TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
  token_hash    TEXT NOT NULL UNIQUE,
  invited_by    TEXT NOT NULL,
  expires_at    TIMESTAMPTZ NOT NULL,
  accepted_at   TIMESTAMPTZ,
  revoked_at    TIMESTAMPTZ,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_invites_tenant ON user_invites (tenant_id, created_at DESC);

CREATE TABLE IF NOT EXISTS developer_tokens (
  token_id      TEXT PRIMARY KEY,
  tenant_id     TEXT NOT NULL,
  user_id       TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  name          TEXT NOT NULL,
  token_hash    TEXT NOT NULL UNIQUE,
  scopes        JSONB NOT NULL DEFAULT '["pack:submit","catalog:read"]'::jsonb,
  expires_at    TIMESTAMPTZ NOT NULL,
  last_used_at  TIMESTAMPTZ,
  revoked_at    TIMESTAMPTZ,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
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
