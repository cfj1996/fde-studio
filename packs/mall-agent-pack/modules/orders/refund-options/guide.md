# 可退金额与原因字典查询（mall.orders.refund-options）

在商家发起主动退款前，必须先读取该子单的真实可退上限（`max_amount`）、当前可退数量、原因字典（`reasons`）及是否支持退运费。
- 返回 `max_amount: null` 表示未核实，禁止按 0 元或全额直接提交。
