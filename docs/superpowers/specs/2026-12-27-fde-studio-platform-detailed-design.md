# FDE Studio 开发平台全栈详细设计方案（产品体验 · 信息架构 · 交互细节 · 工程落地）

> **日期**：2026-12-27  
> **上位架构基线**：`docs/superpowers/specs/2026-12-24-fde-studio-boundaries-and-features-design.md`  
> **交付范围**：**全栈打穿**——以「FDE Studio（零后端桌面研发台）」为核心，同步补齐并打通 `hub/internal/pack`、`hub/cmd/fde-cli`、`hub/internal/control`、`hub/internal/mcp`、`hub/internal/pipeline`、`hub/cmd/hub`（PostgreSQL 持久化接线）、`ui/`（官方渲染壳 + 真 iframe CSP 沙盒 + `NextNodesBanner`）与 `admin-console/`（待审提交单定版发版 + 规则知识库在线热更与冲突对比）的完整闭环。  
> **状态**：设计终稿待最终批准（不含代码实现）

---

## 1. 设计意图、产品定位与核心边界（Intent & Why）

### 1.1 为什么重构并全栈打通 FDE Studio？
现有仓库中的 `studio/` 仅为单能力、硬编码四步向导的早期原型，且与底层底座之间存在 4 处阻断工业化交付的根本断层：
1. **契约与目录格式漂移**：`hub/internal/pack/types.go` 支持单包多能力（`Capabilities` Map）、多视图（`Surfaces`）与主动巡检（`Triggers`），且 `loader.go` 当前只读单个 `pack.yaml`；而 `studio/` 仅支持编辑 1 个能力、缺失 `Triggers`，导出多文件目录且管道使用扁平 `dependsOn` 结构，导致导出物无法被 `fde-cli` 直接加载校验。
2. **Sidecar 协议未打通**：`fde-cli` 输出的 `ValidateReport` / `EvalCELReport` / `ExecutionResult` 与 `studio/src/ipc/fdeCliBridge.ts` 解析结构不一致，`guard.rs` 未透传 `--save` / `--allow-prod-readonly`，本地仿真实际回退为前端假 Mock。
3. **渲染壳与真沙盒未落地**：仓库 `ui/src/catalog/` 与 `ui/src/renderer/A2UISurfaceRenderer.tsx` 已沉淀 22 个 React 19 官方组件，但 `studio/` 未嵌入真实渲染器，且 `ui/src/sandbox/CustomWidgetSlot.tsx` 目前仅用 `<div data-csp>` 渲染内存组件，尚未实现真正的 `<iframe sandbox>` CSP 隔离与本地预编译产物加载。
4. **研发心智与底座闭环缺口**：真实企业交付（如商家平台）需要**上下文驱动的有向图建模 + 权限隔离规则文档知识库 + 跨包只读节点复用 + 围绕实体的承上启下推荐 + Hub 侧持久化与管理端审发闭环**，而不是孤立的静态 YAML 表单。

### 1.2 核心定位与不可逾越的权责红线
**核心定位**：**「上下文驱动的标准 FDE 能力包制作工作台」**——通过接入项目代码、接口/文件、企业规则文档知识库与研发态 MCP 上下文，辅助梳理出分层有向图（每个节点可点选精修、可复用别家包暴露的只读节点、可定义承上启下实体关联），经本地仿真与 `fde-cli` 确定性编译校验后，产出 100% 确定性的标准 FDE 能力包并提交给管理端。

**Studio 与 Hub 管理台的绝对权责边界（硬约束）**：
- **FDE Studio 只负责「制作（Authoring）」与「提交（Submit）」**：
  - 负责：本地项目管理、上下文挂载、图谱与节点编辑、本地覆盖调试仿真、静态校验、本地 Git 源码维护、打包生成待审提交单交给管理端（或离线导出标准压缩包）。
  - 研发态仅**只读同步**管理端下发的元数据目录（系统连接器目录、别家包 `exports` 只读节点目录、线上规则知识库文档与索引）用于制作，**绝不写入管理端配置**。
- **Enterprise Hub 管理端（Admin Console）统一负责「版本管理」「发布」「拉取与分发」**：
  - 负责：审核 FDE 提交单、分配与管理正式语义版本号（Version Registry）、装包发布/灰度/回滚、各环境包拉取与分发、10 系统连接器与信封加密密钥维护、权限规则文档的运行态在线热更与冲突裁决。

### 1.3 Goals / Non-Goals / Anti-Goals
- **Goals（目标）**
  - FDE Studio 保持**零独立后端桌面形态**（Tauri 2 + React 19 + 本地 `fde-cli` Sidecar），Enterprise Hub 仍是唯一常驻服务。
  - **单一真源与全栈打穿**：Studio、`ui/`、`fde-cli`、`hub/`（含 PostgreSQL 持久化、MCP 规则检索与承上启下引擎、跨包只读执行器）与 `admin-console/` 100% 契约统一、端到端跑通。
  - 落地三大企业刚需能力：**权限隔离规则文档知识库（线上热更优先 + 独立回滚）**、**跨包只读节点复用（联合权限校验 + Semver 解析 + 离线无环锁文件）**、**围绕业务实体的承上启下关联边（Hub 安全候选集 + 上层 AI 个性化重排）**。
  - 以最顺手的 **「本地覆盖（`.fde-local.json` 覆盖 URL / Token / 跨包本地路径 / 单步返回）」** 支撑退款等核心业务 5 分钟端到端验收。
