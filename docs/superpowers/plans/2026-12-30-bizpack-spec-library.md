# 业务包规格库（bizpack）实现计划 · 子计划 1/6

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用 Go 实现「业务网」包的数据模型、严格加载、语义校验、规则表达式编译、发布门禁、规范化摘要、验收清单生成和证据变化影响分析，作为后续所有子系统的唯一底座。

**Architecture:** 新建纯领域库 `hub/pkg/bizpack`（DDD 的 model + service 层，零 HTTP、零 DB 依赖），从 `fs.FS` 加载 YAML 包目录。Hub、执行引擎、Studio 本地试跑（Go sidecar）都复用这一个库，不再各写一套。旧的 `hub/internal/pack` 不动，后续子计划替换（D18）。

**Tech Stack:** Go 1.25（`hub/go.mod`）、`gopkg.in/yaml.v3`（已有）、`github.com/google/cel-go`（已有）、标准库 `testing`。

**Spec:** `docs/superpowers/specs/2026-12-30-studio-business-network-design.md`（§9 数据结构、§11 第 3/6/8 步、§14、D1/D2/D4/D6/D7）

---

## 子计划总览（本文件只展开子计划 1）

设计覆盖多个独立子系统，按依赖顺序拆为 6 份计划，每份都能单独测试和交付：

| # | 子计划 | 依赖 | 产出 |
| --- | --- | --- | --- |
| **1** | **bizpack 规格库（本文件）** | — | 模型、加载、校验、门禁、摘要、清单、影响分析 |
| 2 | 执行引擎 `hub/pkg/engine` | 1 | §10 的 10 步：裁剪、上下文、依赖、规则、确认、调用、回读、审计钩子、自动停用；环境配置注入 |
| 3 | 标准授权规范 + 模拟授权服务器 + 一致性自检 | — | §13 文档、`mock-auth` 服务（OAuth 2.1 + PKCE + 权限 key）、自检 CLI（D15） |
| 4 | Hub 运行态 | 1、2、3 | 版本库、「租户 + 包」正式/候选/指定人员、转正/回滚、员工 OAuth 连接与 token 加密、熔断、审计（D8、D14、D17） |
| 5 | Agent Web | 2、4 | 对话 + 确认卡 + 授权跳转 + 图片上传（D13） |
| 6 | Studio | 1、2 | 范围清单、AI 提取、按对象审核、冲突清单、本地环境（钥匙串）、本地试跑（引擎 sidecar）、清单执行、发布、手动重扫（D11、D12、D16、D19） |

子计划 3 与 1 可并行；6 在 1、2 完成后可与 4、5 并行。

## Global Constraints

- 非测试 `.go` 文件 ≤ 500 行，单函数 ≤ 80 行；交付前运行 `bash scripts/check-file-size.sh hub/pkg/bizpack`。
- `bizpack` 不得 import `net/http`、`database/sql` 或 `hub/internal/*`。
- 包里不得含环境信息：YAML 严格解码（未知字段报错），`binding.path` 必须是以 `/` 开头的相对路径（D7、§8）。
- 写操作（`create`/`update`/`delete`/`upload`）的 `confirm` 必须为 `required`，零值不得默认放行（§14）。
- 除 `auth.permission_endpoint` 指向的操作外，每个操作必须有 `permission_key`（D6）。
- 引用一律使用纯 id（不带 `op:` 前缀）；证据 id 本身以 `ev:` 开头只是命名习惯。【计划决定：简化设计稿 §9 的 `op:` 前缀写法】
- 对象文件同时包含 `object:` 与 `operations:`，对象的操作列表由加载器推导。【计划决定：替代设计稿 §9.2 的显式 `operations` 列表，避免两处不一致】
- 测试运行：`cd hub && go test ./pkg/bizpack/...`

## Review Focus

