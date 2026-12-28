# FDE Studio 产品级交互与架构重设计方案（v2.0 · 已定稿）

> **文档状态**：已评审定稿（v2.0 · 2026-12-28）  
> **适用产品**：FDE Studio（桌面研发台 · Tauri Rust + React + TypeScript + WebGL2 + SQLite）  
> **协同平台**：FDE Hub（企业中台）、FDE Agent（企业助理）、FDE View（托管交互页）  
> **核心目标**：将 FDE Studio 从“面向 YAML 的重型三栏 IDE”彻底重构为**“以公司租户为边界、以支撑数万级节点的 100% 全屏能力地图为核心舞台、以全模态资料接入与逐个点亮增量交付为主线”**的企业级 AI 能力生产平台。

---

## 1. 产品定位、痛点诊断与核心设计原则

### 1.1 现状问题诊断
当前原型（`ProjectLauncher` + `WorkbenchShell`）存在四个结构性体验问题：
1. **心智模型倒置**：启动即暴露 `pack.yaml`、本地 Git 目录、Hub URL、Submitter Token，要求 FDE 先理解底层包结构才能开工。
2. **屏幕空间被重型导航切碎**：固定左侧资产树 + 顶栏 + 中央三视图切换栏 + 右侧动态抽屉，导致核心的“能力地图”只剩一小块狭长区域，节点超过 10 个即拥挤失控。
3. **缺少「资料 → 地图 → 包」的演进闭环**：资料导入分散在抽屉角落；没有资料快照与增量更新机制，业务接口升级后极易覆盖人工配置；缺少“大图局部交付”能力。
4. **企业知识资产定位不清**：公司级公共规则/SOP 与单个能力包的专属规则混在一起，既难以跨项目复用，也无法承接公司级租户账号的共享协作诉求。

### 1.2 核心设计北极星（6 条不可动摇原则）
1. **公司租户为根（Tenant-Scoped）**：账号归属公司租户（`tenant_id`），公司级全局知识库、项目空间、Hub 凭证按公司物理隔离，支持 FDE 多公司 Profile 无串库切换。
2. **双一级入口（Dual Pillars）**：整个客户端只有两个一级模块——**`项目管理`** 与 **`公司知识库`**，分别承接“能力生产”与“知识治理”。
3. **地图即唯一主舞台（Canvas-First）**：点进任意项目，默认即 **100% 全屏无边框超大地图画布**；不设顶部多页签，不常驻左右栏，所有工具通过左上角 **`☰` 侧边菜单** 与角落悬浮胶囊按需唤起。
4. **事实与意图分离（Deterministic Facts + AI Synthesis）**：接口路径、参数、读写属性由程序确定性提取（零幻觉）；AI 仅做业务语义归并、连线建议与规则草稿，所有产出必须带来源证据且经人工复核。
5. **逐个点亮、按子集交付（Progressive Lighting）**：一张地图可承载大型企业平台 **数万级节点功能与十万级接口/资料事实**，FDE 只需逐个“点亮”高价值能力，打包时自动裁剪出已点亮子集的最小依赖包，支持小步快跑持续发版。
6. **永不静默覆盖人工心血（3-Way Diff & Field Lock）**：凡人工编辑过的字段自动加锁；资料源或全局知识更新时一律走三方增量 Diff 提案，冲突由人工裁决。

---

## 2. 租户体系与全局信息架构（IA）

### 2.1 公司租户归属与角色边界
对齐仓库现有 [identity-and-accounts.md](./identity-and-accounts.md) 账号规范，全平台共用 Enterprise Hub 单一账号中心：

| 归属层级 | 作用域 | 数据存放与同步方式 | 权限边界 |
| :--- | :--- | :--- | :--- |
| **公司租户（`tenant_id`）** | 当前登录的企业 | 绑定 1 个 Enterprise Hub + 开发者 Token（`fdetok_*`） | 多公司切换时本地缓存、工作区索引、Token 物理隔离 |
| **公司知识库（Global KB）** | 全公司共享 | Hub 为权威真源 + Studio 本地离线快照 | `fde_developer` 可读/引用/提交变更草稿；`tenant_admin` / `operator` 审发与线上热更 |
| **项目（Project / Pack）** | 单业务系统/能力包 | 本地工作区 Git 仓 + `.fde/` 元数据，发布时提交 Hub | `fde_developer` 自由制作、本地仿真、提交审核；生产发布权归 Hub 管理员 |

### 2.2 全局信息架构总览

```mermaid
flowchart TD
  Login["登录 / 公司租户切换\n(tenant_id · fdetok_*)"] --> Home["FDE Studio 主框架"]
  Home --> P1["一级入口 1：项目管理\n(卡片网格 · 新增/打开/导入地图包)"]
  Home --> P2["一级入口 2：公司知识库\n(租户全局规则 · 权限 · 红线策略 · 影响分析)"]

  P1 --> Canvas["项目主舞台：100% 全屏超大能力地图\n(空地图引导态 / L0域图 / L1能力图)"]
  Canvas --> Menu["左上角 ☰ 悬浮侧边菜单"]
  Canvas --> NodeDrawer["单击节点：右侧轻量抽屉\n(属性 / 缺失项 / 就地单点试跑)"]
  Canvas --> L2["双击节点：L2 能力精编\n(Pipeline / CEL / A2UI / 权限)"]
  Canvas --> TopRight["右上角悬浮胶囊\n(AI助手 / 全局试跑 / 打包发布)"]

  Menu --> M1["📂 资料源管理"]
  Menu --> M2["📄 Pack 级知识库"]
  Menu --> M3["⚡ 变更提案 Diff"]
  Menu --> M4["🕘 版本历史"]
  Menu --> M5["⚙ 环境与本地覆盖"]

  P2 -. "勾选引用 global_kb_refs\n升版触发变更提醒" .-> M1
  M2 -. "一键提升 Promote" .-> P2
```

---

## 3. 入口一：项目管理（卡片网格视图）

### 3.1 页面布局与视觉结构
点击一级入口 **`项目管理`** 后，展示当前公司租户下的全部项目卡片列表：

```text
┌────────────────────────────────────────────────────────────────────────────┐
│ [XX公司 ▾]   [ 📁 项目管理 ]   [ 📚 公司知识库 ]             [🔍 ⌘K]  [⚙ 设置] │
├────────────────────────────────────────────────────────────────────────────┤
│  项目管理 (4)       [ 筛选: 全部 ▾ ]  [ 🔍 搜索项目名/命名空间 ]  [导入地图包]  │
│                                                                            │
│  ┌──────────────────────┐  ┌──────────────────────┐  ┌──────────────────┐  │
│  │                      │  │ 商城系统       v1.2.0 │  │ WMS 仓储    草稿  │  │
│  │         ＋           │  │ mall · 4 个资料源     │  │ wms · 1 个资料源  │  │
│  │      新增项目         │  │                      │  │                  │  │
│  │  新建空白 / 标杆模板   │  │ 地图点亮  8 / 24     │  │ 地图点亮  0 / 15 │  │
│  │                      │  │ [█████░░░░░░░] 33%   │  │ [░░░░░░░░░░░░] 0%│  │
│  │                      │  │                      │  │                  │  │
│  │                      │  │ 🟡 2 项待同步    ···  │  │ 2 小时前编辑  ··· │  │
│  └──────────────────────┘  └──────────────────────┘  └──────────────────┘  │
└────────────────────────────────────────────────────────────────────────────┘
```

