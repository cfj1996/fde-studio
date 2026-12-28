# FDE Studio 画板改版：IDE 式工作台（设计文档）

- 日期：2026-12-28
- 状态：已确认（2026-12-28）
- 适用范围：`studio/`（Tauri 桌面端，React 19 + Rust）
- 相关文档：`specs/004-studio-map-workbench/`（现有画布规格）、`specs/005-frontend-skeleton-recognition/`
- 关联评审：`canvas-ux-review.md`（会话产物，包含按 P0/P1/P2 排列的问题清单）

---

## 1. 意图：为什么要改

现在的画布是按"功能清单"堆出来的，不是按"FDE 工程师要完成的事"来组织的：

- 一屏大约有 30 个入口，背后挂着 12 个抽屉或弹窗，分不出主次；
- 生成地图以后，屏幕上只剩一个"已点亮 x / y"计数，**看不出下一步该做什么**；
- 满屏都是自造的词（点亮、精编、L0 业务域热力、未归类资料池）；
- 操作手感差：拖动画布时每一帧都发一次 IPC 请求，卡片不跟着缩放等比变化，一个节点同时叠着三层操作，精编时整页替换掉画布。

目标用户是 **FDE 工程师（懂代码也懂业务）**。他们每天都在用 VS Code，最熟悉的就是"左边大纲树 + 中间编辑区 + 底部问题面板 + 键盘优先"。所以这次改版**直接借用 IDE 的用法**，而不是另外设计一套交互再去教用户。

**成功标准**：一个没用过 Studio 的 FDE 工程师，打开一个已经生成好地图的项目，**不看文档、5 分钟内**能自己找到第一个待处理问题、修复它，并说得出下一步该做什么。

## 2. 目标、非目标、反目标

**目标**
1. 底部 **问题面板** 成为主要的推进入口：把"还差什么"按节点聚合成可以直接操作的待办，区分「缺配置」与「待人工确认」，点一条就定位到节点并打开对应的修复位置。
2. 左侧 **大纲树**（可以收起）：按"域 / 模块 / 功能"浏览和定位，每个节点上显示问题数。
3. 顶部 **步骤条**：显示"接入资料 → 生成地图 → 逐项确认 → 试跑 → 发布"，告诉用户当前在哪一步。
4. **入口收敛**：画面上常驻的入口不超过 8 个，其余收进 ⌘K 命令面板。
5. **操作手感**：拖动和缩放稳定 60 FPS；整张画布一起等比缩放；显示粗细由"卡片在屏幕上有多大"决定，不再和数据层级一一对应。
6. **键盘优先**，并且能**一键跳到源码**（在本地 IDE 里打开对应文件和行）。
7. **文案** 统一去掉自造词。

**非目标（这次不做）**
- 不改数据层级模型（仍是三层：域 / 模块 / 功能）。层级数可变的方案（上一轮讨论里的方案 B）另立项。这次只把"显示粗细"和"数据层级"拆开。
- 不改 Hub 后端，不改发布、试跑、AI 生成地图的业务算法，只改它们的入口外壳（注：会顺手修复新骨架识别落库时 `missing` 未评估的既有缺陷，见 §5.3 与 §5.9）。
- 不做多人协作，不做实时光标。

**反目标（即使"能跑"也算失败）**
- 步骤条做成**会锁住操作的强制向导**。工程师必须能随时跳到任何一步，步骤条只负责提示，不负责拦截。
- 为了渲染问题面板或大纲树，**把全量节点一次性加载进前端**。要扛得住 5 万节点。
- 新组件违反仓库的文件行数红线（TS ≤ 400 行，组件建议 ≤ 300 行，Rust ≤ 500 行，单函数 ≤ 80 行）。

## 3. 约束

