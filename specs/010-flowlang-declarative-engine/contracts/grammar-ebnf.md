# Contract: FlowLang v1 语法规范（EBNF 与运算符优先级）

**Feature**: `010-flowlang-declarative-engine` | **Version**: `v1`

---

## 1. 词法约定（Lexical Rules）

- **空白与换行**：空格、制表符、`\r\n` / `\n` 作为分隔符（块内相邻声明与子语句支持换行分隔，亦可选分号 `;`）。
- **注释三分法**：
  - 普通注释：`//` 至行尾（非 `///`），词法阶段直接丢弃；
  - 文档注释：`///` 至行尾，连续多行合并为单一 `Doc` 字符串，绑定紧随其后的声明节点；
  - 一等注解：`@ident` 或 `@ident(arg, ...)`，作为语法级前缀节点附着于紧随其后的声明或字段。
- **字面量**：
  - 整数：`[0-9]+`（解析为 `int64`，超界报错）
  - 精确十进制：`[0-9]+\.[0-9]+`（直接解析为 `Decimal`，严禁经过浮点）
  - 字符串：双引号 `"..."` 或单引号 `'...'`，支持标准转义 `\n \r \t \\ \" \'`
  - 布尔与空：`true`、`false`、`null`
- **保留关键字**：
  `connector`, `endpoint`, `type`, `import`, `from`, `fn`, `flow`, `inputs`, `fetch`, `view`, `rules`, `output`, `commit`, `with`, `when`, `on_error`, `paginate`, `for_each_batch`, `transform`, `where`, `attach`, `attach_many`, `on`, `as`, `derive`, `select`, `omit`, `distinct`, `by`, `sort`, `asc`, `desc`, `take`, `in`, `true`, `false`, `null`, `input`, `batch`, `row`

---

## 2. `.api` 接口契约文法（EBNF）

```ebnf
ApiFile       = { ApiDecl } ;
ApiDecl       = MetaPrefix ( ConnectorDecl | TypeDecl | EndpointDecl ) ;

MetaPrefix    = { DocComment } { Annotation } ;
Annotation    = "@" Ident [ "(" [ AnnArg { "," AnnArg } [ "," ] ] ")" ] ;
AnnArg        = [ Ident ":" ] Literal ;

ConnectorDecl = "connector" Ident "{" { ConnectorAttr } "}" ;
ConnectorAttr = "protocol" ":" Ident
              | "envelope" "{" { Ident ":" Expr } "}"
              | "pagination" Ident "{" { Ident ":" Expr } "}" ;

TypeDecl      = "type" Ident "=" TypeExpr
              | "type" Ident "{" { FieldDecl } "}" ;

FieldDecl     = MetaPrefix Ident [ "?" ] ":" TypeExpr [ "=" Expr ] { Annotation } ;

EndpointDecl  = "endpoint" QualifiedIdent "{" { EndpointAttr } "}" ;
EndpointAttr  = "connector" ":" Ident
              | "effect" ":" ( "read" | "write" | "destructive" )
              | "method" ":" Ident
              | "path" ":" StringLit
              | "pagination" ":" Ident
              | "input" "{" { FieldDecl } "}"
              | "body" "{" { Ident ":" Expr | "fields" "{" { Ident ":" Expr } "}" } "}"
              | "output" ":" TypeExpr ;
```

---

## 3. `.flow` 编排文件文法（EBNF）

```ebnf
FlowFile      = { ImportDecl } { FlowTopDecl } ;
ImportDecl    = "import" Ident "from" StringLit ;
FlowTopDecl   = MetaPrefix ( TypeDecl | FnDecl | FlowDecl ) ;

FnDecl        = "fn" Ident "(" [ ParamList ] ")" "->" TypeExpr "=" Expr ;
ParamList     = Param { "," Param } [ "," ] ;
Param         = Ident [ "?" ] ":" TypeExpr ;

FlowDecl      = "flow" Ident "{" { FlowSection } "}" ;
FlowSection   = InputsBlock
              | FetchDecl
              | ViewDecl
              | RulesBlock
              | OutputDecl
              | CommitDecl ;

InputsBlock   = "inputs" "{" { FieldDecl } "}" ;

FetchDecl     = MetaPrefix "fetch" Ident "=" QualifiedIdent "{" { FetchAttr } "}" ;
FetchAttr     = "with" [ ":" ] ObjectLit
              | "when" ":" Expr
              | "on_error" ":" ( "fail" | "null" )
              | "paginate" "{" "max_pages" ":" IntLit "}"
              | "for_each_batch" "{" { BatchAttr } "}"
              | "transform" "{" { Clause } "}" ;

BatchAttr     = "from" ":" Ident
              | "pick" ":" FieldPath
              | "distinct" ":" BoolLit
              | "batch_size" ":" IntLit
              | "max_batches" ":" IntLit
              | "concurrency" ":" IntLit
              | "on_overflow" ":" ( "error" | "truncate" ) ;

ViewDecl      = MetaPrefix "view" Ident "=" Ident "{" { Clause } "}" ;

RulesBlock    = "rules" "{" { RuleDecl } "}" ;
RuleDecl      = MetaPrefix Ident ":" "{"
                  "check" ":" Expr
                  "message" ":" Expr
                "}" ;

OutputDecl    = "output" Ident "{" { Clause } "}"
              | "output" ObjectLit ;

CommitDecl    = MetaPrefix "commit" "{" { CommitAttr } "}" ;
CommitAttr    = "call" ":" QualifiedIdent
              | "with" [ ":" ] ObjectLit
              | "when" ":" Expr ;
```

