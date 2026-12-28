# 租户账号体系、邀请机制与登录流程设计

> 状态：设计稿（基于现有 `platform-ops`、`hub/internal/auth` 与 `infra/db/migrations/001_initial_schema.sql` 对齐）

---

## 1. 核心原则与隐私边界

1. **全平台只维护 1 个企业内账号中心**：统一落在 **`Enterprise Hub`**（`hub/internal/auth`）。`FDE Studio`、`admin-console`、`agent-web` 不各自维护独立的注册表或密码库。
2. **严格的厂商 / 客户隔离**：
   - **`Platform Ops`（厂商运营）**只管理「租户记录 + 首个企业主管理员一次性邀请链接」，不存储、不查看企业内部的子账号、开发者、员工与业务数据。
   - **`Enterprise Hub`（企业控制面）**负责企业内部全部账号、组织树、邀请、Studio 开发者 Token、SSO 绑定、授权与撤权。
3. **禁止公网无门槛自注册**：涉及资金、库存、审批的 B 端平台不允许员工自行注册即见业务能力。统一采用 **「邀请制 / 企业 SSO 自动建号 + 权限申请审批」**。
4. **零明文凭证**：所有邀请 Token（`invtok_*`）与 Studio 提交 Token（`fdetok_*`）仅在生成时明文展示一次，数据库只存 **SHA-256 摘要**；用户密码使用 Argon2id / bcrypt 哈希。

---

## 2. 端到端开通与登录链路

```mermaid
flowchart LR
    OPS["Platform Ops<br/>厂商运营"] -- "1. 创建租户 +<br/>一次性邀请链接" --> TADMIN["企业主管理员<br/>(tenant_admin)"]
    TADMIN -- "2. 激活并登录" --> HUB["Enterprise Hub<br/>(admin-console + hub)"]

    HUB -- "3a. 邀请子管理员" --> SUB["子管理员<br/>(operator / auditor)"]
    HUB -- "3b. 邀请开发者 +<br/>签发 Submit Token" --> DEV["FDE 开发者<br/>(FDE Studio)"]
    HUB -- "3c. 批量邀请 / 邀请链接<br/>或对接企业 SSO" --> USER["普通业务员工<br/>(Agent Web / IM)"]

    IDP["企业 IdP / 企微 / 钉钉 / 飞书"] -. "可选: SSO 免密登录 +<br/>组织树同步" .-> HUB
    IDP -. "直接扫码登录" .-> USER
```

### 四类账号矩阵

| 角色 | 角色标识 | 开通方式 | 登录入口 | 默认权限 |
| --- | --- | --- | --- | --- |
| **企业主管理员** | `tenant_admin` | `Platform Ops` 开户时签发一次性邀请链接（`/admin-onboarding/accept`） | `admin-console` | 租户内全部管理、邀请、授权与熔断权限 |
| **子管理员** | `operator` / `auditor` | 主管理员在 `admin-console` 邀请/创建 | `admin-console` | 按角色隔离（`operator` 可配连接器与发包，`auditor` 仅审计只读） |
| **FDE 开发者** | `fde_developer` | 管理员在 `admin-console` 邀请并签发 `Submit Token`（支持绑定有效期与作用域） | `FDE Studio` 桌面端 | 可拉取目录、提交能力包审核；**无**生产发布与业务审批权 |
| **普通业务员工** | `member` | **优先**：企业 SSO / 企微 / 钉钉 / 飞书扫码登录自动建号<br/>**备选**：管理员在 `admin-console` 批量导入 / 发邀请链接 | `agent-web` (PWA) / IM 机器人 | **默认零业务写权限**；仅看到已授权模块，未授权模块可发起「权限申请」 |

> **关键区分**：普通员工是**「可登录申请权限，不可无门槛自建账号」**。

---

## 3. 数据库表设计（扩展 `001_initial_schema.sql`）

沿用现有 `org_nodes`、`org_grants`、`user_policy_epochs`、`kill_switches`，新增 4 张轻量表：