- **Non-Goals（非目标）**
  - 不在 FDE Studio 内做包版本基线管理、正式发版、灰度放量、历史回滚或面向环境的拉取分发（全部归管理端）。
  - 不为 Studio 新增独立后端数据库/协同服务器。
  - 不在 Studio 内置完整代码编辑器（`CustomWidgetSlot` 通过外部 VS Code / Cursor 协同）。
  - 不做自由像素级拖拽前端低代码画板（A2UI 聚焦官方 Core Catalog 结构化模板与字段/动作绑定）。
  - 不在 6 算子管道内支持跨包串行写事务（严守单写端点铁律；跨包写协作仅走承上启下 Handoff 跳转各自审批）。
  - 不在桌面端内置自定义 Java AST 编译器（无 AI 时确定性导入聚焦 OpenAPI 3 / Swagger 与 Markdown；Java Spring/Vue 源码解析归入可选 AI 上下文能力）。
- **Anti-Goals（反目标 — 出现即视为失败）**
  - Studio 本地持有生产密钥、允许调用 `env == "prod"` 的写接口，或把本地调试覆盖文件（`.fde-local.json`）中的 `localhost` URL / 测试 Token / AI Key 混入 Git 或待审提交包。
  - AI 辅助生成的草稿未经 `fde-cli validate` 静态编译和 FDE 确认即覆写工作区。
  - 规则知识库文档或承上启下推荐节点在运行态绕过当前用户权限 Key 直接暴露给 Agent 或一线员工。
  - 管理端装包或回滚能力包代码时，静默覆盖或回滚运营在线热更过的规则文档。

---

## 2. 关键方案取舍记录（Approaches & Decisions）

> 标注说明：**[用户确认]** 表示已在对齐过程中由用户明确选定；**[工程定案 / Agent Call]** 表示经独立工程评审后由设计方确定的技术实现方案，请在审阅终稿时一并核对。

| 决策维度 | 备选方案 | 最终选定与权衡理由 | 决策归属 |
| :--- | :--- | :--- | :--- |
| **整体工程落地路线** | A. 基于现有仓库 `studio/` + `ui/` + `hub/` + `admin-console/` 增量升级<br>B. 另起炉灶独立重写 | **选 A**：直接复用现有 22 个 React 19 A2UI 组件与 Go 内核，确保研发预览与运行态 100% 同源零漂移。 | **[用户确认]** |
| **本轮交付范围** | A. 先只做 Studio + 最小契约，Hub 运行态与管理台后置<br>B. 一次性全栈打穿（Studio + Hub 运行态/PG 持久化 + `ui/` 增强 + Admin Console 审核/热更页） | **选 B**：一次性打穿从 FDE 本地制作提交、管理端定版发布、规则在线热更到运行态 MCP 检索与跨包执行的全闭环。 | **[用户确认]** |
| **Studio 架构形态与权责边界** | A. 零独立后端，Studio 只管「制作」与「提交」；版本管理、发布、拉取全归管理端<br>B. Studio 自带协同后端并兼做版本发版 | **选 A**：守住「Enterprise Hub 为唯一常驻服务」与研发/生产隔离红线，源码不出本机。 | **[用户确认]** |
| **主工作台 IA 与图谱形态** | A. 纯四步顶栏向导<br>B. 左资产树 + 中央两级分层有向图（L1 拓扑 / L2 节点精修）+ 右侧动态抽屉 | **选 B**：用强语义分层有向图替代无序“蜘蛛网”，兼顾全局关系可视化与单节点精准编辑。 | **[用户确认]** |
| **6 算子内部编排方式** | A. 嵌套结构化积木块 + 实时同步标准 YAML<br>B. 自由拖拽连线画布 | **选 A**：1:1 映射 Go `StepSpec` 树形结构，天然无环、不乱线、导出零失真。 | **[用户确认]** |
| **`CustomWidgetSlot` 预编译流** | A. 本地 Vite 一键预编译 + 真实 SHA-256 SRI 随待审包提交管理端（Git 仅存源码）<br>B. 强制企业 Git CI 编译产出 bundle | **选 A**：FDE 本机 1 秒出真实 SRI 并在真沙盒验完即可提交，零 CI 阻塞；Git 仓库保持干净。 | **[用户确认]** |
| **本地仿真联调方式** | A. 本地直接覆盖（`.fde-local.json` 覆盖 URL / 测试 Token / 跨包本地路径 / 单步返回）<br>B. 引入外部重型 Mock 集群（WireMock 等） | **选 A**：最贴合真实研发直觉、零额外重进程；覆盖配置与正式包物理分离并自动 `.gitignore`。 | **[用户确认]** |
| **规则文档在线热更 vs 发包冲突策略** | A. 线上热更优先 + 管理台审核冲突提示 + 代码回滚不回滚规则 + Studio 可一键拉取同步<br>B. 每次装包直接以 Git 文档覆盖线上 | **选 A**：保护商家平台运营在线调整政策的敏捷性，杜绝发代码或回滚误盖最新业务规则。 | **[用户确认]** |
| **研发态 AI 模型接入与离线合规开关** | A. 企业内网网关 / 本地 Ollama 优先 + 允许个人 BYO Key + 显式勾选扫描范围 + 云端出站脱敏；预留管理端开关（本地缓存签名策略，下发禁用后离线仍生效）<br>B. 彻底禁用个人 BYO Key | **选 A**：兼顾强合规企业（下发策略后断网亦不可绕过）与快速试点，不静默扫全盘。 | **[工程定案 / Agent Call]** |
| **多环境连接器绑定与 Hub 提交拓扑** | A. 包内 `connectors/*.yaml` 仅作开发/离线契约快照（零密钥），Hub 装包/运行态按 `connector_refs` 动态绑定目标环境的 `ConnectorStore`；Studio 配置 1 个管理端 URL（支持切换环境配置档）<br>B. Studio 按环境反复改写连接器 URL 提交多份包 | **选 A**：真正支持“Studio 制作提交 1 份包，管理端跨 dev/staging/prod 晋级分发”，同时仍校验端点白名单与 `env == hub.env`。 | **[工程定案 / Agent Call]** |
| **`CustomWidgetSlot` 真 CSP 隔离与托管路由** | A. 升级为真 `<iframe sandbox="allow-scripts">` + 异步 `postMessage` StateBus 桥；模板用包内相对逻辑路径 `widget://<slot_id>/bundle.js`，本地走 Tauri 自定义协议，运行态走 Hub `/assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js`<br>B. 保持同窗口 `<div data-csp>` 内存渲染 | **选 A**：宿主页本身需访问 Hub 与 AI 接口，唯有独立 `iframe sandbox` 才能真正施加 `connect-src 'none'` 禁网与真实 SRI 校验。 | **[工程定案 / Agent Call]** |
| **跨包 `exports`/`pack_refs` 契约、权限与离线校验** | A. `ExportedNode` 为具名只读 `PipelineSpec` 契约；运行态执行**联合权限校验（调用方 + 被调节点均须通过，Fail-Closed）**；`PackStore` 支持按 Semver 范围解析最新兼容已装版本；同步目录时生成 `pack-deps.lock.yaml` 支撑离线无环/契约检查<br>B. 仅在 Hub 装包时检查且调用方单边鉴权 | **选 A**：离线 `fde-cli` 与 CI 均可提前拦截跨包断链/成环，运行态绝不因跨包复用产生越权漏洞。 | **[工程定案 / Agent Call]** |
| **`manifest.version` 归属与提审包传输格式** | A. 研发态 `manifest.version` 可缺省（默认 `0.0.0-draft`），管理端审发时正式盖章 Semver（装包仍强校验正式版本号）；`POST /control/v1/submissions` 走 `multipart/form-data`（上限 20 MiB）接收 `.fdepack.tar.gz`<br>B. 强制 Studio 填写正式版本并用 4 MiB JSON 提交 | **选 A**：彻底兑现“Studio 不做版本管理”，且支持携带预编译扩展组件包与多文件资源。 | **[工程定案 / Agent Call]** |
| **Studio ↔ Hub 认证与非 AI 导入边界** | A. 一期支持管理端签发 FDE 专属 PAT/Token 映射新角色 `pack_submitter`（存 OS Keychain，预留二期 OIDC PKCE）；无 AI 时确定性导入支持 OpenAPI 3/Swagger + Markdown + Hub 目录，Java Spring/Vue 解析与研发态 MCP（`stdio` + Streamable HTTP 只读）作为 AI 副驾上下文提供方 | **选 A**：避免在桌面端维护脆弱的 Java AST 编译器与重型登录前置阻塞，兼顾零 AI 可用性与 AI 强赋能。 | **[工程定案 / Agent Call]** |

