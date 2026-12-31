# Implementation Plan & Team Boundaries (015)

## Parallel Specialist Ownership (Zero File Overlap)
1. **Backend Engineer (`agent-backend-eng`)**:
   - Owns: `hub/internal/bizruntime/runtime_packs.go`, `hub/internal/bizruntime/handler_runtime.go`, `agent-web/server/**`
   - Tasks:
     - Hub `GET /api/v2/bizruntime/packs` + unit test
     - Agent `postgres_schema.sql` (`bff_sessions`, `biz_sessions`) + `pgxpool` `PostgresStore` + `PostgresSessionStore` + `bizsession.SessionRepo`
     - Agent `httpapi` Hub login proxy + server-side `HubToken` forwarding into `bizsession.CallerIdentity`
     - Agent `GET /api/v2/agent/packs` + `LLMIntentParser` with `RuleIntentParser` fallback & hard text-confirm guard
     - Wire everything in `agent-web/server/cmd/agent-web/main.go`
2. **Agent Web Engineer (`agent-web-eng`)**:
   - Owns: `agent-web/web/**`
   - Tasks:
     - `agentAuthClient.ts` + `AgentLoginPanel.tsx` (HttpOnly cookie auth, zero localStorage)
     - `bizSessionClient.ts` / `bizSessionTypes.ts` / `bizSessionDemo.ts`: `listPacks()`
     - `BizAgentView.tsx`: dynamic pack switcher (replacing hardcoded `kp-mall`), URL `?pack=` support, auth bar
     - `App.tsx` / `AgentViewRouter.tsx`: live-mode 401 login gate + unified entry
     - Unit tests + `npm test && npm run build`
3. **H5 Engineer (`h5-view-eng`)**:
   - Owns: `ui/**`
   - Tasks:
     - Wire `@fde/a2ui-kit` into `ui/vite.config.ts`, `ui/vitest.config.ts`, `ui/tsconfig.json`
     - Build `ui/src/hosted/hostedSessionApi.ts`, `ui/src/hosted/HostedConfirmCard.tsx`, `ui/src/hosted/HostedA2UIPage.tsx` (mobile-first hosted H5 on `@fde/a2ui-kit`)
     - Update `ui/src/main.tsx` and `ui/src/index.ts` (preserving legacy exports for `studio`)
     - Unit tests (`HostedA2UIPage.test.tsx`) + `npm test && npm run build`
4. **Coordinator (Lead / QA)**:
   - Runs PostgreSQL migration verification, full repo tests/builds, `scripts/check-file-size.sh --changed`, and live HTTP end-to-end smoke check across Hub + Agent Server.
