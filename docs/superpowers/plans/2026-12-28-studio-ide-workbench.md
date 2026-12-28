# FDE Studio IDE Workbench Redesign Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Refactor FDE Studio's fullscreen map stage into an IDE-style workbench (non-blocking 5-step bar, lazy-loaded left outline tree, node-merged bottom problems panel, docked right inspector, unified proportional-zoom canvas, ⌘K command palette, split-screen detail editor, and safe "Open in IDE") capable of handling 50,000+ nodes at 60 FPS.

**Architecture:** The Rust Tauri backend (`studio/src-tauri`) extends `map_db` with indexed, paginated queries (`map_list_problems`, `map_batch_mark_reviewed`, `map_list_children`), lowers `map_query_viewport` L2 visibility to `zoom >= 0.30`, fixes missing-check persistence in `recognition/projection.rs`, adds `source_id` to `CallChainNode`, and exposes a path-jailed `open_in_editor` command. The React 19 frontend (`studio/src`) separates smooth CSS/Pixi viewport transforms from 150ms debounced backend queries, replaces floating drawers/capsules with a resizable per-project persisted IDE shell (`WorkbenchMapLayout`), and routes all terminology through `i18n/locales/`.

**Tech Stack:** Rust (Tauri 2, rusqlite, serde), React 19, TypeScript 5.7, PixiJS v8, Vitest + @testing-library/react, Cargo test.

**Spec:** `docs/superpowers/specs/2026-12-28-studio-ide-workbench-design.md`

## Global Constraints

- **File size modularity limits (AGENTS.md §4):** Non-test `.ts`/`.tsx` ≤ 400 lines (React view components target ≤ 300 lines); non-test `.rs` ≤ 500 lines (`mod.rs` ≤ 150 lines); single function/component ≤ 80 lines; verify with `bash scripts/check-file-size.sh <changed-paths>`.
- **No antd in Studio:** Studio uses its existing custom CSS variables and light theme tokens; do not add `antd`.
- **Dependency budget:** Any new npm dependency (e.g., virtual scroll or split pane, if used) must be ≤ 30KB gzip; prefer zero-dependency pure TS/React implementations.
- **Scale & performance gates (SC-002, 50,000 L2 nodes):**
  - `map_list_problems` first page (200 nodes, all 50,000 nodes having `MISSING_PERMISSIONS + UNREVIEWED_CHANGES`) < 20ms.
  - `map_list_children(null)` < 5ms; single module `map_list_children` < 10ms.
  - `map_query_viewport` at `zoom = 0.35` < 15ms.
  - Virtualized `ProblemsPanel` mounts ≤ 50 DOM rows for 5,000+ problems.
- **Copy & i18n:** All new/updated Chinese & English labels live in `studio/src/i18n/locales/zh-CN.ts` and `en-US.ts` matching Spec §5.10 (no hardcoded jargon like 点亮/精编/L0 业务域热力).
- **Non-blocking Step Bar:** Step bar only informs; every step remains clickable at all times.
- **IPC naming:** Frontend camelCase ↔ Rust `#[serde(rename_all = "camelCase")]`; every new IPC method MUST have an in-memory fallback in `studio/src/ipc/bridge/` so Vitest and web-only dev work cleanly.
- **Verification gates:** `cargo test` in `studio/src-tauri`, `npm test` and `npm run build` in `studio`, and `bash scripts/check-file-size.sh` must all pass before completion.

## Review Focus

1. **Stale async IPC race conditions:** Rapid zoom/pan or rapid tab/filter switching in `ProblemsPanel` must discard out-of-order responses via monotonic request sequence IDs so older results never overwrite newer state (tested in Tasks 2 and 7).
2. **Shortcut hijacking during input focus or IME composition:** Single-key shortcuts (`J`/`K`/`F`/`Space`/`Enter`) must be ignored whenever focus is inside `<input>`, `<textarea>`, `<select>`, `[contenteditable]`, or when `e.isComposing` is true (tested in Tasks 7 and 11).
3. **Corrupt or oversized persisted panel sizes:** Corrupted `localStorage` JSON or resizing the window below `1280px` must clamp/fallback cleanly without collapsing the center canvas below a usable minimum width (tested in Task 11).
4. **Symlink / `..` / cross-drive path escape in `open_in_editor`:** Canonicalizing a symlink or `../../` path pointing outside registered local source roots or `<pack>/.fde/remote-repos/<sha>` must return an error and spawn zero processes (tested in Task 12).
5. **Legacy projects with un-evaluated `recognition` nodes:** Existing SQLite DBs containing L2 nodes with `review_status = 'unreviewed' AND missing_count = 0 AND light_state = 'warm'` must lazily backfill real `missing_json` on first `map_list_problems` call without altering `reviewed` or `released` nodes (tested in Task 5).

## File Structure Map

### Rust Backend (`studio/src-tauri/src/`)
- Modify: `map_db/schema.rs` — add idempotent partial index `idx_nodes_problems`.
- Modify: `map_db/viewport.rs` — lower L2 query threshold from `0.55` to `0.30` (`< 0.09` L0, `0.09..0.30` L0+L1, `>= 0.30` L0+L1+L2 via R-Tree).
- Create: `map_db/problems.rs` — `list_problems_page`, `batch_mark_reviewed`, lazy backfill for un-evaluated warm nodes, and Tauri commands `map_list_problems`, `map_batch_mark_reviewed`.
- Create: `map_db/outline.rs` — `list_children` with `GROUP BY` problem count aggregation, and Tauri command `map_list_children`.
- Modify: `map_db/mod.rs` — re-export new modules/commands (keep ≤ 150 lines).
- Modify: `recognition/projection.rs` — call `evaluate_node_lighting` when upserting L2 nodes instead of writing empty `missing: vec![]`.
- Modify: `code_graph/types.rs` & `code_graph/query.rs` — add optional `source_id: Option<String>` to `CallChainNode`.
- Create: `editor_open.rs` — `open_in_editor_core` + `#[tauri::command] open_in_editor` with canonicalized path-jail & preset IDE templates.
- Modify: `lib.rs` — register `map_list_problems`, `map_batch_mark_reviewed`, `map_list_children`, `open_in_editor`.

