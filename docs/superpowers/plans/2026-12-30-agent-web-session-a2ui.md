# 子计划 5/6：FDE Agent Web（会话主线 + A2UI 多块合表 + 5 类电商控件 + PWA 降级）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 FDE 助理（`agent-web/server/` + `agent-web/web/`）构建全新的 BizPack v0.2 **会话主线 + A2UI 动态表单投影**工作台：完整落地用户确认的**场景 1（分步补齐等级价格）**与**场景 2（一步创建商品并带等级价格多块动态合表）**、5 类电商核心控件（`table_editor`、`spec_matrix`、`tree_select`、`remote_select`、`media_gallery`）、手机 PWA 折叠手风琴卡片降级、纯对话逐项问答降级（`FallbackPrompt`）、员工 OAuth 2.1 授权与 401 即时重连闭环，以及唯一收口于会话流的权威变更差异卡片（`null` 显式标「未设置/未核实」）与单次 `confirm_token` `[确认保存]` 门禁。

**Architecture:**
- **后端 BFF（`agent-web/server/internal/bizsession/`）**：遵守 `AGENTS.md` §4 童子军原则（不向 1013 行的旧 `httpapi/server.go` 堆逻辑），新建严格分层的 `internal/bizsession/` 包：
  - `types.go`：与 Hub `/api/v2/bizruntime/*` 及 `engine.A2UIForm` / `ConfirmMessage` / `FallbackPrompt` / `ExecutionReport` 1:1 对齐的领域与传输模型。
  - `hub_client.go`：面向 Hub `/api/v2/bizruntime/*` 的 SSRF/超时受控 HTTP 客户端（代理员工会话请求，透传 Hub Bearer/BFF 会话身份，不向浏览器暴露业务平台长期 token；统一映射 `401 oauth_reconnect_required` 与 `409 draft_revision_conflict`）。
  - `intent_parser.go`：可插拔意图与槽位解析器（默认确定性规则解析覆盖 kp-mall 场景 1/2、查询、聊天口述改草稿与同名消歧回复；预留 `brain.Provider` 大模型适配口）。
  - `orchestrator.go`：会话主线状态机（管理会话消息流、焦点对象栈、当前草稿与 `revision`、同名消歧候选项、UI 降级模式 `FallbackPrompt` 问答、草稿修改即作废旧确认卡、拒绝口头「确认」文字执行写操作、写后展示回读结果与 `recommend` 下一步推荐按钮）。
  - `handler.go`：薄 HTTP 适配器，挂载 `/api/v2/agent/*`（仅在 `httpapi/server.go` 与 `cmd/agent-web/main.go` 加极小挂载钩子）。
- **前端 PWA（`agent-web/web/`）**：
  - 遵守童子军原则：从 621 行的旧 `App.tsx` 抽离 `components/AgentViewRouter.tsx`，使 `App.tsx` 瘦身并新增一级「业务对话（BizPack v0.2）」视图，同时保留全部旧页面测试兼容。
  - 严格贯彻 **D26 红线**：A2UI 表单仅向草稿发 `PATCH` 事件与 `完成填写`（`finish_draft`）事件，**绝不直调任何业务写接口**；手填与聊天口述双向同步同一份带 `revision` 的草稿；变更差异与 `[确认保存]`（携带 `confirm_token`）唯一收口在会话流消息卡片中。
  - 5 类电商控件模块化拆分为独立组件（单文件 ≤ 260 行，单组件/函数 ≤ 80 行），桌面端展示完整表格/矩阵，手机 PWA（视口 `<= 768px` 或 `mobile_compact === "accordion_card"`）自动降级为可折叠手风琴卡片；`media_gallery` 走独立上传通道回传 `url`/`asset_id`，严禁将图片 base64 写入对话消息上下文。
- **红线约束**：
  - Go 非测试文件 ≤ 500 行、TS/TSX 非测试文件 ≤ 400 行（React 视图 ≤ 300 行）、单函数/组件 ≤ 80 行；交付前全量通过 `bash scripts/check-file-size.sh`。
  - 静态资源遵守 `${import.meta.env.BASE_URL}`，禁止硬编码根路径。
  - 本版本无独立 CLI。

