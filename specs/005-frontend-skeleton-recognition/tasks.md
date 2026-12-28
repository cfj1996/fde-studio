---
description: "Task list for 005 前端业务骨架识别与功能地图"
---

# Tasks: 前端业务骨架识别与功能地图

**Input**: Design documents from `specs/005-frontend-skeleton-recognition/`

**Prerequisites**: [plan.md](./plan.md)、[spec.md](./spec.md)、[research.md](./research.md)、[data-model.md](./data-model.md)、[contracts/tauri-ipc.md](./contracts/tauri-ipc.md)、[quickstart.md](./quickstart.md)

**Tests**: 宪法 §III 强制 TDD——每个用户故事先写失败测试（Red），再实现（Green），再重构。Rust 测试放在对应模块的 `tests.rs` / `tests/`，前端测试放在 `__tests__/`。

**Path 约定**：Rust 引擎 `studio/src-tauri/src/`，前端 `studio/src/`。

## Format: `[ID] [P?] [Story] Description`

- **[P]**：可并行（不同文件、无未完成依赖）
- **[Story]**：所属用户故事（US1–US6）

---

## Phase 1: Setup（共享准备）

**Purpose**: 清理行数红线、准备夹具与基准

- [X] T001 拆分 `studio/src-tauri/src/ingestion/code_repo.rs`（当前 485 行）：缓存逻辑移至 `ingestion/repo_scan_cache.rs`、单文件事实提取移至 `ingestion/repo_fact_extract.rs`，`code_repo.rs` 只保留 `CodeRepoExtractor` 编排；行为不变，`cargo test ingestion::` 全绿
- [X] T002 [P] 新建 Vue 2 后台夹具仓库 `studio/src-tauri/src/recognition/tests/fixtures/vue2_admin/`：`package.json`（含 vue-router 依赖）、`vue.config.js`（`@` 别名）、`src/main.js`、`src/router/index.js`（展开 `...marketingRouter`）、`src/router/marketingRouter.js`（`require(['@/pages/x'], resolve)` 与 `() => import()` 两种写法、一条 `/:id` 详情路由、一条 `hidden` 路由）、`src/pages/marketing/coupon/index.vue`（`<script>` 导入 `@/api/coupon`）、`src/pages/marketing/coupon/detail.vue`、`src/api/coupon.js`（对象式 `url/method`、`axios.post('/x')`、模板字符串、字符串拼接、纯变量地址各一处）、`src/api/shared.js`（被两个页面导入）、`src/unused/orphan.js`（入口不可达且含接口）、`public/lib.min.js`、`src/legacy/view.tpl`（未知扩展名含 `/legacy/url`）、`docs/coupon-design.md`、`docs/code-review/cr-1.md`、`AI_CONTEXT.md`
- [X] T003 [P] 新建基准脚本 `scripts/baseline-api-urls.sh`：对给定仓库 `src/` 做与提取器无关的全文检索（对象式 `url:` 与成员式 `.get|post|put|patch|delete(`），输出 `unique_urls=<n>` 与按目录分布；在 kp_admin 上应输出约 1088

---

## Phase 2: Foundational（阻塞所有用户故事）

**Purpose**: 表结构、领域模型、设置与覆盖文件、前端契约类型

