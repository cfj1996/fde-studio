# Phase 1 Data Model: FlowLang v1 核心领域模型

**Feature**: `010-flowlang-declarative-engine` | **Date**: 2026-12-31

本文件定义 `flowlang` 纯内核的核心领域实体、类型模型、语言无关中间表示与不变量约束（面向未来拆分为独立跨语言工具：Go / Rust / Node）。

---

## 1. 源码定位、诊断与跨语言 Wire 契约（`token.go` / `diagnostic.go`）

| 实体 | 核心字段 | 不变量 |
| --- | --- | --- |
| `Span` | `File`, `ByteOffset`, `EndByteOffset`（0-indexed UTF-8 字节，适配 Rust/Go）, `Line`, `Col`, `EndLine`, `EndCol`（1-indexed Unicode 码点）, `UTF16Col`, `EndUTF16Col`（1-indexed UTF-16 码元，适配 Node/TS/LSP/CodeMirror） | 任意 AST 节点与诊断信息均绑定有效 `Span`，确保 Go / Rust / Node 对中文源码列号完全对齐 |
| `Severity` | `"error" \| "warning"` | 存在任意 `error` 级诊断时编译门禁必须拒绝产出 `CompiledFlow` |
| `Diagnostic` | `Code`, `Severity`, `Message`, `Help`, `Span` | `Code` 遵循统一前缀（`E_SYNTAX_*`、`E_TYPE_*`、`E_NULLABLE_*`、`E_SEC_*`、`E_BUDGET_*`、`W_DEPRECATED`、`W_DYNAMIC_ANY`） |

**跨语言 JSON Wire 序列化铁律（Go / Rust / Node 共享）**：
- 所有枚举必须使用稳定小写字符串（禁止依赖语言特定数字枚举 `iota`）；
- 所有 `Decimal` 在跨语言协议中采用**单一确定编码**：在 `FlowIR` 字面量节点固定为 `{"kind":"decimal","value":"10.00"}`；在跨语言动态 `Value` Wire JSON（`HandleProtocolJSON` 与 `conformance/`）固定为显式标签对象 `{"$dec":"10.00"}`，严禁经由 JSON 二进制浮点数传递；
- 规范化 `FlowIR` 与 Closure 摘要严格遵循 **RFC 8785 (JCS)** + SHA-256，保证 Go、Rust、Node 三端对同一输入产出**逐比特一致**的 `IRDigest`。

---

## 2. 静态类型与敏感污点模型（`types.go`）

| 实体 | 核心字段 / 变体 | 关键规则 |
| --- | --- | --- |
| `Sensitivity` | `SensPublic` (0) < `SensInternal` (1) < `SensConfidential` (2) < `SensPII` (3) | 合并污点取最大值；`mask*` 或 `omit` 将结果污点重置为 `SensPublic` |
| `TypeKind` | `KindNull`, `KindBool`, `KindInt`, `KindDecimal`, `KindString`, `KindList`, `KindMap`, `KindObject`, `KindAny` | 禁止引入用户自定义高阶泛型或函数类型 |
| `Type` | `Kind`, `Nullable bool`, `Elem *Type`（List/Map 值类型）, `Fields map[string]FieldSpec`（Object）, `Name string`（可选命名标识）, `Sensitivity`, `Opaque bool` | `T?` 不可直接赋值给 `T`；`int` 可无损提升为 `decimal`；`Object` 按结构化子类型检查 |
| `FieldSpec` | `Type *Type`, `Optional bool`, `Default *Expr`, `Sensitivity`, `Opaque bool`, `Doc string`, `Annotations []AnnotationSpec` | 合并缺失与 `null` 为可空 `T?` |
| `PaginatedMetaType` | 静态合成结构：`items: list<T>`, `total: int?`, `pages: int`, `truncated: bool` | 凡声明 `paginate` 的 `fetch` 节点自动包装为此类型；管道直接引用该节点名时自动解包 `.items` |

---

## 3. 契约目录模型（`catalog.go`）

| 实体 | 核心字段 | 不变量 |
| --- | --- | --- |
| `Effect` | `EffectRead` (`"read"`), `EffectWrite` (`"write"`), `EffectDestructive` (`"destructive"`) | 必填；未声明直接拒绝加载 |
| `ConnectorSpec` | `Name`, `Protocol` (`"http"` \| `"graphql"` \| `"grpc"` \| `"mcp"`), `Envelope`, `Paginations map[string]PaginationSpec`, `Doc` | 严禁包含 `base_url`、IP、Token、密钥或租户 ID |
| `PaginationSpec` | `Name`, `Style` (`"page"` \| `"offset"` \| `"cursor"`), `In` (`"query"` \| `"body"`), `PageParam`, `SizeParam`, `MaxSize`, `ItemsExpr`, `TotalExpr`, `NextCursorExpr` | `MaxSize > 0` |
| `EndpointSpec` | `ID`, `Connector`, `Protocol`, `Effect`, `Method`, `Path`, `Pagination`, `Input *ObjectType`, `Output *Type`, `BodyMapping`, `Doc`, `Annotations` | `fetch` 仅可引用 `Effect == EffectRead`；`commit` 仅可引用写/破坏性或显式声明的提交端点 |
| `AnnotationSpec` | `Name`, `Args map[string]Value`, `Span` | 必须命中内核白名单或宿主 `AnnotationRegistry`；参数与目标类型静态强校验 |

