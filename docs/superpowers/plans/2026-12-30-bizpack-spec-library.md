# BizPack v0.2 规格库与 `fde-pack` CLI 实现计划（子计划 1/6）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用 Go 实现 BizPack v0.2 六层协议的领域模型、严格加载、双向字段编解码（`codecs/mappings`）、单向 DAG 与安全不变量校验、内置电商纯函数的 CEL 编译校验、发布门禁、JCS 三层摘要、`.fdepack` 签名打包/安全解包、证据影响分析与 `fde-pack` 命令行工具。

**Architecture:** 新建零 HTTP / 零 DB 依赖的纯领域库 `hub/pkg/bizpack` 与薄 CLI 入口 `hub/cmd/fde-pack`。Studio、CI、Hub 装包门禁与后续子计划 2 的执行引擎统一调用这一个库，保证「纯手动编写」与「AI 辅助生成」接受完全相同的脚本裁判。

**Tech Stack:** Go 1.25（`hub/go.mod`）、`gopkg.in/yaml.v3`（已有）、`github.com/google/cel-go`（已有）、标准库 `archive/zip`、`crypto/ed25519`、`crypto/sha256`、`math/big`、`testing`。

**Spec:**
- 协议规范：`docs/superpowers/specs/2026-12-30-bizpack-protocol-v0.2.md`
- 总体设计：`docs/superpowers/specs/2026-12-30-studio-business-network-design.md`

---

## 子计划总览（本文件展开子计划 1）

| # | 子计划 | 依赖 | 核心交付 |
| --- | --- | --- | --- |
| **1** | **`bizpack` v0.2 规格库 + `fde-pack` CLI（本文件）** | — | 六层模型、加载、`codecs/mappings`、DAG/CEL 校验、门禁、`.fdepack` 打包验签、证据影响、CLI |
| 2 | 会话草稿与执行引擎 `hub/pkg/engine` | 1 | `SessionPlanDraft`（场景 1 单块 / 场景 2 多块合表）、双源 CEL 规则、`confirm_token`、`read_modify_write` 防置空、出站 HTTP 沙箱、回读重试、`fde-pack test/eval` 在线与离线执行器 |
| 3 | 标准 OAuth 2.1 接入规范 + `mock-auth` + 一致性自检 | — | 业务平台接入文档、模拟授权与权限 key 服务、自检工具（D15） |
| 4 | Hub 运行态 | 1、2、3 | `.fdepack` 验签安装、「租户+包」正式版/候选版+指定人员、转正/回滚、员工 OAuth token 加密轮换、熔断、两阶段 `WRITE_INTENT` 审计 |
| 5 | Agent Web（会话主线 + A2UI 投影） | 2、4 | 单块/多块拼接 A2UI 表单（5 个电商组件 + 手机窄屏卡片降级）、手填⇄对话草稿同步、会话流差异展示与保存确认 |
| 6 | Studio 桌面端 | 1、2 | 极简建项、菜单范围树、对象三栏工作台、手动/OpenAPI/HAR/curl 导入、右栏开发助手（按需喂资料）+ 证据冲突、底栏运营模拟、一键验证打包与重扫 |

---

## Global Constraints

- 非测试 `.go` 文件 ≤ 500 行，单函数 ≤ 80 行；交付前运行 `bash scripts/check-file-size.sh hub/pkg/bizpack hub/cmd/fde-pack`。
- `hub/pkg/bizpack` 禁止 import `net/http`、`database/sql` 或 `hub/internal/*`。
- 所有 YAML 文档必须声明 `apiVersion: bizpack.fde.dev/v0.2` 与 `kind`，使用 `KnownFields(true)` 严格解码，并扫描 `yaml.Node` 拒绝 YAML 锚点/别名（`AliasNode`）与未加引号的 YAML 1.1 隐式布尔词（`on`/`off`/`yes`/`no`）。
- 除 `pack.id`（`^[a-z][a-z0-9-]*$`）外，所有资源 `id` 必须匹配 `^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`，禁止自带 `req:`/`op:`/`ev:` 前缀。
- 金额一律使用十进制字符串（`decimal`），严禁经 `float64` 转换。
- 写操作（绑定或组合了 `effect != read` 请求的操作）`confirm` 必须为 `"required"`；`prepare`、`readback`、`relations.load_request`、`upload_channel.presign_request`、`value_set.load_request`、`auth.permission_keys_request` 只能引用 `effect == "read"` 的 `request`。
- 测试使用标准库 `testing`（仓库未引入 `testify`），运行命令：`cd hub && go test ./pkg/bizpack/... ./cmd/fde-pack/...`。