- [X] T004 先写迁移测试 `studio/src-tauri/src/map_db/tests.rs`（新增用例）：断言新表存在、`sources.role` 默认值为 `auto` 且迁移幂等（对已有旧库执行两次不报错）——字段约束见 data-model.md `sources.role`、`file_inventory.status`、`file_inventory.extractor`、`call_sites.method`、`call_sites.style`、`call_sites.confidence`、`bsg_nodes.kind`、`bsg_nodes.title_source`、`feature_operations.relation`、`feature_operations.light_state`、`feature_operations.contract_status`、`node_knowledge_links.method`
- [X] T005 在 `studio/src-tauri/src/map_db/schema.rs` 实现迁移：新增 `sources.role` 列（检测列存在后再 `ALTER TABLE`，约束见 data-model.md `sources.role`）、新建 `file_inventory`（含 `file_inventory.status`、`file_inventory.extractor`、`file_inventory.decided_by`）、`file_imports`、`call_sites`、`bsg_nodes`（含 `bsg_nodes.permission_key`）、`bsg_edges`、`feature_operations`、`node_knowledge_links`、`recognition_reports` 及索引（data-model.md §1–§6）；若 `schema.rs` 超 500 行，将新表 DDL 移至 `map_db/schema_recognition.rs`
- [X] T006 [P] 新建 `studio/src-tauri/src/recognition/model.rs`：`CallSite`（约束见 data-model.md `call_sites.method`、`call_sites.norm_path`、`call_sites.style`、`call_sites.confidence`）、`FileImport`（`file_imports.to_file`、`file_imports.imported_names`、`file_imports.kind`）、`FileInventoryEntry`（`file_inventory.status`、`file_inventory.decided_by`）、`RouteDef`、`BsgNode`（`bsg_nodes.key`、`bsg_nodes.kind`、`bsg_nodes.parent_key`、`bsg_nodes.title_source`、`bsg_nodes.confidence`、`bsg_nodes.permission_key`）、`BsgEdge`（`bsg_edges.kind`）、`FeatureOperation`（`feature_operations.relation`、`feature_operations.light_state`、`feature_operations.contract_status`、`feature_operations.contract_fact_id`）、`RecognitionReport`（`#[serde(rename_all = "camelCase")]`）
- [X] T007 新建 `studio/src-tauri/src/recognition/store.rs`：上述实体的批量 upsert / 按 source 清理 / 查询（单事务批量写），并为 `feature_operations` 实现"每个 `op_key` 恰一条 `owned`"的写入校验（data-model.md `feature_operations.relation` 不变量）
- [X] T008 [P] 新建 `studio/src-tauri/src/recognition/overrides.rs` 与测试：读写 `.fde/structure-overrides.jsonl`（按 `key` upsert、保留未知字段）与 `.fde/recognition.json`（默认 `docExcludeGlobs` 见 research.md R9；`aliases` 目标与 `entryFiles` 拒绝 `..` 与绝对路径，见 contracts §8）
- [X] T009 [P] 新建 `studio/src-tauri/src/lang_registry/{mod.rs,types.rs}`：`LanguageId`、`ExtractorKind`（取值对应 data-model.md `file_inventory.extractor`）、`DetectDecision`、`LangRule`；`mod.rs` 仅作门面（≤ 150 行）
- [X] T010 新建 `studio/src-tauri/src/recognition/mod.rs`（门面）并在 `studio/src-tauri/src/lib.rs` 注册 `lang_registry`、`recognition` 模块（命令注册放到各用户故事任务中）
- [X] T011 [P] 新建前端契约类型 `studio/src/types/workbench/recognition.ts`（与 contracts/tauri-ipc.md 1:1），并在 `studio/src/types/workbench.ts` 导出；`sources.ts` 的 `SourceRecord` 增加 `role`、`effectiveRole`；`map.ts` 的 `MapNodeView` 增加 contracts §10 列出的可选字段
- [X] T012 [P] 新建 `studio/src/ipc/bridge/fallbackRecognition.ts`（仅测试/浏览器预览用的内存实现，返回夹具化数据），在 `studio/src/ipc/studioEngineBridge.ts` 的接口声明中加入 contracts §1–§8 的方法签名

**Checkpoint**: 表结构、模型、设置文件就绪——各用户故事可开始

---

## Phase 3: User Story 1 - 前端项目的接口不再被漏掉 (Priority: P1) 🎯 MVP

**Goal**: 语言注册表四层判定 + SFC 拆块 + 三类调用写法识别 + 未解析文件可见

**Independent Test**: 只导入夹具仓库 / kp_admin，查看 `call_sites` 唯一操作数与 `file_inventory` 统计（无需生成地图）

### Tests for User Story 1（先写，必须失败）

