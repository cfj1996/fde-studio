# Implementation Plan: FDE Studio 双入口工作台、全屏能力地图与企业知识库重构

**Branch**: `004-studio-map-workbench` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

**Note**: This plan is produced by `/speckit-plan` based on [spec.md](./spec.md), [research.md](./research.md), [data-model.md](./data-model.md), and the approved product design [docs/fde-studio-product-redesign.md](../../docs/fde-studio-product-redesign.md).

---

## Summary

将 `studio/`（FDE Studio 桌面研发台）从现有的“固定三栏 YAML IDE + 目录启动页”重构为面向大型企业平台交付的**产品级双入口工作台**：
1. **租户隔离双一级入口**：以公司租户（`tenant_id`）为物理隔离根，提供 **`项目管理`**（卡片网格 + 新增/二次打开/导入历史包）与 **`公司知识库`**（租户级全局规则、权限隔离、强制红线/默认指引覆盖策略、草稿审核与影响分析）两大入口。
2. **100% 全屏万级节点能力地图主舞台**：点进项目即进入全屏无边框画布（空项目呈现居中引导态），通过左上角 **`☰` 悬浮侧边菜单** 与角落轻胶囊按需唤起资料源、Pack 知识库、变更提案、版本历史、AI 助手、试跑与发布；底层采用 **PixiJS v8（WebGL2 + 视口剔除 + L0/L1/L2 语义 LOD + React 微浮层）** 搭配 **Rust SQLite（WAL + R-Tree 空间索引 + FTS5 全文检索）+ 内容寻址 Blobs + Git 双轨持久化**，原生支撑 **50,000+ 节点 / 200,000+ 接口事实** 稳定 60 FPS。
3. **全模态资料管道 → 逐个点亮 → Rust 原生按子集裁剪打包（零外部 CLI 依赖）**：依托 Tauri Rust 原生多线程高性能引擎承接全部重计算（SQLite 空间/全文索引、全模态后台抽取、分治自动布局、3-Way Diff 冲突检测、最小依赖闭包裁剪 + 5 项硬门禁 + `.fdepack.tar.gz` 原生打包），开箱即用，无需独立 CLI。

---

## Technical Context

**Language/Version**:
- Studio 前端：TypeScript 5.7 + React 19 + Vite 6.1
- Studio 桌面原生高性能核心：Rust 1.100（2021 edition，位于 `~/.cargo/bin`）+ Tauri 2（承载超大地图空间数据、布局计算、全模态抽取、3-Way Diff 与原生裁剪打包，零外部 CLI 依赖）
- Hub 控制面：Go 1.25+（本机 Go 1.27.5）

**Primary Dependencies**:
- Studio 前端：`pixi.js` v8（WebGL2/WebGPU 2D 万级节点渲染引擎）、`@tauri-apps/api` ^2.2.0、`@fde-studio/ui`（复用 FDE View 托管页渲染壳）
- Studio Rust 侧：`rusqlite`（`bundled` + `modern_sqlite`，内置 WAL、R-Tree 2D 空间索引、FTS5 全文检索）、`ignore`（`.gitignore` 感知高速遍历）、`serde` / `serde_json` / `serde_yaml`、`sha2`、`flate2` / `tar`、`reqwest`（Phase 2 增加 `tree-sitter` 多语言 grammar 插件与 PDF/Office 解析 crate）
- Hub 后端：`pgx/v5`、`google/cel-go`、`gopkg.in/yaml.v3`（全部复用既有依赖，零新增重型外部中间件，不改动独立 CLI）

**Storage**:
- Studio 本地热库：项目级 `.fde/index.sqlite`（WAL + R-Tree + FTS5，`.gitignore` 忽略，可随时重建）+ `.fde/blobs/<sha256>`（媒体/大文件原件）+ 租户级 `~/.fde-studio/tenants/<tenant_id>/`
- Studio 协作层（进 Git）：标准多文件 `BusinessPack`（`pack.yaml`、`capabilities/*.yaml`、`knowledge/*.md`、`surfaces/*.yaml`）+ `.fde/workspace.json` + `.fde/overrides/<domain>.jsonl` + `.fde/releases.json`
- Hub 持久化：PostgreSQL `fde_hub`（幂等迁移 `004_global_kb_drafts_and_policy.sql` 扩展 `rule_documents` 并新增 `rule_document_drafts`）