- **规模**：5 万个功能节点、20 万个接口事实（规格 SC-002）。前端任何列表都要分页或虚拟滚动，任何查询都要走 SQLite 索引。
- **现有数据可以直接用**：`map_nodes` 表已有 `missing_json` / `missing_count` / `light_state` / `parent_id` / `level` / `last_released_version` 字段，以及 `idx_nodes_parent_level` 索引（见 `specs/004-studio-map-workbench/data-model.md` §3.3）。Rust 侧 `MissingCheckItem` 存储 `code` / `message` / `fieldPath` 三个字段，6 个固定问题码为：`MISSING_PERMISSIONS`、`WRITE_SAFETY_INCOMPLETE`、`PIPELINE_CONTRACT_ERROR`、`INVALID_ID_OR_DOMAIN`、`LOCKED_GLOBAL_KB_VIOLATION`、`UNREVIEWED_CHANGES`。跳转目标由前端 `normalizers.ts` 按 `code` 推算，不持久化在数据库。
- **调用链带源码位置**：`CallChainNode` 已有 `filePath` + `startLine` 字段（`types/workbench/aiPlan.ts`），本项目在 Rust 侧补齐 `source_id` 以精确解析多代码源路径。
- **工程门禁**：DDD + BDD + TDD 四步闭环（AGENTS.md），交付前 `npm test`、`npm run build`、`cargo test`、`check-file-size.sh` 必须全部通过。
- **UI 技术栈**：Studio 沿用现有的自定义 CSS 与组件，**不引入 antd**（antd 规范只适用于 `/ops/` 和 `/hub/` 两个管理端）。

## 4. 方案比较（已拍板）

| 方案 | 做法 | 取舍 |
| --- | --- | --- |
| **A′ IDE 式工作台**（✅ 已选） | 问题面板 + 大纲树 + 属性面板 + 步骤条，画布保留为"看全局、找位置"的视图 | 直接回答"下一步做什么"；画布已有的投入不浪费；是工程师最熟悉的布局。工作量中等 |
| B′ 表格为主 | 默认进入功能表格，地图作为另一个标签页 | 效率高，但"能力地图"这个卖点基本看不出来 |
| C′ 只加引导教程 | 现有界面不动，加气泡教程和提示 | 最便宜，但入口过多、没有下一步这两个结构问题都还在 |

用户在 2026-12-28 选定 **A′**。理由：用户是 FDE 工程师，IDE 的用法零学习成本。

## 5. 设计

### 5.1 布局

```
┌ ← 商城售后退款  ① 资料✓ ─ ② 地图✓ ─ ③ 确认● ─ ④ 试跑 ─ ⑤ 发布      ⌘K  ⚙ ┐  顶栏
├───────────────┬──────────────────────────────────────┬──────────────────┤
│ 大纲树 (可收起)│ 中央区：画布 ⇄ 详细配置（分屏）       │ 属性面板 (可收起) │
│ ▾ 订单域  ⚠5  │                                      │ 退款申请          │
│   ▾ 售后  ⚠3  │   [画布]                              │ 状态：待处理      │
│     退款  ⚠2  │                                      │ ⚠ 缺权限标识 [修] │
│     改价  ⚠1  │                                      │ 源码 ↗ refund.go:42│
├───────────────┴──────────────────────────────────────┴──────────────────┤
│ [缺配置 (12)] [待人工确认 (38)] [资料更新 (3)] │ 筛选：全部 ▾            │  问题面板
│ ℹ 还有 128 个接口未归类 → 点击处理                                       │  (可收起)
│ ⚠ 退款申请   [缺权限标识] [写操作缺审批]   订单域/售后          ⏎ 修复   │
└──────────────────────────────────────────────────────────────────────────┘
```

- 四个区域都可以收起或拖动调整宽高。每个区域的展开状态和尺寸**按项目分别保存在本地**，下次打开保持原样。
- 默认状态：大纲树展开（宽 260），属性面板收起（选中节点后自动展开），问题面板展开（高 180）。
- 窗口宽度小于 1280 时，大纲树默认收起。

### 5.2 顶部步骤条

