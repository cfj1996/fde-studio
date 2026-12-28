# 本机 Codex 最小 Demo（mall-agent-pack，支持真实测试环境直连 + 本地 Mock）

零数据库、零远程部署、零外部 npm 依赖（直接运行于本机 Node 22+ 原生 TypeScript），随 Codex 会话存活的单个 stdio MCP 进程 + `127.0.0.1` 自动空闲端口 375px 托管确认页。

## 运行模式
- **`live` 真实直连模式**（配置了 `MALL_TOKEN` 与 `MALL_SJID` 即自动启用）：直连测试环境真实接口（默认 `https://testbk.jubaozan.cn/micro`）：
  1. `mall.orders.after-sale-list` → `POST /micro/mall-extend/refund/pageQuery`
  2. `mall.orders.detail` → `GET /micro/order/admin/order/detailInfo/{tid}`
  3. `mall.orders.refund-options` → `GET /micro/order/merchant/queryRefund?tid={tid}&oid={oid}`
  4. `mall.orders.refund`（仅限 375px 托管页真人点击确认触发）→ `POST /micro/mall-extend/merchant/refund`
  5. `mall.orders.after-sale-detail`（强制回读）→ `GET /micro/mall-extend/refund/combine/getByRefundId?refundId={id}`
- **`mock` 本地内存模式**（未配置 `MALL_TOKEN` 或显式设置 `MALL_DEMO_MODE=mock`）：使用纯内存模拟数据，支持离线验收与自动化单测。

> 安全红线：
> - 绝不向模型暴露任何确认/执行退款工具，仅暴露 `discover_module`、`read_module`、`stage_mutation`、`get_change_status` 4 个工具；
> - `x-c3-token` 仅通过本机 Codex MCP 环境变量传入，**严禁写入 Git 仓库文件**；
> - 真实接口返回的明文手机号/地址在返回给模型前由本机运行时强制脱敏（如 `138****8000`）；
> - `maxRefundMoney: null` 强制阻断提交（`null ≠ 0`），单次确认令牌防重放、零 Cookie。

---

## 本机 Codex 快速接入

### 方式 A：接入真实测试环境（`live` 模式）
```bash
codex mcp remove mall-agent-pack-demo || true
codex mcp add mall-agent-pack-demo \
  --env MALL_API_BASE_URL=https://testbk.jubaozan.cn/micro \
  --env MALL_SJID=9601 \
  --env MALL_TOKEN='<你的临时 x-c3-token>' \
  -- node /Users/cfj/personal/fde-studio/packs/mall-agent-pack/adapters/mcp/src/server.ts
```

可选环境变量：
- `MALL_USERNAME`：操作人账号（默认自动从 `x-c3-token` 的 JWT `userKey` 解析）
- `MALL_DEMO_SITE_NAME`：当前商家展示名（默认 `商家 <MALL_SJID>（测试环境）`）
- `MALL_STORE_ID`：可选锁定单个子门店 ID（开启后跨门店请求将被拦截）
- `MALL_DEMO_DRY_RUN=1`：可选演练开关（点击「确认退款」时只跑完整校验而不向后端发起真实退款）

### 方式 B：纯内存离线模式（`mock` 模式）
```bash
codex mcp add mall-agent-pack-demo \
  --env MALL_DEMO_MODE=mock \
  -- node /Users/cfj/personal/fde-studio/packs/mall-agent-pack/adapters/mcp/src/server.ts
```

### 挂载 Skill
```bash
mkdir -p ~/.codex/skills/mall-agent-pack
ln -sf /Users/cfj/personal/fde-studio/packs/mall-agent-pack/adapters/skill/SKILL.md \
  ~/.codex/skills/mall-agent-pack/SKILL.md
```

---

## 本地自动化验收命令
```bash
# 离线 mock 全链路 E2E（含 4 工具白名单、脱敏、截断、跨店拦截、确认回读、防重放、ORD-NULL-001 阻断）
node --test /Users/cfj/personal/fde-studio/packs/mall-agent-pack/adapters/mcp/test/demo.test.ts

# 可选：带临时 token 运行 live 模式只读联调验证（绝不触发真实写入）
MALL_SJID=9601 MALL_TOKEN='<token>' node --test /Users/cfj/personal/fde-studio/packs/mall-agent-pack/adapters/mcp/test/demo.test.ts
```
