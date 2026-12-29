# Implementation Plan: Hub 零信任安全加固、多租户隔离与声明式 API 合并管道

**Branch**: `007-hub-security-multitenant-pipeline` | **Date**: 2026-12-29 | **Spec**: [spec.md](./spec.md)

## Summary

针对 FDE Hub 实施 M3 安全与多租户硬化以及 M2 声明式 API 合并与数据映射运行时引擎：
1. **零信任 CAP v1 接线**：删除 `cap_v1_runtime.go` 无认证 `X-FDE-*` 回退与 `prepare` 返回 `approval_token`；`RejectApproveScopeOnMCP` 与 `CAPv1HTTPHandler` 改为验签 JWT Claims；替换 `no-op` 执行器、内存存储与假熔断，强制校核 `InvokeReadback` 错误与返回值。
2. **多租户存储与运行时隔离**：幂等升级 `postgres_schema.sql` 中 4 张核心表复合主键（`system_connectors`、`user_mappings`、`installed_packs`、`widget_bundles`），补齐 `AcquireScopedObjectLock` 缺失的 5 个 `NOT NULL` 列；`downstream.go` 与 `mcp_proxy.go` 全面升级为 `(tenant_id, env, connector_id)` 隔离键与 AAD。
3. **DNS-Pinned SSRF 与权限并集**：抽离统一 `security/ssrf_transport.go` 提供拨号级 DNS-Pinned IP 校验与禁用重定向 `CheckRedirect`；实现跨连接器权限并集自动聚合（`Match=ALL` Fail-Closed）。
4. **声明式 API 合并与纯 `cel-go` 四步映射**：扩展 `pack` IR 与静态校验（强制 `query_pipeline` 只读、4 条自动升格 `managed_mcp` 硬规则、`evidence_anchor` 必填），在独立拆分的新管道模块中实现 `path_params`（`PathEscape`）、`query_params`（`uri_component` + 混合 query+body）、`encoding`、`success_expr`/`error_catalog`、`op: transform` 及 4 步输出映射（`unwrap -> output_pick -> rename -> bidirectional enum/unit map`），全程运行在 `celengine` 零 IO 沙箱（`cost <= 100000`）。

## Technical Context

**Language/Version**: Go 1.24 (`hub/`)  
**Primary Dependencies**: `google/cel-go`, `jackc/pgx/v5`, `redis/go-redis/v9`, `golang-jwt/jwt/v5`, `golang.org/x/sync/errgroup`, `gopkg.in/yaml.v3`  
**Storage**: PostgreSQL 16 (`127.0.0.1:5433`, `hub/internal/storage/postgres_schema.sql`) + Redis (`fde:{tenant_id}:{env}:*`)；严禁生产静默降级内存实现  
**Testing**: `go test ./...`（覆盖 401/403/404 IDOR、重放/过期、SSRF/302、PG 集成与并发隔离）、Docker PG 幂等迁移验证、`bash scripts/check-file-size.sh --changed`  
**Target Platform**: Linux / Windows Go 单二进制服务端  
**Project Type**: Multi-tenant Go runtime governance & execution hub  
**Performance Goals**: 单次四步 CEL 映射 `< 10ms`；`celengine` 评估成本硬上限 `<= 100000`；`for_each <= 50`、`max_concurrency <= 5`  
**Constraints**: 零自定义 IO 函数进入 CEL；所有新增与修改 Go 源码文件严格 `≤ 500` 行，单函数 `≤ 80` 行（童子军原则：不往历史超长 `executor.go` / `types.go` 继续堆砌）  
**Scale/Scope**: 支持 100+ 租户 × 3 环境 × 50 异构系统的隔离运行

## Constitution Check

*GATE: Evaluated against [.specify/memory/constitution.md](../../.specify/memory/constitution.md) v1.2.0.*

