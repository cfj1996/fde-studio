# FlowLang

FlowLang 是一套面向多协议企业 API 的**纯声明式编排与极简纯表达式语言及引擎**（非图灵完备、零脚本、零引号代码字符串、编译期静态可还原 `ExecutionPlan` 与 RFC 8785 JCS 闭包摘要）。

## 目录结构（面向多生态独立拆分）

- `spec/`：语言无关唯一真源（`ir.schema.json`、`plan.schema.json`、`protocol.schema.json` 与黑盒一致性测试夹具 `conformance/`）
- `go/`：独立 Go 参考实现（`module github.com/cfj1996/flowlang`，零第三方依赖，支持原生 Go 与 `GOOS=wasip1/js GOARCH=wasm` 编译）
- `rust/`：预留 Rust 原生实现或 WASM/FFI 绑定入口
- `node/`：预留 Node / TypeScript SDK 入口（优先经 WASM 零重写复用核心引擎）

## 快速验证

```bash
cd go && go test -race -count=1 ./...
cd go && GOOS=wasip1 GOARCH=wasm go build ./...
```