- [X] T013 [P] [US1] `studio/src-tauri/src/lang_registry/tests.rs`：四层判定用例——`.vue` → `sfc`；`.js` 含 JSX → `ast_tsx`；`lib.min.js`/`@generated`/超长行 → `excluded` 并给出 `reason`；`.tpl` → `text_fallback`；用户规则覆盖扩展名判定且 `decided_by = user_rule`（data-model.md `file_inventory.status`、`file_inventory.decided_by`）
- [X] T014 [P] [US1] `studio/src-tauri/src/lang_registry/tests.rs`：SFC 拆块用例——`<script lang="ts">`、`<script setup>`、模板字符串内含 `</script>` 文本不误截、行号偏移正确
- [X] T015 [P] [US1] `studio/src-tauri/src/recognition/tests/call_sites_test.rs`：对象式（含/不含 `method`）、成员式（`axios.post`、`this.$http.get`、`request.delete`）、`fetch`、模板字符串 `${}` → `{}`、字符串拼接、纯变量 → `style = dynamic`（data-model.md `call_sites.method`、`call_sites.style`、`call_sites.confidence`）
- [X] T016 [US1] `studio/src-tauri/src/recognition/tests/us1_recall_test.rs`：对夹具仓库执行索引，断言识别的唯一操作数等于夹具预期、`orphan.js` 的接口也被记录、`lib.min.js` 计入 excluded、`.tpl` 计入 text_fallback 且其 URL 以 `low` 可信度入库

### Implementation for User Story 1

- [X] T017 [P] [US1] 实现 `studio/src-tauri/src/lang_registry/detect.rs`：四层打分（research.md R1），输出 `DetectDecision`（字段约束见 data-model.md `file_inventory.status`、`file_inventory.extractor`、`file_inventory.decided_by`）
- [X] T018 [P] [US1] 实现 `studio/src-tauri/src/lang_registry/sfc.rs`：顶层块状态机拆分（research.md R2）
- [X] T019 [P] [US1] 实现 `studio/src-tauri/src/lang_registry/project_config.rs`（本故事只需 `package.json` 依赖读取与 `tsconfig/jsconfig.allowJs`）
- [X] T020 [US1] 实现 `studio/src-tauri/src/recognition/call_sites.rs`：基于 TS/TSX AST 的三类写法识别（research.md R3），记录 `enclosing_symbol_id`（字段约束见 data-model.md `call_sites.method`、`call_sites.norm_path`、`call_sites.style`、`call_sites.confidence`）
- [X] T021 [US1] 拆出 `studio/src-tauri/src/code_graph/lang_ts_imports.rs`：输出完整说明符、导入名、`kind`，供 `file_imports` 使用（字段约束见 data-model.md `file_imports.imported_names`、`file_imports.kind`）；`lang_ts.rs` 调用该模块，保持 ≤ 500 行
- [X] T022 [US1] 改 `studio/src-tauri/src/code_graph/store.rs`：以 `lang_registry::detect` 替换 `detect_ast_language`；SFC 文件先拆块再解析（行号加偏移）；同一遍历内写入 `file_inventory`、`file_imports`（`to_file` 暂留空，US2 解析）、`call_sites`；text_fallback 文件做低可信度 URL 扫描；若超 500 行，将写库逻辑移至 `code_graph/store_writes.rs`
- [X] T023 [US1] 改 `studio/src-tauri/src/ingestion/repo_fact_extract.rs`（T001 产物）：代码文件的 endpoint 事实改由 `call_sites` 生成，`title` 保留原始 `METHOD raw_url`，`payload` 含 `method/path/style/file/line`，不再在抽取阶段调用中文命名（FR-004）
- [X] T024 [US1] 新建 `studio/src-tauri/src/recognition/report.rs`：先实现 `files` 与 `callSites` 两组指标（data-model.md §6）

**Checkpoint**: 夹具仓库与 kp_admin 的接口召回可独立验证

---

## Phase 4: User Story 2 - 地图按真实业务结构展示功能页 (Priority: P1)

**Goal**: 入口 → 路由 → 业务域/模块/功能页/子页面骨架，可预览、可投影到地图

**Independent Test**: 对夹具仓库生成预览，核对功能页数、子页面归并、名称来源；应用后地图出现 L0/L1/L2

### Tests for User Story 2（先写，必须失败）