**Tech Stack:** Go 1.24 (`agent-web/server`, stdlib `net/http` + `testing`), React 19 + TypeScript + Vite 6 + Lucide React + Vitest + `@testing-library/react`.

---

## BDD 验收场景总表（与自动化测试一一对应）

| 场景 ID | Given / When / Then | 对应测试 |
| --- | --- | --- |
| **A1** | `Given` 员工进入会话且未绑定业务平台 OAuth（或上游返回 `401 oauth_reconnect_required`） `When` 拉取能力或发消息 `Then` 顶部与会话流展示「去授权/重新授权」卡片；点击发起 `/api/v2/agent/oauth/{packId}/start`，回调 `/agent/oauth/callback?code=&state=&iss=` 自动换取并恢复当前包版本与槽位徽章（正式版/候选验收版） | `handler_test.go`, `BizAgentView.test.tsx` |
| **A2** | `Given` 场景 1：已创建商品，员工说「配置等级价格」且未提供价格明细 `When` 编排器调 Hub `OpenDraft` `Then` 右侧滑出单块 `[等级价格]` A2UI 表单；用户手填某行并在聊天口述「把黑卡价改成 158」，两者实时 `PATCH` 同一份草稿并递增 `revision`；点击 `完成填写` 不直写接口，仅在会话流生成差异确认卡 | `orchestrator_test.go`, `BizAgentView.test.tsx` |
| **A3** | `Given` 场景 2：员工说「创建商品并带等级价格」 `When` 编排器调 Hub `OpenDraft` 组合 `[basic, level_price]` `Then` A2UI 将两块渲染为**同一张复合表单**（`product_id` 隐藏，跨块 CEL 校验错误实时高亮）；点 `完成填写` 在会话流展示整张合表差异（`null` 显式标「未设置/未核实」，高风险高亮） | `orchestrator_test.go`, `A2UIWidgets.test.tsx`, `BizAgentView.test.tsx` |
| **A4** | `Given` 会话流已出现待确认差异卡片（含 `confirm_token`） `When` 用户在聊天输入「确认」文字 `Then` 绝不执行写入，提示点击 `[确认保存]` 按钮；`When` 用户再改草稿任意字段 `Then` 旧确认卡立即标为「已失效（草稿已更新）」；点击最新卡片 `[确认保存]` 才执行两阶段写入并展示回读核实结果与 `recommend` 下一步推荐按钮 | `orchestrator_test.go`, `ConfirmDiffCard.test.tsx`, `BizAgentView.test.tsx` |
| **A5** | `Given` 员工切换至「纯对话降级」模式（`degraded=true`） `When` 缺参创建或编辑商品 `Then` 不展示 A2UI 表单面板，由会话流依次展示 `FallbackPrompt` 逐项提问，用户逐条回复自动 `PATCH` 草稿，齐备后同样进入会话流差异确认与 `[确认保存]` | `orchestrator_test.go`, `BizAgentView.test.tsx` |
| **A6** | `Given` 5 类电商控件（`table_editor`、`spec_matrix`、`tree_select`、`remote_select`、`media_gallery`） `When` 在桌面端批量填充/选树/远程搜标签/上传排序图片，以及在手机 PWA 宽度（`<= 768px`）渲染 `Then` 桌面端完整编辑且 `media_gallery` 仅存 `url`/`asset_id`（零 base64 进消息），手机端 `table_editor`/`spec_matrix` 自动降级为可折叠手风琴卡片 | `A2UIWidgets.test.tsx` |
| **A7** | `Given` 并发修改触发 Hub `409 draft_revision_conflict` 或同名商品消歧 `disambiguate_by` 返回多条候选 `When` 编排器/前端收到响应 `Then` 消歧场景在会话流展示候选列表供点选（绝不盲取 `[0]`）；`409` 冲突清晰提示已同步最新草稿版本 | `orchestrator_test.go`, `BizAgentView.test.tsx` |

---

## 文件与模块清单

