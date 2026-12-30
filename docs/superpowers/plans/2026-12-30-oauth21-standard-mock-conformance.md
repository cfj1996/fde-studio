# 标准 OAuth 2.1 接入规范、模拟授权服务器与一致性自检实现计划（子计划 3/6）

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 交付业务平台标准 OAuth 2.1 + PKCE（对齐 MCP Authorization）接入规范文档、可内嵌单测与独立本地启动的模拟授权服务器 `hub/pkg/mockauth` + `hub/cmd/mock-auth`，以及供 Studio 与 Hub 直接调用的内置一致性自检库 `hub/pkg/oauthconformance`（本版本不做独立 CLI），使 FDE 侧开发与联调完全不等业务平台改造（D15）。

**Architecture:**
- `docs/oauth21-business-platform-guide.md`：面向客户/业务平台研发团队的标准接入契约文档；
- `hub/pkg/mockauth`（零 DB 依赖，内存线程安全实现）：完整实现 RFC 8414 元数据、RFC 9728 受保护资源元数据、OAuth 2.1 授权码 + PKCE S256 + RFC 9207 `iss`、RFC 8707 `resource` 绑定、Refresh Token 轮换与重放吊销整条 `family_id`、RFC 7009 吊销、权限 key 接口及员工禁用模拟；`hub/cmd/mock-auth` 为薄本地启动服务；
- `hub/pkg/oauthconformance`（零 DB 依赖，纯库供 Studio/Hub 调用）：复用出站 HTTP 安全检查，按项执行 6 大类一致性探针，输出结构化 `ConformanceReport`（`passed | failed | skipped` + 诊断详情）。

**Tech Stack:** Go 1.25（`hub/go.mod`）、Go 标准库（`net/http`、`crypto/sha256`、`crypto/rand`、`encoding/base64`、`encoding/json`、`net/http/httptest`、`testing`）、`github.com/cfj1996/fde-studio/hub/pkg/bizpack`、`github.com/cfj1996/fde-studio/hub/pkg/engine`（仅 Task 5 联调测试）。

**Spec:**
- 总体设计：`docs/superpowers/specs/2026-12-30-studio-business-network-design.md`（§12、§13、D5、D6、D14、D15）
- 协议规范：`docs/superpowers/specs/2026-12-30-bizpack-protocol-v0.2.md`（§3.1 `auth` 声明）

---

## Global Constraints

- 非测试 `.go` 文件 ≤ 500 行，单函数 ≤ 80 行；交付前运行 `bash scripts/check-file-size.sh hub/pkg/mockauth hub/pkg/oauthconformance hub/cmd/mock-auth`。
- `hub/pkg/mockauth` 与 `hub/pkg/oauthconformance` 严禁 import `database/sql` 或 `hub/internal/*`。
- **安全红线（对齐 `AGENTS.md` 与 MCP Authorization 规范）**：
  - 授权码与 Refresh Token 在 `mockauth` 内存存储中仅存 SHA-256 摘要，不存明文凭证；
  - 强制 PKCE `S256`（拒绝缺 `code_challenge`、拒绝 `plain`）；
  - `redirect_uri` 必须与客户端登记列表**精确字符串匹配**（绝不做前缀或模糊匹配，`localhost` 与 `127.0.0.1` 视为不等）；
  - 授权回调必须携带 `iss`（RFC 9207）并原样回传 `state`；
  - Authorization Code 单次消费，重放已用 code 时必须拒绝并吊销由该 code 签发的 token 家族；
  - Refresh Token 每次使用必须轮换，检测到重放旧 Refresh Token 时必须立即吊销整条 `family_id` 下全部 token（返回 400/401）；
  - Token 绑定 `resource`（RFC 8707），携带错误 `resource` 的 token 访问受保护接口返回 401；
  - 一致性自检库默认执行 SSRF 出站防护（`AllowPrivateNet: false` 默认阻断内网/元数据，测试环境显式开启）且禁止跟随非预期重定向（捕获授权码的 302 跳转必须校验 `Location`）。
- 本版本不做面向用户的独立 CLI，自检能力以纯 Go 库 `hub/pkg/oauthconformance` 暴露给 Studio 与 Hub。
- 测试运行：`cd hub && go test -race -count=1 ./pkg/mockauth/... ./pkg/oauthconformance/... ./cmd/mock-auth/...`。

## Review Focus

