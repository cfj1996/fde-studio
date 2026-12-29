# 企业系统接入 AI Agent 市场全景评审与 `fde-studio` 参考架构报告

> **评审日期**：2026-12-29
> **评审角色**：4 人架构评审小组（企业平台研究员 / 协议与采集研究员 / 一线 FDE 交付与体验评审员 / 安全与架构红队评审员）

> [!IMPORTANT]
> **四方架构评审组联合总评**：市面上**没有任何单一接入方式**能通吃企业存量系统（尤其是中国企业常见的无 OpenAPI、自定义 `x-c3-token`/Cookie 鉴权、`POST` 做查询、多步非原子写操作的 Vue/Java 后台以及原生 App/小程序/桌面端）。**`fde-studio` Spec 006 的目标方向（对象本体 + 四层证据 IR + 真机回读门禁 + 双引擎治理 + CAP v1 通用审批）是对标业界一线架构的正确路线**；但当前代码只接通了“手工贴 HAR”这一条最原始的窄路，同时在 Studio 与 Hub 上存在多处 **P0 断层与安全绕过**，必须重构为**「全栈多车道并行发现 → 单一治理与凭据底座 → Agent CQRS 分层执行」**的混合架构。

---

## 一、市面上 6 大接入技术路线全景对比（2025–2026）

| 接入路线 | 代表产品 / 开源方案 | 从 0 接入方式 | 核心优势 | 致命死穴（面对混乱企业后台） | 适用边界与定位 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **1. Spec / 文档直出 MCP** | Speakeasy (Gram)、Stainless、Fern、Postman MCP、Apifox CLI/SKILL、FastMCP、AWS AgentCore、Cloudflare **Code Mode** | 导入 OpenAPI / GraphQL / YApi → 生成 MCP 或挂载网关 → 人工裁剪/套 Code Mode | 有准确文档时 0→1 最快（分钟级）；毫秒级延迟、确定性强、易进 CI | ① **工具爆炸**：1:1 映射 200+ 接口直接撑爆上下文（Cloudflare 原始 OpenAPI 超 1M tokens）；② **文档说谎**：内部 YApi/Swagger 普遍滞后、缺枚举含义与业务错误码；③ 缺多步状态机与隐藏约束 | **仅作 L1 底账输入源**；大接口面必须配动态路由或 Code Mode（`search` + `execute`），严禁 1:1 裸抛给 LLM |
| **2. 白盒源码 + AI 编码综合** | Claude Code / Cursor / Devin、`code-graph-mcp`（Tree-sitter AST）、`cocoindex-code` | 读前后端仓库 + AST 调用链 → 追踪「UI 按钮 → 请求拦截器 → Controller → 校验/状态机」→ 综合粗粒度业务工具 | **能拿到文档永远不写的真相**：前端联动校验、按钮权限码、自定义签名头、后端枚举与错误码；天然产出业务语义级工具 | ① 跨微前端/BFF/RPC 多仓断点；② 反射/动态表单/数据库配置驱动逻辑静态看不全；③ 第三方闭源 SaaS 根本没源码 | **自研/源码可得系统的主引擎**（结合 AST 语义哈希做精准增量失效） |
| **3. 流量 / HAR / DevTools / 网关采集** | **Chrome DevTools MCP**（直连已登录 Chrome）、mitmproxy (`mitmproxy2swagger`)、Optic、Postman Insights (Akita)、Nginx/Envoy 流量镜像 | 在测试站操作真实业务流或通过测试网关/OTel 旁路采集 → 脱敏提炼 Schema 与调用链 | **100% 忠于运行态真相**（零文档漂移）；无源码/无文档黑盒后台也能分钟级发现真实接口序列 | ① 客户端侧遇到 **动态签名/CSRF/加密体/SSL Pinning** 极易失效；② **采样盲区**：只采到点过的分支，漏异常/边界/枚举；③ **最高 PII/凭据泄露风险**（含动态 PII 键名）；④ 企业 EDR 常拦截本地 MITM 证书 | **优先服务端网关旁路（Web/App 通吃）**；客户端侧仅作为灰盒/黑盒快速发现与漂移监测工具，**绝不能作为白盒系统唯一入口** |
| **4. 浏览器 / 移动端 / 桌面 GUI 代理** | **Stagehand**（Browserbase，AI + DOM 动作缓存）、Playwright MCP、Browser-Use、Skyvern、Anthropic/OpenAI CUA、Midscene.js/DroidRun（移动端无障碍树）、WebMCP（仅 Chrome 149 试验，Safari 反对） | 连入已登录会话/云手机/桌面环境 → 任务描述或 `observe/act` 录成缓存脚本 → 关键提交前加人工确认 | **零后端接入门槛的终极兜底**；天然继承 SSO/MFA 和前端签名；Stagehand 动作缓存可大幅降本提速 | ① **高延迟高成本**：纯视觉循环单任务 30s–数分钟、单表单 $0.01–$0.07+；② **异步 UI 假成功**：SPA Toast/队列未落库就被误判成功；③ 写操作无事务/无回滚；④ 前端一改版大面积雪崩 | **严格限定 <5% 的最后兜底逃生舱**（无 API 遗留 ERP/政府/银行门户/封闭 App/桌面客户端），禁止高频与核心资金写 |
| **5. 数据层 / 语义层直连** | **dbt Semantic Layer + MCP**、Cube、Hasura DDN + PromptQL、Google **MCP Toolbox for Databases**、Debezium CDC | 接只读从库/数仓 → 定义语义指标/参数化视图 + 行级权限（RLS）→ 暴露只读查询工具 | **跨实体复杂查询/统计/对账天花板**：一跳解决管理端 API 缺筛选、N+1 分页与百行截断痛点 | ① **严禁直接写库**（绕过服务层校验、状态机、缓存失效与审计）；② 绕过应用层 RBAC，连接池下 RLS 易串租户；③ 遗留库 JSON/位掩码字段语义黑盒；④ CDC 易把 PII 直接灌进向量库 | **Agent CQRS 的「只读查询 + 权威回读对账面」**，物理锁死只读，绝不碰写 |
| **6. 受管代码 MCP（定制封装）** | Nango（TS Actions）、Arcade.dev (`arcade-mcp`)、业务域自研 Python/Go/TS MCP | 按规范手写或由 AI 脚手架生成强类型工具，内置签名/多步编排/回读，挂入统一网关 | **复杂写操作的黄金标准**：原生搞定 `x-c3-token`、Cookie+CSRF、动态加签、文件先传 OSS 再确认、Saga 补偿 | 全部手写不具备规模化能力（100 个系统 × 10,000 接口维护爆炸）；若脱离统一网关会沦为失控的“影子 API” | **15–20% 复杂核心写能力的受管逃生舱**（强制挂在 Hub 统一治理拦截面下运行） |

