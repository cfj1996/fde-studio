# FlowLang

FlowLang 是一套面向多协议企业 API 的**纯声明式编排与极简纯表达式语言及引擎**（非图灵完备、零脚本、零引号代码字符串、编译期静态可还原 `ExecutionPlan` 与 RFC 8785 JCS 闭包摘要）。

## 目录结构（面向多生态独立拆分）

- `docs/`：面向人类与 AI Agent 的权威语言文档（所有范例代码块均纳入 `go test` 防止漂移）
  - [`docs/syntax.md`](./docs/syntax.md)：完整 `.api` / `.flow` / 纯表达式语法与常见幻觉反例表
  - [`docs/builtins-and-errors.md`](./docs/builtins-and-errors.md)：内建纯函数签名、诊断错误码与自愈修复表
  - [`docs/recipes.md`](./docs/recipes.md)：可直接复用的黄金场景范例集
- `spec/`：语言无关唯一真源（`ir.schema.json`、`plan.schema.json`、`protocol.schema.json`、`llm-system-prompt.md` 与黑盒一致性测试夹具 `conformance/`）
- `go/`：独立 Go 参考实现（`module github.com/cfj1996/flowlang`，零第三方依赖，含 `cmd/flowlang` CLI，支持原生 Go 与 `GOOS=wasip1/js GOARCH=wasm` 编译）
- `rust/`：预留 Rust 原生实现或 WASM/FFI 绑定入口
- `node/`：预留 Node / TypeScript SDK 入口（优先经 WASM 零重写复用核心引擎）

## 快速校验与 CLI

```bash
# 运行全部单测与文档范例防漂移检查
cd go && go test -race -count=1 ./...

# WASM 构建验证
cd go && GOOS=wasip1 GOARCH=wasm go build ./...

# 使用内置 CLI 校验 .api / .flow / 纯表达式
cd go && go run ./cmd/flowlang check path/to/orders.flow
cd go && go run ./cmd/flowlang plan path/to/orders.flow
cd go && go run ./cmd/flowlang eval --expr 'items.all(i, i.price > 0)' --env '{"items":"list<{price:int}>"}' --vars '{"items":[{"price":10}]}' --expected bool
```
