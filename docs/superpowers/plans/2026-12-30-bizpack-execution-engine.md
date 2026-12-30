# 会话草稿与执行引擎（`hub/pkg/engine`）实现计划（子计划 2/6）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 基于已落地的 `hub/pkg/bizpack` 纯领域库，实现 BizPack v0.2 运行态核心引擎 `hub/pkg/engine`：权限与熔断裁剪、受限 CEL 求值、出站 HTTP 沙箱与入模脱敏、独立 OSS 上传与动态字典、`prepare` 上下文消歧、`SessionPlanDraft`（A2UI 单块唤起、多块动态合表与无 UI 降级问答）、会话流权威差异确认与一次性 `confirm_token`、`read_modify_write` 全量防置空提交、回读重试、两阶段 `WRITE_INTENT` 审计、漂移自动停用，以及离线样本/在线夹具测试执行器。

**Architecture:** 新建独立 Go 包 `hub/pkg/engine`（只依赖 `hub/pkg/bizpack`、`cel-go` 与 Go 标准库，零 DB 依赖，通过 `AuditSink`、`KillSwitch`、`TokenProvider`、`DraftStore`、`ConfirmStore` 接口解耦存储与控制面，内存默认实现仅用于单测与 Studio 本地试跑，子计划 4 Hub 注入 PostgreSQL/Redis 生产实现）。严格贯彻「会话是唯一主线，A2UI 表单只改草稿不直写，保存门禁唯一收口在会话流确认按钮」。

**Tech Stack:** Go 1.25（`hub/go.mod`）、`github.com/cfj1996/fde-studio/hub/pkg/bizpack`、`github.com/google/cel-go`、Go 标准库（`net/http`、`net`、`crypto/hmac`、`crypto/sha256`、`mime/multipart`、`testing`、`net/http/httptest`）。

**Spec:**
- 协议规范：`docs/superpowers/specs/2026-12-30-bizpack-protocol-v0.2.md`（§3–§6）
- 总体设计：`docs/superpowers/specs/2026-12-30-studio-business-network-design.md`（§8、§10、§14、D21–D26）
- 上游依赖：`hub/pkg/bizpack`（已合入 `main` @ `14d8b6f`）

---

## Global Constraints

- 非测试 `.go` 文件 ≤ 500 行，单函数 ≤ 80 行；交付前运行 `bash scripts/check-file-size.sh hub/pkg/engine`。
- `hub/pkg/engine` 禁止 import `database/sql` 或 `hub/internal/*`（保持纯运行时领域引擎，持久化与控制面通过接口注入）。
- **默认拒绝与读写隔离**：未声明或缺失 `permission_keys` 的操作不可见、不可执行；熔断设为 `readonly` 时在请求执行器层拦截一切 `effect != "read"` 请求；`prepare`/`readback`/`value_set`/`upload.presign` 仅允许 `effect == "read"`。
- **A2UI 表单绝不直写**：表单操作与对话口述只能通过 `PatchDraft` 修改同一份版本化 `SessionPlanDraft`；只有携带服务端签发一次性 `confirm_token` 的 `ConfirmAndExecute` 才能触发 `commit`；草稿任何变更自动使旧 `confirm_token` 失效。
- **零信任出站与防泄漏**：出站请求禁自动重定向、强制 `Dialer.Control` 校验真实解析 IP 阻断内网/回环/元数据（单测与显式白名单测试环境除外）、单响应流 ≤ `limits.max_response_bytes`（默认 2 MiB）、OSS 上传剥离业务平台 `Authorization: Bearer` 头、`upload_url` 绝不进入返回/模型/审计、按 `object.fields[].sensitivity` 递归脱敏且 `opaque_to_llm` 字段不进模型摘要。
- **两阶段审计 fail-closed**：执行任何写提交前必须先落盘 `WRITE_INTENT`，`AuditSink.WriteIntent` 返回错误时硬阻断写调用。
- **精确金额与非变异**：所有金额比较经 `bizpack.Decimal` 走 CEL，严禁经 `float64`；`read_modify_write` 必须深拷贝原始全量 DTO，未改字段 100% 原样透传。
- 测试使用标准库 `testing` 与 `net/http/httptest`，运行命令：`cd hub && go test -race -count=1 ./pkg/engine/...`。

## Review Focus

