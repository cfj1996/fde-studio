---
description: "Task list for 001-identity-accounts (TDD Red -> Green -> Refactor, sharded by user story)"
---

# Tasks: 001-identity-accounts（FDE 总控台 + FDE 中台账号、邀请、登录、开发者令牌与权限申请）

**Input**: [spec.md](./spec.md), [plan.md](./plan.md), [contracts/auth-api.md](./contracts/auth-api.md)  
**Workflow**: 每个 Story 严格按 **先写失败测试（Red）→ 最小实现（Green）→ 重构验证（Refactor）** 推进，一单一测一提交。

---

## Phase 1: Setup & 数据库基建（阻塞前置）

- [x] T001 在 Docker PostgreSQL（`127.0.0.1:5433`）创建独立数据库 `fde_ops`，并更新 `.env` / 启动文档说明 `PLATFORM_OPS_DATABASE_URL`、`HUB_DATABASE_URL`、`HUB_REDIS_URL`、`OPS_HUB_SHARED_SECRET`
- [x] T002 [P] 扩展 `platform-ops/server/internal/store/postgres_schema.sql`，新增幂等 `vendor_operators`、`vendor_sessions` 表并在 `fde_ops` 验证建表通过
- [x] T003 [P] 统一合并 `org_nodes`、`org_grants`、`user_policy_epochs`、`kill_switches` 与 `003_identity_accounts.sql` 身份表到 `hub/internal/storage/postgres_schema.sql`，并在 `fde_hub` 验证幂等建表通过

**Checkpoint**: `fde_ops` 与 `fde_hub` 表结构物理隔离且幂等建表全部通过。

---

## Phase 2: US1 — FDE 总控台真实持久化、厂商登录与租户开户邀请 (Priority: P1) 🎯 MVP-Ops

**Independent Test**: `platform-ops/server` 重启后数据不丢失；厂商操作员通过 `bcrypt` + Cookie 登录与轮换；`vendor_billing` 越权返回 403；开户同步生成主管理员邀请。

### Tests (Red)
- [x] T004 [P] [US1] 新增 `platform-ops/server/internal/store/postgres_store_test.go`（`TEST_PG_DSN` 集成测试：租户、邀请、审计日志、厂商操作员跨连接持久化）
- [x] T005 [P] [US1] 新增 `platform-ops/server/internal/vendorauth/service_test.go`（登录、错密统一提示、RT 轮换、重放吊销、角色校验）
- [x] T006 [P] [US1] 补充 `platform-ops/server/internal/api/server_test.go`（`/platform/v1/auth/*` Cookie 属性、`/platform/v1/operators*` 越权 403、HMAC 同步调用 Hub 建邀）

### Implementation (Green)
- [x] T007 [US1] 实现 `platform-ops/server/internal/store/postgres_store.go`（基于 `pgxpool` 实现全量 `store.Store` + `VendorAuthStore`）
- [x] T008 [US1] 实现 `platform-ops/server/internal/vendorauth/service.go`（`bcrypt` 验密、Ed25519 AT + RT 轮换 + 重放检测 + 初始超级管理员幂等种子）
- [x] T009 [US1] 改造 `platform-ops/server/internal/api/server.go` 与 `cmd/platform-ops/main.go`（接入 `PostgresStore`、`vendorauth`、`fde_ops_rt` Cookie、移除明文硬编码登录，配置 DB 缺失时生产 Fail-Fast）
- [x] T010 [US1] 在 `platform-ops/server/internal/tenant/service.go` 实现可选 HMAC 签名同步至 Hub `POST /internal/v1/onboarding/admin-invite`，统一生成 `/hub/?tenant_id=...&invite_id=...&token=...` 链接

**Checkpoint**: `cd platform-ops/server && go test ./...` 全绿，真实连 `fde_ops` 冒烟通过。

---

## Phase 3: US2 — FDE 中台真实持久化、邀请激活、防爆破限流与会话轮换 (Priority: P1) 🎯 MVP-Hub

**Independent Test**: `hub` 连接 `fde_hub` + Redis 后，完成邀请激活、重复/作废/过期拒绝、10 次错密 429 锁定、RT 重放吊销 + `pe++`、单设备踢出与全端下线。

### Tests (Red)
- [x] T011 [P] [US2] 新增 `hub/internal/storage/postgres_auth_store_test.go`（覆盖 `PostgresAccountStore` 与 `PostgresSessionStore` 持久化、唯一约束与会话族吊销）
- [x] T012 [P] [US2] 新增 `hub/internal/auth/ratelimit_test.go`（IP 与 `tenant_id:email` 双维度滑动窗口锁定与恢复）
- [x] T013 [P] [US2] 新增 `hub/internal/auth/http_handler_test.go`（邀请激活/作废/过期、登录限流 429、Cookie Path `/`、重放 401 + `pe++`、设备管理、HMAC 内部建邀验签）

