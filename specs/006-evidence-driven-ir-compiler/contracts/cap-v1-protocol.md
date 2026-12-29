# Protocol Contract: Enterprise Hub CAP v1 (`fde.cap.v1`) 与混合执行接口

**Feature**: `006-evidence-driven-ir-compiler`  
**Scope**: `hub/internal/{auth,mcp,approval,pipeline}` ↔ 任意外部 Agent 宿主（如 `sese-bot`、Codex、Claude、企微）

---

## 1. 全栈 `(tenant_id, env)` 认证与隔离契约

### 1.1 OAuth 2.1 RS256 JWT Claims（`hub/internal/auth/oauth.go`）
- 新增必填声明：`tid`（映射到 `Principal.TenantID`）、`env`（映射到 `Principal.Env ∈ {dev, staging, prod}`）。
- 缺失 `tid` 或 `env`、或 `pe` 低于当前策略纪元：一律返回 HTTP `401 Unauthorized`（`TOKEN_MISSING_TENANT_OR_ENV` / `TOKEN_REVOKED`）。
- 入站 MCP 端点携带 `:approve` scope 或 `token_use == "approval_session"`：一律返回 HTTP `403 Forbidden`（`APPROVE_SCOPE_FORBIDDEN_ON_MCP`）。

### 1.2 跨租户与跨环境越权响应
- 租户 A 的 `Principal` 访问租户 B 的 `change_id`、`pack_id`、`connector_id` 或 `workspace_id`：返回 `404 Not Found`（防枚举泄露存在性），严禁返回跨租户元数据。

---

## 2. 分层懒发现与元声明（`hub/internal/mcp/cap_v1.go`）

保持 `O(1)` 会话上下文：默认仅暴露元发现工具 + 经 `(tenant_id, env, permissions)` 预裁剪的对象/域摘要。每个发现或注册的 MCP 工具必须附带标准 `annotations["x-fde"]`：

```json
{
  "name": "wms.inventory.adjust.stage",
  "description": "暂存仓库 SKU 库存调账计划，需人工确认并回读核验后生效。",
  "annotations": {
    "readOnlyHint": false,
    "destructiveHint": true,
    "x-fde": {
      "protocol": "fde.cap.v1",
      "tenant_id": "t_acme",
      "env": "prod",
      "system_id": "wms-api",
      "object_id": "wms.inventory",
      "domain": "inventory",
      "approval_phase": "prepare",
      "execution_mode": "declarative",
      "evidence_tier": "runtime_validated",
      "pack_digest": "sha256:..."
    }
  }
}
```

- `approval_phase` 枚举：`"none"`（只读）| `"prepare"`（暂存阶段，无远端写副作用，宿主可免审直通进入审批卡制卡）| `"apply"`（仅限带外确认通道，绝不向普通 Agent 对话暴露直接调用权）。

---

## 3. 通用两阶段审批载荷（`fde.cap.v1`）

### 3.1 Stage 1 — `Prepare` 响应（声明式与 `MCPProxyExecutor` 统一输出）

```json
{
  "protocol": "fde.cap.v1",
  "change_id": "chg_9f2a4c10",
  "kind": "wms.inventory.adjust",
  "status": "staged",
  "target": { "warehouse_id": "wh_01", "sku_id": "sku_100" },
  "before": { "available_qty": 120 },
  "proposed": { "available_qty": 100 },
  "diff": [{ "path": "/available_qty", "op": "replace", "before": 120, "after": 100 }],
  "snapshot_hash": "sha256:...",
  "warnings": ["调减库存 20 件将立即扣减可售库存"],
  "steps": ["核验库存快照", "调用调账接口", "独立回读可用库存"],
  "expires_at": "2026-12-30T08:00:00Z",
  "approval_url": "https://hub.example/h5/approve/chg_9f2a4c10",
  "review": {
    "version": 1,
    "mode": "confirm",
    "highlights": [
      { "label": "调账仓库", "value": "wh_01", "emphasis": "neutral" },
      { "label": "可用库存变化", "value": "120 → 100 (-20)", "emphasis": "warning" }
    ],
    "editable_fields": [
      { "id": "delta", "label": "调账数量", "type": "number", "min": -50, "max": 50, "value": -20 }
    ],
    "digest": "sha256:<canonical-sha256>"
  }
}
```

- **标准 `review.digest` 计算规则**：对规范化键序 JSON `{"before","change_id","expires_at","kind","proposed","review":{"editable_fields","highlights","mode","version"},"snapshot_hash","steps","target","warnings"}` 计算 SHA-256 十六进制摘要。

