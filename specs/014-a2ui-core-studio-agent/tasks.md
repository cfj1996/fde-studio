# Tasks: 014 — 平台核心基础组件与 Studio × Agent 统一 A2UI 闭环（Phase 1）

**Spec**: [`spec.md`](./spec.md) | **Plan**: [`plan.md`](./plan.md)  
**Workflow**: Strict TDD（Red → Green → Refactor）+ 模块化行数门禁

---

## M1 · 组件目录唯一真源与 `bizpack` 协议扩展（`hub/pkg/bizpack/`）
- [ ] **T1.1 [Test → Impl]** 创建唯一真源组件目录 `packages/a2ui-kit/catalog/core-v1.json` 与 Go 嵌入副本 `hub/pkg/bizpack/catalog_core_v1.json`（含布局/基础/高密度 `record_list` & `matrix_editor`/读态与决策控件 + 兼容别名）及目录加载与白名单校验函数
- [ ] **T1.2 [Test → Impl]** 扩展 `ValueSet` 模型（`mode`, `search_request`, `resolve_request`, `parent_param`, `has_children_expr`, `path_expr`, `depends_on`）与 `load.go` / `validate.go` 引用校验
- [ ] **T1.3 [Test → Impl]** 在 `model_op_ui.go` 新增 `UIView`（`kind: ui_view`）、`UILayoutGroup`（`stack`/`columns`/`tabs`/`collapsible`）与 `UIFieldOverride` 的 `record_list` 可编辑数组表格列配置（`columns`, `nested_mode`, `summary_expr`, `min_rows`, `max_rows`, `depends_on`, `display`, `multiple`），接入 `load.go` 与 `jcs_closure.go`
- [ ] **T1.4 [Test → Impl]** 升级 `validate_refs_ui.go`：校验所有 `widget`/`block.type` 属于 `core-v1` 目录、`ui_view.for_operation` 只读、`row_actions.op` 存在、`legacy_pages[].path` 拦截 `javascript:` / `data:` / `//`
- [ ] **T1.5 [Gate]** 运行 `cd hub && go test ./pkg/bizpack/...` 全绿

## M2 · `engine` 统一 `A2UISurface` 投影、可编辑表增量 Patch 与远程数据源（`hub/pkg/engine/`）
- [ ] **T2.1 [Test → Impl]** 升级 `a2ui.go`：对 `matrix_editor`/`table_editor` 每行由 FlowLang 实时求值 `cell.disabled_when` 输出 `_row_disabled` / `_row_disabled_reason`；实施单表 ≤ 500 行上限与截断标记；透传 `record_list` 列配置、`layout` 分组与 `depends_on`；新增 `A2UISurface` 统一投影包装
- [ ] **T2.2 [Test → Impl]** 新建 `a2ui_view.go` 实现 `ProjectA2UIView`：支持 8 类读态/决策控件（含 `choice_cards` / `media_preview` / `markdown_block` / `chart` / `data_table` + `row_actions` 预填）与独立 `dataModel` 注入，以及无 `ui_view` 时的自动推导
- [ ] **T2.3 [Test → Impl]** 升级 `value_set.go` 实现 `Query(ctx, principal, id, ValueSetQuery)`（支持 `q` 分页搜索、`parent_id` 懒加载、`ids[]` 回显解析、`deps` 级联与租户/用户/`pe` 缓存隔离）
- [ ] **T2.4 [Test → Impl]** 升级 `draft_patch.go` 与 `confirm_diff.go` 支持 `record_list` 基于稳定 `_row_id` 的 `insert_row` / `update_row` / `delete_row` 增量补丁与嵌套行折叠确认摘要
- [ ] **T2.5 [Gate]** 运行 `cd hub && go test ./pkg/engine/...` 全绿

## M3 · Hub `bizruntime` & `agent-web/server` 运行时端点打通
- [ ] **T3.1 [Test → Impl]** 在 `hub/internal/bizruntime/` 新增 `runtime_service_assets.go` 并在 `handler_runtime.go` 注册 `GET /api/v2/bizruntime/packs/{packId}/value-sets/{valueSetId}` 与 `POST /api/v2/bizruntime/packs/{packId}/uploads/{channelId}`（含 401/404 跨租户隔离、魔数校验与熔断单测）
- [ ] **T3.2 [Test → Impl]** 升级 `agent-web/server/internal/bizsession/`：`RunReadOperation` 产出并透传 `a2ui_view`（`kind: a2ui_view`）；`SendMessageRequest` 支持 `prefill`；新增会话级 `value-sets` 与 `uploads` 代理端点并补齐单测
- [ ] **T3.3 [Gate]** 运行 `cd hub && go test ./...` 与 `cd agent-web/server && go test ./...` 全绿

