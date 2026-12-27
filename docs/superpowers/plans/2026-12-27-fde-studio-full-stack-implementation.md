# FDE Studio Platform Full-Stack Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver the complete full-stack FDE Studio platform — upgrading `hub/internal/pack`, `hub/cmd/fde-cli`, `hub/internal/pipeline`, `hub/internal/mcp`, `hub/internal/storage`, `hub/internal/control`, `hub/cmd/hub`, `ui/`, `admin-console/`, and `studio/` (Tauri 2 + React 19) so FDEs can author, locally override/simulate, validate, and submit standard multi-capability Business Packs while Hub Admin Console manages versions, releases, Rule KB hot-edits, and runtime governance.

**Architecture:** Zero-backend desktop FDE Studio (`studio/`) speaks exclusively to the local Go sidecar (`fde-cli`) for real validation, `cel-go` compilation, local-override simulation, and `.fdepack.tar.gz` packaging, plus read-only Hub catalog sync and draft submission (`POST /control/v1/submissions`). Enterprise Hub (`hub/`) remains the sole always-on service (zero LLM loop, zero container sandbox), backed by PostgreSQL persistence (`pgx/v5`), Fail-Closed federated permission keys, cross-pack read-only execution, governed Rule KB search, entity-driven `suggested_next_nodes[]`, and hosted widget bundles. Unified React 19 `ui/` (`A2UISurfaceRenderer` + real `<iframe sandbox>` `CustomWidgetSlot` + `NextNodesBanner`) is embedded directly into Studio and runtime surfaces.

**Tech Stack:** Go 1.24 (`google/cel-go`, `pgx/v5`, `gopkg.in/yaml.v3`), Rust / Tauri 2, React 19, TypeScript 5.8, Vite 6, Vitest 3.

**Spec:** `docs/superpowers/specs/2026-12-27-fde-studio-platform-detailed-design.md`

## Global Constraints

- Studio ONLY performs Authoring and Submit; version management, formal semver assignment, release/canary/rollback, and multi-env distribution belong strictly to Enterprise Hub Admin Console.
- Enterprise Hub runtime has ZERO LLM loop, ZERO container code sandbox, and ZERO business RBAC role table (business permissions use federated `<connector_id>::<perm_key>` Fail-Closed checks).
- Pipeline hard ceilings: `MaxForEachItems = 50`, `MaxForEachConcurrency = 5`, `MaxPaginatePages = 10`, `MaxPipelineTimeout = 30s`, `MaxReadOnlyRetries = 3`, `MaxAssetSizeBytes = 20 MiB`; strict single-write-endpoint rule per capability; zero `mutation` calls inside `for_each`/`paginate` or with `retry > 0`; zero raw URLs (SSRF prevention).
- Local physical env lock: any `mutation` against `env == "prod"` (or an override URL matching a prod domain blocklist) is physically blocked at UI, Rust `guard.rs`, and Go `fde-cli` (`ErrProdWriteForbiddenInLocalMode`); `prod` read-only requires explicit `--allow-prod-readonly`.
- Local overrides live exclusively in `.fde-local.json` (auto-added to `.gitignore`, physically excluded from Git commits and `.fdepack.tar.gz` submissions).
- `CustomWidgetSlot`: real `<iframe sandbox="allow-scripts">` with CSP `default-src 'none'; script-src 'self'; connect-src 'none'`, real SHA-256 SRI, gzip ≤ 300KB, AST zero `fetch`/`XMLHttpRequest`/`WebSocket`/`eval`/`new Function`, mandatory `ErrorBoundary` fallback to `DiffViewer` + `JsonFallbackView`.
- Rule KB precedence: Admin Console online hot-edits take precedence over older Git pack docs (`base_revision < live_revision` flags conflict defaulting to Keep Live); pack code rollback NEVER reverts independently hot-edited Rule KB docs.
- MCP output Payload Budget ≤ 16KB; `POST /control/v1/submissions` accepts `multipart/form-data` ≤ 20 MiB under `pack_submitter` role (which is 403-forbidden on `/control/v1/packs/install`).

## Review Focus

1. **Stale Git Rule Doc vs. Live Online Admin Hot-Edit & Rollback Isolation** — Submitting a pack with an older `base_revision` must flag a conflict and default to keeping the live hot-edited doc; rolling back a pack version must leave hot-edited Rule KB docs untouched. *(Pinned in Task 4 & Task 7 tests.)*
2. **Local Override Leakage & Prod Domain Bypass** — Packing/submitting a repo containing `.fde-local.json` with dev tokens/localhost URLs must strip it completely; overriding a `dev` connector's `base_url` to a prod host in `.fde-local.json` must still trip the physical prod-write lock. *(Pinned in Task 2 & Task 8 tests.)*
3. **Cross-Pack Permission Escalation & Transitive Dependency Cycles** — Calling Pack B's read-only `ExportedNode` from Pack A must fail closed when the caller lacks Pack B's `required_permissions` even if authorized on Pack A; transitive A→B→C→A cycles must fail both offline `fde-cli validate` (via `pack-deps.lock.yaml`) and Hub install. *(Pinned in Task 1 & Task 3 tests.)*
4. **Offline Bypass of Enterprise AI BYO-Key Ban & Unvalidated AI Apply** — After Hub pushes `allow_personal_byo_key: false`, disconnecting network must keep personal BYO keys blocked via signed cached policy; any `fde-cli validate` error must keep the AI Apply button locked. *(Pinned in Task 8 & Task 12 tests.)*
5. **CustomWidgetSlot Escape, Oversize, Tampered SRI & Render Crash** — A widget bundle with `fetch()`, gzip > 300KB, tampered SHA-256 SRI, or runtime throw must be rejected at build/load or degrade safely to `DiffViewer` without blocking submission. *(Pinned in Task 6 & Task 8 tests.)*

---

### Task 1: Unified Pack Schema, Modular Directory Loader & Offline Cross-Pack Validation

**Files:**
- Modify: `hub/internal/pack/types.go`
- Modify: `hub/internal/pack/loader.go`
- Create: `hub/internal/pack/semver.go`
- Create: `hub/internal/pack/connector_binding.go`
- Test: `hub/internal/pack/loader_test.go`

**Interfaces:**
- Consumes: existing `pack.Pack`, `pack.StepSpec`, `pack.ValidatePack`, `pack.ValidateEnvMatch` in `hub/internal/pack/`.
- Produces:
  - New structs in `hub/internal/pack/types.go`: `PackRef`, `ExportedNode`, `KnowledgeDocSpec`, `HandoffEdge`, `A2UIComponentNode`, `A2UISurfaceAction`, `PackDepsLock`, `LockedExport`, `ValidateOptions`.
  - Fields added: `BusinessPack.PackRefs`, `BusinessPack.Exports`, `BusinessPack.KnowledgeDocs`; `Capability.Entities`, `Capability.HandoffEdges`; `GuardrailRule.SourceDocRef`; `StepSpec.PackRef`, `StepSpec.ExportID`; `A2UISurface.Root`, `A2UISurface.Actions`.
  - Functions: `LoadPackFromDir(dir string) (*Pack, error)` (modular multi-file dir + single-file fallback), `LoadPackDepsLock(dir string) (*PackDepsLock, error)`, `ValidatePackWithOptions(p *Pack, opts ValidateOptions) []ValidationError`, `MatchSemverRange(version, constraint string) (bool, error)`, `BindPackConnectors(p *Pack, hubEnv string, lookup ConnectorLookup) (*Pack, error)`.

