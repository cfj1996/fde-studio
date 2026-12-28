# Tauri IPC Contract: 前端业务骨架识别

> 命名规则：Rust 结构体 `#[serde(rename_all = "camelCase")]`，TS 类型位于 `studio/src/types/workbench/recognition.ts`，字段 1:1。命令错误统一返回 `Err(String)`，前缀为错误码（如 `RECOGNITION_NO_CODE_SOURCE: ...`）。

## 1. `recognition_preview`

生成识别预览（不修改地图）。

```ts
invoke('recognition_preview', { request: RecognitionPreviewRequest }): Promise<RecognitionPreview>

interface RecognitionPreviewRequest {
  packDir: string;
  sourceIds?: string[];          // 缺省 = 全部 role=structure 的代码仓库
  aiRefine?: {                   // 可选；缺省不调用 AI
    llm: LlmConnectionConfig;    // 复用 aiPlan.ts
    userIntent?: string;
  };
}

interface RecognitionPreview {
  previewId: string;
  domains: PreviewDomain[];
  unassignedOperations: PreviewOperation[];
  report: RecognitionReport;     // data-model §6 metricsJson 的 camelCase 结构
  warnings: string[];
  isExistingMap: boolean;
}

interface PreviewDomain { key: string; title: string; titleSource: TitleSource; confidence: number; modules: PreviewModule[]; }
interface PreviewModule { key: string; title: string; titleSource: TitleSource; confidence: number; features: PreviewFeature[]; }
interface PreviewFeature {
  key: string;                   // feat:/cloudSetting
  title: string;
  titleSource: TitleSource;
  confidence: number;
  routePath: string;
  componentFile?: string;
  subPages: { key: string; routePath: string; title?: string }[];
  ownedOperationCount: number;
  refOperationCount: number;
  knowledgeCount: number;
}
interface PreviewOperation { key: string; method: string; path: string; callSiteCount: number; sampleSite: string; }
type TitleSource = 'route_title' | 'route_name' | 'router_file' | 'directory' | 'lexicon' | 'heuristic' | 'ai' | 'manual';
```

错误码：`RECOGNITION_NO_CODE_SOURCE`（无代码仓库资料）、`RECOGNITION_SOURCE_NOT_READY`（资料仍在索引中）。

## 2. `recognition_apply`

把预览投影到地图（首次初始化或增量合并，保护人工锁定）。

```ts
invoke('recognition_apply', { packDir: string, previewId: string }): Promise<RecognitionApplyResult>

interface RecognitionApplyResult {
  createdNodes: number;
  updatedNodes: number;
  preservedManualNodes: number;
  proposalsCreated: number;
  appliedMode: 'initialize' | 'merge_with_lock_protection';
}
```

错误码：`RECOGNITION_PREVIEW_EXPIRED`（预览之后资料又变化）。

## 3. `map_rebuild`

清除旧算法生成且未被人工修改的节点，按新流水线重建。

```ts
invoke('map_rebuild', { packDir: string }): Promise<MapRebuildResult>
interface MapRebuildResult { replacedNodes: number; preservedManualNodes: number; proposalsCreated: number; report: RecognitionReport; }
```

## 4. `feature_get_detail`

```ts
invoke('feature_get_detail', { packDir: string, nodeId: string }): Promise<FeatureDetail>

interface FeatureDetail {
  nodeId: string;
  key: string;
  title: string;
  titleSource: TitleSource;
  routePath: string;
  componentFile?: string;
  permissionKey?: string;
  lockedFields: string[];
  subPages: { key: string; routePath: string; title?: string; componentFile?: string }[];
  operations: FeatureOperationView[];
  knowledge: { factId: string; title: string; anchor?: string; score: number; method: 'path_proximity' | 'fts' | 'both' }[];
}

interface FeatureOperationView {
  opKey: string;                 // op:POST /admin/search-setting/save
  method: string;
  path: string;
  relation: 'owned' | 'ref';
  ownerFeatureTitle?: string;    // relation=ref 时显示主功能页
  callSites: { file: string; line: number; style: string }[];
  lightState: 'dark' | 'warm' | 'lit' | 'released';
  contractStatus: 'draft' | 'confirmed';
  contractSource?: string;       // 对齐到的 OpenAPI / MCP 资料名
  paramSkeleton: string[];
}
```

## 5. `feature_update_permission_key`

```ts
invoke('feature_update_permission_key', { packDir: string, nodeId: string, permissionKey: string }): Promise<{ permissionKey: string; lockedFields: string[] }>
```

校验：`permissionKey` 允许 `[A-Za-z0-9_.:-]`，长度 ≤ 128，空字符串表示清除。写入 `structure-overrides.jsonl` 并锁定。

## 6. `operation_set_light`

```ts
invoke('operation_set_light', { packDir: string, nodeId: string, opKey: string, lit: boolean }): Promise<OperationLightResult>

interface OperationLightResult {
  opKey: string;
  lightState: 'dark' | 'warm' | 'lit';
  warning?: string;                       // 只读 + 草稿契约时："契约待确认"
  featureLightState: 'dark' | 'warm' | 'lit' | 'released';
  featureLitCount: number;
  featureTotalCount: number;
}
```

错误码：`OPERATION_CONTRACT_REQUIRED`（写操作仅有草稿契约时点亮）、`OPERATION_NOT_OWNED`（对 `ref` 关系操作点亮，应到主功能页操作）。

## 7. `source_set_role`

```ts
invoke('source_set_role', { packDir: string, sourceId: string, role: 'auto' | 'structure' | 'contract' | 'knowledge' | 'tooling' }): Promise<SourceRecord>
```

`SourceRecord`（`sources.ts`）新增字段 `role` 与 `effectiveRole`。

## 8. `recognition_settings_get` / `recognition_settings_set`

```ts
invoke('recognition_settings_get', { packDir: string }): Promise<RecognitionSettings>
invoke('recognition_settings_set', { packDir: string, settings: RecognitionSettings }): Promise<RecognitionSettings>

interface RecognitionSettings {
  langRules: { glob: string; language: string; extractor: string }[];
  aliases: Record<string, string>;
  entryFiles: string[];
  docExcludeGlobs: string[];
}
```

校验：`aliases` 目标与 `entryFiles` 必须是仓库内相对路径（拒绝 `..` 与绝对路径）。

## 9. 发布范围展开（改既有 `release_preview_closure`）

请求 `capabilityIds` 中若出现功能页 `node_id`，后端展开为其**自有且已点亮**的接口操作能力 ID：`{featureNodeId}.{opSlug}`；响应新增 `expandedFrom: Record<featureNodeId, capabilityId[]>`。

## 10. 兼容性

- `map_plan_with_ai`、`map_generate_or_diff(mode=initialize)`：对含代码仓库的项目内部委托 `recognition_preview / recognition_apply`，返回结构不变（前端逐步切换到新命令）。
- `MapNodeView`（`map.ts`）新增可选字段：`operationCount`、`litOperationCount`、`confirmedContractCount`、`knowledgeCount`、`routePath`、`permissionKey`。
