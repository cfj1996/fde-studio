# FlowLang v1 语法速查手册（Syntax Reference）

FlowLang 是一门**纯声明式、非图灵完备、编译期静态可验证**的 API 编排与纯表达式语言，由两类源文件构成：
- **`.api`**：声明连接器、数据类型与端点契约（零环境 URL、零密钥）。
- **`.flow`**：声明纯函数（`fn`）与单文件业务编排（`flow`），编译期生成确定性 `ExecutionPlan` 与 JCS IR 摘要。

---

## 1. 最常见的大模型幻觉对比（写错 vs 写对）

> 编写前请先扫一遍此表，可避免 90% 的语法错误。

| 错误写法（JS / TS / CEL / GraphQL 幻觉） | 正确 FlowLang 写法 | 原因 |
| --- | --- | --- |
| `fetch orders = mall.orders.list(status: input.status)` | `fetch orders = mall.orders.list { with { status: input.status } }` | `fetch` 永远用 `{ ... }` 块语法，参数放在 `with { ... }` 内 |
| `orders \|> map(o => o.store_id)` 或箭头函数 `x => x.id` | `view v = orders { derive { ... } }` 或 `orders.map(o, o.store_id)` | 不支持 `\|>` 管道符与 `=>` 箭头函数；列表推导用 `list.map(x, expr)` |
| `for (x in items) { ... }` / `while` / `if (...) { ... }` | `for_each_batch { ... }` / `when: cond` / `cond ? a : b` | 非图灵完备，禁止循环与命令式语句；条件用 `when:` 或三元表达式 |
| `connector erp { base_url: "https://...", token: "xxx" }` | `connector erp { protocol: http }` | `base_url` / `token` / `secret` / `api_key` / `password` 触发 `E_SEC_ENV_LEAK` 硬拦截 |
| `s.name`（当 `s` 可空 `Store?` 时） | `s?.name ?? "未知"` | 禁止直接解引用可空对象（`E_NULLABLE_DEREF`） |
| 把 `string?` 直接传给要求 `string` 的入参 | `input.status ?? "paid"` 或 `coalesce(a, b)` | 可空类型不能赋给非空形参（`E_NULLABLE_ASSIGN`） |
| 在一个 `.flow` 文件里写两个 `flow` 或两个 `commit` | 每文件 1 个 `flow`，且最多 1 个顶层 `commit` 块 | v1 硬约束（单次编排最多 1 个审批写边界） |
| 暴露 `@pii` / `@confidential` 字段到 `output` | `omit [cost_fen, store.contact_phone]` 或 `mask_phone(phone)` | 污点追踪默认 `block`，敏感字段必须脱敏或剔除（`E_SEC_TAINT_EXPOSED`） |

---

## 2. 类型系统（Type System）

| 类型写法 | 说明 |
| --- | --- |
| `string` / `int` / `decimal` / `bool` / `null` / `any` | 标量基础类型（金额/价格统一用十进制 `decimal`，禁止二进制浮点误差） |
| `T?` | 可空类型（字段声明也可写 `store_id?: string`） |
| `list<T>` | 同构列表 |
| `map<string, T>` | 键值映射 |
| `{ id: string, name?: string }` | 匿名结构对象类型（结构子类型兼容） |
| `type Alias = list<Order>` | 类型别名 |

---

## 3. 文档注释与语义注解（Doc & Annotations）

- `/// 说明文字`：紧贴声明前的文档注释（`RequireDocs: true` 时强制校验，缺失报 `E_DOC_REQUIRED`）。
- 支持的内建注解白名单（未知注解报 `E_ANN_UNKNOWN`，目标不匹配报 `E_ANN_TYPE`）：

| 注解 | 允许目标 | 参与摘要 | 作用 |
| --- | --- | --- | --- |
| `@pii` | Field | 是 | 标记个人隐私字段，触发污点追踪（输出前需 `omit` 或 `mask*`） |
| `@confidential` | Field | 是 | 标记机密字段（如成本价），触发污点追踪 |
| `@opaque` | Field | 是 | 标记不透明令牌字段，禁止表达式内透传或运算 |
| `@range(min: 1, max: 99999)` | `int` / `decimal` Field | 是 | 入参/字段数值区间校验（I/O 前拦截） |
| `@len(min: 2, max: 32)` | `string` / `list` Field | 是 | 字符串/列表长度校验（I/O 前拦截） |
| `@enum("gold", "platinum")` | `string` / `int` Field | 是 | 字面量枚举白名单校验 |
| `@title("标题")` | Flow / Endpoint / Type / Field | 否 | 展示名称（供 Studio / Agent 使用） |
| `@deprecated("原因")` | Flow / Endpoint / Type / Field / Fn | 否 | 弃用告警（`W_DEPRECATED`） |
| `@example(...)` | Flow / Endpoint / Field | 否 | 示例值提示 |

