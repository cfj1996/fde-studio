# Tasks: 声明式编排与极简纯表达式引擎（FlowLang v1）

**Input**: Design documents from `specs/010-flowlang-declarative-engine/`
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/grammar-ebnf.md](./contracts/grammar-ebnf.md), [contracts/go-api-and-spi.md](./contracts/go-api-and-spi.md), [quickstart.md](./quickstart.md)

**Tests**: 遵循仓库 `AGENTS.md` 与宪法 Principle III（BDD 契约先行 + TDD 红绿重构），每个用户故事阶段先编写失败测试，再实现最小通过代码，最后重构并验证 `-race` 与 `check-file-size.sh`。

**Organization**: 任务按用户故事（US1–US5）与先置基础层分阶段组织，保证每个故事可独立开发、独立测试并按小步提交；所有非测试 `.go` 文件严格控制在 ≤ 400 行（硬红线 ≤ 500 行），单函数 ≤ 80 行。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成前置依赖）
- **[Story]**: 仅用户故事阶段标注（`[US1]` – `[US5]`），Setup / Foundational / Polish 阶段不加故事标签

---

## Phase 1: Setup（独立多生态目录与零依赖 Go 模块脚手架）

**Purpose**: 建立可随时一键拆出独立仓库的顶层 `flowlang/` 结构（`spec/` + `go/` + `rust/` + `node/` 占位），初始化零第三方依赖的 `flowlang/go/go.mod`。

- [X] T001 Create standalone multi-ecosystem directory skeleton (`flowlang/spec/conformance/{syntax,types,security,runtime}`, `flowlang/go`, `flowlang/rust`, `flowlang/node`) and root documentation in `flowlang/README.md`
- [X] T002 Initialize zero-dependency Go 1.25 module (`module github.com/cfj1996/flowlang`, zero `require`) in `flowlang/go/go.mod`
- [X] T003 [P] Add placeholder contract entrypoints for future multi-language runtimes in `flowlang/rust/README.md` and `flowlang/node/README.md`

---

## Phase 2: Foundational（跨故事共享的底层基元：词法、AST、精确十进制、值、类型、策略与 SPI）

**Purpose**: 构建所有用户故事共同依赖的语言与运行时基础原语。本阶段完成前不开始任何用户故事逻辑。

**⚠️ CRITICAL**: 所有任务严格遵守零第三方依赖、零 `os.ReadFile` 与零 `fde-studio` 业务耦合。

