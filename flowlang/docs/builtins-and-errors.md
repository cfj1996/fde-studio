# FlowLang v1 内建纯函数与诊断修复手册（Builtins & Diagnostics）

---

## 1. 内建纯函数清单（`DefaultBuiltins`）

所有内建函数均为**无副作用、确定性、计步受预算约束**的纯函数：

### 1.1 类型转换与空值处理

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `string(x)` | `(any) -> string` | 转为字符串 |
| `int(x)` | `(any) -> int` | 转为 64 位整数 |
| `decimal(x)` | `(any) -> decimal` | 转为高精度十进制数（推荐金额计算） |
| `bool(x)` | `(any) -> bool` | 转为布尔值 |
| `coalesce(a, b, ...)` | `(T?, ...) -> T` | 返回首个非 `null` 参数；若存在非空实参则静态收窄返回类型为非空 `T` |

### 1.2 集合与长度检查

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `size(x)` / `len(x)` | `(string \| list<T> \| map) -> int` | 返回长度（要求接收者非空） |
| `is_empty(x)` | `(any) -> bool` | 为 `null`、空串、空列表或空对象时返回 `true` |
| `first(xs)` | `(list<T>) -> T?` | 返回列表首元素，空列表返回 `null` |
| `contains(c, item)` | `(string, string) -> bool` 或 `(list<T>, T) -> bool` | 字符串包含子串，或列表包含元素 |
| `join(xs, sep)` | `(list<string>, string) -> string` | 拼接字符串列表 |

### 1.3 字符串处理

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `trim(s)` | `(string) -> string` | 去除首尾空白 |
| `lower(s)` | `(string) -> string` | 转小写 |
| `upper(s)` | `(string) -> string` | 转大写 |
| `starts_with(s, prefix)` | `(string, string) -> bool` | 前缀判断 |
| `ends_with(s, suffix)` | `(string, string) -> bool` | 后缀判断 |
| `split(s, sep)` | `(string, string) -> list<string>` | 按分隔符拆分 |

### 1.4 数值计算

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `abs(n)` | `(int \| decimal) -> int \| decimal` | 绝对值 |
| `round(n, scale)` | `(int \| decimal, int) -> decimal` | 按指定小数位四舍五入（遵循 `CheckPolicy.DecimalRounding`） |
| `min(a, b)` | `(num, num) -> num` | 两数较小值（任一为 `decimal` 则返回 `decimal`） |
| `max(a, b)` | `(num, num) -> num` | 两数较大值 |

### 1.5 安全脱敏（清除污点 `ClearsTaint: true`）

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `mask(s)` | `(string?) -> string` | 通用掩码脱敏，并清除 `@pii` / `@confidential` 污点标记 |
| `mask_phone(s)` | `(string?) -> string` | 手机号脱敏（如 `138****8000`），清除污点 |
| `mask_email(s)` | `(string?) -> string` | 邮箱脱敏，清除污点 |

### 1.6 特殊语法形式（非普通函数）

- **`has(a.b.c)`**：安全检测嵌套字段是否存在，返回 `bool`，不会触发 `E_NULLABLE_DEREF`。
- **列表推导方法**（接收者必须为非空 `list<T>`；若可能为空先写 `(xs ?? []).all(...)`）：
  - `xs.all(item, bool_expr)` → `bool`
  - `xs.exists(item, bool_expr)` → `bool`
  - `xs.filter(item, bool_expr)` → `list<T>`
  - `xs.map(item, expr)` → `list<U>`

---

## 2. 诊断错误码与自愈修复表（Diagnostics Playbook）

每次编写或修改 `.api` / `.flow` 后，运行 `flowlang check`（或调用 `/studio/v2/flowlang/protocol`），按返回的 `code` 直接修复：

### 2.1 阻断错误（`severity: "error"`）

