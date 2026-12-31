# Feature Specification: 014 — 平台核心基础组件与 Studio × Agent 统一 A2UI 闭环（Phase 1）

**Feature ID**: `014-a2ui-core-studio-agent`  
**Status**: Approved (Aligned with A2UI 1.0 Core Principles)  
**Owner**: FDE Studio & FDE Agent & FDE Hub  
**Created**: 2026-12-31

---

## 1. 背景与定位（克制、轻薄、跨行业、对齐 A2UI 1.0）

A2UI 在 FDE 平台中的定位**不是**替代老 ERP/CRM 80 字段建档页的低代码自由拖拽画布，而是 **「确定性 AI 执行引擎的轻量补参器 + 决策/可视化展示器 + 差异确认门禁」**。

对标 Google A2UI 1.0 核心原则（有限受控原生目录 + 唯一真源 `catalog.json` + 布局与 `dataModel` 分离 + 确定性快路径 + 本地绑定不逐字发请求），一期聚焦打造 **100% 跨行业通用的核心基础组件目录** 与 **Studio ↔ Hub ↔ Agent 统一闭环**：

1. **统一 `A2UISurface` 协议（写态 + 读态 + 混合同屏同构）**：底层以 `A2UISurface`（扁平受控组件节点 + 独立 `dataModel` + 受控 `actions`）作为统一投影模型，兼容现有 `A2UIForm` 写草稿结构；一期由 `ui_section` / `ui_view` 确定性编译下发，未来无缝支持 AI 现场按目录动态混拼读+写界面，无需推倒重来。
2. **唯一真源组件目录 `catalog.json`**：一份机器可读目录契约同时驱动 Go 静态校验、TS 渲染器、Studio 属性配置器与 Studio AI Prompt，彻底杜绝前后端漂移。
3. **双端同源渲染包 `packages/a2ui-kit`**：`studio/`（实时预览 + 试跑验证）与 `agent-web/`（运行态）共用同一套原生 React 渲染引擎，并清理零引用的历史重影包 `packages/agent-ui/`。
4. **核心基础组件 100% 跨行业通用（保留可编辑数组表格 `record_list`）**：剔除行业专属硬编码（`spec_matrix` 仅作电商兼容别名），强化跨行业必备的 **可编辑数组表格（`record_list`，支持自由增删行、行内轻量展开与二级专注抽屉 `sub_drawer`）**、**通用二维矩阵（`matrix_editor`）**、**方案对比决策卡（`choice_cards`）**、**轻布局容器（`stack`/`columns`/`tabs`/`collapsible`）** 与 **只读图文/凭证预览（`media_preview`/`markdown_block`）**。
5. **彻底修复运行态断链与 Studio 失明**：
   - 修复写表单按键直发 PATCH 必爆 409 的并发缺陷（本地缓冲 + 350ms 防抖 + 单飞行串行队列）；
   - 后端 FlowLang 引擎实时求值行禁用态，消灭前端表达式硬编码；
   - 升级 `ValueSet` 支持分页搜索、树懒加载、`depends_on` 级联与 `resolve_by_ids` 回显，打通 Hub `/value-sets/{id}` 与 `/uploads/{channelId}` 真实端点；
   - Rust 层打通 `ui/*.yaml` 读写与秘钥红线扫描，Studio 升级三栏声明式 UI 设计器与真可填试跑器。

### 明确的非目标（Phase 2 预留，本期不做）
- 不建行业插件商店、不内置第三方地图/省市区等重型外源数据包；
- 不做自研 iframe 沙箱插件生态（Phase 2 对齐 MCP Apps SEP-1865 弹窗/右侧画布沙箱扩展）；
- 不做自由坐标拖拽低代码画布，不重画老系统 80 字段巨型建档页（继续通过 `legacy_pages` 安全跳转老页面）。

---

## 2. 一期平台核心基础组件目录（唯一真源 `catalog.json`，100% 原生 React）

