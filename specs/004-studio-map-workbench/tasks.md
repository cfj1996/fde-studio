---
description: "Actionable, dependency-ordered TDD implementation tasks for 004-studio-map-workbench"
---

# Tasks: FDE Studio 双入口工作台、全屏能力地图与企业知识库重构

**Input**: Design documents from `/specs/004-studio-map-workbench/`  
**Prerequisites**: [plan.md](./plan.md), [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), [contracts/tauri-ipc.md](./contracts/tauri-ipc.md), [contracts/hub-kb-api.md](./contracts/hub-kb-api.md), [quickstart.md](./quickstart.md)

**Tests**: 本仓库宪法原则 III（BDD 契约先行 + TDD 红绿重构）强制要求先写失败测试，再实现最小可通过代码。每个用户故事均包含 Rust（`cargo test`）、Go（`go test ./...`）或前端（`vitest`）测试任务。

**Organization**: 任务按 Phase 1 Setup → Phase 2 Foundational → Phase 3–8（对应 `spec.md` US1–US6）→ Phase 9 Polish 组织，同时在文末映射到 Slice 1A / 1B / 1C 垂直交付切面。

## Format: `[ID] [P?] [Story] Description`

- **[P]**: 可并行执行（不同文件、无未完成依赖）
- **[Story]**: 仅用于用户故事阶段（`[US1]`–`[US6]`）
- 所有任务均附带精确仓库文件路径

---

## Phase 1: Setup（基线修复与依赖初始化）

**Purpose**: 清理既有测试基线债务并配置 Rust / PixiJS 依赖，确保 TDD 门禁在干净绿灯基线上启动。

- [X] T001 修复既有 4 个历史测试文件的中英文语言包断言冲突，使基线 `cd studio && npm test` 全绿（检查并更新 `studio/src/__tests__/` 下受默认中文语言包影响的测试文件）
- [X] T002 [P] 更新 `studio/package.json` 添加 `pixi.js`（v8）依赖并完成锁文件安装
- [X] T003 [P] 更新 `studio/src-tauri/Cargo.toml` 添加 `rusqlite`（开启 `bundled`、`modern_sqlite` 特性，内置 WAL / R-Tree / FTS5）、`ignore` 与 `tar` 依赖，并验证 `PATH="$HOME/.cargo/bin:$PATH" cargo check` 通过
- [X] T004 [P] 修复静态资源根路径硬编码，将 `studio/src/components/shell/ProjectLauncher.tsx` 等处 `/icon.svg` 规范为 `${import.meta.env.BASE_URL}icon.svg`（遵循宪法原则 V）

---

## Phase 2: Foundational（跨故事阻塞基础设施）

**Purpose**: 所有用户故事共享的核心数据底座——Rust 本地 SQLite 热库（WAL + 仅 L2 R-Tree + FTS5）、前端核心类型与桥接层、多公司凭证隔离、以及 Hub 多租户 `AdminPrincipal.TenantID` 与 `GlobalKBRef` 契约。

**⚠️ CRITICAL**: 所有用户故事阶段（Phase 3–8）必须在本阶段完成后开始。

