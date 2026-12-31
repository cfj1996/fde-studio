# 子计划 4/6：FDE 中台（Hub）运行时与管理控制台实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 FDE 中台（`hub/` + `admin-console/`）构建全新、干净的 BizPack v0.2 运行时与控制面：不可变 `.fdepack` 验签入库、按「租户 + 包」隔离的正式版/候选版双槽位与指定验收账号路由、一键转正与回滚、生产环境 OAuth 2.1 配置（禁手填 token）与内置 6 项一致性自检、员工 OAuth 令牌 AES-256-GCM 信封加密托管与轮换（401/吊销即时失效）、手动与漂移自动熔断、两阶段不可变审计持久化，以及基于 Ant Design (`zhCN`) 的 Hub 管理端 4 个核心页面。

**Architecture:**
- **限界上下文与分层（DDD）**：新增独立领域包 `hub/internal/bizruntime/`（零依赖旧版 `internal/pack` / `internal/pipeline` / `internal/approval`），直接组合已验证的 `hub/pkg/bizpack`、`hub/pkg/engine`、`hub/pkg/oauthconformance`，并复用 `hub/internal/security.EnvelopeCipher`（AES-256-GCM KEK 轮换信封加密）与 `hub/internal/auth`（租户账号、Session JWT 与 Studio `fdetok_*` 开发者令牌，遵循 D14）。
  - **Model 层** (`model.go`)：领域实体与纯规则（槽位路由 `ResolveRoute`、熔断优先级、禁止手填 token 校验、不可变版本与状态机）。
  - **Repository 层** (`store.go`, `memory_store.go`, `postgres_store_packs.go`, `postgres_store_runtime.go`)：7 个仓储接口 + 内存实现（单测）+ 真实 PostgreSQL `pgxpool` 实现（生产），配套幂等 SQL 迁移（`infra/db/migrations/005_bizpack_v02_runtime.sql` + `hub/internal/storage/postgres_schema.sql` 追加）。
  - **Service 层** (`pack_service.go`, `oauth_service.go`, `runtime_service.go`)：`.fdepack` Ed25519 验签/版本 Diff/灰度/转正/回滚；OAuth 2.1 PKCE 授权发起/防 Mix-Up & 防 CSRF 回调换取/单飞令牌轮换/401 即时吊销；对接 `engine.Executor`（实现 `TokenProvider`、`KillSwitch`、`AuditSink`、`DriftReporter`、`ConfirmStore`）并持久化 `SessionPlanDraft` 供子计划 5（Agent Web）直接调用。
  - **HTTP Handler 层** (`handler_control.go`, `handler_runtime.go`)：薄协议适配层，挂载在 Hub `App` 的 `/control/v2/bizruntime/*`（管理员/运营/审计/Studio 开发者）与 `/api/v2/bizruntime/*`（员工会话与 Agent Web 运行时），`tenant_id` 与 `fde_user_id` 严格取自鉴权后的身份上下文，绝不信任客户端传参。
- **管理端 UI（`admin-console/`）**：遵循 `AGENTS.md` §3（`antd` + `zhCN`）与 §4（TS/TSX ≤ 400 行、视图 ≤ 300 行），新增 `bizRuntimeClient.ts` 与 4 个 Ant Design 页面（业务包与灰度、生产环境与 OAuth、熔断与漂移、两阶段审计），并通过抽离 `HubTabRouter.tsx` 遵守童子军原则不让旧 `App.tsx` 膨胀。
- **红线约束**：
  - 全部非测试 Go 文件 ≤ 500 行、TS/TSX ≤ 400 行（视图 ≤ 300 行）、单函数/组件 ≤ 80 行；交付前必须过 `bash scripts/check-file-size.sh`。
  - 生产环境配置严禁接收明文员工 token（`manual_token`/`access_token`/`bearer_token` 直接 400 拒绝）；`oauth_client_secret`、PKCE `code_verifier`、员工 `access_token`/`refresh_token` 落盘前必须经 `EnvelopeCipher` + 业务 AAD 加密，GET 接口严禁回传明文。
  - `biz_audit_events` 在 PostgreSQL 数据库层由触发器强制只追加（禁 `UPDATE`/`DELETE`），`WRITE_INTENT` 写失败必须 fail-closed 阻断写操作。
  - 本版本无独立 CLI。

