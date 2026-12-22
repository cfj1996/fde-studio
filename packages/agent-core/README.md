# @company/agent-core

多平台业务包共享的轻量化运行内核，所有 `*-agent-pack` 共用同一份授权、发现、脱敏投影与两阶段安全写入逻辑。

## 核心能力
- `auth`: 平台统一登录态、租户/门店（`site_id`）显式绑定、实时 `granted_modules` 与熔断开关检查。
- `discovery`: 权限先行裁剪（Pre-filter）→ 关键词+意图匹配 → 自动带出有权的 `upstream` 与推荐 `downstream`；支持 `explain` / `hidden` 无权策略。
- `invoker`: `execute_read`（带 PII 字段脱敏与投影计数标记）、`stage_mutation`（生成 `change_id` + 快照哈希 + 版本锁）、`apply`（严格校验证书与单次消费令牌，`uncertain` 只回读不重试）。
