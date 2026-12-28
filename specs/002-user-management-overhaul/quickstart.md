# Quickstart Validation Guide: 002-user-management-overhaul

## Prerequisites
- Docker PostgreSQL 运行在 `127.0.0.1:5433`（含 `fde_ops` 与 `fde_hub` 库）
- Redis 运行在 `127.0.0.1:6379`
- 环境变量：
  - `PLATFORM_OPS_DATABASE_URL`、`OPS_HUB_SHARED_SECRET`、`HUB_BASE_URL`
  - `HUB_DATABASE_URL`、`HUB_REDIS_URL`、`OPS_HUB_SHARED_SECRET`

## Automated Verification Commands
```bash
# 1. Hub 后端全量单测
cd hub && go test ./...

# 2. Platform Ops 后端单测
cd platform-ops/server && go test ./...

# 3. Admin Console 前端单测 + 构建
cd admin-console && npm test && npm run build

# 4. Platform Ops Web 前端构建
cd platform-ops/web && npm run build
```

## End-to-End Validation Scenarios
1. **企业入驻闭环**：在 `/hub/` 登录页点击「登记并注册」→ 提交企业名称+邮箱 → 打开生成的一次性注册链接 → 填负责人与密码 → 状态进入 `pending_review`（此时不可登录）→ 在 `/ops/` 总控台「企业注册与审核」点击通过 → 自动开通正式租户并同步创建主管理员 → 返回 `/hub/` 用注册邮箱+密码（免填租户 ID）直接登录成功。
2. **成员邀请闭环**：在中台「账号与邀请」发邀请 → 重复邮箱被拦截 → 预检链接有效 → 激活后预填邮箱/租户登录 → 测试重发/作废/过期状态。
3. **密码安全闭环**：登录后在「个人安全 / 修改密码」改密 → 旧密码失效、新密码可用；管理员生成一次性重置链接 → 用户打开设置新密码 → 旧会话立即失效。
4. **厂商操作员管理**：超级管理员在 `/ops/`「操作员管理」新增操作员、改角色、禁用/启用、重置密码；验证无法禁用自己或最后一位超级管理员；验证 `vendor_ops` / `vendor_billing` 无法访问操作员管理。