**Tech Stack:** Go 1.24 (`pgx/v5`, `pkg/bizpack`, `pkg/engine`, `pkg/oauthconformance`, `internal/security`, `internal/auth`), PostgreSQL 16 (Docker), React 19 + TypeScript + Ant Design 6 (`zhCN`) + Vitest + Testing Library.

---

## BDD 验收场景总表（与自动化测试一一对应）

| 场景 ID | Given / When / Then | 对应测试 |
| --- | --- | --- |
| **B1** | `Given` 有效 Ed25519 签名 `.fdepack` `When` 上传同 `(tenant, pack_id, version)` 第二次或上传被篡改/旧 epoch 包 `Then` 首次入库成功，重复版本返回 409（版本不可变），篡改/未签名/旧 epoch 返回 400 | `pack_service_test.go` |
| **B2** | `Given` 租户已配置 `prod=v0.1.0` 且 `candidate=v0.2.0`（指定测试人 `fde_alice`） `When` `fde_alice` 与 `fde_bob` 分别解析版本 `Then` `fde_alice` 路由到 `v0.2.0 (candidate)`，`fde_bob` 稳定路由到 `v0.1.0 (prod)`；转正后两人均为 `v0.2.0`；回滚后两人均恢复 `v0.1.0` | `pack_service_test.go`, `e2e_hub_runtime_test.go` |
| **B3** | `Given` 生产环境配置请求 `When` 请求包含 `manual_token`/`access_token` 或私网 HTTP 地址（非测试模式） `Then` 返回 400 拒绝；合法配置落库后 `client_secret` 仅以 AES-256-GCM 信封密文存储，查询时仅返回 `has_client_secret: true` | `oauth_service_test.go`, `handler_test.go` |
| **B4** | `Given` 员工发起 OAuth 授权 `When` 回调携错误/重放 `state`、跨用户 `state` 或不匹配 `iss` `Then` 拒绝 400/401（防 CSRF 与 Mix-Up）；合法回调后交换 token、拉取 `upstream_user_id` 并加密存储 | `oauth_service_test.go` |
| **B5** | `Given` 员工 access token 临近过期 `When` 并发多次请求 `AccessToken` `Then` 单飞锁仅发起一次 refresh 轮换并原子覆盖新密文；若上游返回 400/401 或调用 `DisableUser`，绑定立即标记 `revoked` 并返回 `ErrOAuthReconnectRequired` | `oauth_service_test.go`, `e2e_hub_runtime_test.go` |
| **B6** | `Given` 手动设置包级 `readonly` 或操作级 `disabled`，或引擎触发 `ReportDrift` `When` 员工查询能力或发起读写 `Then` `readonly` 允许读并阻断写，`disabled` 与 `drift_auto` 立即从可见操作裁剪并阻断执行 | `runtime_service_test.go`, `e2e_hub_runtime_test.go` |
| **B7** | `Given` 员工在 Hub 执行场景 1/2 写操作 `When` 经 `OpenDraft -> PatchDraft -> RequestConfirmation -> ConfirmAndExecute` `Then` `confirm_token` 原子单次消费，审计表不可变落库 `WRITE_INTENT` + `WRITE_RESULT` + `READBACK`（含 `fde_user_id` 与 `upstream_user_id`）；重放 `confirm_token` 被拒 | `runtime_service_test.go`, `postgres_store_test.go`, `e2e_hub_runtime_test.go` |
| **B8** | `Given` 真实 PostgreSQL 16 实例 `When` 连续两次执行幂等迁移并测试各仓储 CRUD、原子 claim 与 `UPDATE/DELETE biz_audit_events` `Then` 迁移幂等成功，并发 claim 仅成功一次，审计表 `UPDATE`/`DELETE` 遭 DB 触发器拒绝 | `postgres_store_test.go` |
| **B9** | `Given` Hub 管理端 Ant Design 4 个新页面 `When` 上传包/指定验收人员/转正回滚、配置 OAuth 并运行自检、切换熔断、按双身份检索审计 `Then` 交互与状态反馈正确，Vitest 全绿且 `tsc -b && vite build` 零错误 | `admin-console/src/__tests__/BizRuntimePages.test.tsx` |