```sql
-- 1. 租户内账号主表（与 org_nodes 中 type='user' 的节点 1:1 关联）
CREATE TABLE IF NOT EXISTS users (
  user_id         TEXT PRIMARY KEY,
  tenant_id       TEXT NOT NULL,
  email           TEXT NOT NULL,
  display_name    TEXT NOT NULL,
  password_hash   TEXT,                          -- 纯 SSO 用户可为 NULL
  role            TEXT NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
  status          TEXT NOT NULL CHECK (status IN ('invited', 'active', 'disabled')) DEFAULT 'active',
  auth_source     TEXT NOT NULL CHECK (auth_source IN ('local', 'oidc', 'wecom', 'dingtalk', 'feishu')) DEFAULT 'local',
  external_sub    TEXT,                          -- SSO 外部唯一标识
  org_node_id     TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
  last_login_at   TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (tenant_id, email)
);

-- 2. 统一邀请表（覆盖主管理员激活、子管理员、开发者、员工邀请）
CREATE TABLE IF NOT EXISTS user_invites (
  invite_id       TEXT PRIMARY KEY,
  tenant_id       TEXT NOT NULL,
  email           TEXT NOT NULL,
  display_name    TEXT,
  role            TEXT NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'auditor', 'fde_developer', 'member')),
  org_node_id     TEXT REFERENCES org_nodes(id) ON DELETE SET NULL,
  token_hash      TEXT NOT NULL UNIQUE,          -- 仅存 SHA-256 摘要
  invited_by      TEXT NOT NULL,
  expires_at      TIMESTAMPTZ NOT NULL,
  accepted_at     TIMESTAMPTZ,
  revoked_at      TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 3. FDE Studio 开发者提交令牌（可独立吊销、绑定过期时间）
CREATE TABLE IF NOT EXISTS developer_tokens (
  token_id        TEXT PRIMARY KEY,
  tenant_id       TEXT NOT NULL,
  user_id         TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  name            TEXT NOT NULL,
  token_hash      TEXT NOT NULL UNIQUE,          -- 仅存 SHA-256 摘要
  scopes          JSONB NOT NULL DEFAULT '["pack:submit","catalog:read"]'::jsonb,
  expires_at      TIMESTAMPTZ NOT NULL,
  last_used_at    TIMESTAMPTZ,
  revoked_at      TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 4. 员工模块权限申请单（未授权员工在 Agent Web 发起）
CREATE TABLE IF NOT EXISTS access_requests (
  request_id      TEXT PRIMARY KEY,
  tenant_id       TEXT NOT NULL,
  user_id         TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  module_id       TEXT NOT NULL,
  requested_actions JSONB NOT NULL DEFAULT '["read"]'::jsonb,
  reason          TEXT NOT NULL DEFAULT '',
  status          TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')) DEFAULT 'pending',
  decided_by      TEXT,
  decided_at      TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

---

## 4. API 契约

### 4.1 厂商侧（`Platform Ops`，**已存在**）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `POST` | `/platform/v1/tenants` | 创建企业租户，可选同步签发首个 `tenant_admin` 邀请 |
| `POST` | `/platform/v1/tenants/{id}/admin-invite` | 补发/重发企业主管理员一次性邀请链接（`invtok_*`） |

### 4.2 认证与激活（`Enterprise Hub` 公共端点）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `POST` | `/api/v1/auth/invite/accept` | 校验 `invite_id` + `token`（比对 `token_hash`），设置密码或绑定 SSO，激活账号 |
| `POST` | `/api/v1/auth/login` | 邮箱 + 密码登录，返回短期 JWT（含 `user_id`、`tenant_id`、`role`、`pe`）+ Refresh Cookie |
| `POST` | `/api/v1/auth/oidc/callback` | 企业 IdP / 企微 / 钉钉 / 飞书 OIDC 回调；首次登录自动建 `member` 账号（零写权限） |
| `POST` | `/api/v1/auth/logout` | 吊销当前会话 |
| `GET` | `/api/v1/auth/me` | 返回当前登录用户信息、角色与可见能力摘要 |

### 4.3 企业治理侧（`Enterprise Hub` `/control/v1/`，需管理员角色）

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/control/v1/users` | `tenant_admin` / `operator` / `auditor` | 分页查询租户内账号列表（按角色、状态、部门过滤） |
| `POST` | `/control/v1/invites` | `tenant_admin` | 创建子管理员 / `fde_developer` / `member` 邀请，返回一次性激活链接 |
| `POST` | `/control/v1/invites/{id}/revoke` | `tenant_admin` | 作废未使用的邀请 |
| `PATCH` | `/control/v1/users/{id}` | `tenant_admin` | 变更角色、所属组织节点或禁用账号（禁用同步递增 `pe`） |
| `POST` | `/control/v1/users/{id}/developer-tokens` | `tenant_admin` / 本人（仅 `fde_developer`） | 签发 `FDE Studio` 提交令牌（`fdetok_*`，明文仅返回一次） |
| `DELETE` | `/control/v1/developer-tokens/{tokenId}` | `tenant_admin` / 本人 | 吊销指定开发者令牌 |
| `GET` | `/control/v1/access-requests` | `tenant_admin` / `operator` | 查看员工权限申请列表 |
| `POST` | `/control/v1/access-requests/{id}/decide` | `tenant_admin` | 审批通过/拒绝；通过时自动写入 `org_grants` |

