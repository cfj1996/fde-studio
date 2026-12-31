# Implementation Plan: 全栈统一重构（FlowLang v1 × FDE Pack）

**Feature**: `011-flowlang-unified-platform` | **Date**: 2026-12-31

## 里程碑拆分与依赖顺序

### M1: `hub/` 引擎统一（去 `cel-go`，接入 `flowlang/`，清除旧内核）
1. `hub/go.mod`：新增 `require github.com/cfj1996/flowlang v0.0.0` + `replace github.com/cfj1996/flowlang => ../flowlang/go`，移除 `github.com/google/cel-go` 与间接 `antlr4-go`/`cel.dev/expr`。
2. `hub/pkg/bizpack/`：
   - 新增 `flowlang_eval.go`（封装 `flowlang.CompileExpr` + `Runtime.EvalExpr` 替代 `cel-go`，注入电商/编解码受控纯函数扩展注册表，并支持加载/校验包内 `apis/*.api` 与 `flows/*.flow` 文件，提取 `ExecutionPlan` 与 Closure Digest）；
   - 移除 `cel_funcs*.go`、`expr.go`、`expr_macro.go` 中的 `cel-go` 依赖；
3. `hub/pkg/engine/` 与 `hub/pkg/studioserver/`：
   - `eval.go` 改由 `flowlang` 纯表达式求值器驱动；
   - `studioserver` 新增 `/studio/v2/flowlang/check`（调用 `flowlang.HandleProtocolJSON` / `CompileFlow` 返回精确 `Diagnostic`、`ExecutionPlan` 与 `IRDigest`），支持对 `.api`/`.flow` 源码做实时静态校验与计划预览。
4. `hub/internal/notify/`：将条件表达式求值从 `celengine` 替换为 `flowlang.CompileExpr` + `EvalExpr`。
5. `hub/internal/control/` 与 `hub/cmd/hub/`：
   - 移除 `hub/internal/{celengine,pack,pipeline,workspace,mcp,approval}` 与 `hub/cmd/fde-cli`；
   - 精简 `hub/internal/control` 仅保留公司知识库（`KnowledgeStore` + `/control/v1/knowledge*`）、状态健康检查与运维所需接口，`hub/cmd/hub/app.go` 彻底解耦旧 `pack`/`pipeline`/`celengine`/`mcp`/`workspace`/`approval`，以 `auth` + `bizruntime` + `control(knowledge)` + `notify` 为核心装配。
6. 门禁：`cd hub && go mod tidy && go test -race ./...` 全绿，且 `rg "cel-go" hub/` 为空。

### M2: `admin-console/` 去重影收口
1. 删除旧版重影页面：`ConnectorsPage.tsx`、`PacksPage.tsx`、`SubmissionsReviewPage.tsx`、`AuditKillSwitchPage.tsx` 及其旧测试与旧 mock 代码。
2. `HubTabRouter.tsx` & `App.tsx` 收敛为唯一 7 个 Tab：默认进入 `biz-packs`（业务包发布），其余为 `biz-env-oauth`（环境与 OAuth）、`biz-kill-switch`（熔断开关）、`biz-audit`（审计日志）、`knowledge`（公司知识库）、`accounts`（账号与邀请）、`identity`（身份运维）；移除所有 `v0.2` 过渡标签。
3. 门禁：`cd admin-console && npm test && npm run build` 全绿。

### M3: `agent-web/` 主线统一
1. `AgentViewRouter.tsx` 将 `resolveInitialView` 默认视图从 `home` 改为 `biz-agent`（业务对话），移除 `v0.2` 徽标与旧版过渡假数据文案。
2. 清理 `agent-web/server` 中对旧 `hub` MCP 路径的冗余耦合（如存在），保证与 M1 `hub` API 完全契合。
3. 门禁：`cd agent-web/server && go test ./...` 与 `cd agent-web/web && npm test && npm run build` 全绿。

### M4: `studio/` 彻底去旧换新与 FlowLang 集成
1. 删除 `studio/src/components/` 中全部旧版地图/旧工作台/旧节点/旧打包历史文件（保留 `StudioAuthModal.tsx` 与 `GlobalKnowledgePage.tsx` 并迁入精简壳层），删除 `studio/src/utils/celSync.ts` 及旧版测试。
2. 重构 `studio/src/App.tsx` 与新版工作台（原 `studio/src/bizpack/`）：启动直接进入唯一 **FDE Studio 工作台**，去掉 `onBackToLegacy` 与「BizPack v0.2」过渡标题，顶栏集成「**项目管理 / 公司知识库**」切换与「**中台登录状态**」。
3. 在新版工作台中新增 **FlowLang `.api` / `.flow` 编排面板**（通过 `studioserver` 或本地客户端校验 `.api`/`.flow`，展示精确行列诊断与静态 `ExecutionPlan` 拓扑/调用预算/污点血缘/Closure Digest）。
4. 清理 `studio/src-tauri/src/` 中废弃的旧地图模块（`map_db/`、`layout_engine/`、`recognition/`、`enrollment/`、`subset_packager/`、`diff_engine/`、`live_verify/`、`archive_preview.rs`、`mcp_dev_client.rs`、`widget_build.rs` 等），保留精简后的 `bizpack_studio/`、`hub_client.rs`、`guard.rs`、`editor_open.rs`、`git_ops*.rs` 及可复用的 `ingestion/`/`code_graph/` 基础（或按依赖最小化裁剪至干净编译），确保 `cargo test` 全绿。
5. 门禁：`cd studio && npm test && npm run build`、`cd studio/src-tauri && cargo test` 与 `bash scripts/check-file-size.sh --changed` 全绿。
