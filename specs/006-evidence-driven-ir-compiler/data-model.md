# Data Model: 证据驱动的企业 Agent 能力编译、真机验真与混合治理体系

**Feature**: `006-evidence-driven-ir-compiler`  
**Date**: 2026-12-29  
**Spec**: [spec.md](./spec.md)

---

## 1. SSOT 磁盘文件模型（Studio Pack 仓库）

Git 仓库内的声明式 YAML 为唯一真相源（SSOT）；SQLite `.fde/index.sqlite` 仅作索引、运行态回执与增量失效依赖超图，`map_nodes` 为只读投影视图。

```text
<pack_dir>/
├── pack.yaml                       # 清单：id, namespace, version, connectors/objects/capabilities 索引
├── objects/<object_id>.yaml        # BusinessObject 主轴本体定义
├── connectors/<connector_id>.yaml  # SystemConnector（http_api | managed_mcp | wasm_extension）与原子 endpoints
├── capabilities/<cap_id>.yaml      # CapabilityIR 实心可执行能力定义（SSOT）
├── knowledge/<doc_id>.md           # 业务消费指南（受 Gate 7 纯净度门禁检查）
└── .fde/
    ├── index.sqlite                # 本地索引、依赖超图、运行态回执（不入 Git）
    └── evidence/<receipt_id>.json  # 脱敏真机验真回执副本
```

---

## 2. 核心领域实体与字段约束

### 2.1 `BusinessObject`（业务对象本体）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `object_id` | string | 必填，匹配 `^[a-z][a-z0-9_-]*\.[a-z][a-z0-9_-]*$` | 全局唯一对象标识（如 `mall.order`、`wms.fulfillment`） |
| `system_id` | string | 必填，引用有效 `connector_id` | 主归属业务系统连接器 |
| `title` | string | 必填，1–64 字符 | 面向业务的中文名称 |
| `primary_key` | string | 必填，1–64 字符 | 主键业务字段名（如 `order_id`） |
| `state_field` | string? | 可选 | 状态机字段名（如 `order_status`） |
| `states` | string[] | 可选，≤ 64 项 | 合法状态枚举集合 |
| `default_readback_op` | string? | 可选，引用有效 `operations.op_id` | 对象默认权威回读操作 |
| `links` | ObjectLink[] | 可选，`{name, target_object, join_key, cardinality}` | 跨系统血缘关联（`one_to_one | one_to_many | many_to_one`） |
| `spec_hash` | string | 必填，64 位 hex SHA-256 | 规范化对象定义摘要 |

### 2.2 `OperationIR`（原子底层操作合同）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `op_id` | string | 必填 PK，`<connector_id>::<slug>` | 全局唯一底层操作标识 |
| `connector_id` | string | 必填 | 归属连接器标识 |
| `method` | string | 必填，枚举 `GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|MCP_TOOL` | 真实传输方法（非 `GET/HEAD/OPTIONS` 一律视为潜在写） |
| `norm_path` | string | 必填，`/` 开头或 MCP 工具名 | 规范化路径（动态路径段归一化为 `{}`） |
| `encoding` | string | 必填，枚举 `json|form|multipart|query|mcp` | 载荷编码格式 |
| `mutation` | bool | 必填 | 是否具备远端写副作用 |
| `success_codes` | string[] | 必填，至少 1 项 | 业务成功码白名单（如 `["0","0000"]`） |
| `request_schema` | JSON Schema | 必填，**严禁含真实业务标量值** | 经白名单抽离的请求结构骨架 |
| `response_schema` | JSON Schema | 必填，**严禁含真实业务标量值** | 经白名单抽离的响应结构骨架 |
| `contract_hash` | string | 必填，64 位 hex SHA-256 | 规范化 `(method, norm_path, encoding, mutation, success_codes, request_schema, response_schema)` 摘要 |
| `evidence_tier` | string | 必填，枚举 `source_confirmed|runtime_validated|stale|blocked` | 客观运行态证据等级（仅真实回执可晋升） |
| `upstream_stale` | bool | 必填，默认 `false` | 上游契约漂移标记 |
| `source_refs` | SourceRef[] | 必填，至少 1 项 | 来源锚点（`har | openapi | code_symbol | mcp`） |