1. **A2UI 表单绕过与重放**：调用方拿过期/已消费的 `confirm_token`，或改完表单草稿字段后仍用旧 `confirm_token` 点击确认，或尝试口头文字不带 token 触发写入 → `ConfirmAndExecute` 必须硬拒绝且零上游写请求发出（Task 6 `TestConfirmTokenSingleUseAndRevisionInvalidation`）。
2. **场景 2 跨块前向绑定与双源规则**：一步「创建商品基本信息 + 设置等级价格」合表时，`product_id` 尚不存在（`$pending`）且 `prepare` 跳过；若等级价高于上半张表单刚填的原价，草稿实时校验必须当场拦截；修正后提交必须先建商品拿 `product_id` 再传给等级价步骤（Task 5 `TestDraftScenario2MultiSectionComposeAndDualSourceRule`、Task 8 `TestEndToEndScenario1AndScenario2WithMockKP`）。
3. **老后台全量覆盖置空与并发覆盖**：`read_modify_write` 仅修改 `levelPrices` 或 `tagIdLst` 时，老后台若把未传字段置空，引擎必须原样透传 50KB `detail_html` 与 `images` 且通过 `preserve_assert` 回读校验；若确认后、提交前老后台 `version` 已被他人修改，`precheck` 必须阻断写入报 `conflict`（Task 7 `TestReadModifyWritePreservesOpaqueAndPrecheckBlocksStale`）。
4. **出站 SSRF、响应炸弹与 OSS Token 泄露**：`path_params` 传入 `../admin` / `%2f` / `;jsessionid=`、上游 302 重定向到 `169.254.169.254`、响应体超 2 MiB、或 `post_policy` 上传把业务平台 `Bearer` token 泄漏给第三方 OSS 桶 → 出站沙箱全部硬拦截（Task 2 `TestHTTPSandboxSSRFRedirectAndResponseLimit`、Task 3 `TestUploadStripsBearerAndChecksMagicBytes`）。
5. **非幂等超时与 `WRITE_INTENT` 审计失败**：写请求超时（`idempotency.mode == "none"`）或 `readback` 重试耗尽仍不一致 → 立即标记 `UNKNOWN_OUTCOME`、阻断后续多块步骤且绝不自动重试写；`AuditSink.WriteIntent` 失败 → 零写请求发出（Task 7 `TestWriteIntentFailClosedAndUnknownOutcomeStops`）。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `hub/pkg/engine/config.go` | `RuntimeConfig`、环境变量绑定、`Principal`、控制面接口（`TokenProvider`/`KillSwitch`/`AuditSink`/`DriftReporter`） |
| `hub/pkg/engine/eval.go` | 受限 CEL 求值器（`ContextEval` 墙钟超时 + `CostLimit` + LRU 编译缓存 + 宏展开复用） |
| `hub/pkg/engine/catalog.go` | 权限 key 缓存裁剪、熔断/停用过滤、百级操作渐进披露检索目录 |
| `hub/pkg/engine/http_sandbox.go` | 出站 HTTP 安全传输（受控 `{slot}` 路径编码、禁重定向、DNS IP 沙箱、流式响应上限） |
| `hub/pkg/engine/request_exec.go` | `Request` 执行器（包络/6 类错误分类、分页 clamp、`omit_if_null`、`Codec/Mapping`、`keep_raw`、DLP 脱敏与 LLM 16KB/20 行裁剪） |
| `hub/pkg/engine/upload.go` | 独立上传通道（`multipart_proxy`/`presigned_put`/`post_policy`、魔数校验、剥离 Bearer 头、域名白名单） |
| `hub/pkg/engine/value_set.go` | 远程动态字典 `value_set` 带 TTL 缓存拉取 |
| `hub/pkg/engine/context.go` | `SessionContext`（焦点对象栈、多包命名空间、TTL 时效、`x-from-context` 解析） |
| `hub/pkg/engine/prepare.go` | `prepare` 只读执行、`select` 精确消歧（`on_empty`/`on_ambiguous`）、只读操作执行与状态驱动 `recommend` |
| `hub/pkg/engine/draft.go` | `SessionPlanDraft`（单块/多块草稿状态机、字段/单元格级 `PatchDraft`、双源 CEL 校验、UI 降级逐项问答） |
| `hub/pkg/engine/a2ui.go` | A2UI 表单块默认推导（`extends: auto`）、`ui_section` 覆写与多块动态合表投影（含 `x-from-upstream` 隐藏） |
| `hub/pkg/engine/confirm.go` | 会话流权威差异生成（`null -> 未设置/未核实`、高风险高亮）与一次性 HMAC `confirm_token` 签发/CAS 消费 |
| `hub/pkg/engine/commit.go` | `ConfirmAndExecute`、多块拓扑/同 `merge_group` 合并执行、步级派生幂等键、`precheck`、`readback` 退避重试与漂移自动停用 |
| `hub/pkg/engine/read_modify_write.go` | 全量原始 DTO 深拷贝、路径/按键 `patch` 合并与 `preserve_assert` 防置空哨兵 |
| `hub/pkg/engine/audit.go` | 两阶段审计事件结构（`WRITE_INTENT` / `WRITE_RESULT` / `READBACK`）与敏感入参脱敏摘要 |
| `hub/pkg/engine/runner_offline.go` | `tests/samples/*.json` 离线样本校验执行器 |
| `hub/pkg/engine/runner_fixture.go` | `tests/fixtures.yaml` 在线测试夹具执行器（`setup`/`teardown`/`overwrite_regression`/`legacy_validation_gap`） |

---

### Task 1: 运行时配置、受限 CEL 求值器与权限/熔断操作裁剪

**Files:**
- Create: `hub/pkg/engine/config.go`, `hub/pkg/engine/eval.go`, `hub/pkg/engine/catalog.go`
- Test: `hub/pkg/engine/catalog_test.go`

**Interfaces:**
- Consumes: `bizpack.Pack`, `bizpack.NewCELEnv`, `bizpack.ExpandMacros`, `bizpack.ComputeDigests`
- Produces:

```go
type Principal struct {
    TenantID     string
    FDEUserID    string
    UpstreamUser string
    SessionID    string
    PolicyEpoch  int64
}

type KillSwitchMode string
const (
    KillSwitchNone     KillSwitchMode = ""
    KillSwitchReadOnly KillSwitchMode = "readonly"
    KillSwitchDisabled KillSwitchMode = "disabled"
)

type KillSwitch interface {
    Check(ctx context.Context, tenantID, packID, opID string) KillSwitchMode
}

type TokenProvider interface {
    AccessToken(ctx context.Context, p Principal, packID string) (string, error)
}

type DriftReporter interface {
    ReportDrift(ctx context.Context, tenantID, packID, opID, reason string)
}

type RuntimeConfig struct {
    BaseURL            string
    AllowedHosts       []string          // 额外允许的上传/对象存储主机白名单
    AllowPrivateNet    bool              // 生产默认 false；仅受控测试环境显式开启
    ConfirmSecret      []byte            // >= 32 字节 HMAC 密钥，用于 confirm_token 与步级幂等键
    CELTimeout         time.Duration     // 默认 50ms
    CELCostLimit       uint64            // 默认 100000
    HTTPTimeout        time.Duration     // 默认 15s
    DriftTripThreshold int               // 连续漂移次数达阈值自动停用，默认 3
    Tokens             TokenProvider
    KillSwitch         KillSwitch
    Audit              AuditSink
    Drift              DriftReporter
    Now                func() time.Time
}

type CELEvaluator struct{ /* LRU 编译缓存 + bizpack 宏展开 + ContextEval 超时 */ }
func NewCELEvaluator(p *bizpack.Pack, timeout time.Duration, costLimit uint64) (*CELEvaluator, error)
func (e *CELEvaluator) Eval(ctx context.Context, rawExpr string, vars map[string]any) (any, error)
func (e *CELEvaluator) EvalBool(ctx context.Context, rawExpr string, vars map[string]any) (bool, error)

type OperationSummary struct {
    PackID, ID, Object, Role, Aspect, Domain, Title, WhenToUse, WhenNotToUse string
    IsWrite                                                                   bool
}
type Catalog struct{ /* 权限裁剪 + 熔断/停用过滤 + 渐进披露检索 */ }
func NewCatalog(p *bizpack.Pack, digests bizpack.Digests, ks KillSwitch) *Catalog
func (c *Catalog) VisibleOperations(ctx context.Context, p Principal, permKeys []string) []OperationSummary
func (c *Catalog) Search(ctx context.Context, p Principal, permKeys []string, domain, query string, topK int) []OperationSummary
```

