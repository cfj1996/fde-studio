# Feature Specification: Cross-Pack Dynamic Routing, Distributed SSE Streaming & Minimalist Single-Session Web/H5 with A2UI Kit v2

**Feature Branch**: `017-cross-pack-routing-sse-a2ui-v2`

**Created**: 2027-01-01

**Status**: Draft

**Input**: User description: "在 Spec 016（安全止血、持久化单时间线与跨人审批闭环）之上，完成用户端（助理 Web `/agent/` + 视图 H5 `/h5/`）体验跃升期：实现 20–100 能力包的两级跨包动态路由（彻底消灭员工手选 `pack_id`）、分布式 Redis SSE 流式输出与中止重连、Web/H5 极简单会话界面与协议组件下沉 `@fde/a2ui-kit` v2（宽表分页/CSV 导出、多模态附件抽取预填、移动端 BottomSheet 与 H5 底部轻量追问/语音）。"

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 免选能力包的全局自然语言对话（两级跨包动态路由） (Priority: P1)

作为使用多个企业业务系统（商城、库存、订单、财务等 20–100 个能力包）的一线员工，我希望在单会话里直接用自然语言提问或办业务（例如先查订单、再改商品价格、再查仓库库存），无需知道或手动切换任何 `pack_id`，助理在后台按我的权限自动路由到正确能力包；遇到跨包歧义时给出清晰的 1 秒点选消歧卡，命中需 OAuth 授权的业务包时才按需触发单包授权。

**Why this priority**: 强迫员工先选 `pack_id` 是目前最违背 AI 助手心智的阻力；随着企业接入 20–100 个能力包，把全量操作塞进单次模型 Prompt 会直接爆窗且延迟雪崩。

**Independent Test**: 为测试员工授权 30 个模拟能力包 → 在单会话连续发送“查某订单状态”、“把对应商品调价 10%”、“看仓库剩余库存”三句自然语言 → 验证全程零手动切换 `pack_id`、单次路由模型上下文始终低于 1,500 tokens、歧义指令准确弹出消歧卡片、且仅在命中未授权目标包时触发该包 OAuth 提示。

**Acceptance Scenarios**:

1. **Given** 员工已获权访问 20–100 个企业能力包，**When** 在单会话发送业务指令，**Then** 系统先执行活跃草稿短路判断，否则经两级动态路由（先粗排 Top-8 包摘要、再加载目标包 Top-K≤8 有权操作契约）在 1 秒内精准定位目标能力并完成执行。
2. **Given** 员工正在填写包 A 的未提交草稿时，**When** 员工发出一句涉及包 B 的新写操作指令，**Then** 系统遵循「单活草稿」策略，先提示挂起或关闭包 A 的旧草稿，防止跨包上下文混淆与误写。
3. **Given** 员工的一句自然语言同时匹配两个业务包的能力且置信度接近，**When** 路由器检测到歧义，**Then** 在时间线内返回简洁的消歧选择卡片，员工点选一次即锁定目标能力继续执行。
4. **Given** 员工想显式限定某个业务域，**When** 在输入框键入 `/` 唤起快捷技能面板并点选某业务能力，**Then** 直接跳过粗排并带出该能力的快捷模板。

---

### User Story 2 - 实时流式响应、工具进度透明化与一键中止重连 (Priority: P1)

作为终端员工，我希望发送指令后立刻看到流畅的实时回复与清晰的步骤进度（例如「正在查询商品详情 → 正在拉取等级价 → 正在整理结果」），支持Markdown 格式化展示与时间戳，长时间查询时可随时点击「停止生成」，且网络抖动或跨服务端副本重连时流式内容不丢不中断。

**Why this priority**: 同步等待 5–15 秒无反馈会让员工误以为卡死而重复提交，且必须在不击穿数据库 IOPS 的前提下支持万人并发流式体验。

**Independent Test**: 发起一条触发多步工具调用的查询指令 → 验证 300ms 内收到流式思考/工具进度事件 → 点击「停止」验证查询立即中止且无残留锁 → 模拟网络断开后携 `Last-Event-ID` 落到另一副本重连，验证增量事件零丢失且最终结果完整落库。

**Acceptance Scenarios**:

1. **Given** 员工在 Web 端发送指令，**When** 后端启动异步执行 Run，**Then** 接口立即返回 `run_id`，前端通过 SSE 实时渲染 `thinking` 摘要、`tool_progress` 步骤条、`a2ui_patch` 增量更新与最终 Markdown 消息。
2. **Given** 某条只读查询正在运行，**When** 员工点击「停止」，**Then** 后端立即向对应 Run 广播取消信号并安全中止下游读请求；若已进入最终写确认提交阶段，则禁止中途取消以保障写入幂等性。
3. **Given** 员工在多副本部署环境下遇到短时断网重连，**When** 客户端携带 `Last-Event-ID` 重新订阅流，**Then** 从分布式流热窗补齐缺失帧并平滑衔接至终态落库，且流式思考增量不逐字写关系数据库。

---

### User Story 3 - `@fde/a2ui-kit` v2 协议组件统一、多模态附件填单与 H5 轻量追问 (Priority: P2)

作为 Web 端与 H5 端的使用者，我希望两端共用一套一致的交互卡片体验：Web 端查询结果宽表支持服务端分页、排序、筛选、一键导出 CSV 与数据来源时间戳，支持拖入 Excel/PDF/截图让 AI 自动抽取预填表单并高亮待核对字段；手机 H5 端首屏轻快秒开、底部拥有流畅的 `MobileBottomSheet` 与可折叠轻量追问/语音条，方便审批前顺手问 AI 查一句辅助数据。

