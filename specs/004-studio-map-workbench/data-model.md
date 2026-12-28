# Data Model: FDE Studio 双入口工作台、万级能力地图引擎与双层知识库

**Feature**: `004-studio-map-workbench`  
**Date**: 2026-12-28  
**Spec**: [spec.md](./spec.md) | **Research**: [research.md](./research.md)

---

## 1. 租户本地索引目录结构（按公司物理隔离）

```text
~/.fde-studio/
└── tenants/
    └── <tenant_id>/
        ├── projects.json            # 当前公司租户的项目卡片注册索引（名称/路径/缓存进度/最后打开时间）
        ├── global-kb-cache.sqlite   # 本公司全局知识库离线快照（支持无网查看与引用校验）
        └── session-meta.json        # 非敏感上下文（hubUrl、authMode、displayName；敏感令牌走系统安全存储）
```

> 切换 `tenant_id` 时，前端清空内存态 Store、PixiJS 瓦片缓存与 AI 上下文，Rust 侧切换打开目标租户目录，确保跨公司零泄漏（FR-001）。

---

## 2. 项目工作区双轨存储结构（本地热库 + Git 干净资产）

```text
<project-dir>/
├── pack.yaml                        # 【进 Git】标准 Pack 清单（草稿期 version: 0.0.0-draft，支持 global_kb_refs）
├── pack-deps.lock.yaml              # 【进 Git】跨包只读节点锁文件
├── connectors/                      # 【进 Git】已引用连接器契约快照（无密钥）
├── capabilities/                    # 【进 Git】已精编/已点亮能力定义（1 能力 1 YAML，Git Diff 极简）
├── knowledge/                       # 【进 Git】Pack 级专属知识文档（*.md）
├── surfaces/                        # 【进 Git】A2UI 托管页模板与自定义组件
├── .fde-local.json                  # 【.gitignore】本地仿真覆盖（严禁入包/入库）
└── .fde/
    ├── workspace.json               # 【进 Git】项目元信息、tenant_id、资料源逻辑清单（禁存个人绝对路径，本机路径映射放 .fde-local.json）
    ├── overrides/                   # 【进 Git】按域分片的人工覆盖记录 (<domain_id>.jsonl)：含人工锁定字段、排除项、域内相对坐标及内联最小 source_fact 摘要快照
    ├── releases.json                # 【进 Git】正式发布记录历史（SemVer、能力子集、sources_digest、Hub 回执）
    ├── index.sqlite                 # 【.gitignore】本地高性能热数据库（WAL + 仅 L2 能力 R-Tree + FTS5）
    └── blobs/                       # 【.gitignore / 可选 LFS】内容寻址媒体与文档原件 (<sha256> + .thumb.webp)
```

---

## 3. 本地热库 SQLite Schema（`.fde/index.sqlite`）

启用 `PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL; PRAGMA foreign_keys = ON;`。

### 3.1 `sources`（资料源表）
| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `source_id` | `TEXT` | `PRIMARY KEY` | 唯一资料源 ID（如 `src_openapi_mall`） |
| `kind` | `TEXT` | `NOT NULL` | `openapi` \| `mcp_dev` \| `code_repo` \| `doc_file` \| `image` \| `pack_kb` \| `global_kb_ref` |
| `name` | `TEXT` | `NOT NULL` | 展示名称 |
| `locator` | `TEXT` | `NOT NULL` | 相对路径 / 仓库路径 / MCP 标识 / `global_doc_id` / `blob:<sha256>` |
| `digest` | `TEXT` | `NOT NULL` | 内容 SHA-256 或 Git HEAD SHA |
| `base_revision` | `INTEGER` | `NULL` | 仅 `global_kb_ref` 记录同步基线版本 |
| `status` | `TEXT` | `NOT NULL` | `ready` \| `indexing` \| `paused` \| `error` |
| `error_message` | `TEXT` | `NULL` | 解析失败时的可读错误 |
| `fact_count` | `INTEGER` | `NOT NULL DEFAULT 0` | 抽取出的原始事实总数 |
| `last_synced_at` | `TEXT` | `NOT NULL` | RFC3339 时间戳 |

