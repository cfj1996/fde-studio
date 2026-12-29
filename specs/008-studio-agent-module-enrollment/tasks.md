# Tasks: Studio 冷底账索引、只读沙箱接入 Agent 与 Git SSOT 双轨工作台

**Input**: Design documents from `/specs/008-studio-agent-module-enrollment/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [docs/module-enrollment-agent-design.md](../../docs/module-enrollment-agent-design.md), [007-hub-security-multitenant-pipeline](../007-hub-security-multitenant-pipeline/spec.md)

**Tests**: 严格遵守工程宪法 Principle III（**TDD Red → Green → Refactor**），先写失败测试（Rust `cargo test` / 前端 `vitest` + `@testing-library/react`），再最小实现并重构；同时遵守 Principle VI（Rust ≤ 500、`mod.rs` ≤ 150、TS/TSX ≤ 400、React 组件 ≤ 300）。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 归属用户故事（`[US1]`–`[US4]`）

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: 建立 Rust 与前端新模块骨架并核验基线

- [ ] T001 Run baseline `cargo test` in `studio/src-tauri` and `npm test` in `studio/` to record clean starting state
- [ ] T002 [P] Create `studio/src-tauri/src/enrollment/mod.rs` (≤ 100 lines) and export module in `studio/src-tauri/src/lib.rs`
- [ ] T003 [P] Create frontend domain types (`ColdCatalogEntry`, `CatalogFacetFilter`, `OwnershipState`, `EnrollmentDraft`, `JsonPatchOp`, `LockedFieldConflict`, `EscalationReason`) in `studio/src/types/workbench/enrollment.ts` (≤ 220 lines)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: 落地 `.fde-local.json` 本机路径隔离与 `UNKNOWN` / `POST` 只读方法守卫（阻塞 US1–US4）

- [ ] T004 [P] Write failing unit tests for `.fde-local.json` read/write and automatic `.gitignore` protection (guaranteeing local repo paths never leak into Git SSOT) in `studio/src-tauri/src/workspace_store/local_config_tests.rs`
- [ ] T005 [P] Implement `.fde-local.json` manager and `.gitignore` guard in `studio/src-tauri/src/workspace_store/local_config.rs` (≤ 220 lines)
- [ ] T006 [P] Write failing unit tests for Fail-Closed `UNKNOWN` HTTP method blocking (never defaults to `GET`) and human-confirmed `POST` read-only guard (requires `read_only_confirmed_by` + `evidence_anchor`) in `studio/src-tauri/src/ingestion/extractor_tests.rs`
- [ ] T007 [P] Implement `method_guard.rs` (`UNKNOWN` Fail-Closed + human-confirmed `POST` read-only guard) in `studio/src-tauri/src/ingestion/method_guard.rs` (≤ 200 lines)

**Checkpoint**: 本机配置隔离与方法安全铁闸就绪。

---

## Phase 3: User Story 1 - Cold Catalog 多面冷底账索引与 Fail-Closed 方法发现 (Priority: P1) 🎯 MVP

**Goal**: 交付本地 SQLite FTS5 trigram 中文冷底账、多面筛选、白盒 URL 常量字典 + 多客户端提取器及全量 OpenAPI 投影，严禁将 500+ 节点倾倒到 2D 画布。

**Independent Test**: 导入 500+ 原始接口（含 `goodsManage.js` URL 字典、`server.js` 双客户端、全量 OpenAPI 与 `UNKNOWN`/`POST` 接口），验证中文 trigram 检索 `< 100ms`、分面过滤精准、2D 画布零未立项原始节点。

### Tests for User Story 1 (Red First) ⚠️

- [ ] T008 [P] [US1] Write failing unit tests in `studio/src-tauri/src/map_db/cold_catalog_tests.rs` verifying SQLite FTS5 trigram Chinese substring search, multi-facet filtering (`system_id`, `connector_id`, `source_kind`, `http_method`, `owner_module_id`, `evidence_tier`), and `< 100ms` query latency on 500+ entries
- [ ] T009 [P] [US1] Extend `studio/src-tauri/src/ingestion/extractor_tests.rs` with failing tests for JS URL constant dictionary resolution (`api/goodsManage.js`), dual client attribution (`microServer.goodsAPI` vs `mallServer`), mixed query+body (`saveGoodsInfo`), `encodeURIComponent` query POST (`saveGoodsGroup`), `multipart/form-data` (`uploadExcel`), and OpenAPI 3.x projection

### Implementation for User Story 1

- [ ] T010 [P] [US1] Implement SQLite FTS5 trigram Cold Catalog schema, upsert, and multi-facet query API in `studio/src-tauri/src/map_db/cold_catalog.rs` (≤ 380 lines) and register in `studio/src-tauri/src/map_db/schema.rs`
- [ ] T011 [P] [US1] Implement JS/TS URL constant dict + multi-client AST/regex extractor (attaching `method_guard.rs` so unresolved methods become `UNKNOWN`) in `studio/src-tauri/src/ingestion/js_client_extractor.rs` (≤ 420 lines)
- [ ] T012 [P] [US1] Implement full OpenAPI 3.x/Swagger Cold Catalog + `OperationIR` projector in `studio/src-tauri/src/ingestion/openapi_catalog.rs` (≤ 320 lines)
- [ ] T013 [US1] Ensure Cold Catalog ingestion writes strictly to SQLite Cold Catalog / `operations` and NEVER emits raw un-enrolled nodes into 2D map projections (`studio/src-tauri/src/ingestion/ir_commands.rs`)

**Checkpoint**: US1 全部 Rust 单测转绿，Cold Catalog 多面中文检索与精准白盒/OpenAPI 发现可独立验收。

---

## Phase 4: User Story 2 - 只读沙箱 Enrollment AI Agent 与流式 JSON Patch 草稿 (Priority: P1)

**Goal**: 交付 6 个 `≤ 2KB`/次的只读受限工具、PII 脱敏 + 随机 Nonce 围栏、两阶段流式 RFC 6902 JSON Patch（`Draft v1 → v2 → v3`）、三态归属、4 条 `managed_mcp` 自动升格检测与 🔒 人工字段锁拦截，且严禁直写 SSOT YAML。

**Independent Test**: 使用含 PII 与提示词注入攻击注释的测试夹具运行 Enrollment Agent，验证所有工具输出 `≤ 2KB`、零 PII 泄露、随机 Nonce 隔离、流式 `v1 → v2 → v3` Patch、锁定字段冲突转提案且磁盘 SSOT 文件字节级零变动。

### Tests for User Story 2 (Red First) ⚠️

- [ ] T014 [P] [US2] Write failing Rust tests in `studio/src-tauri/src/enrollment/tests.rs` covering:
  - all 6 read-only tools (`list_module_files`, `resolve_constant_bindings`, `trace_http_client`, `search_catalog_ops`, `get_operation_schema`, `read_source_slice`) hard-capped at `<= 2048 bytes` and rejecting path traversal
  - PII scrubbing + randomized 128-bit hex nonce `<UNTRUSTED_EVIDENCE_{nonce}>` isolation
  - 2-stage streaming JSON Patch (`Draft v1 → v2 → v3` + undo) emitting module split suggestions, 3-state ownership (`primary_owner`/`shared_ref`/`external_dep`), API merge + Data Mapping with mandatory `evidence_anchor` on enum/unit transforms, and 4-rule auto-escalation to `managed_mcp`
  - `🔒 locked_fields` JSON Pointer conflict interception (never overwriting locked fields)
  - hard invariant that running the agent NEVER writes or mutates any SSOT YAML file on disk (proposals staged only in `.fde/proposals/`)

### Implementation for User Story 2

- [ ] T015 [P] [US2] Implement PII scrubber + randomized-nonce `<UNTRUSTED_EVIDENCE_{nonce}>` prompt wrapper in `studio/src-tauri/src/enrollment/sandbox.rs` (≤ 200 lines)
- [ ] T016 [P] [US2] Implement the 6 strictly read-only bounded tools (`<= 2KB`/call, repo path jail) in `studio/src-tauri/src/enrollment/tools.rs` (≤ 420 lines)
- [ ] T017 [P] [US2] Implement 2-stage RFC 6902 JSON Patch Draft engine (`v1 → v2 → v3` + undo), 3-state ownership validator, 4-rule `managed_mcp` auto-escalation detector, cross-connector permission union derivation (`Match=ALL`), and `locked_fields` conflict interceptor in `studio/src-tauri/src/enrollment/draft_patch.rs` (≤ 380 lines)
- [ ] T018 [US2] Implement cancellable streaming Enrollment Agent orchestrator (staging proposals under `.fde/proposals/`, zero direct SSOT disk writes) in `studio/src-tauri/src/enrollment/runner.rs` (≤ 300 lines)

**Checkpoint**: US2 沙箱安全与两阶段流式草稿单测全绿。

---

## Phase 5: User Story 3 - Git SSOT 团队协作持久化与双轨工作台 UX (Priority: P1)

**Goal**: 交付 Git SSOT 原子落盘（`modules/`、`objects/`、`capabilities/`、`connectors/`、`receipts.lock.json`）、无本地源码仓评审发包以及双轨工作台 React UI。

**Independent Test**: 人工确认 Draft 后原子写入 Git SSOT 且零本机路径泄漏；在无本地源码仓的临时目录加载 Git SSOT 并通过 7 道门禁；前端 Vitest 验证轨道一冷底账检索、流式 Draft、🔒 字段锁冲突处理与 POST 只读确认弹窗全流程。

### Tests for User Story 3 (Red First) ⚠️

- [ ] T019 [P] [US3] Write failing Rust tests in `studio/src-tauri/src/map_db/ssot_git_tests.rs` verifying atomic commit of `modules/<id>.yaml`, `objects/*.yaml`, `capabilities/*.yaml`, `connectors/*.yaml`, and `receipts.lock.json`, verifying Gate 7 rejects any local absolute path leakage, and verifying full read/review/packaging in a source-repo-less checkout directory
- [ ] T020 [P] [US3] Write failing frontend Vitest + RTL tests in `studio/src/components/workbench/__tests__/EnrollmentWorkbench.test.tsx` covering: Cold Catalog Chinese search + facet filters (confirming 0 raw nodes pushed to 2D canvas), streaming Draft `v1 → v2 → v3` checklist with 3-state ownership & `managed_mcp` badges, 🔒 field lock conflict resolution, human `POST` read-only confirmation modal, and explicit commit button triggering Git SSOT write

### Implementation for User Story 3

- [ ] T021 [P] [US3] Implement Git SSOT atomic writer/loader (`modules/<id>.yaml`, `objects/*.yaml`, `capabilities/*.yaml`, `connectors/*.yaml`, `receipts.lock.json`) in `studio/src-tauri/src/map_db/ssot_git.rs` (≤ 380 lines) and update `studio/src-tauri/src/subset_packager/gates_evidence.rs` to verify `receipts.lock.json`, `evidence_anchor`, 4 escalation rules, and zero `.fde-local.json` / local path leakage
- [ ] T022 [P] [US3] Wire thin Tauri IPC commands (`catalog_search_units`, `enrollment_start_proposal`, `enrollment_patch_proposal`, `enrollment_cancel_job`, `enrollment_accept_proposal`, `enrollment_list_modules`, `staging_auth_get_profile`, `staging_auth_set_profile`, `ir_load_capability_yaml`, `ir_save_capability_yaml`, `hydrate_hot_index_from_git_ssot`) in `studio/src-tauri/src/enrollment/commands.rs` (≤ 250 lines) and register in `studio/src-tauri/src/lib.rs`
- [ ] T023 [P] [US3] Wire typed frontend IPC methods in `studio/src/ipc/bridge/irClient.ts` matching Rust camelCase DTOs 1:1 and export in `studio/src/ipc/studioEngineBridge.ts`
- [ ] T024 [P] [US3] Implement Dual-Track UI components (each ≤ 300 lines): `EnrollmentDrawer.tsx`, `ColdCatalogFacetNav.tsx`, `PipelineStrip.tsx`, `SemanticMappingTable.tsx`, `AgentCopilotRail.tsx` under `studio/src/components/enrollment/`, plus `StagingAuthCapsule.tsx` and `EnrolledRelationsView.tsx` under `studio/src/components/workbench/`
- [ ] T025 [US3] Integrate Dual-Track view switch (Track 1 Cold Catalog & Module Enrollment | Track 2 Capability Studio | On-demand Lineage Map) into `studio/src/components/workbench/StudioIrWorkbenchPane.tsx` (keeping ≤ 350 lines)

**Checkpoint**: US3 后端 SSOT + 前端双轨工作台单测与构建全绿。

---

## Phase 6: User Story 4 - 真实业务模块端到端验收闭环（`goods` 模块 + 完整 OpenAPI） (Priority: P1)

**Goal**: 以 `D:\User\kp_admin\src\pages\goods`（及可移植脱敏夹具）+ 全量 OpenAPI 跑通 M1–M4 完整端到端验收测试。

**Independent Test**: 单条 `cargo test --test goods_e2e_test` 完整验证双客户端归属、URL 常量字典、三接口聚合、跨连接器权限并集、混合 query+body、URI 编码 POST、`uploadExcel` 自动升格及无本地源码评审打包。

### Tests & Verification for User Story 4

- [ ] T026 [US4] Write end-to-end integration test in `studio/src-tauri/tests/goods_e2e_test.rs` executing against `D:\User\kp_admin\src\pages\goods` (with deterministic fixture fallback when local path is absent in CI) + OpenAPI doc, asserting:
  - `api/goodsManage.js` URL constant dict parsed cleanly into Cold Catalog
  - `server.js` dual clients (`microServer.goodsAPI` + `mallServer`) attributed to two distinct logical connectors
  - `getSjGoodsById` + `getGoodsLevelConf/{numIid}` + `getRetailLevelList` synthesized as 3-API `parallel` + `op: transform` merge with `getRetailLevelList` marked `shared_ref` and cross-connector `Match=ALL` permission union
  - `saveGoodsInfo` synthesized with mixed `query_params(sjid)` + JSON `body_expr` + `readback_spec`
  - `saveGoodsGroup` synthesized with `encoding: query` + `query_params.template.uri_component: true`
  - `uploadExcel` auto-escalated to `execution_mode: managed_mcp` (rule ESC-2)
  - committed Git SSOT directory reviewed & passed 7-gate packaging in an isolated directory with ZERO access to `D:\User\kp_admin`
- [ ] T027 [US4] Fix any extractor, patch, or packaging edge cases discovered during `goods_e2e_test` until 100% green

**Checkpoint**: M4 真实商品模块端到端验收套件全绿。

---

## Phase 7: Polish & Verification Gates

**Purpose**: 全量门禁核验（Rust 单测、前端测试与构建、文件行数红线）

- [ ] T028 Run `cargo test` (including `goods_e2e_test`) in `studio/src-tauri` and confirm 100% pass
- [ ] T029 Run `npm test && npm run build` in `studio/` and confirm 0 test failures and 0 TypeScript build errors
- [ ] T030 Run `bash scripts/check-file-size.sh --changed` and confirm 0 modularity/line-limit violations across all Rust & TypeScript/React files

---

## Dependencies & Execution Order

- **Phase 1 → Phase 2**: Must complete module scaffolds, `.fde-local.json` isolation, and `method_guard.rs` before User Stories.
- **US1 → US2 → US3 → US4**: US1 builds Cold Catalog & extractors consumed by US2's 6 read-only tools; US3 commits US2's Drafts to Git SSOT and renders Dual-Track UX; US4 validates the entire chain end-to-end on `goods`.
- Within each User Story, `[P]` test and module tasks can run concurrently before final wiring tasks.
