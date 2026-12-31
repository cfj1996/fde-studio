# 业务平台标准 OAuth 2.1 + PKCE 与权限 Key 接入规范

> **状态**：FDE 一期正式标准接入契约（对齐总体设计 `§13`、`D5`、`D6`、`D15` 与 MCP Authorization / OAuth 2.1）  
> **版本**：`v1.0`（2026-12-30）  
> **适用对象**：待接入 FDE 的客户业务平台研发团队（Java / Spring、Go、Node.js、Python、.NET 等语言无关）  
> **文档替代声明**：本规范正式**取代**旧版 `docs/auth-protocol.md`（FDE 自签 JWT + 业务系统校验过滤器 + FDE 组织树授权方案）。一期不再由 FDE 签发业务 JWT，也不为非 OAuth 业务平台提供账号密码 / Cookie / 自定义头代理网关。

---

## 1. 架构定位与核心原则

FDE（Studio / Hub / Agent）采用 **「员工本人身份授权 + 业务平台权限真源」** 模式接入已有业务系统：

1. **授权主权归业务平台（D5）**：员工先登录 FDE Hub，再由 Hub 跳转到业务平台的标准 OAuth 2.1 授权页，使用员工自己的业务账号完成登录与授权；业务平台签发短时 `access_token` 与可轮换 `refresh_token`，由 FDE Hub 服务端加密托管。Agent 始终携带员工本人的 `Authorization: Bearer <access_token>` 调用业务接口。
2. **权限真源归业务平台（D6）**：一期 FDE 不维护角色体系。业务平台提供一个标准「查询当前登录员工权限 key」接口；FDE 执行引擎据此做**默认拒绝（Default Deny）**的操作裁剪，并在真实写请求到达业务系统后，由业务系统继续按员工本人身份执行原有权限与数据域校验。
3. **标准先行、联调解耦（D15）**：FDE 不提供语言绑定的侵入式 SDK，只交付三件标准资产：
   - **本接入规范文档**（`docs/oauth21-business-platform-guide.md`）；
   - **内置一致性自检库**（`hub/pkg/oauthconformance`，已内置于 Studio / Hub，接入前可一键逐项探测 6 大类正向与安全负向用例）；
   - **本地模拟授权服务器**（`hub/pkg/mockauth` 与 `hub/cmd/mock-auth`，供 FDE 侧与客户研发本地联调，业务平台改造不阻塞 FDE 侧开发）。

### 1.1 端到端授权与调用时序

```mermaid
sequenceDiagram
    autonumber
    participant Emp as 业务员工浏览器
    participant Hub as FDE Hub / Agent 服务端
    participant AS as 业务平台授权服务 (AS)
    participant RS as 业务平台资源服务 (RS)

    Hub->>AS: GET /.well-known/oauth-authorization-server (RFC 8414)
    AS-->>Hub: issuer / endpoints / code_challenge_methods_supported=["S256"]
    Emp->>Hub: 发起业务平台账号绑定
    Hub-->>Emp: 302 跳转至 /oauth/authorize (含 PKCE S256 / state / resource)
    Emp->>AS: 登录并确认授权
    AS-->>Emp: 302 回调 redirect_uri?code=...&state=...&iss=<issuer>
    Emp->>Hub: 提交回调参数 (code, state, iss)
    Hub->>Hub: 校验 state 与 iss == issuer (防 CSRF 与 Mix-Up)
    Hub->>AS: POST /oauth/token (authorization_code + code_verifier + resource)
    AS-->>Hub: 短时 access_token + refresh_token (绑定 family_id 与 resource)
    Hub->>RS: GET <permission_keys_path> (Authorization: Bearer <access_token>)
    RS-->>Hub: {"user_id":"...","permission_keys":[...]}
    Hub->>RS: 业务读写请求 (Authorization: Bearer <access_token>)
    RS-->>Hub: 业务响应 (按员工身份校验；吊销/禁用立刻 401)
```

---

## 2. 必须提供的 6 项标准接口契约