1. 有人在 YAML 里塞 `base_url` / `token` 等未知字段 → 加载直接失败，报出文件和字段（Task 1 `TestLoadRejectsUnknownField`）。
2. 写操作漏写 `confirm` → 校验报 `confirm_required`，而不是当作无需确认（Task 2 `TestWriteOpWithoutConfirm`）。
3. 不同文件里出现重复的操作 id → 报 `duplicate_id`，不能后者静默覆盖前者（Task 2 `TestDuplicateOperationAcrossFiles`）。
4. 只是调整文件顺序或对象顺序 → 摘要不变；改一条规则 → 包摘要和该操作摘要变化，其他操作摘要不变（Task 5）。
5. 规则表达式引用了未声明的变量或语法错误 → 报 `expr_invalid` 并定位到具体规则，不能等到运行时才炸（Task 3 `TestUndeclaredVariable`）。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `hub/pkg/bizpack/model.go` | 全部领域类型（§9） |
| `hub/pkg/bizpack/load.go` | `Load(fs.FS)`：严格解码 YAML 目录 |
| `hub/pkg/bizpack/issue.go` | `Issue` 类型与问题码常量 |
| `hub/pkg/bizpack/validate.go` | `Validate`：引用、唯一性、确认、权限 key、范围外替代、相对路径 |
| `hub/pkg/bizpack/expr.go` | 编译所有 CEL 表达式 |
| `hub/pkg/bizpack/gate.go` | `CheckPublishable`：校验 + 冲突清零 + 证据或人工确认 |
| `hub/pkg/bizpack/digest.go` | 包摘要、操作摘要 |
| `hub/pkg/bizpack/checklist.go` | 验收清单生成 |
| `hub/pkg/bizpack/impact.go` | 证据变化影响分析 |
| `hub/pkg/bizpack/testdata/kp-mall/**` | 试点包样例（商品管理） |

---

### Task 1: 领域模型与严格加载

**Files:**
- Create: `hub/pkg/bizpack/model.go`, `hub/pkg/bizpack/load.go`
- Create: `hub/pkg/bizpack/testdata/kp-mall/{pack.yaml,evidence.yaml,conflicts.yaml,objects/product.yaml,objects/sku.yaml,objects/tag.yaml,objects/group.yaml,flows/create_product.yaml}`
- Test: `hub/pkg/bizpack/load_test.go`

**Interfaces:**
- Produces（后续所有任务使用，字段 yaml tag 为 snake_case）：

```go
type Pack struct {
    Manifest   Manifest
    Objects    []Object
    Operations []Operation
    Flows      []Flow
    Evidence   []Evidence
    Conflicts  []Conflict
    Sources    map[string]string // 元素 id → 来源文件，用于报错定位
}
type Manifest struct {
    ID, Version, Title string
    Scope     []ScopeItem
    Auth      Auth
    Objects   []string // 文件路径
    Flows     []string
    Evidence  string
    Conflicts string
}
type ScopeItem struct{ Menu, Status string }            // in_scope | out_of_scope
type Auth struct {
    Type               string   // 仅 "oauth2"
    Scopes             []string
    PermissionEndpoint string   `yaml:"permission_endpoint"` // 操作 id
}
type Object struct {
    ID, Title string
    Identity  Identity
    Fields    []Field
    Relations []Relation
    Evidence  []string
}
type Identity struct{ Field, Display string }
type Field struct{ Name, Type, Title string; Values []string }
type Relation struct {
    Name, To, Cardinality string // cardinality: one | many
    OutOfScope bool   `yaml:"out_of_scope"`
    Fallback   string // 操作 id
}
type Operation struct {
    ID, Object, Kind, Title string // kind: query|create|update|delete|upload
    Intents       []string
    PermissionKey string `yaml:"permission_key"`
    Confirm       string // required | none
    Requires      []Requirement
    Input         []Param
    Rules         []Rule
    Binding       Binding
    Readback      *Readback
    Evidence      []string
    ConfirmedBy   string `yaml:"confirmed_by"`
}
type Requirement struct{ Relation, Condition, Hint string }
type Param struct {
    Name, Type  string
    Values      []string
    FromContext string `yaml:"from_context"`
}
type Rule struct {
    ID, Expr, Message string
    Evidence    []string
    ConfirmedBy string `yaml:"confirmed_by"`
}
type Binding struct {
    Method, Path string
    Query        map[string]string
    Body         map[string]any
    Success      string
    ErrorMessage string `yaml:"error_message"`
}
type Readback struct{ Op, Expect string }
type Flow struct{ ID, Title string; Steps []FlowStep }
type FlowStep struct{ Op string; Repeat, Optional bool }
type Evidence struct {
    ID, Kind, Source, Lines string // kind: code | doc
    ContentHash string `yaml:"content_hash"`
}
type Conflict struct {
    ID, Subject string
    CodeSays    string `yaml:"code_says"`
    DocSays     string `yaml:"doc_says"`
    Default     string // code（D1）
    Status      string // open | resolved
    Resolution  *Resolution
}
type Resolution struct {
    Adopted    string    // code | doc
    ResolvedBy string    `yaml:"resolved_by"`
    ResolvedAt time.Time `yaml:"resolved_at"`
    Note       string
}

func Load(fsys fs.FS) (*Pack, error)
```