- [X] T005 在 `studio/src-tauri/src/map_db.rs` 先行编写 Rust 失败单元测试与 `bench_50k_nodes` 压测用例（TDD Red），覆盖建表约束与 50,000 节点 + 200,000 事实场景下 L0 查询 `< 100ms`、仅 L2 R-Tree 视口查询 P95 `< 2ms`、FTS5 检索 P95 `< 10ms`
- [X] T006 在 `studio/src-tauri/src/map_db.rs` 实现 SQLite WAL 热库初始化、建表与索引使 T005 转绿（按 `data-model.md §3` 严格落实 `sources.source_id`/`sources.kind`/`sources.name`/`sources.status`/`sources.locator`/`sources.digest`/`sources.base_revision`/`sources.fact_count`/`sources.last_synced_at`、`source_facts.fact_id`/`source_facts.source_id`/`source_facts.fact_type`/`source_facts.title`/`source_facts.anchor`/`source_facts.digest`/`source_facts.payload_json`/`source_facts.mapped_count`/`source_facts.ignored`、`map_nodes.rowid_num`/`map_nodes.node_id`/`map_nodes.parent_id`/`map_nodes.level`/`map_nodes.domain_id`/`map_nodes.title`/`map_nodes.light_state`/`map_nodes.excluded`/`map_nodes.origin`/`map_nodes.review_status`/`map_nodes.locked_fields`/`map_nodes.missing_json`/`map_nodes.missing_count`/`map_nodes.fact_count`/`map_nodes.lit_child_count`/`map_nodes.total_child_count`/`map_nodes.x`/`map_nodes.y`/`map_nodes.w`/`map_nodes.h`/`map_nodes.last_released_version`/`map_nodes.updated_at`、仅索引 L2 的 `map_nodes_rtree.id`/`map_nodes_rtree.min_x`/`map_nodes_rtree.max_x`/`map_nodes_rtree.min_y`/`map_nodes_rtree.max_y`、`map_edges.edge_id`/`map_edges.source_node_id`/`map_edges.target_node_id`/`map_edges.edge_kind`/`map_edges.level`/`map_edges.weight`、`node_fact_links.node_id`/`node_fact_links.fact_id`/`node_fact_links.role`、`search_fts.entity_type`/`search_fts.entity_id`/`search_fts.domain_id`/`search_fts.title`/`search_fts.body`、`change_proposals.proposal_id`/`change_proposals.source_id`/`change_proposals.kind`/`change_proposals.target_type`/`change_proposals.target_id`/`change_proposals.summary`/`change_proposals.manual_locked`/`change_proposals.status`/`change_proposals.created_at`、`ingestion_jobs.job_id`/`ingestion_jobs.source_id`/`ingestion_jobs.status`/`ingestion_jobs.processed_items`/`ingestion_jobs.total_items`）
- [X] T007 [P] 在 `studio/src/types/packContract.ts` 与 `studio/src/types/workbench.ts` 定义工作区卡片、视口 LOD、节点四态、全模态资料源、变更提案、版本历史与 `GlobalKBRef`（`data-model.md §6`: `GlobalKBRef.doc_id`/`GlobalKBRef.base_revision`/`GlobalKBRef.override_policy`/`GlobalKBRef.linked_capabilities`）类型契约
- [X] T008 [P] 在 `hub/internal/pack/types.go` 与 `hub/internal/pack/loader.go` 扩展可选字段 `GlobalKBRefs`（`data-model.md §6`: `GlobalKBRef.doc_id`/`GlobalKBRef.base_revision`/`GlobalKBRef.override_policy`/`GlobalKBRef.linked_capabilities`）并兼容 `global://` 与 `pack://` `source_doc_ref` 前缀校验及对应 Go 单元测试 `hub/internal/pack/loader_test.go`
- [X] T009 [P] 在 `hub/internal/control/api.go` 为 `AdminPrincipal` 增补 `TenantID` 字段并在复合认证器中从 JWT 与 `fdetok_*` 开发者令牌透传真实 `tenant_id`（静态令牌默认 `default`），补充单元测试 `hub/internal/control/auth_composite_test.go`
- [X] T010 [P] 升级 `studio/src/auth/studioAuth.ts` 的 `CredentialStore` 键为 `(hubUrl, tenantId)` 复合隔离键，并更新 `studio/src/__tests__/studioAuth.test.tsx` 验证同 Hub 切换公司租户零串用 Refresh Token
- [X] T011 在 `studio/src/ipc/studioEngineBridge.ts` 建立前端与 Rust Tauri IPC 的统一桥接层（含纯浏览器预览与 Vitest 无头测试适配器），并在 `studio/src-tauri/src/lib.rs` 声明模块导出

**Checkpoint**: 底座与 5 万节点数据库基准全绿，所有用户故事可以独立推进。

---

## Phase 3: User Story 1 - 公司租户隔离与双一级入口（项目管理卡片页） (Priority: P1) 🎯 MVP

**Goal**: 交付按公司租户物理隔离的双一级入口框架（「项目管理」卡片网格 + 「公司知识库」入口），支持新增空白/模板项目、二次打开本地项目、导入 `.fdepack.tar.gz` 历史包（只读预览/Fork）及切换公司时彻底清空原租户内存态。

**Independent Test**: 登录公司 A → 在「项目管理」卡片页新增空白项目进入空地图 → 返回卡片页验证进度与徽章展示 → 二次点击卡片完整恢复 → 导入 `.fdepack.tar.gz` 验证只读预览与 Fork → 切换公司 B 验证公司 A 资产零残留。

### Tests for User Story 1 ⚠️（先写失败测试）

- [X] T012 [P] [US1] 在 `studio/src-tauri/src/workspace_store.rs` 编写 Rust 单元测试，覆盖按 `tenant_id` 隔离的项目注册表读写、`workspace_create_project` 命名空间与路径穿越校验、`.fde/workspace.json` 禁止绝对路径、`.fde/overrides/<domain>.jsonl` 内联摘要快照重建、以及 `.fdepack.tar.gz` 只读预览/Fork 解包
- [X] T013 [P] [US1] 在 `studio/src/__tests__/projectGridAndTenant.test.tsx` 编写 Vitest 组件测试，覆盖双一级入口切换、首张虚线「新增项目」卡创建流程、卡片搜索/状态筛选、未登录离线提示、以及切换公司租户后状态清零

