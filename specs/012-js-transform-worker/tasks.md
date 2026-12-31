# Implementation Tasks: 012 — 独立断网 JS/TS Transform Worker 沙箱

**Spec**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)  
**Workflow**: Strict TDD (Red → Green → Refactor) + Modularity Gate (`bash scripts/check-file-size.sh --changed`)

---

## Phase 1: 独立零依赖 Node.js 22 `transform-worker/` 服务

- [ ] **T001** 初始化 `transform-worker/package.json`（ESM `"type": "module"`, 零生产依赖, `"test": "node --test test/*.test.mjs"`）与 `transform-worker/src/config.mjs`（环境变量解析与上限钳制）。
- [ ] **T002** 实现 `transform-worker/src/sandbox_worker.mjs`：
  - `worker_threads` 线程内加载；
  - 轻量 ESM 规范化（剥离 `export default`，静态拒绝 `import`、`require`、`process`、`globalThis` 逃逸等）；
  - 使用 `vm.createContext(Object.create(null), { codeGeneration: { strings: false, wasm: false } })` 冻结执行，输入输出经 `JSON.stringify` / `JSON.parse` 防原型污染，强制检查 `max_output_bytes`；
  - 输出标准错误码（`ERR_SYNTAX`, `ERR_FORBIDDEN_API`, `ERR_RUNTIME`, `ERR_OUTPUT_TOO_LARGE`）。
- [ ] **T003** 实现 `transform-worker/src/pool.mjs`：
  - 固定大小 `worker_threads` 池（`resourceLimits: { maxOldGenerationSizeMb: 32, maxYoungGenerationSizeMb: 8 }`）；
  - 队列背压（超 `maxQueue` 返回 `ERR_WORKER_BUSY`）；
  - 单任务定时器到期立即 `worker.terminate()` 并在池内自动补拉新线程（返回 `ERR_TIMEOUT`），捕获 OOM/异常退出返回 `ERR_OOM` 并自愈。
- [ ] **T004** 实现 `transform-worker/src/server.mjs` 与 `transform-worker/src/index.mjs`：
  - `GET /healthz` 返回池状态；
  - `POST /v1/execute` 做 `X-Transform-Token` 恒定时间比对（`crypto.timingSafeEqual`）、1 MiB 请求体硬限（413）与结构化 JSON 响应。
- [ ] **T005** 编写并跑通全套 Node 单测（`transform-worker/test/sandbox.test.mjs`, `security.test.mjs`, `server.test.mjs`），覆盖 BDD 场景 **S9 / S10 / S11**（含死循环 50ms 硬杀与后续恢复、内存炸弹、原型/eval/process/fetch 逃逸拦截、鉴权 401、413、并发背压 503）。
- [ ] **T006** 新增 `transform-worker/Dockerfile`（`node:22-alpine`, non-root `node`）并在 `docker-compose.yml` 挂载断公网服务 `transform-worker` 与 `fde-transform-net: { internal: true }`。

---

## Phase 2: 数据库迁移与 Go 领域层（`hub/internal/transform/`）

- [ ] **T007** 新增幂等 SQL 迁移 `infra/db/migrations/006_transform_functions.sql` 并同步追加至 `hub/internal/storage/postgres_schema.sql`。
- [ ] **T008** 实现 `hub/internal/transform/model.go`：
  - 定义 `TransformFunction`, `FixtureCase`, `Status`, `VerifyReport`, `FixtureResult`；
  - 实现 `Validate()`（命名规则、核心内置函数防遮蔽、`flowlang.FuncManifest` 签名校验、代码 ≤ 32 KiB、`timeout_ms` 10..200、强制 `ClearsTaint: false`）；
  - 实现 `ComputeCodeSHA256()` 与 `ToFuncManifest()`（`Version: "sha256:" + codeSHA256[:16]`）。
- [ ] **T009** 实现持久化层：`hub/internal/transform/store.go`、`memory_store.go`、`postgres_store.go`（所有查询强绑定 `tenant_id` 防跨租户 IDOR）。