- [ ] **Step 1: 写失败测试** (`catalog_test.go`)

```go
func TestCELEvaluatorTimeoutCostAndCache(t *testing.T)       // 精确 decimal 比较通过；超 CostLimit 或 canceled context 返回 error；LRU 缓存上限不 OOM
func TestCatalogPermissionAndKillSwitchPruning(t *testing.T) // 仅持 ["product:create"] 只能看到 create_basic，看不到 set_level_price / set_tags；readonly 熔断隐藏写操作保留读操作；disabled 熔断全隐藏；exposure: internal_only 永不暴露
func TestCatalogProgressiveSearchAndMultiPackID(t *testing.T)// 按 domain / 关键词 / intents.phrases 命中 Top-K，排除 not_for 干扰，输出含 PackID
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestCELEvaluator|TestCatalog' -v`
- [ ] **Step 3: 实现 `config.go`、`eval.go`、`catalog.go`**
- [ ] **Step 4: 运行确认通过** — 同 Step 2，PASS。
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 运行时配置、受限 CEL 求值器与权限熔断裁剪"`

---

### Task 2: 出站 HTTP 沙箱、请求执行器、双向映射与入模 DLP 脱敏

**Files:**
- Create: `hub/pkg/engine/http_sandbox.go`, `hub/pkg/engine/request_exec.go`
- Test: `hub/pkg/engine/request_exec_test.go`

**Interfaces:**
- Consumes: Task 1 `RuntimeConfig`, `CELEvaluator`, `bizpack.Registry`, `bizpack.Request`
- Produces:

```go
type ErrorCategory string
const (
    ErrAuthExpired      ErrorCategory = "auth_expired"
    ErrPermissionDenied ErrorCategory = "permission_denied"
    ErrConflict         ErrorCategory = "conflict"
    ErrValidationFailed ErrorCategory = "validation_failed"
    ErrRateLimited      ErrorCategory = "rate_limited"
    ErrUpstream         ErrorCategory = "retryable_upstream"
    ErrSchemaDrift      ErrorCategory = "schema_drift"
)

type UpstreamError struct {
    Category  ErrorCategory
    Retryable bool
    Status    int
    Message   string
}
func (e *UpstreamError) Error() string

type RequestResult struct {
    Data       any            // 经 Mapping/Codec 解码后的领域态数据
    Raw        map[string]any // 仅当 Response.KeepRaw == true 时保留深拷贝原始 JSON
    Total      *int64         // 分页接口总条数
    LLMPreview any            // 经 sensitivity 脱敏 + opaque_to_llm 省略 + 16KB/20行裁剪后的安全入模视图
}

type RequestExecutor struct{ /* 出站沙箱 + 编解码 + 脱敏 */ }
func NewRequestExecutor(p *bizpack.Pack, cfg RuntimeConfig, eval *CELEvaluator) (*RequestExecutor, error)
func (r *RequestExecutor) Execute(ctx context.Context, p Principal, reqID string, params map[string]any, envCtx map[string]any, idempotencyKey string) (*RequestResult, error)
func (r *RequestExecutor) FetchPermissionKeys(ctx context.Context, p Principal) (upstreamUserID string, keys []string, err error)
```

安全细节：
- `path_params` 逐槽硬拒 `/`, `\`, `..`, `%`, `;`, `?`, `#` 与控制/空白字符后再做 RFC3986 单段编码；校验拼接后 `URL.Host` 与 `BaseURL` 严格一致；
- `http.Client.CheckRedirect` 硬返错误禁自动跳转；默认 `Dialer.Control` 校验真实解析 IP 阻断 loopback/link-local/metadata/RFC1918/ULA（`AllowPrivateNet: true` 时跳过，专供测试）；
- `io.LimitReader(resp.Body, maxRespBytes+1)` 拦截超限响应体；
- 请求层自动注入 `headers_profile` 与 `shared.context_params` 声明的上下文头，并硬拒 `Host`/`Authorization`/`Cookie`/`Transfer-Encoding`/`Content-Length` 被业务声明覆盖；
- 分页参数按 `min(inputSize, pagination.MaxSize, limits.QueryPageMax)` 强制封顶；
- 递归 DLP 脱敏同时处理 `map[string]any`、`[]any`、`[]map[string]any` 叶子与嵌套字段（根治旧 `ApplyDLP` 漏脱敏问题）：`sensitivity: confidential|pii` 掩码为 `"***"`、`opaque_to_llm: true` 替换为 `"[opaque: N bytes]"`，总序列化体积严格 ≤ `limits.LLMMaxBytes`（默认 16384）。

- [ ] **Step 1: 写失败测试** (`request_exec_test.go`)

