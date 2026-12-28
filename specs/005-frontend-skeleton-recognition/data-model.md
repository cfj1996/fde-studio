# Data Model: 前端业务骨架识别与功能地图

> 存储位置：`<pack>/.fde/index.sqlite`（可重建，不入 Git）；人工数据见 §7（入 Git）。

## 1. `sources`（改）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `role` | TEXT NOT NULL DEFAULT `'auto'` | `auto / structure / contract / knowledge / tooling`。迁移：`ALTER TABLE ... ADD COLUMN`（幂等检测列是否存在） |

默认推导（`role = auto` 时）：`code_repo → structure`、`openapi → contract`、`doc_file/image → knowledge`、`mcp_dev → tooling`（用户在 MCP 配置里改为 `contract` 才参与契约）。

## 2. `file_inventory`（新）——每个文件的解析判定

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `source_id` | TEXT | PK 之一 |
| `file_path` | TEXT | PK 之一，仓库相对路径 |
| `ext` | TEXT | 小写扩展名（无则空） |
| `language` | TEXT | `typescript / tsx / vue_sfc / java / go / markdown / unknown ...` |
| `extractor` | TEXT | `ast_ts / ast_tsx / sfc / ast_java / ast_go / text_fallback / none` |
| `status` | TEXT | `parsed / text_fallback / excluded / failed` |
| `reason` | TEXT | 例：`minified`、`generated`、`over_2mb`、`binary`、`user_rule:<glob>` |
| `decided_by` | TEXT | `extension / content / project_config / user_rule` |

索引：`(source_id, status)`、`(source_id, ext)`。

## 3. `file_imports`（新）——带完整说明符的文件级导入

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `source_id` | TEXT | |
| `from_file` | TEXT | |
| `specifier` | TEXT | 原始说明符，如 `@/api/memberCloud` |
| `to_file` | TEXT NULL | 解析后的仓库相对路径；外部包 / 无法解析为 NULL |
| `imported_names` | TEXT | JSON 数组：`["getList","save"]`；默认导入 `["default"]`；`*` 表示整体 |
| `kind` | TEXT | `static / dynamic_import / require / require_async` |
| `line` | INTEGER | |

PK：`(source_id, from_file, specifier, line)`；索引：`(source_id, to_file)`。

## 4. `call_sites`（新）——接口调用点原始证据

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `site_id` | TEXT PK | `cs_` + sha256(source_id:file:line:raw_url) 前 16 位 |
| `source_id` | TEXT | |
| `file_path` | TEXT | |
| `line` | INTEGER | 已加 SFC 块偏移 |
| `enclosing_symbol_id` | TEXT NULL | 所在函数 / 方法（用于具名导入精化） |
| `raw_method` | TEXT NULL | 代码中原样 |
| `method` | TEXT | `GET/POST/PUT/PATCH/DELETE/UNKNOWN` |
| `raw_url` | TEXT | 原样（含模板） |
| `norm_path` | TEXT NULL | 归一化路径；`dynamic` 时为 NULL |
| `style` | TEXT | `object / member / fetch / text_fallback / dynamic` |
| `confidence` | TEXT | `high / medium / low` |

索引：`(source_id, file_path)`、`(method, norm_path)`。

## 5. 业务结构图（新）

### 5.1 `bsg_nodes`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `key` | TEXT PK | 多仓库隔离键：`<source_id>:dom:<slug>` / `<source_id>:mod:<dom>/<slug>` / `<source_id>:feat:<route path>` / `<source_id>:sub:<route path>`；跨仓共享操作键 `op:<METHOD> <norm_path>` |
| `kind` | TEXT | `domain / module / feature / subpage / operation` |
| `parent_key` | TEXT NULL | operation 的 parent 为主功能页 |
| `title` | TEXT | 识别名称 |
| `title_source` | TEXT | `route_title / route_name / router_file / directory / lexicon / heuristic / ai / manual` |
| `confidence` | REAL | 0–1 |
| `source_id` | TEXT | 来源仓库（多仓库隔离） |
| `permission_key` | TEXT NULL | 权限 key 缓存列（与 `.fde/structure-overrides.jsonl` 同步，供 `viewport_enrich` 零磁盘 IO 批量查询） |
| `evidence_json` | TEXT | 例：`{"routeFile":"src/router/marketingRouter.js","line":12,"component":"src/pages/video/index.vue"}` |
| `updated_at` | TEXT | |

