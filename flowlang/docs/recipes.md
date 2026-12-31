# FlowLang v1 黄金范例集（Golden Recipes）

> 本文档中所有 `flowlang-api:*`、`flowlang-flow:*` 与 `flowlang-expr` 代码块均由 [`flowlang/go/docs_examples_test.go`](../go/docs_examples_test.go) 在 `go test` 时自动抽取并编译校验，确保 100% 合法、零漂移。

---

## 范例 1：订单分页查询 + 批量反查门店 + 脱敏裁剪（Read 聚合）

**场景**：分页拉取订单列表 → 提取去重后的 `store_id` 批量反查门店信息 → 左关联挂载到 `store` 字段 → 计算元金额与兜底门店名 → 剔除成本价与手机号敏感字段 → 排序并截断输出。

```flowlang-api:mall.api
connector mall_erp {
  protocol: http
  pagination kp_page {
    style: page
    in: body
    max_size: 100
  }
}

type Order {
  id: string
  order_no: string
  status: string
  store_id?: string
  amount_fen: int
  cost_fen: int @confidential
}

type Store {
  id: string
  name: string
  @pii
  contact_phone: string
}

endpoint mall.orders.list {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/orders/page"
  pagination: kp_page
  input {
    status?: string
    page_size: int = 50
  }
  output: list<Order>
}

endpoint mall.stores.batch_get {
  connector: mall_erp
  effect: read
  method: POST
  path: "/admin/stores/batch"
  input {
    store_ids: list<string>
  }
  output: list<Store>
}
```

```flowlang-flow:orders_with_store.flow
import mall from "./mall.api"

fn fen_to_yuan(fen: int) -> decimal = fen / 100
fn store_label(s: { name?: string }?) -> string = s?.name ?? "未知门店"

/// 分页查询订单并批量关联门店信息
@title("订单与门店聚合查询")
flow orders_with_store {
  inputs {
    status?: string
    min_yuan?: decimal
    page_size: int = 50
  }

  fetch orders = mall.orders.list {
    with { status: input.status, page_size: input.page_size }
    paginate { max_pages: 10 }
  }

  fetch stores = mall.stores.batch_get {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 20
      max_batches: 10
      concurrency: 3
      on_overflow: error
    }
    with { store_ids: batch }
  }

  view enriched = orders {
    where input.min_yuan == null || fen_to_yuan(amount_fen) >= input.min_yuan
    attach stores on store_id == id as store
    derive {
      amount_yuan: fen_to_yuan(amount_fen)
      store_label: store_label(store)
      store_phone_masked: mask_phone(store?.contact_phone)
    }
    omit [cost_fen, store.contact_phone]
    sort amount_yuan desc, id asc
    take input.page_size
  }

  output {
    items: enriched
    total: orders.total
    pages: orders.pages
    truncated: orders.truncated
  }
}
```

---

## 范例 2：带输入校验、业务规则护栏与两阶段审批的写编排（Write Commit）

**场景**：修改商品 VIP 价前先查 SKU 现状 → 用 `@range` / `@enum` / `@len` 在 I/O 前拒绝非法入参 → 在 `rules` 中一次性收集全部业务违规（在售状态 + 成本红线）→ 全部通过后经由唯一 `commit` 边界进入 `CommitGate` 审批与两阶段审计。

```flowlang-api:pricing.api
connector pricing {
  protocol: http
}

type Sku {
  id: string
  status: string
  cost_yuan: decimal @confidential
}

endpoint pricing.sku.get {
  connector: pricing
  effect: read
  method: GET
  path: "/skus/{sku_id}"
  input { sku_id: string }
  output: Sku
}

endpoint pricing.vip_price.set {
  connector: pricing
  effect: write
  method: POST
  path: "/skus/vip-price"
  input {
    sku_id: string
    tier: string
    new_price: decimal
    reason: string
  }
  output: { ok: bool, applied_price: decimal }
}
```

```flowlang-flow:set_vip_price.flow
import pricing from "./pricing.api"

/// 校验商品状态与成本底线后提交 VIP 调价申请
@title("VIP 改价审批流")
flow set_vip_price {
  inputs {
    @len(min: 2, max: 32)
    sku_id: string
    @enum("gold", "platinum")
    tier: string
    @range(min: 1, max: 99999)
    new_price: decimal
    @len(min: 4, max: 100)
    reason: string
  }

  fetch sku = pricing.sku.get {
    with { sku_id: input.sku_id }
  }

  rules {
    must_be_active: {
      check: sku.status == "active"
      message: "SKU 必须处于在售状态"
    }
    above_cost: {
      check: input.new_price >= sku.cost_yuan
      message: "VIP 价格不得低于成本价"
    }
  }

  commit {
    call: pricing.vip_price.set
    with {
      sku_id: input.sku_id
      tier: input.tier
      new_price: input.new_price
      reason: input.reason
    }
  }
}
```