- [X] T004 [P] Implement token types, reserved keyword table, and cross-language `Span` (`data-model.md`: `Span.File`, `Span.ByteOffset`, `Span.EndByteOffset`, `Span.Line`, `Span.Col`, `Span.EndLine`, `Span.EndCol`, `Span.UTF16Col`, `Span.EndUTF16Col`) in `flowlang/go/token.go`
- [X] T005 [P] Implement structured diagnostics and standardized error codes (`data-model.md`: `Diagnostic.Code`, `Diagnostic.Severity`, `Diagnostic.Message`, `Diagnostic.Help`, `Diagnostic.Span`) in `flowlang/go/diagnostic.go`
- [X] T006 [P] Implement stdlib `math/big.Int` exact `Decimal` (`data-model.md`: `Decimal.coeff`, `Decimal.scale`) with `Add`/`Sub`/`Mul`/`Div(scale, rounding)`/`Round`/`Cmp` and divide-by-zero protection in `flowlang/go/decimal.go`
- [X] T007 [P] Implement runtime `Value` (`data-model.md`: `Value.Kind`), JSON `UseNumber()` lossless decode, cross-language wire serialization (`Decimal` as string), and allocation size estimation in `flowlang/go/value.go`
- [X] T008 [P] Implement static type system (`data-model.md`: `Type.Kind`, `Type.Nullable`, `Type.Elem`, `Type.Fields`, `Type.Sensitivity`, `Type.Opaque`, `FieldSpec.Type`, `FieldSpec.Optional`, `FieldSpec.Default`, `FieldSpec.Sensitivity`, `FieldSpec.Opaque`, `FieldSpec.Doc`, `FieldSpec.Annotations`, `PaginatedMetaType.items`, `PaginatedMetaType.total`, `PaginatedMetaType.pages`, `PaginatedMetaType.truncated`) and TS-style structural subtyping in `flowlang/go/types.go`
- [X] T009 [P] Implement configurable `CheckPolicy`, `RuntimeLimits`, and `RuntimeConfig` (nil pointer applies safe non-zero defaults; non-nil `Validate()` strictly rejects `<= 0` bounds) in `flowlang/go/policy.go`
- [X] T010 Implement unified `.api` / `.flow` / `Expr` AST definitions (`data-model.md`: `AnnotationSpec.Name`, `AnnotationSpec.Args`, `AnnotationSpec.Span`, `FlowFile.Imports`, `FlowFile.Types`, `FlowFile.Functions`, `FlowDecl.Inputs`, `FlowDecl.Fetches`, `FetchDecl.OnError`, `FlowDecl.Views`, `FlowDecl.Rules`, `FlowDecl.Output`, `FlowDecl.Commit`) in `flowlang/go/ast.go`
- [X] T011 Implement hand-written lexer with three-tier `//` / `///` / `@...` scanning and UTF-8 byte / Unicode / UTF-16 `Span` tracking in `flowlang/go/lexer.go`
- [X] T012 Implement Pratt pure-expression parser (`contracts/grammar-ebnf.md` §5 precedence table, `?.`, `??`, ternary, literals, pure calls, zero I/O or loop syntax) in `flowlang/go/parser_expr.go`
- [X] T013 [P] Implement host SPI interfaces (`SourceLoader`, `EndpointCatalog`, `Transport`, `CommitGate`, `AuditSink`, `BuiltinRegistry`, `AnnotationRegistry`) plus `MemoryTransport` and minimal `HTTPTransport` in `flowlang/go/spi.go`
- [X] T014 [P] Implement atomic `ExecutionBudget` (`data-model.md`: `ExecutionBudget.readCalls`, `ExecutionBudget.writeCalls`, `ExecutionBudget.evalSteps`, `ExecutionBudget.memBytes`) in `flowlang/go/budget.go`
- [X] T015 [P] Implement v1 built-in pure function registry (`string`/`int`/`decimal`/`bool`/`coalesce`, string ops, `abs`/`round`/`min`/`max`, `is_empty`/`first`, taint-clearing `mask`/`mask_phone`/`mask_email`) in `flowlang/go/builtins.go`
- [X] T016 Write unit tests for lexer three-tier comments/UTF-16 spans, Pratt expression parsing, exact `Decimal` rounding/JSON `UseNumber()`, and `ExecutionBudget` limits in `flowlang/go/lexer_parser_test.go` and `flowlang/go/decimal_eval_test.go`

**Checkpoint**: 基础原语全部就绪且 `cd flowlang/go && go test -race ./...` 全绿，可开始按故事优先级推进 US1–US5。

---

## Phase 3: User Story 1 - 声明式接口契约与多步只读数据聚合编排 (Priority: P1) 🎯 MVP

**Goal**: 完整解析 `.api` 与 `.flow`，实现 DAG 自动并行 `fetch`、`paginate` 元数据、`for_each_batch` 去空去重攒批并发、`view`、9 个内存子语句（含 $O(N+M)$ Hash Join `attach`/`attach_many`）、单表达式纯函数 `fn` 与列表/复合对象两种 `output`，端到端跑通「订单分页 + 门店去重攒批关联 + 精确金额 + 敏感裁剪」场景。

**Independent Test**: 使用内存模拟数据源 `MemoryTransport` 加载 `mall.api` 与 `orders_with_store.flow`，独立验证分页调用次数、空值跳过与去重、并发批次控制、`store` 挂载、精确金额换算、敏感字段裁切与复合分页对象 `{ items, total, pages, truncated }` 输出。

### Tests for User Story 1 ⚠️（TDD：先写失败测试）