> **传输安全要求**：生产环境全部端点**必须**启用 HTTPS（TLS 1.2+）；仅本地开发/测试环境允许 `http://127.0.0.1`。

---

### 2.1 接口 1：授权服务器元数据发现（RFC 8414）

- **端点**：`GET /.well-known/oauth-authorization-server`
  - 若 `issuer` 包含路径前缀（如 `https://auth.example.com/tenant1`），按 RFC 8414 §3 规则将 `/.well-known/oauth-authorization-server` 插入主机与路径之间，即 `GET https://auth.example.com/.well-known/oauth-authorization-server/tenant1`。
- **响应**：`200 OK`，`Content-Type: application/json`

```json
{
  "issuer": "https://auth.corp.example.com",
  "authorization_endpoint": "https://auth.corp.example.com/oauth/authorize",
  "token_endpoint": "https://auth.corp.example.com/oauth/token",
  "revocation_endpoint": "https://auth.corp.example.com/oauth/revoke",
  "response_types_supported": ["code"],
  "grant_types_supported": ["authorization_code", "refresh_token"],
  "code_challenge_methods_supported": ["S256"],
  "authorization_response_iss_parameter_supported": true,
  "token_endpoint_auth_methods_supported": ["none", "client_secret_post"],
  "scopes_supported": ["openid", "mall.product"]
}
```

**强制安全规则**：
1. **防 OAuth Mix-Up 攻击**：返回的 `issuer` 必须与 FDE 请求发现文档时使用的授权服务器基地址**完全逐字一致**（不允许末尾多/少 `/`、协议降级或返回内网地址）。
2. **强制 PKCE S256**：`code_challenge_methods_supported` **必须**包含 `"S256"`，**禁止**支持或声明 `"plain"`。
3. **端点完备性与安全校验**：`authorization_endpoint`、`token_endpoint`、`revocation_endpoint` 均不可为空；当 `issuer` 为 `https://` 时，所有端点均须使用 `https://`，禁止包含 `userinfo` 或 fragment。
4. `authorization_response_iss_parameter_supported` 须为 `true`（配合接口 3 返回 `iss`）。

---

### 2.2 接口 2：受保护资源元数据发现（RFC 9728）

- **端点**：`GET /.well-known/oauth-protected-resource`
  - 对齐 MCP Authorization 规范，用于在资源服务器侧声明自身 `resource` 标识及受信授权服务器列表。
- **响应**：`200 OK`，`Content-Type: application/json`

```json
{
  "resource": "https://api.corp.example.com",
  "authorization_servers": [
    "https://auth.corp.example.com"
  ],
  "scopes_supported": ["openid", "mall.product"],
  "bearer_methods_supported": ["header"]
}
```

**配合规则**：
- 当受保护资源接口（含权限 key 接口与业务 API）返回 `401 Unauthorized` 时，**建议**附带标准响应头：
  ```http
  WWW-Authenticate: Bearer error="invalid_token", resource_metadata="https://api.corp.example.com/.well-known/oauth-protected-resource"
  ```
- 若业务平台授权服务与资源服务同域部署（如 `https://mall.corp.example.com`），`resource` 可与 `issuer` 相同。

---

### 2.3 接口 3：授权端点（OAuth 2.1 Authorization Code + PKCE S256 + RFC 9207 `iss`）

- **端点**：`GET /oauth/authorize`（实际路径以 RFC 8414 `authorization_endpoint` 为准）

**请求示例**：

```http
GET /oauth/authorize?response_type=code&client_id=fde-hub-prod&redirect_uri=https%3A%2F%2Fhub.fde.example.com%2Fhub%2Fapi%2Foauth%2Fcallback&scope=openid+mall.product&state=st_9xK2mP7qR4vW&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256&resource=https%3A%2F%2Fapi.corp.example.com HTTP/1.1
Host: auth.corp.example.com
```