---

## 范例 3：一对多关联（`attach_many`）、条件跳过（`when`）与白名单投影（`select`）

**场景**：查询客户列表并按条件批量拉取最近工单列表，用 `attach_many` 聚合为子列表，并用 `select` 输出精简白名单视图。

```flowlang-api:crm.api
connector crm_api {
  protocol: http
}

type Customer {
  id: string
  name: string
  vip_level?: string
  @pii
  mobile: string
}

type Ticket {
  id: string
  customer_id: string
  title: string
}

endpoint crm.customers.list {
  connector: crm_api
  effect: read
  method: GET
  path: "/customers"
  input { keyword?: string }
  output: list<Customer>
}

endpoint crm.tickets.by_customers {
  connector: crm_api
  effect: read
  method: POST
  path: "/tickets/batch"
  input { customer_ids: list<string> }
  output: list<Ticket>
}
```

```flowlang-flow:customer_tickets.flow
import crm from "./crm.api"

/// 查询客户并按需关联工单列表
@title("客户与工单视图")
flow customer_tickets {
  inputs {
    keyword?: string
    include_tickets: bool = true
  }

  fetch customers = crm.customers.list {
    with { keyword: input.keyword }
  }

  fetch tickets = crm.tickets.by_customers {
    when: input.include_tickets
    on_error: null
    for_each_batch {
      from: customers
      pick: id
      distinct: true
      batch_size: 50
      max_batches: 5
      concurrency: 2
      on_overflow: truncate
    }
    with { customer_ids: batch }
  }

  output customers {
    attach_many tickets on id == customer_id as recent_tickets
    select {
      id: id
      name: name
      vip_level: vip_level ?? "standard"
      mobile_masked: mask_phone(mobile)
      ticket_count: size(recent_tickets)
    }
    distinct by id
    sort ticket_count desc, id asc
  }
}
```

---

## 范例 4：独立纯表达式护栏（FDE Pack / 规则校验场景）

在 FDE Pack 规则、审批路由或 `flowlang eval` 中可直接编写纯表达式（无需 `flow` 外壳）：

```flowlang-expr
items.all(i, i.sale_price >= i.cost_price * 0.8) && items.all(i, i.qty >= 0 && i.qty <= 500)
```

```flowlang-expr
has(order.shipping) && (order.shipping?.country ?? "CN") == "CN" && !is_empty(trim(order.order_no))
```

```flowlang-expr
items.exists(i, i.sale_price < i.cost_price * 0.9) ? "ROUTE_FINANCE_MANAGER" : "AUTO_PASS"
```

---

## 范例 5：明细展平（`flatten`）+ 分组聚合（`group_by`）+ 分页切片（`skip`/`take`）+ 日期与脱敏

**场景**：展平订单明细行 → 用 `matches` 和 `date_format` 规范过滤与日期分组 → 按门店 `group_by` 汇总销售额、均价与高价明细数（`.count`）→ 用 `skip` + `take` 做内存分页输出。

```flowlang-api:sales.api
connector sales_erp {
  protocol: http
}

type OrderLine {
  sku: string
  qty: int
  unit_fen: int
}

type SalesOrder {
  id: string
  order_no: string
  store_id: string
  created_at: string
  @pii
  buyer_id_card: string
  lines: list<OrderLine>
}

endpoint sales.orders.recent {
  connector: sales_erp
  effect: read
  method: GET
  path: "/sales/orders"
  input { since: string }
  output: list<SalesOrder>
}
```

```flowlang-flow:store_sales_report.flow
import sales from "./sales.api"

/// 展平订单明细并按门店汇总销售额与笔数
@title("门店销售聚合报表")
flow store_sales_report {
  inputs {
    since: string = "2026-12-01"
    offset: int = 0
    limit: int = 20
  }

  fetch orders = sales.orders.recent {
    with { since: date_parse(input.since) }
  }

  view flat_lines = orders {
    where matches(order_no, "^ORD-[0-9]+$") && !date_is_before(created_at, input.since)
    flatten lines as line
    derive {
      sale_day: date_format(created_at, "YYYY-MM-DD")
      buyer_masked: mask_id_card(buyer_id_card)
      line_fen: line.qty * line.unit_fen
    }
    omit [buyer_id_card, lines]
  }

  view store_summary = flat_lines {
    group_by store_id {
      line_count: size(group)
      high_value_lines: group.count(r, r.line_fen >= 10000)
      total_fen: sum(group.map(r, r.line_fen))
      avg_fen: avg(group.map(r, r.line_fen))
      max_line_fen: max_of(group.map(r, r.line_fen))
    }
    sort total_fen desc, store_id asc
    skip input.offset
    take input.limit
  }

  output {
    stores: store_summary
    total_lines: size(flat_lines)
  }
}
```

