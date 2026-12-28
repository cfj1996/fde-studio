# Data Model: 全系统用户管理体系整改（002-user-management-overhaul）

## 1. FDE 总控台数据库（`fde_ops`）

### `enterprise_registrations`（新增，已建幂等 DDL）
| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `reg_id` | TEXT | PK | `reg_*` |
| `company_name` | TEXT | NOT NULL | 企业名称 |
| `email` | TEXT | NOT NULL | 管理员邮箱（lowercase） |
| `token_hash` | TEXT | NOT NULL UNIQUE | 一次性注册令牌 SHA-256 摘要 |
| `source` | TEXT | CHECK (`self_service`, `ops_assisted`) | 登记来源 |
| `status` | TEXT | CHECK (`link_issued`, `pending_review`, `approved`, `rejected`, `revoked`) | 生命周期状态 |
| `display_name` | TEXT | NOT NULL DEFAULT `''` | 负责人姓名 |
| `password_hash` | TEXT | NOT NULL DEFAULT `''` | 注册时设定的 `bcrypt` 哈希 |
| `expires_at` | TIMESTAMPTZ | NOT NULL | 注册链接过期时间 |
| `registered_at` | TIMESTAMPTZ | NULL | 完成注册提交时间 |
| `reviewed_by` | TEXT | NOT NULL DEFAULT `''` | 审核操作员 |
| `reviewed_at` | TIMESTAMPTZ | NULL | 审核时间 |
| `reject_reason` | TEXT | NOT NULL DEFAULT `''` | 拒绝原因 |
| `tenant_id` | TEXT | NOT NULL DEFAULT `''` | 审核通过后关联正式租户 ID |
| `created_at` / `updated_at` | TIMESTAMPTZ | NOT NULL | 时间戳 |

**状态机**:
- `link_issued` → `pending_review`（完成注册，不可重复使用）
- `link_issued` / `revoked` → `link_issued`（运营重发，旋转 `token_hash` 与 `expires_at`）
- `pending_review` → `approved`（开通 `Tenant` + HMAC 同步 `tenant_admin`）
- `pending_review` → `rejected`（记录 `reject_reason`）

### `vendor_operators` & `vendor_sessions`（复用已有表）
- 新增约束规则（Service 层强校验）：
  - 禁止禁用操作员自身
  - 禁止禁用或降级最后一名活跃 `vendor_super_admin`
  - 禁用/降级/重置密码必须调用 `RevokeAllVendorSessions`

---

## 2. FDE 中台数据库（`fde_hub`）

### `password_reset_tokens`（新增幂等表）
| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `reset_id` | TEXT | PK | `rst_*` |
| `tenant_id` | TEXT | NOT NULL | 归属租户 |
| `user_id` | TEXT | NOT NULL REFERENCES `user_accounts(user_id)` ON DELETE CASCADE | 目标用户 |
| `token_hash` | TEXT | NOT NULL UNIQUE | 一次性重置令牌 SHA-256 摘要 |
| `issued_by` | TEXT | NOT NULL | 签发人（管理员 ID 或 `self`） |
| `expires_at` | TIMESTAMPTZ | NOT NULL | 有效期（默认 24h） |
| `used_at` | TIMESTAMPTZ | NULL | 使用时间（非空即作废） |
| `revoked_at` | TIMESTAMPTZ | NULL | 作废时间 |
| `created_at` | TIMESTAMPTZ | NOT NULL DEFAULT NOW() | 创建时间 |

索引：`idx_password_reset_tokens_tenant_user (tenant_id, user_id)`

### 复用实体（`user_accounts`, `user_invites`, `user_sessions`, `developer_tokens`, `access_requests`, `org_grants`）
- `user_accounts`: `(tenant_id, LOWER(email))` 唯一；跨租户允许同邮箱。
- 查询扩展：`ListUsersByEmail(ctx, email)`（仅用于登录免填 `tenant_id` 时判断归属租户数是否唯一）。
