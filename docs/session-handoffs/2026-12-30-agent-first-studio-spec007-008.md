# 会话接力包：FDE Studio Agent-First 模块收录、Spec 007/008 后续开发

> **导出时间**：2026-12-30 01:17 +08:00
> **代码基线**：分支 `main`，截至提交 `2268359`（已推送 `origin/main`）

---

## 1. 仓库与最新基线

- **仓库**：`d:\project\fde-studio`，分支：`main`，最新核心提交：
  - `c8449fa`：`docs/module-enrollment-agent-design.md` + `specs/007-hub-security-multitenant-pipeline/` + `specs/008-studio-agent-module-enrollment/`
  - `1bbc35f`：Spec 007（Hub CAP v1 安全止血、4 表复合主键、声明式管道/混合传参/业务码）
  - `2268359`：Spec 008（Studio 冷底账、Swagger 2.0 解析、6 工具沙箱 Agent、Agent-First 极简双栏工作台）
- **必读架构与规范文档**：
  1. `AGENTS.md` & `.specify/memory/constitution.md`（DDD→BDD→TDD、文件行数硬门禁 Go/Rust ≤500、TS/TSX ≤400、React 视图 ≤300）
  2. `docs/module-enrollment-agent-design.md`（冷底账 + 6 工具沙箱 Agent + 接口合并/数据映射 + 安全/漂移门禁统一基线）
  3. `specs/007-hub-security-multitenant-pipeline/{spec,plan,tasks}.md`
  4. `specs/008-studio-agent-module-enrollment/{spec,plan,tasks}.md`

---

## 2. 本轮已对齐的核心产品与架构共识

1. **彻底放弃“全量源码自动铺 2D 大地图”与“40 按钮底层表单控制台”**：
   - 改为 **「后台全量冷底账索引（不污染主屏）+ 居中 Agent-First 极简主对话舞台 + 结构化行动确认卡 + 侧滑高对比度技术详情抽屉」**。
   - 用户用人话驱动收录、修订、改策略、测试站试跑与 7 门禁发版；技术细节（编排链、映射表、SSOT YAML、冷底账、关系图）默认折叠，按需展开。
2. **冷热存储分离 & 跨机可移植**：
   - 冷底账留在本地 `.fde/index.sqlite`（`cold_catalog_*`，不进 Git，**绝不写 `dep_hypergraph` / `map_nodes`**）；
   - 已收编资产落盘为 Git SSOT（`modules/*.yaml`、`objects/*.yaml`、`capabilities/*.yaml`、`connectors/*.yaml`、`receipts.lock.json`），逻辑源存 `.fde/workspace.json`，本机源码路径、测试站 `x-c3-token` 与 LLM API Key 独占 `.fde-local.json`（永不入 Git）。
3. **安全与写保护铁律**：
   - **Hub 侧**：禁止无认证 `X-FDE-*` 头回退、禁止 `/cap/prepare` 返回 `approval_token`、读管道强锁 `requireQuery=true`/`readOnly=true`、跨连接器权限并集 `Match=ALL`、DNS-pinned SSRF 与禁止自动重定向、4 表 `(tenant_id, env, ...)` 复合主键；
   - **Studio 侧**：Agent 仅 6 个 `<= 2048` 字节只读工具（PII 脱敏 + `<UNTRUSTED_EVIDENCE_nonce>` 隔离，绝不直写 YAML）；中文/英文写动词 `POST` 自动标 `mutation`（需审批+回读），仅查询类 `POST`（如 `/esbypage`）要求 1-click 人工只读签字。

---

## 3. 已完成与验证通过的基线