### 行业落地现实（去滤镜版）

市面上严肃企业生产环境中，**90%+ 的真实落地都绕不开“人与业务对齐、提炼核心场景边界”**（约 60% 为人工对齐 + Dify/n8n/手写 MCP；约 25% 为标准 SaaS 预制连接器商店；约 10% 为 Palantir/ServiceNow 式 FDE 建模 + 统一底座；真正靠纯 GUI/裸扔 OpenAPI 进严肃生产的不到 5%）。
平台真正的价值不是“幻想 AI 替老板拍板业务规则”，而是把 **80% 的工程脏活**（摸家底找接口、写审批/回读/脱敏胶水、联调验真、上游变更感知）彻底自动化，将“1 名工程师 2 周接 1 个模块”压缩到“半小时对齐 + 2 小时编译验真上线”。

---

## 二、非 Web 场景补遗：原生 App / 小程序 / 桌面客户端如何接入？

浏览器录制与 Chrome DevTools 在原生 iOS/Android App、微信小程序、Win32/macOS 桌面软件上完全失效，且客户端存在 **SSL Pinning、QUIC/Protobuf 私有协议、Native `.so` 动态加签与设备风控指纹**。接入此类系统必须跳出“客户端抓包思维”，按 4 层解耦：

1. **层级 1（首选 80%+）：绕开客户端壳，直接从「服务端 / API 网关侧」接入**
   - **有后端源码或文档**：直接接后端仓 / OpenAPI / YApi / gRPC `.proto`，天然绕过客户端加密壳与版本碎片。
   - **黑盒老后端**：在测试环境 API 网关（Nginx / Kong / Envoy / APISIX）做 **Traffic Mirroring（流量镜像）** 或接 **OpenTelemetry / eBPF** 旁路采集——TLS 已在网关卸载、签名已验完，Web/App/小程序一套通吃。
   - **仅有 App/小程序源码**：扩展 Studio AST 提取器覆盖 **小程序 / uni-app / Flutter / Swift / Kotlin** 网络封装层。
