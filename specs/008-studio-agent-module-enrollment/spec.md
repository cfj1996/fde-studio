# Feature Specification: Studio 冷底账索引、只读沙箱接入 Agent 与 Git SSOT 双轨工作台

**Feature Branch**: `008-studio-agent-module-enrollment`

**Created**: 2026-12-29

**Status**: Draft

**Input**: User description: "构建 FDE Studio 模块级接入闭环：Cold Catalog 本地多面中文冷底账索引（严禁向 2D 画布倾倒海量节点）、只读沙箱 Enrollment AI Agent（6 个有界工具 ≤ 2KB/次、PII 脱敏 + 随机 Nonce 围栏、两阶段流式 JSON Patch 草稿 v1→v2→v3、人工字段锁且严禁直写 SSOT YAML）、三态归属模型、Git SSOT 团队共享持久化、Fail-Closed UNKNOWN 方法与人工确认 POST 只读守卫、双轨工作台 UX，并以真实商品模块 goods + 完整 OpenAPI 完成端到端验收。"

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Cold Catalog 多面冷底账索引与 Fail-Closed 方法发现 (Priority: P1)

作为前线实施工程师（FDE），我希望将企业系统的业务源码仓与全量接口文档一键索引进本地多面冷底账，支持毫秒级中文子串搜索与按系统/客户端/方法/模块/证据等级多面筛选，同时准确识别前端 URL 常量字典与多客户端实例，绝不把数百个原始接口铺满 2D 画布，且对无法确定方法或未经确认的 `POST` 接口执行默认拒绝保护。

**Why this priority**: 企业大型存量系统动辄数百接口且存在多客户端混用、URL 常量字典与 `POST` 查列表现象；没有高召回低噪声的冷底账索引与安全方法分级，后续 AI 摸底与能力综合无从谈起。

**Independent Test**: 索引包含 500+ 原始接口的源码与 OpenAPI 样本（含 URL 常量字典、双客户端实例、未知方法调用点与未确认 `POST` 接口），验证中文子串检索与分面筛选正常、2D 画布未渲染任何未立项原始节点、`UNKNOWN` 方法接口被阻止进入可执行管道，且未人工确认的 `POST` 接口被阻止用作只读查询。

**Acceptance Scenarios**:

1. **Given** 已导入超过 500 条来自源码与全量接口文档的原始接口记录（包含中文接口描述、URL 常量字典与双客户端实例），**When** 工程师在冷底账搜索栏输入中文业务词（如“商品分销等级”）并按逻辑客户端与模块分面过滤，**Then** 系统毫秒级返回精准匹配的候选接口并正确归属各自逻辑客户端，同时 2D 空间画布零未立项原始节点污染。
2. **Given** 源码解析遇到动态封装无法静态确定 HTTP 方法的调用点，**When** 系统将其投影为原子操作底账并尝试加入能力管道或真机试跑，**Then** 系统必须将其方法标记为 `UNKNOWN` 并以 Fail-Closed 策略拒绝任何自动降级为 `GET`、拒绝编排与试跑，直至结合接口文档或人工确认补全真实方法。
3. **Given** 一个被识别为 `POST` 方法的企业后台列表查询接口，**When** 尚未经过人工显式确认其只读属性与证据锚点时尝试加入只读查询管道或读探针，**Then** 系统默认按潜在写操作拦截；仅当人工显式确认只读并记录确认人与证据锚点后，才允许进入只读查询管道与只读探针。

---

### User Story 2 - 只读沙箱 Enrollment AI Agent 与流式 JSON Patch 草稿 (Priority: P1)

作为 FDE，我希望在选定业务模块切片后，由一个严格只读的沙箱 AI 接入代理按需查阅冷底账、代码切片与接口文档，分两阶段流式生成可审阅的模块与能力草稿（包含三态归属、API 合并、带证据锚点的数据映射及自动升格提示），且代理绝不绕过人工直接修改正式 SSOT 配置文件，也绝不覆盖我手动锁定的关键字段。

**Why this priority**: 兼顾效率与安全可控——让 AI 承担 80% 的代码查证与映射装配脏活，同时通过只读工具边界、脱敏隔离与人工字段锁确保零幻觉落盘、零提示词注入越权与零人工决策被覆盖。

**Independent Test**: 启动 Enrollment Agent 对目标模块执行两阶段流式草稿综合（含植入恶意提示词注入注释与真实手机号字面量的源码测试夹具），验证单次工具返回严格受限、PII 已剥离且不可信证据被随机 Nonce 围栏隔离、流式产出 `Draft v1 → v2 → v3`、锁定字段冲突转入人工对比且磁盘 SSOT 文件在人工确认前保持零改动。

**Acceptance Scenarios**:

1. **Given** 源码切片中包含模拟敏感信息（令牌、手机号）以及试图诱导代理忽略规则的恶意注释，**When** Enrollment Agent 调用 6 个只读受限工具查证该模块，**Then** 每次工具返回数据均不超过 `2KB`、敏感信息在入模前已彻底脱敏、不可信外部文本被当次会话随机 Nonce 标签严格隔离，且代理无法调用任何写文件或联网操作。
2. **Given** 工程师对目标模块发起接入综合，**When** 代理执行两阶段流式生成，**Then** 第一阶段输出 `Draft v1`（模块边界、候选业务对象、三态归属 `primary_owner`/`shared_ref`/`external_dep`、候选能力清单及命中四条硬规则的 `managed_mcp` 自动升格标记）；第二阶段针对勾选能力流式推送 JSON Patch 至 `Draft v2`（含 API 合并、出入参映射、`success_expr`/`error_catalog` 与每条枚举/单位转换的必填 `evidence_anchor`），且全程未直接写入正式 SSOT YAML。
3. **Given** 工程师在草稿或已有能力中对某字段（如审批阈值或价格单位转换）加了人工锁（`🔒`），**When** 代理再次运行流式补丁或上游发生变更触发更新且新补丁试图修改该锁定路径，**Then** 系统自动拦截该路径覆写，完整保留人工锁定值，并将新建议以并排冲突提案呈现由人决定。

---

### User Story 3 - Git SSOT 团队协作持久化与双轨工作台 UX (Priority: P1)

作为 FDE 团队成员（包括没有克隆业务源码仓的评审人、测试与发布经理），我希望所有经过人工确认的模块定义、业务对象、能力契约、连接器与脱敏验真回执均以结构化文件持久化到 Git 仓库，而本机源码绝对路径与本地测站会话仅保留在本机忽略文件中；同时工作台提供清晰的双轨交互，让摸底接入与能力精修各自高效顺畅。

**Why this priority**: 解决“只有写代码的 FDE 本机才能看和发包”的协同死穴，确保多人代码评审、变更追踪、离线验签和持续交付完全基于干净的 Git 仓库运作。

**Independent Test**: 工程师 A 在本机确认草稿落盘并提交 Git 后，模拟工程师 B 在无业务源码仓的全新目录检出该 Git 仓库并打开工作台，验证工程师 B 可完整审阅模块三态归属、能力契约、证据锚点摘要、锁定字段与验真回执，并无报错通过发布门禁打包。

**Acceptance Scenarios**:

1. **Given** 工程师在双轨工作台轨道一审阅完 `Draft v2/v3` 并点击“确认写入”，**When** 系统执行落盘提交，**Then** 仅将纯净的 `modules/<id>.yaml`、`objects/<id>.yaml`、`capabilities/<id>.yaml`、`connectors/<id>.yaml` 与 `receipts.lock.json` 写入可入仓目录；本机源码绝对路径与本地认证配置仅写入被 `.gitignore` 忽略的 `.fde-local.json`，任何本机路径绝不泄漏进 Git SSOT 文件。
2. **Given** 团队评审人仅拉取了上述 Git 能力仓库且本机未安装业务源码仓，**When** 评审人在工作台打开模块与能力视图并运行发布前门禁检查，**Then** 评审人能完整查看契约 Diff、三态归属、锁定字段与签名回执，并顺利完成验证与打包，无需依赖本地源码仓。
3. **Given** 工程师在双轨工作台切换操作，**When** 在轨道一（冷底账与模块接入）完成候选勾选、字段锁定与草稿提交后切入轨道二（单能力三层工作台），**Then** 轨道二立即呈现已落盘的策略视图、契约映射与真机实测视图及 YAML/受管代码逃生舱视图，且两轨共享单一真相源无状态漂移。

---

### User Story 4 - 真实业务模块端到端验收闭环（`goods` 模块 + 完整 OpenAPI） (Priority: P1)

作为交付负责人与架构验收团队，我希望使用真实生产级前端业务模块（商品管理模块 `goods` 及其 URL 常量字典与双客户端封装）结合完整接口文档，完整跑通从冷底账索引、AI 沙箱接入、API 合并与数据映射、自动升格识别、安全守卫到无源码团队评审与打包的端到端验收闭环。

**Why this priority**: 防止功能停留在合成假数据演示；以包含真实双客户端、URL 常量字典、混合查询与请求体写入、`encodeURIComponent` Query-POST、三接口合并与 Excel 上传的复杂真实模块作为黄金靶场，一次性验证 M1–M4 联合可用性。

**Independent Test**: 指向真实商品模块目录与全量 OpenAPI 文档运行端到端集成验收用例，逐项核对接口召回、双客户端归属、三接口聚合、混合入参、特殊编码、自动升格与无本地源码发布评审 100% 达标。

**Acceptance Scenarios**:

1. **Given** 已注册真实商品模块源码（含 `api/goodsManage.js` URL 常量字典与 `server.js` 双客户端 `microServer.goodsAPI` + `mallServer`）与全量 OpenAPI 文档，**When** 执行冷底账索引与模块接入综合，**Then** 系统准确将相关接口分别归属至两个独立逻辑连接器，识别出跨模块只读依赖 `getRetailLevelList` 为 `shared_ref`，且零真实敏感信息落盘。
2. **Given** 针对商品详情查询、商品信息保存、商品分组保存与规格 Excel 上传四个典型场景生成能力草稿，**When** 完成两阶段流式综合与校验，**Then**：
   - 商品详情能力准确生成 `getSjGoodsById` + `getGoodsLevelConf/{numIid}` + `getRetailLevelList` 的三接口并行合并与跨连接器权限并集（`Match=ALL`）；
   - `saveGoodsInfo` 准确生成 `query_params(sjid)` + JSON `body_expr` 混合入参映射与写后回读；
   - `saveGoodsGroup` 准确识别 `encoding: query` 且为 `template` 参数开启 `uri_component` 编码；
   - `uploadExcel` 因命中 `multipart/form-data` 二进制流硬规则（ESC-2）自动升格为 `managed_mcp`。
3. **Given** 上述 `goods` 模块草稿经人工确认写入 Git SSOT 并生成脱敏回执锁文件后，**When** 在剥离本地源码仓的隔离环境中运行发布门禁与能力包校验，**Then** 所有静态契约、权限并集、消费者纯净度（零本机路径泄漏）与真机回执校验全部通过。

---

### Edge Cases

- 当外部业务源码仓包含超大压缩构建产物、二进制文件或损坏的 JS/TS 语法文件时，冷底账索引器如何跳过或安全降级而不中断整体索引？
- 当 Enrollment Agent 在流式生成 JSON Patch 中途遇到网络超时、模型限流或用户手动中止时，已生成的 `Draft v1` 状态如何安全保留且绝不留下半成品脏文件在 Git SSOT 目录中？
- 当用户手动解锁一个此前锁定的字段，或删除某个已被 `shared_ref` 引用的共享能力时，三态归属与依赖闭包校验如何给出明确阻断提示？
- 当 OpenAPI 文档与源码提取结果在路径参数名或 HTTP 方法上存在冲突（例如源码方法为 `UNKNOWN` 而 OpenAPI 标为 `POST`）时，系统如何呈现冲突证据并要求人工确认而非静默猜测？
- 当用户工作在无外网或离线策略锁定环境（禁止个人 BYO Key）时，Enrollment Agent 如何遵守合规策略并允许纯手工/确定性路径完成模块接入？

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: 系统 MUST 在本地 SQLite 维护可重建的多面冷底账索引（Cold Catalog），启用中文三元组全文检索（FTS5 trigram）及按系统、逻辑连接器、来源类型、HTTP 方法、归属模块与证据等级的多面筛选；系统 MUST 严禁将大量未立项冷底账节点直接铺放到 2D 空间画布。
- **FR-002**: 白盒源码发现器 MUST 支持解析前端 URL 常量字典、多客户端请求封装实例、路径参数模板、混合 Query+Body 参数、Query-POST `encodeURIComponent` 语义与 `multipart/form-data` 特征，并与全量 OpenAPI 契约联合投影至 `OperationIR` 与依赖超图。
- **FR-003**: 方法安全判定 MUST 遵循 Fail-Closed 原则：静态无法确定 HTTP 方法的接口 MUST 记为 `UNKNOWN` 并禁止参与可执行能力与试跑；任何 `POST` 接口在未经人工显式确认只读（记录确认人、时间与 `evidence_anchor`）前 MUST 禁止进入只读查询管道或只读真机探针。
- **FR-004**: Enrollment AI Agent MUST 运行在严格只读沙箱内，仅允许调用 6 个有界只读工具（`list_module_files`、`resolve_constant_bindings`、`trace_http_client`、`search_catalog_ops`、`get_operation_schema`、`read_source_slice`），每次工具调用响应体积 MUST 硬限制为 `≤ 2KB`。
- **FR-005**: 所有进入 Enrollment Agent 上下文的外部代码与文档片段 MUST 先执行 PII 脱敏，并使用每次会话随机生成的 Nonce 包裹在 `<UNTRUSTED_EVIDENCE_{nonce}>...</UNTRUSTED_EVIDENCE_{nonce}>` 隔离标签内防范间接提示词注入。
- **FR-006**: Enrollment Agent MUST 采用两阶段流式 RFC 6902 JSON Patch 演进草稿（`Draft v1 → v2 → v3`）：Stage 1 产出模块边界、业务对象、三态归属（`primary_owner` / `shared_ref` / `external_dep`）与 `managed_mcp` 自动升格标记；Stage 2 流式细化 API 合并、出入参数据映射、`success_expr`/`error_catalog` 与回读定义，且每条 `enum/unit` 转换 MUST 附带 `evidence_anchor`。
- **FR-007**: 系统 MUST 支持基于 JSON Pointer 的人工字段锁（`🔒 locked_fields`）；AI 补丁或上游漂移提案触及锁定路径时 MUST 自动拦截并呈现冲突对比，严禁静默覆盖。
- **FR-008**: Enrollment Agent MUST 严禁直接写入正式 SSOT YAML 文件；仅在人工显式确认并经过静态与安全门禁校验后，系统才原子写入 Git SSOT。
- **FR-009**: Git SSOT 持久化布局 MUST 严格分离可入仓共享资产（`modules/<id>.yaml`、`objects/<id>.yaml`、`capabilities/<id>.yaml`、`connectors/<id>.yaml`、`receipts.lock.json`）与本机忽略文件（`.fde-local.json`、`.fde/index.sqlite`），确保无本地业务源码仓的团队成员可完整评审、校验与发包。
- **FR-010**: Studio 静态综合与前端校验 MUST 与 Hub 保持完全一致的 4 条 `managed_mcp` 硬升格规则（`>=2` 写端点、multipart/二进制流、`>2` 跳级联/递归/`for_each > 50`、自定义加签/私有编码）以及跨连接器权限并集（`Match=ALL`）自动推导。
- **FR-011**: 工作台前端 MUST 提供双轨交互：轨道一聚焦冷底账检索与模块流式草稿审阅（含三态归属、字段锁与升格提示），轨道二聚焦单能力三层渐进编辑、契约映射配置、真机实测与受管代码逃生舱，并与 Git SSOT 单一真相源双向同步。

