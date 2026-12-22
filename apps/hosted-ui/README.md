# apps/hosted-ui（@company/agent-ui 双形态组件库与托管渲染页）

同一套前端组件源码同时以两种形态输出：
1. **npm 包形态**：供自家宿主（如 `sese-bot`）原生引入渲染，零 iframe 割裂感。
2. **托管 Web / MCP Apps 形态**：供外部 Agent App（WorkBuddy 沙箱 iframe、Codex 短时签名网页链接）直接渲染固定表单与二次审批卡。

组件研发强制通过边界压测（`null/0`、大整数、窄屏、防连点、撤权只读态），且严禁在组件内直发业务写请求。
