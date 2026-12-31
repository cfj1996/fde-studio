# Technical Implementation Plan: 012 — 独立断网 JS/TS Transform Worker 沙箱

**Spec Reference**: [spec.md](./spec.md)  
**Target Stack**: Node.js 22 (zero-dep `transform-worker/`) + Go 1.24 (`hub/internal/transform/`) + PostgreSQL 16 + Docker Internal Network

---

## 1. 整体架构拓扑

```mermaid
flowchart LR
    subgraph Studio_or_Admin["Studio / 管理端"]
      API_Admin["POST /hub/api/v2/transforms\n(CRUD / verify / publish / manifests)"]
    end

    subgraph Hub["FDE Hub (Go 无状态多副本)"]
      TF_Handler["transform.Handler"]
      TF_Svc["transform.Service"]
      TF_Bridge["TenantRegistryBridge\n(构建 flowlang.FuncRegistry)"]
      FL_RT["flowlang.Runtime\n(零改动核心引擎)"]
      PG[("PostgreSQL\ntransform_functions")]
    end

    subgraph IsolatedNet["Docker 内部断网 (internal: true, 无公网出口)"]
      TW["transform-worker (Node.js 22)\nread_only + cap_drop:ALL + mem:512m"]
      Pool["worker_threads 隔离池\n(maxOldGen=32MB, 超时硬 terminate)"]
      VM["vm 无原型冻结上下文\n(仅纯 JSON 进出)"]
      TW --> Pool --> VM
    end

    API_Admin --> TF_Handler --> TF_Svc
    TF_Svc --> PG
    TF_Svc -->|"Verify Fixtures (POST /v1/execute)"| TW
    TF_Bridge -->|"按 tenant_id 拉取 published"| PG
    TF_Bridge -->|"注入 Builtins"| FL_RT
    FL_RT -->|"调用外部函数 (HTTP + X-Transform-Token)"| TW
```

### 为什么选 `worker_threads` + `vm` + 断网容器（而不是单线程 `vm` 或 `goja`）？
1. **单线程 `vm.runInContext` 杀不死微任务/异步/内存泄漏**：配合 `worker_threads`，每次超 `timeout_ms`（默认 50ms）或触发 V8 `resourceLimits`（`maxOldGenerationSizeMb: 32`）直接调用 `worker.terminate()` **物理销毁该 V8 Isolate**，并自动补充新 Worker，零残留、零卡死主 HTTP 服务。
2. **零外部 npm 依赖**：纯 Node.js 22 标准库（`node:http`, `node:worker_threads`, `node:vm`, `node:crypto`），镜像用 `node:22-alpine`，启动 < 100ms、体积小、零供应链漏洞。
3. **未来无缝替换 WASM**：`WorkerClient` 仅耦合 `POST /v1/execute` JSON 协议与 `flowlang.FuncRegistry`；未来若高密度多租户需要换 `wazero` WASM，`.flow` 语法、DB 表结构与 Hub 领域层一行不改。

---

## 2. 目录与模块化文件拆分（严守行数红线）

> 所有非测试文件严格满足：JS/MJS ≤ 400 行、Go ≤ 500 行、单函数 ≤ 80 行。

### 2.1 `transform-worker/`（独立断网执行器服务）

```text
transform-worker/
├── package.json            # ESM ("type": "module"), scripts: start / test (node --test)
├── Dockerfile              # node:22-alpine, non-root user (node), read-only friendly
├── src/
│   ├── config.mjs          # (~70 行) 环境变量解析与安全默认值（端口、token、池大小、超时/体量上限）
│   ├── sandbox_worker.mjs  # (~130 行) worker_threads 内部执行脚本：创建无原型 vm 上下文、静态禁用危险语法、JSON 往返防原型污染
│   ├── pool.mjs            # (~180 行) 固定大小 Worker 池、队列背压、硬超时 terminate + 自动重建、并发健康指标
│   ├── server.mjs          # (~140 行) HTTP 服务 (/healthz, POST /v1/execute)、X-Transform-Token 恒定时间比对、1 MiB 请求限流
│   └── index.mjs           # (~45 行) 入口与优雅关闭 (SIGTERM/SIGINT)
└── test/
    ├── sandbox.test.mjs    # 正常转换、树构建、多参数、Decimal/JSON 语义、错误分类
    ├── security.test.mjs   # 死循环 50ms 硬杀与池自愈、内存炸弹、fetch/require/fs/process/原型逃逸全部拦截
    └── server.test.mjs     # HTTP 鉴权、超大 body 413、并发背压 503、/healthz
```

