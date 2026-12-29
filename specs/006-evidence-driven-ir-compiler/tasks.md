# Tasks: 证据驱动的企业 Agent 能力编译、真机验真与混合治理体系

**Input**: Design documents from `/specs/006-evidence-driven-ir-compiler/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/tauri-ipc.md](./contracts/tauri-ipc.md), [contracts/cap-v1-protocol.md](./contracts/cap-v1-protocol.md), [quickstart.md](./quickstart.md)

**Tests**: 本仓工程宪法（`.specify/memory/constitution.md` Principle III）强制执行 **TDD（Red → Green → Refactor）**；每个用户故事阶段必须先编写失败测试，再进行最小实现与重构。

**Organization**: 严格按用户故事优先级（US1 → US2 → US3 → US4 → US5）组织，每个阶段均可独立测试、独立提交；所有新增与修改的非测试源码文件严守行数红线（TS/TSX ≤ 400、Rust ≤ 500、Go ≤ 500）。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 归属用户故事（`[US1]`–`[US5]`）；Setup / Foundational / Polish 阶段不带 Story 标签

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: 建立新目录骨架、导出入口与模块化门禁基线

- [X] T001 Create `studio/src-tauri/src/live_verify/mod.rs` module scaffold and export `pub mod live_verify;` in `studio/src-tauri/src/lib.rs`
- [X] T002 [P] Create `studio/src/components/workbench/` directory and shared TypeScript IR contract types in `studio/src/types/workbench/ir.ts`
- [X] T003 [P] Verify baseline test suites pass before edits via `cargo test` in `studio/src-tauri`, `go test ./...` in `hub`, and `npm test` in `studio`

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: 落地 Studio 四层 IR SQLite/SSOT 底座与 Hub 全栈 `(tenant_id, env)` 硬隔离地基——**阻塞所有后续用户故事**

- [X] T004 Create SQLite idempotent IR schema (`business_objects`, `operations`, `capability_operations` with `NOT NULL` `object_id`, `runtime_receipts`, `dep_hypergraph` with indexes) in `studio/src-tauri/src/map_db/schema_ir.rs` per `data-model.md` §3 and invoke `init_ir_schema` from `studio/src-tauri/src/map_db/schema.rs`
- [X] T005 Implement canonical IR entity types and CRUD store (`BusinessObject.object_id`, `BusinessObject.system_id`, `BusinessObject.title`, `BusinessObject.primary_key`, `BusinessObject.state_field`, `BusinessObject.states`, `BusinessObject.default_readback_op`, `BusinessObject.links`, `BusinessObject.spec_hash`, `OperationIR.op_id`, `OperationIR.connector_id`, `OperationIR.method`, `OperationIR.norm_path`, `OperationIR.encoding`, `OperationIR.mutation`, `OperationIR.success_codes`, `OperationIR.request_schema`, `OperationIR.response_schema`, `OperationIR.contract_hash`, `OperationIR.evidence_tier`, `OperationIR.upstream_stale`, `OperationIR.source_refs`, `DepHypergraph.from_kind`, `DepHypergraph.from_id`, `DepHypergraph.to_kind`, `DepHypergraph.to_id`, `DepHypergraph.relation`, `DepHypergraph.bound_hash` per `data-model.md` §2.1, §2.2, §2.5) in `studio/src-tauri/src/map_db/ir_store.rs` and export in `studio/src-tauri/src/map_db/mod.rs`
- [X] T006 [P] Implement SSOT YAML serializer/loader for `objects/<object_id>.yaml`, `connectors/<connector_id>.yaml`, and `capabilities/<cap_id>.yaml` enforcing `CapabilityIR.id`, `CapabilityIR.object_id`, `CapabilityIR.domain`, `CapabilityIR.action_kind`, `CapabilityIR.execution_mode`, `CapabilityIR.operation_dependencies`, `CapabilityIR.gate_operations`, `CapabilityIR.input_schema`, `CapabilityIR.query_pipeline`, `CapabilityIR.delegate`, `CapabilityIR.readback_spec`, `CapabilityIR.guardrails`, `CapabilityIR.required_permissions`, `CapabilityIR.approval_review`, and `CapabilityIR.spec_hash` per `data-model.md` §1 & §2.3 in `studio/src-tauri/src/map_db/ir_yaml.rs`
- [X] T007 [P] Extend `auth.Principal` with required `TenantID` and `Env` claims (`tid`, `env ∈ {dev, staging, prod}`, rejecting missing or invalid claims with `401`) in `hub/internal/auth/oauth.go` + `hub/internal/auth/tenant_claims.go` (extracting `hub/internal/auth/jwks.go` to keep `oauth.go` ≤ 500 lines) per `contracts/cap-v1-protocol.md` §1.1
- [X] T008 [P] Add idempotent PostgreSQL `(tenant_id, env)` columns with `CHECK (env IN ('dev','staging','prod'))`, unique constraints, and CAP v1 columns citing exact constrained fields (`installed_packs.tenant_id`, `installed_packs.env`, `connectors.tenant_id`, `connectors.env`, `connectors.connector_kind`, `change_plans.tenant_id`, `change_plans.env`, `change_plans.snapshot_hash`, `change_plans.review_digest`, `change_plans.review_json`, `change_plans.revision_count`, `change_plans.bound_pack_digest`, `change_plans.bound_spec_hash`, `business_object_locks.tenant_id`, `business_object_locks.env`, `audit_records.tenant_id`, `audit_records.env`, `kill_switches.tenant_id`, `kill_switches.env`, `workspaces.tenant_id`, `workspaces.env`, and `ApprovalPlan.change_id`, `ApprovalPlan.status` per `data-model.md` §2.6 & §4) in `hub/internal/storage/postgres_schema.sql`
- [X] T009 [P] Create `(tenant_id, env)` scoped query helpers and Redis key prefix builder (`fde:{tenant_id}:{env}:<subspace>:<key>` per `data-model.md` §4) in `hub/internal/storage/tenant_scope.go`
- [X] T009b [P] Write foundational unit tests verifying Studio IR schema/store/YAML invariants (`BusinessObject.object_id` regex, `states ≤ 64`, `CapabilityIR` mutation requires `gate_operations` & `readback_spec`, `capability_operations.object_id` NOT NULL) in `studio/src-tauri/src/map_db/ir_store_tests.rs` and Hub `auth.Principal` (`tid`/`env` missing or invalid → `401`) & `tenant_scope` key builders in `hub/internal/auth/tenant_claims_test.go` and `hub/internal/storage/tenant_scope_test.go`

**Checkpoint**: Studio SQLite/SSOT IR 底座与 Hub `(tenant_id, env)` 隔离底座就绪且基础单测全绿，US1–US5 可按优先级独立推进。

---

## Phase 3: User Story 1 - 多源无泄露采集与对象中心能力综合 (Priority: P1) 🎯 MVP

**Goal**: 交付 HAR/cURL 白名单零泄露导入、统一只读代码取证接口、`O(1)` 单能力 Tool-Use AI 综合器与对象本体 CRUD，彻底替代旧 3 套全量源码推图。

**Independent Test**: 导入含 `Authorization`/`Cookie`/`x-c3-token`/真实手机号/金额的 HAR 1.2 样本并针对大型代码仓发起单能力综合，验证底账零敏感值残留、轮次 ≤ 8、上下文 ≤ 16k tokens、产出通过静态校验的可执行 `capabilities/<cap_id>.yaml` 且无冗余空壳地图节点。

### Tests for User Story 1 (Red First) ⚠️

- [X] T010 [P] [US1] Write failing unit tests for HAR 1.2 & multi-line cURL whitelist schema extraction (zero `Cookie`/`Authorization`/`x-c3-token`/PII scalar retention, static asset skip, oversized payload/body limit guard, `(method, norm_path)` merge) in `studio/src-tauri/src/ingestion/har_curl_tests.rs`
- [X] T011 [P] [US1] Write failing unit tests for `CodeEvidenceProvider` (external MCP read-only allowlist vs local `code_graph`/slice fallback with ≤ 120 lines cap) in `studio/src-tauri/src/code_graph/evidence_provider_tests.rs`
- [X] T012 [P] [US1] Write failing unit tests for `capability_assembler` (`≤ 8` turns / `≤ 16k` tokens `O(1)` budget, anti-hallucination FK validation against `operations.op_id`, atomic SSOT YAML write + `dep_hypergraph` persistence) in `studio/src-tauri/src/llm/capability_assembler_tests.rs`

### Implementation for User Story 1

- [X] T013 [P] [US1] Implement `HarCurlExtractor` with header allowlist (`Content-Type`, `Accept`), oversized body guard, and recursive scalar stripping into `OperationIR.request_schema`, `OperationIR.response_schema`, `OperationIR.contract_hash`, `OperationIR.evidence_tier` (`source_confirmed`), and `OperationIR.source_refs` per `data-model.md` §2.2 in `studio/src-tauri/src/ingestion/har_curl.rs` and export in `studio/src-tauri/src/ingestion/mod.rs`
- [X] T014 [P] [US1] Implement `CodeEvidenceProvider` trait (`search_symbols`, `get_call_chain`, `read_source_slice`, `get_module_changes`) with external read-only MCP adapter (via `studio/src-tauri/src/mcp_dev_client.rs`) and local `code_graph` fallback in `studio/src-tauri/src/code_graph/evidence_provider.rs` and export in `studio/src-tauri/src/code_graph/mod.rs`
- [X] T015 [US1] Extend `studio/src-tauri/src/llm/client.rs` to support OpenAI-compatible multi-turn `tools` calls while preserving mandatory cloud context scrubbing and offline policy locks
- [X] T016 [US1] Implement single-capability Tool-Use assembler (`≤ 8` turns, `≤ 16k` tokens, 4 read-only tools, draft validation via `fde-cli validate --draft`, delegating SSOT YAML persistence via T006 `ir_yaml.rs` for `CapabilityIR.id`, `CapabilityIR.object_id`, `CapabilityIR.operation_dependencies`, `CapabilityIR.spec_hash` and `dep_hypergraph` edges per `data-model.md` §2.3 & §2.5) in `studio/src-tauri/src/llm/capability_assembler.rs` and export in `studio/src-tauri/src/llm/mod.rs`
- [X] T017 [US1] Wire Tauri IPC commands `ir_import_traffic`, `ir_list_operations`, `ir_upsert_object`, `ir_list_objects`, and `ir_assemble_capability` per `contracts/tauri-ipc.md` §1–§3 in `studio/src-tauri/src/ingestion/ir_commands.rs` and register in `studio/src-tauri/src/lib.rs`
- [X] T018 [US1] Retire legacy full-map auto-generation and manual-light entry wiring (`map_plan_with_ai`, `map_apply_plan_preview`, `recognition_apply`, `map_rebuild`, `operation_set_light`) from command registration in `studio/src-tauri/src/lib.rs` and keep `router_scan.rs`/`call_sites.rs` strictly as L1 read-only `operations` discoverers

**Checkpoint**: US1 全套 Rust 单测转绿，单能力端到端采集与 SSOT 实心综合可独立运行与验收（MVP 达成）。

---

## Phase 4: User Story 2 - 受控测站真机验真与 7 道发布门禁 (Priority: P1)

**Goal**: 升级本地安全铁闸（强主机白名单 + 拒裸 IP + 禁跨域 302 + 真 HTTP Method 拦截），落地读断言与写 `stage→confirm→apply→独立权威回读全键匹配` 真机晋升 `RuntimeEvidence`，修复 `closure.rs` 断层并补齐 Gate 6 & Gate 7。

**Independent Test**: 使用裸 IP、非白名单域名、302 跨域写跳转、伪装 `query` 的 POST 均 100% 阻断；未回读或回读不变的写操作无法晋升且被 Gate 6 阻断；残留 `.vue`/`x-source` 的指南被 Gate 7 阻断；完整闭环实跑签发脱敏 `runtime_receipts` 后通过 7 门禁成功打包。

### Tests for User Story 2 (Red First) ⚠️

- [X] T019 [P] [US2] Write failing Rust tests for `guard_allowlist` (`allowed_test_hosts` strict allowlist, bare IP & metadata IP rejection, `prod` env rejection, real HTTP method mutation enforcement rejecting `kind: query` + `POST`) in `studio/src-tauri/src/guard_tests.rs`
- [X] T020 [P] [US2] Write failing Go tests for `fde-cli` `--allowed-test-hosts`, cross-origin 302/307 write redirect blocking, and real HTTP method enforcement in `hub/cmd/fde-cli/guard_test.go`
- [X] T021 [P] [US2] Write failing Rust tests for `live_verify` (read business-code assertion, write `stage→confirm→apply→readback` full-key match promotion, reject Mock/no-change promotion, zero PII in receipt) in `studio/src-tauri/src/live_verify/tests.rs`
- [X] T022 [P] [US2] Write failing Rust tests for lazy SSOT `closure.rs` and 7-gate `gates.rs` (Gate 6 blocks unvalidated or `upstream_stale=1` or hash-mismatched receipts; Gate 7 blocks `.vue`/`x-source`/`HAR`/`.jsonl`/symlink consumer purity leaks; 1,000-capability subset 7-gate benchmark `< 1.5s`) in `studio/src-tauri/src/subset_packager/gates_v2_tests.rs`

### Implementation for User Story 2

- [X] T023 [P] [US2] Extract and implement strict live-verify host allowlist, bare IP / metadata range rejection, `prod` env rejection, and real HTTP method (`!GET/HEAD/OPTIONS` ⇒ mutation) enforcement in new module `studio/src-tauri/src/guard_allowlist.rs` and delegate from `studio/src-tauri/src/guard.rs` (keeping `guard.rs` ≤ 500 lines)
- [X] T024 [P] [US2] Implement `--allowed-test-hosts`, cross-origin 302/307 write redirect blocker, real HTTP method guard, and scrubbed trace emitter in new module `hub/cmd/fde-cli/live_guard.go` (without bloating oversized `hub/cmd/fde-cli/main.go`, splitting `main.go` if touched so `check-file-size.sh` stays 0 violations)
- [X] T025 [US2] Implement `live_verify` runner enforcing `RuntimeEvidence.receipt_id`, `RuntimeEvidence.op_id`, `RuntimeEvidence.capability_id`, `RuntimeEvidence.env` (`dev|staging`), `RuntimeEvidence.bound_contract_hash`, `RuntimeEvidence.bound_spec_hash`, `RuntimeEvidence.trace_digest`, `RuntimeEvidence.readback_matched`, `RuntimeEvidence.matched_fields`, `RuntimeEvidence.scrubbed_summary_json`, and `RuntimeEvidence.validated_at` per `data-model.md` §2.4 in `studio/src-tauri/src/live_verify/runner.rs`
- [X] T026 [US2] Update `studio/src-tauri/src/map_db/lighting.rs` to add `CODE_RUNTIME_UNVALIDATED` and `CODE_UPSTREAM_STALE` checks and disable manual-click promotion in `studio/src-tauri/src/recognition/operation_light.rs`
- [X] T027 [US2] Fix `{cid}.{op}` mismatch in `studio/src-tauri/src/subset_packager/closure.rs` by lazily loading SSOT `capabilities/*.yaml`, `objects/*.yaml`, and `connectors/*.yaml` for the selected capability subset
- [X] T028 [US2] Add Gate 6 (`gate_6_runtime_evidence`: checks `OperationIR.evidence_tier == 'runtime_validated'`, `OperationIR.upstream_stale == 0`, and matching `RuntimeEvidence` hashes) and Gate 7 (`gate_7_consumer_purity`: scans packaged text/paths for source paths, `x-source`, `HAR`, `.jsonl`, symlinks) in `studio/src-tauri/src/subset_packager/gates_evidence.rs` and invoke from `studio/src-tauri/src/subset_packager/gates.rs`
- [X] T029 [US2] Wire Tauri IPC commands `ir_live_verify_capability` and `packager_preflight_seven_gates` per `contracts/tauri-ipc.md` §4–§5 in `studio/src-tauri/src/live_verify/commands.rs` and register in `studio/src-tauri/src/lib.rs`

**Checkpoint**: US1 + US2 全绿，完整打通“白名单采集 → 单能力综合 → 白名单真机回读晋升 → 7 门禁纯净打包”。

---

## Phase 5: User Story 3 - 上游代码变更精准增量失效 (Priority: P2)

**Goal**: 落地基于 `dep_hypergraph` 与内容寻址哈希的 Salsa 精准增量失效：注释/格式改动早停（零误报），契约实质变更仅精准失效受影响能力为 `stale` 并保留人工锁定字段。

**Independent Test**: 两个已达 `runtime_validated` 的能力 `C1` 与 `C2`；改 `C1` 注释触发增量检查后两者均维持 `runtime_validated`；改 `C1` 必填参数后仅 `C1` 降级 `stale` 且生成提案，`C2` 与人工锁字段完好。

### Tests for User Story 3 (Red First) ⚠️

- [X] T030 [P] [US3] Write failing Rust tests for Salsa Early Cutoff (comment-only AST hash unchanged → 0 invalidations), selective reverse-edge invalidation (`contract_hash` changed → target `OperationIR.evidence_tier = 'stale'`, `upstream_stale = 1`, `change_proposals` created, unrelated `C2` untouched, manual `locked_fields` preserved), and 10,000-op reverse lookup `< 15ms` benchmark in `studio/src-tauri/src/diff_engine/invalidation_tests.rs`

### Implementation for User Story 3

- [X] T031 [US3] Implement normalized AST signature hashing, Early Cutoff, and reverse `dep_hypergraph` traversal (`DepHypergraph.from_kind`, `DepHypergraph.from_id`, `DepHypergraph.to_kind`, `DepHypergraph.to_id`, `DepHypergraph.relation`, `DepHypergraph.bound_hash`, updating `OperationIR.contract_hash`, `OperationIR.evidence_tier`, `OperationIR.upstream_stale` per `data-model.md` §2.2, §2.5 & §3 reused `change_proposals`/`locked_fields`) in `studio/src-tauri/src/diff_engine/invalidation.rs` and export in `studio/src-tauri/src/diff_engine/mod.rs`
- [X] T032 [US3] Retire blind full-map fallback initialization in `studio/src-tauri/src/diff_engine/init.rs` and wire Tauri IPC command `ir_run_incremental_invalidation` per `contracts/tauri-ipc.md` §5 in `studio/src-tauri/src/diff_engine/commands.rs` and `studio/src-tauri/src/lib.rs`

**Checkpoint**: US3 独立测试通过，上游代码变更可实现毫秒级精准增量失效且零误报、零覆盖人工配置。

---

## Phase 6: User Story 4 - 多租户正交治理、混合双引擎与开放通用审批协议 (Priority: P2)

**Goal**: 在 Go Hub 中补齐全栈 `(tenant_id, env)` 硬隔离、正交治理拦截面 + 双引擎 `CapabilityInvoker`（声明式 + `MCPProxyExecutor`）、以及宿主无关的 CAP v1（`fde.cap.v1`）开放发现与审批闭环。

**Independent Test**: 同库同进程部署租户 A 与租户 B，验证跨租户访问返回 404、声明式与 `MCPProxyExecutor` 共享熔断/权限/DLP、CAP v1 `reviewDigest` 防篡改、`snapshot_hash` 防陈旧、`bound_pack_digest` 漂移失效、受控 `revision` 重跑 CEL、超时转 `manual_review` 锁对象及 `/reconcile` 只读恢复。

### Tests for User Story 4 (Red First) ⚠️

- [X] T033 [P] [US4] Write failing Go tests for `(tenant_id, env)` isolation across `auth.Principal`, `TenantPackRegistry`, `ApprovalStore`, `business_object_locks`, Redis key prefixes, and production Fail-Fast (no silent in-memory fallback) — covering cross-tenant IDOR → 404, missing/invalid `tid`/`env` → 401, `:approve` on `/mcp` → 403, `pe` increment → 401 — in `hub/internal/auth/tenant_isolation_test.go` and `hub/internal/mcp/registry_tenant_test.go`
- [X] T034 [P] [US4] Write failing Go tests for `CapabilityInvoker` + `governance_middleware` parity across `DeclarativeExecutor` and `MCPProxyExecutor` (Fail-Closed permissions, `prod` `runtime_validated` gate, kill-switch, post-DLP scrubbing, No-Token-Passthrough, `wasm_extension` → `501 EXECUTION_MODE_NOT_IMPLEMENTED`, and `MCPProxyExecutor` crash/timeout/malformed-response bulkhead isolation keeping `DeclarativeExecutor` healthy) in `hub/internal/pipeline/governance_invoker_test.go`
- [X] T035 [P] [US4] Write failing Go tests for CAP v1 (`annotations["x-fde"]`, `hub.change.get`, canonical `review.digest` mismatch → 409, `snapshot_hash` stale → 409, `bound_pack_digest`/`bound_spec_hash` capability stale → 409 `PLAN_CAPABILITY_STALE`, `approval_session` expired → 401, `jti` replay → 401 `TOKEN_REPLAYED`, cross-`change_id` token → 403, Stage 1→3 permission revocation / `pe` bump → 401/403, controlled `revision` CEL pass/fail → 422, non-idempotent timeout → `manual_review` lock + `/reconcile` read-only recovery) in `hub/internal/approval/cap_v1_digest_test.go` and `hub/internal/mcp/cap_v1_test.go`

### Implementation for User Story 4

- [X] T036 [P] [US4] Add `ConnectorKind` (`http_api|managed_mcp|wasm_extension`), `ExecutionMode` (`declarative|managed_mcp|wasm_extension`), `ObjectRef`, `ReadbackSpec`, and `ApprovalReviewSpec` per `data-model.md` §2.3 & §4 in new sibling file `hub/internal/pack/types_cap_v1.go` (obeying ≤ 500 line limit without bloating `hub/internal/pack/types.go`)
- [X] T037 [US4] Implement `(tenant_id, env)` scoped repository methods and registry isolation in new sibling files `hub/internal/storage/postgres_tenant_queries.go`, `hub/internal/approval/store_tenant.go`, and `hub/internal/mcp/registry_tenant.go` using `tenant_scope.go` per `data-model.md` §2.6 & §4 (`installed_packs.tenant_id`, `installed_packs.env`, `change_plans.tenant_id`, `change_plans.env`, `business_object_locks.tenant_id`, `business_object_locks.env`, zero new bloat in oversized `postgres_store.go`/`approval/store.go`/`mcp/server.go`)
- [X] T038 [US4] Implement `CapabilityInvoker` interface (with deterministic `501 EXECUTION_MODE_NOT_IMPLEMENTED` Fail-Fast for `wasm_extension`) in `hub/internal/pipeline/invoker.go` and non-bypassable `governance_middleware.go` (enforcing `TenantEnvCheck → PolicyEpoch/KillSwitch → EvidenceTierGate → FederatedPermissionCheck → PreCEL → Delegate → PostDLP/PayloadBudget → ImmutableAudit`) in `hub/internal/pipeline/governance_middleware.go` per `contracts/cap-v1-protocol.md` §4
- [X] T039 [P] [US4] Implement `MCPProxyExecutor` (Streamable HTTP / Sidecar managed code-MCP proxy with independent downstream auth, resilience breaker/bulkhead isolating failures from `DeclarativeExecutor`, and CAP v1 payload normalization) in `hub/internal/pipeline/mcp_proxy.go`
- [X] T040 [US4] Implement canonical `review.digest` computation, `snapshot_hash` staleness check, `bound_pack_digest`/`bound_spec_hash` capability drift invalidation (`409 PLAN_CAPABILITY_STALE`), `approval_session` `jti` replay & `change_id` binding & live permission re-check, controlled `revision` (bounds check + CEL re-evaluation + atomic re-stage), and read-only `/reconcile` recovery (`ApprovalPlan.change_id`, `ApprovalPlan.tenant_id`, `ApprovalPlan.env`, `ApprovalPlan.status`, `ApprovalPlan.snapshot_hash`, `ApprovalPlan.review_digest`, `ApprovalPlan.review_json`, `ApprovalPlan.revision_count`, `ApprovalPlan.bound_pack_digest`, `ApprovalPlan.bound_spec_hash` per `data-model.md` §2.6) in `hub/internal/approval/cap_v1_digest.go` per `contracts/cap-v1-protocol.md` §3
- [X] T041 [US4] Implement `annotations["x-fde"]` lazy discovery metadata and read-only `hub.change.get` MCP tool in `hub/internal/mcp/cap_v1.go` and wire CAP v1 HTTP confirm/reconcile routes (`/hub/api/v1/approvals/{change_id}/confirm` & `/reconcile`) via thin adapter in `hub/internal/approval/cap_v1_http.go` (zero new bloat in `app.go`/`control/api.go`/`mcp/server.go`)

**Checkpoint**: Go Hub 全部单测与 PG 集成测试转绿，任意遵循 `fde.cap.v1` 的宿主无需业务硬编码即可安全消费声明式与代码型能力。

---

## Phase 7: User Story 5 - 分层渐进交互与高维对象血缘画布 (Priority: P3)

**Goal**: 重构 Studio 前端信息架构为“对象本体树 + 万级接口底账 + 三层渐进工作台（策略/契约双向同步/逃生舱）+ 真机验真运行器 + 按需切换的高维血缘热力画布”，彻底删除旧 3 套推图入口、假试跑与无证据手点点亮。

**Independent Test**: 10,000 条底层操作在 `OperationCatalogPane` 流畅虚拟滚动且不进入画布；L1 策略积木 ↔ L2 YAML/CEL 双向无损同步；`LiveVerifyRunner` 驱动真实回执晋升；旧 3 套推图按钮与无证据点亮按钮完全消失。

### Tests for User Story 5 (Red First) ⚠️

- [X] T042 [P] [US5] Write failing Vitest + RTL tests asserting zero legacy 3-way map-generation buttons in `SourcesDrawer` and zero manual-light buttons without `runtime_receipts` in `studio/src/components/workbench/__tests__/WorkbenchIntegrity.test.tsx`
- [X] T043 [P] [US5] Write failing Vitest + RTL tests for L1 `StrategyTab` ↔ L2 `ContractTab` (YAML/CEL) lossless bidirectional sync (hand-written complex CEL folded as protected block on L1 without data loss) in `studio/src/components/workbench/__tests__/DualLayerSync.test.tsx`
- [X] T044 [P] [US5] Write failing Vitest + RTL tests for 10,000-operation virtualized `OperationCatalogPane` (filter latency `< 50ms`), `OntologyTree` isolation from `PixiMapCanvas`, and `LiveVerifyRunner` + `EvidenceUpgradeCard` receipt-driven promotion in `studio/src/components/workbench/__tests__/CatalogAndLiveVerify.test.tsx`

### Implementation for User Story 5

- [X] T045 [P] [US5] Add typed IPC bridge functions for `ir_import_traffic`, `ir_list_operations`, `ir_upsert_object`, `ir_list_objects`, `ir_assemble_capability`, `ir_live_verify_capability`, `ir_run_incremental_invalidation`, and `packager_preflight_seven_gates` in `studio/src/ipc/bridge/irClient.ts` and export from `studio/src/ipc/studioEngineBridge.ts`
- [X] T046 [P] [US5] Implement left navigation panes `studio/src/components/workbench/OntologyTree.tsx` and virtualized `studio/src/components/workbench/OperationCatalogPane.tsx` (each ≤ 300 lines)
- [X] T047 [P] [US5] Implement three-tier progressive editor components `StrategyTab.tsx`, `ContractTab.tsx` (with lossless YAML/CEL sync), `EscapeHatchTab.tsx`, `AiAssembleModal.tsx`, and container `CapabilityWorkbench.tsx` in `studio/src/components/workbench/` (each ≤ 300 lines)
- [X] T048 [P] [US5] Implement `LiveVerifyRunner.tsx`, `EvidenceUpgradeCard.tsx`, and `PreflightGatePanel.tsx` in `studio/src/components/workbench/` (replacing hardcoded `order.refund` simulator, each ≤ 300 lines)
- [X] T049 [US5] Clean up `studio/src/components/map/SourcesDrawer.tsx` (remove 3 legacy map-generation buttons and `ai_plan` tab, add HAR/cURL traffic import tab), delete deprecated panels (`studio/src/components/map/sources/AiMapGeneratorPanel.tsx`, `studio/src/components/map/sources/RecognitionPreviewPanel.tsx`, `studio/src/components/map/sources/RecognitionReportPanel.tsx`, `studio/src/components/map/UnmappedFactsTray.tsx`, `studio/src/components/simulator/MultiTierSimulator.tsx`), remove `runInlineSimulate` from `studio/src/components/map/FullscreenMapStage.tsx` and manual-light buttons from `studio/src/components/map/workbench/InspectorPanel.tsx` and `studio/src/components/map/inspector/FeatureOperationsSection.tsx`
- [X] T050 [US5] Extract object lineage & domain heatmap rendering into `studio/src/components/map/pixi/lineageHeatmap.ts` (keeping `PixiMapCanvas.tsx` ≤ 400 lines) and update `studio/src/components/map/workbench/WorkbenchMapLayout.tsx` so the default center stage renders `CapabilityWorkbench` + `LiveVerifyRunner`, and the top toggle switches to `PixiMapCanvas` rendering strictly registered `BusinessObject` lineage, local action handoffs, and `runtime_validated` domain heatmaps

**Checkpoint**: Studio 前端 Vitest 单测与 `npm run build` 全绿，多角色分层工作台闭环就绪。

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: 跨端门禁收口、真实数据库迁移校验、模块化行数硬检与端到端冒烟

- [X] T051 Verify idempotent PostgreSQL schema migration and live `(tenant_id, env)` SQL isolation test on Docker PostgreSQL (`127.0.0.1:5433`) using `hub/internal/storage/postgres_schema.sql` and run `cd hub && go test ./...`
- [X] T052 [P] Run full Rust compiler & gate suite `cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test` and verify all BDD scenarios for US1–US3 pass
- [X] T053 [P] Run full Studio frontend verification `cd studio && npm test && npm run build` with zero TypeScript errors
- [X] T054 Run modularity file-size gate `bash scripts/check-file-size.sh --changed` and split any file exceeding language limits (TS/TSX ≤ 400, Rust ≤ 500, Go ≤ 500)
- [X] T055 Execute end-to-end validation steps in `specs/006-evidence-driven-ir-compiler/quickstart.md` including HTTP smoke checks for CAP v1 `Prepare → hub.change.get → confirm → reconcile` and 401/403/404 security paths

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup)** → 无依赖，立即开始
- **Phase 2 (Foundational)** → 依赖 Phase 1；**阻塞所有用户故事（Phase 3–7）**
- **Phase 3 (US1, P1)** → 依赖 Phase 2（Studio SQLite/SSOT 部分 T004–T006）
- **Phase 4 (US2, P1)** → 依赖 Phase 2 + Phase 3 的 `OperationIR`/`CapabilityIR` 落盘能力
- **Phase 5 (US3, P2)** → 依赖 Phase 2 + Phase 3 的 `dep_hypergraph` 与 Phase 4 的 `runtime_receipts`
- **Phase 6 (US4, P2)** → 仅依赖 Phase 2（Hub 部分 T007–T009），**可与 Phase 3–5 并行推进**
- **Phase 7 (US5, P3)** → 依赖 Phase 3–5 的 Tauri IPC 命令契约（前端组件可基于契约 Mock 与 Rust 并行开发，联调收口于 Phase 7 末尾）
- **Phase 8 (Polish)** → 依赖所有目标用户故事完成

### Parallel Opportunities

```bash
# Phase 2 并行分组：Studio Rust 底座 vs Hub Go 底座零文件冲突
Group A (Studio): T004 → T005, T006 [P]
Group B (Hub):    T007 [P], T008 [P], T009 [P]

# Phase 3 (US1) Red 测试全部并行：
T010 [P] (har_curl_tests) + T011 [P] (evidence_provider_tests) + T012 [P] (capability_assembler_tests)

# Phase 6 (US4) Hub 与 Phase 3–5 Studio 跨语言完全并行：
Go Track:   T033–T041
Rust Track: T010–T032
```

### Implementation Strategy

1. **MVP Increment 1（Phase 1 + 2 + 3 + 4）**：先打通 Studio 后端的「白名单 HAR/cURL 发现 → 单能力 AI 综合 → 白名单真机回读验真 → 7 道门禁出包」，用真实接口验证核心编译引擎。
2. **Increment 2（Phase 5 + 6）**：并行补齐 Salsa 精准增量失效与 Go Hub 全栈 `(tenant_id, env)` 硬隔离、双引擎 `CapabilityInvoker` 与开放 CAP v1 协议。
3. **Increment 3（Phase 7 + 8）**：交付新版对象本体三层工作台前端、下线旧 3 套推图界面，并通过全仓测试、PG 迁移、HTTP 冒烟与 `check-file-size.sh` 硬门禁。