## Review Focus

1. YAML 里混入 `base_url`/`token` 等未知字段、YAML 别名炸弹或裸写 `status: on` → `Load` 直接失败并指出文件与行列（Task 1 `TestLoadRejectsUnknownFieldAndYamlQuirks`）。
2. 分↔元转换传入 `"19.99"` 或 64 位雪花 ID `"1874938291047281664"` → 精确编码为整数 `1999`、雪花 ID 全程保持字符串不丢末位精度（Task 2 `TestCodecMoneyFenPrecision`、`TestMappingSnowflakePreserved`）。
3. `POST` 写接口被误绑到 `prepare`、`readback` 或 `relations.load_request`，或写操作漏写 `confirm: required` → `Validate` 报 `read_only_violation` / `confirm_required` 硬阻断（Task 3 `TestReadOnlySlotsRejectWriteRequest`）。
4. CEL 宏嵌套放大（20 层宏倍增 AST）或 `request.path` 含 `../`、`//`、未声明槽位 → 编译期被 `expr_ast_limit` / `unsafe_path` 拦截（Task 3 `TestRequestPathSafety`、Task 4 `TestMacroExpansionLimit`）。
5. 恶意 `.fdepack` 含 `../../etc/passwd` 路径穿越、重复条目或篡改 `bundle.jcs.json` 后验签 → `Unpack` / `VerifyPack` 立即拒绝（Task 7 `TestUnpackRejectsZipSlipAndTamper`）。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `hub/pkg/bizpack/model.go` | `Pack`、`Manifest`、`Shared`、`Request`、`UploadChannel`、`ValueSet`、`Object`、`Mapping` |
| `hub/pkg/bizpack/model_op_ui.go` | `Operation`（`prepare/rules/commit/readback/recommend`）、`UISection`、`Evidence`、`Conflict` |
| `hub/pkg/bizpack/load.go` | `LoadDir(fs.FS)` 与 `LoadSingleFile(io.Reader)`：YAML 1.2 核心子集严格解码与归档装配 |
| `hub/pkg/bizpack/decimal.go` | 基于 `math/big.Rat` / 定点整数的精确十进制解析、比较与缩放 |
| `hub/pkg/bizpack/codec.go` | `Codec` 与 `Mapping` 的 wire ↔ domain 双向转换 |
| `hub/pkg/bizpack/issue.go` | `Issue` 结构与全部错误码常量 |
| `hub/pkg/bizpack/validate.go` | ID 格式、唯一性、引用存在性、单向 DAG 与组合无环校验 |
| `hub/pkg/bizpack/validate_safety.go` | `request.effect` 读写边界、`confirm: required`、权限 key、路径模板安全、`select` 消歧必填 |
| `hub/pkg/bizpack/cel_funcs.go` | 内置 CEL 纯函数：`decimal`、`is_json`、`tree.flatten`、`matrix.cartesian`、`list.merge_by_key` |
| `hub/pkg/bizpack/expr.go` | 卫生宏展开（深度/AST 节点上限）、CEL 环境构建与全层表达式编译检查 |
| `hub/pkg/bizpack/gate.go` | `CheckPublishable`：语义校验 + 冲突清零 + 证据/人工确认 + 不可复现资料签字 |
| `hub/pkg/bizpack/jcs.go` | RFC 8785 JCS 确定性 JSON 序列化、三层摘要与 `DeriveFeatures` |
| `hub/pkg/bizpack/archive.go` | `.fdepack` 确定性打包、防 Zip-Slip 解包、Ed25519 签名与验签 |
| `hub/pkg/bizpack/diff.go` | `Diff(oldPack, newPack)` 版本变更与破坏性变更检测 |
| `hub/pkg/bizpack/impact.go` | LF 归一化证据哈希核对与上游变更影响分析 |
| `hub/cmd/fde-pack/main.go` | `fde-pack validate / evidence / build / unpack / diff` CLI |
| `hub/pkg/bizpack/testdata/kp-mall/**` | 完整 BizPack v0.2 kp 商城商品管理样例包 |

