# FDE Studio 工程开发流程与协作规范（AGENTS.md）

> 所有新会话在本仓库进行功能开发、重构或修复时，**必须**遵循以下 **DDD + BDD + TDD** 标准化工作流，杜绝“先堆粗糙 Demo、边改边返工”。

---

## 1. 统一平台命名与访问前缀（方案 A）

| 中文名 | 英文名 | 目录 | 前端前缀 | 后端前缀 | 本地端口（后端 / 前端） |
| --- | --- | --- | --- | --- | --- |
| **FDE 总控台** | **FDE Ops** | `platform-ops/` | `/ops/` | `/ops/api/` | `:8091` / `:5176` |
| **FDE 中台** | **FDE Hub** | `hub/` + `admin-console/` | `/hub/` | `/hub/api/` | `:8090` / `:5175`（冲突时顺延） |
| **FDE 助理** | **FDE Agent** | `agent-web/` | `/agent/` | `/agent/api/` | `:8092` / `:5177` |
| **FDE 研发台** | **FDE Studio** | `studio/` | `/studio/`（Tauri 用 `/`） | 调 `/hub/api/` | — / `:1420` |
| **FDE 视图** | **FDE View** | `ui/` | `/h5/` | 调 `/hub/api/` | — / `:5178` |

---

## 2. 四步标准开发闭环（DDD → BDD → TDD → 门禁）

任何新需求或模块改造，**严格按以下 4 步推进**：

### Step 1：DDD 划定领域边界
动手前必须明确：
1. 属于哪个**限界上下文（Bounded Context）**：
   - `tenant`（总控租户与开户）、`auth/identity`（账号/邀请/会话/令牌）、`pack`（能力包）、`approval`（两阶段写审批）、`control`（连接器/熔断/审计）、`agent`（助理会话/巡检/IM）。
2. **领域分层要求**（后端 Go）：
   - `model / entity`：业务实体与不变量（纯逻辑，零 HTTP/DB 依赖）
   - `repository`：持久化接口（如 `AccountStore` / `SessionStore`）；生产环境必须提供真实 PostgreSQL 实现，内存实现仅用于单元测试
   - `service`：用例编排、事务与安全规则
   - `http / handler`：协议转换、参数校验、错误码映射（禁止把业务逻辑塞进 handler）

### Step 2：BDD 验收场景清单（先对齐再写代码）
开工前输出精简的 **Given / When / Then** 场景清单（覆盖 **正常流 + 边界条件 + 异常/越权流**），每条场景直接对应一条自动化测试：
- 例：`Given` 已轮换的 Refresh Token `When` 被重放提交 `Then` 返回 401 且吊销整条 `family_id` 并递增 `pe`。

### Step 3：TDD 红 → 绿 → 重构
- **先写失败测试**（Red）→ **写最小可通过实现**（Green）→ **重构消除重复**（Refactor）。
- 后端使用原生 **`go test`**（`*_test.go`），前端使用 **`vitest` + `@testing-library/react`**（`*.test.tsx`）。
- **禁止**无测试直接提交业务逻辑改动；**禁止**用空壳 Demo 冒充完整功能。

### Step 4：门禁验收（Definition of Done）
只有满足以下**全部**条件，功能才算完成：
1. 涉及的 Go 服务测试全绿：`go test ./...`
2. 涉及的前端测试全绿：`npm test`
3. 涉及的前端构建通过：`npm run build`（零 TS 错误）
4. 如涉及 DB 变更：提供幂等 SQL 迁移并在 Docker PostgreSQL（`127.0.0.1:5433`）验证建表通过
5. 如涉及 HTTP 接口：至少完成关键正常/异常请求冒烟验证

---

## 3. UI 与代码质量红线

- **管理端 UI 规范**：`FDE 总控台`（`/ops/`）与 `FDE 中台`（`/hub/`）统一使用 **Ant Design (`antd`)** 标准后台组件（`Layout` / `Table` / `Form` / `Modal` / `Drawer` / `Tabs` / `Popconfirm`），语言包统一 `zhCN`。
- **子路径资源规范**：前端引用 `public/` 下的静态资源（如 `icon.svg`）必须使用 `` `${import.meta.env.BASE_URL}icon.svg` ``，禁止硬编码 `/icon.svg`。
- **安全红线**：
  - 禁止明文存储密码、邀请令牌、开发者令牌或 Refresh Token（仅存 bcrypt / Argon2id 或 SHA-256 摘要）。
  - Web 端长期凭证使用 `HttpOnly + SameSite=Lax` Cookie，禁存 `localStorage`。
  - 禁用账号 / 令牌重放检测必须同步递增 `policy_epoch (pe)`。