| 路径 | 职责 | 行数预算 |
| --- | --- | --- |
| `agent-web/server/internal/bizsession/types.go` | 会话/草稿/A2UI/确认卡/执行报告/OAuth/推荐 DTO | ≤ 280 |
| `agent-web/server/internal/bizsession/hub_client.go` | 调用 Hub `/api/v2/bizruntime/*` 的 HTTP 客户端与错误映射 | ≤ 340 |
| `agent-web/server/internal/bizsession/intent_parser.go` | 场景 1/2 意图识别、槽位提取、口述改草稿与消歧选择解析 | ≤ 320 |
| `agent-web/server/internal/bizsession/orchestrator.go` | 会话状态机、草稿同步、确认卡作废、UI 降级问答、写后推荐 | ≤ 450 |
| `agent-web/server/internal/bizsession/handler.go` | `/api/v2/agent/*` HTTP 处理器（会话、回合、草稿补丁、确认、OAuth） | ≤ 360 |
| `agent-web/server/internal/httpapi/server.go` + `cmd/agent-web/main.go` | 极小挂载钩子（注册 `bizsession.Handler`） | 仅增 ≤ 15 行 |
| `agent-web/web/src/api/bizSessionTypes.ts` | 前端完整 TypeScript 契约类型 | ≤ 230 |
| `agent-web/web/src/api/bizSessionDemo.ts` | 场景 1/2、5 控件、降级问答、差异确认、OAuth 的本地完整模拟状态机 | ≤ 300 |
| `agent-web/web/src/api/bizSessionClient.ts` | 实时 `/agent/api/api/v2/agent/*` 客户端 + Demo 自动回退 | ≤ 260 |
| `agent-web/web/src/components/a2ui/widgets/TableEditorWidget.tsx` | 二维表 + 批量填充 + 手机 PWA 手风琴卡片 | ≤ 220 |
| `agent-web/web/src/components/a2ui/widgets/SpecMatrixWidget.tsx` | 多规格 SKU 矩阵 + 批量设价/库存 + 手机手风琴卡片 | ≤ 220 |
| `agent-web/web/src/components/a2ui/widgets/TreeSelectWidget.tsx` | 多级分类树搜索选择 | ≤ 160 |
| `agent-web/web/src/components/a2ui/widgets/RemoteSelectWidget.tsx` | 远程动态字典防抖搜索多选/单选 | ≤ 160 |
| `agent-web/web/src/components/a2ui/widgets/MediaGalleryWidget.tsx` | 独立通道图片上传、缩略图预览、排序、设首图、删除 | ≤ 220 |
| `agent-web/web/src/components/a2ui/A2UIFieldRenderer.tsx` | 字段控件分发、`hidden`/`disabled`/`rule_errors` 统一渲染 | ≤ 190 |
| `agent-web/web/src/components/a2ui/A2UIFormPanel.tsx` | 单块/多块复合表单容器、`revision` 同步、`完成填写`（绝不直写） | ≤ 220 |
| `agent-web/web/src/components/chat/ConfirmDiffCard.tsx` | 会话流权威差异卡片、`未设置/未核实`、高风险高亮与 `[确认保存]` | ≤ 180 |
| `agent-web/web/src/components/chat/MessageCardList.tsx` | 消息流渲染（气泡、消歧卡片、降级问答、确认卡、执行回读、推荐按钮、OAuth 卡片） | ≤ 240 |
| `agent-web/web/src/views/BizAgentView.tsx` | 会话主线 + A2UI 侧栏/抽屉 + 版本槽位徽章 + OAuth 回调处理 + 降级开关 | ≤ 280 |
| `agent-web/web/src/components/AgentViewRouter.tsx` | 从 `App.tsx` 抽离的导航与视图路由（遵守童子军原则） | ≤ 180 |
| `agent-web/web/src/styles/bizAgent.css` | 桌面端与手机 PWA（`<= 768px`）响应式样式 | ≤ 350 |

---

## Task 1：后端 BFF 领域模型、Hub 运行时客户端与意图解析器

**Files:**
- Create: `agent-web/server/internal/bizsession/types.go`
- Create: `agent-web/server/internal/bizsession/hub_client.go`
- Create: `agent-web/server/internal/bizsession/intent_parser.go`
- Create: `agent-web/server/internal/bizsession/hub_client_test.go`