| 宪法原则 | 状态 | 核验说明 |
| :--- | :--- | :--- |
| **I. 物理隔离与 DDD 领域边界** | ✅ PASS | 严格限定在 `hub/`；按 `pack`（model）→ `storage`（repository）→ `security`/`auth`/`pipeline`/`approval`（service）→ `cmd/hub` & `approval/cap_v1_http.go`（handler）四层分离。 |
| **II. 禁止静默降级到内存实现** | ✅ PASS | 移除 `cap_v1_runtime.go` 硬编码内存存储回退，生产模式必须连接真实 PG/Redis，缺失配置立即 Fail-Fast。 |
| **III. BDD 契约先行与 TDD 红绿重构** | ✅ PASS | 先完成 `spec.md` BDD 场景，每个任务阶段先写失败 `*_test.go`，再实现最小通过代码与重构。 |
| **IV. 安全红线** | ✅ PASS | 删除裸头回退、消除 AI 自审批、验签 JWT Claims、DNS-Pinned SSRF、禁 302、`(tenant_id, env, connector_id)` AAD 与全覆盖 401/403/404/重放单测。 |
| **V. 管理端 UI 与子路径资源规范** | ✅ PASS | 仅涉及 Hub 后端 API，保持 `/hub/api/v1/` 前缀一致。 |
| **VI. 代码模块内聚与文件行数红线** | ✅ PASS | `executor.go`（1307 行）与 `types.go`（555 行）已为历史大文件，所有新特性严格抽离为独立新文件（`pipeline/mapping_input.go`、`pipeline/mapping_output.go`、`pipeline/transform_step.go`、`pipeline/permission_union.go`、`pack/types_mapping.go`、`pack/validate_escalation.go`、`security/ssrf_transport.go`），确保全部新增文件 `≤ 450` 行。 |
| **VII. 高级架构师批判性评审与协作纪律** | ✅ PASS | 已完成 2 轮 4 人架构评审收敛，全部 P0 缺陷均纳入本计划直接根治。 |

## Project Structure

### Documentation (this feature)

```text
specs/007-hub-security-multitenant-pipeline/
├── spec.md                       # 需求规格与 BDD 验收场景（US1–US4）
├── plan.md                       # 本文件（技术架构、模块拆分与数据库迁移计划）
├── tasks.md                      # TDD 红绿重构可执行任务清单
└── checklists/
    └── requirements.md           # 规格质量门禁清单
```

### Source Code (repository root)