每一步的状态根据项目当前数据推算出来，**只提示，不拦截**：

| 步骤 | 什么时候算完成（✓） | 点击后 |
| --- | --- | --- |
| ① 接入资料 | `sources.length > 0` | 打开资料源抽屉 |
| ② 生成地图 | `stats.totalCount > 0` | 如果还没生成，触发生成；已生成则适配全图 |
| ③ 逐项确认 | 缺配置节点数 = 0、待人工确认节点数 = 0、待确认变更提案 = 0，且 `litCount + releasedCount > 0` | 展开问题面板，聚焦当前首要页签的第一条 |
| ④ 试跑 | 当前会话里最近一次全局试跑通过（不持久化，标记为"建议"） | 打开全局试跑 |
| ⑤ 发布 | `releasedCount > 0`，且不存在 `light_state = 'lit' AND last_released_version IS NULL` 的未发布已确认节点，且 `pendingProposals = 0`（*技术决定*：仅复用现有 SQLite 列，不加新字段） | 打开发布弹窗 |

- "当前步骤"（●）= 第一个还没完成的步骤。右上角按顶栏的当前步骤，**只露出一个主按钮**（例如在第 ③ 步时主按钮是"下一个问题 ⏎"，在第 ⑤ 步时是"发布"）。
- 原来右上角的"变更提案 / AI 助手 / 全局试跑 / 打包发布"四个按钮全部移除：变更提案并入问题面板，其余三个进入步骤条或 ⌘K。

### 5.3 问题面板（核心，已按用户确认修订）

- **展示粒度与分组（用户确认）**：
  1. **按节点合并**：一行代表一个有问题的 L2 功能节点，行内用标签标出它当前缺失的全部项（例如 `[缺权限标识] [写操作缺审批]`），处理完一个功能再切下一个。
  2. **双栏分离「缺配置」与「待人工确认」**：面板顶部设页签——
     - `缺配置 (N)`：包含任何硬缺口（除 `UNREVIEWED_CHANGES` 之外的 5 类问题码）的节点，**默认选中、优先修复**。
     - `待人工确认 (M)`：硬件配置已齐、**仅剩 `UNREVIEWED_CHANGES`** 的节点，提供「批量确认当前页 / 选中项」操作，避免几百条待审淹没真正的配置错误。
     - `资料更新 (P)`：来自 `proposals_list` 中 `status = pending` 的变更提案。
  3. **「还没放进地图的接口」汇总为 1 条摘要行**：当未归类资料数 > 0 时，在面板顶部显示 1 条摘要横幅（如 `还有 128 个接口未归类 → 点击处理`），点击打开未归类资料抽屉，不逐条铺开撑爆列表。
- **问题码与前端跳转目标映射（*技术决定*：Rust 仅返回 `code`，由前端 `normalizers.ts` 维护映射到扩展后的 6 个目标 `'basic' | 'permissions' | 'pipeline' | 'surface_guardrails' | 'knowledge' | 'review'`）**：

| 问题码 | 面板里显示的文案 | 修复时跳到 |
| --- | --- | --- |
| `MISSING_PERMISSIONS` | 缺权限标识 | 属性面板 → 权限标识输入框（`permissions`，复用 `PermissionKeyField`） |
| `WRITE_SAFETY_INCOMPLETE` | 写操作缺审批或回读规则 | 详细配置 → 第 3 步（`surface_guardrails`） |
| `PIPELINE_CONTRACT_ERROR` | 接口调用链契约错误 | 详细配置 → 第 2 步（`pipeline`） |
| `INVALID_ID_OR_DOMAIN` | 标识或所属域不合法 | 属性面板 → 基本信息（`basic`） |
| `LOCKED_GLOBAL_KB_VIOLATION` | 违反公司知识库锁定规则 | 属性面板 → 知识分区（`knowledge`） |
| `UNREVIEWED_CHANGES` | 待人工确认 | 属性面板 → "确认可用"按钮（`review`） |
| `proposal`（资料更新） | 资料更新待确认 | 变更提案抽屉，定位到这一条 |