文件根键：`pack.yaml` → `pack:`；对象文件 → `object:` + `operations:`（列表，加载时把每个操作的 `Object` 设为该对象 id，若操作写了不同的 `object` 则报错）；流程文件 → `flow:`；`evidence.yaml` → `evidence:`（列表）；`conflicts.yaml` → `conflicts:`（列表）。

- [ ] **Step 1: 写样例包**

内容取自设计稿 §9，必须包含以下 id（后续测试依赖）：
- `pack.yaml`：`id: kp-mall`、`version: 1.0.0`、scope 含 `商品管理/商品列表`(in_scope) 与 `素材管理`(out_of_scope)、`auth.type: oauth2`、`permission_endpoint: auth.list_permission_keys`、四个对象文件、一个流程文件。
- `objects/product.yaml`：对象 `product`（字段 id/name/status/price；关系 skus→sku many、tags→tag many、group→group one、images→material `out_of_scope: true` `fallback: product.upload_image`；evidence `[ev:product-entity]`）；操作 `product.search`(query)、`product.get`(query)、`product.create`(create)、`product.set_level_price`（与 §9.3 完全一致：permission_key `price:set`、confirm required、requires skus `size(product.skus) > 0`、rule `r1` expr `input.price <= sku.price` evidence `[ev:sku-price-validator]`、binding POST `/admin/product/sku/level-price` success `resp.code == 0`、readback op `product.get_level_prices` expect `result.exists(x, x.level == input.level && x.price == input.price)`、evidence `[ev:level-price-controller, ev:level-price-doc]`）、`product.get_level_prices`(query)、`product.add_tag`(update)、`product.upload_image`(upload)、`auth.list_permission_keys`(query，无 permission_key)。所有写操作 `confirm: required`，所有查询带 `permission_key: product:view`（`auth.list_permission_keys` 除外）。
- `objects/sku.yaml`、`tag.yaml`、`group.yaml`：各一个对象，`sku` 含 `sku.create`(create, `permission_key: product:edit`)；`tag`、`group` 只有字段。
- `flows/create_product.yaml`：与 §9.4 一致（product.create → sku.create repeat → product.set_level_price optional → product.upload_image optional → product.add_tag optional）。
- `evidence.yaml`：上面引用到的全部 `ev:` id，每条带 kind/source/lines/content_hash（`sha256:` + 任意 64 位十六进制）。
- `conflicts.yaml`：§9.5 的 `c1`，`status: resolved`，resolution `adopted: code`、`resolved_by: dev@kp`、`resolved_at: 2026-12-30T00:00:00Z`。

- [ ] **Step 2: 写失败测试**

