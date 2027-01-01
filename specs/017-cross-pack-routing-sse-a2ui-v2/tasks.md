# Tasks: Cross-Pack Dynamic Routing, Distributed SSE Streaming & Minimalist Single-Session Web/H5 with A2UI Kit v2

**Input**: Design documents from `/specs/017-cross-pack-routing-sse-a2ui-v2/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [Spec 016](../016-single-session-timeline-approval-hardening/plan.md), [docs/employee-agent-web-h5-review.md](../../docs/employee-agent-web-h5-review.md)

**Tests**: 严格遵守工程宪法 Principle III（**TDD Red → Green → Refactor**），每个用户故事先写失败测试（Go `go test` / 前端 `vitest` + `@testing-library/react`），再实现最小可通过代码与重构；严格遵守 Principle VI（Go ≤ 500、TS/TSX ≤ 400、React 组件 ≤ 300、单函数 ≤ 80）与 `ui/dist < 150KB gzip` 体积门禁。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 归属用户故事（`[US1]`–`[US3]`）

---

## Phase 1: User Story 1 - 免选能力包的两级跨包动态路由 (Priority: P1) 🎯 MVP

**Goal**: 消除 Hub Pack 目录 N+1 查询，在 Agent Server 落地 Stage 0/1/2 两级跨包路由器、单活草稿保护、消歧卡片与延迟单包 OAuth 提示。

**Independent Test**: 30–50 个模拟能力包下自然语言连续跨包指令无需手选 `pack_id`，Stage 1+2 Prompt 始终 `< 1,500 tokens`，歧义指令弹出消歧卡，跨包写冲突提示挂起旧草稿，仅命中未授权包时提示单包 OAuth。

### Tests for User Story 1 (Red First) ⚠️

- [ ] T001 [P] [US1] Write failing Go tests in `hub/internal/bizruntime/runtime_packs_test.go` verifying `GET /api/v2/bizruntime/packs` batches versions/OAuth statuses in O(1) DB queries and caps `top_ops <= 8` per pack (`@hub-core`)
- [ ] T002 [P] [US1] Write failing Go tests in `agent-web/server/internal/bizsession/pack_router_test.go` covering: Stage 0 active-draft/disambiguate/text-confirm-refusal shortcut, Stage 1 cached Top-8 pack summaries (`< 800 tokens`) across 30–50 packs, Stage 2 Top-K `<= 8` authorized operations (`total < 1,500 tokens`), single-active-draft conflict guard across packs, disambiguation choice card, `/` explicit skill override, and deferred per-pack OAuth prompt (`@agent-server`)

### Implementation for User Story 1

- [ ] T003 [P] [US1] Upgrade `GET /api/v2/bizruntime/packs` in `hub/internal/bizruntime/runtime_packs.go` to batch-query versions/OAuth bindings and emit compact `title`, `domain_tags`, and `top_ops` (`<= 8`) summaries (`@hub-core`)
- [ ] T004 [US1] Implement `pack_catalog_cache.go` (60s per-tenant/user cache) and `pack_router.go` (Stage 0/1/2 router + single-active-draft protection + deferred OAuth) under `agent-web/server/internal/bizsession/` (`@agent-server`)

**Checkpoint**: 50 包两级动态路由与 Hub 批量目录单测 100% 转绿。

---

## Phase 2: User Story 2 - 分布式 SSE 流式响应、进度透明与中止重连 (Priority: P1)

**Goal**: 交付异步 Run + 分布式 SSE 流式接口（200ms `thinking` 聚合不上 PG、`Last-Event-ID` 断点续传、15s 心跳、只读可取消与最终写阶段禁取消），并在 Web 端打通实时步骤条与停止按钮。

**Independent Test**: 发消息立即返回 `202 { run_id }`，SSE 实时渲染 `thinking`/`tool_progress`/`a2ui_patch`/`final`；点击「停止」中止只读查询但拒绝取消最终写提交；携 `Last-Event-ID` 跨副本重连 0 丢帧；未知 `run_id` 订阅严格返回 `403`/`404`。

### Tests for User Story 2 (Red First) ⚠️

- [ ] T005 [P] [US2] Write failing Go tests in `agent-web/server/internal/brain/run_stream_test.go` and `agent-web/server/internal/httpapi/handlers_runs_test.go` covering: `POST /timeline/runs` `Idempotency-Key` deduplication (`202`), SSE `Last-Event-ID` frame replay, 200ms `thinking` aggregation off PostgreSQL, 15s heartbeat, owner Fail-Closed `403`/`404`, read-run cancel (`200`), and final-write cancel refusal (`409`) (`@agent-server`)
- [ ] T006 [P] [US2] Write failing frontend Vitest tests in `packages/a2ui-kit/src/sdk/timelineClient.test.ts` and `agent-web/web/src/components/chat/StreamProgressBar.test.tsx` covering SSE `Last-Event-ID` reconnect parsing, AbortSignal cancel, live `tool_progress` bar, and Markdown/timestamp rendering (`@a2ui-kit`, `@employee-ui`)

### Implementation for User Story 2

- [ ] T007 [P] [US2] Implement `run_stream.go` (Redis/ring-buffer hot window, 200ms `thinking` aggregation, `Last-Event-ID` resume, cross-replica cancel broadcast) in `agent-web/server/internal/brain/run_stream.go` (`@agent-server`)
- [ ] T008 [US2] Implement `run_executor.go` and `handlers_runs.go` exposing `POST /api/v2/agent/timeline/runs`, `GET /api/v2/agent/timeline/runs/{runId}/stream`, and `POST /api/v2/agent/timeline/runs/{runId}/cancel` (`@agent-server`)
- [ ] T009 [P] [US2] Extend `packages/a2ui-kit/src/sdk/timelineClient.ts` with `startRun`, `subscribeRunStream(runId, lastEventId, handlers, signal)`, and `cancelRun` (`@a2ui-kit`)
- [ ] T010 [US2] Implement `StreamProgressBar.tsx` and wire SSE streaming, stop button, Markdown + timestamps, and auto-scroll into `agent-web/web/src/views/BizAgentView.tsx` (`@employee-ui`)

**Checkpoint**: 分布式 SSE 流式运行、重连与取消在前后端全链路通过测试。

---

## Phase 3: User Story 3 - `@fde/a2ui-kit` v2 协议组件统一、多模态预填与 H5 轻量追问 (Priority: P2)

**Goal**: 交付 `DataTableBlock` v2（服务端分页/排序/筛选 + CSV 导出 + 数据源时间戳）、`MobileBottomSheet`、`AttachmentPrefillTrigger`（`asset_id` 禁 base64 + `PrefillReviewBadge`）、Web 多行输入/语音确认/`/` 技能面板/个人提醒订阅，以及 H5 审批页可折叠轻量只读追问条与移动表单抽屉。

**Independent Test**: Web 宽表分页/CSV 导出/时间戳通过测试；附件预填仅传 `asset_id` 并高亮待核对字段；语音转写回填输入框不直接发送；H5 审批页展开底部只读追问不破坏审批状态；`ui/dist` 总 JS+CSS gzip `< 150KB`。

### Tests for User Story 3 (Red First) ⚠️

- [ ] T011 [P] [US3] Write failing component tests in `packages/a2ui-kit/src/view/DataTableBlock.v2.test.tsx`, `packages/a2ui-kit/src/mobile/MobileBottomSheet.test.tsx`, and `packages/a2ui-kit/src/form/AttachmentPrefillTrigger.test.tsx` covering `onQueryChange` pagination/sort/filter, UTF-8 BOM Chinese CSV export, data source & timestamp footer, safe-area sticky footer, object-storage `asset_id` upload (rejecting base64 in chat), and `PrefillReviewBadge` (`@a2ui-kit`)
- [ ] T012 [P] [US3] Write failing UI tests in `agent-web/web/src/components/chat/ComposerBar.test.tsx`, `agent-web/web/src/views/AutomationsView.test.tsx`, and `ui/src/hosted/H5FollowupBar.test.tsx` covering multi-line Enter/Shift+Enter, `/` skill palette, voice ASR prefill into composer, personal alert subscription toggles (zero raw Cron authoring), H5 collapsible read-only follow-up preserving approval card state, and `/h5/draft/:draftId` inside `MobileBottomSheet` (`@employee-ui`)

### Implementation for User Story 3

- [ ] T013 [P] [US3] Upgrade `DataTableBlock.tsx` (+ `csvExport.ts`), implement `MobileBottomSheet.tsx` and `AttachmentPrefillTrigger.tsx` (`PrefillReviewBadge`), and export all from `packages/a2ui-kit/src/index.ts` (`@a2ui-kit`)
- [ ] T014 [P] [US3] Implement `ComposerBar.tsx`, `ArtifactDrawer.tsx`, and refactor `AutomationsView.tsx` (personal subscription toggles only) in `agent-web/web/src/` (`@employee-ui`)
- [ ] T015 [P] [US3] Implement `H5FollowupBar.tsx` (collapsible read-only follow-up/voice bar on `/h5/approvals/:approvalId`) and `HostedDraftView.tsx` (`MobileBottomSheet` + photo prefill on `/h5/draft/:draftId`) in `ui/src/hosted/` (`@employee-ui`)

**Checkpoint**: `@fde/a2ui-kit` v2、Web 极简工作台与 H5 轻量微应用测试全绿。

---

## Phase 4: Verification, Bundle Budget & Modularity Gates

**Purpose**: 全栈回归、H5 包体预算与文件行数门禁验收

- [ ] T016 Run `go test -count=1 ./...` in `hub/` and `agent-web/server/` (100% pass)
- [ ] T017 Run `npm test && npm run build` in `packages/a2ui-kit/`, `agent-web/web/`, and `ui/` (100% pass, 0 TS errors)
- [ ] T018 Measure `ui/dist` total JS+CSS gzip size and verify `< 150KB`
- [ ] T019 Run `bash scripts/check-file-size.sh` across `hub`, `agent-web/server`, `packages/a2ui-kit`, `agent-web/web`, and `ui` (0 violations)

---

## Dependencies & Execution Order

- **Prerequisite**: Spec 016 (`timelines`, `timeline_messages`, `biz_approval_plans`, security hardening) provides the foundation for Spec 017's router, SSE runs, and H5 approval follow-up.
- **US1 / US2 / US3**: `@hub-core` (T001/T003), `@agent-server` (T002/T004/T005/T007/T008), and `@a2ui-kit` (T006/T009/T011/T013) proceed in parallel; `@employee-ui` integrates once `@a2ui-kit` exports stabilize.
- **Phase 4**: All 4 verification gates pass before final handoff to `@verifier`.