- **数据一致性补齐（*技术决定*）**：修复 `recognition/projection.rs` 写入空 `missing: vec![]` 的缺陷，在骨架投影落库时同步运行 `evaluate_node_lighting` 写入真实 `missing_json` 与 `missing_count`；对历史已落库但处于 `review_status = 'unreviewed' AND missing_count = 0 AND light_state = 'warm'` 的 L2 节点，在打开项目 / 首次查询问题面板时批量惰性补算一次，确保所有生成路径下的问题面板都真实可用。
- **交互**：
  - 单击一行：选中对应节点，画布平滑移动过去，属性面板展开并滚动到该节点首要缺陷对应的修复位置。
  - `J` / `K` 或 `↓` / `↑`：上下切换节点；`Enter`：执行修复跳转；`⌘Enter`：修复完成后自动跳到下一行。
  - 支持按具体问题码、所属域筛选；虚拟滚动，每页 200 条，滚到底部加载下一页。
- 某节点的全部硬缺口修复完成后，自动从 `缺配置` 页签淡出（若仍未人工确认，移入 `待人工确认`），计数实时更新。

### 5.4 左侧大纲树

- **数据来源**：新增 Rust IPC `map_list_children(parentId | null)`（见 §5.9），按需加载：展开一个节点时才去取它的子节点。
- 每个节点显示：名称、状态小圆点、问题数徽标（子孙节点中存在问题的节点数，由 Rust 端聚合）。
- **交互**：单击 = 选中并在画布上定位；双击功能节点 = 打开详细配置；`←` / `→` 折叠和展开；输入字母可以快速跳到同名节点；"跟随画布选中"默认开启（在画布上选中节点时，大纲树自动展开并滚动到该节点）。
- **复用判断**：现有的 `components/shell/AssetTreeSidebar.tsx`（423 行，已超过 400 行上限，属于旧版 `WorkbenchShell` 使用的组件）**不直接复用**。新写一个 `OutlineTree` 组件，可借鉴样式。

### 5.5 属性面板（右侧，常驻停靠）

- 把现在的 `NodeInspectorDrawer`（363 行，浮层抽屉）改造成停靠在右侧的面板，内容按分区组织并带可滚动锚点：`basic`（基本信息）/ 问题清单（每条带"修"按钮）/ `permissions`（权限标识）/ 接口列表（复用 `FeatureOperationsSection`）/ `knowledge`（知识，复用 `KnowledgeSection`）/ 调用链与源码。
- 面板顶部固定三个操作按钮：**确认可用**（原来的"标记已审并点亮"）、**试跑**、**详细配置**。
- 调用链里每一个 `CallChainNode` 都可以点"↗ 在 IDE 中打开"（见 §5.8）。

### 5.6 中央区：画布与详细配置

**画布手感（解决 P0/P1 卡顿问题）**
1. 拖动和缩放的过程中，只更新世界层的 CSS `transform`（以及 Pixi 世界容器的位置和缩放），**不调用 `mapQueryViewport`**。停止操作约 150ms 后再查询一次，并且请求的范围要比可视区域多留出一圈（沿用现有 `computeVisibleWorldBounds` 的 240 边距）。
2. 拖动时使用 `setPointerCapture`，避免鼠标拖出窗口后拖动中断。
3. 触控板：双指滑动 = 平移，捏合或 `Ctrl` / `⌘` + 滚轮 = 缩放；普通鼠标滚轮 = 缩放（保持现有行为）。按住空格 + 拖动 = 平移。
4. 所有卡片放在同一个世界层里，**整体等比缩放**。去掉 `MapNodeCard` 里的最小宽度钳制，字号随缩放变化。

**显示粗细由屏幕尺寸决定（替代原来按缩放比例硬切三档 LOD）**

