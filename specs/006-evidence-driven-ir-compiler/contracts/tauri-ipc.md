# Tauri IPC Contracts: FDE Studio 编译引擎与工作台

**Feature**: `006-evidence-driven-ir-compiler`  
**Scope**: `studio/src-tauri/` ↔ `studio/src/ipc/`（所有字段对外序列化严格采用 `camelCase`）

---

## 1. L1 多源发现与接口底账（`OperationCatalog`）

### `ir_import_traffic`
从 HAR 1.2 或多行 cURL 导入底层操作（执行**白名单结构抽离**，严禁落盘任何真实业务标量值、Cookie 或认证头）。

- **Request**:
  ```json
  {
    "packDir": "/abs/path/to/pack",
    "connectorId": "wms-api",
    "format": "har | curl",
    "rawContent": "<har json or curl text>",
    "sourceName": "WMS 调账测试录制"
  }
  ```
- **Response**:
  ```json
  {
    "sourceId": "src_...",
    "importedCount": 12,
    "mergedCount": 3,
    "skippedStaticAssets": 41,
    "scrubbedHeadersDropped": 18,
    "operations": [
      {
        "opId": "wms-api::inventory_adjust",
        "connectorId": "wms-api",
        "method": "POST",
        "normPath": "/api/wms/inventory/adjust",
        "mutation": true,
        "evidenceTier": "source_confirmed",
        "contractHash": "sha256..."
      }
    ]
  }
  ```
- **Error Codes**: `INVALID_HAR_PAYLOAD`, `INVALID_CURL_SYNTAX`, `EMPTY_TRAFFIC_AFTER_FILTER`

### `ir_list_operations`
分页检索底层操作底账（支持万级操作虚拟滚动）。

- **Request**: `{ "packDir": "...", "connectorId?": "...", "evidenceTier?": "source_confirmed|runtime_validated|stale|blocked", "query?": "...", "unassignedOnly?": false, "offset": 0, "limit": 50 }`
- **Response**: `{ "items": [OperationView], "total": 1032 }`

---

## 2. 对象本体管理（`BusinessObject`）

### `ir_upsert_object` / `ir_list_objects`
创建或更新 `objects/<object_id>.yaml` 并刷新 SQLite `business_objects` 索引与只读画布投影。

- **Upsert Request**:
  ```json
  {
    "packDir": "...",
    "object": {
      "objectId": "wms.inventory",
      "systemId": "wms-api",
      "title": "仓储库存",
      "primaryKey": "sku_id",
      "stateField": "stock_status",
      "states": ["normal", "frozen"],
      "defaultReadbackOp": "wms-api::inventory_get",
      "links": [{ "name": "orders", "targetObject": "mall.order", "joinKey": "sku_id", "cardinality": "one_to_many" }]
    }
  }
  ```
- **List Response**: `{ "objects": [BusinessObjectSummaryWithCapabilityCounts] }`

---

## 3. L2 单能力 Agentic LLM 综合器

### `ir_assemble_capability`
围绕**单个业务目标与对象本体**执行受控 Tool-Use 综合（上限 8 轮 / 16k tokens，`O(1)` 复杂度），经 `fde-cli validate --draft` 校验通过后原子写入 `capabilities/<cap_id>.yaml` 与 `dep_hypergraph`。

- **Request**:
  ```json
  {
    "packDir": "...",
    "objectId": "wms.inventory",
    "intent": "根据仓库与 SKU 调整可用库存，单次调减不可超过 50 件，写后回读可用库存校验",
    "seedOpIds": ["wms-api::inventory_get", "wms-api::inventory_adjust"],
    "codeEvidenceSource": "auto | external_mcp | local_graph",
    "llm": { "mode": "hub_gateway | ollama_local", "hubUrl?": "...", "accessToken?": "...", "thinkingLevel": "medium" }
  }
  ```
- **Response**:
  ```json
  {
    "capabilityId": "wms.inventory.adjust",
    "yamlPath": "capabilities/wms.inventory.adjust.yaml",
    "specHash": "sha256...",
    "toolTurnsUsed": 4,
    "tokensUsed": 6840,
    "evidenceRefs": ["wms-service/internal/stock/adjust.go:L42-L98"],
    "validationPassed": true,
    "warnings": []
  }
  ```
- **Error Codes**: `ASSEMBLER_BUDGET_EXCEEDED`, `ASSEMBLER_FK_VIOLATION`, `DRAFT_VALIDATION_FAILED`, `LLM_POLICY_BLOCKED`

---

## 4. L3 白名单真机验真与证据晋升

### `ir_live_verify_capability`
在强制 `allowed_test_hosts` 白名单与禁跨域 302 重定向铁闸下执行真实测试站验真；读操作校验业务返回码与脱敏投影，写操作必须跑通 `stage → confirm → apply → 独立权威回读全键匹配`，仅全绿才签发 `RuntimeEvidence` 并晋升 `runtime_validated`。

- **Request**:
  ```json
  {
    "packDir": "...",
    "capabilityId": "wms.inventory.adjust",
    "env": "dev | staging",
    "allowedTestHosts": ["test-wms.internal"],
    "inputJson": "{\"warehouse_id\":\"wh_01\",\"sku_id\":\"sku_100\",\"delta\":-5}",
    "confirmWrite": true,
    "overrideFile?": ".fde-local.json"
  }
  ```
- **Response**:
  ```json
  {
    "promoted": true,
    "evidenceTier": "runtime_validated",
    "receipt": {
      "receiptId": "rcpt_8a9f...",
      "env": "staging",
      "boundContractHash": "sha256...",
      "boundSpecHash": "sha256...",
      "traceDigest": "sha256...",
      "readbackMatched": true,
      "matchedFields": ["available_qty"],
      "validatedAt": "2026-12-29T06:00:00Z"
    },
    "blockingReason": null
  }
  ```
- **Error Codes**: `HOST_NOT_IN_ALLOWLIST`, `BARE_IP_FORBIDDEN`, `CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED`, `DISGUISED_MUTATION_BLOCKED`, `READBACK_MISMATCH`, `PROD_ENV_FORBIDDEN`

---

## 5. Salsa 精准增量失效与 7 道发布门禁

### `ir_run_incremental_invalidation`
拉取式检查上游源码变更并沿 `dep_hypergraph` 执行 Early Cutoff 与精准失效。

- **Request**: `{ "packDir": "...", "sourceId": "src_repo_1", "changedFiles?": ["internal/stock/adjust.go"] }`
- **Response**: `{ "earlyCutoffFiles": 3, "invalidatedOps": ["wms-api::inventory_adjust"], "staleCapabilities": ["wms.inventory.adjust"], "proposalsCreated": 1 }`

### `packager_preflight_seven_gates`
执行 7 道发布门禁预检（原有 5 门禁 + **Gate 6 运行态真值与零漂移** + **Gate 7 消费者纯净度**）。

- **Request**: `{ "packDir": "...", "version": "1.0.0", "capabilityIds": ["wms.inventory.adjust"] }`
- **Response**: `{ "ok": true, "checks": [{ "id": "gate_1_static_contract", "passed": true, "details": [] }, "...", { "id": "gate_6_runtime_evidence", "passed": true, "details": [] }, { "id": "gate_7_consumer_purity", "passed": true, "details": [] }] }`

### 已废除的旧 IPC 契约（下线清理）
- 废除前端调用旧 3 套全量推图与无证据点亮入口：`map_plan_with_ai`、`map_apply_plan_preview`、`recognition_apply`、`map_rebuild`、`operation_set_light`（`preview_recognition` 仅保留作为 L1 只读发现底账辅助，不再写入空壳地图节点）。
