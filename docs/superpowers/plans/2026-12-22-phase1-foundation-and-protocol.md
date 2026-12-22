# Phase 1.1: Monorepo Foundation, Shared Protocol & Pack Tooling Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Establish the Node + TypeScript pnpm monorepo, implement the shared protocol schemas (`@fde/protocol`) and L1 static pack linter/builder (`@fde/pack-tools`), and upgrade `packs/mall-agent-pack` with full OpenAPI contracts and conversation evals for the refund chain.

**Architecture:** Archive the pre-redesign Python prototype under `legacy/python-mvp/` so the repository root cleanly adopts the new Node 22 + TypeScript + pnpm workspace architecture. Centralize all wire contracts (module metadata, `ui-spec`, JWT claims, `ChangePlan` state machine, canonical `contract_digest`) in `@fde/protocol` using Zod so `@fde/pack-tools`, future `auth-center`, `approval-center`, `studio-api`, and `hosted-ui` share one source of truth.

**Tech Stack:** Node 22, pnpm 12, TypeScript 5.x, Zod 3.x, `yaml` 2.x, Vitest 2.x.

**Spec:** [docs/architecture-rfc.md](../../architecture-rfc.md) (§4, §5.1, §5.4, §6.3, §7.1, §9, §11, §12)

## Global Constraints

- `module_id` must match `^[a-z0-9-]+\.[a-z0-9-]+\.[a-z0-9-]+$` (`<system>.<domain>.<action>`) and start with `<manifest.system_id>.`.
- Module `status` enum is strictly `draft | reviewed | validated | published | deprecated`.
- Permission actions are strictly `read | stage | approve`; `approve` is never listed in a module's agent-callable `actions` or issued in an agent JWT `scope`.
- `unauthorized_policy` is `explain | hidden`; `risk_level` is `low | medium | high | funds`.
- `ui-spec.json` is strictly declarative JSON: no `<script`, `javascript:`, or inline event handler (`on*=`) strings allowed anywhere in labels or templates.
- `ChangePlan` status enum is strictly `awaiting_input | awaiting_approval | applied | uncertain | rejected | expired | manual_review`.
- JWT claims require `iss`, `sub`, `aud`, `act.client_id`, `site`, `data_scope.site_ids`, `scope`, `pe`, `exp`, `jti`; `site` must be a member of `data_scope.site_ids`.
- Non-idempotent (`idempotent: false`) `funds` mutation modules must be flagged in L1 linting and blocked from `published` status unless `business_signoff` is present.
- Every module directory requires `module.json`, `contract.yaml`, `guide.md`, and `evals/` (≥1 eval file); `mutation` modules also require `ui-spec.json`.

## Review Focus

- **YAML comment/whitespace churn breaking in-flight approvals:** `computeContractDigest` must hash canonical parsed YAML (sorted keys), not raw file bytes, so harmless formatting edits do not invalidate active `ChangePlan`s while semantic edits do.
- **Dangling `ui-spec` bindings:** A `ui-spec.json` referencing `max_from: "upstream.refund_options.nonexistent"` or `truth_bindings: ["readback.missing"]` must fail L1 lint rather than failing at runtime in the hosted UI.
- **Cycle in `upstream` dependencies:** Circular `upstream` references (`A -> B -> A`) must be caught by L1 lint instead of hanging runtime pre-read resolution.
- **Cross-site JWT token:** A JWT whose `site` is not listed in `data_scope.site_ids` must be rejected by `AgentJwtClaimsSchema` at parse time.
- **Script injection in `ui-spec`:** A `ui-spec.json` embedding `<script>` or `javascript:` in a field label or `text_fallback` template must be rejected by `UiSpecSchema`.

---

## File Structure