- [X] T017 [P] [US1] Write failing parser tests for `.api` (`connector`, `type`, `endpoint`, `@pii`/`@confidential`) and `.flow` (`import`, `fn`, `inputs`, `fetch`, `paginate`, `for_each_batch`, `view`, `output` pipe & composite object, 9 clauses) in `flowlang/go/lexer_parser_test.go`
- [X] T018 [P] [US1] Write failing unit tests and 10k-row benchmark (`BenchmarkAttachOrdersStores`) for all 9 memory clauses (`where`, `attach` duplicate-key error, `attach_many`, `derive`, `select`, `omit`, `distinct`, `sort`, `take`) in `flowlang/go/runtime_clauses_test.go`
- [X] T019 [P] [US1] Write failing E2E test for paginated orders + deduplicated batched stores + `attach` + `fn` exact decimal + runtime `omit` field removal + composite pagination output in `flowlang/go/e2e_orders_commit_test.go`

### Implementation for User Story 1

- [X] T020 [P] [US1] Implement `.api` declarative parser (`connector`, `envelope`, `pagination`, `type`, `endpoint`, zero env secrets check) in `flowlang/go/parser_api.go`
- [X] T021 [P] [US1] Implement `.flow` declarative parser (`import`, local `type`, `fn`, `inputs`, `fetch`, `paginate`, `for_each_batch`, `view`, `rules`, `output` pipe & composite object, `commit`, 9 clauses) in `flowlang/go/parser_flow.go`
- [X] T022 [US1] Implement `BuildCatalog`, `EndpointSpec`, `ConnectorSpec`, `PaginationSpec`, and built-in/custom `AnnotationRegistry` (`data-model.md`: `ConnectorSpec.Protocol`, `ConnectorSpec.Envelope`, `ConnectorSpec.Paginations`, `PaginationSpec.Style`, `PaginationSpec.In`, `PaginationSpec.MaxSize`, `EndpointSpec.Effect`, `EndpointSpec.Input`, `EndpointSpec.Output`, `EndpointSpec.Pagination`) in `flowlang/go/catalog.go`
- [X] T023 [US1] Implement frame-stack pure expression evaluator with `StepBudget`, `ctx` preemption, exact `Decimal` ops, `?.`/`??`, and `fn` call frames in `flowlang/go/eval.go`
- [X] T024 [US1] Implement all 9 memory data-transform clauses including $O(N+M)$ Hash Join `attach` (strict 1:1/N:1 duplicate-key error) and `attach_many` (with `MaxAttachFanoutPerRow`) in `flowlang/go/runtime_clauses.go`
- [X] T025 [US1] Implement reusable DAG topological stage sorter + stdlib `cancelGroup` parallel scheduler, `paginate` metadata capture, `for_each_batch` (skip-null, distinct, bounded concurrency, `on_overflow: error | truncate`), `view`, and `output` execution in `flowlang/go/runtime.go`
- [X] T026 [US1] Implement top-level facade (`ParseAPI`, `ParseFlow`, `ParseExpr`, initial `CompileFlow` reusing the DAG stage sorter for US1 read execution) in `flowlang/go/api.go`

**Checkpoint**: US1 全部测试与 `BenchmarkAttachOrdersStores`（< 100ms）在 `go test -race` 下全绿；订单+门店端到端场景独立可运行。

---

## Phase 4: User Story 2 - 发布前静态语法、严格可空类型与安全审计门禁 (Priority: P1)

**Goal**: 实现完整的发布前零网络静态分析：作用域与防遮蔽、DAG/`fn` 环检测与深度限制、TS 式严格可空与 4 类缩窄、结构化子类型、`any` 渐进告警、读写副作用隔离、最坏调用次数预算、一等注解白名单与类型检查、`@pii`/`@confidential` 穿透污点血缘、`ExecutionPlan` 还原以及跨文件 RFC 8785 JCS 闭包摘要。

**Independent Test**: 零网络请求运行 `CompileFlow` / `CheckFlow` / `BuildExecutionPlan` / `MarshalJCS` / `Digest`，验证所有非法输入精确到 `行:列` 报错、修改 `//`/`///` 摘要 100% 不变、修改 `.api` 副作用或敏感注解摘要 100% 变化。

### Tests for User Story 2 ⚠️（TDD：先写失败测试）

