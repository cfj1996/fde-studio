---
description: "Task list for 002-user-management-overhaul (TDD Red -> Green -> Refactor, sharded by user story)"
---

# Tasks: 002-user-management-overhaul（全系统用户管理体系整改）

**Input**: [spec.md](./spec.md), [plan.md](./plan.md), [data-model.md](./data-model.md), [contracts/user-management-api.md](./contracts/user-management-api.md), [research.md](./research.md)  
**Workflow**: 每个未完成任务严格按 **先写失败测试（Red）→ 最小实现（Green）→ 重构验证（Refactor）** 推进。

---

## Phase 1: US1 — 企业准入登记、注册与平台审核开通 (Priority: P1)

**Independent Test**: 分别走通「自助登记」与「总控台代登记」→ 注册链接预检 → 完成注册（进入 `pending_review` 不可登录）→ 总控台审核通过（自动开通租户 + HMAC 同步创建 `active` `tenant_admin`）或拒绝。

- [x] T001 [US1] 新增 `enterprise_registrations` 表结构与 `RegistrationStore` 内存/PG 双实现（`platform-ops/server/internal/store/{models.go,postgres_schema.sql,store.go,postgres_store.go}`）
- [x] T002 [US1] 实现登记/预检/完成注册/重发/审核通过（HMAC 同步 `provision-admin`）/拒绝服务与 HTTP 接口（`platform-ops/server/internal/tenant/registration.go`, `platform-ops/server/internal/api/{registrations.go,server.go}`）
- [x] T003 [US1] 实现 Hub 内部 HMAC 同步接口 `POST /internal/v1/onboarding/provision-admin` 及单测（`hub/internal/auth/{accounts.go,http_handler.go,http_handler_test.go}`）
- [x] T004 [US1] 实现 `admin-console` 自助登记与注册完成页、Vite `/ops/api` 代理及单测（`admin-console/src/pages/RegisterPage.tsx`, `admin-console/vite.config.ts`, `admin-console/src/__tests__/RegisterPage.test.tsx`）
- [x] T005 [US1] 实现 `platform-ops/web` 企业注册与审核面板（`platform-ops/web/src/components/RegistrationsPanel.tsx`, `TenantsPage.tsx`）
- [x] T006 [US1] 在 Docker PG（`fde_ops`）执行并验证 `enterprise_registrations` 幂等建表，`platform-ops/server/internal/api` 全包测试通过

---

## Phase 2: US2 — 企业登录免填租户标识与状态提示整改 (Priority: P1)

**Independent Test**: 唯一邮箱可免填 `tenant_id` 直接登录；多租户同邮箱未填 `tenant_id` 返回 `409 tenant_required`（不泄露租户名）；不存在与错密统一返回 `401 invalid_credentials`；禁用账号返回 `403 account_disabled`。

### Tests (Red)
- [x] T007 [P] [US2] 在 `hub/internal/auth/http_handler_test.go` 新增测试：唯一邮箱免填 `tenant_id` 登录成功、多租户同邮箱返回 `409 tenant_required`、未匹配邮箱返回 `401 invalid_credentials`

### Implementation (Green)
- [x] T008 [US2] 在 `hub/internal/auth/accounts.go` 扩展可选 `EmailUserFinder`（`ListUsersByEmail`）接口，在 `InMemoryAccountStore` 与 `hub/internal/storage/postgres_auth_store.go` 实现
- [x] T009 [US2] 改造 `hub/internal/auth/http_handler.go` 的 `handleLogin`：支持 `tenant_id` 可选解析与精确错误码映射
- [x] T010 [US2] 改造 `admin-console/src/pages/LoginPage.tsx`：`tenant_id` 设为可选（默认留空，提示「多租户同邮箱时填写」），当后端返回 `tenant_required` 时高亮提示输入租户 ID

---

## Phase 3: US3 — 个人安全中心：修改密码、一次性重置密码链接与设备管理 (Priority: P1)

**Independent Test**: 已登录用户修改密码（错旧密拒绝、成功吊销全端会话并 `pe++`）；管理员生成一次性重置链接 → 预检 → 设置新密码 → 链接失效且旧会话全部吊销。

