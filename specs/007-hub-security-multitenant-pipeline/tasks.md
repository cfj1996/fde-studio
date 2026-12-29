# Tasks: Hub 零信任安全加固、多租户隔离与声明式 API 合并管道

**Input**: Design documents from `/specs/007-hub-security-multitenant-pipeline/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [docs/module-enrollment-agent-design.md](../../docs/module-enrollment-agent-design.md)

**Tests**: 严格遵守工程宪法 Principle III（**TDD Red → Green → Refactor**），每个用户故事阶段均先编写失败的 `go test` 测试，再实现最小可通过代码并重构；同时遵守 Principle VI（新增/修改 Go 非测试文件均 `≤ 500` 行，单函数 `≤ 80` 行）。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 归属用户故事（`[US1]`–`[US4]`）

---

## Phase 1: Setup (Shared Baseline)

**Purpose**: 确认基线测试通过并建立新增类型骨架

- [ ] T001 Run baseline `go test ./...` in `hub/` and record current pass/fail status before any edits
- [ ] T002 [P] Create `hub/internal/pack/types_mapping.go` declaring `QueryParamSpec` (`expr`, `uri_component`), `EncodingType` (`json|form|multipart|query`), `ErrorCatalogEntry`, `EvidenceAnchor`, `EnumUnitTransform`, `OutputMappingSpec` (`unwrap`, `output_pick`, `rename`, `transforms`), and `OpTransform = "transform"`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: 落地 DNS-Pinned SSRF 安全传输层与 PostgreSQL 4 表复合主键幂等迁移地基（阻塞 US1–US4）

- [ ] T003 [P] Write failing unit tests for DNS-Pinned SSRF blocking (IPv4 RFC1918/loopback/link-local/IMDS `169.254.169.254`, IPv6 loopback/ULA/link-local, DNS rebinding custom resolver, and HTTP 301/302/307/308 redirect rejection) in `hub/internal/security/ssrf_transport_test.go`
- [ ] T004 [P] Implement DNS-Pinned `DialContext` + no-auto-redirect `CheckRedirect` transport builder (`NewSafeHTTPClient`) in `hub/internal/security/ssrf_transport.go` (≤ 280 lines)
- [ ] T005 Update `hub/internal/storage/postgres_schema.sql` with idempotent composite PK migration for `system_connectors (tenant_id, env, connector_id)`, `user_mappings (tenant_id, env, user_id, connector_id)` (updating composite FK), `installed_packs (tenant_id, env, pack_id, version)`, and `widget_bundles (tenant_id, env, pack_id, version, slot_id)`
- [ ] T006 Verify idempotent SQL migration executes cleanly twice in a row against Docker PostgreSQL (`127.0.0.1:5433`)

**Checkpoint**: SSRF 安全出站底座与 4 表复合主键迁移就绪。

---

## Phase 3: User Story 1 - 零信任 CAP v1 认证、防自审批与真实运行态接线 (Priority: P1) 🎯 MVP

**Goal**: 彻底消除裸头认证绕过、AI 自审批与空壳接线，打通真实执行、真实熔断与权威回读核验。

**Independent Test**: 无 Bearer JWT（含伪造 `X-FDE-*` 头）一律 `401`；`prepare` 响应不含 `approval_token`；带 `:approve` scope 的已签名 JWT 调 `/mcp` 返回 `403`；伪造头无法绕过审批校验；熔断生效阻断写入；`InvokeReadback` 失败或字段不匹配时严禁返回 `executed`。

### Tests for User Story 1 (Red First) ⚠️

- [ ] T007 [P] [US1] Write failing tests in `hub/cmd/hub/cap_v1_runtime_test.go` covering: missing Authorization + forged `X-FDE-Tenant-ID`/`X-FDE-User-ID` → `401`, `POST /hub/api/v1/cap/prepare` omits `approval_token`, expired/replayed out-of-band confirmation token → `401`, active kill-switch blocks execution, and real invoker + store wiring (no in-memory silent fallback in prod)
- [ ] T008 [P] [US1] Write failing tests in `hub/internal/approval/cap_v1_security_test.go` covering: `RejectApproveScopeOnMCP` verifies signed JWT claims instead of raw headers, and `CAPv1Service.ConfirmPlan` surfaces `InvokeReadback` errors/mismatches instead of discarding them

### Implementation for User Story 1

- [ ] T009 [P] [US1] Update `hub/internal/approval/cap_v1_http.go` so `RejectApproveScopeOnMCP` validates signed JWT claims via injected `auth.Verifier` (rejecting `:approve` / `approval_session` claims with `403` and ignoring forged raw headers)
- [ ] T010 [P] [US1] Fix `hub/internal/approval/cap_v1_digest.go` to check and propagate `InvokeReadback` error and field match assertions, transitioning mismatched/failed readback plans to `manual_review` or `failed` with persisted readback details
- [ ] T011 [US1] Implement `hub/cmd/hub/cap_v1_invoker.go` wiring real declarative `pipeline.Executor`, `MCPProxyExecutor`, real readback execution, real kill-switch checker, and true capability `EvidenceTier` propagation (replacing `runtimeDeclarativeInvoker` no-op stubs)
- [ ] T012 [US1] Refactor `hub/cmd/hub/cap_v1_runtime.go` to remove `X-FDE-*` unauthenticated fallback in `resolvePrincipal`, remove `ApprovalToken` field from `CAPv1PrepareHTTPResponse` and `handlePrepare`, and wire real PG/Redis stores & `cap_v1_invoker.go` (keeping file ≤ 500 lines)

**Checkpoint**: US1 全部安全单测转绿，CAP v1 零信任与真实执行闭环可独立验收。

---

## Phase 4: User Story 2 - 全栈多租户×环境复合隔离与对象锁修复 (Priority: P1)

**Goal**: 补齐 4 表复合主键查询、`AcquireScopedObjectLock` 5 列修复以及 `downstream.go` / `mcp_proxy.go` 的 `(tenant_id, env, connector_id)` 硬隔离。

**Independent Test**: 同库同进程双租户同名资产无碰撞且跨租户 `404`；`AcquireScopedObjectLock` 写入完整 5 个 `NOT NULL` 列不报错；租户 A 的下游信封与 MCP 熔断与租户 B 物理隔离。

### Tests for User Story 2 (Red First) ⚠️

- [ ] T013 [P] [US2] Write failing tests in `hub/internal/storage/postgres_tenant_queries_test.go` verifying `AcquireScopedObjectLock` populates `namespace`, `capability_id`, `reason`, `locked_by`, `lock_token` alongside `(business_object_key, change_id, tenant_id, env)` and enforces per-tenant isolation on all 4 composite PK tables
- [ ] T014 [P] [US2] Write failing tests in `hub/internal/auth/downstream_tenant_test.go` verifying secret resolution & AES-256-GCM AAD `connector:{tenant_id}:{env}:{connector_id}` prevent cross-tenant/cross-env decryption
- [ ] T015 [P] [US2] Write failing tests in `hub/internal/pipeline/mcp_proxy_tenant_test.go` verifying per-`(tenant_id, env, connector_id)` endpoint lookup, isolated circuit breakers, isolated bulkheads, and SSRF transport enforcement

### Implementation for User Story 2

- [ ] T016 [P] [US2] Fix `AcquireScopedObjectLock` and update composite PK queries in `hub/internal/storage/postgres_tenant_queries.go` (passing structured `ScopedObjectLockInput` with all 5 `NOT NULL` columns)
- [ ] T017 [P] [US2] Upgrade `SecretResolver` / `EncryptedSecretResolver` and `Apply` in `hub/internal/auth/downstream.go` to key secrets and AAD by `(tenant_id, env, connector_id)` derived from `principal`
- [ ] T018 [P] [US2] Upgrade `hub/internal/pipeline/mcp_proxy.go` to index endpoints, failure counts, circuit breaker timestamps, and concurrency semaphores by `(tenant_id, env, connector_id)` and use `security.NewSafeHTTPClient`

**Checkpoint**: US2 全部多租户隔离与对象锁单测转绿。

---

## Phase 5: User Story 3 - DNS-Pinned SSRF 防护、禁自动重定向与跨连接器权限并集 (Priority: P1)

**Goal**: 全链路出站 HTTP 强制挂载 DNS-Pinned SSRF + 禁重定向，并为跨连接器合并能力自动强制 `Match=ALL` 权限并集鉴权。

**Independent Test**: 管道调用私网/IMDS/302 重定向下游 100% 被拒；跨连接器合并查询缺任一连接器权限即返回 `403` 且下游 0 请求。

### Tests for User Story 3 (Red First) ⚠️

- [ ] T019 [P] [US3] Write failing tests in `hub/internal/pipeline/permission_union_test.go` covering cross-connector permission union calculation (`Match=ALL`), missing permission on secondary connector → `403` before any outbound HTTP call, and SSRF/redirect blocking inside `pipeline.Executor`

### Implementation for User Story 3

- [ ] T020 [P] [US3] Implement cross-connector permission union aggregator and Fail-Closed `Match=ALL` authorizer in `hub/internal/pipeline/permission_union.go` (≤ 250 lines)
- [ ] T021 [US3] Wire `security.NewSafeHTTPClient` (defaulting all outbound clients unless explicitly overridden in safe unit-test transport) and `permission_union.go` into `hub/internal/pipeline/executor.go` and `hub/internal/pipeline/governance_middleware.go`

**Checkpoint**: US3 出站 SSRF 防护与跨连接器权限并集全部转绿。

---

## Phase 6: User Story 4 - 声明式 API 合并管道与纯沙箱数据映射引擎 (Priority: P1)

**Goal**: 交付 3 种 API 合并模式、`query_pipeline` 只读铁闸、入参编码映射、4 步纯 CEL 出参映射（`cost<=100000`）与 4 条 `managed_mcp` 自动升格静态校验。

**Independent Test**: 跑通三接口并行聚合（含 `PathEscape` + 4 步出参映射）、`for_each <= 50` 有界补全、混合 Query+Body 与 `uri_component` Query-POST 单写闭环；验证 `query_pipeline` 拒绝 mutation、4 条升格硬规则与缺失 `evidence_anchor` 全部被静态校验拦截。

### Tests for User Story 4 (Red First) ⚠️

- [ ] T022 [P] [US4] Write failing static validation tests in `hub/internal/pack/validate_escalation_test.go` covering: all 4 hard auto-escalation rules (`>=2` writes, multipart/binary stream, `>2`-hop/recursive/`for_each > 50`, custom signing), mandatory `evidence_anchor` on `enum/unit` transforms, and `query_pipeline` rejecting any mutation endpoint
- [ ] T023 [P] [US4] Write failing pipeline execution tests in `hub/internal/pipeline/merge_mapping_test.go` covering: 3-API Fan-out Join (`parallel` + `op: transform`), batch-first & bounded `for_each <= 50` with `requireQuery=true`/`readOnly=true`, multi-step write (`gate -> single save_endpoint -> readback_spec`), `path_params` `PathEscape`, `query_params` (`uri_component: true` & mixed query+body like `saveGoodsInfo` / `saveGoodsGroup`), `encoding(json|form|multipart|query)`, `success_expr` + `error_catalog`, 4-step output mapping (`unwrap -> output_pick -> rename -> bidirectional enum/unit map`), and CEL `cost <= 100000` sandbox limit enforcement

### Implementation for User Story 4

- [ ] T024 [P] [US4] Implement 4-rule auto-escalation validator, `evidence_anchor` validator, and `query_pipeline` `requireQuery=true` / `readOnly=true` static validator in `hub/internal/pack/validate_escalation.go` (≤ 350 lines) and invoke from `hub/internal/pack/loader.go`
- [ ] T025 [P] [US4] Implement request input mapper (`path_params` `url.PathEscape`, `query_params` with `uri_component`, `body_expr`, `encoding(json|form|multipart|query)`) in `hub/internal/pipeline/mapping_input.go` (≤ 300 lines)
- [ ] T026 [P] [US4] Implement response business check (`success_expr`, `error_catalog`) and 4-step pure CEL zero-IO output mapper (`unwrap -> output_pick whitelist -> rename -> bidirectional enum/unit map`, `cost <= 100000`) in `hub/internal/pipeline/mapping_output.go` (≤ 350 lines)
- [ ] T027 [P] [US4] Implement pure CEL `op: transform` step evaluator (zero IO, `cost <= 100000`) in `hub/internal/pipeline/transform_step.go` (≤ 180 lines)
- [ ] T028 [US4] Wire `mapping_input.go`, `mapping_output.go`, `transform_step.go`, and runtime `requireQuery=true` / `readOnly=true` enforcement on `query_pipeline` (`parallel` / `for_each`) into `hub/internal/pipeline/executor.go`

**Checkpoint**: US4 静态校验与运行时合并/映射单测全绿。

---

## Phase 7: Polish & Verification Gates

**Purpose**: 全量门禁核验（测试、PG 迁移、代码行数红线）

- [ ] T029 Run full Go test suite `go test -race ./...` in `hub/` and ensure 100% pass
- [ ] T030 Run Docker PostgreSQL idempotent schema verification (`postgres_schema.sql` executed twice) and smoke-test composite PK isolation & `AcquireScopedObjectLock` against `127.0.0.1:5433`
- [ ] T031 Run `bash scripts/check-file-size.sh --changed` and confirm 0 modularity/line-limit violations across all new and edited files

---

## Dependencies & Execution Order

- **Phase 1 → Phase 2**: Must finish `types_mapping.go`, `ssrf_transport.go`, and SQL migration before story implementation.
- **US1 / US2 / US3 / US4**: After Phase 2, US1 (CAP v1 auth/wiring), US2 (storage/downstream/mcp_proxy isolation), and US4 (`pack` + `pipeline` mapping modules) can proceed largely in parallel; T021 & T028 share `executor.go` wiring and execute sequentially once sub-modules are green.
- **Phase 7**: Runs after all 4 User Stories pass their independent checkpoints.