| 卡片在屏幕上的宽度（L2 基准宽 264px） | 对应缩放区间 | 显示方式 |
| --- | --- | --- |
| < 24px | zoom < 0.09 | 不单独画 L2，仅显示 L0 域色块与数量 |
| 24–80px | 0.09 ≤ zoom < 0.30 | 显示 L0 域 + L1 模块聚合色块，悬停出 tooltip |
| 80–160px | 0.30 ≤ zoom < 0.61 | 紧凑卡片：标题 + 状态 + 问题数 |
| ≥ 160px | zoom ≥ 0.61 | 完整卡片（即现在的 L2 卡片内容） |

- **Rust 端同步配合（*技术决定*）**：调整 `map_db/viewport.rs` 的查询阈值——将返回 L2 节点的下限从 `zoom >= 0.55` 下调至 `zoom >= 0.30`（对应紧凑卡片 ≥80px）；`zoom < 0.30` 继续只返回 L0/L1 聚合，确保 5 万节点下远景缩放不拉爆数据库，SC-002 性能基线不受破坏。
- 域和模块的容器在任何缩放下都可以点击，去掉现在"只有某一档才能点"的限制。
- 删除右下角的"L0 业务域热力"档位标签，只保留 `− 85% ＋ 适配` 这组按钮，旁边新增一个小地图开关。

**节点上的操作只保留一套**
- 悬停：只高亮这个节点和它的连线，**不弹出按钮**。删除 `MapNodeMicroOverlay` 的悬停触发。
- 单击：选中，卡片下方出现浅色浮动工具条（试跑 / 详细配置 / 在 IDE 中打开），同时右侧属性面板展开。
- 双击或 `Enter`：打开详细配置。

**详细配置改为分屏（替代整页 L3）**
- 中央区左右分屏：左边是画布（自动缩窄并保持选中节点可见），右边是 `CapabilityNodeEditor`。可以拖动分隔线调整比例；`Esc` 或"关闭"退出分屏，视口恢复到打开前的状态（沿用现有的 `savedViewportBeforeL3` 逻辑）。
- 窗口宽度小于 1280 时，详细配置改为占满中央区，但大纲树和问题面板仍然保留。

### 5.7 键盘与 ⌘K 命令面板

| 按键 | 作用 |
| --- | --- |
| `⌘K` / `Ctrl+K` | 命令面板：搜索节点（复用 FTS5）+ 执行全部 11 项原侧边菜单命令（返回项目列表、切换至公司知识库、资料源管理、MCP 服务配置、项目专属知识库、资料更新待确认、版本历史、本地环境覆盖、代码识别规则、重新生成地图）以及 AI 助手、试跑、发布 |
| `J` / `K`、`⏎`、`⌘⏎` | 问题面板中上下切换 / 修复 / 修复后跳下一行 |
| `F` | 适配全图 |
| `Esc` | 依次退出：命令面板 → 分屏 → 取消选中 |
| `⌘B` / `⌘J` / `⌘⌥B` | 收起或展开 大纲树 / 问题面板 / 属性面板（与 VS Code 一致） |
| `空格 + 拖动` | 平移画布 |
| `⌘⏎`（选中节点、焦点不在问题面板时） | 试跑当前节点 |

- 原来的 `☰` 侧边菜单**删除**，顶栏左侧 `←` 返回项目列表，右侧 `⚙` 打开项目设置（资料源、MCP、本地环境覆盖、代码识别规则、编辑器偏好）。
- 文本输入框获得焦点时，单字母快捷键（J / K / F 等）一律不触发。

### 5.8 在 IDE 中打开源码

