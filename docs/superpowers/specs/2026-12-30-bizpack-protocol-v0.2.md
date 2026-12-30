# BizPack 业务包协议规范（v0.2）

> 状态：已批准定稿（结合五方架构评审与场景 1/2 A2UI 会话协同闭环修订）
> 日期：2026-12-30
> 协议标识：`apiVersion: bizpack.fde.dev/v0.2`
> 配套总体设计：[2026-12-30-studio-business-network-design.md](./2026-12-30-studio-business-network-design.md)

---

## 1. 设计准则与硬边界

1. **AI 只是辅助，脚本是唯一裁判**：无 AI 时开发人员可纯手动编写或从 OpenAPI/HAR/curl 导入；AI 生成与手写产物走同一套 `fde pack validate / evidence / test` 静态与实测门禁。
2. **包与环境彻底分离**：包只描述「做什么、怎么转换、什么规则、怎么填表」，严禁包含 `baseUrl`、token、OAuth client 密钥或测试种子 ID；解码器默认 `unknown_fields: reject`。
3. **单向无环六层结构（Strict DAG）**：下层可被上层多处复用，严禁反向引用与组合环，支持单文件（`---` 多文档 YAML）与多文件目录两种源码形态，编译打包为单一不可变文件 `<id>-<version>.fdepack`。
4. **CEL 无脚本编排 + 内置纯函数**：全部数据转换、条件联动与校验规则使用受成本上限保护的 CEL，不写任意脚本；针对老后台高频痛点内置十进制金额、双向字段编解码、树拍平与笛卡尔积合并纯函数。
5. **会话是唯一主线，A2UI 表单只改草稿不直写**：所有表单（单属性块或多属性块动态拼接）仅作为会话草稿的可视投影（A2UI 模式），**绝不直接调用业务写接口**；UI 降级时退化为会话逐项问答；变更差异展示与「确认保存」唯一收口在会话流消息中。

---

## 2. 六层单向架构与目录约定

```
kp-mall/
  pack.yaml            # 包清单、菜单范围、OAuth 声明、安全上限
  shared/              # ① 公共纯数据层：类型、双向编解码器(codecs)、响应包络、分页、上下文参数声明、CEL 宏
  requests/            # ② 原子接口层：HTTP 请求(必填 effect)、上传通道、远程动态字典(value_sets)
  objects/             # ③ 业务对象层：领域字段(含敏感/透传标记)、关联关系、树结构、接口↔领域双向映射(mappings)
  operations/          # ④ 业务操作层：prepare/rules/commit(含全量覆盖安全补丁)/readback、组合操作、状态驱动推荐
  ui/                  # ⑤ A2UI 表单块层：按需覆写操作的输入块(Section)，支持多块动态拼成单张复合表单
  evidence/            # ⑥ 证据与冲突层：源码/文档定位锚点与冲突人工裁决记录
  tests/               # 【不打进 .fdepack】离线样本、测试环境夹具(fixtures)与 Agent 编排评测(evals)
```

- **单向依赖铁律**：`⑥ → ⑤ → ④ → ③ → ② → ①`。
  - ① `shared` 严禁引用任何 `request`/`object`/`operation`/`ui_section`。
  - ③ `object` **不维护** `operations`/`actions` 列表（消除双向环与多人协作 Git 冲突），统一由 ④ `operation` 通过 `object` + `role` 单向挂载。
  - ⑤ `ui_section` 通过 `for_operation` 单向绑定 ④ `operation`（每操作至多一个覆写块，未声明时由引擎按 `input` 自动推导默认表单块）。
- **统一 ID 与引用语法**：
  - 除 `pack.id`（`^[a-z][a-z0-9-]*$`，如 `kp-mall`）外，所有元素定义 `id` 均不带类型前缀，统一采用 `<namespace>.<name>`（`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`，如 `mall.product`、`mall.sku.list`）。
  - 单一目标类型的字段直接填 `<id>`（如 `envelope: mall.kp`、`call: mall.sku.list`）；多态引用使用 `<kind>:<id>[#/<subkind>/<key>]`（如 `$ref: "type:mall.Money"`、`$ref: "value_set:mall.member_levels"`、`subject: "operation:mall.product.set_level_price#/rules/r1"`）。
