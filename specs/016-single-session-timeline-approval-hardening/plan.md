# Implementation Plan: Single-Session Persistent Timeline, Multi-Actor Approval Closure & Employee Agent Security Hardening

**Branch**: `016-single-session-timeline-approval-hardening` | **Date**: 2027-01-01 | **Spec**: [spec.md](./spec.md)

## Summary

在锁定「**单会话 IM 时间线（无左侧多会话列表）**」的前提下，完成用户端（FDE 助理 Web `/agent/` + FDE 视图 H5 `/h5/`）与运行底座（FDE Hub `/hub/`）第一期工程闭环：
1. **安全红线止血与多副本高可用（P0）**：
   - 废除明文 `?bind_im_user=` 覆盖绑定，改为 5 分钟一次性 HMAC 签名 `bind_code`（`im_bind_challenges` 表），拒绝覆盖他人已绑定账号（403/409）。
   - 彻底删除认证员工链路中的全局 `StaticTokenExchanger(cfg.HubToken)`，强制透传员工实名短期 Hub JWT。
   - `PUT /api/v1/channels` 及 IM 变更接口强制校验 `tenant_admin` / `operator` 角色（普通 `member` 返回 403）且强制取已验签 Principal 的 `tenant_id`。
   - `bizsession/orchestrator.go` 空 `TenantID` 强制 Fail-Closed 返回 401/403；`handlers_chat.go` SSE 属主查无命中强制返回 403/404（禁止 Fail-Open）。
   - 将 `oauth_service.go`（Hub）与 `session_store_pg.go`（Agent Server）的令牌刷新进程内锁升级为分布式单飞锁（PostgreSQL Advisory Lock / Redis 锁，单测保留内存回退），消除多副本并发刷新误触发重放吊销；非 Demo 模式替换 `StaticUserActiveChecker` 为实时 Hub `policy_epoch` 校验，停用员工自动暂停巡检（`paused_revoked`）；为 `brain/stream_hub.go` 与 `httpapi/server.go` 内存 map 补齐 TTL 淘汰，为 `channels/manager.go` 补齐 Leader 锁续租心跳。
2. **无状态单会话持久化时间线（P0）**：
   - 在 `agent-web/server`（`fde_studio` 库）新增 `timelines` 与只追加 `timeline_messages` 表，废除 `biz_sessions.snapshot JSONB` 整包覆盖写放大；`GET /api/v2/agent/timeline` 支持 Keyset 游标分页（`before_seq` / `after_seq`）；`POST /api/v2/agent/timeline/topic-reset` 插入 `topic_boundary` 分割线（存在活跃草稿时需显式 `park_draft` / `discard_draft`）并 CAS 更新 `last_topic_seq`。
   - 将 LLM 与 Hub 远程网络 I/O 移出 `rec.mu.Lock()`，改用 `version` CAS 提交轻量状态指针；上游工具输出用 `<untrusted_pack_data pack="...">` 截断摘要包裹，且仅送入 `last_topic_seq` 之后最多 20 轮上下文。
3. **轻量 CAP v1.5 跨人两阶段审批与 `CommitGate` 闭环（P0）**：
   - 在 Hub（`fde_hub` 库）新建 `biz_approval_plans` 表与 `/api/v2/bizruntime/approvals*` 完整接口族，强制 `approver_uid != initiator_uid`、一次性 `jti` 防重放、`plan_digest` / `pack_digest` / 实时 `policy_epoch` 校验，批准后使用发起人短期受限委派 OAuth 执行单次写入 + `engine/commit_readback.go` 权威回读；中途 401 转 `oauth_pending` 保留草稿与审批单支持单包续权续跑；超时不确定转 `manual_review`（严禁自动重写），仅允许只读 `/reconcile`。
   - 修复 `RunPackFlow` 绕过 `CommitGate` 与跳过实时上游 `permission_keys` 校验的漏洞。
   - 保持 `session_id` 严格私有（跨人返回 403），由 Agent Server 代理 `/api/v2/agent/approvals*` 向 Web 顶栏「待办审批」抽屉与 H5 `/h5/approvals/:approvalId` 仅暴露脱敏 Diff，并在终态将回执回写发起人单时间线。
