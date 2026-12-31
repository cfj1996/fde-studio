# Feature Specification: 012 — 独立断网 JS/TS Transform Worker 沙箱与租户自定义转换器

**Feature ID**: `012-js-transform-worker`  
**Status**: Approved Architecture (Option 2 — Isolated Disconnected JS/TS Transform Worker)  
**Owner**: FDE Hub & FlowLang Platform  
**Created**: 2026-12-31

---

## 1. 背景与核心目标

FlowLang v1 已通过 13 个声明式子句、6 个列表推导与 62 个零依赖纯内置函数覆盖约 95% 的业务数据整形与 BI 图表场景（含时间轴补零、窗口累计/均线/环比、多键 `group_by`、宽长表互转与分位数）。

针对剩余约 5% 确实无法通过声明式配置表达的长尾复杂纯计算（例如：任意深度扁平转树 `build_tree`、客户专属交叉透视矩阵、异构报文重组、定制价格/折扣分段算法），需要提供**“免发版 Hub、多租户安全隔离、AI/FDE 工程师低门槛编写”的自定义数据转换兜底机制**。

### 核心设计铁律（不可突破）

1. **绝不内联进 `.flow` 语法**：`.flow` 语言层 **0 新增脚本关键字**；所有自定义转换器作为独立受管资产，经强类型 `FuncManifest` 挂载到对应租户的 `flowlang.FuncRegistry`，在 `.flow` 中仅以普通纯函数名调用。
2. **严格纯函数（Zero I/O）**：转换器只允许纯内存计算 `(args...) -> result`，**严禁**访问网络、文件系统、环境变量、子进程或宿主机全局状态；所有外部 I/O 仍由 FlowLang `fetch` / `commit` 统一治理。
3. **物理进程与容器隔离**：转换脚本绝不在 Go Hub 主进程内运行，必须运行在独立、断公网（`internal: true`）、只读根文件系统、硬内存上限且支持强制终止线程的 Node.js 22 `transform-worker` 容器中。
4. **污点守恒与防篡改**：
   - 自定义转换器强制 **`ClearsTaint: false`**（禁止借脚本“洗白” `@pii` / `@confidential` 敏感字段）。
   - 源码内容自动计算 `SHA-256` 写入 `FuncManifest.Version`（如 `"sha256:<hex>"`），进而锁入 Flow 的 Canonical JCS `IRDigest`——**任何源码修改都会令已审批的 Flow 签名失效，必须重新过审**。
5. **发布前样本回归门禁（AI 友好）**：每个自定义转换器必须附带 **至少 2 条真实脱敏输入/输出 Fixture 样本**，且在真实 `transform-worker` 上 100% 跑通后才允许 `publish`。

---

## 2. DDD 限界上下文与领域边界