---

### Task 1: v0.2 六层领域模型与严格加载（多文件 + 单文件）

**Files:**
- Create: `hub/pkg/bizpack/model.go`, `hub/pkg/bizpack/model_op_ui.go`, `hub/pkg/bizpack/load.go`
- Create: `hub/pkg/bizpack/testdata/kp-mall/{pack.yaml,shared/common.yaml,requests/product.yaml,objects/product.yaml,operations/product.yaml,ui/level_price.yaml,evidence/product.yaml}`
- Test: `hub/pkg/bizpack/load_test.go`

**Interfaces:**
- Produces:

```go
const APIVersionV02 = "bizpack.fde.dev/v0.2"

type Pack struct {
    Manifest       Manifest        `json:"manifest"`
    Shared         []Shared        `json:"shared"`
    Requests       []Request       `json:"requests"`
    UploadChannels []UploadChannel `json:"upload_channels"`
    ValueSets      []ValueSet      `json:"value_sets"`
    Objects        []Object        `json:"objects"`
    Mappings       []Mapping       `json:"mappings"`
    Operations     []Operation     `json:"operations"`
    UISections     []UISection     `json:"ui_sections"`
    Evidence       []Evidence      `json:"evidence"`
    Conflicts      []Conflict      `json:"conflicts"`
    Sources        map[string]string `json:"-"` // "<kind>:<id>" -> 来源路径
}

func LoadDir(fsys fs.FS) (*Pack, error)
func LoadSingleFile(r io.Reader, sourceName string) (*Pack, error)
```

结构体字段严格对齐 `2026-12-30-bizpack-protocol-v0.2.md` §3–§5（含 `Request.Effect`、`Request.PathParams`、`Operation.Aspect`、`Operation.Prepare`、`Operation.Commit`、`Operation.Requires` 的 `SatisfiableByAspect`、`UISection.ForOperation`、`UISection.Extends`、`Evidence.Locator.Symbol`、`Evidence.Reproducible`）。同一 YAML 文件支持用 `---` 分隔多个同层或跨层资源文档。

- [ ] **Step 1: 编写 `testdata/kp-mall` 样例包** — 直接落地协议规范 §3–§5 的完整商品管理样例（含 `mall.auth.permission_keys`、`mall.oss.policy`、`mall.tag.list_all`、`mall.sku.list`、`mall.product.search`、`mall.product.raw_detail`、`mall.product.save_full`、`mall.product.create_basic`、`mall.product.set_level_price`、`mall.product.set_tags`、`mall.ui.level_price_section` 及对应 `evidence`/`conflict`）。
- [ ] **Step 2: 写失败测试**

```go
func TestLoadDirKpMall(t *testing.T) // LoadDir("testdata/kp-mall") 成功；Manifest.ID=="kp-mall"；Operations 含 mall.product.create_basic 与 mall.product.set_level_price；UISections[0].ForOperation=="mall.product.set_level_price"
func TestLoadSingleFileMultiDoc(t *testing.T) // 把样例合并为单个 --- 分隔流调用 LoadSingleFile，加载出的资源数量与 LoadDir 完全一致
func TestLoadRejectsUnknownFieldAndYamlQuirks(t *testing.T) // 表驱动：1) pack.yaml 含 base_url；2) apiVersion 不匹配；3) 含 YAML 锚点 &a/*a；4) 未加引号写 flag: on → 全部返回含文件名的 error
```