### Frontend (`studio/src/`)
- Modify: `types/workbench/map.ts`, `types/workbench/aiPlan.ts`, `types/workbench.ts` — add `CardDisplayMode`, `ProblemTab`, `ProblemNodeItem`, `ProblemsPageResult`, `OutlineChildItem`, `OpenInEditorResult`, `CallChainNode.sourceId`, expanded `JumpSection`.
- Modify: `i18n/locales/zh-CN.ts`, `i18n/locales/en-US.ts` — add/update IDE workbench copy per Spec §5.10.
- Modify: `ipc/bridge/normalizers.ts` — expand `CHECK_CODE_META` jump targets to 6 sections (`basic`, `permissions`, `pipeline`, `surface_guardrails`, `knowledge`, `review`).
- Modify: `ipc/studioEngineBridge.ts`, `ipc/bridge/tauriClient.ts`, `ipc/bridge/fallbackMap.ts` — wire `mapListProblems`, `mapBatchMarkReviewed`, `mapListChildren`, `openInEditor`.
- Modify: `state/mapViewportEngine.ts` — add `resolveCardDisplayMode(zoom, baseWidth)` and screen-size thresholds.
- Create: `state/workbenchLayoutStore.ts` — per-project `localStorage` persistence for panel collapsed states & sizes, with safe clamping and corruption fallback.
- Modify: `components/map/stage/useMapStageController.ts` — 150ms debounced `mapQueryViewport` with stale-request guard, problems/outline/step state wiring, split-screen state.
- Modify: `components/map/PixiMapCanvas.tsx` & `components/map/pixi/MapNodeCard.tsx` — unified CSS `transform` world container, `setPointerCapture`, Space+drag, trackpad pan vs pinch zoom, screen-size display modes without `Math.max` clamping, hover highlight only, light selection toolbar.
- Modify: `components/map/MapNodeMicroOverlay.tsx` — convert to selected-node-only light action bar (试跑 / 详细配置 / 在 IDE 中打开) or deprecate hover overlay.
- Create: `components/map/workbench/StepBar.tsx` — non-blocking 5-step bar + dynamic primary CTA + `←` back + `⌘K` + `⚙`.
- Create: `components/map/workbench/ProblemsPanel.tsx` — bottom collapsible panel (3 tabs, unmapped banner, virtualized list, batch review, `J`/`K`/`Enter`/`⌘Enter`).
- Create: `components/map/workbench/OutlineTree.tsx` — left lazy-loaded tree with problem badges, follow-selection, `←`/`→`/typeahead.
- Create: `components/map/workbench/InspectorPanel.tsx` — docked right panel refactored from `NodeInspectorDrawer` with 6 scrollable section anchors and sticky top action bar.
- Create: `components/map/workbench/WorkbenchMapLayout.tsx` — 4-region resizable IDE shell + split-screen center pane (`Canvas` ⇄ `CapabilityNodeEditor`) + global keyboard controller.
- Create: `components/map/workbench/ProjectSettingsModal.tsx` — consolidated `⚙` modal (sources, MCP, local overrides, recognition rules, IDE preference).
- Modify: `components/shell/GlobalSearchModal.tsx` — upgrade into `⌘K` unified Command Palette (FTS5 nodes + all 11 side-menu commands + AI/Simulate/Release).
- Modify: `components/map/FullscreenMapStage.tsx` & `components/map/stage/MapStageOverlays.tsx` & `components/map/NodeCallChainSection.tsx` — wire IDE layout, remove `MapSideMenu` & top-right capsule clutter, add "↗ 在 IDE 中打开" buttons.

---

## Phase S1: Canvas Feel, Screen-Size Rendering & Terminology

### Task 1: Lower Rust `map_query_viewport` L2 Threshold to `0.30` with 50k Benchmark

**Files:**
- Modify: `studio/src-tauri/src/map_db/viewport.rs:80-165`
- Test: `studio/src-tauri/src/map_db/tests.rs`

**Interfaces:**
- Consumes: `MapDb::query_viewport(bounds, zoom, state_filter, domain_id, max_nodes)`
- Produces: `MapDb::query_viewport` returns L0 when `zoom < 0.09`, L0+L1 when `0.09 <= zoom < 0.30`, and L0+L1+L2 (R-Tree clipped) when `zoom >= 0.30`, with `lod_level` set accordingly (`0`, `1`, `2`).

- [ ] **Step 1: Write the failing Rust tests in `studio/src-tauri/src/map_db/tests.rs`**

```rust
#[test]
fn query_viewport_returns_l2_at_zoom_035_and_stays_under_15ms_for_50k_nodes() {
    let db = seed_50k_nodes_db(); // reuse existing 50k helper in tests.rs
    let t0 = std::time::Instant::now();
    let res = db
        .query_viewport(
            ViewportBounds { min_x: 0.0, min_y: 0.0, max_x: 2400.0, max_y: 1600.0 },
            0.35,
            None,
            None,
            Some(1500),
        )
        .expect("viewport query at zoom 0.35");
    let elapsed_ms = t0.elapsed().as_millis();
    assert_eq!(res.lod_level, 2);
    assert!(res.nodes.iter().any(|n| n.level == 2));
    assert!(elapsed_ms < 15, "expected < 15ms, got {elapsed_ms}ms");
}

#[test]
fn query_viewport_uses_l0_below_009_and_l1_between_009_and_030() {
    let db = seed_small_hierarchy_db();
    let r0 = db.query_viewport(ViewportBounds { min_x: -1000.0, min_y: -1000.0, max_x: 5000.0, max_y: 5000.0 }, 0.08, None, None, None).unwrap();
    assert_eq!(r0.lod_level, 0);
    assert!(r0.nodes.iter().all(|n| n.level == 0));

    let r1 = db.query_viewport(ViewportBounds { min_x: -1000.0, min_y: -1000.0, max_x: 5000.0, max_y: 5000.0 }, 0.20, None, None, None).unwrap();
    assert_eq!(r1.lod_level, 1);
    assert!(r1.nodes.iter().all(|n| n.level <= 1));
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio/src-tauri && cargo test query_viewport_returns_l2_at_zoom_035`
Expected: FAIL (`assertion left == right failed: left: 1, right: 2`).

- [ ] **Step 3: Update LOD zoom thresholds in `studio/src-tauri/src/map_db/viewport.rs`**

Change `lod_level` calculation in `MapDb::query_viewport` to:
`if zoom < 0.09 { 0 } else if zoom < 0.30 { 1 } else { 2 }`.
Also ensure `studio/src/ipc/bridge/fallbackMap.ts` uses the exact same `0.09` / `0.30` thresholds so in-memory tests match Rust.

- [ ] **Step 4: Run Rust tests and verify they pass**

Run: `cd studio/src-tauri && cargo test map_db`
Expected: PASS (all existing + 2 new tests, `elapsed_ms < 15`).

- [ ] **Step 5: Commit**

```bash
git add studio/src-tauri/src/map_db/viewport.rs studio/src-tauri/src/map_db/tests.rs studio/src/ipc/bridge/fallbackMap.ts
git commit -m "feat(studio): lower viewport L2 query threshold to 0.30 for compact cards"
```

---

### Task 2: Screen-Size Display Mode Math & Debounced Viewport Querying

**Files:**
- Modify: `studio/src/types/workbench/map.ts`
- Modify: `studio/src/state/mapViewportEngine.ts`
- Modify: `studio/src/components/map/stage/useMapStageController.ts`
- Test: `studio/src/__tests__/mapViewportEngine.test.ts`
- Test: `studio/src/__tests__/fullscreenMapStage.test.tsx`

**Interfaces:**
- Consumes: `ViewportState`, `StudioEngineBridge.mapQueryViewport`
- Produces:
  - `export type CardDisplayMode = 'hidden_in_parent' | 'chip' | 'compact' | 'full';` in `types/workbench/map.ts`
  - `export const LOD_L0_MAX_ZOOM = 0.09; export const LOD_L1_MAX_ZOOM = 0.30;` in `state/mapViewportEngine.ts`
  - `export function resolveCardDisplayMode(zoom: number, baseWidth?: number): CardDisplayMode;` in `state/mapViewportEngine.ts` (thresholds: `< 24px => 'hidden_in_parent'`, `24..80 => 'chip'`, `80..160 => 'compact'`, `>= 160 => 'full'`, default `baseWidth = 264`)
  - `useMapStageController` exposes `scheduleViewportQuery` / debounces `viewport`-driven `mapQueryViewport` by `150ms` and drops stale async responses via `viewportReqSeqRef`.