### 3.2 核心交互规范
1. **新增项目（首张虚线卡片）**
   - 点击弹出创建弹窗，提供两种创建方式：
     - **从空白创建（默认）**：填写「项目名称」、自动推导「命名空间 `namespace`」（如 `mall`，符合 `^[a-z][a-z0-9_-]*$`）、选择「本地存储目录」、可选项目描述。
     - **从标杆模板创建**：复用现有标杆模板（售后退款 / 门店补货 / 商城上架），用于快速演示或同类业务起步。
   - **创建后落点**：自动初始化本地 Git 仓、`.fde/` 目录与空 `BusinessPack` 骨架，**直接进入该项目的全屏空地图画布**，画布中央引导添加第一批资料。
2. **项目卡片信息与操作**
   - **主信息**：项目名、`namespace`、发布态徽章（`v1.2.0` 紫色 / `草稿` 灰色）。
   - **进度条**：`已点亮能力数 / 地图总能力数`（直观体现业务覆盖度）。
   - **健康/同步角标**：若关联的资料源或公司全局知识库有更新，左下角提示 `🟡 N 项变更待合并`。
   - **点击卡片**：直接进入该项目上次停留在的地图视口（恢复资料、草稿、缩放位置与版本历史）。
   - **卡片更多菜单（`···`）**：`查看版本历史`、`导出当前地图包`、`在访达/资源管理器打开`、`重命名`、`从列表移除（不删磁盘文件）`。
3. **二次打开与导入历史地图包**
   - 支持打开本机已有的 Git 项目目录（自动识别 `pack.yaml` + `.fde/`，无 `.fde/` 的旧 Pack 自动平滑补建元数据）。
   - 支持点击右上角 **`导入地图包`** 打开 `.fdepack` 归档文件：提供 **「只读预览地图」** 与 **「基于此版本创建新项目（Fork）」** 两种模式，覆盖排障、评审、交接与紧急回滚。

---

## 4. 核心工作台：100% 全屏超大能力地图编辑器

> 点进任意项目后，**不再显示顶部 4 模块页签，也不常驻左右栏**。视口 100% 留给可拖拽、可缩放的能力地图画布。

### 4.1 视口布局（全屏无边框 + 四角悬浮胶囊）

```text
┌────────────────────────────────────────────────────────────────────────────┐
│ [☰ 商城系统 · 6/24]  全景地图 / 订单域                  [✨AI] [▶ 试跑] [打包发布] │
│                                                                            │
│                                                                            │
│        ┌───────────────┐         ┌───────────────┐         ┌───────────┐   │
│        │ ● 查订单详情   │ ──────▶ │ ◐ 发起退款     │ ──────▶ │ ○ 导出报表 │   │
│        │   已点亮 v1.0  │         │   缺回读接口   │         │   未纳入   │   │
│        │  [2 接口·1 规则]│         │  [4 接口·2 规则]│         │  [1 接口]  │   │
│        └───────────────┘         └───────────────┘         └───────────┘   │
│                                                                            │
│     ┌ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┐    │
│       空项目态：画布居中仅展示极简引导卡                                     │
│       「开始构建你的业务能力地图」                                           │
│       [ 📂 添加资料并生成地图 ]    [ ＋ 手动创建第一个节点 ]                   │
│     └ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ─ ┘    │
│                                                                            │
│  [+ 节点] [未归类资料 22 ▴]  [筛选: 全部|已亮|待完善]       [L0/L1] [- 100% +] │
└────────────────────────────────────────────────────────────────────────────┘
```

#### 四角悬浮控件职责表
| 位置 | 控件 | 交互行为 |
| :--- | :--- | :--- |
| **左上角** | `[☰ 项目名 · 6/24]` + 面包屑 | 点击 `☰` 滑出悬浮侧边菜单；面包屑支持 `全景地图 (L0) / 某业务域 (L1)` 快速返回 |
| **右上角** | `[✨ AI]` `[▶ 试跑]` `[打包发布]` | 均为按需弹出的抽屉/弹窗；有未处理变更时在左上角 `☰` 上打红点/数字角标 |
| **左下角** | `[+ 节点]` `[未归类资料 N ▴]` `[状态筛选]` | 点「未归类资料」向上展开紧凑抽屉，可直接把接口/工具拖到画布生成或挂载到节点 |
| **右下角** | `[L0 / L1 切换]` `[适应画布]` `[- 100% +]` | 缩放控制与大地图小地图（Minimap）开关；支持 `⌘K` 全局搜索定位任意节点或接口 |

### 4.2 左上角 `☰` 侧边抽屉菜单
点击左上角 `☰` 滑出（宽约 280px，悬浮覆盖不挤压地图，点画布空白处或 `Esc` 自动收起）：

```text
┌─────────────────────────────┐
│ ← 返回项目管理               │
│ 📚 切换到公司知识库          │
├─────────────────────────────┤
│ 📂 资料源管理           (4) │  → 滑出资料源抽屉：增删改/扫描资料 → 生成或增量更新地图
│ 📄 Pack 级知识库        (5) │  → 滑出本包规则文档管理器（支持一键提升至公司知识库）
│ ⚡ 变更提案           🟡 2  │  → 滑出 3-Way Diff 审核面板（新增/变更/移除/冲突裁决）
│ 🕘 版本历史          v1.2.0 │  → 滑出版本时间轴（草稿快照 + 正式版本 · 对比/回滚/Fork）
│ ⚙ 环境与本地覆盖            │  → 配置本地测试覆盖 .fde-local.json、连接器目录同步
└─────────────────────────────┘
```

### 4.3 解决数万级节点不爆炸：四级语义分层 + 连续缩放 LOD（类地图引擎）
大型企业平台往往包含**数万级功能节点与十万级接口/资料事实**，绝不能扁平铺满画布。地图同时采用 **“4 级层级树（Hierarchy）” + “高德/Google 地图式连续缩放 LOD”**：