- [ ] **Step 1: Write failing tests in `hub/internal/pack/loader_test.go`**

Add tests covering:
- `TestLoadModularPackDirectory`: loads a temp dir with `pack.yaml` (omitting `manifest.version`), `connectors/mall-api.yaml`, `policies/sku-images.yaml`, `capabilities/order.refund.yaml` (with `entities`, `handoff_edges`, `guardrails[].source_doc_ref`), `surfaces/refund.yaml` (with tree `root` + `actions`), `knowledge/rule-refund-2026.md` (YAML frontmatter `doc_id`, `base_revision`, `required_permissions`), `triggers/low-stock.yaml`, and `pack-deps.lock.yaml`. Assert all maps/slices merge cleanly and single-file `pack.yaml` packs still pass unchanged.
- `TestValidateDraftVersionVsInstallSemver`: `ValidatePackWithOptions(p, ValidateOptions{DraftMode: true})` allows empty/`0.0.0-draft` version; `ValidatePackWithOptions(p, ValidateOptions{DraftMode: false})` rejects empty or `0.0.0-draft` with `ErrCodeInvalidManifest`.
- `TestValidateCrossPackCyclesAndReadOnly`: detects transitive A→B→C→A cycle via `PackDepsLock` (`ErrCodeCrossPackCycle`), rejects undeclared `PackRef`/`ExportID` (`ErrCodeUndeclaredExport`), rejects `ExportedNode` containing any `mutation` endpoint (`ErrCodeExportMutationForbidden`), and rejects `KnowledgeDocSpec` with empty `RequiredPermissions.Keys` (`ErrCodeKnowledgeMissingPermissions`).
- `TestMatchSemverRangeAndBindPackConnectors`: verifies `^1.2.0` matches `1.2.0`/`1.9.4` and rejects `2.0.0`/`1.1.9`; verifies `BindPackConnectors` replaces dev `connectors/*.yaml` snapshot with target `ConnectorStore` connector matching `hubEnv`, rejects missing endpoint allowlist, and rejects `connector.Env != hubEnv`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/pack/... -v` (Cwd: `hub`)
Expected: FAIL (missing new types/functions).

- [ ] **Step 3: Implement schema additions, modular loader, semver matcher, and connector binder**

- In `hub/internal/pack/types.go`: add the new structs, fields, `DraftVersionSentinel = "0.0.0-draft"`, and error codes (`ErrCodeCrossPackCycle`, `ErrCodeUndeclaredExport`, `ErrCodeExportMutationForbidden`, `ErrCodeKnowledgeMissingPermissions`, `ErrCodeInvalidHandoffEdge`).
- In `hub/internal/pack/semver.go`: implement strict `ParseSemver(v string)` and `MatchSemverRange(version, constraint string) (bool, error)` supporting exact, `^`, `~`, `>=`, and `SelectLatestMatchingVersion(versions []string, constraint string) (string, error)`.
- In `hub/internal/pack/loader.go`: extend `LoadPackFromDir` to merge optional subdirectories (`connectors/`, `policies/`, `capabilities/`, `surfaces/`, `triggers/`, `knowledge/*.md` frontmatter parser) onto `pack.yaml`; add `LoadPackDepsLock` and `ValidatePackWithOptions` (with `ValidatePack(p)` delegating with `DraftMode: false` for backward compatibility).
- In `hub/internal/pack/connector_binding.go`: define `type ConnectorLookup func(connectorID string) (SystemConnector, bool)` and implement `BindPackConnectors(p *Pack, hubEnv string, lookup ConnectorLookup) (*Pack, error)` so `connector_refs` dynamically bind to target Hub connectors while validating every referenced endpoint exists with matching `Kind`.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/pack/... -v` (Cwd: `hub`)
Expected: PASS (all existing and new tests green).

- [ ] **Step 5: Commit**

```bash
git add hub/internal/pack/types.go hub/internal/pack/loader.go hub/internal/pack/semver.go hub/internal/pack/connector_binding.go hub/internal/pack/loader_test.go
git commit -m "feat(pack): add modular dir loader, cross-pack/knowledge/handoff contracts, and dynamic connector binding"
```

---

### Task 2: `fde-cli` Local Override Engine, Cross-Pack Sibling Runner & `package` Subcommand

**Files:**
- Modify: `hub/cmd/fde-cli/main.go`
- Create: `hub/cmd/fde-cli/overrides.go`
- Create: `hub/cmd/fde-cli/packager.go`
- Test: `hub/cmd/fde-cli/cli_test.go`

**Interfaces:**
- Consumes: `pack.LoadPackFromDir`, `pack.LoadPackDepsLock`, `pack.ValidatePackWithOptions`, `pipeline.Executor`.
- Produces:
  - CLI subcommands:
    - `fde-cli validate <packDir> [--draft] [--format json|text]` → JSON `ValidateReport` (exact fields: `valid`, `pack_id`, `namespace`, `version`, `error_count`, `errors[]`).
    - `fde-cli eval-cel --expr <expr> [--data <json>] [--kind any|bool|string]` → JSON `EvalCELReport` (`ok`, `kind`, `result`, `type`, `error`).
    - `fde-cli run-pipeline <packDir> <capabilityId> [--input <json>] [--override-file <path>] [--perms <json>] [--save] [--allow-prod-readonly] [--trace]` → JSON `RunPipelineReport` (`ok`, `error_code`, `error_message`, `output`, `steps`, `traces[]` with `null_fields`, `request_url`, `sanitized_headers`, `authorization_stripped`, `children[]`, `guardrail_results[]` with `source_doc_ref`, `handoff_candidates[]`, `manual_review_lock`).
    - `fde-cli package <packDir> --out <tar.gz> [--widget-dist-dir <dir>]` → JSON `PackageReport` (`ok`, `archive_path`, `sha256`, `files_count`, `checks[]`, `errors[]`).
  - `.fde-local.json` schema (`LocalOverrides`): `connector_urls`, `connector_headers`, `prod_domain_blocklist`, `pack_mounts`, `step_overrides` (`response_json`, `status_code`, `delay_ms`, `simulate_timeout`), `simulated_permissions`, `simulated_data_scopes`, `simulate_approver_confirm`.

- [ ] **Step 1: Write failing tests in `hub/cmd/fde-cli/cli_test.go`**

Add tests covering:
- `TestRunPipelineWithLocalOverridesAndProdDomainBlock`:
  - Overrides `dev` connector `base_url` to a local `httptest.Server`, injects dev test headers, verifies outbound request strips inbound `Authorization` (`authorization_stripped: true`), highlights `null_fields`, evaluates CEL guardrails with `source_doc_ref`, and computes `handoff_candidates` filtered by `--perms`.
  - Overrides a `dev` connector `base_url` to a domain listed in `prod_domain_blocklist` with `--save` → MUST fail with `ErrProdWriteForbiddenInLocalMode` (**Review Focus #2**).
  - Sets `step_overrides["save_endpoint"].simulate_timeout = true` on a non-idempotent capability → returns `manual_review_lock` with `retry=0` (zero duplicate write calls).
- `TestRunPipelineCrossPackSiblingMount`: mounts `../wms-core` via `pack_mounts`, executes cross-pack read-only `ExportedNode`, verifies nested `traces[].children` and joint permission failure when caller lacks `wms-api::stock:read`.
- `TestPackageSubcommandExcludesLocalOverridesAndSecrets`: creates a modular pack dir containing `.fde-local.json` (with fake `sk-secret-token`), a `widgets/heatmap/dist/bundle.js` + matching SRI, and a valid knowledge doc; runs `fde-cli package`, asserts exit 0, inspects the resulting `.tar.gz` to verify `.fde-local.json` is absent (**Review Focus #2**), and verifies packaging fails if a YAML file contains a raw `Bearer ` secret or a knowledge doc lacks `required_permissions`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./cmd/fde-cli/... -v` (Cwd: `hub`)
Expected: FAIL.

- [ ] **Step 3: Implement `overrides.go`, `packager.go`, and update `main.go`**

- In `hub/cmd/fde-cli/overrides.go`: implement `LocalOverrides` loader, `overrideRoundTripper` (rewrites connector `base_url`, enforces `prod_domain_blocklist` on mutations, injects dev headers while preserving `Authorization` stripping telemetry, applies per-step response/status/delay/timeout overrides), and sibling pack resolver (`pack_mounts` + `pack-deps.lock.yaml` sample fallback).
- In `hub/cmd/fde-cli/packager.go`: implement `runPackage` executing the 5 pre-submission checks (static validate in draft mode, widget bundle SHA-256 SRI + ≤300KB gzip + AST forbidden-API check, secret regex scanner & dirty-file filter excluding `.fde-local.json`/`.git`/`*.secret*`, knowledge permission check, tar.gz writer + SHA-256 checksum).
- In `hub/cmd/fde-cli/main.go`: wire `--draft`, `--override-file`, `--perms`, `package` subcommand, enriched `RunPipelineReport` (guardrail traces with `source_doc_ref`, permission-filtered `handoff_candidates`, `manual_review_lock`, `null_fields`).

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./cmd/fde-cli/... -v` (Cwd: `hub`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add hub/cmd/fde-cli/main.go hub/cmd/fde-cli/overrides.go hub/cmd/fde-cli/packager.go hub/cmd/fde-cli/cli_test.go
git commit -m "feat(fde-cli): add local override engine, cross-pack sibling mount, and pre-submission packager"
```

---

### Task 3: Hub Runtime Cross-Pack Read-Only Executor & Semver Pack Dispatch

**Files:**
- Modify: `hub/internal/pipeline/executor.go`
- Create: `hub/internal/pipeline/cross_pack.go`
- Modify: `hub/internal/control/api.go` (`PackStore` semver resolution + uninstall protection)
- Modify: `hub/internal/mcp/server.go` (`PackRegistry` semver resolution)
- Test: `hub/internal/pipeline/cross_pack_test.go`

**Interfaces:**
- Consumes: `pack.ExportedNode`, `pack.MatchSemverRange`, `pack.SelectLatestMatchingVersion`, `pack.BindPackConnectors`, `auth.PermissionClient`.
- Produces:
  - `pipeline.StepTrace.Children []StepTrace`, `StepTrace.NullFields []string`, `StepTrace.RequestURL string`, `StepTrace.SanitizedHeaders map[string]string`, `StepTrace.AuthorizationStripped bool`.
  - `pipeline.PackVersionResolver` interface (`ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error)`), `pipeline.PermissionAuthorizer` interface (`CheckPermissions(ctx context.Context, p *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) error`), `pipeline.ConnectorResolver` (`ResolveConnector(ctx context.Context, connectorID string) (pack.SystemConnector, bool)`).
  - `ExecutorConfig.PackResolver`, `ExecutorConfig.PermissionAuthorizer`, `ExecutorConfig.ConnectorResolver`, `ExecutorConfig.MaxCrossPackDepth` (default 4).
  - `PackStore.ResolvePackVersion(ctx, packID, semverRange)` and `PackStore.ValidateDependencyGraph(ctx, candidate *pack.Pack) error`.

- [ ] **Step 1: Write failing tests in `hub/internal/pipeline/cross_pack_test.go`**

Add tests covering:
- `TestCrossPackExportExecutionAndJointPermissions`: Pack A (`mall-listing`) invokes Pack B (`wms-core@^1.2.0` resolved to `1.4.0` when `1.4.0` and `2.0.0` are installed) export `wms.avail_stock`; succeeds when principal holds both Pack A and Pack B keys and captures nested `StepTrace.Children`; fails closed with `NON_RETRYABLE_BUSINESS` when principal lacks `wms-api::stock:read` even if authorized on Pack A (**Review Focus #3**).
- `TestCrossPackCycleAndDepthGuard`: runtime recursion depth > `MaxCrossPackDepth` or dynamic cycle A→B→A aborts deterministically with `ErrCrossPackCycle`.
- `TestDynamicConnectorStoreResolution`: pipeline executes using `ConnectorResolver` (live Hub `ConnectorStore` endpoint/URL) instead of stale `pack.Connectors` snapshot, and rejects undeclared endpoint IDs.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/pipeline/... -v` (Cwd: `hub`)
Expected: FAIL.

- [ ] **Step 3: Implement cross-pack execution and semver pack dispatch**

- In `hub/internal/pipeline/cross_pack.go` and `executor.go`: add `StepTrace` enrichment fields, `ExecutorConfig` resolvers, and `executeExportCall` validating `ExportedNode` read-only invariant, enforcing joint `PermissionAuthorizer.CheckPermissions` (Fail-Closed), tracking visited `(packID, exportID)` stack for cycle/depth protection, and attaching nested child traces.
- In `hub/internal/control/api.go` and `hub/internal/mcp/server.go`: implement `ResolvePackVersion` using `pack.SelectLatestMatchingVersion` and `ValidateDependencyGraph` rejecting installs with missing semver targets or cycles across installed packs.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/pipeline/... ./internal/control/... ./internal/mcp/... -v` (Cwd: `hub`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add hub/internal/pipeline/executor.go hub/internal/pipeline/cross_pack.go hub/internal/pipeline/cross_pack_test.go hub/internal/control/api.go hub/internal/mcp/server.go
git commit -m "feat(pipeline): support cross-pack read-only execution with joint permissions and semver dispatch"
```

---

### Task 4: PostgreSQL Persistence, Submissions API, Independent Rule KB & Widget Hosting

**Files:**
- Modify: `hub/internal/storage/postgres_schema.sql`
- Create: `hub/internal/storage/postgres_store.go`
- Create: `hub/internal/control/submissions.go`
- Create: `hub/internal/control/knowledge.go`
- Create: `hub/internal/control/catalog.go`
- Create: `hub/internal/control/widgets.go`
- Modify: `hub/internal/control/api.go`
- Modify: `hub/cmd/hub/app.go`
- Modify: `hub/cmd/hub/main.go`
- Test: `hub/internal/control/submissions_knowledge_test.go`
- Test: `hub/internal/storage/postgres_store_test.go`

**Interfaces:**
- Consumes: `pack.LoadPackFromDir`, `pack.ValidatePackWithOptions`, `pack.BindPackConnectors`, `control.PackStore`, `control.ConnectorStore`, `security.EnvelopeCipher`.
- Produces:
  - Role `control.RolePackSubmitter = "pack_submitter"` (`HUB_SUBMITTER_TOKEN`), `StudioPolicy{AllowPersonalBYOKey bool, Signature string}`.
  - Stores (both InMemory + PostgreSQL `pgxpool.Pool` implementations): `SubmissionStore`, `KnowledgeStore`, `WidgetBundleStore`, `PostgresPackStore`, `PostgresConnectorStore`.
  - HTTP routes wired in `hub/internal/control` & `hub/cmd/hub/app.go`:
    - `GET /control/v1/catalog/connectors` | `/exports` | `/knowledge` (read-only; `pack_submitter`, `auditor`, `operator`, `platform_admin` allowed; returns zero secrets + signed `studio_policy`).
    - `POST /control/v1/submissions` (`multipart/form-data` ≤ 20 MiB; `pack_submitter` / `platform_admin`; `pack_submitter` remains 403 on `POST /control/v1/packs/install`).
    - `GET /control/v1/submissions`, `GET /control/v1/submissions/{id}`, `POST /control/v1/submissions/{id}/approve` (body: `{ formal_version, env, knowledge_resolutions: map[doc_id]"keep_live"|"overwrite" }`), `POST /control/v1/submissions/{id}/reject`.
    - `GET /control/v1/knowledge/docs`, `PUT /control/v1/knowledge/docs/{doc_id}` (online hot-edit incrementing `revision` with audit record), `GET /control/v1/knowledge/docs/{doc_id}/revisions`.
    - `GET /assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js` (serves stored precompiled bundle with `Content-Security-Policy: default-src 'none'; script-src 'self'; connect-src 'none'`, `X-Content-Type-Options: nosniff`, `X-Widget-SRI: sha256-...`).

- [ ] **Step 1: Write failing tests in `hub/internal/control/submissions_knowledge_test.go` and `hub/internal/storage/postgres_store_test.go`**

Add tests covering:
- `TestPackSubmitterRoleIsolation`: `pack_submitter` can call `GET /control/v1/catalog/*` and `POST /control/v1/submissions` (201), gets 403 on `POST /control/v1/packs/install`, `PUT /control/v1/connectors`, and `POST /control/v1/submissions/{id}/approve`.
- `TestSubmissionApprovalRuleKBConflictAndRollbackIsolation`:
  1. Admin approves v1.0.0 with `rule-refund-2026` (`revision=1`, threshold ¥500).
  2. Admin online hot-edits `rule-refund-2026` via `PUT /control/v1/knowledge/docs/rule-refund-2026` to ¥300 (`revision=2`).
  3. FDE submits a new `.fdepack.tar.gz` whose `knowledge/rule-refund-2026.md` has `base_revision=1` (¥500).
  4. `GET /control/v1/submissions/{id}` reports `knowledge_conflicts` for `rule-refund-2026` (`base_revision=1 < live_revision=2`).
  5. Approving v1.1.0 with empty/default `knowledge_resolutions` keeps live `revision=2` (¥300) (**Review Focus #1**); approving with `"overwrite"` creates `revision=3`.
  6. Rolling back pack from v1.1.0 to v1.0.0 leaves `rule-refund-2026` at its latest hot-edited revision (**Review Focus #1**).
- `TestWidgetHostingEndpointAndCSPHeaders`: approving a submission with a precompiled widget stores it and serves `GET /assets/widgets/{pack_id}/{version}/{slot_id}/bundle.js` with exact CSP and SRI headers.
- `TestPostgresSchemaAndStoreWiring`: validates SQL DDL syntax / migration runner and verifies `BuildApp` wires Postgres stores when `HUB_DATABASE_URL` is configured (skipping live DB queries gracefully if `TEST_POSTGRES_DSN` is unset, while unit-testing SQL query builders and store contracts).

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/control/... ./internal/storage/... ./cmd/hub/... -v` (Cwd: `hub`)
Expected: FAIL.

- [ ] **Step 3: Implement schema extensions, Postgres stores, Control Plane APIs, and `hub/cmd/hub` wiring**

- Update `hub/internal/storage/postgres_schema.sql`: extend `platform_admins.role` check to include `'pack_submitter'`; add `pack_submissions`, `rule_documents`, `rule_document_revisions`, `widget_bundles`, and `studio_policies` tables (with `tsvector` GIN index on `rule_documents` for full-text search).
- Implement `hub/internal/storage/postgres_store.go` using `github.com/jackc/pgx/v5/pgxpool` with auto-DDL bootstrap (`ApplySchema`) and repository implementations matching `control` store interfaces.
- Implement `submissions.go`, `knowledge.go`, `catalog.go`, `widgets.go` in `hub/internal/control/` and wire into `control.API` and `hub/cmd/hub/app.go` (`HUB_DATABASE_URL`, `HUB_SUBMITTER_TOKEN`, `HUB_ALLOW_PERSONAL_BYO_KEY`).

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/control/... ./internal/storage/... ./cmd/hub/... -v` (Cwd: `hub`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add hub/internal/storage/ hub/internal/control/ hub/cmd/hub/
git commit -m "feat(hub): wire Postgres stores, submissions review, independent Rule KB hot-edits, and widget hosting"
```

---

### Task 5: Hub MCP Governed Rule KB Search & Entity-Driven `suggested_next_nodes[]`

**Files:**
- Create: `hub/internal/mcp/knowledge.go`
- Create: `hub/internal/mcp/handoff.go`
- Modify: `hub/internal/mcp/server.go`
- Modify: `hub/cmd/hub/app.go`
- Test: `hub/internal/mcp/knowledge_handoff_test.go`

**Interfaces:**
- Consumes: `control.KnowledgeStore`, `mcp.PackRegistry`, `auth.PermissionClient`, `celengine.Engine`.
- Produces:
  - MCP Tool `knowledge.search_rules` (input: `{ query, entity?, capability_id?, limit? }`) and MCP Resource `fde-kb://{doc_id}` (both strictly Fail-Closed filtered by caller's live `<connector_id>::<perm_key>` + optional `data_scopes` and capped at 16KB Payload Budget).
  - `mcp.SuggestedNextNode` (`capability_id`, `pack_id`, `title`, `mapped_params`, `intent_hints`, `reason`, `preference_weight`) and `HandoffEngine.ComputeNextNodes(ctx, p, cap, output, principal) ([]SuggestedNextNode, error)` attached to capability execution responses and workspace stage/commit responses.
  - Guardrail block response enrichment resolving `GuardrailRule.SourceDocRef` into permission-checked excerpt (`rule_citation`).

- [ ] **Step 1: Write failing tests in `hub/internal/mcp/knowledge_handoff_test.go`**

Add tests covering:
- `TestKnowledgeSearchRulesFailClosedAndBudget`: user with `mall-api::pricing:rule` sees《2026大促规则》via `knowledge.search_rules` and `resources/read` (`fde-kb://rule-promo-2026`); user without that key gets 0 matches / 403; permission provider timeout returns Fail-Closed empty/error (never leaks doc); oversized doc truncates cleanly ≤ 16KB.
- `TestSuggestedNextNodesEntityAndPermissionFilter`: executing `mall.upsert_sku` with `output: { sku_id: "SKU-1001", stock: 0, category: "fresh" }` evaluates `handoff_edges` (`when_expr`, `param_mapping`), returns `wms.set_stock` (cross-pack) with `mapped_params.sku_id == "SKU-1001"` for an ops user holding `wms-api::stock:write`, and hides `wms.set_stock` for a store clerk lacking that key.
- `TestGuardrailBlockIncludesAuthorizedRuleCitation`: guardrail failure with `source_doc_ref: "rule-refund-2026#section-2"` attaches citation text only if caller has the doc's `required_permissions`.

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./internal/mcp/... -v` (Cwd: `hub`)
Expected: FAIL.

- [ ] **Step 3: Implement `knowledge.go`, `handoff.go`, and wire into `mcp.Server` & `hub/cmd/hub/app.go`**

- In `hub/internal/mcp/knowledge.go`: implement `handleKnowledgeSearch` and `handleKnowledgeResourceRead` enforcing Fail-Closed permission checks before matching/returning content and applying existing Payload Budget guard.
- In `hub/internal/mcp/handoff.go`: implement `HandoffEngine` combining explicit `cap.HandoffEdges` + same-entity capability index across active packs, evaluating `when_expr` and `param_mapping` via `celengine.Engine`, filtering every candidate through live `PermissionClient` (Fail-Closed), and attaching caller frequency hints.
- Wire both into `mcp.Server` (`tools/list`, `tools/call`, `resources/read`, guardrail error payload) and `hub/cmd/hub/app.go`.

- [ ] **Step 4: Run tests to verify pass**

Run: `go test ./internal/mcp/... ./cmd/hub/... -v` (Cwd: `hub`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add hub/internal/mcp/knowledge.go hub/internal/mcp/handoff.go hub/internal/mcp/server.go hub/internal/mcp/knowledge_handoff_test.go hub/cmd/hub/app.go
git commit -m "feat(mcp): add Fail-Closed Rule KB search/resources and entity-driven suggested_next_nodes"
```

---

### Task 6: Unified `ui/` Official `NextNodesBanner` & Real `<iframe sandbox>` CSP `CustomWidgetSlot`

**Files:**
- Create: `ui/src/catalog/NextNodesBanner.tsx`
- Create: `ui/src/sandbox/bridge.ts`
- Modify: `ui/src/types/a2ui.ts`
- Modify: `ui/src/catalog/index.ts`
- Modify: `ui/src/renderer/A2UISurfaceRenderer.tsx`
- Modify: `ui/src/sandbox/CustomWidgetSlot.tsx`
- Test: `ui/src/__tests__/customWidgetSandbox.test.tsx`
- Test: `ui/src/__tests__/nextNodesBanner.test.tsx`

**Interfaces:**
- Consumes: existing `ui/src/sandbox/sri.ts` (`verifySriIntegrity`, `checkWidgetSizeBudget`, `WIDGET_CSP_POLICY`), `DiffViewer`, `JsonFallbackView`.
- Produces:
  - `SuggestedNextNode` type & `'NextNodesBanner'` added to `A2UICoreComponentType` in `ui/src/types/a2ui.ts`.
  - `NextNodesBanner` component accepting `{ nodes: SuggestedNextNode[]; onSelectNode?: (node: SuggestedNextNode) => void; title?: string }`.
  - `WidgetPostMessageEnvelope` protocol in `ui/src/sandbox/bridge.ts` (`fde:widget:init`, `fde:widget:state`, `fde:widget:action`, `fde:widget:handoff`, `fde:widget:error`).
  - Upgraded `CustomWidgetSlot` supporting `bundleUrl?: string` (resolving logical `widget://<slot_id>/bundle.js` via `resolveWidgetUrl` callback) and rendering an isolated `<iframe sandbox="allow-scripts">` with embedded CSP meta `default-src 'none'; script-src 'self'; connect-src 'none'`, real SHA-256 SRI verification, postMessage bridge, crash/timeout detection degrading to `DiffViewer` + `JsonFallbackView`, and backward-compatible `WidgetComponent` prop for existing unit tests.

- [ ] **Step 1: Write failing tests in `ui/src/__tests__/nextNodesBanner.test.tsx` and `ui/src/__tests__/customWidgetSandbox.test.tsx`**

Add tests covering:
- `NextNodesBanner` renders recommended next nodes with pre-mapped entity params and fires `onSelectNode` on click; renders via `A2UISurfaceRenderer` when `type: 'NextNodesBanner'`.
- `CustomWidgetSlot` renders `<iframe sandbox="allow-scripts">` with exact `default-src 'none'; script-src 'self'; connect-src 'none'` CSP policy when given a verified `bundleSource` / `bundleUrl`; blocks bundles > 300KB gzip or with mismatched SHA-256 SRI and renders `DiffViewer` + `JsonFallbackView` fallback; forwards `fde:widget:action` postMessage into `sdk.dispatchAtomicAction`; degrades to `DiffViewer` on `fde:widget:error` runtime crash message (**Review Focus #5**).

- [ ] **Step 2: Run tests to verify failure**

Run: `npm test` (Cwd: `ui`)
Expected: FAIL.

- [ ] **Step 3: Implement `NextNodesBanner`, `bridge.ts`, and real iframe `CustomWidgetSlot`**

- Add `NextNodesBanner.tsx`, export in `ui/src/catalog/index.ts`, register in `A2UISurfaceRenderer.tsx` and `ui/src/types/a2ui.ts`.
- Create `ui/src/sandbox/bridge.ts` defining typed `postMessage` handshake and message validation (rejecting non-sandbox / malformed payloads).
- Upgrade `ui/src/sandbox/CustomWidgetSlot.tsx` to build an isolated `srcDoc` `<iframe sandbox="allow-scripts">` hosting the SRI-verified bundle under strict CSP, forwarding state updates and `fde:widget:action`/`fde:widget:error` messages, and falling back to `DiffViewer` + `JsonFallbackView` on SRI failure, oversize, crash, or init timeout.

- [ ] **Step 4: Run tests to verify pass**

Run: `npm test && npm run build` (Cwd: `ui`)
Expected: PASS (all existing + new UI tests and TypeScript/Vite build green).

- [ ] **Step 5: Commit**

```bash
git add ui/src/
git commit -m "feat(ui): add NextNodesBanner component and real iframe CSP sandbox for CustomWidgetSlot"
```

---

### Task 7: Admin Console Submissions Review Queue & Online Rule KB Editor

**Files:**
- Modify: `admin-console/src/api/types.ts`
- Modify: `admin-console/src/api/controlClient.ts`
- Modify: `admin-console/src/api/mockStore.ts`
- Create: `admin-console/src/pages/SubmissionsReviewPage.tsx`
- Create: `admin-console/src/pages/KnowledgeBasePage.tsx`
- Modify: `admin-console/src/App.tsx`
- Test: `admin-console/src/__tests__/submissionsAndKnowledge.test.tsx`

**Interfaces:**
- Consumes: Task 4 Control Plane HTTP contracts (`/control/v1/submissions`, `/control/v1/submissions/{id}/approve`, `/control/v1/knowledge/docs`).
- Produces:
  - `ControlPlaneClient` methods: `listSubmissions()`, `getSubmission(id)`, `approveSubmission(id, payload)`, `rejectSubmission(id, reason)`, `listKnowledgeDocs()`, `upsertKnowledgeDoc(docId, payload)`, `listKnowledgeRevisions(docId)`.
  - Two new Admin Console sidebar tabs: `'submissions'` (`SubmissionsReviewPage`) and `'knowledge'` (`KnowledgeBasePage`).

- [ ] **Step 1: Write failing tests in `admin-console/src/__tests__/submissionsAndKnowledge.test.tsx`**

Add tests covering:
- `SubmissionsReviewPage` displays pending FDE submissions with validation checks, simulation summary, and yellow conflict alert when a rule doc's `base_revision < live_revision`; defaults conflict resolution radio to `"keep_live"`; requires formal semver input (e.g., `1.2.0`) before enabling Approve & Publish; calls `approveSubmission` and updates status (**Review Focus #1**).
- `KnowledgeBasePage` lets ops admin edit Markdown content and `required_permissions`, saves a new hot-edit revision, and displays audit revision history.

- [ ] **Step 2: Run tests to verify failure**

Run: `npm test` (Cwd: `admin-console`)
Expected: FAIL.

- [ ] **Step 3: Implement API client methods, mock store parity, and both new pages**

- Extend `types.ts`, `controlClient.ts`, and `mockStore.ts` to support live + demo mode for submissions and Rule KB docs.
- Build `SubmissionsReviewPage.tsx` (submission queue, structured diff & simulation summary, per-doc conflict selector defaulting to Keep Live, formal semver stamp, Approve/Reject actions) and `KnowledgeBasePage.tsx` (doc list, Markdown editor, permission Key tags, revision timeline).
- Wire both tabs into `admin-console/src/App.tsx`.

- [ ] **Step 4: Run tests to verify pass**

Run: `npm test && npm run build` (Cwd: `admin-console`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add admin-console/src/
git commit -m "feat(admin-console): add submissions review with Rule KB conflict resolution and online Rule KB editor"
```

---

### Task 8: Tauri Rust Desktop Shell, Widget Precompiler, Git Ops, Hub Sync & Sidecar IPC Alignment

**Files:**
- Modify: `studio/src-tauri/src/guard.rs`
- Create: `studio/src-tauri/src/widget_build.rs`
- Create: `studio/src-tauri/src/git_ops.rs`
- Create: `studio/src-tauri/src/hub_client.rs`
- Create: `studio/src-tauri/src/mcp_dev_client.rs`
- Modify: `studio/src-tauri/src/lib.rs`
- Modify: `studio/src-tauri/Cargo.toml`
- Modify: `studio/src/types/studio.ts`
- Create: `studio/src/utils/packSerializer.ts`
- Modify: `studio/src/ipc/fdeCliBridge.ts`
- Test: `studio/src-tauri/src/guard.rs` & module unit tests (`cargo test`)
- Test: `studio/src/__tests__/bridgeContract.test.ts`

**Interfaces:**
- Consumes: Task 1–4 `fde-cli` CLI flags/JSON outputs and Hub `/control/v1/catalog/*` + `/control/v1/submissions`.
- Produces:
  - Tauri commands: `fde_cli_validate`, `fde_cli_eval_cel`, `fde_cli_run_pipeline` (passing `--save`, `--allow-prod-readonly`, `--override-file`, `--perms`), `fde_cli_package`, `build_custom_widget` (Vite build + real SHA-256 SRI + ≤ 300KB gzip + AST forbidden-API scan), `watch_widget_dir`, `read_local_overrides` / `write_local_overrides` (auto-maintaining `.gitignore`), `git_status_diff` / `git_commit_push`, `sync_hub_catalog` (writes `pack-deps.lock.yaml` + persists signed offline `studio_policy`), `submit_pack_bundle` (multipart upload using OS-stored `pack_submitter` token), `mcp_dev_query` (read-only dev-time `stdio` & Streamable HTTP MCP client).
  - TypeScript types in `studio/src/types/studio.ts` matching Go `pack.Pack`, `StepSpec`, `A2UISurfaceTemplate`, `LocalOverrides`, and `fde-cli` JSON reports 1:1.

- [ ] **Step 1: Write failing Rust & TS contract tests**

- In `studio/src-tauri/src/guard.rs` & `widget_build.rs`:
  - Test `enforce_local_prod_mutation_guard_with_override` blocks mutations when `connector_env == "prod"` OR when override URL host matches `prod_domain_blocklist` (**Review Focus #2**).
  - Test `scan_widget_bundle_security` rejects bundles containing `fetch(`, `XMLHttpRequest`, `WebSocket`, `eval(`, or `new Function`, rejects gzip > 300KB, and computes exact standard base64 `sha256-...` SRI digest (**Review Focus #5**).
  - Test `verify_cached_studio_policy` keeps `allow_personal_byo_key == false` enforced offline once persisted from Hub (**Review Focus #4**).
- In `studio/src/__tests__/bridgeContract.test.ts`:
  - Verify `packSerializer.ts` round-trips a multi-capability modular `BusinessPack` (nested `StepSpec`, `A2UISurfaceTemplate`, `KnowledgeDocSpec`, `HandoffEdge`, `Exports`) into exact Go-compatible YAML files.
  - Verify `fdeCliBridge.ts` parses exact Go `ValidateReport`, `EvalCELReport`, `RunPipelineReport`, and `PackageReport` shapes without falling back to fake hardcoded simulation steps.

- [ ] **Step 2: Run tests to verify failure**

Run: `cargo test` (Cwd: `studio/src-tauri`) and `npm test` (Cwd: `studio`)
Expected: FAIL.

- [ ] **Step 3: Implement Rust desktop commands and aligned TS bridge/serializer**

- Update `studio/src-tauri/Cargo.toml` with minimal crates (`sha2`, `base64`, `flate2`, `reqwest` with `multipart`/`blocking` or `json`, `notify` if needed for widget watching).
- Implement `guard.rs` updates, `widget_build.rs`, `git_ops.rs`, `hub_client.rs`, `mcp_dev_client.rs`, and register all commands in `studio/src-tauri/src/lib.rs`.
- Rewrite `studio/src/types/studio.ts`, create `studio/src/utils/packSerializer.ts`, and update `studio/src/ipc/fdeCliBridge.ts` to 1:1 Go schema parity.

- [ ] **Step 4: Run tests to verify pass**

Run: `cargo test` (Cwd: `studio/src-tauri`) and `npx vitest run src/__tests__/bridgeContract.test.ts` (Cwd: `studio`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src-tauri/ studio/src/types/studio.ts studio/src/utils/packSerializer.ts studio/src/ipc/fdeCliBridge.ts studio/src/__tests__/bridgeContract.test.ts
git commit -m "feat(studio-ipc): align Tauri commands, widget precompiler, Hub sync, and TS bridge with Go contracts"
```

---

### Task 9: FDE Studio Workbench Shell, Launcher, Asset Tree & L1 Layered Directed Graph

**Files:**
- Create: `studio/src/data/benchmarkTemplates.ts` (includes `order.refund`, `store.replenish`, `mall.upsert_sku`)
- Create: `studio/src/components/shell/ProjectLauncher.tsx`
- Create: `studio/src/components/shell/GlobalHeader.tsx`
- Create: `studio/src/components/shell/AssetTreeSidebar.tsx`
- Create: `studio/src/components/shell/RightDynamicDrawer.tsx`
- Create: `studio/src/components/graph/PackTopologyGraph.tsx`
- Modify: `studio/src/App.tsx`
- Modify: `studio/src/styles.css`
- Test: `studio/src/__tests__/workbenchShell.test.tsx`

**Interfaces:**
- Consumes: `studio/src/types/studio.ts`, `studio/src/ipc/fdeCliBridge.ts`.
- Produces:
  - Top-level shell state (`activeView: 'graph' | 'node_editor' | 'simulator'`, `selectedCapabilityId`, `selectedNodeRef`, `rightDrawer: 'inspector' | 'ai' | 'diagnostics' | 'git' | null`) in `studio/src/App.tsx`.
  - `PackTopologyGraph` rendering the 4-lane L1 Layered Directed Graph (Sources/Connectors/Cross-Pack/RuleKB → Capabilities/Entities/Triggers → Surfaces/CEL Guardrails → Single-Write & Handoff Edges) with click-to-inspect and double-click-to-drill-L2.

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/workbenchShell.test.tsx`**

Add tests covering:
- Opening `ProjectLauncher` creates a new pack from the `order.refund` benchmark template and loads the 3-column workbench.
- Global header shows draft status (no formal version release controls), env physical lock badge, and live static lint count.
- Clicking any node in `PackTopologyGraph` or `AssetTreeSidebar` updates the Right Inspector; double-clicking a capability node switches to `L2` node editor (`activeView === 'node_editor'`).
- Clicking diagnostic items jumps directly to the offending capability/field.

- [ ] **Step 2: Run tests to verify failure**

Run: `npx vitest run src/__tests__/workbenchShell.test.tsx` (Cwd: `studio`)
Expected: FAIL.

- [ ] **Step 3: Implement launcher, workbench shell, asset tree, right drawer, and L1 graph**

- Build `benchmarkTemplates.ts` with realistic multi-capability templates (including `order.refund` with ¥1000 balance guardrail, >¥500 finance approval route, `rule-refund-2026#section-2`, and `wms.release_stock` cross-pack handoff).
- Build `ProjectLauncher.tsx`, `GlobalHeader.tsx`, `AssetTreeSidebar.tsx`, `RightDynamicDrawer.tsx`, `PackTopologyGraph.tsx`, and wire into `App.tsx`.

- [ ] **Step 4: Run tests to verify pass**

Run: `npx vitest run src/__tests__/workbenchShell.test.tsx` (Cwd: `studio`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/data/benchmarkTemplates.ts studio/src/components/shell/ studio/src/components/graph/ studio/src/App.tsx studio/src/styles.css studio/src/__tests__/workbenchShell.test.tsx
git commit -m "feat(studio): implement workbench shell, launcher, asset tree, and L1 layered directed graph"
```

---

### Task 10: L2 Node Editor — Connectors/OpenAPI Importer, 6-Op Nested Block Builder & Visual↔`cel-go` Dual View

**Files:**
- Create: `studio/src/utils/openapiImporter.ts`
- Create: `studio/src/components/editor/CapabilityNodeEditor.tsx`
- Create: `studio/src/components/editor/PermissionsKnowledgeTab.tsx`
- Create: `studio/src/components/editor/NestedPipelineEditor.tsx`
- Create: `studio/src/components/editor/CelDualViewEditor.tsx`
- Modify: `studio/src/utils/celSync.ts`
- Test: `studio/src/__tests__/nodeEditorAndCel.test.tsx`

**Interfaces:**
- Consumes: `fdeCliBridge.evalCel`, `studio/src/types/studio.ts`, `packSerializer.ts`.
- Produces:
  - `importOpenApiSpec(rawText: string): ImportedConnectorEndpoints` (deterministic OpenAPI 3 / Swagger JSON/YAML endpoint + schema extractor).
  - `CapabilityNodeEditor` hosting L2 Step 1 (`PermissionsKnowledgeTab`: federated permission keys, entities, `handoff_edges`, Rule KB Markdown editor with `base_revision` & 1-click Hub sync), L2 Step 2 (`NestedPipelineEditor`: 1:1 `StepSpec` tree blocks + live YAML + physically separated Single-Write Endpoint & Atomic Actions), and reusable `CelDualViewEditor`.

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/nodeEditorAndCel.test.tsx`**

Add tests covering:
- `importOpenApiSpec` parses an OpenAPI 3 JSON/YAML spec into `query` (`GET`) and `mutation` (`POST`/`PUT`) endpoints with zero raw URL override fields.
- `NestedPipelineEditor` enforces `for_each` sliders (`max_items <= 50`, `concurrency <= 5`), disables all `mutation` endpoints inside `for_each`/`paginate`, locks Single-Write section to at most 1 `mutation` endpoint, and updates the live YAML pane on every block change.
- `CelDualViewEditor` bidirectionally syncs simple `&&`/`||` conditions with `cel-go` + `source_doc_ref` picker; switches to Advanced Code Master mode when user enters `items.all(x, x.price >= x.cost * 1.1)` without overwriting hand-written code; runs debounced `fdeCliBridge.evalCel` against boundary test cases.

- [ ] **Step 2: Run tests to verify failure**

Run: `npx vitest run src/__tests__/nodeEditorAndCel.test.tsx` (Cwd: `studio`)
Expected: FAIL.

- [ ] **Step 3: Implement OpenAPI importer, permissions/Rule KB editor, nested 6-op block editor, and CEL dual-view editor**

- Build `openapiImporter.ts`, `PermissionsKnowledgeTab.tsx`, `NestedPipelineEditor.tsx`, `CelDualViewEditor.tsx`, `CapabilityNodeEditor.tsx`, and update `celSync.ts` to protect advanced CEL expressions cleanly.

- [ ] **Step 4: Run tests to verify pass**

Run: `npx vitest run src/__tests__/nodeEditorAndCel.test.tsx` (Cwd: `studio`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/utils/openapiImporter.ts studio/src/utils/celSync.ts studio/src/components/editor/ studio/src/__tests__/nodeEditorAndCel.test.tsx
git commit -m "feat(studio): implement OpenAPI importer, 6-op nested pipeline builder, and Visual-CEL dual editor"
```

---

### Task 11: L2 A2UI Template Builder & `CustomWidgetSlot` External IDE Precompile Workflow

**Files:**
- Modify: `studio/package.json` & `studio/vite.config.ts` & `studio/tsconfig.json` (link `@fde-studio/ui` from `../ui`)
- Create: `studio/src/components/surface/A2UITemplateEditor.tsx`
- Create: `studio/src/components/surface/CustomWidgetPanel.tsx`
- Modify: `studio/src/components/editor/CapabilityNodeEditor.tsx` (wire L2 Step 3)
- Test: `studio/src/__tests__/surfaceAndWidget.test.tsx`

**Interfaces:**
- Consumes: `@fde-studio/ui` (`A2UISurfaceRenderer`, `CustomWidgetSlot`, `NextNodesBanner`, `A2UISurfaceTemplate`), `fdeCliBridge.launchExternalIde`, `fdeCliBridge.buildCustomWidget`.
- Produces:
  - `A2UITemplateEditor` (4 scenario presets, 23 official Core Catalog component tree, live `A2UISurfaceRenderer` preview toggling Edit / Approval Read-Only / Desktop 420px / Mobile 375px, schema-dropdown `bind` & `atomic_actions` inspector, `deep_link_url`).
  - `CustomWidgetPanel` (generate Vite+React19+TS scaffold, launch `code`/`cursor`, watch/hot-reload preview in real iframe `CustomWidgetSlot`, Simulate Crash `ErrorBoundary` button, local Vite precompile updating real SHA-256 SRI and displaying gzip ≤ 300KB + AST scan gates).

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/surfaceAndWidget.test.tsx`**

Add tests covering:
- `A2UITemplateEditor` renders the real `A2UISurfaceRenderer` from `ui/`, allows switching to Approval Read-Only mode (`readOnly: true`) and Mobile 375px viewport, binds components only to declared `atomic_actions`, and renders `NextNodesBanner`.
- `CustomWidgetPanel` scaffolds and invokes `buildCustomWidget`, writes real `sha256-...` SRI into `surface.custom_widget.sri_hash`, blocks on AST/size failure, and toggles Simulate Crash to verify `DiffViewer` ErrorBoundary fallback.

- [ ] **Step 2: Run tests to verify failure**

Run: `npx vitest run src/__tests__/surfaceAndWidget.test.tsx` (Cwd: `studio`)
Expected: FAIL.

- [ ] **Step 3: Wire `@fde-studio/ui` and implement `A2UITemplateEditor` & `CustomWidgetPanel`**

- Configure `@fde-studio/ui` path/alias in `studio/vite.config.ts`, `studio/vitest.config.ts`, and `studio/tsconfig.json` (ensuring single React 19 instance via `resolve.dedupe: ['react', 'react-dom']`).
- Implement `A2UITemplateEditor.tsx` and `CustomWidgetPanel.tsx`, and mount as L2 Step 3 inside `CapabilityNodeEditor.tsx`.

- [ ] **Step 4: Run tests to verify pass**

Run: `npx vitest run src/__tests__/surfaceAndWidget.test.tsx` (Cwd: `studio`)
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/package.json studio/vite.config.ts studio/vitest.config.ts studio/tsconfig.json studio/src/components/surface/ studio/src/components/editor/CapabilityNodeEditor.tsx studio/src/__tests__/surfaceAndWidget.test.tsx
git commit -m "feat(studio): embed real React 19 A2UI renderer and CustomWidgetSlot IDE/precompile workflow"
```

---

### Task 12: Local Override Simulator, Gated AI Copilot, Git/Submit Closing Loop & End-to-End Verification

**Files:**
- Create: `studio/src/components/simulator/LocalOverrideModal.tsx`
- Create: `studio/src/components/simulator/MultiTierSimulator.tsx`
- Create: `studio/src/components/simulator/StepInspectorPanel.tsx`
- Create: `studio/src/components/ship/GitSubmitPanel.tsx`
- Modify: `studio/src/components/AiDraftDrawer.tsx`
- Modify: `studio/src/App.tsx` (remove obsolete legacy `Step1..4` components once replaced)
- Test: `studio/src/__tests__/simulatorAiShip.test.tsx`

**Interfaces:**
- Consumes: `fdeCliBridge` (real `runPipeline`, `validatePack`, `packagePack`, `submitPackBundle`, `gitStatusDiff`, `gitCommitPush`, `mcpDevQuery`), `@fde-studio/ui` (`A2UISurfaceRenderer`, `NextNodesBanner`).
- Produces:
  - Complete end-to-end `order.refund` local simulation workflow (local overrides in `.fde-local.json`, L3/L2/L0/Approval Read-Only preview, X-Ray Step Inspector with nested cross-pack trace, `null` highlights, stripped `Authorization` badge, guardrail + `source_doc_ref`, non-idempotent timeout `manual_review` lock, fixture test-suite save & 1-click regression).
  - Real multi-provider `AiDraftDrawer` (enterprise gateway / Ollama / BYO Key honoring cached offline `allow_personal_byo_key` policy, explicit context checkboxes + read-only dev MCP, cloud secret scrubber, Pending Diff + citations, mandatory `fde-cli validate` Apply lock + 2-round auto-fix, Cherry-Pick Apply, `ai_drafted` badges).
  - `GitSubmitPanel` (structured/raw Git diff, Commit/Push, 5-gate pre-submission check, online `POST /control/v1/submissions` + offline `.fdepack.tar.gz` export; zero version-release/pull controls).

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/simulatorAiShip.test.tsx`**

Add tests covering:
- `MultiTierSimulator` end-to-end `order.refund` scenarios: ¥120 normal commit + `NextNodesBanner` handoff jump; ¥1500 CEL guardrail hard block showing `rule-refund-2026#section-2` with zero write request; ¥600 approval routing + Approval Read-Only toggle; simulated write timeout showing `manual_review` lock (`retry=0`); switching to `prod` connector physically disables write submit button.
- `AiDraftDrawer` enforces cached offline `allow_personal_byo_key: false` policy (**Review Focus #4**), keeps Apply button disabled when `fde-cli validate` returns ≥ 1 error (**Review Focus #4**), unlocks Cherry-Pick Apply once validation passes, and marks applied nodes `ai_drafted`.
- `GitSubmitPanel` blocks submission when any of the 5 health checks fail, succeeds with online submission (returns `pending_review` link) or offline `.fdepack.tar.gz` export, and never exposes version-release or env-pull actions.

- [ ] **Step 2: Run tests to verify failure**

Run: `npx vitest run src/__tests__/simulatorAiShip.test.tsx` (Cwd: `studio`)
Expected: FAIL.

- [ ] **Step 3: Implement simulator, upgraded AI copilot, Git/submit panel, and clean up obsolete prototype files**

- Implement `LocalOverrideModal.tsx`, `MultiTierSimulator.tsx`, `StepInspectorPanel.tsx`, `GitSubmitPanel.tsx`, and upgrade `AiDraftDrawer.tsx`.
- Wire all views into `studio/src/App.tsx` and remove superseded `Step1..4` prototype files + obsolete tests.

- [ ] **Step 4: Run full cross-repository verification suite**

Run all workspace suites:
1. `go test ./...` (Cwd: `hub`) — Expected: PASS
2. `npm test && npm run build` (Cwd: `ui`) — Expected: PASS
3. `npm test && npm run build` (Cwd: `admin-console`) — Expected: PASS
4. `npm test && npm run build` (Cwd: `studio`) — Expected: PASS
5. `cargo test` (Cwd: `studio/src-tauri`) — Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add studio/
git commit -m "feat(studio): complete local override simulator, gated AI copilot, and Git/submission closing loop"
```