- **确定性加载**：`pack.yaml` 的 `includes` 按字典序加载 YAML 1.2 核心子集（禁用 YAML 锚点/别名与隐式布尔 `on/off/yes/no`）；同 `kind` 下重复 `id` 直接报错。

---

## 3. 各层数据契约

### 3.1 `pack.yaml`（包清单）

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: pack
id: kp-mall
version: 1.0.0
security_epoch: 1                        # 单调递增安全基线，Hub 防漏洞旧包降级
title: KP 商城
scope:                                   # 老后台菜单清单 = 迁移进度分母
  - { id: product_mgmt, menu: 商品管理/商品列表, status: in_scope, phase: 1 }
  - { id: material_lib, menu: 素材管理,         status: out_of_scope }
auth:
  type: oauth2                           # 标准 OAuth 2.1 + PKCE(S256) + RFC 8707 resource 绑定
  required_scopes: [openid, mall.product]
  permission_keys_request: mall.auth.permission_keys
  user_id_expr: "data.user_id"
  keys_expr: "data.permission_keys"
  permission_cache_ttl_s: 60
defaults:
  envelope: mall.kp
  headers_profile: mall.kp_default
limits:
  compose_max_depth: 2
  foreach_max: 50
  max_writes_per_confirm: 50             # 展开后单次确认最大写请求数，防笛卡尔积写风暴
  query_page_max: 100                    # 上游单页参数封顶
  max_response_bytes: 2097152            # 单次 HTTP 响应流上限 2MB
  llm_max_bytes: 16384                   # 送入大模型上下文预算 16KB
  llm_max_rows: 20                       # 送入大模型列表预览行数上限
```

*(注：打包工具 `fde pack build` 自动扫描 AST 生成 `engine.features` 写入产物清单，禁止手填漏报。)*

### 3.2 ① 公共层 `shared/`

内置精确金额与老后台双向编解码器（`codecs`），消灭 70% 重复手写 CEL 与 IEEE 754 浮点精度事故：

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: shared
id: mall.common
types:                                   # 标准 JSON Schema 2020-12 子集 + decimal 扩展
  Money:   { type: decimal, scale: 2, min: "0.00", unit: CNY }
  Level:
    type: string
    enum: [normal, vip, svip]
    x-labels:  { normal: 普通价, vip: VIP价, svip: SVIP价 }
    x-aliases: { vip: [会员价, VIP, 金卡], svip: [超级会员, 黑卡] }
codecs:                                  # wire(接口传输态) ↔ domain(领域干净态) 双向可逆转换
  money_fen:     { wire: integer, domain: decimal, scale: 2, factor: 100 }
  sale_status:   { wire: integer, domain: string,  map: { 1: on_sale, 0: off_sale, 2: draft } }
  yn_bool:       { wire: string,  domain: boolean, map: { "Y": true, "N": false } }
  snowflake_str: { wire: string,  domain: string } # 严禁将 64 位雪花 ID 当 float/number 处理
  cn_datetime:   { wire: string,  domain: timestamp, format: "2006-01-02 15:04:05", tz: "Asia/Shanghai" }
context_params:                          # 运行态会话注入的租户/门店上下文参数（具体值不进包）
  shop_id: { header: X-Shop-Id, required: false, description: 当前操作门店 ID }
headers_profiles:
  kp_default: { X-Client-Type: "'fde-agent'" }
envelopes:
  kp:
    success: "resp.status == 200 && is_json(resp) && resp.body.code == 0"
    data:    "resp.body.data"
    error:   "is_json(resp) ? string(resp.body.msg) : 'HTTP ' + string(resp.status)"
    errors:
      - { when: "resp.status == 401 || (is_json(resp) && resp.body.code == 401)", category: auth_expired, retryable: false }
      - { when: "resp.status == 403 || (is_json(resp) && resp.body.code == 403)", category: permission_denied, retryable: false }
      - { when: "is_json(resp) && resp.body.code == 409", category: conflict, retryable: false }
      - { when: "is_json(resp) && resp.body.code == 400", category: validation_failed, retryable: false }
      - { when: "resp.status == 429", category: rate_limited, retryable: true }
      - { when: "resp.status >= 500", category: retryable_upstream, retryable: true }
paginations:
  kp_post_page:
    style: page                          # page | offset | cursor
    in: body                             # query | body
    base: 1                              # 0 或 1
    page_param: pageNum
    size_param: pageSize
    max_size: 100
    items_expr: "data.records"
    total_expr: "int(data.total)"
exprs:                                   # 卫生内联 CEL 宏（禁递归，展开后受 AST 节点上限 2000 保护）
  match_sku_by_name:
    params: [{ name: skus, type: list }, { name: target_name, type: string }]
    expr: "skus.filter(s, s.name == target_name)"
```

