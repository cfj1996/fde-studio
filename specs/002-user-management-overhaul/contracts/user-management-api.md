# API Contracts: 002-user-management-overhaul

## 1. FDE 总控台（`/ops/api` → `:8091`）

### 1.1 企业登记与审核（公开 + 厂商 RBAC）
| Method | Path | Auth | Request / Response |
| --- | --- | --- | --- |
| `POST` | `/platform/v1/registrations` | Public | `{ company_name, email }` → `201 { registration, register_token, register_url }` |
| `GET` | `/platform/v1/registrations/inspect?reg_id=&token=` | Public (token) | `200 { reg_id, company_name, email, status, expires_at }` / `401` |
| `POST` | `/platform/v1/registrations/complete` | Public (token) | `{ reg_id, token, display_name, password }` → `200 { registration }` (`pending_review`) |
| `GET` | `/platform/v1/registrations?status=` | Vendor (all) | `200 { registrations: [] }`（不含哈希） |
| `POST` | `/platform/v1/registrations/create` | `super_admin`/`ops` | `{ company_name, email, ttl_hours? }` → `201 { registration, register_token, register_url }` |
| `POST` | `/platform/v1/registrations/{id}/resend` | `super_admin`/`ops` | `{ ttl_hours? }` → `201 { registration, register_token, register_url }` |
| `POST` | `/platform/v1/registrations/{id}/approve` | `super_admin`/`ops` | `{ plan?, seat_limit?, key_mode?, daily_budget_usd?, monthly_budget_usd?, daily_token_limit? }` → `200 { registration, tenant, gateway_key }` |
| `POST` | `/platform/v1/registrations/{id}/reject` | `super_admin`/`ops` | `{ reason }` → `200 { registration }` |

### 1.2 厂商操作员管理（仅 `vendor_super_admin`）
| Method | Path | Auth | Request / Response |
| --- | --- | --- | --- |
| `GET` | `/platform/v1/operators` | `vendor_super_admin` | `200 { operators: [] }` |
| `POST` | `/platform/v1/operators` | `vendor_super_admin` | `{ username, display_name, email, role, password }` → `201 { operator }` |
| `PATCH` | `/platform/v1/operators/{id}` | `vendor_super_admin` | `{ display_name?, email?, role?, status? }` → `200 { operator }`（禁禁用自己/最后一位超管→`409`；禁用/降级吊销会话） |
| `POST` | `/platform/v1/operators/{id}/reset-password` | `vendor_super_admin` | `{ new_password }` → `200 { status: "password_reset" }`（≥8 位，吊销全部会话） |

### 1.3 Cookie 策略
- `fde_ops_rt`: `HttpOnly; SameSite=Lax; Path=/`（生产加 `Secure`）。

---

## 2. FDE 中台（`/hub/api` → `:8090`）

### 2.1 登录（支持免填 `tenant_id`）
- `POST /api/v1/auth/login`
  - Request: `{ tenant_id?, email, password, device_name? }`
  - 若未传 `tenant_id`：
    - 唯一匹配 1 个租户账号 → 正常验密
    - 匹配 ≥2 个租户 → `409 { error: { code: "tenant_required", message: "..." } }`
    - 匹配 0 个租户 → `401 { error: { code: "invalid_credentials", message: "invalid email or password" } }`（防枚举）
  - 若匹配账号为 `disabled` → `403 account_disabled`

### 2.2 密码管理（自助改密 + 一次性重置链接）
| Method | Path | Auth | Request / Response |
| --- | --- | --- | --- |
| `POST` | `/api/v1/auth/password/change` | Bearer AT | `{ current_password, new_password }` → `200 { status, policy_epoch }`（校验旧密，更新新密，吊销全部会话并 `pe++`） |
| `POST` | `/control/v1/accounts/users/{id}/password-reset` | `tenant_admin` (同租户) | `{ ttl_hours? }` → `201 { reset, reset_token, reset_url }`（`/hub/?reset_id=...&token=...`） |
| `GET` | `/api/v1/auth/password/reset/inspect?reset_id=&token=` | Public (token) | `200 { reset_id, tenant_id, email, expires_at }` / `401` |
| `POST` | `/api/v1/auth/password/reset/confirm` | Public (token) | `{ reset_id, token, new_password }` → `200 { status: "password_reset" }`（消费令牌、吊销全端会话并 `pe++`） |

### 2.3 邀请生命周期（已有 + 已完善）
| Method | Path | Auth | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/v1/auth/invite/inspect?invite_id=&token=` | Public (token) | 预检有效性与元数据 |
| `POST` | `/api/v1/auth/invite/accept` | Public (token) | 激活账号 |
| `POST` | `/control/v1/accounts/invites` | `tenant_admin` | 校验邮箱、禁邀已存在账号（409）、自动作废旧 pending |
| `POST` | `/control/v1/accounts/invites/{id}/resend` | `tenant_admin` | 吊销旧邀请并签发新链接 |
| `POST` | `/control/v1/accounts/invites/{id}/revoke` | `tenant_admin` | 作废邀请 |

### 2.4 内部 HMAC 同步接口
- `POST /internal/v1/onboarding/admin-invite`（HMAC-SHA256 + ±300s 防重放）
- `POST /internal/v1/onboarding/provision-admin`（HMAC-SHA256 + ±300s 防重放，接收 `password_hash`，幂等创建 `active` `tenant_admin`）

### 2.5 Cookie 策略
- `fde_rt`: `HttpOnly; SameSite=Lax; Path=/`（生产加 `Secure`）。
