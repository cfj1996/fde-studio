# Feature Specification: 全栈统一重构（FlowLang v1 × FDE Pack 零历史包袱架构）

**Feature Branch**: `011-flowlang-unified-platform`
**Created**: 2026-12-31
**Status**: Approved

## 1. 背景与目标

彻底清除 `hub/`、`admin-console/`、`agent-web/` 与 `studio/` 中「旧版地图工作台 / 旧版 pack+pipeline / `cel-go`」与「新版业务网工作台」双轨并存的历史包袱，以 **FlowLang v1（`flowlang/`）+ FDE Pack 业务网外壳** 作为全平台唯一技术底座，实现：

1. **单一编排与表达式内核**：全仓彻底移除 `github.com/google/cel-go`、`hub/internal/celengine`、`hub/internal/pack`、`hub/internal/pipeline`、`hub/internal/workspace`、`hub/internal/mcp`、`hub/internal/approval` 及旧 `hub/cmd/fde-cli`，统一通过 `github.com/cfj1996/flowlang`（本地 `replace ../flowlang/go`）承载接口契约（`.api`）、声明式编排（`.flow`）、精确十进制纯表达式（`EvalExpr`）、静态审核计划（`ExecutionPlan`）与 RFC 8785 Closure Digest。
2. **统一企业中台（`hub/` + `admin-console/`）**：保留账号/邀请/JWT/Cookie、安全加密、PostgreSQL 持久化、公司知识库（`KnowledgeStore`）、OAuth 2.1 / 候选灰度 / 熔断 / 审计（`bizruntime`）与条件通知（`notify` 改用 `flowlang.EvalExpr`）；中台前端移除 4 个历史重影页面，收敛为唯一 7 项清晰导航。
3. **统一助理端（`agent-web/`）**：以「业务对话（会话主线 + A2UI 表单块 + 确认门禁 + OAuth 授权）」为默认唯一主入口，去掉所有 `v0.2` 过渡标签与旧版假数据壳。
4. **统一研发台（`studio/` 前端 + Tauri Rust）**：彻底移除旧版 118 个地图画布/旧节点/旧打包组件及对应旧 Rust 模块；打开 App 直接进入唯一 **FDE Studio 工作台**，顶栏融合保留「**中台登录鉴权**」与「**公司知识库**」，内置 **FlowLang `.api` / `.flow` 源码编辑、实时静态诊断（行列定位）与 `ExecutionPlan` 审核面板**。

## 2. 统一 FDE Pack 结构（FlowLang v1）

```text
<pack-id>/
  pack.yaml          # 包清单（apiVersion: fdepack.dev/v1，兼容读取历史样例）、菜单 scope、OAuth 2.1、security_epoch、limits
  apis/*.api         # FlowLang .api 接口契约（连接器协议、分页、领域类型、敏感标注、读写副作用）
  flows/*.flow       # FlowLang .flow 声明式读/写编排（自动生成 ExecutionPlan 与 Closure Digest）
  objects/*.yaml     # 领域对象导航与关联关系
  ui/*.yaml          # A2UI 表单块覆写（条件表达式走 flowlang.EvalExpr）
  evidence/*.yaml    # 源码/文档证据与冲突人工裁决
```

## 3. BDD 验收场景

- **US1（M1 · Hub 去 CEL 与统一内核）**：
  - `Given` `hub/go.mod` 与全量 `hub/` 源码，`When` 检查模块依赖与执行 `cd hub && go test ./...`，`Then` `hub/go.mod` 零 `cel-go` 依赖，旧 `celengine`/`pack`/`pipeline`/`workspace`/`mcp`/`approval`/`fde-cli` 已完全清除，`bizpack`/`engine`/`studioserver`/`bizruntime`/`notify`/`auth`/`control(knowledge)` 全部通过测试。
- **US2（M2 · Admin Console 去重影）**：
  - `Given` 打开 `admin-console`，`When` 查看侧边栏并切换全部页面，`Then` 仅保留 7 个清晰导航（业务包发布、环境与 OAuth、熔断开关、审计日志、公司知识库、账号与邀请、身份运维），无旧版重影页与 `v0.2` 文案，`npm test && npm run build` 全绿。
- **US3（M3 · Agent Web 主线统一）**：
  - `Given` 打开 `agent-web`，`When` 首次访问应用，`Then` 默认直接进入「业务对话」主工作区，无 `v0.2` 过渡标签，后端与前端单测及构建全绿。
- **US4（M4 · Studio 去旧换新与 FlowLang 集成）**：
  - `Given` 启动 FDE Studio 桌面研发台，`When` 进入首屏与打开业务包项目，`Then` 无「返回传统控制台」或旧版地图画布，顶栏支持「中台登录」与「公司知识库」，工作台支持 `.api`/`.flow` 实时语法/类型/安全诊断、静态 `ExecutionPlan` 审核视图、冲突裁决、本地试跑与 `.fdepack` 打包；`npm test && npm run build` 与 `cargo test` 全绿。