- [ ] **Step 1 (Red — 客户端与意图解析测试):** 编写 `hub_client_test.go`：
  - 使用 `httptest.NewServer` 模拟 Hub `/api/v2/bizruntime/*`，验证 `HubClient` 透传员工 Bearer token、正确编解码 `CapabilitiesView` / `DraftView` / `ConfirmView` / `ExecuteView` / `OAuthStatus`，并将 Hub `401 oauth_reconnect_required` 映射为 `ErrOAuthReconnectRequired`、`409 draft_revision_conflict` 映射为 `ErrDraftRevisionConflict`。
  - 验证 `IntentParser` 准确识别：场景 1（`配置等级价` / `设置等级价格` -> `set_level_price`）、场景 2（`创建商品并带等级价格` -> `create_basic` + `set_level_price` 多块组合）、只读查询（`查询商品` / `查看商品详情`）、口述改草稿（`把价格改成 199` / `名称改为春季外套` / `黑卡价 158`）、口头「确认」文字（识别为 `IntentTextConfirmRefused`，绝不触发执行！）。
- [ ] **Step 2 (Green — 实现 `types.go`, `hub_client.go`, `intent_parser.go`):** 确保纯 Go 标准库依赖、每文件 ≤ 500 行、单函数 ≤ 80 行。
- [ ] **Step 3 (验证):** `cd agent-web/server && go test -race -count=1 ./internal/bizsession/... -v`、`go vet`、`bash scripts/check-file-size.sh agent-web/server/internal/bizsession`。
- [ ] **Step 4 (Commit):** 提交 `feat(agent-web): add bizsession types, Hub runtime HTTP client, and intent parser`。

---

## Task 2：会话主线编排器、BFF HTTP 路由与端到端集成测试

**Files:**
- Create: `agent-web/server/internal/bizsession/orchestrator.go`
- Create: `agent-web/server/internal/bizsession/handler.go`
- Modify: `agent-web/server/internal/httpapi/server.go`（最小增量：可选注入 `BizSession *bizsession.Handler` 并挂载路由）
- Modify: `agent-web/server/cmd/agent-web/main.go`（最小增量：按 `HUB_BASE_URL` 装配 `bizsession`）
- Create: `agent-web/server/internal/bizsession/orchestrator_test.go`
- Create: `agent-web/server/internal/bizsession/handler_test.go`

- [ ] **Step 1 (Red — 测试 A1, A2, A3, A4, A5, A7):** 编写 `orchestrator_test.go` 与 `handler_test.go`：
  - 覆盖完整会话生命周期：创建会话 -> 未授权 401 返回 OAuth 重连卡片 -> 授权换取 -> 场景 1 分步表单 + 聊天口述同步同一草稿 -> 场景 2 一步多块合表 -> 口头「确认」被拒 -> 修改草稿自动作废旧确认卡 -> 点击 `[确认保存]`（传 `confirm_token`）执行并附加回读 + `recommend` 下一步按钮 -> UI 降级模式（`degraded=true`）走 `FallbackPrompt` 逐项提问 -> 同名消歧候选项点选 -> `409 draft_revision_conflict` 冲突提示 -> 跨用户隔离（用户 B 访问用户 A 的 session 返回 403/404）。
- [ ] **Step 2 (Green — 实现 `orchestrator.go`、`handler.go` 及 `httpapi`/`main` 极小挂载):**
  - 挂载路由（`/api/v2/agent/*`）：
    - `GET /api/v2/agent/oauth/{packId}/status`
    - `POST /api/v2/agent/oauth/{packId}/start`
    - `POST /api/v2/agent/oauth/{packId}/exchange`
    - `POST /api/v2/agent/oauth/{packId}/disconnect`
    - `GET /api/v2/agent/packs/{packId}/capabilities`
    - `POST /api/v2/agent/sessions`（创建会话，指定 `pack_id`、`degraded`）
    - `GET /api/v2/agent/sessions/{sessionId}`
    - `PATCH /api/v2/agent/sessions/{sessionId}/mode`（切换 `degraded` 标准表单 / 纯对话降级）
    - `POST /api/v2/agent/sessions/{sessionId}/messages`（发送聊天消息或消歧点选/推荐操作触发）
    - `PATCH /api/v2/agent/sessions/{sessionId}/draft`（A2UI 表单手填补丁，带 `expected_revision`）
    - `POST /api/v2/agent/sessions/{sessionId}/draft/finish`（表单点击 `完成填写`，请求会话流权威差异确认卡，绝不直写！）
    - `POST /api/v2/agent/sessions/{sessionId}/confirm`（会话流点击 `[确认保存]`，提交 `confirm_token`）