| 参数 | 必填 | 校验要求 |
| --- | --- | --- |
| `response_type` | 是 | 仅允许 `code`（OAuth 2.1 禁用 `token` 隐式流） |
| `client_id` | 是 | 必须在已注册客户端列表中存在 |
| `redirect_uri` | 是 | 必须与客户端登记白名单做**精确字符串比对**（区分大小写、端口、路径、尾部斜杠；`localhost` 与 `127.0.0.1` 视为不等） |
| `code_challenge` | 是 | 非空，长度符合 RFC 7636（43–128 字符） |
| `code_challenge_method` | 是 | **必须为 `S256`**；缺失或传入 `plain` 一律拒绝 |
| `resource` | 是 | RFC 8707 受保护资源标识，须匹配本业务平台允许的 `resource` URI |
| `state` | 强烈建议 | 防 CSRF 随机串，授权成功/错误回调须**原样回传** |
| `scope` | 按需 | 空格分隔的 scope 列表，须在客户端允许范围内 |

**成功回调响应**：`302 Found`

```http
HTTP/1.1 302 Found
Location: https://hub.fde.example.com/hub/api/oauth/callback?code=ac_7f9a3d2e1b8c&state=st_9xK2mP7qR4vW&iss=https%3A%2F%2Fauth.corp.example.com
Cache-Control: no-store
```

**强制安全规则**：
1. **严禁开放重定向（Open Redirect）**：当 `client_id` 无效或 `redirect_uri` 未精确匹配白名单时，**必须直接返回 `400 Bad Request` 错误页/JSON，严禁返回 `302` 重定向**（即使带 `error` 参数也不得跳转！）。
2. **禁止 PKCE 降级**：缺少 `code_challenge` 或 `code_challenge_method=plain` 时，必须返回 `400` 或携带 `error=invalid_request` 回调（不得签发 `code`）。
3. **RFC 9207 `iss` 回传**：回调 URL **必须**携带 `iss=<精确 issuer>`，并原样携带 `state`。
4. **禁用员工拦截**：已被停用/离职的员工不得签发授权码。
5. **授权码生命周期与存储**：有效期建议 ≤ 2 分钟（120s），服务端仅持久化授权码的 **SHA-256 摘要**，不落明文。

---

### 2.4 接口 4：Token 端点（`authorization_code` + `refresh_token` 轮换与重放吊销）

- **端点**：`POST /oauth/token`（实际路径以 RFC 8414 `token_endpoint` 为准）
- **请求格式**：`Content-Type: application/x-www-form-urlencoded`
- **响应头要求**：必须返回 `Cache-Control: no-store` 与 `Pragma: no-cache`。

#### 场景 A：授权码换取 Token（`grant_type=authorization_code`）

```http
POST /oauth/token HTTP/1.1
Host: auth.corp.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=authorization_code&code=ac_7f9a3d2e1b8c&redirect_uri=https%3A%2F%2Fhub.fde.example.com%2Fhub%2Fapi%2Foauth%2Fcallback&client_id=fde-hub-prod&code_verifier=dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk&resource=https%3A%2F%2Fapi.corp.example.com
```

> 若客户端为机密客户端（Confidential Client），按客户端配置通过表单 `client_secret` 或 HTTP Basic 认证提交密钥。

**成功响应**：`200 OK`

```json
{
  "access_token": "at_live_9e8c7b6a5d4f3e2a1b0c",
  "token_type": "Bearer",
  "expires_in": 600,
  "refresh_token": "rt_live_1a2b3c4d5e6f7a8b9c0d",
  "scope": "openid mall.product"
}
```

**授权码校验与安全规则**：
1. 校验 `client_id`、`redirect_uri`、`resource` 与签发 `code` 时完全一致。
2. 计算 `BASE64URL-NOPAD(SHA256(ASCII(code_verifier)))`，使用常量时间比较确认等于 `code_challenge`；不匹配返回 `400 invalid_grant`。
3. **授权码严格单次消费 + 重放整族吊销**：
   - 正常消费时创建新的 `family_id`，并将 `code` 原子标记为已消费且绑定该 `family_id`。
   - 若同一个 `code` 被**二次提交（重放）**，必须返回 `400 invalid_grant`，并**立即吊销由该 `code` 签发的整条 `family_id` 下的所有 `access_token` 与 `refresh_token`**。
