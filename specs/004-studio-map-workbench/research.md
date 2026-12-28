# Phase 0 Research: FDE Studio 双入口工作台、万级能力地图引擎与双层知识库

**Feature**: `004-studio-map-workbench`  
**Date**: 2026-12-28  
**Input Spec**: [spec.md](./spec.md)

---

## R1. 超大规模能力地图渲染引擎选型（50,000+ 节点 / 100,000+ 边）

- **Decision**: 采用 **PixiJS v8（WebGL2 / WebGPU 2D 引擎）+ 视口剔除 + 4 级语义 LOD + 视口级中文 Canvas 纹理 LRU 缓存 + React Micro-Overlay**，并将视口状态机、坐标变换、命中测试、LOD 判定与点亮校验抽离到纯 TypeScript 核心模块（`mapViewportEngine.ts`），PixiJS 仅作为薄渲染壳。
- **Rationale**:
  1. 单个大型企业平台可达 **10,000–50,000+ 节点与 100,000+ 边**，任何把每个节点渲染成 DOM 元素或 SVG `<g>` 的方案在超过 1,500–2,000 可见节点时就会遭遇浏览器回流/重排与 React Reconcile 瓶颈（帧率跌破 10 FPS）。
  2. PixiJS v8 支持 WebGL2 批处理绘制，配合后端 R-Tree 视口裁剪，单帧实际提交 GPU 的图元通常仅数百个，轻松稳定 **≥ 60 FPS**。
  3. **中文与 Retina 清晰度防坑（评审 R6 修正）**：常用汉字超 6,000 字，**严禁预打包静态中文 BitmapFont 图集**（否则显存暴涨百 MB）；改为仅对当前视口可见的 ~100–300 个节点按需生成高 DPI Canvas 文字纹理并由 LRU 缓存回收（显存 `< 15MB`），且绑定 `devicePixelRatio` 防缩放模糊。
  4. 仅对当前「选中 / 悬停」的 1~3 个节点叠加轻量 React DOM 浮层（用于拖拽连线句柄、快捷状态按钮、右键菜单），兼顾 GPU 极限吞吐与 React 精致交互体验。
  5. 将地图交互状态机抽离为纯 TS 模块后，Vitest（`jsdom` 无 GPU 环境）可 100% 实测覆盖视口剔除、LOD 切换、命中测试与点亮状态机。
- **Alternatives Considered**:
  - **React Flow (`@xyflow/react`)**: 开发快、生态好，但本质基于 HTML DOM + SVG 边，5 万节点下内存与 DOM 节点数失控，无法满足 `SC-002`（50k 节点 60fps、< 250MB 内存）。
  - **手写原生 Canvas2D**: 性能优于 DOM，但缺少开箱即用的 WebGL 批处理、高 DPI 文字图集与指针命中检测，研发维护成本高于 PixiJS v8。
  - **Deck.gl / Sigma.js**: 偏向 GIS/纯力导向图可视化，自定义交互式业务卡片、端口连线与层级域容器不如 PixiJS v8 灵活。

---

## R2. 本地万级节点与二十万事实存储架构（查询性能 vs Git 协作友好）

- **Decision**: 在 Tauri Rust 侧引入嵌入式 **SQLite（`rusqlite`，启用 `bundled` + `WAL` + `R-Tree` + `FTS5`）** 作为本地高性能热索引库（`.fde/index.sqlite`，不进 Git），搭配 **内容寻址大文件存储**（`.fde/blobs/<sha256>`）与 **Git 友好双轨持久化**（`.fde/workspace.json` + `.fde/overrides/<domain>.jsonl` + 标准多文件 `BusinessPack` YAML）。
- **Rationale**:
  1. 若把 5 万节点和 20 万事实塞进单个 JSON 文件，每次保存与打开都会触发数十至数百 MB 序列化/反序列化，直接破坏 `SC-002`（首屏 < 0.5s）和 Git Diff 可读性。
  2. SQLite 原生内置 **2D R-Tree 空间索引**（视口矩形查询 `< 2ms`）与 **FTS5 全文索引**（`⌘K` 搜索 5 万节点 + 20 万事实 `< 10ms`），且通过 `rusqlite` `bundled` 特性静态编译进 Tauri 二进制，跨 macOS/Windows/Linux 零系统依赖。
  3. **双轨分离保证 Git 仓库永远干净，且换机不断链（评审 R5 修正）**：海量机器扫描的原始事实和未点亮自动坐标留在本地 `.fde/index.sqlite`；`.fde/workspace.json` 严禁写入个人绝对路径（仅存相对路径 / Git Remote + 分支 / 逻辑别名，本机路径映射放 `.fde-local.json`）；`.fde/overrides/<domain>.jsonl` 对人工编辑过或已点亮的节点**内联保存最小 `source_fact` 摘要快照**；已精编/已点亮能力按 1 能力 1 文件落盘至标准 `capabilities/<id>.yaml`。团队成员换机拉取后即使尚未配置本地代码仓库，已精编/已点亮地图依然 100% 完整可读、可改、可打包（满足 `FR-018`、`SC-007`）。
  4. **桌面与开发态统一**：本机已就绪 `rustc 1.100.0` / `cargo 1.100.0`（位于 `~/.cargo/bin`），Tauri Rust 原生引擎直接作为桌面生产单一权威真源；非 Tauri 纯浏览器预览显式标示“浏览器预览模式”，避免与生产引擎分裂双写。