> 字段注解可写在字段上一行，也可写在字段声明同行末尾（例如 `cost_fen: int @confidential`）。

---

## 4. `.api` 文件语法

顶层仅允许 `connector`、`type`、`endpoint` 三种声明：

```text
connector <name> {
  protocol: http | grpc | graphql | ...
  envelope { ... }                       // 可选：统一响应包络映射
  pagination <pg_name> {                 // 可选：可声明多个分页配置
    style: page | cursor | offset
    in: body | query
    max_size: 100
  }
}

type <Name> {
  <field>[?]: <Type> [= <default>] [@ann...]
}

endpoint <namespace.resource.action> {
  connector: <connector_name>
  effect: read | write
  method: GET | POST | PUT | PATCH | DELETE
  path: "/path/{param}"
  pagination: <pg_name>                  // 可选，引用 connector 中声明的分页配置
  input { <field>[?]: <Type> [= <default>] ... }
  body { ... }                           // 可选：含 fields { ... }
  output: <Type>
}
```

---

## 5. `.flow` 文件语法

顶层仅允许 `import`、`type`、`fn` 与 **唯一 1 个** `flow`：

```text
import <alias> from "./relative.api"

fn <name>(<param>[?]: <Type>, ...) -> <RetType> = <pure_expr>

/// 业务用途说明
@title("流程标题")
flow <flow_name> {
  inputs {
    <field>[?]: <Type> [= <default>]
  }

  fetch <id> = <endpoint_id> {           // 默认按书写顺序串行执行（所见即所得）
    with { <param>: <expr>, ... }        // 传给端点的入参
    when: <bool_expr>                    // 可选：条件跳过（结果为 null，静态类型 T?）
    timeout_ms: 1500                     // 可选：单节点总超时（毫秒，受 MaxWallTime 钳制）
    on_error: fail | null                // 可选：仅降级可恢复故障（5xx/429/404/超时）为 null，绝不吞 401/403/400/预算超限/取消
    paginate { max_pages: 10 }           // 可选：有界分页（必须设上限）
    for_each_batch {                     // 可选：有界批量拉取（from 支持前序 fetch / view / let 列表）
      from: <upstream_list_id>
      pick: <field.path>
      distinct: true
      batch_size: 50
      max_batches: 10
      concurrency: 3
      on_overflow: error | truncate
    }
    transform { <clauses...> }           // 可选：行级变换子句
  }

  parallel {                             // 显式并发块：块内只读 fetch 并发执行，禁止同级互相引用
    concurrency: 3                       // 可选：最大并发度上限（0 表示按分支数并发）
    timeout_ms: 2000                     // 可选：并行块整体超时（毫秒）
    min_ok: 2                            // 可选：满 K 个非空成功立即取消其余分支推进（竞速 min_ok: 1 / 法定人数 min_ok: K；分支全标 T?）
    on_error: fail_fast | settle         // 可选：fail_fast 下支持强弱混排（单分支设 on_error: null 降级不打断整组）；settle 全部容错（不可与 min_ok 混用）
    fetch <id_a> = <ep_a> { with { ... } }
    fetch <id_b> = <ep_b> { with { ... }, timeout_ms: 500, on_error: null }
  }

  let <id> = <expr>                      // 形式 A：单值中间绑定（零 I/O）
  let <scope_name> {                     // 形式 B：局部作用域汇总对象（块内字段按顺序求值，后续字段可引用前面字段，外部仅暴露 scope_name）
    <field_1>: <expr_1>
    <field_2>: <expr_using_field_1>
  }

  view <id> = <source_id> {              // 纯内存声明式视图（零 I/O），可与 fetch / parallel / let 任意交错编排
    <clauses...>
  }

  rules {                                // 有序业务护栏步骤：可放在任意步骤间就地短路拦截（Status="blocked"，0 写），通过后对 x != null 自动静态非空窄化
    <rule_id>: {
      check: <bool_expr>
      message: <string_expr>
    }
  }

  return when <bool_expr> {              // 有序正常早退步骤（如幂等已退款）：Status="ok", EarlyExit=true, 0 写；输出结构与主 output 统一且强制过污点审计
    <key>: <expr>, ...
  }

  output { <key>: <expr>, ... }          // 形式 A：组合对象输出（含 commit 时可访问 commit.output）
  // 或 output <source_id> { <clauses...> }  // 形式 B：直接对源执行子句输出

  commit {                               // 可选：唯一写提交边界（强制经 CommitGate + 两阶段审计）
    call: <write_endpoint_id>
    with { <param>: <expr>, ... }
    when: <bool_expr>                    // 可选
  }
}
```