```go
func TestHTTPSandboxSSRFRedirectAndResponseLimit(t *testing.T) // 1) path_params 传 "../reset" / "%2f" / "1;jsessionid=x" 拦截；2) 上游 302 跳转拦截；3) 默认 AllowPrivateNet=false 阻断 127.0.0.1；4) 响应体 >2MB 拦截
func TestRequestExecutorSearchCodecMappingAndDLP(t *testing.T) // httptest 模拟 POST /admin/product/page 返回 prod_id 雪花串、min_prc:19900、cost_prc:5000、detail_html(50KB)、sale_sts:1 -> Data 准确解码为 price:"199.00", status:"on_sale"；LLMPreview 中 cost_price 掩码 "***"、detail_html 折叠为 opaque 摘要、总字节 <= 16KB；pageSize=9999 被 clamp 至 100
func TestRequestExecutorEnvelopeErrorsAndReadOnlyKillSwitch(t *testing.T) // 业务 code=401 -> ErrAuthExpired；code=409 -> ErrConflict；502 HTML 页不炸 CEL 报 ErrUpstream(Retryable=true)；KillSwitchReadOnly 拦截 effect:write 请求
func TestFetchPermissionKeys(t *testing.T) // 调 mall.auth.permission_keys 返回 user_id 与 permission_keys
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestHTTPSandbox|TestRequestExecutor|TestFetchPermissionKeys' -v`
- [ ] **Step 3: 实现 `http_sandbox.go` 与 `request_exec.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 出站 HTTP 沙箱、请求执行器与递归入模 DLP 脱敏"`

---

### Task 3: 独立上传通道与远程动态字典（`upload_channel` / `value_set`）

**Files:**
- Create: `hub/pkg/engine/upload.go`, `hub/pkg/engine/value_set.go`
- Test: `hub/pkg/engine/upload_valueset_test.go`

**Interfaces:**
- Consumes: Task 2 `RequestExecutor`, `http_sandbox.go`
- Produces:

```go
type UploadInput struct {
    Filename string
    Data     []byte // 流式读取前先校验 <= channel.MaxMB
}
type UploadedAsset struct {
    AssetID   string `json:"asset_id"`
    ObjectURL string `json:"url"`
    MIMEType  string `json:"mime_type"`
    SizeBytes int64  `json:"size_bytes"`
}
func (r *RequestExecutor) UploadAsset(ctx context.Context, p Principal, channelID string, in UploadInput, envCtx map[string]any) (*UploadedAsset, error)

type ValueSetOption struct {
    Value string `json:"value"`
    Label string `json:"label"`
}
type ValueSetCache struct{ /* 按 (tenantID, valueSetID) 带 TTL 缓存 */ }
func NewValueSetCache(p *bizpack.Pack, exec *RequestExecutor, now func() time.Time) *ValueSetCache
func (v *ValueSetCache) Options(ctx context.Context, p Principal, valueSetID string, envCtx map[string]any) ([]ValueSetOption, error)
```

安全硬规则：
- 使用 `http.DetectContentType` + 文件头魔数校验真实 MIME（拒绝把 `<svg><script>` 伪装为 `image/png` 上传）；
- 校验 `presign` 返回的上传目标 URL 必须为 `https:`（仅 `AllowPrivateNet` 测试允许 `http:`）且 Host 命中 `RuntimeConfig.AllowedHosts` 白名单；
- 发往外部 OSS 的 `presigned_put` / `post_policy` 请求**严禁携带**业务平台 `Authorization: Bearer` 头；兼容 `200`/`204` 空响应体并按 `object_url_expr` 拼接公开对象 URL；
- `value_set` 强制验证 `load_request` 为 `effect == "read"`，缓存按 `(tenantID, upstreamUserID, valueSetID)` 隔离防止跨租户/跨权限串字典。

- [ ] **Step 1: 写失败测试** (`upload_valueset_test.go`)

```go
func TestUploadStripsBearerAndChecksMagicBytes(t *testing.T) // 1) post_policy 204 空响应成功拼出 object_url 且确认 OSS 端收到空 Authorization 头；2) 伪造 .png 实为 <svg> 字节被拒；3) 超 MaxMB 被拒；4) 未命中 AllowedHosts 的上传 URL 被拒
func TestUploadMultipartAndPresignedPut(t *testing.T)        // 覆盖 multipart_proxy 与 presigned_put 两种通道
func TestValueSetCacheTTLAndTenantIsolation(t *testing.T)    // 调 mall.product_tags 命中 TTL 缓存不重复打上游；TTL 过期后刷新；不同 tenantID 隔离
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestUpload|TestValueSet' -v`
- [ ] **Step 3: 实现 `upload.go` 与 `value_set.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 独立 OSS 上传通道与租户隔离动态字典缓存"`

---

### Task 4: 焦点上下文、只读 `prepare` 精确消歧与状态驱动 `recommend`

**Files:**
- Create: `hub/pkg/engine/context.go`, `hub/pkg/engine/prepare.go`
- Test: `hub/pkg/engine/prepare_test.go`

**Interfaces:**
- Consumes: Task 1 `CELEvaluator`, Task 2 `RequestExecutor`
- Produces:

```go
type FocusItem struct {
    PackID    string         `json:"pack_id"`
    ObjectID  string         `json:"object_id"`
    Key       string         `json:"key"`
    Display   string         `json:"display"`
    Fields    map[string]any `json:"fields"`
    FetchedAt time.Time      `json:"fetched_at"`
}
type SessionContext struct {
    ActiveFocus *FocusItem  `json:"active_focus,omitempty"`
    FocusStack  []FocusItem `json:"focus_stack,omitempty"`
    EnvParams   map[string]any `json:"env_params,omitempty"` // 如 shop_id
}
func (s *SessionContext) PushFocus(item FocusItem)
func (s *SessionContext) ResolveFromContext(ref string) (any, bool) // 解析 "mall.product.id" 或 context_param

type DisambiguateCandidate struct {
    Key     string         `json:"key"`
    Display string         `json:"display"`
    Columns map[string]any `json:"columns"` // 按 object.identity.disambiguate_by 投影
}
type PrepareOutcome struct {
    Status        string                  // ready | ask | disambiguate
    Steps         map[string]any          // 各 prepare step 解码后输出
    RawSteps      map[string]map[string]any // keep_raw 原始 DTO
    Vars          map[string]any          // let / select 产出变量
    AskField      string
    AskHint       string
    Candidates    []DisambiguateCandidate // 仅 Status == "disambiguate"
}

type Recommendation struct {
    ID       string `json:"id"`
    OpID     string `json:"op_id"`
    Priority int    `json:"priority"`
    Reason   string `json:"reason"`
}

func RunPrepare(ctx context.Context, p *bizpack.Pack, exec *RequestExecutor, eval *CELEvaluator, principal Principal, op *bizpack.Operation, input map[string]any, sess *SessionContext) (*PrepareOutcome, error)
func EvaluateRecommendations(ctx context.Context, p *bizpack.Pack, eval *CELEvaluator, op *bizpack.Operation, visibleOpIDs map[string]bool, vars map[string]any) []Recommendation
```

