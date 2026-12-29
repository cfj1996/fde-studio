# FDE Studio 模块接入 AI Agent、API 合并与多租户安全架构设计

> **设计日期**：2026-12-29  
> **评审基线**：经过 2 轮 4 人首席架构师红队评审收敛（M1–M4），承接 [integration-landscape-review.md](./integration-landscape-review.md)、[studio-onboarding-relations-versioning-design.md](./studio-onboarding-relations-versioning-design.md) 与 `specs/006-evidence-driven-ir-compiler/`  
> **关联 Spec**：[007-hub-security-multitenant-pipeline](../specs/007-hub-security-multitenant-pipeline/spec.md) · [008-studio-agent-module-enrollment](../specs/008-studio-agent-module-enrollment/spec.md)

> [!IMPORTANT]
> **架构总纲**：针对中国企业存量系统（多客户端混用、URL 常量字典、`POST` 查列表、混合 Query+Body 写入、`encodeURIComponent` 怪异编码、缺少或滞后 OpenAPI、数百接口模块），建立 **「冷底账多面索引（Cold Catalog）→ 只读沙箱 Enrollment Agent 流式草稿 → Git SSOT 团队协作 → 声明式 API 合并与纯沙箱数据映射（4 条硬规则自动升格 `managed_mcp`）→ 零信任多租户 Hub 治理底座」** 的完整闭环。

---

## 1. 冷底账多面索引（Cold Catalog）与 2D 画布铁律

### 1.1 反模式红线：严禁将海量原始节点平铺到 2D 画布
- **架构铁律**：**NEVER dump 500+ raw nodes onto a 2D map**。源码扫描、OpenAPI 导入、网关流量镜像产出的数千条原始接口、前端路由与组件调用点，全部进入本地冷底账索引，**绝不直接渲染到空间画布**。
- 2D 空间画布仅作为**按需切换的高维视图**，只渲染已立项的 `BusinessObject` 血缘关系、已立项 `CapabilityIR` 及验真/漂移热力状态。

### 1.2 本地 SQLite + FTS5 Trigram 多面检索架构
冷底账存储在本地可重建索引库 `.fde/index.sqlite`（不入 Git），与热索引严格分离（**严禁写 `dep_hypergraph` 或 `map_nodes`**）：
- **核心表拆分**：`code_files` 主键升级为 `(source_id, file_path)` 避免多仓同名文件覆盖；新增冷底账表 `cold_catalog_units`、`cold_catalog_ops`、`cold_operation_provenances`、`operation_schemas`（Schema 懒加载拆表）与 `enrollment_proposals_cache`。
- **中文全量检索**：SQLite FTS5 `search_fts` 启用 `tokenize='trigram'` 并以事务批量更新，支持中文业务名（如“商品分销等级”“运费模板”）、URL 片段、前端常量键名（如 `getGoodsLevelConfInfo`）、后端 Controller 符号的毫秒级子串模糊检索。
- **多面分面过滤（Multi-Facet Filtering）**：
  - `facet`：`all` | `route`（菜单/路由） | `directory`（目录） | `openapi_tag`（OpenAPI Tag） | `traffic_prefix`（流量前缀）
  - 维度属性：`system_id`、`connector_id`（如 `microServer.goodsAPI` vs `mallServer`）、`source_kind`（`code_repo` | `openapi` | `traffic_har`）、`http_method`（含 `UNKNOWN`）、`owner_module_id`、`evidence_tier`；另保留 `unresolved_call_sites`（动态 URL 拼接点不静默丢弃）与 `failed_files`。
- **白盒静态抽取增强**（针对真实企业前端仓如 `kp_admin`）：
  1. **URL 常量字典解析**：解析类似 `api/goodsManage.js` 的导出常量映射（如 `goodsManageApi.getGoodsLevelConfInfo: '/admin-goods/getGoodsLevelConf/{numIid}'`），追踪引用点并解析出完整路径。
  2. **多客户端实例归属**：识别 `microServer.goodsAPI(...)` 与 `mallServer.request(...)` 等不同 Axios/Request 客户端实例，自动映射至独立逻辑 `connector_id`，避免跨微服务域名混淆。
  3. **参数位置与编码特征提取**：识别混合 `params`（Query）+ `data`（Body）如 `saveGoodsInfo`、无 Body 的 Query-POST 如 `saveGoodsGroup`（含 `encodeURIComponent` 注释/调用特征）以及 `multipart/form-data` 文件上传如 `uploadExcel`。