| 错误码 | 触发原因 | 修复动作 |
| --- | --- | --- |
| `E_SYNTAX_UNEXPECTED` | 词法/语法错误（最常见：用了 `=>`、`\|>`、`for`、圆括号调用 `fetch`） | 对照 [syntax.md](./syntax.md) 反例表改为块语法（`fetch x = ep { with { ... } }`）或列表推导 `xs.map(x, expr)` |
| `E_IMPORT_INVALID` | `import` 路径不存在、逃逸工作目录或 `.api` 解析失败 | 检查相对路径（如 `"./mall.api"`），先单独运行 `flowlang check mall.api` |
| `E_SYMBOL_UNDEFINED` | 引用了未定义的端点、类型、字段、函数或变量 | 检查 `import` 别名是否与 `endpoint` 前缀一致；在 `view` 子句中访问流程入参必须加 `input.` 前缀 |
| `E_SYMBOL_DUPLICATE` | 重复声明同名 `connector` / `type` / `endpoint` / `fetch` / `view` / `fn` | 重命名冲突标识符 |
| `E_SYMBOL_SHADOWING` | 变量或裸字段遮蔽保留命名空间（`input`/`fetch`/`batch`/`row`） | 使用 `row.<field>` 显式限定或改名 |
| `E_CYCLE_DAG` | `fetch` / `view` 之间存在循环依赖 | 拆解环路，保证数据流单向有向无环（DAG） |
| `E_CYCLE_FN` | `fn` 出现直接或间接递归 | FlowLang 禁止递归，改用纯表达式或有界列表推导 |
| `E_TYPE_MISMATCH` | 表达式类型与目标参数/运算符/返回值类型不匹配 | 用 `int()` / `decimal()` / `string()` 显式转换，或修正条件表达式返回 `bool` |
| `E_NULLABLE_ASSIGN` | 把可空值 `T?` 直接传给必选非空参数 `T` | 使用 `x ?? defaultVal`、`coalesce(x, defaultVal)`，或在 `when: x != null` 收窄后使用 |
| `E_NULLABLE_DEREF` | 对可空对象/列表使用 `.field` 或 `.all()` 等操作 | 改用安全访问 `obj?.field ?? fallback`，列表用 `(xs ?? []).all(...)` |
| `E_ANN_UNKNOWN` | 使用了不在白名单内的 `@xxx` 注解 | 仅使用 `@pii`、`@confidential`、`@opaque`、`@range`、`@len`、`@enum`、`@title`、`@deprecated`、`@example` |
| `E_ANN_TYPE` | 注解目标不合法、参数类型错误或同一字段冲突声明 `@pii` 与 `@confidential` | 核对 [syntax.md](./syntax.md#3-文档注释与语义注解doc--annotations) 的目标与参数类型 |
| `E_SEC_EFFECT` | 在 `fetch` 中调用 `effect: write` 端点，或在 `commit` 中调用 `effect: read` 端点 | `fetch` 只能调 `effect: read`；`commit` 只能调 `effect: write` |
| `E_SEC_ENV_LEAK` | 在 `.api` 的 `connector` 中硬编码 `base_url`、`token`、`secret`、`api_key`、`password` | 删除这些字段；环境地址与凭证由宿主 `Transport` 在运行时注入 |
| `E_SEC_TAINT_EXPOSED` | 带 `@pii` / `@confidential` 的字段未经处理直接流出 `output` | 在 `view` 中 `omit [secret_field]`，或用 `mask()` / `mask_phone()` / `mask_email()` 脱敏 |
| `E_BUDGET_UNBOUNDED` | `paginate` 缺少 `max_pages`，或 `for_each_batch` 缺少 `batch_size` / `max_batches` | 显式声明有界上限（如 `max_pages: 10`、`batch_size: 50`、`max_batches: 10`） |
| `E_BUDGET_EXCEEDED` | 最坏读次数超 `MaxReadCalls`（默认 30）、写次数超 `MaxWriteCalls`（默认 1）、AST 节点超 2000 或嵌套超限 | 调小 `max_pages` / `max_batches`、合并/精简表达式，或调整平台 `CheckPolicy` |
| `E_DOC_REQUIRED` | 开启 `RequireDocs: true` 时缺少 `///` 文档注释 | 在 `flow` / `endpoint` / `type` 上方补充 `/// 清晰说明` |
| `E_POLICY_INVALID` | 传入了非法 `CheckPolicy`（如 `<= 0` 上限或无效舍入模式） | 基于 `DefaultCheckPolicy()` 修改合法正数参数 |

### 2.2 告警码（`severity: "warning"`）

| 告警码 | 含义 | 建议 |
| --- | --- | --- |
| `W_DEPRECATED` | 引用了带 `@deprecated` 注解的符号 | 迁移到推荐替代接口或字段 |
| `W_DYNAMIC_ANY` | 表达式退化为动态 `any` 类型 | 为 `.api` 的 `type` / `output` 补充具体字段类型以获得完整静态检查 |
| `W_SEC_TAINT_EXPOSED` | `TaintPolicy == "warn"` 模式下检测到敏感字段流出 | 尽快改为 `omit` 或 `mask*` |
| `W_UNUSED` | 声明了未使用的 `fetch` / `view` / `fn` / `input` | 删除冗余声明保持流程精简 |

---

## 3. 默认安全与资源预算（`DefaultCheckPolicy` / `DefaultRuntimeLimits`）

- **编译期默认预算**：`MaxReadCalls = 30`、`MaxWriteCalls = 1`、`MaxASTNodes = 2000`、`MaxExprDepth = 64`、`MaxFnCallDepth = 8`、`DecimalDivScale = 8`、`DecimalRounding = "half_up"`、`TaintPolicy = "block"`。
- **运行期默认预算**：`MaxRowsPerStage = 5000`、`MaxAttachFanoutPerRow = 200`、`MaxMemoryBytes = 16 MiB`、`MaxEvalSteps = 100000`、`MaxWallTime = 30s`、`MaxExprWallTime = 50ms`。