- [ ] **Step 1: 写失败测试** (`prepare_test.go`)

```go
func TestSessionContextResolveAndMultiPackIsolation(t *testing.T) // 推入 mall.product 后 ResolveFromContext("mall.product.id") 命中；不同 pack_id 同名对象不串槽
func TestPrepareSelectDisambiguationZeroOneMany(t *testing.T)     // 1) select 命中 0 条 -> Status=="ask", AskField==on_empty.ask；2) 命中 2 条同名 SKU -> Status=="disambiguate", 返回 2 条按 disambiguate_by 投影的候选，绝不静默取 [0]；3) 命中 1 条 -> Status=="ready", Vars 绑定冻结对象
func TestPrepareSkipsWhenPendingUpstream(t *testing.T)            // set_level_price 传入 product_id="$pending" -> prepare.when 为 false，跳过 HTTP 调用直接 ready（场景 2 不死锁！）
func TestEvaluateRecommendationsFiltersPermissionAndWhen(t *testing.T) // 仅返回可见权限内且 when 为 true 的推荐，按 Priority 升序
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestSessionContext|TestPrepare|TestEvaluateRecommendations' -v`
- [ ] **Step 3: 实现 `context.go` 与 `prepare.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 焦点上下文、prepare 精确消歧与状态驱动推荐"`

---

### Task 5: `SessionPlanDraft`、A2UI 多块动态合表与无 UI 降级问答

**Files:**
- Create: `hub/pkg/engine/draft.go`, `hub/pkg/engine/a2ui.go`
- Test: `hub/pkg/engine/draft_a2ui_test.go`

**Interfaces:**
- Consumes: Task 1 `CELEvaluator`, Task 4 `SessionContext`, `RunPrepare`, `bizpack.UISection`
- Produces:

```go
type DraftStatus string
const (
    DraftEditing         DraftStatus = "editing"
    DraftAwaitingConfirm DraftStatus = "awaiting_confirm"
    DraftExecuting       DraftStatus = "executing"
    DraftCompleted       DraftStatus = "completed"
    DraftPartialFailed   DraftStatus = "partial_failed"
    DraftUnknown         DraftStatus = "unknown"
    DraftCancelled       DraftStatus = "cancelled"
)

type DraftSection struct {
    OpID         string         `json:"op_id"`
    Aspect       string         `json:"aspect"`
    Title        string         `json:"title"`
    Values       map[string]any `json:"values"`       // 已填参数（来自上下文/对话/A2UI 手填）
    UpstreamBind map[string]UpstreamRef `json:"upstream_bind,omitempty"` // 自动隐藏的前向绑定（场景 2）
    Missing      []string       `json:"missing"`      // 缺失的必填字段
    RuleErrors   []RuleError    `json:"rule_errors"`  // 实时双源 CEL 规则违背
    Prepare      *PrepareOutcome `json:"-"`           // 实查快照（场景 1 已有商品）
}

type SessionPlanDraft struct {
    ID          string         `json:"id"`
    TenantID    string         `json:"tenant_id"`
    UserID      string         `json:"user_id"`
    SessionID   string         `json:"session_id"`
    PackID      string         `json:"pack_id"`
    PackDigest  string         `json:"pack_digest"`
    Revision    int64          `json:"revision"`
    Status      DraftStatus    `json:"status"`
    Sections    []DraftSection `json:"sections"`
    Ready       bool           `json:"ready"` // 所有 Section 无 Missing、无 RuleErrors 且无待消歧项
}

type DraftPatch struct {
    SectionAspect string // 如 "basic" / "level_price"
    Field         string // 如 "price" / "items"
    CellKey       string // 可选：二维表单元格级合并键（如 "sku_1:vip"），避免手填与对话整表 409 冲突
    Value         any
}

type A2UIForm struct {
    DraftID          string          `json:"draft_id"`
    Revision         int64           `json:"revision"`
    PreferredSurface string          `json:"preferred_surface"` // 多块取最宽：hosted_view > side_panel > inline_card
    SubmitAction     string          `json:"submit_action"`     // 固定为 "finish_draft"（绝非写提交！）
    Sections         []A2UISection   `json:"sections"`
}

type FallbackPrompt struct {
    SectionAspect string
    Field         string
    Title         string
    Hint          string
    Options       []string
}

type DraftManager struct{ /* 会话草稿编排 + A2UI 投影 + 降级问答 */ }
func NewDraftManager(p *bizpack.Pack, digests bizpack.Digests, exec *RequestExecutor, eval *CELEvaluator) *DraftManager
func (m *DraftManager) OpenDraft(ctx context.Context, principal Principal, sess *SessionContext, opIDs []string, initial map[string]map[string]any) (*SessionPlanDraft, error)
func (m *DraftManager) PatchDraft(ctx context.Context, draft *SessionPlanDraft, baseRevision int64, patches []DraftPatch) error
func (m *DraftManager) ProjectA2UI(ctx context.Context, draft *SessionPlanDraft) (*A2UIForm, error)
func (m *DraftManager) NextFallbackQuestion(draft *SessionPlanDraft) *FallbackPrompt
```