### 3.3 ② 原子接口层 `requests/`（含上传通道与动态字典）

- **`effect` 必填且默认拒绝**：`read | idempotent_write | write | destructive`；`POST` 查询必须显式标 `effect: read` 并附 `evidence`；只读阶段、回读、关联加载、动态字典静态强制仅能调用 `effect: read`。
- **路径与出站沙箱**：`path` 仅允许 `/` 开头单斜杠相对路径与 `{slot}` 单段模板槽位（引擎硬拒 `..`、`/`、`\`、`;`、`%`、`//`）；出站禁重定向、校验真实解析 IP；OSS 上传请求强制剥离业务平台 `Authorization` 头并区分 `upload_url`（禁止落盘/入模）与 `object_url`（校验存储域名白名单）及文件真实魔数。

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: mall.product.search
effect: read
method: POST                             # 支持老后台 POST JSON 分页查询
path: /admin/product/page
content_type: json                       # json | form | multipart
pagination: mall.kp_post_page
params:
  type: object
  additionalProperties: false
  properties:
    keyword:      { type: string }
    category_ids: { type: array, items: { type: string } }
    status:       { type: string, enum: [on_sale, off_sale, draft] }
body:
  omit_if_null: true                     # 未填筛选条件自动省略键，避免老 SQL 把 null 当精确匹配
  fields:
    keyword:     "params.keyword"
    categoryIds: "params.category_ids"
    saleSts:     "codec_encode('mall.sale_status', params.status)"
response:
  item_mapping: mall.product_wire        # 自动按双向映射解码列表元素
evidence: [mall.ev.product_page_ctrl]
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: mall.product.raw_detail
effect: read
method: GET
path: /admin/product/{id}
path_params: { id: "params.id" }
params:
  type: object
  required: [id]
  additionalProperties: false
  properties: { id: { type: string } }
response:
  mapping: mall.product_wire
  keep_raw: true                         # 保留原始全量 JSON 供 read_modify_write 原样回传未改字段
---
apiVersion: bizpack.fde.dev/v0.2
kind: request
id: mall.product.save_full
effect: write
method: POST
path: /admin/product/save
idempotency: { mode: header, key: X-Request-Id }   # header | body_field | none
params: { type: object }                 # 由 mapping 或 read_modify_write 注入
body: { raw_expr: "params.payload" }
response:
  data_schema:
    type: object
    required: [id]
    properties: { id: { type: string } }
---
# 独立无状态上传通道（支持 multipart_proxy | presigned_put | post_policy）
apiVersion: bizpack.fde.dev/v0.2
kind: upload_channel
id: mall.product_image_oss
style: post_policy                       # 兼容阿里云 OSS / 腾讯 COS 204 空响应表单直传
presign_request: mall.oss.policy         # 必须为 effect: read
accept: [image/png, image/jpeg, image/webp]
max_mb: 5
max_count: 9
form_fields:
  key:            "data.dir + '/' + upload.uuid + upload.ext"
  policy:         "data.policy"
  OSSAccessKeyId: "data.accessId"
  signature:      "data.signature"