### Key Entities *(include if feature involves data)*

- **CatalogEntry（冷底账条目）**: 本地多面索引中的原始接口与调用证据条目，包含多面维度属性、方法安全状态及中文检索文本。
- **ModuleSpec（模块规格 SSOT）**: 持久化在 `modules/<id>.yaml` 的模块定义，声明覆盖分母、关联业务对象、三态归属清单（`primary_owner` / `shared_ref` / `external_dep`）与人工锁定字段路径。
- **EnrollmentDraft（接入草稿演进态）**: 处于 `v1 → v2 → v3` 的流式内存/暂存态草稿及 RFC 6902 JSON Patch 序列与工具取证轨迹，独立于已提交 Git SSOT。
- **EvidenceAnchor（证据锚点）**: 绑定到 `enum/unit` 转换或人工确认 `POST` 只读声明的源码相对路径+行号或 OpenAPI 路径引用，确保每项业务语义转换均可溯源复核。
- **LocalWorkspaceConfig（`.fde-local.json`）**: 本机私有的业务代码仓路径映射与本地测试站会话引用，严禁提交至 Git。

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 在包含 500+ 原始接口的冷底账中，中文关键词与多面组合过滤响应时间小于 **100ms**，且 2D 空间画布未立项原始节点渲染数恒为 **0**。
- **SC-002**: Enrollment Agent 沙箱测试中，所有 6 个工具单次返回体积 **100% ≤ 2KB**，PII 泄露率为 **0%**，间接提示词注入导致未授权写操作或绕过字段锁的成功率为 **0%**。
- **SC-003**: 人工锁定字段在经历多次 AI 流式补丁与上游变更重编后，未授权静默覆盖率为 **0%**。
- **SC-004**: 无本地业务源码仓的团队评审环境检出 Git SSOT 仓库后，评审与发布门禁一次通过率达到 **100%**，且消费者纯净度门禁检出本机路径泄露为 **0**。
- **SC-005**: 针对真实商品模块 `goods` 与完整 OpenAPI 的端到端验收套件中，双客户端归属、URL 常量字典解析、三接口合并与跨连接器权限并集、`saveGoodsInfo` 混合入参、`saveGoodsGroup` `uri_component` 编码以及 `uploadExcel` 自动升格 `managed_mcp` 全部 **100%** 准确通过。

## Assumptions

- Hub 侧的 API 合并执行、四步纯 CEL 映射、跨连接器权限并集与四条自动升格静态校验由 [007-hub-security-multitenant-pipeline](../007-hub-security-multitenant-pipeline/spec.md) 同步交付，本规格在 Studio 侧保持 IR Schema 与校验规则完全一致。
- 真实端到端测试靶场 `D:\User\kp_admin\src\pages\goods` 在 CI 或无源码环境下允许通过脱敏精简镜像夹具复现同等结构特征（URL 常量字典、双客户端、混合入参、URI 编码 POST、multipart 上传），同时在本地开发机可直接针对真实目录运行全量验收。
- Enrollment Agent 复用 Studio 现有 LLM 客户端脱敏与离线合规策略锁，支持任意 OpenAI-compatible 工具调用模型。