- [X] T025 [P] [US2] `studio/src-tauri/src/recognition/tests/module_resolver_test.rs`：`@/pages/x` 解析到 `.vue`、目录补 `index.*`、tsconfig `paths`、用户别名优先、`../../../etc/passwd` 与仓库外路径被拒绝
- [X] T026 [P] [US2] `studio/src-tauri/src/recognition/tests/router_scan_test.rs`：入口发现顺序（research.md R4）、展开 `...marketingRouter`、导入标识符、`concat`、环检测、`require([...], resolve)` 与 `() => import()` 组件解析、重复路由路径冲突（先注册者为准 + 记入 `duplicateConflicts` 并告警）、找不到入口时降级为 heuristic
- [X] T027 [P] [US2] `studio/src-tauri/src/recognition/tests/skeleton_test.rs`：业务域/模块/功能页推导优先级（plan.md「推导规则」表）、`/:id` 与 `hidden` 路由归并为子页面、无分组时归入目录模块且 `title_source = directory`、`<dir>/index` 路由标题作为模块名
- [X] T028 [US2] `studio/src-tauri/src/recognition/tests/us2_preview_test.rs`：`recognition_preview` 对夹具仓库返回正确树形、每个名称带 `titleSource`、无纯动词标题
- [X] T029 [P] [US2] `studio/src/components/map/__tests__/RecognitionPreviewPanel.test.tsx`：渲染域 → 模块 → 功能树、名称来源徽章、子页面折叠、确认应用调用 `recognitionApply`

### Implementation for User Story 2

- [X] T030 [P] [US2] 实现 `studio/src-tauri/src/recognition/module_resolver.rs`（research.md R5），并回填 `file_imports.to_file`（约束见 data-model.md `file_imports.to_file`）
- [X] T031 [P] [US2] 扩展 `studio/src-tauri/src/lang_registry/project_config.rs`：入口候选、`vue.config.js / vite.config` 别名提取、合并 `.fde/recognition.json` 中的 `aliases` 与 `entryFiles`
- [X] T032 [US2] 实现 `studio/src-tauri/src/recognition/route_parse.rs`：单个路由对象解析（path/name/title/meta.title/component/children/hidden/redirect）
- [X] T033 [US2] 实现 `studio/src-tauri/src/recognition/router_scan.rs`：入口 → 路由注册 → 模块展开（深度 ≤ 6、环检测、重复路由以先注册为准并计入 `duplicateConflicts` 与告警）→ `Vec<RouteDef>`，写 `report.entry` 指标
- [X] T034 [US2] 实现 `studio/src-tauri/src/recognition/skeleton.rs`：`RouteDef` → `bsg_nodes`（domain/module/feature/subpage，多仓库隔离键与校验见 data-model.md `bsg_nodes.key`、`bsg_nodes.parent_key`、`bsg_nodes.confidence`、`bsg_nodes.title_source`）
- [X] T035 [US2] 实现 `studio/src-tauri/src/recognition/pipeline.rs` 的 `preview()`：索引 → 路由 → 骨架 → 报告 → 生成 `previewId`（基于资料 digest），并补全 `report.routes`（含 `duplicateConflicts`）、`report.naming` 指标
- [X] T036 [US2] 实现 `studio/src-tauri/src/recognition/projection.rs`：BSG → `map_nodes`（L0/L1/L2，稳定 `node_id` 规则见 plan.md「稳定 ID」）、叠加 `structure-overrides.jsonl` 并同步 `bsg_nodes.permission_key`、已锁定节点冲突生成 `change_proposals`、调用 `layout_engine::run_domain_layout_core`
- [X] T037 [US2] 实现 `studio/src-tauri/src/recognition/commands.rs`：`recognition_preview`、`recognition_apply`（contracts §1–§2，含错误码），并在 `studio/src-tauri/src/lib.rs` 注册
- [X] T038 [P] [US2] 前端桥接：`studio/src/ipc/bridge/tauriClient.ts` 新增 `recognitionPreview / recognitionApply`（参数名与 contracts 1:1）
- [X] T039 [US2] 新建 `studio/src/components/map/sources/RecognitionPreviewPanel.tsx`（≤ 300 行）：树形预览 + 名称来源 + 确认应用；`AiMapGeneratorPanel.tsx` 改为调用该面板，AI 选项移入"可选：AI 精修"折叠区
- [X] T040 [US2] 改 `studio/src/components/map/stage/useMapStageController.ts`：应用后刷新视口、同步能力骨架、自动适配视野（复用既有 `fitCameraToNodes`）