file_field: file
object_url_expr: "data.host + '/' + form.key"
---
# 远程动态字典（告别写死 enum，运营后台新增标签/等级无需重发包）
apiVersion: bizpack.fde.dev/v0.2
kind: value_set
id: mall.product_tags
load_request: mall.tag.list_all          # 必须为 effect: read
value_expr: "string(item.id)"
label_expr: "item.name"
cache_ttl_s: 60
```

### 3.4 ③ 业务对象层 `objects/`（含接口双向映射 `mappings`）

- **敏感与大字段单一真源**：`sensitivity: public | internal | confidential | pii` 仅在对象/类型层声明一次（修复双写漏脱敏，禁止污点字段拼入报错文案）；富文本等巨型字段标 `opaque_to_llm: true`（不送入大模型，防爆 Token 与幻觉篡改，但在 `read_modify_write` 中 100% 原样保全）。
- **指代与同名消歧**：`identity` 声明 `disambiguate_by`（同名商品展示编码/价格/分类/更新时间供用户点选）与 `summary_fields`（列表入模默认摘要投影）。

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.product
scope_ref: product_mgmt
title: 商品
identity:
  key: id
  display: name
  match_fields: [id, spu_code, name]
  disambiguate_by: [spu_code, status, price, category_name]
  summary_fields: [id, spu_code, name, status, price]
fields:
  id:           { type: string }
  spu_code:     { type: string, title: 商品编码 }
  name:         { type: string, title: 商品名称 }
  status:       { type: string, enum: [on_sale, off_sale, draft], x-labels: { on_sale: 在售, off_sale: 下架, draft: 草稿 } }
  price:        { $ref: "type:mall.Money", title: 原价 }
  cost_price:   { $ref: "type:mall.Money", title: 成本价, sensitivity: confidential }
  category_id:  { type: string, title: 商品分类 }
  tag_ids:      { type: array, items: { $ref: "value_set:mall.product_tags" }, title: 商品标签 }
  images:       { type: array, items: { type: object, properties: { url: { type: string }, is_cover: { type: boolean }, sort: { type: integer } } }, title: 商品图片 }
  detail_html:  { type: string, title: 商品详情, opaque_to_llm: true }
  version:      { type: integer, title: 乐观锁版本 }
relations:
  skus:
    to: mall.sku
    cardinality: many
    load_request: mall.sku.list
    bind: { product_id: "self.id" }
  category:
    to: mall.category
    cardinality: one
  materials:
    to: mall.material
    cardinality: many
    out_of_scope: true
    fallback_hint: 本期暂未接入素材库，请直接上传图片或前往老后台选择
    legacy_page_path: /admin/material/pick
evidence: [mall.ev.product_entity]
---
apiVersion: bizpack.fde.dev/v0.2
kind: object
id: mall.category
scope_ref: product_mgmt
title: 商品分类
identity: { key: id, display: name, summary_fields: [id, name, parent_id] }
tree:                                    # 支持引擎内置 tree_flatten(nodes, 'children')
  parent_field: parent_id
  children_field: children
  path_separator: " > "
  selectable: leaf_only
fields:
  id:        { type: string }
  name:      { type: string }
  parent_id: { type: string }
---
apiVersion: bizpack.fde.dev/v0.2
kind: mapping
id: mall.product_wire
object: mall.product
fields:
  id:          { wire: prod_id,    codec: mall.snowflake_str }
  spu_code:    { wire: spu_cd }
  name:        { wire: prod_nm }
  status:      { wire: sale_sts,   codec: mall.sale_status }
  price:       { wire: min_prc,    codec: mall.money_fen }
  cost_price:  { wire: cost_prc,   codec: mall.money_fen }
  category_id: { wire: cat_id,     codec: mall.snowflake_str }
  tag_ids:     { wire: tag_id_lst }
  images:      { wire: img_list }
  detail_html: { wire: detail_html }
  version:     { wire: ver }
```

### 3.5 ④ 业务操作层 `operations/`

操作是业务网的核心能力单元，也是**可动态拼接的业务侧面（Aspect）**：