**Why this priority**: 消除 `agent-web/web` 与 `ui` 双份维护成本，并补齐真实企业日常高频刚需（导表格、传单据自动填表、手机边审批边查数据）。

**Independent Test**: 在 Web 端查询 200 条商品列表验证服务端分页与一键导出 CSV、拖入一张含商品字段的图片/表格验证 AI 预填表单并标注“待核对”徽标；在 H5 端打开 `/h5/approvals/:id` 验证底部展开轻量追问条查辅助销量不打断审批卡片状态，且 H5 首屏产物 gzip 体积 < 150KB。

**Acceptance Scenarios**:

1. **Given** 员工在 Web 端查询出超过 50 条业务记录，**When** 点击翻页、列排序、筛选或「导出 CSV」，**Then** 表格调用服务端分页参数加载对应页并支持一键导出清晰中文表头的 CSV 文件，同时显示数据来源系统与查询时间。
2. **Given** 员工在对话输入框拖入报价单截图或 Excel 文件（或在 H5 拍照上传），**When** 附件上传完成并触发智能预填，**Then** 系统仅传递对象存储 `asset_id`（禁止 base64 塞入消息），将抽取出的字段自动填入 A2UI 表单并对低置信度字段标注「AI 预填待核对」。
3. **Given** 员工使用语音输入，**When** 完成语音转写，**Then** 转写文字先回填到多行输入框供员工确认后再发送，避免语音误识别直接触发高风险写操作。
4. **Given** 主管在手机 H5 `/h5/approvals/:id` 审核高风险单据，**When** 展开底部轻量追问条询问辅助只读数据，**Then** 系统在当前页返回轻量只读卡片而不清空或覆盖当前审批单，且消息同步归档至同一单会话时间线。

---

### Edge Cases

- 20–100 个能力包同时存在且部分包暂无中文描述 → Pack Router 结合能力包名称、操作摘要与关键词兜底粗排，避免漏召回。
- SSE 断线超过分布式流热窗保留时间（如 10 分钟后恢复） → 客户端自动降级拉取主时间线最新落库消息快照，保证最终一致性。
- 附件超过大小限制或包含不支持格式 → 上传前给出明确友好提示并阻断，不产生孤儿文件。
- 移动端软键盘弹出遮挡 H5 表单提交按钮 → `MobileBottomSheet` 自动适配 `safe-area` 与 Sticky 操作栏，按钮始终可见可点。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST provide a 2-stage cross-pack dynamic router across all employee-authorized packs (Stage 0 active-draft shortcut → Stage 1 batched Hub pack catalog + 60s cache + Top-8 pack summary selection → Stage 2 Top-K≤8 capability schema loading), removing mandatory manual `pack_id` selection while supporting optional `/` skill anchoring and single-active-draft protection.
- **FR-002**: System MUST eliminate N+1 pack/OAuth queries in Hub's accessible pack catalog endpoint and defer OAuth prompts until a specific unauthorized target pack is routed.
- **FR-003**: System MUST provide asynchronous SSE streaming (`POST /timeline/runs` with `Idempotency-Key`, `GET /runs/{id}/stream` with `Last-Event-ID`, `POST /runs/{id}/cancel`) backed by a distributed stream buffer (aggregating `thinking` deltas off PostgreSQL, persisting milestones `tool_progress` / `a2ui_patch` / `final` / `error`), disallowing cancellation during final write execution.
- **FR-004**: System MUST consolidate all shared protocol cards (`ConfirmDiffCard`, `ExecutionReceiptCard`, `DataTableBlock v2`, `MobileBottomSheet`, `AttachmentPrefillTrigger`) and unified session/approval client SDK into `@fde/a2ui-kit`, keeping `agent-web/web` (`/agent/`) as the single responsive main shell and `ui/` (`/h5/`) as an ultra-lightweight (`< 150KB gzip`) external landing micro-app sharing same-origin HttpOnly cookies.
- **FR-005**: System MUST support multi-line input with Markdown/timestamps, multimodal attachment prefill via object storage `asset_id` (marking low-confidence fields for review), voice ASR prefill into composer for confirmation, and H5 collapsible read-only follow-up bar on approval/draft pages.
- **FR-006**: System MUST provide server-side table pagination/sorting/filtering, CSV export, data source & timestamp attribution, and personal subscription toggles for Hub-published scheduled alerts.

### Key Entities

- **PackCatalogSummary**: Compact cached per-tenant/per-user summary of accessible packs (pack ID, Chinese title, domain tags, top capability summaries, OAuth status) used by Stage 1 Pack Router.
- **TimelineRun**: Asynchronous streaming execution unit (`run_id`, `idempotency_key`, `timeline_id`, `status`, `cancelable`) fanning out SSE frames across replicas.
- **A2UIProtocolCatalog**: Shared versioned component catalog in `@fde/a2ui-kit` exported identically to both `/agent/` and `/h5/`.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With 50 installed packs, cross-pack natural language routing selects the correct target pack and capability with ≥ 95% accuracy in benchmark suites while keeping Stage 1+2 prompt overhead under 1,500 tokens.
- **SC-002**: First SSE streaming event (`thinking` or `tool_progress`) arrives within 500ms of message submission, cross-replica reconnect with `Last-Event-ID` loses 0 frames, and PostgreSQL write volume drops by ≥ 90% compared to per-token writes.
- **SC-003**: `ui/` (`/h5/`) production bundle remains under 150KB gzipped with zero duplicated session/confirm client code outside `@fde/a2ui-kit`.
- **SC-004**: Web table export, multimodal attachment prefill with low-confidence highlighting, and H5 non-disruptive read-only follow-up all pass automated component and E2E tests with 100% existing test suites green.