核心行为（直接验证用户的场景 1 和场景 2）：
- **场景 1（分步）**：`OpenDraft(..., ["mall.product.set_level_price"], nil)` 自动从 `sess.ActiveFocus` 填入 `product_id`、跑 `prepare` 拉库中原价，识别缺失 `items`，`ProjectA2UI` 唤起单块等级价格 `table_editor`（保留 `extends: auto` 推导 + `ui_section` 覆写），用户手填或聊天发 `PatchDraft` 实时同步同一份草稿；
- **场景 2（一步合表）**：`OpenDraft(..., ["mall.product.create_basic", "mall.product.set_level_price"], nil)` 自动按 `x-from-upstream` / `requires.satisfiable_by_aspect` 拓扑排序（`basic` 在前、`level_price` 在后），把 `level_price.product_id` 设为 `$pending` 并在 `ProjectA2UI` 中**自动隐藏**，两块上下拼成**同一张 `A2UIForm`**；
- **双源 CEL 规则**：在场景 2 中把 `basic.price` 设为 `"199.00"`、`level_price.items` 设为 `[{level:"vip", price:"250.00"}]` → `r_not_exceed_base` 立即命中 `draft.basic.price` 返回 `RuleError{"r_not_exceed_base", "等级价格不能高于商品原价"}`，`draft.Ready == false`；改为 `"99.00"` 后 `draft.Ready == true`！
- **无 UI 降级**：调用 `NextFallbackQuestion(draft)` 依次按 Section 吐出缺失字段问答（如先问 `商品名称`，再问 `商品分类`，再问 `原价`，再问 `等级价格明细`），全部填齐后返回 `nil`。

- [ ] **Step 1: 写失败测试** (`draft_a2ui_test.go`)

```go
func TestDraftScenario1SingleSectionAndDualSyncPatch(t *testing.T)       // 场景 1：已有焦点商品 -> OpenDraft 缺参 -> ProjectA2UI 渲染 table_editor -> 模拟手填与对话两次 PatchDraft(含单元格级合并与 Revision 乐观锁冲突测试) -> 校验通过 Ready=true
func TestDraftScenario2MultiSectionComposeAndDualSourceRule(t *testing.T)// 场景 2：create_basic + set_level_price 拼成单张 A2UIForm -> product_id 隐藏为 upstream 绑定 -> VIP 价超草稿原价当场报 RuleError -> 修正后 Ready=true
func TestDraftUIFallbackSequentialQuestions(t *testing.T)                // UI 降级模式按 Section 逐字段提问，填齐后 NextFallbackQuestion 返回 nil
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestDraft' -v`
- [ ] **Step 3: 实现 `draft.go` 与 `a2ui.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 会话草稿、A2UI 多块动态合表与无 UI 降级问答"`

---

### Task 6: 会话流权威差异对比与一次性服务端 `confirm_token` 门禁

**Files:**
- Create: `hub/pkg/engine/confirm.go`
- Test: `hub/pkg/engine/confirm_test.go`

**Interfaces:**
- Consumes: Task 5 `SessionPlanDraft`, `bizpack.Digests`
- Produces:

```go
const UnknownValueLabel = "未设置/未核实" // null_policy 硬规范，严禁渲染为 0

type DiffRow struct {
    SectionAspect string `json:"section_aspect"`
    Field         string `json:"field"`
    Label         string `json:"label"`
    Before        string `json:"before"` // nil 时固定 UnknownValueLabel
    After         string `json:"after"`
    HighRisk      bool   `json:"high_risk"` // 如降价 >30% 或 status -> off_sale
    RiskReason    string `json:"risk_reason,omitempty"`
}

type ConfirmMessage struct {
    DraftID          string         `json:"draft_id"`
    DraftRevision    int64          `json:"draft_revision"`
    ConfirmToken     string         `json:"confirm_token"` // 服务端 HMAC 签名，仅用于会话流确认按钮
    ExpiresAt        time.Time      `json:"expires_at"`
    SummaryTitle     string         `json:"summary_title"`
    Rows             []DiffRow      `json:"rows"`
    CanonicalPayload map[string]any `json:"canonical_payload"` // 引擎权威待写参数区（脱敏后，不可被 ui 覆盖）
    HasHighRisk      bool           `json:"has_high_risk"`
}

type ConfirmStore interface {
    SavePending(ctx context.Context, rec ConfirmRecord) error
    ClaimForExecution(ctx context.Context, tokenID string) (ConfirmRecord, error) // 原子 CAS: PENDING -> EXECUTING
    MarkFinished(ctx context.Context, tokenID string, status DraftStatus) error
}
func NewMemoryConfirmStore() ConfirmStore

type ConfirmManager struct{ /* 差异生成 + HMAC 令牌签发 + 原子消费校验 */ }
func NewConfirmManager(p *bizpack.Pack, digests bizpack.Digests, secret []byte, ttl time.Duration, store ConfirmStore, now func() time.Time) (*ConfirmManager, error)
func (m *ConfirmManager) BuildConfirmMessage(ctx context.Context, principal Principal, draft *SessionPlanDraft) (*ConfirmMessage, error)
func (m *ConfirmManager) VerifyAndClaim(ctx context.Context, principal Principal, draft *SessionPlanDraft, token string, activeDigests bizpack.Digests) (*ConfirmRecord, error)
```

安全硬规则：
- `draft.Ready == false` 时 `BuildConfirmMessage` 直接拒绝；
- `ConfirmToken` 使用 HMAC-SHA256 绑定 `token_id + tenant_id + user_id + session_id + pack_digest + op_digests + pe + draft_id + draft_revision + exp`；
- 任意修改草稿后 `draft.Revision` 递增，再拿旧 `ConfirmToken` 调 `VerifyAndClaim` 立即拒绝；
- 同一 `ConfirmToken` 并发或重复提交两次：第一次原子 CAS 成功进入执行，第二次直接拒绝（防网络抖动双写）；
- 若包已升级导致目标操作的 `OperationDigests[opID]` 变化，或用户 `PolicyEpoch` 递增，或令牌过期 → 立即拒绝；
- 原值为 `nil` 的变更行 `Before` 固定为 `"未设置/未核实"`；数值型价格降幅 > 30% 或 `status` 改为 `off_sale` 自动标 `HighRisk: true`。

- [ ] **Step 1: 写失败测试** (`confirm_test.go`)