- [ ] **Step 1: Write failing tests for `resolveCardDisplayMode`, 150ms drag debounce, and stale-response race protection**

Add to `studio/src/__tests__/mapViewportEngine.test.ts`:
```ts
it('resolves card display mode from screen pixel width (Spec §5.6)', () => {
  expect(resolveCardDisplayMode(0.08, 264)).toBe('hidden_in_parent'); // ~21px < 24
  expect(resolveCardDisplayMode(0.20, 264)).toBe('chip');             // ~53px in [24, 80)
  expect(resolveCardDisplayMode(0.40, 264)).toBe('compact');          // ~105px in [80, 160)
  expect(resolveCardDisplayMode(0.85, 264)).toBe('full');             // ~224px >= 160
});
```
Add to `studio/src/__tests__/fullscreenMapStage.test.tsx`:
- Test BDD #12: simulate 60 rapid `pointermove` events during drag over 1s (with fake timers or controlled RAF) -> assert `mapQueryViewport` called ≤ 1 time after pointer release + 150ms debounce.
- Test Review Focus #1 (stale async race): mock first `mapQueryViewport` to resolve AFTER second `mapQueryViewport` -> assert the newer response's nodes win and older response is discarded.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd studio && npx vitest run src/__tests__/mapViewportEngine.test.ts src/__tests__/fullscreenMapStage.test.tsx`
Expected: FAIL (`resolveCardDisplayMode` not exported; `mapQueryViewport` called 60+ times during drag).

- [ ] **Step 3: Implement `resolveCardDisplayMode` and 150ms debounced + sequence-guarded viewport query**

- In `studio/src/state/mapViewportEngine.ts`: update `LOD_L0_MAX_ZOOM = 0.09`, `LOD_L1_MAX_ZOOM = 0.30`; add `resolveCardDisplayMode(zoom: number, baseWidth = 264): CardDisplayMode`.
- In `studio/src/components/map/stage/useMapStageController.ts`:
  - Add `viewportReqSeqRef = useRef(0)` inside `refreshViewport` so if `seq !== viewportReqSeqRef.current` after `await engineBridge.mapQueryViewport(...)`, state setters are skipped.
  - Keep `viewportRef = useRef(viewport)` and run initial mount / `stateFilter` / `packDir` queries immediately, while debouncing `viewport` changes by `150ms` (`setTimeout` cleaned up on next viewport change or unmount).

- [ ] **Step 4: Run tests and verify they pass**

Run: `cd studio && npx vitest run src/__tests__/mapViewportEngine.test.ts src/__tests__/fullscreenMapStage.test.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/types/workbench/map.ts studio/src/state/mapViewportEngine.ts studio/src/components/map/stage/useMapStageController.ts studio/src/__tests__/mapViewportEngine.test.ts studio/src/__tests__/fullscreenMapStage.test.tsx
git commit -m "feat(studio): add screen-size display mode and 150ms debounced viewport query"
```

---

### Task 3: Proportional World-Layer Scaling, Pointer Capture, Trackpad Gestures & Single-Set Node Actions

**Files:**
- Modify: `studio/src/components/map/PixiMapCanvas.tsx`
- Modify: `studio/src/components/map/pixi/MapNodeCard.tsx`
- Modify: `studio/src/components/map/MapNodeMicroOverlay.tsx`
- Modify: `studio/src/components/map/FullscreenMapStage.tsx`
- Test: `studio/src/__tests__/fullscreenMapStage.test.tsx`

**Interfaces:**
- Consumes: `resolveCardDisplayMode` (Task 2), `ViewportState`, `MapNodeView`
- Produces:
  - `PixiMapCanvas`: renders cards inside a single world-space container styled with `transform: translate3d(${viewport.x}px, ${viewport.y}px, 0) scale(${viewport.zoom})` and `transformOrigin: '0 0'`; supports `setPointerCapture` on drag, `Space + drag` panning, trackpad two-finger pan (`!e.ctrlKey && !e.metaKey && Math.abs(e.deltaX) > 0 || e.deltaMode === 0 && ...` vs `ctrlKey/metaKey` pinch zoom), and hover highlighting without spawning any overlay buttons.
  - `MapNodeCard`: renders in world coordinates (`left: node.x, top: node.y, width: node.w, height: node.h` — NO `Math.max` clamping); adapts content by `displayMode: CardDisplayMode`; L0/L1 containers are clickable (`pointerEvents: 'auto'`) at ALL zoom levels.
  - `MapNodeMicroOverlay`: renders ONLY for the currently **selected** node (never on hover), positioned below the selected card in light style (`#ffffff`, `#cbd5e1` border), with actions: `试跑`, `详细配置`, and optional `在 IDE 中打开`.

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/fullscreenMapStage.test.tsx`**

Add tests covering:
- BDD #13: at `zoom = 0.40`, `MapNodeCard` receives `displayMode="compact"` (`data-display-mode="compact"`) and world container has `transform: translate3d(...) scale(0.4)` with NO `Math.max(140, ...)` min-width clamping on card styles.
- BDD #14: hovering an L2 node sets `data-hovered="true"` / highlights connected edges, and `queryByTestId('map-node-micro-overlay')` is `null` (no hover buttons). Clicking selects the node and shows the light toolbar below it.
- Domain (L0) and Module (L1) headers remain clickable (`pointerEvents: 'auto'`) even at `zoom = 1.0`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd studio && npx vitest run src/__tests__/fullscreenMapStage.test.tsx`
Expected: FAIL (hover still mounts micro-overlay; cards still use clamped screen sizes).

- [ ] **Step 3: Implement unified world-transform canvas, screen-size `MapNodeCard`, and selection-only light toolbar**

- In `PixiMapCanvas.tsx`:
  - Wrap DOM cards in `<div data-testid="map-world-layer" style={{ position: 'absolute', left: 0, top: 0, transformOrigin: '0 0', transform: `translate3d(${viewport.x}px, ${viewport.y}px, 0) scale(${viewport.zoom})` }}>`.
  - Use `e.currentTarget.setPointerCapture?.(e.pointerId)` on `pointerdown` and `releasePointerCapture?.(e.pointerId)` on `pointerup`/`pointercancel`.
  - Track `spacePressedRef` via window `keydown`/`keyup` (ignoring input focus) so `Space + drag` pans even when starting over a card.
  - In `handleWheel`: if `e.ctrlKey || e.metaKey`, zoom at pointer; else if horizontal delta (`Math.abs(e.deltaX) > 0`), pan by `(-e.deltaX, -e.deltaY)`; else zoom at pointer (preserves mouse wheel zoom while enabling trackpad two-finger pan + pinch zoom).
  - Keep edges highlighted when either endpoint is hovered or selected.
