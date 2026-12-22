---
id: mall.orders.refund
keywords: [退款, 退钱, 部分退款, 全额退款, 主动退款, 订单退款]
upstream:
  - mall.orders.detail
  - mall.orders.refund-options
downstream:
  - mall.orders.after-sale-detail
  - finance.transactions
---

# 商家主动退款（mall.orders.refund）

## 业务规则
1. **前置核查（承上）**：必须先通过 `mall.orders.detail` 确认 `order_no` 与 `suborder_id`，并通过 `mall.orders.refund-options` 获取最大可退金额 `max_amount` 与原因字典。
2. **固定表单收集**：缺少退款方式或金额时，按 `ui-spec.json` 展示“全款 / 部分退款”单选框；仅选择“部分退款”时才要求输入退款金额，且不可超过 `max_amount`。
3. **空值保护**：若上游返回的 `max_amount` 为 `null`，说明未核实，必须阻断提交并提示人工核查。
4. **两阶段审批与回读**：调用 `stage_mutation` 生成 `change_id` 与托管确认卡；真人点击确认后直连落库并强制经 `mall.orders.after-sale-detail` 回读新售后单号。超时状态记为 `uncertain`，只回读不重试。
5. **后续衔接（启下）**：退款完成后，推荐查看售后单详情；若本机同时安装了财务包且有权，可衔接查询 `finance.transactions`。