| 分类 | 组件 ID | 职责与适用场景 | 关键不变量 |
| :--- | :--- | :--- | :--- |
| **1. 轻布局与渐进披露容器 (4)** | `stack`, `columns`, `tabs`, `collapsible` | 受控分组、双栏排版、多 Tab 切换、高级选填项默认折叠 | 仅声明式分组与 `allowed_parents` 约束，严禁自由坐标拖拽 |
| **2. 写态基础输入控件 (10)**<br>*(Schema 自动推导)* | `text_input`, `textarea`, `number_input`, `decimal_input`, `switch`, `select`（含 `display: dropdown \| radio`）, `multi_select`, `date_picker`, `date_range_picker`, `tags_input` | `operation.input` 自动推导，零 YAML 即可用 | `decimal_input` 全程传十进制字符串（禁转 JS `number`）；`null` 显式展示「未设置/未核实」绝不静默转 `0` |
| **3. 写态高密度业务控件 (5)**<br>*(100% 跨行业通用)* | `remote_select`, `tree_select`（兼 `display: tree \| cascader`）, `media_gallery`, `matrix_editor`（兼容旧 `table_editor`/`spec_matrix` 别名）, **`record_list`（可编辑数组表格）** | 仅依赖客户 `value_set` / `upload_channel` / 草稿 Schema，零第三方数据依赖 | **`record_list` 支持动态增删多行记录、单元格复用全部基础/远程控件、行内轻量展开或二级专注抽屉 `sub_drawer`、稳定 `_row_id` 增量 Patch**；所有多行表强制单页 ≤ 50 行分页、后端硬上限 ≤ 500 行；`media_gallery` 严禁 Base64 |
| **4. 读态展示与决策控件 (8)**<br>*(对接 FlowLang 读编排)* | `kpi_grid`（含同比/差异高亮）, `choice_cards`（方案对比点选卡）, `data_table`（分页/排序/筛选/行级与批量意图按钮）, `detail_card`, `chart`（纯 SVG：`line`/`bar`/`stacked_bar`/`area`/`pie`）, `media_preview`（图片/PDF 凭证预览）, `markdown_block`（受限纯文本渲染，禁原始 HTML）, `status_timeline` / `alert_banner` | 绑定 `kind: ui_view`（无声明时自动推导表格/详情卡），也支持嵌入统一 `A2UISurface` | 纯展示 + 声明式意图按钮（仅派发 `trigger_op` / `open_draft`，绝不直写）；敏感业务数字由服务端直注 `dataModel`，不经 LLM 转抄 |
| **5. 协议安全门禁卡 (5)**<br>*(内核锁定，不可覆写)* | `confirm_diff`, `disambiguate_card`, `oauth_prompt`, `execution_report`, `fallback_question` | 写操作差异对比、同名消歧、OAuth 鉴权、执行回读、降级问答 | 写操作变更确认与一次性 `confirm_token` 唯一收口在 `confirm_diff` |

---

## 3. DDD 限界上下文与领域边界

| 限界上下文 | 模块路径 | 核心职责与领域不变量 |
| :--- | :--- | :--- |
| **`catalog`（组件目录唯一真源）** | `packages/a2ui-kit/catalog/core-v1.json` + Go 嵌入式副本 `hub/pkg/bizpack/catalog_core_v1.json` | 唯一组件白名单（component ID、props 约束、`allowed_parents`、aliases、AI `when_to_use`）；Go 与 TS 均有单元测试做一致性校验，防漂移。 |
| **`pack`（协议与静态校验）** | `hub/pkg/bizpack/` | 1. 扩展 `ValueSet` 支持 `mode` (`flat\|search\|tree_lazy\|cascader`)、`search_request`、`resolve_request`、`parent_param`、`has_children_expr`、`path_expr`、`depends_on`；<br>2. 新增 `UIView` (`kind: ui_view`) 支持布局块与 8 类读态/决策控件及 `row_actions`；<br>3. 扩展 `UIFieldOverride` 支持 `record_list` 列定义 (`columns`)、`nested_mode` (`expand_row\|sub_drawer`)、`summary_expr`、`depends_on`、`display`、`multiple` 及 `layout` 分组 (`tabs`/`collapsible`/`columns`)；<br>4. 静态校验 `validate_refs_ui.go`：校验控件名属于 `core-v1` 目录或其合法别名、`ui_view.for_operation` 必须只读、`row_actions.op` 存在、且 **`legacy_pages.path` 严禁 `javascript:` / `data:` / `vbscript:` / 协议相对 URL `//`**。 |
| **`engine`（投影与草稿引擎）** | `hub/pkg/engine/` | 1. `ProjectA2UI`：对 `matrix_editor`/`table_editor` 每行用 FlowLang 实时求值 `cell.disabled_when` 输出 `_row_disabled` / `_row_disabled_reason`；实施单表 ≤ 500 行上限与截断标记；透传 `record_list` 列配置与 `depends_on`；同步产出统一 `A2UISurface` 投影；<br>2. `ProjectA2UIView`：将读查询结果按 `ui_view`（或自动推导）投影为 `A2UISurface`（含独立 `dataModel` + `blocks`）；<br>3. `ValueSetCache.Query`：支持 `q` 搜索、`parent_id` 懒加载、`cursor`/`limit` 分页、`ids[]` 回显解析与 `deps` 级联，按 `(tenant_id, user_id, policy_epoch)` 强隔离；<br>4. `PatchDraft`：支持 `record_list` 基于稳定 `_row_id` 的 `insert_row` / `update_row` / `delete_row` 增量补丁。 |
| **`bizruntime`（多租户运行时 API）** | `hub/internal/bizruntime/` | 新增 2 个员工鉴权 + 多租户隔离端点：<br>- `GET /api/v2/bizruntime/packs/{packId}/value-sets/{valueSetId}`<br>- `POST /api/v2/bizruntime/packs/{packId}/uploads/{channelId}` |
| **`agent`（会话编排与前端展示）** | `agent-web/server/` + `agent-web/web/` | 1. `bizsession` 透传读态 `a2ui_view` / `a2ui_surface`、转发 `value_set` 与 `upload`、支持 `row_actions` 带 `prefill` 打开草稿；<br>2. `BizAgentView` 严格按 `preferred_surface` 路由四档展示（`inline_card` / `side_panel` / `hosted_view` / `degraded`），挂载 `@fde/a2ui-kit` 本地防抖串行 PATCH 与真实回调。 |
| **`studio`（研发台与本地落盘）** | `studio/src-tauri/` + `studio/src/` + `hub/pkg/studioserver/` | 1. Rust 补齐 `ui/*.yaml` 加载、`bizpack_save_ui_section` / `bizpack_save_ui_view` 落盘与秘钥扫描；<br>2. `studioserver.SimulateTurn` 透传完整 `A2UIForm` / `A2UIView`，前端废除字符串降维；<br>3. Studio 新增三栏声明式 UI 设计器（复用 `@fde/a2ui-kit` 实时桌面/移动/降级预览）、AI `upsert_ui_section` / `upsert_ui_view` 动作卡，以及挂载真实可编辑组件的试跑器。 |

