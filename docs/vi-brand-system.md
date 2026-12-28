# FDE Studio 品牌视觉识别系统（VI Spec v1.0）

> 面向多业务系统的 Agent 业务能力研发与治理平台统一视觉规范。

## 1. 品牌核心与图形隐喻

- **品牌名称**：**FDE Studio**（中文副标：企业 Agent 能力研发与治理平台）
- **核心隐喻**：「**模块化棱镜（Modular F-Bridge）**」
  - 左侧垂直主脊柱代表企业系统的**工程底座与安全护栏**。
  - 顶部横梁代表**标准能力接口（Agent Pack / Module）**。
  - 中部短梁与高亮青色/角色色节点代表**授权校验网关与 AI 协同节点**。
  - 整体构成抽象的几何 **`F`** 轮廓，兼顾 `16px` Favicon 极简识别度与 `1024px` 桌面端 App Icon 精致度。

## 2. 家族式多端色系规范（一形五色，防误操作）

为防止研发、企业管理员、业务用户与平台厂商运维人员在多标签页/多客户端切换时产生误操作，**所有子产品共享同一几何 Logo 轮廓，通过角色辅色建立清晰边界**：

| 子产品 / 端 | 目录 | 主题基调 | 主色 / 渐变 | 图标文件 |
| --- | --- | --- | --- | --- |
| **FDE 研发台 · FDE Studio**（桌面研发工作台） | `studio/` | 深色 Slate `#0F172A` | 钴蓝 `#1E40AF → #2563EB → #06B6D4` | `brand/svg/fde-studio-mark.svg` |
| **FDE 中台 · FDE Hub**（企业中台与授权后台） | `admin-console/` | 深蓝侧栏 + 浅色主区 | 皇家蓝 `#1E3A8A → #1D4ED8 → #38BDF8` | `brand/svg/fde-hub-mark.svg` |
| **FDE 助理 · FDE Agent**（70/30 + PWA） | `agent-web/web/` | 浅色 `#F4F6FA` | 信任蓝 `#1D4ED8` + 翡翠绿 `#10B981` | `brand/svg/fde-assistant-mark.svg` |
| **FDE 总控台 · FDE Ops**（平台厂商运营） | `platform-ops/web/` | 黑曜石 `#090E1A` + 琥珀警戒线 | 琥珀橙 `#F59E0B → #EA580C`（深底高对比） | `brand/svg/fde-ops-mark.svg` |
| **FDE 视图 · FDE View**（托管 H5 & A2UI 渲染） | `ui/` | 浅色 `#F6F8FB` | 钴蓝 `#1D4ED8 → #4F46E5` | `brand/svg/fde-workspace-mark.svg` |

## 3. 色彩与中性色阶

- **中性色阶**：统一采用 Cool Slate（`#090E1A` → `#0F172A` → `#1E293B` → `#334155` → `#64748B` → `#CBD5E1` → `#E2E8F0` → `#F1F5F9` → `#F8FAFC`）。
- **语义状态色**：
  - 成功 / 已通过 / 已发布：`#047857`（深色底用 `#10B981`）
  - 警告 / 草稿 / 待确认：`#B45309`（深色底用 `#F59E0B`）
  - 危险 / 熔断 / 拦截：`#B91C1C`（深色底用 `#EF4444`）
  - 信息 / 运行中 / 分支：`#1D4ED8`（深色底用 `#3B82F6`）
- **CSS 变量源文件**：[`brand/tokens.css`](../brand/tokens.css)

## 4. 字体规范

- **UI 无衬线**：`'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', Roboto, sans-serif`
- **代码 / 模块 ID / 分支**：`'JetBrains Mono', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace`
- 所有 `module_id`、版本号、Git 分支、校验摘要强制使用等宽字体（`.mono`）。

## 5. 资产清单

```text
brand/
├── tokens.css                       # 统一 VI 设计令牌
├── svg/
│   ├── fde-studio-mark.svg          # 研发工作台主图标（64×64）
│   ├── fde-studio-lockup.svg        # 研发工作台横版组合标（深色背景）
│   ├── fde-studio-lockup-light.svg  # 研发工作台横版组合标（浅色背景）
│   ├── fde-studio-mono-dark.svg     # 单色深色版（打印/文档）
│   ├── fde-studio-mono-light.svg    # 单色白色版（深色水印）
│   ├── fde-hub-mark.svg             # Enterprise Hub 管理后台图标
│   ├── fde-assistant-mark.svg       # FDE 业务助理工作台图标
│   ├── fde-ops-mark.svg             # Platform Ops 厂商总控台图标
│   └── fde-workspace-mark.svg       # Hosted A2UI Workspace 图标
└── scripts/
    └── generate_icons.py            # 从矢量源一键生成 Tauri 与 PWA 位图图标
```

## 6. 使用禁忌

- 最小显示尺寸：纯图形标 **16×16 px**；横版组合标宽度不低于 **120 px**。
- 安全留白：图标四周至少保留图标宽度 **1/4** 的呼吸空间。
- 禁止随意拉伸、更改圆角比例（标准 `rx = 22.5%`）、叠加非规范阴影，或将 **Vendor Ops 琥珀橙** 用于面向企业客户或终端用户的界面。
