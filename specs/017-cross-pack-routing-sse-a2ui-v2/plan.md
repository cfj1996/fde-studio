# Implementation Plan: Cross-Pack Dynamic Routing, Distributed SSE Streaming & Minimalist Single-Session Web/H5 with A2UI Kit v2

**Branch**: `017-cross-pack-routing-sse-a2ui-v2` | **Date**: 2027-01-01 | **Spec**: [spec.md](./spec.md)

## Summary

承接 [Spec 016](../016-single-session-timeline-approval-hardening/spec.md) 的安全与持久化单时间线底座，完成用户端（FDE 助理 Web `/agent/` + FDE 视图 H5 `/h5/`）体验跃升与规模化升级：
1. **20–100 能力包两级跨包动态路由（彻底消灭手选 `pack_id`）**：
   - Hub 侧修复 `GET /api/v2/bizruntime/packs` 的 N+1 查询，在 O(1) 数据库往返内批量返回版本、OAuth 状态与精简能力摘要（`title`、`domain_tags`、`top_ops <= 8`）。
   - Agent Server 侧实现 3 阶段低 Token 路由：**Stage 0**（活跃草稿/消歧/文字确认拒批短路）→ **Stage 1**（读取 60s 缓存的批量 Pack 目录 Top-8 摘要 `< 800 tokens` 锁定目标包，支持 `/` 技能显式直达）→ **Stage 2**（按需拉取目标包 Top-K `<= 8` 有权操作契约，总路由上下文 `< 1,500 tokens`）；严格执行「单活草稿」跨包保护（切换写包前先提示挂起或关闭旧草稿），并把 OAuth 授权提示延后至真正命中未授权目标包时触发。
2. **分布式 SSE 流式运行、重连与中止**：
   - Agent Server 暴露异步运行 API：`POST /api/v2/agent/timeline/runs`（支持 `Idempotency-Key` 返回 `202 { run_id, user_msg_seq, status }`）、`GET /api/v2/agent/timeline/runs/{runId}/stream`（支持 `Last-Event-ID` 断点续传、15s 心跳、严格属主 Fail-Closed）与 `POST /api/v2/agent/timeline/runs/{runId}/cancel`（允许中止 LLM/只读查询，**禁止在最终写执行阶段取消**）。
   - `thinking` 流式增量在 Redis/内存环形热窗内按 200ms 聚合，不逐字写入 PostgreSQL（PG 写放大降低 `>= 90%`）；仅里程碑事件（`tool_progress`、`a2ui_patch`、`final`、`error`）落盘 `timeline_messages`。
3. **`@fde/a2ui-kit` v2 协议组件与极简单会话 Web / 超轻 H5**：
   - `@fde/a2ui-kit` 扩展 `DataTableBlock` v2（服务端分页/排序/筛选 `onQueryChange`、`totalRows` 截断提示、数据源与时间戳页脚、UTF-8 BOM 中文 CSV 一键导出）、`MobileBottomSheet`（拖拽把手 + `env(safe-area-inset-bottom)` 粘底操作栏）、`AttachmentPrefillTrigger`（仅传对象存储 `asset_id` 禁 base64 + `PrefillReviewBadge`「AI 预填待核对」徽标）以及支持 `Last-Event-ID` 与 `AbortSignal` 的 SSE 客户端。
   - 助理 Web（`/agent/`）升级多行自动增高输入框（Enter/Shift+Enter、`/` 快捷技能面板、附件拖拽预填、语音 ASR 回填确认）、实时步骤条与停止按钮、右侧滑出 A2UI Artifact 抽屉，并将「我的提醒」收敛为个人巡检订阅开关。
   - 视图 H5（`/h5/`）在独立审批页 `/h5/approvals/:approvalId` 增加**底部可折叠轻量只读追问/语音条**（不清空当前审批单且归档回同一主时间线），在 `/h5/draft/:draftId` 嵌入 `MobileBottomSheet` + 拍照预填，并确保 `ui/dist` 总 JS+CSS gzip 体积严格 `< 150KB`。

## Technical Context