校验：`kind=feature` 必须有 `parent_key`（模块）；`kind=operation` 的 `key` 必须能在 `call_sites` 或契约事实中找到证据。

### 5.2 `bsg_edges`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `from_key` / `to_key` / `kind` | TEXT | PK 三元组；`kind`：`contains / page_calls / ref / aligns_with / navigates_to` |
| `confidence` | REAL | |
| `evidence_json` | TEXT | 例：`{"callSites":["cs_..."],"importDistance":2}` |

### 5.3 `feature_operations`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `feature_key` | TEXT | PK 之一 |
| `op_key` | TEXT | PK 之一 |
| `relation` | TEXT | `owned / ref` |
| `call_count` | INTEGER | |
| `import_distance` | INTEGER | |
| `light_state` | TEXT | `dark / warm / lit / released`（仅 `owned` 有意义） |
| `contract_status` | TEXT | `draft / confirmed` |
| `contract_fact_id` | TEXT NULL | 对齐到的契约事实 |
| `param_skeleton_json` | TEXT | 由调用处 `data/params` 推断的字段名（草稿契约） |

不变量：每个 `op_key` 恰有一条 `relation = owned`；未归属操作 `feature_key = 'unassigned'`。

### 5.4 `node_knowledge_links`

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `node_key` | TEXT | 功能页 / 模块结构键 |
| `fact_id` | TEXT | 文档事实 |
| `score` | REAL | |
| `method` | TEXT | `path_proximity / fts / both` |

PK：`(node_key, fact_id)`。

## 6. `recognition_reports`（新）

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `report_id` | TEXT PK | |
| `created_at` | TEXT | |
| `metrics_json` | TEXT | 见下 |

`metrics_json`：

```json
{
  "files": { "parsed": 0, "textFallback": 0, "excluded": 0, "failed": 0, "unparsedByExt": { "xyz": 3 } },
  "callSites": { "total": 0, "uniqueOperations": 0, "dynamic": 0, "methodUnknown": 0 },
  "routes": { "total": 0, "features": 0, "subpages": 0, "titleFromRoute": 0, "duplicateConflicts": 0 },
  "binding": { "ownedOperations": 0, "unassignedOperations": 0, "bindingRate": 0.0 },
  "naming": { "duplicateTitleRate": 0.0, "verbOnlyTitles": 0 },
  "contracts": { "confirmed": 0, "draft": 0 },
  "entry": { "entryFiles": ["src/main.js"], "routerFiles": ["src/router/index.js"], "fallbackHeuristic": false }
}
```

## 7. 入 Git 的人工数据

### 7.1 `.fde/structure-overrides.jsonl`

每行一个结构键的人工修改，按 `key` upsert：

```json
{"key":"feat:/cloudSetting","title":"云仓配置","permissionKey":"profit:cloud:setting","moveTo":"mod:profit/profitDeploy","lockedFields":["title","permissionKey"],"updatedAt":"2026-12-28T12:00:00Z"}
```

### 7.2 `.fde/recognition.json`

```json
{
  "langRules": [{ "glob": "src/legacy/**/*.tpl", "language": "html", "extractor": "text_fallback" }],
  "aliases": { "@": "src", "~": "src" },
  "entryFiles": [],
  "docExcludeGlobs": ["**/code-review/**", "**/AI_CONTEXT.md", "**/CHANGELOG*", "**/CLAUDE.md", "**/AGENTS.md"],
  "sourceRoles": { "src_secure-filesyste_4cd2ce62": "tooling" }
}
```

## 8. 与地图的投影关系

| BSG | 地图 `map_nodes` | 说明 |
| --- | --- | --- |
| `domain` | level 0 | `node_id = {ns}.dom.{slug}` |
| `module` | level 1 | `node_id = {ns}.mod.{dom}.{slug}` |
| `feature` | level 2 | `node_id = {ns}.feat.{slug}`；`fact_count` = 自有接口数；`subtitle` = 路由路径 |
| `subpage` / `operation` | 不投影为节点 | 在功能卡内展示（`feature_get_detail`） |
| `page_calls`（跨功能 `navigates_to`） | `map_edges` `handoff` | 本期仅投影显式路由跳转 |

功能页 `light_state` 汇总规则：自有操作全部 lit → `lit`；全部 released → `released`；部分 → `warm`；无自有操作或全部 dark → `dark`。