> **执行顺序与错误退出模型（所见即所得）**：
> - `flow` 内的 `fetch`、`parallel`、`let`、`view`、`rules`、`return when` **严格按从上到下的声明顺序依次执行**，天然保护脆弱的传统 ERP/CRM 接口不被意外打并发。
> - **Fatal vs Recoverable 硬隔离**：预算超限（`BudgetExceededError`）、外层请求取消 / 总墙钟超时、认证失效（HTTP 401/403）、契约拒收（HTTP 400/422）与表达式求值错误均属 **Fatal**，任何 `on_error: null` / `settle` 绝不允许吞噬；每次可恢复降级都会记录在 `ExecutionTrace.DegradedFetches` 中。
> - **0 写早退保证**：任意阶段 `rules` 不通过返回 `Status: "blocked"`，命中 `return when` 返回 `Status: "ok", EarlyExit: true`，均立刻短路后续步骤并保证 **0 写**（`Run` 与 `DryRun` 行为 100% 一致）。

### 5.1 视图与变换子句（Clauses）

在 `view`、`fetch.transform` 或 `output <src> { ... }` 内，可用以下 13 个声明式子句（按书写顺序依次生效）：

| 子句 | 语法 | 说明 |
| --- | --- | --- |
| `where` | `where <bool_expr>` | 行过滤（行字段可直接裸写，也可用 `row.field`；访问流程入参用 `input.xxx`） |
| `attach` | `attach <target> on <left_path> == <right_path> as <alias>` | 左关联单条（`1:0..1`），未命中为 `null`（类型 `Target?`） |
| `attach_many` | `attach_many <target> on <left_path> == <right_path> as <alias>` | 左关联多条（`1:N`），未命中为空列表 `list<Target>` |
| `flatten` | `flatten <list_field.path> as <alias>` | 将行内的 `list<T>` 展平为多行，每行新增字段 `<alias>: T`（受行与扇出预算限制） |
| `group_by` | `group_by <k1>[, <k2>, ...] { <out>: <agg_expr>, ... }` | 单键或多键复合分组聚合（保持首次出现顺序），块内可用各分组键名、`key`（首键）与 `group: list<Row>`，输出自动含所有分组键与聚合字段 |
| `derive` | `derive { <new_field>: <expr>, ... }` | 追加/覆写派生字段 |
| `window` | `window { <field>: <expr>, ... }` | 有序线性窗口扫描（保留原字段并追加/覆写），块内自动注入 `row_index: int`、`prev: Row?` 及 `running_sum(x)` / `running_avg(x)` / `moving_avg(x, n)` |
| `select` | `select { <out_field>: <expr>, ... }` | 白名单投影重塑行结构 |
| `omit` | `omit [field_a, nested.field_b]` | 剔除字段（常用于消除 `@pii`/`@confidential` 污点） |
| `distinct` | `distinct` 或 `distinct by <field.path>` | 去重 |
| `sort` | `sort <expr> asc\|desc, ...` | 多键确定性排序（默认 `asc`） |
| `skip` | `skip <int_expr>` | 跳过前 N 条（配合 `take` 实现内存分页切片） |
| `take` | `take <int_expr>` | 截取前 N 条 |

> 保留命名空间：`input`（流程入参）、`fetch`（上游拉取结果）、`batch`（`for_each_batch` 当前批次列表）、`row`（当前行），不可被裸字段名遮蔽。
> 分页元数据：对分页 `fetch orders` 可读取 `orders.total`、`orders.pages`、`orders.truncated`。

---

## 6. 纯表达式语法（Expressions）

支持于 `fn` 函数体、`with`、`when`、`where`、`derive`、`select`、`group_by`、`rules.check`、`output` 及独立表达式求值：

- **字面量**：`null`、`true`、`false`、`123`（64-bit `int`）、`12.50`（精确 `decimal`）、`"text"`、`[a, b]`、`{ k: v }`
- **运算符优先级（由低到高）**：
  1. 三元：`cond ? a : b`
  2. 空合并（右结合）：`a ?? b`
  3. 逻辑或：`||`
  4. 逻辑与：`&&`
  5. 比较与成员：`==` `!=` `<` `<=` `>` `>=` `in`
  6. 加减：`+` `-`
  7. 乘除取模：`*` `/` `%`（`int / int` 或涉及 `decimal` 按 `CheckPolicy` 精度做十进制运算）
  8. 一元：`!` `-`
  9. 后缀：`obj.field`、`obj?.field`（可空安全访问）、`list[i]`、`list.all(x, cond)`、`list.exists(x, cond)`、`list.filter(x, cond)`、`list.map(x, expr)`、`list.find(x, cond)`、`list.count(x, cond)`
- **字段存在性判断**：`has(a.b.c)`（永不抛空解引用错误，返回 `bool`）。
