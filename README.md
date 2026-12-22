# FDE Studio

企业级 **Agent 业务能力研发与治理平台**（FDE Studio）与标准化平台业务包架构原型。

核心目标：用 **“控制面统一（授权中心 + 托管审批/UI 中心 + 研发治理平台）+ 数据面直连 + 1 平台 1 独立业务包”** 的架构，支撑多业务系统（商城、仓配、财务、门店等）一次接入并安全运行于多种 Agent App（自家 `sese-bot`、Codex、WorkBuddy、Claude 等）。

---

## 核心架构

```mermaid
flowchart TB
    subgraph Sources["源头感知输入"]
        KB["业务知识库 / 代码图谱"]
        Code["各系统 Git 源码 (前端/后端)"]
        Spec["YApi / OpenAPI / 浏览器实录"]
    end

    subgraph Studio["FDE Studio（研发与治理平台）"]
        E1["1. 多源知识与源码解析引擎"]
        E2["2. AI 模块生产与编排台"]
        E3["3. UI 组件制作工坊 (Component Foundry)"]
        E4["4. 多维仿真沙箱与资格门禁"]
        E5["5. 发布与变更观测中心"]
        Sources --> E1 --> E2 --> E4 --> E5
        E3 <--> E2
        E3 --> E4
    end

    subgraph Runtime["统一运行态控制面（数据面直连业务服务）"]
        IAM["统一授权中心 (FDE 组织树 · module_id · OAuth)"]
        Appr["托管 UI 与审批中心 (@company/agent-ui)"]
        CDN["模块索引与规则 CDN"]
    end

    E5 --> Runtime
```

---

## 仓库目录结构

```text
fde-studio/
├── docs/
│   └── architecture-rfc.md          # 完整平台架构设计与生产防坑 RFC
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