```go
func TestLoadKpMall(t *testing.T) {
    p, err := Load(os.DirFS("testdata/kp-mall"))
    require.NoError(t, err) // 或用标准库 if err != nil { t.Fatal }
    // 断言：p.Manifest.ID == "kp-mall"；len(p.Objects) == 4；
    // 找到 product.set_level_price：Object == "product"，PermissionKey == "price:set"，
    // Rules[0].ID == "r1"，Binding.Path == "/admin/product/sku/level-price"，Readback.Op == "product.get_level_prices"；
    // p.Sources["product.set_level_price"] == "objects/product.yaml"；len(p.Flows[0].Steps) == 5
}
func TestLoadRejectsUnknownField(t *testing.T) {
    // fstest.MapFS：在 pack.yaml 的 pack 下加 base_url: https://x → Load 返回 error，
    // 错误文本同时包含 "pack.yaml" 和 "base_url"
}
func TestLoadRejectsObjectMismatch(t *testing.T) {
    // 对象文件 object.id=product，其中某操作写 object: sku → error 含操作 id
}
func TestLoadMissingFile(t *testing.T) {
    // manifest 引用不存在的 objects/x.yaml → error 含 "objects/x.yaml"
}
```

仓库若未使用 testify，则全部改用标准库断言，不新增依赖。

- [ ] **Step 3: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run TestLoad -v`，预期：编译失败（`Load` 未定义）。
- [ ] **Step 4: 实现 `model.go` 与 `Load`** — 每个文件用 `yaml.NewDecoder` + `KnownFields(true)` 解码进带根键的包装结构；错误统一 `fmt.Errorf("%s: %w", path, err)`。
- [ ] **Step 5: 运行确认通过** — 同上命令，预期 PASS。
- [ ] **Step 6: 提交** — `git add hub/pkg/bizpack && git commit -m "feat(bizpack): 业务网模型与严格加载"`

---

### Task 2: 语义校验

**Files:**
- Create: `hub/pkg/bizpack/issue.go`, `hub/pkg/bizpack/validate.go`
- Test: `hub/pkg/bizpack/validate_test.go`

**Interfaces:**
- Consumes: Task 1 的 `Pack`、`Load`
- Produces:

```go
type Issue struct{ Code, Path, Message string }
const (
    CodeDuplicateID          = "duplicate_id"
    CodeRefUnknown           = "ref_unknown"
    CodeConfirmRequired      = "confirm_required"
    CodePermissionKeyMissing = "permission_key_missing"
    CodeFallbackMissing      = "fallback_missing"
    CodeEnvInPack            = "env_in_pack"
    CodeInvalidEnum          = "invalid_enum"
    CodeExprInvalid          = "expr_invalid"          // Task 3
    CodeConflictOpen         = "conflict_open"         // Task 4
    CodeResolutionIncomplete = "resolution_incomplete" // Task 4
    CodeEvidenceMissing      = "evidence_missing"      // Task 4
)
func Validate(p *Pack) []Issue // 结果按 Path、Code 排序，便于稳定断言
```

Path 格式：`objects[product]`、`operations[product.set_level_price]`、`operations[product.set_level_price].rules[r1]`、`flows[create_product].steps[1]`、`manifest.auth`。

校验项：
- id 唯一：对象、操作、流程、证据、冲突各自命名空间内唯一；同一操作内规则 id 唯一 → `duplicate_id`（加载器不得因重复而覆盖，需把全部元素保留到 `Pack` 中）。
- 引用存在：`Operation.Object`、`Relation.To`（`OutOfScope` 时跳过）、`Relation.Fallback`、`Requirement.Relation`（必须是该操作所属对象的关系名）、`FlowStep.Op`、`Readback.Op`、所有 `Evidence` id、`Auth.PermissionEndpoint` → `ref_unknown`。
- 枚举：`Kind`、`Confirm`（空或 required/none）、`ScopeItem.Status`、`Relation.Cardinality`、`Evidence.Kind`、`Auth.Type == "oauth2"` → `invalid_enum`。
- 写操作 `Confirm != "required"` → `confirm_required`。
- 非权限端点操作 `PermissionKey == ""` → `permission_key_missing`。
- `OutOfScope && Fallback == ""` → `fallback_missing`。
- `Binding.Path` 不以 `/` 开头，或含 `://`，或以 `//` 开头 → `env_in_pack`。

- [ ] **Step 1: 写失败测试**