4. **角色收敛与双端协议组件下沉（P0）**：
   - `@fde/a2ui-kit` 统一导出 `ConfirmDiffCard`、`ExecutionReceiptCard` 与轻量化 `timelineClient` / `approvalClient`，消除 `agent-web/web` 与 `ui` 双份重复代码。
   - 员工端 Web 移除多会话侧栏、企业级 `IMChannelsView`、手写 Cron 表单与 `live/demo` 徽章；H5 移除手输 `pack_id` 入口并落地 `/h5/approvals/:approvalId`、`/h5/draft/:draftId` 与 `/h5/bind?bind_code=...`。

## Technical Context

**Language/Version**: Go 1.24 (`hub/`, `agent-web/server/`) · TypeScript 5.x / React 19 (`packages/a2ui-kit/`, `agent-web/web/web`, `ui/`)  
**Primary Dependencies**: `jackc/pgx/v5`, `redis/go-redis/v9`, `golang-jwt/jwt/v5` (Go); `react`, `vitest`, `@testing-library/react`, `vite` (Frontend)  
**Storage**: 物理隔离双库（PostgreSQL 16：`fde_hub` 存 `biz_approval_plans` 与 OAuth/Pack 运行态；`fde_studio` 存 `timelines`、`timeline_messages`、`im_bind_challenges`）+ Redis（分布式单飞锁/缓存）；生产环境禁止静默降级内存实现  
**Testing**: `go test -count=1 ./...`（`hub/` 与 `agent-web/server/`）、`vitest` + `tsc --noEmit` + `vite build`（`packages/a2ui-kit/`、`agent-web/web/`、`ui/`）、Docker PG16 双库幂等迁移校验、`bash scripts/check-file-size.sh`  
**Target Platform**: Linux/Windows Go 服务 + 桌面/移动浏览器 Web (`/agent/`) + 微信/企微/钉钉/飞书内嵌 H5 (`/h5/`)  
**Project Type**: Multi-service DDD runtime (`hub` + `agent-web/server`) + shared UI protocol SDK (`@fde/a2ui-kit`) + dual frontend shells (`agent-web/web`, `ui`)  
**Performance Goals**: 单时间线追加写 O(1) P99 `< 50ms`（5,000+ 历史消息场景零 JSONB 重写）；H5 首屏产物 gzip 总计 `< 150KB`  
**Constraints**: 严格遵守文件行数红线（Go ≤ 500、TS/TSX ≤ 400、React 组件 ≤ 300、单函数 ≤ 80）；零 PII 写入审批日志/跨人响应；禁止 `?bind_im_user=` 与全局静态令牌  
**Scale/Scope**: 支撑 10,000 在线员工、多副本水平扩容、单员工 10,000+ 条连续单时间线消息

## Constitution Check

*GATE: Evaluated against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) v1.2.0.*