4. **短时 `access_token`**：有效期建议 **5–15 分钟**（`expires_in: 300`–`900`）。
5. **RFC 8707 `resource` 绑定**：签发的 `access_token` 与 `refresh_token` 必须绑定本次 `resource`（受众 `aud`），禁止携带发给资源 A 的 token 访问资源 B。

#### 场景 B：刷新令牌轮换（`grant_type=refresh_token`）

```http
POST /oauth/token HTTP/1.1
Host: auth.corp.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=rt_live_1a2b3c4d5e6f7a8b9c0d&client_id=fde-hub-prod&resource=https%3A%2F%2Fapi.corp.example.com
```

**成功响应**：`200 OK`（返回**全新**的 `access_token` 与**全新**的 `refresh_token`，新 `refresh_token` 必须不同于旧值）

```json
{
  "access_token": "at_live_new_7c6d5e4f3a2b1c0d",
  "token_type": "Bearer",
  "expires_in": 600,
  "refresh_token": "rt_live_new_0f9e8d7c6b5a4938",
  "scope": "openid mall.product"
}
```

**Refresh Token 安全红线**：
1. **强制轮换（Rotation）**：每次刷新成功，旧 `refresh_token` 立即标记为 `rotated`（已轮换失效），在同一 `family_id` 下签发全新的 `access_token` 与 `refresh_token`。
2. **重放检测 → 吊销整条 `family_id`**：若已被轮换（stale）或已被吊销的旧 `refresh_token` 再次提交，必须：
   - 返回 `400 Bad Request`（`{"error":"invalid_grant","error_description":"refresh token reuse detected"}`）或 `401`；
   - **同步吊销该 `family_id` 下全部 token**——包括最近刚轮换签发出去的新 `access_token_2` 与新 `refresh_token_2`！此后用 `access_token_2` 调用权限 key 接口或业务接口**必须立刻返回 `401`**。
3. **并发原子性**：同一 `refresh_token` 并发刷新时，必须使用数据库行锁 / Redis Lua CAS 保证至多 1 次成功，其余并发请求触发重放拒绝。
4. **禁用员工拦截**：若员工已在业务平台被禁用/离职，刷新必须立即返回 `400 invalid_grant`。
5. **无明文落库**：服务端仅保存 `refresh_token`（及不透明 `access_token`）的 **SHA-256 摘要**。

**标准错误响应示例**（`400 Bad Request`）：

```json
{
  "error": "invalid_grant",
  "error_description": "authorization code already used or expired"
}
```

---

### 2.5 接口 5：Token 吊销端点（RFC 7009）

- **端点**：`POST /oauth/revoke`（实际路径以 RFC 8414 `revocation_endpoint` 为准）
- **请求格式**：`Content-Type: application/x-www-form-urlencoded`

```http
POST /oauth/revoke HTTP/1.1
Host: auth.corp.example.com
Content-Type: application/x-www-form-urlencoded

token=at_live_new_7c6d5e4f3a2b1c0d&token_type_hint=access_token&client_id=fde-hub-prod
```

| 参数 | 必填 | 说明 |
| --- | --- | --- |
| `token` | 是 | 待吊销的 `access_token` 或 `refresh_token` |
| `token_type_hint` | 否 | `access_token` 或 `refresh_token`（仅作提示，服务端应按摘要查找真实类型） |
| `client_id` | 是 | 发起吊销的客户端 ID（机密客户端附带客户端凭证） |

**响应与语义**：
1. 无论 `token` 有效、已过期还是不存在，均返回 **`200 OK`**（RFC 7009 §2.2，防止通过响应探测 token 是否存在）。
2. 吊销 `access_token` 后，该 `access_token` 访问权限 key 接口与业务接口**必须立刻返回 `401`**（零缓存延迟或亚秒级同步）。
3. 吊销 `refresh_token` 时，**必须连带吊销同一 `family_id` 下的全部 `access_token` 与 `refresh_token`**（用户在 Hub 点击「解绑」或管理员触发离职清理时使用）。