2. **层级 2（第三方闭源 App）**：严禁将“Frida/Hook 破解 SSL Pinning + 逆向私有加密协议”做成企业产品能力（高封号与合规风险、版本一升全挂）；有官方 B2B OpenAPI / Webhook 一律走官方开放平台。
3. **层级 3（自有 App 测试态黑盒补真值）**：绝不碰生产包；在自有 App 的 **Debug / Staging 包** 内置轻量 **Dev Network Telemetry Interceptor**（OkHttp / URLSession / `wx.request`），将脱敏后的请求/响应结构骨架直接上报给 Studio，零证书配置、无惧 QUIC。
4. **层级 4（最后兜底 <5%，完全封闭无 API 的 App / 桌面软件）**：放弃抓包，走统一抽象的 `managed_gui` 逃生舱——移动端用受控云手机/真机（Redroid/ADB/WDA + 无障碍树为主、视觉为辅）；桌面端用 OS UI Automation（Windows UIA / macOS AXUIElement）+ CUA，共享 Hub 统一脱敏与 CAP v1 审批。

---

## 三、标杆平台深度拆解：该抄什么、该避开什么？

### 1. 标杆平台关键机制对比

| 标杆平台 | 0→1 接入路径 | 鉴权与内网穿透 | 写安全与审批机制 | 对 `fde-studio` 的核心启发 |
| :--- | :--- | :--- | :--- | :--- |
| **Palantir Foundry / AIP** | Data Connection → OSv2 Ontology → **Action Types** + FoO → Writeback Webhook → AIP/OSDK | Source Secrets 托管（LLM 不可见）；内网用 **Data Connection Agent**（交互写与批量同步拆独立 Agent） | **Submission Criteria**（提交前规则拦人+拦状态）→ **Writeback Webhook**（外部先成功才提交）→ **Staged Proposed Edits** 审阅队列 | 借鉴「提交前护栏 + 外部优先写回 + 审批 diff 进评测集」；**避开** Day-0 重 ETL/全量本体前置门槛 |
| **ServiceNow AI Agent Studio** | OpenAPI/Postman → Spoke Generator → 绑定 **Connection & Credential Alias** → 挂 AI Agent | **Connection Alias** 与流程解耦（换密钥/切环境零发包）；内网用 **MID Server**（出向拉取 ECC Queue） | 逐工具配置 **Execution Mode (`Autonomous` vs `Supervised`)**，暂停计划展示 payload 给审批人并落审计表 | **极度值得借鉴**：① 逻辑连接器别名解耦；② 出向拉取式内网通道；③ 单能力灰度晋升 `Supervised → Autonomous` |
| **Salesforce Agentforce** | MuleSoft Topic Center / Apex / Flow → **Named + External Credentials** → 按 **Topic** 聚类动作 | URL（Named）与认证协议（External）物理分离 + 权限集 | Einstein Trust Layer（入模前脱敏/零留存）+ 阈值触发 Flow 审批 | **两层路由（Topic → Action）**解决千级能力上下文爆炸 |
| **Composio / Arcade / Merge / Workato / MuleSoft** | SaaS 连接器 / 自定义 MCP → 挂 **MCP Gateway**（Composio **Tool Router**、Arcade **Field Selection**、Merge **DLP**） | 零 Token 暴露 Vault；**Arcade 逐动作运行时权限交集**；Workato **Verified User Access (VUA)** 透传实名用户 | Merge 在网关层做实时 DLP/PII 脱敏；MuleSoft Agent Fabric 做 A2A+MCP 统一路由 | 借鉴 **Tool Router 动态发现 + 返回体字段裁剪（防 200KB Java DTO 爆上下文）+ 网关统一 DLP** |
| **Cloudflare MCP / Chrome DevTools MCP / Stagehand** | Cloudflare **Code Mode**（仅 2 个工具 `search`+`execute`）；DevTools MCP 直连已登录浏览器；Stagehand `act`+动作缓存 | DevTools MCP 复用本地活会话免重做 SSO；Code Mode 在 V8 Isolate 沙箱内安全执行 | Code Mode 固定 ~1k tokens 掌控万级接口；Stagehand 缓存回放把 GUI 延迟从分钟压到秒级 | 用 **DevTools/受控采集浏览器** 替代手导 HAR；用 **动态检索/Code Mode** 解决万级底账 |
| **Dify 1.x / Coze / n8n** | 可视化工作流 / OpenAPI 插件 / MCP Trigger | 实操中多退化为共享静态密钥；长时人工审批挂起后短效用户 Token 易过期 | Dify 1.x 含 Human Input 节点的工作流**无法发布为 Tool**；n8n 支持 `resumeUrl` 异步暂停恢复 | **反面教材**：审批必须做成运行底座原生原语（CAP v1），绝不能绑在脆弱工作流节点上 |

