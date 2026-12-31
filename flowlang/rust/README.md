# FlowLang Rust Implementation (Reserved for v2)

本目录预留用于 FlowLang 的 Rust 原生实现或 WASM (`wasmtime`/`wasmer`) 绑定。

任何实现均以 `../spec/{ir,plan,protocol}.schema.json` 为唯一契约，并必须通过 `../spec/conformance/**` 全量跨语言黑盒一致性测试集（含 UTF-8 字节偏移、`Decimal` 字符串精度与 RFC 8785 JCS 闭包摘要逐比特一致）。