---

## 3. 维度 1：FDE 交付工作流、Hub 规则库/图谱协同与界面信息架构（IA）

### 3.1 端到端交付工作流（5 步闭环）
```mermaid
flowchart LR
    S1["1. 接入上下文<br/>本地源码/OpenAPI/规则文档<br/>+ Hub只读目录 + 研发态MCP"]
    S2["2. L1 分层有向图建模<br/>连接器/跨包节点 → 能力与实体<br/>→ 承上启下边 → 视图与护栏"]
    S3["3. L2 节点精修<br/>①权限与规则库 ②6算子与单写<br/>③A2UI与CEL双视图"]
    S4["4. 本地覆盖仿真验收<br/>覆盖URL/Token/跨包路径<br/>左真界面多端 · 右X光单步"]
    S5["5. 一键体检并提交管理端<br/>fde-cli校验 + 零密钥扫描<br/>→ 管理端定版发布与分发"]
    S1 --> S2 --> S3 --> S4 --> S5
```

### 3.2 两项核心业务机制（Studio 制作 ↔ Hub 运行态全栈协同）

#### 机制 A：权限隔离的规则文档知识库（Governed Rule KB · 线上热更优先）
面向商家平台等含大量平台规则/SOP 文档的场景，规则文档是**运行态与业务权限强绑定、独立版本化的企业规则资产**：
- **Studio 制作态**：在能力包 `knowledge/*.md` 中编排/导入 Markdown 规则文档，使用 YAML Frontmatter 声明 `doc_id`、`title`、`base_revision`（记录同步自管理端的基线版本）、`required_permissions`（复用 `<connector_id>::<perm_key>`）、可选 `data_scopes`、`linked_entities`、`linked_capabilities` 与章节锚点；AI 读完文档可提炼 `cel-go` 硬护栏草稿并写入双向溯源字段 `source_doc_ref`（如 `rule-refund-2026#section-2`）。
- **Hub 持久化、在线热更与冲突裁决（用户确认策略 A）**：
  - 规则文档在 PostgreSQL 中独立建表与版本化（`rule_documents` + `rule_document_revisions`），**与能力包代码版本解耦**；
  - 运营/合规管理员可在 **Hub Admin Console** 直接在线编辑发布规则热更（递增 `revision` 并记审计日志）；
  - 当 FDE 提交新包时，若包内 `knowledge/<doc_id>.md` 的 `base_revision` 落后于线上当前 `revision`，管理台审核页自动**标黄冲突并展示双向 Diff**，默认选择**「保留线上热更版」**（管理员可逐篇人工选择“用提交包覆盖”）；
  - **代码回滚不误回滚业务规则**：管理员在管理台回滚能力包代码版本时，独立热更过的规则文档保持当前线上生效版不动；
  - **Studio 一键反向同步**：Studio 点「同步管理端目录」时，支持一键将线上运营热更后的最新规则文档拉回本地 `knowledge/*.md` 并更新 `base_revision`。