- **Hub (`hub/`)**：`go test -count=1 ./...` **15/15 packages PASS**；实时 Docker PostgreSQL 16（`fde-postgres`，库 `fde_hub`，端口 `5432`）两遍幂等迁移 PASS，4 表复合主键（`system_connectors` / `user_mappings` + 复合 FK / `installed_packs` / `widget_bundles`）与 `AcquireScopedObjectLock` 实库验证通过。
- **Studio Rust (`studio/src-tauri/`)**：`cargo test --lib` **90/90 PASS**（0 警告，58/58 文件行数 0 违规）；已支持 Swagger 2.0 `definitions` 浅层 `$ref` 展开（14.5 MB `41-goods.swagger.json` 1.27 s 入库）、`goodsManageApi` URL 常量字典与 `microServer`/`mallServer` 双客户端追踪、统一 `agent_chat_turn` 与 `llm_settings_get/set`（支持 `hub_gateway` / `openai_compatible` / `ollama_local` / `deterministic_only`）、重复收编 `ON CONFLICT DO UPDATE` 修复。
- **Studio 前端 (`studio/src/`)**：`npm test` **27/27 文件、105/105 用例 PASS**，`npm run build` 0 TS 错误（44/44 文件行数 0 违规）；已通过 WebView2 CDP（`tauri-devtools` MCP）在真实桌面端验证 1 句人话收录「后台商品管理相关接口」6 项核心能力落盘 + 弹内联测试站鉴权卡 + 侧滑详情抽屉浅色高对比度渲染无误。

---

## 4. 本机联调环境与真实测试数据

- **基础服务**：Docker `fde-postgres`（`127.0.0.1:5432`，用户 `fde` / 密码 `fde_dev_password`，库 `fde_hub`）+ `fde-redis`（`127.0.0.1:6379`）；
- **Hub 后端**：`http://127.0.0.1:8090`（`HUB_DATABASE_URL` 连 `:5432/fde_hub`）；
- **本地账号**：开发者 `fed-test1@qq.com` / 管理员 `test1@qq.com`，密码 `FdeDev123456!`，租户 `ten_dev_default`；
- **Studio 本地测试项目「商城」**：`D:\project\fde-studio\studio\src-tauri\packs\biz-pack`（已录入 4 源共 152 候选模块 / 1,936 接口）：
  - 前端源码仓：`D:\User\kp_admin`（挂载在 `.fde-local.json`）
  - 3 份真实 Swagger 2.0 已存放于 `biz-pack\.fde\openapi-specs\`：`41-goods.swagger.json`（523 路径）、`262-supplier-goods.swagger.json`（231 路径）、`897-reviews.swagger.json`（17 路径）
- **桌面端自动化调试**：WebView2 调试口已接 `http://127.0.0.1:9222`，可通过 `tauri-devtools` MCP 直接操控和截图验证运行中的 FDE Studio。

---

## 5. 下一步待开发与优化重点（新会话直接从此接着做）

1. **接入真实 LLM 驱动 `agent_chat_turn` 多轮推理与语义精选**：
   - 目前离线规则 NLU 已跑通，下一步用真实 `openai_compatible` / `hub_gateway` 模型打磨 `agent_chat_turn` 的意图理解、自然语言精准点选能力（精准区分“商品分页查询 / 编辑商品 / 商品价格设置”而非模糊命中“商品价格导入”）、中文字段语义翻译，以及多轮增删改与跨接口参数连线。
2. **连接真实测试环境跑通真机验真（`Raw → Mapped`）与发布闭环**：
   - 在对话内联「测试站鉴权卡」填入真实测试站域名 + `x-c3-token`，端到端实跑 `商品分页查询 (POST /admin-goods/esbypage)`、`详情聚合查询 (2 接口并行合并)` 及写能力「读前快照 → Diff → 执行 → 权威回读」，签发 `receipts.lock.json`，过 7 道门禁提交至本地 Hub `:8090` 完成 `jbz-mall.goods@v1.0.0` 安装与回滚验证。
3. **细节打磨（实操发现的小缺口）**：
   - 修复左栏底部统计文案 `冷底账: 152 模块 · 152 接口`（应显示 `totalOpsCount: 1936` 而非 `coldCatalogCount`）与欢迎页首个快捷指令模块名（应避开 `service`，优先推荐中文业务模块如 `商品管理`）；
   - 将源码仓 `dir:goods` 与 3 份 Swagger 2.0 按 `(method, norm_path)` 做更深的前后端跨源融合（自动把 `kp_admin` 的按钮权限码与前端校验规则挂到对应 Swagger 接口上）；
   - 完善 `managed_mcp` 逃生舱脚手架生成（如 `uploadExcel` multipart 场景）与对话内直接触发 `v0.1.0 → v0.2.0` 上游漂移增量复验体验。
