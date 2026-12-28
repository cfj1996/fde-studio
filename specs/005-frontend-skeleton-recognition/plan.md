# Implementation Plan: 前端业务骨架识别与功能地图

**Branch**: `005-frontend-skeleton-recognition` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

## Summary

把地图识别从"URL 第一段切桶 + 词典翻译"重构为**骨架优先、证据驱动**的单一识别流水线：

1. **语言注册表**：四层判断（扩展名 → 内容特征 → 项目配置 → 用户覆盖）决定每个文件的解析方式；单文件组件按块拆分；认不出的文件做文本兜底并在报告中可见。
2. **证据提取**：在现有 Tree-sitter 代码图谱的单次遍历中，同时产出"接口调用点"和"带完整说明符的文件导入"，事实层只存原始证据。
3. **入口 → 路由骨架**：从项目入口找到路由注册，跟随路由模块，得到"路由（路径 / 标题 / 页面组件）"。
4. **业务结构图（BSG）**：业务域 → 模块 → 功能页 → 接口操作；页面沿导入图绑定接口，共用接口单归属；入口不可达文件进入未归属池。
5. **地图投影**：BSG 投影为地图（L0 域 / L1 模块 / L2 功能页），接口操作在卡内，点亮与发布仍按接口操作。
6. **资料用途**：结构 / 契约 / 知识 / 开发工具；文档只挂载；开发 MCP 默认不入图；业务 MCP 作为契约来源。
7. **质量报告 + 重建地图**，旧的三套建图逻辑收敛到本流水线。

## Technical Context

**Language/Version**: Rust 1.100（`studio/src-tauri`）、TypeScript 5 + React 18（`studio/src`）

**Primary Dependencies**: 现有 `tree-sitter 0.24` + `tree-sitter-typescript 0.23`（TS / TSX 语法同时用于 JS / JSX）、`ignore`、`regex`、`serde_json`、`serde_yaml`、`rusqlite`；**不新增 C 语法依赖**（单文件组件拆块自研，见 research R2）；不引入 `rayon`（增量 + 单线程即可满足 SC-007，见 research R8）

**Storage**: 项目级 SQLite `.fde/index.sqlite`（可重建、不入 Git）新增 8 张表；人工数据写入可入 Git 的 `.fde/structure-overrides.jsonl` 与 `.fde/recognition.json`

**Testing**: `cargo test`（单元 + 夹具仓库集成测试 + `#[ignore]` 的 kp_admin 黄金集测试）、`vitest` + `@testing-library/react`

**Target Platform**: macOS / Windows 桌面（Tauri 2）

**Project Type**: 桌面应用（Rust 原生引擎 + React 前端）

**Performance Goals**: kp_admin（约 2,000 个源文件）首次识别 + 预览 ≤ 60s，增量 ≤ 10s；1 万文件仓库首次 ≤ 5 分钟；地图既有指标（5 万节点视口 P95 < 2ms）不退化

**Constraints**: 全部本地解析、零网络；AI 精修可选且只做补丁；非测试 Rust 文件 ≤ 500 行（`mod.rs` ≤ 150）、TS/TSX ≤ 400 行

**Scale/Scope**: 本期只覆盖前端仓库（Vue 2/3 路由、React Router 配置式路由）；后端契约提取（Controller / 路由分组 / OpenAPI tags）放下一期

## Constitution Check

| 宪法条款 | 结论 | 说明 |
| --- | --- | --- |
| I. 物理隔离与 DDD 边界 | ✅ | 新建 Rust 限界上下文 `recognition`（识别），内部按 model / store（repository）/ pipeline（service）/ commands（handler）分层；语言判断独立为 `lang_registry` 上下文，供代码图谱与识别共用 |
| II. 禁止静默降级到内存实现 | ✅ | 识别结果全部落 SQLite；前端 `fallbackRecognition.ts` 仅用于 Vitest 与浏览器预览，Tauri 运行时不走内存实现 |
| III. BDD 契约先行 + TDD | ✅ | 每条验收场景对应一个测试（见 tasks.md）；先写夹具仓库与失败测试 |
| IV. 安全红线 | ✅ | 只读扫描本地仓库，不执行项目代码；路径解析做目录穿越防护（不得解析到仓库根之外）；AI 补丁经 Hub 网关、发送前脱敏；写操作接口点亮门禁（FR-014） |
| V. 管理端 UI 规范 | N/A | Studio 不属于 `/ops/`、`/hub/` 管理端；沿用现有 Studio 组件风格 |
| VI. 代码模块化红线 | ✅（含 2 项整改） | `ingestion/code_repo.rs`（485 行）与 `map_db/viewport.rs`（497 行）已贴近上限，本期必须先抽离新子模块再改；新文件均按 ≤ 500 / ≤ 400 行设计 |
| VII. 批判性评审 | ✅ | 已完成架构评审与 D1–D5 决策（见会话评审报告） |