| 宪法原则 | 状态 | 核验说明 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | `fde_hub`（`hub/`：`biz_approval_plans`、CommitGate、OAuth 委派）与 `fde_studio`（`agent-web/server/`：`timelines`、`timeline_messages`、`im_bind_challenges`）数据库物理隔离；Go 侧严守 `model → repository → service → handler` 四层分层。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | 生产/非 Demo 模式强制使用真实 PG 持久化、分布式单飞锁与实时 `policy_epoch` 检查，缺失配置 Fail-Fast。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 先完成 `spec.md` BDD 验收场景，所有后端/前端任务按 Red → Green → Refactor 执行。 |
| **IV. 安全红线** | ✅ PASS | 一次性 HMAC `bind_code`、废除静态令牌、管理员 RBAC + Principal `tenant_id`、Fail-Closed 401/403、CAP v1.5 防自审批与防重放 `jti`、`policy_epoch` 实时撤权、`<untrusted_pack_data>` 隔离。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | 企业级 IM 与 Cron 配置迁回 `/hub/` 中台；静态资源统一使用 `${import.meta.env.BASE_URL}`；保持 `/agent/`、`/h5/`、`/hub/` 前缀规范。 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | 按子域拆分 `approval_*.go`、`timeline_*.go`、`ConfirmDiffCard.tsx`、`ExecutionReceiptCard.tsx` 等独立文件，严守 Go ≤ 500、TS ≤ 400、React ≤ 300、函数 ≤ 80。 |
| **VII. 高级架构师批判性评审与协作纪律** | ✅ PASS | 完整落地 `docs/employee-agent-web-h5-review.md` 4 人评审定案 F1–F5 及 6 项 P0 止血项。 |

## DDD Bounded Contexts & Database DDL

### 1. Hub `approval / bizruntime` 限界上下文（`fde_hub` · `hub/internal/storage/postgres_schema.sql`）
幂等新增表 `biz_approval_plans`：
```sql
CREATE TABLE IF NOT EXISTS biz_approval_plans (
    approval_id          TEXT PRIMARY KEY,
    tenant_id            TEXT NOT NULL,
    env                  TEXT NOT NULL CHECK (env IN ('dev', 'staging', 'prod')),
    pack_id              TEXT NOT NULL,
    pack_version         TEXT NOT NULL,
    pack_digest          TEXT NOT NULL,
    session_id           TEXT NOT NULL DEFAULT '',
    draft_id             TEXT NOT NULL DEFAULT '',
    draft_revision       INTEGER NOT NULL DEFAULT 0,
    operation_id         TEXT NOT NULL,
    initiator_user_id    TEXT NOT NULL,
    approver_route       TEXT NOT NULL,
    status               TEXT NOT NULL CHECK (status IN (
        'pending_approval', 'dispatching', 'executed', 'rejected',
        'manual_review', 'expired_by_upgrade', 'withdrawn', 'oauth_pending'
    )),
    plan_digest          TEXT NOT NULL,
    before_json          JSONB NOT NULL DEFAULT '{}'::jsonb,
    proposed_json        JSONB NOT NULL DEFAULT '{}'::jsonb,
    diff_json            JSONB NOT NULL DEFAULT '[]'::jsonb,
    editable_fields_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    decided_by           TEXT NOT NULL DEFAULT '',
    decision_reason      TEXT NOT NULL DEFAULT '',
    audit_id             TEXT NOT NULL DEFAULT '',
    readback_json        JSONB NOT NULL DEFAULT '{}'::jsonb,
    policy_epoch         INTEGER NOT NULL DEFAULT 0,
    used_jti             TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at           TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_biz_approval_plans_tenant_approver
    ON biz_approval_plans (tenant_id, env, approver_route, status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_biz_approval_plans_tenant_initiator
    ON biz_approval_plans (tenant_id, env, initiator_user_id, created_at DESC);
```

### 2. Agent Server `timeline / channels` 限界上下文（`fde_studio` · `agent-web/server/internal/store/postgres_schema.sql`）
幂等新增 3 张表：
- `timelines (timeline_id PK, tenant_id, user_id, active_draft_ref JSONB, focus_by_pack JSONB, active_run_id, last_topic_seq BIGINT, version BIGINT, updated_at, UNIQUE (tenant_id, user_id))`
- `timeline_messages (timeline_id, seq BIGINT, msg_id, role, kind, origin_channel, pack_id, run_id, payload JSONB, created_at, PRIMARY KEY (timeline_id, seq))`（严格只追加写，零整包 JSONB 覆写）
- `im_bind_challenges (challenge_id PK, tenant_id, channel_type, ext_user_id, code_hash TEXT UNIQUE, expires_at TIMESTAMPTZ, consumed_at TIMESTAMPTZ, consumed_by_user_id TEXT, created_at TIMESTAMPTZ)`