**Testing**:
- Studio 前端：`vitest` + `@testing-library/react`（通过纯 TS 核心 `mapViewportEngine.ts` 与无头适配层验证视口剔除、LOD 切换、四态点亮与交互流）
- Studio Rust：`PATH="$HOME/.cargo/bin:$PATH" cargo test`（验证 SQLite 仅 L2 R-Tree 50,000 节点压测 `< 2ms`、L0/L1 `< 0.5ms`、FTS5 检索 `< 10ms`、双轨持久化内联快照恢复、多线程异步抽取、3-Way Diff 锁定不覆盖、原生裁剪打包与 5 项硬门禁）
- Hub Go：`go test ./...`（验证 `GlobalKBRefs` 装包校验、公司知识库草稿权限边界 `401/403/409`/跨租户 IDOR 及 PG 幂等迁移）

**Target Platform**: macOS / Windows / Linux 桌面客户端（Tauri 2），同时保持 Vite Web 预览与单元测试可运行；Hub 运行于 Linux/Docker PostgreSQL 环境。

**Project Type**: 跨端原生高性能桌面工作台（Tauri Rust 重计算核心 + React/PixiJS v8 前端）+ Go Hub 控制面服务。

**Performance Goals**:
- 50,000 节点 / 100,000 边 / 200,000 事实项目首屏加载 `< 500ms`（目标 `< 100ms`），平移缩放稳定 `≥ 60 FPS`，前端内存 `< 250MB`
- SQLite R-Tree 视口查询 P95 `< 2ms`，FTS5 `⌘K` 全局检索 P95 `< 10ms`
- 10,000 文件代码仓增量 `git diff` 扫描 `< 5s`

**Constraints**:
- 离线可用（无网络可打开 5 万节点项目、编辑地图、查离线公司知识快照、跑 Rust 原生校验/裁剪打包与本地仿真，零外部 CLI 依赖）
- 严禁生产环境写操作（保留 Rust + 前端双重 `prod_domain_blocklist` 物理锁）
- 零明文凭证（`fdetok_*` 与 Refresh Token 不落明文文件；`.fde-local.json` 绝不进包）
- 与现有 `BusinessPack`、`003-studio-auth`、Hub `admin-console` 热更机制 100% 向后兼容

**Scale/Scope**:
- 支撑单项目 50,000+ 地图节点与 200,000+ 资料事实
- **分层交付切面（评审 R7 收敛）**：将 Phase 1 切分为 3 个独立可验收垂直切面——**Slice 1A**（修复既有 4 个英文文案红测 + Hub `AdminPrincipal.TenantID` & 公司知识库草稿审批 + Rust 原生 SQLite 仅 L2 R-Tree/FTS5 5 万节点底座 & 原生裁剪打包引擎）、**Slice 1B**（多公司凭证键升级 + 双一级入口 + 100% 全屏 PixiJS v8 地图与中文纹理 LRU + 四态逐个点亮 + 复用 L3 精编与试跑）、**Slice 1C**（Rust 全模态异步资料抽取管道 + 地图初始化 + 3-Way Diff 冲突裁决 + 发布面板与版本历史回溯）。

---

## Constitution Check

*GATE: Evaluated before Phase 0 and re-checked post Phase 1 design.*

| 宪法条款 | 核查结果 | 说明与落地方案 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | 严格维持五端边界：`studio/` 仅负责本地研发台与只读/提交交互；`hub/` 负责租户级公司知识库持久化与审核；不跨 `fde_ops` 与 `fde_hub` 共享表；Hub Go 改动严守 `model → repository → service → http` 分层。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | Hub 新增的公司知识库草稿与扩展字段必须同时实现 `PostgresKnowledgeStore` 与幂等 SQL 迁移 `004_global_kb_drafts_and_policy.sql`；`InMemoryKnowledgeStore` 仅用于 Go 单元测试；Tauri 桌面运行态强制使用真实 SQLite（`.fde/index.sqlite`），前端内存适配器仅用于纯浏览器预览与 Vitest 单测。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 已完成 [spec.md](./spec.md) Given/When/Then 场景、[data-model.md](./data-model.md) 与 [contracts/](./contracts/) 契约定义；实施阶段严格按 `tasks.md` 执行 Red → Green → Refactor。 |
| **IV. 安全红线** | ✅ PASS | 复用 `003-studio-auth` 凭证体系，零明文存储；Hub 新增 `/control/v1/knowledge/drafts*` 与 `/impact` 均纳入 `401` 未认证、`403/404` 跨租户与 `fde_developer` 越权审批拦截测试；保留本地生产写物理锁与 `secret-scan` 门禁。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | Studio 引用静态资源（如 `icon.svg`）统一改为 `` `${import.meta.env.BASE_URL}icon.svg` ``（修复现存 [ProjectLauncher.tsx](../../studio/src/components/shell/ProjectLauncher.tsx) 硬编码 `/icon.svg` 的遗留问题）；中台若联动审批草稿沿用 `antd` + `zhCN`。 |

**Post-Phase 1 Gate Re-check**: 全部 5 项宪法门禁通过，无未豁免违规项。

---

## Project Structure

### Documentation (this feature)