- **检索与渐进披露元数据**：`domain`、`exposure: primary | on_demand | internal_only`、`when_to_use` / `when_not_to_use`、`intents`（含 `phrases` / `not_for` / `examples`，仅用于检索索引与自动生成评测，禁作关键词硬路由）。
- **`prepare` → `rules` → `commit` → `readback` 四段式**：
  1. **`prepare`**：仅允许 `effect: read` 调用、`let` 与 `select`（`cardinality: one | optional_one`，强制声明 `on_empty` 与 `on_ambiguous`，**严禁 `[0]` 强取首条**）。产出冻结的目标主键与 `before` 快照。
  2. **`rules`**：CEL 规则支持**双源求值**——单独修改已有商品（场景 1）时，参考值从 `prepare` 实查快照读取；与新建/修改原价拼在同一份复合会话草稿（场景 2）时，参考值直接从同草稿上游块（`draft`）读取，规划期与填表期即可实时校验！
  3. **`commit`**：
     - `mode: direct`：调用单次写请求；
     - `mode: read_modify_write`：针对老后台全量覆盖接口，先读 `keep_raw` 原始全量 DTO，仅按 `patch` 路径写入本次修改字段，其余字段 100% 原样透传，并在回读时强制核对 `preserve_assert` 防置空哨兵；
     - **同端点自动合并（`merge_group`）**：同一对象的多个属性块操作（如 `create_basic`、`set_level_price`、`set_tags`）若指向同一个底层全量保存请求且声明相同 `merge_group: product_full_save`，当用户在场景 2 中将它们拼成一张表单并确认保存时，引擎可将各块 `patch` 合并为**单次保存调用**；若底层是独立分步接口，则按 `depends_on` 拓扑顺序依次执行并自动传递前步 `output`（如刚生成的 `product_id`）。
  4. **`precheck` 与 `readback`**：更新操作默认开启 `precheck`（提交瞬间重跑 `prepare` 核心读请求比对快照或 `version`，防并发覆盖）；`readback` 支持 `retry` 退避应对主从/ES 延迟，超时或不一致一律置 `UNKNOWN_OUTCOME` 并阻断后续写步骤。

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: operation
id: mall.product.create_basic
object: mall.product
role: create                             # list | get | create | update | delete | action
aspect: basic                            # 同一对象上的属性块标识，供复合表单拼接去重
domain: product
exposure: primary
title: 创建商品基本信息
when_to_use: 新建商品并填写名称、分类、原价、主图等基础属性
permission_keys: { all_of: ["product:create"] }
confirm: required                        # 写操作静态强制 required
input:
  type: object
  required: [name, category_id, price]
  additionalProperties: false
  properties:
    name:        { type: string, title: 商品名称, minLength: 1, maxLength: 120 }
    category_id: { type: string, title: 商品分类 }
    price:       { $ref: "type:mall.Money", title: 原价 }
    images:      { type: array, title: 商品图片, x-upload-channel: mall.product_image_oss,
                   items: { type: object, properties: { asset_id: { type: string }, url: { type: string }, is_cover: { type: boolean }, sort: { type: integer } } } }
output_schema:
  type: object
  required: [product_id, price]
  properties:
    product_id: { type: string }
    price:      { $ref: "type:mall.Money" }
effects:
  - { kind: create, object: mall.product, aspects: [basic], produces_key: "output.product_id" }
rules:
  - { id: r_price_pos, expr: "decimal(input.price) > decimal('0.00')", message: 商品原价必须大于 0, evidence: [mall.ev.product_save_validator] }
commit:
  mode: direct
  call: mall.product.save_full
  with: { payload: "mapping_encode('mall.product_wire', input)" }
  output_expr: "{ 'product_id': data.id, 'price': input.price }"
readback:
  call: mall.product.raw_detail
  with: { id: "commit.output.product_id" }
  retry: { max_attempts: 3, backoff_ms: [300, 800, 1500] }
  expect: "readback.name == input.name && readback.price == input.price"
recommend:                               # 状态驱动的下一步推荐
  - { id: next_level_price, priority: 1, reason: 可继续配置会员等级价格, op: mall.product.set_level_price }
  - { id: next_tags,        priority: 2, reason: 可为新品添加分组与标签, op: mall.product.set_tags }
evidence: [mall.ev.product_save_ctrl]
---
apiVersion: bizpack.fde.dev/v0.2
kind: operation
id: mall.product.set_level_price
object: mall.product
role: action
aspect: level_price
domain: product
exposure: primary
title: 配置等级价格
when_to_use: 设置或修改商品各 SKU / 会员等级（普通、VIP、SVIP）的价格
when_not_to_use: 修改商品基础原价请使用修改商品基本信息
intents:
  phrases: [配置等级价格, 改VIP价, 设置会员价]
  not_for: [改商品原价]
  examples:
    - { text: "把它的 VIP 价设为 99", slots: { items: [{ level: vip, price: "99.00" }] } }