---

## Phase 3: Worker HTTP 客户端与 `flowlang.FuncRegistry` 桥接

- [ ] **T010** 实现 `hub/internal/transform/client.go`：
  - 复用 `http.Transport` 连接池（`MaxIdleConnsPerHost: 64`）；
  - 发送 `X-Transform-Token`，客户端超时为 `timeout_ms + 50ms` 并服从上游 `context`；
  - 限制响应体 1 MiB，将网络/超时/Worker 错误码映射为结构化错误（绝不静默吞噬）。
- [ ] **T011** 实现 `hub/internal/transform/registry_bridge.go`：
  - `BuildTenantRegistry(ctx, tenantID, basePlatformFuncs)` 拉取租户全部 `published` 转换器并注册到 `*flowlang.FuncRegistry`；
  - 运行时 handler 将 `[]flowlang.Value` 转为 wire JSON 调 `WorkerClient.Execute`，解码返回值为 `flowlang.Value` 并按 `manifest.Return` 严格执行 `flowlang.RuntimeValueMatchesType` 校验，同时将调用耗时/内存纳入 `EvalContext` 预算。

---

## Phase 4: 用例编排、HTTP API 与 Hub/Studio 接线

- [ ] **T012** 实现 `hub/internal/transform/service.go`：
  - `CreateDraft`, `UpdateDraft`（源码变更自动重置为 `draft`）, `Get`, `List`, `VerifyFixtures`（实测全部 Fixture 并做深度比对）, `Publish`（强制 ≥ 2 条 Fixture 且全部通过）, `Disable`, `ListPublishedManifests`。
- [ ] **T013** 实现 `hub/internal/transform/handler.go`：
  - 挂载 `/hub/api/v2/transforms` 全套 REST 端点（含 `/{id}/verify`, `/{id}/publish`, `/{id}/disable`, `/manifests`），接入 `control.AdminAuthenticator` 与租户上下文校验。
- [ ] **T014** 接线 `hub/cmd/hub/`（`app_config.go`, `app.go`, `app_bizruntime.go`）：
  - 新增 `HUB_TRANSFORM_WORKER_URL` 与 `HUB_TRANSFORM_WORKER_TOKEN` 配置；
  - 注册 `/hub/api/v2/transforms` 路由，并支持按租户把 `TransformRegistry` 注入 `bizruntime` / `studioserver` 的 FlowLang 检查与执行链路。

---

## Phase 5: 端到端测试、文档同步与最终门禁

- [ ] **T015** 编写 `hub/internal/transform/service_test.go`（覆盖 BDD 场景 **S1–S8, S12**：草稿/Fixture 门禁/发布/跨租户 404/核心函数遮蔽拦截/`ClearsTaint` 强制 `false` 与 `@pii` 阻断/`IRDigest` 防篡改/禁用失效/Worker 宕机报错）。
- [ ] **T016** 编写 `hub/internal/transform/integration_test.go`：自动拉起本地真实 `node transform-worker/src/index.mjs`（随机端口），端到端跑通 `CreateDraft -> Publish -> flowlang.CompileFlow -> flowlang.Runtime.Run`（真实执行 `build_dept_tree` + 恶意死循环/逃逸阻断）。
- [ ] **T017** 更新 `flowlang/docs/extensions.md` 与 `.agents/skills/flowlang-authoring/SKILL.md`，补充 L3 `transform-worker` 编写规范、Fixture 要求与安全边界。
- [ ] **T018** 全套门禁验收：
  - `(cd transform-worker && npm test)`
  - `(cd hub && go test -race -count=1 ./internal/transform/... ./pkg/bizpack/... ./pkg/engine/... ./pkg/studioserver/... ./cmd/hub/...)`
  - `(cd flowlang/go && go test -race -count=1 ./... && GOOS=wasip1 GOARCH=wasm go build ./...)`
  - Docker PostgreSQL（若已启动）验证 `006_transform_functions.sql` 幂等建表
  - `bash scripts/check-file-size.sh --changed`