- [ ] **Step 3: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run TestLoad -v`
- [ ] **Step 4: 实现模型与加载器** — 先解成 `yaml.Node` 递归拦截 `yaml.AliasNode` 与裸 `on/off/yes/no` 标量，再按头部 `{apiVersion, kind}` 分发到对应具体结构体并用 `KnownFields(true)` 解码。
- [ ] **Step 5: 运行确认通过** — 同 Step 3，PASS。
- [ ] **Step 6: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): v0.2 六层模型与 YAML 1.2 严格加载"`

---

### Task 2: 精确十进制与双向 `Codec` / `Mapping` 编解码器

**Files:**
- Create: `hub/pkg/bizpack/decimal.go`, `hub/pkg/bizpack/codec.go`
- Test: `hub/pkg/bizpack/codec_test.go`

**Interfaces:**
- Consumes: Task 1 `Pack`、`CodecDef`、`Mapping`
- Produces:

```go
type Decimal struct{ /* 定点整数或 big.Int + scale */ }
func ParseDecimal(s string) (Decimal, error) // 拒绝 NaN/Inf/指数记法/空串；规范化小数位
func (d Decimal) Cmp(other Decimal) int
func (d Decimal) ScaleByInt(factor int64) (int64, error) // "19.99" * 100 -> 1999（非精确整数倍时报错）
func DecimalFromScaledInt(v int64, scale int) Decimal    // 1999, scale=2 -> "19.99"

type Registry struct{ /* 索引 Pack 内全部 shared codecs 与 mappings */ }
func NewRegistry(p *Pack) (*Registry, error)
func (r *Registry) EncodeValue(codecID string, domainVal any) (any, error)
func (r *Registry) DecodeValue(codecID string, wireVal any) (any, error)
func (r *Registry) EncodeObject(mappingID string, domainObj map[string]any) (map[string]any, error)
func (r *Registry) DecodeObject(mappingID string, wireObj map[string]any) (map[string]any, error)
```

- [ ] **Step 1: 写失败测试**

```go
func TestCodecMoneyFenPrecision(t *testing.T)    // "19.99" <-> int64(1999)；"0.01" <-> 1；"19.999" scale=2 编码报错不静默截断
func TestCodecEnumAndBoolMap(t *testing.T)       // sale_status: 1 <-> "on_sale"；未知值报错
func TestMappingSnowflakePreserved(t *testing.T) // DecodeObject("mall.product_wire", {"prod_id":"1874938291047281664","prod_nm":"T恤","min_prc":19900,"sale_sts":1}) -> id==="1874938291047281664", price==="199.00", status==="on_sale"；反向 EncodeObject 还原一致
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestCodec|TestMapping' -v`
- [ ] **Step 3: 实现 `decimal.go` 与 `codec.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): 精确十进制与双向 Codec/Mapping 编解码"`

---

### Task 3: 单向 DAG、引用一致性与安全红线语义校验

**Files:**
- Create: `hub/pkg/bizpack/issue.go`, `hub/pkg/bizpack/validate.go`, `hub/pkg/bizpack/validate_safety.go`
- Test: `hub/pkg/bizpack/validate_test.go`

**Interfaces:**
- Consumes: Task 1 `Pack`
- Produces:

```go
type Issue struct {
    Code    string `json:"code"`
    Path    string `json:"path"`
    Message string `json:"message"`
}

const (
    CodeInvalidID            = "invalid_id"
    CodeDuplicateID          = "duplicate_id"
    CodeRefUnknown           = "ref_unknown"
    CodeCycleDetected        = "cycle_detected"
    CodeEffectMissing        = "effect_missing"
    CodeReadOnlyViolation    = "read_only_violation"
    CodeConfirmRequired      = "confirm_required"
    CodePermissionKeyMissing = "permission_key_missing"
    CodeUnsafePath           = "unsafe_path"
    CodeAmbiguousSelect      = "ambiguous_select"
    CodeDuplicateUISection   = "duplicate_ui_section"
    CodeComposeLimitExceeded = "compose_limit_exceeded"
    CodeExprInvalid          = "expr_invalid"          // Task 4
    CodeExprASTLimit         = "expr_ast_limit"        // Task 4
    CodeConflictOpen         = "conflict_open"         // Task 5
    CodeResolutionIncomplete = "resolution_incomplete" // Task 5
    CodeEvidenceMissing      = "evidence_missing"      // Task 5
    CodeUnapprovedLocalEv    = "unapproved_local_evidence" // Task 5
)

func Validate(p *Pack) []Issue // 按 Path, Code 升序排列
```