## HTTP API & Protocol Contracts

### 1. Hub CAP v1.5 多角色审批 API（`/api/v2/bizruntime/approvals*`）
| 方法与路径 | 权限与安全不变量 | 核心行为 |
| :--- | :--- | :--- |
| `POST /api/v2/bizruntime/approvals` | 已认证发起人 | 固化 `plan_digest`/`pack_digest`/`before/proposed/diff`；低风险自确认允许直接执行，高风险/跨人进入 `pending_approval` 且**绝不返回可执行审批令牌给发起人** |
| `GET /api/v2/bizruntime/approvals?role=approver\|initiator&status=` | 同租户按身份过滤 | 返回当前用户的待审批/我发起的收件箱列表 |
| `GET /api/v2/bizruntime/approvals/{approvalId}` | **严格 ACL**：仅同租户发起人或授权审批人，无关用户 `403/404` | 返回脱敏 Diff 与状态，**严禁泄露发起人会话历史** |
| `POST /api/v2/bizruntime/approvals/{approvalId}/approve` | `approver_uid != initiator_uid`、单次 `jti`、校验 `plan_digest`/`pack_digest`/实时 `policy_epoch` | 使用发起人受限 OAuth 令牌执行单次写 + `commit_readback.go` 回读；401 → `oauth_pending`；超时不确定 → `manual_review`（禁自动重试） |
| `POST /api/v2/bizruntime/approvals/{approvalId}/reject` | 授权审批人 + 必填 `reason` | 终态 `rejected`，记录 `decided_by` 与 `decision_reason` |
| `POST /api/v2/bizruntime/approvals/{approvalId}/revise` | 授权审批人，仅限 `editable_fields` | 重跑确定性护栏后更新 `proposed_json`/`diff_json`/`plan_digest` |
| `POST /api/v2/bizruntime/approvals/{approvalId}/reconcile` | 仅限 `manual_review` 状态 | 只读回读对账确认最终态 |
| `POST /api/v2/bizruntime/approvals/{approvalId}/withdraw` | 仅发起人且状态 `pending_approval` | 撤回审批单置为 `withdrawn` |
| `POST /api/v2/bizruntime/approvals/{approvalId}/resume-after-oauth` | 仅发起人续权后且状态 `oauth_pending` | 沿用同一幂等键续跑已批准写入与回读 |

### 2. Agent Server 单时间线、审批代理与安全绑定 API
- `GET /api/v2/agent/timeline?before_seq=&after_seq=&limit=50`：按 `(tenant_id, user_id)` 自动加载或创建唯一主时间线，Keyset 游标分页返回 `{ timeline, messages, has_more, next_before_seq, latest_seq }`（`kind`：`text|topic_boundary|oauth_prompt|disambiguate|confirm_diff|approval_card|execution_report|a2ui_view|error|draft_conflict`）。
- `POST /api/v2/agent/timeline/topic-reset`：插入 `kind='topic_boundary'` 分割线并通过 `version` CAS 更新 `last_topic_seq`；存在活跃草稿且未传 `park_draft=true` 或 `discard_draft=true` 时返回 `409 active_draft_exists`。
- 单时间线草稿操作（免 `session_id`）：`PATCH /api/v2/agent/timeline/draft`、`POST /api/v2/agent/timeline/draft/{finish,confirm,discard}`。
- `/api/v2/agent/approvals`（返回 `{ approvals, counts: { pending_approval, active_drafts } }`）、`GET /api/v2/agent/approvals/{approvalId}`（返回 `{ approval }`）及 `POST /api/v2/agent/approvals/{approvalId}/{approve,reject,revise,reconcile,withdraw,resume-after-oauth}`：透传员工实名短期 JWT 代理至 Hub CAP v1.5，并在批准/驳回/对账终态将回执卡追加写入发起人的单时间线；私有 `session_id` 跨人访问严格 `403`。
- `POST /api/v1/channels/bind`（兼容别名 `/api/v1/im/bindings`）：核销 5 分钟一次性 HMAC 签名 `bind_code`（废除 `?bind_im_user=`，H5 深度链接为 `/h5/bind?bind_code=...`），失效/重放返回 `400`，禁止覆盖他人已有绑定（`403/409`）。
- `PUT /api/v1/channels`：仅限 `tenant_admin` / `operator`（普通 `member` 返回 `403`），强制以 Principal `tenant_id` 覆盖请求体租户字段。