### 2.2 `hub/internal/transform/`（Go 领域包，DDD 4 层）

```text
hub/internal/transform/
├── model.go                # (~160 行) TransformFunction, FixtureCase, Status, Validate(), ToFuncManifest() (强制 ClearsTaint=false, Version="sha256:...")
├── store.go                # (~45 行)  Store 接口（租户隔离 CRUD + ListPublished）
├── memory_store.go         # (~140 行) 并发安全内存实现（单测用）
├── postgres_store.go       # (~230 行) 生产 PostgreSQL 实现（严格带 tenant_id 条件防 IDOR）
├── client.go               # (~180 行) HTTP WorkerClient（长连接池复用、X-Transform-Token、响应体上限 1 MiB、错误映射到 *flowlang.FlowError）
├── registry_bridge.go      # (~170 行) TenantRegistryBuilder：按 tenant_id 聚合平台 L1 函数 + 租户 published 转换器 → *flowlang.FuncRegistry；运行时值转换与返回类型校验
├── service.go              # (~210 行) 用例编排：CreateDraft / UpdateDraft / VerifyFixtures / Publish / Disable / ListManifests
├── handler.go              # (~200 行) HTTP Handler（/hub/api/v2/transforms/...，挂 control.AdminAuthenticator + 租户隔离校验）
├── service_test.go         # 领域不变量、Fixture 门禁、跨租户隔离、IRDigest 变更、PII 污点阻断测试
└── integration_test.go     # 真实拉起本地 transform-worker 进程 + FlowLang 端到端编译执行集成测试
```

### 2.3 数据库迁移与宿主机接线

- `infra/db/migrations/006_transform_functions.sql`：幂等建表脚本
- `hub/internal/storage/postgres_schema.sql`：同步追加 `transform_functions` DDL（确保 `storage.ApplySchema` 自动幂等建表）
- `hub/cmd/hub/app.go` & `hub/cmd/hub/app_config.go` & `hub/cmd/hub/app_bizruntime.go`：
  - 新增可选配置 `TransformWorkerURL`（`HUB_TRANSFORM_WORKER_URL`）与 `TransformWorkerToken`（`HUB_TRANSFORM_WORKER_TOKEN`）
  - 挂载 `/hub/api/v2/transforms` 路由，并把 `transform.Service` 注入 `bizruntime` / `studioserver`
- `docker-compose.yml`：新增 `transform-worker` 服务与 `fde-transform-net`（`internal: true` 断公网隔离网络）

---

## 3. 核心契约设计

### 3.1 Worker HTTP 协议契约（Hub ↔ `transform-worker`）

#### `POST /v1/execute`
- **Headers**：
  - `Content-Type: application/json`
  - `X-Transform-Token: <shared-secret>`（`crypto.timingSafeEqual` 校验；未配置或错误返回 `401`）
- **Request Body（上限 1 MiB）**：
  ```json
  {
    "code": "export default function(rows, idField, parentField) { ... }",
    "code_sha256": "a1b2c3...",
    "args": [[{ "id": "1", "parent_id": null }], "id", "parent_id"],
    "timeout_ms": 50,
    "max_output_bytes": 1048576
  }
  ```
- **Response Body**：
  - 成功（`200 OK`）：
    ```json
    {
      "ok": true,
      "result": [{ "id": "1", "children": [] }],
      "duration_ms": 3
    }
    ```
  - 失败（`200 OK` 业务错误或 `408`/`413`/`503` 传输错误，统一携带 `error_code`）：
    ```json
    {
      "ok": false,
      "error_code": "ERR_TIMEOUT",
      "error": "transform execution timed out after 50ms",
      "duration_ms": 51
    }
    ```
- **标准错误码枚举**：
  - `ERR_UNAUTHORIZED`（401）
  - `ERR_INVALID_REQUEST`（400）
  - `ERR_PAYLOAD_TOO_LARGE`（413）
  - `ERR_WORKER_BUSY`（503，队列已满触发背压）
  - `ERR_SYNTAX`（代码语法错或未导出默认函数）
  - `ERR_FORBIDDEN_API`（静态/运行拦截危险引用，如 `require`/`process`/`eval`/`Function`）
  - `ERR_TIMEOUT`（超过 `timeout_ms`，线程已 `terminate()`）
  - `ERR_OOM`（超出 V8 32MB 堆上限，线程已终止重建）
  - `ERR_OUTPUT_TOO_LARGE`（返回 JSON 序列化超 `max_output_bytes`）
  - `ERR_RUNTIME`（用户脚本抛错或返回非 JSON 安全值如 `undefined`/`NaN`/`Infinity`/`function`）

