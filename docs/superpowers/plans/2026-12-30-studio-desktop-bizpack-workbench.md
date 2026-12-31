# 子计划 6/6：FDE Studio 桌面研发台（BizPack v0.2 工作台 + 内置校验/实测/打包/重扫）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为 FDE 研发台（`studio/` + `hub/pkg/studioserver/`）交付完整的 BizPack v0.2 研发态闭环（设计文档 §11 七步路径 + D1/D2/D4/D7/D12/D16/D21–D26）：极简建项（仅项目名 + Git 源码目录）、老后台菜单范围树、以业务对象为中心的三栏工作台、手动与 OpenAPI/HAR/curl 无 AI 完整接入、右栏「开发助手（按需 `@` 资料、diff 逐条审阅）+ 证据与冲突裁决」、底栏「运营模拟（透明轨迹 + 本地环境钥匙串覆盖）」、以及内置校验/实测/OAuth 自检/重扫/签发 `.fdepack` 与一键上传 Hub（本版本零独立 CLI）。

**Architecture:**
- **内置 Go 研发引擎服务库（`hub/pkg/studioserver/`）**：纯 Go 库（非独立 CLI），复刻零重复逻辑，直接封装已验证的 `hub/pkg/bizpack`、`hub/pkg/engine`、`hub/pkg/oauthconformance`，提供本地回环（`127.0.0.1`）HTTP 接口：
  - `/studio/v2/validate`（静态校验 + 发布门禁）、`/studio/v2/rescan`（LF 规范化证据哈希 + `AnalyzeImpact`）、`/studio/v2/test-run`（离线样本 + 在线测试夹具）、`/studio/v2/oauth-conformance`（6 项 OAuth 2.1 自检）、`/studio/v2/pack`（强制发布门禁 + `bizpack.Diff` + Ed25519 签名 `.fdepack` 打包）、`/studio/v2/simulate/*`（本地覆盖模式下的真实 `engine.Executor` 运营模拟与执行轨迹）。
- **Rust Tauri 原生模块（`studio/src-tauri/src/bizpack_studio/`）**：严守 `AGENTS.md` §4（`mod.rs` ≤ 150 行、单 `.rs` ≤ 500 行、单函数 ≤ 80 行、单测独立至 `tests.rs`）：
  - `workspace.rs`：极简建项（仅 `name` + `pack_dir`，生成干净 6 层目录骨架）、BizPack v0.2 分层 YAML 读写、写前强拦截 `baseUrl`/`token`/`secret` 泄漏进包目录。
  - `secret_vault.rs`：本地测试环境覆盖与安全密钥库（`LocalSecretVault` 加密/钥匙串托管，严禁把明文 token 写入 `.fde-local.json` 或包目录，彻底避免设计 §16 历史坑）。
  - `importers.rs`：无 AI 确定性导入器（前端路由 → 菜单范围树、OpenAPI 3/Swagger → `Request`/`Operation`、HAR/curl → `Request`/`Operation` 且自动剥离 `Authorization`/`Cookie`/`x-c3-token` 等敏感请求头）。
  - `rescan.rs`：本地 LF 规范化 SHA-256 切片哈希核对与冲突阻断门禁。
  - `commands.rs`：薄 `#[tauri::command]` 适配层 + Hub `POST /control/v2/bizruntime/packs/upload` 上传命令，在 `studio/src-tauri/src/lib.rs` 最小增量注册。
- **Studio 前端工作台（`studio/src/bizpack/`）**：严守 TS/TSX ≤ 400 行（React 视图 ≤ 300 行）、单函数/组件 ≤ 80 行，静态资源全部使用 `${import.meta.env.BASE_URL}`：
  - 7 步工作流全覆盖：项目首页 + 极简建项弹窗 → 左栏菜单范围树与对象列表 → 中栏对象编辑与实时门禁徽章（`结构 ✓`/`证据 ✓`/`实测 ✓`）+ 手动/OpenAPI/HAR/curl 三入口 → 右栏双标签（`[开发助手]` 资料引用与 diff 逐条接受/驳回 + `[证据与冲突]` 逐条裁决） → 底栏可展开全屏 `[运营模拟]`（对话 + A2UI 合表 + 透明引擎轨迹） → 一键校验/实测/OAuth 自检/重扫/签发 `.fdepack` 上传 Hub。
