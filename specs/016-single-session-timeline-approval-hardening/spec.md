# Feature Specification: Single-Session Persistent Timeline, Multi-Actor Approval Closure & Employee Agent Security Hardening

**Feature Branch**: `016-single-session-timeline-approval-hardening`

**Created**: 2027-01-01

**Status**: Draft

**Input**: User description: "锁定单会话 IM 时间线（不做多会话列表），落实用户端（助理 Web `/agent/` + 视图 H5 `/h5/`）4 人架构评审定案 F1–F5 的第一期：全面封堵安全与多副本 P0 漏洞、将 `biz_sessions` 单行 JSONB 改造为无状态持久化单时间线（刷新/切页不断点）、在 Hub 重建轻量 CAP v1.5 跨人审批与 `CommitGate` 闭环，并在 Web/H5 落地独立审批单 `/h5/approvals/:approvalId` 与待办收件箱。"

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 无缝持久化单会话时间线（刷新、切页、跨端不断点） (Priority: P1)

作为企业一线员工，我希望无论在助理 Web 端刷新浏览器、切换导航页、完成业务系统 OAuth 回调，还是在手机 H5 完成填单后回到电脑端，看到的始终是属于我的**唯一一条连续单聊时间线**，正在填写的表单草稿和近期历史消息永不丢失，且支持向上翻查数千条历史记录而不卡顿。

**Why this priority**: 单会话连续性是整个员工端的心智根基；当前每次挂载新建空白会话且整包 JSONB 覆盖写入，既丢草稿又会在万级消息下直接打爆数据库。

**Independent Test**: 员工登录 Web 端发起对话并进入未提交表单草稿 → 刷新浏览器并切换到「待办」再切回「对话」 → 验证历史消息与草稿完整恢复、未新建空白会话；向同一时间线追加 5,000 条消息后验证追加写延迟恒定且游标向上分页正常返回。

**Acceptance Scenarios**:

1. **Given** 员工已登录并拥有持久化主时间线，**When** 刷新浏览器、切换侧边栏视图或完成 OAuth 回调返回对话页，**Then** 系统加载同一唯一主时间线并原样恢复活跃草稿与最近 50 条消息，绝不重建空白会话。
2. **Given** 员工主时间线已累积超过 5,000 条消息，**When** 员工向上滚动加载更早历史，**Then** 系统通过单调游标分页返回上一页 50 条消息，且新发言仅执行追加写而非整包重写历史。
3. **Given** 员工在时间线中点击「开启新话题」（或输入 `/new`），**When** 确认开启新话题，**Then** 时间线中插入一条清晰的话题分割线（上方历史完整保留可翻查），后续对话的 AI 上下文仅截断到该分割线之后，避免历史无关业务污染当前指令；若当前存在未提交草稿，系统先提示挂起或放弃草稿。
4. **Given** 员工在多端（Web 与 H5）同时操作同一时间线，**When** 任一端写入新消息或更新草稿状态，**Then** 系统通过乐观锁版本校验防止并发覆盖，并将状态变更同步回主时间线。

---

### User Story 2 - 独立跨人两阶段审批与待办收件箱闭环（严禁分享私密会话） (Priority: P1)

作为发起业务变更的员工 A 与负责把关的主管 B，我希望员工 A 发起的高风险写操作（如批量改价、商品上下架）进入待审批队列后，主管 B 能在自己的 Web 顶栏「待办审批」抽屉或手机企微/钉钉推送的独立审批链接 `/h5/approvals/:approvalId` 中，只看到该笔变更的脱敏 Diff 卡片（绝对看不到 A 的私密聊天记录），并完成批准、驳回（附理由）或受控修订；审批通过后系统执行单次写入与权威回读，并将含审计编号的回执同步回写至 A 的单会话时间线与 B 的已办列表。

**Why this priority**: 企业严肃生产写操作无法靠“发起人自确认”闭环；必须彻底解耦“私密单会话 IDOR 边界”与“跨人带外审批”。

**Independent Test**: 员工 A 在单会话中提交需审批写草稿 → 验证 A 无法自审批执行且无法获取执行令牌 → 员工 A 把自己的 `session_id` 转发给同租户 B 或主管 C 时全部返回 403 → 主管 C 打开 `/h5/approvals/:approvalId` 仅看到脱敏 Diff 卡片（零 A 历史泄露）→ C 点击批准后触发单次写入与权威回读，最终回执同步出现在 A 的时间线与 C 的已办中；若执行结果超时不确定，状态进入人工复核并仅提供只读对账动作。

**Acceptance Scenarios**:

1. **Given** 员工 A 提交了一个需上级审批的写草稿，**When** 系统生成不可变审批计划（固化 `plan_digest`、变更前后 Diff、包指纹与策略纪元），**Then** A 的时间线展示「待审批」实时状态卡（A 仅可撤回或催办，无法自执行）。
2. **Given** 审批单已路由给主管 B，**When** B 在 Web 端「待办审批」抽屉或 H5 `/h5/approvals/:approvalId` 打开该单据，**Then** B 仅看到该笔变更的结构化 Before/After Diff 与风险提示，绝不暴露 A 的其他会话历史；无关第三方员工访问同一链接一律返回 403。
3. **Given** 主管 B 点击「批准」，**When** 后端核验 `approver != initiator`、独立审批会话未重放、`plan_digest` 未篡改以及实时权限与 `policy_epoch` 均有效，**Then** 系统使用发起人 A 的受限委派令牌原子锁定对象并执行单次写入 + 权威回读，将带审计 ID 的成功回执回写 A 的时间线与 B 的已办。
4. **Given** 审批通过时发起人 A 的业务系统 OAuth 令牌已过期，**When** 执行器检测到单包 401，**Then** 保留原审批计划与草稿版本，向 A 发送「单包一键续权后自动续跑」提醒，不破坏其他业务包授权且不重复写入。
5. **Given** 主管 B 点击「驳回」并填写理由，**When** 驳回完成，**Then** 审批单终态为已驳回，理由立即回写到 A 的单会话时间线且允许 A 基于原草稿修改重提。
6. **Given** 写入执行发生超时导致结果不确定，**When** 网关捕获不确定错误，**Then** 严禁自动重试写请求，将单据置为 `manual_review` 并在回执卡暴露「只读对账」按钮。

---

### User Story 3 - 用户端安全止血、角色边界收敛与多副本高可用 (Priority: P1)

作为企业安全与平台管理员，我希望普通员工无法劫持他人 IM 绑定、无法跨租户篡改 IM 机器人配置、无法借助进程内共享凭证越权调用能力包，也不会在多副本部署下因并发刷新令牌被误踢下线，且企业级 IM 渠道配置与 Cron 巡检规则全部收敛到 FDE 中台管理员侧。

**Why this priority**: 现网代码存在明文 IM 绑定接管、全员静态凭证、无 RBAC 跨租户改通道与 SSE Fail-Open 等 P0 高危漏洞，必须在任何新体验上线前彻底封堵。

**Independent Test**: 自动化红队门禁测试覆盖：重放/篡改 IM `bind_code` 被拒、普通员工调 `PUT /api/v1/channels` 返回 403、空 `TenantID` 与未知 `run_id` SSE 订阅全部 401/403、Pack A 恶意提示注入无法越权触发 Pack B 写入、2 个并发副本同时刷新同一员工令牌仅触发 1 次上游刷新且零误吊销。

**Acceptance Scenarios**:

1. **Given** 员工在企微/钉钉/飞书发起账号绑定，**When** 系统签发 5 分钟一次性加密签名 `bind_code`，**Then** 核销后即失效，重放、篡改或试图覆盖他人已绑定账号一律返回 400/403。
2. **Given** 普通 `member` 员工已登录助理端，**When** 访问助理 Web 界面或直接请求企业级 IM 渠道修改接口，**Then** 界面不展示企业级 IM 机器人配置、手写 Cron 表单与 `live/demo` 调试徽章，接口层强制返回 403（企业级 IM 与巡检规则管理收归 FDE 中台 `/hub/`）。
3. **Given** 员工发起任意 MCP 或能力包调用，**When** 后端转发请求至 Hub，**Then** 强制携带该员工实名短期凭证（彻底废除全局静态令牌），Hub 逐动作实时穿透校验上游权限且所有 FlowLang 写流强制经过提交审批门禁。
4. **Given** 同一时间线内上游包 A 返回的业务数据含恶意提示注入指令，**When** 数据进入 AI 上下文，**Then** 仅注入截断后的结构化摘要并用不可信数据定界符物理隔离，严禁自动触发其他包的写操作。
5. **Given** 2 个以上的助理后端副本并发服务 10,000 在线员工，**When** 同一员工触发并发令牌刷新或员工账号被禁用导致 `policy_epoch` 递增，**Then** 分布式单飞锁保证仅发生 1 次上游刷新（零重放误吊销），且被禁用员工的定时巡检与在途会话立即熔断失效。

---

### Edge Cases