**Checkpoint**: 地图按路由骨架展示中文功能页

---

## Phase 5: User Story 3 - 功能页与接口准确绑定 (Priority: P1)

**Goal**: 页面导入图 → 接口操作；共用接口单归属；未归属池

**Independent Test**: 夹具断言 + kp_admin 黄金集导出 20 个功能页样本人工核对

### Tests for User Story 3（先写，必须失败）

- [X] T041 [P] [US3] `studio/src-tauri/src/recognition/tests/binding_test.rs`：页面导入 api 文件 → 获得接口；只导入具名函数时只计入该函数体内调用点；`shared.js` 被两页使用时按调用次数 → 导入距离 → 路径字典序选主归属、另一页为 `ref`；`orphan.js` 的接口进入 `unassigned`（data-model.md `feature_operations.relation`、`feature_operations.call_count`、`feature_operations.import_distance`）
- [X] T042 [US3] `studio/src-tauri/src/recognition/tests/us3_binding_test.rs`：preview 中功能页的 `ownedOperationCount / refOperationCount`、`unassignedOperations` 与夹具预期一致；`report.binding.bindingRate` 计算正确

### Implementation for User Story 3

- [X] T043 [US3] 实现 `studio/src-tauri/src/recognition/binding.rs`（research.md R6）：BFS 深度 ≤ 4、具名导入精化（基于 `code_symbols` 行范围）、单归属、写 `feature_operations`（约束见 data-model.md `feature_operations.relation`、`feature_operations.light_state`、`feature_operations.contract_status`）与 `bsg_nodes(kind=operation)`、`bsg_edges`（约束见 data-model.md `bsg_edges.kind`）
- [X] T044 [US3] 在 `binding.rs` 中从调用处对象字面量推断 `param_skeleton_json`（`data` / `params` 的键名；data-model.md `feature_operations.param_skeleton_json`）
- [X] T045 [US3] 接入 `studio/src-tauri/src/recognition/pipeline.rs`：preview 中补全功能页接口计数、未归属列表、`report.binding`
- [X] T046 [P] [US3] 新建黄金集测试 `studio/src-tauri/src/recognition/tests/golden_kp_admin.rs`（`#[ignore]`，读取 `FDE_GOLDEN_REPO`）：断言 quickstart §3 门槛，并输出 `target/golden-kp_admin-sample.md`（随机 20 个功能页的"功能 → 接口 + 调用位置"）

**Checkpoint**: 功能 → 接口对应关系可度量、可人工核对

---

## Phase 6: User Story 4 - 资料按用途处理，噪音不进地图 (Priority: P2)

**Goal**: 资料用途、MCP 默认 tooling、业务 MCP 作为契约、文档只挂载

**Independent Test**: 夹具 + 文件系统 MCP 事实：地图中工具类与文档类节点均为 0；文档挂载到功能页

### Tests for User Story 4（先写，必须失败）

- [X] T047 [P] [US4] `studio/src-tauri/src/recognition/tests/source_role_test.rs`：`role = auto` 时按 kind 推导 `effectiveRole`（data-model.md `sources.role`）；`tooling` 资料的事实不进入 BSG；`contract` 资料事实按 `METHOD + 归一化路径`（含后缀匹配降可信度，research.md R7）把 `feature_operations.contract_status` 置为 `confirmed`
- [X] T048 [P] [US4] `studio/src-tauri/src/recognition/tests/knowledge_attach_test.rs`：`docs/coupon-design.md` 挂到优惠券功能页（`method` 见 data-model.md `node_knowledge_links.method`）；`docs/code-review/**` 与 `AI_CONTEXT.md` 被排除；文档不生成任何 `bsg_nodes`
- [X] T049 [P] [US4] `studio/src/components/map/__tests__/McpRoleSelect.test.tsx`：MCP 配置默认用途为"开发辅助工具"，切换为"业务接口来源"后调用 `sourceSetRole`

### Implementation for User Story 4