- **零旧测试回归**：保留现有 `studio` 旧测试全绿，通过顶栏一级入口切换到全新 BizPack v0.2 研发台。

**Tech Stack:** Go 1.24 (`hub/pkg/studioserver`), Rust 2021 (`studio/src-tauri`, `serde`/`serde_yaml`/`sha2`/`hmac`/`reqwest`), React 19 + TypeScript + Vite 6 + Vitest + `@testing-library/react`.

---

## BDD 验收场景总表（与自动化测试一一对应）

| 场景 ID | Given / When / Then | 对应测试 |
| --- | --- | --- |
| **S1** | `Given` 开发者在 Studio 新建项目 `When` 仅输入项目名称与 Git 包源码目录（不填任何资料或环境） `Then` 极简建项成功，生成 6 层 BizPack v0.2 目录骨架，且包内零环境配置/零明文 token | `bizpack_studio/tests.rs`, `BizPackWorkbench.test.tsx` |
| **S2** | `Given` 开发者配置本地测试环境覆盖（`baseUrl` + `token`） `When` 保存覆盖配置 `Then` `token` 仅存入独立安全密钥库（`secret_vault`），包目录与 `.fde-local.json` 中零明文 token；UI 仅展示 `hasToken: true` | `bizpack_studio/tests.rs`, `BizPackWorkbench.test.tsx` |
| **S3** | `Given` 无 AI 环境下开发者导入前端路由配置、OpenAPI、HAR 或 `curl`（含 `Authorization: Bearer secret`） `When` 执行导入 `Then` 生成菜单范围树与 BizPack v0.2 `Request`/`Operation` 草稿，自动剥离全部认证请求头，且支持手工编辑保存 | `bizpack_studio/tests.rs`, `BizPackWorkbench.test.tsx` |
| **S4** | `Given` 存在未裁决的代码-文档冲突（`conflict.status = open`） `When` 点击打包发布 `.fdepack` `Then` 强制阻断发布并高亮冲突清单；逐条在右栏 `[证据与冲突]` 裁决为 `resolved` 后再次校验，方可生成带 Diff 报告的签名 `.fdepack` | `studioserver_test.go`, `bizpack_studio/tests.rs`, `BizPackWorkbench.test.tsx` |
| **S5** | `Given` 客户老系统源码发生变更（内容变化或函数行号漂移） `When` 触发手动重扫（或发布前强制重扫） `Then` 计算 LF 规范化 SHA-256，精确列出受影响的对象、操作与规则清单，并区分行号漂移与实质变更 | `studioserver_test.go`, `bizpack_studio/tests.rs`, `BizPackWorkbench.test.tsx` |
| **S6** | `Given` 右栏 `[开发助手]` 引用外部资料（文件夹/文档/MCP）并提出业务网修改建议 `When` 开发者逐条点击接受或驳回 diff `Then` 仅被接受的 diff 写入业务网且实时刷新 `结构 ✓`/`证据 ✓`/`实测 ✓` 徽章，AI 绝不静默覆盖 | `BizPackWorkbench.test.tsx` |
| **S7** | `Given` 底栏 `[运营模拟]` 处于本地覆盖环境 `When` 开发者以运营口吻发起场景 1（补齐等级价）与场景 2（创建商品并带等级价） `Then` 完整展示 A2UI 合表预览、差异确认卡与引擎每步执行轨迹（权限裁剪 → 草稿合并 → CEL 求值 → 确认 → HTTP 请求 → 回读），且写操作仍强制真人点击确认 | `studioserver_test.go`, `BizPackWorkbench.test.tsx` |

---

## 文件与模块清单

