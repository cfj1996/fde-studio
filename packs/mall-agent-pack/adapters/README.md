# Adapters Overview

本目录提供同一份 `@company/agent-core` + `mall-agent-pack` 对外适配到不同 Agent App 的极薄入口壳：
- `skill/SKILL.md`：给支持 Skill 标准的客户端（Codex / WorkBuddy / Claude Code）加载；
- `mcp/`：对外仅暴露 `whoami`、`list_modules`、`discover_module`、`execute_read`、`stage_mutation`、`get_change_status` 6 个标准工具；
- `sdk/`：供自家宿主（`sese-bot`）直接以原生依赖方式调用并结合 `@company/agent-ui` 原生渲染。
