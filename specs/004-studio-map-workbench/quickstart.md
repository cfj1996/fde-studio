# Quickstart Validation Guide: FDE Studio 双入口工作台与万级地图引擎

**Feature**: `004-studio-map-workbench`  
**Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md) | **Data Model**: [data-model.md](./data-model.md)

本指南用于在实现完成后端到端验证 6 条核心用户故事、50,000 节点压测性能以及所有安全/权限门禁。

---

## 1. 环境前置准备

1. 启动本地基础设施（Docker PostgreSQL `127.0.0.1:5433` 与 Redis）：
   ```bash
   docker compose up -d postgres redis
   ```
2. 执行幂等 SQL 迁移验证（含新增 `004_global_kb_drafts_and_policy.sql`）：
   ```bash
   psql "postgres://fde:fde@127.0.0.1:5433/fde_hub?sslmode=disable" \
     -f infra/db/migrations/004_global_kb_drafts_and_policy.sql
   ```
   重复执行一次确认幂等通过、零报错。
3. 验证各端自动化测试套件全绿：
   ```bash
   # Hub Go 后端（含 GlobalKBRefs 与公司知识库草稿 401/403/409/跨租户单测）
   cd hub && go test ./...

   # Studio Rust 原生高性能引擎（含 SQLite 仅 L2 R-Tree 50k 节点压测、FTS5、3-Way Diff、原生裁剪打包与 5 项门禁）
   cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test

   # Studio 前端 Vitest 单测 + TypeScript 严格构建
   cd studio && npm test && npm run build
   ```

---

## 2. 端到端核心验证场景

### 场景 A：租户隔离双入口与新建项目闭环（US1 & US2）
1. 启动 FDE Studio（`cd studio && npm run dev` 或 Tauri 桌面端），登录租户 A 的 `fde_developer` 账号。
2. 验证顶部仅呈现 **「项目管理」** 与 **「公司知识库」** 两个一级入口，默认显示项目卡片网格，首张为虚线 **「新增项目」** 卡片。
3. 点击「新增项目」，输入项目名 `商城系统`、命名空间 `mall`、从空白创建 → 确认后直接进入 **100% 全屏空地图画布**（画布占比 ≥ 90%，无常驻左右栏和顶部多页签，中央显示空态引导卡）。
4. 切换到租户 B → 验证租户 A 的项目卡片与公司知识库快照立即清空且不可见。

### 场景 B：资料接入、地图初始化与 3-Way Diff 不覆盖人工编辑（US3）
1. 在空地图点击「添加资料并生成地图」（或点左上角 `☰ → 资料源管理`），导入一份 OpenAPI 规范与一篇 Markdown 退款规则文档。
2. 确认后台异步进度条完成后，点击「生成初始地图」→ 地图按域与模块生成初始「待完善」能力节点，未归入节点进入左下角「未归类资料池」。
3. 单击节点 `mall.orders.refund`，手动修改名称与护栏（自动写入人工锁定字段 `locked_fields`）。
4. 上传该 OpenAPI 的 v2 版本（新增 2 个接口、修改 `mall.orders.refund` 的已手改字段、删除另一个旧接口）并触发增量更新。
5. 打开 `☰ → 变更提案`：
   - 验证新增项可勾选合入或移入未归类池；
   - 验证 `mall.orders.refund` 出现「双向冲突」并排裁决界面，选择「保留人工值」后修改完好无损；
   - 验证源头被删接口对应节点仅标红告警，未被自动删除。

### 场景 C：逐个点亮、就地试跑与按已点亮子集裁剪打包（US4 & US5）
1. 尝试直接点亮缺回读接口的 `mall.orders.refund` → 验证系统阻止点亮并列出缺失项。
2. 双击进入 L3 精编补齐回读接口、权限与托管页，返回地图原坐标；在右侧抽屉完成 **「就地试跑」** 后点击「标记已复核 / 点亮」→ 节点变为「已点亮」，域进度条变为 `2 / N`。
3. 点击右上角 **「打包发布」**：
   - 验证默认仅勾选 2 个已点亮节点，并自动剥离指向未点亮节点的悬挂连线；
   - 验证 5 项硬门禁全部绿灯；
   - 输入版本 `v1.0.0` 执行打包导出（由 Tauri Rust `subset_packager.rs` 原生完成最小闭包裁剪与归档，零外部 CLI 依赖）。
4. 解压检查产出包：确认**仅含这 2 个能力及最小依赖集合**，且完全不包含 `.fde/`、`.fde-local.json` 与未点亮节点。
5. 退出并重新打开客户端，在「项目管理」卡片页点击「商城系统」→ 验证进度、`v1.0.0` 版本历史与人工锁定状态 100% 完整恢复。

### 场景 D：公司级全局知识库双层联动与权限边界（US6）
1. 以 `fde_developer` 身份进入一级入口 **「公司知识库」**，编辑规则文档并提交 → 验证走 `POST /control/v1/knowledge/drafts` 生成待审草稿；尝试直接调用发布/审批接口返回 `403 Forbidden`。
2. 以 `tenant_admin` 审批发布该文档（设为 `locked` 强制红线，`revision` 递增）→ 返回项目卡片页同步，验证引用该文档的项目出现全局知识变更提示，且文档详情右侧「影响范围」正确列出关联项目与能力。

### 场景 E：50,000 节点 / 200,000 事实性能压测（SC-002 & SC-003）
1. 运行 Rust 侧万级节点基准测试（验证 R-Tree 视口查询、FTS5 检索与冷启动加载）：
   ```bash
   cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test bench_50k_nodes -- --nocapture
   ```
2. 预期指标：
   - 50,000 节点 L0 宏观看板首屏查询 `< 100ms`
   - 视口矩形 R-Tree 查询 P95 `< 2ms`
   - 200,000 事实 FTS5 `⌘K` 搜索 P95 `< 10ms`
   - 前端打开压测项目连续缩放平移保持 `≥ 60 FPS`，内存 `< 250MB`。
