# 订单与售后域规则（mall.orders）

- 区分“同意买家已发起的退款”与“商家主动新建退款”，必须以唯一订单号（`order_no`）与子单号（`suborder_id`）关联。
- 查询多笔订单必须保留分页游标与 `total_count / truncated` 标记，不得将截断首屏当成全量总数。