**Language/Version**: Go 1.24 (`hub/`, `agent-web/server/`) · TypeScript 5.x / React 19 (`packages/a2ui-kit/`, `agent-web/web/`, `ui/`)  
**Primary Dependencies**: `jackc/pgx/v5`, `redis/go-redis/v9` (Go); `react`, `vitest`, `@testing-library/react`, `vite` (Frontend；`@fde/a2ui-kit` 保持零重依赖以守护 H5 `< 150KB gzip`)  
**Storage**: PostgreSQL 16（`fde_hub` 批量 Pack 目录；`fde_studio` 仅落盘里程碑消息）+ Redis（60s Pack 目录缓存、SSE 流式热窗与跨副本取消广播，单测保留进程内环形缓冲回退）  
**Testing**: `go test -count=1 ./...`、`vitest` + `tsc --noEmit` + `vite build`、H5 gzip 体积门禁脚本、`bash scripts/check-file-size.sh`  
**Target Platform**: 桌面/移动浏览器 Web (`/agent/`) + 移动端 IM 内嵌微应用 H5 (`/h5/`)  
**Project Type**: Distributed SSE streaming router + shared A2UI v2 protocol kit + dual minimalist frontends  
**Performance Goals**: 20–100 包路由延迟 `< 150ms`（Hub 批量目录 O(1) 查询）、路由 Prompt `< 1,500 tokens`、首帧 SSE `< 500ms`、PG 写量下降 `>= 90%`、`ui/dist` 总 JS+CSS gzip `< 150KB`  
**Constraints**: 严禁 base64 附件进入聊天消息；严禁中途取消最终写确认；所有非测试文件严守 Go ≤ 500、TS/TSX ≤ 400、React 组件 ≤ 300、单函数 ≤ 80 行  
**Scale/Scope**: 支撑 20–100 企业业务能力包、多副本 SSE 水平扩容、万人并发只读/审批混跑

## Constitution Check

*GATE: Evaluated against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) v1.2.0.*

| 宪法原则 | 状态 | 核验说明 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | Hub 仅负责批量 Pack 目录查询与能力执行；Agent Server 负责跨包路由与分布式 SSE 运行编排；`@fde/a2ui-kit` 负责协议卡片与纯 `fetch` SDK，零反向耦合。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | 生产多副本 SSE 热窗与 Pack 缓存接入 Redis，进程内环形缓冲仅限单测/Demo 模式。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 先完成 `spec.md` BDD 验收场景，按 US1 → US2 → US3 严格执行 TDD。 |
| **IV. 安全红线** | ✅ PASS | SSE 订阅严格按 `(tenant_id, user_id)` 属主 Fail-Closed；附件严禁 base64 注入（复用 `base64Guard.ts`）；语音转写回填输入框确认后再发；最终写确认阶段禁取消防半写。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | 员工端仅保留个人提醒订阅，静态资源统一 `${import.meta.env.BASE_URL}`，不破坏 `/agent/` 与 `/h5/` 路由前缀。 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | 路由器拆为 `pack_router.go`、`pack_catalog_cache.go`；SSE 拆为 `run_stream.go`、`handlers_runs.go`；UI 拆为 `ComposerBar.tsx`、`DataTableBlock.tsx`、`MobileBottomSheet.tsx`、`AttachmentPrefillTrigger.tsx`、`H5FollowupBar.tsx`，全部文件严守上限。 |
| **VII. 高级架构师批判性评审与协作纪律** | ✅ PASS | 完整承接评审报告 `F1=A`、`F3=B`、`F4=B` 与 `ui/dist < 150KB gzip` 性能红线。 |

## Core Architecture & Contracts

### 1. Hub 批量可访问能力包目录（消除 N+1）
- `GET /api/v2/bizruntime/packs`（`hub/internal/bizruntime/runtime_packs.go`）
  - 通过单次 JOIN / `ANY($1)` 批量拉取租户下全部活跃 Pack 版本、用户 OAuth 绑定状态及紧凑能力摘要，响应结构：
    ```json
    {
      "packs": [
        {
          "pack_id": "mall-goods",
          "title": "商品管理",
          "version": "1.2.0",
          "domain_tags": ["商品", "价格", "库存"],
          "oauth_bound": true,
          "top_ops": [
            { "op_id": "goods.list", "title": "商品分页查询", "kind": "query" }
          ]
        }
      ]
    }
    ```
  - 每包 `top_ops` 截断为 `<= 8` 条，确保 Stage 1 粗排在 20–100 包场景下延迟 `< 150ms`、Prompt `< 800 tokens`。

