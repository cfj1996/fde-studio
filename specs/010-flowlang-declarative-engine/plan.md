# Implementation Plan: 声明式编排与极简纯表达式引擎（FlowLang v1）

**Branch**: `010-flowlang-declarative-engine` | **Date**: 2026-12-31 | **Spec**: [spec.md](./spec.md)

**Note**: 本方案由 `/speckit-plan` 产出，严格遵循仓库 `AGENTS.md`、[.specify/memory/constitution.md](../../.specify/memory/constitution.md) 与 [.agents/rules/go-modularity.md](../../.agents/rules/go-modularity.md)，并为**未来独立拆分为兼容 Go / Rust / Node 等多生态的工具**做好物理目录、模块边界、跨语言协议与一致性测试夹具预留。

---

## Summary

在仓库顶层独立目录 **`flowlang/`** 中从零构建一套**零第三方依赖（Go 参考实现仅依赖 Go 1.25 标准库）、不被历史代码裹挟、优雅精简且天生支持跨生态拆分**的纯声明式编排与极简纯表达式引擎：
1. **独立可拆分顶层结构（一键 `git subtree` 抽仓库）**：
   - `flowlang/spec/`：语言无关的唯一真源（`ir.schema.json`、`plan.schema.json`、`protocol.schema.json` 与跨语言黑盒一致性测试集 `conformance/`）；
   - `flowlang/go/`：独立 `go.mod`（`module github.com/cfj1996/flowlang`，零外部依赖，支持原生 Go 与 `GOOS=wasip1/js GOARCH=wasm` 编译，`hub/go.mod` 按需通过本地 `replace` 引入）；
   - `flowlang/rust/`、`flowlang/node/`：明确预留目录边界，短期可直接通过 WASM / JSON-RPC 协议复用 Go 内核，远期按 `flowlang/spec/conformance/` 零漂移落地原生实现。
2. **双层声明式语法前端**：手写词法分析器（三分法 `//` / `///` / `@name(...)` + 字节/Unicode/UTF-16 跨语言精准 `Span`）+ LL(1) 递归下降块/子语句解析器（`.api` 与 `.flow`）+ Pratt 纯表达式解析器（20% 核心子集）；
3. **静态语义、严格可空类型与安全审计门禁**：TS 式结构化子类型 + 严格可空检查与 4 类缩窄 + DAG/`fn` 无环检查 + 读写副作用隔离 + 最坏调用预算 + `@pii`/`@confidential` 穿透污点血缘 + 跨文件 RFC 8785 JCS 闭包摘要，零网络请求还原 `ExecutionPlan`；
4. **可配置平台策略与有界并发运行时**：基于 `math/big.Int` 原生精确 `Decimal`（`UseNumber()` 保真 JSON）+ 帧栈求值器 + 原子 `ExecutionBudget` + 标准库 `cancelGroup` 并行 DAG + `paginate` / `for_each_batch` + $O(N+M)$ Hash Join + `Run` / `DryRun` / `EvalExpr` + 语言无关 JSON 协议适配器。

---

## Technical Context

**Language/Version**: Go 1.25（独立模块 `flowlang/go/go.mod`）；语言规范与 Conformance 夹具采用语言无关 JSON Schema + 文本夹具（面向 Go / Rust / Node 共享）

**Primary Dependencies**: **仅 Go 标准库**（`math/big`、`encoding/json`、`crypto/sha256`、`context`、`sync`、`sync/atomic`、`net/http`、`sort`、`strings`、`strconv`、`time`、`testing`、`net/http/httptest`）——零第三方依赖、零 CGO、零系统调用耦合。

**Storage**: N/A（纯领域编译器与运行态执行内核；持久化、审计存储与租户配置均通过宿主 SPI 注入）

**Testing**: Go 原生 `testing` + `net/http/httptest` + `-race` 并发竞态检测 + `Benchmark` 性能门禁 + 语言无关 `flowlang/spec/conformance/` 驱动测试 + `GOOS=wasip1 GOARCH=wasm go build` 跨平台沙箱编译校验

**Target Platform**: Linux / macOS / Windows 服务端（Go 原生）+ WASM（`wasip1`/`js`，直接对接 Node / Browser / Tauri WebView）+ 未来 Rust 原生运行态

**Project Type**: 独立多语言工具仓库布局（v1 交付语言无关规范/Conformance 夹具 + Go 参考实现内核）

