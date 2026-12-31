# FlowLang v1 平台扩展函数与共享函数库指南（Extensions）

FlowLang 提供两种**零引号代码字符串**的扩展方式（当前 v1 以 Go 为核心实现，并通过语言无关的 `FuncManifest` JSON Schema 与 Protocol `extern_funcs` 预留跨平台扩展口子）：

1. **宿主平台原生方法（`FuncManifest` + `FuncRegistry`）**：用于加密/脱敏（如用户姓名加密、银行卡加密、KMS/SM4）、专有财务/编号算法等必须留在应用宿主层的能力。
2. **原生 `.fn` 共享函数库**：用于多个 `.flow` 复用的纯 FlowLang 公式（如 `vip_price_99`、`fen_to_yuan`）。

---

## 1. 宿主平台原生方法（推荐用于加密、KMS、专有算法）

### 1.1 语言无关元数据契约（`FuncManifest`，预留跨平台口子）

契约 Schema 位于 [`spec/func-manifest.schema.json`](../spec/func-manifest.schema.json)。无论当前 Go 宿主还是未来扩展的 TS / Rust / WASM 宿主，均通过同一份纯 JSON 清单向编译器、CLI 与 Studio 声明平台扩展方法的签名与版本：

```json
[
  {
    "name": "encrypt_name",
    "doc": "使用平台 KMS/SM4 加密用户姓名",
    "params": ["string?"],
    "return": "string",
    "clears_taint": true,
    "cost": 5,
    "version": "1.0.0",
    "deterministic": false
  },
  {
    "name": "encrypt_bank_card",
    "doc": "使用平台 KMS/SM4 加密银行卡号",
    "params": ["string?"],
    "return": "string",
    "clears_taint": true,
    "cost": 5,
    "version": "1.0.0"
  }
]
```

**关键安全机制**：
- **禁止覆盖核心内建**：与 FlowLang 56 个核心内建函数同名的注册会被 `FuncRegistry.Register` 直接拒绝。
- **污点自动清除**：声明 `clears_taint: true` 后，传入 `@pii` / `@confidential` 字段并输出其返回值时，静态污点检查自动放行。
- **审批防篡改（IR 闭包固化）**：Flow 调用到的平台函数，其 `{name, params, return, clears_taint, version}` 会自动写入 JCS FlowIR 闭包并参与 `IRDigest` 计算；平台函数升级版本号时会改变摘要。

### 1.2 Go 宿主注册与使用

```go
reg := flowlang.NewFuncRegistry()
reg.MustRegister(flowlang.FuncManifest{
    Name:        "encrypt_bank_card",
    Doc:         "使用平台 KMS 加密银行卡号",
    Params:      []string{"string?"},
    Return:      "string",
    ClearsTaint: true,
    Version:     "1.0.0",
}, func(ctx *flowlang.EvalContext, args []flowlang.Value) (flowlang.Value, error) {
    if args[0].IsNull() {
        return flowlang.StringValue(""), nil
    }
    cipher, err := myKMS.Encrypt(args[0].Str)
    if err != nil {
        return flowlang.NullValue(), err
    }
    return flowlang.StringValue(cipher), nil
})

// 编译与运行时传入同一个 reg
compiled, diags := flowlang.CompileFlow("export.flow", src, flowlang.CheckOptions{
    SourceLoader: loader,
    Builtins:     reg,
})
rt, _ := flowlang.NewRuntime(flowlang.RuntimeConfig{
    Transport: transport,
    Builtins:  reg,
})
res, err := rt.Run(ctx, compiled, req)
```

### 1.3 CLI / Studio / Protocol 离线静态校验

宿主通过 `reg.ManifestJSON()` 导出一次 `platform-funcs.json` 后，CLI、Studio 和 Agent 无需启动业务后端即可完整校验 `.flow`：

```bash
# CLI 静态检查
(cd flowlang/go && go run ./cmd/flowlang check --extern-funcs platform-funcs.json export.flow)

# Protocol JSON（Studio / WASM / TS / Rust 通用）
# 在 params 中携带 "extern_funcs": [ ...FuncManifest... ]
```

---

## 2. 原生 `.fn` 共享函数库（纯声明式复用）

当多个 `.flow` 需要共用纯表达式公式（无需宿主密钥或原生代码）时，直接抽到 `.fn` 文件并在 `.flow` 中 `import`：

```text
// pricing.fn
/// 按折扣计算并抹零为 .99 心理价
fn vip_price_99(fen: int, rate: decimal) -> decimal = decimal(floor(fen / 100 * rate)) + 0.99
```

```text
// vip_catalog.flow
import shop from "./shop.api"
import pricing from "./pricing.fn"

/// 使用共享 .fn 库计算会员心理价
flow vip_catalog {
  inputs { rate: decimal = 0.85 }
  fetch skus = shop.skus.list { with {} }
  output skus {
    derive { vip_yuan: vip_price_99(price_fen, input.rate) }
  }
}
```

- 可用 `flowlang check pricing.fn` 单独检查 `.fn` 语法。
- `.fn` 中的函数在编译期自动合并进 `CompiledFlow` 的 JCS IR 闭包，运行期 `LoadCompiledIR` 无需再次读取 `.fn` 源文件。
