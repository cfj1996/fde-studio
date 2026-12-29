# FDE Studio 对接界面、模块关联与版本迭代升级架构设计

> **设计日期**：2026-12-29
> **前置基线**：配套 [integration-landscape-review.md](./integration-landscape-review.md) 与 `specs/006-evidence-driven-ir-compiler/spec.md`

> [!IMPORTANT]
> **设计总纲**：把 Studio 从“要求实施人员手工建对象、贴 HAR、调 YAML 的底层编译器面板”，重塑为 **「AI 副驾驶摸底 + 人做勾选与业务拍板 + 底座自动兜底治理与版本演进」** 的全生命周期工作台；同时与仓库现有 `OperationIR` / `CapabilityIR` / `dep_hypergraph` / `installed_packs` / `change_plans` 契约无缝对齐。

---

## 一、对接界面怎么设计？（从 0 接入的 3 区任务流工作台）

### 1. 设计原则：消灭“空页面填表”，改为「AI 提炼 → 人勾选 → 补缺口 → 一键验真」
当前 `studio/src/components/workbench/StudioIrWorkbenchPane.tsx` 的核心问题是把底层技术动作（手输 `objectId`、贴 HAR、点增量失效）直接甩给了人。新版采用 **左-中-右 3 区稳定布局**（收口现有 4 栏挤压）：

```text
┌──────────────────────────────────────────────────────────────────────────────────────────┐
│ TopBar: [项目: jbz商城平台] [环境档案: staging (已登录 ✅)] [视图: 接入台 | 工作台 | 关系图] [发布 v1.2.0] │
├──────────────────┬───────────────────────────────────────────────┬───────────────────────┤
│ 左栏 (240px)      │ 中栏 (主工作区，按任务切换 3 种视图)             │ 右栏 (340px, 可折叠)   │
│                  │                                               │                       │
│ 🔍 搜索对象/能力  │ 【视图 A：新模块 0→1 接入台（默认空白/新模块）】  │ 🤖 AI 接入副驾驶       │
│                  │  Step1 选来源切片:                             │                       │
│ 📦 聚宝赞商城     │  [源码模块目录] [OpenAPI/YApi] [网关镜像/采集] │ "帮我接入运费模板模块， │
│  ├─ 运费模板 (4)  │  ─────────────────────────────────────────── │  只要查询和新建，金额   │
│  │  🟢 查询列表   │  Step2 AI 摸底候选清单（只勾选，不手填）：       │  大于500需审批"        │
│  │  🟡 新建模板   │  ☑ 业务对象: 运费模板 (postfee.template)       │                       │
│  │  ⚪ 停用模板   │    ☑ 查询运费模板列表  ✅源码确认 ⚠缺响应体     │ 🔎 查证记录(3 步):     │
│  ├─ 商品管理 (9)  │      └─ [⚡ 一键测试站探针补全]                │  · 读 postfee/api.ts  │
│  ├─ 订单售后 (6)  │    ☑ 新建运费模板      ✅源码确认 ⚠缺回读字段   │  · 查权限 postfee:add │
│  └─ 直播间 (5)   │    ☐ 批量导入模板      (暂不纳入本期)          │  · 发现关联对象: 商品  │
│                  │                                               │                       │
│ ⚠ 待处理漂移 (2) │ 【视图 B：单能力三层工作台（点左侧任意能力）】    │ 📋 证据缺口 / 变更提案  │
│ ──────────────── │  Tab1 业务策略(运营) | Tab2 契约&真机实测(FDE) | │  [1] 响应体缺少实测   │
│ 🔌 数据源与连接器 │  Tab3 源码 / 受管代码逃生舱(研发)               │  [2] 上游新增字段diff  │
│ 🚀 版本与发布历史 │                                               │      [一键合并并复验]  │
└──────────────────┴───────────────────────────────────────────────┴───────────────────────┘
```

### 2. 关键交互闭环拆解

1. **顶部环境与鉴权胶囊（1 次配置，全局复用）**
   - 把连接器地址（`base_url`）、白名单测试域名、以及**本机测试站登录回接**（点击弹一次测试站登录页，自动托管测试态 Token/Cookie 到本机 Keychain，绝不入 Git）收口在顶部环境胶囊里。
   - 解决了现在每个地方都要填 `allowed_test_hosts` 且真机请求 401 的断层。