- [X] T050 [US4] 改 `studio/src-tauri/src/ingestion/types.rs` 与 `ingestion/store.rs`：`SourceRecord` 增加 `role / effectiveRole`（约束见 data-model.md `sources.role`）；新增 `source_set_role` 命令（contracts §7）于 `ingestion/commands.rs` 并注册
- [X] T051 [US4] 实现契约对齐：在 `studio/src-tauri/src/recognition/binding.rs` 之后新增 `recognition/contract_align.rs`，写 `bsg_edges`（约束见 data-model.md `bsg_edges.kind`）与 `feature_operations.contract_fact_id`（data-model.md `feature_operations.contract_fact_id`、`feature_operations.contract_status`）
- [X] T052 [US4] 实现 `studio/src-tauri/src/recognition/knowledge_attach.rs`（research.md R9），写 `node_knowledge_links`（约束见 data-model.md `node_knowledge_links.method`），补全 preview `knowledgeCount`
- [X] T053 [US4] 实现 `recognition_settings_get / recognition_settings_set` 命令于 `studio/src-tauri/src/recognition/commands.rs`（contracts §8）
- [X] T054 [P] [US4] 改 `studio/src/components/map/sources/McpConfigTab.tsx`（保持 ≤ 400 行，必要时拆 `McpRoleSelect.tsx`）与 `SourceRecordCard.tsx`：用途选择与徽章；桥接 `sourceSetRole / recognitionSettingsGet / recognitionSettingsSet`
- [X] T054b [P] [US4] 新建 `studio/src/components/map/sources/RecognitionSettingsModal.tsx`（≤ 300 行）与单测 `studio/src/components/map/__tests__/RecognitionSettingsModal.test.tsx`：可视化编辑 `docExcludeGlobs`、`langRules`、`aliases` 并调用 `recognitionSettingsSet` 保存，挂载到资料抽屉头部按钮

**Checkpoint**: 噪音资料不进地图，文档以"相关资料"出现

---

## Phase 7: User Story 5 - 卡片展示契约状态、权限 key 与点亮进度 (Priority: P2)

**Goal**: 功能卡统计、接口级点亮门禁、权限 key、发布展开

**Independent Test**: 写操作接口在草稿契约下点亮被拒；权限 key 重开项目保留；发布选中功能页展开为已点亮接口

### Tests for User Story 5（先写，必须失败）

- [X] T055 [P] [US5] `studio/src-tauri/src/recognition/tests/operation_light_test.rs`：只读 + draft → 允许并返回 `warning`；写操作 + draft → `OPERATION_CONTRACT_REQUIRED`；`ref` 关系 → `OPERATION_NOT_OWNED`；功能页汇总规则（data-model.md §8 与 `feature_operations.light_state`）
- [X] T056 [P] [US5] `studio/src-tauri/src/recognition/tests/permission_key_test.rs`：合法字符与长度校验（contracts §5）、写入 overrides 并锁定、重新识别后保留
- [X] T057 [P] [US5] `studio/src-tauri/src/subset_packager/tests.rs`（新增用例）：选中功能页 `node_id` 时展开为其自有且已点亮的接口能力 ID，响应含 `expandedFrom`（contracts §9）
- [X] T058 [P] [US5] `studio/src/components/map/__tests__/FeatureCardAndInspector.test.tsx`：功能卡显示"N 个接口 · 已点亮 M · 契约 K · 资料 R"；检查器接口列表、点亮开关、警告与错误提示、权限 key 编辑、相关资料列表

### Implementation for User Story 5