### Implementation for User Story 1

- [X] T014 [P] [US1] 在 `studio/src-tauri/src/workspace_store.rs` 实现按 `~/.fde-studio/tenants/<tenant_id>/projects.json` 隔离的工作区管理、新建空白/模板项目初始化（含 `.gitignore` 强制忽略 `.fde-local.json` 与 `.fde/index.sqlite*`）、重命名（`workspace_rename_project`）、仅移出索引（`workspace_remove_project`）及二次打开热库重建（遵循 `contracts/tauri-ipc.md §1`）
- [X] T015 [P] [US1] 在 `studio/src-tauri/src/archive_preview.rs` 实现 `workspace_import_archive`，支持 `.fdepack.tar.gz` 解包至租户隔离只读预览目录或 Fork 为可编辑新项目，并在 `studio/src-tauri/src/lib.rs` 注册 `workspace_*` 全部 6 个 Tauri 命令
- [X] T016 [US1] 在 `studio/src/state/tenantStore.ts` 实现公司租户上下文状态管理、切换前未保存精编表单脏态检测（自动落盘或弹窗确认）与确认后的彻底清理钩子（清空项目列表、地图缓存、全局知识缓存与未提交草稿）
- [X] T017 [P] [US1] 在 `studio/src/components/shell/TopEntryShell.tsx` 实现租户切换下拉与双一级入口顶栏（「项目管理」「公司知识库」「设置」）
- [X] T018 [P] [US1] 在 `studio/src/components/shell/CreateProjectModal.tsx` 实现新增项目弹窗（名称、自动推导合法 `namespace`、目录选择、空白/标杆模板切换）
- [X] T019 [US1] 在 `studio/src/components/shell/ProjectGridPage.tsx` 实现项目卡片网格（首张虚线「新增项目」卡、进度条、版本徽章、待合并角标、导入地图包与更多操作菜单），并接入 `studio/src/App.tsx`

**Checkpoint**: US1 独立闭环可验收——用户可按公司隔离管理、创建、二次打开与导入项目。

---

## Phase 4: User Story 2 - 100% 全屏超大能力地图工作台、悬浮菜单与大规模分层缩放 (Priority: P1)

**Goal**: 交付 100% 无边框全屏能力地图主舞台（空项目居中引导 + 四角悬浮胶囊 + 左上角 `☰` 悬浮侧边菜单），集成 PixiJS v8 WebGL2 渲染器（L0/L1/L2 语义 LOD + 视口剔除 + 中文 Canvas 纹理 LRU + React 微浮层）与 `⌘K` SQLite FTS5 毫秒搜索定位。

**Independent Test**: 打开空白项目验证居中空态引导与 ≥90% 画布占比；注入 50,000 模拟节点验证 L0 宏观看板秒开、连续缩放平滑切换 L0→L1→L2 且无卡顿；验证 `☰` 悬浮菜单收放不改变视口；验证 `⌘K` 毫秒定位高亮目标节点。

### Tests for User Story 2 ⚠️（先写失败测试）

- [X] T020 [P] [US2] 在 `studio/src-tauri/src/layout_engine.rs` 编写 Rust 单元测试，覆盖 L0 宏观大槽位布局、域内 L1/L2 局部相对坐标分治布局、单域增量重排不波及相邻域及 `map_query_viewport` LOD 路由（`zoom < 0.25` 不扫 R-Tree）
- [X] T021 [P] [US2] 在 `studio/src/__tests__/mapViewportEngine.test.ts` 编写纯 TS 单元测试，覆盖世界↔屏幕坐标变换、L0/L1/L2 缩放阈值判定、视口 LRU 瓦片与中文纹理缓存容量上限淘汰、命中测试、框选计算及 50k 模拟视口切片切换耗时基准（无 GPU 环境 100% 覆盖）
- [X] T022 [P] [US2] 在 `studio/src/__tests__/fullscreenMapStage.test.tsx` 编写 Vitest UI 测试，覆盖空地图引导态、四角悬浮胶囊、`☰` 悬浮侧边菜单收放、`⌘K` 全局搜索跳转定位与状态筛选器

### Implementation for User Story 2