- [X] T027 [P] [US2] Write failing static checker tests covering `T? -> T` rejection, 4 narrowing forms (`??`, `?.`, `when`/`where`/short-circuit, `pick`/defaults), structural subtyping, `any` warning, shadowing rejection, and annotation whitelist/type checks in `flowlang/go/checker_security_test.go`
- [X] T028 [P] [US2] Write failing security gate and closure digest tests covering DAG/`fn` cycles, `fn` depth limit, `fetch` calling write endpoint, missing `max_pages`/`max_batches`, budget exceeded, `@pii`/`@confidential` taint propagation through `fn`/`derive`/`attach`/`select` and clearance by `omit`/`mask*`, comment-invariance vs `.api` mutation digest invalidation in `flowlang/go/checker_security_test.go`

### Implementation for User Story 2

- [X] T029 [US2] Implement `CheckFlow` orchestrator, sandboxed `import` resolution via `SourceLoader` (blocking `..` and absolute paths), lexical scope stack with shadowing guard, DAG topological sort/cycle check, and `fn` cycle/depth check in `flowlang/go/checker.go`
- [X] T030 [US2] Implement expression type inference, strict null checks with 4 narrowing forms, `int -> decimal` widening, `any` gradual warnings, and sensitivity taint propagation across `fn` and operators in `flowlang/go/checker_expr.go`
- [X] T031 [US2] Implement static checks for `inputs` annotations (`@range`/`@len`/`@enum`/`@deprecated`, conflicting sensitivity rejection), `fetch` read-only effect isolation, `paginate`/`for_each_batch` mandatory bounds, `view`/`output` 9-clause schema derivation (`attach` alias collision & key type match), `rules` bool enforcement, `commit` top-level isolation, and `RequireDocs` lint in `flowlang/go/checker_clauses.go`
- [X] T032 [US2] Implement `BuildExecutionPlan` and `InspectDependencies` (`data-model.md`: `ExecutionPlan.Stages`, `ExecutionPlan.WorstCaseReadCalls`, `ExecutionPlan.WorstCaseWriteCalls`, `ExecutionPlan.HasCommit`, `ExecutionPlan.SensitiveLineage`, `ExecutionPlan.DynamicWarnings`, `ExecutionPlan.Dependencies`, `ExecutionPlan.IRDigest`) in `flowlang/go/plan.go`
- [X] T033 [US2] Implement canonical `FlowIR` representation, RFC 8785 JCS serializer, cross-file Closure SHA-256 `Digest()` (including referenced endpoints, types, `fn`, and `DecimalDivScale`/`DecimalRounding`, excluding `//`/`///`/display docs), and `LoadCompiledIR` in `flowlang/go/ir_jcs.go`
- [X] T034 [US2] Wire full `CheckFlow` + `BuildExecutionPlan` + `FlowIR` JCS into `CompileFlow` and fail compilation on any `error` diagnostic in `flowlang/go/api.go`

**Checkpoint**: US1 与 US2 全部测试通过；任意静态语法/语义/类型/安全违规均在编译期零网络请求拦截。

---

## Phase 5: User Story 3 - 声明式写操作编排、全量规则校验与两步演练/门禁提交 (Priority: P1)

**Goal**: 跑通写操作完整闭环：入口入参注解校验（`@range`/`@len`/`@enum`）→ 前置只读 `fetch` → 全量求值并收集所有 `rules` 违规 → `DryRun` 零写调用预览 → `Run` 经 fail-closed `CommitGate` 授权与两阶段 `AuditSink` 落盘后执行顶层 `commit`。

**Independent Test**: 使用模拟上游与模拟 `CommitGate`/`AuditSink` 独立测试 4 条路径：多规则同时违规、`DryRun` 演练、无门禁/门禁拒绝、门禁放行与审计失败 fail-closed，断言写调用精确为 0 或 1。

### Tests for User Story 3 ⚠️（TDD：先写失败测试）

- [X] T035 [P] [US3] Write failing E2E tests for write flow covering input annotation validation, multi-rule full violation collection (0 writes), `DryRun` preview (0 writes), missing/denied `CommitGate` fail-closed (0 writes), `AuditSink` write-intent failure fail-closed (0 writes), and authorized commit execution in `flowlang/go/e2e_orders_commit_test.go`