permission_keys: { all_of: ["price:set"] }
confirm: required
input:
  type: object
  required: [product_id, items]
  additionalProperties: false
  properties:
    product_id:
      type: string
      title: 商品
      x-from-context: mall.product.id    # 场景 1 自动取当前焦点商品
      x-from-upstream:                   # 场景 2 同草稿含 create_basic 时自动绑定其产出并在表单隐藏
        aspect: basic
        output_field: product_id
    items:
      type: array
      title: 等级价格明细
      minItems: 1
      items:
        type: object
        required: [level, price]
        properties:
          sku_id: { type: string }
          level:  { $ref: "type:mall.Level" }
          price:  { $ref: "type:mall.Money" }
output_schema:
  type: object
  required: [product_id, updated_count]
  properties:
    product_id:    { type: string }
    updated_count: { type: integer }
requires:
  - id: req_product_exists
    satisfiable_by_aspect: basic         # 规划期可被同草稿的 basic 创建块满足（不死锁！）
    runtime_expr: "has(prepare.product.id)"
    hint: 请先指定或创建商品
prepare:                                 # 仅在 product_id 已存在（非未提交新建草稿）时执行
  when: "input.product_id != '$pending'"
  steps:
    - id: product
      call: mall.product.raw_detail
      with: { id: "input.product_id" }
rules:
  - id: r_not_exceed_base
    # 双源基准价：同草稿正在建/改原价则取草稿原价，否则取库中实查原价
    expr: >
      input.items.all(it,
        decimal(it.price) <= decimal(has(draft.basic.price) ? draft.basic.price : prepare.product.price)
      )
    message: 等级价格不能高于商品原价
    evidence: [mall.ev.sku_price_validator]
  - id: r_svip_le_vip
    expr: >
      !input.items.exists(v, v.level == 'vip') || !input.items.exists(s, s.level == 'svip') ||
      decimal(input.items.filter(s, s.level == 'svip')[0].price) <= decimal(input.items.filter(v, v.level == 'vip')[0].price)
    message: SVIP 价不能高于 VIP 价
    confirmed_by: dev@kp                 # 若老代码未写但业务确认需要，显式标人工确认后门禁放行
commit:
  mode: read_modify_write
  load_step: product                     # 复用 prepare 已加载的原始 DTO；若来自新建后续步则现拉一次
  patch:
    - { path: "levelPrices", value: "input.items", merge_by: "sku_id + ':' + level" }
  preserve_assert: [detail_html, "size(images)"]
  optimistic_lock: { field: version }
  call: mall.product.save_full
  output_expr: "{ 'product_id': input.product_id, 'updated_count': size(input.items) }"
readback:
  call: mall.product.raw_detail
  with: { id: "input.product_id" }
  retry: { max_attempts: 3, backoff_ms: [300, 800, 1500] }
  expect: "size(readback.images) == size(prepare.product.images)"