```go
func TestConfirmMessageDiffNullAndHighRisk(t *testing.T)              // Before=nil 输出 "未设置/未核实"；降价 199.00 -> 99.00 触发 HighRisk=true；含 CanonicalPayload 且敏感字段掩码
func TestConfirmTokenSingleUseAndRevisionInvalidation(t *testing.T)   // 1) 未 Ready 草稿拒签；2) PatchDraft 后旧 token 失效；3) 并发/重复消费同一 token 仅第 1 次成功；4) 过期、跨用户、pe 变更、op_digest 变更均拒绝
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestConfirm' -v`
- [ ] **Step 3: 实现 `confirm.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 会话流权威差异生成与一次性 confirm_token 门禁"`

---

### Task 7: `commit` 提交、`read_modify_write` 全量防置空、`precheck`、`readback` 重试与两阶段审计

**Files:**
- Create: `hub/pkg/engine/audit.go`, `hub/pkg/engine/read_modify_write.go`, `hub/pkg/engine/commit.go`
- Test: `hub/pkg/engine/commit_test.go`

**Interfaces:**
- Consumes: Task 1–6 全部组件
- Produces:

```go
type AuditEventKind string
const (
    AuditWriteIntent AuditEventKind = "WRITE_INTENT"
    AuditWriteResult AuditEventKind = "WRITE_RESULT"
    AuditReadback    AuditEventKind = "READBACK"
)

type AuditEvent struct {
    Kind              AuditEventKind `json:"kind"`
    Timestamp         time.Time      `json:"timestamp"`
    TenantID          string         `json:"tenant_id"`
    FDEUserID         string         `json:"fde_user_id"`
    UpstreamUserID    string         `json:"upstream_user_id"`
    SessionID         string         `json:"session_id"`
    PackID            string         `json:"pack_id"`
    PackVersion       string         `json:"pack_version"`
    PackDigest        string         `json:"pack_digest"`
    PolicyEpoch       int64          `json:"policy_epoch"`
    DraftID           string         `json:"draft_id"`
    ConfirmTokenID    string         `json:"confirm_token_id"`
    OpID              string         `json:"op_id"`
    StepID            string         `json:"step_id"`
    IdempotencyKey    string         `json:"idempotency_key"`
    SanitizedInput    map[string]any `json:"sanitized_input"`
    Status            string         `json:"status"` // intent | succeeded | failed | unknown_outcome
    ReadbackVerified  *bool          `json:"readback_verified,omitempty"`
    ErrorMessage      string         `json:"error_message,omitempty"`
}

type AuditSink interface {
    Record(ctx context.Context, ev AuditEvent) error // WRITE_INTENT 返回 error 时必须硬阻断提交！
}

type StepOutcomeStatus string
const (
    StepSucceeded      StepOutcomeStatus = "succeeded"
    StepFailedDefinite StepOutcomeStatus = "failed_definite"
    StepUnknownOutcome StepOutcomeStatus = "unknown_outcome"
    StepSkipped        StepOutcomeStatus = "skipped"
)

type StepOutcome struct {
    Aspect           string            `json:"aspect"`
    OpID             string            `json:"op_id"`
    Status           StepOutcomeStatus `json:"status"`
    Output           map[string]any    `json:"output,omitempty"`
    ReadbackVerified bool              `json:"readback_verified"`
    Error            string            `json:"error,omitempty"`
}

type ExecutionReport struct {
    DraftID         string           `json:"draft_id"`
    Status          DraftStatus      `json:"status"` // completed | partial_failed | unknown
    Steps           []StepOutcome    `json:"steps"`
    Recommendations []Recommendation `json:"recommendations,omitempty"`
}

type Executor struct{ /* 完整引擎编排：ConfirmAndExecute */ }
func NewExecutor(p *bizpack.Pack, cfg RuntimeConfig, confirmStore ConfirmStore) (*Executor, error)
func (e *Executor) ConfirmAndExecute(ctx context.Context, principal Principal, sess *SessionContext, draft *SessionPlanDraft, confirmToken string, currentPermKeys []string) (*ExecutionReport, error)
```

关键细节：
- `read_modify_write`：基于 `prepare` 的 `keep_raw`（或当该块紧跟 `create_basic` 新建执行时，现拉一次 `load_step`/`load_call` 的 `raw_detail`）深拷贝整个原始 JSON，按 `Commit.Patch` 逐条做路径设置或按 `merge_by` CEL 键合并数组，其余字段（包括 50KB `detail_html` 与 `images`）100% 透传；若配置了 `optimistic_lock.field`，在 `precheck` 重拉时校验该字段（如 `version`）与确认快照一致，不一致立即阻断报 `conflict`！
- `readback`：按 `retry.max_attempts` 与 `backoff_ms` 退避重试（仅 `effect: read`），同时检查 `readback.expect` 和 `commit.preserve_assert`（比对写前与写后每个哨兵表达式结果相等，发现被老后台误清空立刻标 `StepUnknownOutcome` 并中止后续步骤！）；
- 连续漂移自动停用：当单操作连续出现 `DriftTripThreshold` 次 `ErrSchemaDrift`（404 / envelope 解析失败 / 必填响应字段缺失），自动调用 `DriftReporter.ReportDrift` 并在引擎内存熔断表中停用该操作。

- [ ] **Step 1: 写失败测试** (`commit_test.go`)

```go
func TestReadModifyWritePreservesOpaqueAndPrecheckBlocksStale(t *testing.T) // 1) 改等级价/标签时 50KB detail_html 与 3 张 images 100% 原样回传并通过 preserve_assert；2) 模拟老后台误清空 images -> preserve_assert 捕获并标 StepUnknownOutcome；3) 确认后 version 变更 -> precheck 阻断写请求，零写调用发出
func TestWriteIntentFailClosedAndUnknownOutcomeStops(t *testing.T)           // 1) AuditSink 写 WRITE_INTENT 失败 -> 硬阻断零写请求；2) 多块执行第 1 步写超时(idempotency=none) -> 第 1 步置 StepUnknownOutcome、第 2 步 StepSkipped、绝不重试写；3) readback 第 1 次主从延迟旧值、第 2 次重试命中新值 -> Succeeded
func TestDerivedIdempotencyKeysAndDriftAutoDisable(t *testing.T)             // 多步派生不同幂等键互不碰撞；连续 3 次 404/结构漂移触发 ReportDrift 回调并自动停用操作
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestReadModifyWrite|TestWriteIntent|TestDerivedIdempotency' -v`
- [ ] **Step 3: 实现 `audit.go`、`read_modify_write.go`、`commit.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): read_modify_write 防置空、precheck、回读重试与两阶段审计"`