- [X] T023 [P] [US2] 在 `studio/src-tauri/src/layout_engine.rs` 实现 L0/L1/L2 分治增量自动布局器（`data-model.md §3.3`: `map_nodes.x`/`map_nodes.y`/`map_nodes.w`/`map_nodes.h` 域内局部相对坐标与 L0 槽位）
- [X] T024 [US2] 在 `studio/src-tauri/src/map_db.rs` 与 `studio/src-tauri/src/lib.rs` 实现并注册 `map_query_viewport`、`map_search_fts` 与 `map_run_domain_layout` Tauri 命令（遵循 `contracts/tauri-ipc.md §2`）
- [X] T025 [P] [US2] 在 `studio/src/state/mapViewportEngine.ts` 与 `studio/src/state/mapViewportStore.ts` 实现纯 TS 视口引擎、LRU 瓦片缓存与视口级高 DPI 中文 Canvas 文字纹理 LRU 管理器（显存 `< 15MB`）
- [X] T026 [US2] 在 `studio/src/components/map/PixiMapCanvas.tsx` 与 `studio/src/components/map/MapNodeMicroOverlay.tsx` 实现 PixiJS v8 WebGL2 分层渲染画布（L0 域热力、L1 模块色块、L2 视口能力卡片与聚合/精确连线）及仅对选中/悬停节点叠加的轻量 React 微浮层
- [X] T027 [P] [US2] 在 `studio/src/components/map/MapSideMenu.tsx` 与 `studio/src/components/shell/GlobalSearchModal.tsx` 实现左上角 `☰` 悬浮侧边抽屉菜单与 `⌘K` SQLite FTS5 毫秒全局检索定位弹窗
- [X] T028 [US2] 在 `studio/src/components/map/FullscreenMapStage.tsx` 组装 100% 全屏地图主舞台（空态引导卡、四角轻胶囊、状态筛选、缩放/适配视口）并接入 `studio/src/App.tsx`

**Checkpoint**: US2 独立闭环可验收——全屏超大地图主舞台、万级分层缩放与 `⌘K` 定位全部就绪。

---

## Phase 5: User Story 3 - 全模态资料接入、地图初始化与三方增量更新 (Priority: P1)

**Goal**: 在 Rust 侧构建可插拔全模态资料抽取管道（OpenAPI/Swagger、MCP、Markdown/PDF、全语言代码仓库增量遍历框架、图片内容寻址 Blob 与视觉适配接口）与后台异步进度队列；实现确定性分桶 + 防幻觉外键校验地图初始化、未归类资料池拖拽归并、以及 3-Way Diff 增量更新（自动保护人工锁定字段，冲突并排裁决）。

**Independent Test**: 导入 OpenAPI 与 Markdown 触发后台异步抽取与地图初始化 → 验证未匹配项进入未归类池并可拖入画布 → 人工修改节点名称与护栏锁定字段 → 导入 v2 资料触发增量更新，验证新增/变更/删除/双向冲突 4 类提案准确生成且绝不静默覆盖人工修改、绝不自动删节点。

### Tests for User Story 3 ⚠️（先写失败测试）

- [X] T029 [P] [US3] 在 `studio/src-tauri/src/ingestion/mod.rs` 编写 Rust 单元测试，覆盖 OpenAPI 相对路径 SSRF 剥离、Markdown/PDF 切片锚点与指纹、全语言代码仓 `.gitignore` 增量哈希跳过与 10,000 模拟文件变更 10 个文件增量扫描 `< 5s` 性能基准（`SC-004`）、图片内容寻址 `.fde/blobs/<sha256>` 存储、以及后台作业暂停/取消/断点续传状态流转
- [X] T030 [P] [US3] 在 `studio/src-tauri/src/diff_engine.rs` 编写 Rust 单元测试，覆盖初始化外键防幻觉拦截、3-Way Diff 精确产出 `added`/`modified`/`removed`/`conflict` 提案、人工 `locked_fields` 冲突保护与 `removed` 绝不自动删节点规则
- [X] T031 [P] [US3] 在 `studio/src/__tests__/sourcesAndDiff.test.tsx` 编写 Vitest UI 测试，覆盖资料源管理抽屉进度展示、未归类资料池分页搜索与拖入画布、以及 `⚡ 变更提案` 抽屉冲突并排裁决交互

### Implementation for User Story 3