### 3.2 Stage 2 — 只读复核工具 `hub.change.get`
- **MCP Tool Input**: `{ "change_id": "chg_9f2a4c10" }`
- **Behavior**: 按调用方 `(tenant_id, env)` 查询 `change_plans`，返回与 Stage 1 完全一致的不可变计划载荷与 `review.digest`，供宿主服务端双向防篡改核验并按 `highlights[]` + `editable_fields[]` 通用渲染审批卡（无需业务硬编码）。

### 3.3 Stage 3 — 真人带外确认与受控修订（`POST /hub/api/v1/approvals/{change_id}/confirm`）
- **Auth**: 必须携带 `token_use == "approval_session"` 的 RS256 JWT（绑定 `tid`、`env`、`change_id`、`jti`、`:approve` scope），且执行前**强制穿透缓存实时回源核验业务权限键**。
- **Request Body**:
  ```json
  {
    "decision": "allow_once | reject",
    "action_digest": "sha256:<must match review.digest>",
    "revision": { "delta": -30 }
  }
  ```
- **规则**：
  1. **令牌防重放与实时撤权**：`approval_session` 过期或 `pe` 落后返回 `401 Unauthorized`；相同 `jti` 重放提交返回 `401 TOKEN_REPLAYED`；令牌绑定的 `change_id` 与路径参数不匹配返回 `403 CHANGE_ID_MISMATCH`；确认前穿透缓存回源核验业务权限键失败返回 `403 PERMISSION_DENIED`；
  2. **能力漂移联动失效**：核验当前已安装能力摘要与 `plan.bound_pack_digest` / `plan.bound_spec_hash` 一致且 `prod` 下仍满足 `evidence_tier == "runtime_validated"`，否则标记计划失效并返回 `409 Conflict`（`PLAN_CAPABILITY_STALE`）；
  3. `action_digest != plan.review_digest` → `409 Conflict`（`DIGEST_MISMATCH`）；
  4. 若含 `revision`：校验所有修订键均在 `review.editable_fields` 允许范围且满足边界约束 → 重跑确定性 Google CEL 护栏（失败返回 `422 Unprocessable Entity` + `GUARDRAIL_VIOLATION`）→ 原子更新 `proposed`/`diff`/`review_digest`；
  5. 写前校验 `snapshot_hash`（不匹配返回 `409 Conflict` + `SNAPSHOT_STALE`）；
  6. 持久化 `MarkDispatched` 锁定 `(tenant_id, env, business_object_key)` → 经 `CapabilityInvoker.InvokeWrite` 单次执行 → 经 `InvokeReadback` 全键匹配回读；
  7. 若下游网络超时结果不确定：**严禁重试**，置 `status = "manual_review"` 并保持业务对象锁。

### 3.4 Stage 4 — 故障只读对账恢复（`POST /hub/api/v1/approvals/{change_id}/reconcile`）
- 仅允许对处于 `manual_review` 的计划发起**只读** `InvokeReadback`，对比实际远端状态与 `proposed`：
  - 匹配 → 标记 `status = "applied_reconciled"` 并释放业务对象锁；
  - 未生效 → 标记 `status = "failed_confirmed"` 并释放锁；
  - 仍异常 → 维持 `manual_review` 锁并返回追踪诊断摘要。

---

## 4. 正交双引擎契约（`hub/internal/pipeline/invoker.go`）

```go
type CapabilityInvoker interface {
    InvokeQuery(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
    InvokePrepare(ctx context.Context, req InvokeRequest) (*PrepareResult, error)
    InvokeWrite(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
    InvokeReadback(ctx context.Context, req InvokeRequest) (*InvokeResult, error)
}
```

- **`governance_middleware.go`**：物理包裹所有 `CapabilityInvoker` 实现，执行顺序固定为：`TenantEnvCheck → PolicyEpoch & KillSwitch → EvidenceTierGate(prod 必为 runtime_validated) → FederatedPermissionCheck(Fail-Closed) → PreCEL → DelegateToEngine → PostDLP & PayloadBudget → ImmutableAudit`。
- **`DeclarativeExecutor`**（`execution_mode == "declarative"`）：复用 `pipeline/executor.go` 6 算子 DAG。
- **`MCPProxyExecutor`**（`execution_mode == "managed_mcp"`）：通过 Streamable HTTP / Sidecar 代理受管代码型 MCP Server，自动注入下游独立凭证（No-Token-Passthrough）与熔断舱壁，并将上游 `*_stage` / `*_apply` 响应规范化映射为 CAP v1 载荷。
- **预留模式（`execution_mode == "wasm_extension"`）**：本阶段由 `CapabilityInvoker` 路由确定性 Fail-Fast 返回 `501 EXECUTION_MODE_NOT_IMPLEMENTED`，严禁静默降级至 `declarative`。