---

## 范例 6：显式并行（`parallel`）+ 局部作用域汇总（`let`）+ 交错下游请求

**场景**：并行拉取订单列表与退款列表（开启超时与并发治理）→ 在 `let summary { ... }` 局部作用域内顺序计算总金额、退款额、净额与风险标记 → 将汇总结果直接传入下游风控评估接口。

```flowlang-api:risk_erp.api
connector erp {
  protocol: http
}

type BizOrder {
  id: string
  amount_fen: int
}

type BizRefund {
  order_id: string
  refund_fen: int
}

type RiskScore {
  level: string
  score: int
}

endpoint erp.orders.today {
  connector: erp
  effect: read
  method: GET
  path: "/orders/today"
  input { store_id: string }
  output: list<BizOrder>
}

endpoint erp.refunds.today {
  connector: erp
  effect: read
  method: GET
  path: "/refunds/today"
  input { store_id: string }
  output: list<BizRefund>
}

endpoint erp.risk.evaluate {
  connector: erp
  effect: read
  method: POST
  path: "/risk/evaluate"
  input {
    store_id: string
    net_fen: int
    high_risk: bool
    order_ids: list<string>
  }
  output: RiskScore
}
```

```flowlang-flow:store_risk_check.flow
import erp from "./risk_erp.api"

/// 并行拉取订单与退款，局部作用域汇总后调用下游风控评估
@title("门店日结风控汇总")
flow store_risk_check {
  inputs {
    store_id: string
    risk_threshold_fen: int = 100000
  }

  parallel {
    concurrency: 2
    timeout_ms: 2000
    on_error: fail_fast

    fetch orders = erp.orders.today {
      with { store_id: input.store_id }
    }
    fetch refunds = erp.refunds.today {
      with { store_id: input.store_id }
    }
  }

  let summary {
    gross_fen:  sum(orders.map(o, o.amount_fen))
    refund_fen: sum(refunds.map(r, r.refund_fen))
    net_fen:    gross_fen - refund_fen
    high_risk:  net_fen > input.risk_threshold_fen
  }

  let order_ids = unique(orders.map(o, o.id))

  fetch risk = erp.risk.evaluate {
    with {
      store_id:  input.store_id
      net_fen:   summary.net_fen
      high_risk: summary.high_risk
      order_ids: order_ids
    }
  }

  output {
    store_id:   input.store_id
    gross_fen:  summary.gross_fen
    refund_fen: summary.refund_fen
    net_fen:    summary.net_fen
    high_risk:  summary.high_risk
    risk_level: risk.level
    risk_score: risk.score
  }
}
```

---

## 范例 7：全链路容错与早退（`timeout_ms` + 阶段化 `rules` + `return when` + `parallel` 强弱混排）

**场景**：单查主单（`timeout_ms` + `on_error: null`）→ 阶段化 `rules` 拦截不存在订单（0 下游请求、0 写，并自动将 `order` 窄化为非空）→ `return when` 幂等早退已退款订单 → `parallel` 强弱混排并行拉取强依赖支付单与弱依赖物流单 → 写前全量 `rules` → `commit` 提交退款。

```flowlang-api:refund_resilience.api
connector oms {
  protocol: http
}

type RefundOrder {
  id: string
  status: string
  last_refund_no?: string
}

type PayRecord {
  tx_id: string
  status: string
  amount_fen: int
}

type ShipTrack {
  carrier: string
  status: string
}

type RefundReceipt {
  refund_no: string
}

endpoint oms.order.detail {
  connector: oms
  effect: read
  method: GET
  path: "/orders/{id}"
  input { id: string }
  output: RefundOrder
}

endpoint oms.pay.detail {
  connector: oms
  effect: read
  method: GET
  path: "/payments/{order_id}"
  input { order_id: string }
  output: PayRecord
}

endpoint oms.ship.track {
  connector: oms
  effect: read
  method: GET
  path: "/shipments/{order_id}"
  input { order_id: string }
  output: ShipTrack
}

endpoint oms.refund.submit {
  connector: oms
  effect: write
  method: POST
  path: "/refunds"
  input {
    order_id: string
    tx_id: string
    amount_fen: int
    reason: string
  }
  output: RefundReceipt
}
```