**Post-design 复核**：Phase 1 设计未引入新违规；`code_repo.rs` 拆分已列为 T001 前置任务。

## Project Structure

### Documentation (this feature)

```text
specs/005-frontend-skeleton-recognition/
├── plan.md              # 本文件
├── research.md          # Phase 0：关键技术决策
├── data-model.md        # Phase 1：实体与表结构
├── quickstart.md        # Phase 1：端到端验证指南
├── contracts/
│   └── tauri-ipc.md     # Phase 1：前端 ↔ Rust 命令契约
├── checklists/
│   └── requirements.md
└── tasks.md             # Phase 2：任务清单
```

### Source Code (repository root)

```text
studio/src-tauri/src/
├── lang_registry/                 # 新：语言注册表（文件 → 语言 / 提取器）
│   ├── mod.rs                     # 门面导出
│   ├── types.rs                   # LanguageId、ExtractorKind、DetectDecision、LangRule
│   ├── detect.rs                  # 四层打分判定 + 排除规则（压缩/生成/超大/二进制）
│   ├── sfc.rs                     # 单文件组件拆块（.vue/.svelte/.astro → script/template 块 + 行号偏移）
│   ├── project_config.rs          # package.json 依赖、tsconfig/jsconfig paths、vue/vite 别名、入口候选
│   └── tests.rs
├── recognition/                   # 新：识别限界上下文
│   ├── mod.rs
│   ├── model.rs                   # BsgNode / BsgEdge / CallSite / RouteDef / FeatureOperation / Report
│   ├── call_sites.rs              # Tree-sitter 接口调用点提取（对象式/成员式/模板字符串）
│   ├── module_resolver.rs         # 导入说明符 → 文件（别名、扩展名补全、index、目录穿越防护）
│   ├── router_scan.rs             # 入口 → 路由注册 → 路由模块展开 → RouteDef 列表
│   ├── route_parse.rs             # 单个路由对象解析（path/name/title/meta/component/children/hidden）
│   ├── skeleton.rs                # RouteDef → 业务域/模块/功能页（含子页面归并）
│   ├── binding.rs                 # 页面 → 导入图 BFS → 接口操作；单归属；未归属池
│   ├── knowledge_attach.rs        # 文档挂载（目录相邻 + FTS 匹配）与研发文档排除
│   ├── store.rs                   # 8 张新表的读写（repository）
│   ├── overrides.rs               # structure-overrides.jsonl（权限 key、人工锁定、改名）
│   ├── projection.rs              # BSG → map_nodes / map_edges / node_fact_links（稳定 ID）
│   ├── report.rs                  # 质量指标
│   ├── pipeline.rs                # 统一流水线编排（preview / apply / rebuild）
│   ├── commands.rs                # Tauri 命令薄适配层
│   └── tests/                     # 夹具仓库 + 场景测试（按用户故事分文件）
├── code_graph/store.rs            # 改：用 lang_registry 替换 detect_ast_language；同遍历写 call_sites/file_imports
├── code_graph/lang_ts.rs          # 改：输出完整导入说明符与导入名；拆出 lang_ts_imports.rs 控制行数
├── ingestion/code_repo.rs         # 改：先拆分（repo_scan_cache.rs / repo_fact_extract.rs），接口事实改由 call_sites 生成，保留原始标题
├── ingestion/types.rs + store.rs  # 改：sources.role 字段
├── diff_engine/init.rs            # 改：initialize 委托 recognition::pipeline
├── llm/deterministic_plan.rs      # 改：代码仓库分支委托 recognition；仅保留无代码资料（纯文档/OpenAPI）兜底
├── map_db/schema.rs               # 改：新表 + sources.role 迁移（超 500 行时拆 schema_recognition.rs）
├── map_db/viewport_enrich.rs      # 新：从 viewport.rs（497 行）抽离批量统计字段聚合，避免突破 500 行上限
├── map_db/lighting.rs             # 改：新增接口操作级点亮门禁（写操作需已确认契约）
└── subset_packager/closure.rs     # 改：功能页选择展开为已点亮接口操作

studio/src/
├── types/workbench/recognition.ts                 # 新：契约类型 1:1
├── ipc/bridge/fallbackRecognition.ts              # 新：测试用内存实现
├── ipc/bridge/tauriClient.ts + studioEngineBridge.ts  # 改：新命令
├── components/map/sources/RecognitionPreviewPanel.tsx  # 新：域→模块→功能树预览（替换 AiMapGeneratorPanel 的预览区）
├── components/map/sources/RecognitionReportPanel.tsx   # 新：质量指标与未解析文件统计
├── components/map/sources/RecognitionSettingsModal.tsx # 新：编辑 docExcludeGlobs / langRules / aliases 设置弹窗
├── components/map/sources/McpConfigTab.tsx         # 改：MCP 用途选择
├── components/map/sources/SourceRecordCard.tsx     # 改：资料用途徽章
├── components/map/pixi/MapNodeCard.tsx             # 改：功能卡显示 接口数/已点亮/契约/资料
├── components/map/inspector/FeatureOperationsSection.tsx  # 新：接口列表 + 点亮开关 + 契约状态 + 引用标记
├── components/map/inspector/PermissionKeyField.tsx        # 新：权限 key 编辑
├── components/map/inspector/KnowledgeSection.tsx          # 新：相关资料
├── components/map/NodeInspectorDrawer.tsx          # 改：挂载上述三段（保持 ≤ 300 行）
└── components/map/MapSideMenu.tsx                  # 改：「重建地图」入口

scripts/
└── baseline-api-urls.sh           # 新：与提取器无关的接口地址基准统计（SC-001 分母）
```