### Implementation for User Story 3

- [X] T036 [US3] Implement runtime input validation against `@range`/`@len`/`@enum` annotations and full `rules` evaluation collecting all `RuleViolation` entries (`data-model.md`: `RunResult.RuleViolations`, `DryRunResult.RuleViolations`) in `flowlang/go/runtime.go`
- [X] T037 [US3] Implement `DryRun` (guaranteed zero writes, returning `PlannedCommit`, `data-model.md`: `DryRunResult.Output`, `DryRunResult.PlannedCommit`, `DryRunResult.Trace`) and `Run` top-level `commit` execution guarded by fail-closed `CommitGate` and two-phase `AuditSink` (`data-model.md`: `RunResult.Output`, `RunResult.CommitOutcome`, `RunResult.Trace`) in `flowlang/go/runtime.go`

**Checkpoint**: 全部 P1 用户故事（US1 + US2 + US3）均已独立完成并全绿通过。

---

## Phase 6: User Story 4 - 独立纯表达式编译与有界求值 (Priority: P2)

**Goal**: 暴露独立的 `CheckExpr`、`CompileExpr`、`EvalExpr` API，使宿主系统可脱离 `.flow` 文件直接复用同一套 20% 纯表达式语言、精确十进制与步数/墙钟超时护栏。

**Independent Test**: 传入单条表达式、静态变量类型表与期望返回类型（如 `BoolType`），验证编译期拦截、多 goroutine 并发求值、精确金额算术与 `MaxExprWallTime`/`StepBudget` 抢占。

### Tests for User Story 4 ⚠️（TDD：先写失败测试）

- [X] T038 [P] [US4] Write failing tests for `CheckExpr`, `CompileExpr`, and concurrent `EvalExpr` (expected return type mismatch, undefined vars, `int`/`decimal` arithmetic, `?.`/`??`, wall timeout, and `StepBudget` abort) in `flowlang/go/decimal_eval_test.go`

### Implementation for User Story 4

- [X] T039 [US4] Implement `CheckExpr` and `CompileExpr` with expected return type enforcement and static `StaticEnv` binding in `flowlang/go/checker.go` and `flowlang/go/api.go`
- [X] T040 [US4] Implement concurrency-safe `Runtime.EvalExpr` enforcing `MaxExprWallTime` and `StepBudget` with runtime dynamic-field guard in `flowlang/go/eval.go` and `flowlang/go/runtime.go`

**Checkpoint**: 独立单句表达式编译与并发求值全绿，行为与 `.flow` 内表达式 100% 一致。

---

## Phase 7: User Story 5 - 可配置平台运行规则、部分失败语义与跨生态解耦 (Priority: P2)

**Goal**: 验证全部可配置平台策略（安全默认 + 拒绝非法零/负值）、`fetch` 的 `on_error: null` 自动可空降级、`for_each_batch` 单批失败全量取消、以及面向 Node / Rust / WASM 桥接的语言无关 JSON Protocol Envelope（`HandleProtocolJSON`）。

**Independent Test**: 构造自定义 `CheckPolicy`/`RuntimeConfig`（含非法零值、切换 `HalfEven`/`HalfUp`、开启 `RequireDocs`）、模拟弱依赖超时与批处理单批失败、并通过 JSON 协议信封调用解析/校验/计划/求值全部方法。

### Tests for User Story 5 ⚠️（TDD：先写失败测试）

- [X] T041 [P] [US5] Write failing tests for configurable `CheckPolicy`/`RuntimeLimits` (strict rejection of `<= 0` limits when non-nil, `HalfUp` vs `HalfEven`, `TaintWarn` vs `TaintBlock`, `RequireDocs`), `on_error: null` nullable widening and degradation, `for_each_batch` partial failure cancellation, and `HandleProtocolJSON` dispatch in `flowlang/go/redteam_security_test.go`

### Implementation for User Story 5