必检规则：
- 所有资源 ID 符合命名正则且同 `kind` 内唯一；`pack.scope` 的 `id` 唯一。
- 引用全部可达（`envelope`、`pagination`、`codec`、`mapping`、`object`、`request`、`upload_channel`、`value_set`、`evidence`、`conflict.subject`、`ui_section.for_operation`、`$ref` 的 `type:` / `value_set:`）；同一操作最多一个 `ui_section`。
- `compose` 操作图无环，嵌套深度 ≤ `limits.compose_max_depth`，静态最大展开写次数（含 `foreach_max` 相乘）≤ `limits.max_writes_per_confirm`。
- 每个 `request` 的 `effect` 必填且属于 `{read, idempotent_write, write, destructive}`；`prepare`、`readback`、`relations.load_request`、`upload_channel.presign_request`、`value_set.load_request`、`auth.permission_keys_request` 引用非 `read` 请求时报 `read_only_violation`；`POST` 标 `effect: read` 且 `len(evidence)==0` 时报 `evidence_missing`。
- 含写提交（`commit` 或子操作含写）的操作：`confirm == "required"` 且 `len(permission_keys.all_of) > 0`；非认证引导的读操作同样必须有 `permission_keys`。
- `request.path` 与 `legacy_page_path` 以单 `/` 开头，不含 `://`、`//`、`..`、`;`、`?`、`#`；`{slot}` 与 `path_params` 键一一对应。
- `prepare` 中的 `select` 必须同时声明 `on_empty` 与 `on_ambiguous`。

- [ ] **Step 1: 写失败测试**

```go
func TestValidateKpMallClean(t *testing.T)              // 样例包 Validate 返回 0 条 Issue
func TestIDFormatRejectsLegacyPrefix(t *testing.T)      // id="ev:foo" 或 "product"（无命名空间点号）-> invalid_id
func TestReadOnlySlotsRejectWriteRequest(t *testing.T)  // 把 mall.product.save_full 绑到 readback / prepare / value_set / relation.load -> 4 条 read_only_violation
func TestWriteOperationSafetyInvariants(t *testing.T)   // confirm="" -> confirm_required；permission_keys 为空 -> permission_key_missing
func TestRequestPathSafety(t *testing.T)                // 表驱动：["https://a/b", "//evil/a", "/admin/../x", "/admin/a;jsessionid=1", "/admin/{id}"(缺 path_params)] -> unsafe_path
func TestComposeCycleAndWriteAmplification(t *testing.T)// A->B->A 报 cycle_detected；两层 foreach 50*50 > max_writes_per_confirm 报 compose_limit_exceeded
func TestPrepareSelectRequiresDisambiguation(t *testing.T) // select 漏写 on_ambiguous -> ambiguous_select
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestValidate|TestIDFormat|TestReadOnly|TestWriteOperation|TestRequestPath|TestCompose|TestPrepareSelect' -v`
- [ ] **Step 3: 实现 `issue.go`、`validate.go`、`validate_safety.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): 单向 DAG 与安全不变量校验"`

---

### Task 4: 内置电商纯函数的 CEL 环境、宏上限与全层表达式校验

**Files:**
- Create: `hub/pkg/bizpack/cel_funcs.go`, `hub/pkg/bizpack/expr.go`
- Modify: `hub/pkg/bizpack/validate.go`（末尾接入 `checkAllExprs(p)`）
- Test: `hub/pkg/bizpack/expr_test.go`

**Interfaces:**
- Consumes: Task 1 `Pack`, Task 2 `Decimal` / `Registry`
- Produces:

