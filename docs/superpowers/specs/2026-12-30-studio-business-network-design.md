# FDE Studio 业务网接入设计（路径 B：业务对象模型 + 声明式操作）

> 状态：设计稿（待用户批准）
> 日期：2026-12-30
> 来源：2026-12-30 需求同频会话（用户明确要求「抛弃历史包袱」，本设计不受现有代码与旧设计约束）
> 标注约定：**【已定】** = 用户在会话中亲口确认；**【设计决定】** = 设计者的判断，可被用户推翻；**【留给实现】** = 实现者可自行决定。

---

## 1. 意图与为什么

企业员工（运营、店长等）的日常操作大量耗在老系统后台里：以 kp 商城的**商品管理**为例，商品列表、基本信息、等级价格、详情页、分组、标签「像一张网，有很多关联点」，配置、编辑、改价、配图都很耗时。

FDE 的目标：**让员工对 FDE Agent 说一句话，就能安全地查询和操作已有业务系统**；员工的日常操作随一期期交付，逐步从老后台迁到 Agent（全量迁移是长期过程）。

Studio 的价值：**大幅降低接入成本（按人天衡量）**。接入最耗时的是两件事【已定】：

1. **看懂**：接口、字段含义、对象关联；
2. **理规则**：校验、约束、步骤先后顺序；

并且交付物必须让员工用起来**连贯**（跨步骤引导 + 上下文指代）。这些知识**主要在代码和文档里**【已定】，不依赖访谈。

## 2. 角色

| 角色 | 是谁 | 用什么 | 做什么 |
| --- | --- | --- | --- |
| 接入开发 | 客户自有开发（懂系统不懂 FDE）或专业 FDE 团队（懂 FDE 不懂系统）【已定】 | FDE Studio（桌面端） | 圈范围、审核 AI 整理的业务网、本地试跑、发布版本、维护 |
| 业务员工 | 运营、店长等 | FDE Agent（Web / IM） | 用对话查询、操作业务系统 |
| 验收人员 | 指定的运营 | FDE Agent（候选版本） | 在生产环境跑通完整流程后签收 |
| 客户管理员 | 客户 IT / 主管 | FDE Hub | 安装 / 切换 / 回滚版本、指定验收人员、熔断、看审计 |
| 业务平台 | 被接入的老系统（如 kp） | — | 按 FDE 发布的**标准 OAuth 规范**提供授权与权限 key 接口 |

## 3. 交付流程【已定】

```mermaid
flowchart LR
    A["1. 与客户确定一期接入范围"] --> B["2. 获取代码 + 文档"]
    B --> C["3. Studio：AI 整理业务网 → 开发审核 → 本地试跑"]
    C --> D["4. 发布不可变版本"]
    D --> E["5. Hub 安装为候选版本，仅指定人员可用"]
    E --> F["6. 自动验收清单全绿 + 指定运营跑通签收"]
    F --> G["7. 全员切换为正式版"]
    G --> H["8. 下一期扩范围（v2、v3…）"]
    H --> C
```

## 4. 目标 / 非目标 / 反目标

**目标**
- G1 接入开发的主要工作从「自己啃代码」变成「审核 AI 整理的业务网」。
- G2 员工在复杂、多关联的业务（如商品）上能连贯地完成多步操作，不只是简单增删改查。
- G3 分期扩范围，新一期不影响已上线功能；版本可灰度、可回滚。
- G4 上游系统变化由 Studio 主动发现，接口对不上时线上自动停掉受影响的功能。

**一期非目标**【已定】
- 素材库模块对接（一期商品图片只做直接上传）。
- AI 生成图片、详情页排版。
- 角色管理（权限完全以业务平台的权限 key 为准）。
- 非 OAuth 业务平台的适配网关（账号密码、`x-c3-token`、Cookie 代理等）。
- FDE 自签 JWT + 业务系统校验过滤器 + FDE 组织树授权（`docs/auth-protocol.md`、`docs/architecture-rfc.md` §5 的旧方案，暂时搁置）。
- 跨客户复用包。包按「公司 + 平台」交付【设计决定】。
- 无代码 / 面向业务人员的 Studio。

**反目标（做出来也算失败）**
- 规则只写在提示词里，靠模型「自觉」遵守。
- 包里混入 `baseUrl`、token 等环境信息。
- 候选版本影响到正在日常使用正式版的员工。
- 写操作在没有真人确认的情况下执行；审计追溯不到具体的人。
- AI 静默地漏掉或编造规则，而开发人员没有机会发现。