```go
func TestValidateKpMallClean(t *testing.T)            // Load 样例 → Validate 返回空
func TestWriteOpWithoutConfirm(t *testing.T)          // 把 product.add_tag 的 Confirm 置 "" → 恰有一个 Issue{Code:"confirm_required", Path:"operations[product.add_tag]"}
func TestQueryOpWithoutConfirmIsFine(t *testing.T)    // product.get Confirm "" → 无 confirm_required
func TestDuplicateOperationAcrossFiles(t *testing.T)  // fstest.MapFS：两个对象文件都定义 product.get → 含 duplicate_id
func TestUnknownRefs(t *testing.T)                    // FlowStep.Op="nope"、Readback.Op="nope2"、Evidence 含 "ev:nope" → 三条 ref_unknown，Path 分别指向 flows[...].steps[i]、operations[...]、operations[...]
func TestOutOfScopeRelationNeedsFallback(t *testing.T)// images.Fallback="" → fallback_missing @ objects[product]
func TestMissingPermissionKey(t *testing.T)           // product.create PermissionKey="" → permission_key_missing；auth.list_permission_keys 不报
func TestAbsolutePathRejected(t *testing.T)           // 表驱动：["https://kp.com/a", "//kp.com/a", "admin/a"] → 均 env_in_pack；"/admin/a" → 无
func TestRequirementRelationMustBelongToObject(t *testing.T) // Requires[0].Relation="nope" → ref_unknown
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/bizpack/ -run 'TestValidate|TestWriteOp|TestQueryOp|TestDuplicate|TestUnknownRefs|TestOutOfScope|TestMissingPermission|TestAbsolutePath|TestRequirement' -v`，预期编译失败。
- [ ] **Step 3: 实现 `Validate`** — 按校验类别拆成若干 ≤80 行的私有函数（`checkIDs`、`checkRefs`、`checkEnums`、`checkSafety`），最后统一排序。
- [ ] **Step 4: 运行确认通过** — 同上，预期 PASS。
- [ ] **Step 5: 提交** — `git commit -m "feat(bizpack): 语义校验"`（只 add 本任务文件）

---

### Task 3: 规则表达式编译

**Files:**
- Create: `hub/pkg/bizpack/expr.go`
- Modify: `hub/pkg/bizpack/validate.go`（`Validate` 末尾追加 `checkExprs` 的结果）
- Test: `hub/pkg/bizpack/expr_test.go`

**Interfaces:**
- Produces:

```go
// NewExprEnv 返回编译/求值共用的 CEL 环境；子计划 2 的引擎复用它求值。
// 变量全部为 cel.DynType：input、resp、result，以及包内每个对象 id（如 product、sku）。
func NewExprEnv(p *Pack) (*cel.Env, error)
```

需要编译的表达式及 Path：`Rule.Expr` → `...rules[r1].expr`；`Requirement.Condition` → `operations[x].requires[i].condition`；`Binding.Success` → `operations[x].binding.success`；`Readback.Expect` → `operations[x].readback.expect`。空字符串跳过。编译失败 → `expr_invalid`，Message 带 CEL 错误原文。`Rule.Expr` 与 `Requirement.Condition` 的输出类型必须为 bool 或 dyn，否则同样报 `expr_invalid`。

- [ ] **Step 1: 写失败测试**

```go
func TestKpMallExprsCompile(t *testing.T)   // 样例 Validate 仍为空
func TestUndeclaredVariable(t *testing.T)   // r1.Expr = "input.price <= foo.price" → expr_invalid @ operations[product.set_level_price].rules[r1].expr，Message 含 "foo"
func TestSyntaxError(t *testing.T)          // Binding.Success = "resp.code ==" → expr_invalid @ ...binding.success
func TestNonBoolRule(t *testing.T)          // r1.Expr = "'abc'" → expr_invalid
```

