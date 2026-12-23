# FDE Studio 人机交互与侧边栏协同协议规范（v1.0）

日期：2026-12-22
状态：规范草案（对齐 [architecture-rfc.md](./architecture-rfc.md) 与 [auth-protocol.md](./auth-protocol.md)）

---

## 1. 设计目标与收敛原则

面向多业务系统（商城、仓配、财务、门店等）与多 Agent 客户端（自家 `sese-bot`、企微 Bot、Codex、Gemini Agent、WorkBuddy、Claude Code 等），交互层遵循 4 条收敛原则：

1. **呈现形态收敛为 2 种**：
   - **纯对话（`conversational`）**：只读查询、追问、摘要。
   - **托管 Web 界面（`hosted_web`）**：所有图形交互——包括简单条件表单、二次确认卡、低代码页面装修画布、批量表格与回读结果卡——统一收敛为**短时签名 URL**（`/ui/changes/:change_id?token=...`）。支持侧边栏内置浏览器的 Agent 直接在右侧栏打开，纯终端 Agent 在系统浏览器打开。
2. **不造新 Agent App，一线员工零安装**：员工在原本使用的 Agent 平台里工作；FDE Studio 桌面端（Tauri）仅面向 FDE 研发与治理人员。
3. **人机协同靠服务端草稿，不靠操控前端 DOM**：左侧对话与右侧侧边栏通过审批中心的同一份 `change_id` 草稿 + SSE 实时同步，跨所有 Agent 宿主通用。
4. **安全红线不可绕过**：左侧 Agent 只有 `read`、`stage`、`patch_draft` 权限，**永远无权执行 `confirm`**；托管界面严禁直连业务写接口。

---

## 2. 交互模式与能力协商

### 2.1 模块声明的 4 种逻辑交互模式

每个模块在 `ui-spec.json` 中声明推荐模式与降级链（`conversational` 只读模块无需 `ui-spec.json`）：

| `preferred_mode` | 适用场景 | 承载方式 |
| :--- | :--- | :--- |
| `conversational` | 只读查询、简单问答 | 纯文本回复 |
| `inline_card` | 2～5 个字段的条件表单、二次确认卡、结果卡（如商家主动退款） | 支持 `@fde/agent-ui` 的宿主可内嵌；其余宿主自动降级为侧边栏/独立托管 Web 页 |
| `side_panel` | 低代码页面装修、复杂配置、批量表格勾选（如商城首页装修） | 右侧栏托管 Web 浏览器实时预览与拖拽微调，左侧对话协同改草稿 |
| `hosted_page` | 超宽复杂配置或复用老业务系统现成页面 | 独立浏览器标签页打开，操作完成后由平台回读 |

### 2.2 客户端能力协商（Capability Negotiation）

Agent 宿主调用 `stage` 时上报 `client_capabilities`：

| 能力标识 | 含义 |
| :--- | :--- |
| `text` | 纯文本对话（所有客户端默认具备） |
| `hosted_url` | 可展示链接让用户在系统浏览器打开 |
| `sidebar_webview` | 可在右侧侧边栏内置浏览器/Webview 打开 URL |
| `native_agent_ui` | 原生集成了 `@fde/agent-ui` 渲染器（如自家 `sese-bot`） |

服务端按以下规则返回 `render_mode`（**响应中始终附带 `approval_url` 作为兜底**）：

```mermaid
flowchart LR
    A["模块 preferred_mode"] --> B{"宿主支持对应能力?"}
    B -- "是" --> C["返回 preferred_mode + change_id + approval_url"]
    B -- "否，但支持 sidebar_webview" --> D["降级为 side_panel（右侧浏览器打开 approval_url）"]
    B -- "否（纯终端 / 企微等）" --> E["降级为 hosted_web（吐出 approval_url 与 text_fallback）"]
```

---

## 3. `ui-spec.json` 两种受控视图契约

### 3.1 声明式表单/确认视图（用于 `inline_card`）

- 严格纯 JSON，零脚本、零内联 HTML、零自定义样式。
- 包含 `input_form`（`SeseForm`）、`approval_card`（`ApprovalCard`）、`result_card`（`InfoCard`）、`text_fallback`。
- 核心业务数据（可退上限、原因字典、回读单号）通过 `max_from`、`options_from`、`truth_bindings` 直接绑定服务端权威上下文，并强制声明 `null_policy`（`null` 表示未核实，不得当成 `0`）。

### 3.2 受控画布面板（用于 `side_panel`，如商城页面装修）

复杂低代码编辑器**不强行塞进声明式 JSON 表单**，而是通过注册面板 + 严格 DSL Schema 声明：

