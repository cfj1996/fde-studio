# Implementation Plan: 证据驱动的企业 Agent 能力编译、真机验真与混合治理体系

**Branch**: `006-evidence-driven-ir-compiler` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

重构 FDE Studio 与 Enterprise Hub 的核心生产链与运行治理体系：彻底废除“静态扫描源码自动铺满全屏空壳地图”及无证据纸面点亮，落地 **Object-Centric 三层同构模型**（`objects/*.yaml` 对象本体为主轴 SSOT ← `operations` 原子底账 → `capabilities/*.yaml` 实心能力）、**四层证据驱动编译引擎**（白名单 HAR/cURL 发现 + `CodeEvidenceProvider` + `O(1)` 单能力 Tool-Use 综合器 + `Salsa` 式内容寻址 Early Cutoff 增量失效）、**白名单测站真机验真与 7 道发布门禁**（Gate 6 `runtime_validated` + Gate 7 消费者纯净度），并在 Go Hub 中补齐全栈 `(tenant_id, env)` 硬隔离、**正交治理拦截面 + 双引擎 `CapabilityInvoker`**（声明式 DAG/CEL + `MCPProxyExecutor` 代码逃生舱）与宿主无关的开放审批协议 **CAP v1 (`fde.cap.v1`)**。

## Technical Context

**Language/Version**: Rust 1.80+ (Tauri 2 `studio/src-tauri`) · TypeScript 5.x / React 19 (`studio/src`) · Go 1.24 (`hub/`)  
**Primary Dependencies**: `rusqlite`, `tree-sitter`, `serde_yaml`, `reqwest`, `sha2` (Rust); `react`, `vitest`, `@testing-library/react`, `pixi.js` (Frontend); `google/cel-go`, `jackc/pgx/v5`, `redis/go-redis/v9`, `golang-jwt/jwt/v5` (Go)  
**Storage**: 本地 `.fde/index.sqlite` + Git YAML SSOT（Studio）；PostgreSQL 16 (`127.0.0.1:5433`) + Redis（Hub，生产严禁静默降级内存实现）  
**Testing**: `cargo test`（Rust）、`go test ./...`（Go）、`vitest` + `@testing-library/react`（Frontend）、`bash scripts/check-file-size.sh --changed`  
**Target Platform**: 跨平台桌面应用（Tauri 2）+ Linux 服务端（Go 单二进制）  
**Project Type**: Multi-subsystem desktop compiler workbench + multi-tenant Go runtime hub  
**Performance Goals**: 单能力 AI 综合固定 `O(1)` 预算（≤ 8 轮 / 16k tokens）；增量失效反查 < 15ms（10k ops）；1,000 能力子集打包 + 7 门禁 < 1.5s；Hub 会话上下文 `O(1)` 与总能力数解耦  
**Constraints**: HAR 零真实标量值入库/入模；真机验真强白名单且零生产写穿透；文件行数硬上限（TS/TSX ≤ 400、Rust ≤ 500、Go ≤ 500）  
**Scale/Scope**: 目标架构支撑 `100 租户 × 50 异构系统 × 100,000 操作` 演进

## Constitution Check

*GATE: Evaluated against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) v1.2.0 — Pre-Research & Post-Design.*

| 宪法原则 | 状态 | 核验说明 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | `studio/`（研发编译）与 `hub/`（运行治理）严格分离；Go 侧严格按 `pack`（model）→ `storage`（repository）→ `pipeline/approval`（service）→ `mcp/control`（handler）分层。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | Hub 扩展均落盘 `postgres_schema.sql` 幂等迁移与 Redis 命名空间键，`InMemory*Store` 仅保留给单测。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 先行完成 `spec.md`（US1–US5 BDD 场景）、`data-model.md`、`contracts/`，后续通过 `/speckit-tasks` 拆解严格 Red→Green→Refactor 实施。 |
| **IV. 安全红线** | ✅ PASS | HAR 白名单剥离零真实敏感值；`guard.rs` 强白名单 + 禁 302 跨域写 + 真 HTTP Method 拦截；Hub 全栈 `(tenant_id, env)` 硬隔离 + `:approve` 禁打 `/mcp` + `pe` 撤权 + 写前穿透缓存回源。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | 复用既有 `BASE_URL` 资源规则与 `antd` 规范，不破坏 `/ops/`、`/hub/`、`/studio/` 前缀约定。 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | 严守童子军原则：绝不向历史超大文件（`app.go`、`control/api.go`、`mcp/server.go`、`MultiTierSimulator.tsx`）继续堆砌逻辑，全部拆分为 ≤ 400/500 行独立子模块。 |
| **VII. 高级架构师批判性评审与协作纪律** | ✅ PASS | 经 4 位架构师第一性原理独立评审收敛，实施阶段采用单 Agent 按任务稳步推进。 |