---

## 文件与模块清单

| 路径 | 职责 | 行数预算 |
| --- | --- | --- |
| `infra/db/migrations/005_bizpack_v02_runtime.sql` | 幂等 SQL 迁移（8 张表 + 审计只追加触发器） | ~180 |
| `hub/internal/storage/postgres_schema.sql` | 追加相同 8 张表幂等 DDL（供 `storage.ApplySchema` 复用） | 仅追加 |
| `hub/internal/bizruntime/model.go` | 领域实体、错误码、槽位路由与校验纯函数 | ≤ 300 |
| `hub/internal/bizruntime/store.go` | 7 个仓储接口定义与查询过滤器 | ≤ 180 |
| `hub/internal/bizruntime/memory_store.go` | 并发安全内存仓储（单测用） | ≤ 450 |
| `hub/internal/bizruntime/postgres_store_packs.go` | PostgreSQL 包版本/槽位/环境配置/熔断仓储 | ≤ 380 |
| `hub/internal/bizruntime/postgres_store_runtime.go` | PostgreSQL OAuth 状态与绑定/草稿/确认令牌/只追加审计仓储 | ≤ 420 |
| `hub/internal/bizruntime/pack_service.go` | `.fdepack` 验签入库、版本 Diff、候选灰度、转正、回滚、路由解析 | ≤ 340 |
| `hub/internal/bizruntime/oauth_service.go` | 生产 OAuth 配置、内置一致性自检、PKCE 授权/回调、单飞轮换、吊销 | ≤ 450 |
| `hub/internal/bizruntime/runtime_service.go` | 引擎装配、熔断与漂移桥接、只读与草稿确认写闭环 | ≤ 380 |
| `hub/internal/bizruntime/handler_control.go` | `/control/v2/bizruntime/*` 管理端与 Studio 发布 HTTP 处理器 | ≤ 360 |
| `hub/internal/bizruntime/handler_runtime.go` | `/api/v2/bizruntime/*` 员工 OAuth 与 Agent Web 运行时 HTTP 处理器 | ≤ 320 |
| `hub/cmd/hub/app.go` + `hub/cmd/hub/app_routes.go` + `hub/cmd/hub/app_bizruntime.go` | 装配 `bizruntime` 服务、信任签名公钥、PostgreSQL/Memory 自动切换与路由挂载 | 新文件 ≤ 160 |
| `admin-console/src/api/bizRuntimeTypes.ts` | BizPack v0.2 控制面 DTO 类型定义 | ≤ 180 |
| `admin-console/src/api/bizRuntimeClient.ts` | `/control/v2/bizruntime/*` HTTP 客户端（含 Demo/Live 适配） | ≤ 260 |
| `admin-console/src/pages/biz/BizPacksPage.tsx` + `CandidateModal.tsx` + `UploadPackModal.tsx` | 业务包上传、版本列表、灰度指定、转正/回滚与 Diff 抽屉（antd + zhCN） | 每文件 ≤ 280 |
| `admin-console/src/pages/biz/BizEnvOAuthPage.tsx` | 生产环境与 OAuth 2.1 配置 + 6 项一致性自检报告（antd + zhCN） | ≤ 280 |
| `admin-console/src/pages/biz/BizKillSwitchPage.tsx` | 系统/操作熔断与漂移自动停用管理（antd + zhCN） | ≤ 240 |
| `admin-console/src/pages/biz/BizAuditPage.tsx` | 两阶段不可变审计查询与双身份明细（antd + zhCN） | ≤ 240 |
| `admin-console/src/components/HubTabRouter.tsx` | 从 `App.tsx` 抽离的标签导航与路由渲染（遵守童子军原则） | ≤ 180 |

