# Tasks: Single-Session Persistent Timeline, Multi-Actor Approval Closure & Employee Agent Security Hardening

**Input**: Design documents from `/specs/016-single-session-timeline-approval-hardening/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [docs/employee-agent-web-h5-review.md](../../docs/employee-agent-web-h5-review.md)

**Tests**: 严格遵守工程宪法 Principle III（**TDD Red → Green → Refactor**），每个用户故事先写失败测试（Go `go test` / 前端 `vitest` + `@testing-library/react`），再实现最小可通过代码与重构；严格遵守 Principle VI（Go ≤ 500、TS/TSX ≤ 400、React 组件 ≤ 300、单函数 ≤ 80）。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 归属用户故事（`[US1]`–`[US3]`）

---

## Phase 1: Setup & Database Foundations (Blocking Prerequisites)

**Purpose**: 落盘 `fde_hub` 与 `fde_studio` 幂等 DDL 迁移以及 `@fde/a2ui-kit` 共享协议类型

- [ ] T001 [P] Add idempotent `biz_approval_plans` DDL and tenant/approver/initiator indexes in `hub/internal/storage/postgres_schema.sql` (`@hub-core`)
- [ ] T002 [P] Add idempotent `timelines`, `timeline_messages` (append-only PK `(timeline_id, seq)`), and `im_bind_challenges` DDL in `agent-web/server/internal/store/postgres_schema.sql` (`@agent-server`)
- [ ] T003 [P] Create shared TypeScript protocol types (`EmployeeTimelineState`, `TimelineMessage`, `ApprovalPlanView`, `InboxSummary`) in `packages/a2ui-kit/src/types/protocol.ts` (`@a2ui-kit`)
- [ ] T004 Verify idempotent DDL applies cleanly twice (`-v ON_ERROR_STOP=1`) on live Docker PG16 (`fde_hub` & `fde_studio`)

**Checkpoint**: 双库幂等 Schema 与共享协议 DTO 就绪。

---

## Phase 2: User Story 3 - 用户端安全止血、角色边界收敛与多副本高可用 (Priority: P1) 🎯 Security Gate

**Goal**: 优先封堵全部 P0 安全与多副本高危缺陷，建立不可绕过的防线。

**Independent Test**: 5 项红队测试全绿——`bind_code` 重放/篡改/覆盖拒绝、全局静态令牌移除、`member` 调 `PUT /api/v1/channels` 返回 403、空 `TenantID` 与未知 SSE `run_id` 全部 Fail-Closed 401/403、并发双副本令牌刷新单飞且停用员工巡检自动 `paused_revoked`。

### Tests for User Story 3 (Red First) ⚠️

- [ ] T005 [P] [US3] Write failing tests in `agent-web/server/internal/httpapi/handlers_im_bind_test.go` covering 5-min single-use HMAC `bind_code` consumption, replay/tamper rejection (`400`/`403`), refusal to overwrite another user's binding (`403`/`409`), and absence of `?bind_im_user=` handling (`@agent-server`)
- [ ] T006 [P] [US3] Write failing RBAC & Fail-Closed tests in `agent-web/server/internal/httpapi/security_hardening_test.go` & `agent-web/server/internal/bizsession/hardening_test.go` covering: `PUT /api/v1/channels` returns `403` for `member` and enforces Principal `tenant_id`, empty `TenantID` returns `401`/`403`, SSE unknown `run_id` returns `403`/`404` (no fail-open), no global `StaticTokenExchanger` on authenticated employee flows, `<untrusted_pack_data>` wrapping, and live `policy_epoch` automation revocation (`paused_revoked`) (`@agent-server`)
- [ ] T007 [P] [US3] Write failing distributed single-flight refresh lock tests in `hub/internal/bizruntime/oauth_service_test.go` and `agent-web/server/internal/httpapi/session_store_pg_test.go` verifying concurrent dual-replica refreshes invoke upstream refresh exactly once (`@hub-core`, `@agent-server`)
- [ ] T008 [P] [US3] Write failing tests in `hub/internal/bizruntime/runtime_service_test.go` verifying `RunPackFlow` enforces `CommitGate` on every write flow and live upstream `permission_keys` check (`403` when unauthorized) (`@hub-core`)

### Implementation for User Story 3

- [ ] T009 [P] [US3] Implement `im_bind_store.go` + 5-min single-use HMAC `bind_code` generation/verification in `agent-web/server/internal/channels/biz_bridge.go` and `agent-web/server/internal/httpapi/handlers_im_bind.go` (`@agent-server`)
- [ ] T010 [P] [US3] Remove global `StaticTokenExchanger` for employee flows in `agent-web/server/cmd/agent-web/main.go`, enforce `tenant_admin`/`operator` RBAC + Principal `tenant_id` in `handlers_ops.go`, enforce Fail-Closed SSE owner check in `handlers_chat.go`, and enforce non-empty `TenantID` + `<untrusted_pack_data>` isolation in `bizsession/orchestrator.go` (`@agent-server`)
- [ ] T011 [P] [US3] Upgrade OAuth/session refresh locks to distributed single-flight locks (PG Advisory / Redis with test fallback) in `hub/internal/bizruntime/oauth_service.go` and `agent-web/server/internal/httpapi/session_store_pg.go`; add live `policy_epoch` check (`paused_revoked`), TTL eviction in `brain/stream_hub.go` & `httpapi/server.go`, and leader heartbeat renewal in `channels/manager.go` (`@hub-core`, `@agent-server`)
- [ ] T012 [P] [US3] Wire mandatory `CommitGate` and live upstream `permission_keys` authorization into `RunPackFlow` in `hub/internal/bizruntime/runtime_service.go` (`@hub-core`)

**Checkpoint**: 全部安全红队门禁与多副本锁测试 100% 转绿。

---

## Phase 3: User Story 1 - 无状态持久化单会话时间线 (Priority: P1) 🎯 MVP

**Goal**: 彻底替代单行 `snapshot JSONB` 覆写，实现 `(tenant_id, user_id)` 唯一持久化单时间线、Keyset 分页、话题分割线与无锁远程 I/O，刷新/切页/跨端不丢草稿。

**Independent Test**: 写入 5,000 条消息后追加写恒定 O(1) 且 `before_seq` 游标分页准确；`topic-reset` 插入 `topic_boundary` 且拦截未处理活跃草稿；Web 端刷新、切换导航、完成 OAuth 回调后原样恢复单时间线与草稿。

### Tests for User Story 1 (Red First) ⚠️

- [ ] T013 [P] [US1] Write failing Go tests in `agent-web/server/internal/store/timeline_store_test.go` and `agent-web/server/internal/bizsession/timeline_service_test.go` covering: unique `(tenant_id, user_id)` auto-creation, append-only writes with Keyset `before_seq`/`after_seq` pagination (zero full-history rewrite), `topic-reset` 409 guard when active draft exists unless `park_draft`/`discard_draft`, CAS `version` conflict protection, and remote Hub/LLM I/O executing outside `rec.mu.Lock()` (`@agent-server`)
- [ ] T014 [P] [US1] Write failing frontend Vitest tests in `packages/a2ui-kit/src/sdk/timelineClient.test.ts` and `agent-web/web/src/views/BizAgentView.test.tsx` covering persistent timeline restore across reload/tab switch, local unsent composer persistence, and `开启新话题` divider flow (`@a2ui-kit`, `@employee-ui`)

### Implementation for User Story 1

- [ ] T015 [P] [US1] Implement append-only `timeline_store.go`, `timeline_service.go`, and `handlers_timeline.go` exposing `GET /api/v2/agent/timeline` and `POST /api/v2/agent/timeline/topic-reset`, and refactor `bizsession/orchestrator.go` to release `rec.mu.Lock()` before remote LLM/Hub I/O (`@agent-server`)
- [ ] T016 [P] [US1] Implement lightweight `timelineClient.ts` in `packages/a2ui-kit/src/sdk/timelineClient.ts` and export from `packages/a2ui-kit/src/index.ts` (`@a2ui-kit`)
- [ ] T017 [US1] Refactor `agent-web/web/src/views/BizAgentView.tsx` and `agent-web/web/src/components/AgentViewRouter.tsx` to load unique persistent timeline (removing multi-session sidebar, `IMChannelsView`, raw Cron authoring, and `live/demo` badges), preserve state across refresh/nav/OAuth callback, and support `开启新话题` divider (`@employee-ui`)

**Checkpoint**: 单会话持久化时间线在后端与 Web 端完整闭环且单测全绿。

---

## Phase 4: User Story 2 - 独立跨人两阶段审批与待办收件箱闭环 (Priority: P1)

**Goal**: 在 Hub 落地轻量 CAP v1.5 跨人审批引擎，在 Agent Server 落地隔离代理与回执回写，在 `@fde/a2ui-kit` 下沉统一审批与回执卡片，在 Web 顶栏抽屉与 H5 `/h5/approvals/:approvalId` 交付无会话泄露的独立审批闭环。

**Independent Test**: 员工 A 提交高风险写草稿 → 无法自批且转发 `session_id` 返回 403 → 主管 B 在 Web Inbox 抽屉或 H5 `/h5/approvals/:id` 仅见脱敏 Diff（无关用户 403）→ 批准后用 A 委派 OAuth 执行单写+回读（401 转 `oauth_pending`、超时转 `manual_review`+`/reconcile`）→ 终态回执同步回写 A 单时间线。

### Tests for User Story 2 (Red First) ⚠️

- [ ] T018 [P] [US2] Write failing Go tests in `hub/internal/bizruntime/approval_test.go` covering: high-risk staging without giving approval token to initiator, ACL isolation (`403`/`404` for unrelated user, zero session history leak), `approver != initiator`, single-use `jti` anti-replay, `plan_digest`/`pack_digest`/live `policy_epoch` checks, delegated initiator OAuth execution + `commit_readback.go` readback, mid-approval 401 → `oauth_pending` + `resume-after-oauth`, uncertain timeout → `manual_review` (no auto-retry) + `reconcile`, `reject(reason)`, `revise(editable_fields)`, and `withdraw` (`@hub-core`)
- [ ] T019 [P] [US2] Write failing Go proxy tests in `agent-web/server/internal/bizsession/approval_proxy_test.go` verifying private `session_id` cross-user `403`, `/api/v2/agent/approvals*` proxying to Hub CAP v1.5, and automatic receipt card append back to initiator's single timeline (`@agent-server`)
- [ ] T020 [P] [US2] Write failing frontend tests in `packages/a2ui-kit/src/protocol/protocolCards.test.tsx`, `agent-web/web/src/components/biz/InboxDrawer.test.tsx`, and `ui/src/hosted/HostedA2UIPage.test.tsx` covering `ConfirmDiffCard` (`confirm`/`approve`/`reject`/`revise`), `ExecutionReceiptCard` (`audit_id` + `reconcile`), Web sticky Inbox capsule/drawer, H5 `/h5/approvals/:id`, `/h5/bind?bind_code=...`, and zero manual `pack_id` input (`@a2ui-kit`, `@employee-ui`)

### Implementation for User Story 2

- [ ] T021 [P] [US2] Implement `approval_models.go`, `approval_store.go`, `approval_service.go`, and `approval_handler.go` under `hub/internal/bizruntime/` exposing all `/api/v2/bizruntime/approvals*` endpoints (`@hub-core`)
- [ ] T022 [P] [US2] Implement `approval_proxy.go` and `handlers_approvals.go` under `agent-web/server/internal/` proxying `/api/v2/agent/approvals*` and appending terminal receipts into initiator's timeline (`@agent-server`)
- [ ] T023 [P] [US2] Implement `ConfirmDiffCard.tsx`, `ExecutionReceiptCard.tsx`, and `approvalClient.ts` in `packages/a2ui-kit/src/` and export from `index.ts` (`@a2ui-kit`)
- [ ] T024 [US2] Wire Web sticky Inbox capsule + `InboxDrawer.tsx` in `agent-web/web/src/` and H5 `/h5/approvals/:approvalId`, `/h5/draft/:draftId`, `/h5/bind?bind_code=...` + mobile home (removing manual `pack_id` & duplicated confirm/session code) in `ui/src/hosted/` (`@employee-ui`)

**Checkpoint**: 跨人两阶段审批闭环在 Hub、Agent Server、`@fde/a2ui-kit`、Web 与 H5 全栈打通。

---

## Phase 5: Verification & Modularity Gates

**Purpose**: 全仓库跨端测试、双库 PG16 迁移、包体与行数门禁验收

- [ ] T025 Run `go test -count=1 ./...` in `hub/` and `agent-web/server/` (100% pass)
- [ ] T026 Run `npm test && npm run build` in `packages/a2ui-kit/`, `agent-web/web/`, and `ui/`, confirming 0 TS errors and `ui/dist` total JS+CSS gzip `< 150KB`
- [ ] T027 Verify idempotent PG16 migration (`-v ON_ERROR_STOP=1` twice) on `fde_hub` and `fde_studio`
- [ ] T028 Run `bash scripts/check-file-size.sh` across `hub`, `agent-web/server`, `packages/a2ui-kit`, `agent-web/web`, and `ui` (0 violations)

---

## Dependencies & Execution Order

- **Phase 1 → Phase 2/3/4**: DDL 与共享协议类型完成后，`@hub-core`、`@agent-server`、`@a2ui-kit` 可高度并行推进；`@employee-ui` 在 `@a2ui-kit` 导出接口稳定后并行合入 Web 与 H5。
- **Phase 5**: 所有 User Story 独立 Checkpoint 通过后统一由 `@verifier` 复核 7 项门禁。