- [ ] **Step 2: 运行确认失败** — `go test ./pkg/bizpack/ -run 'Expr|Undeclared|Syntax|NonBool' -v`
- [ ] **Step 3: 实现 `NewExprEnv` 与 `checkExprs`**（`env.Compile` 后检查 `ast.OutputType()`）
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git commit -m "feat(bizpack): 规则表达式编译校验"`

---

### Task 4: 发布门禁

**Files:**
- Create: `hub/pkg/bizpack/gate.go`
- Test: `hub/pkg/bizpack/gate_test.go`

**Interfaces:**
- Produces: `func CheckPublishable(p *Pack) []Issue` = `Validate(p)` + 以下检查，结果排序后返回；空切片即可发布。

门禁项：
- 冲突 `Status != "resolved"` → `conflict_open` @ `conflicts[c1]`（D1）。
- `Status == "resolved"` 但 `Resolution == nil`、`ResolvedBy == ""`、`ResolvedAt.IsZero()` 或 `Adopted ∉ {code, doc}` → `resolution_incomplete`。
- 操作 `len(Evidence) == 0 && ConfirmedBy == ""` → `evidence_missing` @ `operations[x]`；规则同理 @ `...rules[r]`（§11 第 3 步：无证据即「推测」，必须有人确认）。

- [ ] **Step 1: 写失败测试**

```go
func TestKpMallPublishable(t *testing.T)            // 样例 → 空
func TestOpenConflictBlocks(t *testing.T)           // c1.Status="open" → conflict_open @ conflicts[c1]
func TestResolvedWithoutResolver(t *testing.T)      // Resolution.ResolvedBy="" → resolution_incomplete
func TestInferredRuleNeedsConfirmation(t *testing.T)// r1.Evidence=nil, ConfirmedBy="" → evidence_missing @ operations[product.set_level_price].rules[r1]；
                                                    // 再设 ConfirmedBy="dev@kp" → 该条消失
func TestValidateIssuesAlsoBlock(t *testing.T)      // product.add_tag.Confirm="" → CheckPublishable 含 confirm_required
```

- [ ] **Step 2: 运行确认失败** — `go test ./pkg/bizpack/ -run 'Publishable|Conflict|Resolved|Inferred|AlsoBlock' -v`
- [ ] **Step 3: 实现 `CheckPublishable`**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git commit -m "feat(bizpack): 发布门禁"`

---

### Task 5: 规范化摘要（包级 + 操作级）

**Files:**
- Create: `hub/pkg/bizpack/digest.go`
- Test: `hub/pkg/bizpack/digest_test.go`

**Interfaces:**
- Produces:

```go
func Digest(p *Pack) (string, error)                    // "sha256:" + 64 位小写十六进制
func OperationDigest(p *Pack, opID string) (string, error) // 未知 opID 返回 error
```

规范化：复制一份，`Objects`/`Operations`/`Flows`/`Evidence`/`Conflicts` 按 ID 排序；清空 `Manifest.Objects`、`Manifest.Flows`、`Manifest.Evidence`、`Manifest.Conflicts`、`Sources`（文件布局不影响摘要）；`json.Marshal` 后取 SHA-256。操作摘要 = 对 `{"operation": op, "object": 所属对象}` 做同样的处理。操作级摘要供子计划 4 按操作粒度判定待确认事项是否失效，避免改一个操作就让无关操作失效（对应旧代码 `cap_v1_digest.go` 的问题）。

- [ ] **Step 1: 写失败测试**

```go
func TestDigestFormat(t *testing.T)              // 匹配 ^sha256:[0-9a-f]{64}$
func TestDigestIgnoresOrder(t *testing.T)        // 反转 p.Objects 与 p.Operations 顺序、改 Manifest.Objects 文件顺序 → Digest 相同
func TestDigestChangesOnRule(t *testing.T)       // 改 r1.Expr → Digest 不同
func TestOperationDigestIsolation(t *testing.T)  // 改 r1.Expr → OperationDigest(product.set_level_price) 变，OperationDigest(product.add_tag) 不变
func TestOperationDigestUnknown(t *testing.T)    // "nope" → error
```