evidence: [mall.ev.level_price_ctrl, mall.ev.level_price_doc]
```

*(组合操作 `compose` 仍支持预定义固定高频套餐，其权限自动取所有子操作 `permission_keys` 的并集，子操作 `rules`/`precheck`/`readback` 不可关闭。)*

---

## 4. ⑤ A2UI 表单块层 `ui/` 与会话协同契约

### 4.1 A2UI 核心交互铁律

1. **表单不直写，只驱动会话草稿（`SessionPlanDraft`）**：
   - 当用户发起单操作缺必填参数（**场景 1**：建完商品后说「配置等级价」但未给价格），或一次提出同一对象的多项配置（**场景 2**：「创建商品并带等级价格」），会话引擎创建一份版本化的 **`SessionPlanDraft`（含 1..N 个 Section）**。
   - **有 UI 客户端**（Web `inline_card` / `side_panel` / `hosted_view`）：将命中的 1..N 个 `ui_section` **上下拼接为同一张 A2UI 表单**；用户手填控件产生 `draft_patch` 事件更新会话草稿，用户在聊天框口述（「VIP 设 99，SVIP 88」）同样由 Agent 发 `draft_patch` 更新同一份草稿，双向实时同步（按字段/单元格路径合并，避免整表 409 冲突）。
   - **UI 降级客户端**（纯文本 / 窄屏折叠）：同一份 `SessionPlanDraft` 自动退化为会话中按 Section 与必填字段逐个问答收集。
   - **表单内绝不弹保存确认框，也不直调写接口**：草稿填齐且 CEL 规则实时校验通过后，用户点表单「完成填写」或在对话确认填完，控制权回到会话流。
2. **差异对比与「确认保存」唯一收口在会话流**：
   - 会话引擎在聊天流输出**权威变更差异消息**（新建展示各块摘要；修改展示「改前 → 改后」仅变更项，`null` 强制显示「未设置/未核实」严禁转 `0`，降价超 30% 或下架等高风险项高亮置顶）+ `[确认保存]` / `[继续修改]` 按钮。
   - 若用户在点保存前又改了表单或发话修改，草稿 `revision + 1`，旧确认卡立即失效并生成新差异确认卡。
   - **禁止口头文字触发写入**：只有点击绑定单次服务端 `confirm_token`（锁定 `tenant_id + user_id + pack_digest + op_digests + pe + draft_revision + exp`）的 `[确认保存]` 按钮，引擎才重验权限/熔断、先写 `WRITE_INTENT` 审计日志，再执行 `commit` 与 `readback`。

### 4.2 默认推导与 `extends: auto` 按需局部覆写

不写任何 `ui/` 文件时，引擎按 `operation.input` 自动推导标准表单块（`Money`→两位小数金额框、`enum+x-labels`→单选/下拉、`value_set`→远程搜索下拉、`x-upload-channel`→多图上传画廊、`x-from-upstream` 同草稿已满足字段→自动隐藏、`x-from-context`→顶部只读对象胶囊）。

只有需要精细排版或二维矩阵时才写 `kind: ui_section`：

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: ui_section
id: mall.ui.level_price_section
for_operation: mall.product.set_level_price
extends: auto                            # 继承默认推导，只覆写 items 字段控件
preferred_surface: side_panel            # inline_card | side_panel | hosted_view
overrides:
  fields:
    items:
      widget: table_editor               # 受控电商组件：table_editor | spec_matrix | tree_select | remote_select | media_gallery | block_editor
      rows_from: "has(prepare.product.skus) && size(prepare.product.skus) > 0 ? prepare.product.skus : [{'id': 'default', 'name': '默认规格', 'status': 'on_sale'}]"
      row_key: id
      row_label: name
      columns_type: "type:mall.Level"    # 自动带出 enum 与中文 x-labels
      cell:
        value_type: "type:mall.Money"
        dirty_only: true                 # 只收集填写/改动过的单元格
        disabled_when: "row.status != 'on_sale'"
        disabled_reason: 已下架规格不可调价
      batch_fill: [column_set, column_discount]
      mobile_compact: accordion_cards    # 手机 PWA (<640px) 自动降级为手风琴卡片 + 数字小数键盘
```

- **受控组件集合（严禁任意 HTML/JS）**：基础表单控件 + 5 个一期必选电商组件（`table_editor` 二维表、`spec_matrix` 保留 `skuId` 的多规格笛卡尔积矩阵、`tree_select` 树选择器、`remote_select` 远程搜索选择、`media_gallery` 多图上传拖拽排序）+ 可选轻量图文块 `block_editor`。
- **范围外老后台外链（`legacy_page`）**：用于跳老后台现成页面（如素材库），新标签页 `noopener noreferrer` 打开、严禁拼入任何 FDE 凭证，移动端不支持时自动优先提示替代操作（如手机相册直接上传），切回会话后必须触发 `effect: read` 回读核实。

---

## 5. ⑥ 证据、冲突与 `.fdepack` 产物格式

### 5.1 证据与冲突