### 3.2 `source_facts`（全模态原始事实表，支撑 200,000+ 条）
| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `fact_id` | `TEXT` | `PRIMARY KEY` | 稳定语义主键（如 `openapi:mall:POST:/orders/{id}/refund`、`code:mall:go:order.go:L42`） |
| `source_id` | `TEXT` | `NOT NULL FK → sources(source_id) ON DELETE CASCADE` | 归属资料源 |
| `fact_type` | `TEXT` | `NOT NULL` | `endpoint` \| `rpc_method` \| `mcp_tool` \| `mcp_resource` \| `rule_chunk` \| `table_dict` \| `visual_flow` \| `ui_form_hint` \| `entity_schema` |
| `title` | `TEXT` | `NOT NULL` | 简要标题（用于展示与检索） |
| `anchor` | `TEXT` | `NULL` | 精确溯源锚点（`file:line` / `page:3` / `#section-2` / `blob:<sha256>`） |
| `digest` | `TEXT` | `NOT NULL` | 单条事实 SHA-256 指纹（用于 3-Way Diff 跳过未变更项） |
| `payload_json` | `TEXT` | `NOT NULL` | 确定性解析载荷（JSON，零 AI 改写） |
| `mapped_count` | `INTEGER` | `NOT NULL DEFAULT 0` | 被地图节点引用的次数；`0` 且 `ignored=0` 即进入「未归类资料池」 |
| `ignored` | `INTEGER` | `NOT NULL DEFAULT 0` | `1` 表示人工明确忽略该原始事实 |

索引：`idx_facts_source(source_id)`、`idx_facts_unmapped(mapped_count, ignored)`、`idx_facts_type(fact_type)`。

### 3.3 `map_nodes` + `map_nodes_rtree`（万级层级地图节点 + 2D 空间索引）
| 字段 | 类型 | 约束 | 说明 |
| :--- | :--- | :--- | :--- |
| `rowid_num` | `INTEGER` | `PRIMARY KEY AUTOINCREMENT` | 供 R-Tree `id` 严格 1:1 绑定 |
| `node_id` | `TEXT` | `UNIQUE NOT NULL` | 稳定标识（L0: `dom.<slug>`，L1: `mod.<dom>.<slug>`，L2: `<namespace>.<cap>`） |
| `parent_id` | `TEXT` | `NULL` | `NULL` = L0 域；指向 L0 = L1 模块；指向 L1 = L2 能力 |
| `level` | `INTEGER` | `NOT NULL CHECK(level IN (0,1,2))` | 层级深度 |
| `domain_id` | `TEXT` | `NOT NULL` | 所属一级业务域 ID |
| `title` | `TEXT` | `NOT NULL` | 节点显示名 |
| `subtitle` | `TEXT` | `NULL` | 简要摘要或缺失提示 |
| `light_state` | `TEXT` | `NOT NULL CHECK(light_state IN ('dark','warm','lit','released'))` | 四态点亮状态 |
| `excluded` | `INTEGER` | `NOT NULL DEFAULT 0` | `1` 表示显式标记未纳入（`dark`） |
| `origin` | `TEXT` | `NOT NULL CHECK(origin IN ('extracted','ai_draft','manual'))` | 来源类别 |
| `review_status` | `TEXT` | `NOT NULL CHECK(review_status IN ('unreviewed','reviewed'))` | 人工复核状态 |
| `locked_fields` | `TEXT` | `NOT NULL DEFAULT '[]'` | JSON 字符串数组，记录人工改过的字段路径（3-Way Diff 冲突保护） |
| `missing_json` | `TEXT` | `NOT NULL DEFAULT '[]'` | 距「点亮」还缺少的硬门槛明细 JSON |
| `missing_count` | `INTEGER` | `NOT NULL DEFAULT 0` | 缺失项数量（用于红点角标与过滤） |
| `fact_count` | `INTEGER` | `NOT NULL DEFAULT 0` | 挂载的事实数量 |
| `lit_child_count` | `INTEGER` | `NOT NULL DEFAULT 0` | L0/L1 聚合字段：下属已点亮/已发布能力数 |
| `total_child_count` | `INTEGER` | `NOT NULL DEFAULT 0` | L0/L1 聚合字段：下属非未纳入能力总数 |
| `x, y, w, h` | `REAL` | `NOT NULL` | L0 存宏观域盒坐标；L1/L2 存**所属域内局部相对坐标**与包围盒（防单域增删引发跨域雪崩重算） |
| `last_released_version` | `TEXT` | `NULL` | 最近一次正式发布版本号（如 `v1.0.0`） |
| `updated_at` | `TEXT` | `NOT NULL` | RFC3339 更新时间 |