- 新增 Rust 命令 `open_in_editor({ packDir, sourceId?, filePath, line? })`。
- **路径解析（*技术决定*）**：在 `CallChainNode`（`code_graph/types.rs` 与前端 `aiPlan.ts`）中补齐可选字段 `sourceId`（源自 `code_symbols.source_id`）。Rust 端根据 `sourceId` 定位对应的资料源根目录；若旧数据无 `sourceId`，按已登记资料源顺序匹配存在的唯一相对路径。
- **安全约束**：规范化（canonicalize）后的绝对路径，必须位于以下白名单目录之一内，否则拒绝（防止路径穿越）：
  1. 该项目已登记的**本地资料源根目录**；
  2. 该项目已登记的**远程 Git 源本地克隆目录**（`<pack>/.fde/remote-repos/<sha>`，*技术决定*：允许工程师在 IDE 中查阅远程仓代码）。
- 只允许调用**预设列表中的固定编辑器模板**（VS Code `code -g` / Cursor `cursor -g` / JetBrains / 系统默认打开），参数逐个以数组形式传给 `std::process::Command`，**绝不经过 shell 拼接**，不接受用户自由输入命令字符串。
- 如果本机找不到编辑器命令，退回到"复制路径到剪贴板"并给出提示。

### 5.9 新增和改动的 IPC 契约（前端 camelCase ↔ Rust snake_case）

```ts
// 1. 问题列表（按节点合并、分页、区分缺配置与待确认）
mapListProblems(req: {
  packDir: string;
  tab: 'config_missing' | 'unreviewed_only'; // 缺配置 vs 仅待人工确认
  code?: LightingCheckCode;                  // 可选按单个问题码二次筛选
  domainId?: string;
  cursor?: string;                           // 不透明游标，用于分页
  limit?: number;                            // 默认 200，上限 500
}): Promise<{
  items: Array<{
    nodeId: string;
    nodeTitle: string;
    domainId: string;
    breadcrumb: string[];                    // [域名, 模块名]
    issues: Array<{
      code: LightingCheckCode;
      message: string;
      fieldPath?: string;
    }>;                                      // jumpSection 由前端 normalizers.ts 推算
  }>;
  nextCursor?: string;
  totals: {
    configMissingNodes: number;              // 缺配置节点总数
    unreviewedOnlyNodes: number;             // 仅待人工确认节点总数
    pendingProposals: number;                // 资料更新待确认总数
    unmappedFacts: number;                   // 未归类接口总数（供顶部摘要行展示）
    byCode: Record<string, number>;          // 各问题码命中节点数
  };
}>;

// 2. 批量确认（服务「待人工确认」页签）
mapBatchMarkReviewed(req: { packDir: string; nodeIds: string[] }): Promise<{
  updatedCount: number;
}>;

// 3. 大纲树按需加载
mapListChildren(req: { packDir: string; parentId: string | null; stateFilter?: LightState[] }):
  Promise<{ items: Array<{ nodeId: string; level: 0 | 1 | 2; title: string;
    lightState: LightState; problemCount: number; childCount: number }> }>;

// 4. 在 IDE 中打开
openInEditor(req: { packDir: string; sourceId?: string; filePath: string; line?: number }):
  Promise<{ opened: boolean; resolvedPath?: string; fallback?: 'copied_to_clipboard' }>;
```

- **SQLite**：新增部分索引 `CREATE INDEX IF NOT EXISTS idx_nodes_problems ON map_nodes(domain_id, node_id) WHERE missing_count > 0;`（幂等）。大纲树节点上的 `problemCount` 对 L0 / L1 由 Rust 用 `GROUP BY parent_id` 聚合，**不在写入时逐级同步向上更新**。
- 在浏览器 fallback 桥（`ipc/bridge/fallback*.ts`）里补上对应的内存实现，保证 vitest 测试和非 Tauri 环境都能跑。
- **性能门槛**（写进 Rust 基准单测）：5 万个 L2 节点且全量 5 万个均带 `MISSING_PERMISSIONS + UNREVIEWED_CHANGES` 的最坏场景下，`map_list_problems` 首页（200 节点）< 20ms；`map_list_children(null)` < 5ms；单个模块的 `map_list_children` < 10ms；`map_query_viewport` 在 `zoom = 0.35` 下视口内节点查询 < 15ms。