| 路径 | 职责 | 行数预算 |
| --- | --- | --- |
| `hub/pkg/studioserver/types.go` | Studio 本地引擎服务请求/响应 DTO（校验、重扫、实测、自检、打包、模拟） | ≤ 240 |
| `hub/pkg/studioserver/service.go` | 编排 `bizpack` + `engine` + `oauthconformance` 的核心服务实现 | ≤ 420 |
| `hub/pkg/studioserver/handler.go` | `/studio/v2/*` 回环 HTTP 处理器（强制只读/本地环境隔离，禁落盘 token） | ≤ 300 |
| `hub/pkg/studioserver/studioserver_test.go` | 覆盖 S4, S5, S7（实跑 `kp-mall` 校验、重扫、打包、OAuth 自检与模拟轨迹） | — |
| `studio/src-tauri/src/bizpack_studio/mod.rs` | 模块导出门面（仅导出） | ≤ 60 |
| `studio/src-tauri/src/bizpack_studio/types.rs` | BizPack v0.2 项目、菜单范围、本地覆盖、导入与重扫结构体 | ≤ 260 |
| `studio/src-tauri/src/bizpack_studio/secret_vault.rs` | 本地测试 token 加密密钥库（严禁 `.fde-local.json` 明文） | ≤ 220 |
| `studio/src-tauri/src/bizpack_studio/workspace.rs` | 极简建项、6 层 YAML 读写与禁密漏门禁 | ≤ 380 |
| `studio/src-tauri/src/bizpack_studio/importers.rs` | 前端路由/OpenAPI/HAR/curl 无 AI 确定性导入与敏感头剥离 | ≤ 340 |
| `studio/src-tauri/src/bizpack_studio/rescan.rs` | LF 规范化证据哈希重扫与受影响清单计算 | ≤ 240 |
| `studio/src-tauri/src/bizpack_studio/commands.rs` | 薄 `#[tauri::command]` 适配层 + Hub `.fdepack` 上传 | ≤ 240 |
| `studio/src-tauri/src/bizpack_studio/tests.rs` | Rust 完整单测（覆盖 S1–S5） | — |
| `studio/src-tauri/src/lib.rs` | 最小增量注册 `pub mod bizpack_studio` 与命令 | 仅增 ≤ 15 行 |
| `studio/src/bizpack/bizPackStudioTypes.ts` | 前端 BizPack v0.2 工作台类型定义 | ≤ 260 |
| `studio/src/bizpack/bizPackStudioDemo.ts` | `kp-mall` 商品管理完整本地研发态状态机与示例数据 | ≤ 320 |
| `studio/src/bizpack/bizPackStudioClient.ts` | Tauri IPC + Go `studioserver` + Demo 回退客户端 | ≤ 260 |
| `studio/src/bizpack/components/BizPackProjectsView.tsx` | Step 1–2：项目首页（进度/冲突/失效项）+ 极简新建项目弹窗 | ≤ 260 |
| `studio/src/bizpack/components/ScopeAndObjectsSidebar.tsx` | Step 3：左栏老后台菜单范围树（含范围外替代声明）+ 对象列表 | ≤ 240 |
| `studio/src/bizpack/components/ImportSpecModal.tsx` | Step 4：手动/OpenAPI/HAR/curl 导入弹窗 | ≤ 200 |
| `studio/src/bizpack/components/ObjectWorkbenchPane.tsx` | Step 4：中栏对象编辑、规则、A2UI 预览与实时校验徽章 | ≤ 290 |
| `studio/src/bizpack/components/DevAssistantAndEvidencePane.tsx` | Step 4：右栏双标签（开发助手 `@` 资料 + diff 审阅 / 证据与冲突裁决） | ≤ 280 |
| `studio/src/bizpack/components/OpsSimulatorDrawer.tsx` | Step 4–5：底栏可展开全屏「运营模拟」（场景 1/2 + 透明轨迹） | ≤ 280 |
| `studio/src/bizpack/components/PublishAndRescanModal.tsx` | Step 5–7：一键校验/实测/OAuth 自检/重扫/版本 Diff/签名打包上传 Hub | ≤ 280 |
| `studio/src/bizpack/BizPackWorkbenchPage.tsx` | 三栏主工作台 + 本地环境钥匙串覆写弹窗 + 顶栏串联 | ≤ 280 |
| `studio/src/App.tsx` + `TopEntryShell.tsx` | 极小增量：新增「BizPack v0.2 研发台」入口，零旧测试回归 | 仅增 ≤ 25 行 |
| `studio/src/__tests__/BizPackWorkbench.test.tsx` | 覆盖 S1–S7 全链路 Vitest + Testing Library 测试 | — |

