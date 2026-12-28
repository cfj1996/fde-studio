# Research & Architectural Decisions: 002-user-management-overhaul

## Decision 1: 物理隔离的企业准入与审批架构
- **Decision**: 将企业准入登记与审批表 `enterprise_registrations` 放在 `fde_ops`（`platform-ops`）库中；企业注册时设置的密码只存 `bcrypt` 哈希；审核通过后由 `platform-ops` 自动开通 `Tenant`，并通过 HMAC-SHA256 签名（±300s 防重放）单向调用 `hub` 的 `POST /internal/v1/onboarding/provision-admin` 幂等创建 `active` 状态的 `tenant_admin` 账号（直接传 `password_hash`，全程零明文密码）。
- **Rationale**: 严格遵守宪法 I（`fde_ops` 与 `fde_hub` 物理隔离）和宪法 IV（零明文密码传输与落库），同时保证用户无需在审核通过后重复设置密码。
- **Alternatives considered**:
  - 在 `hub` 建待审核租户：会污染客户中台且无法与总控台的套餐/预算/网关密钥开通联动。
  - 审核通过后再发第二次邀请链接让用户设密：多一步操作，违背「登记 → 注册链接 → 注册 → 审核通过 → 登录」目标流程。

## Decision 2: 邮箱登录免填租户标识的解析策略
- **Decision**: 企业登录接口支持 `tenant_id` 可选：当传入 `tenant_id` 时精确匹配该租户；当未传入时按小写邮箱查询：若仅归属 1 个租户则直接走正常验密流程；若归属多个租户返回 `409 Conflict`（`tenant_required`，提示输入企业租户 ID，不泄露任何租户名称列表）；若 0 个租户则返回与其他错密一致的 `401 invalid_credentials`（防枚举）。
- **Rationale**: 兼顾单租户用户「邮箱 + 密码」极简登录体验与多租户 SaaS 隔离安全。
- **Alternatives considered**:
  - 强制所有用户手填 `tenant_id`：用户体验差，容易记不住随机 `ten_xxx`。
  - 未传时默认 `"default"`：审核开通的新企业全部是 `ten_xxx`，导致新客户直接登录失败。

## Decision 3: 密码找回与重置链接机制
- **Decision**: 本期无邮件服务，采用「管理员签发一次性密码重置链接」：数据表 `password_reset_tokens` 仅存 SHA-256 `token_hash`（24h 有效期，单次消费）。用户打开 `/hub/?reset_id=...&token=...` 预检并设置新密码后，事务内更新 `password_hash`、标记令牌已使用、吊销全部活跃会话并递增 `policy_epoch (pe)`。同时提供已登录用户自助修改密码接口 `POST /api/v1/auth/password/change`。
- **Rationale**: 覆盖「改密 / 忘密重置」完整闭环，无明文临时密码风险。
- **Alternatives considered**:
  - 管理员直接输入新密码替用户改密：会产生明文口令传递与合规风险。

## Decision 4: 厂商操作员管理界面（FDE 总控台）
- **Decision**: 后端已具备 `GET / POST / PATCH /platform/v1/operators`，补充 `POST /platform/v1/operators/{id}/reset-password` 与防锁死保护（禁禁用自己、禁禁用或降级最后一位活跃 `vendor_super_admin`）；前端在 `platform-ops/web` 新增独立「操作员管理」Tab（仅 `vendor_super_admin` 可见可操作），使用 Ant Design `Table` / `Modal` / `Drawer` / `Popconfirm`。
- **Rationale**: 补齐总控台账号管理闭环，消除依赖种子脚本改库的运维盲区。

## Decision 5: 跨端 Vite 代理与 Cookie 隔离
- **Decision**:
  - `FDE Hub` Refresh Cookie：`fde_rt`（`HttpOnly + SameSite=Lax`, `Path: "/"`）
  - `FDE Ops` Refresh Cookie：`fde_ops_rt`（`HttpOnly + SameSite=Lax`, `Path: "/"`）
  - `admin-console/vite.config.ts` 代理 `/ops/api` → `http://127.0.0.1:8091`（rewrite 去掉 `/ops/api`），供公开自助登记页与注册完成页调用。
  - 两者 Cookie 名称完全独立，即使同域 localhost 开发也不会互相覆盖。
