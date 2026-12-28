# Research: 前端业务骨架识别与功能地图

## R1. 语言判定：四层打分而非固定扩展名

- **Decision**：`lang_registry::detect` 对每个文件按四层计算 `DetectDecision { language, extractor, confidence, reason }`：
  1. 扩展名初判（`.ts/.tsx/.js/.jsx/.mjs/.cjs/.vue/.svelte/.astro/.java/.go/...`）
  2. 内容纠偏（JS 中出现 JSX → `tsx` 语法；首行 `@generated` / 文件名 `.min.` / 平均行长 > 500 → 排除；含 `\0` → 二进制排除）
  3. 项目配置（`package.json` 依赖决定启用 vue-router / react-router 提取器；`tsconfig/jsconfig.allowJs` 与 `paths`）
  4. 用户覆盖（`.fde/recognition.json` 的 `langRules: [{ glob, language, extractor }]`，优先级最高）
- 未命中任何提取器 → `extractor = text_fallback`，不跳过；每个文件写入 `file_inventory`。
- **Rationale**：kp_admin 1217 个 `.vue` 被固定扩展名清单静默丢弃，是本次识别失败的直接原因。
- **Alternatives**：仅扩展名映射（脆弱、静默丢失）；引入 linguist 类库（体积大、Rust 生态不成熟）。

## R2. 单文件组件：自研拆块，不引入 tree-sitter-vue

- **Decision**：`sfc.rs` 用轻量状态机定位**顶层** `<script ...>` / `<script setup>` / `<template>` 块（忽略注释与字符串内的伪标签），读取 `lang` 属性，输出 `(block_kind, lang, content, line_offset)`；script 块交给 TS/TSX 语法解析，调用点行号加回偏移。
- **Rationale**：只需拿到 script 内容；社区 `tree-sitter-vue` 维护不稳定且会引入新的 C 依赖与构建风险。
- **Alternatives**：tree-sitter-vue（依赖风险）；正则截取（嵌套模板字符串含 `</script>` 时出错）。

## R3. 接口调用点识别

- **Decision**：在 TS/TSX AST 上识别三类写法，输出 `CallSite { raw_method, method, raw_url, norm_path, style, confidence }`：
  - **对象式**：对象字面量同时含 `url`（字符串 / 模板字符串）与可选 `method`；方法缺省时：若对象作为 `request(...)`/`axios(...)`/`http(...)` 的参数 → `GET`，否则 `UNKNOWN`
  - **成员式**：`<expr>.(get|post|put|patch|delete|request)(<url>, ...)`，接收者不限名称（`axios`、`request`、`this.$http`、`service`），第一个参数以 `/` 开头或为模板字符串
  - **fetch**：`fetch(<url>, { method })`
  - 模板字符串 `${x}` → `{}`；字符串拼接 `'/a/' + id` → `/a/{}`；纯变量 → `style = dynamic`，计数不绑定
- 归一化复用 `code_graph::types::normalize_http_path`；**`baseURL` 前缀不拼接**（不同环境前缀不同，对齐按路径后缀匹配，见 R7）。
- **Rationale**：kp_admin 主流写法为对象式 `url: '/admin/...'`，现有正则完全不识别。
- **Alternatives**：继续正则（无法区分注释 / 字符串 / 真实调用，误报高）。

## R4. 入口与路由发现

- **Decision**：
  1. 入口候选：`vue.config.js pages.*.entry` → `vite.config` 的 `build.rollupOptions.input` → `index.html` 中 `<script type="module" src>` → 约定 `src/main.{js,ts}`、`src/index.{js,tsx}`
  2. 从入口沿 `file_imports` 找到包含 `new Router(` / `new VueRouter(` / `createRouter(` / `createBrowserRouter(` / `useRoutes(` 的文件，取其 `routes` 参数
  3. 展开 `routes`：数组字面量元素、展开运算符 `...xxxRouter`、导入的标识符、`concat(...)`，沿导入解析到路由模块文件，递归（深度 ≤ 6，环检测）
  4. 每个路由对象解析 `path / name / title / meta.title / component / children / hidden / meta.hidden / redirect`；`component` 支持 `require(['@/x'], resolve)`、`() => import('@/x')`、导入标识符、`React.lazy(() => import())`
  5. 找不到入口或路由时降级：扫描所有包含路由对象特征（同时含 `path` 与 `component` 键）的数组字面量，标记 `title_source=heuristic`、低可信度