---

## 4. 编排 AST、规范化 `FlowIR` 与 `ExecutionPlan`（`ast.go` / `ir_jcs.go` / `plan.go`）

### 4.1 编排单元（`FlowFile` → `FlowIR`）
- `Imports []ImportDecl`：路径经 `SourceLoader` 沙箱加载，禁止 `..` 与绝对路径。
- `Types []TypeDecl`：本地结构化类型别名。
- `Functions []FnDecl`：单表达式纯函数（`Name`, `Params []ParamDecl`, `ReturnType`, `Body Expr`, `Doc`, `Annotations`），调用图必须无环且深度 ≤ `Policy.MaxFnCallDepth`。
- `Flow FlowDecl`：
  - `Inputs []InputDecl`（含可选 `?`、默认值、校验注解 `@range`/`@len`/`@enum`）
  - `Fetches []FetchDecl`（`ID`, `EndpointID`, `With`, `When`, `OnError ("fail"|"null")`, `Paginate`, `ForEachBatch`, `Transform []Clause`, `Doc`, `Annotations`）
  - `Views []ViewDecl`（`ID`, `Source`, `Clauses []Clause`, `Doc` — 具名纯内存变换视图）
  - `Rules []RuleDecl`（`ID`, `Check Expr`, `Message Expr`, `Doc`）
  - `Output OutputDecl`（两种形态：`PipeOutput{Source, Clauses}` 或 `ObjectOutput{Fields}`）
  - `Commit *CommitDecl`（顶层最多 1 个：`EndpointID`, `With`, `When`, `Doc`）

### 4.2 `ExecutionPlan`（零网络请求静态审核产物）
- `FlowName string`, `Title string`, `Doc string`
- `Inputs []PlanInput`（名称、类型、必填/默认值、注解约束、文档）
- `OutputType *Type`
- `Stages [][]PlanCall`：按静态 DAG 拓扑分层的外部调用清单（含 `FetchID`/`Commit`、`EndpointID`、`Protocol`、`Effect`、`WorstCaseCalls`、`Concurrency`、`Degradable bool`）
- `WorstCaseReadCalls int`, `WorstCaseWriteCalls int`, `HasCommit bool`
- `SensitiveLineage []TaintTrace`（源端点/字段、敏感级别、传播路径、处置状态 `omitted` \| `masked` \| `exposed`）
- `DynamicWarnings []Diagnostic`（老接口 `any` 字段降级与 `@deprecated` 告警）
- `Dependencies DependencySummary`（引用端点、使用算子/内置函数 `Features []string`、触及敏感字段、权限注解汇总）
- `IRDigest string`（`sha256:<hex>`，RFC 8785 JCS 闭包摘要）

### 4.3 Closure Digest 覆盖范围（决定重审边界）
- **纳入摘要**：规范化 `FlowIR`（不含 `Span`、`//` 注释、`///` 文档与纯展示文案注解） + 所有被引用 `EndpointSpec`（`Protocol`、`Effect`、入参/出参结构与敏感标注） + 涉及的 `fn` 与类型契约 + `DecimalDivScale` / `DecimalRounding` 数值配置。
- **不纳入摘要**：源码空白/排版、`//` 普通注释、`///` 文档注释、`@title` / `@example` 等纯展示文案。

---

## 5. 运行期值、预算与结果模型（`decimal.go` / `value.go` / `budget.go` / `runtime.go`）

| 实体 | 核心字段 | 行为不变量 |
| --- | --- | --- |
| `Decimal` | `coeff *big.Int`, `scale int32` | 不可变；支持精确 `Add/Sub/Mul`、有界精度 `Div(scale, rounding)`、`Round(scale, rounding)`、`Cmp` |
| `Value` | `Kind` (`Null`/`Bool`/`Int`/`Decimal`/`String`/`List`/`Map`) + 强类型承载值 | JSON 入口经 `UseNumber()` 解析，绝不经 `float64`；所有集合与字符串分配同步向 `ExecutionBudget` 计费 |
| `ExecutionBudget` | 原子计数器：`readCalls`, `writeCalls`, `evalSteps`, `memBytes` + 硬上限配置 | 任意维度越界立即返回结构化 `BudgetExceededError` 并触发 `ctx` 取消 |
| `RunResult` | `Output Value`, `RuleViolations []RuleViolation`, `CommitOutcome *CommitOutcome`, `Trace ExecutionTrace` | 若 `len(RuleViolations) > 0`，`CommitOutcome` 必为 `nil` 且写调用数为 0 |
| `DryRunResult` | `Output Value`, `RuleViolations []RuleViolation`, `PlannedCommit *PlannedCommit`, `Trace ExecutionTrace` | 硬保证 `Trace.WriteCalls == 0` |