## M4 · 共享渲染包 `packages/a2ui-kit/`（核心基础组件 + 防抖队列 + 可编辑数组表 + 图表）
- [ ] **T4.1 [Init]** 创建 `packages/a2ui-kit/` 工程（`package.json`, `tsconfig.json`, `vitest.config.ts`, `src/types.ts`, `src/catalog.ts`, `src/security/safeUrl.ts`, `src/styles/a2ui.css`），含 Go↔TS 目录一致性校验单测
- [ ] **T4.2 [Test → Impl]** 实现 `form/useDraftPatchQueue.ts`（本地状态缓冲 + 350ms 防抖合并 + 单飞行串行 PATCH 队列，验证连续 10 次输入零 409）
- [ ] **T4.3 [Test → Impl]** 实现轻布局容器（`stack`/`columns`/`tabs`/`collapsible`）、10 个原子输入控件（`AtomicInputs.tsx`）与 `A2UIFormPanel.tsx`（含 `safeLegacyUrl` 守卫）
- [ ] **T4.4 [Test → Impl]** 实现 5 个高密度通用控件：`RemoteSelectWidget`（真实搜索+`depends_on`+`resolve_by_ids` 回显，生产禁假数据）、`TreeSelectWidget`（懒加载树+服务端面包屑搜索+`cascader` 形态）、`MediaGalleryWidget`（真实上传通道，禁伪造 URL/Base64）、`MatrixEditorWidget`（消费后端 `_row_disabled` + 50 行分页 + 批量填充 + 移动手风琴）、**`RecordListWidget` + `RecordSubDrawer`（可编辑数组表格：增删行 + 行内基础/远程控件 + 浅展开/二级抽屉 + 稳定 `_row_id` + 50 行分页）**
- [ ] **T4.5 [Test → Impl]** 实现读态 8 类展示与决策控件：`A2UIViewRenderer`、`KpiGridBlock`、`ChoiceCardsBlock`、`DataTableBlock`（排序/筛选/分页/行级与批量意图按钮）、`DetailCardBlock`（含 `MediaPreviewBlock` 与受限 `MarkdownBlock`）、`ChartBlock`（纯 SVG `line`/`bar`/`stacked_bar`/`area`/`pie`）、`StatusTimelineBlock`
- [ ] **T4.6 [Gate]** 运行 `packages/a2ui-kit` 全量 Vitest 单测全绿

## M5 · Agent Web 接入 `packages/a2ui-kit` 与四档自适应呈现（`agent-web/web/`）
- [ ] **T5.1 [Wire]** 在 `agent-web/web/` 配置 `@fde/a2ui-kit` 别名，迁移 `BizAgentView.tsx` 与 `MessageCardList.tsx` 使用共享包
- [ ] **T5.2 [Test → Impl]** 实现四档展示路由（`inline_card` 对话内嵌 / `side_panel` 右侧抽屉 / `hosted_view` 宽画布 / `degraded` 纯对话）+ 读态 `a2ui_view` / `choice_cards` / `data_table` 渲染与点击带 `prefill` 打开写草稿
- [ ] **T5.3 [Test → Impl]** `BizSessionClient` 接入真实 `queryValueSet` / `uploadMedia` 接口并透传给 `<A2UIFormPanel>`
- [ ] **T5.4 [Gate]** 运行 `cd agent-web/web && npm test && npm run build` 全绿

## M6 · Studio Rust 落盘、三栏声明式 UI 设计器与真试跑（`studio/` + `hub/pkg/studioserver/`）
- [ ] **T6.1 [Test → Impl]** Rust 后端新增 `ui_codec.rs`，在 `workspace.rs` / `commands.rs` / `lib.rs` 实现 `ui/*.yaml` 加载与 `bizpack_save_ui_section` / `bizpack_save_ui_view`（含秘钥红线扫描与 `cargo test` 单测）
- [ ] **T6.2 [Test → Impl]** `hub/pkg/studioserver/simulate.go` 透传完整 `A2UIForm` 与 `A2UIView`；前端 `importFallbacks.ts` 保留完整字段结构不再降维
- [ ] **T6.3 [Test → Impl]** Studio 配置 `@fde/a2ui-kit` 别名，新建 `UiDesignerPane.tsx` 替换静态假 `A2uiPreviewTab`（支持写态 `ui_section` 含 `record_list` 与读态 `ui_view` 属性覆写 ↔ YAML 双切 + 右侧桌面/移动/降级实时预览），扩展 `studioAgentClient.ts` & `studioActionExecutor.ts` 支持 `upsert_ui_section` / `upsert_ui_view`
- [ ] **T6.4 [Test → Impl]** 改造 `OpsSimulatorDrawer.tsx` 直接挂载 `@fde/a2ui-kit` 真实 `<A2UIFormPanel>` 与 `<A2UIViewRenderer>`，跑通试跑填表 `draft_patch` → 差异确认 → 执行闭环
- [ ] **T6.5 [Gate]** 运行 `cd studio && npm test && npm run build` 与 `cd studio/src-tauri && cargo test` 全绿

## M7 · 清理历史重影与全仓门禁验收
- [ ] **T7.1 [Cleanup]** 移除零引用的历史 `packages/agent-ui/`
- [ ] **T7.2 [Gate]** 全仓运行 Go / Vitest / Build / Cargo 测试及 `bash scripts/check-file-size.sh --changed` 全绿
- [ ] **T7.3 [Smoke]** 关键 HTTP 接口正常与异常冒烟验证