- In `MapNodeCard.tsx`:
  - Position strictly in world coords (`left: node.x`, `top: node.y`, `width: node.w`, `height: node.h`).
  - Switch L2 rendering on `displayMode`: `'hidden_in_parent'` returns `null`; `'chip'` renders colored status block with `title={node.title}`; `'compact'` renders title + status pill + missing badge; `'full'` renders full card details.
  - Make L0/L1 clickable at all zooms (`pointerEvents: 'auto'` on header and frame border).
- In `MapNodeMicroOverlay.tsx` & `FullscreenMapStage.tsx`:
  - Pass only `[ctrl.selectedNode]` (when non-null) — never hovered nodes.
  - Position below the selected card (`top = screenPos.y + node.h * viewport.zoom + 8`) with light surface styling (`background: 'rgba(255,255,255,0.96)'`, `color: '#0f172a'`, `border: '1px solid #cbd5e1'`).

- [ ] **Step 4: Run studio tests and file-size check**

Run: `cd studio && npx vitest run src/__tests__/fullscreenMapStage.test.tsx && bash ../scripts/check-file-size.sh studio/src/components/map/PixiMapCanvas.tsx studio/src/components/map/pixi/MapNodeCard.tsx studio/src/components/map/MapNodeMicroOverlay.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/components/map/PixiMapCanvas.tsx studio/src/components/map/pixi/MapNodeCard.tsx studio/src/components/map/MapNodeMicroOverlay.tsx studio/src/components/map/FullscreenMapStage.tsx studio/src/__tests__/fullscreenMapStage.test.tsx
git commit -m "feat(studio): proportional world-layer zoom, pointer capture, and selection-only toolbar"
```

---

### Task 4: Unified Terminology in i18n & Expanded Frontend Jump-Target Mapping

**Files:**
- Modify: `studio/src/types/workbench/map.ts`
- Modify: `studio/src/ipc/bridge/normalizers.ts`
- Modify: `studio/src/i18n/locales/zh-CN.ts`
- Modify: `studio/src/i18n/locales/en-US.ts`
- Modify: `studio/src/components/map/pixi/pixiDrawHelpers.ts`
- Test: `studio/src/__tests__/bridgeContract.test.ts`

**Interfaces:**
- Consumes: `LightingCheckCode`
- Produces:
  - `export type JumpSection = 'basic' | 'permissions' | 'pipeline' | 'surface_guardrails' | 'knowledge' | 'review';` in `types/workbench/map.ts`
  - `CHECK_CODE_META` in `normalizers.ts` maps:
    - `MISSING_PERMISSIONS -> 'permissions'` (`缺权限标识`)
    - `WRITE_SAFETY_INCOMPLETE -> 'surface_guardrails'` (`写操作缺审批或回读规则`)
    - `PIPELINE_CONTRACT_ERROR -> 'pipeline'` (`接口调用链契约错误`)
    - `INVALID_ID_OR_DOMAIN -> 'basic'` (`标识或所属域不合法`)
    - `LOCKED_GLOBAL_KB_VIOLATION -> 'knowledge'` (`违反公司知识库锁定规则`)
    - `UNREVIEWED_CHANGES -> 'review'` (`待人工确认`)
  - i18n keys `ide.*` for every term in Spec §5.10 (`已忽略 / 待处理 / 已确认 / 已发布`, `确认可用`, `详细配置`, `资料更新待确认`, `还没放进地图的接口`, `试跑`, `发布`, `本地环境覆盖`, `代码识别规则`, `重新生成地图`, `命名空间`).

- [ ] **Step 1: Write failing unit test in `studio/src/__tests__/bridgeContract.test.ts`**

