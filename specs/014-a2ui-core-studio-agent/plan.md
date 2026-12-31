# Implementation Plan: 014 — 平台核心基础组件与 Studio × Agent 统一 A2UI 闭环（Phase 1）

**Spec**: [`spec.md`](./spec.md)  
**Created**: 2026-12-31

---

## 1. 总体架构与唯一真源设计

```text
           ┌──────────────────────────────────────────────────────────┐
           │   core-v1.json (唯一组件目录契约 · Go embed & TS 同源)    │
           │   • 4 布局容器 · 10 写态基础 · 5 高密度(含 record_list)   │
           │   • 8 读态/决策控件 · 5 内核协议卡 · 兼容别名映射          │
           └──────────────┬─────────────────────────────┬─────────────┘
                          │                             │
         ┌────────────────▼───────────────┐ ┌───────────▼──────────────────┐
         │   FDE Hub (Go 统一内核)         │ │  packages/a2ui-kit (唯一UI)  │
         │ • bizpack: Catalog 校验 +       │ │  • A2UISurface / Form / View │
         │   UISection + UIView + ValueSet │ │  • 防抖+串行 PATCH 队列      │
         │ • engine: ProjectA2UI +         │ │  • 10 原子 + 5 高密度控件     │
         │   ProjectA2UIView + Surface +   │ │    (含 record_list 可编辑表) │
         │   ValueSetCache.Query + 行Patch │ │  • 8 读态/决策/SVG图表组件    │
         │ • bizruntime: /value-sets +     │ │  • safeUrl + base64Guard     │
         │   /uploads (多租户强隔离)       │ └──────┬───────────────┬───────┘
         └────────────────┬───────────────┘        │               │
                          │                ┌───────▼─────┐  ┌──────▼───────┐
                          ├───────────────►│ FDE Studio  │  │  FDE Agent   │
                          │ /studio/v2/*   │ • Rust落盘  │  │ • 四档路由    │
                          └───────────────►│ • 三栏设计器 │  │ • 真实上传/   │
                            /api/v2/agent  │ • 真试跑器  │  │   远程数据源  │
                                           └─────────────┘  └──────────────┘
```

---

## 2. 跨端契约 1:1 对齐

### 2.1 唯一组件目录真源（`core-v1.json`）
- 落盘 `packages/a2ui-kit/catalog/core-v1.json` 与 `hub/pkg/bizpack/catalog_core_v1.json`（Go `//go:embed`），单测验证两份文件字节/语义严格一致。
- 包含：
  - `version: "1.0"`
  - `components`: 全部允许组件 ID、类别（`layout | input | composite_input | view | protocol`）、`allowed_parents`、`when_to_use`
  - `aliases`: `{ "table_editor": "matrix_editor", "spec_matrix": "matrix_editor", "radio_group": "select", "cascader": "tree_select", "array_editor": "record_list" }`（100% 兼容历史业务包 YAML）

### 2.2 `bizpack` Layer 5 协议扩展（`hub/pkg/bizpack/`）
1. **`ValueSet`（`model.go`）**：新增 `Mode` (`flat|search|tree_lazy|cascader`)、`SearchRequest`、`ResolveRequest`、`ParentParam`、`HasChildrenExpr`、`PathExpr`、`DependsOn []string`。
2. **`UISection` & `UIFieldOverride`（`model_op_ui.go`）**：
   - `UIOverrides` 新增 `Layout []UILayoutGroup`（支持 `stack` / `columns` / `tabs` / `collapsible` 对字段分组，未声明时默认单列线性排列）；
   - `UIFieldOverride` 新增 `Display string`（如 `radio` / `cascader`）、`Multiple bool`、`DependsOn []string`、`Columns []UIRecordColumn`（**`record_list` 可编辑数组表格列配置**）、`NestedMode string`（`expand_row | sub_drawer`）、`SummaryExpr string`、`MinRows int`、`MaxRows int`。
3. **新增 `UIView`（`kind: ui_view`，`model_op_ui.go`）**：
   - 字段：`ID`, `ForOperation`, `Title`, `PreferredSurface`, `Blocks []UIViewBlock`；
   - `UIViewBlock` 支持：`kpi_grid`, `choice_cards`, `data_table`（含 `columns` + `row_actions`）, `detail_card`, `chart`（`line|bar|stacked_bar|area|pie`）, `media_preview`, `markdown_block`, `status_timeline`, `alert_banner`。