---

## Task 1：领域模型、仓储接口、内存仓储与幂等 PostgreSQL 迁移

**Files:**
- Create: `infra/db/migrations/005_bizpack_v02_runtime.sql`
- Modify: `hub/internal/storage/postgres_schema.sql`
- Create: `hub/internal/bizruntime/model.go`
- Create: `hub/internal/bizruntime/store.go`
- Create: `hub/internal/bizruntime/memory_store.go`
- Create: `hub/internal/bizruntime/postgres_store_packs.go`
- Create: `hub/internal/bizruntime/postgres_store_runtime.go`
- Create: `hub/internal/bizruntime/store_test.go`
- Create: `hub/internal/bizruntime/postgres_store_test.go`

- [ ] **Step 1 (DDL 迁移):** 编写 `infra/db/migrations/005_bizpack_v02_runtime.sql`，幂等创建 8 张表：`biz_pack_versions`、`biz_pack_slots`、`biz_prod_env_configs`、`biz_oauth_states`、`biz_employee_oauth_bindings`、`biz_kill_switches`、`biz_confirm_tokens`、`biz_session_drafts`、`biz_audit_events`（注：共 9 张含草稿表，统一 `CREATE TABLE IF NOT EXISTS`），并为 `biz_audit_events` 添加 `BEFORE UPDATE OR DELETE` 只追加防篡改触发器 `trg_biz_audit_events_immutable`。将同样幂等 DDL 追加到 `hub/internal/storage/postgres_schema.sql` 末尾。
- [ ] **Step 2 (Red — 模型与仓储测试):** 编写 `store_test.go` 与 `postgres_store_test.go`（当设置 `TEST_POSTGRES_DSN` 时连接真实 PostgreSQL 验证）：
  - 覆盖 `ResolveRoute`（指定测试人 -> candidate；其他员工 -> prod；无版本 -> `ErrNoActiveVersion`）
  - 覆盖 `PackVersionRecord` 同 `(tenant, pack_id, version)` 二次写入返回 `ErrVersionImmutable`
  - 覆盖 `ConsumeOAuthState` 原子单次消费（第二次返回 `ErrStateConsumed`）
  - 覆盖 `ConfirmTokenStore.ClaimForExecution` 10 并发 goroutine 仅 1 个成功
  - 覆盖 `biz_audit_events` 在 PostgreSQL 上 `UPDATE` / `DELETE` 被触发器阻断，以及重复执行 `storage.ApplySchema` 幂等通过
- [ ] **Step 3 (Green — 实现模型与内存/PG 仓储):** 实现 `model.go`、`store.go`、`memory_store.go`、`postgres_store_packs.go`、`postgres_store_runtime.go`，确保每个非测试文件 ≤ 500 行、单函数 ≤ 80 行。
- [ ] **Step 4 (验证):** 启动 Docker PostgreSQL（`docker compose up -d postgres`）或运行带 `TEST_POSTGRES_DSN` 的实库测试：
  - `cd hub && go test -race -count=1 ./internal/bizruntime/... ./internal/storage/... -v`
  - `bash scripts/check-file-size.sh hub/internal/bizruntime`
- [ ] **Step 5 (Commit):** 提交 `feat(bizruntime): add domain models, memory/postgres repositories, and idempotent SQL migration`。

---

## Task 2：Pack 生命周期服务（`.fdepack` 验签、灰度槽位、转正、回滚与 Diff）

