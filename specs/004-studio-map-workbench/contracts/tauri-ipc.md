# Contract: FDE Studio Tauri Rust IPC（工作区、万级地图引擎与资料管道）

**Feature**: `004-studio-map-workbench`  
**Owner**: `studio/src-tauri/src/` ↔ `studio/src/ipc/studioEngineBridge.ts`  
**Mode**: Tauri Desktop 原生走 Rust IPC；纯浏览器开发/Vitest 单元测试提供显式同构内存适配器（仅用于测试与浏览器预览，桌面生产态强制走真实 SQLite）。

---

## 1. 租户与项目管理 IPC（Card Grid）

### `workspace_list_projects`
- **Input**: `{ tenantId: string }`
- **Output**:
```json
{
  "projects": [
    {
      "projectId": "proj_mall",
      "tenantId": "tenant_001",
      "name": "商城系统",
      "namespace": "mall",
      "packDir": "/Users/dev/packs/mall",
      "sourceCount": 4,
      "litCount": 6,
      "totalCount": 24,
      "pendingProposalCount": 2,
      "latestReleaseVersion": "1.0.0",
      "updatedAt": "2026-12-28T14:00:00Z"
    }
  ]
}
```

### `workspace_create_project`
- **Input**: `{ tenantId: string, name: string, namespace: string, packDir: string, templateId?: string, description?: string }`
- **Behavior**:
  1. 校验 `namespace` 匹配 `^[a-z][a-z0-9_-]*$` 且路径安全（无目录穿越）。
  2. 初始化本地 Git 仓、`.gitignore`（强制包含 `.fde-local.json`、`.fde/index.sqlite*`）、标准空 `BusinessPack`（或标杆模板）及 `.fde/workspace.json` + `.fde/index.sqlite`。
  3. 登记到当前 `tenantId` 的 `projects.json`。
- **Output**: `{ project: ProjectCardSummary }`

### `workspace_open_project`
- **Input**: `{ tenantId: string, packDir: string }`
- **Behavior**:
  - 校验路径下存在 `pack.yaml`；若缺少 `.fde/index.sqlite`（旧项目或换机拉取的 Git 仓），自动从 `capabilities/*.yaml` + `.fde/overrides/*.jsonl` 重建热库并刷新 R-Tree / FTS5。
- **Output**: `{ project: ProjectCardSummary, viewport: { x: number, y: number, zoom: number } }`

### `workspace_import_archive`
- **Input**: `{ tenantId: string, archivePath: string, mode: "readonly_preview" | "fork_new", targetDir?: string, newName?: string }`
- **Behavior**: 解压校验 `.fdepack.tar.gz`，只读模式解压至租户隔离临时预览目录并标记 `readOnly: true`；Fork 模式在 `targetDir` 初始化独立可编辑项目工作区。

### `workspace_rename_project` & `workspace_remove_project`
- **`workspace_rename_project`**: Input `{ tenantId: string, projectId: string, newName: string }` → 更新 `projects.json` 与 `.fde/workspace.json` 中的项目展示名。
- **`workspace_remove_project`**: Input `{ tenantId: string, projectId: string }` → 仅从该租户 `projects.json` 注册表移除卡片索引，**不删除**磁盘项目文件。

---

## 2. 万级能力地图视口查询与空间操作 IPC

### `map_query_viewport`
- **Input**:
```json
{
  "packDir": "/Users/dev/packs/mall",
  "bounds": { "minX": -1200, "minY": -800, "maxX": 1800, "maxY": 1200 },
  "zoom": 0.65,
  "stateFilter": ["dark", "warm", "lit", "released"],
  "domainId": null,
  "maxNodes": 1500
}
```
- **Behavior**:
  - `zoom < 0.25`：直接走常规 `idx_nodes_level_state` 查询 `level = 0`（不扫 R-Tree，`< 0.5ms`）与 `edge_kind = 'domain_agg'`。
  - `0.25 <= zoom < 0.55`：走常规索引查 `level IN (0, 1)`（域 + 子模块）与 `edge_kind IN ('domain_agg', 'module_agg')`。
  - `zoom >= 0.55`：走仅索引 `level = 2` 的 `map_nodes_rtree` 空间索引查视口内可见能力节点（自动叠加所属域原点偏移）与可见边。
- **Performance Target**: 50,000 节点库下 P95 `< 2ms`。
- **Output**: `{ lodLevel: 0 | 1 | 2, nodes: MapNodeView[], edges: MapEdgeView[], stats: { totalCount, litCount, releasedCount, pendingProposals } }`

### `map_search_fts`（`⌘K` 毫秒全局检索）
- **Input**: `{ packDir: string, query: string, entityTypes?: string[], limit?: number }`
- **Output**: `{ hits: Array<{ entityType, entityId, domainId, title, snippet, position?: { x, y } }>, elapsedMs: number }`