#### `GET /healthz`
- 返回 `200 OK`：`{"status":"ok","pool_size":4,"busy":0,"queued":0}`。

### 3.2 转换器代码规范（发给人类与 AI 的极简约定）

用户/AI 只需编写单一纯函数（支持 `export default function transform(...)` 或 `function transform(...)`）：

```javascript
// 示例：扁平部门列表转嵌套树（带最大深度护栏）
export default function build_dept_tree(rows, idField, parentField, maxDepth) {
  const byId = new Map();
  const roots = [];
  for (const r of rows) {
    byId.set(String(r[idField]), { ...r, children: [] });
  }
  for (const node of byId.values()) {
    const pid = node[parentField];
    if (pid != null && byId.has(String(pid))) {
      byId.get(String(pid)).children.push(node);
    } else {
      roots.push(node);
    }
  }
  return roots;
}
```
> 沙箱编译包装器在执行前会做轻量 ESM 规范化（剥离 `export default`，严禁 `import` 语句），在 `vm.createContext(Object.create(null))` 内仅暴露纯 ES2023 数据内建对象（`Object`, `Array`, `Map`, `Set`, `Math`, `Date`, `JSON`, `String`, `Number`, `Boolean`, `RegExp`, `Error`），**禁用 `codeGeneration: { strings: false, wasm: false }`（彻底封死 `eval` 与 `new Function` 逃逸！）**。

### 3.3 数据库 Schema 契约（`006_transform_functions.sql`）

```sql
CREATE TABLE IF NOT EXISTS transform_functions (
    id              TEXT PRIMARY KEY,
    tenant_id       TEXT NOT NULL,
    name            TEXT NOT NULL,
    doc             TEXT NOT NULL DEFAULT '',
    params_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    return_type     TEXT NOT NULL,
    code            TEXT NOT NULL,
    code_sha256     TEXT NOT NULL,
    cost            INTEGER NOT NULL DEFAULT 10,
    timeout_ms      INTEGER NOT NULL DEFAULT 50,
    fixtures_json   JSONB NOT NULL DEFAULT '[]'::jsonb,
    status          TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'disabled')),
    last_verified_sha256 TEXT NOT NULL DEFAULT '',
    created_by      TEXT NOT NULL DEFAULT '',
    updated_by      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_transform_tenant_name UNIQUE (tenant_id, name)
);

CREATE INDEX IF NOT EXISTS idx_transform_tenant_status
    ON transform_functions (tenant_id, status);
```

### 3.4 Hub 管理端 REST API 契约（`/hub/api/v2/transforms`）

| 方法与路径 | 权限 | 作用 |
| :--- | :--- | :--- |
| `GET /hub/api/v2/transforms` | 租户管理员 / 研发 / 审计 | 列出当前租户全部转换器（支持 `?status=published`） |
| `POST /hub/api/v2/transforms` | 租户管理员 / 研发 | 创建 `draft` 转换器（自动计算 `code_sha256`，强校验签名与命名，强制 `clears_taint=false`） |
| `GET /hub/api/v2/transforms/{id}` | 租户管理员 / 研发 / 审计 | 查看详情（按 `tenant_id` 强过滤，跨租户 404） |
| `PUT /hub/api/v2/transforms/{id}` | 租户管理员 / 研发 | 更新代码/签名/Fixture（若源码变动自动重置为 `draft` 须重新验证发布！） |
| `POST /hub/api/v2/transforms/{id}/verify` | 租户管理员 / 研发 | 在真实 `transform-worker` 跑全部 Fixture，返回逐条 pass/fail 与差异详情 |
| `POST /hub/api/v2/transforms/{id}/publish` | 租户管理员 | 强制要求 ≥ 2 条 Fixture 且全部实测通过，成功后切 `published` 并返回 `FuncManifest` |
| `POST /hub/api/v2/transforms/{id}/disable` | 租户管理员 | 立即下线转换器（切 `disabled`） |
| `GET /hub/api/v2/transforms/manifests` | 租户管理员 / 研发 / Studio | 导出当前租户全部 `published` 的 `[]flowlang.FuncManifest`（可直接喂给 CLI `--extern-funcs` 或 Studio） |