| 层级 | 视角名称 | 缩放区间（Zoom） | 展示对象与密度 | 用户做什么 |
| :--- | :--- | :--- | :--- | :--- |
| **L0** | **全局业务域图（Domain Map）** | `< 25%`（宏观热力态） | 5~20 个一级业务域大区块 + **点亮热力密度** + 跨域聚合流向线（不画单节点文本） | 俯瞰整个平台覆盖率、定位重点业务板块、一键进入 |
| **L1** | **子域 / 模块图（Module Map）** | `25% ~ 55%`（中观色块态） | 域内若干子模块簇 + 聚合进度条 + 主干流转边（数万节点折叠为几十个模块） | 管理模块归属、按模块筛选、局部重扫与布局 |
| **L2** | **业务能力图（Capability Map）** | `55% ~ 100%+`（微观卡片态） | **仅渲染当前视口可见的**业务能力节点卡片（状态灯、接口/规则数、缺失告警）与精确连线（`handoff_edges`） | 连线编排、状态筛选、拖拽归类、单击轻量编辑、逐个点亮 |
| **L3** | **节点精编视图（Node Studio）** | 双击进入全屏浮层 | 单个能力的内部实现（左上角 `← 返回地图` 回到原坐标） | 3 段精修（复用现有 `CapabilityNodeEditor`）：① 权限/实体/规则溯源 ② 6 算子 Pipeline 与单写/回读 ③ A2UI 托管页与 CEL 护栏双视图 |

> **关键映射原则（多对一归并，非 1:1）**：数十万原始事实（全语言代码接口 + OpenAPI + MCP Tools + 文档切片 + 图片视觉事实） → 逐级聚合为数千/数万能力节点（归属子域与业务域） + 未匹配项进入按需分页的「未归类资料池」。1 个底层接口可被多个能力复用，在 `connectors.*.endpoints` 中只存一份。

### 4.4 「逐个点亮」四态状态机与判定规则

```mermaid
stateDiagram-v2
  [*] --> dark: 资料扫入但暂不开放 / 手动排除
  [*] --> warm: AI 归并起草 / 手动新建节点
  dark --> warm: 纳入地图规划
  warm --> dark: 标记暂不开放
  warm --> lit: 契约体检全绿 + 人工点击「已复核」
  lit --> warm: 节点被编辑 / 上游资料或知识变更
  lit --> released: 随正式版本打包并提交发布
  released --> warm: 新一轮迭代修改该节点
  released --> lit: 变更完成重新通过复核
```

#### 点亮（`warm → lit`）精确硬门槛
一个能力节点只有**同时满足**以下全部条件，系统才允许点亮（缺哪项在节点角标与右侧抽屉直接列出并支持一键跳转修复）：
1. **基础标识合法**：`id` 符合 `<namespace>.*` 规范，名称与描述非空，已归属业务域。
2. **权限声明完整**：已声明 `required_permissions`（含连接器与权限 Key），知识文档无空权限（Fail-Closed）。
3. **管道与接口契约通过**：所有引用的 `connector_id.endpoint_id` 或跨包 `pack_ref::export_id` 均已声明；`query_pipeline.timeout` 必填；严禁写接口出现在 `for_each` 或 `retry > 0` 内。
4. **写操作安全底线**：若为写能力（存在 `save_endpoint`），必须满足严格单写端点规则；**强制绑定 `readback_endpoint`（回读接口）**；若接口不支持幂等且涉及高敏写操作，需勾选已知晓风险确认项；已绑定托管确认页 `surface_id`。
5. **人工复核签字**：节点 `review_status === "reviewed"`（只要节点由 AI 起草或受上游资料变更影响，状态强制退回 `unreviewed`，必须人工确认后才能点亮）。

### 4.5 单击 vs 双击的渐进披露
- **画布空白处**：拖拽平移、滚轮缩放、框选多个节点批量改域或批量切换「未纳入」。
- **单击能力节点**：右侧滑出 **轻量检查器抽屉（380px，悬浮）**，包含 4 个紧凑分区：
  1. **状态与点亮清单**：当前灯态 + 缺失项打勾列表（绿色已满足 / 红色待补，点击直接跳到对应项）+ **`标记已复核 / 点亮`** 按钮。
  2. **基本信息**：名称、域、描述、产出/消费实体（`entities`）。
  3. **挂载的事实与溯源**：已绑定的接口/MCP 工具、关联的公司知识/Pack 知识文档（带 🔒 图标显示哪些字段已人工锁定）。
  4. **快捷动作**：**`▶ 就地试跑此节点`**（无需离开地图即可用测试参数跑通并看返回与托管页预览）｜ **`进入 L2 精编 ↗`**。
- **单击连线（`handoff_edges`）**：右侧抽屉编辑触发条件 `when_expr`、参数映射 `param_mapping`、推荐意图提示 `intent_hints`。
- **双击能力节点**：进入全屏 L2 精编视图，改完点左上角 **`← 返回地图`** 无缝回到原画布坐标。

---

## 5. 核心引擎：资料接入 → 地图初始化 → 增量更新（3-Way Diff）

### 5.1 全模态可插拔资料源管道（Pluggable Multimodal Ingestion）
在 `☰ → 资料源管理` 抽屉中，所有外部输入统一通过 Rust 后台异步抽取管道接入，实现 **全语言代码仓库 + 多格式文档 + 图片视觉 + 契约/MCP + 双层知识库** 全覆盖，并向后续扩展开放统一 `SourceExtractor` 插件协议：

| 资料源大类 | 支持格式 / 接入方式 | 抽取实现机制 | 产出的标准 `SourceFact` |
| :--- | :--- | :--- | :--- |
| **1. 全语言代码仓库** | 本地 Git 仓 / 目录（**Java / Go / TypeScript / JS / Python / PHP / C# / Protobuf / GraphQL** 等） | ① `.gitignore` 感知遍历 + `mtime/SHA-256` 增量跳过未改文件<br>② **Tree-sitter 多语言 AST 规则插件**确定性抽取路由、Controller/Handler、RPC 定义、DTO Schema<br>③ 仅对变更或无静态声明的业务文件切片交由 AI 提炼规则（附 `file:startLine-endLine` 锚点） | `endpoint`、`rpc_method`、`entity_schema`、`code_rule_hint` |
| **2. 接口契约与 MCP** | OpenAPI 3 / Swagger 2 / Postman / YApi JSON；研发态 MCP Server（`tools/list`、`resources/list`）；Hub 连接器目录同步 | 确定性解析器（复用并扩展 [openapiImporter.ts](../studio/src/utils/openapiImporter.ts) + Rust 侧大文件流式解析），零 AI 改写契约 | `endpoint`、`mcp_tool`、`mcp_resource` |
| **3. 多格式业务文档** | **Markdown / PDF / Word (`.docx`) / Excel (`.xlsx`) / CSV / TXT** | Rust 侧格式解析器按标题层级、页码、表格结构切片并计算段落指纹；原始大文件落盘内容寻址区 `.fde/blobs/<sha256>` | `rule_chunk`、`table_dict`、`glossary_term` |
| **4. 图片与视觉资料** | **架构图 / 业务流程图 / 原型稿 / 页面与表单截图 / 白板照片**（PNG / JPG / WebP / SVG） | ① 原图落盘 `.fde/blobs/<sha256>` 并生成轻量缩略图<br>② 经多模态视觉模型（本地 VLM 或脱敏后企业网关）结构化抽取界面字段、流程节点与实体关系，保留原图溯源引用 | `visual_flow`、`ui_form_hint`、`diagram_entity` |
| **5. 双层知识库** | **Pack 级知识库**（`knowledge/*.md`）+ **公司全局知识库引用**（一级入口 2 勾选绑定） | 按锚点切片 + 绑定 `base_revision` 与 `override_policy`（`locked` / `overridable`） | `rule_chunk`、`global_kb_ref` |