- [X] T032 [P] [US3] 在 `studio/src-tauri/src/ingestion/mod.rs` 实现 `SourceExtractor` 插件 trait、`BlobStore`（`.fde/blobs/<sha256>`）与多线程 `IngestionJobRunner`（维护 `data-model.md §3.4` `ingestion_jobs.status`/`processed_items`/`total_items` 并推送 `studio://ingestion-progress` 事件）
- [X] T033 [P] [US3] 在 `studio/src-tauri/src/ingestion/openapi.rs`、`docs.rs`、`code_repo.rs` 与 `image_blob.rs` 实现 Phase 1 首批内置抽取器——OpenAPI 流式确定性抽取、Markdown/PDF 文档切片、全语言代码仓库 `.gitignore` 增量遍历扫描框架与图片原件/缩略图多模态适配接口（Word/Excel 与多语言 Tree-sitter AST 规则包按同一插件接口于 Phase 2 扩展），写入 `source_facts` 与 `search_fts`（`data-model.md §3.2`）
- [X] T034 [US3] 在 `studio/src-tauri/src/diff_engine.rs` 实现分桶地图初始化（离线确定性建图 + AI 归并 `fact_id` 外键防幻觉校验）、3-Way Diff 增量计算（按 `source_facts.digest` 对比 + FTS5 局部子图召回）与提案原子合入（`data-model.md §3.4`: `change_proposals.kind`/`manual_locked`/`status`）
- [X] T035 [US3] 在 `studio/src-tauri/src/lib.rs` 注册 `source_add_and_index`、`source_control_job`、`source_list_unmapped_facts`、`map_generate_or_diff`、`proposals_list` 与 `proposals_resolve` Tauri 命令（遵循 `contracts/tauri-ipc.md §3`）
- [X] T036 [P] [US3] 在 `studio/src/components/map/SourcesDrawer.tsx` 与 `studio/src/components/map/UnmappedFactsTray.tsx` 实现全模态资料源管理抽屉（后台进度/暂停/取消 + 生成/更新地图按钮）与左下角分页「未归类资料池」拖入画布交互
- [X] T037 [US3] 在 `studio/src/components/diff/ChangeProposalsDrawer.tsx` 实现 `⚡ 变更提案` 抽屉（按域/类型筛选、逐条/批量接受或忽略、双向冲突「人工锁定值 🔒 vs 新资料建议值」并排裁决）并集成到 `FullscreenMapStage.tsx`

**Checkpoint**: US3 独立闭环可验收——全模态资料接入、初始化与增量 3-Way Diff 不覆盖人工心血全部跑通。

---

## Phase 6: User Story 4 - 地图四态「逐个点亮」、渐进式节点编辑与就地试跑 (Priority: P1)

**Goal**: 实现能力节点四态（未纳入 / 待完善 / 已点亮 / 已发布）确定性点亮校验、单击滑出右侧轻量抽屉（属性/缺失清单/人工锁定/就地单点试跑）、双击全屏 L3 精编（复用现有 `CapabilityNodeEditor` 并还原视口）与右上角全局对话试跑（联动地图 X 光高亮经过链路）。

**Independent Test**: 单击缺少回读接口的写能力节点验证阻止点亮并列出缺失项 → 双击进 L3 精编补齐并返回原画布位置 → 在抽屉完成就地试跑并点击「标记已复核 / 点亮」验证节点变为「已点亮」且域进度条递增 → 修改该节点验证状态自动回退为「待完善」→ 全局试跑验证背后地图高亮路径。

### Tests for User Story 4 ⚠️（先写失败测试）

- [X] T038 [P] [US4] 在 `studio/src/__tests__/lightingEvaluator.test.ts` 编写单元测试，覆盖 5 项契约/安全硬门槛 + 1 项人工复核（共 6 项检查码，`data-model.md §4`: `INVALID_ID_OR_DOMAIN`、`MISSING_PERMISSIONS`、`PIPELINE_CONTRACT_ERROR`、`WRITE_SAFETY_INCOMPLETE`、`LOCKED_GLOBAL_KB_VIOLATION`、`UNREVIEWED_CHANGES`）及四态回退状态机
- [X] T039 [P] [US4] 在 `studio/src/__tests__/nodeInspectorAndSimulator.test.tsx` 编写 Vitest UI 测试，覆盖单击滑出检查器、缺失项一键跳转 L3 精编、就地单点试跑、标记未纳入（`dark`）、标记已复核点亮（`lit`）以及全局试跑地图路径高亮

### Implementation for User Story 4