## 5. 约束

- 遵守仓库 `AGENTS.md`：DDD → BDD → TDD → 门禁；文件行数上限；管理端 UI 使用 antd + zhCN；安全红线。
- 授权采用**标准 OAuth 2.1 授权码 + PKCE**，FDE 只发布规范，不为个别业务平台做适配【已定】。
- 默认两个环境：**本地（Studio）+ 生产（Hub）**【已定】。

## 6. 方案对比（已选 B）

| 方案 | 做法 | 取舍 |
| --- | --- | --- |
| A 接口工具集 | 把接口整理成带说明的工具，规则和顺序写在描述里，由模型自行编排 | 最快；但规则只是提示，连贯性靠模型记忆，难以测试和验收 |
| **B 业务对象模型 + 声明式操作**（选定） | 包 = 业务网（对象、关联、操作、规则、步骤依赖、证据），线上由通用执行引擎保证上下文、顺序、校验、确认与回读；模型只负责理解意图和填参数 | 前期需要把数据结构和引擎做扎实；换来可测试、可比对、可精确地检测变化 |
| C 生成代码 | 为每个客户生成一个服务（如 MCP Server） | 最灵活；但审核对象又变回代码，版本灰度、变化检测、安全审查成本都高 |

B 留一个口子：声明式表达不了的操作，由引擎**内置的标准能力**承接（一期内置「文件上传」）；受控的自定义代码步骤以后再考虑。

---

## 7. 已定的关键决定

| # | 决定 | 来源 |
| --- | --- | --- |
| D1 | 代码与文档冲突时，**执行以代码为准**；冲突项列成清单，**逐条有人确认后才能发布** | 已定 |
| D2 | 引用范围外模块（如商品 → 素材库）时，标记为「范围外」，并声明本期替代做法（直接上传） | 已定 |
| D3 | 验收：Studio 自动生成功能清单并全部跑通是前提；指定运营在生产环境用候选版本跑通后签收；上线后的使用指标只用于观察迁移进度 | 已定 |
| D4 | 维护分工按客户而定；Studio **主动发现**上游变化并列出受影响功能，由人确认后更新；接口对不上时线上自动停掉受影响的操作 | 已定 |
| D5 | 授权：员工从 Hub 跳转到业务平台，用自己的账号授权，业务平台签发 token；Agent 以**员工本人身份**调用 | 已定 |
| D6 | 权限：业务平台提供「获取当前用户权限 key」接口；Studio 中为每个操作标注所需权限 key；一期不管角色 | 已定 |
| D7 | 开发阶段支持配置覆盖：直接填 `baseUrl` + `token`；默认两个环境：本地 + 生产 | 已定 |
| D8 | 版本不可修改；候选版本只给**指定人员**使用；验收通过后全员切换；可回滚 | 已定 |
| D9 | 实现路径选 B | 已定 |
| D10 | **部署**：Hub 与 Agent 一期按 FDE 托管的多租户 SaaS 设计；业务平台在客户内网时，经出站隧道或私有部署访问 | 已定（采纳推荐） |
| D11 | **模型**：默认使用云端大模型做提取；支持切换到客户指定的模型接口（满足合规） | 已定（采纳推荐） |
| D12 | **本地环境**指向业务平台的**测试实例**，自动验收清单（含写、删）只在本地环境执行；生产验收由指定运营用测试商品等受控数据人工跑通。业务平台没有测试实例时，自动清单只跑只读用例，写操作改为人工逐条确认 | 已定（采纳推荐） |
| D13 | **渠道**：一期只做 Agent Web（含手机 PWA），IM 放二期 | 已定（采纳推荐） |
| D14 | **员工身份**：员工先有 FDE Hub 账号（沿用邀请 / SSO 体系），再绑定业务平台授权；「指定人员」按 FDE 账号选择；审计同时记录 FDE 账号与业务平台用户 ID | 设计决定 |
| D15 | **业务平台未就绪**：FDE 交付接入规范 + 一致性自检工具 + **模拟授权服务器**（含权限 key 接口），FDE 侧开发不等业务平台；业务平台改造进度作为外部依赖跟踪 | 设计决定 |
| D16 | **变化检测触发**：一期由开发人员在 Studio 手动重新扫描，发布前强制扫描一次；定时扫描后续再做 | 设计决定 |
| D17 | **多平台**：一个租户可以安装多个包；正式版、候选版、指定人员、熔断均按「租户 + 包」管理 | 设计决定 |
| D18 | **旧系统**：尚未定版，不做兼容层，直接替换；原「两阶段审批」由写操作确认卡取代 | 设计决定 |
| D19 | **提取器技术栈**：一期针对 kp 的技术栈实现，保留提取器抽象；菜单树优先从前端路由配置导入，导入失败可手工录入 | 设计决定 |
| D20 | **接入成本目标人天**：暂不设定，不阻塞开工 | 已定 |