> **工程保障（后台异步 + 安全脱敏）**：
> - 所有扫描、解析、视觉识别均运行在 **Rust 后台异步任务队列**（多线程并发 + 实时进度条 + 支持暂停/取消/断点续传），**绝不阻塞前端地图渲染**。
> - HTTP 路径在抽取阶段即剥离绝对域名仅保留相对路径（防 SSRF）；任何发往云端文本/视觉模型的切片必须先经本地密钥与内网 IP 脱敏（含图片上传前的水印/敏感区提示与企业策略门控 `EffectiveStudioPolicy`）。

### 5.2 万级规模下的地图初始化流水线（分桶并发，禁止整图喂 AI）

```mermaid
flowchart LR
  S1["阶段 1：后台全模态增量抽取\n代码/契约/文档/图片\n写入 SQLite source_facts"] --> S2["阶段 2：确定性预分桶\n按仓库目录/URL前缀/Tag/文档结构\n切分为 20~50 条/桶"]
  S2 --> S3["阶段 3：并发 AI 语义归并\n逐桶聚类 L0域/L1模块/L2能力\n仅允许引用已有 fact_id"]
  S3 --> S4["阶段 4：分治局部布局 & 落库\nRust 后台计算各域坐标\n写入 SQLite + R-Tree 空间索引"]
  S4 --> S5["阶段 5：视口按需流式渲染\n前端秒开 L0 全局热力图\n缩放平移按视口加载"]
```

- **硬约束（杜绝 AI 幻觉）**：AI 只能引用阶段 1 抽取出来的 `fact_id`（已有接口/工具/代码行/文档锚点/图片锚点），落库前做外键强校验——任何 AI 凭空捏造的 URL 或端点直接拦截丢弃。
- **离线/无 AI 降级可用**：即使无 AI 模型，阶段 1 + 阶段 2 确定性管道依然 100% 工作，自动按仓库目录/服务名/OpenAPI `tags` 生成 L0→L1→L2 完整骨架并写入空间索引，地图立即可浏览与人工编排。

### 5.3 后续新导入 / 升级资料的增量更新引擎（3-Way Diff + 局部召回）
资料更新（如业务仓库拉取新提交、上传新版 OpenAPI/PDF/原型截图、重扫 MCP、或公司全局知识库升版）**绝不全量重扫，更绝不重写整张地图**，而是触发确定性三方比对：

1. **增量探测（秒级）**：代码仓走 `git diff` / 文件哈希比对，文档与图片走 `SHA-256` 比对，未变化文件直接跳过。
2. **两步计算 Diff**：
   - **Step A（确定性计算，SQLite 索引毫秒级）**：按 `source_id + stable_key` 对比 `Base`（SQLite 已有快照）与 `Incoming`，精准分类出 `ADDED`、`MODIFIED`、`REMOVED`。
   - **Step B（局部子图召回 + AI 提案）**：面对数万节点，先通过 SQLite **FTS5 全文索引**与目录/域名关联，为每条新增/变更事实召回 **Top-K 相关域与能力节点**，只把「增量切片 + 局部候选目录」喂给 AI 生成 **变更提案（`ChangeProposal`）** 存入 SQLite 分页表。
3. **四类变更的精准处理策略**：

| 变更类型 | 系统默认动作 | 人工修改是否受保护 | 用户在 `⚡ 变更提案` 抽屉（支持按域/类型筛选）的操作 |
| :--- | :--- | :--- | :--- |
| **新增事实（`ADDED`）** | 建议归入已有能力（如补前置读）或建新能力，**或先放入未归类池** | ✅ 完全不碰无关节点 | 逐条或按模块批量勾选「接受合入」/「放未归类池」/「忽略」 |
| **源头契约变更（`MODIFIED`）** | 若目标字段未锁定 → 生成更新建议；影响节点自动标回 `unreviewed` | ✅ 提醒人工复核 | 预览字段前后 Diff，点「采用」后重新复核点亮 |
| **源头移除（`REMOVED`）** | **绝不自动删除能力节点！** 仅在对应节点标红提示「引用源已消失」 | ✅ 防止误删配置 | 人工选择「替换为新接口」/「解绑」/「下线此节点」 |
| **双向冲突（`CONFLICT`）** | 源头改了某字段，且该字段在 `locked_fields`（用户手改过） | ⚠️ 强制人工裁决 | 并排展示「当前人工值 (🔒)」vs「新资料建议值」，单选保留哪一方 |

---

## 6. 试跑验证、按子集裁剪打包与双层版本管理

### 6.1 试跑体验（不割裂地图上下文）
- **单点就地试跑**：单击任意节点 → 右侧抽屉点 **`▶ 就地试跑`**，直接填入测试入参，调用本地 `fde-cli` / 仿真器执行该节点的 `query_pipeline`、CEL 护栏与托管页预览。
- **全局对话试跑**：点击画布右上角 **`▶ 试跑`** 悬浮按钮，右侧滑出可拖宽的仿真抽屉：
  - 支持输入典型业务对话（如“帮我给订单 10086 退 50 元”），验证 AI 选节点、权限裁剪、前置查询、两阶段写暂存与 **FDE View 托管页真实交互**。
  - **画布联动 X 光**：对话执行经过哪几个能力节点、触发哪条 `handoff_edge`，背后大地图上实时高亮走过的路径，调试一目了然。
- **本地环境覆盖（`.fde-local.json`）**：在 `☰ → 环境与本地覆盖` 中配置测试环境 URL、模拟权限与门店 `data_scope`，物理隔离生产域名（`prod_domain_blocklist`），且**绝不写入发布包**。

### 6.2 按「已点亮子集」精准裁剪打包
点击画布右上角 **`打包发布`** 弹出发布面板，执行**最小依赖闭包裁剪算法**：

```mermaid
flowchart LR
  All["全量地图草稿\n(24 能力 · 110 事实)"] --> Select["默认勾选全部 lit(已点亮) 能力\n(如 2 个：查订单 + 发起退款)"]
  Select --> Closure["计算最小依赖闭包\n• 引用的 connectors.endpoints\n• 引用的 surfaces / asset_policies\n• 引用的 Pack 知识文档\n• 引用的 global_kb_refs\n• 关联的 pack_refs / exports"]
  Closure --> Gate["执行 5 项硬门禁体检"]
  Gate --> Output["产出标准纯净 BusinessPack\n(仅含选中子集，零未就绪泄漏)"]
```

- **默认范围**：自动勾选所有 `lit`（及已发布的 `released`）节点；用户也可在本次发布中临时取消勾选某些已点亮节点，实现按批灰度交付。
- **依赖保护**：若选中能力 A 的 `handoff_edge` 指向未点亮的能力 B，打包裁剪时自动剥离该未就绪边并在面板给出温和提示，保证产出包内部引用 100% 闭合有效。

