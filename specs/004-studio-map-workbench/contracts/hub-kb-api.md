# Contract: FDE Hub 公司知识库 API（多租户与草稿审批）

**Feature**: `004-studio-map-workbench`  
**Prefixes**: FDE Hub Control Plane 挂载于 `/hub/api/control/v1/*`（直连 Hub 服务为 `/control/v1/*`，保持与现有路由一致）。

> 复用现有身份认证（`001-identity-accounts` + `003-studio-auth` Bearer JWT / `fdetok_*`），并先补齐 `AdminPrincipal.TenantID` 透传与 `rule_documents(tenant_id, doc_id)` 复合唯一键。未认证一律 `401`，跨租户/越权一律 `403` 或 `404`。

---

## 1. 读取公司知识库列表（扩展现有 `/control/v1/catalog/knowledge` 与 `/control/v1/knowledge/docs`）
- **Roles**:
  - `GET /control/v1/catalog/knowledge`：`tenant_admin` / `operator` / `auditor` / `fde_developer`（`pack_submitter`）
  - `GET /control/v1/knowledge/docs`：`tenant_admin` / `operator` / `auditor` / `fde_developer`（按调用者所属 `tenant_id` 强制过滤）
- **Query Params**: `?scope=global|pack&category=<cat>&q=<keyword>`
- **Response `200 OK`**:
```json
{
  "docs": [
    {
      "doc_id": "refund-compliance-2026",
      "tenant_id": "tenant_001",
      "scope": "global",
      "category": "compliance",
      "override_policy": "locked",
      "title": "退款合规红线（2026版）",
      "revision": 5,
      "content": "## §1 单笔退款上限\n...",
      "required_permissions": { "connector_id": "order-api", "match": "ALL", "keys": ["order:refund"] },
      "data_scopes": ["store_ids"],
      "anchors": ["section-1", "section-2"],
      "updated_by": "admin@company.com",
      "updated_at": "2026-12-28T10:00:00Z"
    }
  ]
}
```

## 2. 开发者提交公司知识新建/修改草稿（D2 权限边界核心接口）
- **Endpoint**: `POST /control/v1/knowledge/drafts`
- **Allowed Roles**: `fde_developer`（`pack_submitter`）、`tenant_admin`、`operator`
- **Forbidden Roles**: `member`、`auditor` → `403 Forbidden`
- **Request Body**:
```json
{
  "doc_id": "refund-compliance-2026",
  "base_revision": 5,
  "title": "退款合规红线（2026版）",
  "category": "compliance",
  "override_policy": "locked",
  "content": "## §1 单笔退款上限\n单笔超过 500 元需二次审批...",
  "required_permissions": { "connector_id": "order-api", "match": "ALL", "keys": ["order:refund"] },
  "data_scopes": ["store_ids"],
  "change_note": "补充虚拟卡券不可退条款"
}
```
- **Validation**:
  - `required_permissions.keys` 不能为空（`400 KNOWLEDGE_MISSING_PERMISSIONS`）。
  - `override_policy` 仅接受 `locked` | `overridable`。
- **Response `201 Created`**: `{ "draft_id": "kbd_01...", "status": "pending", "doc_id": "refund-compliance-2026", "base_revision": 5 }`

## 3. 列表与审批公司知识草稿（仅管理员）
- **List**: `GET /control/v1/knowledge/drafts?status=pending`（`tenant_admin` / `operator` / `fde_developer` 仅见本租户草稿）
- **Approve**: `POST /control/v1/knowledge/drafts/{draft_id}/approve`
  - **Allowed Roles**: 仅 `tenant_admin`、`operator`（`fde_developer` 调用必须返回 `403 Forbidden`，严格落实 D2）
  - **Request Body**: `{ "review_comment": "合规确认通过", "force_overwrite_if_stale": false }`
  - **Conflict Behavior**: 若草稿 `base_revision < live_revision` 且 `force_overwrite_if_stale == false`，返回 `409 Conflict` 并附 `live_revision` 与当前线上正文，防止静默覆盖线上热更。
  - **Response `200 OK`**: 返回新发布的 `RuleDocument`（`revision` 递增）与更新后的草稿记录（`status: "approved"`）。
- **Reject**: `POST /control/v1/knowledge/drafts/{draft_id}/reject`
  - **Allowed Roles**: 仅 `tenant_admin`、`operator`
  - **Request Body**: `{ "review_comment": "条款需法务补充" }`
  - **Response `200 OK`**: `{ "draft_id": "...", "status": "rejected" }`

## 4. 管理员直接编辑/热更生效（兼容既有接口）
- **Endpoint**: `PUT /control/v1/knowledge/docs/{doc_id}`
- **Allowed Roles**: 仅 `tenant_admin`、`operator`（`fde_developer` 返回 `403 Forbidden`）
- **Extension**: 请求体支持可选字段 `scope`、`category`、`override_policy`；强制绑定 `admin.TenantID`；审计日志记录 `knowledge_doc_hot_edit`。

## 5. 文档影响范围分析
- **Endpoint**: `GET /control/v1/knowledge/docs/{doc_id}/impact`
- **Allowed Roles**: `tenant_admin`、`operator`、`auditor`、`fde_developer`（严格按 `tenant_id` 过滤）
- **Response `200 OK`**:
```json
{
  "doc_id": "refund-compliance-2026",
  "live_revision": 5,
  "override_policy": "locked",
  "references": [
    {
      "pack_id": "mall-pack",
      "pack_version": "1.0.0",
      "base_revision": 4,
      "stale": true,
      "capabilities": ["mall.orders.refund"]
    }
  ]
}
```