- [X] T059 [US5] 改 `studio/src-tauri/src/map_db/lighting.rs`：新增接口操作级门禁函数（写操作需 `contract_status = confirmed`）；新增 `recognition/operation_light.rs` 实现 `operation_set_light`（约束见 data-model.md `feature_operations.light_state`）与功能页汇总回写 `map_nodes.light_state / lit_child_count / total_child_count`
- [X] T060 [US5] 实现 `feature_get_detail`、`feature_update_permission_key`（同步写 `structure-overrides.jsonl` 与 `bsg_nodes.permission_key`）、`operation_set_light` 命令于 `studio/src-tauri/src/recognition/commands.rs`（contracts §4–§6），超 500 行时拆 `commands_feature.rs`
- [X] T061 [US5] 先拆分子模块 `studio/src-tauri/src/map_db/viewport_enrich.rs`（因 `map_db/viewport.rs` 已 497 行，严守宪法 §VI ≤ 500 行红线），通过单次 SQLite 批量查询为可见节点补齐 contracts §10 统计字段与 `bsg_nodes.permission_key`（零磁盘 IO、避免逐节点 N+1，5 万节点基准不退化）
- [X] T062 [US5] 改 `studio/src-tauri/src/subset_packager/closure.rs` 与 `archive.rs`：功能页展开为接口能力 ID，每个接口操作生成能力 YAML（能力 ID = 功能页 `node_id` + 操作 slug）
- [X] T063 [P] [US5] 前端桥接 `featureGetDetail / featureUpdatePermissionKey / operationSetLight`（`tauriClient.ts`、`fallbackRecognition.ts`）
- [X] T064 [P] [US5] 新建 `studio/src/components/map/inspector/FeatureOperationsSection.tsx`、`PermissionKeyField.tsx`、`KnowledgeSection.tsx`（各 ≤ 300 行）
- [X] T065 [US5] 改 `studio/src/components/map/NodeInspectorDrawer.tsx`（保持 ≤ 300 行）挂载三段；改 `studio/src/components/map/pixi/MapNodeCard.tsx` 显示功能卡统计（必要时拆出 `FeatureCardFooter.tsx`）
- [X] T066 [US5] 改 `studio/src/components/release/SubsetReleaseModal.tsx`：以功能页为选择单位，展示展开后的接口清单

**Checkpoint**: 前端结构 + 后端契约的分工在界面可见，写入安全有门禁

---

## Phase 8: User Story 6 - 旧项目重建地图且不丢人工修改 (Priority: P3)

**Goal**: 一键重建、标识稳定、旧算法收敛

**Independent Test**: jbz 项目改名一个节点后重建：该节点保留并有提案；重复导入 ID 不变

### Tests for User Story 6（先写，必须失败）

- [X] T067 [P] [US6] `studio/src-tauri/src/recognition/tests/rebuild_test.rs`：旧算法生成 24 个节点、其中 1 个人工改名 → 重建后 23 个被替换、人工节点保留并生成 1 条提案；连续两次识别 `node_id` 集合完全一致（SC-006）
- [X] T068 [P] [US6] `studio/src-tauri/src/diff_engine/tests.rs` 与 `studio/src-tauri/src/llm/tests.rs`（调整用例）：含代码仓库的项目调用 `map_generate_or_diff(initialize)` / `map_plan_with_ai(deterministic_only)` 时结果与 `recognition_apply` 一致；纯 OpenAPI 项目仍走 tags 兜底
- [X] T068b [P] [US6] `studio/src-tauri/src/recognition/tests/ai_patch_test.rs`（TDD 先写失败测试，覆盖 FR-018）：合法 `rename / merge / move / describe` 补丁生效且 `title_source = ai`，引用不存在 `key` 的虚构补丁被外键防幻觉拦截拒绝

### Implementation for User Story 6

- [X] T069 [US6] 实现 `pipeline::rebuild()` 与 `map_rebuild` 命令（contracts §3）于 `studio/src-tauri/src/recognition/{pipeline.rs,commands.rs}`
- [X] T070 [US6] 改 `studio/src-tauri/src/diff_engine/init.rs` 与 `studio/src-tauri/src/llm/deterministic_plan.rs`、`llm/map_planner.rs`：代码仓库分支委托 `recognition::pipeline`；删除不再使用的 URL 第一段切桶逻辑（research.md R11）
- [X] T071 [US6] AI 精修补丁（可选开关）：新增 `studio/src-tauri/src/recognition/ai_patch.rs`，按业务域分批发送压缩骨架，只接受 `rename / merge / move / describe` 且所有 `key` 必须存在于 `bsg_nodes`（FR-018），`title_source = ai`
- [X] T072 [P] [US6] 前端：`studio/src/components/map/MapSideMenu.tsx` 增加「重建地图」（二次确认 + 结果提示），桥接 `mapRebuild`