### 6.3 发布前 5 项硬门禁（任一失败阻断发布）
1. **静态契约校验**（`fde-cli validate`）：结构、命名空间、算子上限、单写规则、强制回读、无环检测全绿。
2. **零密钥安全扫描**（`fde-cli secret-scan`）：包内无 API Key、Token、私钥、生产内网 IP。
3. **权限与知识合规**：所有能力与 Pack 知识文档均声明非空 `required_permissions`；无违反公司全局 `locked` 合规红线的冲突。
4. **人工复核清零**：本次选中的所有能力均已人工确认（零 `unreviewed` AI 草稿）。
5. **扩展组件构建**（如有 `CustomWidget`）：通过预编译、gzip 体积 ≤ 300KB 且 SRI 哈希校验通过。

### 6.4 双层版本管理与历史回溯
彻底区分「制作期草稿修订」与「正式交付版本」：

| 版本层 | 标识格式 | 生成时机 | 记录内容 | 支持操作 |
| :--- | :--- | :--- | :--- | :--- |
| **草稿修订层（Draft）** | `0.0.0-draft` + Git Commit / 快照 | 每次重要保存、合入 Diff、手动存快照 | 完整工作区文件 + `.fde/` 地图与资料状态 | 撤销、任意时间点 Diff、回退草稿 |
| **正式发布层（Release）** | SemVer（如 `v1.0.0`、`v1.1.0`） | 通过 5 项门禁并点击「导出包 / 提交 Hub」 | 裁剪后的 `BusinessPack` 校验和 + 发布包含的能力清单 + 当时 `sources_digest` + `global_kb_refs` 版本 + 提交回执 ID | 只读预览该版本地图、与当前草稿对比、一键导出、**基于此版本新建草稿/回滚** |

---

## 7. 入口二：公司知识库 + Pack 级知识库双层架构

### 7.1 为什么采用双层设计
因为 FDE Studio 登录账号是**公司租户级（`tenant_id`）**：
- **公司全局知识库（一级入口 2）**：沉淀全公司共享的规则、术语、合规红线、门店/组织口径，**独立版本化、跨项目复用、按引用绑定**。
- **Pack 级知识库（项目内 `☰ → Pack 知识库`）**：沉淀仅属于某一业务系统的特殊规则（`knowledge/*.md`），**随项目工作区演进并随包交付**。

### 7.2 一级入口「公司知识库」界面设计

```text
┌────────────────────────────────────────────────────────────────────────────┐
│ [XX公司 ▾]   [ 📁 项目管理 ]   [ 📚 公司知识库 ]         [↻ 同步Hub] [+ 新建文档]│
├───────────────────┬───────────────────────────────────────┬────────────────┤
│ 知识空间目录       │ 退款合规红线（2026版）    rev.5 已生效  │ 文档元数据      │
│                   │ ───────────────────────────────────── │ 权限隔离:      │
│ ▾ 合规红线 (🔒)    │ ## §1 单笔退款上限                     │ mall::refund   │
│   • 退款合规红线   │ 单笔超过 ¥500 必须走店长二次审批...    │ 数据范围:      │
│   • 隐私脱敏规范   │                                       │ store_ids      │
│ ▾ 业务术语词典     │ ## §2 不可退场景                       │ 覆盖策略:      │
│   • 订单状态定义   │ 虚拟卡券核销后禁止发起系统退款...      │ [🔒 强制红线]  │
│ ▾ 通用 SOP        │                                       │ ────────────── │
│   • 异常超时处置   │                                       │ 影响范围 (引用) │
│                   │                                       │ • 商城系统     │
│ [按权限/标签筛选]  │  [编辑草稿] [提交审核发布] [版本历史]   │   └ 发起退款   │
│                   │                                       │ • 门店工作台   │
│                   │                                       │   └ 售后受理   │
└───────────────────┴───────────────────────────────────────┴────────────────┘
```

### 7.3 权限、覆盖策略与双向联动
1. **统一 Fail-Closed 权限隔离**：无论是全局知识还是 Pack 知识，均强制声明 `required_permissions`（及可选 `data_scopes`）；运行态 `knowledge.search_rules` 与 `fde-kb://{doc_id}` 先按调用人实时权限过滤再检索。
2. **覆盖策略（解决两层规则冲突）**：
   - **`locked`（强制红线）**：公司级合规红线，任何 Pack 级规则不可覆盖；运行态最高优先级，且在 Studio 体检门禁中若检测到 Pack 规则与之矛盾会标红阻断。
   - **`overridable`（默认指引）**：允许具体业务系统的 Pack 级细则按业务特例补充或覆写。
3. **双向溯源与联动**：
   - 护栏 `source_doc_ref` 统一采用命名协议：`global://<doc_id>#<anchor>` 与 `pack://<doc_id>#<anchor>`。
   - **全局升版 → 项目提醒**：公司知识库某篇文档发布 `rev.5 → rev.6` 后，同步时所有引用该文档的项目卡片与地图 `☰` 自动出现变更提案，精准定位受影响的 Guardrail 与能力节点。
   - **Pack 知识一键提升（Promote）**：在项目内编写的 Pack 知识若具有通用价值，支持一键「提升至公司知识库」——自动创建全局文档草稿并将当前项目改为 `global_kb_refs` 引用。
4. **与 FDE Hub（`admin-console`）的分工**：
   - Hub 持久化存储公司知识库权威版本（`rule_documents` + `rule_document_revisions`），并保留管理员审批与线上紧急热更能力。
   - Studio「公司知识库」直连本公司 Hub 拉取最新快照（离线可读），`fde_developer` 起草/修改后提交 Hub 审核发布；若线上已热更导致版本领先，冲突对比默认保留线上热更版并支持一键拉回同步。

---

## 8. 万级节点架构设计：渲染引擎、存储引擎与数据模型

> **核心挑战**：面向大型企业平台时，单项目地图可能承载 **10,000 ~ 50,000+ 节点功能** 与 **100,000 ~ 200,000+ 接口/资料事实**。常规的“React DOM/SVG 画布 + 单文件大 JSON 全量加载”在 2,000 节点时即会彻底卡死或 OOM。必须从底层按 **专业图形引擎 + 嵌入式空间数据库 + 双轨存储** 设计。

### 8.1 渲染引擎选型：WebGL2 分层渲染 + React 微浮层（放弃 DOM/SVG 全量节点）