---

## Task 1：内置 Go Studio 研发引擎服务库（`hub/pkg/studioserver/`）

**Files:**
- Create: `hub/pkg/studioserver/types.go`
- Create: `hub/pkg/studioserver/service.go`
- Create: `hub/pkg/studioserver/handler.go`
- Create: `hub/pkg/studioserver/studioserver_test.go`

- [ ] **Step 1 (Red — 测试 S4, S5, S7):** 编写 `studioserver_test.go`，直接基于 `hub/pkg/bizpack/testdata/kp-mall` 临时拷贝验证：
  - `POST /studio/v2/validate`：有效包通过；插入未裁决冲突或语法错误时返回结构化 `issues` 且 `publishable=false`；
  - `POST /studio/v2/rescan`：修改源文件内容后精确报告受影响的 `evidence`/`object`/`operation`，区分行号漂移与实质哈希变化；
  - `POST /studio/v2/pack`：未裁决冲突阻断打包（400）；全部裁决后返回 `bizpack.Diff` 变更清单 + 可由 `bizpack.VerifyAndLoadArchive` 验签通过的 `.fdepack`（base64/二进制）；
  - `POST /studio/v2/oauth-conformance`：直连 `mockauth.NewServer` 返回 6/6 `StatusPassed`；
  - `POST /studio/v2/test-run` & `POST /studio/v2/simulate/*`：运行离线样本 + 本地覆盖模拟场景 1/2，返回完整步骤轨迹（权限裁剪、草稿、CEL、差异卡、`confirm_token` 执行与回读），确认本地 token 仅在内存中透传、不落盘到包目录。
- [ ] **Step 2 (Green — 实现 `types.go`, `service.go`, `handler.go`):**
  - 仅依赖 `pkg/bizpack`、`pkg/engine`、`pkg/oauthconformance` 和 Go 标准库（零 `database/sql` / `hub/internal/*` 依赖！）。
  - 严格校验 `pack_dir` 路径合法性，禁止路径穿越；强制非空 Ed25519 密钥签发 `.fdepack`。
- [ ] **Step 3 (验证):**
  - `cd hub && go test -race -count=1 ./pkg/studioserver/... -v`
  - `cd hub && go test ./...`
  - `cd hub && go vet ./pkg/studioserver/...`
  - `bash scripts/check-file-size.sh hub/pkg/studioserver`
- [ ] **Step 4 (Commit):** 提交 `feat(studioserver): add built-in Go Studio validation, rescan, fixture, conformance, packager, and simulator service`。

---

## Task 2：Rust Tauri 原生模块（`studio/src-tauri/src/bizpack_studio/`）

**Files:**
- Create: `studio/src-tauri/src/bizpack_studio/mod.rs`
- Create: `studio/src-tauri/src/bizpack_studio/types.rs`
- Create: `studio/src-tauri/src/bizpack_studio/secret_vault.rs`
- Create: `studio/src-tauri/src/bizpack_studio/workspace.rs`
- Create: `studio/src-tauri/src/bizpack_studio/importers.rs`
- Create: `studio/src-tauri/src/bizpack_studio/rescan.rs`
- Create: `studio/src-tauri/src/bizpack_studio/commands.rs`
- Create: `studio/src-tauri/src/bizpack_studio/tests.rs`
- Modify: `studio/src-tauri/src/lib.rs`（注册 `pub mod bizpack_studio` 与命令）

