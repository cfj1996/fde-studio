# Quickstart Validation Guide: FlowLang v1

**Feature**: `010-flowlang-declarative-engine` | **Directory**: `flowlang/`（独立可拆分多语言结构）

本指南定义验证 FlowLang v1 交付质量与跨生态可拆分性的最小可复现检查命令与 4 组端到端验收场景（不依赖 PostgreSQL / Redis / 外部网络 / `hub`）。

---

## 1. 前置条件

- Go 1.25+
- 仓库根目录：`/home/antigravity/cfj1996/fde-studio`

---

## 2. 自动化测试、跨平台 WASM 与门禁命令

```bash
# 1. 运行 FlowLang 全量单测、E2E、红队安全测试与跨语言 Conformance 夹具（开启竞态检测）
cd flowlang/go && go test -race -count=1 -v ./...

# 2. 验证零系统调用耦合与跨生态 WASM 可编译性（供未来 Node/Browser/Rust Wasmtime 桥接）
cd flowlang/go && GOOS=wasip1 GOARCH=wasm go build ./...

# 3. 运行 10,000 行订单 × 500 门店 Hash Join 性能基准测试（校验 SC-004 < 100ms）
cd flowlang/go && go test -run '^$' -bench BenchmarkAttachOrdersStores -benchmem ./...

# 4. 校验文件模块化行数红线（所有非测试 .go 文件 ≤ 500 行）
bash scripts/check-file-size.sh flowlang/go
```

---

## 3. 核心验收场景对照

| 场景编号 | 验证目标 | 关键断言 |
| :--- | :--- | :--- |
| **QS-1 订单门店分页去重攒批关联** | 覆盖 US1 + SC-001 + SC-004 | 多页订单含重复与 `null` `store_id` → 自动去空去重攒批并发查门店 → `attach` 挂载 `store` → 精确金额 `fen / 100` → `omit` 清除 `@confidential` 与 `@pii` → 复合 `output` 返回 `{ items, total, pages, truncated }` |
| **QS-2 发布前静态门禁与闭包摘要** | 覆盖 US2 + SC-002 + SC-003 | 拦截语法错、`T? -> T` 可空越界、DAG/`fn` 环、读调写接口、缺 `max_pages`/`max_batches`、未注册注解、`@pii` 经 `fn` 绕过；仅改 `//`/`///` 摘要不变，改 `.api` 敏感标注或 `effect` 摘要必变 |
| **QS-3 写流程全量规则 + DryRun + CommitGate** | 覆盖 US3 + SC-005 | 多条 `rules` 同时违规一次性返回全量列表且写调用 = 0；`DryRun` 硬保证写调用 = 0 并返回预览；无门禁/门禁拒绝 fail-closed 写调用 = 0；放行后先落 `AuditSink` 再写提交 |
| **QS-4 独立纯表达式、跨语言协议与红队** | 覆盖 US4 + US5 + FR-020 + SC-005 + SC-006 | `CompileExpr`/`EvalExpr` 并发安全求值；`10 / 3` 按配置 `HalfUp`/`HalfEven` 确定性舍入；64 位大整数保真；菱形 `fn`/内存炸弹/路径穿越/单批失败拦截；`flowlang/spec/conformance/**` 全绿；WASM 目标零错编译 |

详见完整契约：[grammar-ebnf.md](./contracts/grammar-ebnf.md)、[go-api-and-spi.md](./contracts/go-api-and-spi.md) 与 [data-model.md](./data-model.md)。