- **Hub 运行态检索（零 LLM 循环）**：
  - `hub/internal/mcp` 新增标准工具 `knowledge.search_rules` 与资源 `fde-kb://{doc_id}`，检索前**强制先按调用人实时权限 Key（+ 可选 `data_scopes`）做 Fail-Closed 过滤**，基于 PostgreSQL 全文检索 + 实体/标签索引返回受 Payload Budget（≤ 16KB）截断的精简规则片段；
  - CEL 硬护栏拦截操作时，一线工作区直接联动展示对应 `source_doc_ref` 条款原文（同样经过权限校验）。

#### 机制 B：围绕业务实体的「承上启下」关联 + 上层 AI 个性化推荐
以“设置商品（`mall.upsert_sku`）”或“完成退款（`order.refund`）”为例，操作完成后自动承接最相关的后续功能点：
1. **Studio 图谱建模**：每个能力声明产出/消费的实体（`entities: ["sku"]`），FDE（或 AI 扫代码/实体后提议）在 L1 有向图上建立**承上启下边（`handoff_edges`）**（可指向本包或别家包 `exports` 节点），每条边定义：
   - `target`（`capability_id` 或 `pack_ref::export_id`）；
   - `when_expr`（`cel-go` 布尔条件，如 `output.stock == 0` 或 `output.category == "fresh"`）；
   - `param_mapping`（`cel-go` 映射表，如 `sku_id: output.sku_id`，一键带参直达、零重复检索）；
   - `intent_hints`（面向 AI 的场景/岗位语义提示与基础优先级）。
2. **Hub 运行态安全候选集**：在能力提交完成或按实体查询关联能力时，`hub/internal/mcp` 与工作区响应标准返回 `suggested_next_nodes[]`——经 **显式 `handoff_edges` + 同实体索引 + `when_expr` 求值 + 当前用户权限 Key 实时过滤（Fail-Closed）** 产出 3~8 个合法带参候选节点（附带用户历史高频权重提示）。
3. **上层 Agent / 副驾个性化重排**：上层 Agent 或二期助理副驾仅能在 Hub 返回的**安全候选集**内，结合员工岗位习惯与当前上下文做个性化排序与自然语言引导——**既有 AI 个性化，又绝不幻觉编造不存在或无权限的节点**。

### 3.3 FDE Studio 界面信息架构（IA）
- **启动页（Project Launcher）**：打开本地 Git 能力包目录、从标杆场景模板（门店补货调价 / 售后退款审批 / 商城选品上架）新建包、配置目标 Hub 管理端 URL 与 FDE 开发者 Token（支持多环境配置档切换）。
- **常驻顶栏（Global Header）**：包名与本地 Git 分支（草稿标识 `draft`）、**环境物理锁徽章**（`DEV` 绿 / `STAGING` 蓝 / `PROD · 写操作物理锁定` 红）、**实时静态编译状态灯**、快捷按钮：`[同步管理端目录]`、`[AI 副驾]`、`[本地覆盖设置]`、`[体检并提交管理端]`。
- **左栏：能力包资产导航树（约 220px）**：
  - `上下文与知识库`（挂载源码/OpenAPI、本包 `knowledge/` 规则文档、研发态 MCP）
  - `底座连接器引用`（同步自管理端的只读连接器契约快照）
  - `跨包暴露节点引用`（同步自管理端的别家包 `exports` 只读节点）
  - `本包业务能力 (Capabilities)`（支持新建、复制、标示红绿校验点）
  - `本包对外暴露 (Exports)`（声明本包哪些只读查询节点允许被别家包复用）
  - `主动巡检 (Triggers)`（Cron / Webhook 巡检配置）
  - `Git 与提交管理端`
- **中央主工作区（3 视角平滑切换）**：
  1. **`[L1 包级分层有向图]`**：从左至右 4 泳道——`① 上下文/连接器/跨包只读节点` → `② 业务能力与实体/巡检` → `③ A2UI 视图与 CEL 护栏/规则溯源` → `④ 单写落库与承上启下推荐边`。单击任意节点/边在右侧编辑，双击能力节点下钻 L2。
  2. **`[L2 节点精修]`**：能力内 **3 段精修条**（`1. 权限、实体与规则库` → `2. 6算子管道、原子动作与单写端点` → `3. A2UI 模板、扩展槽与 CEL 护栏`），每步带实时完成状态打勾。
  3. **`[本地仿真器]`**：左半屏真实多端界面预览 + 右半屏 X 光单步调试。
- **右侧动态抽屉（互斥滑出）**：`节点/边属性检查器` | `AI 建模副驾（Pending Diff）` | `静态编译诊断列表` | `极简 Git 变更 Diff`。

---

## 4. 维度 2：连接器接入、6 算子异步管道与 `cel-go` 双视图编辑体验

### 4.1 连接器接入与跨包只读节点契约
- **底座连接器多环境绑定（工程定案）**：
  - 从管理端同步落盘到 `connectors/*.yaml` 的连接器定义仅作为**开发/离线契约快照（含端点白名单与 Schema，绝不含密钥）**；
  - 能力包通过 `connector_refs` 引用系统 ID；当管理端将同一份提交包发布到 `dev` / `staging` / `prod` 时，目标 Hub 运行态按 `connector_refs` **动态绑定自身 `ConnectorStore` 中对应环境的真实 `base_url` 与 KMS 信封加密凭证**，同时强校验 `connector.env == hub.env` 及所有被调用端点均在白名单内。