### 2. 来自十域业务实战的 5 条核心经验
1. **多车道并行而非“浏览器优先”**：源码分析、YApi/OpenAPI、本地单测、运行态直连与浏览器观测必须并行收敛，杜绝僵化瀑布流。
2. **绝不能用 HTTP Method 一刀切判读写**：企业后台大量复杂列表查询是 `POST`，必须以合同语义 `side_effect_class` 判定，而非 `POST = mutation`。
3. **四层标识严格分离**：菜单功能分母 ≠ 观测 API 形态 ≠ 操作契约与证据等级 ≠ 面向 Agent 的闭合业务能力。
4. **回执必须带作用域戳（Scope-Bound）**：单一测试主账号跑通 ≠ 子账号/门店角色可用；回执必须绑定 `actor × role × tenant × env`；且 `before == proposed` 的空写不算有效写验真。
5. **用工具吃掉文档同步与清单仪式感**：手工维护数十份 JSON 队列和 4 套易漂移文档不可持续，必须由 Studio 引擎以单一真相源（SSOT）自动派生。

### 3. 必须避开的 3 大行业陷阱
- **陷阱 1**：Day-0 做成“迷你 Palantir”，强迫先建全量数据管道与重型本体 → 坚持 **Kinetic-First**，先跑通单对象动作与回读，关系增量生长。
- **陷阱 2**：陷入西方 iPaaS 幻觉（假设全员标准 OpenAPI + OAuth 2.0）→ 中国企业后台的 `x-c3-token`/Cookie/自定义加签/`code!=0` 业务包装正是 `fde-studio` 的核心护城河。
- **陷阱 3**：测试/预览阶段未与生产写副作用物理隔离，导致调试误伤生产数据。

---

## 四、红队核查：`fde-studio` 当前代码的真实 P0 / P1 缺陷

### 🔴 P0 阻塞级（不改则 0→1 走不通或线上可被直接绕过）

1. **P0-1：多源入库断层——白盒源码与 OpenAPI 根本不写 `operations` 表**
   - **事实**：`studio/src-tauri/src/ingestion/runner.rs:173-199` 和 `store.rs:30-137` 扫描 `code_repo`/`openapi`/`docs`/`mcp` 只写旧表 `source_facts`；全仓生产代码**只有** `har_curl.rs:477` 调用 `upsert_operation_ir`。
   - **后果**：白盒项目打开新版工作台永远是 `0 / 0`，直接退化为强迫人工导 HAR。

2. **P0-2：AI 综合器存在“外键死锁 + 外部源码全盲 + 工作台 UI 与磁盘断联”三重断裂**
   - **事实**：
     - `studio/src-tauri/src/llm/capability_assembler.rs:236-254` 强校验 `op_id` 必须先在 `operations` 表中（未导 HAR 必报 `ASSEMBLER_FK_VIOLATION`）；
     - `studio/src-tauri/src/llm/capability_assembler.rs:289-297` 硬编码 `LocalCodeEvidenceProvider::new(pack_dir, None)`（`repo_root = None`），导致 `read_source_slice` 读外部业务代码仓 100% 报 `SOURCE_SLICE_NOT_FOUND`；
     - `studio/src/components/workbench/StudioIrWorkbenchPane.tsx:62-65, 194` 仍从旧 `pack.capabilities` 渲染（而非新建的 `capabilities/*.yaml`），且 `CapabilityWorkbench` 编辑仅存 React `useState` 未落盘，还硬编码了 `seedOpIds={operations.slice(0, 8)}`。

3. **P0-3：真机验真对真实企业测试站几乎 100% 不可用**
   - **事实**：`studio/src-tauri/src/live_verify/runner.rs:64-129` 发出请求**不带任何鉴权头/Cookie**、不替换 `{id}` 路径参数、GET 丢弃查询参数、默认 `base_url` 写死 `https://test.internal`；`studio/src-tauri/src/guard_allowlist.rs:23-28` 把所有 `POST` 查询一刀切拦截为 `DISGUISED_MUTATION_BLOCKED`；且本地 JSON 回执无非对称签名，极易伪造。