> **作用域与注解约定（消除二义性）**：
> - `fetch` / `view` 名称直接绑定到流顶层作用域（如 `orders`、`orders.total`、`stores`），在 `from:`、`attach`、`view`、`output`、`rules`、`with` 中均可直接引用；当行内字段与 `fetch` 名称冲突时，可用 `fetch.<name>` 与 `row.<field>` 显式消歧（`input`、`fetch`、`batch`、`row` 为保留命名空间）。
> - `FieldDecl` 前置与后置注解合并归属该字段；同一字段不得重复声明相同注解，且不得同时标注互斥敏感级（如同时 `@pii` 与 `@confidential`，编译期报 `E_ANN_TYPE`）。

---

## 4. 内存数据变换子语句（v1 闭合 9 算子）

```ebnf
Clause        = WhereClause
              | AttachClause
              | AttachManyClause
              | DeriveClause
              | SelectClause
              | OmitClause
              | DistinctClause
              | SortClause
              | TakeClause ;

WhereClause      = "where" Expr ;
AttachClause     = "attach" Ident "on" FieldPath "==" FieldPath "as" Ident ;
AttachManyClause = "attach_many" Ident "on" FieldPath "==" FieldPath "as" Ident ;
DeriveClause     = "derive" ObjectLit ;
SelectClause     = "select" ObjectLit ;
OmitClause       = "omit" "[" [ FieldPath { "," FieldPath } [ "," ] ] "]" ;
DistinctClause   = "distinct" [ "by" FieldPath ] ;
SortClause       = "sort" SortItem { "," SortItem } ;
SortItem         = Expr [ "asc" | "desc" ] ;
TakeClause       = "take" Expr ;

FieldPath        = Ident { "." Ident } ;
```

---

## 5. 类型表达式与 20% 纯表达式子集（Pratt 优先级表）

```ebnf
TypeExpr      = BaseType [ "?" ] ;
BaseType      = "int" | "decimal" | "string" | "bool" | "null" | "any"
              | "list" "<" TypeExpr ">"
              | "map" "<" "string" "," TypeExpr ">"
              | QualifiedIdent
              | "{" { FieldDecl } "}" ;
```

**纯表达式运算符优先级（由低到高）**：

| 优先级 | 运算符 | 结合性 | 说明 |
| :---: | :--- | :---: | :--- |
| 1 | `cond ? a : b` | 右结合 | 三元条件表达式 |
| 2 | `??` | 右结合 | 空合并（可将 `T?` 缩窄为 `T`） |
| 3 | `\|\|` | 左结合 | 逻辑或（支持右侧非空缩窄） |
| 4 | `&&` | 左结合 | 逻辑与（支持右侧非空缩窄） |
| 5 | `==` `!=` `<` `<=` `>` `>=` `in` | 非结合/左结合 | 比较与集合成员判断 |
| 6 | `+` `-` | 左结合 | 精确加减（`+` 亦支持 `string + string`） |
| 7 | `*` `/` `%` | 左结合 | 精确乘除取模（禁除零） |
| 8 | `!` `-`（一元） | 右结合 | 逻辑非与数值取反 |
| 9 | `.` `?.` `[idx]` `call(args)` | 左结合 | 成员访问、可选链、索引与纯函数调用 |
| 10 | 字面量 / 标识符 / `(Expr)` / `[...]` / `{ k: v }` | — | 原子表达式 |

> **语法硬约束**：表达式文法中不存在 `while`、`for`、赋值 `=`、`fetch`、`commit` 或高阶 lambda 节点，从词法/语法源头确保纯计算与零 I/O。