- **确定性导入（无 AI 100% 可用）**：内置 OpenAPI 3 / Swagger (JSON/YAML) 解析器，自动抽取端点路径、HTTP 方法、请求/响应 Schema，推断 `query` vs `mutation` 与 `idempotent` 标记；UI 层绝不提供裸 URL 输入框（防 SSRF）。
- **跨包暴露只读节点（`exports` & `pack_refs` · 工程定案）**：
  - 每个 `ExportedNode` 是一个具名**只读 `PipelineSpec` 契约**（可复用本包已有只读能力或独立定义只读子管道），显式声明 `id`、`input_schema`、`output_schema`、`required_permissions` 与 `sample_response`；
  - **联合权限校验（Fail-Closed）**：运行态 Pack A 调用 Pack B 的只读暴露节点时，Hub 强制同时校验调用人满足 **Pack A 能力权限 Key + Pack B 暴露节点权限 Key**（缺一即拒绝）；
  - **Semver 解析与兼容保护**：Hub `PackStore` 保留多版本装包记录，跨包 `pack_refs`（如 `wms-core@^1.2.0`）自动路由到已安装且满足该 Semver 范围的最新版本；装包前校验全部依赖均有兼容版本在线，卸载/下线被引用版本时拦截告警；
  - **离线无环与契约锁文件（`pack-deps.lock.yaml`）**：Studio 同步管理端 `GET /control/v1/catalog/exports` 时自动更新 `pack-deps.lock.yaml`（记录外部节点 Schema、必需权限、示例出参与传递依赖边），使本地 `fde-cli validate` 离线即可完成契约校验与跨包 DAG 无环检测；Hub 装包时再基于实时全库依赖图复检无环。

### 4.2 6 算子嵌套积木块编排（1:1 对齐 Go `StepSpec`）
以 `hub/internal/pack/types.go` 的嵌套树形 `StepSpec` 为单一真源，采用 **「左栏嵌套结构化积木块 + 右栏实时同步标准 YAML」**：
- **6 类结构化块**：`sequence`（纵向顺序）、`parallel`（横向多列并发）、`for_each`（硬限滑块 `max_items 1..50`、`concurrency 1..5`，块内灰显禁用所有 `mutation` 端点）、`paginate`（硬限 `max_pages 1..10` + 游标映射）、`switch`（可视化/CEL 分支 + `default` 槽）、`call`（仅可下拉选已声明连接器端点或跨包只读节点，内置单步 `timeout`、只读 `retry 0..3`、`on_error: fail | fallback` 及降级 JSON）。
- **上游字段智能补全**：根据 OpenAPI / `pack-deps.lock.yaml` / 样本响应，编写 `params` / `body_expr` / `output` 时自动提示 `input.*`、`steps.<id>.*`、`item.*`、`user.data_scopes.*`。
- **单写落库区与领域原子动作区物理拆分**：查询管道下方独立放置「单写落库契约」（UI 锁死最多 1 个 `mutation` 端点 + 可选 `readback_endpoint` + `idempotent` + `business_object_key_expr`）；`atomic_actions` 强制声明稳定语义主键与 `update_expr`（禁用数组下标 Patch）。

### 4.3 `cel-go` 可视化 ↔ 代码双视图
统一复用于 **业务硬护栏**、**审批路由**、**管道分支/承上启下条件** 与 **权限/DLP 抽取**：
- **80% 高频规则双向同步**：可视化条件块（字段 / 运算符 / 值 + `AND`/`OR` + 绑定规则文档 `source_doc_ref`）与右侧 `cel-go` 实时互转。
- **20% 高级表达式无损保护**：检测到 `all()` / `exists()` / 三元运算 / 跨字段算术时自动切入 **「高级代码主控模式」**，绝不静默覆盖手写表达式。
- **真 Go `fde-cli eval-cel` 实时编译 + 边界样例表**：300ms 防抖调用本地 `fde-cli` 校验语法与返回类型（护栏必 `bool`、路由必 `string`），内置边界用例表一键回归。

---

## 5. 维度 3：A2UI 模板编排、`CustomWidgetSlot` 外部 IDE 协同与预编译流

### 5.1 A2UI 固化模板编排（真嵌入 `ui/` 官方 React 19 渲染壳）
- **数据结构对齐**：`hub/internal/pack/types.go` 的 `A2UISurface` 对齐到 `ui/src/types/a2ui.ts` 的 `A2UISurfaceTemplate`（树形 `root: A2UIComponentNode` + `actions: A2UISurfaceAction[]` + `surfaceVersion`），并在 `ui/src/catalog/` 新增官方组件 **`NextNodesBanner`**（渲染提交完成后的承上启下带参推荐卡片）。
- **三栏协同**：左栏场景预设 + 官方 Core Catalog 组件树；中栏真嵌入 `ui/src/renderer/A2UISurfaceRenderer.tsx` 实时预览（一键切换「员工编辑态 / 审批只读快照 / 桌面 420px / 手机 375px」）；右栏 `bind` 字段下拉绑定、强制绑定已声明的 `atomic_actions` 与带态深链 `deep_link_url`。

### 5.2 `CustomWidgetSlot` 外部 IDE 协同、真 CSP 沙盒与本地预编译流
1. **一键脚手架 + 白名单唤起外部 IDE**：在 `widgets/<slot_id>/` 生成独立 Vite + React 19 + TS 工程（内置 `StateBusWidgetProps` SDK 与 ESLint 禁网规则），经 `guard.rs` 白名单唤起本机 `code` 或 `cursor`。
2. **真 `<iframe sandbox>` CSP 隔离改造（工程定案）**：
   - 将 `ui/src/sandbox/CustomWidgetSlot.tsx` 升级为 **真 `<iframe sandbox="allow-scripts">` 容器**，由容器响应头/Meta 强制施加 `default-src 'none'; script-src 'self'; connect-src 'none'` + 真实 SHA-256 SRI 校验；
   - 宿主与扩展组件间通过**异步 `postMessage` StateBus 协议**通信（推送 `dataModel`/`readOnly`，回传 `dispatchAtomicAction`/`uploadAsset`/`navigateHandoff`），彻底隔离宿主页网络与 DOM；
   - 保留强制 **`ErrorBoundary` + 沙盒崩溃/超时监控**：一键点击「模拟组件崩溃」验证无缝降级为 `DiffViewer` / `JsonFallbackView`。
