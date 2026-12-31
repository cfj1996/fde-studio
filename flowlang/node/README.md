# FlowLang Node / TypeScript SDK (Reserved for v2)

本目录预留用于 FlowLang 的 Node.js / TypeScript / 浏览器 SDK。

- **短期零重写路径**：直接加载由 `../go/` 编译产出的 `wasip1`/`js` WASM 模块，通过 `HandleProtocolJSON`（见 `../spec/protocol.schema.json`）消费精准 `utf16_col` 诊断、执行计划与单句求值；
- **远期原生路径**：以 `../spec/conformance/**` 黄金测试集为唯一验收裁判保证 100% 行为等价。
