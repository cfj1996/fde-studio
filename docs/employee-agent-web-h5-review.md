# FDE 用户端（助理 Web + 视图 H5）功能与架构联合评审报告

> **评审日期**：2027-01-01
> **代码基线**：`main` @ `d6a5f5f`
> **锁定前提**：**单会话 IM 时间线**（类企微/钉钉/微信单聊，不做左侧多会话列表）
> **评审定案**：`F1=A`（同主域双独立构建 + 协议组件下沉 `@fde/a2ui-kit`）、`F2=A`（发起人短期受限 OAuth 委派执行）、`F3=B`（单活草稿 + 分包 Focus 槽 + 两级跨包路由 + 开启新话题分割线）、`F4=B`（企业级 IM 机器人与 Cron 规则迁回 Hub 中台，员工端仅留个人提醒与业务授权）、`F5`（按 `Spec 016` → `Spec 017` 分两期 TDD 落地）

---

## 一、核心诊断：本仓 `d6a5f5f` 暴露的 6 个 P0 致命缺陷

1. **P0-1 安全红线击穿**
   - `agent-web/server/internal/channels/biz_bridge.go:92-98` 下发明文 `?bind_im_user=<extID>`，`httpapi/handlers_im_bind.go:20-50` 无签名/一次性校验且 `ON CONFLICT DO UPDATE` 覆盖写入 → **任意员工可劫持他人 IM 绑定**。
   - `agent-web/server/cmd/agent-web/main.go:168-174` 为 `brain.Assistant` 注入全局共享 `StaticTokenExchanger` → 击穿按人权限与审计。
   - `agent-web/server/internal/httpapi/handlers_ops.go:240-272` `PUT /api/v1/channels` 无管理员 RBAC 且信任请求体 `TenantID` → 普通员工可跨租户篡改 IM 机器人。
   - `bizsession/orchestrator.go:448-451` 空 `TenantID` 跳过租户校验；`httpapi/handlers_chat.go:138-141` SSE 未命中属主时 Fail-Open 放行。
2. **P0-2 单会话写放大与多副本并发崩塌**
   - `biz_sessions` 将全量 `Messages`/`Operations`/`ActiveDraft` 塞入单行 `snapshot JSONB` 且吞掉 `ErrSessionConflict`，单人 1 万条消息时单行达 10–50MB（TOAST 膨胀 + OOM）。
   - `HandleMessage` 持 `rec.mu.Lock()` 执行 12s LLM + 20s Hub HTTP；`session_store_pg.go` 与 `oauth_service.go` 仅用进程内锁刷新令牌，多副本并发刷新会触发重放检测吊销整条 `family_id` 踢人下线；`brain/stream_hub.go` 内存 map 无淘汰机制。
3. **P0-3 跨人审批断链 & IDOR 死锁**
   - `0b34c2d` 已删除原 `hub/internal/approval/`，现行 `confirm.go` / `runtime_service.go` 硬锁死“发起人=执行人=同 Session”，且 `RunPackFlow` 未注入 `CommitGate`。转发 `?session_id=` 给主管既 403 又会泄露整条私密历史。
4. **P0-4 伪单会话 & 强绑 `pack_id`**
   - `BizAgentView.tsx` 每次挂载都 `createSession`、`App.tsx` 切导航直接卸载对话页（刷新/切页丢草稿）；`HostedA2UIPage.tsx` 无参要求员工手输 `pack_id`；`LLMIntentParser` 把全量操作塞进单 Prompt，20–100 包必超窗口。
5. **P0-5 双前端代码重复 & 角色越界**
   - `agent-web/web/` 与 `ui/` 重复实现会话客户端与 `ConfirmDiffCard`（`@fde/a2ui-kit` 协议卡未导出）；员工端露出企业级 `IMChannelsView`、手写 Cron 表单与 `live/demo` 徽章。
6. **P0-6 单会话跨包上下文投毒**
   - `brain/assistant.go` 将上游回包裸拼入全局历史，且 `RunPackFlow` 未实时穿透校验上游 `permission_keys`。

---

## 二、目标架构：Web 端与 H5 端边界与分工

- **FDE 助理 Web（`/agent/`，桌面 + 移动 PWA 唯一主壳）**
  - **无左侧多会话栏**；左栏仅极简导航（`对话` / `待办审批` / `个人提醒` + 底部个人账号与 OAuth 授权）。
  - 中栏为 **持久化单聊时间线**（SSE 流式、Markdown、时间戳、`开启新话题` 分割线、多模态附件与语音转写）；右栏为 **A2UI Artifact 侧滑抽屉**；顶栏常驻 **吸顶待办胶囊**（`待我审批 · 未提交草稿`）。
- **FDE 视图 H5（`/h5/`，超轻量 `<150KB gzip` 瞬时办事微应用）**
  - 不做完整聊天壳、消灭手填 `pack_id`，专职承接企微/钉钉/飞书卡片点进来的 3 类直达页：
    1. 独立审批单 `/h5/approvals/:approvalId`（Diff 对比 + 批准/驳回/受控修订 + 底部可折叠轻量追问条）；
    2. 移动复杂表单 `/h5/draft/:draftId`（`MobileBottomSheet` + 拍照/语音）；
    3. 一次性签名 IM 绑定与 OAuth 授权回跳页。
- **坚决砍出员工端**：左侧多会话列表、企业级 `IMChannelsView`（迁 Hub 中台）、员工手写 Cron 表单（规则迁 Hub，员工仅留订阅开关）、顶栏强切 `pack_id` / 版本号 / `live·demo` 徽章、H5 手输 `pack_id` 入口。

---

## 三、双端功能规划矩阵

| 级别 | FDE 助理 Web（`/agent/`） | FDE 视图 H5（`/h5/`） |
| :--- | :--- | :--- |
| **P0（生产必做）** | 唯一持久化单时间线（游标分页 + 断点续填）、两级跨包自动路由、SSE 流式 + 停止 + Markdown、顶栏待办审批胶囊与抽屉、A2UI 侧滑表单/Diff/回读回执、全链路安全止血 | IM 免登 SSO（保留密码降级）、独立审批页 `/h5/approvals/:id`、移动表单 `/h5/draft/:id`、完成后回写主时间线、审批中途过期单包 OAuth 续权 |
| **P1（体验跃升）** | 「开启新话题」上下文分割线、多模态附件抽取预填 + 语音转写、宽表服务端分页/筛选/CSV 导出 + 数据来源时间戳、`/` 快捷技能与时间线检索、个人巡检订阅开关 | 底部可折叠轻量追问/语音条、手机拍照/扫码传凭证预填表单、大表冻结列与导出 |
| **P2（长期演进）** | 常用指令模板、批量长任务进度面板、回答纠偏（👍/👎 反哺 Studio） | 弱网草稿暂存、深色模式 |

---

## 四、分期 Spec 落地路线

1. **[Spec 016](../specs/016-single-session-timeline-approval-hardening/spec.md)**：用户端安全止血 + 无状态单时间线持久化 + 轻量 CAP v1.5 跨人审批与待办 Inbox 闭环。
2. **[Spec 017](../specs/017-cross-pack-routing-sse-a2ui-v2/spec.md)**：跨包两级动态路由 + Redis SSE 流式/中止 + Web/H5 极简单会话界面重塑与 `@fde/a2ui-kit` v2 协议组件下沉。