---

### 2.6 接口 6：当前用户权限 Key 接口与业务 API 鉴权契约

- **权限 Key 端点**：`GET <permission_keys_path>`（推荐路径 `/api/permission-keys`，由 BizPack `pack.yaml` 的 `auth.permission_keys_request` 引用）
- **请求头**：`Authorization: Bearer <access_token>`

**请求示例**：

```http
GET /api/permission-keys HTTP/1.1
Host: api.corp.example.com
Authorization: Bearer at_live_new_7c6d5e4f3a2b1c0d
Accept: application/json
```

**成功响应**：`200 OK`，`Content-Type: application/json`

```json
{
  "user_id": "emp_op_alice",
  "permission_keys": [
    "product:view",
    "product:create",
    "product:edit",
    "price:set"
  ]
}
```

**字段契约**：
- `user_id`：必填，非空字符串，表示当前员工在业务平台内的稳定唯一用户 ID（FDE 会将其写入两阶段审计日志，与 FDE 账号关联追溯）。
- `permission_keys`：必填，JSON 字符串数组（无任何权限时返回 `[]`，**不可返回 `null` 或省略字段**）。每个字符串对应 BizPack 操作上声明的权限 key。

**必须返回 `401 Unauthorized` 的全部情形**：
1. 缺失 `Authorization` 头或非 `Bearer <token>` 格式；
2. `access_token` 无效、格式错误、已过期或已被 `/oauth/revoke` 吊销；
3. `access_token` 所属 `family_id` 因授权码重放或 Refresh Token 重放被吊销；
4. `access_token` 绑定的 `resource` 与当前受保护资源不匹配（RFC 8707 跨资源隔离）；
5. 员工账号在业务平台已被**禁用 / 冻结 / 离职**（必须**即时返回 `401`**，不能等到 token 自然过期！）。

> **重要**：鉴权失败**必须**使用 HTTP 状态码 **`401 Unauthorized`**，不要返回 HTTP `200` + `{"code": 401}`。若受保护资源配置了 RFC 9728，建议同步返回 `WWW-Authenticate: Bearer error="invalid_token", resource_metadata="..."`。

**业务接口鉴权要求**：
- 业务平台所有被 BizPack 调用的读写接口，均须接受 `Authorization: Bearer <access_token>`；
- 按上述同样的 token 有效性、资源绑定与员工状态规则鉴权，并复用业务平台原有 RBAC / 门店数据域校验：无业务权限时返回 `403 Forbidden`，凭证失效时返回 `401 Unauthorized`。

**在 BizPack `pack.yaml` 中的对应声明**：

```yaml
auth:
  type: oauth2                           # 标准 OAuth 2.1 + PKCE(S256) + RFC 8707
  required_scopes: [openid, mall.product]
  permission_keys_request: mall.auth.permission_keys
  user_id_expr: "data.user_id"
  keys_expr: "data.permission_keys"
  permission_cache_ttl_s: 60
```

---

## 3. 业务平台实现常见坑与避坑清单

