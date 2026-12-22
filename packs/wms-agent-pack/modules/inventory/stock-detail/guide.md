# 仓库库存详情与调账上限查询（wms.inventory.stock-detail）

根据唯一 `sku_code` 与当前绑定的 `warehouse_id` 查询商品可用库存（`available_qty`）、锁定库存（`locked_qty`）、服务端计算的最大允许调账量（`max_adjust_delta`）及合法调账原因字典（`adjust_reasons`）。

- 若 `available_qty` 或 `max_adjust_delta` 返回 `null`，表示当前仓库处于盘点未核实状态，严禁将其视作 `0` 提交调账。
- 作为 `wms.inventory.adjust` 库存调账的前置核对入口。
