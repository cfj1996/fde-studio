# Quickstart Validation Guide: 证据驱动的能力编译、真机验真与混合治理

**Feature**: `006-evidence-driven-ir-compiler`  
**References**: [spec.md](./spec.md) · [data-model.md](./data-model.md) · [tauri-ipc.md](./contracts/tauri-ipc.md) · [cap-v1-protocol.md](./contracts/cap-v1-protocol.md)

---

## 1. 前置环境

```bash
# 启动本地 PostgreSQL (127.0.0.1:5433) 与 Redis
docker compose up -d postgres redis
docker compose ps
```

---

## 2. 分层自动化验证清单（Definition of Done）

### 2.1 Rust 编译引擎与 7 道发布门禁（覆盖 US1 / US2 / US3）
```bash
cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test
```
验证重点：
- `har_curl` 白名单导入测试：含 `Cookie` / `Authorization` / `x-c3-token` / 手机号的 HAR 样本落盘后零敏感值命中；
- `capability_assembler` 边界测试：超大规模索引下轮次 ≤ 8、上下文 ≤ 16k tokens、产出可执行 `capabilities/*.yaml`；
- `invalidation` Salsa Early Cutoff 测试：仅改注释零失效；改契约必填字段仅精准失效目标能力为 `stale`；
- `guard` 铁闸测试：裸 IP、非白名单域名、302 跨域写跳转、伪装 `query` 的 POST 100% 拦截；
- `gates` 7 门禁测试：未 `runtime_validated`、存在 `upstream_stale` 或残留源码路径/采集词 100% 阻断打包。

### 2.2 Go Hub 多租户隔离、双引擎与 CAP v1 协议（覆盖 US4）
```bash
cd hub && go test ./...
```
验证重点：
- 全栈 `(tenant_id, env)` 隔离单测与 PG 集成测试（`127.0.0.1:5433` 幂等执行 `postgres_schema.sql` 建表与列补齐）；
- 声明式 `DeclarativeExecutor` 与 `MCPProxyExecutor` 同穿 `governance_middleware` 的权限/熔断/DLP 一致性测试；
- CAP v1 完整闭环：`Prepare` → `hub.change.get` 校验 `review.digest` → 篡改摘要/陈旧 `snapshot_hash` 拦截 → 受控 `revision` 触发 CEL 校验 → 超时锁对象 `manual_review` → `/reconcile` 只读恢复；
- 安全红线测试：未认证（401）、跨租户 IDOR（404）、`:approve` 打 `/mcp`（403）、`pe` 递增即时吊销（401）。

### 2.3 Studio 分层工作台前端（覆盖 US5）
```bash
cd studio && npm test && npm run build
```
验证重点：
- `SourcesDrawer` 与 `CapabilityWorkbench` 不再渲染旧 3 套全量推图按钮及无证据手动点亮按钮；
- L1 策略积木 ⇄ L2 YAML/CEL 双向无损同步测试；
- `OperationCatalogPane` 2,000+ 接口虚拟列表与 `PixiMapCanvas` 仅渲染已立项对象/能力测试；
- TypeScript 编译与生产包构建零错误。

### 2.4 代码模块化行数门禁（全仓必检）
```bash
bash scripts/check-file-size.sh --changed
```
预期：全部新增与改动文件严格满足 TS/TSX ≤ 400 行、Rust ≤ 500 行、Go ≤ 500 行，退出码为 0。