```text
specs/004-studio-map-workbench/
├── plan.md                         # 本实施计划
├── research.md                     # Phase 0 技术调研与选型定案
├── data-model.md                   # SQLite / Git 双轨 / Hub PG 数据模型
├── quickstart.md                   # 端到端验证与 50k 节点压测指南
├── contracts/
│   ├── tauri-ipc.md                # Tauri Rust 原生引擎 ↔ 前端 IPC 契约
│   └── hub-kb-api.md               # Hub 多租户公司知识库与草稿审批 API 契约
└── checklists/
    └── requirements.md             # 规格质量校验清单（16/16 已通过）
```

### Source Code (repository root)

```text
infra/db/migrations/
└── 004_global_kb_drafts_and_policy.sql   # [NEW] Hub PG 幂等迁移：rule_documents 扩展 + rule_document_drafts

hub/
└── internal/
    ├── pack/
    │   ├── types.go                      # [MOD] 新增 GlobalKBRef / BusinessPack.GlobalKBRefs
    │   └── loader.go                     # [MOD] 兼容 global:// & pack:// source_doc_ref 装包校验
    ├── control/
    │   ├── knowledge.go                  # [MOD] 扩展 RuleDocument(tenant_id/scope/category/override_policy) + RuleDocumentDraft + Impact（强制按 tenant_id 隔离）
    │   ├── api.go                        # [MOD] AdminPrincipal 增补 TenantID（透传自复合认证器）+ 注册 /control/v1/knowledge/drafts* 与 /docs/{id}/impact 路由
    │   └── knowledge_drafts_test.go      # [NEW] 401/403/409/跨租户 IDOR/同 doc_id 多租户隔离/审批流 TDD 单测
    └── storage/
        ├── postgres_schema.sql           # [MOD] 同步最新 DDL
        └── postgres_store.go             # [MOD] 实现草稿表与新字段真实 PG 读写

studio/
├── package.json                          # [MOD] 引入 pixi.js ^8
├── src-tauri/
│   ├── Cargo.toml                        # [MOD] 引入 rusqlite(bundled+modern_sqlite), ignore, tar
│   └── src/
│       ├── lib.rs                        # [MOD] 注册工作区/地图/资料/提案/原生裁剪打包 Tauri 命令
│       ├── workspace_store.rs            # [NEW] 租户隔离项目索引 + .fde/workspace.json & overrides & releases 读写
│       ├── map_db.rs                     # [NEW] SQLite WAL + 仅 L2 R-Tree + FTS5 初始化、视口查询、节点变更与 50k 基准单测
│       ├── layout_engine.rs              # [NEW] L0/L1/L2 分治增量自动布局器（域内局部坐标）
│       ├── ingestion/
│       │   ├── mod.rs                    # [NEW] 可插拔 SourceExtractor trait + 多线程后台异步作业队列 + BlobStore
│       │   ├── openapi.rs                # [NEW] OpenAPI/Swagger 流式确定性抽取
│       │   ├── docs.rs                   # [NEW] Markdown / PDF（Phase 2 扩展 Word/Excel）文档切片抽取
│       │   ├── code_repo.rs              # [NEW] 全语言代码仓库增量遍历与抽取插件框架
│       │   └── image_blob.rs             # [NEW] 图片内容寻址存储、缩略图与多模态适配接口
│       ├── diff_engine.rs                # [NEW] 3-Way Diff 增量比对 + locked_fields 冲突检测与裁决落盘
│       ├── subset_packager.rs            # [NEW] Rust 原生最小依赖闭包裁剪、5 项硬门禁校验与 .fdepack.tar.gz 打包（零 CLI 依赖）
│       └── archive_preview.rs            # [NEW] .fdepack.tar.gz 只读预览与 Fork 新项目解包
└── src/
    ├── App.tsx                           # [MOD] 重构为租户壳 + 双一级入口（项目管理 / 公司知识库）+ 全屏项目地图路由
    ├── auth/
    │   └── studioAuth.ts                 # [MOD] CredentialStore key 升级为 (hubUrl, tenantId) 防止同 Hub 多租户串 Token
    ├── ipc/
    │   └── studioEngineBridge.ts         # [NEW] Tauri IPC 统一封装 + 浏览器预览/Vitest 适配层
    ├── types/
    │   ├── packContract.ts               # [MOD] 新增 GlobalKBRef 等对齐类型
    │   └── workbench.ts                  # [NEW] 项目卡片、地图视口、LOD、点亮状态、资料源、变更提案类型
    ├── state/
    │   ├── tenantStore.ts                # [NEW] 公司租户上下文隔离与切换清理
    │   ├── mapViewportEngine.ts          # [NEW] 纯 TS 视口变换/LOD/命中测试/框选状态机（Vitest 无 GPU 100% 实测）
    │   └── mapViewportStore.ts           # [NEW] 视口 LRU 瓦片缓存、中文文字纹理 LRU、选区与筛选状态
    ├── components/
    │   ├── shell/
    │   │   ├── TopEntryShell.tsx         # [NEW] 双一级入口顶栏（公司切换 / 项目管理 / 公司知识库 / 设置）
    │   │   ├── ProjectGridPage.tsx       # [NEW] 项目管理卡片网格（新增项目卡 / 搜索筛选 / 导入地图包）
    │   │   ├── CreateProjectModal.tsx    # [NEW] 新建空白或标杆模板项目弹窗
    │   │   └── GlobalSearchModal.tsx     # [NEW] ⌘K SQLite FTS5 毫秒级全局搜索与跳转
    │   ├── map/
    │   │   ├── FullscreenMapStage.tsx    # [NEW] 100% 全屏超大地图舞台（空态引导 + 四角悬浮胶囊）
    │   │   ├── PixiMapCanvas.tsx         # [NEW] PixiJS v8 WebGL2 渲染器 + L0/L1/L2 语义 LOD + 视口剔除
    │   │   ├── MapNodeMicroOverlay.tsx   # [NEW] 仅选中/悬停节点叠加的轻量 React 交互浮层
    │   │   ├── MapSideMenu.tsx           # [NEW] 左上角 ☰ 悬浮侧边菜单
    │   │   ├── NodeInspectorDrawer.tsx   # [NEW] 单击节点右侧轻量抽屉（点亮清单 + 溯源 + 就地试跑 + 进 L3）
    │   │   ├── UnmappedFactsTray.tsx     # [NEW] 左下角分页「未归类资料池」与拖拽归并
    │   │   └── SourcesDrawer.tsx         # [NEW] 全模态资料源管理、后台进度与地图初始化/同步入口
    │   ├── diff/
    │   │   └── ChangeProposalsDrawer.tsx # [NEW] ⚡ 3-Way Diff 变更提案审核与锁定冲突并排裁决
    │   ├── release/
    │   │   ├── SubsetReleaseModal.tsx    # [NEW] 按已点亮子集裁剪预览、5 项门禁检查与打包发布
    │   │   └── VersionHistoryDrawer.tsx  # [NEW] 双层版本历史（草稿快照 + 正式版本预览/对比/回滚）
    │   ├── kb/
    │   │   ├── GlobalKnowledgePage.tsx   # [NEW] 一级入口 2「公司知识库」（目录/编辑/红线策略/影响范围/草稿审发）
    │   │   └── PackKnowledgeDrawer.tsx   # [NEW] 项目专属知识管理 + 一键提升至公司知识库
    │   ├── editor/                       # [REUSE] CapabilityNodeEditor 等全部复用为 L3 全屏精编视图
    │   └── simulator/                    # [REUSE] MultiTierSimulator + LocalOverrideModal 复用为就地/全局试跑抽屉
    └── utils/
        └── lightingEvaluator.ts          # [NEW] 前端实时点亮 6 项硬门槛校验（与 Rust 侧规则 1:1 对齐）
```