## Project Structure

### Documentation (this feature)

```text
specs/006-evidence-driven-ir-compiler/
├── spec.md                       # 需求规格与 BDD 验收场景（US1–US5）
├── checklists/
│   └── requirements.md           # 规格质量门禁清单
├── plan.md                       # 本文件（技术架构与模块落点总览）
├── research.md                   # Phase 0 架构决策与替代方案论证（R1–R7）
├── data-model.md                 # Phase 1 四层 IR 实体、SQLite & PG 迁移模型
├── quickstart.md                 # 端到端验证命令与通过标准
├── contracts/
│   ├── tauri-ipc.md              # Studio Rust ↔ Frontend IPC 契约
│   └── cap-v1-protocol.md        # Hub CAP v1 开放审批与双引擎协议契约
└── tasks.md                      # 下一阶段由 /speckit-tasks 生成的可执行任务清单
```

### Source Code (repository root)

```text
studio/src-tauri/src/
├── map_db/
│   ├── schema.rs                 # 挂载调用 schema_ir::init_ir_schema
│   ├── schema_ir.rs              # [NEW] 5 张核心 IR/回执/依赖超图表（≤250行）
│   ├── ir_store.rs               # [NEW] BusinessObject / OperationIR / RuntimeEvidence CRUD（≤350行）
│   ├── ir_yaml.rs                # [NEW] SSOT YAML 序列化/加载器（objects/connectors/capabilities）
│   └── lighting.rs               # [MOD] 升级证据分级判定（CODE_RUNTIME_UNVALIDATED / CODE_UPSTREAM_STALE）
├── ingestion/
│   ├── har_curl.rs               # [NEW] HAR 1.2 / cURL 白名单结构抽离导入器（≤350行）
│   └── ir_commands.rs            # [NEW] 暴露 ir_import_traffic / ir_list_operations / ir_upsert_object / ir_assemble_capability
├── code_graph/
│   └── evidence_provider.rs      # [NEW] CodeEvidenceProvider trait（外部图谱 MCP + 本地 AST/rg 双实现）
├── llm/
│   ├── client.rs                 # [MOD] 扩展 OpenAI-compatible tools 多轮调用支持
│   ├── capability_assembler.rs   # [NEW] 单能力 Tool-Use 综合器（8 轮 / 16k tokens O(1)）
│   └── (下线 map_planner.rs / deterministic_plan.rs / apply_plan.rs 入口)
├── diff_engine/
│   ├── invalidation.rs           # [NEW] Salsa 内容寻址 Early Cutoff 与精准 stale 失效传播
│   └── commands.rs               # [NEW] 暴露 ir_run_incremental_invalidation Tauri IPC
├── guard.rs                      # [MOD] 委托 guard_allowlist.rs（保持 ≤500行）
├── guard_allowlist.rs            # [NEW] allowed_test_hosts 强白名单 + 拒裸 IP/元数据段 + 真 Method 拦截
├── live_verify/                  # [NEW] 白名单测站实跑（禁跨域 302）与写回读全键匹配签发回执
│   ├── mod.rs
│   ├── runner.rs
│   ├── commands.rs
│   └── tests.rs
├── subset_packager/
│   ├── closure.rs                # [MOD] 修复 {cid}.{op} 断层，改为惰性加载 SSOT YAML
│   ├── gates_evidence.rs         # [NEW] Gate 6（真机回执与零漂移）& Gate 7（消费者纯净度）
│   └── gates.rs                  # [MOD] 挂载调用 gates_evidence.rs
└── recognition/
    └── (下线 ai_patch.rs / projection.rs / operation_set_light 注册，保留只读发现器)

studio/src/
├── components/
│   ├── workbench/                # [NEW] 新版三层渐进工作台（每文件 ≤ 300 行）
│   │   ├── OntologyTree.tsx
│   │   ├── OperationCatalogPane.tsx
│   │   ├── CapabilityWorkbench.tsx
│   │   ├── StrategyTab.tsx
│   │   ├── ContractTab.tsx
│   │   ├── EscapeHatchTab.tsx
│   │   ├── AiAssembleModal.tsx
│   │   ├── LiveVerifyRunner.tsx
│   │   ├── EvidenceUpgradeCard.tsx
│   │   └── PreflightGatePanel.tsx
│   └── map/                      # [MOD] 清理旧 3 套建图面板与假点亮，PixiMapCanvas 通过 pixi/lineageHeatmap.ts 切为高维血缘/热力图
└── ipc/
    ├── bridge/irClient.ts        # [NEW] 对接 contracts/tauri-ipc.md 新命令
    └── studioEngineBridge.ts     # [MOD] 导出 irClient 新命令

hub/
├── cmd/fde-cli/
│   └── live_guard.go             # [NEW] 抽离 --allowed-test-hosts / 禁跨域 302 / 真实 Method 写门禁（不膨大 main.go）
└── internal/
    ├── auth/
    │   ├── oauth.go              # [MOD] Principal 补齐 TenantID / Env 强校验（抽离 jwks.go 后 ≤420行）
    │   ├── jwks.go               # [NEW] 抽离 JWKS KeyProvider 保持 oauth.go ≤500行
    │   └── tenant_claims.go      # [NEW] tid/env 合法性与强校验 helper
    ├── storage/
    │   ├── postgres_schema.sql   # [MOD] 全核心表幂等补齐 (tenant_id, env) CHECK 与 CAP v1 字段
    │   ├── tenant_scope.go       # [NEW] (tenant_id, env) 查询与 Redis Key 前缀统一封装
    │   └── postgres_tenant_queries.go # [NEW] (tenant_id, env) 隔离 SQL 方法抽离（不膨大 postgres_store.go）
    ├── pack/
    │   └── types_cap_v1.go       # [NEW] ConnectorKind / ExecutionMode / ObjectRef / ReadbackSpec / ApprovalReviewSpec（不膨大 types.go）
    ├── pipeline/
    │   ├── invoker.go            # [NEW] CapabilityInvoker 统一接口（含 wasm_extension 501 Fail-Fast）
    │   ├── governance_middleware.go # [NEW] 不可绕过的正交治理拦截面
    │   └── mcp_proxy.go          # [NEW] 强隔离托管代码型 MCP 执行器
    ├── approval/
    │   ├── store_tenant.go       # [NEW] (tenant_id, env) 审批单与对象锁查询抽离（不膨大 store.go）
    │   ├── cap_v1_digest.go      # [NEW] canonical reviewDigest / snapshot_hash / bound_pack_digest / 受控 revision / reconcile
    │   └── cap_v1_http.go        # [NEW] CAP v1 HTTP confirm/reconcile 薄路由适配器
    └── mcp/
        ├── registry_tenant.go    # [NEW] 按 (tenant_id, env) 隔离的注册表封装（不膨大 server.go）
        └── cap_v1.go             # [NEW] annotations["x-fde"] 懒发现与 hub.change.get 只读复核
```

