# Phase 0 Research: 证据驱动的企业 Agent 能力编译、真机验真与混合治理体系

**Feature**: `006-evidence-driven-ir-compiler`  
**Date**: 2026-12-29  
**Spec**: [spec.md](./spec.md)

## R1. 能力组织第一主轴：Object-Centric（对象本体）vs Bottom-Up 源码树 vs Top-Down 场景树

- **Decision**: 采用 **Object-Centric 三层同构模型**——以 `BusinessObject`（Object + Link + Action）作为跨系统能力组织主轴 SSOT；底层 `OperationIR` 作为只读发现底账；顶层场景/工作流作为消费编排视图。
- **Rationale**:
  - 代码路由/MVC 结构受康威定律与技术重构影响剧烈，属于实现空间而非意图空间，与 Agent 能力呈 M:N 映射，无法作为稳定主轴。
  - 纯场景树高频易变，直接作主轴会导致同一实体的权限键、风控红线与回读锚点在多个场景间复制漂移。
  - 核心业务对象（如 `mall.order`、`wms.fulfillment`、`finance.settlement`）及其状态机跨多套老系统长期稳定，天然内聚对象级权限、两阶段审批前置条件与权威回读操作。
- **Alternatives considered**:
  - *继续强化前端路由 AST 扫描（005 路线）*：被拒。受 Rice 定理与动态路由/中间件/RBAC 菜单限制，召回率天然存在天花板，且页面粒度与 Agent Tool 粒度根本不匹配。
  - *纯扁平接口目录 + 场景标签*：被拒。缺乏对象级血缘与状态机锚点，跨系统影响分析与统一回读校验难以收敛。

## R2. 流量脱敏策略：白名单结构抽离 vs 正则黑名单清洗

- **Decision**: 在 `ingestion/har_curl.rs` 中实施**落盘与入模前白名单结构抽离**——Header 仅白名单保留 `Content-Type` 与 `Accept`；Query/Body/Response 递归剥离全部真实标量值，仅保留字段路径、JSON 类型骨架、数组形状与业务状态码。
- **Rationale**: 现有 `ingestion/scrub.rs` 仅含少量黑名单正则，天然漏掉私有认证头（如 `x-c3-token`）、Cookie、URL 签名及深层 PII（手机号/身份证/真实金额）。黑名单是一场永无止境的猫鼠游戏；白名单只抽类型骨架在结构上保证真实敏感值零落盘、零入模。
- **Alternatives considered**:
  - *扩充黑名单正则列表*：被拒。任何新业务自定义 Header 或非标准格式敏感字段都会直接穿透。

## R3. 代码取证与单能力综合：`O(1)` Tool-Use 代理 + `CodeEvidenceProvider` 抽象 vs 全量 Prompt 截断

- **Decision**: 废除 `llm/map_planner.rs`（`.take(120)` 全图盲规划）与 `recognition/ai_patch.rs`，新建单能力综合器 `llm/capability_assembler.rs`（硬上限 8 轮 / 16k tokens），并通过 `CodeEvidenceProvider` trait 统一封装 4 个只读工具（`search_symbols` / `get_call_chain` / `read_source_slice` / `lookup_operation_contract`），透明兼容外部代码图谱 MCP 与本地 `code_graph`/切片双实现。
- **Rationale**: 大型企业仓轻松突破数千文件、数万符号，全量塞入单次 Prompt 必然触发硬截断（丢失 85%+ 信息）。单能力按需 Tool-Use 将综合复杂度降为 `O(1)`，与总仓库规模彻底解耦，并可直接输出通过 `fde-cli validate` 的可执行 `capabilities/*.yaml`。
- **Alternatives considered**:
  - *按域分批调用 LLM 生成全图*：被拒。仍停留在“先画满屏空壳节点”的反模式，且跨模块调用链依然断层。

## R4. 增量变更追踪：`rustc/Salsa` 式内容寻址双向超图 + Early Cutoff vs 全量重扫/Watcher