| 选型对比 | React Flow（HTML DOM + SVG） | **推荐定案：PixiJS v8（WebGL2 / WebGPU）+ React Micro-Overlay** |
| :--- | :--- | :--- |
| **1,000 节点内** | 流畅 | 流畅 |
| **10,000 ~ 50,000 节点** | ❌ DOM 重排、React Reconcile 与内存暴涨，帧率骤降至 < 5 FPS | ✅ GPU 批处理绘制（Instanced Batching）+ BitmapText/MSDF 清晰文字，稳定 **60 FPS** |
| **视口剔除与 LOD** | 仅浅层虚拟化，节点数据仍全驻 JS 堆 | ✅ 与 Rust SQLite R-Tree 联动，**只向前端推送并绘制当前屏幕可见矩形内的几百个对象** |
| **复杂表单/菜单交互** | 原生 DOM 方便 | ✅ **混合架构**：99% 画布由 WebGL 渲染；**仅对当前选中/悬停的 1~3 个节点叠加轻量 React DOM 浮层**（快捷按钮、端口拖拽、工具条），兼顾极限性能与精致交互 |

#### 渲染管线 4 大关键机制
1. **视口剔除 + 瓦片 LRU 缓存（Zero Full-Load）**：
   - 打开 5 万节点项目时，**绝不把全量节点拉入前端内存**；首屏仅拉取 L0 域汇总（< 50KB，**< 100ms 秒开**）。
   - 平移/缩放时，前端把视口边界 `[minX, minY, maxX, maxY]` + 1 屏预取区发给 Rust R-Tree 查询；前端用 LRU Tile Cache 回收离屏区域，WebView 内存严格控制在 **< 200MB**。
2. **语义 LOD 自动降维**：
   - `Zoom < 25%`：只画域/子域聚合区块 + 点亮热力着色 + 跨域粗线条（不查底层单节点表）。
   - `25% ~ 55%`：画能力简版色块 + 状态色点 + 简化边。
   - `Zoom ≥ 55%`：画完整能力卡片 + 文字 + 徽章 + 精准端口连线。
3. **边渲染优化**：宏观缩放只渲染预计算的**域间/模块间聚合边**（`domain_edge_aggregates`）；微观态仅渲染至少一端在视口内的边，悬停某节点时高亮其上下游关联路径。
4. **分治增量自动布局（Rust 后台线程）**：
   - **永不对 5 万节点跑全局 Force/Dagre 布局！**
   - 布局按层级树分治：先排 L0 域盒，再在各自域盒内独立并行计算子模块（L1）与能力节点（L2）的层级坐标（Sugiyama / Grid-Pack）；新增/移动单个节点只重算局部子域边界，主线程零阻塞。

---

### 8.2 存储引擎选型：Rust SQLite（WAL + R-Tree + FTS5）+ Blobs + Git 双轨持久化

彻底抛弃“单个巨型 JSON 存全量资料和节点”的做法，改为 **「本地热索引数据库（速度） + Git 友好文本源（协作） + 内容寻址大文件（媒体）」** 三位一体存储：

```mermaid
flowchart TB
  UI["React + PixiJS v8 画布\n(仅持有当前视口 LRU 缓存)"]
  IPC["Tauri IPC 轻量分页 / 视口查询"]
  Rust["Tauri Rust 核心引擎"]
  DB["本地热库 .fde/index.sqlite\n(WAL 模式 · R-Tree 空间索引 · FTS5 全文检索)\n不进 Git，可随时重建"]
  Blobs["内容寻址大文件 .fde/blobs/<sha256>\n图片 / PDF / Word / Excel 原件"]
  Git["Git 协作资产层（干净小文件）\n• pack.yaml & capabilities/<id>.yaml (已点亮)\n• knowledge/*.md & surfaces/*.yaml\n• .fde/workspace.json & .fde/overrides/<domain>.jsonl\n• .fde/releases.json"]

  UI <--> IPC <--> Rust
  Rust <--> DB
  Rust <--> Blobs
  Rust <--> Git
```

#### 工作区磁盘目录结构（完全兼容现有 `BusinessPack`）
```text
<project-dir>/
├── pack.yaml                     # 标准 Pack 清单（草稿期 version: 0.0.0-draft）
├── pack-deps.lock.yaml           # 跨包只读节点契约与无环锁文件
├── connectors/                   # 已引用连接器契约快照（无密钥）
├── capabilities/                 # 【进 Git】已精编/已点亮的能力定义（1 能力 1 YAML，Diff 极简）
├── knowledge/                    # 【进 Git】Pack 级知识库文档（*.md + YAML Frontmatter）
├── surfaces/                     # 【进 Git】A2UI 托管页模板与自定义组件声明
├── .fde-local.json               # 【.gitignore】本地仿真覆盖，绝不提交
└── .fde/
    ├── workspace.json            # 【进 Git】项目元信息、tenant_id、资料源注册清单
    ├── overrides/                # 【进 Git】按域分片的人工覆盖层 (<domain>.jsonl)：人工锁定字段/排除项/自定义坐标
    ├── releases.json             # 【进 Git】正式发布版本索引（SemVer、能力子集、sources_digest、Hub 回执）
    ├── index.sqlite              # 【.gitignore】本地高性能热数据库（WAL + R-Tree + FTS5，承载 5 万节点 + 20 万事实）
    └── blobs/                    # 【可选 LFS / 本地缓存】内容寻址大文件（图片、PDF、Office 原件 + 缩略图）
```

> **为什么这样设计 Git 不会炸？**  
> 扫描出来的 5 万个“灰/黄态机器生成节点”与 20 万条接口事实全部落在本地高速 SQLite（`.fde/index.sqlite`）；**只有人工修改的覆盖记录（`.fde/overrides/`）和真正点亮/精编的能力（`capabilities/*.yaml`）才会进入 Git**。换一台电脑拉取仓库后，按 `.fde/workspace.json` 里的资料源配置执行后台增量扫描即可秒级重建本地热库，并自动叠加所有人工修改与点亮状态！

---

### 8.3 SQLite 核心表结构与索引契约（Rust 侧）