```yaml
apiVersion: bizpack.fde.dev/v0.2
kind: evidence
id: mall.ev.sku_price_validator
source_type: code                        # code | doc | openapi | db_schema | har_probe
material: kp-backend                     # 项目级资料登记 ID（资料路径不进包）
locator:
  file: src/main/java/com/kp/mall/validator/SkuPriceValidator.java
  symbol: SkuPriceValidator.validateLevelPrice   # 抗行号漂移锚点
  lines: "42-58"
content_hash: sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
reproducible: true                       # Git/远程资料为 true；本机散落文件为 false（发布需人工签字）
---
apiVersion: bizpack.fde.dev/v0.2
kind: conflict
id: mall.conflict.level_price_floor
subject: "operation:mall.product.set_level_price#/rules/r_not_exceed_base"
code_says: { text: 等级价 <= 原价,   evidence: mall.ev.sku_price_validator }
doc_says:  { text: 等级价 >= 成本价, evidence: mall.ev.level_price_doc }
default: code                            # 执行默认以代码为准
status: resolved                         # open | resolved（存在任一 open 则阻断打包发布）
resolution:
  adopted: code
  resolved_by: dev@kp
  resolved_at: "2026-12-30T00:00:00Z"
  note: 与业务确认产品文档已过期，成本价保护另走促销审批
```

### 5.2 `.fdepack` 单文件归档与三层摘要

`fde pack build` 生成确定性 ZIP/TAR.GZ 归档 `<id>-<version>.fdepack`（解包器硬拒绝对路径、`..`、软链、重复条目与高膨胀比炸弹）：

1. `bundle.jcs.json`：将包内 6 层声明规范化排序后按 **RFC 8785（JCS）** 输出的确定性 JSON（彻底消除跨语言 YAML 解析差异）。
2. `manifest.json`：
   - `semantic_digest`：执行与校验语义摘要（不含 UI 文案与审批时间戳）；
   - `operation_digests`：`map[operation_id]sha256`（单操作摘要——升级包时仅摘要变化的操作使在途草稿失效，无关操作不受影响）；
   - `bundle_digest`：`bundle.jcs.json` 完整 SHA-256；
   - `engine.features`：自动扫描得出的引擎能力列表（如 `["commit.read_modify_write", "ui.table_editor", "upload.post_policy"]`）。
3. `attestation.json` + `attestation.sig`（**外层 Ed25519 签名信封**，不反写进 `bundle.jcs.json`，保证构建 100% 可复现）：记录 `validate` / `evidence` / `test` 通过报告、冲突解决摘要、`reproducible: false` 人工确认记录及签发密钥 `key_id`。Hub 安装时独立重跑 `validate` 安全不变量、验签并核对 `security_epoch`。

---

## 6. 统一命令行与测试夹具（`fde pack`）

Studio 界面按钮、开发者终端与 Git CI 调用**完全同一个核心库/CLI**：

- `fde pack validate <dir|file|.fdepack>`：解码、单向 DAG 无环、ID/引用存在性、`request.effect` 铁律、写操作 `confirm: required`、权限 key 全覆盖、无环境信息泄漏、完整静态符号表与 CEL 类型/AST 规模编译检查。
- `fde pack evidence <dir> --materials <project-materials.yaml>`：按 LF 归一化重算可复现资料哈希（行号偏移时尝试通过 `symbol` 定位提示行号漂移），输出变更影响报告（受影响的对象、操作、规则）。
- `fde pack test <dir>`：
  - `--offline`：使用 `tests/samples/*.json` 抓包样本离线测试 `codecs`、`mappings`、`envelopes` 与 CEL 规则；
  - 在线测试环境模式：读取**不进 `.fdepack`** 的 `tests/fixtures.yaml`（`setup` 注入带唯一运行前缀的测试商品，`teardown` 支持软删/下架归档避免与 `delete: null` 死锁；跑每操作正常用例、`overwrite_regression` 防全量保存置空用例、以及每条规则的违规用例——若老系统后端漏写校验意外返回成功，自动回滚快照并标黄告警 `legacy_validation_gap` 供开发确认）。
- `fde pack eval <dir>`：从 `intents`、`input.required`、`disambiguate_by`、`requires.satisfiable_by_aspect` 自动在 Mock 引擎上生成「选操作、缺参唤起 A2UI 草稿、同名消歧、场景 2 多块合表、中途改口更新草稿」回归评测。
- `fde pack diff <old.fdepack> <new.fdepack>`：输出操作/规则/权限增删改与破坏性变更报告。
- `fde pack build` / `fde pack unpack`：构建与解包 `.fdepack`（支持从 `.fdepack` 还原为分层源码目录继续开发）。