**Structure Decision**: 识别逻辑全部放在 Rust 引擎（性能与本地文件访问），前端只做预览与校正。`lang_registry` 与 `recognition` 两个新模块分别承担"文件怎么解析"和"业务结构是什么"，避免继续往 `code_graph` / `ingestion` 里堆逻辑。

## 关键设计说明

### 数据流

```mermaid
flowchart TD
  A["资料源 code_repo"] --> B["lang_registry 判定每个文件"]
  B -->|AST 可解析| C["code_graph 单次遍历<br/>符号 / 调用边 / file_imports / call_sites"]
  B -->|文本兜底| D["低可信度 URL 扫描 → call_sites"]
  B -->|排除| E["file_inventory: excluded"]
  C --> F["router_scan：入口 → 路由模块 → RouteDef"]
  F --> G["skeleton：域 / 模块 / 功能页 / 子页面"]
  C --> H["binding：页面导入图 → 接口操作"]
  G --> I["BSG 表"]
  H --> I
  J["契约来源：OpenAPI / 业务 MCP"] -->|METHOD + 归一化路径| I
  K["知识：文档"] --> L["knowledge_attach"]
  I --> M["report 质量指标"]
  I --> N["projection → map_nodes"]
  L --> N
  O["structure-overrides.jsonl"] --> N
```

### 业务域 / 模块 / 功能页的推导规则（按优先级）

| 层级 | 第 1 优先 | 第 2 优先 | 第 3 优先 |
| --- | --- | --- | --- |
| 业务域 | 带 `children` 且有标题的顶层路由 | 路由模块文件名（`marketingRouter.js` → `marketing` → 词典"营销"） | 页面目录第一段（`pages/marketing/...`） |
| 模块 | 嵌套路由的父级标题 | 页面目录第二段；若该目录存在组件为 `<dir>/index` 的路由，用其标题作模块名 | 归入"未分组" |
| 功能页 | 有页面组件的路由，名称取 `title` / `meta.title` | 路由 `name` 经词典 | 组件文件名 |
| 子页面 | 带参数路径、`detail/edit/add/create/info/view` 后缀、`hidden` 或无标题的路由，归并到最长路径前缀或同目录 index 的功能页 | — | — |

每个名称记录 `title_source`（`route_title / route_name / router_file / directory / lexicon / heuristic / ai / manual`）与可信度。

### 稳定 ID

- BSG 结构键（多仓库按 `source_id` 隔离，防同名路由撞键）：`<source_id>:feat:<route path>`、`<source_id>:dom:<slug>`、`<source_id>:mod:<dom>/<slug>`、`<source_id>:sub:<route path>`；接口操作跨仓共享键 `op:<METHOD> <归一化路径>`
- 地图 `node_id = {namespace}.{kind}.{slug}`，冲突时追加结构键哈希前 6 位（确定性，不依赖标题）

### 点亮与发布

- 功能卡（L2）点亮状态由其**自有**接口操作汇总：全部点亮 → lit；部分 → warm（显示 M/N）；无 → dark
- 接口操作点亮门禁：写操作（POST/PUT/PATCH/DELETE）需 `contract_status = confirmed`；只读允许 `draft` 并提示
- 发布：选中功能页 → 展开为其自有且已点亮的接口操作 → 每个接口操作生成一个能力 YAML（能力 ID = 功能页 node_id + 操作 slug）

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
| --- | --- | --- |
| 新增 2 个 Rust 顶层模块 | 文件解析判定与业务结构识别是两个独立领域，分别被代码图谱和地图复用 | 塞进 `code_graph` / `ingestion` 会突破行数红线并造成领域混杂 |
| 新增 8 张 SQLite 表 | BSG 需要与 map_nodes 解耦（地图只是投影），且需文件清单、导入图、调用点与质量报告可追溯 | 直接写 map_nodes 无法区分"识别结果"与"人工校正"，重建与增量 Diff 会冲掉人工数据 |