4. **静态校验（`validate_refs_ui.go`）**：
   - 校验所有 `widget` / `block.type` 命中 `core-v1.json` 白名单或合法别名；
   - 校验 `ui_view.for_operation` 指向只读操作、`row_actions[].op` 存在；
   - 校验 `legacy_pages[].path` 仅允许 `/` 相对路径（非 `//`）或 `https://` URL，禁止 `javascript:` / `data:` / `vbscript:`。

### 2.3 统一 `A2UISurface` 与 `engine` 投影（`hub/pkg/engine/`）
- **`A2UISurface`（兼容 `A2UIForm` + 读态 `A2UIView`）**：
  ```go
  type A2UISurface struct {
      SurfaceID        string              `json:"surface_id"`
      CatalogVersion   string              `json:"catalog_version"` // "core-v1"
      Mode             string              `json:"mode"`            // "form" | "view" | "mixed"
      Title            string              `json:"title"`
      PreferredSurface string              `json:"preferred_surface"`
      DataModel        map[string]any      `json:"data_model,omitempty"`
      Components       []A2UISurfaceNode   `json:"components,omitempty"`
      Form             *A2UIForm           `json:"form,omitempty"`
      View             *A2UIView           `json:"view,omitempty"`
  }
  ```
- **写态投影增强（`a2ui.go`）**：
  - 对 `matrix_editor`/`table_editor` 每行由 FlowLang 实时求值 `cell.disabled_when`，写入 `_row_disabled` 与 `_row_disabled_reason`；
  - 对 `record_list` 透传 `record_columns`、`nested_mode`、`summary_expr`、`min_rows`、`max_rows`，且对超 500 行设置 `rows_truncated: true` + `total_rows`；
  - 保留 `A2UIForm` 完整兼容，并输出等价的 `A2UISurface` 包装供新端消费。
- **读态投影（新建 `a2ui_view.go`，≤ 300 行）**：
  - `ProjectA2UIView(ctx, opID, data)`：按 `ui_view.blocks` 用 FlowLang 求值并产出 `A2UIView`（同时填充 `DataModel` 与标准 `Blocks`，支持 `row_actions` 预填参数求值）；未配置 `ui_view` 时自动推导（切片 → `data_table`，对象 → `detail_card`）。
- **远程数据源（`value_set.go`）**：
  - 新增 `Query(ctx, principal, id, ValueSetQuery) (*ValueSetPage, error)`，支持 `q`、`parent_id`、`cursor`、`limit`、`ids[]`、`deps`，缓存键包含 `(tenant_id, user_id, policy_epoch, value_set_id, query_digest)`。
- **可编辑数组表格增量 Patch（`draft_patch.go`）**：
  - `DraftPatch` 新增 `RowOp`（`insert_row | update_row | delete_row`）与 `RowID`（稳定 `_row_id`），支持按行键增删改记录数组与嵌套子表，同步升级 `confirm_diff.go` 展示折叠摘要。

### 2.4 Hub `bizruntime` & `agent-web/server` 端点
- Hub `hub/internal/bizruntime/` 新增：
  - `GET /api/v2/bizruntime/packs/{packId}/value-sets/{valueSetId}`
  - `POST /api/v2/bizruntime/packs/{packId}/uploads/{channelId}`
- `agent-web/server/internal/bizsession/` 新增：
  - `GET /api/v2/agent/sessions/{sessionId}/value-sets/{valueSetId}`
  - `POST /api/v2/agent/sessions/{sessionId}/uploads/{channelId}`
  - `BizSessionMessage` 新增 `kind: "a2ui_view"` 与 `a2ui_view` 载荷；`SendMessageRequest` 支持 `prefill` 字段供读态表格/决策卡点击打开草稿。

---

## 3. 共享渲染包 `packages/a2ui-kit/` 结构（严格 ≤ 400 行/文件）