```json
{
  "spec_version": "1.1.0",
  "module_id": "mall.pages.design",
  "preferred_mode": "side_panel",
  "fallback_modes": ["hosted_web"],
  "targets": {
    "native_react": false,
    "hosted_web": true,
    "text_fallback": true
  },
  "views": {
    "side_panel": {
      "panel_id": "mall.page-designer@1.0.0",
      "title": "商城首页装修画布",
      "min_width_px": 360,
      "state_schema_ref": "contract.yaml#/components/schemas/PageLayoutDraft",
      "allowed_draft_ops": [
        "add_block",
        "move_block",
        "update_props",
        "remove_block",
        "set_theme"
      ]
    },
    "approval_card": {
      "component": "ApprovalCard",
      "title": "确认发布页面装修",
      "diff_fields": ["page_id", "theme.primaryColor", "blocks_count"],
      "risk_notice": "确认后将立即更新门店线上首页。"
    },
    "result_card": {
      "component": "InfoCard",
      "title": "页面发布结果",
      "truth_bindings": ["readback.page_version", "readback.preview_url"]
    },
    "text_fallback": {
      "prompt_template": "请在侧边栏或浏览器中打开页面装修画布：{{approval_url}}",
      "approval_link_template": "请确认装修效果后点击发布（10分钟内有效）：{{approval_url}}"
    }
  }
}
```

**强制约束**：
- AI 只能通过 `allowed_draft_ops` 白名单发结构化 DSL 指令，**严禁生成任意 HTML / CSS / JS**。
- 业务系统已有低代码画布时，优先复用现有渲染器接入本协议（读取 `GET /changes/:id`，回写 `PATCH /draft`，发布走 `POST /confirm`），不重复造轮子。

---

## 4. 左右协同草稿与实时同步协议

左右协同以审批中心中的 `ChangePlan` 为**唯一草稿真相**，新增 3 个标准接口：

```mermaid
sequenceDiagram
    participant Chat as 左侧会话（Agent）
    participant Appr as 审批中心
    participant Panel as 右侧侧边栏（Hosted Web）

    Chat->>Appr: POST /api/v1/changes/stage
    Appr-->>Chat: change_id, draft_version=1, approval_url
    Panel->>Appr: GET /api/v1/changes/{id}/events (SSE)
    Chat->>Appr: PATCH /api/v1/changes/{id}/draft (base_version=1, ops=[...])
    Appr->>Appr: Schema 校验 + 乐观锁检查，draft_version 1 -> 2
    Appr-->>Panel: event: draft_updated (v2)
    Panel->>Panel: 实时重渲染预览
    Note over Panel: 人在右侧手动拖拽微调
    Panel->>Appr: PATCH /api/v1/changes/{id}/draft (base_version=2, ops=[...])
    Appr-->>Panel: draft_version=3
    Note over Chat: 下一轮对话前读取 GET /changes/{id} 拿到 v3
```

### 4.1 修改草稿：`PATCH /api/v1/changes/:changeId/draft`

- **鉴权**：左侧 Agent 持 `mod:<module_id>:stage` 凭证，或右侧托管页持绑定该 `change_id` 的短时令牌。
- **请求体**：
  ```json
  {
    "base_version": 1,
    "actor_kind": "agent",
    "summary": "将限时秒杀移到轮播图下方，主题色改为主红",
    "ops": [
      { "op": "move_block", "block_id": "b2", "to_index": 1 },
      { "op": "set_theme", "primaryColor": "#E11D48" }
    ]
  }
  ```
- **规则**：
  - 仅允许在 `awaiting_input` 或 `awaiting_approval` 状态下修改草稿；已进入 `applied` / `uncertain` / `rejected` / `expired` / `manual_review` 一律返回 `409 INVALID_STATE`。
  - **乐观锁**：`base_version !== current.draft_version` 时返回 `409 VERSION_CONFLICT` 并附带最新草稿与 `draft_version`，防止 AI 静默覆盖用户手工拖拽的修改。
  - **Schema 强校验**：所有 `ops` 必须在模块声明的 `allowed_draft_ops` 内，且应用后的新草稿必须通过 `state_schema_ref` 校验，否则整批拒绝（`422`）。
  - 每次成功修改递增 `draft_version`，并在服务端压入 `draft_history`（保留最近 N 步，默认 20 步）。

### 4.2 撤销草稿：`POST /api/v1/changes/:changeId/draft/undo`

- 将草稿回退到上一个版本，递增 `draft_version`（保证单调递增），并通过 SSE 广播 `draft_updated`。

### 4.3 实时订阅：`GET /api/v1/changes/:changeId/events`（SSE）

