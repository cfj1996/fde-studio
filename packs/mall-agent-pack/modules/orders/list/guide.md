# 订单列表查询（mall.orders.list）

## 业务规则
1. **门店强绑定**：查询必须传入明确的 `site_id`，禁止跨店查询。
2. **分页防爆**：`page_size` 上限为 `20`。返回结果包含 `total_count`、`returned_count` 与 `truncated`；当 `truncated === true` 时，**严禁将当前页条数说成总订单数**，必须如实说明总数并提示可翻页或打开托管列表页查看全量。
3. **PII 脱敏**：`buyer_phone`、`receiver_mobile`、`receiver_address` 由服务端脱敏后返回，禁止要求用户或接口绕过脱敏。
4. **后续衔接（启下）**：查到目标订单后，可衔接 `mall.orders.detail` 查看子单明细，或发起 `mall.orders.refund`（仅退款）、`mall.orders.return-goods`（退货退款）。