2. **「接入新模块」3 车道入口（不再把 HAR 当主入口）**
   - **白盒/契约车道（首选）**：选择源码里的**单个模块目录**（如 `kp_admin/src/views/postfee` 或后端/小程序/App 模块目录）或 **YApi 分类 / OpenAPI Tag / gRPC Proto** → 自动把该模块的接口投影进 `OperationIR`（标 `source_confirmed`），同时抽出菜单/按钮作为**模块覆盖分母**。
   - **服务端旁路车道（Web/App/小程序通吃）**：导入测试网关镜像（Nginx/Kong/OTel Trace）或自有 App Debug 拦截器上报的脱敏流量骨架。
   - **黑盒受控采集车道（兜底）**：一键唤起内置受控采集浏览器（自动按白名单过滤、流式脱敏、记录真实调用顺序与 `base_url`），HAR 文件拖入仅作为辅助回退。

3. **中栏「AI 摸底候选清单」：把填空题变成勾选题**
   - AI 基于模块切片自动聚类出**候选业务对象**、**候选业务动作**、以及每个动作的**证据缺口**（例如：*“入参和权限码已在源码确认，但缺真实响应结构”*）。
   - FDE 与业务沟通后，只需**勾选本期要做的动作 → 点“一键探针补齐缺口” → 立项进入工作台**。

4. **单能力「三层渐进 Tab」（角色分离 + 单一真相源自动保存）**
   - **Tab 1 业务策略（运营/业务对齐用）**：人类语言配置“是否写操作、是否需人工审批、审批触发条件（如金额 > 500）、哪些字段对 AI 脱敏、谁有权限调”。**零 JSON / 零 HTTP 概念**。
   - **Tab 2 契约与真机验真（FDE 联调用）**：展示绑定的 `OperationIR` 列表、入参/出参结构，内置**一键真机实跑**：
     - 读能力（含语义只读的 `POST` 查询）：支持一键从测试站选条真实测试数据试跑，通过即晋升 `runtime_validated`；
     - 写能力：跑真实 **「读前快照 → 差异 Diff 预览（拒空写）→ 确认 → 单次执行 → 权威回读核验」**，自动落盘带作用域戳（`env×role×tenant`）的签名回执。
   - **Tab 3 契约源码 / 受管代码逃生舱（研发兜底用）**：可查看/手改 SSOT YAML（与 Tab 1 双向无损同步），遇到复杂多步编排或自定义加签时，一键生成 **Managed MCP 代码脚手架**，直接挂入 Hub 治理面。

---

## 二、各个模块关联怎么设计？（3 层正交关联模型）

> [!WARNING]
> **避坑红线**：严禁把「业务实体关联」「跨模块写编排」「代码到接口的工程依赖」混成同一种连线画在一张画布上——模块超过 20 个必沦为蜘蛛网，既误导 AI 又无法做升级影响分析。

系统内部拆成 **3 层正交关联**，各司其职、全部写入 SSOT：

```mermaid
flowchart LR
    subgraph M1["第 1 层：业务对象语义关联 (Object Links · 给 AI 跨模块查询)"]
        O_ORDER["订单 Order<br/>PK: order_id"] -->|"belongs_to / references<br/>goods_id → id<br/>resolver: product.get"| O_PROD["商品 Product<br/>PK: id"]
        O_PROD -->|"uses_template<br/>postfee_id → id<br/>resolver: postfee.get"| O_POST["运费模板 Postfee<br/>PK: id"]
        O_LIVE["直播间 LiveRoom<br/>PK: room_id"] -->|"has_many<br/>goods_ids[] → id<br/>resolver: product.batch_get"| O_PROD
    end

    subgraph M2["第 2 层：跨模块能力编排 (Composite Capability · 给复杂写流程)"]
        C_CREATE["组合能力: 创建并上架商品"]
        C_CREATE -->|"Step 1"| S1["素材模块: oss.upload_confirm"]
        C_CREATE -->|"Step 2"| S2["运费模块: postfee.list (前置校验)"]
        C_CREATE -->|"Step 3 (断点可续)"| S3["商品模块: product.create (审批+回读)"]
    end
```