### Tests (Red)
- [x] T011 [P] [US3] 在 `hub/internal/auth/http_handler_test.go` 新增测试：自助改密（旧密错误/新密过短/成功吊销会话+`pe++`）、管理员签发重置链接（跨租户 404）、预检、确认重置（成功+重放拒绝+旧会话失效）

### Implementation (Green)
- [x] T012 [US3] 在 `hub/internal/storage/postgres_schema.sql` 新增幂等表 `password_reset_tokens`，在 `hub/internal/auth/accounts.go`（含 `InMemoryAccountStore`）与 `hub/internal/storage/postgres_auth_store.go` 实现 `PasswordResetStore` 接口
- [x] T013 [US3] 在 `hub/internal/auth/accounts.go` 实现 `ChangePassword`、`IssuePasswordReset`、`InspectPasswordReset`、`ConfirmPasswordReset`（常量时间 SHA-256 校验，消费后吊销全端会话并 `pe++`）
- [x] T014 [US3] 在 `hub/internal/auth/http_handler.go` 挂载：`POST /api/v1/auth/password/change`、`POST /control/v1/accounts/users/{id}/password-reset`、`GET /api/v1/auth/password/reset/inspect`、`POST /api/v1/auth/password/reset/confirm`
- [x] T015 [US3] 新增 `admin-console/src/pages/ResetPasswordPage.tsx` 并在 `App.tsx` 接入 `?reset_id=...&token=...` 路由
- [x] T016 [US3] 在 `admin-console/src/pages/AccountsPage.tsx` 增加「成员重置密码链接」操作按钮及「安全与设备」Tab 内「修改密码」表单；新增 `ResetPasswordPage.test.tsx`

---

## Phase 4: US4 — 企业内成员邀请与账号治理（已完成基线核验） (Priority: P2)

- [x] T017 [US4] 邀请邮箱格式校验、防重复账号邀请（409）、自动作废旧 pending、预检接口 `/invite/inspect`、重发接口 `/invite/{id}/resend` 及常量时间比对
- [x] T018 [US4] `AcceptInvitePage.tsx` 预检与回传登录预填、`App.tsx` Hooks 顺序修复、`AccountsPage.tsx` 四态状态区分与重发按钮

---

## Phase 5: US5 — 厂商操作员全生命周期管理（FDE 总控台） (Priority: P2)

**Independent Test**: `vendor_super_admin` 可在界面查看、新增、修改角色、启停、重置密码（吊销全部会话）；禁止禁用自己或最后一位活跃超管；`vendor_ops`/`vendor_billing` 访问返回 403 且界面隐藏。

### Tests (Red)
- [x] T019 [P] [US5] 在 `platform-ops/server/internal/vendorauth/service_test.go` 新增测试：禁止禁用自己/最后一位活跃 `vendor_super_admin`、禁用/降级/重置密码吊销全部活跃会话

### Implementation (Green)
- [x] T020 [US5] 在 `platform-ops/server/internal/vendorauth/service.go` 实现防锁死保护与 `ResetOperatorPassword`，并在 `platform-ops/server/internal/api/server.go` 挂载 `POST /platform/v1/operators/{id}/reset-password`
- [x] T021 [US5] 新增 `platform-ops/web/src/pages/OperatorsPage.tsx`（Ant Design：`Table` / `Modal` / `Drawer` / `Popconfirm`），在 `types/platform.ts`、`components/Sidebar.tsx`、`App.tsx` 挂载「操作员管理」Tab（仅 `vendor_super_admin` 可见）

---

## Phase 6: Converge & 门禁验收（DoD）

- [x] T022 在 Docker PostgreSQL（`127.0.0.1:5433`）验证 `fde_ops` 与 `fde_hub` 幂等建表通过（含 `enterprise_registrations` 与 `password_reset_tokens`）
- [x] T023 运行全量验证：`hub` 全包全绿、`platform-ops/server` 全包全绿、`admin-console` 用户管理 4/4 测试文件 + 构建全绿、`platform-ops/web` 构建全绿、`studio` `studioAuth` 测试 + 构建全绿