| Path | Responsibility |
| :--- | :--- |
| `legacy/python-mvp/` | Archived pre-redesign Python prototype (`agent-core`, `scripts`, `tests`) |
| `package.json`, `pnpm-workspace.yaml`, `tsconfig.base.json`, `.gitignore` | Root Node/TS monorepo config and workspace scripts |
| `packages/protocol/src/module.ts` | `ModuleMetaSchema`, `PackManifestSchema`, `EvalCaseSchema` |
| `packages/protocol/src/ui-spec.ts` | `UiSpecSchema` with zero-script guard and `null_policy` |
| `packages/protocol/src/auth.ts` | `AgentJwtClaimsSchema`, `GrantSchema`, `KillSwitchRuleSchema`, scope helpers |
| `packages/protocol/src/approval.ts` | `ChangePlanSchema`, `AuditRecordSchema`, `canTransition()` state machine |
| `packages/protocol/src/digest.ts` | `computeContractDigest()` canonical YAML SHA-256 |
| `packages/protocol/src/index.ts` | Barrel export for `@fde/protocol` |
| `packages/pack-tools/src/loader.ts` | `loadPack(packDir)` filesystem loader |
| `packages/pack-tools/src/builder.ts` | `buildPackIndex(packDir)` generating `modules.index.json` & `checksums.json` |
| `packages/pack-tools/src/linter.ts` | `lintPack(packDir)` L1 static gate (refs, cycles, keywords, ui-spec bindings, funds signoff) |
| `packages/pack-tools/src/cli.ts` | CLI entrypoints (`build-index`, `lint-pack`) |
| `packs/mall-agent-pack/modules/**` | Upgraded `module.json`, `contract.yaml`, `ui-spec.json`, `evals/` for all 5 modules |

---

### Task 1: Workspace Skeleton & Archive Legacy Python Prototype

**Files:**
- Move: `packages/agent-core` → `legacy/python-mvp/packages/agent-core`
- Move: `scripts` → `legacy/python-mvp/scripts`
- Move: `tests` → `legacy/python-mvp/tests`
- Create: `package.json`
- Create: `pnpm-workspace.yaml`
- Create: `tsconfig.base.json`
- Create: `.gitignore`

**Interfaces:**
- Produces: pnpm workspace recognizing `packages/*`, `services/*`, `apps/*`; root scripts `pnpm test`, `pnpm typecheck`, `pnpm build`.

- [ ] **Step 1: Archive legacy Python prototype**

Run:
```bash
mkdir -p legacy/python-mvp/packages
git mv packages/agent-core legacy/python-mvp/packages/agent-core
git mv scripts legacy/python-mvp/scripts
git mv tests legacy/python-mvp/tests
```
Expected: `git status` shows renames into `legacy/python-mvp/`.

- [ ] **Step 2: Create root monorepo config files**

Create:
- `pnpm-workspace.yaml` listing `packages/*`, `services/*`, `apps/*`.
- `package.json` (`private: true`, `"packageManager": "pnpm@12.21.0"`, devDependencies `typescript`, `vitest`, `@types/node`; scripts: `build`, `test`, `typecheck`, `pack:build`, `pack:lint`).
- `tsconfig.base.json` (`target: "ES2022"`, `module: "NodeNext"`, `moduleResolution: "NodeNext"`, `strict: true`, `declaration: true`, `esModuleInterop: true`, `skipLibCheck: true`).
- `.gitignore` ignoring `node_modules/`, `dist/`, `*.tsbuildinfo`, `.DS_Store`, `coverage/`.

- [ ] **Step 3: Install root dependencies and verify workspace**

Run: `pnpm install && pnpm --version`
Expected: Exit code 0, `pnpm-lock.yaml` generated.

- [ ] **Step 4: Commit**

```bash
git add -A
git commit -m "chore: set up pnpm TypeScript workspace and archive Python MVP"
```

---

### Task 2: `@fde/protocol` — Shared Schemas, State Machine & Contract Digest

**Files:**
- Create: `packages/protocol/package.json`
- Create: `packages/protocol/tsconfig.json`
- Create: `packages/protocol/src/module.ts`
- Create: `packages/protocol/src/ui-spec.ts`
- Create: `packages/protocol/src/auth.ts`
- Create: `packages/protocol/src/approval.ts`
- Create: `packages/protocol/src/digest.ts`
- Create: `packages/protocol/src/index.ts`
- Test: `packages/protocol/test/protocol.test.ts`