### 1. 第 1 层：业务对象语义关联（`BusinessObjectSpec.links`）—— 解决“跨模块怎么查”
复用并增强仓库已有的 `studio/src/types/workbench/ir.ts` 中的 `BusinessObjectSpec.links`，每条关联必须结构化：
- **关联类型**：`belongs_to` / `has_many` / `references` / `fulfills`（支持跨系统，如 `商城订单.erp_no → WMS出库单.source_no`）；
- **字段映射**：明确 `from_field → to_field`（如 `product.postfee_template_id → postfee.template.id`）；
- **解析跳板（`resolver_capability_id` / `resolver_op_id`）**：指明“拿着这个外键调用哪个只读能力能查到目标对象详情”。
- **怎么自动发现**：扫描前端表单时，只要看到“商品编辑页调了运费模块下拉接口”，或后端 DTO 含明确外键字段，AI 自动提议 Link，FDE 一键确认。
- **线上价值**：当用户问*“查下订单 123 对应商品的运费规则”*时，Hub/Agent 沿对象 Link 确定性 2 跳查准，不再靠大模型瞎猜接口。

### 2. 第 2 层：跨模块能力编排（`Composite Capability`）—— 解决“跨模块怎么写”
- **严格边界原则**：每个原子能力只归属一个主对象模块（高内聚），模块之间**禁止私下共享未声明的内部接口**；
- **显式组合契约**：跨模块写能力（如“建商品 = 传素材 + 选运费模板 + 写商品”）通过 `uses_capabilities` 显式声明：
  1. **输入/输出数据绑定**（上一步 `oss_url` 绑定下一步 `cover_url`）；
  2. **前置条件检查**（提交审批前先验证依赖的运费模板处于启用态）；
  3. **非原子失败与恢复点**（显式声明哪些步骤不可回滚、超时后转人工对账并通过只读回读确认最终状态，绝不盲目重试）。
- **表达力边界**：≤ 3 步线性编排用声明式 YAML；涉及循环/分支补偿/文件二进制流/复杂加签，直接升级为 `managed_mcp` 托管代码组合能力。

### 3. 第 3 层：工程依赖超图（`dep_hypergraph`）—— 解决“改一个模块会影响谁”
对业务/运营完全隐藏，仅服务于**依赖闭包打包**与**增量失效**：
- 4 层内容寻址边：`CodeSymbol / OpenAPI Path / Gateway Route` → `OperationIR` → `CapabilityIR` ← `RuntimeReceipt`；
- **跨模块打包闭包**：复用 `studio/src-tauri/src/subset_packager/closure.rs`，当你单独发布「直播模块」时，打包器沿 `links` 与 `uses_capabilities` 自动检查其依赖的 `product.get` 是否已在目标租户安装（或自动打入依赖清单 `peer_dependencies`），杜绝“上线缺依赖崩溃”。

---

## 三、后续的版本迭代与升级怎么设计？（Day-2 全生命周期）

企业系统上线后存在**两股独立的变化流**——**上游业务系统发版**与**能力包自身升级**。核心架构铁律是：**版本解耦 + 增量感知 + 在途钉扎 + 安全阀降级 + 秒级回滚**。

```mermaid
stateDiagram-v2
    [*] --> Draft: FDE 编辑 / AI 综合 (0.x-draft)
    Draft --> Stale: 上游代码或拨测漂移 (仅标记受影响项)
    Stale --> Verified: 合并变更提案 + 局部重跑真机验真
    Draft --> Verified: 7道门禁全绿 + 签名回执
    Verified --> Review: 提交 FDE 中台审核 (pack_submissions)
    Review --> Canary: 盖正式 Semver 戳 (v1.3.0) 灰度试点租户
    Canary --> Active: 观察回读成功率/错误率达标 -> 推广全量租户
    Canary --> RolledBack: 异常 -> 指针秒切回 v1.2.0 (保留旧版只读)
    Active --> RolledBack: 线上熔断/异常 -> 一键切回历史只读版本
    Active --> Retired: 旧版无在途审批单后归档下线
```

### 1. 三层彻底解耦的版本模型（避免“改个阈值也要重发包”）

| 资产层 | 版本管理方式 | 独立变更能力 | 回滚影响 |
| :--- | :--- | :--- | :--- |
| **Layer A：能力包代码与契约** (`BusinessPack`) | 严格 Semver (`MAJOR.MINOR.PATCH`)，多版本只读留存（`installed_packs`） | `PATCH` 修映射 / `MINOR` 加能力 / `MAJOR` 破契约 | 租户指针秒切回历史只读版本 |
| **Layer B：连接器与凭据别名** (`Connection Alias`) | 独立于能力包版本，按 `(tenant_id, env, alias)` 管理 | 切域名、换密钥、改 `x-c3-token` 代理策略 **零发包** | 不随能力包回滚而被覆盖 |
| **Layer C：业务规则与知识库** (`Rule KB` / 审批策略) | 独立修订版本（仓库 `rule_documents` 已做隔离设计） | 运营热改审批金额阈值、禁售词、指南 **分钟级生效** | 回滚能力包时 **绝不误回滚运营刚改的新风控规则** |

