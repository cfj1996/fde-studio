# Feature Specification: 商业化计费、定价、赠送、对公下单与客户用量闭环（012）

**Feature Branch**: `012-commercial-billing`  
**Created**: 2026-12-31  
**Status**: Approved (Phase 1 MVP — 无第三方在线支付通道，采用对公转账回单 + Ops 确认入账)

---

## 1. 限界上下文与边界

- **唯一资金真相源（SSOT）**：`platform-ops`（数据库 `fde_ops`）。
- **物理分库铁律**：`hub`（`fde_hub`）严禁直连 `fde_ops` 或保存本地余额副本，所有账务查询与下单均经 **双向 HMAC 签名** 代理至 `platform-ops`。
- **成本黑盒铁律**：Hub 客户侧与 Studio/Agent 消耗端只能看到语义场景、零售价、本金/赠金余额与用量归因，严禁暴露上游厂商、具体模型名与采购底价。

## 2. 已拍板核心口径

- **D1 计价与账本精度**：客户侧直显 **人民币元（¥）**，底层全账本采用整数微元 **`BIGINT`（`1 CNY = 1,000,000 micros`）**，禁止浮点算账；汇率缺失时返回明确错误，禁止静默按 `1.0` 折算。
- **D2 `byo_key` 租户计费**：`byo_key` 租户免扣平台余额，仍记录用量供企业审计，且不计入平台毛利统计。
- **D3 对公临时授信**：Ops 支持为大客户配置临时授信额度（`credit_limit_micros` + `credit_expires_at`），授信期内余额可用至 `-credit_limit_micros`，到期立即熔断。
- **D4 赠送与冲正**：支持新租户审核通过自动发体验金（默认 ¥50 / 30 天，Ops 可配）+ Ops 手动定向赠金 + 财务反向冲正/退款；扣减顺序严格遵循 **临期赠金 → 长期赠金 → 购买本金**，赠金不开票不提现。
- **D5 购买入账（本期不接在线支付）**：Hub 客户选套餐 SKU 提交订单并填写对公转账凭证/备注（`pending_review`），由 Ops 财务审核确认到账后原子写入 `credit_grants` + `ledger_entries`；**绝不允许 Hub 前端或代理接口直接修改余额**。

## 3. 核心数据模型（`fde_ops`）

1. `retail_pricing_rules`：按 `scene_code` 的 CNY 零售单价（微元/百万 Token 或单位价）+ 加价倍率 + 生效时间。
2. `billing_packages`：官方套餐 SKU（`code`、`title`、`price_fen`、`grant_micros`、`bonus_micros`、`valid_days`、`status`）。
3. `credit_grants`：额度批次池（`source: onboarding_gift | manual_gift | package_purchase | adjustment`、`initial_micros`、`remaining_micros >= 0`、`priority`、`expires_at`、`invoiceable`）。
4. `billing_orders`：客户套餐订单（`order_id`、`tenant_id`、`package_id`、`amount_fen`、`grant_micros`、`status: pending_review | paid | rejected | cancelled`、`transfer_voucher`、`reviewed_by`、`idempotency_key`）。
5. `ledger_entries`：严格 Append-Only 不可变流水表（DB `BEFORE UPDATE OR DELETE` 触发器防篡改），按 `(tenant_id, request_id, entry_type)` 幂等。
6. `tenant_billing_accounts`：租户账务控制面配置（`billing_mode: commercial | internal | test`、`credit_limit_micros`、`credit_expires_at`、`overdraft_micros`、`daily_alert_micros`、`actor_daily_limit_micros`）。
7. `usage_records` 增量归因列：`request_id`、`scene_code`、`fde_user_id`、`actor_name`、`pack_id`、`client_app`、`cost_cny_micros`、`retail_cost_micros`、`fx_rate_snapshot_micros`、`ledger_entry_id`。

## 4. BDD 验收场景

1. **B1 汇率与微元精度**：`Given` USD 采购价与 7.20 汇率 `When` 计算成本与零售价 `Then` 输出精确 `BIGINT` 微元；`When` 非 CNY 且汇率 `<= 0` `Then` 返回明确错误（禁止静默回退 `1.0`）。
2. **B2 批次优先级与并发扣费**：`Given` 租户有 7 天到期赠金 ¥10 与永久购买本金 ¥100 `When` 消费 ¥15 `Then` 先扣空 ¥10 临期赠金再扣 ¥5 本金，重复提交同一 `request_id` 幂等不重扣。
3. **B3 余额不足 402 拦截与临时授信**：`Given` 商业租户余额为 0 且无授信 `When` 调 `/v1/chat/completions` `Then` 调上游前直接返回 `402 INSUFFICIENT_BALANCE`；`When` Ops 开通 ¥200 未过期临时授信 `Then` 允许正常调用并记录透支，充值后优先平负。
4. **B4 订单对公审核原子入账**：`Given` Hub 客户通过双向 HMAC 下单购买套餐 `Then` 仅生成 `pending_review` 订单且余额不变；`When` Ops 财务审核通过 `Then` 原子生成 `credit_grants` 与 `ledger_entries`，重复审核幂等不重复入账。
5. **B5 归因与成本零泄漏**：`Given` Hub `llm_proxy` 透传 `X-FDE-User-ID` / `X-Pack-ID` `When` 客户在 Hub 查多维用量与明细 `Then` 精确展示按员工/场景/包消耗的 CNY 售价，且响应中绝不含上游厂商/采购底价。