1. **OAuth Mix-Up 与 `issuer` 伪造**：若业务平台 `/.well-known/oauth-authorization-server` 返回的 `issuer` 与请求基地址不一致，或授权回调返回错误 `iss` → `oauthconformance` 必须明确报 `failed`（Task 4 `TestConformanceDetectsIssuerMixUp`）。
2. **PKCE 降级与 `redirect_uri` 宽松匹配**：若业务平台放行 `plain`、放行缺 `code_challenge`、或放行未精确注册的 `redirect_uri`（如 `localhost` vs `127.0.0.1` 或追加子路径）→ `mockauth` 必须拒绝，且 `oauthconformance` 负向探针必须能抓出不合规服务端（Task 2、Task 4 `TestConformanceDetectsBrokenPKCEAndRedirect`）。
3. **Refresh Token 重放与整条 Family 吊销**：Refresh Token 轮换后，旧 Refresh Token 被重放 → `mockauth` 必须拒绝**且连带吊销新签发的 Access/Refresh Token**（再次调用权限接口返回 401），`oauthconformance` 必须验证这一连锁吊销而非仅看重放返回 400（Task 3 `TestMockAuthRefreshReplayRevokesFamily`、Task 4 `TestConformanceVerifiesRefreshRotationAndReplayRevocation`）。
4. **Authorization Code 重放与跨资源 Token 混用**：已用授权码被重放 → 吊销已签发 token；为资源 A 签发的 token 携带访问资源 B → 返回 401（Task 2 `TestMockAuthCodeReplayAndResourceBinding`）。
5. **禁用账号与吊销即时生效**：员工在 `mockauth` 被禁用或调 RFC 7009 `/oauth/revoke` 吊销后，存量 Access Token 调权限 key 接口必须立刻返回 401，Refresh Token 也无法再换新（Task 3 `TestMockAuthRevokeAndDisableUserImmediateEffect`）。

---

## File Structure

| 文件 | 职责 |
| --- | --- |
| `docs/oauth21-business-platform-guide.md` | 业务平台标准 OAuth 2.1 + PKCE + 权限 key 接入规范文档（含 6 项接口契约、错误码、安全红线与自检清单） |
| `hub/pkg/mockauth/types.go` | `Config`、`Client`、`User`、RFC 8414 / 9728 元数据结构、错误响应类型 |
| `hub/pkg/mockauth/store.go` | 线程安全内存存储（仅存 SHA-256 摘要：auth code、token family、refresh token、access token、用户禁用态） |
| `hub/pkg/mockauth/server.go` | `Server` HTTP 路由装配、发现端点（RFC 8414 / 9728）、`/oauth/authorize`（自动测试批准 + 交互式表单批准页） |
| `hub/pkg/mockauth/token.go` | `/oauth/token`（authorization_code + refresh_token 轮换与重放吊销）、`/oauth/revoke`（RFC 7009）、`/api/permission-keys` |
| `hub/cmd/mock-auth/main.go` | 薄本地联调启动入口（加载默认 kp 演示用户与客户端，监听 `127.0.0.1:8099`） |
| `hub/pkg/oauthconformance/types.go` | `TargetConfig`、`CheckID`、`CheckStatus`、`CheckResult`、`Report` |
| `hub/pkg/oauthconformance/client.go` | 受控 HTTP 探测客户端（默认禁自动重定向、SSRF IP 检查、PKCE S256 与 state 生成器） |
| `hub/pkg/oauthconformance/checks_discovery.go` | 探针 1–2：RFC 8414 / 9728 元数据与 `issuer` 防 Mix-Up、授权端点 PKCE/`redirect_uri`/`iss`/`state` 正反向探测 |
| `hub/pkg/oauthconformance/checks_token.go` | 探针 3–6：Token 交换与 code 重放、Refresh 轮换与重放吊销 family、RFC 7009 吊销即时失效、权限 key 契约与 401 校验 |
| `hub/pkg/oauthconformance/runner.go` | `Run(ctx, TargetConfig) (*Report, error)` 总编排器（聚合 6 组检查并输出确定性报告） |

---

### Task 1: 业务平台标准 OAuth 2.1 + 权限 key 接入规范文档

**Files:**
- Create: `docs/oauth21-business-platform-guide.md`