3. **逻辑路径统一解析与本地预编译门禁**：
   - `surfaces/*.yaml` 中 `custom_widget.url` 统一使用包内相对逻辑路径 `widget://<slot_id>/bundle.js`（零硬编码域名）：Studio 本地预览时由 Tauri 自定义协议映射到 `widgets/<slot_id>/dist/bundle.js` 并支持文件监听热刷；Hub 运行态映射到 `/assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js`（由对象存储/本地存储托管）；
   - 本地 Vite 预编译自动生成 **真实 SHA-256 SRI 哈希**，强校验 **gzip ≤ 300KB** 与 **AST 零 `fetch`/`XMLHttpRequest`/`WebSocket`/`eval`/`new Function`**；`widgets/*/dist/` 默认写入 `.gitignore`，仅在打包提审时自动构建并打入 `.fdepack.tar.gz` 交管理端托管。

---

## 6. 维度 4：本地多端仿真器（L0–L3）与 Step Inspector 单步调试体验

### 6.1 核心设计：「本地覆盖（`.fde-local.json`）+ 左真界面 · 右 X 光透视」
所有本地调试覆盖统一写入能力包根目录的 **`.fde-local.json`**（自动 `.gitignore`，**打包提交时物理排除**），支持直接覆盖 5 项内容：
1. **连接器 Base URL 覆盖**：将 `dev`/`staging` 连接器临时指向 `http://localhost:8080` 或内网联调地址（连接器标为 `prod` 或命中生产域名清单时物理拦截写操作）。
2. **本地测试 Token / 请求头覆盖**：直接粘贴 Dev 测试 Bearer Token、Cookie 或 `X-Act-As-User` 工号/测试签名头立即发真请求；出站面板仍显式核验前门 MCP `Authorization` 剥离（No Token Passthrough）。
3. **跨包依赖覆盖（3 选 1）**：对每个 `pack_refs` 依赖，可任选：① 挂载本机兄弟包目录（如 `../wms-core`，由 `fde-cli` 递归真跑双包管道）；② 覆盖单步自定义 JSON；③ 使用 `pack-deps.lock.yaml` 示例出参离线回放。
4. **单步响应与异常覆盖**：任选一步覆写返回 JSON、模拟超时 3s / HTTP 503，或模拟写接口超时无响应（验证非幂等锁死转 `manual_review` 防重复打钱）。
5. **模拟员工权限与审批视角**：快捷勾选 `<connector_id>::<perm_key>` + `data_scopes`，或填 Dev 工号直调测试环境 `permission_provider` 探测真实抽取结果。

### 6.2 端到端业务验收体验（以「订单退款 `order.refund`」为例）
- **左半屏（真实多端界面预览 — 测界面表现）**：
  - 真实渲染当前 A2UI 界面（可填金额、看凭证、点提交），顶栏一键切 **4 种视角**：**L3 桌面侧栏（420px + 提交后 `NextNodesBanner` 带参直跳下一节点仿真）** / **L2 企微卡片 + 375px 手机 H5** / **审批人只读冻结快照态** / **L0 纯文本降级（含 ≤16KB Payload 预算条、语义错误码与一次性确认链接）**；外加「空数据 / 组件崩溃兜底」快捷验证开关。
- **右半屏（Step Inspector X 光透视 — 测功能/规则/接口）**：
  - 真实消费 `fde-cli run-pipeline --trace` 输出的嵌套 `StepTrace[]`（跨包调用可折叠展开子调用树）；
  - 单步展开查看实际请求 URL、脱敏后请求头、`null`/缺失字段标黄、真实响应 JSON、耗时、`traceparent`、DLP 脱敏前后对比；
  - 专属卡片展示 **CEL 硬护栏拦截与规则文档溯源（证实未发下游写请求）** 及 **非幂等防重锁状态（写超时 `retry=0` 且 `business_object_key` 转 `manual_review`）**。
- **场景测试集一键回归（`fixtures/<cap_id>.json`）**：将验通的 4 类退款场景（¥120 正常 / ¥1500 硬拦截 / ¥600 财务审批 / 接口超时防重）脱敏存为 Git 测试集，改完规则一键全量回归。

---

## 7. 维度 5：可选研发态 AI 辅助建模（Copilot）的交互边界与校验门禁

> **注**：本维度中的「模型接入与离线策略缓存」及「Java 源码/研发态 MCP 归属 AI 上下文提供方」为 **[工程定案 / Agent Call]**。

### 7.1 隔离、上下文提供方与隐私策略
- **100% 可选、纯研发态**：关闭 AI 时全部手工制作、OpenAPI 导入、仿真与提交功能完整可用；AI Key 仅存内存/OS Keychain，绝不进包、绝不进 Git、绝不进 Hub 运行态。
- **模型接入与离线合规开关**：优先支持企业内网 OpenAI 兼容网关 / 本地 Ollama，默认允许个人 BYO Key；若连接的 Hub 下发签名策略 `allow_personal_byo_key: false`，Studio 在本地持久化该策略，**离线断网时依然遵守企业禁令**（不可靠拔网线绕过）。
- **显式上下文范围 + 出站脱敏**：AI 仅读取 FDE 显式勾选的文件/目录/规则文档；支持挂载 **Java Spring Controller / Vue 源码目录** 与 **研发态只读 MCP Client（支持本地 `stdio` 与远程 Streamable HTTP 的只读 `tools`/`resources`）** 作为上下文源；调用非内网云模型前自动剥离密钥/Token/生产 IP。