- **高级架构师批判性评审角色**（详见 [.agents/rules/architect-review-role.md](.agents/rules/architect-review-role.md)）：
  - 凡涉及**需求评审、交互评审、架构与技术方案评审**，必须以高级架构师的批判性视角先查仓库代码与数据契约、做 10x–100x 规模与安全红队推演、按 `P0/P1/P2` 暴露真实缺陷并给出可执行替代方案，禁止无脑顺从或纸上谈兵。
- **协作模式纪律**：默认单 Agent 直接稳步开发，**未经用户显式指令（`/swarm`）禁止自动启动蜂群模式**。

---

## 4. 代码模块化与多语言文件拆分红线

> 详细规范位于 [.agents/rules/code-modularity.md](.agents/rules/code-modularity.md)（按语言分为 [Rust](.agents/rules/rust-modularity.md) / [TypeScript & React](.agents/rules/ts-react-modularity.md) / [Go](.agents/rules/go-modularity.md)），所有新写代码与重构**必须**遵守，严禁堆砌千行上帝文件：

- **非测试源码文件硬上限**：
  - **TypeScript / React**（`.ts` / `.tsx`）：**≤ 400 行**（React 视图组件建议 ≤ 300 行，复杂抽屉/页面拆目录子组件与纯 TS 工具；IPC 桥接按领域拆文件）
  - **Rust**（`.rs`）：**≤ 500 行**（目录入口 `mod.rs` 仅作导出门面 **≤ 150 行**；Tauri `#[tauri::command]` 薄适配层与领域实现分离；超百行单测必须独立到 `tests.rs` 或 `tests/`）
  - **Go**（`.go`）：**≤ 500 行**（按子域 + DDD `model / repository / service / handler` 分文件，`api.go` 仅作路由装配）
- **单函数 / 单组件上限**：≤ 80 行；命中多职责必须拆子函数或子组件。
- **童子军原则**：新文件从第一行起严守上限；改历史大文件时禁止继续往里堆新逻辑，必须抽离为新子模块。
- **自动门禁**：交付前运行 `bash scripts/check-file-size.sh <改动路径>` 核验行数全绿。

---

## 5. GitHub Spec Kit 工作流集成（`specify-cli` + `.agents/skills/`）

本仓库已接入 GitHub Spec Kit（`--integration agy`，宪法位于 [.specify/memory/constitution.md](.specify/memory/constitution.md)）。日常开发按需使用以下斜杠命令驱动上述 4 步闭环：

| Spec Kit 命令 | 对应闭环阶段 | 产出 / 作用 |
| --- | --- | --- |
| `/speckit-constitution` | 工程宪法 | 维护仓库级架构、安全、UI 与质量红线 |
| `/speckit-specify` | Step 1–2（DDD + BDD） | 创建功能规格（边界与 Given/When/Then 验收场景） |
| `/speckit-clarify` | 按需澄清 | 收敛跨服务、库归属、边界条件等歧义 |
| `/speckit-plan` | 契约先行 | 输出技术方案、DB 迁移、API/Cookie 契约 |
| `/speckit-tasks` | 任务分片 | 拆解为可独立测试、提交的小步任务 |
| `/speckit-implement` | Step 3（TDD） | 逐项执行 Red → Green → Refactor |
| `/speckit-converge` | Step 4（门禁验收） | 核对代码与 Spec 偏差，补齐剩余测试与验证 |

> **唯一目录红线**：本仓库所有新特性的规格（`spec.md`）、技术方案（`plan.md`）、任务清单（`tasks.md`）与验收检查表**唯一落盘路径为 `specs/NNN-<feature>/`**，严禁写入 `docs/superpowers/` 或引入 `superpowers` 工作流规则；该约束优先级高于任何外部/全局默认模板。

---

## 6. 常用验证命令速查

```bash
# 后端 Go 单测（按改动范围执行）
cd hub && go test ./...
cd platform-ops/server && go test ./...
cd agent-web/server && go test ./...

# 前端 Vitest 单测 + 构建
cd admin-console && npm test && npm run build
cd platform-ops/web && npm test && npm run build
cd agent-web/web && npm test && npm run build

# Rust 原生引擎单测（Studio Tauri）
cd studio/src-tauri && PATH="$HOME/.cargo/bin:$PATH" cargo test

# 代码模块化行数门禁（按改动路径或 --changed 检查）
bash scripts/check-file-size.sh --changed

# Docker 基础设施
docker compose up -d postgres redis
docker compose ps
```