- [ ] **Step 1: 编写完整接入规范文档**
  - 明确注明本规范是 FDE 一期标准授权方案（设计稿 §13 / D5 / D6 / D15），取代旧版 `docs/auth-protocol.md` 中由 FDE 自签 JWT 的方案；
  - 逐项写清业务平台需提供的 6 个标准端点与请求/响应示例：
    1. `GET /.well-known/oauth-authorization-server`（RFC 8414，必含 `issuer`、`authorization_endpoint`、`token_endpoint`、`revocation_endpoint`、`code_challenge_methods_supported: ["S256"]`、`grant_types_supported`、`response_types_supported`）；
    2. `GET /.well-known/oauth-protected-resource`（RFC 9728，含 `resource`、`authorization_servers`、`scopes_supported`）；
    3. `GET /oauth/authorize`（强制 `code_challenge_method=S256`、`redirect_uri` 精确匹配、`resource` 参数、回调返回 `code` + `state` + `iss`）；
    4. `POST /oauth/token`（`authorization_code` 与 `refresh_token`；access token 短时有效 5–15 分钟；Refresh Token Rotation + 重放吊销整条 `family_id`；`resource` 绑定）；
    5. `POST /oauth/revoke`（RFC 7009，支持吊销 access/refresh token）；
    6. `GET <permission_keys_path>`（携带 `Authorization: Bearer <access_token>`，返回 `{"user_id": "...", "permission_keys": ["..."]}`；未授权/过期/吊销/禁用一律 `401`）；
  - 附上业务平台常见坑清单（`localhost` vs `127.0.0.1`、`S256` 校验、Refresh 重放吊销、禁用账号即时失效）及 Studio 内置自检对照表。
- [ ] **Step 2: 提交** — `git add -- docs/oauth21-business-platform-guide.md && git commit -m "docs(auth): 发布业务平台标准 OAuth 2.1 + PKCE 与权限 key 接入规范"`

---

### Task 2: `mockauth` 核心存储、元数据发现与授权端点（PKCE S256 + RFC 9207 `iss`）

**Files:**
- Create: `hub/pkg/mockauth/types.go`, `hub/pkg/mockauth/store.go`, `hub/pkg/mockauth/server.go`
- Test: `hub/pkg/mockauth/authorize_test.go`

**Interfaces:**
- Produces:

```go
type Client struct {
    ClientID     string
    ClientSecret string   // 可选；空表示 public client
    RedirectURIs []string // 精确匹配白名单
    AllowedScopes []string
}
type User struct {
    UserID         string
    DisplayName    string
    Password       string // 仅本地模拟登录页使用
    PermissionKeys []string
    Disabled       bool
}
type Config struct {
    Issuer          string        // e.g. "http://127.0.0.1:8099"
    Resource        string        // e.g. "http://127.0.0.1:8099" (RFC 8707)
    AccessTokenTTL  time.Duration // 默认 10m
    RefreshTokenTTL time.Duration // 默认 24h
    AuthCodeTTL     time.Duration // 默认 2m
    Clients         []Client
    Users           []User
    AutoApproveUser string        // 非空时测试模式可自动批准指定用户（或通过 header/query 选择测试用户）
    Now             func() time.Time
}

type Server struct{ /* 实现 http.Handler */ }
func NewServer(cfg Config) (*Server, error)
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request)
func (s *Server) DisableUser(userID string)   // 模拟老系统禁用员工，立即失效全部 token
func (s *Server) EnableUser(userID string)
func (s *Server) SetUserPermissions(userID string, keys []string)
```

安全细节：
- `store.go` 对所有 `authCode`、`accessToken`、`refreshToken` 仅存 `sha256` hex 摘要（绝不落明文到内部 map key/value）；
- `GET /.well-known/oauth-authorization-server` 返回标准 RFC 8414 JSON（含 `code_challenge_methods_supported: ["S256"]`、`authorization_response_iss_parameter_supported: true`）；
- `GET /.well-known/oauth-protected-resource` 返回 RFC 9728 JSON；
- `GET /oauth/authorize` 严格校验：`client_id` 存在、`redirect_uri` 精确等于登记项（未匹配时返回 400 绝不重定向防开放重定向！）、`response_type == "code"`、`code_challenge != ""`、`code_challenge_method == "S256"`（拒 `plain`）、`scope` 在允许范围内、`resource` 非空且匹配（如配置了 `Resource`）；支持 `AutoApproveUser`（或 `POST /oauth/authorize` 提交模拟登录表单）签发一次性 code 并 302 回调 `?code=...&state=...&iss=<issuer>`。

- [ ] **Step 1: 写失败测试** (`authorize_test.go`)