```go
const (
    MaxExprBytes    = 4096
    MaxMacroDepth   = 4
    MaxExpandedAST  = 2000
)

// NewCELEnv 构建含内置纯函数的 CEL 环境（子计划 2 执行引擎直接复用求值）：
// - decimal(string) / decimal_cmp(a, b)（或重载比较安全包装）
// - is_json(resp) -> bool
// - codec_encode(codecID, val) / codec_decode(codecID, val)
// - mapping_encode(mappingID, map)
// - tree_flatten(nodes, childrenField) -> list<map>（受节点上限 5000 保护）
// - matrix_cartesian(specGroups) -> list<map>（受积上限 500 保护）
// - list_merge_by_key(oldList, newList, keyField) -> list<map>（保留已有 skuId/价格）
func NewCELEnv(p *Pack, scopeVars ...string) (*cel.Env, error)
func ExpandMacros(p *Pack, rawExpr string) (string, error)
```

校验覆盖：`envelopes`、`paginations`、`requests`（`path_params`/`query`/`body`/`headers`）、`upload_channels`、`value_sets`、`objects.relations.bind`、`operations`（`prepare`、`rules`［注入 `input`、`prepare`、`draft` 双源变量］、`requires.runtime_expr`、`commit`、`readback.expect`）、`ui_sections`（`rows_from`、`disabled_when`）。布尔位表达式输出类型必须为 `bool` 或 `dyn`。

- [ ] **Step 1: 写失败测试**

```go
func TestKpMallAllExprsCompile(t *testing.T)      // 样例包（含双源规则 has(draft.basic.price) ? ... : prepare.product.price）编译 0 错误
func TestBuiltInTreeAndMatrixFuncs(t *testing.T)  // 直接在 NewCELEnv 中求值：1) 3 层分类树 tree_flatten 返回 path_names=="服装 > 男装 > T恤" & is_leaf==true；2) 2 颜色×3 尺码 matrix_cartesian 生成 6 项，再经 list_merge_by_key 保留已有红-S 的 sku_id=="sku_1"
func TestDecimalCompareInCEL(t *testing.T)        // 求值 decimal('99.00') <= decimal('199.00') 为 true，decimal('200.00') <= decimal('199.00') 为 false（"99.00" vs "199.00" 绝不按字典序误判！）
func TestUndeclaredVarRejected(t *testing.T)      // rule 引用 foo.bar -> expr_invalid，Path 定位到具体 rule
func TestMacroExpansionLimit(t *testing.T)        // 构造 f1..f12 倍增宏或递归宏 -> expr_ast_limit
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestKpMallAllExprs|TestBuiltInTree|TestDecimalCompare|TestUndeclaredVar|TestMacroExpansion' -v`
- [ ] **Step 3: 实现 `cel_funcs.go` 与 `expr.go`**（注意 `Decimal` 在 CEL 中注册自定义 `ref.Val` 或可比较整数分值/定点包装，确保 `<=` / `<` / `>` / `==` 做数值比较而非字符串字典序比较！）
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): 内置电商纯函数的 CEL 环境与全层表达式校验"`

---

### Task 5: 发布门禁（`CheckPublishable`）

**Files:**
- Create: `hub/pkg/bizpack/gate.go`
- Test: `hub/pkg/bizpack/gate_test.go`

**Interfaces:**
- Produces: `func CheckPublishable(p *Pack, approvedLocalEvidence map[string]string) []Issue`
  - 包含 `Validate(p)` 全部结果；
  - 任一 `conflict.status != "resolved"` → `conflict_open`；`resolution` 缺 `adopted`/`resolved_by`/`resolved_at` → `resolution_incomplete`；
  - 操作或规则 `len(evidence) == 0 && confirmed_by == ""` → `evidence_missing`；
  - 引用了 `reproducible == false` 的证据，且不在 `approvedLocalEvidence`（`evidence_id -> approver`）中 → `unapproved_local_evidence`。

- [ ] **Step 1: 写失败测试**（`TestKpMallPublishable`、`TestOpenConflictBlocks`、`TestInferredRuleRequiresConfirmedBy`、`TestNonReproducibleEvidenceRequiresApproval`）
- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'Publishable|ConflictBlocks|InferredRule|NonReproducible' -v`
- [ ] **Step 3: 实现 `gate.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): 发布门禁校验"`

