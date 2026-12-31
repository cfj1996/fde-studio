# Contract: FlowLang v1 Go Public API, Host SPI & Cross-Language Protocol

**Feature**: `010-flowlang-declarative-engine` | **Module**: `github.com/cfj1996/flowlang`（目录 `flowlang/go/`）

> 独立 Go Module，零第三方依赖（仅 Go 1.25 标准库），支持原生 Go 与 WASM（`wasip1`/`js`）编译，零数据库/文件系统直连，零 `fde-studio` 业务包依赖。

---

## 1. 解析 API（Parse）

```go
func ParseAPI(filename, src string) (*APIFile, []Diagnostic)
func ParseFlow(filename, src string) (*FlowFile, []Diagnostic)
func ParseExpr(filename, src string) (Expr, []Diagnostic)
```

---

## 2. 目录构建与静态校验 API（Check / Validate）

```go
func BuildCatalog(files ...*APIFile) (EndpointCatalog, []Diagnostic)

type CheckOptions struct {
    Catalog      EndpointCatalog    // 必填（或由 SourceLoader 解析 import 合并）
    SourceLoader SourceLoader       // 解析 import 路径（内核绝不直接调 os.ReadFile）
    Policy       *CheckPolicy       // nil 时自动使用 DefaultCheckPolicy()；非 nil 时调用 Validate() 严拒 <=0 上限
    Builtins     BuiltinRegistry    // 可选：宿主注册扩展纯函数
    Annotations  AnnotationRegistry // 可选：宿主注册扩展注解白名单
}

type StaticEnv map[string]*Type

type ExprCheckOptions struct {
    Policy   *CheckPolicy    // nil 时自动使用 DefaultCheckPolicy()
    Builtins BuiltinRegistry // 可选：宿主扩展纯函数
}

func CheckFlow(file *FlowFile, opts CheckOptions) (*CheckedFlow, []Diagnostic)
func CheckExpr(expr Expr, env StaticEnv, expected *Type, opts ExprCheckOptions) (*CheckedExpr, []Diagnostic)
```

---

## 3. 静态识别与审核还原 API（Inspect / Plan）

```go
// 零网络请求还原机器可审执行计划
func BuildExecutionPlan(cf *CheckedFlow) (*ExecutionPlan, error)

// 静态提取依赖端点、特性清单（engine.features）、敏感字段与权限注解
func InspectDependencies(cf *CheckedFlow) DependencySummary
```

---

## 4. 编译与跨端规范化 IR API（Compile / IR）

```go
func CompileFlow(filename, src string, opts CheckOptions) (*CompiledFlow, []Diagnostic)
func CompileExpr(filename, src string, env StaticEnv, expected *Type, opts ExprCheckOptions) (*CompiledExpr, []Diagnostic)

// 规范化 FlowIR（RFC 8785 JCS JSON）与跨文件闭包摘要
func (c *CompiledFlow) Plan() *ExecutionPlan
func (c *CompiledFlow) MarshalJCS() ([]byte, error)
func (c *CompiledFlow) Digest() string
func LoadCompiledIR(irJSON []byte, catalog EndpointCatalog, policy *CheckPolicy) (*CompiledFlow, error)
```

---

## 5. 运行时执行 API（Run / DryRun / EvalExpr）

```go
type Principal struct {
    TenantID  string
    UserID    string
    SessionID string
    Extra     map[string]any
}

type RunRequest struct {
    Principal Principal
    Inputs    map[string]any
    Meta      map[string]any // 如宿主确认令牌等不透明透传给 CommitGate
}

func NewRuntime(cfg RuntimeConfig) (*Runtime, error)

// 完整执行（DAG 并行、paginate、for_each_batch、rules 全量校验、CommitGate 放行后 commit）
func (r *Runtime) Run(ctx context.Context, flow *CompiledFlow, req RunRequest) (*RunResult, error)

// 演练模式：仅执行只读 fetch + rules + commit 参数预览，硬保证零写请求发出
func (r *Runtime) DryRun(ctx context.Context, flow *CompiledFlow, req RunRequest) (*DryRunResult, error)

// 独立单句纯表达式求值（带 ctx 墙钟超时 + StepBudget，并发安全）
func (r *Runtime) EvalExpr(ctx context.Context, expr *CompiledExpr, vars map[string]any) (Value, error)
```