```text
packages/a2ui-kit/
  package.json
  tsconfig.json
  vitest.config.ts
  catalog/
    core-v1.json                   # 组件目录唯一真源
  src/
    index.ts                       # 统一出口
    types.ts                       # A2UISurface / A2UIForm / A2UIView / 回调契约
    catalog.ts                     # 目录加载、别名归一化与校验工具
    security/
      safeUrl.ts                   # legacy_pages 链接安全守卫 + base64Guard
    form/
      useDraftPatchQueue.ts        # 本地缓冲 + 350ms 防抖 + 单飞行串行 PATCH 队列
      LayoutGroupRenderer.tsx      # stack / columns / tabs / collapsible 容器
      A2UIFormPanel.tsx            # 复合表单面板 + 同步状态指示
      A2UIFieldRenderer.tsx        # 字段调度器（含别名归一化）
      AtomicInputs.tsx             # 10 个原子输入控件
      widgets/
        RemoteSelectWidget.tsx     # 远程分页搜索 + depends_on + resolve_by_ids 回显
        TreeSelectWidget.tsx       # 懒加载树 + 服务端路径搜索 + cascader 级联形态
        MediaGalleryWidget.tsx     # 真实上传通道（禁伪造假 URL，禁 Base64）
        MatrixEditorWidget.tsx     # 通用二维矩阵（后端行禁用 + 50 行分页 + 批量填充 + 移动手风琴）
        RecordListWidget.tsx       # 可编辑数组表格（增删行 + 行内控件 + 浅展开/二级抽屉 + 分页）
        RecordSubDrawer.tsx        # 嵌套子表/子表单二级专注抽屉
    view/
      A2UIViewRenderer.tsx         # 读态容器调度（支持 A2UISurface / A2UIView）
      KpiGridBlock.tsx             # KPI 指标与同比差异高亮卡片
      ChoiceCardsBlock.tsx         # 方案对比点选决策卡
      DataTableBlock.tsx           # 排序/筛选/分页 + 行级/批量意图按钮
      DetailCardBlock.tsx          # 对象详情键值卡 + MediaPreviewBlock + MarkdownBlock
      ChartBlock.tsx               # 轻量纯 SVG 图表（line/bar/stacked_bar/area/pie）
      StatusTimelineBlock.tsx      # 流水时间线 + AlertBanner
    styles/
      a2ui.css                     # 统一设计 Token + 桌面/移动响应式样式
```

### Vite / TS 接线
- `agent-web/web` 与 `studio` 均通过 Vite `resolve.alias` 映射 `'@fde/a2ui-kit'` 至 `packages/a2ui-kit/src/index.ts`，配 `dedupe: ['react', 'react-dom', 'lucide-react']` 与 `server.fs.allow`。

---

## 4. Studio 端落盘、UI 设计器与真试跑

1. **Rust 落盘层（`studio/src-tauri/src/bizpack_studio/`）**：
   - 新增 `ui_codec.rs`（读写 `ui/*.yaml`，支持 `kind: ui_section` 与 `kind: ui_view`）；
   - `workspace.rs` / `commands.rs` / `lib.rs` 补齐 `ui_sections` / `ui_views` 加载与 `bizpack_save_ui_section` / `bizpack_save_ui_view` 命令（强制走秘钥红线扫描）。
2. **Studio 前端（`studio/src/bizpack/`）**：
   - 新增 `UiDesignerPane.tsx` 替换静态假 `A2uiPreviewTab`：左/中支持写态 `ui_section`（含 `record_list` 列配置与 `layout` 分组）和读态 `ui_view`（含图表轴与 `row_actions`）可视化覆写 ↔ YAML 源码双切，右侧挂 `@fde/a2ui-kit` 实时切换「桌面 / 移动(375px) / 纯对话降级」预览；
   - `studioAgentClient.ts` & `studioActionExecutor.ts` 新增 `upsert_ui_section` / `upsert_ui_view` 动作卡；
   - `OpsSimulatorDrawer.tsx` & `importFallbacks.ts` 保留完整 `A2UIForm` / `A2UIView` 并直接挂载 `@fde/a2ui-kit` 真填表试跑。

---

## 5. 门禁清单

- `cd hub && go test ./...`
- `cd agent-web/server && go test ./...`
- `cd packages/a2ui-kit && npx vitest run`
- `cd agent-web/web && npm test && npm run build`
- `cd studio && npm test && npm run build`
- `cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test`
- `bash scripts/check-file-size.sh --changed`
