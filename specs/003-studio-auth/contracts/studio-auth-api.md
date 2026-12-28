# API Contracts: 003-studio-auth

Studio 直接复用 `FDE Hub` 现有身份端点：

| Action | Method & Path | Headers | Body / Response |
| --- | --- | --- | --- |
| 账号密码登录 | `POST {hubUrl}/api/v1/auth/login` | `X-Client-Type: desktop` | `{ tenant_id?, email, password, device_name: "FDE Studio" }` → `200 { access_token, refresh_token?, session_id, expires_at, user }` |
| 刷新续期 | `POST {hubUrl}/api/v1/auth/refresh` | `X-Client-Type: desktop` | `{ refresh_token? }` → `200 { access_token, refresh_token?, session_id, expires_at }` |
| 退出登录 | `POST {hubUrl}/api/v1/auth/logout` | `Authorization: Bearer <AT>` | `200 { status: "logged_out" }` |

## Allowed Studio Roles
- `fde_developer`
- `tenant_admin`
- 其他角色（`member`、`operator`、`auditor`）登录成功后在客户端立即调用登出并拒收凭证，提示「仅限 FDE 开发者或企业主管理员使用」。

## Error Codes Handled
- `409 tenant_required`：提示并要求输入企业租户 ID
- `403 account_disabled`：提示账号已被禁用
- `401 invalid_credentials`：提示邮箱或密码错误
- `429 too_many_attempts`：提示失败次数过多，稍后再试
