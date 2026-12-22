# 订单详情查询（mall.orders.detail）

根据唯一 `order_no` 查询主订单与子商品行（`suborder_id`）、实付金额、运费与当前售后状态。
作为退款等下游操作的前置核对入口。