---

## 8. 总体架构【设计决定】

```mermaid
flowchart LR
    subgraph Studio["FDE Studio（研发态，桌面端）"]
        SRC["代码 + 文档"] --> EXT["AI 提取"]
        EXT --> NET["候选业务网 + 证据 + 冲突清单"]
        NET --> REV["开发审核"]
        REV --> TRY["本地试跑（本地环境覆盖）"]
        TRY --> CHK["验收清单自动执行"]
        CHK --> PUB["发布版本"]
    end
    subgraph Hub["FDE Hub（运行态控制面）"]
        VER["版本库（不可变）"] --> INST["安装：正式版 / 候选版 + 指定人员"]
        OAUTH["员工 OAuth 连接（token 加密存储）"]
        KS["熔断 / 自动停用"]
        AUD["审计"]
    end
    subgraph Agent["FDE Agent（运行态）"]
        LLM["模型：理解意图、填参数"] --> ENG["执行引擎：上下文 / 依赖 / 规则 / 确认 / 回读"]
    end
    PUB --> VER
    INST --> ENG
    OAUTH --> ENG
    ENG -->|"员工本人 token"| BIZ["业务平台（kp 等）"]
    ENG --> AUD
    KS --> ENG
```

边界划分：
- **包（Pack）**：只描述「做什么」——对象、关联、操作、规则、步骤、权限 key、证据。**不含任何环境信息。**
- **环境（Environment）**：描述「在哪跑、用谁的身份」——`baseUrl`、授权方式。本地环境由 Studio 管理，生产环境由 Hub 管理；发布或安装时才与包绑定。
- **执行引擎**：Agent 侧的通用组件，只解释包，不含任何客户专属代码。
- **模型**：只在引擎给出的「当前用户有权限的操作清单」内做选择和填参数，不直接调用接口。

---

## 9. 业务网数据结构【设计决定】

以下用 YAML 示意结构，字段名可在实现时微调，**层次和语义不变**。

### 9.1 包清单 `pack.yaml`

```yaml
pack:
  id: kp-mall                    # 公司 + 平台
  version: 1.0.0                 # 发布后不可修改
  title: KP 商城
  scope:                         # 本期接入范围（对应老后台菜单）
    - menu: 商品管理/商品列表
      status: in_scope
    - menu: 素材管理
      status: out_of_scope       # D2
  auth:
    type: oauth2                 # 一期仅支持标准 OAuth 2.1 + PKCE
    scopes: [openid, mall.product]
    permission_endpoint: op:auth.list_permission_keys   # D6，引用一个查询操作
  objects: [objects/product.yaml, objects/sku.yaml, objects/tag.yaml, objects/group.yaml]
  flows: [flows/create_product.yaml]
  checklist: checklist.yaml      # 自动生成的验收清单
  conflicts: conflicts.yaml      # D1：必须全部 resolved 才能发布
  digest: sha256:...             # 规范化后内容的摘要
```

### 9.2 对象 `Object`

```yaml
object:
  id: product
  title: 商品
  identity: { field: id, display: name }      # 用于指代与确认卡展示
  fields:
    - { name: id, type: string }
    - { name: name, type: string, title: 商品名称 }
    - { name: status, type: enum, values: [on_sale, off_sale] }
    - { name: price, type: money, title: 原价 }
  relations:
    - { name: skus, to: sku, cardinality: many }
    - { name: tags, to: tag, cardinality: many }
    - { name: group, to: group, cardinality: one }
    - name: images
      to: material                              # 范围外对象
      out_of_scope: true
      fallback: op:product.upload_image         # D2 替代做法
  operations: [product.search, product.get, product.create, product.update_basic, product.set_level_price, product.add_tag, product.upload_image]
  evidence: [ev:product-entity]
```

### 9.3 操作 `Operation`