**Checkpoint**: 旧项目可平滑迁移，三套算法收敛为一条流水线

---

## Phase 9: Polish & Cross-Cutting

- [X] T073 [P] 新建 `studio/src/components/map/sources/RecognitionReportPanel.tsx`：展示 data-model.md §6 全部指标与"未解析文件按类型"列表，挂在预览页与侧边菜单
- [X] T074 [P] 契约对齐测试 `studio/src/__tests__/recognitionContract.test.ts`：用 Rust 侧导出的 JSON 样例校验 TS 类型字段名 1:1
- [X] T075 运行 kp_admin 黄金集（quickstart §3），把实测指标写入 `specs/005-frontend-skeleton-recognition/quickstart.md` 末尾"实测记录"；人工核对 20 个样本并记录准确率
- [X] T076 性能核验：kp_admin 首次 ≤ 60s、增量 ≤ 10s；`map_db::tests::bench_50k_nodes` 不退化
- [X] T077 门禁：`bash scripts/check-file-size.sh --changed`、`cargo test && cargo check --all-targets`、`npm test && npm run build` 全绿

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)** → **Foundational (Phase 2)** → 用户故事
- **US1**（接口召回）是 US2–US6 的数据前提
- **US2**（路由骨架）依赖 US1 的 `file_imports`；**US3**（绑定）依赖 US1 + US2
- **US4**（资料用途）依赖 US3 的 `feature_operations`（契约对齐写入其上）；文档挂载只依赖 US2
- **US5**（卡片/点亮/发布）依赖 US3，契约状态依赖 US4
- **US6**（重建/收敛）依赖 US2 的 projection 与 US3 的绑定
- **Polish** 依赖所有故事

### Story 完成顺序

```mermaid
flowchart LR
  S["Setup + Foundational"] --> U1["US1 接口召回"]
  U1 --> U2["US2 路由骨架"]
  U2 --> U3["US3 功能-接口绑定"]
  U3 --> U4["US4 资料用途"]
  U3 --> U5["US5 卡片/点亮/发布"]
  U4 --> U5
  U3 --> U6["US6 重建/收敛"]
  U5 --> P["Polish"]
  U6 --> P
```

### Within Each User Story

- 测试先写且必须失败 → 模型/存储 → 领域服务 → 命令 → 前端
- 每个故事结束运行该故事测试 + 行数门禁

## Parallel Opportunities

- **Phase 1**：T002、T003 并行（T001 与之无文件冲突，也可并行）
- **Phase 2**：T006、T008、T009、T011、T012 并行；T005 → T007 串行
- **US1**：测试 T013–T015 并行；实现 T017、T018、T019 并行，随后 T020 → T021 → T022 → T023 → T024
- **US2**：测试 T025–T027、T029 并行；实现 T030、T031 并行，T038 可与 Rust 侧并行
- **US4**：T047–T049 并行；T054 前端与 Rust 侧并行
- **US5**：T055–T058 并行；T063、T064 前端并行

### Parallel Example: User Story 1

```text
并行启动测试：
  T013 lang_registry 四层判定测试
  T014 SFC 拆块测试
  T015 调用写法测试
并行启动实现：
  T017 detect.rs
  T018 sfc.rs
  T019 project_config.rs（依赖读取部分）
```

## Implementation Strategy

### MVP（US1 + US2 + US3）

1. 完成 Phase 1–2
2. US1：在 kp_admin 上把接口召回做到 ≥ 95%（先验证 `scripts/baseline-api-urls.sh` 基准）
3. US2：路由骨架上图，中文功能页名来自路由标题
4. US3：功能 → 接口绑定，导出 20 个样本请用户人工核对
5. **停下验收**：用户确认地图"看得懂、对得上"后再进入 US4–US6

### Incremental Delivery

- US4（去噪 + 文档挂载）→ US5（卡片统计 + 点亮门禁 + 发布展开）→ US6（重建 + 收敛 + AI 精修）
- 每个故事独立可测、独立可提交

## Notes

- 每个任务完成后运行对应模块测试；每个故事结束运行行数门禁
- 只读使用 `/Users/cfj/projects/kp_admin`，任何任务不得修改该仓库
- 不自动启动蜂群模式