**Interfaces:**
- Produces:
  - `MODULE_ID_REGEX`, `ModuleMetaSchema`, `ModuleMeta`, `PackManifestSchema`, `PackManifest`, `EvalCaseSchema`, `EvalCase`
  - `UiSpecSchema`, `UiSpec`, `UiFieldSchema`
  - `AgentJwtClaimsSchema`, `AgentJwtClaims`, `GrantSchema`, `KillSwitchRuleSchema`, `formatScope(moduleId: string, action: ScopeAction): string`, `parseScope(scope: string): Array<{ moduleId: string; action: ScopeAction }>`
  - `ChangePlanSchema`, `ChangePlan`, `ChangePlanStatus`, `AuditRecordSchema`, `ALLOWED_CHANGE_TRANSITIONS`, `canTransition(from: ChangePlanStatus, to: ChangePlanStatus): boolean`
  - `computeContractDigest(yamlContent: string): string` (returns `"sha256:<16-hex>"`)

- [ ] **Step 1: Scaffold `packages/protocol/package.json` and `tsconfig.json`**

Configure `@fde/protocol` as ESM (`"type": "module"`), depending on `zod` (`^3.24.0`) and `yaml` (`^2.7.0`).

- [ ] **Step 2: Write failing tests in `packages/protocol/test/protocol.test.ts`**

