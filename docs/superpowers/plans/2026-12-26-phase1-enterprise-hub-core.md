# Enterprise Hub Core Runtime (Phase 1A) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the greenfield Go **Enterprise Hub** core runtime (`hub/`) and zero-backend **local Go CLI sidecar** (`fde-cli`) covering modular FDE pack loading, unified `google/cel-go` data/policy evaluation, OAuth 2.1 Resource Server + 3-mode downstream auth, 6-operator bounded Rx-style async HTTP pipelines, Redis/WS Workspace State Bus, two-phase human approval with deterministic guardrails, enhanced Remote MCP with hierarchical discovery + `MCP Apps (ui://)` wrapping, proactive triggers, and 2 end-to-end benchmark packs.

**Architecture:** Greenfield Go 1.24 monorepo module under `hub/` (zero coupling to legacy Node prototypes). The Enterprise Hub is a stateless-horizontally-scalable Go HTTP/WS service with **zero LLM loop** and **zero container code-execution sandbox**, backed by PostgreSQL (immutable audit + packs + approvals) and Redis (ephemeral workspace state, optimistic locks, `pe` revocation epochs, 3-level kill-switches, business-object locks), with in-memory store implementations for fast deterministic unit tests. The exact same `pack`, `celengine`, and `pipeline` packages compile into `cmd/fde-cli` so FDE Studio (Plan 3) runs identical static checks and Step Inspector traces locally with zero external backend.

**Tech Stack:** Go 1.24, `github.com/google/cel-go`, `gopkg.in/yaml.v3`, `github.com/golang-jwt/jwt/v5`, `github.com/coder/websocket`, `github.com/redis/go-redis/v9`, `github.com/jackc/pgx/v5`, `golang.org/x/sync/errgroup`, `net/http` (Go 1.24 enhanced `ServeMux`).

**Spec:** `docs/superpowers/specs/2026-12-24-fde-studio-boundaries-and-features-design.md`

> **Phase 1 Multi-Plan Roadmap:** Per scope decomposition, Phase 1 MVP is split into 3 independently runnable plans:
> - **Plan 1 (this document):** `hub/` — Enterprise Hub Core Runtime (Go) + `fde-cli` Sidecar + 2 Benchmark Packs.
> - **Plan 2 (next):** `ui/` — Official React 19 A2UI Core Catalog (~15–20 Phase-1 components), Hosted H5 Web App, `MCP Apps (ui://)` bundle target, and standalone external WeCom Self-Built App Reference Bot Adapter.
> - **Plan 3 (after Plan 2):** `studio/` — FDE Studio Desktop Workbench (Tauri 2 + React 19 calling `fde-cli` locally + Hub Control Plane API remotely).

## Global Constraints

- Enterprise Hub MUST contain **zero LLM conversation loop** and **zero server-side container/MicroVM code execution sandbox**.
- FDE Packs MUST NOT contain arbitrary server-side executable code; all data transforms, business hard guardrails, approval routing, DLP masking, and trigger predicates use **`google/cel-go`** exclusively.
- 6-operator bounded async pipeline supports ONLY `sequence`, `parallel`, `for_each`, `paginate`, `switch`, and `timeout`/`on_error`/`retry` (read-only), with hard static caps: `max_items <= 50`, `concurrency <= 5`, `max_pages <= 10`, and mandatory global `timeout`; no arbitrary `while` loops and no dynamic undeclared URLs.
- OAuth 2.1 Resource Server implements **RFC 9728** (`/.well-known/oauth-protected-resource` + `401 WWW-Authenticate`), **RS256 JWKS** verification, **RFC 8707 `aud`** binding, **No Token Passthrough** (inbound MCP bearer token MUST NEVER reach downstream Java APIs), and strict separation of `read`/`stage` (MCP) vs `approve` (human confirmation session only).
- Workspace drafts live in isolated Redis ephemeral storage (DLM TTL), NEVER inside LLM conversation messages; edits use **stable semantic IDs + domain atomic actions** (never array-index JSON Patch) with optimistic `version` locking.
- High-risk writes enforce: (1) deterministic `cel-go` business hard guardrails first, (2) out-of-band human confirmation with frozen read-only snapshot & Diff, (3) at-most-once execution with readback reconciliation and `manual_review` object lock on inconclusive non-idempotent timeout.
- Multi-domain packs isolate target connector allowlists and workspace `namespace` prefixes; MCP `tools/list` uses two-stage hierarchical domain discovery rather than dumping 100+ tools flat.
- Git hygiene: commit only intentional source/config/test files; never commit compiled binaries, runtime outputs, or temporary artifacts.

## Review Focus