### 2.3 `CapabilityIR`（实心可执行业务能力）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `id` | string | 必填 PK，`<namespace>.<domain>.<action>` | 全局唯一能力标识 |
| `object_id` | string | 必填，引用 `BusinessObject.object_id` | 归属业务对象本体 |
| `domain` | string | 必填 | 逻辑业务域标识 |
| `action_kind` | string | 必填，枚举 `query|mutation` | 读写类型 |
| `execution_mode` | string | 必填，枚举 `declarative|managed_mcp|wasm_extension` | 执行后端模式 |
| `operation_dependencies` | OpDep[] | 必填，至少 1 项，`{op_id, role}` | `role ∈ {query, stage, save, readback, gate}` |
| `gate_operations` | string[] | `action_kind == mutation` 时必填且非空 | 受两阶段审批门控的底层写操作集合 |
| `input_schema` | JSON Schema | 必填 | 面向 Agent 的严格入参契约 |
| `query_pipeline` | PipelineSpec? | `declarative` 模式下必填 | 6 算子有界 DAG（`for_each ≤ 50, paginate ≤ 10, timeout ≤ 30s`） |
| `delegate` | DelegateSpec? | `managed_mcp|wasm_extension` 模式下必填 | `{connector_id, remote_tool, prepare_tool?, apply_tool?, readback_tool?}` |
| `readback_spec` | ReadbackSpec? | `action_kind == mutation` 时必填 | `{op_id, match_fields: string[], timeout_ms}` |
| `guardrails` | GuardrailRule[] | 可选 | Google CEL 确定性业务硬护栏表达式列表 |
| `required_permissions` | PermissionReq | 必填，至少 1 个 key | 联邦业务权限键要求（`match: ALL|ANY, keys[]`） |
| `approval_review` | ApprovalReviewSpec? | `action_kind == mutation` 时必填 | 声明式审批展示模板（`highlights[]`, `editable_fields[]`） |
| `spec_hash` | string | 必填，64 位 hex SHA-256 | 规范化能力定义摘要 |

### 2.4 `RuntimeEvidence`（运行态验真回执）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `receipt_id` | string | 必填 PK，`rcpt_<16-hex>` | 唯一回执标识 |
| `op_id` | string | 必填 FK → `operations.op_id` | 验真目标操作 |
| `capability_id` | string | 必填 | 验真目标能力 |
| `env` | string | 必填，枚举 `dev|staging`（**严禁 `prod`**） | 真实执行环境 |
| `bound_contract_hash` | string | 必填，64 位 hex | 验真时刻锁定的 `OperationIR.contract_hash` |
| `bound_spec_hash` | string | 必填，64 位 hex | 验真时刻锁定的 `CapabilityIR.spec_hash` |
| `trace_digest` | string | 必填，64 位 hex | 执行链路脱敏哈希 |
| `readback_matched` | bool | 写操作必须为 `true` 才可晋升 | 独立回读全键匹配结果 |
| `matched_fields` | string[] | 写操作必填且覆盖 `readback_spec.match_fields` | 回读核验通过字段清单 |
| `scrubbed_summary_json` | JSON | 必填，零真实敏感值与凭证 | 脱敏核验摘要（响应码、字段类型校验结果、耗时） |
| `validated_at` | RFC3339 | 必填 | 验真完成时间 |

### 2.5 `DepHypergraph`（Salsa 增量失效依赖超图）

- **边契约**：`(from_kind, from_id, to_kind, to_id, relation, bound_hash)`
  - `from_kind / to_kind ∈ {code_symbol, operation, capability, runtime_evidence}`
  - `relation ∈ {implements, calls, depends_on, attests}`
- **状态机转换规则**：
  - `source_confirmed → runtime_validated`：仅当存在有效 `RuntimeEvidence` 且 `bound_contract_hash == op.contract_hash && bound_spec_hash == cap.spec_hash`（写操作还须 `readback_matched == true`）。
  - `runtime_validated → stale`：当上游变更触发 `contract_hash` 变化，沿 `dep_hypergraph` 反向边自动降级并置 `upstream_stale = 1`；若 `ast_sig_hash` 未变则 Early Cutoff 保持 `runtime_validated`。
  - `stale → runtime_validated`：经 FDE 裁决 `change_proposals` 并重跑白名单测站真机验真生成新 `RuntimeEvidence` 后恢复。
  - `* → blocked`：显式阻断或安全违规标记，拒绝进入任何发布子集。