```sql
-- 1. 资料源注册表
CREATE TABLE sources (
  source_id      TEXT PRIMARY KEY,
  kind           TEXT NOT NULL,     -- openapi | mcp_dev | code_repo | doc_file | image | pack_kb | global_kb_ref
  name           TEXT NOT NULL,
  locator        TEXT NOT NULL,     -- 路径 / URL / doc_id / blob_sha256
  digest         TEXT NOT NULL,     -- SHA-256 增量检测指纹
  base_revision  INTEGER,           -- global_kb_ref 版本基线
  status         TEXT NOT NULL,     -- ready | indexing | error
  fact_count     INTEGER NOT NULL DEFAULT 0,
  last_synced_at TEXT NOT NULL
);

-- 2. 全模态原始事实表（轻松承载 200,000+ 接口/代码符号/文档切片/图片视觉事实）
CREATE TABLE source_facts (
  fact_id        TEXT PRIMARY KEY,  -- 稳定语义键，如 "code:mall:go:POST:/orders/{id}/refund"
  source_id      TEXT NOT NULL REFERENCES sources(source_id) ON DELETE CASCADE,
  fact_type      TEXT NOT NULL,     -- endpoint | rpc_method | mcp_tool | rule_chunk | visual_flow | ui_form_hint
  title          TEXT NOT NULL,
  anchor         TEXT,              -- file:line / page:3 / #section-2 / blob:<sha256>
  digest         TEXT NOT NULL,
  payload_json   TEXT NOT NULL,     -- 确定性抽取结果（零 AI 改写）
  mapped_count   INTEGER NOT NULL DEFAULT 0, -- 0 即属于「未归类资料池」
  ignored        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_facts_source ON source_facts(source_id);
CREATE INDEX idx_facts_unmapped ON source_facts(mapped_count, ignored);

-- 3. 层级化地图节点表（承载 50,000+ L0域 / L1子域 / L2能力节点）
CREATE TABLE map_nodes (
  rowid_num      INTEGER PRIMARY KEY AUTOINCREMENT, -- 供 R-Tree 绑定
  node_id        TEXT UNIQUE NOT NULL,
  parent_id      TEXT,              -- NULL=L0域, 指向域=L1模块, 指向模块=L2能力
  level          INTEGER NOT NULL,  -- 0=Domain, 1=Module, 2=Capability
  title          TEXT NOT NULL,
  domain_id      TEXT NOT NULL,
  light_state    TEXT NOT NULL,     -- dark | warm | lit | released
  origin         TEXT NOT NULL,     -- extracted | ai_draft | manual
  review_status  TEXT NOT NULL,     -- unreviewed | reviewed
  locked_fields  TEXT NOT NULL DEFAULT '[]', -- JSON 数组：人工改过自动加锁的字段
  missing_count  INTEGER NOT NULL DEFAULT 0, -- 距离「点亮」还缺几项
  fact_count     INTEGER NOT NULL DEFAULT 0,
  x REAL NOT NULL, y REAL NOT NULL, w REAL NOT NULL, h REAL NOT NULL,
  last_released_version TEXT,
  updated_at     TEXT NOT NULL
);
CREATE INDEX idx_nodes_parent_level ON map_nodes(parent_id, level);
CREATE INDEX idx_nodes_domain_state ON map_nodes(domain_id, light_state);

-- 4. 2D 空间索引（核心加速：5 万节点视口矩形查询 < 2ms）
CREATE VIRTUAL TABLE map_nodes_rtree USING rtree(
  id,              -- 对应 map_nodes.rowid_num
  min_x, max_x,
  min_y, max_y
);

-- 5. 地图有向边 & 跨域聚合边（避免宏观视图查十万条细边）
CREATE TABLE map_edges (
  edge_id        TEXT PRIMARY KEY,
  source_node_id TEXT NOT NULL,
  target_node_id TEXT NOT NULL,
  edge_kind      TEXT NOT NULL,     -- handoff | dependency | domain_agg
  level          INTEGER NOT NULL,
  weight         INTEGER NOT NULL DEFAULT 1,
  meta_json      TEXT
);
CREATE INDEX idx_edges_src ON map_edges(source_node_id, level);
CREATE INDEX idx_edges_dst ON map_edges(target_node_id, level);

-- 6. 节点 ↔ 事实 多对多溯源表
CREATE TABLE node_fact_links (
  node_id        TEXT NOT NULL,
  fact_id        TEXT NOT NULL,
  role           TEXT NOT NULL,     -- query | save | readback | rule | visual_ref
  PRIMARY KEY (node_id, fact_id, role)
);

-- 7. 全文检索虚拟表（核心加速：⌘K 搜 5 万节点 + 20 万接口 < 10ms）
CREATE VIRTUAL TABLE search_fts USING fts5(
  entity_type,     -- node | fact | global_kb | pack_kb
  entity_id,
  domain_id,
  title,
  body,
  tokenize = 'unicode61'
);

-- 8. 3-Way Diff 变更提案队列表（支持按域/类型分页拉取）
CREATE TABLE change_proposals (
  proposal_id    TEXT PRIMARY KEY,
  source_id      TEXT NOT NULL,
  domain_id      TEXT,
  kind           TEXT NOT NULL,     -- added | modified | removed | conflict
  target_type    TEXT NOT NULL,
  target_id      TEXT NOT NULL,
  field_path     TEXT,
  summary        TEXT NOT NULL,
  before_json    TEXT,
  proposed_json  TEXT,
  manual_locked  INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'pending', -- pending | accepted | rejected
  created_at     TEXT NOT NULL
);
CREATE INDEX idx_proposals_status_domain ON change_proposals(status, domain_id);
```

### 8.4 后端与 CLI 最小增量契约
现有底座（`hub/internal/pack`、`hub/cmd/fde-cli`、`studio/src-tauri`）高度复用，只需补齐 5 个精准增量点：
1. **`studio/src-tauri/src/`（新增核心引擎层）**：
   - 引入 `rusqlite`（开启 `WAL` + `rtree` + `fts5` 编译特性）承载本地热库与视口/搜索/分页 IPC；
   - 实现可插拔 `SourceExtractor` 管道（OpenAPI / Tree-sitter 多语言代码仓 / PDF-Docx-Xlsx 文档 / 图片 Blob + VLM 适配 / MCP）；
   - 实现按域分治的增量布局器与 `.fde/overrides/` Git 双轨同步器。
2. **`hub/internal/pack/types.go` & `loader.go`**：在 `BusinessPack` 新增可选字段 `GlobalKBRefs []GlobalKBRef`；`source_doc_ref` 兼容 `global://` 与 `pack://` 前缀；支持按 `included_capabilities` 裁剪并校验闭包。
3. **`hub/cmd/fde-cli/packager.go`**：`fde-cli package` 增加 `--capabilities <id1,id2>` 裁剪参数，自动计算最小依赖闭包并剥离 `.fde/` 目录。
4. **`.fdepack` 二次打开**：Tauri 新增历史包解包只读预览与 Fork 重建本地 SQLite 索引命令。
5. **Hub 控制面 API**：复通公司全局知识库列表/详情/提交草稿接口（与现有 `admin-console` 的 `rule_documents` 同源同表，绝不另起炉灶）。

---

## 9. 安全红线与非功能性验收标准

| 维度 | 硬性要求 |
| :--- | :--- |
| **租户物理隔离** | 切换公司 Profile 立即清空内存态工作区、AI 上下文与缓存；本地存储按 `~/.fde-studio/tenants/<tenant_id>/` 隔离 |
| **零明文凭证** | `fdetok_*` 通过 OS Keychain / Tauri 安全存储保管；`.fde-local.json` 强制写入 `.gitignore`；发布前必跑 `secret-scan` |
| **生产写物理锁** | Studio 本地仿真模式严禁向生产域名发写请求（保留 `ERR_PROD_WRITE_FORBIDDEN` 双重拦截） |
| **画布渲染性能** | **50,000 节点 / 100,000 边** 规模下，平移缩放与 LOD 切换稳定 **≥ 60 FPS**；WebView 内存占用 **< 200MB** |
| **冷启动与检索性能** | 打开 5 万节点项目首屏加载 **< 100ms**（仅拉 L0 域汇总）；视口 R-Tree 查询 **< 2ms**；`⌘K` 检索 20 万事实 **< 10ms** |
| **海量资料增量索引** | 后台异步并发抽取，主线程零卡顿；10,000 文件代码仓增量 `git diff` 扫描 **< 3s**；图片/PDF 支持断点续传与取消 |
| **Git 仓库健康度** | 5 万扫描态节点不进入 Git；仅人工覆盖层与已点亮 YAML 入库，日常提交 Diff 保持 KB 级 |
| **离线韧性** | 无网络时可完整打开已有 5 万节点项目、编辑地图、查看离线缓存的公司知识库、跑本地 `fde-cli` 校验与仿真 |