```go
func TestMockAuthDiscoveryMetadata(t *testing.T)       // RFC 8414 & RFC 9728 端点字段完整、issuer 一致、S256 声明存在
func TestMockAuthAuthorizePKCEAndRedirectURI(t *testing.T) // 1) 缺 code_challenge 或 method=plain -> 400/error；2) redirect_uri localhost vs 127.0.0.1 或追加路径 -> 400 且不重定向；3) 合法请求 -> 302 回调含 code、原样 state、精确 iss；4) 禁用用户拒绝签发
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test ./pkg/mockauth/ -run 'TestMockAuthDiscovery|TestMockAuthAuthorize' -v`
- [ ] **Step 3: 实现 `types.go`、`store.go`、`server.go`**
- [ ] **Step 4: 运行确认通过** — 同 Step 2，PASS。
- [ ] **Step 5: 提交** — `git add -- hub/pkg/mockauth && git commit -m "feat(mockauth): OAuth 2.1 元数据发现与 PKCE S256 授权端点"`

---

### Task 3: `mockauth` Token 交换、Refresh 轮换与重放吊销、RFC 7009 吊销、权限 key 接口及 `cmd/mock-auth`

**Files:**
- Create: `hub/pkg/mockauth/token.go`, `hub/cmd/mock-auth/main.go`
- Modify: `hub/pkg/mockauth/server.go`（注册 `/oauth/token`、`/oauth/revoke`、`/api/permission-keys` 路由）
- Test: `hub/pkg/mockauth/token_test.go`

**Interfaces:**
- Consumes: Task 2 `Server`, `store.go`
- Produces:
  - `POST /oauth/token`：
    - `grant_type=authorization_code`：校验 `client_id`、`redirect_uri` 精确一致、`code_verifier` 的 `base64url(sha256(verifier)) == code_challenge`、`resource` 一致；**单次消费 code**，若 code 已被消费过（重放）立即吊销该 code 关联的整条 `family_id` 全部 token 并返回 400 `invalid_grant`；签发短时 `access_token` + 新 `refresh_token`（绑定 `family_id` 与 `resource`）。
    - `grant_type=refresh_token`：校验 `client_id` 与 `refresh_token` 摘要；若该 token 已轮换（被重放！）或已吊销，**立即吊销整条 `family_id` 下的全部 access/refresh token** 并返回 400 `invalid_grant`；若用户已被禁用则返回 400 `invalid_grant`；否则将旧 refresh 标为已轮换，签发全新 access + refresh token（同 `family_id`）。
  - `POST /oauth/revoke`（RFC 7009）：按 SHA-256 摘要吊销对应 access 或 refresh token（吊销 refresh token 时连带吊销同 `family_id`），按 RFC 7009 未知 token 也返回 200 OK；
  - `GET /api/permission-keys`：解析 `Authorization: Bearer <token>`（缺失或非 Bearer 返回 401 + `WWW-Authenticate` 指向 PRM 文档），校验 token 摘要有效、未过期、未吊销、`resource` 匹配且用户未禁用，返回 `{"user_id": "...", "permission_keys": [...]}`；
  - `DefaultKPConfig(issuer string) Config`：内置 kp 演示配置（`op_alice` 持 `["product:view", "product:create", "product:edit", "price:set"]`、`mgr_bob` 持 `["product:view"]`、`disabled_eve` 禁用状态），供 `cmd/mock-auth` 与端到端测试一键使用。

- [ ] **Step 1: 写失败测试** (`token_test.go`)

```go
func TestMockAuthCodeReplayAndResourceBinding(t *testing.T)       // 1) 错误 code_verifier 拒；2) 合法交换拿 access+refresh；3) 重放已用 code 拒且原 access 立即 401；4) 携带不匹配 resource 拒
func TestMockAuthRefreshReplayRevokesFamily(t *testing.T)         // 1) refresh 轮换出 token2，token2 调权限接口 200；2) 重放旧 refresh1 -> 400 且 token2 的 access 与 refresh2 立即全失效(401/400)
func TestMockAuthRevokeAndDisableUserImmediateEffect(t *testing.T)// 1) RFC 7009 吊销后原 access 立即 401；2) DisableUser 后原 access 立即 401 且 refresh 失败；3) SetUserPermissions 实时反映在 /api/permission-keys；4) -race 并发轮换仅 1 次成功
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test -race -count=1 ./pkg/mockauth/... -run 'TestMockAuthCodeReplay|TestMockAuthRefreshReplay|TestMockAuthRevoke' -v`
- [ ] **Step 3: 实现 `token.go`、`cmd/mock-auth/main.go` 并在 `server.go` 挂路由**
- [ ] **Step 4: 运行确认通过** — `cd hub && go test -race -count=1 ./pkg/mockauth/... ./cmd/mock-auth/... -v && go vet ./pkg/mockauth/... ./cmd/mock-auth/...`
- [ ] **Step 5: 提交** — `git add -- hub/pkg/mockauth hub/cmd/mock-auth && git commit -m "feat(mockauth): Token 轮换与重放吊销、RFC 7009 吊销、权限 key 接口及本地启动服务"`