---

### Task 8: 离线样本执行器、在线夹具执行器与场景 1/2 端到端闭环测试

**Files:**
- Create: `hub/pkg/engine/runner_offline.go`, `hub/pkg/engine/runner_fixture.go`
- Test: `hub/pkg/engine/e2e_kp_mall_test.go`

**Interfaces:**
- Consumes: Task 1–7 全部组件
- Produces:

```go
type OfflineSample struct {
    Name          string         `yaml:"name"`
    RequestID     string         `yaml:"request_id"`
    Status        int            `yaml:"status"`
    Headers       map[string]string `yaml:"headers,omitempty"`
    RawBody       string         `yaml:"raw_body"`
    ExpectDecoded map[string]any `yaml:"expect_decoded,omitempty"`
    ExpectError   string         `yaml:"expect_error,omitempty"` // 对应 ErrorCategory
}
type SampleResult struct {
    Name   string
    Passed bool
    Error  string
}
func RunOfflineSamples(ctx context.Context, p *bizpack.Pack, samples []OfflineSample) []SampleResult

type FixtureSuite struct {
    APIVersion string        `yaml:"apiVersion"`
    Kind       string        `yaml:"kind"` // "test_suite"
    Cases      []FixtureCase `yaml:"cases"`
}
type FixtureCase struct {
    ID                  string         `yaml:"id"`
    OpID                string         `yaml:"op_id"`
    Kind                string         `yaml:"kind"` // normal | negative_rule | overwrite_regression
    RuleID              string         `yaml:"rule_id,omitempty"`
    Input               map[string]any `yaml:"input"`
    AssertUnchanged     []string       `yaml:"assert_unchanged,omitempty"`
    BypassEngineRules   bool           `yaml:"bypass_engine_rules,omitempty"` // 仅 negative_rule 探测老后台是否真校验
}
type FixtureCaseResult struct {
    ID                  string
    Status              string // passed | failed | legacy_validation_gap
    Message             string
}
func RunFixtureSuite(ctx context.Context, p *bizpack.Pack, cfg RuntimeConfig, principal Principal, suite FixtureSuite, teardown func(ctx context.Context) error) []FixtureCaseResult
```

- [ ] **Step 1: 写失败测试** (`e2e_kp_mall_test.go`)

```go
func TestOfflineSamplesDecoderAndEnvelope(t *testing.T)              // 无需网络验证 kp-mall 响应解码、分↔元、雪花 ID 与 401/409 错误映射
func TestFixtureSuiteLegacyValidationGapAndTeardown(t *testing.T)    // 1) negative_rule 探测发现老后台漏写校验意外返回 200 -> 标 status=="legacy_validation_gap"；2) 无论用例失败与否 teardown 必定执行
func TestEndToEndScenario1AndScenario2WithMockKP(t *testing.T)       // 完整加载 hub/pkg/bizpack/testdata/kp-mall + httptest 模拟真实 kp 商城（含全量覆盖保存、分↔元、50KB detail_html 防置空、version 乐观锁）：
                                                                     // 场景 1：创建商品 -> 焦点自动切到新商品 -> 说「配等级价」不给参 -> 唤起单块 A2UI 表单 -> 对话+手填改同一草稿 -> 会话差异确认 -> confirm_token 保存回读通过 + 返回下一步推荐；
                                                                     // 场景 2：说「建商品并带等级价」-> 合并单张 A2UI 表单(product_id 隐藏) -> 填 VIP 价高于草稿原价被双源规则拦截 -> 修正后会话确认 -> 拓扑先建商品拿 ID 再写等级价 + 50KB 详情零置空 + WRITE_INTENT/WRITE_RESULT/READBACK 审计全齐
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/engine/ -run 'TestOfflineSamples|TestFixtureSuite|TestEndToEndScenario' -v`
- [ ] **Step 3: 实现 `runner_offline.go` 与 `runner_fixture.go`**
- [ ] **Step 4: 运行全量门禁**
  - `cd hub && go test ./... && go test -race -count=1 ./pkg/engine/... && go vet ./pkg/engine/...`
  - `bash scripts/check-file-size.sh hub/pkg/engine`
  - `cd hub && go list -f '{{.Imports}}' ./pkg/engine`（确认零 `database/sql` 与 `hub/internal/*`）
- [ ] **Step 5: 提交** — `git add -- hub/pkg/engine && git commit -m "feat(engine): 离线样本、在线夹具测试器与场景 1/2 端到端闭环"`

---

## 自检记录

- 规范与场景覆盖：场景 1（分步缺参唤起单块 A2UI 表单）与场景 2（一步创建商品+等级价合并单张 A2UI 表单）→ Task 5 & Task 8 端到端集成测试；A2UI 表单只改草稿不直写 + 会话流差异确认 + UI 降级逐项问答 → Task 5 & Task 6；出站 SSRF/禁重定向/剥离 Bearer 头/递归 DLP 脱敏 → Task 2 & Task 3；`read_modify_write` 防全量置空 + `precheck` + `readback` 重试 + `WRITE_INTENT` 两阶段审计 → Task 7；`tests/samples` 与 `tests/fixtures`（含 `legacy_validation_gap`）→ Task 8。
- 类型一致：`Principal`、`RuntimeConfig`、`CELEvaluator`、`RequestExecutor`、`SessionContext`、`PrepareOutcome`、`SessionPlanDraft`、`A2UIForm`、`ConfirmMessage`、`AuditSink`、`ExecutionReport` 在各 Task 间签名严格一致。
