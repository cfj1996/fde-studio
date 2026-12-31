# Feature Specification: Agent Server, Agent Web & H5 Hosted View Production Closure

**Feature Branch**: `015-agent-h5-production-closure`  
**Status**: Approved for Implementation  

## 1. Bounded Contexts (DDD)
1. **Hub Runtime Catalog (`hub/internal/bizruntime`)**: Exposes authenticated employee-accessible pack list (`GET /api/v2/bizruntime/packs`) strictly isolated by `tenant_id` and active prod/candidate assignment.
2. **Agent Cloud Service (`agent-web/server`)**:
   - `store`: Production PostgreSQL persistence (`pgxpool`) for `threads`, `messages`, `stream_events`, `user_memories`, `automations`, `automation_runs`, `inbox_items`, `im_channel_configs`, `bff_sessions`, and `biz_sessions`.
   - `httpapi`: Employee BFF authentication (`HttpOnly + SameSite=Lax` cookie, server-side `HubToken` never serialized to JS), proxying Hub `/api/v1/auth/login` when configured.
   - `bizsession`: `GET /api/v2/agent/packs`, `SessionRepo` (Postgres + Memory), and `LLMIntentParser` (structured LLM intent parsing with deterministic `RuleIntentParser` fallback and hard refusal of text-confirm writes).
3. **Agent Web Workbench (`agent-web/web`)**: Dynamic employee pack selector (`GET /api/v2/agent/packs`), HttpOnly cookie employee login gate (zero `localStorage` tokens), unified entry prioritizing BizPack A2UI Assistant (`@fde/a2ui-kit`), and OAuth callback handling.
4. **FDE View H5 (`ui/` `/h5/`)**: Mobile-first hosted A2UI view powered by `@fde/a2ui-kit` for external IM / deep-link handoff (`?session_id=` or `?pack_id=&op_id=`), supporting form editing (including `record_list`), read views (`A2UIViewRenderer`), mandatory human-in-the-loop `ConfirmDiffCard`, and OAuth prompt.

## 2. BDD Acceptance Scenarios (Given / When / Then)
- **B1 (Hub & Agent Pack Listing)**: `Given` an authenticated employee in tenant T1 with assigned packs `When` requesting `GET /api/v2/bizruntime/packs` (or Agent `GET /api/v2/agent/packs`) `Then` only T1's active packs are returned (401 if unauthenticated; zero cross-tenant leakage).
- **B2 (Agent Server PostgreSQL Persistence)**: `Given` `AGENT_DATABASE_URL` pointing to PostgreSQL `When` threads, automations, IM channels, BFF sessions, and BizSessions are written and service restarts `Then` all records reload intact; idempotent migration passes cleanly.
- **B3 (Server-Side HubToken & LLM Intent Safety)**: `Given` an employee logs in via `POST /api/v1/auth/login` `Then` `HubToken` is stored only server-side and NEVER returned in JSON; `Given` `LLMIntentParser` receives text "确认" while a confirm card is pending `Then` it MUST emit `IntentTextConfirmRefused` and NEVER trigger write execution.
- **B4 (Agent Web Dynamic Pack & Auth Gate)**: `Given` Agent Web in live mode receives 401 `When` user submits credentials in `AgentLoginPanel` `Then` cookie session is established without writing tokens to `localStorage`, and `BizAgentView` loads and switches between packs returned by `GET /api/v2/agent/packs`.
- **B5 (H5 Hosted A2UI View on `@fde/a2ui-kit`)**: `Given` a user opens `/h5/?session_id=s1` (or `?pack_id=kp-mall`) `When` editing a form (including `record_list`) and clicking `完成填写` `Then` H5 renders `@fde/a2ui-kit` form/view, displays authoritative `ConfirmDiffCard`, and only executes on explicit confirm button click.

## 3. Non-Negotiable Redlines
- Zero plaintext secrets or tokens in `localStorage`, URL query strings, or JSON responses to browser.
- Every new/edited non-test source file obeys `AGENTS.md` size limits (TS/TSX ≤ 400 lines, Go ≤ 500 lines, functions ≤ 80 lines).
- Existing test suites across `hub`, `agent-web/server`, `agent-web/web`, `ui`, and `studio` MUST remain 100% green.