### 2.6 `ApprovalPlan`（通用两阶段审批计划，映射 PG `change_plans`）

| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `change_id` | string | 必填 PK，`chg_<hex>` | 全局唯一变更审批单标识 |
| `tenant_id` | string | 必填，非空 | 归属租户标识（全查询强制过滤） |
| `env` | string | 必填，枚举 `dev|staging|prod` | 运行环境标识（全查询强制过滤） |
| `status` | string | 必填，枚举 `staged|dispatched|applied|applied_reconciled|manual_review|failed_confirmed|rejected|expired|stale_invalidated` | 审批与派发状态机 |
| `snapshot_hash` | string | 必填，64 位 hex SHA-256（或 `sha256:` 前缀） | 写前对象快照防陈旧摘要 |
| `review_digest` | string | 必填，64 位 hex SHA-256（或 `sha256:` 前缀） | 规范化复核载荷防篡改摘要 |
| `review_json` | JSONB | 必填，含 `version/mode/highlights/editable_fields` | 声明式通用审批渲染与可编辑边界元数据 |
| `revision_count` | int | 必填，默认 `0`，`>= 0` | 真人受控修订次数 |
| `bound_pack_digest` | string | 必填，默认 `''` | 暂存时锁定的能力包摘要（用于上游变更联动失效） |
| `bound_spec_hash` | string | 必填，默认 `''` | 暂存时锁定的 `CapabilityIR.spec_hash` |

---

## 3. SQLite 幂等迁移表结构（`studio/src-tauri/src/map_db/schema_ir.rs`）

挂载在 [`map_db/schema.rs`](../../../studio/src-tauri/src/map_db/schema.rs) 的 `init_schema` 末尾调用（独立文件严守 ≤ 500 行红线）。增量失效流同时复用既有 `map_db/schema.rs` 的 `change_proposals` 表（按 `target_id = op_id/capability_id` 写入变更提案）及 `map_nodes.locked_fields`（只读保护人工锁定字段，严禁自动覆盖）：

```sql
CREATE TABLE IF NOT EXISTS business_objects (
    object_id TEXT PRIMARY KEY,
    system_id TEXT NOT NULL,
    title TEXT NOT NULL,
    primary_key TEXT NOT NULL,
    state_field TEXT NULL,
    default_readback_op TEXT NULL,
    spec_hash TEXT NOT NULL,
    spec_json TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS operations (
    op_id TEXT PRIMARY KEY,
    connector_id TEXT NOT NULL,
    method TEXT NOT NULL,
    norm_path TEXT NOT NULL,
    encoding TEXT NOT NULL DEFAULT 'json',
    mutation INTEGER NOT NULL DEFAULT 0,
    success_codes_json TEXT NOT NULL DEFAULT '["0","200"]',
    contract_hash TEXT NOT NULL,
    evidence_tier TEXT NOT NULL CHECK(evidence_tier IN ('source_confirmed','runtime_validated','stale','blocked')),
    schema_json TEXT NOT NULL DEFAULT '{}',
    source_refs_json TEXT NOT NULL DEFAULT '[]',
    upstream_stale INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ops_method_path ON operations(method, norm_path);
CREATE INDEX IF NOT EXISTS idx_ops_tier_stale ON operations(evidence_tier, upstream_stale);

CREATE TABLE IF NOT EXISTS capability_operations (
    capability_id TEXT NOT NULL,
    object_id TEXT NOT NULL REFERENCES business_objects(object_id) ON DELETE RESTRICT,
    op_id TEXT NOT NULL REFERENCES operations(op_id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK(role IN ('query','stage','save','readback','gate')),
    PRIMARY KEY (capability_id, op_id, role)
);
CREATE INDEX IF NOT EXISTS idx_cap_ops_op ON capability_operations(op_id);
CREATE INDEX IF NOT EXISTS idx_cap_ops_obj ON capability_operations(object_id);

CREATE TABLE IF NOT EXISTS runtime_receipts (
    receipt_id TEXT PRIMARY KEY,
    op_id TEXT NOT NULL REFERENCES operations(op_id) ON DELETE CASCADE,
    capability_id TEXT NOT NULL,
    env TEXT NOT NULL CHECK(env IN ('dev','staging')),
    bound_contract_hash TEXT NOT NULL,
    bound_spec_hash TEXT NOT NULL,
    trace_digest TEXT NOT NULL,
    readback_matched INTEGER NOT NULL DEFAULT 0,
    matched_fields_json TEXT NOT NULL DEFAULT '[]',
    scrubbed_summary_json TEXT NOT NULL,
    validated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_receipts_cap_op ON runtime_receipts(capability_id, op_id, validated_at DESC);

CREATE TABLE IF NOT EXISTS dep_hypergraph (
    from_kind TEXT NOT NULL CHECK(from_kind IN ('code_symbol','operation','capability','runtime_evidence')),
    from_id TEXT NOT NULL,
    to_kind TEXT NOT NULL CHECK(to_kind IN ('code_symbol','operation','capability','runtime_evidence')),
    to_id TEXT NOT NULL,
    relation TEXT NOT NULL CHECK(relation IN ('implements','calls','depends_on','attests')),
    bound_hash TEXT NOT NULL,
    PRIMARY KEY (from_kind, from_id, to_kind, to_id, relation)
);
CREATE INDEX IF NOT EXISTS idx_dep_reverse ON dep_hypergraph(to_kind, to_id);
```

