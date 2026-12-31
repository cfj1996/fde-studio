# Tasks (015 — Agent Server, Agent Web & H5 Production Closure)

- [ ] T1 [Backend]: Add `GET /api/v2/bizruntime/packs` in Hub with tenant isolation and tests
- [ ] T2 [Backend]: Add PostgreSQL `Store` (`pgxpool`), `bff_sessions`, `biz_sessions`, and idempotent DDL in `agent-web/server`
- [ ] T3 [Backend]: Add Hub login proxy (`HubToken` server-side only), `GET /api/v2/agent/packs`, and `LLMIntentParser` with hard write-confirm guard
- [ ] T4 [Agent Web]: Add `AgentLoginPanel` (HttpOnly cookie) + `listPacks()` + dynamic pack switcher in `BizAgentView` & `App`
- [ ] T5 [H5]: Wire `@fde/a2ui-kit` into `ui/` and build mobile-first `HostedA2UIPage` (`/h5/`) for IM/link deep-link forms, views, and mandatory confirmation
- [ ] T6 [QA/Lead]: Verify Postgres DDL, all Go/Vitest/Vite/Cargo builds, modularity file-size gate, and live HTTP E2E smoke test