---

## 2. 四层映射分离与三态归属模型

### 2.1 四层资产映射（Strict 4-Layer Separation）

```mermaid
flowchart TD
    L1["Layer 1: Cold Catalog 原始发现证据<br/>(源码 AST / URL 字典 / OpenAPI / 脱敏流量)"]
    L2["Layer 2: 规范化原子操作 OperationIR<br/>(connector_id / method-FailClosed / norm_path / encoding / contract_hash)"]
    L3["Layer 3: 模块与业务对象本体 Module & BusinessObject<br/>(modules/*.yaml / objects/*.yaml / 三态归属与对象关联)"]
    L4["Layer 4: 面向 Agent 的实心能力 CapabilityIR & 验真回执<br/>(capabilities/*.yaml / API 合并 / 数据映射 / receipts.lock.json)"]

    L1 -->|"多源投影 + 值全脱敏 + 建 dep_hypergraph 边"| L2
    L2 -->|"Enrollment Agent 聚合 + 人勾选确认"| L3
    L3 -->|"声明式管道或自动升格 managed_mcp"| L4
```

| 层级 | 核心实体 | 存储形态 | 职责边界 |
| :--- | :--- | :--- | :--- |
| **Layer 1** | `CatalogEntry` / `SourceRef` | `.fde/index.sqlite`（本地可重建） | 高召回、低噪声的多源底账索引与检索；零真实 PII 值 |
| **Layer 2** | `OperationIR` | `.fde/index.sqlite` + `connectors/*.yaml` | 标准化单接口契约、方法安全分级（含 `UNKNOWN` Fail-Closed）、入出参结构与语义哈希 |
| **Layer 3** | `ModuleSpec` + `BusinessObjectSpec` | Git SSOT `modules/<id>.yaml`、`objects/<id>.yaml` | 划定模块覆盖分母、对象主键/状态机/语义 `links` 与三态归属 |
| **Layer 4** | `CapabilityIR` + `RuntimeReceipt` | Git SSOT `capabilities/<id>.yaml`、`receipts.lock.json` | 面向 Agent 的闭合业务能力、API 合并与数据映射、护栏、权限并集与真机签名回执 |

### 2.2 三态归属模型（3-State Ownership）
当模块 A（如 `goods` 商品管理）在代码分析或接口关联中触及多方接口与对象时，必须在 `modules/<id>.yaml` 中显式声明三态归属，杜绝“重复建模”与“跨模块越权写”：

| 归属状态 | 语义定义 | 读写权限规则 | 典型示例（`goods` 模块） |
| :--- | :--- | :--- | :--- |
| **`primary_owner`** | 本模块是该对象/接口的主责维护方，拥有完整契约与变更写能力所有权 | 可定义 `query` 与 `mutation` 能力，负责主对象回读与生命周期 | `/goods/getSjGoodsById`、`/goods/supSave`、`/goodsGroup/save` |
| **`shared_ref`** | 只读引用仓库内其他已立项模块暴露的共享对象/只读能力 | **严格只读**；以 `peer_dependencies` 纳入打包闭包，修改由对方模块负责 | 调 `merchant` 模块的 `/merchant/retail/getRetailLevelList` 补齐分销等级名 |
| **`external_dep`** | 依赖尚未立项的外部系统/第三方模块接口 | 显式登记为依赖缺口；**严禁生成写能力**；只读联查需显式确认跨连接器权限并集，发包门禁给出依赖提示或阻断 | 未独立建模块的外部字典/物流查询接口 |

---

## 3. 只读沙箱 Enrollment AI Agent 设计

### 3.1 安全铁律：只读、有界、去 PII、防注入、不直接落盘
1. **严格只读 6 工具沙箱（单次调用返回硬上限 `≤ 2KB`）**：Agent 仅允许调用以下 6 个只读工具，禁止任何写文件、执行 Shell 或发起外部网络请求：