- [ ] **Step 2: 运行确认失败** — `go test ./pkg/bizpack/ -run Digest -v`
- [ ] **Step 3: 实现**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git commit -m "feat(bizpack): 规范化包摘要与操作摘要"`

---

### Task 6: 验收清单生成

**Files:**
- Create: `hub/pkg/bizpack/checklist.go`
- Test: `hub/pkg/bizpack/checklist_test.go`

**Interfaces:**
- Produces:

```go
type CaseKind string
const (
    CaseNormal        CaseKind = "normal"
    CaseRuleViolation CaseKind = "rule_violation"
    CaseFlow          CaseKind = "flow"
)
type Case struct {
    ID          string   // normal:<op> | rule:<op>/<rule> | flow:<flow>
    Kind        CaseKind
    OperationID string   // flow 用例为空
    RuleID      string   // 仅 rule_violation
    FlowID      string   // 仅 flow
    Writes      bool     // 涉及写操作；D12：无测试实例时 Studio 只自动跑 Writes=false 的用例
}
func GenerateChecklist(p *Pack) []Case // 按 ID 排序
```

规则：每个操作一条 `normal`；每条规则一条 `rule_violation`；每个流程一条 `flow`。`Writes`：操作 kind 非 query 时为 true；规则违规用例沿用其操作；流程中任一步是写操作即为 true。具体入参与断言由子计划 6 的 Studio 填充，本任务只生成清单骨架。

- [ ] **Step 1: 写失败测试**

```go
func TestChecklistCoverage(t *testing.T) // 样例：normal 数 == len(p.Operations)；含 "rule:product.set_level_price/r1"（Kind rule_violation, Writes true）；
                                         // 含 "flow:create_product"（Writes true）；含 "normal:product.get"（Writes false）
func TestChecklistSortedAndStable(t *testing.T) // 两次调用结果 reflect.DeepEqual，且 ID 升序
```

- [ ] **Step 2: 运行确认失败** — `go test ./pkg/bizpack/ -run Checklist -v`
- [ ] **Step 3: 实现**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 提交** — `git commit -m "feat(bizpack): 验收清单生成"`

---

### Task 7: 证据变化影响分析

**Files:**
- Create: `hub/pkg/bizpack/impact.go`
- Test: `hub/pkg/bizpack/impact_test.go`

**Interfaces:**
- Produces:

```go
type ImpactReport struct {
    ChangedEvidence []string // 当前哈希与包内不同
    MissingEvidence []string // 当前扫描中找不到
    Objects         []string // 对象 id
    Operations      []string // 操作 id（自身证据或其任一规则证据受影响）
    Rules           []string // "<op>/<rule>"
}
// current: 证据 id → 本次重扫得到的 content_hash（子计划 6 的重扫产出）
func Impact(p *Pack, current map[string]string) ImpactReport // 所有切片升序、无重复；无变化时各切片为空（非 nil 亦可，测试用 len 判断）
```

- [ ] **Step 1: 写失败测试**

```go
func TestImpactNoChange(t *testing.T)       // current = 包内全部哈希 → 各列表 len 为 0
func TestImpactRuleEvidence(t *testing.T)   // 改 ev:sku-price-validator 的哈希 → ChangedEvidence == [ev:sku-price-validator]；
                                            // Rules == [product.set_level_price/r1]；Operations == [product.set_level_price]；Objects 为空
func TestImpactMissing(t *testing.T)        // current 删去 ev:product-entity → MissingEvidence == [ev:product-entity]；Objects == [product]
```

- [ ] **Step 2: 运行确认失败** — `go test ./pkg/bizpack/ -run Impact -v`
- [ ] **Step 3: 实现**
- [ ] **Step 4: 运行确认通过**
- [ ] **Step 5: 门禁** — `cd hub && go test ./... && go vet ./pkg/bizpack/...`；`bash scripts/check-file-size.sh hub/pkg/bizpack`，全部通过。
- [ ] **Step 6: 提交** — `git commit -m "feat(bizpack): 证据变化影响分析"`

---

## 自检记录

- 设计覆盖：§9.1–9.6 → Task 1/6；§11 第 3 步「无证据需确认」→ Task 4；§11 第 6 步、D3 → Task 6；§11 第 8 步、D4 → Task 7；§14 写操作确认、默认拒绝 → Task 2；D1 冲突 → Task 4；D7 包内不含环境信息 → Task 1/2。§10、§12、§13 及 Studio 界面不在本子计划范围，由子计划 2–6 承接。
- 类型一致：`Issue`、`Pack`、`Case`、`ImpactReport` 名称在各任务间一致；问题码常量全部在 Task 2 定义。
