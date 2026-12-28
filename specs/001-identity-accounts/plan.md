# Implementation Plan: FDE 总控台与中台账号、邀请、登录、开发者令牌及权限申请

**Branch**: `001-identity-accounts` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

## Summary

在保持现有 5 端架构与端口前缀不变的前提下，将 **FDE 总控台（`platform-ops/`）** 与 **FDE 中台（`hub/` + `admin-console/`）** 的账号、邀请、登录会话、开发者令牌及员工权限申请补齐为生产级实现：
1. **双库物理隔离 + 真实持久化**：新建 `fde_ops` 给 `platform-ops`（新增 `PostgresStore`）；`hub` 统一将 `001`+`003` 表合入 `fde_hub`（新增 `PostgresAccountStore` + `PostgresSessionStore` + 接入 `RedisAuthStore` & Redis 登录限流）。
2. **安全会话与鉴权闭环**：可配置 Ed25519 密钥对、Cookie `Path` 对齐 `/hub/api` 与 `/ops/api`、防爆破限流、`Refresh Token` 轮换 + 重放吊销、`control.API` 组合认证器（支持登录 JWT + `fdetok_*` 开发者令牌 + 静态运维令牌）。
3. **跨服务开户联动**：`platform-ops` 通过 HMAC 签名内部请求同步首个 `tenant_admin` 邀请至 `hub`，并支持未配置 `HUB_INTERNAL_URL` 时的离线交付 fallback。
4. **全量 Ant Design (`zhCN`) 管理界面**：升级 `platform-ops/web` 与 `admin-console` 的登录、激活、租户管理、成员治理、邀请作废、开发者令牌签发/吊销、权限申请审批与「安全与设备」管理，Access Token 仅驻留内存并在 401 时无感刷新。

## Technical Context

**Language/Version**: Go（`hub/`、`platform-ops/server/`）；TypeScript + React 19（`admin-console/`、`platform-ops/web/`）  
**Primary Dependencies**: `pgx/v5`, `go-redis/v9`, `golang-jwt/jwt/v5`, `golang.org/x/crypto/bcrypt`, `antd` (`^6.7.5`, `zhCN`), `lucide-react`  
**Storage**: PostgreSQL 16（`127.0.0.1:5433`，物理隔离 `fde_ops` 与 `fde_hub`）；Redis 7（`127.0.0.1:6379`，`pe` / 限流 / kill-switch）  
**Testing**: Go 原生 `go test ./...`（含可选 `TEST_PG_DSN` 真实 PG 集成测试）；前端 `vitest` + `@testing-library/react`  
**Target Platform**: Linux / macOS 容器与本地开发服务  
**Project Type**: Multi-service web platform（`/ops/` `:8091/:5176` + `/hub/` `:8090/:5175`）  
**Constraints**: 禁止明文凭证落库；禁止 `localStorage`/`sessionStorage` 存长期 Token；禁止生产模式静默退回 `InMemory*Store`；引用静态资源必须使用 `${import.meta.env.BASE_URL}`。

## Constitution Check

- [x] **I. 物理隔离与 DDD 边界**：`fde_ops` 与 `fde_hub` 物理分库；严守 `model → repository → service → handler`。
- [x] **II. 禁止静默降级到内存**：`platform-ops` 与 `hub` 在生产模式下缺少 DB/Redis/密钥必须 Fail-Fast 或显式报错；`InMemory*` 仅限单测与显式 Demo。
- [x] **III. BDD 契约先行与 TDD**：先冻结 [contracts/auth-api.md](./contracts/auth-api.md) 与 BDD 场景，再按任务 Red → Green → Refactor。
- [x] **IV. 安全红线**：bcrypt + SHA-256 摘要 + `HttpOnly; SameSite=Lax` Cookie + `pe` 级联递增 + 跨租户 IDOR 阻断。
- [x] **V. 管理端 UI 规范**：`FDE Ops` 与 `FDE Hub` 全量采用 `antd` 标准组件与 `zhCN` 语言包。

## Project Structure

### Documentation (this feature)

```text
specs/001-identity-accounts/
├── spec.md                  # 需求与 BDD 验收场景
├── plan.md                  # 本技术方案
├── tasks.md                 # 分片可执行任务清单（Story Sharding）
├── checklists/
│   └── requirements.md      # Spec 质量检查单
└── contracts/
    └── auth-api.md          # DB 归属、API 契约、Cookie 与 HMAC 同步协议
```

### Source Code Scope (repository root)

```text
platform-ops/server/
├── cmd/platform-ops/main.go             # 接入 PostgresStore（fde_ops）、Ed25519、Hub 同步配置
└── internal/
    ├── store/postgres_schema.sql        # 补齐 vendor_operators / vendor_sessions
    ├── store/postgres_store.go          # 新增：pgxpool 实现全量 Store + VendorAuthStore
    ├── vendorauth/service.go            # 新增：厂商操作员 bcrypt 登录、RT 轮换、限流
    ├── tenant/service.go                # 补齐可选 HMAC 内部同步调用 Hub 建邀
    └── api/server.go                    # 新增 /platform/v1/auth/* 与 /platform/v1/operators*

hub/
├── cmd/hub/
│   ├── main.go                          # 读取 HUB_REDIS_URL / HUB_AUTH_ED25519_KEY / OPS_HUB_SHARED_SECRET
│   └── app.go                           # 注入 PostgresAccountStore / PostgresSessionStore / RedisAuthStore
└── internal/
    ├── storage/postgres_schema.sql      # 合并 org_nodes / org_grants / user_policy_epochs / 003 身份表
    ├── storage/postgres_auth_store.go   # 新增：PostgresAccountStore + PostgresSessionStore + org_grants 事务
    ├── auth/
    │   ├── accounts.go                  # 补齐跨租户校验、UpdateUser、RevokeDeveloperToken、org_grants 联动
    │   ├── sessions.go                  # 可配置密钥、完善吊销与设备管理
    │   ├── ratelimit.go                 # 新增：Redis/Memory 登录防爆破限流器
    │   └── http_handler.go              # 修复 Cookie Path、新增缺失路由、HMAC 内部建邀端点
    └── control/api.go                   # 组合认证器：兼容 StaticToken + Hub JWT + fdetok_*

platform-ops/web/src/
├── App.tsx                              # antd ConfigProvider(zhCN) + Layout + 内存态 AT + 静默 refresh
├── api/platformClient.ts                # Cookie credentials + 401 自动 refresh 重试 + auth/operators API
└── pages/
    ├── LoginPage.tsx                    # 接真实 /ops/api/platform/v1/auth/login（去除默认密码提示）
    └── TenantsPage.tsx                  # 全量重构为 antd Table/Form/Modal/Popconfirm

admin-console/src/
├── App.tsx                              # antd ConfigProvider(zhCN) + Layout + 内存态 AT + 静默 refresh
├── api/controlClient.ts                 # 注入内存态 AT + credentials: 'include' + 401 自动 refresh
└── pages/
    ├── LoginPage.tsx                    # 统一 BASE_URL、登录接真实接口
    ├── AcceptInvitePage.tsx             # 完整激活与校验反馈
    └── AccountsPage.tsx                 # 补齐：角色编辑抽屉、作废邀请、吊销令牌、安全与设备 Tab
```

**Structure Decision**: 严格沿用现有 5 端目录与包划分，仅补齐缺失的持久化实现、安全中间件、内部同步契约与 `antd` UI。

## Complexity Tracking

无违反宪法项。唯一新增跨服务接口为 `Ops → Hub` 的 HMAC 签名建邀端点，用于在不共享数据库的前提下完成首个 `tenant_admin` 激活闭环。