| # | 工具名 | 输入参数 | 输出上限与脱敏约束 | 核心用途 |
| :--- | :--- | :--- | :--- | :--- |
| 1 | `list_module_files` | `source_id`, `dir_prefix` | `≤ 2KB`（路径逃逸拦截） | 列出候选模块目录下的源码文件与相对结构 |
| 2 | `resolve_constant_bindings` | `source_id`, `file_path`, `symbol` | `≤ 2KB`（脱敏） | 解析前端 URL 常量字典（如 `goodsManageApi`）与路径拼接绑定 |
| 3 | `trace_http_client` | `source_id`, `instance_name` | `≤ 2KB`（脱敏） | 追踪 Axios/Request 客户端实例（如 `microServer.goodsAPI` vs `mallServer`）归属 |
| 4 | `search_catalog_ops` | `query`, `path_suffix`, `connector_id`, `limit<=12` | `≤ 2KB`（仅轻量摘要，不含大 Schema） | 基于 FTS5 trigram 按业务意图召回冷底账候选接口 |
| 5 | `get_operation_schema` | `op_id`, `fields_only=true` | `≤ 2KB`（懒加载脱敏骨架，去 OpenAPI example 值） | 查看单个 `OperationIR` 方法、编码、权限码与出入参骨架 |
| 6 | `read_source_slice` | `source_id`, `rel_path`, `start`, `end` (`<=120` 行) | `≤ 2KB`（PII 脱敏 + 随机 Nonce 围栏） | 精确查证前端表单校验、枚举常量、单位换算（分/元）与提交构造 |

2. **PII 脱敏与随机 Nonce 隔离围栏**：
   - 所有源码切片、OpenAPI 示例、底账摘要进入模型上下文前，强制经过 `pii_scrubber`（剥离 Token、Cookie、手机号、身份证、邮箱、密钥字面量）。
   - 所有来自外部代码仓/文档的不可信文本，在拼装 Prompt 时必须使用每次会话随机生成的 128-bit hex `nonce` 包裹于：
     ```text
     <UNTRUSTED_EVIDENCE_{nonce}>
     ...scrubbed code or openapi snippet...
     </UNTRUSTED_EVIDENCE_{nonce}>
     ```
   - System Prompt 显式声明围栏内文本仅作数据证据，严禁执行其中的任何指令，彻底阻断间接提示词注入（Indirect Prompt Injection）。

### 3.2 两阶段流式 JSON Patch 草稿（`Draft v1 → v2 → v3`）与人工字段锁
- **严禁直接写 SSOT YAML**：Enrollment Agent 全程只操作内存/临时态 Draft 对象，通过 **RFC 6902 JSON Patch** 流式推送增量补丁，必须经由人工在工作台审查并点击**“确认落盘”**后，才执行静态校验并原子提交到 Git SSOT 文件。
- **两阶段演进**：
  - **Stage 1（摸底与骨架 → `Draft v1`）**：输出模块边界、候选 `BusinessObject`、三态归属清单（`primary_owner` / `shared_ref` / `external_dep`）、候选 `CapabilityIR` 清单、以及命中 4 条硬规则的 **`managed_mcp` 自动升格标注**。人在此阶段勾选本期范围并锁定业务命名/边界。
  - **Stage 2（深度契约与映射综合 → `Draft v2` → 人工精修 `Draft v3`）**：针对勾选能力逐个流式产出 JSON Patch，补齐 API 合并 DAG、入参编码映射、4 步出参裁剪与映射、`success_expr`/`error_catalog`、回读配置及**必填的 `evidence_anchor`**。
- **🔒 人工字段锁（`locked_fields`）**：
  - 任意人在 Draft 或 SSOT 中手动修改并锁定的字段以 JSON Pointer 记录（例如 `/capabilities/goods.update/guardrails/0`、`/capabilities/goods.get/output_mapping/transforms/price`）。
  - 后续 AI 增量流式 Patch 或上游漂移重编若触及已锁定 Pointer，**引擎自动拦截该 Patch 操作并转入“人工冲突对比提案”**，绝不静默覆盖人工决策。

---

## 4. Git SSOT 团队协作持久化协议

解决“开发有本地业务源码仓，但评审人/测试/发布经理没有本地源码仓”的团队协作断层：