- [X] T040 [P] [US4] 在 `studio/src/utils/lightingEvaluator.ts` 与 `studio/src-tauri/src/map_db.rs` 同步实现 1:1 一致的 6 项点亮检查码校验与 `map_mutate_node`（原子更新 `map_nodes.light_state`/`excluded`/`review_status`/`locked_fields`/`missing_json`/`lit_child_count`、R-Tree、`.fde/overrides/<domain>.jsonl` 与对应 `capabilities/<id>.yaml`）
- [X] T041 [US4] 在 `studio/src-tauri/src/lib.rs` 注册 `map_mutate_node` 命令（遵循 `contracts/tauri-ipc.md §2`）
- [X] T042 [US4] 在 `studio/src/components/map/NodeInspectorDrawer.tsx` 实现单击节点/连线滑出的右侧轻量检查器（四态徽章、缺失打勾清单与一键跳转、溯源事实与 🔒 锁定图标、「▶ 就地试跑」「进入 L3 精编」「标记已复核 / 点亮」「标记未纳入」）
- [X] T043 [US4] 在 `studio/src/components/map/FullscreenMapStage.tsx` 接入双击进入 L3 全屏精编（复用 `studio/src/components/editor/CapabilityNodeEditor.tsx` 并在 `← 返回地图` 时无损还原画布坐标）与右上角全局试跑/AI 抽屉（复用 `MultiTierSimulator`、`LocalOverrideModal`、`AiDraftDrawer`，联动 PixiJS 画布实时高亮试跑路径）

**Checkpoint**: US4 独立闭环可验收——用户可在全屏大地图上逐个编辑、就地/全局试跑并安全点亮业务能力。

---

## Phase 7: User Story 5 - 按「已点亮子集」裁剪打包发布与双层版本管理 (Priority: P2)

**Goal**: 在 Rust 侧原生实现最小依赖闭包裁剪、5 项不可绕过硬门禁体检与 `.fdepack.tar.gz` 打包（零外部 CLI 依赖），交付发布面板与双层版本历史抽屉（草稿修订 + 正式 SemVer 版本只读预览/对比/回滚）。

**Independent Test**: 在含 2 个已点亮 + 5 个待完善 + 3 个未纳入节点的项目中点击「打包发布」→ 验证默认仅勾选 2 个已点亮节点、自动剥离指向未点亮节点的悬挂连线 → 验证任一门禁失败阻断发布 → 门禁全绿后导出 `v1.0.0` 并解压校验产物 100% 纯净（不含 `.fde/`、`.fde-local.json` 与未点亮能力）→ 验证版本历史可预览对比与基于历史版本新建回滚草稿。

### Tests for User Story 5 ⚠️（先写失败测试）

- [X] T044 [P] [US5] 在 `studio/src-tauri/src/subset_packager.rs` 编写 Rust 单元测试，覆盖最小依赖闭包计算、自动剥离未点亮悬挂 `handoff_edges`、强制排除 `.fde/` 与 `.fde-local.json`、5 项硬门禁失败阻断（含零密钥正则扫描、缺回读、缺权限、未复核、违反公司 `locked` 红线）、以及导出 `.fdepack.tar.gz` 校验和与归档内容纯净度验证
- [X] T045 [P] [US5] 在 `studio/src/__tests__/subsetReleaseAndHistory.test.tsx` 编写 Vitest UI 测试，覆盖零已点亮节点禁用提交、勾选裁剪预览与剥离边提示、5 项门禁状态展示、发布成功更新节点为 `released` + 版本徽章、以及双层版本历史对比与回滚

### Implementation for User Story 5

- [X] T046 [US5] 在 `studio/src-tauri/src/subset_packager.rs` 实现 Rust 原生 `release_preview_closure` 与 `release_package_and_record`（最小闭包裁剪、5 项硬门禁——其中门禁 5 复用既有 `studio/src-tauri/src/widget_build.rs` 产物并强校验 gzip ≤ 300KB 与 SRI 哈希、原生 `tar` + `flate2` + `sha2` 打包、更新 `map_nodes.light_state = 'released'` 与 `last_released_version`、写入 `.fde/releases.json` 并可选经 `hub_client.rs` 提交 Hub 审核，零外部 CLI 依赖）
- [X] T047 [US5] 在 `studio/src-tauri/src/workspace_store.rs` 与 `studio/src-tauri/src/lib.rs` 实现并注册 `release_preview_closure`、`release_package_and_record`、`release_list_history` 与 `release_checkout_fork` Tauri 命令（遵循 `contracts/tauri-ipc.md §4`）
- [X] T048 [P] [US5] 在 `studio/src/components/release/SubsetReleaseModal.tsx` 实现打包发布面板（默认勾选已点亮子集、闭包依赖与剥离边预览、5 项硬门禁清单、SemVer 与变更说明输入、离线导出与提交 Hub 回执）
- [X] T049 [P] [US5] 在 `studio/src/components/release/VersionHistoryDrawer.tsx` 实现 `☰ → 版本历史` 抽屉（区分草稿修订与正式发布版本、只读预览历史地图、Diff 对比与一键回滚 Fork），并接入 `FullscreenMapStage.tsx`

