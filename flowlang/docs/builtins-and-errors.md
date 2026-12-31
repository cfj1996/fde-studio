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

### 1.2 集合聚合与操作

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `size(x)` / `len(x)` | `(string \| list<T> \| map) -> int` | 返回长度（要求接收者非空） |
| `is_empty(x)` | `(any) -> bool` | 为 `null`、空串、空列表或空对象时返回 `true` |
| `first(xs)` / `last(xs)` | `(list<T>) -> T?` | 返回首/尾元素，空列表返回 `null` |
| `contains(c, item)` | `(string, string) -> bool` 或 `(list<T>, T) -> bool` | 字符串包含子串，或列表包含元素 |
| `join(xs, sep)` | `(list<string>, string) -> string` | 拼接字符串列表 |
| `sum(xs)` | `(list<int \| decimal>) -> int \| decimal` | 数值列表求和（空列表返回 `0`；可空元素需先 `compact(xs)`） |
| `avg(xs)` | `(list<int \| decimal>) -> decimal?` | 精确十进制均值，空列表返回 `null` |
| `min_of(xs)` / `max_of(xs)` | `(list<int \| decimal \| string>) -> T?` | 列表最小/最大值，空列表返回 `null` |
| `slice(xs, start, end)` | `(list<T>, int, int) -> list<T>` | 安全区间切片（自动钳位不越界） |
| `compact(xs)` | `(list<T?>) -> list<T>` | 过滤 `null` 并将元素静态收窄为非空 `T` |
| `unique(xs)` | `(list<T>) -> list<T>` | 保序去重 |
| `concat(xs, ys)` | `(list<T>, list<T>) -> list<T>` | 不可变拼接两个列表 |
| `flatten(xs)` | `(list<list<T>>) -> list<T>` | 一层展平嵌套列表 |
| `reverse(xs)` | `(list<T>) -> list<T>` | 不可变反转列表 |

### 1.3 字符串与对象处理

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `trim(s)` / `lower(s)` / `upper(s)` | `(string) -> string` | 去空白 / 转小写 / 转大写 |
| `starts_with(s, prefix)` / `ends_with(s, suffix)` | `(string, string) -> bool` | 前缀 / 后缀判断 |
| `split(s, sep)` | `(string, string) -> list<string>` | 按分隔符拆分 |
| `replace(s, old, new)` | `(string, string, string) -> string` | 全量替换（带 1 MiB 输出上限防内存放大） |
| `substring(s, start, length)` | `(string, int, int) -> string` | 按 Unicode 字符（rune）安全截取，兼容中文 |
| `pad_left(s, width, pad)` / `pad_right(s, width, pad)` | `(string, int, string) -> string` | 左/右填充至目标字符宽度（上限 1024） |
| `keys(obj)` | `(object \| map) -> list<string>` | 返回按字典序确定性排序的键列表 |
| `values(obj)` | `(object \| map) -> list<any>` | 按排序键顺序返回值列表 |
| `merge(a, b)` | `(object \| map, object \| map) -> object \| map` | 不可变浅合并（`b` 覆盖 `a`） |
| `pick(obj, keys)` | `(object \| map, list<string>) -> map<string, any>` | 按键白名单投影子对象 |
| `get(obj, key, defaultVal)` | `(object? \| map?, string, T) -> T` | 安全动态取键，缺键或 `null` 时返回默认值 |

### 1.4 数值计算与确定性 UTC 日期时间

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `abs(n)` | `(int \| decimal) -> int \| decimal` | 绝对值 |
| `round(n, scale)` | `(int \| decimal, int) -> decimal` | 按指定小数位四舍五入（遵循 `CheckPolicy.DecimalRounding`） |
| `floor(n)` / `ceil(n)` | `(int \| decimal) -> int` | 精确十进制向下/向上取整（兼容负数，零浮点误差） |
| `min(a, b)` / `max(a, b)` | `(num, num) -> num` | 两数较小/较大值 |
| `clamp(n, lo, hi)` | `(num, num, num) -> num` | 将数值限制在 `[lo, hi]` 闭区间内 |
| `date_parse(s)` | `(string) -> string` | 解析 RFC3339 / `YYYY-MM-DD` / `YYYY-MM-DD HH:MM:SS` 为标准 UTC RFC3339 |
| `date_format(ts, pattern)` | `(string, string) -> string` | 格式化日期（支持 `YYYY`/`MM`/`DD`/`HH`/`mm`/`ss` 或 `"RFC3339"`） |
| `date_add(ts, amount, unit)` | `(string, int, string) -> string` | UTC 日期加减（`seconds`/`minutes`/`hours`/`days`/`months`/`years`） |
| `date_diff(a, b, unit)` | `(string, string, string) -> int` | 计算 `a - b` 整差值（`seconds`/`minutes`/`hours`/`days`） |
| `date_truncate(ts, unit)` | `(string, string) -> string` | 按 UTC 截断至 `hour`/`day`/`month`/`year` 起点 |
| `date_is_before(a, b)` | `(string, string) -> bool` | 精确比较时间戳 `a < b` |