4. **P0-4：Hub CAP v1 存在 3 处致命安全绕过与空壳接线**
   - **事实**：
     - **越权伪造**：`hub/cmd/hub/cap_v1_runtime.go:258-279` 在无 `Authorization` 时回退信任客户端裸头 `X-FDE-Tenant-ID` / `X-FDE-User-ID`；
     - **AI 可自审批**：`hub/cmd/hub/cap_v1_runtime.go:364-379` 的 `handlePrepare` 直接把带 `approve` 权限的 `approval_token` 返回给调用方 Agent，且 `hub/internal/approval/cap_v1_http.go:26-36` 仅查可伪造 HTTP 头而非验签后的 JWT Claims；
     - **治理与执行空壳**：`hub/cmd/hub/cap_v1_runtime.go:84-179` 接的是 `no-op` 假执行器、内存假存储、`IsKillSwitchBlocked->false` 与硬编码 `EvidenceTierRuntimeValidated`；`hub/internal/approval/cap_v1_digest.go:365-397` 丢弃了 `InvokeReadback` 的错误与返回值。

5. **P0-5：SSRF 与 HAR 脱敏存在绕过漏洞**
   - **事实**：`studio/src-tauri/src/guard_allowlist.rs:42-67` 仅做域名字符串检查，未做 DNS 解析后私网/IMDS CIDR 校验；Hub 的 HTTP Client 默认自动跟随 10 次重定向；`studio/src-tauri/src/ingestion/har_curl.rs:60-78` 保留了所有 JSON Object 键名（以手机号/订单号为 Key 的 Map 会直接泄入 SQLite/Git/LLM），且丢弃 `form-urlencoded`/`multipart` 与鉴权头名称指纹。

### 🟠 P1 高风险（规模化、多租户与体验阻塞）

- **P1-1 跨租户碰撞**：`hub/internal/auth/downstream.go:79-103` 密钥信封 AAD 与 `hub/internal/pipeline/mcp_proxy.go:34-100` 的熔断器/信号量仅按 `connectorID` 索引，未按 `(tenant_id, env, connector_id)` 隔离；`GovernanceMiddleware` 脱敏弱于已有 `security.Sanitizer`。
- **P1-2 增量失效成空操作**：`studio/src/components/workbench/StudioIrWorkbenchPane.tsx:92-97` 传 `changedFiles: []`，且无任何代码向 `dep_hypergraph` 写 `code_symbol → operation` 边。
- **P1-3 缺少测试态鉴权托管与企业非 OAuth 凭据代理**：`hub/internal/auth/downstream.go:147-237` 不支持国内常见的 `session_broker`（`x-c3-token`/Cookie+CSRF 交换）与 `dynamic_signer`（时间戳+Nonce+HMAC 加签）。

---

## 五、目标参考架构：全栈四层混合接入漏斗

```mermaid
flowchart TD
    subgraph L1["Layer 1: 全栈多车道并行发现（Web / App / 小程序 / 桌面端通吃）"]
        A1["白盒源码车道: 按模块切片 AST（Web / 后端 / 小程序 / Flutter / Swift / Kotlin）"]
        A2["契约与网关车道: OpenAPI / YApi / gRPC Proto / 测试网关流量镜像 / OTel Trace"]
        A3["受控端侧采集车道: 受控采集浏览器 / App Debug 拦截器 / 流式 HAR"]
    end

    subgraph L2["Layer 2: 证据驱动编译与漂移控制（Studio）"]
        IR["统一 OperationIR 底账（值全脱敏 + 动态键塌缩 + 鉴权指纹 + 源码依赖边）"]
        OBJ["候选 BusinessObject & 模块覆盖分母"]
        ASM["单能力 AI 综合器（输出 CapabilityIR + 证据缺口清单）"]
        VER["白名单测试站真机验真网关（受控鉴权 + 读探针 / 写回读 + Ed25519 签名回执）"]
        DRIFT["Salsa 4 层依赖超图（上游代码变更 Early Cutoff 精准标 stale）"]
    end

    subgraph L3["Layer 3: 不可绕过的统一治理与凭据底座（Hub Core）"]
        GOV["JWT 实名鉴权 + (tenant, env) 硬隔离 + 3 级熔断 + 统一 DLP + 不可变审计"]
        AUTH["逻辑连接器别名 + 凭据/签名代理（No Token Passthrough）<br/>oauth_obo | session_broker(x-c3-token/Cookie) | dynamic_signer | mTLS"]
        CAP["CAP v1 通用审批与分层发现（Topic 路由 + 返回裁剪 + 真正带外真人确认）"]
    end

    subgraph L4["Layer 4: Agent CQRS 分层执行引擎"]
        E1["引擎 A (75-80%): 声明式 YAML 管道<br/>标准查/改 + CEL 护栏 + 写后回读"]
        E2["引擎 B (15-20%): 受管代码 MCP (managed_mcp)<br/>复杂多步写 / OSS上传 / 自定义加签 / Saga"]
        E3["引擎 C (读加速): 只读 DB / 语义层视图<br/>复杂统计查询 & 权威回读对账（物理禁写）"]
        E4["引擎 D (<5% 兜底): 隔离混合 GUI (managed_gui)<br/>Web Stagehand / 移动 ADB·WDA / 桌面 UIA·CUA"]
    end

    A1 --> IR
    A2 --> IR
    A3 --> IR
    IR --> OBJ --> ASM --> VER
    A1 -.-> DRIFT
    DRIFT -.-> VER
    VER -->|"7 道门禁全绿出包"| CAP
    CAP --> GOV --> AUTH
    AUTH --> E1
    AUTH --> E2
    AUTH --> E3
    AUTH --> E4
```