**Checkpoint**: US5 独立闭环可验收——按已点亮子集纯净打包发布与双层版本回溯完全跑通。

---

## Phase 8: User Story 6 - 公司级全局知识库与项目专属知识库双层协同 (Priority: P2)

**Goal**: 打通 Hub PostgreSQL 多租户公司知识库草稿审批与影响分析 API（严格落实 D2 权限边界与宪法原则 II 真实 PG 存储），并交付 Studio 一级入口 2「公司知识库」与项目内「Pack 级知识库」（支持强制红线/默认指引策略、全局升版联动项目 Diff 提醒、以及 Pack 知识一键提升至公司知识库）。

**Independent Test**: 验证 PG 迁移幂等执行两次通过；以 `fde_developer` 提交公司知识草稿成功但尝试直接审批/热更返回 `403`；以 `tenant_admin` 审批发布 `locked` 红线递增版本号，验证跨租户访问返回 `403/404`；验证文档详情「影响范围」展示关联项目，同步后项目卡片与地图出现变更提案；验证 Pack 知识一键提升至公司知识库。

### Tests for User Story 6 ⚠️（先写失败测试）

- [X] T050 [P] [US6] 在 `hub/internal/control/knowledge_drafts_test.go` 编写 Go 单元测试，覆盖宪法原则 IV 全部 3 类安全异常与主流程：未认证 `401`、过期 JWT / 已吊销 `fdetok_*` / 账号禁用递增 `pe` 后的重放或作废凭证返回 `401`、`fde_developer` 提草稿 `201`、越权调用审批/热更返回 `403`、跨租户 IDOR 访问返回 `403/404`、同 `doc_id` 多租户并存不冲突、基线过期审批返回 `409 Conflict`、`tenant_admin` 审批发布递增版本号与 `/impact` 影响范围查询（遵循 `contracts/hub-kb-api.md`）
- [X] T051 [P] [US6] 在 `hub/internal/storage/postgres_store_test.go` 补充真实 PostgreSQL schema 与 `PostgresKnowledgeStore` 草稿表读写、复合键 `(tenant_id, doc_id)` 隔离验证测试
- [X] T052 [P] [US6] 在 `studio/src/__tests__/dualLayerKnowledge.test.tsx` 编写 Vitest UI 测试，覆盖一级入口「公司知识库」角色权限差异（开发者提交草稿 vs 管理员直接发布）、`locked` 红线冲突阻断、影响范围展示、以及「Pack 知识库」一键提升为全局知识引用

### Implementation for User Story 6

- [X] T053 [US6] 新增幂等 PostgreSQL 迁移 `infra/db/migrations/004_global_kb_drafts_and_policy.sql` 并同步 `hub/internal/storage/postgres_schema.sql`（按 `data-model.md §5` 扩展 `rule_documents.tenant_id`/`doc_id`/`scope`/`category`/`override_policy`、升级 `(tenant_id, doc_id)` 复合键与 `rule_document_revisions.tenant_id`/`doc_id`/`revision`，新建 `rule_document_drafts` 显式落实全部受约束列：`rule_document_drafts.draft_id`/`tenant_id`/`doc_id`/`base_revision`/`title`/`category`/`override_policy`/`content`/`required_permissions`/`data_scopes`/`linked_entities`/`linked_capabilities`/`change_note`/`status`/`submitted_by`/`submitted_at`）
- [X] T054 [US6] 在 `hub/internal/control/knowledge.go` 与 `hub/internal/storage/postgres_store.go` 实现 `RuleDocument` 多租户字段、`RuleDocumentDraft` 模型与真实 PostgreSQL 持久化（`PostgresKnowledgeStore`）及 `Impact` 查询（严禁静默降级内存实现）
- [X] T055 [US6] 在 `hub/internal/control/api.go` 注册并实现 `POST /control/v1/knowledge/drafts`、`GET /control/v1/knowledge/drafts`、`POST /control/v1/knowledge/drafts/{draft_id}/approve`、`POST /control/v1/knowledge/drafts/{draft_id}/reject`、`GET /control/v1/knowledge/docs/{doc_id}/impact` 并升级现有 `/knowledge/docs*` 路由强制绑定 `admin.TenantID`（遵循 `contracts/hub-kb-api.md`）
- [X] T056 [P] [US6] 在 `studio/src/components/kb/GlobalKnowledgePage.tsx` 实现一级入口 2「公司知识库」（目录分类、Markdown 编辑器、权限与数据范围声明、`locked`/`overridable` 覆盖策略、影响范围侧栏、开发者提草稿与管理员审批发布、本地离线快照缓存），并接入 `TopEntryShell.tsx` 与 `App.tsx`
- [X] T057 [P] [US6] 在 `studio/src/components/kb/PackKnowledgeDrawer.tsx` 实现 `☰ → Pack 级知识库` 抽屉（维护 `knowledge/*.md`、勾选引用公司全局知识写入 `global_kb_refs`、一键「提升至公司知识库」转为全局草稿并改本地为引用），并联动 `diff_engine.rs` 在全局知识升版时产出项目变更提案

