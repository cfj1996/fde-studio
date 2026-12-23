# `@fde/agent-ui`

声明式 `ui-spec` 协议的共享 React 渲染组件包（`SeseForm`、`ApprovalCard`、`InfoCard`、`UiSpecRenderer`）。

## 定位与复用方式

一套组件源码同时服务三类场景，**严禁在组件内部直发业务写接口**（只向外抛出 `onSubmitInput` / `onConfirm` / `onReject` 意图事件）：

1. **自家 Agent 平台（如 `sese-bot`）**：直接 `import { UiSpecRenderer } from "@fde/agent-ui"`，在员工日常对话流中原生渲染表单、确认卡与回读结果卡，**一线员工零安装成本**。
2. **外部 Agent 客户端（无原生渲染能力时）**：套一层极薄的短时确认网页（Hosted Web Fallback），由审批中心签发链接打开。
3. **FDE Studio 桌面端（`apps/studio-desktop`）**：供 FDE 研发人员进行模块仿真预览与 `manual_review` 异常工单处置。