### 1.5 正则校验与安全脱敏（清除污点 `ClearsTaint: true`）

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `matches(s, pattern)` | `(string, string) -> bool` | RE2 线性时间正则匹配（杜绝 ReDoS，模式上限 256 字符、输入上限 64 KiB） |
| `mask(s)` | `(string?) -> string` | 通用掩码脱敏，清除 `@pii` / `@confidential` 污点 |
| `mask_phone(s)` | `(string?) -> string` | 手机号脱敏（`138****8000`），清除污点 |
| `mask_email(s)` | `(string?) -> string` | 邮箱脱敏（`a***@domain`），清除污点 |
| `mask_id_card(s)` | `(string?) -> string` | 身份证号脱敏（保留前 3 后 4 位），清除污点 |
| `mask_bank_card(s)` | `(string?) -> string` | 银行卡号脱敏（`6222 **** **** 1234`），清除污点 |

### 1.6 图表与数据重塑（序列生成、分位数与宽长表互转）

| 函数 | 签名 | 说明 |
| --- | --- | --- |
| `range(start, end[, step])` | `(int, int[, int]) -> list<int>` | 有界整数序列 `[start, end)`（默认步长 1，上限 1000 项，常用于 24 小时/区间骨架） |
| `date_range(start, end, unit)` | `(string, string, string) -> list<string>` | 闭区间连续 UTC 日期骨架（`hour`≤744 / `day`≤366 / `month`≤120 / `year`≤100，用于折线/柱图时间轴补零） |
| `percentile(xs, p)` | `(list<int \| decimal>, int \| decimal) -> decimal?` | 精确十进制 R-7 线性插值分位数（`0 <= p <= 100`，空列表返回 `null`，用于 P50/P95/P99 与箱线图） |
| `entries(obj)` | `(object \| map<string, V>) -> list<{key: string, value: V}>` | 按键字典序将对象/Map 转为键值行列表（宽表转长表，完整传播污点） |
| `from_entries(pairs)` | `(list<{key: string, value: V}>) -> map<string, V>` | 将键值行列表重建为 Map（长表转宽表） |
| `index_by(rows, key_field)` | `(list<Row>, string) -> map<string, Row>` | 按字段路径建 $O(1)$ 查找索引（配合 `get(idx, k, null)?.field ?? 0` 高效拼多系列矩阵） |

### 1.7 特殊语法形式（非普通函数）

- **`has(a.b.c)`**：安全检测嵌套字段是否存在，返回 `bool`，不会触发 `E_NULLABLE_DEREF`。
- **列表推导方法**（接收者必须为非空 `list<T>`；若可能为空先写 `(xs ?? []).all(...)`）：
  - `xs.all(item, bool_expr)` → `bool`
  - `xs.exists(item, bool_expr)` → `bool`
  - `xs.filter(item, bool_expr)` → `list<T>`
  - `xs.map(item, expr)` → `list<U>`
  - `xs.find(item, bool_expr)` → `T?`（命中首条或返回 `null`）
  - `xs.count(item, bool_expr)` → `int`（统计满足条件的条数）
- **窗口子句专用函数**（仅允许在 `window { ... }` 子句内调用，自动注入 `row_index: int` 与 `prev: Row?`）：
  - `running_sum(num_expr)` → `int \| decimal`（截至当前行的累计和）
  - `running_avg(num_expr)` → `decimal`（截至当前行的累计均值）
  - `moving_avg(num_expr, window_size)` → `decimal`（最近 `N` 行滑动平均，`1 <= N <= 365`）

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