### 7.2 5 项辅助能力与 4 道不可绕过的校验门禁
- **5 项能力**：① 扫上下文出 L1 有向图与承上启下边草稿；② 从规则文档提炼 `cel-go` 硬护栏并绑定 `source_doc_ref`；③ 节点级定点生成 6 算子/A2UI；④ 一键生成 4 类仿真边界测试 JSON；⑤ 按 `fde-cli` / Step Inspector 报错给最小 Diff 修复。
- **4 道硬门禁**：
  1. **Pending Diff 隔离 + 来源溯源**：AI 输出永不直接写工作区，每项附带出处（Controller/规则文档章节）；
  2. **强制真 `fde-cli validate` 编译通过才解锁 Apply**：任意 1 条 Error（无环、上限、白名单、单写、真实 `cel-go` 类型、官方组件白名单、跨包无环）即物理锁死应用按钮（支持将精确报错回喂 AI 自动修复最多 2 轮）；
  3. **逐项 Cherry-Pick 采纳**：FDE 按模块/单条规则勾选采纳；
  4. **提审复核标黄**：未经人工确认或仿真的 `ai_drafted` 节点在提审清单自动标黄提示。

---

## 8. 维度 6：Git 工程化、环境物理锁与打包提交管理端闭环

### 8.1 统一模块化多文件 Git 目录规范
`hub/internal/pack/loader.go` 升级为原生支持多文件目录加载（向后兼容单文件 `pack.yaml`）：
```text
<pack-repo>/
├── pack.yaml                     # manifest（研发态 version 可缺省为 0.0.0-draft）、connector_refs、pack_refs、exports
├── pack-deps.lock.yaml           # 同步管理端跨包暴露节点时生成的契约与依赖图锁文件（供离线校验）
├── connectors/                   # 管理端只读连接器契约快照（零密钥，运行时由 Hub ConnectorStore 接管）
├── policies/                     # R1/R2 资产策略
├── capabilities/                 # 单能力单文件（含 entities、handoff_edges、guardrails.source_doc_ref）
├── surfaces/                     # 对齐 A2UISurfaceTemplate 的固化界面树（widget://<slot_id>/bundle.js）
├── knowledge/                    # 权限隔离规则文档（Markdown + Frontmatter，含 base_revision）
├── triggers/                     # 主动巡检触发器（Cron / Webhook）
├── widgets/                      # CustomWidgetSlot 源码（dist/ 被 .gitignore 忽略）
├── fixtures/                     # 脱敏回归测试集
├── .fde-local.json               # [自动 .gitignore] 本地调试覆盖（URL/测试Token/跨包本地路径）
└── .gitignore                    # 自动生成：忽略 .fde-local.json、widgets/*/dist、*.secret*
```

### 8.2 极简 Git 面板与三重环境物理锁
- **极简 Git 面板**：结构化业务 Diff / 文本 Diff 切换、写提交信息一键 Commit、Push 推送远程仓（复杂分支合并交给外部 IDE/Git）。
- **三重环境物理锁**：UI 置灰 + Rust `guard.rs`（校验连接器 `env` 与覆盖 URL）+ Go `fde-cli`（`ErrProdWriteForbiddenInLocalMode`）三重物理禁止本地调用 `prod` 写操作；`prod` 只读需二次确认透传 `--allow-prod-readonly`。

### 8.3 提交前 5 项体检 → 交棒 Hub 管理端全生命周期
- **提交前 5 项硬门禁（全绿才放行）**：
  1. `fde-cli validate` 静态编译 0 错（含跨包无环、只读约束、CEL 类型与单写校验）；
  2. 所有启用中的 `CustomWidgetSlot` 已完成本地 Vite 预编译（真实 SHA-256 SRI、gzip ≤ 300KB、AST 禁网）；
  3. 敏感信息与脏文件扫描 0 命中（确认打包清单排除 `.fde-local.json`、Token、私钥、AI Key）；
  4. 所有 `knowledge/*.md` 均显式声明 `required_permissions`（防误公开）；
  5. 附带最近一次本地仿真测试集摘要。
- **双通道提交给管理端**：
  - **在线提交**：使用 `pack_submitter` 角色凭证调 `POST /control/v1/submissions`（`multipart/form-data`，上限 20 MiB），上传 `.fdepack.tar.gz` + SHA-256 摘要 + 变更说明 + 仿真摘要，生成 `pending_review` 待审单并返回管理端审核链接（Studio **不定版、不发布、不拉取**）；
  - **离线导出**：强内网环境一键导出 `.fdepack.tar.gz` + `manifest.sha256` 供人工上传管理端。
- **管理端全生命周期接棒**：管理员在 `admin-console/` 审核待审单（含规则文档冲突对比：默认保留线上热更版）→ 分配正式 Semver 版本号 → 托管预编译扩展组件 → 执行装包发布、灰度、回滚（独立于规则文档）与多环境拉取分发。

---

## 9. 全栈工程落地契约与改造清单（Builder-Ready Full-Stack Delta）

本轮一次性全栈打穿覆盖以下 8 个模块（严格对齐仓库现有目录结构）：