---

## 10. 现有资产复用与分阶段实施路线图

### 10.1 现有 `studio/` 组件复用清单
本次重构是**外壳、大地图渲染引擎与本地空间存储彻底升级，底层专业编辑器深度复用**，避免重复造轮子：

| 处理策略 | 涉及现有模块 | 说明 |
| :--- | :--- | :--- |
| **彻底重做** | [ProjectLauncher.tsx](../studio/src/components/shell/ProjectLauncher.tsx)、[WorkbenchShell.tsx](../studio/src/components/shell/WorkbenchShell.tsx)、[GlobalHeader.tsx](../studio/src/components/shell/GlobalHeader.tsx)、[PackTopologyGraph.tsx](../studio/src/components/graph/PackTopologyGraph.tsx) | 替换为双一级入口外壳（项目管理卡片网格 + 公司知识库）与 **PixiJS v8 WebGL2 + React Micro-Overlay** 100% 全屏万级节点大地图容器 + `☰` 悬浮抽屉 |
| **形态升级** | [RightDynamicDrawer.tsx](../studio/src/components/shell/RightDynamicDrawer.tsx)、[GitSubmitPanel.tsx](../studio/src/components/ship/GitSubmitPanel.tsx) | 右侧抽屉改为按需悬浮检查器（含就地试跑）；发布面板升级为「最小依赖闭包裁剪打包 + 版本历史」弹窗 |
| **取消常驻** | [AssetTreeSidebar.tsx](../studio/src/components/shell/AssetTreeSidebar.tsx) | 不再占左侧固定栏，能力拆入 `☰` 菜单、底部按需分页「未归类资料池」与 `⌘K` SQLite FTS5 全局定位 |
| **高比例复用** | `CapabilityNodeEditor`、`NestedPipelineEditor`、`CelDualViewEditor`、`MultiTierSimulator`、`LocalOverrideModal`、[openapiImporter.ts](../studio/src/utils/openapiImporter.ts)、[AiDraftDrawer.tsx](../studio/src/components/AiDraftDrawer.tsx) | 装入 L3 全屏精编、就地/全局试跑抽屉、OpenAPI 抽取器与 AI 悬浮抽屉 |
| **全新建设** | Rust SQLite（WAL/R-Tree/FTS5）热库引擎、PixiJS v8 WebGL 地图引擎、可插拔全模态抽取管道（Tree-sitter 多语言代码仓 + 文档 + 图片多模态）、3-Way Diff 合并引擎、公司知识库模块、裁剪打包与 `.fdepack` 二次打开 | 本次重构的核心基础设施与产品新能力 |

### 10.2 三阶段交付路线图

| 阶段 | 交付目标 | 验收闭环（DoD） |
| :--- | :--- | :--- |
| **Phase 1：高性能底座与核心闭环（MVP）** | ① 租户登录壳 + 双一级入口（项目管理卡片页 + 公司知识库基础管理）<br>② **Rust SQLite（WAL + R-Tree + FTS5）+ Git 双轨存储底座**<br>③ **PixiJS v8 WebGL2 全屏大地图引擎**（空态引导、L0/L1/L2 连续 LOD、视口剔除、4 态逐个点亮、`☰` 悬浮菜单、`⌘K` 毫秒搜索）<br>④ 可插拔资料管道核心框架 + OpenAPI/Swagger、MCP、Markdown/PDF、Pack 知识与公司知识引用 + 地图初始化<br>⑤ 单击轻量抽屉 + 就地试跑 + 双击 L3 精编 + 按已点亮子集裁剪打包与版本历史 | 压测注入 **50,000 模拟节点 + 100,000 接口** 首屏 < 100ms、缩放 ≥ 60fps；全新空白项目走通：`新增项目 → 导资料 → 生成地图 → 点亮 2 节点 → 试跑 → 裁剪打出 v1.0.0 → 二次打开完整恢复` |
| **Phase 2：全模态扩展、3-Way Diff 与双层知识联动** | ① **全语言代码仓库 Tree-sitter 增量抽取插件**（Java / Go / TS / Python / Proto / GraphQL 等）<br>② **Word / Excel 文档解析 + 图片多模态视觉提取**（`.fde/blobs/<sha256>` 原图存储与溯源）<br>③ 资料源与全局知识库 **3-Way Diff 引擎** + 字段自动加锁（`locked_fields`）+ 冲突并排裁决 UI<br>④ 全局 `locked/overridable` 红线门禁 + Pack 知识一键提升 + `.fdepack` 历史包只读预览/Fork | 接入任意语言代码仓 + 原型截图 + 新版接口文档后，后台异步完成增量抽取，人工修改字段零丢失，冲突可逐条裁决并平滑发版 `v1.1.0` |
| **Phase 3：企业级规模协作** | ① 多包拆分（同一万级全景地图按域/标签输出多个独立 FDE 包）<br>② 团队共享索引快照与 Hub 云端工作区同步<br>③ 变更雷达（代码仓 Webhook / CI 触发自动推送地图变更提案） | 大型多团队企业可持续演进数万级全景能力地图并按域并行拆包发版 |

---

## 11. 评审决策定案记录

| # | 决策项 | 最终定案结论 |
| :--- | :--- | :--- |
| **D1** | 地图与 FDE 包对应关系 | ✅ **已确认**：一期按 **1 项目（1 地图）→ 1 FDE 包**（按已点亮子集分期迭代 `v1.0 → v1.1`），单地图多包拆分放 Phase 3 |
| **D2** | 公司知识库写权限边界 | ✅ **已确认**：`fde_developer` 在 Studio 修改走「提交草稿 → Hub 审核发布」；`tenant_admin / operator` 可直接发布/热更 |
| **D3** | 资料源接入范围 | ✅ **已确认升级为全模态可插拔管道**：不限语言的代码仓库（Tree-sitter + Git 增量）+ 多格式文档（MD/PDF/Word/Excel/OpenAPI）+ 图片多模态视觉解析 + MCP + 双层知识库 |
| **D4** | 地图渲染与万级存储技术选型 | ✅ **已定案**：前端 **PixiJS v8（WebGL2 + 视口剔除 + 语义 LOD + React Micro-Overlay）**，后端 Rust **SQLite（WAL + R-Tree 空间索引 + FTS5 全文检索）+ 内容寻址 Blobs + Git 双轨持久化**，原生支撑 **50,000+ 节点与 200,000+ 接口事实** 稳定 60 FPS |