## Security Invariants (Red-Team Gates)

1. **零明文 IM 接管**：不存在 `?bind_im_user=` 参数消费路径；`bind_code` 过期、重放、签名篡改或冲突覆盖 100% 拒绝。
2. **零全局静态 MCP 凭证**：员工业务流全部使用调用方实名短期 Hub JWT，且不向浏览器 JSON 泄露上游凭证。
3. **零 Fail-Open 越权**：空 `TenantID` → `401/403`；未知或非本人 SSE `run_id` → `403/404`；跨人访问 `session_id` → `403`；无关第三方访问 `/approvals/{id}` → `403/404`。
4. **不可绕过写入门禁**：`RunPackFlow` 全部写流经 `CommitGate` 且实时穿透校验上游 `permission_keys`；高风险跨人审批严禁自批。
5. **跨包提示注入隔离**：上游回包截断摘要后包裹于 `<untrusted_pack_data pack="...">`，永不直接拼接为高权指令。

## Project Structure

### Documentation (this feature)

```text
specs/016-single-session-timeline-approval-hardening/
├── spec.md                       # 需求规格与 BDD 验收场景（US1–US3）
├── plan.md                       # 本文件（DDD 边界、双库 DDL、API 契约与安全不变量）
└── tasks.md                      # 分阶段 TDD 红绿重构可执行任务清单
```

### Source Code (repository root)

