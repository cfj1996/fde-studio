# Implementation Plan: Studio 冷底账索引、只读沙箱接入 Agent 与 Git SSOT 双轨工作台

**Branch**: `008-studio-agent-module-enrollment` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

围绕 M1（Cold Catalog + 只读沙箱 Enrollment Agent + Git SSOT）、M2 Studio 侧（API 合并与数据映射综合/校验 + 4 条自动升格规则）、M3 Studio 侧（Fail-Closed `UNKNOWN` 方法 + 人工确认 `POST` 只读守卫）以及 M4（真实商品模块 `D:\User\kp_admin\src\pages\goods` + 全量 OpenAPI 端到端验证）构建完整 Studio 生产闭环：
1. **Cold Catalog（Rust SQLite + FTS5 trigram）**：新增 `map_db/cold_catalog.rs` 与白盒多客户端/URL 字典解析器 `ingestion/js_client_extractor.rs`，严禁向 2D 画布平铺 500+ 原始节点；同步强制 `UNKNOWN` HTTP 方法 Fail-Closed 与 `POST` 人工只读确认守卫。
2. **只读沙箱 Enrollment Agent（Rust）**：新增 `llm/enrollment_agent/` 子目录，实现 6 个严格只读且 `≤ 2KB`/次的有界工具、PII 脱敏 + 随机 128-bit Nonce `<UNTRUSTED_EVIDENCE_{nonce}>` 围栏、两阶段流式 RFC 6902 JSON Patch（`Draft v1 → v2 → v3`）、`🔒 locked_fields` 冲突拦截以及只输出草稿、严禁直写 SSOT YAML 的安全约束。
3. **Git SSOT 团队协作持久化（Rust）**：扩展 `map_db/ssot_git.rs` 与 `workspace_store/local_config.rs`，将 `modules/<id>.yaml`、`objects/*.yaml`、`capabilities/*.yaml`、`connectors/*.yaml`、`receipts.lock.json` 与 `.fde-local.json`（`.gitignore`d）物理隔离，支持无本地源码仓评审发包。
4. **双轨工作台 UX（React + TypeScript）**：构建轨道一（冷底账 FTS5 检索 + 模块接入流式草稿审阅 + 🔒 锁定/冲突对比 + 升格标记）与轨道二（单能力三层工作台 + Git SSOT 原子落盘），全部前端新文件严格 `≤ 300/400` 行。
5. **M4 真实靶场 E2E 验证**：针对 `D:\User\kp_admin\src\pages\goods`（`api/goodsManage.js`、`server.js`、`saveGoodsInfo`、`saveGoodsGroup`、`getSjGoodsById`+`getGoodsLevelConf`+`getRetailLevelList`、`uploadExcel`）+ 完整 OpenAPI 构建可重复执行的端到端测试套件。

## Technical Context

**Language/Version**: Rust 1.80+ (`studio/src-tauri`) · TypeScript 5.x / React 19 (`studio/src`)  
**Primary Dependencies**: `rusqlite` (compiled with FTS5 trigram), `serde_yaml`, `serde_json`, `json-patch` (RFC 6902), `regex`, `sha2`, `rand` (Rust); `react`, `vitest`, `@testing-library/react`, `lucide-react` (Frontend)  
**Storage**: 本地可重建 `.fde/index.sqlite`（FTS5 冷底账，`.gitignore`d）+ 本地 `.fde-local.json`（`.gitignore`d）+ Git SSOT YAML & `receipts.lock.json`  
**Testing**: `cargo test`（Rust 单元与 M4 E2E 集成测试）、`npm test`（Vitest + RTL）、`npm run build`（零 TS 错误）、`bash scripts/check-file-size.sh --changed`  
**Target Platform**: 跨平台桌面应用（Tauri 2，Windows/macOS/Linux）  
**Project Type**: Local-first desktop compiler & AI enrollment workbench  
**Performance Goals**: 500–10,000 条冷底账 FTS5 trigram + 多面查询 `< 100ms`；Agent 单工具返回硬帽 `<= 2048 bytes`；流式 JSON Patch 首包渲染 `< 1.5s`  
**Constraints**: 严禁向 2D 画布倾倒海量冷底账节点；Agent 零直写 SSOT YAML；零本机路径泄漏进 Git；文件行数红线（Rust ≤ 500，`mod.rs` ≤ 150，TS/TSX ≤ 400，React 组件 ≤ 300，单函数 ≤ 80）  
**Scale/Scope**: 单项目支持 500–10,000 原始接口底账、50+ 业务模块与多人无源码协同评审