- **Decision**: 构建 `CodeSymbol(ast_sig_hash)` → `OperationIR(contract_hash)` → `CapabilityIR(spec_hash)` ← `RuntimeEvidence(bound_contract_hash)` 内容寻址依赖超图，按拉取式触发增量核对；若规范化 AST 语义签名未变则触发 Early Cutoff 早停；若 `contract_hash` 变化则反向精准将对应 `RuntimeEvidence` 失效并将操作/能力标为 `stale`。
- **Rationale**: 避免后台常驻 watcher 的资源与锁竞争问题，彻底消除注释/格式修改引起的误报，且精确锁定受影响能力而不触碰无关已验真能力和人工锁定字段。
- **Alternatives considered**:
  - *文件级 SHA-256 变化即标黄*：被拒。改注释或内部日志即大面积误报，很快导致 FDE 忽略告警。

## R5. 本地真机验真铁闸：`allowed_test_hosts` 强白名单 + 真 HTTP Method 拦截 vs 环境名黑名单

- **Decision**: 升级 `guard.rs` 与 `fde-cli`，强制校验签名/配置声明的 `allowed_test_hosts` 强白名单（默认拒绝裸 IP 与内网元数据地址），HTTP 客户端禁止自动跟随跨域 302/307 写重定向，且按**真实 HTTP Method（非 `GET/HEAD/OPTIONS` 均判写）**拦截，不信任调用方传入的 `kind: query` 声明。
- **Rationale**: 现有 `guard.rs` 依赖本地可修改的 `connector_env` 与域名黑名单，IP 直连、重定向跳转或把 `POST` 标为 `query` 均可穿透命中生产系统。
- **Alternatives considered**:
  - *补充更多生产域名黑名单关键词*：被拒。无法防御未知生产域名、IP 直连与 302 跳转。

## R6. 运行时执行内核：正交治理拦截面 + 双引擎 `CapabilityInvoker` vs 纯受限声明式 DSL

- **Decision**: 在 `hub/internal/pipeline/` 引入统一 `CapabilityInvoker` 接口与不可绕过的 `governance_middleware`，并行挂载 **声明式引擎（`DeclarativeExecutor`：6 算子 DAG + CEL）** 与 **强隔离代码扩展器（`MCPProxyExecutor`：托管代码型 MCP / Sidecar，预留 WASM Component 实现）**。
- **Rationale**: 受限非图灵完备 DSL 的核心优势是编译期可验证性（终止性、有界并发、单写原子性），适合 ~80% 标准化 REST 能力；但面对非标二进制协议、媒体流桥接、复杂树结构差分等 ~20% 场景存在不可逾越的表达力天花板。双引擎正交共享同一治理面，既守住安全底线又避免“用 YAML 写图灵完备程序”。
- **Alternatives considered**:
  - *持续往 6 算子 DSL 添加循环/脚本/二进制算子*：被拒。会破坏非图灵完备性与静态可验证性，退化为难调试、难单测的畸形脚本语言。

## R7. 开放双边审批协议：CAP v1（`fde.cap.v1`）与全栈 `(tenant_id, env)` 硬隔离

- **Decision**:
  1. 在 `hub/internal/auth/oauth.go` 的 `Principal`、PostgreSQL 全核心表、内存注册表及 Redis Key 前缀全线补齐 `(tenant_id, env)` 双硬键隔离；
  2. 定义宿主无关开放协议 **CAP v1**：`annotations["x-fde"]` 元声明 + `Prepare` 统一返回 `review: {highlights[], editable_fields[], digest}`、`snapshot_hash` 与降级 `approval_url` + 只读 `hub.change.get` 双向摘要校验 + `POST /hub/api/v1/approvals/{change_id}/confirm` 支持受控 `revision` 重跑 CEL + 超时锁对象 `manual_review` 及只读 `POST /hub/api/v1/approvals/{change_id}/reconcile`。
- **Rationale**: 彻底消灭宿主侧按系统或业务动作 `kind` 硬编码审批逻辑导致的 `O(N×M)` 耦合，同时保持对标准外部 MCP 客户端的托管 H5 降级兼容。
- **Alternatives considered**:
  - *继续扩充 `hub.workspace.*` 私有协议*：被拒。无法兼容外部宿主通用审批卡与双向防篡改复核要求。