空间虚拟表（**仅索引 `level = 2` 能力节点**，L0/L1 直接走 `idx_nodes_level_state` 常规索引 `< 0.5ms`，避免宏观视图全扫 5 万节点）：
```sql
CREATE VIRTUAL TABLE map_nodes_rtree USING rtree(id, min_x, max_x, min_y, max_y);
```
常规索引：`idx_nodes_parent_level(parent_id, level)`、`idx_nodes_domain_state(domain_id, light_state)`、`idx_nodes_level_state(level, light_state)`。

### 3.4 `map_edges` & `node_fact_links` & `search_fts` & `change_proposals`
- **`map_edges`**：`(edge_id PK, source_node_id, target_node_id, edge_kind ['handoff'|'dependency'|'domain_agg'|'module_agg'], level, weight, meta_json)`；复合索引 `(level, source_node_id)`、`(level, target_node_id)`。
- **`node_fact_links`**：`(node_id, fact_id, role ['query'|'save'|'readback'|'rule'|'visual_ref'])`，复合主键 `(node_id, fact_id, role)`。
- **`search_fts`**：`FTS5(entity_type, entity_id, domain_id, title, body, tokenize='unicode61')`，毫秒级支撑 `⌘K` 全局检索 5 万节点 + 20 万事实。
- **`change_proposals`**：`(proposal_id PK, source_id, domain_id, kind ['added'|'modified'|'removed'|'conflict'], target_type, target_id, field_path, summary, before_json, proposed_json, manual_locked, status ['pending'|'accepted'|'rejected'], created_at)`。
- **`ingestion_jobs`**：`(job_id PK, source_id, status ['queued'|'running'|'paused'|'completed'|'cancelled'|'failed'], processed_items, total_items, cursor_json, error_message, updated_at)`，支撑后台断点续传。

---

## 4. 能力节点四态点亮状态机与校验规则

```text
  [新建/AI起草] ──▶ warm (待完善) ◀── [再次编辑 / 上游变更]
                       │   ▲                 │
          标记未纳入 ──┘   │ 纳入规划        │
          ▼                │                 │
        dark (未纳入) ─────┘                 │
                                             │
        warm ──(5项契约/安全硬门槛 + 1项人工复核，共6项检查码全通过)──▶ lit (已点亮)
                                                   │
                                      (随正式版本打包发布成功)
                                                   ▼
                                            released (已发布)
```