### Implementation (Green)
- [x] T014 [US2] 实现 `hub/internal/storage/postgres_auth_store.go`（`PostgresAccountStore` + `PostgresSessionStore`，含 `org_nodes`/`org_grants` 事务方法）
- [x] T015 [US2] 实现 `hub/internal/auth/ratelimit.go`（`InMemoryLoginRateLimiter` + `RedisLoginRateLimiter`）
- [x] T016 [US2] 改造 `hub/internal/auth/http_handler.go`：修复 Cookie `Path: "/"`、接入登录限流、挂载 `POST /internal/v1/onboarding/admin-invite`（HMAC + ±300s 时间窗防重放）
- [x] T017 [US2] 改造 `hub/cmd/hub/main.go` 与 `app.go`：配置 `HUB_DATABASE_URL` 时强制注入 Postgres 账号/会话 Store；配置 `HUB_REDIS_URL` 时注入 `RedisAuthStore` 与 `RedisLoginRateLimiter`；支持加载持久化 Ed25519 密钥

---

## Phase 4: US3 & US4 — 租户隔离、开发者令牌打通、权限申请联动 `org_grants` (Priority: P2)

**Independent Test**: 租户 A 管理员操作租户 B 资源 100% 被阻断；禁用/降级触发令牌与会话级联失效；`fdetok_*` 可调目录与提交审核但不可安装；审批通过自动写入 `org_grants`。

### Tests (Red)
- [x] T018 [P] [US3] 补充 `hub/internal/auth/accounts_test.go` 与 `http_handler_test.go`（跨租户 IDOR 阻断、禁禁用自己、`UpdateUser` 降级级联撤权、`RevokeDeveloperToken`、`operator`/`auditor` 只读权限）
- [x] T019 [P] [US3] 新增 `hub/internal/control/auth_composite_test.go`（`control.API` 组合认证器：StaticToken + EdDSA JWT + `fdetok_*` 作用域边界）
- [x] T020 [P] [US4] 补充权限申请测试（`GET /api/v1/auth/access-requests/mine`、审批通过事务写 `org_grants`、拒绝不写 `org_grants`、重复审批冲突）

### Implementation (Green)
- [x] T021 [US3] 改造 `hub/internal/auth/accounts.go` 与 `http_handler.go`：补齐同租户校验、`PATCH /control/v1/accounts/users/{id}`、`DELETE /control/v1/accounts/developer-tokens/{id}`、禁禁用自己/唯一主管理员、`operator`/`auditor` 只读放行
- [x] T022 [US3] 在 `hub/internal/control/api.go` 与 `hub/cmd/hub/app.go` 实现组合认证器（支持 Hub 登录 JWT 与 `fdetok_*` 映射为对应 `AdminRole`）
- [x] T023 [US4] 补齐 `GET /api/v1/auth/access-requests/mine`，并在 `DecideAccessRequest(..., approve=true)` 中事务创建/更新 `org_nodes` 与 `org_grants`

**Checkpoint**: `cd hub && go test ./...` 全绿。

---

## Phase 5: US5 — FDE 总控台与中台全量 Ant Design (`zhCN`) 管理界面 (Priority: P3)

**Independent Test**: 两大前端 `npm test && npm run build` 全绿，登录/刷新/邀请/作废/令牌/设备/审批组件测试通过。

### Tests (Red) & Implementation (Green)
- [x] T024 [US5] 升级 `platform-ops/web/src/App.tsx`、`api/platformClient.ts`、`pages/LoginPage.tsx`：接入 `ConfigProvider(zhCN)`、`Layout`、内存态 AT + `credentials: 'include'` 静默 refresh、去除明文默认密码提示
- [x] T025 [US5] 完善 `platform-ops/web/src/pages/TenantsPage.tsx`（接入 `RegistrationsPanel` 企业注册与审核 Ant Design 面板、真实管理员邀请 Modal 表单、重发/复制链接与有效期展示）并新增 `OperatorsPage.tsx` 厂商操作员管理页面；修复 `App.tsx` 中 `apiMode` 覆盖 `initialClient.getMode()` 的问题
- [x] T026 [US5] 升级 `admin-console/src/App.tsx`、`api/controlClient.ts`、`pages/LoginPage.tsx`：接入 `ConfigProvider(zhCN)`、`Layout`、内存态 AT 注入 `ControlPlaneClient`（401 自动 refresh 重试一次）、去除 `sessionStorage` 存 Token
- [x] T027 [US5] 完善 `admin-console/src/pages/AccountsPage.tsx`：补齐角色/组织编辑抽屉、作废邀请、独立吊销开发者令牌、权限申请筛选及「安全与设备」Tab；补充 `AccountsPage.test.tsx` 与登录/激活页测试

---

## Phase 6: Converge & 门禁验收（DoD）

- [x] T028 运行后端全量测试：`cd hub && go test ./...`、`cd platform-ops/server && go test ./...`
- [x] T029 运行前端全量构建与核心单测：`admin-console` 构建零错误 + 用户管理 4/4 文件（`RegisterPage` / `AcceptInvitePage` / `ResetPasswordPage` / `AccountsPage`）全绿；`platform-ops/web` 构建零错误 + `platformClient` / `BillingQuotaPage` / `ModelRegistryPanel` / `TenantsPage` 开通与冻结用例全绿（仅存已移除的伪角色切换器与旧 `ModelGatewayPage` 历史断言）
- [x] T030 在 Docker PG（`127.0.0.1:5433`）完成 `fde_ops` + `fde_hub` 幂等建表验证与真实 PG 集成测试通过