- [ ] **Step 1 (Red — Rust 测试 S1–S5):** 编写 `tests.rs`：
  - 极简建项生成 6 层 BizPack v0.2 目录结构（`pack.yaml`, `shared/`, `requests/`, `objects/`, `operations/`, `ui/`, `evidence/`, `tests/`），不含任何环境信息或客户源码；
  - `secret_vault` 加密存取本地测试 token，断言包目录与 `.fde-local.json` 中绝不出现明文 token；
  - `assert_no_env_or_secrets_in_pack_dir` 拦截任何误写入 `pack.yaml`/`requests/` 的 `baseUrl`/`Bearer`/`token`；
  - 无 AI 导入器测试：路由配置 → `ScopeItem[]` 菜单树、OpenAPI 3 JSON/YAML → `Request`/`Operation`、HAR 与 `curl` → `Request`/`Operation` 并验证 `Authorization`/`Cookie`/`x-c3-token` 被彻底剥离；
  - `rescan` 本地 LF 规范化 SHA-256 校验（识别 `\r\n` 统一、内容变更漂移与未裁决冲突计数）。
- [ ] **Step 2 (Green — 实现全部模块并挂载至 `lib.rs`):** 严守 `mod.rs` ≤ 150 行、每个非测试 `.rs` ≤ 500 行、单函数 ≤ 80 行。
- [ ] **Step 3 (验证):**
  - `cd studio/src-tauri && PATH="$HOME/.cargo/bin:/opt/cargo/bin:$PATH" cargo test bizpack_studio`
  - `cd studio/src-tauri && PATH="$HOME/.cargo/bin:/opt/cargo/bin:$PATH" cargo test`
  - `bash scripts/check-file-size.sh studio/src-tauri/src/bizpack_studio`
- [ ] **Step 4 (Commit):** 提交 `feat(studio-tauri): add native BizPack v0.2 workspace, encrypted local secret vault, importers, and rescan module`。

---

## Task 3：Studio 前端客户端与对象中心三栏工作台核心组件（Steps 1–4）

**Files:**
- Create: `studio/src/bizpack/bizPackStudioTypes.ts`
- Create: `studio/src/bizpack/bizPackStudioDemo.ts`
- Create: `studio/src/bizpack/bizPackStudioClient.ts`
- Create: `studio/src/bizpack/components/BizPackProjectsView.tsx`
- Create: `studio/src/bizpack/components/ScopeAndObjectsSidebar.tsx`
- Create: `studio/src/bizpack/components/ImportSpecModal.tsx`
- Create: `studio/src/bizpack/components/ObjectWorkbenchPane.tsx`
- Create: `studio/src/bizpack/components/DevAssistantAndEvidencePane.tsx`

- [ ] **Step 1 (安装依赖与客户端/组件实现):**
  - 在 `studio/` 运行 `npm ci` 安装依赖并确认现有基线测试状态；
  - 实现类型、Tauri IPC + Go `studioserver` + `kp-mall` Demo 回退客户端，以及 Steps 1–4 的 5 个模块化视图组件（每个 ≤ 300 行、单组件/函数 ≤ 80 行）：
    - 极简建项弹窗仅收项目名与包源码目录（D23）；
    - 左栏菜单范围树支持 `in_scope` / `out_of_scope` 与范围外替代声明（如 `素材库 -> 本期直接上传`，D2）；
    - 中栏围绕业务对象编辑字段/映射/关联/操作/规则/A2UI 预览，实时展示 `结构 ✓` / `证据 ✓` / `实测 ✓` 徽章，支持手动、OpenAPI/HAR/curl 导入与 AI diff 采纳三入口（D21）；
    - 右栏双标签 `[开发助手]`（按需添加或 `@` 引用资料、逐条接受/驳回 diff，绝不静默覆盖）与 `[证据与冲突]`（展示代码 vs 文档主张并逐条人工裁决，D1/D24）。
- [ ] **Step 2 (验证):** `cd studio && npx tsc --noEmit`、`bash scripts/check-file-size.sh studio/src/bizpack`。
- [ ] **Step 3 (Commit):** 提交 `feat(studio): add BizPack v0.2 project home, scope tree, object workbench, importers, and dev assistant/conflict panes`。

---

## Task 4：底栏运营模拟、一键校验/打包/重扫发布流、Studio 入口集成与全链路测试（Steps 5–7）