---

### Task 6: RFC 8785 JCS 规范化、三层摘要与 `engine.features` 自动推导

**Files:**
- Create: `hub/pkg/bizpack/jcs.go`
- Test: `hub/pkg/bizpack/jcs_test.go`

**Interfaces:**
- Produces:

```go
type Digests struct {
    SemanticDigest   string            `json:"semantic_digest"`
    BundleDigest     string            `json:"bundle_digest"`
    OperationDigests map[string]string `json:"operation_digests"`
}

func CanonicalBundleJSON(p *Pack) ([]byte, error) // 按 ID 排序全部切片后输出 RFC 8785 JCS JSON
func ComputeDigests(p *Pack) (Digests, error)
func DeriveFeatures(p *Pack) []string             // 自动扫描 AST 产出已排序特性列表，如 "commit.read_modify_write", "ui.table_editor", "upload.post_policy"
```

- [ ] **Step 1: 写失败测试**

```go
func TestDigestsDeterministicAcrossOrder(t *testing.T) // 打乱 Objects/Operations/Requests 切片顺序 -> BundleDigest 与 SemanticDigest 完全不变
func TestSemanticVsUIDigestIsolation(t *testing.T)     // 仅改 UISection 的 disabled_reason 文案 -> BundleDigest 变，SemanticDigest 不变
func TestOperationDigestIsolation(t *testing.T)        // 改 set_level_price 的规则 -> OperationDigests["mall.product.set_level_price"] 变，OperationDigests["mall.product.create_basic"] 不变
func TestDeriveFeaturesAuto(t *testing.T)              // 样例包自动推导出 commit.read_modify_write、ui.table_editor、upload.post_policy
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestDigests|TestSemanticVsUI|TestOperationDigest|TestDeriveFeatures' -v`
- [ ] **Step 3: 实现 `jcs.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): JCS 规范化、三层摘要与特性自动推导"`

---

### Task 7: `.fdepack` 打包、安全解包、Ed25519 签名验签与版本 `Diff`

**Files:**
- Create: `hub/pkg/bizpack/archive.go`, `hub/pkg/bizpack/diff.go`
- Test: `hub/pkg/bizpack/archive_test.go`

**Interfaces:**
- Consumes: Task 5 `CheckPublishable`, Task 6 `CanonicalBundleJSON` / `ComputeDigests` / `DeriveFeatures`
- Produces:

```go
type BuildOptions struct {
    KeyID                 string
    PrivateKey            ed25519.PrivateKey
    VerifiedAt            time.Time // 仅写入外层 attestation.json，不影响 bundle.jcs.json
    ApprovedLocalEvidence map[string]string
}
type VerifiedArchive struct {
    Pack      *Pack
    Digests   Digests
    Features  []string
    KeyID     string
}
type DiffChange struct {
    Kind, ID, Action string // added | modified | removed
    Breaking         bool
    Reason           string
}

func BuildArchive(p *Pack, opts BuildOptions) ([]byte, error) // CheckPublishable 不为空时拒绝打包
func VerifyAndLoadArchive(data []byte, trustedKeys map[string]ed25519.PublicKey, minSecurityEpoch int) (*VerifiedArchive, error)
func Diff(oldPack, newPack *Pack) []DiffChange
```

安全硬规则：ZIP 条目固定时间戳（`bundle.jcs.json` + `manifest.json` 两次打包在 `VerifiedAt` 相同时字节一致，`BundleDigest` 永远一致）；解包器硬拒绝路径含 `..`、以 `/` 开头、反斜杠、非普通文件（symlink/device）、重复文件名、单文件或总解压体积 > 32MB；验签通过后重跑 `Validate(pack)` 并检查 `Manifest.SecurityEpoch >= minSecurityEpoch`。

- [ ] **Step 1: 写失败测试**