| # | 常见坑 | 安全 / 联调后果 | 正确做法 |
| --- | --- | --- | --- |
| 1 | **`localhost` 与 `127.0.0.1` 混用或做前缀匹配 `redirect_uri`** | 攻击者可拼接 `/evil` 或利用开放重定向窃取授权码 `code`；或本地联调因环回地址不一致授权失败 | 对登记列表做**精确字符串全等比对**；不匹配时直接返回 HTTP `400`，绝不 `302` 跳转 |
| 2 | **允许 `code_challenge_method=plain` 或把 PKCE 设为可选** | 拦截到授权请求即可直接重放 `code_challenge` 当 `code_verifier`，PKCE 形同虚设 | 强制要求 `code_challenge` 非空且 `code_challenge_method == "S256"`；服务端用 SHA-256 + Base64URL 无填充校验 |
| 3 | **忘记在授权回调返回 `iss`，或 RFC 8414 `issuer` 与实际访问地址不一致** | 触发 OAuth Mix-Up 攻击，客户端误将 A 平台授权码发给 B 平台 | 元数据 `issuer` 与基地址严格一致；回调参数必须携带 `iss=<issuer>` 且 `state` 原样返回 |
| 4 | **Refresh Token 重放时只返回 `400`，忘记吊销新签发的 token 家族** | 窃取者先刷走新 token 后，合法客户端重放旧 token 只报错，窃取者手里的 `access_token_2` 仍可继续调用业务接口 | 按 `family_id` 组织同源令牌链；一旦检测到已轮换 refresh token 被重放，立刻将整条 `family_id` 置为 `revoked` |
| 5 | **纯无状态 JWT 导致禁用员工 / 吊销 token 后延迟失效** | 员工离职禁用后，在 JWT 过期前（5–15 分钟）仍可通过 Agent 查询甚至写入业务数据 | 推荐签发不透明 `access_token`（Redis 存 SHA-256 摘要 + `family_id` + `user_id`）；若用 JWT，网关每次请求须检查 Redis 中的 `family_id` 吊销表与员工禁用状态 |
| 6 | **忽略 RFC 8707 `resource` 绑定** | 为测试环境或系统 A 签发的 token 被重放到生产环境或系统 B | 在 `authorize` 与 `token` 阶段校验并绑定 `resource`，资源服务器校验 token 的 `resource/aud` 与自身一致，不符返回 `401` |
| 7 | **授权码重放未吊销已签发 token / 并发刷新未加锁** | 授权码截获后仍保留有效会话；高并发刷新产生双活 refresh token | 授权码单次消费并关联 `family_id`，重放时吊销该家族；刷新流程使用原子 CAS / 行锁保证互斥 |
| 8 | **权限 key 接口鉴权失败返回 HTTP `200` + 业务码 `401`** | FDE 无法按标准 OAuth 流程识别登录态失效并触发自动刷新或重授权提示 | 鉴权失败一律返回标准 HTTP `401 Unauthorized`；`permission_keys` 字段无权限时返回 `[]` 而非 `null` |

---

## 4. Studio / Hub 内置一致性自检对照表

FDE Studio 与 Hub 内置纯库 `hub/pkg/oauthconformance`（无需额外安装独立 CLI），在正式对接前可直接对业务平台的测试/预发环境执行以下 **6 组自动化正向 + 负向安全探针**。只有 **6/6 全部 `passed`**，业务平台才算符合 FDE 接入标准。

| 序号 | 自检项 ID（`CheckResult.ID`） | 正向探测内容 | 安全负向探测内容 | 常见失败排查方向 |
| --- | --- | --- | --- | --- |
| 1 | `discovery_rfc8414` | 拉取 `/.well-known/oauth-authorization-server`，校验必填端点存在且 URL/协议安全，并记录 RFC 9728 PRM 可用性 | 校验 `issuer` 与请求基地址精确一致（防 Mix-Up），校验 `code_challenge_methods_supported` 含 `"S256"` | 检查反代是否改写了 `issuer`、末尾斜杠是否多余、`S256` 是否声明 |
| 2 | `authorize_pkce_redirect` | 发起合法 `S256` + `resource` 授权请求，校验回调地址匹配 `redirect_uri` 且包含非空 `code`、原样 `state`、精确 `iss` | ① 缺 `code_challenge` 必须被拒；② `code_challenge_method=plain` 必须被拒；③ `redirect_uri` 追加 `/evil` 必须直接拒且**禁止 302 跳转** | 检查是否漏校验 PKCE、是否对未注册 `redirect_uri` 做了 302 错误跳转、是否漏回传 `iss` |
| 3 | `token_exchange_replay` | 携带正确 `code_verifier` + `resource` 成功换取 `access_token` + `refresh_token` | ① 错误 `code_verifier` 必须被拒（400/401）；② 重放同一已用 `code` 必须被拒（400/401） | 检查 PKCE S256 摘要是否使用无填充 Base64URL、授权码消费后是否未标记失效 |
| 4 | `refresh_rotation_replay` | 用 `refresh_token_1` 换取新 `access_token_2` + `refresh_token_2`（确认新旧 refresh 不同且 `access_token_2` 调权限接口返回 200） | 故意重放旧 `refresh_token_1`：不仅必须返回 400/401，且紧接着用 `access_token_2` 调权限接口**必须立刻返回 401**（验证整条 family 连锁吊销） | 检查是否仅拒绝旧 refresh 而未把整条 `family_id` 标为吊销，或网关是否缓存了无状态 JWT |
| 5 | `revoke_rfc7009` | 新取 token 后调用 `revocation_endpoint` 吊销并返回 200 | 吊销后立刻携带原 `access_token` 调用权限接口，**必须返回 401** | 检查 `/oauth/revoke` 是否真正写入吊销表，或资源服务是否未检查吊销状态 |
| 6 | `permission_keys_contract` | 携带有效 `access_token` 调用 `<permission_keys_path>` 返回 `200`，且 JSON 含非空 string `user_id` 与 string 数组 `permission_keys` | 不带 `Authorization` 头调用 `<permission_keys_path>`，**必须返回 401** | 检查字段名拼写、`permission_keys` 是否返回了 `null`、未授权是否误返回了 `200`/`302` 登录页 |