| 模块路径 | 当前现状 | 本轮必做全栈改造与契约 |
| :--- | :--- | :--- |
| **1. `hub/internal/pack/`** | 仅支持单文件 `pack.yaml`、无跨包/承上启下/知识库字段、`A2UISurface` 扁平、`manifest.version` 必填 | ① `types.go` 增补 `PackRefs`、`Exports`（具名只读 `PipelineSpec`）、`KnowledgeDocs`（含 `base_revision`/`required_permissions`）、`Capability.Entities`、`Capability.HandoffEdges`、`GuardrailRule.SourceDocRef`、`StepSpec` 跨包引用、`A2UISurface.Root`/`Actions`；<br>② `loader.go` 升级支持多文件目录 + `pack-deps.lock.yaml` 加载（兼容单文件），新增研发态 draft 版本放行（装包仍强校验正式 Semver）、跨包只读与无环检查、规则文档权限必填检查；<br>③ 调整连接器解析：`connector_refs` 运行态由 Hub `ConnectorStore` 动态绑定并校验白名单与 `env == hub.env`。 |
| **2. `hub/cmd/fde-cli/`** | 已有 `validate`/`eval-cel`/`run-pipeline`，缺本地覆盖与打包命令 | ① 统一 JSON 输出契约与 Studio TS 1:1 对齐；<br>② `run-pipeline` 增补 `--override-file .fde-local.json`（URL/Header/单步返回/故障注入/跨包本地目录递归执行）与 `--perms <json>`；<br>③ 新增 `package <packDir> --out <tar.gz>`（执行 5 项体检、打包预编译 widget、排除 `.fde-local.json`、输出 SHA-256 清单）。 |
| **3. `hub/internal/pipeline/`** | 仅执行单包内连接器端点 | 支持跨包只读 `ExportedNode` 递归执行（按 `pack_refs` Semver 路由），强制执行**调用方 + 被调节点联合权限 Key 校验（Fail-Closed）**、防环深度保护与嵌套 `StepTrace` 采集；连接器运行时统一从 `ConnectorStore` 解析。 |
| **4. `hub/internal/mcp/`** | 已有工具发现与工作区响应，缺规则知识库检索与承上启下推荐 | ① 新增标准 MCP 工具 `knowledge.search_rules` 与资源 `fde-kb://{doc_id}`（权限 Key Fail-Closed 过滤 + PG 全文/实体索引 + 16KB 预算截断）；<br>② 在工具/工作区执行结果中输出 `suggested_next_nodes[]`（基于实体索引 + `handoff_edges` + `when_expr` + 实时权限过滤 + 预填参数映射 + 历史偏好权重），供上层 Agent 个性化重排。 |
| **5. `hub/internal/control/` + `hub/internal/storage/` + `hub/cmd/hub/`** | 仅内存 Store、`hub/cmd/hub/main.go` 未接 PG、缺提交单/目录/规则库/widget 托管接口与 `pack_submitter` 角色 | ① 完成 PostgreSQL 持久化 Store 接线（连接器、多版本 `PackStore`、待审提交单 `submissions`、独立版本化 `rule_documents`/`revisions`、审计与 `pack_submitter` 认证）；<br>② 新增只读目录接口 `GET /control/v1/catalog/{connectors,exports,knowledge}`（含离线 AI 策略下发）；<br>③ 新增 `POST /control/v1/submissions`（`multipart/form-data` ≤20 MiB，`pack_submitter` 可调）及审发/定版/规则冲突裁决/规则在线热更接口；<br>④ 新增预编译扩展组件安全托管路由 `/assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js`（带 CSP/SRI 头）。 |
| **6. `ui/`** | 已有 22 个官方组件，`CustomWidgetSlot` 为内存组件渲染，缺 `NextNodesBanner` | ① 新增官方 Core Catalog 组件 `NextNodesBanner` 并同步 `ui/src/types/a2ui.ts`；<br>② 将 `ui/src/sandbox/CustomWidgetSlot.tsx` 改造为**真 `<iframe sandbox="allow-scripts">` + 异步 `postMessage` StateBus 桥 + 真实 SHA-256 SRI + `ErrorBoundary` 降级**。 |
| **7. `admin-console/`** | 已有连接器/装包/审计基础页面 | 新增两大核心治理页：① **待审提交单审核台**（展示包 Diff、仿真摘要、**规则文档热更冲突对比默认保留线上**、管理员填正式 Semver 盖章发布与多环境晋级/回滚）；② **规则文档知识库管理台**（在线 Markdown 热更、权限 Key 绑定、版本历史审计）。 |
| **8. `studio/`（React 19 + Tauri 2 Rust）** | 单能力四步原型、假预览、假 Mock | ① 重构为启动页 + 左资产树 + 中央 L1 分层有向图 / L2 节点 3 段精修 / 仿真器 + 右侧动态抽屉；<br>② 嵌入真实 `ui/` `A2UISurfaceRenderer` + 真 `iframe` `CustomWidgetSlot`；<br>③ 6 算子嵌套积木块 + 真 `fde-cli` CEL 双视图 + OpenAPI 确定性导入 + `.fde-local.json` 本地覆盖仿真器与 4 视角预览 + 场景回归测试集；<br>④ Rust 侧补齐 `guard.rs` 覆盖 URL 生产写拦截、`build_custom_widget`（本地 Vite + 真 SHA-256 SRI + gzip/AST 检查）、文件监听、极简 Git、`secret_scan`、在线提交/离线导出与本地/内网/BYO AI 副驾（含离线缓存合规开关 + 只读研发态 MCP 客户端）。 |

---

## 10. 交由实现阶段决定的细节（Left to the Builder）

以下实现细节不影响产品边界与核心契约，由实现者在编写计划与编码时自主选型：
- `studio/` 前端状态管理方案（Zustand / Context+Reducer）与 L1 分层有向图渲染库选型（轻量自绘 SVG/HTML 分层布局或锁定泳道的 `@xyflow/react`）；
- `hub/internal/storage/` PostgreSQL 驱动与 SQL Migration 工具的具体组织方式，以及中文全文检索分词配置；
- `studio/src-tauri/` 极简 Git 面板底层采用系统 `git` CLI 子进程还是 `git2` crate；
- 单元测试、Go 集成测试与 Studio Vitest/Playwright E2E 测试的具体拆分粒度与测试夹具布局；
- UI 微交互动效、快捷键体系与非关键文案细节。
