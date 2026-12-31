# FDE Studio Constitution

## Core Principles

### I. 物理隔离与 DDD 领域边界
- 全平台遵循 **FDE Ops**（`platform-ops/`，`/ops/`）、**FDE Hub**（`hub/` + `admin-console/`，`/hub/`）、**FDE Agent**（`agent-web/`，`/agent/`）、**FDE Studio**（`studio/`，`/studio/`）、**FDE View**（`ui/`，`/h5/`）五端独立边界。
- 总控台（`fde_ops`）与企业中台（`fde_hub`）数据库**物理隔离**；禁止跨服务隐式共享表，禁止厂商侧存储或查看客户企业内部员工、子账号与业务数据。
- 后端 Go 服务严格遵守 `model / entity` → `repository` → `service` → `http / handler` 四层职责，禁止将业务逻辑或权限校验塞进 handler。

### II. 禁止静默降级到内存实现（NON-NEGOTIABLE）
- `InMemory*Store` 仅允许用于单元测试和显式 Demo 模式。
- 生产环境必须使用真实 PostgreSQL / Redis 持久化；缺少必要的 DB/Redis/签名密钥配置时应 Fail-Fast 或显式报错，禁止静默回退到内存实现。

### III. BDD 契约先行与 TDD 红绿重构（NON-NEGOTIABLE）
- 中大型需求（涉及 DB、鉴权、跨模块或跨端改动）开工前必须先在 Spec 中对齐 **Given / When / Then** 验收清单、DB Schema 归属及 HTTP API 契约（含前缀与 Cookie 策略）。
- 严格执行 **Red → Green → Refactor**：先写失败测试（Go 原生 `go test` / 前端 `vitest` + `@testing-library/react`），再写最小可通过实现，最后重构。
- 禁止无测试直接提交业务逻辑改动；禁止用空壳 Demo 冒充完整功能。

### IV. 安全红线（NON-NEGOTIABLE）
- 禁止明文存储密码、邀请令牌（`invtok_*`）、开发者令牌（`fdetok_*`）或 Refresh Token（仅存 `bcrypt` / `Argon2id` 或 SHA-256 摘要）。
- Web 端长期凭证使用 `HttpOnly + SameSite=Lax` Cookie（生产环境启用 `Secure`），禁止存入 `localStorage`；Access Token 优先驻留内存。
- 禁用账号、角色降级或 Refresh Token 重放检测必须同步递增 `policy_epoch (pe)` 并吊销相关会话/令牌。
- 每个涉及身份或资源的 Feature 必须包含至少 3 类异常测试：未认证（`401`）、越权/跨租户 IDOR（`403`/`404`）、凭证过期/作废/重放。

### V. 管理端 UI 与子路径资源规范
- `FDE 总控台`（`/ops/`）与 `FDE 中台`（`/hub/`）统一使用 **Ant Design (`antd`)** 标准后台组件（`Layout` / `Table` / `Form` / `Modal` / `Drawer` / `Tabs` / `Popconfirm`），语言包统一 `zhCN`。
- 引用 `public/` 下的静态资源必须使用 `` `${import.meta.env.BASE_URL}icon.svg` ``，禁止硬编码根路径。

### VI. 代码模块内聚与文件行数红线（NON-NEGOTIABLE）
- 遵循 [.agents/rules/code-modularity.md](../../.agents/rules/code-modularity.md) 及对应语言拆分规范（Rust / TypeScript-React / Go），杜绝千行单文件：
  - 非测试源码文件硬上限：**TS/TSX ≤ 400 行**（React 组件建议 ≤ 300 行）、**Rust ≤ 500 行**（`mod.rs` ≤ 150 行，测试独立于 `tests.rs`）、**Go ≤ 500 行**（按子域与 DDD 分层拆文件）。
  - 单函数/单组件 ≤ 80 行；新增文件零例外，修改历史大文件必须抽离新子模块。
  - 门禁验收阶段必须对本次新增/重构模块运行 `bash scripts/check-file-size.sh <target>` 并零违规通过。

### VII. 高级架构师批判性评审与按需协作纪律
- 遵循 [.agents/rules/architect-review-role.md](../../.agents/rules/architect-review-role.md)：所有需求评审、交互评审与技术方案评审必须以高级架构师的批判性红队视角核查仓库现状、暴露 `P0/P1/P2` 结构性风险（多租户隔离、万级规模性能、安全底线、跨端契约对齐与 YAGNI 权衡），并给出可执行替代方案，禁止顺从式评审。
- 实施阶段默认单 Agent 稳步推进，未经用户显式触发 `/swarm` 禁止自动启动蜂群模式。

## Development Workflow（GitHub Spec Kit × AGENTS.md）

1. **`/speckit-constitution`**：维护本文件（工程宪法，与根目录 `AGENTS.md` 保持一致）。
2. **`/speckit-specify`**：编写 Feature Spec（目标、DDD 边界、BDD 验收清单，不写实现细节）。
3. **`/speckit-clarify`（按需）**：对模糊需求、跨服务衔接或边界条件提问收敛。
4. **`/speckit-plan`**：产出技术方案、DB 迁移归属、API 契约、Cookie/前缀规范与分层设计。
5. **`/speckit-tasks`**：按可独立测试提交的小步拆解任务清单（借鉴 Story Sharding，一单一测一提交）。
6. **`/speckit-implement`**：按任务执行 TDD（Red → Green → Refactor）。
7. **`/speckit-converge`**：核对实现与 Spec 差异，运行门禁（`go test ./...`、`npm test`、`npm run build`、Docker PG 幂等迁移及关键接口冒烟），将未完成项补回任务清单直至全部通过。

- **唯一产物目录红线（NON-NEGOTIABLE）**：本仓库所有新特性规格、技术方案、任务清单统一归档于 `specs/NNN-<feature>/`，禁止新增 `docs/superpowers/` 目录或依赖 `superpowers` 工作流技能。

## Governance

- 本宪法与根目录 `AGENTS.md` 同为仓库最高工程约束；任何例外必须在 Spec/PR 中说明原因与迁移计划。
- 变更本宪法需同步更新版本号与修订日期，并保持 `AGENTS.md` 引用一致。

**Version**: 1.2.1 | **Ratified**: 2026-12-28 | **Last Amended**: 2026-12-31