**Performance Goals**: 10,000 行订单 × 500 门店 `attach` Hash Join + `where` + `derive` + `sort` 单核耗时 < 100ms；单句纯表达式求值微秒级；零 `-race` 数据竞争

**Constraints**:
- 非测试 `.go` 文件全部 **≤ 400 行**（严守宪法 ≤ 500 行红线），单函数 **≤ 80 行**；
- 独立 `flowlang/go/go.mod` **禁止引用**任何 `fde-studio` 业务包（零 `hub/*`、`bizpack`、`database/sql`、`os.ReadFile`）；
- `flowlang/go` 必须无条件通过 `GOOS=wasip1 GOARCH=wasm go build ./...`（机器证明零系统调用/文件系统泄漏，保障 Node/Rust WASM 桥接随时可用）；
- 跨语言 JSON Wire 严守稳定字符串枚举、`Decimal` 十进制字符串编码、UTF-8 字节 + Unicode + UTF-16 `Span` 与 RFC 8785 JCS 逐比特摘要一致。

**Scale/Scope**: Go 核心源码 25 个高内聚文件（预计总量 ~2,900–3,600 行非测试代码）+ 跨语言 `spec/` Schema 与 Conformance 黄金夹具集 + 专题单测/红队套件。

---

## Constitution Check

*GATE: Pre-design & Post-design evaluation against [.specify/memory/constitution.md](../../.specify/memory/constitution.md).*

| 宪法原则 | 评估状态 | 落地约束与核验方式 |
| :--- | :---: | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | 独立顶层目录 `flowlang/` + 独立 `flowlang/go/go.mod`，与 FDE 五端及 `hub/` 完全物理隔离；内部按语法前端 → 静态检查/IR → 运行时 → 跨语言协议/宿主 SPI 清晰分层 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | `MemoryTransport` 仅用于单测与 Conformance 离线验证；缺少 `Transport` 时 `NewRuntime` Fail-Fast 报错，缺少 `CommitGate` 时对任意 `commit` 默认 fail-closed 硬拒绝 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 已完成 `spec.md` 20 条 FR 与 Given/When/Then 场景、EBNF、Go API/SPI 与跨语言 JSON 协议契约；实施严格按 M1–M4 Red → Green → Refactor 执行 |
| **IV. 安全红线** | ✅ PASS | 严禁源码含凭证/域名；`SourceLoader` 沙箱防 `..` 路径穿越；`fetch` 仅允 `effect: read`；`commit` 强制经 `CommitGate` 与两阶段 `AuditSink`；`@pii`/`@confidential` 穿透污点阻断；跨文件 Closure JCS 摘要防偷改 `.api` 绕审 |
| **V. 管理端 UI 规范** | ✅ N/A | 纯独立多语言工具与编译运行时内核，不涉及前端管理端页面 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | 全部 25 个非测试 `.go` 文件控制在 150–380 行（≤ 400 行目标，≤ 500 行硬红线），交付前必跑 `bash scripts/check-file-size.sh flowlang/go` |
| **VII. 批判性评审与单 Agent 纪律** | ✅ PASS | 已完成多轮架构红队评审（补齐复合 `output`/分页元数据、部分失败、`Decimal` 精度、Closure Digest、多租户 OOM 与多语言可拆分预留）；默认单 Agent 稳步 TDD 推进 |
| **唯一产物目录红线** | ✅ PASS | 全部特性规格与方案落盘于 `specs/010-flowlang-declarative-engine/` |

**Post-Design Re-check**: 独立 `flowlang/` 顶层布局、跨语言 Wire 契约、WASM 可编译门禁与 `conformance/` 黄金测试集全部通过宪法检查，零例外。

---

## Project Structure

### Documentation (this feature)

```text
specs/010-flowlang-declarative-engine/
├── spec.md                      # 功能规格、DDD 边界、FR-001..020 与 BDD 场景
├── checklists/
│   └── requirements.md          # 规格质量检查表（全绿）
├── plan.md                      # 本文件（独立可拆分架构与模块拆分）
├── research.md                  # Phase 0 架构决策与替代方案权衡
├── data-model.md                # Phase 1 领域模型、跨语言 Span/Wire 与预算不变量
├── quickstart.md                # Phase 1 验收命令（含 WASM 与 Conformance 门禁）
├── contracts/
│   ├── grammar-ebnf.md          # .api / .flow / 纯表达式完整 EBNF 与优先级
│   └── go-api-and-spi.md        # 6 组 Go API、JSON 跨语言协议信封与宿主 SPI
└── tasks.md                     # 下一步由 /speckit-tasks 生成
```