---

### Task 4: Studio / Hub 内置 OAuth 2.1 一致性自检库（`hub/pkg/oauthconformance`）

**Files:**
- Create: `hub/pkg/oauthconformance/{types.go,client.go,checks_discovery.go,checks_token.go,runner.go}`
- Test: `hub/pkg/oauthconformance/conformance_test.go`

**Interfaces:**
- Consumes: Task 2/3 `mockauth.NewServer`（用于测试）
- Produces:

```go
type CheckStatus string
const (
    StatusPassed  CheckStatus = "passed"
    StatusFailed  CheckStatus = "failed"
    StatusSkipped CheckStatus = "skipped"
)

type TargetConfig struct {
    Issuer                string        // 业务平台授权服务器基地址
    Resource              string        // RFC 8707 resource URI（空时默认等于 Issuer）
    ClientID              string
    ClientSecret          string        // 可选
    RedirectURI           string
    Scopes                []string
    PermissionKeysPath    string        // 如 "/api/permission-keys"
    AuthorizeHeaders      map[string]string // 可选：测试环境自动批准头（如无交互自动授权）
    ObtainCode            func(ctx context.Context, authorizeURL string) (callbackURL string, err error) // 可选自定义交互钩子；为空时由探测客户端直接发起不跟随重定向的 GET 捕获 302 Location
    AllowPrivateNet       bool          // 生产默认 false；测试环境显式开启
    HTTPTimeout           time.Duration // 默认 10s
}

type CheckResult struct {
    ID       string      `json:"id"`       // discovery_rfc8414 | authorize_pkce_redirect | token_exchange_replay | refresh_rotation_replay | revoke_rfc7009 | permission_keys_contract
    Title    string      `json:"title"`
    Status   CheckStatus `json:"status"`
    Duration time.Duration `json:"duration"`
    Detail   string      `json:"detail"`
}

type Report struct {
    Passed  bool          `json:"passed"`
    Checks  []CheckResult `json:"checks"`
}

func Run(ctx context.Context, cfg TargetConfig) (*Report, error)
```

自检 6 组硬探针（每组包含正向与安全负向校验）：
1. `discovery_rfc8414`：拉取 `/.well-known/oauth-authorization-server`，校验 `issuer == cfg.Issuer`（防 Mix-Up）、`code_challenge_methods_supported` 含 `"S256"`、必要端点非空且为同源或安全 URL；
2. `authorize_pkce_redirect`：负向探针确认服务端拒绝缺 `code_challenge`、拒绝 `code_challenge_method=plain`、拒绝篡改后的 `redirect_uri`（加 `/evil` 后缀不发生 302 跳转）；正向探针发起 S256 授权并校验回调带 `code`、原样 `state` 与 `iss == cfg.Issuer`；
3. `token_exchange_replay`：先用错误 `code_verifier` 换 token 必须被拒；再用正确 `code_verifier` + `resource` 换出 `access_token` + `refresh_token`；再重放同一个 `code` 必须被拒；
4. `refresh_rotation_replay`：用 `refresh_token_1` 换出 `access_token_2` + `refresh_token_2`（验证新 refresh token 与旧值不同且 `access_token_2` 可调权限接口返回 200）；再故意重放旧的 `refresh_token_1` 必须被拒**且**随后用 `access_token_2` 调权限接口必须返回 401（验证整条 family 连锁吊销！）；
5. `revoke_rfc7009`：新获一套 token，调用 `revocation_endpoint` 吊销后，原 `access_token` 调权限接口必须立即返回 401；
6. `permission_keys_contract`：有效 token 调用 `PermissionKeysPath` 返回 200 且合法 JSON 含非空 string `user_id` 与 string 数组 `permission_keys`；无 token 调用必须返回 401。

- [ ] **Step 1: 写失败测试** (`conformance_test.go`)