**Files:**
- Create: `hub/internal/bizruntime/pack_service.go`
- Create: `hub/internal/bizruntime/pack_service_test.go`

- [ ] **Step 1 (Red — 测试 B1 & B2):** 编写 `pack_service_test.go`：
  - 使用真实 `ed25519.GenerateKey` + `bizpack.LoadDir("../../pkg/bizpack/testdata/kp-mall")` + `bizpack.BuildArchive` 生成 v0.1.0 与 v0.2.0 签名 `.fdepack`。
  - 验证：有效包入库成功；字节篡改包 / 非信任公钥 / 低于 `minSecurityEpoch` 包被拒；重复上传同版本返回 `ErrVersionImmutable`；`AssignCandidate` 不影响 `prod` 槽位；`ResolvePackForUser` 对指定测试人路由 candidate、其他员工路由 prod；`DiffVersions` 返回真实变更清单；`PromoteCandidate` 原子切正并保存 `prev_prod_version`；`RollbackProd` 恢复上一正式版；无历史版本回滚返回 `ErrNoPreviousVersion`；多租户严格隔离（租户 A 的包对租户 B 不可见）。
- [ ] **Step 2 (Green — 实现 `pack_service.go`):** 调用 `bizpack.VerifyAndLoadArchive`、`bizpack.Diff`，加并发安全的已解析包内存缓存（按 `(tenant_id, pack_id, version, bundle_sha256)` 缓存）。
- [ ] **Step 3 (验证):** `cd hub && go test -race -count=1 ./internal/bizruntime/... -run TestPackService -v` 与 `bash scripts/check-file-size.sh hub/internal/bizruntime/pack_service.go`。
- [ ] **Step 4 (Commit):** 提交 `feat(bizruntime): add verified fdepack lifecycle, candidate routing, promote and rollback service`。

---

## Task 3：生产环境 OAuth 2.1 服务（加密配置、一致性自检、员工授权与单飞轮换）

**Files:**
- Create: `hub/internal/bizruntime/oauth_service.go`
- Create: `hub/internal/bizruntime/oauth_service_test.go`

- [ ] **Step 1 (Red — 测试 B3, B4, B5):** 编写 `oauth_service_test.go`（直接对接 `hub/pkg/mockauth.NewServer(mockauth.DefaultKPConfig(...))`）：
  - 生产环境配置包含任何手填 token 字段时拒绝 `ErrManualTokenForbidden`；非测试模式拒绝非 HTTPS / 私网 `base_url`；`oauth_client_secret` 在存储层验证为加密信封且不含明文。
  - `RunConformanceCheck` 调用 `oauthconformance.Run` 对 `mockauth` 返回 6/6 `StatusPassed`。
  - `StartAuthorize` + `CompleteCallback`：
    - 错误 `iss`（Mix-Up）返回 `ErrIssuerMismatch`；
    - 错误/过期/重放 `state` 或其他 `fde_user_id` 提交 `state`（CSRF）返回错误；
    - 合法回调完成 PKCE S256 换取 + 调用 `/api/permission-keys` 写入 `upstream_user_id` + `access_token`/`refresh_token` 均以 `EnvelopeCipher` 加密落库（断言存储原始密文不含明文 token）。
  - `AccessToken` 并发单飞轮换测试：将 `expires_at` 设为已过期，启动 8 个并发 goroutine 同时调用 `AccessToken` -> 仅触发 1 次上游 `/oauth/token` refresh，全部返回最新 token 且存储更新为轮换后的新 refresh token。
  - `mockSrv.DisableUser("op_alice")` 后再调 `AccessToken`（强制刷新或 `MarkBindingExpired`）-> 立即标记 `revoked` 并返回 `ErrOAuthReconnectRequired`；`Disconnect` 调用 RFC 7009 `/oauth/revoke` 并撤销本地绑定。
