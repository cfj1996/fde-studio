---
name: "flowlang-authoring"
description: "Author, validate, and debug FlowLang v1 declarative API contracts (.api), orchestration flows (.flow), and pure guardrail expressions using the flowlang compiler-in-the-loop workflow."
metadata:
  author: "fde-studio"
  version: "1.0.0"
---

# FlowLang v1 Authoring Skill

Whenever you create, edit, review, or debug **`.api`**, **`.flow`**, or **FlowLang pure expressions** (including FDE Pack guardrails, read aggregations, write approval flows, or `/studio/v2/flowlang/protocol` payloads), follow this workflow strictly.

---

## 1. Ironclad Syntax Rules (Prevent JS / TS / CEL Hallucinations)

1. **Block syntax for `fetch`, NEVER parentheses**:
   - ✅ `fetch orders = mall.orders.list { with { status: input.status } }`
   - ❌ `fetch orders = mall.orders.list(status: input.status)`
2. **Pure declarative ONLY — NO scripts, loops, pipes, or arrow functions**:
   - ❌ Never write `for`, `while`, `if (...) { ... }`, `|>`, or `x => x.id`.
   - ✅ Use `for_each_batch { ... }`, `when: cond`, `cond ? a : b`, `view` clauses (`where`, `attach`, `attach_many`, `flatten`, `group_by` [single or multi-key], `derive`, `window` [`row_index`, `prev`, `running_sum`, `running_avg`, `moving_avg`], `select`, `omit`, `distinct`, `sort`, `skip`, `take`), bounded comprehensions (`xs.all`, `xs.exists`, `xs.filter`, `xs.map`, `xs.find`, `xs.count`), and chart/reshape builtins (`range`, `date_range`, `percentile`, `entries`, `from_entries`, `index_by`).
3. **Zero environment secrets or URLs in `.api`**:
   - ❌ Never put `base_url`, `token`, `secret`, `api_key`, or `password` inside `connector { ... }` (`E_SEC_ENV_LEAK`).
   - ✅ Declare only `protocol`, optional `envelope`, and optional `pagination` blocks.
4. **Strict null safety**:
   - Never dereference `T?` with `.field` (`E_NULLABLE_DEREF`) or pass `T?` into required `T` (`E_NULLABLE_ASSIGN`).
   - ✅ Use `obj?.field ?? "fallback"`, `coalesce(a, b)`, `has(a.b.c)`, `compact(xs)`, or `(xs ?? []).all(...)`.
5. **Bounded I/O & single write boundary**:
   - One `flow` per `.flow` file, and at most ONE top-level `commit { call: <write_ep> with { ... } }` block.
   - `fetch` may ONLY call `effect: read` endpoints; `commit` may ONLY call `effect: write` endpoints (`E_SEC_EFFECT`).
   - Every `paginate` must declare `max_pages`; every `for_each_batch` must declare `batch_size` and `max_batches` (`E_BUDGET_UNBOUNDED`).
   - `fetch` `on_error` accepts ONLY `fail` or `null`.
6. **Taint protection**:
   - Any field annotated `@pii` or `@confidential` must either be removed via `omit [field]` or sanitized via `mask()`, `mask_phone()`, `mask_email()`, `mask_id_card()`, or `mask_bank_card()` before reaching `output` (`E_SEC_TAINT_EXPOSED`).
7. **Money precision**:
   - Always use `decimal` (or integer fen + `decimal` conversion) for prices and amounts; never rely on binary float rounding.
8. **Explicit concurrency (`parallel`) & scoped aggregation (`let`)**:
   - Top-level steps (`fetch`, `parallel`, `let`, `view`, `rules`, `return when`) execute **strictly sequentially from top to bottom** (WYSIWYG).
   - Wrap independent read-only `fetch` nodes in `parallel { concurrency: 3; timeout_ms: 2000; min_ok: 2; on_error: fail_fast | settle; fetch ... }` when concurrency is desired; sibling branches cannot reference each other. Under default `fail_fast`, mark optional branches `on_error: null` for strong/weak mixing; `min_ok: k` cancels remaining branches once `k` non-null results succeed (and marks all branches `T?`; cannot combine with `settle` or branch `on_error: null`).
   - Use `let x = expr` or scoped sequential `let summary { a: ..., b: a + 1 }` for intermediate calculations.
9. **Resilience & 0-write early exit (NO `try`/`catch`/`guard`/`stop`)**:
   - Single `fetch` supports `timeout_ms: <int>` and `on_error: fail | null` (degrades ONLY recoverable 5xx/429/404/timeout errors and logs `Trace.DegradedFetches`; NEVER swallows Fatal 401/403/400/budget/cancel).
   - Place `rules { ... }` at any step to short-circuit with `Status="blocked"` (0 writes) and auto-narrow `x != null` for subsequent steps.
   - Use `return when <cond> { ... }` for normal business early exit (`Status="ok", EarlyExit=true`, 0 writes); its fields must unify with `output` and pass `@pii`/`@confidential` taint checks.

---

## 2. Mandatory Compiler-in-the-Loop Workflow

Never deliver an unchecked `.api`, `.flow`, or expression. Always run the built-in zero-dependency CLI to verify before finishing:

```bash
# 1. Validate a .api contract
(cd flowlang/go && go run ./cmd/flowlang check /abs/or/rel/path/to/service.api)

# 2. Validate & statically type/security-check a .flow (auto-loads relative .api and .fn imports)
#    Pass --extern-funcs platform-funcs.json when the flow calls host-registered platform functions
(cd flowlang/go && go run ./cmd/flowlang check --require-docs /abs/or/rel/path/to/my.flow)

# 3. Inspect deterministic ExecutionPlan (stages, worst-case read/write budget, digest)
(cd flowlang/go && go run ./cmd/flowlang plan /abs/or/rel/path/to/my.flow)

# 4. Validate & evaluate a standalone pure expression
(cd flowlang/go && go run ./cmd/flowlang eval \
  --expr 'items.all(i, i.sale_price >= i.cost_price * 0.8)' \
  --env '{"items":"list<{sale_price:decimal,cost_price:decimal}>"}' \
  --vars '{"items":[{"sale_price":"16.0","cost_price":"20.0"}]}' \
  --expected bool)
```

If a command exits non-zero:
1. Read every diagnostic's `code`, `span` (`file:line:col`), `message`, and `help`.
2. Look up the exact fix in `references/error-fixes.md` (or `flowlang/docs/builtins-and-errors.md`).
3. Patch the source and re-run until `exit 0` with zero `severity: "error"` diagnostics.

---

## 3. References (Read On Demand)

- Compact 1-page syntax & builtins card: `references/cheatsheet.md`
- Diagnostic error code → fix playbook: `references/error-fixes.md`
- Full authoritative docs & compile-tested recipes in repo:
  - `flowlang/docs/syntax.md`
  - `flowlang/docs/builtins-and-errors.md`
  - `flowlang/docs/recipes.md`
  - `flowlang/docs/extensions.md` (host platform functions via `FuncManifest` / `FuncRegistry`, e.g. encryption, and `.fn` shared libraries)
  - `flowlang/spec/llm-system-prompt.md` (compact system prompt for FDE Studio Dev Assistant)