### 2. 上游业务系统发版：如何自动感知而不全量重做？
- **白盒系统（CI / Git 驱动 Salsa 增量失效）**：
  - 上游代码仓库发版/拉取后，Studio 计算变更文件的去注释规范化哈希（基于 `studio/src-tauri/src/diff_engine/invalidation.rs` 修复空数组与建边后）：
    - 仅改注释、样式、无关页面 → **Early Cutoff 早停（0 误报，全部绿灯）**；
    - 改了入参、校验逻辑或响应 DTO → **仅把受影响的 1–3 个 `OperationIR` 与 `CapabilityIR` 标黄为 `stale`**，并在右栏生成带源码 Diff 的 **变更提案卡**；
    - **人工防覆盖锁（`locked_fields`）**：运营/FDE 手工锁定的审批阈值、中文话术、自定义护栏**绝对不被 AI 重编静默覆盖**。
- **黑盒 / 无源码系统（测试站定时拨测 + 运行态漂移回流）**：
  - 定时在测试环境对已上线能力跑**只读契约拨测**，校验响应字段与成功码是否漂移；
  - 线上运行态若连续出现未建模字段或未知错误码，Hub 自动向 Studio 推送脱敏的 **Drift Ticket**（只含字段骨架和错误码，零 PII）。

### 3. 线上平滑升级与在途审批单保护（Multi-Version Pinning）
1. **租户×环境独立指针**（需补齐 `hub/internal/storage/postgres_schema.sql` 中 `installed_packs` 主键为 `(tenant_id, env, pack_id, version)`）：
   - 不同租户可独立绑定不同版本，支持先推**内部试点租户（Canary）**跑 24 小时，观察回读成功率与报错率，再推全量租户。
2. **在途审批单版本钉扎（Version Pinning）**：
   - 已有 `change_plans.pack_version` 钉住暂存时的版本号：
   - 升级 `PATCH / MINOR`（向后兼容）：已暂存待审的旧审批单可继续由保留的旧只读版本平稳执行，**审批中的业务零中断**；
   - 升级 `MAJOR`（破坏性契约变更）或上游接口已废弃：自动把旧版本的在途审批单置为 `EXPIRED_BY_UPGRADE`，阻止拿旧入参打新接口，引导操作人按新版重新暂存确认。
3. **写能力升级安全阀（自动降级观察期）**：
   - 借鉴 ServiceNow `Autonomous / Supervised` 机制：当某个写能力经历 **`MAJOR` 升级或从 `stale` 复验恢复**时，即使它在旧版已被放权为自动执行，**新版上线初期自动降回「人工审批模式」观察 N 次成功回读**，无异常后再恢复自动放权。
4. **审批历史反哺回归评测集**：
   - 每次真人审批时的「字段修订 Diff」和「驳回理由」自动脱敏沉淀为回归测试用例；后续每次发新版前，打包门禁自动回放历史驳回/边界用例，防止“修好新需求、把老风控改崩”。

---

## 四、落地前需要确认的关键切面（A1–A3）

| 编号 | 设计确认项 | 推荐定案 | 对应代码改造落点 |
| :--- | :--- | :--- | :--- |
| **A1** | **模块拆分粒度** | 一个 `BusinessPack` 对应一个**业务系统**（如 `jbz-mall-platform`），内部按 **业务对象/模块** 分目录管理，支持按模块子集打包与发布（复用 `subset_packager`） | `studio/src-tauri/src/subset_packager/` + `studio/src/components/workbench/` |
| **A2** | **升级回滚的数据库主键修正** | 把 Hub `installed_packs` 与 `widget_bundles` 主键升级为 `(tenant_id, env, pack_id, version)`，确保租户 A 升级/回滚绝不影响租户 B | `hub/internal/storage/postgres_schema.sql` + `hub/internal/pack/` |
| **A3** | **MVP 第一刀切在哪里** | 先按此设计改造 **Studio 新模块切片接入（源码/OpenAPI → `OperationIR` + 候选清单）+ 顶部测试站鉴权胶囊 + `POST` 查询放开**，同时修复 Hub P0 安全漏洞，用一个真实模块跑通从 `v0.1.0` 接入到 `v0.2.0` 变更增量升级的完整闭环 | `studio/src-tauri/src/ingestion/` + `live_verify/` + `hub/cmd/hub/cap_v1_runtime.go` |