- `Content-Type: text/event-stream`，通过短时令牌鉴权（**不依赖 Cookie**）。
- 标准事件：
  - `event: draft_updated` — 载荷 `{ change_id, draft_version, actor_kind, summary, draft, updated_at }`
  - `event: status_changed` — 载荷 `{ change_id, status, readback? }`
  - `event: heartbeat` — 每 15 秒一次保活
- 断线重连后客户端携带 `Last-Event-ID`（或主动拉一次 `GET /api/v1/changes/:changeId`）补齐最新状态。

---

## 5. 侧边栏托管 Web（`apps/hosted-ui`）工程约束

1. **窄栏优先**：默认按 **360px–420px 单列布局**设计（适配各家 Agent 侧边栏浏览器与手机商城 375px 预览）；容器宽度 ≥ 960px 时自动展开双栏（左预览 + 右属性/diff）。
2. **零 Cookie 鉴权**：沙箱 iframe 普遍屏蔽第三方 Cookie，托管页一律使用短时签名令牌（强绑定 `change_id + actor_id + site_id`，默认 10 分钟 TTL，确认即作废），不依赖 Cookie。
3. **嵌入安全头**：配置 `Content-Security-Policy: frame-ancestors` 允许受信任宿主域名嵌入，禁止未知站点点击劫持。
4. **防连点与只读锁定**：确认按钮点击后立即锁定；收到 `status_changed`（`applied` / `rejected` / `expired` / `uncertain` / `manual_review`）或权限被撤销/熔断时，整页切换为只读态。

---

## 6. 异步长任务与离线推送规范

绝大多数外部 Agent 平台没有“会话关闭后由服务端主动推送新消息”的通用接口，因此**任务状态与通知触达解耦**：

1. **异步任务统一契约**：
   - 预计耗时超过 5 秒的操作（大批量调价、10 万行对账导出）必须在 **3 秒内返回**：
     `{ job_id, status: "running", progress: 0, progress_url }`。
   - 任意 Agent 随时可调用 `GET /api/v1/jobs/:jobId` 查询进度、失败行明细与产物下载链接（`artifact_url`）。
2. **离线推送统一收口**：
   - 任务完成、定时巡检起草审批单等离线事件，统一由平台通知服务经 **企业 IM（企微 / 钉钉 / 飞书）** 或 **自家 `sese-bot` 站内消息**推送给 `actor_id`，不依赖外部 Agent 的推送能力。
3. **文件/表格驱动输入**：
   - 运营上传 Excel 或图片时，经平台统一 OSS 上传桥接返回 `file_id`（文件字节不进大模型上下文），解析出的批量行草稿同样落入 `change_id` 供侧边栏表格核对与逐行确认。

---

## 7. 单会话 Bot Agent 接入 3 条硬规则

面向持续在线的单会话 Bot Agent（企微 Bot、`sese-bot`、长会话 Codex / Gemini Agent）：

1. **显式绑定与上下文折叠**：每次调用必须显式传 `site_id` 与业务主键（如 `order_no` / `page_id`），不得依赖历史聊天推测；单次事务完成后将中间过程折叠为简短回读摘要，防止上午的门店/订单串到下午。
2. **禁止口头文字确认写入**：多条推送审批卡交错时，用户在聊天框回复“同意/确认”**绝对不能触发写入**，必须点击绑定具体 `change_id` 与单次令牌的确认按钮。
3. **跨系统歧义先裁剪再反问**：10 个系统接入同一个 Bot 时，先由授权中心按账号权限裁剪不可见系统；若多个有权模块仍同时命中，必须先由用户点选目标模块，禁止硬猜。

---

## 8. 典型场景映射

| 业务场景 | 交互模式 | 左侧对话职责 | 右侧侧边栏 / 托管页职责 |
| :--- | :--- | :--- | :--- |
| 查订单详情 / 查库存 | `conversational` | 权限过滤 + 脱敏直连查询 + 文本回复 | 无需打开 |
| 商家主动退款 | `inline_card` → 降级 `side_panel` / `hosted_web` | 查前置详情与上限、`stage` 生成链接、最后回读 | 渲染 `SeseForm`（全款/部分条件金额框 + `null` 阻断）→ `ApprovalCard` → `InfoCard` |
| 商城首页低代码装修 | `side_panel` → 降级 `hosted_web` | 生成初始页面 DSL、按自然语言发 `PATCH /draft` | 375px 实时预览、手动拖拽排序/改属性、撤销、人工点击“确认发布” |
| 批量导表 / 定时巡检 | `async_job` + 企微推送 | 提交任务拿到 `job_id`、按需查进度 | `progress_url` 看进度，完成后企微推送审批卡/下载链接 |