---

## 6. 平台配置契约（CheckPolicy & RuntimeConfig — 安全非零默认）

```go
type RoundingMode string
const (
    RoundHalfUp   RoundingMode = "half_up"   // 默认：商业四舍五入
    RoundHalfEven RoundingMode = "half_even" // 可选：银行家舍入
)

type TaintMode string
const (
    TaintBlock TaintMode = "block" // 默认：未脱敏敏感字段暴露阻断发布
    TaintWarn  TaintMode = "warn"  // 可选：仅输出强审告警
)

type CheckPolicy struct {
    MaxReadCalls     int          // 默认 30；Validate() 严拒 <=0
    MaxWriteCalls    int          // 默认 1；Validate() 严拒 <=0
    MaxASTNodes      int          // 默认 2000；Validate() 严拒 <=0
    MaxExprDepth     int          // 默认 64；Validate() 严拒 <=0
    MaxFnCallDepth   int          // 默认 8；Validate() 严拒 <=0
    DecimalDivScale  int32        // 默认 8；Validate() 严拒 <1 或 >34
    DecimalRounding  RoundingMode // 默认 RoundHalfUp
    TaintPolicy      TaintMode    // 默认 TaintBlock
    RequireDocs      bool         // 默认 false（公开环境可开启要求 /// 文档）
}
func DefaultCheckPolicy() CheckPolicy
func (p CheckPolicy) Validate() error

// RuntimeLimits 全部资源上限由指针承载：RuntimeConfig.Limits == nil 时采用 DefaultRuntimeLimits()；
// 非 nil 时 Validate() 严拒任何 <=0 上限，彻底消除 Go 零值二义性。
type RuntimeLimits struct {
    MaxRowsPerStage       int           // 默认 5000
    MaxAttachFanoutPerRow int           // 默认 200
    MaxMemoryBytes        int64         // 默认 16 MiB
    MaxEvalSteps          int64         // 默认 100000
    MaxWallTime           time.Duration // 默认 30s
    MaxExprWallTime       time.Duration // 默认 50ms
}
func DefaultRuntimeLimits() RuntimeLimits
func (l RuntimeLimits) Validate() error

type RuntimeConfig struct {
    Transport  Transport       // 非纯 EvalExpr 模式下必填（Run/DryRun 缺省时 Fail-Fast）
    CommitGate CommitGate      // 未注入时对任意 commit 默认 fail-closed 硬拒绝
    AuditSink  AuditSink       // 可选；写提交若配置且落盘失败则 fail-closed
    Builtins   BuiltinRegistry // 可选：宿主受控纯函数扩展
    Limits     *RuntimeLimits  // nil 时自动用 DefaultRuntimeLimits()；非 nil 严拒 <=0
}
func DefaultRuntimeConfig() RuntimeConfig
```

---

## 7. 宿主解耦 SPI 接口（内核 0 感知具体宿主）

