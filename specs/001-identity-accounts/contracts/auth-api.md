# API, Cookie & Cross-Service Contracts: 001-identity-accounts

## 1. 数据库归属与隔离

| 数据库 | 服务 | 核心表 |
| --- | --- | --- |
| **`fde_ops`** | `platform-ops/server` | `tenants`、`tenant_admin_invites`、`vendor_operators`、`vendor_sessions`、`llm_providers`、`routing_policies`、`usage_records`、`official_pack_releases`、`tenant_pack_entitlements`、`vendor_audit_logs` |
| **`fde_hub`** | `hub` | `org_nodes`、`org_grants`、`user_policy_epochs`、`kill_switches`、`users`、`user_invites`、`developer_tokens`、`access_requests`、`user_sessions` + 原有 `installed_packs` 等 12 张表 |
| **Redis (`:6379`)** | `hub` & `platform-ops` | `fde:auth:pe:{user_id}`、`fde:auth:kill_switches`、`fde:rl:login:{ip}`、`fde:rl:login:{tenant}:{email}` |

## 2. Cookie 与凭证契约

| 服务 | Cookie 名称 | `Path` | 安全属性 | 说明 |
| --- | --- | --- | --- | --- |
| **FDE Ops** | `fde_ops_rt` | `/` | `HttpOnly; SameSite=Lax`（HTTPS 开 `Secure`） | 仅存不透明 `rt_*` 轮换刷新令牌；AT（15m EdDSA JWT）仅存内存 |
| **FDE Hub** | `fde_rt` | `/` | `HttpOnly; SameSite=Lax`（HTTPS 开 `Secure`） | 兼容 `/hub/api/api/v1/auth/refresh` 与 `/api/v1/auth/refresh`；AT（15m EdDSA JWT）仅存内存 |

- 桌面端/CLI 可显式传 `X-Client-Type: desktop` 在响应体获取 `refresh_token`（存入 OS Keychain）；Web 端不回传明文 RT。

## 3. 新增 / 补齐 HTTP 端点

### 3.1 FDE Ops（外部前缀 `/ops/api`）
- `POST /platform/v1/auth/login` — `{username, password}` → `{access_token, expires_at, operator}` + `Set-Cookie: fde_ops_rt`
- `POST /platform/v1/auth/refresh` — 校验并轮换 `fde_ops_rt` → 新 AT + 新 Cookie
- `POST /platform/v1/auth/logout` — 吊销当前会话并清 Cookie
- `GET /platform/v1/auth/me` — 当前运营账号信息
- `GET/POST /platform/v1/operators` & `PATCH /platform/v1/operators/{id}` — 仅 `vendor_super_admin`

### 3.2 FDE Hub（外部前缀 `/hub/api`）
- 公共认证端点（`/api/v1/auth/*`）：
  - `POST /api/v1/auth/invite/accept`
  - `POST /api/v1/auth/login`（接 Redis/Memory 双维度限流：15 分钟内 10 次失败锁定 15 分钟返回 `429`）
  - `POST /api/v1/auth/refresh`（重放旧 RT → `401 refresh_token_reused` + 吊销 `family_id` + `pe++`）
  - `POST /api/v1/auth/logout`
  - `GET /api/v1/auth/me`
  - `GET /api/v1/auth/sessions`、`DELETE /api/v1/auth/sessions/{id}`、`POST /api/v1/auth/sessions/revoke-all`
  - `POST /api/v1/auth/access-requests`
  - **`GET /api/v1/auth/access-requests/mine`**（新增）
- 治理端点（`/control/v1/accounts/*`，强制同 `tenant_id` 隔离）：
  - `GET /control/v1/accounts/users`（允许 `tenant_admin` / `operator` / `auditor`）
  - **`PATCH /control/v1/accounts/users/{id}`**（新增，仅 `tenant_admin`：改 `role` / `org_node_id` / `status`，降级或禁用触发级联吊销与 `pe++`）
  - `POST /control/v1/accounts/users/{id}/disable`（仅 `tenant_admin`，禁禁用自己且同租户唯一主管理员不可禁）
  - `POST /control/v1/accounts/invites`、`GET /control/v1/accounts/invites`、`POST /control/v1/accounts/invites/{id}/revoke`
  - `POST /control/v1/accounts/users/{id}/developer-tokens`、`GET /control/v1/accounts/developer-tokens`
  - **`DELETE /control/v1/accounts/developer-tokens/{id}`**（新增，独立吊销令牌）
  - `GET /control/v1/accounts/access-requests`（允许 `tenant_admin` / `operator` / `auditor`）
  - `POST /control/v1/accounts/access-requests/{id}/decide`（仅 `tenant_admin`；`approve=true` 事务写入 `org_grants`）

### 3.3 `control.API` 组合认证规则
按顺序尝试：
1. `StaticTokenAuthenticator`（运维自动化兜底）
2. `SessionManager.VerifyAccessToken`（EdDSA JWT：`tenant_admin → platform_admin`、`operator → operator`、`auditor → auditor`）
3. `AccountService.VerifyDeveloperToken`（`fdetok_*` → `RolePackSubmitter`，仅允许目录只读与 `submissions` 提交/查看）

## 4. Ops → Hub 服务间 HMAC 签名建邀协议
- `POST /internal/v1/onboarding/admin-invite`（`hub`）
- 请求头：
  - `X-Ops-Timestamp`: Unix 秒（允许偏差 ±300s）
  - `X-Ops-Signature`: `HMAC-SHA256(OPS_HUB_SHARED_SECRET, timestamp + "." + raw_body)` hex
- 请求体：`{tenant_id, invite_id, email, display_name, token_hash, expires_at}`（**不传输明文 `invtok_*`**）
- 响应：`201 Created`（幂等：同 `invite_id` 重复同步返回 `200 OK`）；同时确保 `org_nodes` 中存在租户根节点。
- 生成前端链接统一为：`/hub/?tenant_id=<id>&invite_id=<inv>&token=<raw_token>`。