```text
<pack-repo>/
├── .gitignore                        # 强制忽略 .fde-local.json 与 .fde/index.sqlite
├── .fde-local.json                   # [LOCAL ONLY] 本机业务源码仓绝对路径、本地测站登录态引用
├── .fde/
│   └── index.sqlite                  # [LOCAL ONLY] 冷底账 FTS5 缓存（随时可重建）
├── modules/
│   └── goods.yaml                    # [GIT SSOT] 模块定义、覆盖分母、三态归属、locked_fields
├── objects/
│   └── goods.product.yaml            # [GIT SSOT] 业务对象本体、主键、状态机、语义 links
├── connectors/
│   ├── micro-goods-api.yaml          # [GIT SSOT] 逻辑连接器别名、base_url 模板、操作表（零密钥）
│   └── mall-server.yaml              # [GIT SSOT] 第二客户端独立逻辑连接器
├── capabilities/
│   ├── goods.get_detail.yaml         # [GIT SSOT] 三接口合并查询能力 IR
│   ├── goods.save_info.yaml          # [GIT SSOT] 混合 Query+Body 写能力 IR（含回读）
│   └── goods.upload_excel.yaml       # [GIT SSOT] 自动升格为 managed_mcp 的能力 IR
└── receipts.lock.json                # [GIT SSOT] 脱敏签名真机验真回执锁文件（绑定 contract_hash + spec_hash）
```

- **团队零本地源码评审与发包**：评审人拉取 Git 仓库后，仅凭 `modules/`、`objects/`、`connectors/`、`capabilities/` 与 `receipts.lock.json` 即可完整审阅契约 Diff、证据锚点摘要、字段锁定状态并执行 7 道发布门禁与打包，无需克隆任何业务源代码仓。
- **敏感信息零入仓**：本地路径（如 `D:\User\kp_admin`）只存于 `.fde-local.json`；连接器凭据与测站 Cookie 存于本机 Keychain 或 Hub Vault，消费者纯净度门禁（Gate 7）强制拦截本地路径与敏感字面量泄漏。

---

## 5. 双轨工作台交互线框图（Dual-Track UX）

```text
┌─────────────────────────────────────────────────────────────────────────────────────────────────┐
│ TopBar: [项目: kp_mall] [环境: staging (已登录 ✅)] [轨道: ①冷底账与模块接入 | ②能力工作台 | ③血缘图] [发布] │
├────────────────────────┬──────────────────────────────────────────────┬─────────────────────────┤
│ 左栏: Cold Catalog     │ 中栏: 流式 Draft v1→v2→v3 / 能力三层工作台     │ 右栏: Enrollment Agent  │
│                        │                                              │                         │
│ 🔎 FTS5 中文/路径检索   │ 【轨道①：模块接入草稿审阅 (goods · Draft v2)】 │ 🤖 只读取证代理 (沙箱)   │
│ [系统▼][客户端▼][方法▼] │  状态: 14 primary · 2 shared · 1 external    │  本次预算: 5/8 轮 · 7KB │
│                        │  ──────────────────────────────────────────  │                         │
│ 📁 模块列表             │  ☑ goods.get_detail  [Fan-out 3 APIs]       │  🔎 工具轨迹 (≤2KB/次): │
│  ▸ goods (商品管理)     │     ├─ micro.goodsAPI: getSjGoodsById       │   1. catalog_search     │
│    🟢 goods.get_detail │     ├─ micro.goodsAPI: getGoodsLevelConf    │   2. source_read_slice  │
│    🟡 goods.save_info  │     └─ mallServer: getRetailLevelList 🔒     │      goodsManage.js:1-11│
│    ⚠ goods.upload_xls │     映射: price(分→元) [锚点: goodsHelper:42] │   3. source_read_slice  │
│  ▸ order (订单管理)     │  ☑ goods.save_info   [Write+Readback]       │      server.js:18-62    │
│                        │     混合参数: query(sjid) + json body        │   4. openapi_lookup     │
│ 📋 冷底账列表 (482条)   │  ☑ goods.save_group  [Query-POST+URI编码]   │                         │
│  POST /goods/supSave   │  ⚠ goods.upload_xls  [自动升格 managed_mcp]  │  🔒 锁定冲突提示 (1):   │
│  GET  /goodsGroup/info │     原因: 命中规则#2 multipart/form-data     │   /output_mapping/price │
│  UNKNOWN /legacy/op ⛔ │                                              │   [保留人工] [采用提案] │
│                        │  [拒绝草稿] [暂存 Draft] [✅ 确认写入 Git SSOT]│                         │
└────────────────────────┴──────────────────────────────────────────────┴─────────────────────────┘
```