```go
type SourceLoader interface {
    Load(importPath string) (filename string, src string, err error)
}

type EndpointCatalog interface {
    LookupEndpoint(id string) (*EndpointSpec, bool)
    LookupType(name string) (*ObjectType, bool)
}

type TransportRequest struct {
    Principal  Principal
    Endpoint   *EndpointSpec
    Params     map[string]Value
    Page       int    // >= 1（分页请求）
    PageSize   int
    Cursor     string
}

type TransportResponse struct {
    Data       Value  // 解码后的领域值（列表或对象）
    Total      *int64 // 可选总条数（分页）
    HasMore    bool
    NextCursor string
}

type Transport interface {
    Invoke(ctx context.Context, req TransportRequest) (*TransportResponse, error)
}

type CommitGateRequest struct {
    Principal  Principal
    FlowName   string
    IRDigest   string
    EndpointID string
    Payload    map[string]Value
    Meta       map[string]any
}

type CommitGate interface {
    // 返回 nil 放行；返回非 nil 错误则硬阻断且零写请求发出
    AuthorizeCommit(ctx context.Context, req CommitGateRequest) error
}

type AuditEvent struct {
    Phase      string           // "write_intent" | "write_result"
    Principal  Principal
    FlowName   string
    IRDigest   string
    EndpointID string
    Status     string           // "pending" | "succeeded" | "failed" | "denied"
    Error      string
    Timestamp  time.Time
}

type AuditSink interface {
    Record(ctx context.Context, event AuditEvent) error
}

type BuiltinRegistry interface {
    Lookup(name string) (BuiltinFunc, bool)
}

type AnnotationRegistry interface {
    Lookup(name string) (AnnotationDef, bool)
}
```

---

## 8. 标准化诊断错误码（精选核心集）

| 错误码 | 触发场景 |
| --- | --- |
| `E_SYNTAX_UNEXPECTED` | 词法/语法错误（缺括号、未知块名、非法字面量、非法过程式关键字） |
| `E_IMPORT_INVALID` | 路径穿越 `..`、绝对路径、未知导入或导入解析失败 |
| `E_SYMBOL_UNDEFINED` | 引用未声明的 `input` / `fetch` / `view` / `fn` / 字段或命名空间遮蔽 |
| `E_CYCLE_DAG` / `E_CYCLE_FN` | `fetch` 依赖成环或 `fn` 直接/间接递归成环 |
| `E_TYPE_MISMATCH` | 运算符、函数入参、接口入参、`attach` 键或 `rules.check` 类型不匹配 |
| `E_NULLABLE_ASSIGN` / `E_NULLABLE_DEREF` | `T?` 传入必选 `T` 或未缩窄直接 `.field` 取值 |
| `E_ANN_UNKNOWN` / `E_ANN_TYPE` | 未注册 `@annotation` 或注解目标/参数类型不合法 |
| `E_SEC_EFFECT` | `fetch` 调用非 `read` 端点或写操作进入分页/批处理 |
| `E_SEC_TAINT_EXPOSED` | `@pii` / `@confidential` 字段未经 `omit` / `mask*` 暴露至输出或错误文案 |
| `E_BUDGET_UNBOUNDED` / `E_BUDGET_EXCEEDED` | 缺 `max_pages`/`max_batches` 或静态最坏调用/AST/深度超出 `CheckPolicy` |
| `W_DEPRECATED` / `W_DYNAMIC_ANY` | 引用 `@deprecated` 声明或老接口 `any` 字段降级为运行期校验 |

---

## 9. 跨语言 JSON Protocol Envelope（`protocol.go` — 面向 WASM / Node / Rust / CLI 桥接）

为避免未来接 Node / TypeScript / Rust 时立即重写多套编译器，内核暴露单一无状态 JSON 调度函数，可直接挂到 WASM export、C-ABI FFI 或 stdio CLI：

```go
type ProtocolRequest struct {
    Version string          `json:"version"` // "v1"
    Method  string          `json:"method"`  // "parse_api" | "parse_flow" | "check_flow" | "plan" | "compile_flow" | "eval_expr"
    Params  json.RawMessage `json:"params"`
}

type ProtocolResponse struct {
    Version     string       `json:"version"`
    OK          bool         `json:"ok"`
    Result      any          `json:"result,omitempty"`
    Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
    Error       string       `json:"error,omitempty"`
}

// 纯函数无状态 JSON 调度入口（零系统调用，天然支持 GOOS=wasip1/js GOARCH=wasm）
func HandleProtocolJSON(reqJSON []byte) []byte
```

> 所有 `Decimal` 在 JSON 协议层采用精确十进制字符串序列化；`Span` 同时输出 `byte_offset`、`line`/`col`（Unicode 码点）与 `utf16_col`（Node/TS/LSP 直接消费）。