### 5.10 文案对照表

| 现在 | 改成 |
| --- | --- |
| 点亮 / 已点亮 | 确认可用 / 已确认 |
| 未纳入 / 待完善 / 已点亮 / 已发布 | 已忽略 / 待处理 / 已确认 / 已发布 |
| 精编 / L3 精编 | 详细配置 |
| L0 业务域热力 / L1 子模块簇 / L2 能力节点 | （删除档位标签） |
| 变更提案 | 资料更新待确认 |
| 未归类资料池 | 还没放进地图的接口 |
| 全局试跑 | 试跑 |
| 打包发布 | 发布 |
| 环境与本地覆盖 (.fde-local.json) | 本地环境覆盖 |
| 识别规则配置 (.fde/recognition.json) | 代码识别规则 |
| 重建地图（按新骨架算法） | 重新生成地图 |
| ns: order | 命名空间 order |

文案统一维护在 `i18n/locales/zh-CN.ts` 和 `en-US.ts` 里，**不在组件中硬编码中文**。

## 6. BDD 验收场景

**问题面板**
1. **Given** 一个项目有 3 个新功能节点（同时含 `MISSING_PERMISSIONS` 与 `UNREVIEWED_CHANGES`）、2 个仅含 `UNREVIEWED_CHANGES` 的节点、1 条待确认提案、12 个未归类接口，**When** 打开项目，**Then** 问题面板顶部显示页签 `缺配置 (3)`、`待人工确认 (2)`、`资料更新 (1)`，顶部摘要横幅显示"还有 12 个接口未归类"，默认展示 `缺配置` 下的 3 行节点（每行合并展示其全部缺失标签）。
2. **Given** 问题面板聚焦在第一行含 `MISSING_PERMISSIONS` 的节点上，**When** 按下 `Enter`，**Then** 画布定位到该节点，属性面板展开，权限标识输入框获得焦点。
3. **Given** 已给该节点填好权限标识并保存，**When** 刷新问题列表，**Then** 该节点从 `缺配置` 页签消失（若仍未确认则移入 `待人工确认`），计数实时更新，焦点移到下一行。
4. **Given** `待人工确认` 页签下有 2 个节点，**When** 勾选并点击「批量确认」，**Then** 两个节点状态变为 `已确认`，`待人工确认` 计数归零。
5. **Given** 5 万个节点全量带缺失项，**When** 打开问题面板，**Then** 首屏只请求一页（≤ 200 节点），DOM 中实际渲染的行数 ≤ 50（虚拟滚动），Rust 首页查询耗时 < 20ms。
6. **Given** 输入框获得焦点，**When** 按下 `J`，**Then** 只输入字母 j，不会切换问题。

**大纲树**
7. **Given** 项目有 2 个域，**When** 打开项目，**Then** 大纲树只发出 1 次 `mapListChildren(null)` 请求，并显示 2 个域及各自的问题节点数。
8. **Given** 在画布上选中一个功能节点，**When** 开启了"跟随画布选中"，**Then** 大纲树自动展开它的父级链，并滚动到该节点使其高亮可见。
9. **Given** 按 `⌘B`，**Then** 大纲树收起；重新打开该项目时仍然保持收起。

**步骤条**
10. **Given** 项目有资料、有地图、`缺配置 (3)`，**Then** 步骤条显示 ①✓ ②✓ ③●，右上角主按钮是"下一个问题"。
11. **Given** 当前处于第 ③ 步，**When** 点击"⑤ 发布"，**Then** 发布弹窗正常打开（不拦截），弹窗内照常展示发布前的硬性检查结果。