**Files:**
- Create: `studio/src/bizpack/components/OpsSimulatorDrawer.tsx`
- Create: `studio/src/bizpack/components/PublishAndRescanModal.tsx`
- Create: `studio/src/bizpack/BizPackWorkbenchPage.tsx`
- Create: `studio/src/bizpack/bizPackWorkbench.css`
- Modify: `studio/src/App.tsx`（最小增量：支持打开 BizPack v0.2 工作台）
- Modify: `studio/src/components/shell/TopEntryShell.tsx`（最小增量：顶栏新增 `BizPack v0.2 研发台` 入口按钮，保持全部旧测试通过）
- Create: `studio/src/__tests__/BizPackWorkbench.test.tsx`

- [ ] **Step 1 (Red — 测试 S1–S7):** 编写 `BizPackWorkbench.test.tsx`：
  - S1 极简建项（仅名称 + 源码目录）与项目首页迁移覆盖率/待决冲突/失效项展示；
  - S2 本地测试环境覆盖弹窗（填 `baseUrl` + `token` 保存后仅显示已加密存入钥匙串，零明文回显）；
  - S3 无 AI 流程：导入前端路由菜单树、切换 `out_of_scope` 替代声明、通过 OpenAPI/curl 导入并手动编辑操作；
  - S4/S5 冲突未清零时发布按钮被阻断并提示清单 -> 在右栏 `[证据与冲突]` 逐条裁决 -> 触发重扫并展示受影响项 -> 校验/实测/OAuth 6 项自检全绿 -> 生成版本 Diff 并签名打包 `.fdepack` 上传 Hub；
  - S6 右栏 `[开发助手]` `@` 引用资料、逐条接受/驳回 diff 提案；
  - S7 底栏 `[运营模拟]` 展开，跑通场景 1（分步等级价）与场景 2（一步商品+等级价合表）、校验差异确认卡与引擎每步执行轨迹（权限裁剪 → 草稿合并 → CEL 求值 → 确认 → HTTP → 回读）。
- [ ] **Step 2 (Green — 实现底栏模拟器、发布重扫弹窗、`BizPackWorkbenchPage` 及 `App.tsx` 入口集成):**
  - 静态资源全部用 `${import.meta.env.BASE_URL}`；全部文件 ≤ 300 行、单函数/组件 ≤ 80 行。
- [ ] **Step 3 (验证):**
  - `cd studio && npm test`
  - `cd studio && npm run build`（`tsc --noEmit && vite build`，零 TS 错误）
  - `bash scripts/check-file-size.sh studio/src/bizpack studio/src/App.tsx studio/src/components/shell/TopEntryShell.tsx`
- [ ] **Step 4 (Commit):** 提交 `feat(studio): add OpsSimulatorDrawer, PublishAndRescanModal, BizPackWorkbenchPage, and full S1-S7 tests`。

---

## Final Gate & Verification Checklist

1. **Go 内置 Studio 引擎服务与全仓 Hub 测试**：
   - `cd hub && go test -race -count=1 ./pkg/studioserver/... -v`
   - `cd hub && go test ./...`
   - `cd hub && go vet ./pkg/studioserver/...`
2. **Rust Tauri 原生引擎全量测试**：
   - `cd studio/src-tauri && PATH="$HOME/.cargo/bin:/opt/cargo/bin:$PATH" cargo test`
3. **Studio 前端全量单测与构建**：
   - `cd studio && npm test && npm run build`（零 TS 错误）
4. **多语言模块化行数与函数上限门禁**：
   - `bash scripts/check-file-size.sh hub/pkg/studioserver studio/src-tauri/src/bizpack_studio studio/src/bizpack studio/src/App.tsx studio/src/components/shell/TopEntryShell.tsx`
5. **安全与设计红线复核**：
   - 零独立 CLI；
   - 本地测试 token 仅进安全密钥库，绝不写入 `.fde-local.json` 或包目录；
   - HAR/curl 导入自动剥离 `Authorization`/`Cookie`/`x-c3-token`；
   - 冲突未清零严禁打包发布；运营模拟写操作仍强制真人确认。