---

## 4. PostgreSQL 全栈 `(tenant_id, env)` 幂等迁移（`hub/internal/storage/postgres_schema.sql`）

面向 `hub/` 现有表结构执行幂等列补齐、枚举检查（`CHECK (env IN ('dev','staging','prod'))`）与联合索引升级（禁止静默回退内存实现）：

1. **`installed_packs`**：新增 `installed_packs.tenant_id TEXT NOT NULL DEFAULT 'default'`、`installed_packs.env TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev','staging','prod'))`，唯一约束升级为 `(tenant_id, env, pack_id, version)`。
2. **`connectors`**：新增 `connectors.tenant_id TEXT NOT NULL DEFAULT 'default'`、`connectors.env TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev','staging','prod'))`、`connectors.connector_kind TEXT NOT NULL DEFAULT 'http_api' CHECK (connector_kind IN ('http_api','managed_mcp','wasm_extension'))`，唯一约束 `(tenant_id, env, connector_id)`。
3. **`change_plans`**：新增 `change_plans.tenant_id TEXT NOT NULL DEFAULT 'default'`、`change_plans.env TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev','staging','prod'))`、`change_plans.snapshot_hash TEXT NOT NULL DEFAULT ''`、`change_plans.review_digest TEXT NOT NULL DEFAULT ''`、`change_plans.review_json JSONB NOT NULL DEFAULT '{}'::jsonb`、`change_plans.revision_count INTEGER NOT NULL DEFAULT 0`、`change_plans.bound_pack_digest TEXT NOT NULL DEFAULT ''`、`change_plans.bound_spec_hash TEXT NOT NULL DEFAULT ''`，主键/索引以 `(tenant_id, env, change_id)` 过滤。
4. **`business_object_locks`**：新增 `business_object_locks.tenant_id TEXT NOT NULL DEFAULT 'default'`、`business_object_locks.env TEXT NOT NULL DEFAULT 'prod' CHECK (env IN ('dev','staging','prod'))`，唯一锁键升级为 `(tenant_id, env, business_object_key)`。
5. **`audit_records` / `kill_switches` / `workspaces`**：全线补齐 `audit_records.tenant_id`、`audit_records.env`、`kill_switches.tenant_id`、`kill_switches.env`、`workspaces.tenant_id`、`workspaces.env`（均带 `CHECK (env IN ('dev','staging','prod'))`）及 `(tenant_id, env, ...)` 复合索引；所有 SQL 查询强制带 `WHERE tenant_id = $1 AND env = $2`。
6. **Redis Key 命名规范**：统一强制前缀 `fde:{tenant_id}:{env}:<subspace>:<key>`（覆盖权限缓存、Workspace State Bus、JTI 防重放与 Cron 锁）。