- [ ] **Step 2 (Green — 实现 `oauth_service.go`):**
  - SSRF 防护 HTTP 客户端（复刻/复用安全策略，生产禁私网，`AllowPrivateNet` 仅用于本地/测试显式配置）。
  - 每个密钥/令牌加密严格绑定 AAD（`tenant_id|pack_id|...` / `tenant_id|fde_user_id|pack_id|...`），防跨租户密文移植。
  - 单飞刷新使用按 `(tenant_id, fde_user_id, pack_id)` 分片的互斥锁，避免全局阻塞且杜绝并发重复使用同一 refresh token 触发上游重放吊销！
- [ ] **Step 3 (验证):** `cd hub && go test -race -count=1 ./internal/bizruntime/... -run TestOAuthService -v` 与 `bash scripts/check-file-size.sh hub/internal/bizruntime/oauth_service.go`。
- [ ] **Step 4 (Commit):** 提交 `feat(bizruntime): add encrypted OAuth 2.1 binding, singleflight rotation, and conformance service`。

---

## Task 4：执行引擎运行时桥接服务（权限裁剪、熔断/漂移、草稿持久化与两阶段审计）

**Files:**
- Create: `hub/internal/bizruntime/runtime_service.go`
- Create: `hub/internal/bizruntime/runtime_service_test.go`

- [ ] **Step 1 (Red — 测试 B6 & B7):** 编写 `runtime_service_test.go`：
  - 验证 `KillSwitchAdapter` 优先级：包级 `disabled` > 操作级 `disabled` > 包级 `readonly` > 操作级 `readonly`；
  - 验证 `DriftReporterAdapter.ReportDrift` 自动写入 `source="drift_auto", mode="disabled"` 熔断规则，随后 `ListVisibleOperations` 立即剔除该操作；
  - 验证 `AuditSinkAdapter` 落库失败时 `WRITE_INTENT` 阻断写请求（fail-closed）；
  - 验证 `OpenDraft` -> `PatchDraft`（含 revision 乐观锁冲突返回 409）-> `RequestConfirmation` -> `ConfirmAndExecute` 全闭环：草稿跨调用持久化、单次 `confirm_token` 原子消费、上游返回 401 时自动调用 `oauth.MarkBindingExpired` 使员工绑定立即失效并提示重连；
  - 验证审计查询按 `tenant_id` 强隔离，记录 `fde_user_id` + `upstream_user_id` + `pack_version` + `confirm_token_id` + 脱敏入参。
- [ ] **Step 2 (Green — 实现 `runtime_service.go`):** 组装 `engine.NewExecutor`，将 `OAuthService`（包装 401 失效钩子）、`KillSwitchStore`、`DriftReporter`、`AuditStore`、`ConfirmTokenStore`、`DraftStore` 全部接入。
- [ ] **Step 3 (验证):** `cd hub && go test -race -count=1 ./internal/bizruntime/... -run TestRuntimeService -v` 与 `bash scripts/check-file-size.sh hub/internal/bizruntime/runtime_service.go`。
- [ ] **Step 4 (Commit):** 提交 `feat(bizruntime): bridge engine executor with kill-switch, drift auto-disable, drafts, and audit`。

---

## Task 5：Hub HTTP 路由挂载（`/control/v2/bizruntime/*` + `/api/v2/bizruntime/*`）与端到端集成测试

**Files:**
- Create: `hub/internal/bizruntime/handler_control.go`
- Create: `hub/internal/bizruntime/handler_runtime.go`
- Create: `hub/cmd/hub/app_bizruntime.go`
- Modify: `hub/cmd/hub/app.go`（最小增量：挂载 `BizRuntime` 字段并在 `BuildApp` 中调用 `initBizRuntime`）
- Modify: `hub/cmd/hub/app_routes.go`（最小增量：注册 `/control/v2/bizruntime/*` 与 `/api/v2/bizruntime/*`）
- Create: `hub/internal/bizruntime/e2e_hub_runtime_test.go`

