# 库存调账流水与回读查询（wms.inventory.adjust-log）

根据调账单号（`adjust_id`）与当前仓库编号（`warehouse_id`）回读调账最终库存（`final_qty`）、调账状态（`adjust_status`）及操作人脱敏联系方式（`operator_phone`）。

- 作为 `wms.inventory.adjust` 落库后的强制事实回读入口。
- `operator_phone` 属于 PII 字段，由服务端自动脱敏后返回。
