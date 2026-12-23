# FDE Studio

面向公司多业务系统（商城、仓配、财务、门店等）的 **Agent 业务能力研发与治理平台**。

FDE Studio 把业务系统的能力加工成 AI 可以安全使用的**标准模块**（以全局唯一的 `module_id` 标识，如 `mall.orders.refund`），并管理模块从采集、起草、门禁、发布、授权到运行观测的全生命周期。

- **1 平台 1 独立业务包**：每个业务系统独立维护和发布自己的 `*-agent-pack`。
- **统一授权标准**：按模块和数据范围发证，先裁剪再发现；平台发布标准授权协议规范，各业务系统自行按协议校验，不依赖网关。
- **写操作统一审批**：读请求直连业务系统；写操作走"暂存 → 人工确认 → 执行 → 回读"，由审批中心执行。
- **接入层可插拔**：sese-bot、Codex、WorkBuddy 等客户端通过薄适配层接入，平台不以任何一种接入协议为中心。

设计文档：

- [平台设计](docs/architecture-rfc.md)
- [设计评审报告](docs/design-review.md)
- [标准授权协议规范](docs/auth-protocol.md)
- [人机交互与侧边栏协同协议规范](docs/interaction-protocol.md)

---

## 核心架构

```mermaid
flowchart TB
    subgraph Studio["研发态：FDE Studio 桌面 App（Tauri + React + TS）"]
        S1["源头采集"] --> S2["模块起草与复核"] --> S3["门禁与评测"] --> S4["打包发布"]
    end
    subgraph Control["运行态控制面（Node + TS + Fastify · PG + Redis）"]
        AUTH["授权中心<br/>组织树 · 发证 · 撤权 · 熔断"]
        APPR["审批中心<br/>暂存 · 确认 · 执行 · 回读 · 审计"]
        UI["审批交互界面（Tauri / React）"]
        CDN["模块包分发"]
    end
    subgraph Biz["业务系统（按授权协议接入）"]
        AUTHZ["授权协议校验层"]
        API["业务接口"]
    end
    Host["Agent 宿主<br/>sese-bot / Codex / WorkBuddy"]

    S4 --> CDN
    S4 --> AUTH
    Host -- "登录 / 换取凭证" --> AUTH
    Host -- "读请求直连" --> AUTHZ --> API
    Host -- "暂存写操作" --> APPR
    APPR --> UI
    APPR -- "人工确认后执行写入" --> AUTHZ
```

---

## 仓库目录结构

```text
fde-studio/
├── docs/
│   ├── architecture-rfc.md          # 平台设计
│   └── design-review.md             # 设计评审报告
├── packages/
│   ├── ui-spec/                     # 声明式 UI 协议与 JSON Schema（零前端依赖）
│   └── agent-core/                  # 共享运行内核（权限裁剪发现、脱敏投影、stage/apply、热更）
├── packs/
│   └── mall-agent-pack/             # 示例平台包：商城系统（含 refund 主动退款完整模块）
├── apps/
│   ├── studio-web/                  # FDE Studio 研发工作台前端（规划骨架）
│   └── hosted-ui/                   # @company/agent-ui 托管 Web 与原生组件库（规划骨架）
├── services/
│   ├── studio-api/                  # 源码/知识库解析、沙箱评测与发布服务（规划骨架）
│   └── auth-center/                 # 统一授权中心（FDE 组织树）与托管审批服务（规划骨架）
├── scripts/
│   ├── build_index.py               # 扫描平台包 modules/ 编译 registry 索引与摘要
│   └── lint_pack.py                 # 校验 module_id 唯一、上下游断链、关键词冲突与 UI 协议
└── tests/
    └── test_pack_and_runtime.py     # 模块包校验、权限裁剪发现、脱敏与两阶段写入单测
```

---

## 快速验证（本地原型）

无需额外第三方依赖，使用 Python 3.11+ 标准库即可运行索引编译、包巡检与核心运行时测试：

```bash
# 1. 编译生成 mall-agent-pack 的模块索引与完整性摘要
python3 scripts/build_index.py packs/mall-agent-pack

# 2. 运行包结构、承上启下引用、关键词冲突与 ui-spec 协议校验
python3 scripts/lint_pack.py packs/mall-agent-pack

# 3. 运行权限裁剪、模块发现、PII脱敏与两阶段安全写入测试
python3 -m unittest discover -s tests -v
```