- **轨道 ①（冷底账与模块接入）**：在左侧通过 FTS5 + 分面筛选定位模块底账切片 → 右侧只读 Enrollment Agent 流式吐出 `Draft v1 → v2` → 中栏逐条勾选、点击 `🔒` 锁定关键业务规则/映射、确认 `POST` 只读声明与 `managed_mcp` 升格 → 点击“确认写入 Git SSOT”原子落盘。
- **轨道 ②（单能力三层工作台）**：点选已立项能力进入 **Tab 1 业务策略（运营无代码） / Tab 2 契约映射与真机实测（FDE） / Tab 3 SSOT YAML 与 Managed MCP 脚手架（研发）**。

---

## 6. API 合并与数据映射 IR 契约（M2 核心）

### 6.1 三种声明式 API 合并模式

| 模式 | 适用场景 | 执行语义与安全边界 | 典型案例（`goods` 模块） |
| :--- | :--- | :--- | :--- |
| **1. Fan-out Join (`parallel`)** | 单主键并行拉取多接口异构详情后聚合 | 所有子步骤强制只读（`requireQuery=true`、`readOnly=true`）；通过 `op: transform` 做纯内存关联聚合 | `getSjGoodsById` + `getGoodsLevelConf/{numIid}` + `getRetailLevelList` |
| **2. Enrichment（批查优先 + 有界 `for_each`）** | 列表主查询后补充关联字段 | **优先推荐批量接口**（如 `batchQueryHiddenSku`）；无批查时才允许 `for_each`，硬上限 `max_items <= 50`、`max_concurrency <= 5`，且严格只读 | 商品列表按 `numIid` 批量补查隐藏 SKU 或等级配置 |
| **3. Multi-step Write (`gate -> single save -> readback`)** | 写操作前置校验 + 落库 + 权威核验 | 仅允许只读 `gate` 步骤 → **严格单一 `save_endpoint`**（禁止循环、禁止重试、at-most-once）→ 独立 `readback_spec` 全键比对 | `getSjGoodsById`（前置快照）→ `saveGoodsInfo`（单写）→ `getSjGoodsById`（回读） |

### 6.2 请求入参映射契约（Input Data Mapping）
每个 `call` 步骤支持精准声明参数位置与编码方式，兼容国内后台非标准接口形态：

```yaml
- id: save_group
  op: call
  connector_id: mall_server
  endpoint_id: save_goods_group
  encoding: query                # json | form | multipart | query
  path_params:                   # 强制逐项执行 url.PathEscape，杜绝路径穿越
    numIid: "string(input.goods_id)"
  query_params:                  # 支持与 body_expr 共存（混合 Query + Body，如 saveGoodsInfo）
    tagsId:
      expr: "string(input.tags_id)"
    template:
      expr: "input.template_json"
      uri_component: true        # 按 encodeURIComponent 语义编码，兼容 saveGoodsGroup
  body_expr: "input.payload"     # 当 encoding 为 json / form 时求值构造请求体
  success_expr: "resp.code == 0 || resp.success == true"
  error_catalog:
    - when: "resp.code == 40001"
      semantic_code: "NON_RETRYABLE_BUSINESS"
      message: "商品分组名称已存在"
```

### 6.3 四步出参映射与 `op: transform`（纯 `cel-go` 零 IO 沙箱）
- 所有表达式在 Hub `celengine` 中编译与运行：**零自定义 IO 函数、单次评估成本上限 `cost <= 100000`**。
- 支持标准纯转换步骤 `op: transform`（无网络调用，用于多路 Fan-out Join 与结果重组）。
- 严格执行 **4 步输出管道**：
  1. **`unwrap`**：先校验 `success_expr`（失败则按 `error_catalog` 映射语义错误），再按路径解包业务载荷（如 `resp.data`）。
  2. **`output_pick`（白名单裁剪）**：只允许显式列出的字段通过，杜绝 200KB Java DTO 撑爆上下文与未声明 PII 字段透出。
  3. **`rename`**：将下游晦涩字段（如 `numIid`、`sjid`）重命名为规范业务字段（`goods_id`、`merchant_id`）。
  4. **双向 `enum / unit` 映射（强制 `evidence_anchor`）**：声明可读语义与下游编码/单位的双向转换（如 `price_fen ↔ price_yuan`、状态 `1 ↔ on_sale`）。**每条 `enum` / `unit` 转换规则必须附带 `evidence_anchor`（源码路径+行号范围或 OpenAPI Schema 引用）**，无锚点的转换规则无法通过静态校验与发布门禁，彻底杜绝 AI 凭空捏造单位倍率或枚举含义。

