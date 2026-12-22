# @company/ui-spec

纯声明式 UI 协议层（零 React/DOM 依赖），供所有业务平台包（`*-agent-pack`）与独立 UI 渲染层（`@company/agent-ui`）共同遵守。

## 核心约束
1. **零脚本**：协议中不允许出现可执行 JS、内联 HTML 或任意样式注入。
2. **三态适配**：每个交互模块必须同时声明 `native_react`、`hosted_web`、`text_fallback` 支持情况。
3. **动态数据源绑定**：通过 `options_from`、`max_from`、`truth_bindings` 从前置只读/回读回执中直接取值，禁止模型手抄核心业务数字。
4. **条件显隐声明**：通过 `visible_when` 声明字段联动（如“仅当选择部分退款时显示金额输入框”）。