### 2. Agent Server 两级动态路由与分布式 SSE 运行 API
- **路由状态机（`internal/bizsession/pack_router.go`）**：
  - **Stage 0**：命中活跃草稿（同包字段补全）/ 命中待消歧候选项（`select_candidate_id`）/ 拒绝纯文本口头确认写操作 → 直接短路。若活跃草稿属于包 A 而新写指令指向包 B，返回单活草稿冲突提示卡片。
  - **Stage 1**：从 60s 按 `(tenant_id, user_id)` 缓存的 Hub 批量目录选出 Top-8 摘要（`< 800 tokens`），识别目标 `pack_id` 或置信度接近时返回消歧卡片；若用户使用 `/` 显式指定 `pack_id` 或 `trigger_op_id` 则直达目标包。命中未授权包时延迟触发该包单包 OAuth 卡片。
  - **Stage 2**：拉取目标包 Top-K `<= 8` 有权操作与紧凑 Schema，执行只读查询或进入写草稿/CAP v1.5 审批。
- **异步 SSE 运行接口**：
  - `POST /api/v2/agent/timeline/runs`：请求头支持 `Idempotency-Key`，请求体 `{ pack_id?, content, attachments?, trigger_op_id?, select_candidate_id?, origin_channel? }`，返回 `202 { run_id, user_msg_seq, status }`。
  - `GET /api/v2/agent/timeline/runs/{runId}/stream`：校验 `(tenant_id, user_id)` 属主（未命中严格 `403/404`），支持 `Last-Event-ID` 从热窗补帧、15s `: ping` 心跳，事件类型：`thinking`（200ms 聚合，不写 PG）、`tool_progress`、`a2ui_patch`、`final`、`error`。
  - `POST /api/v2/agent/timeline/runs/{runId}/cancel`：仅允许中止 LLM 与只读查询阶段，若 Run 已进入最终写确认提交返回 `409`。

### 3. `@fde/a2ui-kit` v2 导出契约
- `DataTableBlock` v2：向后兼容既有 props，新增 `onQueryChange({ page, pageSize, sortBy, sortDir, filters })`、`onLoadMore`、`totalRows`、`dataSource`、`fetchedAt`、`enableCsvExport`、`enableColumnFilters` 与 UTF-8 BOM 中文 CSV 导出工具 `buildUtf8BomCsv`。
- `MobileBottomSheet`：支持 `open`、`onClose`、`title`、`subtitle`、`footer`（粘底 `env(safe-area-inset-bottom)`），适配移动端键盘与 `RecordSubDrawer`。
- `AttachmentPrefillTrigger` + `PrefillReviewBadge`：通过 `onUpload(file) => Promise<TimelineAttachmentRef>` 仅上传换取 `asset_id`（严禁 base64 入消息），触发 `onExtractPrefill` 后通过 `A2UIFieldRenderer` 对低置信度字段渲染「AI 预填待核对」。
- `createTimelineClient` / `TimelineClient` 与 `createApprovalClient` / `ApprovalClient`（零重依赖、`credentials:'include'`、base64 拦截）：完整覆盖 `getTimeline`、`resetTopic`、`startRun`、`subscribeRunStream(Last-Event-ID)`、`cancelRun`、草稿辅助操作与 CAP v1.5 审批接口。

## Project Structure

### Documentation (this feature)

```text
specs/017-cross-pack-routing-sse-a2ui-v2/
├── spec.md                       # 需求规格与 BDD 验收场景（US1–US3）
├── plan.md                       # 本文件（跨包路由、分布式 SSE 与 A2UI v2 架构方案）
└── tasks.md                      # 分阶段 TDD 红绿重构可执行任务清单
```

### Source Code (repository root)