```flowlang-flow:safe_refund_exit.flow
import oms from "./refund_resilience.api"

/// 阶段化 rules 早退、幂等 return when 与并行强弱混排的退款编排
@title("安全退款编排")
flow safe_refund_exit {
  inputs {
    order_id: string
    reason: string
  }

  fetch order = oms.order.detail {
    with { id: input.order_id }
    timeout_ms: 1500
    on_error: null
  }

  rules {
    order_exists: {
      check: order != null
      message: "未找到订单 " + input.order_id
    }
  }

  return when order.status == "refunded" {
    order_id: order.id
    status: "already_refunded"
    refund_no: order.last_refund_no ?? "RF-HIST"
    carrier: "N/A"
  }

  parallel {
    timeout_ms: 2000
    fetch payment  = oms.pay.detail { with { order_id: order.id } }
    fetch shipment = oms.ship.track { with { order_id: order.id }, timeout_ms: 800, on_error: null }
  }

  rules {
    settled_only: {
      check: payment.status == "settled"
      message: "支付单尚未结算，无法主动退款"
    }
    not_delivered: {
      check: (shipment?.status ?? "none") != "delivered"
      message: "已签收订单需走退货退款流程"
    }
  }

  commit {
    call: oms.refund.submit
    with {
      order_id: order.id
      tx_id: payment.tx_id
      amount_fen: payment.amount_fen
      reason: input.reason
    }
  }

  output {
    order_id: order.id
    status: "refund_submitted"
    refund_no: commit.output.refund_no
    carrier: shipment?.carrier ?? "暂未揽收"
  }
}
```

---

## 范例 8：BI 图表数据转换（时间轴补零 `date_range` + 窗口 `window` + 多键 `group_by` + `index_by` 多系列矩阵 + `percentile`）

**场景**：构造连续日期骨架对无成交日自动补 0 → 用 `window` 一次算出排名、累计 GMV、3 日移动均线与日环比差值 → 用多键 `group_by day, channel` + `index_by` 构造 ECharts 多系列堆叠图矩阵，并计算履约耗时 P95 分位数。

```flowlang-api:bi_dashboard.api
connector bi {
  protocol: http
}

type ChannelOrder {
  id: string
  created_at: string
  channel: string
  amount_fen: int
  fulfill_ms: int
}

endpoint bi.orders.range {
  connector: bi
  effect: read
  method: GET
  path: "/bi/orders"
  input {
    start_day: string
    end_day: string
  }
  output: list<ChannelOrder>
}
```

```flowlang-flow:sales_bi_charts.flow
import bi from "./bi_dashboard.api"

/// 生成时间轴补零趋势线、累计/均线/环比及分渠道多系列矩阵
@title("经营趋势与分渠道看板")
flow sales_bi_charts {
  inputs {
    start_day: string = "2026-12-01"
    end_day: string = "2026-12-07"
  }

  fetch orders = bi.orders.range {
    with { start_day: input.start_day, end_day: input.end_day }
  }

  let day_axis = date_range(input.start_day, input.end_day, "day")
  let day_rows = day_axis.map(d, { day: d })

  view daily_agg = orders {
    derive { day: date_format(created_at, "YYYY-MM-DD") }
    group_by day {
      sales_fen: sum(group.map(o, o.amount_fen))
      order_cnt: size(group)
    }
  }

  view trend_series = day_rows {
    attach daily_agg on day == day as hit
    derive {
      sales_fen: hit?.sales_fen ?? 0
      order_cnt: hit?.order_cnt ?? 0
    }
    window {
      seq: row_index + 1
      cum_sales_fen: running_sum(sales_fen)
      ma3_sales_fen: round(moving_avg(sales_fen, 3), 2)
      day_diff_fen: prev != null ? sales_fen - prev.sales_fen : 0
    }
    select {
      day: day
      seq: seq
      sales_fen: sales_fen
      cum_sales_fen: cum_sales_fen
      ma3_sales_fen: ma3_sales_fen
      day_diff_fen: day_diff_fen
    }
  }

  view by_day_channel = orders {
    derive { day: date_format(created_at, "YYYY-MM-DD") }
    group_by day, channel {
      bucket_id: day + "|" + channel
      sales_fen: sum(group.map(o, o.amount_fen))
    }
    sort day asc, channel asc
  }

  let channels = unique(by_day_channel.map(r, r.channel))
  let cell_index = index_by(by_day_channel, "bucket_id")

  output {
    xAxis: day_axis
    trend: trend_series
    channel_series: channels.map(ch, {
      name: ch,
      data: day_axis.map(d, get(cell_index, d + "|" + ch, null)?.sales_fen ?? 0)
    })
    p95_fulfill_ms: round(percentile(orders.map(o, o.fulfill_ms), 95) ?? 0, 2)
  }
}
```