### 4.4 员工权限申请（`Agent Web` 用户端）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `POST` | `/api/v1/access-requests` | 已登录员工对未授权模块发起权限申请 |
| `GET` | `/api/v1/access-requests/mine` | 查看自己的申请进度 |

---

## 5. 各端交互体验变化

1. **`admin-console`（Enterprise Hub 管理后台）**：
   - 增加登录页与 `/admin-onboarding/accept` 激活页。
   - 在现有 `IdentityOpsPage` 中扩展 3 个 Tab：**成员与子账号**、**邀请记录**、**Studio 开发者令牌**（保留原有老系统员工映射与 3 秒 `pe` 应急撤权）。
   - 新增 **权限申请审批** 入口（与 `access_requests` 打通）。
2. **`studio`（FDE Studio 桌面端）**：
   - 在 `ProjectLauncher` / `HubConnectionConfig` 中支持直接填写 Hub 地址 + **`Submit Token`（`fdetok_*`）**，或点击「浏览器登录 Hub」授权。
   - 本地离线编辑/仿真依然零依赖可用，仅在「同步 Hub 目录」与「提交能力包审核」时校验 `fdetok_*`。
3. **`agent-web`（FDE 业务助理工作台）**：
   - 增加统一登录门禁（支持企业 SSO / 账密两种模式，保留 `demo` 模式开关用于本地演示）。
   - 对未获授权的模块显示「🔒 需要权限 · 一键申请」按钮，直通 Hub `access_requests`。

---

## 6. 安全与联动规则

- **禁用即踢下线**：管理员禁用账号或执行应急撤权时，复用现有 `AuthStore.IncrementPolicyEpoch(ctx, userID)` 递增 `pe`，让所有旧 JWT 在 3 秒内失效。
- **离职联动**：接入企业 SSO / 企微 / 钉钉后，组织树同步检测到离职时自动将 `users.status` 置为 `disabled`、吊销该用户所有 `developer_tokens` 并递增 `pe`。
- **审计留痕**：所有邀请签发、激活、角色变更、Token 签发/吊销、权限审批均写入不可篡改审计日志。

---

## 7. 生产级登录与会话安全设计（对标 OWASP / OAuth 2.1 / 主流 B2B SaaS）

为保证稳定、防爆破、防 XSS/CSRF 与令牌窃取，全端统一按客户端形态采用行业成熟方案：

### 7.1 三端登录方式分流

| 客户端 | 推荐登录协议 | 凭证存储方式 | 对标产品 |
| --- | --- | --- | --- |
| **Web 端**（`admin-console` / `agent-web`） | 账密 + MFA、**OIDC Authorization Code + PKCE (S256)**、企微/钉钉/飞书扫码 | `HttpOnly + Secure + SameSite=Lax` Cookie（**禁止**把长期 Token 放 `localStorage`） | Linear / Vercel / 飞书 |
| **桌面端**（`FDE Studio` Tauri + `fde-cli`） | 优先 **系统浏览器 OAuth 2.1 + PKCE** 或 **Device Flow (RFC 8628)**；CI/CD 用限期 `fdetok_*` | **OS Keychain / Credential Manager**（禁止明文落盘） | GitHub CLI / VS Code |
| **IM 机器人**（企微 / 钉钉 / 飞书） | 厂商签名的双向长连接身份映射（映射到 `users.external_sub`） | 服务端托管，写操作强制跳回 Web/H5 二次确认 | 钉钉/飞书企业应用 |

### 7.2 双令牌与 Refresh Token 轮换（Rotation）