```text
hub/
└── internal/
    ├── storage/
    │   └── postgres_schema.sql          # [MOD] 幂等新增 biz_approval_plans 表与索引
    └── bizruntime/
        ├── approval_models.go           # [NEW] CAP v1.5 审批计划模型与状态机常量（≤250行）
        ├── approval_store.go            # [NEW] ApprovalStore 接口 + PG/内存实现（≤380行）
        ├── approval_service.go          # [NEW] 跨人审批、防自审批/防重放、委派 OAuth 执行与回读对账（≤450行）
        ├── approval_handler.go          # [NEW] /api/v2/bizruntime/approvals* 薄 HTTP 适配层（≤320行）
        ├── approval_test.go             # [NEW] 全链路 CAP v1.5 单测（含 401/403/jti/oauth_pending/manual_review）
        ├── runtime_service.go           # [MOD] 修复 RunPackFlow 强制注入 CommitGate 与 live permission_keys
        └── oauth_service.go             # [MOD] 进程内 bindingLocks 升级为分布式单飞锁（PG Advisory / Redis）

agent-web/server/
├── cmd/agent-web/main.go                # [MOD] 移除认证员工路径的全局 StaticTokenExchanger
└── internal/
    ├── store/
    │   ├── postgres_schema.sql          # [MOD] 幂等新增 timelines、timeline_messages、im_bind_challenges
    │   ├── timeline_store.go            # [NEW] 无状态单时间线只追加与 Keyset 分页存储（≤350行）
    │   └── im_bind_store.go             # [NEW] 一次性签名 bind_code 挑战持久化与防覆盖核销（≤220行）
    ├── channels/
    │   ├── biz_bridge.go                # [MOD] 签发 5 分钟一次性 HMAC bind_code（删除明文 ?bind_im_user=）
    │   └── manager.go                   # [MOD] 增加 Leader 锁续租心跳
    ├── bizsession/
    │   ├── orchestrator.go              # [MOD] 拒绝空 TenantID(401/403)；移除 rec.mu.Lock 内远程网络 I/O；<untrusted_pack_data> 隔离
    │   ├── timeline_service.go          # [NEW] 单时间线恢复、topic-reset(CAS) 与回执回写服务（≤350行）
    │   └── approval_proxy.go            # [NEW] /api/v2/agent/approvals* 代理至 Hub CAP v1.5 并回写发起人时间线（≤320行）
    ├── brain/
    │   └── stream_hub.go                # [MOD] 为 runHub.runs 增加 TTL 淘汰清理
    └── httpapi/
        ├── handlers_im_bind.go          # [MOD] 校验一次性签名 bind_code 并拒绝跨人覆盖（403/409）
        ├── handlers_ops.go              # [MOD] PUT /api/v1/channels 强校验 tenant_admin/operator 并使用 Principal tenant_id
        ├── handlers_chat.go             # [MOD] lookupRunOwner 未命中时强制 Fail-Closed 403/404
        ├── handlers_timeline.go         # [NEW] GET /api/v2/agent/timeline & POST /topic-reset 薄 Handler（≤220行）
        ├── handlers_approvals.go        # [NEW] /api/v2/agent/approvals* 薄 Handler（≤260行）
        └── session_store_pg.go          # [MOD] 分布式令牌刷新单飞锁 + 非 Demo 实时 policy_epoch 吊销检查

packages/a2ui-kit/src/
├── types/protocol.ts                    # [NEW] EmployeeTimelineState / TimelineMessage / ApprovalPlanView / InboxSummary
├── sdk/
│   ├── timelineClient.ts                # [NEW] 轻量 fetch 单时间线客户端（≤220行）
│   └── approvalClient.ts                # [NEW] 轻量 fetch CAP v1.5 审批客户端（≤220行）
└── protocol/
    ├── ConfirmDiffCard.tsx              # [NEW] 统一 Before/After/Delta 审批确认卡（confirm/approve/reject/revise，≤280行）
    └── ExecutionReceiptCard.tsx         # [NEW] 统一回读对比 + audit_id + manual_review 只读对账卡（≤240行）

agent-web/web/src/
├── components/AgentViewRouter.tsx       # [MOD] 收敛为极简员工导航（对话 / 待办审批 / 我的提醒），移除 IMChannelsView 与 live/demo 徽章
├── components/biz/InboxDrawer.tsx       # [NEW] 吸顶待办胶囊与侧滑审批抽屉（消费 @fde/a2ui-kit，≤280行）
└── views/BizAgentView.tsx               # [MOD] 改为唯一持久化单时间线 + 开启新话题分割线，切换导航/刷新不丢草稿

ui/src/hosted/
├── HostedA2UIPage.tsx                   # [MOD] 消除手输 pack_id；路由 /h5/approvals/:id、/h5/draft/:id、/h5/bind?bind_code=... 与待办首页
├── HostedApprovalView.tsx               # [NEW] H5 独立脱敏审批页（消费 @fde/a2ui-kit ConfirmDiffCard & ExecutionReceiptCard，≤260行）
└── HostedImBindView.tsx                 # [NEW] 一次性签名 bind_code 绑定确认页（≤160行）
```

**Structure Decision**: 延续五端独立边界（`hub/`、`agent-web/server/`、`packages/a2ui-kit/`、`agent-web/web/`、`ui/`），严禁跨服务共享数据库或越界修改目录；所有新逻辑按单一职责拆分为小文件，保证 0 行数违例。

## Complexity Tracking

> 无宪法违例。分布式单飞锁通过接口抽象支持生产 PG Advisory/Redis 与单测内存实现无痛切换，符合 Constitution Principle II。