```ts
import { describe, expect, it } from "vitest";
import {
  AgentJwtClaimsSchema,
  canTransition,
  computeContractDigest,
  formatScope,
  ModuleMetaSchema,
  parseScope,
  UiSpecSchema,
} from "../src/index.js";

describe("@fde/protocol", () => {
  it("validates module_id format and rejects approve in agent actions", () => {
    const valid = ModuleMetaSchema.safeParse({
      module_id: "mall.orders.refund",
      title: "商家主动退款",
      kind: "mutation",
      version: "1.0.0",
      status: "published",
      owner: { fde: "fde_zhang", business: "mall_li" },
      actions: ["stage"],
      keywords: ["退款"],
      unauthorized_policy: "explain",
      data_scope_dimension: "site",
      pii_fields: ["buyer_phone"],
      idempotent: false,
      risk_level: "funds",
      upstream: ["mall.orders.detail"],
      downstream: ["mall.orders.after-sale-detail"],
      evidence_refs: ["fact_1"],
    });
    expect(valid.success).toBe(true);

    const badAction = ModuleMetaSchema.safeParse({
      ...(valid.success ? valid.data : {}),
      actions: ["approve"],
    });
    expect(badAction.success).toBe(false);
  });

  it("rejects JWT claims when site is outside data_scope.site_ids", () => {
    const res = AgentJwtClaimsSchema.safeParse({
      iss: "https://auth.company.internal",
      sub: "u_10086",
      aud: "mall",
      act: { client_id: "codex" },
      site: "site_003",
      data_scope: { site_ids: ["site_001", "site_002"] },
      scope: formatScope("mall.orders.detail", "read"),
      pe: 1,
      exp: 1766400000,
      jti: "jti_1",
    });
    expect(res.success).toBe(false);
    expect(parseScope("mod:mall.orders.detail:read mod:mall.orders.refund:stage")).toEqual([
      { moduleId: "mall.orders.detail", action: "read" },
      { moduleId: "mall.orders.refund", action: "stage" },
    ]);
  });

  it("rejects script or HTML injection in ui-spec labels and templates", () => {
    const res = UiSpecSchema.safeParse({
      spec_version: "1.0.0",
      module_id: "mall.orders.refund",
      targets: { native_react: false, hosted_web: true, text_fallback: true },
      views: {
        input_form: {
          component: "SeseForm",
          title: "<script>alert(1)</script>",
          fields: [{ id: "mode", label: "方式", type: "text" }],
        },
      },
    });
    expect(res.success).toBe(false);
  });

  it("enforces ChangePlan state transitions including uncertain -> manual_review", () => {
    expect(canTransition("awaiting_input", "awaiting_approval")).toBe(true);
    expect(canTransition("awaiting_approval", "uncertain")).toBe(true);
    expect(canTransition("uncertain", "manual_review")).toBe(true);
    expect(canTransition("manual_review", "applied")).toBe(true);
    expect(canTransition("applied", "awaiting_approval")).toBe(false);
    expect(canTransition("uncertain", "awaiting_approval")).toBe(false);
  });

  it("produces identical contract_digest across YAML comment/key-order changes, different on semantic change", () => {
    const yamlA = `# comment\nopenapi: "3.1.0"\ninfo:\n  title: Refund\n  version: "1.0.0"\n`;
    const yamlB = `info:\n  version: "1.0.0"\n  title: Refund\nopenapi: "3.1.0"\n`;
    const yamlC = `openapi: "3.1.0"\ninfo:\n  title: RefundV2\n  version: "1.0.0"\n`;
    expect(computeContractDigest(yamlA)).toBe(computeContractDigest(yamlB));
    expect(computeContractDigest(yamlA)).toMatch(/^sha256:[0-9a-f]{16}$/);
    expect(computeContractDigest(yamlA)).not.toBe(computeContractDigest(yamlC));
  });
});
```

- [ ] **Step 3: Run tests to verify failure**

Run: `pnpm --filter @fde/protocol test`
Expected: FAIL (missing source modules).

- [ ] **Step 4: Implement `module.ts`, `ui-spec.ts`, `auth.ts`, `approval.ts`, `digest.ts`, `index.ts`**

- `module.ts`: `ModuleMetaSchema` with `actions: z.array(z.enum(["read", "stage"])).min(1)`, optional `business_signoff: z.object({ approver: z.string(), signed_at: z.string(), reason: z.string().optional() }).optional()`, `PackManifestSchema`, `EvalCaseSchema`.
- `ui-spec.ts`: `safeString` refinement rejecting `/<script|javascript:|on[a-z]+\s*=/i`; `UiFieldSchema` supporting `null_policy: z.enum(["block_with_alert", "allow_empty"]).optional()`, `visible_when`, `options_from`, `max_from`.
- `auth.ts`: `AgentJwtClaimsSchema` with `.refine(c => c.data_scope.site_ids.includes(c.site))`, `GrantSchema`, `KillSwitchRuleSchema`, `formatScope`/`parseScope`.
- `approval.ts`: `ALLOWED_CHANGE_TRANSITIONS` matching RFC §6.3 state diagram verbatim, `canTransition`, `ChangePlanSchema`, `AuditRecordSchema`.
- `digest.ts`: Parse YAML with `yaml.parse`, recursively sort object keys, `JSON.stringify`, return `"sha256:" + sha256.slice(0, 16)`.

- [ ] **Step 5: Run tests and typecheck**

Run: `pnpm --filter @fde/protocol test && pnpm --filter @fde/protocol typecheck`
Expected: PASS (5 tests), zero TypeScript errors.

- [ ] **Step 6: Commit**

```bash
git add packages/protocol pnpm-lock.yaml
git commit -m "feat(protocol): add shared schemas, state machine, and canonical contract digest"
```

---

### Task 3: `@fde/pack-tools` — Pack Index Builder & L1 Static Gate Linter

**Files:**
- Create: `packages/pack-tools/package.json`
- Create: `packages/pack-tools/tsconfig.json`
- Create: `packages/pack-tools/src/loader.ts`
- Create: `packages/pack-tools/src/builder.ts`
- Create: `packages/pack-tools/src/linter.ts`
- Create: `packages/pack-tools/src/cli.ts`
- Create: `packages/pack-tools/src/index.ts`
- Test: `packages/pack-tools/test/pack-tools.test.ts`

**Interfaces:**
- Consumes: `ModuleMetaSchema`, `PackManifestSchema`, `UiSpecSchema`, `EvalCaseSchema`, `computeContractDigest` from `@fde/protocol`.
- Produces:
  - `loadPack(packDir: string): LoadedPack`
  - `buildPackIndex(packDir: string): { index: PackIndex; checksums: Record<string, string> }`
  - `lintPack(packDir: string): { errors: LintIssue[]; warnings: LintIssue[] }`
  - CLI: `pnpm pack:build <packDir>`, `pnpm pack:lint <packDir>`.

- [ ] **Step 1: Scaffold `packages/pack-tools/package.json` and `tsconfig.json`**

Depend on `@fde/protocol` (`workspace:*`) and `yaml` (`^2.7.0`).

- [ ] **Step 2: Write failing tests in `packages/pack-tools/test/pack-tools.test.ts`**

Create temporary fixture packs in `os.tmpdir()` inside tests to assert:
1. Valid pack builds `registry/modules.index.json` (containing computed `contract_digest`) and `registry/checksums.json`, and `lintPack` returns `{ errors: [], warnings: [] }`.
2. Broken intra-pack `upstream` reference and circular `upstream` (`A <-> B`) both produce lint errors.
3. Duplicate keywords across two modules produce a lint error.
4. Dangling `ui-spec.json` `max_from` (field not declared in upstream module's `contract.yaml` response schema) and dangling `truth_bindings` (not in `readback` response schema) produce lint errors.
5. `idempotent: false` + `risk_level: "funds"` emits a `SIGN_OFF_REQUIRED` warning in `draft`/`reviewed` status, and produces an error if `status === "published"` without `business_signoff`.

- [ ] **Step 3: Run tests to verify failure**

Run: `pnpm --filter @fde/pack-tools test`
Expected: FAIL (missing implementation).

- [ ] **Step 4: Implement `loader.ts`, `builder.ts`, `linter.ts`, `cli.ts`, `index.ts`**

- `loader.ts`: Recursively locate `modules/**/module.json`, load sibling `contract.yaml`, `guide.md`, optional `ui-spec.json`, and `evals/*.json` / `evals/*.yaml`.
- `linter.ts`:
  - Schema-validate `manifest.json`, every `module.json`, `ui-spec.json`, and eval file.
  - Verify required files (`contract.yaml`, `guide.md`, `evals/` with ≥1 case; `ui-spec.json` for `mutation` modules).
  - Verify intra-pack `upstream`/`downstream` targets exist; run DFS cycle detection on `upstream` edges.
  - Detect exact case-insensitive keyword collisions.
  - Extract response property paths from each module's `contract.yaml` (`x-fde.operations.*.response_schema` or OpenAPI `paths.*.*.responses.200.content.application/json.schema`) and verify every `options_from` / `max_from` (`upstream.<action_slug>.<field>`) and `truth_bindings` (`readback.<field>`) resolves to a declared property.
  - Check `idempotent === false && risk_level === "funds"` rule.
- `builder.ts`: Compute `contract_digest = computeContractDigest(contractYaml)` for each module, write `registry/modules.index.json` and `registry/checksums.json` (sorted keys).
- `cli.ts`: Dispatch `build-index <packDir>` and `lint-pack <packDir>` with non-zero exit code on lint errors.

- [ ] **Step 5: Run tests and typecheck**

Run: `pnpm --filter @fde/pack-tools test && pnpm --filter @fde/pack-tools typecheck`
Expected: PASS (5 tests), zero TypeScript errors.

- [ ] **Step 6: Commit**

```bash
git add packages/pack-tools pnpm-lock.yaml
git commit -m "feat(pack-tools): implement pack index builder and L1 static gate linter"
```

---

### Task 4: Upgrade `packs/mall-agent-pack` to New Module Spec (Full Refund Chain)

**Files:**
- Modify: `packs/mall-agent-pack/manifest.json`
- Modify: `packs/mall-agent-pack/modules/orders/detail/module.json`
- Create: `packs/mall-agent-pack/modules/orders/detail/contract.yaml`
- Create: `packs/mall-agent-pack/modules/orders/detail/evals/detail.eval.json`
- Modify: `packs/mall-agent-pack/modules/orders/refund-options/module.json`
- Create: `packs/mall-agent-pack/modules/orders/refund-options/contract.yaml`
- Create: `packs/mall-agent-pack/modules/orders/refund-options/evals/refund-options.eval.json`
- Modify: `packs/mall-agent-pack/modules/orders/refund/module.json`
- Delete: `packs/mall-agent-pack/modules/orders/refund/contract.json`
- Create: `packs/mall-agent-pack/modules/orders/refund/contract.yaml`
- Modify: `packs/mall-agent-pack/modules/orders/refund/ui-spec.json`
- Move/Replace: `packs/mall-agent-pack/modules/orders/refund/tests/refund.spec.json` → `packs/mall-agent-pack/modules/orders/refund/evals/refund.eval.json`
- Modify: `packs/mall-agent-pack/modules/orders/after-sale-detail/module.json`
- Create: `packs/mall-agent-pack/modules/orders/after-sale-detail/contract.yaml`
- Create: `packs/mall-agent-pack/modules/orders/after-sale-detail/evals/after-sale-detail.eval.json`
- Modify: `packs/mall-agent-pack/modules/admin/fde-permissions/module.json`
- Create: `packs/mall-agent-pack/modules/admin/fde-permissions/contract.yaml`
- Create: `packs/mall-agent-pack/modules/admin/fde-permissions/ui-spec.json`
- Create: `packs/mall-agent-pack/modules/admin/fde-permissions/evals/fde-permissions.eval.json`
- Regenerate: `packs/mall-agent-pack/registry/modules.index.json`, `packs/mall-agent-pack/registry/checksums.json`

**Interfaces:**
- Consumes: `@fde/pack-tools` (`buildPackIndex`, `lintPack`).
- Produces: Fully spec-compliant `mall-agent-pack` ready for Auth Center, Approval Center, and Hosted UI in Plans 2 & 3.

- [ ] **Step 1: Upgrade `manifest.json` and all 5 `module.json` files**

Align every module with RFC §4.2 (`owner`, `actions`, `data_scope_dimension`, `idempotent`, `risk_level`, `evidence_refs`, `status: "reviewed"` for un-signed-off `refund` or `"validated"`/`"published"` where appropriate; remove legacy `required_permissions` array in favor of `actions` + `module_id` per RFC §5.1).

- [ ] **Step 2: Author OpenAPI 3.1 `contract.yaml` for all 5 modules and update `refund/ui-spec.json`**

- `orders/detail/contract.yaml`: `GET /micro/mall-extend/order/detail` returning `order_no`, `suborder_id`, `paid_amount`, `freight_amount`, `buyer_phone`, `receiver_mobile`, `receiver_address`, `order_status`.
- `orders/refund-options/contract.yaml`: `GET /micro/mall-extend/merchant/refund/options` returning `max_amount` (`type: ["number", "null"]`), `reasons` (array of `{ label, value }`), `supports_freight_refund`.
- `orders/refund/contract.yaml`: `POST /micro/mall-extend/merchant/refund` (`stage` operation) + `x-fde.readback_module: "mall.orders.after-sale-detail"` + readback response schema (`refund_id`, `refund_status`, `refunded_amount`).
- `orders/refund/ui-spec.json`: add `"null_policy": "block_with_alert"` on `refund_amount` and set `targets.native_react: false` (Phase 1 hosted-web only per RFC §7.2).
- `orders/after-sale-detail/contract.yaml`: `GET /micro/mall-extend/refund/combine/getByRefundId` returning `refund_id`, `order_no`, `refund_status`, `refunded_amount`, `buyer_phone`.
- `admin/fde-permissions/contract.yaml` + minimal `ui-spec.json` (`unauthorized_policy: "hidden"`).

- [ ] **Step 3: Author `evals/*.eval.json` for all 5 modules**

Include all 6 Phase 1 acceptance scenarios in `modules/orders/refund/evals/refund.eval.json` (clerk unauthorized, manager partial refund, timeout/uncertain non-idempotent, revoked during approval, kill-switch readonly, cross-site blocked).

- [ ] **Step 4: Rebuild pack index and run L1 static gate + full workspace tests**

Run:
```bash
pnpm pack:build packs/mall-agent-pack
pnpm pack:lint packs/mall-agent-pack
pnpm test
pnpm typecheck
```
Expected:
- `pack:build` writes updated `modules.index.json` (5 modules, each with `contract_digest`) and `checksums.json`.
- `pack:lint` exits 0 (0 errors; emits expected `SIGN_OFF_REQUIRED` warning on `mall.orders.refund` since `idempotent: false` and `risk_level: "funds"`).
- `pnpm test` and `pnpm typecheck` pass across all packages.

- [ ] **Step 5: Commit**

```bash
git add packs/mall-agent-pack
git commit -m "feat(mall-pack): upgrade refund chain modules to RFC v2 contracts and evals"
```
