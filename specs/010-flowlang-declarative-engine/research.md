# Phase 0 Research: 声明式编排与极简纯表达式引擎（FlowLang v1）

**Feature**: `010-flowlang-declarative-engine` | **Date**: 2026-12-31

## 1. 核心技术路线决策

### Decision 1: 零第三方依赖、从零构建纯净 Go 内核（放弃 Fork 或依赖 `cel-go`）
- **Decision**: 在 `hub/pkg/flowlang` 中仅使用 Go 1.25 标准库从零实现词法/语法解析器、静态类型与安全检查器、规范化 `FlowIR`（RFC 8785 JCS）与有界并发运行时。
- **Rationale**:
  1. 实际业务编排仅需 CEL 约 20% 纯表达式能力，完全无需承担 `cel-go`（约 5.1 万行）背负的 Protobuf 反射、ANTLR4 运行时与历史兼容包袱；
  2. 原生掌握统一 AST 可一步实现精准 `File:Line:Col` 诊断、原生精确十进制运算（无 `float64` 混算坑）、TS 风格严格可空检查与 4 类缩窄、敏感字段 `@pii`/`@confidential` 穿透污点追踪与跨文件 Closure 摘要；
  3. 仅依赖 Go 标准库使 `hub/pkg/flowlang` 具备极致的独立性与可移植性，未来可零改代码抽离为独立通用开源库，且不被仓库历史代码（`internal/pipeline`、`internal/celengine` 或 `pkg/bizpack`）裹挟。
- **Alternatives Considered**:
  - *Fork 二开 `cel-go` 注入异步 I/O*：否决。`cel-go` 求值器同步无 `context.Context`，且在表达式层混入 I/O 会直接摧毁静态 `ExecutionPlan` 还原与逐条审核。
  - *自研轻量管道 Parser + 复用原生 `cel-go` 求值*：否决。仍保留 `cel-go` 数值精度与 Protobuf 包袱，且难以实现跨 `fn` / `derive` 的细粒度敏感字段污点血缘分析。

### Decision 2: 两层解耦语法架构（LL(1) 声明块 + Pratt 纯表达式）
- **Decision**: 参考 `hashicorp/hcl/v2` 与 `expr-lang/expr` 的成熟分层：外层 `.api` / `.flow` 声明块与 9 个闭合数据变换子语句采用确定性 LL(1) 递归下降解析；内层 20% 纯表达式子集采用标准 Pratt Parser 解析。
- **Rationale**:
  1. 彻底杜绝“YAML 字符串里写代码/写 lambda”的转义地狱与命令式脚本倾向；
  2. 闭合子语句（如 `attach stores on store_id == id as store`）直接暴露结构化连接键，使编译期字段校验与运行期 $O(N+M)$ Hash Join 自动成为必然；
  3. 词法与解析代码量小（约 1,400 行拆为 4 个独立文件），无外部代码生成器依赖，错误定位精确到任意字符区间。
- **Alternatives Considered**:
  - *YAML 外壳 + 字符串表达式*：否决。引号转义与行号偏移体验差，且结构化子语句与表达式割裂。
  - *ANTLR4 / Yacc 生成器*：否决。引入重工具链与生成代码噪音，难以定制高质量中文/修复建议型错误诊断。

### Decision 3: 纯函数 `fn` 采用帧栈求值 + 深度/步数预算（禁止盲目 AST 复制展开）
- **Decision**: `fn` 限制为单表达式纯函数，编译期对调用图做 DFS 环检测与最大调用深度检查（默认 ≤ 8）；运行期通过受控调用帧栈与全局 `StepBudget` 执行求值。
- **Rationale**: 即使禁止递归，多层菱形调用（`f1` 调 2 次 `f2`……）若采用文本/AST 内联展开仍会触发 $2^N$ 指数级节点爆炸；帧栈求值 + 深度/步数预算从根源免疫菱形炸弹，且保持类型推导与敏感污点传播简洁精确。
- **Alternatives Considered**:
  - *编译期卫生宏展开*：否决。易受菱形展开放大攻击，且展开后报错行号难以映射回原始源码。

### Decision 4: 原生 `Decimal` 基于 `math/big.Int` + JSON `UseNumber()` 保真
- **Decision**: 内部以 `{coeff *big.Int, scale int32}` 实现不可变精确十进制；加减乘完全精确，除法采用可配置中间精度（默认 `scale >= 8`）与舍入模式（默认 `HalfUp`，可选 `HalfEven`），并将该精度配置写入 `FlowIR` 参与闭包摘要；JSON 解码一律使用 `json.Decoder.UseNumber()`，严禁经由 `float64`。
- **Rationale**: 彻底杜绝电商金额浮点误差及老后台 64 位雪花 ID / 大额整数低位丢失；将除法精度与舍入模式固化进 `FlowIR` 可保证不同部署节点执行结果 100% 一致。
- **Alternatives Considered**:
  - *引入第三方 `shopspring/decimal`*：否决。v1 仅需基础四则运算、`round`、`abs`、`min/max` 与比较，用 Go 标准库 `math/big.Int` ~300 行即可零依赖实现，保持纯标准库红线。

### Decision 5: 三分法注释/文档/注解与跨文件 RFC 8785 JCS 闭包摘要
- **Decision**: 严格分离 `//`（丢弃）、`///`（绑定 AST `Doc` 元数据，不进语义哈希）与 `@name(...)`（白名单强校验一等语法，安全/校验注解进语义哈希）；编译产物 `CompiledFlow.Digest()` 对 `.flow` 规范化 `FlowIR` 及全部实际引用的 `endpoint`/`type` 契约与平台精度配置整体执行 RFC 8785 JCS 规范化后取 SHA-256。
- **Rationale**: 既防止改注释误伤已审记录，又杜绝偷改外部 `.api` 文件（如把 `effect: write` 改成 `read` 或删去 `@pii`）绕过审核门禁，同时彻底消除“在注释里用正则解析 `@pii` 拼错静默失效”的安全漏洞。

### Decision 6: 纯标准库有界并发（`cancelGroup`）与平台策略配置化
- **Decision**: 用约 40 行 Go 标准库 `sync.WaitGroup` + `context.WithCancel` + 缓冲 channel 信号量实现 DAG 分层并行与 `for_each_batch` 有界并发取消；所有规模/精度/安全配额通过 `CheckPolicy` 与 `RuntimeConfig` 注入，且拒绝非法 `<= 0` 值静默放开为无限。
- **Rationale**: 保持 `hub/pkg/flowlang` 零第三方依赖，在多租户 10x–100x 并发下具备确定性的 fail-fast 取消与资源防爆能力。