1. **Token passthrough & `approve` scope escalation:** Inbound MCP client sends a token containing `approve` scope or relies on its token reaching a downstream Java API → Hub rejects `approve` on MCP endpoints (`403`) and strips/replaces credentials via the configured downstream connector auth mode (never forwarding inbound `Authorization`). *(Pinned in Task 3)*
2. **Cross-pack SSRF & cross-owner workspace leakage:** A pipeline attempts to call an undeclared URL/host, or User B / Pack B attempts to read or patch User A's / Pack A's workspace → Static loader rejects undeclared endpoints; Workspace State Bus rejects cross-owner and cross-namespace access (`403`). *(Pinned in Task 1, Task 4, Task 5)*
3. **Unbounded loops or non-idempotent writes inside `for_each`/`retry`:** A pack omits `max_items`/`concurrency`/`max_pages`, exceeds hard ceilings, or puts a `mutation` endpoint inside `for_each` or `retry` → Pack linter/validator rejects the pack statically before load. *(Pinned in Task 1 & Task 4)*
4. **Concurrent human edit vs stale LLM action & approval fatigue:** User edits canvas (`version` 1 → 2) while Agent sends stale `base_version=1`, or Agent proposes a price below cost floor (`sale_price < cost_price * 0.8`) → State Bus returns `409 VERSION_CONFLICT` with latest state; Approval Engine blocks deterministically at the `cel-go` guardrail before creating an approval link. *(Pinned in Task 5 & Task 6)*
5. **Non-idempotent write timeout causing duplicate writes:** Downstream Java save API times out on `idempotent: false` and readback is inconclusive → Approval Engine does NOT retry, enters `manual_review`, locks `business_object_key` (`409 BUSINESS_OBJECT_LOCKED` on new stage attempts), and only unlocks after explicit Control API resolution. *(Pinned in Task 6)*

---

## File Structure Map

```text
hub/
├── go.mod
├── go.sum
├── cmd/
│   ├── hub/main.go                       # Enterprise Hub HTTP/MCP/WS binary
│   └── fde-cli/main.go                   # Zero-backend local CLI sidecar for FDE Studio
├── internal/
│   ├── pack/
│   │   ├── types.go                      # PackManifest, Connector, Capability, Pipeline, A2UISurface, Policy types
│   │   ├── loader.go                     # YAML/JSON pack loader + static validator (caps, SSRF, cycles, write-in-loop)
│   │   └── loader_test.go
│   ├── celengine/
│   │   ├── engine.go                     # Unified google/cel-go compiler (static type check) & evaluator (data/guard/DLP/route)
│   │   └── engine_test.go
│   ├── auth/
│   │   ├── oauth.go                      # RFC 9728 metadata, RS256 JWKS verifier, aud/scope/pe/kill-switch checks
│   │   ├── downstream.go                 # 3-mode downstream connector auth (oauth_obo, hub_signed_header, service_account)
│   │   ├── store.go                      # AuthStore interface + InMemoryAuthStore + RedisAuthStore
│   │   └── auth_test.go
│   ├── pipeline/
│   │   ├── executor.go                   # 6-operator bounded Rx-style Go executor + StepTrace capture (Step Inspector)
│   │   └── executor_test.go
│   ├── workspace/
│   │   ├── store.go                      # WorkspaceStore interface + InMemoryWorkspaceStore + RedisWorkspaceStore (DLM TTL)
│   │   ├── bus.go                        # Stable-ID atomic ops, optimistic lock, multi-tab isActive focus, WS/SSE hub
│   │   └── bus_test.go
│   ├── approval/
│   │   ├── store.go                      # ApprovalStore interface + InMemoryStore + PostgresRedisStore (immutable audit + object lock)
│   │   ├── engine.go                     # CEL hard guardrail → frozen snapshot Diff → human approve → at-most-once write → readback
│   │   └── engine_test.go
│   ├── mcp/
│   │   ├── server.go                     # Streamable HTTP Remote MCP + 2-stage hierarchical discovery + L0-L3 + MCP Apps ui:// + DLP
│   │   └── server_test.go
│   ├── notify/
│   │   ├── scheduler.go                  # Cron/Webhook proactive trigger evaluator (cel-go) + ChannelDispatcher
│   │   └── scheduler_test.go
│   ├── control/
│   │   ├── api.go                        # Remote Control Plane HTTP API (pack install/rollback, audit, manual_review, kill-switch)
│   │   └── api_test.go
│   └── storage/
│       └── postgres_schema.sql           # Greenfield PG schema (packs, approvals, object_locks, immutable audit_records, org_grants)
└── examples/
    ├── packs/
    │   ├── store-replenish/pack.yaml     # Benchmark A: Store replenishment + below-margin discount approval
    │   └── mall-listing/pack.yaml        # Benchmark B: Product listing + lightweight mall floor subset
    └── integration_test.go               # End-to-end tests across both benchmark packs + mock Java backends
```

---

### Task 1: Greenfield Go Module, Pack Schema & Static Validator

**Files:**
- Create: `hub/go.mod`
- Create: `hub/internal/pack/types.go`
- Create: `hub/internal/pack/loader.go`
- Test: `hub/internal/pack/loader_test.go`

**Interfaces:**
- Consumes: none (foundation package)
- Produces:
  - `type Pack struct { Manifest Manifest; Connectors map[string]Connector; Capabilities map[string]Capability; Surfaces map[string]A2UISurface; Triggers []TriggerSpec }`
  - `type Connector struct { ID string; BaseURL string; AuthMode ConnectorAuthMode; Endpoints map[string]EndpointSpec }` (`ConnectorAuthMode`: `"oauth_obo" | "hub_signed_header" | "service_account"`)
  - `type PipelineSpec struct { Timeout string; Steps []StepSpec; Output map[string]string }` (`StepSpec.Op`: `"sequence" | "parallel" | "for_each" | "paginate" | "switch" | "call"`)
  - `func LoadPackFromDir(dir string) (*Pack, error)`
  - `func ValidatePack(p *Pack) []ValidationError`