- 员工将个人单会话深链（含 `session_id`）直接转发给同事或主管 → 必须严格拒绝（403），仅允许通过 `/h5/approvals/:approvalId` 共享独立脱敏审批视图。
- 审批等待期间业务包发生破坏性 `MAJOR` 升级 → 对比 `pack_digest` 不一致时自动将待审单据置为因升级失效并提示发起人按新版重新提交。
- 员工离线或网络抖动导致多次点击「批准」或「确认」 → 幂等键保证最多执行 1 次下游写入，重复请求返回同一终态回执。
- 员工无任何待办且直接打开 `/h5/` 根地址 → 展示清晰的「我的待办审批 + 我的常用快捷入口」，绝不要求手填 `pack_id`。

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST maintain exactly one persistent primary timeline per `(tenant_id, user_id)` backed by append-only message storage with monotonic sequence cursor pagination (`before_seq` / `after_seq`) and optimistic concurrency checks on lightweight timeline pointers (`active_draft_ref`, `focus_by_pack`, `last_topic_seq`).
- **FR-002**: System MUST support inserting a `topic_boundary` divider in the single timeline to reset LLM context while keeping all prior timeline history intact and scrollable, and MUST prompt to park or discard any active draft before resetting.
- **FR-003**: System MUST decouple cross-actor approval from private single-session ownership via an immutable approval plan resource (`/h5/approvals/:approvalId` + Web Inbox) enforcing `approver != initiator`, single-use out-of-band approval session verification, `plan_digest` & `policy_epoch` checks, approve/reject/controlled-revise actions, authoritative readback, and read-only `reconcile` for uncertain outcomes.
- **FR-004**: System MUST wire every FlowLang write flow through the mandatory approval/commit gate and execute approved writes using the initiator's scoped delegated OAuth token by default (with single-pack re-auth resume on mid-approval 401 expiry).
- **FR-005**: System MUST replace plaintext `?bind_im_user=` with 5-minute single-use signed `bind_code` binding that refuses hijacking or overwriting existing bindings.
- **FR-006**: System MUST remove global static MCP tokens, enforce per-user short-lived Hub JWTs and live upstream `permission_keys` checks on every pack flow, enforce Fail-Closed 401/403 on empty `tenant_id` and unknown SSE `run_id`, and isolate untrusted tool output payloads from system instructions.
- **FR-007**: System MUST enforce distributed single-flight locking for concurrent Hub JWT and upstream OAuth refreshes, remove blocking remote I/O from per-session mutex locks, add TTL eviction to in-memory run registries, and enforce live `policy_epoch` revocation checks on scheduled automations.
- **FR-008**: System MUST remove enterprise IM bot configuration, raw Cron authoring, manual `pack_id` text input on H5, and `live/demo` developer badges from normal employee views, retaining only personal notification preferences, OAuth bindings, and the Inbox drawer/home.

### Key Entities

- **EmployeeTimeline**: Unique persistent single-session header per `(tenant_id, user_id)` holding `active_draft_ref`, `focus_by_pack`, `last_topic_seq`, and CAS `version`.
- **TimelineMessage**: Append-only ordered record (`timeline_id`, `seq`, `kind` including `topic_boundary`, `origin_channel`, `pack_id`, `payload`).
- **ApprovalPlan**: Immutable multi-actor write approval record (`approval_id`, `tenant_id`, `env`, `initiator_user_id`, `approver_route`, `plan_digest`, `pack_digest`, `before/proposed/diff`, `status`, `audit_id`, `readback`).
- **ImBindChallenge**: Short-lived (5 min) single-use signed binding challenge mapping an external IM user to an authenticated employee without allowing overwrite hijacking.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Refreshing or navigating away and back in Agent Web preserves 100% of timeline history and in-progress draft fields across 100% of test runs without creating duplicate blank sessions.
- **SC-002**: Appending messages to a timeline with 5,000+ historical messages maintains constant O(1) write latency (P99 under 50ms in database tests) with zero full-history JSONB rewrites.
- **SC-003**: 100% of red-team security gates pass: cross-user `session_id` forwarding returns 403, unauthorized `/h5/approvals/:id` returns 403, replayed/tampered `bind_code` returns 400/403, member `PUT /api/v1/channels` returns 403, and concurrent dual-replica token refresh triggers exactly 1 upstream refresh with zero `family_id` false revocations.
- **SC-004**: An end-to-end multi-actor approval flow (Employee A submits write → Manager B approves on `/h5/approvals/:id` without seeing A's chat history → authoritative readback verified → receipt synced to A's timeline & B's Inbox) completes with 0 privilege leaks and 100% audit traceability.