```yaml
operation:
  id: product.set_level_price
  object: product
  kind: update                    # query | create | update | delete | upload
  title: 设置等级价格
  intents: ["改VIP价", "设置会员价", "等级价格"]   # 帮助模型理解，非路由依据
  permission_key: price:set       # D6；缺失则该操作不可见、不可执行
  confirm: required               # 写操作强制 required，不可配置为 none
  requires:                       # 步骤依赖（连贯性）
    - { relation: skus, condition: "size(product.skus) > 0", hint: "请先为商品创建 SKU" }
  input:
    - { name: sku_id, type: string, from_context: sku }        # 可从上下文推断
    - { name: level, type: enum, values: [normal, vip, svip] }
    - { name: price, type: money }
  rules:                          # 执行前由引擎校验（机器可执行表达式）
    - id: r1
      expr: "input.price <= sku.price"
      message: 等级价不能高于原价
      evidence: [ev:sku-price-validator]
  binding:                        # 如何调用业务平台（相对路径，不含 baseUrl）
    method: POST
    path: /admin/product/sku/level-price
    body: { skuId: "{{input.sku_id}}", level: "{{input.level}}", price: "{{input.price}}" }
    success: "resp.code == 0"
    error_message: "resp.msg"
  readback:                       # 写后回读核对
    op: product.get_level_prices
    expect: "result.find(level == input.level).price == input.price"
  evidence: [ev:level-price-controller, ev:level-price-doc]
```

### 9.4 引导流程 `Flow`

用于跨步骤连贯（如新建商品），引擎按顺序引导，每步仍是普通操作，依然要校验规则、确认。

```yaml
flow:
  id: create_product
  title: 新建商品
  steps:
    - { op: product.create }
    - { op: sku.create, repeat: true }
    - { op: product.set_level_price, optional: true }
    - { op: product.upload_image, optional: true }
    - { op: product.add_tag, optional: true }
```

### 9.5 证据 `Evidence` 与冲突 `Conflict`

```yaml
evidence:
  id: ev:sku-price-validator
  kind: code                      # code | doc
  source: backend/src/.../SkuPriceValidator.java
  lines: "42-58"
  content_hash: sha256:...        # 用于变化检测（G4）

conflict:
  id: c1
  subject: rule:product.set_level_price/r1
  code_says: 等级价 <= 原价         # 证据 ev:sku-price-validator
  doc_says: 等级价 >= 成本价         # 证据 ev:level-price-doc
  default: code                   # D1：执行以代码为准
  status: open                    # open | resolved
  resolution: null                # resolved 时必填：采用哪种、谁、何时、备注
```

### 9.6 验收清单 `Checklist`

由业务网自动生成：每个操作至少一条正常用例、每条规则至少一条违规用例、每个流程一条端到端用例。Studio 在本地环境执行，全部通过才能发布（D3）。

---

## 10. 执行引擎（Agent 侧）【设计决定】

每一轮对话的处理顺序：

1. **裁剪**：用员工 token 调用权限 key 接口（结果短时缓存），得到当前用户可用的操作清单；熔断或已停用的操作同样剔除。
2. **理解**：模型只能在这份清单内选择操作并填写参数；缺少的参数优先从**上下文**补全，补不全再追问。
3. **上下文**：引擎维护「当前焦点对象」及最近操作过的对象栈。「它」「这个商品」都解析到焦点对象；所有关联都沿业务网的 `relations` 查找。
4. **依赖**：检查 `requires`；不满足就引导先做前序步骤，或进入对应的 `Flow`。
5. **规则**：逐条执行 `rules`，不通过就明确告知原因，不调用接口。
6. **确认**：写操作生成确认卡（对象、改动前 → 改动后、影响范围），员工点确认后才执行。
7. **执行**：用员工本人的 token，按 `binding` 调用业务平台。
8. **回读**：按 `readback` 核对结果；不一致就明确提示「结果待核实」，不能报成功。
9. **审计**：记录人、会话、操作、入参、改动前后的值、结果。
10. **自动停用**：连续出现响应结构不符、接口 404 等「对不上」的信号时，停用该操作并通知维护人（D4）。

模型不能绕过第 1、4、5、6 步：只有引擎能调用接口。

---

## 11. Studio 流程【设计决定】