```text
hub/
├── cmd/hub/
│   ├── cap_v1_runtime.go         # [MOD] 删除 X-FDE-* 回退与 prepare.approval_token；接入真实 invoker/store/kill-switch（≤450行）
│   ├── cap_v1_invoker.go         # [NEW] 真实声明式执行 + 权威回读桥接器（替代 runtimeDeclarativeInvoker 空壳）
│   └── cap_v1_runtime_test.go    # [NEW/MOD] 401/403/防自审批/真回读集成单测
└── internal/
    ├── security/
    │   ├── ssrf_transport.go     # [NEW] DNS-Pinned DialContext + 禁止自动重定向 HTTP Transport（≤280行）
    │   └── ssrf_transport_test.go# [NEW] 环回/RFC1918/IMDS/IPv6/302 重定向阻断单测
    ├── storage/
    │   ├── postgres_schema.sql   # [MOD] 4 表复合主键幂等迁移（system_connectors/user_mappings/installed_packs/widget_bundles）
    │   ├── postgres_tenant_queries.go      # [MOD] 修复 AcquireScopedObjectLock 补齐 5 NOT NULL 列 + 复合主键查询
    │   └── postgres_tenant_queries_test.go # [NEW] 对象锁完整写入、复合主键冲突隔离与 PG 集成测试
    ├── auth/
    │   ├── downstream.go         # [MOD] SecretResolver 与 EncryptedSecretResolver AAD 升级为 (tenant_id, env, connector_id)
    │   └── downstream_tenant_test.go # [NEW] 跨租户密钥信封隔离与 AAD 防跨租户解密测试
    ├── approval/
    │   ├── cap_v1_http.go        # [MOD] RejectApproveScopeOnMCP 改为验签 JWT Claims（不再读裸头）
    │   ├── cap_v1_digest.go      # [MOD] InvokeReadback 严格检查 error 与 match 结果，禁止丢弃
    │   └── cap_v1_security_test.go # [NEW] 伪造头拦截、JWT 验签、回读失败转 manual_review/failed 测试
    ├── pack/
    │   ├── connector_binding.go  # [MOD] 强制 query_pipeline 传入 requireQuery=true，支持 read_only_confirmed 端点
    │   ├── types_mapping.go      # [NEW] WriteCallSpec、QueryParamSpec(uri_component)、EncodingType、biz_code_expr/biz_msg_expr/ErrorCatalog、EvidenceAnchor、OutputMappingSpec、OpTransform 定义
    │   ├── validate_escalation.go# [NEW] 4 条 managed_mcp 硬升格校验 + query_pipeline 只读强制 + evidence_anchor 校验 + 权限并集计算
    │   └── validate_escalation_test.go # [NEW] 4 条升格规则与校验单测
    └── pipeline/
        ├── mcp_proxy.go          # [MOD] Endpoints/circuit breaker/bulkhead 升级为 (tenant_id, env, connector_id) + 挂载 SSRF Transport
        ├── mcp_proxy_tenant_test.go # [NEW] 跨租户熔断/舱壁隔离与 SSRF 测试
        ├── mapping_input.go      # [NEW] path_params PathEscape、query_params(uri_component + 混合 body)、encoding(json|form|multipart|query)
        ├── mapping_output.go     # [NEW] success_expr + error_catalog + 4 步纯 CEL 映射(unwrap->output_pick->rename->enum/unit)
        ├── transform_step.go     # [NEW] op: transform 纯 CEL 零 IO 聚合执行（cost<=100000）
        ├── permission_union.go   # [NEW] 跨连接器权限并集自动汇总与 Match=ALL Fail-Closed 校验
        ├── executor.go           # [MOD] 最小委托：挂载 SSRF Transport、requireQuery/readOnly 强校验、委托 mapping_* 与 transform_step
        └── merge_mapping_test.go # [NEW] Fan-out Join / Batch-first+for_each<=50 / Gate->Save->Readback / goods 典型场景单测
```

**Structure Decision**: 严格延续 `hub/internal/` 的 DDD 分层结构，并将所有新增能力以独立、高内聚的小文件形式落地（每文件目标 `150–350` 行），避免向既有大文件（`executor.go`、`types.go`）继续叠加代码。

## Database Migration Strategy (Idempotent)

在 `hub/internal/storage/postgres_schema.sql` 末尾追加幂等 `DO $$ ... $$` 迁移块：
1. 为 `system_connectors`、`user_mappings`、`installed_packs`、`widget_bundles` 补齐 `tenant_id TEXT NOT NULL DEFAULT 'default'` 与 `env TEXT NOT NULL DEFAULT 'dev' CHECK (env IN ('dev','staging','prod'))`（已有列自动跳过）。
2. 检查各表当前主键列清单，若与目标复合主键不一致，则安全处理依赖外键（特别是 `user_mappings -> system_connectors` 复合外键）后重建主键：
   - `system_connectors`: `PRIMARY KEY (tenant_id, env, connector_id)`
   - `user_mappings`: `PRIMARY KEY (tenant_id, env, user_id, connector_id)` + `FOREIGN KEY (tenant_id, env, connector_id) REFERENCES system_connectors(tenant_id, env, connector_id) ON DELETE CASCADE`
   - `installed_packs`: `PRIMARY KEY (tenant_id, env, pack_id, version)`
   - `widget_bundles`: `PRIMARY KEY (tenant_id, env, pack_id, version, slot_id)`
3. 验证方式：在 Docker PostgreSQL（`127.0.0.1:5433`）连续执行两次 `postgres_schema.sql`，均须 0 报错且约束清单精确匹配。

## Complexity Tracking

> 无宪法违例。所有历史大文件均通过“薄委托 + 新子模块抽离”保持零新增行数膨胀。