- [ ] **Step 1 (Red — 端到端 HTTP 测试):** 编写 `e2e_hub_runtime_test.go`，启动完整 Hub HTTP handler + 真实 `mockauth` + 模拟 `kp-mall` 业务服务，完整跑通：
  1. 管理员/Studio 开发者上传签名 `kp-mall` v0.1.0 & v0.2.0（校验篡改包 400、重复版本 409、无权限角色 403、跨租户访问 404）；
  2. 设置 v0.1.0 为正式版、v0.2.0 为 `fde_alice` 候选版 -> `fde_alice` 看到 v0.2.0，`fde_bob` 看到 v0.1.0；
  3. 配置生产环境 OAuth（拒绝含 `manual_token` 的 400 请求；GET 返回掩码无明文）并调用 `/conformance` 获得 6/6 PASS；
  4. `fde_alice` 走完 `POST /api/v2/bizruntime/oauth/{packId}/start` -> `mockauth` 授权 -> `POST .../exchange`；
  5. `fde_alice` 通过 HTTP 完成查询 + 场景 1/2 建品与设等级价写闭环，随后管理员查询 `/control/v2/bizruntime/audit` 验证 `WRITE_INTENT` + `WRITE_RESULT` + `READBACK` 均含双身份且脱敏；
  6. 熔断（`readonly` 放读阻写、`disabled` 全阻、漂移自动停用）；
  7. `mockauth.DisableUser("op_alice")` -> 下一次业务调用即时返回 401 `oauth_reconnect_required`；
  8. 一键转正 v0.2.0（`fde_bob` 切换至 v0.2.0）与一键回滚（恢复 v0.1.0）。
- [ ] **Step 2 (Green — 实现 Handler 与 `app_bizruntime.go`):**
  - `handler_control.go`：统一通过接口校验调用方角色（`platform_admin` / `operator` / `auditor` / `pack_submitter`）与 `TenantID`；校验上传 `.fdepack` ≤ 20 MiB；拒绝手动 token 字段。
  - `handler_runtime.go`：统一通过 `SessionManager.VerifyAccessToken` 解析 `TenantID` + `FDEUserID`；暴露 OAuth 绑定、能力列表、只读执行、草稿与确认写 API。
  - `app_bizruntime.go`：在 `hub/cmd/hub` 中自动接入 `Postgres`（配置了 `DatabaseURL` 时）或内存仓储，支持环境变量 `HUB_BIZPACK_TRUSTED_KEYS`（Ed25519 公钥，开发模式提供可配置注入）。
- [ ] **Step 3 (验证):**
  - `cd hub && go test ./...`
  - `cd hub && go test -race -count=1 ./internal/bizruntime/... ./cmd/hub/...`
  - `cd hub && go vet ./internal/bizruntime/... ./cmd/hub/...`
  - `bash scripts/check-file-size.sh hub/internal/bizruntime hub/cmd/hub/app_bizruntime.go`
- [ ] **Step 4 (Commit):** 提交 `feat(hub): mount bizruntime v2 control and employee runtime HTTP endpoints with E2E tests`。

---

## Task 6：Hub 管理控制台前端（`admin-console/`，Ant Design + `zhCN`）

**Files:**
- Create: `admin-console/src/api/bizRuntimeTypes.ts`
- Create: `admin-console/src/api/bizRuntimeClient.ts`
- Create: `admin-console/src/pages/biz/UploadPackModal.tsx`
- Create: `admin-console/src/pages/biz/CandidateModal.tsx`
- Create: `admin-console/src/pages/biz/BizPacksPage.tsx`
- Create: `admin-console/src/pages/biz/BizEnvOAuthPage.tsx`
- Create: `admin-console/src/pages/biz/BizKillSwitchPage.tsx`
- Create: `admin-console/src/pages/biz/BizAuditPage.tsx`
- Create: `admin-console/src/components/HubTabRouter.tsx`
- Modify: `admin-console/src/App.tsx`（抽离标签导航至 `HubTabRouter.tsx`，接入 4 个 BizPack v0.2 管理页）
- Create: `admin-console/src/__tests__/BizRuntimePages.test.tsx`