## Constitution Check

*GATE: Evaluated against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) v1.2.0.*

| 宪法原则 | 状态 | 核验说明 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | 严格限定在 `studio/`，不越界修改 `hub/` 或 `platform-ops/`；按 `map_db`（存储与 SSOT）→ `ingestion`（发现）→ `llm/enrollment_agent`（只读综合）→ `commands`（薄 IPC 适配）分层。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | 冷底账持久化于真实 SQLite FTS5，模块与能力持久化于真实 Git SSOT YAML 与 `receipts.lock.json`。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 先行完成 `spec.md` BDD 场景，全部任务遵循 Red → Green → Refactor（`cargo test` + `vitest`）。 |
| **IV. 安全红线** | ✅ PASS | 6 工具严格只读 `<= 2KB`、PII 脱敏 + 随机 Nonce `<UNTRUSTED_EVIDENCE_{nonce}>` 防注入、`UNKNOWN` 方法 Fail-Closed、`POST` 人工只读确认守卫、本机路径与密钥严格留存 `.fde-local.json` / Keychain 零入仓。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | Studio 静态资源使用 `import.meta.env.BASE_URL`，不破坏 `/studio/` 与 Tauri `/` 前缀。 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | 所有新增 Rust 文件拆分为独立子模块（`≤ 450` 行、`mod.rs ≤ 150` 行、单测独立 `tests.rs`）；所有新增 React 组件拆分目录且 `≤ 300` 行，纯逻辑下沉至 TS 工具。 |
| **VII. 高级架构师批判性评审与协作纪律** | ✅ PASS | 完整承接 2 轮 4 人架构评审定案（M1–M4），并与 Spec 007 保持 IR 契约 100% 对齐。 |

## Project Structure

### Documentation (this feature)

```text
specs/008-studio-agent-module-enrollment/
├── spec.md                       # 需求规格与 BDD 验收场景（US1–US4）
├── plan.md                       # 本文件（技术架构、模块划分与 M4 验真蓝图）
├── tasks.md                      # TDD 红绿重构可执行任务清单
└── checklists/
    └── requirements.md           # 规格质量门禁清单
```

### Source Code (repository root)