### `map_mutate_node`
- **Input**:
```json
{
  "packDir": "/Users/dev/packs/mall",
  "nodeId": "mall.orders.refund",
  "patch": { "title": "发起部分退款", "excluded": false, "position": { "x": 420, "y": 180 } },
  "lockFields": ["title"],
  "markReviewed": false
}
```
- **Behavior**:
  1. 写入 SQLite `map_nodes` + 原子更新 `map_nodes_rtree` + `search_fts`。
  2. 将 `lockFields`、域内相对坐标及关联 `source_fact` 最小摘要快照合并写入 `.fde/overrides/<domain_id>.jsonl`（双轨进 Git，换机无本地代码仓仍不断链）。
  3. 重新执行节点点亮 6 项硬门槛校验，自动计算最新 `light_state`（若改动核心字段且未 `markReviewed`，`lit`/`released` 自动回退 `warm`）并同步更新父模块/父域聚合计数。
- **Output**: `{ node: MapNodeView, domainStats: DomainProgressSummary }`

### `map_run_domain_layout`
- **Input**: `{ packDir: string, domainId?: string }`
- **Behavior**: 在 Rust 后台线程对指定域（或全部域分治）执行层级布局并批量更新 `map_nodes` 与 `map_nodes_rtree`。

---

## 3. 全模态资料接入、后台异步抽取与 3-Way Diff IPC

### `source_add_and_index`
- **Input**: `{ packDir: string, kind: SourceKind, name: string, locator: string, options?: Record<string, unknown> }`
- **Behavior**: 登记到 `sources` 表与 `.fde/workspace.json`，将文件/图片复制至 `.fde/blobs/<sha256>`（如适用），启动 Rust 后台异步 `IngestionJob`，通过 Tauri 事件 `studio://ingestion-progress` 持续推送 `{ jobId, sourceId, status, processed, total, currentItem }`。
- **Output**: `{ source: SourceRecord, jobId: string }`

### `source_control_job`
- **Input**: `{ packDir: string, jobId: string, action: "pause" | "resume" | "cancel" }`
- **Output**: `{ jobId: string, status: string }`

### `source_list_unmapped_facts`
- **Input**: `{ packDir: string, sourceId?: string, query?: string, page: number, pageSize: number }`
- **Output**: `{ items: SourceFactView[], total: number }`

### `map_generate_or_diff`
- **Input**: `{ packDir: string, sourceIds?: string[], mode: "initialize" | "incremental_diff", aiMode: "deterministic_only" | "ai_assisted" }`
- **Behavior**:
  - `initialize`：确定性预分桶（20~50 条/桶）→ 并发归并（`aiMode === 'deterministic_only'` 时零 LLM 离线建图）→ 强校验 `fact_id` 外键存在 → 写入 L0/L1/L2 节点与 R-Tree。
  - `incremental_diff`：对比上次快照与最新事实指纹，对新增/变更/移除/人工锁冲突生成分页 `change_proposals`。
- **Output**: `{ createdNodes: number, proposalSummary: { added, modified, removed, conflict } }`

### `proposals_list` & `proposals_resolve`
- **`proposals_list` Input**: `{ packDir: string, domainId?: string, kind?: string, status?: "pending" | "accepted" | "rejected", page: number, pageSize: number }`
- **`proposals_resolve` Input**: `{ packDir: string, decisions: Array<{ proposalId: string, action: "accept" | "reject" | "keep_manual" | "move_unmapped" }> }`
- **Behavior**: 原子更新节点、锁定字段与 `change_proposals.status`，刷新 `map_nodes_rtree` 与 `.fde/overrides/`。

---

## 4. 按已点亮子集打包与版本历史 IPC

### `release_preview_closure`
- **Input**: `{ packDir: string, capabilityIds: string[] }`
- **Output**:
```json
{
  "includedCapabilities": ["mall.orders.detail", "mall.orders.refund"],
  "includedConnectors": ["order-api"],
  "includedSurfaces": ["refund-confirm"],
  "includedPackDocs": ["mall-refund-rules"],
  "includedGlobalKBRefs": [{ "doc_id": "refund-compliance", "base_revision": 5, "override_policy": "locked" }],
  "strippedDanglingEdges": [{ "from": "mall.orders.refund", "to": "mall.orders.export", "reason": "target_not_lit" }]
}
```

### `release_package_and_record`（Rust 原生执行，零外部 CLI 依赖）
- **Input**: `{ packDir: string, version: string, capabilityIds: string[], releaseNotes: string, outPath: string, submitToHub?: boolean }`
- **Behavior**:
  1. 在 Rust `subset_packager.rs` 内原生计算最小依赖闭包并剥离指向未点亮节点的悬挂边；
  2. 原生运行 5 项硬门禁（静态契约校验、零密钥正则扫描、权限与公司 `locked` 红线校验、零 `unreviewed` 检查、可选 Widget 体积与 SRI 校验）；
  3. 原生使用 `tar` + `flate2` 生成纯净 `.fdepack.tar.gz`（强制排除 `.fde/`、`.fde-local.json`、`.git/`、`node_modules/`、`*.sqlite*`）并计算 SHA-256；
  4. 将选中能力标记为 `released` + `last_released_version`，追加记录至 `.fde/releases.json`，可选通过 `hub_client.rs` 提交 Hub 审核。
- **Output**: `{ release: ReleaseRecord, packageReport: PackageReport, hubSubmission?: HubSubmissionResult }`

### `release_list_history` & `release_checkout_fork`
- 列出 `.fde/releases.json` 正式版本与本地 Git 草稿提交列表；支持基于历史版本只读预览或创建回滚草稿。
