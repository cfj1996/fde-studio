# 商家退货退款（mall.orders.return-goods）

## 业务规则
1. **区分场景**：仅退款不寄回商品请走 `mall.orders.refund`；需要买家寄回商品（退货退款或退货换货）走本模块 `mall.orders.return-goods`。
2. **前置核查（承上）**：必须先通过 `mall.orders.detail` 确认 `order_no` 与 `suborder_id`，并通过 `mall.orders.refund-options` 获取最大可退金额 `max_amount` 与原因字典。
3. **条件表单与空值保护**：仅当选择“退货并退款（`return_and_refund`）”时展示退款金额输入框且上限绑定 `max_amount`；若 `max_amount` 为 `null`，必须阻断提交并提示人工核查。
4. **两阶段审批与回读**：调用 `stage` 生成 `change_id` 与托管确认页，由真人在界面点击确认后带 `Idempotency-Key` 落库，并强制经 `mall.orders.after-sale-detail` 回读新售后单号。
