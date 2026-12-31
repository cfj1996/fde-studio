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

  fetch orders = erp.orders.list {
    with { status: "paid", page_size: input.page_size }
    when: input.page_size > 0      // optional
    on_error: fail                 // fail | null
    paginate { max_pages: 10 }     // bounded!
  }

  fetch stores = erp.stores.batch {
    for_each_batch {
      from: orders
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
    // select { id: id, yuan: yuan }
    // distinct by id
    sort yuan desc, id asc
    take input.page_size
  }

  rules {                          // optional; collects ALL violations, 0 writes on failure
    non_empty: { check: size(enriched) > 0, message: "No matching orders" }
  }

  output {                         // or: output enriched { select { ... } }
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
- **Collections**: `size(x)` / `len(x)`, `is_empty(x)`, `first(xs)`, `contains(c, item)`, `join(xs, sep)`
- **Comprehensions** (bounded, non-null receiver): `xs.all(x, cond)`, `xs.exists(x, cond)`, `xs.filter(x, cond)`, `xs.map(x, expr)`
- **Strings**: `trim(s)`, `lower(s)`, `upper(s)`, `starts_with(s, p)`, `ends_with(s, p)`, `split(s, sep)`
- **Numbers**: `abs(n)`, `round(n, scale)`, `min(a, b)`, `max(a, b)`
- **Sanitizers (clear taint)**: `mask(s)`, `mask_phone(s)`, `mask_email(s)`
- **Reserved namespaces**: `input`, `fetch`, `batch`, `row`