**Structure Decision**: 采用多子系统并进但契约解耦的演进布局——所有新增逻辑严格拆入 ≤ 400/500 行独立新文件，分 4 个独立可测试的阶段（Phase A 数据模型与 L1/L2 编译引擎 → Phase B 真机铁闸与 7 道门禁 → Phase C Go Hub 多租户/双引擎/CAP v1 → Phase D Studio 分层工作台前端）通过 `/speckit-tasks` 拆片落地。

## Complexity Tracking

*无违反工程宪法的未决项。历史超大/临界文件全部严格按宪法 VI 童子军原则通过独立子模块抽离治理：*

| Existing Debt | Why Addressed via Extraction | Simpler Alternative Rejected Because |
| :--- | :--- | :--- |
| 历史超大 Go 文件：`hub/cmd/hub/app.go`(1490行)、`control/api.go`(1838行)、`mcp/server.go`(1744行)、`storage/postgres_store.go`(1222行)、`cmd/fde-cli/main.go`(900行)、`approval/store.go`(838行)、`pack/types.go`(555行) | 新类型、租户隔离查询、CAP v1 逻辑与真机铁闸全部落入独立新文件（`types_cap_v1.go`、`postgres_tenant_queries.go`、`store_tenant.go`、`live_guard.go`、`registry_tenant.go`、`cap_v1.go`、`cap_v1_digest.go`、`cap_v1_http.go`）；不得向超限旧文件堆代码 | 直接修改或追加至超 500 行文件会直接触犯宪法 VI 与 `check-file-size.sh --changed` 门禁 |
| 临界与超限前端/Rust 文件：`MultiTierSimulator.tsx`(1103行，直接删除)、`guard.rs`(468行)、`PixiMapCanvas.tsx`(396行) | `guard.rs` 白名单与 Method 守卫抽离至 `guard_allowlist.rs`；`PixiMapCanvas.tsx` 血缘/热力图绘制抽离至 `pixi/lineageHeatmap.ts`；`MultiTierSimulator.tsx` 下线替换为 ≤300 行 `LiveVerifyRunner.tsx` | 原地追加会立刻突破 Rust 500 行 / TSX 400 行红线 |
