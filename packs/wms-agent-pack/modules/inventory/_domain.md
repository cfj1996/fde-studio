# 库存管理域规则（wms.inventory）

- 库存查询与调账必须以唯一商品编码（`sku_code`）与仓库编号（`warehouse_id`）联合定位，区分可用库存（`available_qty`）与锁定库存（`locked_qty`）。
- 调账前必须先通过 `wms.inventory.stock-detail` 获取服务端计算的本次最大可调数量（`max_adjust_delta`）与合法原因字典（`adjust_reasons`），不得由前端或模型自行推算上限。
- 调账落库后必须经 `wms.inventory.adjust-log` 回读最终库存（`final_qty`）与调账状态（`adjust_status`）作为事实真值展示。