```text
studio/src-tauri/src/
├── map_db/
│   ├── schema.rs                 # [MOD] code_files 主键升级为 (source_id, file_path)，search_fts 升级 FTS5 trigram 事务批更新
│   ├── cold_catalog.rs           # [NEW] 冷底账表(cold_catalog_units/cold_catalog_ops/cold_operation_provenances/operation_schemas/enrollment_proposals_cache)与多面检索（≤380行）
│   ├── cold_catalog_tests.rs     # [NEW] 500+ 条目中文 trigram 检索、多面过滤与性能单测
│   ├── ssot_git.rs               # [NEW] Git SSOT 持久化(modules/objects/capabilities/connectors/receipts.lock.json) + hydrate_hot_index_from_git_ssot（≤380行）
│   └── ssot_git_tests.rs         # [NEW] 原子落盘、无源码离线 hydration 与本机路径泄露拦截测试
├── workspace_store/
│   ├── local_config.rs           # [NEW] .fde-local.json 读写(源码挂载 + StagingAuthProfile)与 .gitignore 自动保障（≤220行）
│   └── local_config_tests.rs     # [NEW] 本机路径隔离单测
├── ingestion/
│   ├── js_client_extractor.rs    # [NEW] URL 常量字典(goodsManage.js) + 双客户端(microServer.goodsAPI/mallServer) + 动态调用点保留 + 混合 query+body/uri_component/multipart 提取（≤420行）
│   ├── openapi_catalog.rs        # [NEW] 全量 OpenAPI 3.x/Swagger 脱敏(scrub example/examples/default)并投影至 Cold Catalog + OperationIR（≤320行）
│   ├── method_guard.rs           # [NEW] Fail-Closed UNKNOWN HTTP 方法 + 三态 side_effect_class 与人工确认 POST 只读守卫（≤200行）
│   └── extractor_tests.rs        # [NEW] URL 字典、双客户端、UNKNOWN/POST 守卫单测
├── enrollment/                   # [NEW] 只读沙箱接入代理子模块
│   ├── mod.rs                    # 导出门面（≤100行）
│   ├── tools.rs                  # 6 个只读有界工具(list_module_files/resolve_constant_bindings/trace_http_client/search_catalog_ops/get_operation_schema/read_source_slice，≤2KB/call)（≤420行）
│   ├── sandbox.rs                # 随机 128-bit Nonce `<UNTRUSTED_EVIDENCE_{nonce}>` 围栏与 PII 脱敏构造（≤200行）
│   ├── draft_patch.rs            # 两阶段流式 RFC 6902 JSON Patch (v1→v2→v3 + undo)、模块拆分建议、三态归属、4 条升格规则与 🔒 locked_fields 冲突拦截（≤380行）
│   ├── runner.rs                 # 非阻塞可取消(JobControl)编排与提案暂存(.fde/proposals/，严禁直写 SSOT YAML)（≤300行）
│   ├── commands.rs               # 薄 Tauri IPC 适配(catalog_search_units/enrollment_start_proposal/enrollment_patch_proposal/enrollment_cancel_job/enrollment_accept_proposal/enrollment_list_modules/staging_auth_*)（≤250行）
│   └── tests.rs                  # 沙箱 2KB 截断、PII+Nonce 防注入、v1→v2→v3 Patch、🔒 锁冲突与零直写 SSOT 测试
├── live_verify/
│   └── runner.rs                 # [MOD] 注入本地测站鉴权、PathEscape、GET query、POST 只读确认探针、Raw→Mapped 预览与作用域签名回执
├── diff_engine/
│   └── invalidation.rs           # [MOD] 修复模板字符串注释 bug、Windows 路径规范化、3+1 漂移态(stale/endpoint_removed/endpoint_added/mapping_broken)与字段级 dep_hypergraph 边
├── subset_packager/
│   └── gates_evidence.rs         # [MOD] 校验 receipts.lock.json、evidence_anchor 必填、.fde-local.json/本机路径零泄漏与 4 条升格硬规则
└── tests/
    └── goods_e2e_test.rs         # [NEW] M4 真实 goods 模块(D:\User\kp_admin\src\pages\goods 或脱敏夹具) + 全量 OpenAPI 端到端集成测试

studio/src/
├── types/workbench/
│   └── enrollment.ts             # [NEW] ColdCatalogUnitView、EnrollmentProposalEnvelope、3-State Ownership、LockedFields、StagingAuthProfile 类型定义（≤260行）
├── ipc/bridge/
│   └── irClient.ts               # [MOD] 对接 11 组 Spec 008 Tauri IPC 命令与 camelCase DTO
└── components/
    ├── enrollment/               # [NEW] 双轨 AI Agent 接入抽屉（每组件 ≤300行）
    │   ├── EnrollmentDrawer.tsx        # 新模块接入 + 增量补录到已有模块双模式入口
    │   ├── ColdCatalogFacetNav.tsx     # 多面分面导航(菜单/目录/OpenAPI Tag/流量前缀) + 未归属/失败文件抽屉
    │   ├── PipelineStrip.tsx           # 线性多 API 合并链路(并行/串行、参数连线、权限并集徽章)
    │   ├── SemanticMappingTable.tsx    # 零 JSONPath 语义映射表(入参路由、输出裁剪、双向 enum/unit 锚点、🔒 锁定、写阻断提示)
    │   └── AgentCopilotRail.tsx        # 透明工具轨迹时间线(可取消) + 增量 Patch Diff 卡(严禁覆写 🔒 锁)
    └── workbench/
        ├── StagingAuthCapsule.tsx      # [NEW] 顶部测试站鉴权胶囊(仅存本机不入 Git)
        ├── EnrolledRelationsView.tsx   # [NEW] 仅渲染已收编模块/对象(5-50节点)关系图
        ├── StudioIrWorkbenchPane.tsx   # [MOD] 移除嵌套双侧栏与常驻原始底账，重构 3 区主工作台 + SSOT YAML 读写同步
        └── __tests__/
            └── EnrollmentWorkbench.test.tsx # [NEW] Vitest + RTL 全流程交互与契约单测
```

**Structure Decision**: 新增能力全部采用按领域拆分的独立目录（`llm/enrollment_agent/`、`components/workbench/enrollment/`）与独立测试文件，确保单文件严守 Constitution VI 行数红线且零侵蚀历史大文件。

## Complexity Tracking

> 无宪法违例。所有新增与修改模块均控制在语言行数红线以内，且 2D 画布保持按需加载的高维投影定位。