```go
func TestBuildAndVerifyRoundTrip(t *testing.T)          // 样例包打包 -> VerifyAndLoadArchive 通过，Digests 一致；两次不同 VerifiedAt 产出的 BundleDigest 完全相同
func TestUnpackRejectsZipSlipAndTamper(t *testing.T)    // 1) 手工构造含 "../../evil" 条目的 zip -> 报错；2) 含重复 "manifest.json" -> 报错；3) 篡改 bundle.jcs.json 1 个字节 -> 验签失败；4) minSecurityEpoch=2 -> 防降级拒绝
func TestDiffDetectsBreakingChanges(t *testing.T)       // 删操作、给操作新增必填字段、变更 permission_keys -> Breaking==true；新增新操作 -> Breaking==false
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestBuildAndVerify|TestUnpackRejects|TestDiffDetects' -v`
- [ ] **Step 3: 实现 `archive.go` 与 `diff.go`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): .fdepack 签名打包、防穿越解包与版本 Diff"`

---

### Task 8: 证据核对、变化影响分析与 `fde-pack` CLI 门禁

**Files:**
- Create: `hub/pkg/bizpack/impact.go`, `hub/cmd/fde-pack/main.go`
- Test: `hub/pkg/bizpack/impact_test.go`, `hub/cmd/fde-pack/main_test.go`

**Interfaces:**
- Produces:

```go
// NormalizeAndHashSlice 读取文件第 start..end 行，统一 CRLF->LF 后计算 "sha256:<hex>"；
// 若原行号哈希不匹配且 symbol != ""，在全文搜索 symbol 所在区域提示 symbol_shifted。
func NormalizeAndHashSlice(content []byte, linesSpec string) (string, error)

type ImpactReport struct {
    ChangedEvidence []string `json:"changed_evidence"`
    MissingEvidence []string `json:"missing_evidence"`
    ShiftedSymbols  []string `json:"shifted_symbols"`
    Objects         []string `json:"objects"`
    Operations      []string `json:"operations"`
    Rules           []string `json:"rules"` // "<op_id>#/rules/<rule_id>"
}
func AnalyzeImpact(p *Pack, currentHashes map[string]string, shifted map[string]bool) ImpactReport
```

`hub/cmd/fde-pack/main.go` 提供 `run(args []string, stdout, stderr io.Writer) int`（便于单测直接调，不启子进程）：
- `fde-pack validate <dir|file>`（退出码 0 / 1，支持 `--json`）
- `fde-pack build <dir> -o <out.fdepack> --key-seed <hex|auto-dev>`
- `fde-pack unpack <in.fdepack> -o <dir> --pub-key <hex>`
- `fde-pack diff <old.fdepack|dir> <new.fdepack|dir>`
- `fde-pack impact <dir> --hashes <hashes.json>`

- [ ] **Step 1: 写失败测试**

```go
func TestNormalizeCRLFAndImpact(t *testing.T) // 同一段 Java 代码用 \r\n 与 \n 计算哈希完全一致；改 validator 哈希后 AnalyzeImpact 精准命中 mall.product.set_level_price 与其规则 r_not_exceed_base，不影响 create_basic
func TestCLIValidateBuildDiff(t *testing.T)   // 调 run(["validate", "../../pkg/bizpack/testdata/kp-mall"]) 返回 0；build 产出 .fdepack 后 diff 自身输出 0 变更
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/... ./cmd/fde-pack/... -run 'TestNormalizeCRLF|TestCLIValidate' -v`
- [ ] **Step 3: 实现 `impact.go` 与 `cmd/fde-pack/main.go`**
- [ ] **Step 4: 运行全量门禁**
  - `cd hub && go test ./... && go vet ./pkg/bizpack/... ./cmd/fde-pack/...`
  - `bash scripts/check-file-size.sh hub/pkg/bizpack hub/cmd/fde-pack`
  预期：全部 PASS，所有非测试 `.go` 文件 ≤ 500 行。
- [ ] **Step 5: 提交** — `git add hub/pkg/bizpack hub/cmd/fde-pack && git commit -m "feat(bizpack): 证据影响分析与 fde-pack CLI"`