---

## 六、分期落地路线图与拍板决策表

### 分期落地节奏
- **Phase 0（1–2 周，止血与打通白盒 0→1 闭环）**：
  1. 堵死 Hub CAP v1 P0 安全漏洞（删无认证 header 回退、删 `prepare` 返回 `approval_token`、接真执行器与 PG/Redis、补 DNS-pinned SSRF 防护与多租户隔离键）；
  2. 打通 `code_repo` / `openapi` → `OperationIR` 自动投影与 `dep_hypergraph` 建边，修好 `capability_assembler` 的 `repo_root` 与工作台 SSOT 读写联动；
  3. 放开语义只读的 `POST` 查询，补齐本地测试站鉴权头注入与 `{id}`/query 替换，用真实模块跑通 0→1 闭环。
- **Phase 1（3–5 周，企业级鉴权与受控采集升级）**：
  1. Hub 落地 **Connection Alias + `session_broker`（`x-c3-token`/Cookie+CSRF）+ `dynamic_signer`**；
  2. Studio 落地 **本机测试站登录回接 + 只读自动探针 + 网关镜像/受控采集浏览器 + Ed25519 验真回执签名**；
  3. 落地标准 `managed_mcp` 逃生舱 SDK 与返回体字段裁剪。
- **Phase 2（6–10 周，规模化治理与长尾兜底）**：
  1. 只读语义层/DB 对账连接器（Agent CQRS）；
  2. CI 触发的 Salsa 增量失效 + 定时只读拨测（100 系统漂移治理）；
  3. 严格受控的 `<5%` 统一 `managed_gui` 逃生舱（Web/Mobile/Desktop）。

### 待拍板决策表（D1–D4）

| 编号 | 核心架构争议 | 可选方案 | 评审组联合推荐 |
| :--- | :--- | :--- | :--- |
| **D1** | **新模块 0→1 的默认主入口** | **A.** 保持 HAR/cURL 为主<br>**B.** 改为全栈多车道并行（源码模块切片 / OpenAPI·YApi / 网关镜像或受控采集），统一投影进 `OperationIR` | **选 B** |
| **D2** | **`POST` 查询接口与真机验真策略** | **A.** 坚持 HTTP Method 一刀切（禁止 `POST` 为 query）<br>**B.** 改为语义 `side_effect_class` 判定（允许只读 `POST` 合同 + 零变更断言；对含 `/delete` 等危险 `GET` 反标告警） | **选 B** |
| **D3** | **真机验真执行位置与回执可信度** | **A.** 纯 Studio 本地 Rust 直连，明文 SHA-256 JSON 回执<br>**B.** 引入本地/Hub 受控 Staging Auth Broker + Ed25519 签名回执（防伪造、防凭据入仓） | **选 B** |
| **D4** | **下一阶段优先验证标的** | **A.** 按 Phase 0 修通 Hub P0 安全漏洞 + Studio 白盒切片与带鉴权真机验真，并拿一个真实小模块 + 测试环境跑通端到端<br>**B.** 先补受控采集浏览器做黑盒 SaaS 演示 | **选 A** |