- [X] T042 [US5] Complete `on_error: null` (`data-model.md`: `FetchDecl.OnError`) static nullable widening in `flowlang/go/checker_clauses.go` and runtime fallback / `for_each_batch` first-error context cancellation in `flowlang/go/runtime.go`
- [X] T043 [US5] Implement language-neutral JSON Protocol Envelope (`ProtocolRequest`, `ProtocolResponse`, `HandleProtocolJSON` supporting `parse_api`, `parse_flow`, `check_flow`, `plan`, `compile_flow`, `eval_expr`) in `flowlang/go/protocol.go`

**Checkpoint**: 所有 5 个用户故事（US1–US5）功能全部完成并独立通过测试。

---

## Phase 8: Polish, Cross-Language Conformance & Gate Verification（跨生态真源、红队安全与最终门禁）

**Purpose**: 沉淀语言无关 JSON Schema 与跨语言黑盒一致性夹具（`flowlang/spec/`），补齐红队安全攻防测试，并运行 WASM 可编译门禁、竞态测试、性能基准与文件行数红线检查。

- [X] T044 [P] Write language-neutral JSON Schemas for cross-ecosystem parity (`flowlang/spec/ir.schema.json`, `flowlang/spec/plan.schema.json`, `flowlang/spec/protocol.schema.json`)
- [X] T045 [P] Author language-neutral black-box golden fixtures under `flowlang/spec/conformance/{syntax,types,security,runtime}/` (covering UTF-16 Chinese spans, strict nullability, taint lineage, Closure Digest golden hash, `Decimal` rounding, and orders+stores aggregation)
- [X] T046 Implement Go conformance harness running all golden fixtures in `flowlang/go/conformance_test.go`
- [X] T047 Expand security red-team test suite (path traversal `import`, AST node/depth bomb, `fn` diamond call amplification, string-concat memory bomb, 64-bit integer lossless JSON, `attach_many` fan-out overflow) in `flowlang/go/redteam_security_test.go`
- [X] T048 Run full Definition-of-Done gates from `specs/010-flowlang-declarative-engine/quickstart.md`: `cd flowlang/go && go test -race -count=1 ./...`, `cd flowlang/go && GOOS=wasip1 GOARCH=wasm go build ./...`, `BenchmarkAttachOrdersStores` (< 100ms), and `bash scripts/check-file-size.sh flowlang/go` (all non-test `.go` ≤ 500 lines)

---

## Dependencies & Execution Order

### Phase Dependencies

- **Phase 1 (Setup)**: 无前置依赖，立即开始
- **Phase 2 (Foundational)**: 依赖 Phase 1 完成，**阻塞所有用户故事（Phase 3–7）**
- **Phase 3 (US1 - P1)** → **Phase 4 (US2 - P1)** → **Phase 5 (US3 - P1)**: 顺序增量叠加，构成完整 P1 生产可用内核
- **Phase 6 (US4 - P2)** & **Phase 7 (US5 - P2)**: 依赖 Phase 4/5 完成后可按序或并行收口
- **Phase 8 (Polish & Conformance)**: 依赖 US1–US5 全部完成后统一验收

### User Story Dependencies

- **US1 (P1)**: 仅依赖 Phase 2 Foundational，独立可验证核心读编排闭环
- **US2 (P1)**: 依赖 US1 的 AST 与 `catalog.go`，补齐发布前静态类型/安全门禁与 Closure JCS 摘要
- **US3 (P1)**: 依赖 US1/US2 的解析、静态门禁与运行时骨架，补齐写操作与门禁闭环
- **US4 (P2)**: 依赖 Phase 2 (`eval.go`) 与 US2 (`checker_expr.go`)，独立可测
- **US5 (P2)**: 依赖 US1–US4，收口配置化策略、弱依赖降级与跨语言 JSON 协议入口

### Parallel Opportunities

- Phase 2 中 `T004`–`T009` 与 `T013`–`T015` 均落在互不冲突的独立 `.go` 文件，可高度并行
- US1 的解析器 `T020`（`parser_api.go`）与 `T021`（`parser_flow.go`）可并行，测试 `T017`–`T019` 可并行编写
- Phase 8 中 `T044`（JSON Schemas）与 `T045`（Conformance 黄金夹具）可并行沉淀

---

## Parallel Example: Foundational Phase (Phase 2)