```text
hub/internal/bizruntime/
├── runtime_packs.go              # [MOD] 消除 N+1，批量查询版本/OAuth 状态并输出紧凑 top_ops(<=8) 摘要
└── runtime_packs_test.go         # [MOD] 50 包批量目录 O(1) 查询与摘要裁剪单测

agent-web/server/internal/
├── bizsession/
│   ├── pack_catalog_cache.go     # [NEW] 60s 租户×用户 Pack 摘要缓存（≤180行）
│   ├── pack_router.go            # [NEW] Stage 0/1/2 两级跨包路由器 + 单活草稿冲突 + 延迟 OAuth（≤380行）
│   ├── pack_router_test.go       # [NEW] 30-50 包路由精度、Token 上限(<1500)、消歧与单活草稿单测
│   └── run_executor.go           # [NEW] 异步 Run 编排、Idempotency-Key 去重与取消保护（≤350行）
├── brain/
│   ├── run_stream.go             # [NEW] 分布式 SSE 热窗（200ms thinking 聚合、Last-Event-ID 续传、跨副本取消）（≤360行）
│   └── run_stream_test.go        # [NEW] 断线重连补帧、200ms 聚合降 PG 写量与写阶段禁取消单测
└── httpapi/
    ├── handlers_runs.go          # [NEW] POST /timeline/runs、GET /runs/{id}/stream、POST /runs/{id}/cancel（≤260行）
    └── handlers_runs_test.go     # [NEW] 202/SSE/403 Fail-Closed/409 写阶段禁取消契约单测

packages/a2ui-kit/src/
├── sdk/
│   └── timelineClient.ts         # [MOD] 扩展 startRun / subscribeRunStream(Last-Event-ID) / cancelRun
├── view/
│   ├── DataTableBlock.tsx        # [MOD] v2 服务端分页/排序/筛选、来源时间戳与 UTF-8 BOM CSV 导出（≤300行）
│   └── csvExport.ts              # [NEW] 纯 TS 中文表头 UTF-8 BOM CSV 导出工具（≤120行）
├── mobile/
│   └── MobileBottomSheet.tsx     # [NEW] 移动端粘底 safe-area 抽屉（≤220行）
├── form/
│   └── AttachmentPrefillTrigger.tsx # [NEW] 对象存储 asset_id 上传触发器 + PrefillReviewBadge（≤240行）
└── index.ts                      # [MOD] 统一导出 v2 全部组件与 SDK

agent-web/web/src/
├── components/chat/
│   ├── ComposerBar.tsx           # [NEW] 多行增高输入框 + `/` 技能面板 + AttachmentPrefillTrigger + 语音回填确认（≤280行）
│   └── StreamProgressBar.tsx     # [NEW] SSE thinking/tool_progress 步骤条与「停止」按钮（≤180行）
├── components/biz/
│   └── ArtifactDrawer.tsx        # [NEW] 右侧滑出 A2UI Artifact 抽屉（表单/DataTable v2/审批与回执卡，≤260行）
└── views/
    ├── BizAgentView.tsx          # [MOD] 接入分布式 SSE 流式渲染、ComposerBar 与 ArtifactDrawer
    └── AutomationsView.tsx       # [MOD] 收敛为个人提醒订阅开关（移除员工手写 Cron 表单）

ui/src/hosted/
├── HostedA2UIPage.tsx            # [MOD] 保持极轻首屏（<150KB gzip），零重复实现
├── HostedApprovalView.tsx        # [MOD] 挂载底部可折叠轻量只读追问/语音条（H5FollowupBar）
├── H5FollowupBar.tsx             # [NEW] 审批页底部轻量只读追问/语音组件（不清空审批单，≤220行）
└── HostedDraftView.tsx           # [NEW] /h5/draft/:draftId 嵌套 MobileBottomSheet + 拍照预填（≤240行）
```

**Structure Decision**: `@fde/a2ui-kit` 保持零重依赖，确保 `ui/`（`/h5/`）仅按需引入轻量视图与 SDK，死守 `< 150KB gzip` 移动端秒开预算；服务端与前端全部按子功能拆分为独立小文件，严守 Constitution VI 行数红线。

## Complexity Tracking

> 无宪法违例。两级动态路由将 20–100 包的 Prompt 开销从 O(N) 降至 O(1)（`< 1,500 tokens`），SSE 热窗将 PostgreSQL 写量降低 `>= 90%`。