- [ ] **Step 1: Initialize Go module `hub/go.mod`**

Run: `go mod init github.com/cfj1996/fde-studio/hub` in `hub/` and add `gopkg.in/yaml.v3`.

- [ ] **Step 2: Write failing tests in `hub/internal/pack/loader_test.go`**

Test cases (assert exact error codes):
1. `TestValidatePack_ValidMinimalPack`: valid namespace `store`, connector with allowlisted `GET` and `POST` endpoints, bounded `for_each` (`max_items: 20, concurrency: 3`), bounded `paginate` (`max_pages: 5`), returns 0 errors.
2. `TestValidatePack_RejectsUndeclaredEndpointSSRF` *(Review Focus #2)*: pipeline step references `call: "http://10.0.0.1/secret"` or undeclared endpoint ID → returns error code `UNDECLARED_ENDPOINT`.
3. `TestValidatePack_RejectsUnboundedLoopAndExceededCaps` *(Review Focus #3)*: `for_each` with `max_items: 100` (> 50) or `concurrency: 10` (> 5), `paginate` with `max_pages: 0` or `15` (> 10), or missing pipeline `timeout` → returns error codes `CAP_EXCEEDED` / `MISSING_TIMEOUT`.
4. `TestValidatePack_RejectsMutationInLoopOrRetry` *(Review Focus #3)*: `for_each` or step with `retry > 0` calls an endpoint whose `kind == "mutation"` → returns error code `MUTATION_NOT_ALLOWED_IN_LOOP_OR_RETRY`.
5. `TestValidatePack_RejectsInvalidNamespaceAndMissingManifest`: capability ID does not start with `<namespace>.` → returns `NAMESPACE_VIOLATION`.

- [ ] **Step 3: Run tests to verify failure**

Run: `go test ./internal/pack/... -v` (Cwd: `hub/`)
Expected: FAIL (undefined types/functions).

- [ ] **Step 4: Implement `hub/internal/pack/types.go` and `hub/internal/pack/loader.go`**

Define exact YAML/JSON structs matching spec §6.1–§6.5, enforce hard constants (`MaxForEachItems = 50`, `MaxForEachConcurrency = 5`, `MaxPaginatePages = 10`, `MaxPipelineTimeout = 30 * time.Second`), recursively walk nested steps for all checks, and parse `pack.yaml` in `LoadPackFromDir`.

- [ ] **Step 5: Run tests to verify pass**

Run: `go test ./internal/pack/... -v` (Cwd: `hub/`)
Expected: PASS (all 5 tests).

- [ ] **Step 6: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/pack/types.go hub/internal/pack/loader.go hub/internal/pack/loader_test.go
git commit -m "feat(hub): add greenfield pack schema and static validator with SSRF and loop-cap guards"
```

---

### Task 2: Unified `google/cel-go` Compiler & Evaluator

**Files:**
- Create: `hub/internal/celengine/engine.go`
- Test: `hub/internal/celengine/engine_test.go`

**Interfaces:**
- Consumes: none (standard `map[string]any` / typed declarations)
- Produces:
  - `type Engine struct`
  - `func NewEngine() (*Engine, error)`
  - `func (e *Engine) Compile(expr string, expectedKind OutputKind) (*Program, error)` (`OutputKind`: `KindAny | KindBool | KindString`)
  - `func (p *Program) Eval(vars EvalContext) (any, error)`
  - `func (p *Program) EvalBool(vars EvalContext) (bool, error)`
  - `func (e *Engine) ApplyDLP(payload map[string]any, rules []DLPRule, ctx EvalContext) (map[string]any, error)`
  - `type EvalContext struct { Input, Draft, Base, Steps, User, Host map[string]any }`

- [ ] **Step 1: Add `github.com/google/cel-go` dependency and write failing tests in `hub/internal/celengine/engine_test.go`**

Test cases:
1. `TestCompile_StaticTypeCheckRejectsInvalidExpr`: syntax error or non-bool expression compiled with `KindBool` returns compile-time error before runtime.
2. `TestEval_DataTransformAndFilter`: CEL expression filters out inactive SKUs and computes gross margin (`(sale_price - cost_price) / sale_price`).
3. `TestEvalBool_DeterministicBusinessHardGuardrail`: `draft.items.all(i, i.sale_price >= i.cost_price * 0.8) && size(draft.items) <= 20` returns `false` when one item has `sale_price: 59.9, cost_price: 400`.
4. `TestEval_ApprovalRouting`: `draft.discount < 0.75 ? "ROUTE_FINANCE_MANAGER" : "SELF_CONFIRM"` evaluates cleanly for both branches.
5. `TestApplyDLP_MasksSensitiveFieldsForExternalHost`: when `host.trust_tier == "EXTERNAL"` and DLP rule condition matches, `buyer_phone` becomes `"***MASKED***"` and `cost_price` is removed; when `host.trust_tier == "INTERNAL"`, fields remain intact.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/celengine/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/celengine/engine.go`**

Configure `cel.NewEnv` with `cel.Variable` declarations for `input`, `draft`, `base`, `steps`, `user`, `host`, standard macros (`all`, `exists`, `filter`, `map`), cost limit (`cel.CostLimit(100000)` to guarantee bounded execution), and zero custom I/O functions. Implement `ApplyDLP` for `mask` and `omit` actions on dot-paths without mutating caller maps.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/celengine/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/celengine/engine.go hub/internal/celengine/engine_test.go
git commit -m "feat(hub): add unified google/cel-go static compiler, guardrail evaluator, and DLP engine"
```

---

### Task 3: OAuth 2.1 Resource Server & 3-Mode Downstream Connector Auth

**Files:**
- Create: `hub/internal/auth/store.go`
- Create: `hub/internal/auth/oauth.go`
- Create: `hub/internal/auth/downstream.go`
- Test: `hub/internal/auth/auth_test.go`

**Interfaces:**
- Consumes: `pack.Connector`, `pack.ConnectorAuthMode`
- Produces:
  - `type Principal struct { Sub string; ClientID string; TrustTier string; SiteID string; AllowedSites []string; Scopes []string; PolicyEpoch int64; JTI string }`
  - `type AuthStore interface { GetPolicyEpoch(ctx context.Context, userID string) (int64, error); IncrementPolicyEpoch(ctx context.Context, userID string) (int64, error); ListKillSwitches(ctx context.Context) ([]KillSwitchRule, error); PutKillSwitch(ctx context.Context, r KillSwitchRule) error; DeleteKillSwitch(ctx context.Context, id string) error; GetUserMapping(ctx context.Context, userID, systemID string) (string, error) }`
  - `type Verifier struct` with `func (v *Verifier) VerifyMCPToken(ctx context.Context, bearer string) (*Principal, error)` and `func (v *Verifier) VerifyApprovalToken(ctx context.Context, bearer string, expectedModule, expectedSite, expectedChangeID string) (*Principal, error)`
  - `func (v *Verifier) ProtectedResourceMetadataHandler() http.HandlerFunc` (RFC 9728 `/.well-known/oauth-protected-resource`)
  - `func (v *Verifier) Challenge401(w http.ResponseWriter)` (`WWW-Authenticate: Bearer resource_metadata="..."`)
  - `type DownstreamAuthProvider interface { Apply(ctx context.Context, req *http.Request, conn pack.Connector, principal *Principal) error }`

- [ ] **Step 1: Add `github.com/golang-jwt/jwt/v5` and `github.com/redis/go-redis/v9`, write failing tests in `hub/internal/auth/auth_test.go`**

Test cases:
1. `TestProtectedResourceMetadata_RFC9728`: `GET /.well-known/oauth-protected-resource` returns `resource` canonical URI, `authorization_servers`, and `scopes_supported`; missing Bearer token returns `401` with `WWW-Authenticate` pointing to metadata URL.
2. `TestVerifyMCPToken_RejectsApproveScopeAndWrongAud` *(Review Focus #1)*: RS256 JWT with `scope` containing `mod:store.price.discount:approve` or wrong `aud` is rejected with `ErrApproveScopeForbiddenOnMCP` / `ErrInvalidAudience`.
3. `TestVerifyMCPToken_PolicyEpochRevocationAndKillSwitch`: incrementing user `pe` immediately invalidates existing token (`ErrTokenRevoked`); active `disabled` or `readonly` kill-switch blocks corresponding access.
4. `TestDownstreamAuth_NeverPassesThroughInboundToken` *(Review Focus #1)*: across all 3 modes (`oauth_obo`, `hub_signed_header`, `service_account`), assert outbound `http.Request` NEVER contains the inbound MCP Bearer token; verify `hub_signed_header` attaches `X-Hub-Sig` (HMAC-SHA256), `X-Act-As-User` (mapped legacy user ID), and `X-Site-Id`.
5. `TestVerifyApprovalToken_RequiresMatchingChangeIDAndApproveScope`: separate human approval JWT passes only when `token_use == "approval_session"`, `change_id` matches, and `pe` is not revoked.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/auth/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/auth/store.go`, `hub/internal/auth/oauth.go`, and `hub/internal/auth/downstream.go`**

Reject non-RS256 algorithms (`alg: none`, `HS256`), verify JWKS by `kid`, enforce `aud == canonicalResourceURI`, implement `InMemoryAuthStore` and `RedisAuthStore`, and explicitly strip inbound `Authorization` before applying downstream connector credentials.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/auth/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/auth/
git commit -m "feat(hub): add OAuth 2.1 Resource Server (RFC 9728) and 3-mode downstream auth without token passthrough"
```

---

### Task 4: 6-Operator Bounded Async Pipeline Executor & Step Inspector Tracer

**Files:**
- Create: `hub/internal/pipeline/executor.go`
- Test: `hub/internal/pipeline/executor_test.go`

**Interfaces:**
- Consumes: `pack.Pack`, `pack.PipelineSpec`, `celengine.Engine`, `auth.DownstreamAuthProvider`, `auth.Principal`
- Produces:
  - `type StepTrace struct { StepID string; Op string; Input any; Output any; Error string; DurationMs int64; FallbackUsed bool }`
  - `type ExecutionResult struct { Output map[string]any; Steps map[string]any; Traces []StepTrace }`
  - `type Executor struct`
  - `func NewExecutor(cel *celengine.Engine, httpClient *http.Client, downstreamAuth auth.DownstreamAuthProvider) *Executor`
  - `func (e *Executor) Run(ctx context.Context, p *pack.Pack, spec pack.PipelineSpec, input map[string]any, principal *auth.Principal) (*ExecutionResult, error)`

- [ ] **Step 1: Add `golang.org/x/sync`, write failing tests in `hub/internal/pipeline/executor_test.go`**

Test cases (using `httptest.NewServer` mock Java backends):
1. `TestExecutor_SequenceAndParallelMerge`: `sequence` fetches order detail → `parallel` concurrently fetches refund options and WMS stock → `cel-go` `output` merges both into clean object, recording `StepTrace` for every step.
2. `TestExecutor_ForEachConcurrencyCapAndMaxItems` *(Review Focus #3)*: 10 items with `concurrency: 2` verifies max in-flight requests never exceeds 2; runtime list exceeding `max_items` fails fast with `ErrMaxItemsExceeded`.
3. `TestExecutor_PaginateStopsAtMaxPages`: mock backend keeps returning `next_cursor` forever → executor halts strictly at `max_pages` and returns bounded result with `truncated: true` metadata.
4. `TestExecutor_SwitchAndTimeoutFallback`: `switch` routes by CEL predicate; slow non-critical branch triggers `timeout` and applies `on_error: fallback` without failing the whole pipeline; `FallbackUsed == true` appears in `StepTrace`.
5. `TestExecutor_BlocksUndeclaredEndpointAtRuntime` *(Review Focus #2)*: attempting to invoke a connector/endpoint outside `p.Connectors` fails with `ErrEndpointNotAllowed`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/pipeline/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/pipeline/executor.go`**

Execute `sequence`, `parallel` (`errgroup.WithContext`), `for_each` (`errgroup.SetLimit(concurrency)`), `paginate` (loop bounded by `max_pages`), `switch` (`cel-go` branch), and `call` (resolved strictly from `p.Connectors[connID].Endpoints[epID]`, applying `downstreamAuth.Apply`, per-step timeout, read-only retry, and `fallback`). Enforce overall pipeline `context.WithTimeout`.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/pipeline/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/pipeline/
git commit -m "feat(hub): implement 6-operator bounded async HTTP pipeline executor with Step Inspector traces"
```

---

### Task 5: Workspace State Bus (Redis Ephemeral Store, Multi-Tab Focus, WS/SSE Push)

**Files:**
- Create: `hub/internal/workspace/store.go`
- Create: `hub/internal/workspace/bus.go`
- Test: `hub/internal/workspace/bus_test.go`

**Interfaces:**
- Consumes: `pack.Pack`, `celengine.Engine`
- Produces:
  - `type Workspace struct { ID, Namespace, PackID, SurfaceID, ConversationID, OwnerID, SiteID, Status string; IsActive bool; Version int64; BaseSnapshot, DataModel, Selection map[string]any; UndoStack []map[string]any; ExpiresAt time.Time }`
  - `type AtomicAction struct { ActionID string; BaseVersion int64; ActorKind string; Params map[string]any }`
  - `type StateBus struct`
  - `func (b *StateBus) Open(ctx context.Context, req OpenRequest) (*Workspace, error)`
  - `func (b *StateBus) Get(ctx context.Context, workspaceID, ownerID, namespace string) (*Workspace, error)`
  - `func (b *StateBus) ListByConversation(ctx context.Context, conversationID, ownerID string) ([]WorkspaceSummary, error)`
  - `func (b *StateBus) SetActive(ctx context.Context, conversationID, workspaceID, ownerID string) error`
  - `func (b *StateBus) ApplyAction(ctx context.Context, workspaceID, ownerID, namespace string, act AtomicAction) (*Workspace, error)`
  - `func (b *StateBus) Undo(ctx context.Context, workspaceID, ownerID string) (*Workspace, error)`
  - `func (b *StateBus) Subscribe(workspaceID string, lastVersion int64) (<-chan StateEvent, func())`
  - `func (b *StateBus) ServeWS(w http.ResponseWriter, r *http.Request)` and `ServeSSE(w http.ResponseWriter, r *http.Request)`

- [ ] **Step 1: Add `github.com/coder/websocket`, write failing tests in `hub/internal/workspace/bus_test.go`**

Test cases:
1. `TestStateBus_OptimisticLockConflictReturnsLatestState` *(Review Focus #4)*: `ApplyAction` with `base_version=1` succeeds (`version` becomes 2); stale second call with `base_version=1` returns `ErrVersionConflict` embedding the current `v2` snapshot.
2. `TestStateBus_EnforcesOwnerAndNamespaceIsolation` *(Review Focus #2)*: User B requesting User A's workspace returns `ErrForbiddenOwner`; Pack B requesting Pack A's workspace namespace returns `ErrNamespaceViolation`.
3. `TestStateBus_MultiWorkspaceTabsAndUniqueFocus`: opening Workspace B in the same `conversationID` sets B `isActive=true` and flips A to `isActive=false` without deleting A's draft; `ListByConversation` returns both summaries with exact `isActive` flags.
4. `TestStateBus_WebSocketBroadcastAndReconnectCatchUp`: subscriber receives live `state_updated` event on `ApplyAction`; new subscriber connecting with `lastVersion=1` while workspace is at `v3` immediately receives a catch-up snapshot event.
5. `TestStateBus_UndoRestoresPreviousDraftAndIncrementsVersion`: `Undo` restores previous `DataModel` while monotonically incrementing `Version`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/workspace/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/workspace/store.go` and `hub/internal/workspace/bus.go`**

Implement `InMemoryWorkspaceStore` and `RedisWorkspaceStore` (key `fde:ws:<namespace>:<workspaceID>` with DLM TTL), semantic stable-ID atomic action handlers (rejecting raw array-index patches), undo stack capped at 20 entries, and non-blocking WS/SSE event fan-out.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/workspace/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/workspace/
git commit -m "feat(hub): add Workspace State Bus with optimistic locking, namespace isolation, multi-tab focus, and WS/SSE push"
```

---

### Task 6: Two-Phase Approval Engine, `cel-go` Hard Guardrails, Non-Idempotent Lock & PG Audit

**Files:**
- Create: `hub/internal/storage/postgres_schema.sql`
- Create: `hub/internal/approval/store.go`
- Create: `hub/internal/approval/engine.go`
- Test: `hub/internal/approval/engine_test.go`

**Interfaces:**
- Consumes: `pack.Pack`, `celengine.Engine`, `workspace.StateBus`, `pipeline.Executor`, `auth.Verifier`, `auth.AuthStore`
- Produces:
  - `type ChangePlan struct { ChangeID, WorkspaceID, Namespace, CapabilityID, ActorID, ApproverRoute, SiteID, BusinessObjectKey, Status string; Idempotent bool; FrozenSnapshot, Diff map[string]any; ApprovalURL string; ExpiresAt time.Time; Readback map[string]any; DecidedBy string }`
  - `type Engine struct`
  - `func (e *Engine) StageFromWorkspace(ctx context.Context, req StageRequest) (*ChangePlan, error)`
  - `func (e *Engine) Confirm(ctx context.Context, changeID, approvalToken string, approver *auth.Principal) (*ChangePlan, error)`
  - `func (e *Engine) Reject(ctx context.Context, changeID, reason string, approver *auth.Principal) (*ChangePlan, error)`
  - `func (e *Engine) ResolveManualReview(ctx context.Context, changeID, resolution, operatorID, reason string, readback map[string]any) (*ChangePlan, error)`
  - `func (e *Engine) GetFrozenSnapshot(ctx context.Context, changeID string, viewer *auth.Principal) (map[string]any, error)` (read-only visual review payload for approvers)

- [ ] **Step 1: Add `github.com/jackc/pgx/v5`, write failing tests in `hub/internal/approval/engine_test.go`**

Test cases:
1. `TestApproval_CELHardGuardrailBlocksBeforeApprovalLink` *(Review Focus #4)*: staging a draft with `sale_price < cost_price * 0.8` returns `ErrGuardrailBlocked` with the exact violated rule message and creates NO approval plan.
2. `TestApproval_HappyPathDiffApproveExecuteReadbackAndArchive`: `StageFromWorkspace` computes `BaseSnapshot` vs `DataModel` Diff + CEL `ApproverRoute` (`ROUTE_FINANCE_MANAGER`) + frozen snapshot; `Confirm` verifies human `approve` token, re-checks `pe`/kill-switch/baseline, calls Java save API **once**, runs readback, archives workspace, and appends immutable audit record.
3. `TestApproval_NonIdempotentTimeoutEntersManualReviewAndLocksObject` *(Review Focus #5)*: Java save API times out on `idempotent: false` and readback finds no record → plan transitions to `manual_review` (HTTP `202`), locks `business_object_key` so subsequent `StageFromWorkspace` on the same object fails with `ErrBusinessObjectLocked`, and never retries write. `ResolveManualReview` unlocks object and writes audit.
4. `TestApproval_SingleUseTokenAndRevocationCheck`: replaying a consumed `approvalToken` returns `ErrTokenAlreadyUsed`; revoking `pe` between stage and confirm rejects confirm with `ErrTokenRevoked`.
5. `TestApproval_ApproverCanReadFrozenSnapshotReadOnly`: designated approver can fetch `GetFrozenSnapshot` for read-only rendering; unrelated user receives `ErrForbidden`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/approval/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/storage/postgres_schema.sql`, `hub/internal/approval/store.go`, and `hub/internal/approval/engine.go`**

Include PostgreSQL schema (`installed_packs`, `org_grants`, `change_plans`, `business_object_locks`, append-only `audit_records`), `InMemoryApprovalStore`, `PostgresRedisApprovalStore` (with atomic Redis Lua lock release), baseline re-query conflict check, and at-most-once dispatch flag persisted before the outbound HTTP write call.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/approval/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/go.mod hub/go.sum hub/internal/storage/postgres_schema.sql hub/internal/approval/
git commit -m "feat(hub): add two-phase approval engine with cel-go hard guardrails, non-idempotent object locks, and audit log"
```

---

### Task 7: Enhanced Remote MCP Server (Hierarchical Discovery, L0–L3 Negotiation & `MCP Apps ui://`)

**Files:**
- Create: `hub/internal/mcp/server.go`
- Test: `hub/internal/mcp/server_test.go`

**Interfaces:**
- Consumes: `pack.Pack` registry, `auth.Verifier`, `celengine.Engine`, `pipeline.Executor`, `workspace.StateBus`, `approval.Engine`
- Produces:
  - `type Server struct`
  - `func NewServer(deps Deps) *Server`
  - `func (s *Server) Handler() http.Handler` (Streamable HTTP JSON-RPC 2.0 at `/mcp` + `/.well-known/oauth-protected-resource`)

- [ ] **Step 1: Write failing tests in `hub/internal/mcp/server_test.go`**

Test cases:
1. `TestMCP_TwoStageHierarchicalToolDiscovery`: with 2 installed packs (`store`, `mall`), initial `tools/list` returns ONLY top-level domain discovery tool `hub.discover_domain` + active workspace tools (not all flat tools); calling `hub.discover_domain(domain="store")` returns scoped `store.*` tools authorized for the user.
2. `TestMCP_CapabilityNegotiation_L3MCPAppsVsL2WeComVsL0Text`:
   - Host declaring `io.modelcontextprotocol/ui` (L3) receives linked `ui://fde-hub/a2ui/<workspaceId>` resource (`text/html;profile=mcp-app`) wrapping the A2UI Surface + WS State Bus bootstrap.
   - Host declaring `L2_WECOM` receives structured template-card JSON + signed hosted H5 URL.
   - Host declaring `L0_TEXT` receives text summary + one-time browser URL.
3. `TestMCP_DLPAppliesByHostTrustTier`: tool call from `EXTERNAL` host masks `cost_price` and `buyer_phone` via `cel-go` DLP rules; `INTERNAL` host receives full fields.
4. `TestMCP_UnauthorizedRequestReturnsRFC9728Challenge`: request without Bearer token returns `401` with `WWW-Authenticate` header.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/mcp/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `hub/internal/mcp/server.go`**

Handle stateless Streamable HTTP JSON-RPC 2.0 (`tools/list`, `tools/call`, `resources/list`, `resources/read` for `ui://`), authenticate every request via `auth.Verifier.VerifyMCPToken`, dispatch read pipelines / workspace opens / stable-ID atomic ops / stage requests, and enforce DLP on every tool output.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/mcp/... -v` (Cwd: `hub/`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- hub/internal/mcp/
git commit -m "feat(hub): add Streamable HTTP Remote MCP server with hierarchical discovery, L0-L3 degradation, and MCP Apps ui://"
```

---

### Task 8: Proactive Trigger Dispatcher, Control Plane API, Hub Binary & `fde-cli` Sidecar

**Files:**
- Create: `hub/internal/notify/scheduler.go`
- Test: `hub/internal/notify/scheduler_test.go`
- Create: `hub/internal/control/api.go`
- Test: `hub/internal/control/api_test.go`
- Create: `hub/cmd/hub/main.go`
- Create: `hub/cmd/fde-cli/main.go`

**Interfaces:**
- Consumes: `pack`, `celengine`, `auth`, `pipeline`, `workspace`, `approval`, `mcp`
- Produces:
  - `type ChannelDispatcher interface { SendCard(ctx context.Context, msg NotificationCard) error }`
  - `func (s *Scheduler) EvaluateTrigger(ctx context.Context, packID, triggerID string, eventPayload map[string]any) (bool, error)` (runs trigger pipeline → evaluates `cel-go` alert condition → pre-opens workspace draft → dispatches card)
  - Control Plane HTTP routes under `/control/v1/`: `POST /packs/install`, `POST /packs/:id/rollback`, `POST /kill-switches`, `DELETE /kill-switches/:id`, `POST /users/:id/revoke`, `GET /audit`, `POST /changes/:id/resolve-manual`
  - `fde-cli` subcommands: `validate <packDir>`, `eval-cel --expr ... --data ...`, `run-pipeline <packDir> <capabilityId> --input ... --trace` (outputs JSON `StepTrace[]` for FDE Studio Step Inspector)

- [ ] **Step 1: Write failing tests in `hub/internal/notify/scheduler_test.go` and `hub/internal/control/api_test.go`**

Test cases:
1. `TestScheduler_CronAndWebhookTriggerOpensDraftAndSendsCard`: mock inventory check returns `stock: 3 < 10`, `cel-go` alert predicate returns `true`, scheduler opens a draft workspace with suggested replenishment quantities and invokes `ChannelDispatcher.SendCard` with workspace URL.
2. `TestControlAPI_KillSwitchAndRevokeImmediatelyBlockMCPAndApproval`: `POST /control/v1/kill-switches` (`module`, `readonly`) blocks subsequent staging; `POST /control/v1/changes/:id/resolve-manual` unlocks object and records audit.
3. `TestControlAPI_RequiresAdminAuth`: missing admin credential returns `401`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/notify/... ./internal/control/... -v` (Cwd: `hub/`)
Expected: FAIL.

- [ ] **Step 3: Implement `notify/scheduler.go`, `control/api.go`, `cmd/hub/main.go`, and `cmd/fde-cli/main.go`**

Keep `cmd/hub/main.go` configurable via env vars (supporting in-memory dev mode and PG+Redis prod mode) and `cmd/fde-cli/main.go` completely zero-backend (local files only).

- [ ] **Step 4: Run tests and verify both binaries build cleanly (without committing build binaries!)**

Run: `go test ./internal/notify/... ./internal/control/... -v && go build -o /tmp/fde-hub ./cmd/hub && go build -o /tmp/fde-cli ./cmd/fde-cli` (Cwd: `hub/`)
Expected: PASS and clean builds to `/tmp/` (repo working tree untouched by binaries).

- [ ] **Step 5: Commit**

```bash
git add -- hub/internal/notify/ hub/internal/control/ hub/cmd/hub/main.go hub/cmd/fde-cli/main.go
git commit -m "feat(hub): add proactive trigger scheduler, control plane API, hub binary, and zero-backend fde-cli sidecar"
```

---

### Task 9: Two Phase-1 Benchmark Packs & End-to-End Integration Suite

**Files:**
- Create: `hub/examples/packs/store-replenish/pack.yaml`
- Create: `hub/examples/packs/mall-listing/pack.yaml`
- Test: `hub/examples/integration_test.go`

**Interfaces:**
- Consumes: entire `hub/internal/*` stack
- Produces: runnable end-to-end verification proving both Phase-1 benchmark scenarios against mock legacy Java backends (with only `Query` + `Save` + `Readback` endpoints).

- [ ] **Step 1: Author the 2 benchmark packs (`store-replenish/pack.yaml` and `mall-listing/pack.yaml`)**

- **Benchmark A (`store-replenish`)**: Store morning replenishment & near-expiry discount approval (`parallel` fetch of POS sales + WMS stock + cost price → official A2UI Core Catalog form/Diff surface → `cel-go` hard guardrail blocking `sale_price < cost_price * 0.8` → routing `< 0.75` discount to `ROUTE_FINANCE_MANAGER` → non-idempotent write + readback + proactive morning stock trigger).
- **Benchmark B (`mall-listing`)**: Product listing + lightweight mall floor subset (`sequence` + `for_each(max_items: 20, concurrency: 3)` SKU enrichment → A2UI Surface with stable-ID atomic ops `replace_slot_sku` & `update_floor_title` → WS real-time hot push → frozen read-only snapshot for approver → `MCP Apps ui://` and L2 WeCom degradation).

- [ ] **Step 2: Write end-to-end integration tests in `hub/examples/integration_test.go`**

Verify 6 full scenarios across both packs:
1. `TestE2E_BenchmarkA_StoreReplenishAndDiscountApproval`: full MCP discovery → parallel pipeline → workspace draft → CEL guardrail blocks illegal 5-折 discount → valid 7-折 routes to manager approval → human confirm executes Java save once + readback + PG audit.
2. `TestE2E_BenchmarkB_MallListingMultiTabAndLiveWS`: open listing + floor workspaces in same conversation → stable-ID atomic op pushes live WS update → stale `base_version` rejected with `409` → approver reads frozen snapshot → L3 returns `ui://` and L2 returns WeCom card + H5 URL.
3. `TestE2E_NonIdempotentTimeoutManualReviewFlow`: simulated timeout locks object, blocks duplicate stage, resolves via Control API.
4. `TestE2E_ProactiveMorningStockAlert`: low stock triggers Cron evaluation, pre-opens draft workspace, dispatches alert card.
5. `TestE2E_KillSwitchAndRevocation`: 3-second kill-switch and `pe` bump immediately stop writes while reads remain controlled.
6. `TestE2E_FdeCliValidateAndStepTrace`: invoke `fde-cli validate` and `run-pipeline --trace` logic against both benchmark packs, verifying 0 lint errors and complete `StepTrace` output.

- [ ] **Step 3: Run full `hub/` test suite with race detector**

Run: `go test -race ./... -v` (Cwd: `hub/`)
Expected: ALL tests PASS with zero data races.

- [ ] **Step 4: Commit**

```bash
git add -- hub/examples/packs/store-replenish/pack.yaml hub/examples/packs/mall-listing/pack.yaml hub/examples/integration_test.go
git commit -m "test(hub): add store-replenish and mall-listing benchmark packs with end-to-end integration tests"
```

---

## Self-Review Checklist Verified
- **Spec coverage:** Every Enterprise Hub & CLI requirement from spec §1–§9 (OAuth 2.1 RFC 9728/8707 + 3-mode downstream auth + No Token Passthrough + `approve` split, 6-operator bounded Rx pipeline + `cel-go` unified engine, Workspace State Bus with stable-ID atomic ops & multi-tab focus, two-phase approval + CEL hard guardrails + frozen approver snapshot + non-idempotent lock, hierarchical MCP discovery + L0–L3 + `MCP Apps ui://`, proactive triggers, Control Plane API, zero-backend `fde-cli` sidecar) maps directly to Tasks 1–9. React 19 A2UI Core Catalog/Hosted H5/WeCom Bot Adapter and Tauri 2 FDE Studio Desktop are cleanly isolated into Plan 2 and Plan 3.
- **Review Focus:** All 5 failure modes are pinned to explicit tests across Tasks 1, 3, 4, 5, and 6.
- **Type consistency:** All cross-task types (`Pack`, `Principal`, `ExecutionResult`, `Workspace`, `AtomicAction`, `ChangePlan`) are declared in `Interfaces` blocks and reused consistently.
- **Git hygiene:** Build verification outputs strictly to `/tmp/` so no compiled binaries or runtime outputs enter the git repository.
