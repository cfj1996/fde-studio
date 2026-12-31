# FlowLang v1 Compact Cheatsheet

## `.api` Structure (top-level: `connector` | `type` | `endpoint`)

```text
connector erp {
  protocol: http
  pagination std_page { style: page, in: body, max_size: 100 }
}

type Order {
  id: string
  store_id?: string
  amount_fen: int
  cost_fen: int @confidential
  @pii
  phone: string
}

endpoint erp.orders.list {
  connector: erp
  effect: read          // read | write
  method: POST          // GET | POST | PUT | PATCH | DELETE
  path: "/orders/page"
  pagination: std_page  // optional
  input { status?: string, page_size: int = 50 }
  output: list<Order>
}
```

## `.flow` Structure (top-level: `import` | `type` | `fn` | single `flow`)

```text
import erp from "./erp.api"

fn fen_to_yuan(fen: int) -> decimal = fen / 100

/// Doc comment describing flow purpose
@title("Human Title")
flow my_flow {
  inputs {
    @len(min: 2, max: 32)
    keyword?: string
    page_size: int = 50
  }

  // Steps (fetch / parallel / let / view / rules / return when) run strictly top-to-bottom.
  // Use parallel { ... } to run independent read fetches concurrently:
  parallel {
    concurrency: 2                  // optional cap
    timeout_ms: 2000                // optional block timeout
    // min_ok: 2                    // optional quorum/race (1..N); marks branches T?, cancels rest on hit
    on_error: fail_fast             // fail_fast (default, supports strong/weak mix) | settle (marks branches T?)
    fetch orders = erp.orders.list {
      with { status: "paid", page_size: input.page_size }
      when: input.page_size > 0      // optional
      timeout_ms: 1500               // optional single-node timeout
      on_error: fail                 // fail | null (never swallows 401/403/400/budget/cancel!)
      paginate { max_pages: 10 }     // bounded!
    }
    fetch stores = erp.stores.all { with {}, timeout_ms: 500, on_error: null } // weak branch
  }

  // Staged rules short-circuit immediately (Status="blocked", 0 writes) & auto-narrow `x != null`!
  // Normal early exit: `return when size(orders.items) == 0 { items: [], total: 0 }` (0 writes, taint-checked)

  // Scoped sequential summary (inner fields can reference earlier fields; outer sees only `summary`):
  let summary {
    gross_fen: sum(orders.items.map(o, o.amount_fen))
    high_val:  gross_fen > 100000
  }
  let store_ids = unique(orders.items.map(o, o.store_id))

  fetch store_detail = erp.stores.batch {
    for_each_batch {
      from: orders                   // accepts any earlier fetch / view / let list
      pick: store_id
      distinct: true
      batch_size: 50
      max_batches: 10
      concurrency: 3
      on_overflow: error           // error | truncate
    }
    with { store_ids: batch }
  }

  view enriched = orders {
    where amount_fen > 0
    attach stores on store_id == id as store           // 1:0..1 (Store?)
    // attach_many items on id == order_id as lines    // 1:N (list<Item>)
    derive {
      yuan: fen_to_yuan(amount_fen)
      store_name: store?.name ?? "Unknown"
      phone_masked: mask_phone(phone)
    }
    omit [cost_fen, phone]
    // flatten lines as line
    // group_by store_id { cnt: size(group), total: sum(group.map(r, r.amount_fen)) }
    // select { id: id, yuan: yuan }
    // distinct by id
    sort yuan desc, id asc
    skip 0
    take input.page_size
  }

  rules {                          // optional; collects ALL violations in block, 0 writes on failure
    non_empty: { check: size(enriched) > 0, message: "No matching orders" }
  }

  output {                         // or: output enriched { select { ... } } (commit.output available after commit)
    items: enriched
    total: orders.total
  }

  // Optional single write boundary (only calls effect: write endpoint):
  // commit { call: erp.orders.approve  with { id: input.id }  when: true }
}
```

## Types & Annotations

- **Types**: `string`, `int`, `decimal`, `bool`, `null`, `any`, `T?`, `list<T>`, `map<string, T>`, `{ f: T }`
- **Annotations**:
  - Sensitivity (Field): `@pii`, `@confidential`, `@opaque`
  - Validation (Field): `@range(min: 1, max: 100)`, `@len(min: 1, max: 64)`, `@enum("a", "b")`
  - Metadata: `@title("...")`, `@deprecated("...")`, `@example(...)`

## Builtin Pure Functions & Expressions

- **Cast / Null**: `string(x)`, `int(x)`, `decimal(x)`, `bool(x)`, `coalesce(a, b, ...)`, `a ?? b`, `obj?.field`, `has(a.b.c)`
- **Collections**: `size(x)` / `len(x)`, `is_empty(x)`, `first(xs)`, `last(xs)`, `contains(c, item)`, `join(xs, sep)`, `sum(xs)`, `avg(xs)`, `min_of(xs)`, `max_of(xs)`, `slice(xs, start, end)`, `compact(xs)`, `unique(xs)`, `concat(xs, ys)`, `flatten(xs)`, `reverse(xs)`
- **Comprehensions** (bounded, non-null receiver): `xs.all(x, cond)`, `xs.exists(x, cond)`, `xs.filter(x, cond)`, `xs.map(x, expr)`, `xs.find(x, cond)`, `xs.count(x, cond)`
- **Strings**: `trim(s)`, `lower(s)`, `upper(s)`, `starts_with(s, p)`, `ends_with(s, p)`, `split(s, sep)`, `replace(s, old, new)`, `substring(s, start, len)`, `pad_left(s, w, ch)`, `pad_right(s, w, ch)`
- **Objects**: `keys(obj)`, `values(obj)`, `entries(obj)`, `from_entries(pairs)`, `index_by(rows, field)`, `merge(a, b)`, `pick(obj, keys)`, `get(obj, key, default)`
- **Numbers & Chart Sequences**: `abs(n)`, `round(n, scale)`, `floor(n)`, `ceil(n)`, `min(a, b)`, `max(a, b)`, `clamp(n, lo, hi)`, `range(start, end[, step])`, `percentile(xs, p)`
- **Dates (UTC)**: `date_parse(s)`, `date_format(ts, pat)`, `date_add(ts, n, unit)`, `date_diff(a, b, unit)`, `date_truncate(ts, unit)`, `date_is_before(a, b)`, `date_range(start, end, unit)`
- **Window Clause** (inside `window { ... }`): `row_index`, `prev` (`Row?`), `running_sum(x)`, `running_avg(x)`, `moving_avg(x, n)`
- **Security & Sanitizers (clear taint)**: `matches(s, re2_pat)`, `mask(s)`, `mask_phone(s)`, `mask_email(s)`, `mask_id_card(s)`, `mask_bank_card(s)`
- **Reserved namespaces**: `input`, `fetch`, `batch`, `row`