- **Rationale**：用户确认前端以"路由 + 入口文件"为主要结构来源；从入口遍历同时得到可达性。
- **Alternatives**：读菜单配置（用户决定权限 key 自行维护，菜单不作为必需输入）。

## R5. 导入解析与目录穿越防护

- **Decision**：`module_resolver` 解析顺序：用户别名覆盖 → `tsconfig/jsconfig paths` → `vue.config.js / vite.config` 中 `alias`（正则提取 `'@': resolve('src')` 等常见写法）→ 默认 `@ → src` → 相对路径；扩展名补全 `.ts .tsx .js .jsx .vue .mjs`，目录补 `index.*`；`node_modules` 包名不解析（记为外部依赖）。解析结果必须位于仓库根目录内，否则丢弃。
- **Rationale**：kp_admin 路由组件全部使用 `@/pages/...`。

## R6. 页面 → 接口绑定与单归属

- **Decision**：
  - 对每个功能页组件（及其子页面组件）在 `file_imports` 上做 BFS，深度 ≤ 4，跨过 `components/`、`api/`、`service/`、`modules/` 等；收集可达文件中的 call_sites
  - 精化：若页面只导入了 api 文件中的部分具名函数，只计入这些函数体内的调用点（借助现有 `code_symbols` 的 `start_line/end_line` 范围）；无法确定时计入整个文件并降低可信度
  - 单归属：同一 `op` 被多个功能页使用 → 按 `调用次数 desc → 导入距离 asc → 路由路径字典序` 选主功能页，其余写 `relation = ref`
  - 入口不可达文件中的 call_sites → `unassigned` 池
- **Rationale**：满足 FR-009 与 SC-003；具名函数精化避免"导入一个大 api 文件就拿到全部接口"的过度绑定。

## R7. 契约对齐

- **Decision**：契约来源（OpenAPI 事实、业务 MCP 事实、下一期的后端路由符号）以 `METHOD + 归一化路径` 对齐；若前端路径与契约路径不完全相等，允许**后缀匹配**（契约 `/api/v1/admin/x` 以前端 `/admin/x` 结尾）并降为中可信度。对齐成功 → `contract_status = confirmed`。
- **Rationale**：前端常省略网关前缀（`baseURL`）。

## R8. 性能

- **Decision**：复用 `code_files` 的 `(size, mtime, sha256)` 增量判断；单遍历同时产出符号、导入、调用点；BSG 重算只对变化文件影响到的功能页做局部更新（首期允许全量重算 BSG，因其输入是已入库的轻量表，kp_admin 量级 < 1s）。不引入 `rayon`。
- **Rationale**：Tree-sitter 单文件解析为毫秒级，2,000 文件全量约数秒；瓶颈在 I/O 与 SQLite 写入，事务批量写已满足。
- **Alternatives**：并行解析（增加依赖与 SQLite 写竞争，收益不足以覆盖复杂度，留作 1 万文件以上的后续优化）。

## R9. 文档挂载

- **Decision**：`knowledge` 角色事实不生成节点；挂载打分 = 目录相邻（文档路径与页面组件目录共同前缀长度）+ FTS5 命中（功能页标题、路由 name 作为查询词）；分数 ≥ 阈值写 `node_knowledge_links`。默认排除 glob：`**/code-review/**`、`**/AI_CONTEXT.md`、`**/CHANGELOG*`、`**/CLAUDE.md`、`**/AGENTS.md`，可在 `.fde/recognition.json` 修改。

## R10. 人工数据持久化

- **Decision**：`index.sqlite` 已被 `.gitignore` 排除且可重建，因此权限 key、改名、模块移动、锁定字段写入 `.fde/structure-overrides.jsonl`（按结构键 upsert，入 Git）；识别设置（语言覆盖、文档排除、MCP 用途）写入 `.fde/recognition.json`。重建与增量识别时先应用识别结果，再叠加 overrides。
- **Rationale**：换机协作与重建地图不丢人工心血（宪法 §增量演进）。

## R11. 旧算法收敛

- **Decision**：`diff_engine::init::run_initialize_mode` 与 `llm::deterministic_plan` 的代码仓库分支改为调用 `recognition::pipeline`；`deterministic_plan` 仅保留"没有代码仓库、只有 OpenAPI/文档"时的兜底（按 OpenAPI tags 分组）。AI 精修改为对 BSG 的补丁（rename / merge / move / describe），本期实现接口与外键校验，提示词与调用复用 `llm::client`。