---

## 4. 八道安全纵深防线

| 防线层 | 实施措施 | 拦截威胁 |
| :--- | :--- | :--- |
| **1. 网络隔离** | `docker-compose.yml` 独立 `fde-transform-net: { internal: true }`，Worker **无默认公网路由** | SSRF、数据外传、内网横向扫描 |
| **2. 容器最小权限** | `user: node`、`read_only: true`、`cap_drop: [ALL]`、`mem_limit: 512m`、`memswap_limit: 512m`、`pids_limit: 64` | 容器提权、写盘持久化、Swap 拖死宿主机 |
| **3. V8 线程与堆硬限** | `worker_threads` 独立 V8 Isolate，`resourceLimits: { maxOldGenerationSizeMb: 32, maxYoungGenerationSizeMb: 8 }` | 单租户内存炸弹拖垮同节点其他租户 |
| **4. 死循环硬杀** | 主线程定时器到期直接 `worker.terminate()` 并在池中补拉新线程 | `while(true){}` CPU 占满 |
| **5. 上下文脱毒** | `vm.createContext(Object.create(null), { codeGeneration: { strings: false, wasm: false } })`，输入输出全走 `JSON.stringify` / `JSON.parse` 净值往返 | `eval`/`Function` 逃逸、原型链污染、`process`/`fs`/`fetch` 泄露 |
| **6. 并发与体量背压** | 请求体 ≤ 1 MiB、输出 ≤ 1 MiB、Worker 池最大并发 `N`（默认 4）+ 队列上限 `32`，满载立刻 503 | 流量突刺压垮 Worker 内存 |
| **7. 污点与类型强校验** | `FuncManifest.ClearsTaint` 强制 `false`；Go 桥接层按 `manifest.Return` 校验返回值 `RuntimeValueMatchesType` | `@pii`/`@confidential` 经脚本洗白、返回结构漂移 |
| **8. 摘要防篡改** | `Version = "sha256:" + code_sha256[:16]` 写入 Flow JCS `extern_funcs` 参与 `IRDigest` | 发布后偷改转换脚本绕过写审批 |

---

## 5. `docker-compose.yml` 部署配置预览

```yaml
  transform-worker:
    build:
      context: ./transform-worker
    container_name: fde-transform-worker
    restart: unless-stopped
    read_only: true
    cap_drop:
      - ALL
    mem_limit: 512m
    memswap_limit: 512m
    pids_limit: 64
    environment:
      TRANSFORM_WORKER_PORT: "8095"
      TRANSFORM_WORKER_TOKEN: "${TRANSFORM_WORKER_TOKEN:-fde_dev_transform_token}"
      TRANSFORM_POOL_SIZE: "4"
      TRANSFORM_MAX_QUEUE: "32"
      TRANSFORM_DEFAULT_TIMEOUT_MS: "50"
      TRANSFORM_MAX_TIMEOUT_MS: "200"
    networks:
      - fde-transform-net

networks:
  fde-net:
    driver: bridge
  fde-transform-net:
    driver: bridge
    internal: true
```
> 本地开发（非容器跑 Hub）时可通过覆盖或 `ports: ["127.0.0.1:8095:8095"]` 仅绑定回环地址，生产环境 Hub 与 Worker 同处 `fde-transform-net` 零公网暴露。

---

## 6. 门禁验收标准（Definition of Done）

1. `transform-worker/`: `npm test`（`node --test`）全绿，覆盖正常计算、死循环 50ms 终止与自愈、内存炸弹、沙箱逃逸拦截、鉴权与背压。
2. `hub/`: `go test -race -count=1 ./internal/transform/... ./pkg/bizpack/... ./pkg/engine/... ./pkg/studioserver/... ./cmd/hub/...` 全绿（含拉起真实 Node `transform-worker` 的端到端 FlowLang 编译执行集成测试）。
3. `flowlang/go`: `go test -race -count=1 ./... && GOOS=wasip1 GOARCH=wasm go build ./...` 全绿（证明核心零侵入、零依赖）。
4. PostgreSQL 迁移 `006_transform_functions.sql` 幂等验证通过。
5. `bash scripts/check-file-size.sh --changed` 全部源码文件达标（JS/TS ≤ 400 行、Go ≤ 500 行）。