**Checkpoint**: US6 独立闭环可验收——公司级全局知识与项目专属知识双层协同、权限隔离与升版联动全部打通。

---

## Phase 9: Polish & Cross-Cutting Concerns（门禁验收与收敛）

**Purpose**: 全链路安全脱敏加固、5 万节点压测验证、PostgreSQL 幂等迁移验证与全仓库构建测试门禁。

- [X] T058 [P] 在 `studio/src-tauri/src/ingestion/` 与 `studio/src/components/AiDraftDrawer.tsx` 复核全模态上下文云端发送前脱敏（密钥、Token、私钥、内网 IP）与 `EffectiveStudioPolicy` 企业策略门控
- [X] T059 [P] 在 Docker PostgreSQL（`127.0.0.1:5433`）重复执行 `infra/db/migrations/004_global_kb_drafts_and_policy.sql` 验证幂等建表，并完成 `/control/v1/knowledge/drafts*` 与 `/impact` 关键正常/401/403/409 接口冒烟验证
- [X] T060 执行完整门禁验收（按 `quickstart.md`）：`cd hub && go test ./...`、`cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test`（含 `bench_50k_nodes` 压测达标）、`cd studio && npm test && npm run build`（零 TS 错误）

---

## Dependencies & Execution Order

### Phase Dependencies
- **Phase 1（Setup）**: 无前置依赖，可立即启动
- **Phase 2（Foundational）**: 依赖 Phase 1 完成，**阻塞所有用户故事（Phase 3–8）**
- **Phase 3–8（US1–US6）**: 全部依赖 Phase 2 完成：
  - **US1（P1）** → **US2（P1）** → **US3（P1）** → **US4（P1）** 为核心 P1 主线，其中 Rust 引擎任务与前端组件任务可高度并行
  - **US5（P2）** 依赖 US4 的四态点亮状态机输出
  - **US6（P2）** 后端（T050–T055）在 Phase 2 完成后即可与 US1–US4 完全并行开发；前端全局升版联动依赖 US3 的 `diff_engine.rs`
- **Phase 9（Polish & 门禁）**: 依赖目标范围故事全部完成

### Vertical Delivery Slices（推荐落地节奏）
- **Slice 1A（后端契约与 Rust 万级引擎底座）**: Phase 1（T001–T004）+ Phase 2（T005–T011）+ US6 Hub 后端（T050–T051、T053–T055）+ US5 Rust 原生裁剪打包器（T044、T046–T047）
- **Slice 1B（双入口外壳 + 全屏万级地图 + 逐个点亮）**: US1（T012–T019）+ US2（T020–T028）+ US4（T038–T043）+ US6 前端双层知识库（T052、T056–T057）
- **Slice 1C（全模态资料管道 + 3-Way Diff + 发布面板与门禁收敛）**: US3（T029–T037）+ US5 前端发布与版本历史（T045、T048–T049）+ Phase 9（T058–T060）

### Parallel Example: Slice 1A（Phase 2 完成后）
```bash
# Rust 引擎、Hub Go 多租户知识库、前端状态与壳层可完全并行：
- Rust SQLite 50k 压测 & 布局引擎: T020, T023, T024
- Hub Go 多租户知识库草稿审批 + PG 迁移: T050, T051, T053, T054, T055
- Studio 前端项目管理卡片页 & 双一级入口: T013, T016, T017, T018, T019
```

### Implementation Strategy（MVP First）
1. **MVP 最小可用闭环**: 完成 Phase 1 + Phase 2 + US1 + US2 + US3 + US4（跑通「公司隔离 → 新增项目 → 导入资料生成全屏万级地图 → 逐个点亮与就地试跑」）。
2. **交付闭环补齐**: 叠加 US5（Rust 原生按已点亮子集裁剪打包 + 版本历史）与 US6（公司级全局知识库双层协同）。
3. **最终收敛**: 执行 Phase 9 全端测试、5 万节点压测与 PostgreSQL 幂等迁移门禁验证。