- [ ] **Step 1 (Red — 前端 Vitest 测试 B9):** 编写 `BizRuntimePages.test.tsx`（覆盖 Ant Design 组件交互与无障碍标签）：
  - `BizPacksPage`：展示包列表与正式/候选槽位、上传 `.fdepack` 弹窗校验扩展名、指定候选版与验收人员（FDE 账号多选）、查看版本 Diff 抽屉、`Popconfirm` 转正与回滚调用正确 API；
  - `BizEnvOAuthPage`：保存生产 `base_url` 与 OAuth 发现地址/`client_id`/`client_secret`（表单明确提示「不接受手填员工 Token」），点击「运行 6 项协议自检」渲染逐项通过/失败表格；
  - `BizKillSwitchPage`：展示手动与 `drift_auto` 熔断规则，新增包级/操作级 `readonly`/`disabled` 规则与恢复解除；
  - `BizAuditPage`：按包/员工/事件类型筛选，渲染双身份（FDE 账号 + 上游用户 ID）、`confirm_token_id`、状态标签与回读核实状态。
- [ ] **Step 2 (Green — 实现客户端、4 个 Ant Design 页面与路由抽离):**
  - 全部使用 `antd` 标准后台组件（`Card`, `Table`, `Form`, `Input`, `Select`, `Modal`, `Drawer`, `Popconfirm`, `Tag`, `Badge`, `Alert`, `Space`, `Button`, `Descriptions`, `Upload`），文案统一中文（配合 `main.tsx` 的 `zhCN`）。
  - 严格控制每个文件 ≤ 300 行（非测试 TS ≤ 400 行）、单组件 ≤ 80 行逻辑块。
- [ ] **Step 3 (验证):**
  - `cd admin-console && npm test`
  - `cd admin-console && npm run build`（零 TS 错误）
  - `bash scripts/check-file-size.sh admin-console/src/api/bizRuntimeTypes.ts admin-console/src/api/bizRuntimeClient.ts admin-console/src/pages/biz admin-console/src/components/HubTabRouter.tsx`
- [ ] **Step 4 (Commit):** 提交 `feat(admin-console): add Ant Design BizPack v0.2 pack rollout, OAuth conformance, kill-switch, and audit pages`。

---

## Final Gate & Verification Checklist

1. **后端全量单测与竞态检查**：
   - `cd hub && go test ./...`
   - `cd hub && go test -race -count=1 ./internal/bizruntime/... ./cmd/hub/...`
   - `cd hub && go vet ./internal/bizruntime/... ./cmd/hub/...`
2. **PostgreSQL 实库迁移与只追加触发器验证**：
   - `docker compose up -d postgres`
   - `TEST_POSTGRES_DSN="postgres://fde:fde_dev_password@127.0.0.1:5432/fde_studio?sslmode=disable" go test -count=1 -v ./internal/bizruntime/... -run TestPostgres`
   - 核验幂等执行两次建表无错、并发 `ClaimForExecution` 仅成功一次、`UPDATE/DELETE biz_audit_events` 遭数据库触发器阻断。
3. **前端全量单测与生产构建**：
   - `cd admin-console && npm test && npm run build`
4. **模块化行数与函数上限门禁**：
   - `bash scripts/check-file-size.sh --changed`
   - 核验全部新增非测试 Go 文件 ≤ 500 行、TS/TSX ≤ 400 行（视图 ≤ 300 行）、单函数 ≤ 80 行。
5. **安全红线复核**：
   - 零明文 token / client_secret / code_verifier 落库或回传；
   - 生产环境配置严格拒绝手动 token；
   - `tenant_id` / `fde_user_id` 全部来自服务端鉴权上下文。