```go
func TestConformancePassesAgainstMockAuth(t *testing.T)              // 对 mockauth.NewServer 跑 Run -> Report.Passed == true，6/6 全 StatusPassed
func TestConformanceDetectsIssuerMixUp(t *testing.T)                 // 构造元数据返回错误 issuer 的 mock -> discovery_rfc8414 StatusFailed
func TestConformanceDetectsBrokenPKCEAndRedirect(t *testing.T)       // 构造放行 plain PKCE 或宽松 redirect_uri 的缺陷服务端 -> authorize_pkce_redirect StatusFailed
func TestConformanceVerifiesRefreshRotationAndReplayRevocation(t *testing.T) // 构造只拒绝旧 refresh 但不吊销新 access（未吊销 family）的缺陷服务端 -> refresh_rotation_replay StatusFailed
func TestConformanceBlocksPrivateNetByDefault(t *testing.T)          // AllowPrivateNet=false 探测 127.0.0.1 -> 被 SSRF 沙箱阻断
```

- [ ] **Step 2: 运行确认失败** — `cd hub && go test -race -count=1 ./pkg/oauthconformance/... -v`
- [ ] **Step 3: 实现 `types.go`、`client.go`、`checks_discovery.go`、`checks_token.go`、`runner.go`**
- [ ] **Step 4: 运行确认通过** — 同 Step 2，PASS。
- [ ] **Step 5: 提交** — `git add -- hub/pkg/oauthconformance && git commit -m "feat(oauthconformance): Studio/Hub 内置 OAuth 2.1 一致性自检库"`

---

### Task 5: 端到端互联集成测试（`mockauth` + `oauthconformance` + `hub/pkg/engine` + `kp-mall`）

**Files:**
- Create: `hub/pkg/oauthconformance/e2e_engine_auth_test.go`

- [ ] **Step 1: 编写端到端互联测试**
  - 启动 `mockauth.NewServer(DefaultKPConfig(...))` 并挂接模拟 kp 商品业务路由（校验 `Authorization: Bearer` 指向同一 `mockauth` 验证器）；
  - 第 1 步：`oauthconformance.Run` 对该模拟业务平台跑 6 项一致性自检全部 PASS；
  - 第 2 步：以运营账号 `op_alice` 完成真实 OAuth 2.1 + PKCE 授权拿到短时 `access_token` + `refresh_token`，接入 `engine.Executor`（实现 `engine.TokenProvider` 持有员工 token）：
    - 调 `FetchPermissionKeys` 拿到 `["product:view", "product:create", "product:edit", "price:set"]` -> `Catalog.VisibleOperations` 可见 `create_basic`/`set_level_price`/`set_tags`；
    - 以只读店长 `mgr_bob`（仅 `["product:view"]`）授权 -> 写操作全部被裁剪不可见，`ConfirmAndExecute` 零写请求拒绝；
    - `mockauth.DisableUser("op_alice")` 禁用员工后，存量 token 再调 `FetchPermissionKeys` 立即返回 `ErrAuthExpired`（401），模拟业务平台禁用即失效！
- [ ] **Step 2: 运行全仓库门禁**
  - `cd hub && go test ./...`
  - `cd hub && go test -race -count=1 ./pkg/mockauth/... ./pkg/oauthconformance/... ./cmd/mock-auth/...`
  - `cd hub && go vet ./pkg/mockauth/... ./pkg/oauthconformance/... ./cmd/mock-auth/...`
  - `bash scripts/check-file-size.sh hub/pkg/mockauth hub/pkg/oauthconformance hub/cmd/mock-auth`
  - `cd hub && go list -f '{{.Imports}}' ./pkg/mockauth ./pkg/oauthconformance`（确认零 `database/sql` 与 `hub/internal/*`）
- [ ] **Step 3: 提交** — `git add -- hub/pkg/oauthconformance/e2e_engine_auth_test.go && git commit -m "test(oauthconformance): 补齐 OAuth 2.1 + mockauth + engine 权限裁剪端到端互联测试"`

---

## 自检记录

- 规范与决定覆盖：§13 全部 6 项业务平台标准接口 → Task 1 文档 + Task 2/3 `mockauth` + Task 4 `oauthconformance`；D5/D6 员工本人 OAuth 授权 + 权限 key 接口 → Task 3 & Task 5 互联测试；D15 接入规范 + 模拟授权服务器 + 内置自检库 → Task 1–4；无独立 CLI、零明文凭证存储、Refresh 重放吊销整条 family → 全部落入 Global Constraints 与 Review Focus。
- 接口一致：`mockauth.Server` / `DefaultKPConfig`、`oauthconformance.Run` / `TargetConfig` / `Report`、以及 Task 5 消费 `engine.Executor` / `engine.Catalog` / `engine.ErrAuthExpired` 签名严格对齐 `main` 现有代码。