1. **圈范围**：导入老后台的菜单树作为范围清单，逐项勾选 `in_scope` / `out_of_scope`，它同时也是长期迁移进度的分母。
2. **读取**：接入代码仓库与文档；本地环境配置 `baseUrl` + `token`（D7）。
3. **AI 提取**：按范围生成候选业务网（对象、关联、操作、规则、流程），**每一项都必须附证据**；没有证据的项标记为「推测」，必须由人确认。同时生成冲突清单。
4. **审核**：以业务对象为单位展示（「商品」及其各个侧面和关联），开发人员接受、修改或驳回。审核界面看的是业务网，不是代码。
5. **本地试跑**：在 Studio 里模拟员工对话，用本地环境真实调用。
6. **验收清单**：自动生成并执行，全部通过 + 冲突清单清零 → 允许发布。
7. **发布**：生成不可变版本，上传到 Hub。
8. **变化检测**（D4）：重新读取代码和文档，比对证据的 `content_hash`，列出受影响的对象、操作、规则；由人确认后发布新版本。

---

## 12. Hub【设计决定】

- **版本**：存储不可变版本；每个「租户 + 包」一个正式版，最多一个候选版；候选版绑定指定人员（D8、D17）。
- **路由**：员工发起对话时，在指定名单里的人加载候选版，其他人加载正式版。
- **切换与回滚**：「转正」把候选版设为正式版；「回滚」恢复上一个正式版。
- **生产环境**：配置业务平台的 OAuth 信息（发现地址、client）和 `baseUrl`；**不接受手填 token**。
- **员工连接**：员工首次使用时跳转到业务平台授权；access token 和 refresh token 只存在 Hub 服务端，**加密存储**；refresh token 每次使用后轮换；业务平台吊销或返回 401 时，立即失效并提示重新授权。
- **熔断**：可以按整个系统或单个操作停用，或降级为只读。
- **审计**：在 Hub 中查询。

---

## 13. 业务平台需要提供的标准接口【设计决定，对齐 MCP Authorization / OAuth 2.1】

1. 授权服务器元数据：`/.well-known/oauth-authorization-server`（RFC 8414），且必须声明 `code_challenge_methods_supported` 包含 `S256`。
2. 授权码 + PKCE（S256）；redirect URI 精确匹配；授权响应返回 `iss`（RFC 9207）。
3. Token 接口：access token 短时有效；refresh token 轮换；支持 `resource` 参数（RFC 8707）将 token 绑定到本业务平台。
4. 吊销接口（RFC 7009）。
5. **权限 key 接口**：`GET <path>`，使用员工 token 调用，返回 `{ "user_id": "...", "permission_keys": ["product:edit", "price:set"] }`。
6. 业务接口接受 `Authorization: Bearer <token>`，并按员工身份做原有校验。

FDE 发布一份接入规范文档 + 一个一致性自检工具（在 Studio 中运行，逐项检查上述接口）。

---

## 14. 安全要求

- 写操作强制真人确认，包里无法关闭。
- 默认拒绝：未声明的操作、缺少 `permission_key` 的操作，一律不可见也不可执行。
- 本地 token 存系统钥匙串，不写进明文文件，不进包；生产 token 只存在 Hub 服务端加密存储。
- 审计记录到具体的人；Agent 始终用员工本人身份调用业务平台。
- 冲突清单未清零、验收清单未全绿的版本不能发布。

## 15. 一期试点与成功标准

- 试点：kp 商城**商品管理**模块（商品列表、基本信息、等级价格、分组、标签、图片上传）。
- 成功：指定运营在生产环境用候选版本跑通「新建商品 → 设置 SKU 与等级价格 → 上传图片 → 加分组和标签 → 查询与修改」全流程并签收。
- 接入成本的目标人天数：暂不设定（D20），试点结束后按实际数据定基线。

## 16. 留给实现者

- 存储选型、规则表达式语言（建议 CEL）、模型选型、Studio 与 Hub 的界面布局。
- 引擎部署在 Agent 服务端还是 Hub 服务端。
- 包的序列化格式（YAML / JSON）与目录结构细节。
- 与现有代码的取舍：本设计不受现有实现约束，实现计划中逐项决定复用或重写。已知要避免重蹈的问题：环境信息与连接器混放（`SystemConnector`）、明文 token（`.fde-local.json`）、关键词路由（`agent_chat.rs`）、硬编码客户字段（`synthesizer.rs`）、空证据等级兜底为已验证（`cap_v1_runtime.go`）、整包摘要导致无关审批失效（`cap_v1_digest.go`）。