### 点亮（`warm → lit`）确定性校验清单（`missing_json`）
| 检查码 | 规则说明 | 阻断条件 |
| :--- | :--- | :--- |
| `INVALID_ID_OR_DOMAIN` | `node_id` 必须以 `<namespace>.` 开头且已归属有效域、名称非空 | 不满足即阻断 |
| `MISSING_PERMISSIONS` | `required_permissions.keys` 非空 | 为空即阻断 |
| `PIPELINE_CONTRACT_ERROR` | 所有引用端点/跨包导出已声明、`timeout` 必填、无写操作在循环/重试内 | 有任意静态错误即阻断 |
| `WRITE_SAFETY_INCOMPLETE` | 存在 `save_endpoint` 时：严格单写、强制绑定 `readback_endpoint`、已绑定 `surface_id` | 缺任一项即阻断 |
| `LOCKED_GLOBAL_KB_VIOLATION` | 引用的公司全局知识为 `locked` 合规红线时，无冲突或过期基线 | 存在红线冲突即阻断 |
| `UNREVIEWED_CHANGES` | `review_status === 'reviewed'` | 未人工确认即阻断 |

---

## 5. Hub PostgreSQL 增量迁移设计（`fde_hub` 数据库）

新增幂等迁移文件 `infra/db/migrations/004_global_kb_drafts_and_policy.sql`（同步更新 `hub/internal/storage/postgres_schema.sql`）：

1. **扩展 `rule_documents` 与 `rule_document_revisions` 表（多租户复合键升级，评审 R2 修正）**：
   - `rule_documents` 新增列：`tenant_id TEXT NOT NULL DEFAULT 'default'`、`scope TEXT NOT NULL DEFAULT 'global' CHECK (scope IN ('global', 'pack'))`、`category TEXT NOT NULL DEFAULT 'general'`、`override_policy TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable'))`；
   - `rule_document_revisions` 新增列：`tenant_id TEXT NOT NULL DEFAULT 'default'`；
   - 将主键/唯一键从单列 `doc_id` 幂等升级为 **`(tenant_id, doc_id)`**（`rule_document_revisions` 升级为 `(tenant_id, doc_id, revision)` 并引用 `(tenant_id, doc_id)`），确保不同公司租户可使用相同 `doc_id` 而不冲突、不越权。
2. **新增 `rule_document_drafts` 表**（承载 `fde_developer` 提交的公司知识草稿审核流，落实 D2）：
   - `draft_id TEXT PRIMARY KEY`
   - `tenant_id TEXT NOT NULL`
   - `doc_id TEXT NOT NULL`
   - `base_revision INTEGER NOT NULL DEFAULT 0`
   - `title TEXT NOT NULL`
   - `category TEXT NOT NULL DEFAULT 'general'`
   - `override_policy TEXT NOT NULL DEFAULT 'overridable' CHECK (override_policy IN ('locked', 'overridable'))`
   - `content TEXT NOT NULL`
   - `required_permissions JSONB NOT NULL`
   - `data_scopes JSONB NOT NULL DEFAULT '[]'::jsonb`
   - `linked_entities JSONB NOT NULL DEFAULT '[]'::jsonb`
   - `linked_capabilities JSONB NOT NULL DEFAULT '[]'::jsonb`
   - `change_note TEXT NOT NULL DEFAULT ''`
   - `status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected'))`
   - `submitted_by TEXT NOT NULL`
   - `submitted_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
   - `reviewed_by TEXT`
   - `reviewed_at TIMESTAMPTZ`
   - `review_comment TEXT`

---

## 6. `BusinessPack` 增量可选字段（100% 向后兼容）

在 `hub/internal/pack/types.go` 与 `studio/src/types/packContract.ts` 中新增可选字段：

```ts
export type GlobalKBOverridePolicy = 'locked' | 'overridable';

export interface GlobalKBRef {
  doc_id: string;
  base_revision: number;
  override_policy?: GlobalKBOverridePolicy;
  linked_capabilities?: string[];
}

// BusinessPack 新增可选字段：
// global_kb_refs?: GlobalKBRef[];
```

- 现有 `GuardrailRule.source_doc_ref` 兼容新命名空间前缀 `global://<doc_id>#<anchor>` 与 `pack://<doc_id>#<anchor>`（同时向后兼容无前缀旧值，默认视为 `pack://`）。
