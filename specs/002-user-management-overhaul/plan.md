# Implementation Plan: 全系统用户管理体系整改（002-user-management-overhaul）

**Branch**: `002-user-management-overhaul` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)  
**Input**: Feature specification from `/specs/002-user-management-overhaul/spec.md`

## Summary

在 `001-identity-accounts` 已有基础上，按 Spec Kit + DDD + BDD + TDD 完成全系统用户管理体系整改：
1. **企业准入新流程**（已完成核心初版，需纳入 Spec 对齐与 PG 校验）：`登记(企业名称+邮箱) → 注册链接 → 完善注册 → 平台审核通过/拒绝 → 登录`。
2. **企业登录体验与状态提示整改**：支持 `tenant_id` 可选（唯一邮箱自动解析，多租户返回 `tenant_required`），待审核/已拒绝/已禁用状态清晰提示，防枚举一致报错。
3. **个人安全中心与密码闭环**：已登录用户自助修改密码、管理员签发一次性密码重置链接（`password_reset_tokens`）、独立重置密码页面（重置后强制吊销全端会话并 `pe++`）、活跃设备管理。
4. **厂商操作员全生命周期管理**：后端补齐重置密码与防锁死校验，前端 `platform-ops/web` 新增 `vendor_super_admin` 专属「操作员管理」界面。
5. **门禁收敛**：修复/补齐前后端测试、验证 Docker PostgreSQL（`fde_ops` + `fde_hub`）幂等建表与端到端冒烟。

## Technical Context

**Language/Version**: Go 1.24+（`hub/`、`platform-ops/server/`）；TypeScript 5 + React 19 + Vite 6（`admin-console/`、`platform-ops/web/`）  
**Primary Dependencies**: `pgx/v5`, `golang.org/x/crypto/bcrypt`, `crypto/ed25519`, `antd` (`zhCN`), `lucide-react`, `vitest`, `@testing-library/react`  
**Storage**: 物理隔离双库 PostgreSQL `127.0.0.1:5433`（`fde_ops` 与 `fde_hub`）+ Redis `127.0.0.1:6379`（限流与策略版本缓存）  
**Testing**: Go native `go test ./...`；前端 `vitest` + `@testing-library/react`；生产构建 `npm run build`  
**Target Platform**: Web（`/ops/` 与 `/hub/` 子路径部署）+ Go HTTP 服务（`:8091` / `:8090`）  
**Constraints**: 零明文密码与零明文长期令牌落库；`HttpOnly + SameSite=Lax` Cookie；生产模式禁止静默退回 `InMemory*Store`

## Constitution Check

- [x] **I. 物理隔离与 DDD 分层**：`enterprise_registrations` / `vendor_operators` / `vendor_sessions` 归属 `fde_ops`；`user_accounts` / `user_invites` / `password_reset_tokens` / `user_sessions` / `developer_tokens` / `access_requests` 归属 `fde_hub`。严格遵循 `model → store/repository → service → http handler`。
- [x] **II. 禁止静默降级到内存**：所有新增 Store 接口同时提供 `PostgresStore` / `PostgresAccountStore` 真实实现。
- [x] **III. BDD 契约先行与 TDD**：先落盘 `spec.md`、`data-model.md`、`contracts/`、`tasks.md`，再按 Red → Green → Refactor 执行。
- [x] **IV. 安全红线**：所有令牌仅存 SHA-256 摘要，密码仅存 `bcrypt` 哈希，常量时间比对 `subtle.ConstantTimeCompare`，改密/重置/禁用/降级/重放必吊销会话并递增 `pe`。
- [x] **V. 管理端 UI 与子路径规范**：统一 Ant Design (`zhCN`)，静态资源统一 `${import.meta.env.BASE_URL}icon.svg`。

## Project Structure (Affected Files)

```text
platform-ops/
├── server/internal/
│   ├── store/           # models.go, postgres_schema.sql, store.go, postgres_store.go
│   ├── vendorauth/      # service.go (防锁死、重置密码、吊销会话), service_test.go
│   ├── tenant/          # registration.go (登记/预检/完成/重发/审核通过HMAC同步/拒绝)
│   └── api/             # server.go, registrations.go, operators (reset-password), tests
└── web/src/
    ├── components/      # RegistrationsPanel.tsx, Header.tsx, Sidebar.tsx
    ├── pages/           # TenantsPage.tsx, OperatorsPage.tsx (NEW), LoginPage.tsx
    └── api/             # platformClient.ts

hub/internal/
├── auth/                # accounts.go (改密/重置/邮箱登录解析), http_handler.go, *_test.go
└── storage/             # postgres_schema.sql (password_reset_tokens), postgres_auth_store.go

admin-console/src/
├── pages/               # RegisterPage.tsx, AcceptInvitePage.tsx, ResetPasswordPage.tsx (NEW),
│                        # LoginPage.tsx, AccountsPage.tsx (重置链接入口 + 个人安全/改密Tab)
├── App.tsx              # 路由分发: ?reg_id / ?invite_id / ?reset_id
└── __tests__/           # RegisterPage, AcceptInvitePage, ResetPasswordPage, AccountsPage
```

## Rollout Phases

1. **Phase 0（已完成）**：`research.md`、`data-model.md`、`contracts/user-management-api.md`、`quickstart.md`。
2. **Phase 1（企业准入与邀请基线核验）**：核验已有 `enterprise_registrations` 与 `invite/inspect|resend` 实现并补齐 DB 幂等建表验证。
3. **Phase 2（企业登录免填租户 + 状态精确提示）**：TDD 改造 `hub/internal/auth` 登录解析与 `admin-console/src/pages/LoginPage.tsx`。
4. **Phase 3（密码管理闭环：自助改密 + 一次性重置链接）**：`hub` DB 迁移 + `AccountService` + HTTP 路由 + `ResetPasswordPage.tsx` + `AccountsPage.tsx` 安全与改密 Tab。
5. **Phase 4（厂商操作员管理闭环）**：`platform-ops/server` 防锁死与重置密码接口 + `platform-ops/web` `OperatorsPage.tsx`。
6. **Phase 5（Converge 门禁验收）**：前后端单测、构建、Docker PG 幂等迁移验证、接口冒烟。