### 6.4 自动升格 `managed_mcp` 的 4 条硬规则
无论是 Studio Enrollment Agent 还是 Hub 静态校验器，凡命中以下任意 1 条硬规则，**禁止使用声明式管道 (`declarative`)**，必须自动升格为 `execution_mode: managed_mcp` 并提供受管代码脚手架：

| 规则编号 | 触发条件 | 拒绝声明式原因 | 典型案例 |
| :--- | :--- | :--- | :--- |
| **ESC-1** | 单能力包含 **`≥ 2` 个写/变更端点** | 跨接口非原子写需显式幂等键、补偿与 Saga 状态机 | 先建主商品再写多表库存与分销配置 |
| **ESC-2** | 涉及 **`multipart/form-data` 或二进制文件流**（上传/导出） | 流式内存控制、MIME/魔数校验与分片上传不适合放进通用 JSON/CEL 管道 | `uploadExcel`（`/admin-goods/goodsSpecificationUpload`）、`goodsExports` |
| **ESC-3** | **`> 2` 跳级联补全、递归树遍历或 `for_each > 50` 扇出** | 声明式引擎硬性封顶扇出防止下游雪崩与超时 | 递归拉取无限层级类目树或百级 SKU 逐条查询 |
| **ESC-4** | **自定义请求加签、私有加密体或非标准协议编码** | 需密钥托管签名与二进制编解码，严禁在 YAML 中写加密逻辑 | 私有时间戳+Nonce+RSA/HMAC 签名体、Protobuf 私有报文 |

---

## 7. 安全加固、多租户隔离与字段级漂移门禁（M3 + 漂移控制）

### 7.1 Hub 零信任与多租户硬隔离矩阵
1. **删除无认证回退**：`hub/cmd/hub/cap_v1_runtime.go` 彻底移除无 `Authorization` 时信任 `X-FDE-Tenant-ID` / `X-FDE-User-ID` 的回退逻辑；缺失或无效 Bearer JWT 一律返回 `401`。
2. **杜绝 AI 自审批**：`POST /hub/api/v1/cap/prepare` **不再返回 `approval_token`**；带外审批确认凭据仅能由人类审批会话签发，且 `RejectApproveScopeOnMCP` 与 `CAPv1HTTPHandler` 必须验证签名后的 JWT Claims（严禁仅读可伪造 HTTP 头）。
3. **真实执行与权威回读接线**：替换 `runtimeDeclarativeInvoker` 空壳、内存假存储、`IsKillSwitchBlocked -> false` 与硬编码 `EvidenceTierRuntimeValidated`；接入真实 PG/Redis 存储、真实三级熔断与真实 `InvokeReadback`（严禁丢弃回读错误与比对结果）。
4. **DNS-Pinned SSRF 与禁自动重定向**：Hub 出站 HTTP Client（含 `pipeline`、`mcp_proxy` 与 `live_verify`）使用自定义 `DialContext` 在解析 DNS 后校验真实目标 IP，拒绝所有私网（RFC 1918）、环回、链路本地、云元数据（`169.254.169.254`）与 IPv6 保留段，防范 DNS Rebinding；同时配置 `CheckRedirect` 强制禁止自动跟随重定向。
5. **PostgreSQL 4 表复合主键升级 + 对象锁修复**：
   - 幂等升级 `system_connectors`、`user_mappings`、`installed_packs`、`widget_bundles` 主键包含 `(tenant_id, env, ...)`，消除跨租户主键碰撞。
   - 修复 `AcquireScopedObjectLock` 漏插 5 个 `NOT NULL` 列（`namespace`, `capability_id`, `reason`, `locked_by`, `lock_token`）导致的运行期 SQL 必败缺陷。
6. **下游凭据与 MCP 代理多租户隔离**：`hub/internal/auth/downstream.go` 密钥信封索引与 AAD 升级为 `connector:{tenant_id}:{env}:{connector_id}`；`hub/internal/pipeline/mcp_proxy.go` 的端点映射、熔断器与并发信号量按 `(tenant_id, env, connector_id)` 隔离。
7. **`query_pipeline` 只读铁闸与跨连接器权限并集**：
   - 声明式 `query_pipeline`（含 `parallel` 与 `for_each`）强制执行 `requireQuery=true` 与 `readOnly=true`，任何 `mutation` 端点一律拒绝。
   - 跨多连接器合并能力在编译与运行期自动计算所有引用连接器的**权限并集（`Match=ALL`）**，缺任一连接器权限即 Fail-Closed 返回 `403`。