- [ ] **Step 3 (验证):**
  - `cd agent-web/server && go test -race -count=1 ./...`
  - `cd agent-web/server && go vet ./...`
  - `bash scripts/check-file-size.sh agent-web/server/internal/bizsession`
- [ ] **Step 4 (Commit):** 提交 `feat(agent-web): add session-first BizPack orchestrator, v2 BFF routes, and E2E tests`。

---

## Task 3：前端契约类型、实时/Demo 客户端与 5 类电商 A2UI 控件（含手机 PWA 手风琴降级）

**Files:**
- Create: `agent-web/web/src/api/bizSessionTypes.ts`
- Create: `agent-web/web/src/api/bizSessionDemo.ts`
- Create: `agent-web/web/src/api/bizSessionClient.ts`
- Create: `agent-web/web/src/components/a2ui/widgets/TableEditorWidget.tsx`
- Create: `agent-web/web/src/components/a2ui/widgets/SpecMatrixWidget.tsx`
- Create: `agent-web/web/src/components/a2ui/widgets/TreeSelectWidget.tsx`
- Create: `agent-web/web/src/components/a2ui/widgets/RemoteSelectWidget.tsx`
- Create: `agent-web/web/src/components/a2ui/widgets/MediaGalleryWidget.tsx`
- Create: `agent-web/web/src/components/a2ui/A2UIFieldRenderer.tsx`
- Create: `agent-web/web/src/components/a2ui/A2UIFormPanel.tsx`
- Create: `agent-web/web/src/components/a2ui/A2UIWidgets.test.tsx`

- [ ] **Step 1 (安装依赖与 Red 测试 A3, A6):** 在 `agent-web/web` 安装依赖（`npm ci` / `npm install`），编写 `A2UIWidgets.test.tsx`：
  - 验证 `TableEditorWidget` 桌面端表格编辑 + `batch_fill` 一键填充，以及 `mobileMode=true`（`<= 768px` / `accordion_card`）自动降级为可折叠手风琴卡片；
  - 验证 `SpecMatrixWidget` 规格轴组合生成 + 批量填价/库存 + 手机端手风琴降级；
  - 验证 `TreeSelectWidget` 搜索过滤与选择分类路径；
  - 验证 `RemoteSelectWidget` 远程搜索字典与多选标签增删；
  - 验证 `MediaGalleryWidget` 上传回调仅写入 `{url, asset_id}`（严禁 base64）、排序左移/右移、设首图与删除；
  - 验证 `A2UIFormPanel` 将场景 2 两块 `[基本信息]` + `[等级价格]` 渲染在同一张表单中，隐藏 `hidden: true` 的 `product_id`，展示 `disabled_reason` 与跨块 CEL `rule_errors`，且主按钮为 `完成填写`（仅回调 `onFinishDraft`，绝不直接发起写提交）。
- [ ] **Step 2 (Green — 实现客户端与 A2UI 控件树):** 全部非测试文件 ≤ 300 行、单组件/函数 ≤ 80 行。
- [ ] **Step 3 (验证):** `cd agent-web/web && npx vitest run src/components/a2ui/A2UIWidgets.test.tsx`、`bash scripts/check-file-size.sh agent-web/web/src/api/bizSessionTypes.ts agent-web/web/src/api/bizSessionDemo.ts agent-web/web/src/api/bizSessionClient.ts agent-web/web/src/components/a2ui`。
- [ ] **Step 4 (Commit):** 提交 `feat(agent-web): add BizSession client and 5 e-commerce A2UI widgets with mobile PWA accordion fallback`。

---