---

## 4. BDD 验收场景清单（Given / When / Then）

- **S1 — 写表单自动推导与防抖串行 PATCH（零 409 风暴）**：连续快速输入 10 次字段修改，界面无回弹，仅在停顿 350ms 后串行合并 PATCH，0 次 409 冲突，`decimal_input` 全程保持字符串精确值。
- **S2 — 后端 FlowLang 动态求值行禁用态**：`cell.disabled_when: "row.stock == 0 || row.locked == true"` 由后端实时算出 `_row_disabled` / `_row_disabled_reason`，前端零硬编码表达式判断。
- **S3 — 可编辑数组表格 `record_list`（增删行 + 单元格控件 + 二级抽屉嵌套 + 稳定 `_row_id`）**：用户动态新增/删除行、在单元格使用基础/远程控件、点击嵌套子表列打开二级专注抽屉 `sub_drawer` 编辑并回写主行摘要；发出携带稳定 `_row_id` 的增量 Patch；`ConfirmDiffCard` 以折叠摘要展示多行变更。
- **S4 — 远程搜索、`depends_on` 级联与 `resolve_by_ids` 编辑回显**：编辑已有草稿时调用 Hub `value-sets?ids=...` 将 ID 回显为中文名；切换上游依赖字段自动清空下游并重查；生产态未注入回调时明确报错，禁假选项回退。
- **S5 — 懒加载树选择与服务端带路径搜索**：展开节点按 `parent_id` 懒加载子层；关键词搜索走服务端返回带面包屑路径的扁平命中项，兼容 `cascader` 级联视图。
- **S6 — 真实图片上传通道与禁 Base64 红线**：multipart 上传走 Hub `/uploads/{channelId}` 校验魔数与大小并返回真实 `asset_id + url`，严禁 Base64 或伪造本地假 URL。
- **S7 — 读态可视化（`kpi_grid` / `choice_cards` / `chart` / `data_table` / `media_preview` / `markdown_block`）与统一 `A2UISurface`**：FlowLang 读查询结果通过 `dataModel` 路径绑定渲染，点击 `choice_cards` 或 `data_table` 行按钮带 `prefill` 打开写草稿，绝不直写。
- **S8 — 轻布局容器（`columns` / `tabs` / `collapsible`）与 Agent 四档自适应呈现**：表单高级字段默认折叠；桌面端严格区分 `inline_card` / `side_panel` / `hosted_view` / `degraded`，移动端自动切全屏 Sheet + 手风琴。
- **S9 — Studio Rust `ui/*.yaml` 读写 + 三栏声明式 UI 设计器 + AI 改 UI 动作卡**：编辑 `ui_section` / `ui_view` 或采纳 AI 动作卡后真实落盘 `ui/*.yaml` 并经秘钥扫描；右侧 `@fde/a2ui-kit` 实时切换桌面/移动/降级预览。
- **S10 — Studio 试跑验证所见即所得**：试跑器直接渲染完整 `A2UIForm` / `A2UIView`（含 `record_list` 与图表），支持真填表 `draft_patch` → 差异确认 → 执行闭环。
- **S11 — 安全与多租户隔离阻断**：`legacy_pages` 拦截 `javascript:` 与非法协议；跨租户 `value_set`/`upload` 返回 `404`、未认证返回 `401`；未知组件被 `catalog.json` 白名单拒收；超 500 行输入触发截断保护。
- **S12 — 去重影清理与模块化门禁**：移除零引用的旧 `packages/agent-ui/`，全仓 Go / TS / Rust 测试与构建全绿，`bash scripts/check-file-size.sh --changed` 全绿。