**Structure Decision**: 延续本仓库既有 Monorepo 多端布局（`hub/` + `infra/db/migrations/` + `studio/`），不新增独立后端服务；将万级节点空间索引与全模态抽取下沉到 `studio/src-tauri/` Rust 原生引擎，前端采用 PixiJS v8 + React 混合画布，深度复用现有 L3 节点编辑器与本地仿真器组件。

---

## Complexity Tracking

| Architectural Decision | Why Needed | Simpler Alternative Rejected Because |
| :--- | :--- | :--- |
| **PixiJS v8 WebGL2 + React 微浮层混合画布** | 业务平台存在 10,000–50,000+ 功能节点与 100,000+ 边，需保障 60 FPS 平移缩放与 < 250MB 内存（`SC-002`） | React Flow / 纯 DOM-SVG 在超过 2,000 节点时重排卡死，无法达到验收指标 |
| **Rust 本地 SQLite（WAL+R-Tree+FTS5）+ Git 双轨持久化** | 既需要 `< 2ms` 视口查询与 `< 10ms` 20 万事实搜索，又必须避免把数万机器生成节点塞爆团队 Git 仓库（`FR-018`、`SC-003`） | 单文件大 JSON 全量加载会触发启动数秒卡顿、OOM 与不可读的巨型 Git Diff |
| **Hub 增量扩展 `rule_document_drafts` 审批流** | 落实定案 D2 权限边界：普通 `fde_developer` 仅可提草稿、仅管理员可定版/热更，且符合宪法原则 II 禁止静默降级内存 | 直接开放 `PUT /knowledge/docs/{id}` 给开发者会绕过合规红线审批，引入越权风险 |