> **自检客户端安全说明**：`oauthconformance` 默认启用出站 SSRF 沙箱（`AllowPrivateNet: false`），禁止跟随非预期重定向并阻断回环、内网（RFC 1918）、链路本地/云元数据（`169.254.169.254`）与 CGNAT 地址；仅在受控内网测试环境由管理员/开发者显式开启 `AllowPrivateNet: true`。

---

## 5. 各技术栈快速落地参考与本地模拟服务

### 5.1 推荐技术选型（避免从零造轮子）

- **Java / Spring Boot 3**：推荐 **Spring Authorization Server**（内置 RFC 8414、OAuth 2.1 PKCE S256、RFC 9207 `iss`、RFC 7009 吊销）；需额外补齐：
  1. 自定义 `OAuth2RefreshTokenAuthenticationProvider` 或拦截器实现 `family_id` 重放检测与整族吊销；
  2. 启用 RFC 8707 `resource` 校验并绑定到 `OAuth2Authorization`；
  3. 暴露 `GET /.well-known/oauth-protected-resource` 与 `GET /api/permission-keys`，资源过滤器每次校验用户禁用状态与 token 吊销状态。
- **Go**：推荐使用 **Ory Fosite** 或自研轻量 OAuth 2.1 处理器（可参考本仓库 `hub/pkg/mockauth` 的 SHA-256 摘要存储与 `family_id` 轮换/重放吊销模型，生产环境替换为 PostgreSQL + Redis）。
- **Node.js / TypeScript**：推荐 **node-oidc-provider**（原生支持 OAuth 2.1、PKCE S256、RFC 8414、RFC 8707 `resourceIndicators`、RFC 9207 `iss`、Refresh Token Rotation + 重放吊销与 RFC 7009）。

### 5.2 本地联调模拟授权服务器（`mock-auth`）

在业务平台尚未完成改造期间，可直接启动仓库内置的模拟授权服务器进行端到端联调（默认加载 kp 商城演示账号 `op_alice`、`mgr_bob`、`disabled_eve`）：

```bash
cd hub && go run ./cmd/mock-auth
# 默认监听 http://127.0.0.1:8099
# 发现文档：http://127.0.0.1:8099/.well-known/oauth-authorization-server
# 受保护资源：http://127.0.0.1:8099/.well-known/oauth-protected-resource
# 权限接口：http://127.0.0.1:8099/api/permission-keys
```

业务平台自研完成后，建议先在测试环境运行 Studio 内置的一致性自检（`hub/pkg/oauthconformance`）确认 **6/6 全绿**，再进入 Hub 生产环境配置与指定运营灰度验收。