- **Alternatives Considered**:
  - **纯 JSON / YAML 文件全量存储**: 超过 2,000 节点即加载缓慢、Git 冲突灾难。
  - **前端 IndexedDB**: 运行在 WebView 线程中，无法直接高效读取本地代码仓库/大文件，也缺少原生 R-Tree 与多线程 Rust 异步写入优势。
  - **独立嵌入式图数据库（CozoDB / Kuzu）**: 体积大、跨平台编译链路复杂、生态成熟度不及 SQLite。

---

## R3. 全模态可插拔资料抽取管道与后台异步调度

- **Decision**: 在 Rust 侧构建统一的 **`SourceExtractor` 插件注册表 + 多线程后台任务调度器（`IngestionJobRunner`）**，所有资料源统一产出标准化 `SourceFact` 并写入 SQLite：
  - **Phase 1 首批内置抽取器**：OpenAPI 3 / Swagger 2（流式确定性解析，复用并对齐现有 `openapiImporter` 规则）、研发态 MCP Server（`tools/list` / `resources/list`）、Markdown / PDF 文档切片、Pack 知识库与公司全局知识库引用。
  - **Phase 2 扩展抽取器（复用同一插件接口）**：全语言代码仓库（`ignore` crate `.gitignore` 感知遍历 + `git diff` / SHA-256 增量过滤 + Tree-sitter 多语言 AST 规则插件：Java / Go / TS / JS / Python / PHP / C# / Protobuf / GraphQL）、Word (`.docx`) / Excel (`.xlsx`) 文档解析器、图片多模态视觉提取器（`.fde/blobs/<sha256>` 原图存储 + 缩略图 + 脱敏后调用 VLM/企业网关产出 `visual_flow` / `ui_form_hint`）。
- **Rationale**:
  1. 架构从第一天即按全模态统一抽象（`SourceKind` / `SourceFact` / `BlobStore` / 异步 Job 状态机），Phase 1 与 Phase 2 零返工。
  2. 抽取全在 Rust 后台线程执行，通过 Tauri Event 推送进度（`ingestion://progress`），支持暂停/取消/断点续传，前端画布永远零阻塞。
  3. 确定性抽取与 AI 语义归并严格解耦：先按目录/URL 前缀/Tag 确定性预分桶（20~50 条/桶），再并发分桶归并；落库前强校验所有 AI 引用的 `fact_id` 必须真实存在，彻底杜绝 URL/接口幻觉。
- **Alternatives Considered**:
  - **在前端 JS 主线程解析代码仓/PDF**: 受限于浏览器沙箱与单线程性能，解析万级文件会直接冻死界面。
  - **直接把整个代码仓库喂给 LLM**: Token 爆炸、成本不可控、幻觉率高且无法增量更新。

---

## R4. 万级节点分治增量自动布局与空间索引策略（评审 R4 修正）

- **Decision**: 采用 **层级分治局部坐标系 + 仅 L2 能力入 R-Tree** 策略在 Rust 后台计算，永不对全局 5 万节点执行单次全局图布局：
  1. **索引分层（避免宏观退化为全表扫）**：`map_nodes_rtree` **仅索引 `level = 2`（能力节点）**；L0 业务域（5~30 个）与 L1 子模块（数十至数百个）体量极小，直接走常规 `idx_nodes_level` 索引查询（`< 0.5ms`），宏观缩放绝不扫描 5 万条 L2 空间条目。
  2. **大槽位 / 局部相对坐标（避免跨域坐标雪崩）**：每个 L0 业务域在宏观图上拥有独立大间距槽位，域内 L1 模块与 L2 能力采用**域内局部相对坐标**（渲染时叠加上域原点偏移）；单域新增或拖拽节点只重算该域局部包围盒，永不引发相邻域 5 万行级联 UPDATE。
  3. **增量局部布局**：每个子模块内部独立执行轻量分层有向布局（按 `handoff_edges` 拓扑排序 + 网格兜底，单模块 `< 15ms`），原子更新对应 L2 节点在 `map_nodes_rtree` 中的矩形。
