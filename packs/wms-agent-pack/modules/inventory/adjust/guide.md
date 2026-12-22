---
id: wms.inventory.adjust
keywords: [库存调账, 盘盈盘亏, 调整库存, 库存增减]
upstream:
  - wms.inventory.stock-detail
downstream:
  - wms.inventory.adjust-log
---

# 仓库库存调账（wms.inventory.adjust）

## 业务规则
1. **前置核查（承上）**：必须先通过 `wms.inventory.stock-detail` 查询目标 `sku_code` 与 `warehouse_id` 的实时可用库存、最大可调量 `max_adjust_delta` 与合法原因字典 `adjust_reasons`。
2. **固定表单收集**：按 `ui-spec.json` 展示 `SeseForm` 收集调账方向（`increase` / `decrease`）、调账数量（不可超过服务端 `max_adjust_delta`）与调账原因。
3. **空值保护**：若上游返回的 `max_adjust_delta` 为 `null`，说明盘点未核实，必须阻断提交并提示人工盘点确认。
4. **两阶段审批与回读**：调用 `stage_mutation` 生成 `change_id` 与托管审批卡；仓管真人确认后执行调账并强制经 `wms.inventory.adjust-log` 回读 `adjust_id`、`final_qty` 与 `adjust_status`。
5. **后续衔接（启下）**：调账完成后引导查看 `wms.inventory.adjust-log` 确认最终库存与审计记录。
