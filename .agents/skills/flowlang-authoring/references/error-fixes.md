# FlowLang Diagnostic Code → Fix Playbook

| Code | Cause | Immediate Fix |
| --- | --- | --- |
| `E_SYNTAX_UNEXPECTED` | Invalid syntax (e.g. `=>`, `\|>`, `for`, `fetch x = ep(...)`) | Use `{ with { ... } }` block for `fetch`; use `xs.map(x, expr)` instead of `=>` |
| `E_IMPORT_INVALID` | Missing/escaping `.api` import or `.api` parse error | Use relative `"./file.api"` inside same directory; run `flowlang check file.api` |
| `E_SYMBOL_UNDEFINED` | Unknown endpoint, type, field, fn, or var | Prefix flow inputs with `input.`; verify `import` alias matches endpoint namespace |
| `E_SYMBOL_DUPLICATE` | Duplicate declaration name | Rename duplicate `type` / `endpoint` / `fetch` / `view` / `fn` |
| `E_SYMBOL_SHADOWING` | Bare identifier collides with `input`/`fetch`/`batch`/`row` | Qualify row field as `row.<field>` or rename |
| `E_CYCLE_DAG` | Cyclic dependency across `fetch`/`view` | Break cycle so data flows strictly forward |
| `E_CYCLE_FN` | Recursive `fn` | Remove recursion; use pure expression or list comprehension |
| `E_TYPE_MISMATCH` | Type incompatibility or invalid `on_error` (`fail`/`null`) | Cast with `int()`/`decimal()`/`string()` or fix boolean predicate |
| `E_NULLABLE_ASSIGN` | Passing `T?` into required `T` | Narrow with `x ?? default`, `coalesce(x, default)`, or `when: x != null` |
| `E_NULLABLE_DEREF` | `.field` or `.all()` on nullable `T?` | Use `obj?.field ?? fallback` or `(xs ?? []).all(...)` |
| `E_ANN_UNKNOWN` | Unregistered `@ann` | Use only `@pii`, `@confidential`, `@opaque`, `@range`, `@len`, `@enum`, `@title`, `@deprecated`, `@example` |
| `E_ANN_TYPE` | Wrong annotation target/args or `@pii` + `@confidential` conflict | Fix annotation target/args and keep at most one sensitivity tag per field |
| `E_SEC_EFFECT` | `fetch` calling `effect: write` or `commit` calling `effect: read` | Move writes to top-level `commit`; keep `fetch` read-only |
| `E_SEC_ENV_LEAK` | `base_url`/`token`/`secret`/`api_key`/`password` in `.api` | Delete credentials/URLs from `.api` (injected by runtime Transport) |
| `E_SEC_TAINT_EXPOSED` | `@pii` / `@confidential` reaches `output` raw | Add `omit [field]` or sanitize with `mask()` / `mask_phone()` / `mask_email()` |
| `E_BUDGET_UNBOUNDED` | Unbounded `paginate` or `for_each_batch` | Set `max_pages`, `batch_size`, and `max_batches` |
| `E_BUDGET_EXCEEDED` | Exceeds `MaxReadCalls`(30), `MaxWriteCalls`(1), AST(2000), depth(64) | Lower `max_pages`/`max_batches` or simplify expressions |
| `E_DOC_REQUIRED` | Missing `///` comment under `RequireDocs: true` | Add `/// description` above `flow` / `endpoint` / `type` |
| `E_POLICY_INVALID` | Invalid `CheckPolicy` (<=0 cap or bad enum) | Start from `DefaultCheckPolicy()` |