```bash
# 同步编写无互相依赖的基础领域文件：
Task T004: flowlang/go/token.go
Task T005: flowlang/go/diagnostic.go
Task T006: flowlang/go/decimal.go
Task T007: flowlang/go/value.go
Task T008: flowlang/go/types.go
Task T009: flowlang/go/policy.go
```

---

## Implementation Strategy

### MVP First（推荐节奏）
1. 完成 **Phase 1 + Phase 2**（基础词法/Pratt/十进制/类型/预算原语）→ 验证基础单测全绿并小步提交；
2. 完成 **Phase 3 (US1)** → 端到端跑通「订单分页 + 门店去重攒批关联 + 精确金额 + 敏感裁剪」，形成首个可演示 MVP；
3. 完成 **Phase 4 (US2) + Phase 5 (US3)** → 补全静态严格可空检查、污点血缘、Closure JCS 摘要与写门禁，达成核心 P1 完备；
4. 完成 **Phase 6 (US4) + Phase 7 (US5) + Phase 8** → 补齐独立 `EvalExpr`、跨语言 JSON 协议、`flowlang/spec/conformance/` 黄金测试集与 WASM 编译门禁。

### Notes
- 每个里程碑结束必须运行 `cd flowlang/go && go test -race ./...` 与 `bash scripts/check-file-size.sh flowlang/go`，确保单文件永不突破 500 行（目标 ≤ 400 行）；
- `flowlang/go/go.mod` 严守零外部依赖，且在 Phase 8 强制通过 `GOOS=wasip1 GOARCH=wasm go build ./...`。

---

## Phase 9: Convergence

- [X] T049 CRITICAL: Split the 6 non-test Go functions exceeding 80 lines (`CheckFlow`, `buildCanonicalClosureIR`, `scanPunctOrOp`, `BuildExecutionPlan`, `measureExpr`, `execBatchedFetch`) into cohesive sub-helpers ≤ 80 lines each in `flowlang/go/` per Constitution VI (contradicts)
- [X] T050 Update `LoadCompiledIR` in `flowlang/go/ir_jcs.go` to return an executable `(*CompiledFlow, error)` matching `contracts/go-api-and-spi.md` §4 (reconstructing AST/DAG stages from canonical JCS IR with digest and endpoint-drift checks) and add an E2E `CompileFlow -> MarshalJCS -> LoadCompiledIR -> Runtime.Run` test per FR-015 & `contracts/go-api-and-spi.md` §4 (partial)
- [X] T051 Add `"destructive"` to the `effect` enum in `flowlang/spec/ir.schema.json` and `flowlang/spec/plan.schema.json`, and add static/schema tests verifying `effect: destructive` is rejected in `fetch` and allowed in top-level `commit` per FR-002 & `data-model.md` §3 (contradicts)
- [X] T052 Add `TruncatedFetches []string` (or truncation markers) to `ExecutionTrace` in `flowlang/go/runtime.go` and record `for_each_batch` (`on_overflow: truncate`) and `paginate` truncations in `flowlang/go/runtime_dag.go`, with assertions in `flowlang/go/redteam_security_test.go` per `spec.md` Edge Cases (partial)
- [X] T053 Thread the active `AnnotationRegistry` into `semanticAnnsToIR` in `flowlang/go/ir_jcs.go` (replacing hardcoded `DefaultAnnotations()`) and add end-to-end tests for host-injected custom `BuiltinRegistry` and custom `AnnotationRegistry` (including `AffectsDigest` behavior) per FR-009, FR-019 & US5 (partial)
- [X] T054 Record `TaintTrace{Disposition: "masked"}` in `flowlang/go/checker_expr.go` when a `ClearsTaint` built-in (`mask`/`mask_phone`/`mask_email`) sanitizes a sensitive expression so `ExecutionPlan.SensitiveLineage` reports `masked` alongside `omitted` and `exposed` per FR-014 & `data-model.md` §4.2 (partial)
- [X] T055 Add a black-box write-flow (`rules` + `DryRun` + `CommitGate`) golden fixture under `flowlang/spec/conformance/runtime/` and wire it in `flowlang/go/conformance_test.go` per `plan.md` §Project Structure (partial)