- **所属限界上下文**：`transform`（位于 `hub/internal/transform/`）+ 无状态计算边车/微服务 `transform-worker/`。
- **与其他上下文的关系**：
  - **对 `flowlang/go`（上游核心）**：**零修改、零依赖耦合**，100% 复用已有 [`FuncManifest`](file:///home/antigravity/cfj1996/fde-studio/flowlang/go/func_registry.go#L13-L22)、[`FuncRegistry`](file:///home/antigravity/cfj1996/fde-studio/flowlang/go/func_registry.go#L30-L34)、`ProtocolRequest.ExternFuncs` 与 `extern_funcs` IR 摘要锁定。
  - **对 `bizruntime` / `studioserver`（消费方）**：按 `tenant_id` 获取该租户已发布的 `*flowlang.FuncRegistry`（与平台原生 L1 函数合并），注入 FlowLang 静态检查与 `Runtime.Run`。
  - **对 `auth/identity`**：所有管理 API 复用现有 `control.AdminAuthenticator`（按角色校验权限与 `tenant_id` 隔离）。

### 领域实体与核心不变量

| 实体 | 关键属性 | 业务不变量（纯领域规则，零 HTTP/DB 依赖） |
| :--- | :--- | :--- |
| **`TransformFunction`** | `id`, `tenant_id`, `name`, `doc`, `params` (`[]string`), `return_type` (`string`), `code` (`string`), `code_sha256`, `cost`, `timeout_ms`, `fixtures` (`[]FixtureCase`), `status` (`draft \| published \| disabled`), `created_by`, `updated_at` | 1. `(tenant_id, name)` 租户内唯一；<br>2. `name` 必须符合 `^[a-z][a-z0-9_]{1,63}$` 且不得与 FlowLang 核心内置函数或平台 L1 函数重名；<br>3. `params` 与 `return_type` 必须通过 `flowlang.FuncManifest` 静态类型校验；<br>4. `clears_taint` **恒为 `false`**；<br>5. `code` 非空且 ≤ 32 KiB；<br>6. `timeout_ms` 默认 `50`，合法范围 `10..200`；<br>7. `status == published` 前必须拥有 ≥ 2 条 `FixtureCase` 且全部通过 Worker 实测；<br>8. 导出 `FuncManifest.Version = "sha256:" + code_sha256[:16]`。 |
| **`FixtureCase`** | `name`, `args` (`[]any`), `expected` (`any`) | `name` 非空、`len(args) == len(params)`，实测返回值深度相等（遵循 Decimal/JSON 数值规范）。 |

---

## 3. BDD 验收场景清单（Given / When / Then）

每条场景在实施阶段均对应自动化单测或集成测试：

### 3.1 正常流（创建 → Fixture 验证 → 发布 → Flow 编排执行）

- **S1 — 创建草稿并自动计算内容哈希**
  - `Given` 租户 `t1` 管理员提交合法转换器 `build_dept_tree`（`params: ["list<any>", "string", "string"]`, `return: "list<any>"`, 合法纯 JS 代码与 2 条 Fixture）
  - `When` 调用 `POST /hub/api/v2/transforms`
  - `Then` 返回 `201 Created`，状态为 `draft`，`code_sha256` 自动计算，`clears_taint` 强制为 `false`，且此时 Flow 尚不可调用该未发布函数。

- **S2 — Fixture 实测验证通过后发布**
  - `Given` 租户 `t1` 存在草稿 `build_dept_tree` 且包含 2 条预期匹配的 Fixture
  - `When` 调用 `POST /hub/api/v2/transforms/{id}/publish`
  - `Then` Hub 自动调用 `transform-worker` 逐条执行全部 Fixture；全部通过后状态变为 `published`，返回 `manifest`（含 `version: "sha256:..."`）。

- **S3 — 在 `.flow` 中像普通函数一样静态检查与运行**
  - `Given` 租户 `t1` 已发布 `build_dept_tree`，且 `.flow` 中编写 `let tree = build_dept_tree(depts, "id", "parent_id")`
  - `When` 通过租户 `FuncRegistry` 编译并执行该 Flow
  - `Then` 静态类型检查零警告通过；运行时 Hub 通过 `WorkerClient` 调用 `transform-worker` 返回嵌套树结果；执行结果与返回值类型严格匹配 `manifest.Return`。

### 3.2 边界条件与防篡改流

- **S4 — 源码变更强制改变 Flow `IRDigest`**
  - `Given` 某 Flow 引用 `build_dept_tree` 并编译得到 `IRDigest = D1`
  - `When` 管理员修改 `build_dept_tree` 代码并重新发布（生成新 `code_sha256`）
  - `Then` 再次编译同一份 `.flow` 得到的 `IRDigest = D2 != D1`，已绑定 `D1` 的旧审批单自动失效。

- **S5 — 禁用/下线转换器立即阻断运行**
  - `Given` `build_dept_tree` 被置为 `disabled`
  - `When` 租户 `t1` 重新编译或执行引用该函数的 Flow
  - `Then` 静态编译报 `E_SYMBOL_UNDEFINED`，运行时调用返回结构化错误。

- **S6 — 缺少足够 Fixture 或 Fixture 断言失败拒绝发布**
  - `Given` 转换器仅提供 1 条 Fixture，或某条 Fixture 实际输出与 `expected` 不一致
  - `When` 调用 `/publish`
  - `Then` 返回 `422 Unprocessable Entity` 并附带逐条 Fixture 差异报告，状态保持 `draft`。

### 3.3 安全、沙箱与越权流

- **S7 — 跨租户严格隔离（防 IDOR）**
  - `Given` 租户 `t1` 已发布 `custom_calc`，租户 `t2` 未发布
  - `When` 租户 `t2` 编译引用 `custom_calc` 的 Flow，或尝试读取/修改 `t1` 的转换器 ID
  - `Then` 编译报 `E_SYMBOL_UNDEFINED`；跨租户管理接口返回 `404 Not Found`。

- **S8 — 禁止遮蔽核心内置函数与篡改 `clears_taint`**
  - `Given` 请求注册名为 `sum` 或 `mask_phone` 的转换器，或尝试传入 `clears_taint: true`
  - `When` 提交创建/更新请求
  - `Then` 核心内置函数同名被拒绝（`400`）；`clears_taint` 始终被强制忽略/拒绝保持为 `false`；将 `@pii` 字段传入自定义转换器后直接输出仍被 FlowLang 静态阻断（`E_SEC_TAINT_EXPOSED`）。

- **S9 — 死循环超时硬终止与 Worker 自愈**
  - `Given` 恶意代码 `export default function() { while (true) {} }`，`timeout_ms: 50`
  - `When` `transform-worker` 执行该代码
  - `Then` 在 ~50ms 内强制 `worker.terminate()` 终止隔离线程并返回 `ERR_TIMEOUT`（HTTP 408/504）；Worker 池自动补拉新线程，紧接着的正常请求毫秒级成功，主进程与其它请求完全不受影响。

- **S10 — 内存炸弹与超大输出防护**
  - `Given` 恶意代码不断扩容字符串/数组（`let s="a"; while(true) s+=s;`）或返回超过 1 MiB 的对象
  - `When` `transform-worker` 执行该代码
  - `Then` 触发 `worker_threads` 堆上限或输出上限，返回 `ERR_OOM` / `ERR_OUTPUT_TOO_LARGE`，Worker 隔离线程退出并重建，主服务零崩溃。

- **S11 — 沙箱禁网与禁宿主 API（零逃逸）**
  - `Given` 代码尝试访问 `fetch`、`require("fs")`、`process.env`、`globalThis.constructor.constructor("return process")()`
  - `When` `transform-worker` 执行该代码
  - `Then` 在 `vm` 无原型沙箱与断网容器双重防线下直接报错（`ERR_RUNTIME` / `ERR_FORBIDDEN_API`），无法读取任何宿主环境变量、文件或发起任何网络连接。

- **S12 — Worker 不可用 / 超时错误映射为结构化 `FlowError`**
  - `Given` `transform-worker` 宕机或未鉴权（错误 `X-Transform-Token`）
  - `When` Flow 执行到该自定义转换器
  - `Then` 转换器报错作为 Fatal `ErrCatRuntimeEval`（不可被 `on_error: null` 静默吞噬）透传给调用方并保留完整 `ExecutionTrace`。

---

## 4. 非功能约束与范围边界

- **v1 明确包含**：
  - 独立 `transform-worker/`（Node.js 22 零外部依赖核心 + 单元测试 + `Dockerfile` + `docker-compose.yml` 断网服务配置）
  - `hub/internal/transform/`（完整 DDD 4 层：model / memory & postgres store / worker HTTP client / `FuncRegistry` 桥接 / service / HTTP handler）
  - PostgreSQL 幂等迁移 `006_transform_functions.sql` 及 `hub/internal/storage/postgres_schema.sql` 同步
  - `hub/cmd/hub/` 路由与配置接线 + `hub/pkg/studioserver/` 自动注入租户 manifest
  - `flowlang/docs/extensions.md` 与 `SKILL.md` 同步更新
- **v1 明确不做（YAGNI）**：
  - 不做前端在线 IDE 复杂代码编辑器页面（先通过 API + Studio/CLI 联调，后续再在 `admin-console` 挂轻量管理页）；
  - 不做第三方 npm 包动态安装（严格限制纯 JS/ES2023 标准库）；
  - 不做多语言（Python/Rust）Worker，保持 `WorkerClient` 协议语言无关以备未来无缝换 WASM。
