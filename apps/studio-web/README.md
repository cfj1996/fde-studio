# apps/studio-web（FDE Studio 研发工作台前端）

规划承载 5 大可视化工作区：
1. **源头接入台**：管理知识库、Git 仓、YApi/OpenAPI 与上游变更雷达（Change Radar）。
2. **模块与拓扑编排器**：编辑 `module_id`、关键词、权限声明、`upstream/downstream` 关系图及冲突告警。
3. **UI 组件工坊（Component Foundry）**：组件在线调试、三态适配预览（Native / Hosted Web / Text）与边界压测 Storybook。
4. **多维仿真沙箱**：按「宿主形态 × 账号权限」对话试跑，实时查看全链路 Debug Trace。
5. **发布与观测大盘**：包构建、灰度/回滚、秒级 Kill-Switch 与线上 `report_gap` 缺口工单池。