### Source Code (repository root — 未来可直接整目录拆成独立多语言仓库)

```text
flowlang/
├── README.md                    # 独立工具说明与多语言架构边界（v1 Go + 预留 WASM/Rust/Node）
├── spec/                        # 语言无关唯一真源（Go / Rust / Node 共享）
│   ├── ir.schema.json           # Canonical FlowIR JSON Schema
│   ├── plan.schema.json         # ExecutionPlan & Diagnostic JSON Schema
│   ├── protocol.schema.json     # 跨语言调用 JSON Protocol Envelope（供 WASM/FFI/stdio）
│   └── conformance/             # 语言无关黑盒黄金测试夹具（供未来 Rust/Node 回归验收）
│       ├── syntax/              # 词法/语法正反用例 + 精准 Span（含中文 UTF-16 列号）
│       ├── types/               # 严格可空、4 类缩窄、结构化子类型、注解校验用例
│       ├── security/            # 环检测、读写隔离、污点血缘、Closure Digest 黄金值
│       └── runtime/             # 订单门店聚合、写流程 DryRun/CommitGate、精确 Decimal 舍入
├── go/                          # 独立 Go Module（零第三方依赖，可编译原生 & WASM）
│   ├── go.mod                   # module github.com/cfj1996/flowlang (go 1.25, 0 require)
│   ├── token.go                 # Token 类型、跨语言 Span（Byte/Unicode/UTF-16）、关键字表（~190 行）
│   ├── diagnostic.go            # Diagnostic、Severity、标准化错误码（~160 行）
│   ├── lexer.go                 # 手写词法器（//、/// 文档绑定、@注解、精准偏移）（~370 行）
│   ├── ast.go                   # .api / .flow / Expr 统一 AST 定义（~380 行）
│   ├── parser_expr.go           # Pratt 纯表达式解析器（~350 行）
│   ├── parser_api.go            # .api 契约解析器（~320 行）
│   ├── parser_flow.go           # .flow 声明式块与 9 子语句解析器（~380 行）
│   ├── decimal.go               # 纯 stdlib math/big.Int 精确十进制（~320 行）
│   ├── value.go                 # Value 模型、JSON UseNumber 与跨语言 Wire 编解码（~300 行）
│   ├── types.go                 # 7 基础类型、? 可空、结构化子类型、敏感级别（~340 行）
│   ├── policy.go                # CheckPolicy / RuntimeConfig 非零安全默认值与校验（~220 行）
│   ├── catalog.go               # EndpointCatalog SPI、BuildCatalog、AnnotationRegistry（~300 行）
│   ├── checker.go               # CheckFlow/CheckExpr 编排、作用域栈、DAG/fn 环与深度（~360 行）
│   ├── checker_expr.go          # 表达式类型推导、严格可空与 4 类缩窄、敏感污点传播（~380 行）
│   ├── checker_clauses.go       # fetch/batch/view/output/9子语句/rules/commit 校验（~380 行）
│   ├── plan.go                  # ExecutionPlan、DependencySummary、敏感血缘报告（~300 行）
│   ├── ir_jcs.go                # 规范化 FlowIR、RFC 8785 JCS 序列化与 Closure 摘要（~360 行）
│   ├── builtins.go              # v1 内置纯函数（类型/字符串/数值/集合/脱敏）+ SPI（~380 行）
│   ├── budget.go                # ExecutionBudget 原子并发预算追踪器（~180 行）
│   ├── eval.go                  # 帧栈纯表达式求值器（StepBudget + ctx 中断 + 入口检）（~380 行）
│   ├── runtime_clauses.go       # 9 个内存子语句执行器（O(N+M) Hash Join attach 等）（~380 行）
│   ├── runtime.go               # Runtime（cancelGroup DAG 并行、paginate、batch、Run/DryRun/EvalExpr）（~380 行）
│   ├── spi.go                   # SourceLoader/Transport/CommitGate/AuditSink + Mock/基础 HTTP（~320 行）
│   ├── protocol.go              # 语言无关 JSON Protocol Dispatch（Parse/Check/Plan/Compile/Eval，供未来 WASM/FFI/CLI 零改接入）（~240 行）
│   ├── api.go                   # 顶层门面 CompileFlow / CompileExpr / Parse* / Check*（~180 行）
│   ├── lexer_parser_test.go     # M1 词法/语法/三分法注释注解与跨语言 Span 测试
│   ├── checker_security_test.go # M2 类型、可空缩窄、DAG/fn 环、污点血缘、Closure 摘要测试
│   ├── decimal_eval_test.go     # M3 精确十进制、JSON 64 位保真、独立 EvalExpr 与预算测试
│   ├── runtime_clauses_test.go  # M3 9 子语句、Hash Join 性能基准与竞态测试
│   ├── e2e_orders_commit_test.go# M4 订单门店聚合 E2E、写流程 DryRun/CommitGate E2E
│   ├── redteam_security_test.go # M4 红队安全攻防测试（菱形/内存/路径穿越/溢出/单批失败）
│   └── conformance_test.go      # M4 驱动运行 flowlang/spec/conformance/** 全量语言无关夹具
├── rust/                        # [v2 预留] Rust 原生实现或 WASM/FFI 绑定（v1 仅放 README 说明契约入口）
└── node/                        # [v2 预留] Node/TypeScript SDK（优先经 WASM 零重写复用 Go 内核）
```