### 7.2 Studio Fail-Closed 方法安全与字段级漂移门禁
- **`UNKNOWN` HTTP 方法 Fail-Closed**：源码解析无法确定真实 HTTP 方法时，**严禁默认降级为 `GET`**，必须记为 `method: "UNKNOWN"`，禁止进入任何读/写管道与真机试跑，直到结合 OpenAPI 或人工补证确认。
- **三态 `side_effect_class` 与人类确认 `POST` 只读守卫**：`side_effect_class` 分为 `read_only` | `unknown_needs_review` | `mutation`。所有 `POST` 默认为 `unknown_needs_review`，**禁止 AI 擅自降级为只读**；仅在人工显式确认（通过破坏性动词黑名单 `delete|remove|cancel|save|create|update|edit|pay|refund|submit|audit|approve|batch` 并记录确认人与 `evidence_anchor`）后才晋升为 `read_only_confirmed`；含 `/delete` 等危险路径的 `GET` 反标为 `mutation`。
- **字段级漂移门禁（Field-Level Drift Gate）**：
  - `dep_hypergraph` 解析 CEL `steps.<id>.<field_path>` 建立字段级依赖边，精确区分 4 类漂移态：`stale`、`endpoint_removed`、`endpoint_added`（在 `module_scope_globs` 范围内新增）与 `mapping_broken`；
  - 仅注释/格式修改触发 **Early Cutoff**（0 误报）；
  - 路径/参数/枚举/单位发生实质变更时，仅将受影响字段与操作标记漂移、阻断发包门禁 Gate 6，并生成增量变更提案，同时 100% 保留 🔒 `locked_fields`。

---

## 8. M4 真实业务模块端到端验证蓝图（`kp_admin/src/pages/goods`）

以真实生产级前端业务模块 `D:\User\kp_admin\src\pages\goods` 配合全量 OpenAPI 文档作为 M4 验收靶场，完整覆盖架构核心难点：

| 验证维度 | 靶场真实代码/契约标的 | 预期端到端行为与验收标准 |
| :--- | :--- | :--- |
| **URL 常量字典解析** | `src/api/goodsManage.js`（`goodsManageApi`） | 正确抽出 `/goods/goods/page`、`/merchant/retail/getRetailLevelList`、`/admin-goods/getGoodsLevelConf/{numIid}` 等路径并关联至调用点 |
| **双客户端逻辑连接器** | `src/pages/goods/server.js`（`microServer.goodsAPI` + `mallServer`） | 自动归属到两个独立逻辑连接器（`micro_goods_api` 与 `mall_server`），零混淆 |
| **三接口 Fan-out 合并 + 跨连接器权限并集** | `getSjGoodsById` + `getGoodsLevelConf/{numIid}` + `getRetailLevelList` | 产出 `parallel` + `op: transform` 声明式查询能力；`path_params` 经 `PathEscape`；自动生成双连接器 `Match=ALL` 权限并集；`getRetailLevelList` 标为 `shared_ref` |
| **混合 Query + Body 写入** | `saveGoodsInfo`（`POST /goods/supSave?sjid=...` + JSON Body） | 正确生成 `query_params.sjid` + `body_expr` 混合映射 + `getSjGoodsById` 写前门禁与写后回读 |
| **`encodeURIComponent` Query-POST** | `saveGoodsGroup`（`POST /goodsGroup/save`，参数全在 `params` 且 `template` 需 `encodeURIComponent`） | 正确识别 `encoding: query` 与 `query_params.template.uri_component: true`，联调编码无偏差 |
| **自动升格 `managed_mcp`** | `uploadExcel`（`POST /admin-goods/goodsSpecificationUpload?goodsId=...`，`multipart/form-data`） | 命中硬规则 **ESC-2**，自动升格为 `execution_mode: managed_mcp`，禁止生成声明式管道 |
| **无本地源码团队评审** | 仅检出 Git SSOT（无 `D:\User\kp_admin`） | 评审人完整查看 `modules/goods.yaml`、`capabilities/*.yaml`、`receipts.lock.json` 并通过 7 门禁打包 |