- **Rationale**: 全局 Dagre/ELK 在 5 万节点下耗时数十秒甚至 OOM；分治布局将复杂度控制在单模块几十个节点内（单次局部布局 `< 15ms`），且天然契合 L0/L1/L2 语义缩放结构。
- **Alternatives Considered**:
  - **全局力导向（d3-force / ForceAtlas2）**: 视觉杂乱、不稳定（每次重算位置乱跳，破坏用户空间记忆）、计算昂贵。

---

## R5. 按「已点亮子集」最小闭包裁剪打包（Rust 原生自包含，不依赖外部 CLI）

- **Decision**: 在 Tauri Rust 原生引擎中新增 `subset_packager.rs`，**完全自包含完成最小依赖闭包裁剪、5 项硬门禁体检与 `.fdepack.tar.gz` 打包**，Studio 桌面端零外部 CLI 二进制依赖；Hub 服务端 `hub/internal/pack` 同步兼容 `global_kb_refs` 装包校验。
  1. 以选中的已点亮能力集合 `S` 为根节点。
  2. 收集 `S` 引用的所有 `connector_id.endpoint_id`、`pack_refs`、`surfaces`、`asset_policies`、`knowledge_docs`（Pack 级）及 `global_kb_refs`（公司级引用）。
  3. 对 `handoff_edges`：若目标节点不在 `S` 内（且非外部已声明 `pack_ref::export_id`），自动剥离该悬挂边并在 `PackageReport.warnings` 记录提示。
  4. 强制忽略 `.fde/`、`.fde-local.json`、`.git/`、`node_modules/`、`*.sqlite*` 等非运行态目录，原地通过 5 项硬门禁（静态契约 + 零密钥 + 权限/红线合规 + 零未复核 + Widget 体积/SRI 校验）后，直接用 Rust `tar` + `flate2` + `sha2` 输出纯净 `.fdepack.tar.gz`。
- **Rationale**:
  1. 彻底移除用户本机安装与维护 `fde-cli` 外部二进制的负担，FDE Studio 成为真正开箱即用的高性能原生桌面应用；
  2. 直接从 Rust SQLite 热库与磁盘工作区读取元数据，零进程冷启动与跨进程 JSON 序列化开销；
  3. Hub 服务端仍保留 Go `pack.Loader` 作为装包终审防线，双端契约一致。
- **Alternatives Considered**:
  - **调用外部 `fde-cli` Sidecar**: 增加部署复杂度、进程启动延迟与跨二进制版本漂移风险，且当前产品明确不需要维护独立 CLI。

---

## R6. 公司级全局知识库草稿审批与多租户隔离（Hub Control Plane 扩展 · 评审 R2/R3 修正）

- **Decision**: 先补齐 Hub 控制面与 Studio 认证层的多租户传递，再扩展 `rule_documents` 与 `rule_document_drafts`：
  1. **补齐 `AdminPrincipal.TenantID`（评审 R2 修正）**：在 `hub/internal/control/api.go` 为 `AdminPrincipal` 新增 `TenantID` 字段，复合认证器（JWT / `fdetok_*`）透传真实 `tenant_id`（兼容静态测试 Token 默认 `default`）。
  2. **升级多租户复合唯一键**：幂等迁移 `004_global_kb_drafts_and_policy.sql` 为 `rule_documents` 增补 `tenant_id`、`scope`（`global` | `pack`）、`category`、`override_policy`（`locked` | `overridable`），将唯一标识从单列 `doc_id` 升级为复合主键/唯一约束 **`(tenant_id, doc_id)`**，所有查询、更新、审批、影响分析强制按 `tenant_id` 隔离，杜绝跨公司撞名与 IDOR。
  3. **Studio 多公司凭证隔离（评审 R3 修正）**：将既有 `studio/src/auth/studioAuth.ts` 的 `CredentialStore` 键从 `hubUrl` 升级为 `(hubUrl, tenantId)`，避免同一 SaaS Hub 下切换多公司租户时串用 Refresh Token。
  4. 新增 `rule_document_drafts` 表承载 `fde_developer`（`RolePackSubmitter`）提交的公司知识新建/修改草稿，由 `tenant_admin` / `operator` 审批生效（满足定案 D2）；生产环境强制使用真实 PostgreSQL 存储（严格遵守宪法原则 II）。
- **Rationale**: 与现有 `hub/internal/control/knowledge.go`、`hub/internal/storage/postgres_store.go` 及 `admin-console` 热更体系无缝融合，不另建第二套知识库系统。
- **Alternatives Considered**:
  - **在 Studio 本地独立维护公司知识库文件**: 无法实现同公司多 FDE 共享与管理员权限审批闭环。