Assert `normalizeLightingCheckItem` maps all 6 `LightingCheckCode`s to the exact 6 `JumpSection` values and Chinese labels from Spec §5.3 & §5.10.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/__tests__/bridgeContract.test.ts`
Expected: FAIL (`INVALID_ID_OR_DOMAIN` currently maps to `permissions`, `LOCKED_GLOBAL_KB_VIOLATION` maps to `surface_guardrails`).

- [ ] **Step 3: Update `JumpSection`, `normalizers.ts`, `pixiDrawHelpers.ts`, and `i18n/locales/{zh-CN,en-US}.ts`**

Update `STATE_COLORS` labels (`已忽略`, `待处理`, `已确认`, `已发布`), `CHECK_CODE_META`, and add matching `zh-CN` / `en-US` message keys for the IDE workbench.

- [ ] **Step 4: Run full studio tests to ensure no regressions**

Run: `cd studio && npm test`
Expected: PASS (update any existing test assertions that strictly matched old jargon like `已点亮` if needed, while preserving every behavioral check).

- [ ] **Step 5: Commit**

```bash
git add studio/src/types/workbench/map.ts studio/src/ipc/bridge/normalizers.ts studio/src/i18n/locales/zh-CN.ts studio/src/i18n/locales/en-US.ts studio/src/components/map/pixi/pixiDrawHelpers.ts studio/src/__tests__/bridgeContract.test.ts
git commit -m "feat(studio): unify engineer-facing copy and expand check-code jump targets"
```

---

## Phase S2: Problems Panel, Docked Inspector & Recognition Lighting Fix

### Task 5: Rust `map_list_problems`, `map_batch_mark_reviewed`, Partial Index & Recognition Projection Fix

**Files:**
- Modify: `studio/src-tauri/src/map_db/schema.rs`
- Create: `studio/src-tauri/src/map_db/problems.rs`
- Modify: `studio/src-tauri/src/map_db/mod.rs`
- Modify: `studio/src-tauri/src/recognition/projection.rs:230-260`
- Modify: `studio/src-tauri/src/lib.rs`
- Test: `studio/src-tauri/src/map_db/tests.rs`

**Interfaces:**
- Consumes: `MapDb`, `evaluate_node_lighting`, `MissingCheckItem`, `CODE_UNREVIEWED_CHANGES`
- Produces:
  - SQLite partial index: `CREATE INDEX IF NOT EXISTS idx_nodes_problems ON map_nodes(domain_id, node_id) WHERE missing_count > 0;`
  - `#[tauri::command] pub fn map_list_problems(req: MapListProblemsRequest) -> Result<ProblemsPageResponse, String>`
    - Request (`camelCase`): `{ packDir, tab: "config_missing" | "unreviewed_only", code?, domainId?, cursor?, limit? }` (`limit` default 200, max 500).
    - Response (`camelCase`): `{ items: Vec<ProblemNodeItem>, nextCursor: Option<String>, totals: ProblemsTotals }` matching Spec §5.9 verbatim.
    - Lazy backfill (Review Focus #5): before querying, if any L2 node has `review_status = 'unreviewed' AND missing_count = 0 AND light_state = 'warm' AND excluded = 0`, evaluate & persist `missing_json`/`missing_count` once in a single transaction.
  - `#[tauri::command] pub fn map_batch_mark_reviewed(req: MapBatchMarkReviewedRequest) -> Result<BatchMarkReviewedResponse, String>`
    - Marks given `nodeIds` as `review_status = 'reviewed'`, removes `UNREVIEWED_CHANGES` from `missing_json`, promotes to `lit` if `missing` becomes empty, recomputes parent aggregates, returns `{ updatedCount }`.
  - `recognition/projection.rs`: populates real `missing` items via `evaluate_node_lighting` on L2 upsert.

- [ ] **Step 1: Write failing Rust tests in `studio/src-tauri/src/map_db/tests.rs`**

Write 4 tests:
1. `list_problems_splits_config_missing_and_unreviewed_only_with_cursor_pagination`: seed 3 nodes with `MISSING_PERMISSIONS + UNREVIEWED_CHANGES`, 2 with only `UNREVIEWED_CHANGES`, 1 pending proposal, 12 unmapped facts -> verify `totals`, tab separation, node-merged `issues`, breadcrumb `[domainTitle, moduleTitle]`, and cursor pagination with `limit = 2`.
2. `batch_mark_reviewed_promotes_unreviewed_only_nodes_to_lit`: batch-confirm the 2 unreviewed-only nodes -> `updated_count == 2`, `unreviewed_only_nodes == 0`, both nodes become `lit`.
3. `lazy_backfill_evaluates_legacy_unreviewed_empty_missing_nodes_without_touching_reviewed` (Review Focus #5): insert a legacy L2 node with `review_status = 'unreviewed', light_state = 'warm', missing_json = '[]', missing_count = 0` plus a `reviewed` node -> call `list_problems` -> legacy node is backfilled and appears in problems; reviewed node is untouched.
4. `list_problems_50k_worst_case_under_20ms`: seed 50,000 L2 nodes all having `MISSING_PERMISSIONS + UNREVIEWED_CHANGES` -> assert `list_problems(config_missing, limit=200)` completes in `< 20ms` and returns 200 items + `next_cursor.is_some()`.

- [ ] **Step 2: Run Rust tests to verify they fail**

Run: `cd studio/src-tauri && cargo test list_problems`
Expected: FAIL (module/methods do not exist yet).

- [ ] **Step 3: Implement `idx_nodes_problems`, `map_db/problems.rs`, `recognition/projection.rs` fix, and register commands in `lib.rs`**

- Keep `map_db/problems.rs` cleanly structured (≤ 350 lines, functions ≤ 80 lines).
- Keyset pagination on `(domain_id, node_id)` encoded as base64 cursor so page queries use `idx_nodes_problems` without `OFFSET` full-table scans.
- Classify a node as `unreviewed_only` iff `missing_count == 1` and its sole item has `code == "UNREVIEWED_CHANGES"`; otherwise `config_missing` (any node with `missing_count > 0` that has at least one non-`UNREVIEWED_CHANGES` code).
- Register `map_db::map_list_problems` and `map_db::map_batch_mark_reviewed` in `lib.rs`.

- [ ] **Step 4: Run all Rust tests & modularity check**

Run: `cd studio/src-tauri && cargo test && cd ../.. && bash scripts/check-file-size.sh studio/src-tauri/src/map_db/problems.rs studio/src-tauri/src/map_db/schema.rs studio/src-tauri/src/recognition/projection.rs`
Expected: PASS (all tests including 50k `< 20ms` benchmark).

- [ ] **Step 5: Commit**

```bash
git add studio/src-tauri/src/map_db/schema.rs studio/src-tauri/src/map_db/problems.rs studio/src-tauri/src/map_db/mod.rs studio/src-tauri/src/map_db/tests.rs studio/src-tauri/src/recognition/projection.rs studio/src-tauri/src/lib.rs
git commit -m "feat(studio): add map_list_problems, batch review, partial index, and recognition lighting eval"
```

---

### Task 6: Frontend IPC Contracts & In-Memory Fallbacks for IDE Workbench Commands

**Files:**
- Modify: `studio/src/types/workbench/map.ts`
- Modify: `studio/src/types/workbench/aiPlan.ts`
- Modify: `studio/src/ipc/studioEngineBridge.ts`
- Modify: `studio/src/ipc/bridge/tauriClient.ts`
- Modify: `studio/src/ipc/bridge/fallbackMap.ts`
- Test: `studio/src/__tests__/studioEngineBridge.test.ts`

**Interfaces:**
- Consumes: Spec §5.9 exact TypeScript signatures
- Produces:
  - Methods on `StudioEngineBridge`:
    - `mapListProblems(input: MapListProblemsInput): Promise<ProblemsPageResult>`
    - `mapBatchMarkReviewed(input: { packDir: string; nodeIds: string[] }): Promise<{ updatedCount: number }>`
    - `mapListChildren(input: { packDir: string; parentId: string | null; stateFilter?: LightState[] }): Promise<{ items: OutlineChildItem[] }>`
    - `openInEditor(input: { packDir: string; sourceId?: string; filePath: string; line?: number }): Promise<OpenInEditorResult>`
  - `CallChainNode.sourceId?: string` in `types/workbench/aiPlan.ts`.
  - Complete in-memory implementations in `fallbackMap.ts` and Tauri `invoke` wrappers in `tauriClient.ts`.

- [ ] **Step 1: Write failing tests in `studio/src/__tests__/studioEngineBridge.test.ts`**

Test all 4 new bridge methods against `createInMemoryStudioEngineBridge`:
- `mapListProblems` separates `config_missing` vs `unreviewed_only` and paginates with `cursor`.
- `mapBatchMarkReviewed` removes `UNREVIEWED_CHANGES` and promotes clean nodes to `lit`.
- `mapListChildren(null)` returns L0 domains with aggregated `problemCount`, and `mapListChildren(domainId)` returns L1 modules.
- `openInEditor` returns `{ opened: false, fallback: 'copied_to_clipboard' }` in headless fallback mode and rejects `..` traversal paths.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/__tests__/studioEngineBridge.test.ts`
Expected: FAIL (methods not defined on bridge).

- [ ] **Step 3: Implement types, Tauri client bindings, and in-memory fallbacks**

Keep `fallbackMap.ts` under 400 lines (extract problem/outline fallback helpers to `studio/src/ipc/bridge/fallbackWorkbench.ts` if adding them would exceed 350 lines).

- [ ] **Step 4: Run test & file-size check**

Run: `cd studio && npx vitest run src/__tests__/studioEngineBridge.test.ts && bash ../scripts/check-file-size.sh studio/src/ipc/studioEngineBridge.ts studio/src/ipc/bridge/tauriClient.ts studio/src/ipc/bridge/fallbackMap.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/types/workbench/ studio/src/ipc/ studio/src/__tests__/studioEngineBridge.test.ts
git commit -m "feat(studio): wire IPC types, tauri client, and fallbacks for IDE workbench"
```

---

### Task 7: Bottom `ProblemsPanel` with Tabs, Virtual Scroll, Batch Review & Keyboard Navigation

**Files:**
- Create: `studio/src/components/map/workbench/ProblemsPanel.tsx`
- Create: `studio/src/components/map/workbench/useVirtualList.ts`
- Test: `studio/src/components/map/__tests__/ProblemsPanel.test.tsx`

**Interfaces:**
- Consumes: `ProblemsPageResult`, `ProblemNodeItem`, `ChangeProposalView`, `normalizeLightingCheckItem`, `useI18n`
- Produces:
  - `ProblemsPanelProps`: `{ open, activeTab, onTabChange, problemPage, proposals, loading, selectedNodeId, focusedIndex, domainFilter, codeFilter, domains, onDomainFilterChange, onCodeFilterChange, onLoadMore, onSelectProblemNode, onFixProblemNode, onBatchConfirm, onSelectProposal, onOpenUnmapped, onClose }`
  - Pure hook `useVirtualList({ itemCount, rowHeight, containerHeight, overscan })` keeping rendered DOM rows ≤ 50 regardless of list length.

- [ ] **Step 1: Write failing tests in `studio/src/components/map/__tests__/ProblemsPanel.test.tsx`**

Test BDD #1, #2, #3, #4, #5, #6 + Review Focus #1 & #2:
- Renders 3 tabs (`缺配置 (3)`, `待人工确认 (2)`, `资料更新 (1)`) + unmapped banner (`还有 12 个接口未归类`), defaulting to `缺配置` with 3 node-merged rows showing all issue badges per node.
- Pressing `J` / `K` moves focus between rows; `Enter` calls `onFixProblemNode` with the node's primary `JumpSection`; `⌘Enter` / `Ctrl+Enter` advances focus to next row.
- Pressing `J` while an `<input>` inside the panel is focused (or `isComposing = true`) does NOT move row focus (Review Focus #2).
- On `待人工确认` tab, selecting rows and clicking `批量确认` invokes `onBatchConfirm(nodeIds)`.
- Passing 5,000 items mounts ≤ 50 `[data-testid^="problem-row-"]` elements in DOM (BDD #5).

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/components/map/__tests__/ProblemsPanel.test.tsx`
Expected: FAIL (cannot resolve `ProblemsPanel`).

- [ ] **Step 3: Implement `useVirtualList.ts` and `ProblemsPanel.tsx`**

Keep `ProblemsPanel.tsx` ≤ 300 lines (split row rendering or toolbar into a sibling file if needed) and use `useI18n()` for all labels.

- [ ] **Step 4: Run test & file-size check**

Run: `cd studio && npx vitest run src/components/map/__tests__/ProblemsPanel.test.tsx && bash ../scripts/check-file-size.sh studio/src/components/map/workbench/ProblemsPanel.tsx studio/src/components/map/workbench/useVirtualList.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/components/map/workbench/ProblemsPanel.tsx studio/src/components/map/workbench/useVirtualList.ts studio/src/components/map/__tests__/ProblemsPanel.test.tsx
git commit -m "feat(studio): add virtualized node-merged ProblemsPanel with batch review"
```

---

### Task 8: Docked Right `InspectorPanel` with Scrollable Section Anchors

**Files:**
- Create: `studio/src/components/map/workbench/InspectorPanel.tsx`
- Modify: `studio/src/components/map/NodeInspectorDrawer.tsx` (thin re-export or keep backward-compatible wrapper ≤ 40 lines if referenced by legacy tests)
- Test: `studio/src/__tests__/nodeInspectorAndSimulator.test.tsx`

**Interfaces:**
- Consumes: `FeatureOperationsSection`, `PermissionKeyField`, `KnowledgeSection`, `NodeCallChainSection`, `JumpSection`
- Produces:
  - `InspectorPanelProps`: extends `NodeInspectorDrawerProps` with `focusSection?: JumpSection | null`, `focusRequestId?: number`, `onOpenInEditor?: (req: { sourceId?: string; filePath: string; line?: number }) => void`.
  - Renders docked right pane (no fixed overlay backdrop) with sticky header actions (`确认可用`, `试跑`, `详细配置`) and 6 `data-inspector-section` anchors (`basic`, `permissions`, `knowledge`, `review`, plus operations & call chain). When `focusSection === 'permissions'` changes, focuses the permission key `<input>` and scrolls section into view; for `'basic'`/`'knowledge'`/`'review'`, scrolls & highlights that section.

- [ ] **Step 1: Write failing test in `studio/src/__tests__/nodeInspectorAndSimulator.test.tsx`**

Add a test verifying:
- `InspectorPanel` renders sticky top action buttons (`确认可用`, `试跑`, `详细配置`).
- Passing `focusSection="permissions"` focuses the permission key input; passing `focusSection="basic"` or `"knowledge"` highlights the matching `[data-inspector-section="..."]` anchor.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/__tests__/nodeInspectorAndSimulator.test.tsx`
Expected: FAIL (`InspectorPanel` not found).

- [ ] **Step 3: Implement `InspectorPanel.tsx` (≤ 300 lines)**

Extract pure header/section helpers if approaching 300 lines; reuse `PermissionKeyField`, `FeatureOperationsSection`, `KnowledgeSection`, `NodeCallChainSection`.

- [ ] **Step 4: Run tests & file-size check**

Run: `cd studio && npx vitest run src/__tests__/nodeInspectorAndSimulator.test.tsx && bash ../scripts/check-file-size.sh studio/src/components/map/workbench/InspectorPanel.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/components/map/workbench/InspectorPanel.tsx studio/src/components/map/NodeInspectorDrawer.tsx studio/src/__tests__/nodeInspectorAndSimulator.test.tsx
git commit -m "feat(studio): convert inspector drawer into docked InspectorPanel with section focus"
```

---

## Phase S3: Outline Tree, Step Bar, Command Palette & Entry Convergence

### Task 9: Rust `map_list_children` with `GROUP BY` Problem Aggregation & 50k Benchmark

**Files:**
- Create: `studio/src-tauri/src/map_db/outline.rs`
- Modify: `studio/src-tauri/src/map_db/mod.rs`
- Modify: `studio/src-tauri/src/lib.rs`
- Test: `studio/src-tauri/src/map_db/tests.rs`

**Interfaces:**
- Consumes: `MapDb`, `idx_nodes_parent_level`, `idx_nodes_problems`
- Produces:
  - `#[tauri::command] pub fn map_list_children(req: MapListChildrenRequest) -> Result<MapListChildrenResponse, String>`
    - Request (`camelCase`): `{ packDir, parentId: Option<String>, stateFilter?: Vec<String> }`
    - Response (`camelCase`): `{ items: Vec<OutlineChildItem> }` where `OutlineChildItem = { nodeId, level, title, lightState, problemCount, childCount }`.
    - For `parentId = None`: returns L0 domains with `problemCount` aggregated via `SELECT domain_id, COUNT(*) FROM map_nodes WHERE level = 2 AND excluded = 0 AND missing_count > 0 GROUP BY domain_id`.
    - For L0 `parentId`: returns L1 modules with `problemCount` aggregated via `SELECT parent_id, COUNT(*) FROM map_nodes WHERE level = 2 AND domain_id = ?1 AND excluded = 0 AND missing_count > 0 GROUP BY parent_id`.
    - For L1 `parentId`: returns L2 children ordered by `title ASC`, where `problemCount = missing_count`.

- [ ] **Step 1: Write failing Rust tests in `studio/src-tauri/src/map_db/tests.rs`**

1. `list_children_loads_l0_l1_l2_lazily_with_accurate_problem_counts`
2. `list_children_50k_root_under_5ms_and_module_under_10ms`: seed 50,000 L2 nodes across 20 domains -> assert `list_children(None)` < 5ms and `list_children(Some(module_id))` < 10ms.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio/src-tauri && cargo test list_children`
Expected: FAIL.

- [ ] **Step 3: Implement `map_db/outline.rs` and register `map_db::map_list_children` in `lib.rs`**

- [ ] **Step 4: Run Rust tests & file-size check**

Run: `cd studio/src-tauri && cargo test map_db && cd ../.. && bash scripts/check-file-size.sh studio/src-tauri/src/map_db/outline.rs`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src-tauri/src/map_db/outline.rs studio/src-tauri/src/map_db/mod.rs studio/src-tauri/src/map_db/tests.rs studio/src-tauri/src/lib.rs
git commit -m "feat(studio): add lazy map_list_children with GROUP BY problem aggregation"
```

---

### Task 10: Left `OutlineTree`, Top `StepBar` & `ProjectSettingsModal`

**Files:**
- Create: `studio/src/components/map/workbench/OutlineTree.tsx`
- Create: `studio/src/components/map/workbench/StepBar.tsx`
- Create: `studio/src/components/map/workbench/ProjectSettingsModal.tsx`
- Test: `studio/src/components/map/__tests__/OutlineAndStepBar.test.tsx`

**Interfaces:**
- Consumes: `StudioEngineBridge.mapListChildren`, `OutlineChildItem`, `MapStatsSummary`, `ProblemsPageResult['totals']`
- Produces:
  - `OutlineTree`: lazy-loads root (`parentId = null`) once on mount; expands children on click or `→`, collapses on `←`; single-click selects & centers canvas; double-click L2 opens detail editor; supports follow-canvas-selection (`selectedNodeAncestors?: string[]`) and quick typeahead jump.
  - `StepBar`: computes 5-step state (`① 接入资料`, `② 生成地图`, `③ 逐项确认`, `④ 试跑`, `⑤ 发布`) per Spec §5.2 (non-blocking: every step clickable), displays single dynamic primary CTA button on the right, plus `←` (back), `⌘K`, and `⚙` (settings).
  - `ProjectSettingsModal`: tabbed modal consolidating 资料源管理 / MCP 配置 / 本地环境覆盖 / 代码识别规则 / 编辑器偏好 (`vscode` | `cursor` | `jetbrains` | `system`, stored in `localStorage`).

- [ ] **Step 1: Write failing tests in `studio/src/components/map/__tests__/OutlineAndStepBar.test.tsx`**

Cover BDD #7, #8, #10, #11:
- `OutlineTree` makes exactly 1 `mapListChildren({ parentId: null })` call on mount; expanding a domain fetches its children lazily; passing `selectedNodeId` + ancestor chain auto-expands and highlights the node.
- `StepBar` shows ①✓ ②✓ ③● and primary CTA `"下一个问题"` when sources > 0, totalCount > 0, and `configMissingNodes = 3`.
- Clicking step `⑤ 发布` while on step ③ still invokes `onOpenRelease()` (non-blocking).
- Step ⑤ shows ✓ only when `releasedCount > 0 && unpromotedLitCount === 0 && pendingProposals === 0`.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/components/map/__tests__/OutlineAndStepBar.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement `OutlineTree.tsx`, `StepBar.tsx`, and `ProjectSettingsModal.tsx`**

Each file ≤ 280 lines; all labels via `useI18n()`.

- [ ] **Step 4: Run test & file-size check**

Run: `cd studio && npx vitest run src/components/map/__tests__/OutlineAndStepBar.test.tsx && bash ../scripts/check-file-size.sh studio/src/components/map/workbench/OutlineTree.tsx studio/src/components/map/workbench/StepBar.tsx studio/src/components/map/workbench/ProjectSettingsModal.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/components/map/workbench/OutlineTree.tsx studio/src/components/map/workbench/StepBar.tsx studio/src/components/map/workbench/ProjectSettingsModal.tsx studio/src/components/map/__tests__/OutlineAndStepBar.test.tsx
git commit -m "feat(studio): add lazy OutlineTree, non-blocking StepBar, and ProjectSettingsModal"
```

---

### Task 11: Unified `⌘K` Command Palette, `WorkbenchMapLayout` Shell & Entry Convergence

**Files:**
- Create: `studio/src/state/workbenchLayoutStore.ts`
- Create: `studio/src/components/map/workbench/WorkbenchMapLayout.tsx`
- Modify: `studio/src/components/shell/GlobalSearchModal.tsx`
- Modify: `studio/src/components/map/FullscreenMapStage.tsx`
- Modify: `studio/src/components/map/stage/MapStageOverlays.tsx`
- Modify: `studio/src/components/map/stage/useMapStageController.ts`
- Delete: `studio/src/components/map/MapSideMenu.tsx` (replaced by `⌘K` + `←` + `⚙`)
- Modify: `studio/src/components/map/stage/MapCornerControls.tsx` (keep ONLY bottom-right zoom controls `− 85% ＋ 适配` + minimap toggle)
- Modify tests: `studio/src/__tests__/fullscreenMapStage.test.tsx`, `studio/src/__tests__/sourcesAndDiff.test.tsx`, `studio/src/__tests__/simulatorAiShip.test.tsx`
- Test: `studio/src/components/map/__tests__/WorkbenchLayoutAndPalette.test.tsx`

**Interfaces:**
- Consumes: `StepBar`, `OutlineTree`, `ProblemsPanel`, `InspectorPanel`, `ProjectSettingsModal`, `PixiMapCanvas`
- Produces:
  - `loadWorkbenchLayout(projectId, windowWidth)` & `saveWorkbenchLayout(projectId, state)` in `workbenchLayoutStore.ts` (safe JSON parse, auto-collapses outline if `windowWidth < 1280`, clamps panel widths so center pane always has ≥ 360px).
  - `GlobalSearchModal` accepts `commands: CommandPaletteAction[]` (containing all 11 original `MapSideMenu` actions including `切换至公司知识库` + `AI 助手`, `试跑`, `发布`) and filters commands alongside FTS5 search hits with `↑`/`↓`/`Enter`.
  - `WorkbenchMapLayout` binds `⌘K`/`Ctrl+K`, `⌘B`, `⌘J`, `⌘⌥B`, `F`, `Esc` (layered dismissal: palette → split editor → selection), and `⌘Enter` (simulate selected node when not in problems panel), guarding against input focus & `e.isComposing`.
  - Resident clickable top-level controls outside tree/problems/canvas ≤ 8; `map-menu-trigger` removed.

- [ ] **Step 1: Write failing tests in `studio/src/components/map/__tests__/WorkbenchLayoutAndPalette.test.tsx`**

Cover BDD #9, #19, #20 + Review Focus #2 & #3:
- `⌘B` toggles outline collapsed state and persists per `projectId` across remount.
- Corrupt JSON in `localStorage` or `windowWidth = 1024` falls back safely without collapsing center pane below 360px (Review Focus #3).
- `⌘K` + typing `"公司知识库"` or `"版本"` lists `"切换至公司知识库"` / `"版本历史"` and pressing `Enter` executes the command.
- Pressing `F` while typing in an `<input>` does NOT trigger `onFitViewport` (Review Focus #2).
- Rendered stage has NO `map-menu-trigger` (`☰`) and ≤ 8 resident chrome buttons.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd studio && npx vitest run src/components/map/__tests__/WorkbenchLayoutAndPalette.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement `workbenchLayoutStore.ts`, `WorkbenchMapLayout.tsx`, upgrade `GlobalSearchModal.tsx`, wire `FullscreenMapStage.tsx` & `MapStageOverlays.tsx`, delete `MapSideMenu.tsx`, and update existing tests to new entry points**

Ensure every updated test in `fullscreenMapStage.test.tsx`, `sourcesAndDiff.test.tsx`, and `simulatorAiShip.test.tsx` preserves its behavioral assertions using `StepBar`, `⌘K`, `ProblemsPanel`, or `⚙` instead of the removed `☰` / top-right buttons.

- [ ] **Step 4: Run all studio tests & file-size check**

Run: `cd studio && npm test && bash ../scripts/check-file-size.sh --changed`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src/
git commit -m "feat(studio): assemble IDE workbench shell, unified Command Palette, and layout persistence"
```

---

## Phase S4: Split-Screen Detail Editor & Safe "Open in IDE"

### Task 12: Rust `CallChainNode.source_id` & Path-Jailed `open_in_editor` Command

**Files:**
- Modify: `studio/src-tauri/src/code_graph/types.rs`
- Modify: `studio/src-tauri/src/code_graph/query.rs`
- Create: `studio/src-tauri/src/editor_open.rs`
- Modify: `studio/src-tauri/src/lib.rs`
- Test: `studio/src-tauri/src/editor_open.rs` (or `tests/editor_open_tests.rs` if > 100 lines)

**Interfaces:**
- Consumes: `MapDb` (`sources` table locators), `<pack>/.fde/remote-repos/`, `code_symbols.source_id`
- Produces:
  - `CallChainNode.source_id: Option<String>` populated in `code_graph/query.rs`.
  - `#[tauri::command] pub fn open_in_editor(req: OpenInEditorRequest) -> Result<OpenInEditorResponse, String>`
    - Request (`camelCase`): `{ packDir, sourceId?, filePath, line?, editor?: "vscode" | "cursor" | "jetbrains" | "system" }`
    - Security: resolves candidate root from `sourceId` (or unique match across registered sources); canonicalizes both root and target; rejects if `!canonical_target.starts_with(&canonical_root)` or root is neither a registered local source dir nor inside `<pack>/.fde/remote-repos/`.
    - Spawns editor using fixed preset command + argument slice (`Command::new(bin).args(args)` — NEVER `sh -c` or `cmd /C`). If `NotFound`, returns `Ok({ opened: false, resolvedPath: Some(abs), fallback: Some("copied_to_clipboard") })`.

- [ ] **Step 1: Write failing Rust tests for `open_in_editor` security & `CallChainNode.source_id`**

Write tests covering BDD #16, #17, #18 + Review Focus #4:
1. `resolve_safe_editor_target_allows_registered_local_and_remote_clone_roots`
2. `resolve_safe_editor_target_rejects_dotdot_and_symlink_escape` (create a temp symlink pointing outside the registered root -> assert `Err(...)` and zero process spawned).
3. `build_editor_command_args_uses_fixed_preset_templates_without_shell` (`vscode` -> `["-g", "<abs>:42"]`; unknown preset -> `Err`).
4. `open_in_editor_returns_clipboard_fallback_when_binary_missing`.
5. `call_chain_node_includes_source_id`.

- [ ] **Step 2: Run Rust tests to verify they fail**

Run: `cd studio/src-tauri && cargo test editor_open`
Expected: FAIL.

- [ ] **Step 3: Implement `editor_open.rs`, populate `source_id` in `code_graph/query.rs`, and register `editor_open::open_in_editor` in `lib.rs`**

- [ ] **Step 4: Run all Rust tests & file-size check**

Run: `cd studio/src-tauri && cargo test && cd ../.. && bash scripts/check-file-size.sh studio/src-tauri/src/editor_open.rs studio/src-tauri/src/code_graph/query.rs studio/src-tauri/src/code_graph/types.rs`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add studio/src-tauri/src/editor_open.rs studio/src-tauri/src/code_graph/ studio/src-tauri/src/lib.rs
git commit -m "feat(studio): add path-jailed open_in_editor command and CallChainNode source_id"
```

---

### Task 13: Split-Screen Detail Editor, "Open in IDE" UI Integration & Final Gate Verification

**Files:**
- Modify: `studio/src/components/map/workbench/WorkbenchMapLayout.tsx`
- Modify: `studio/src/components/map/FullscreenMapStage.tsx`
- Modify: `studio/src/components/map/NodeCallChainSection.tsx`
- Modify: `studio/src/components/map/MapNodeMicroOverlay.tsx`
- Test: `studio/src/__tests__/fullscreenMapStage.test.tsx`
- Test: `studio/src/__tests__/nodeInspectorAndSimulator.test.tsx`

**Interfaces:**
- Consumes: `StudioEngineBridge.openInEditor`, `CapabilityNodeEditor`, `savedViewportBeforeL3`
- Produces:
  - Center pane splits horizontally (`Canvas` left | draggable divider | `CapabilityNodeEditor` right) when `ctrl.l3CapId` is non-null and viewport width ≥ 1280px (occupies full center pane while keeping Outline & Problems visible when `< 1280px`). `Esc` or Close exits split and restores `savedViewportBeforeL3`.
  - Every `CallChainNode` row in `NodeCallChainSection` and the selection toolbar renders a `↗ 在 IDE 中打开` button calling `openInEditor`; on `fallback === 'copied_to_clipboard'`, copies `resolvedPath` via `navigator.clipboard.writeText` and displays a concise toast `"已复制路径"`.

- [ ] **Step 1: Write failing frontend tests covering BDD #15, #16, #18**

- Double-clicking an L2 node enters split-screen (`[data-testid="l3-split-editor"]`) while `[data-testid="pixi-map-canvas"]` remains mounted alongside it; pressing `Esc` exits split and restores viewport.
- Clicking `↗ 在 IDE 中打开` on a `CallChainNode` invokes `engineBridge.openInEditor({ packDir, sourceId, filePath, line })`; when it returns `{ opened: false, resolvedPath, fallback: 'copied_to_clipboard' }`, copies to clipboard and shows `"已复制路径"`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `cd studio && npx vitest run src/__tests__/fullscreenMapStage.test.tsx src/__tests__/nodeInspectorAndSimulator.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement split-screen center pane and "Open in IDE" UI buttons**

- [ ] **Step 4: Run complete DoD verification gate across Rust, Frontend, Build, and Modularity**

Run:
```bash
cd studio/src-tauri && cargo test
cd .. && npm test && npm run build
cd .. && bash scripts/check-file-size.sh --changed
```
Expected: ALL GREEN (0 test failures, 0 TS errors, 0 modularity violations).

- [ ] **Step 5: Commit**

```bash
git add studio/src/
git commit -m "feat(studio): add split-screen detail editor and Open in IDE integration"
```