**Structure Decision**: 将 `flowlang/` 置于仓库顶层独立目录（不混入 `hub/` 业务模块，也不混入 `packages/` 的 pnpm 前端 workspace），内部拆为语言无关真源 `spec/` 与独立模块 `go/`（`go.mod` 零依赖）。未来 FDE `hub/` 只需在 `hub/go.mod` 加一行 `replace github.com/cfj1996/flowlang => ../flowlang/go` 即可按需接入；未来拆成独立 GitHub 仓库时，直接拎走整个 `flowlang/` 目录，**零 import 路径改动、零测试迁移成本**。

---

## Multi-Ecosystem Split Readiness（Rust / Node 接入演进路径）

1. **v1 立即可用（零额外重写成本）**：
   - `flowlang/go` 零系统调用依赖，直接通过 `GOOS=wasip1 GOARCH=wasm go build` / `GOOS=js GOARCH=wasm` 产出 WASM 模块，搭配 `protocol.go` 的统一 JSON Dispatch 信封，**Node / TypeScript / Studio WebView / Rust (`wasmtime`/`wasmer`) 可在 v1.1 直接调用同一套解析、校验、审核计划与单句求值能力**。
2. **v2 原生多语言实现（100% 行为等价保障）**：
   - 在 `flowlang/rust/` 或 `flowlang/node/` 落地原生实现时，以 `flowlang/spec/{ir,plan,protocol}.schema.json` 为契约、以 `flowlang/spec/conformance/` 黄金测试集为唯一验收裁判，确保三端在 `Span` 列号、`Decimal` 精度、`ExecutionPlan` 与 RFC 8785 `IRDigest` 上逐比特一致。

---

## Milestone Architecture（供 `/speckit-tasks` 拆解为小步 TDD 任务）

1. **M1 — 独立模块脚手架、词法、跨语言 Span 与语法前端**：`flowlang/go/go.mod`、`token.go`、`diagnostic.go`、`lexer.go`、`ast.go`、`parser_expr.go`、`parser_api.go`、`parser_flow.go`
2. **M2 — 静态类型、安全门禁、`ExecutionPlan` 与 Closure JCS IR**：`decimal.go`、`value.go`、`types.go`、`policy.go`、`catalog.go`、`checker.go`、`checker_expr.go`、`checker_clauses.go`、`plan.go`、`ir_jcs.go`
3. **M3 — 有界并发运行时、独立 `EvalExpr` 与跨语言 JSON 协议入口**：`builtins.go`、`budget.go`、`eval.go`、`runtime_clauses.go`、`runtime.go`、`spi.go`、`protocol.go`、`api.go`
4. **M4 — 跨语言规范 Schema、Conformance 黄金夹具、E2E、红队与 WASM 门禁**：`flowlang/spec/{ir,plan,protocol}.schema.json`、`flowlang/spec/conformance/**`、`e2e_orders_commit_test.go`、`redteam_security_test.go`、`conformance_test.go`、`go test -race ./...`、`GOOS=wasip1 GOARCH=wasm go build ./...`、`check-file-size.sh`。

---

## Complexity Tracking

> Constitution Check 全项通过，无违规项需要豁免。