## Task 4：会话流差异确认卡、消息流视图、OAuth 回调与 `App.tsx` 路由集成

**Files:**
- Create: `agent-web/web/src/components/chat/ConfirmDiffCard.tsx`
- Create: `agent-web/web/src/components/chat/MessageCardList.tsx`
- Create: `agent-web/web/src/views/BizAgentView.tsx`
- Create: `agent-web/web/src/components/AgentViewRouter.tsx`
- Create: `agent-web/web/src/styles/bizAgent.css`
- Modify: `agent-web/web/src/App.tsx`（童子军原则：抽离导航与路由至 `AgentViewRouter.tsx`，使 `App.tsx` 显著瘦身并接入 `BizAgentView`）
- Create: `agent-web/web/src/components/chat/ConfirmDiffCard.test.tsx`
- Create: `agent-web/web/src/views/BizAgentView.test.tsx`

- [ ] **Step 1 (Red — 测试 A1, A2, A3, A4, A5, A7):** 编写 `ConfirmDiffCard.test.tsx` 与 `BizAgentView.test.tsx`：
  - `ConfirmDiffCard`：展示 `改前 → 改后`、显式标注 `未设置/未核实`、高风险行高亮、失效态禁用按钮、`[确认保存]` 回调携带 `confirm_token`；
  - `BizAgentView`：
    - 展示当前包版本与槽位徽章（`候选验收版` vs `正式版`）及 OAuth 授权/401 重连横幅与回调自动换取；
    - 跑通场景 1（分步补齐等级价：手填 + 聊天口述同步草稿 -> `完成填写` -> 会话流差异卡 -> `[确认保存]` -> 回读 + `recommend` 按钮）；
    - 跑通场景 2（一步创建商品并带等级价格：复合两块表单在同一面板 -> 跨块修改作废旧确认卡 -> 重新完成填写并确认保存）；
    - 跑通 UI 降级模式（切换「纯对话降级」后无表单面板，通过 `FallbackPrompt` 逐项回复完成建品）；
    - 跑通同名消歧候选项点选与聊天口头「确认」被拒提示。
- [ ] **Step 2 (Green — 实现会话流组件、`BizAgentView`、`AgentViewRouter` 与响应式样式):**
  - 静态资源若涉及 `public/` 一律用 `${import.meta.env.BASE_URL}`。
  - 确保现有旧测试（`HomeView.test.tsx`、`WorkspaceCopilotView.test.tsx`、`AutomationsView.test.tsx`、`IMChannelsView.test.tsx`、`agentClient.test.ts`）保持全绿！
- [ ] **Step 3 (验证):**
  - `cd agent-web/web && npm test`
  - `cd agent-web/web && npm run build`（零 TS 错误）
  - `bash scripts/check-file-size.sh agent-web/web/src/components/chat agent-web/web/src/views/BizAgentView.tsx agent-web/web/src/components/AgentViewRouter.tsx`
- [ ] **Step 4 (Commit):** 提交 `feat(agent-web): add session-first BizAgentView, conversation diff confirmation, OAuth flow, and PWA layout`。

---

## Final Gate & Verification Checklist

1. **Agent Web 后端全量单测、竞态与静态检查**：
   - `cd agent-web/server && go test -race -count=1 ./...`
   - `cd agent-web/server && go vet ./...`
2. **Agent Web 前端全量单测与生产构建**：
   - `cd agent-web/web && npm test`
   - `cd agent-web/web && npm run build`（`tsc --noEmit && vite build`，零 TS 错误）
3. **模块化行数与函数上限门禁**：
   - `bash scripts/check-file-size.sh --changed`（全部新增 Go ≤ 500 行、TS/TSX ≤ 400 行、React 视图 ≤ 300 行、单函数/组件 ≤ 80 行；`App.tsx` 瘦身）
4. **D26 交互与安全红线复核**：
   - A2UI 表单零写接口直调，仅 `PATCH` 草稿与 `finish_draft`；
   - 口头文字「确认」绝不执行写操作，修改草稿自动作废旧确认卡；
   - 浏览器零业务平台长期 token 存储，零图片 base64 进对话消息上下文。
