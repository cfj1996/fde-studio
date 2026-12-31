# Tasks: 全栈统一重构（FlowLang v1 × FDE Pack）

## M1: Hub 引擎统一与彻底移除 `cel-go`
- [X] T001 Wire `github.com/cfj1996/flowlang` (`replace => ../flowlang/go`) in `hub/go.mod` and replace `cel-go` in `hub/pkg/bizpack/` (expression evaluation, custom e-commerce pure builtins, `.api`/`.flow` compilation & digest integration)
- [X] T002 Update `hub/pkg/engine/` and `hub/pkg/studioserver/` to use `flowlang` evaluator and expose `/studio/v2/flowlang/protocol` protocol endpoint
- [X] T003 Replace `celengine` in `hub/internal/notify/` with `flowlang.CompileExpr` + `Runtime.EvalExpr`
- [X] T004 Delete legacy `hub/internal/{celengine,pack,pipeline,workspace,mcp,approval}` and `hub/cmd/fde-cli`, streamline `hub/internal/control/` (keep KnowledgeBase + health/status) and `hub/cmd/hub/app.go`
- [X] T005 Run `go mod tidy` in `hub/`, verify zero `cel-go` imports, and pass `cd hub && go test -race ./...`

## M2: Admin Console 去重影收口
- [X] T006 Remove legacy duplicate pages (`ConnectorsPage`, `PacksPage`, `SubmissionsReviewPage`, `AuditKillSwitchPage`) and obsolete mock/tests in `admin-console/`
- [X] T007 Streamline `HubTabRouter.tsx` & `App.tsx` to the unified 7 tabs (default `biz-packs`, clean labels without `v0.2` badges) and pass `cd admin-console && npm test && npm run build`

## M3: Agent Web 主线统一
- [X] T008 Promote `biz-agent` as the default entry in `agent-web/web/src/components/AgentViewRouter.tsx`, remove `v0.2` transition badges and legacy CEL demo remnants
- [X] T009 Verify `cd agent-web/server && go test ./...` and `cd agent-web/web && npm test && npm run build`

## M4: Studio 桌面研发台彻底去旧换新与 FlowLang 集成
- [X] T010 Remove legacy map workbench frontend files (`studio/src/components/{map,workbench,enrollment,diff,editor,graph,release,ship,simulator,surface,agent}`, `celSync.ts`, legacy tests) while retaining `StudioAuthModal` and `GlobalKnowledgePage`
- [X] T011 Make unified FDE Studio workbench the sole entry in `studio/src/App.tsx` (remove `onBackToLegacy` and `BizPack v0.2` labels, integrate Hub Auth + Company Knowledge Base in top bar) and add FlowLang `.api`/`.flow` editor + `ExecutionPlan` viewer panel
- [X] T012 Clean legacy map Rust modules in `studio/src-tauri/src/` (`lib.rs`, removing `map_db`/`layout_engine`/`recognition`/`enrollment`/`subset_packager`/`diff_engine`/`live_verify`) while preserving `bizpack_studio`, `hub_client`, `guard`, and clean `cargo test`
- [X] T013 Pass all Studio gates (`cd studio && npm test && npm run build`, `cd studio/src-tauri && cargo test`) and cross-repo modularity gate (`bash scripts/check-file-size.sh --changed`)