```mermaid
sequenceDiagram
    participant C as 客户端 (Web / Desktop)
    participant H as Enterprise Hub Auth
    participant R as Redis / PostgreSQL

    C->>H: POST /api/v1/auth/login (账密 / OIDC / Device)
    H->>R: 创建 user_sessions + 写入 RT_hash (family_id)
    H-->>C: AT (JWT, 15min, 含 sid/pe) + RT (HttpOnly Cookie, 7~14天)

    C->>H: 业务请求 (AT)
    H->>R: 校验签名 + 对比 Redis 中 pe (3秒内撤权生效)

    Note over C,H: AT 过期时自动刷新
    C->>H: POST /api/v1/auth/refresh (携带 RT_1)
    H->>R: 校验 RT_1 未使用 → 标记已轮换 → 签发 RT_2
    H-->>C: 新 AT + 新 RT_2

    Note over C,H: 若检测到已轮换的 RT_1 被重放
    H->>R: 立即吊销整个 family_id 会话 + 递增 pe + 写入安全审计告警
```

- **Access Token (AT)**：JWT（推荐 **EdDSA / RS256** 非对称签名，方便各业务系统仅靠 JWKS 公钥验签），有效期 **15 分钟**，Payload 最小化：`sub`、`tid`、`role`、`sid`、`pe`、`jti`、`iat`、`exp`。
- **Refresh Token (RT)**：32 字节密码学随机不透明串，库内仅存 **SHA-256 摘要**；每次刷新强制轮换（Rotation）；一旦出现旧 RT 重放，立刻判定令牌泄漏并吊销整条会话链。

### 7.3 密码、防爆破与防枚举（对齐 NIST SP 800-63B & OWASP）

- **密码哈希**：`bcrypt`（cost ≥ 10，当前 `hub/internal/auth` 已接入）或后续升级 `Argon2id`；最小长度 8 位，接入常见弱口令黑名单。
- **双维度限流与锁定**：按 `IP` 与 `tenant_id + email` 双维度计数（Redis 滑动窗口）：
  - 连续失败 5 次：强制图形验证码 / Turnstile 或指数退避延迟。
  - 15 分钟内连续失败 10 次：临时锁定该账号登录 15 分钟并触发安全告警。
- **防账号枚举**：登录失败统一返回「邮箱或密码错误」；找回密码统一返回「若邮箱已注册，重置邮件已发送」，并保持恒定响应耗时。
- **CSRF 防护**：Web Cookie 模式强制校验 `Origin` / `Referer` + `SameSite=Lax` + 状态变更接口校验 CSRF Token。

### 7.4 MFA 与高危操作二次确认（Sudo Mode）

- **管理员 MFA**：`tenant_admin` 与 `operator` 强制/默认引导绑定 **TOTP（RFC 6238，如 1Password / Google Authenticator）**，并生成 8~10 个一次性恢复码（仅存哈希）。
- **Sudo Mode（高危操作二次认证）**：执行以下操作时，若距上次强验证超过 **10 分钟**，要求重新确认密码或 TOTP：
  - 修改组织树权限 / 角色提权
  - 签发新的 `fdetok_*` 开发者令牌
  - 关闭全局 / 模块级熔断开关
  - 配置企业 SSO / 修改安全策略

### 7.5 会话与设备管理（扩展表 `user_sessions`）

```sql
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
  revoked_at         TIMESTAMPTZ,
  created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_sessions_user_active
  ON user_sessions (user_id, revoked_at) WHERE revoked_at IS NULL;
```

- 用户与管理员可在「安全与设备」页查看当前活跃设备，支持**踢出单个设备**或**一键退出全部设备**（同时递增 `pe`）。

---

## 8. 分阶段落地建议

- **P0（最小闭环）**：新增 DB Migration + `hub/internal/auth` 邀请/登录/开发者 Token 接口（**已完成基础实现**）。
- **P1（稳定安全登录核心）**：落地 `user_sessions`、双令牌 + Refresh Token Rotation + 重放检测、Redis 限流、Web `HttpOnly` Cookie、`admin-console` / `agent-web` 登录与激活页。
- **P2（桌面端与企业级增强）**：`FDE Studio` 接入 OAuth 2.1 PKCE / Device Flow + 系统钥匙串；管理员 TOTP MFA + Sudo Mode；企业 OIDC / 企微 / 钉钉 / 飞书组织树自动同步与离职自动吊销。