**画布手感**
12. **Given** 拖动画布持续 1 秒，**When** 期间触发了 60 次 pointermove，**Then** `mapQueryViewport` 调用次数 ≤ 1（只在停下以后调用）。
13. **Given** 缩放从 100% 变到 40%（`zoom = 0.40`，卡片屏幕宽约 105px），**Then** 后端返回视口内 L2 节点，卡片按 40% 等比缩小并以紧凑卡片渲染（不被最小宽度钳住）。
14. **Given** 鼠标悬停在一个功能节点上，**Then** 节点和它的连线高亮，并且**不出现**任何按钮浮层。
15. **Given** 双击一个功能节点，**Then** 中央区进入左右分屏，左边画布仍然可见；按 `Esc` 后视口恢复到双击之前的状态。

**在 IDE 中打开（含安全）**
16. **Given** 调用链节点带 `sourceId = src_backend`、`filePath = src/refund.go`、`startLine = 42`，**When** 点击"在 IDE 中打开"，**Then** Rust 结合 `src_backend` 根目录解析绝对路径，并以参数数组形式调用所选编辑器的 `-g <abs>:42`。
17. **Given** 请求中 `filePath = ../../etc/passwd`，**When** 调用 `openInEditor`，**Then** 返回错误，并且不会启动任何进程。
18. **Given** 本机没有找到编辑器命令，**When** 点击"在 IDE 中打开"，**Then** 路径被复制到剪贴板并提示"已复制路径"。

**入口收敛**
19. **Given** 打开一个已有地图的项目，**Then** 画面上常驻的可点击入口 ≤ 8 个（不计大纲树、问题列表里的行和画布节点），并且不存在 `map-menu-trigger`（☰）。
20. **Given** 按下 `⌘K` 并输入"公司知识库"或"版本"，**Then** 命令列表中分别出现"切换至公司知识库"与"版本历史"，回车后正常打开。

## 7. 分期交付（每一期都能独立验收）

| 期 | 内容 | 主要改动 |
| --- | --- | --- |
| **S1 画布手感 + 按尺寸渲染 + 文案** | §5.6 画布手感与按屏幕尺寸显示、节点操作只保留一套；§5.10 文案对照表 | Rust `map_db/viewport.rs`（L2 下限调至 `0.30`）；前端 `PixiMapCanvas`、`MapNodeCard`、`useMapStageController`、`mapViewportEngine`、i18n |
| **S2 问题面板 + 属性面板** | §5.3、§5.5、问题面板相关快捷键、骨架识别 `missing` 落库修复 | Rust `map_list_problems` + `map_batch_mark_reviewed` + 部分索引 + `recognition/projection.rs` 评估补齐；前端 `ProblemsPanel`、`InspectorPanel`（由 `NodeInspectorDrawer` 改造） |
| **S3 大纲树 + 步骤条 + 入口收敛** | §5.2、§5.4、§5.7 | Rust `map_list_children`；前端 `OutlineTree`、`StepBar`、`CommandPalette`（扩展现有 `GlobalSearchModal`）、新的工作台布局外壳；删除 `MapSideMenu`、`MapCornerControls` 中的右上按钮组 |
| **S4 分屏详细配置 + 在 IDE 中打开** | §5.6 分屏、§5.8 | Rust `open_in_editor` + `CallChainNode.source_id`；前端分屏容器 |

**需要同步修改的现有测试**：`fullscreenMapStage.test.tsx`（断言了不存在左侧树、断言了 `map-menu-trigger`）、`nodeInspectorAndSimulator.test.tsx`、`sourcesAndDiff.test.tsx`（侧边菜单入口）、`simulatorAiShip.test.tsx`（右上按钮入口）。这些测试要改成新的入口方式，**不能直接删掉断言**。

## 8. 留给实现者自行决定

- 面板拖动调整尺寸用现成库还是自己写（不能新增超过 30KB gzip 的依赖）。
- 虚拟滚动用现成库还是自己写。
- 小地图的具体视觉样式。
- 步骤条和浮动工具条的具体视觉细节（沿用现有浅色风格变量）。
- 问题面板默认按域分组还是平铺（建议默认平铺、提供按域筛选）。
