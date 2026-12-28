# Quickstart: 验证前端业务骨架识别

## 前置条件

- Rust 工具链：`export PATH="$HOME/.cargo/bin:$PATH"`
- 验收仓库：`/Users/cfj/projects/kp_admin`（只读使用，不修改）
- Studio 桌面端可运行：`cd studio && npm run tauri dev`

## 1. 计算独立基准（SC-001 分母）

```bash
bash scripts/baseline-api-urls.sh /Users/cfj/projects/kp_admin
# 期望输出：unique_urls≈1088（与提取器无关的全文检索基准）
```

## 2. 夹具仓库场景测试（每次提交必跑）

```bash
cd studio/src-tauri
cargo test lang_registry::
cargo test recognition::
```

覆盖：四层语言判定、SFC 拆块行号、三类调用写法、入口 → 路由展开、别名解析与目录穿越防护、子页面归并、单归属、未归属池、文档挂载与排除、MCP 用途、权限 key 持久化、写操作点亮门禁、重建保护人工节点、重复导入 ID 稳定。

## 3. kp_admin 黄金集测试（手动触发）

```bash
cd studio/src-tauri
FDE_GOLDEN_REPO=/Users/cfj/projects/kp_admin cargo test golden_kp_admin -- --ignored --nocapture
```

期望断言与输出：

| 指标 | 门槛 |
| --- | --- |
| 接口唯一操作数 / 基准 | ≥ 95% |
| 带组件的路由 → 功能页或子页面 | 100% |
| 功能页名称来自路由标题 | ≥ 90% |
| 工具类节点 / 文档类节点 | 0 / 0 |
| 重名率 / 纯动词名称 | < 2% / 0 |
| 二次运行节点标识变化 | 0 |
| 首次耗时 / 增量耗时 | ≤ 60s / ≤ 10s |

测试结束时输出 `target/golden-kp_admin-sample.md`：随机 20 个功能页的"功能 → 接口"清单，供人工核对（SC-003 ≥ 80%）。

## 4. 端到端（桌面端）

1. 登录后打开 `jbz商城平台` 项目 → 侧边菜单「重建地图」。
2. 资料抽屉中把 `secure-filesystem-server` 的用途确认为「开发辅助工具」。
3. 「识别预览」页应显示：业务域 → 模块 → 功能页树、质量指标、未解析文件统计。
4. 确认应用后，地图卡片显示中文功能页名、"N 个接口 · 已点亮 M · 契约 K · 资料 R"。
5. 打开任一功能卡：接口列表含调用位置；尝试点亮写操作接口应提示需要契约；编辑权限 key 后重开项目仍保留。

## 5. 门禁

```bash
bash scripts/check-file-size.sh --changed
cd studio/src-tauri && cargo test && cargo check --all-targets
cd studio && npm test && npm run build
```

## 实测验证记录（2026-12-28 · `kp_admin` 黄金仓）

- 基线脚本 `scripts/baseline-api-urls.sh /Users/cfj/projects/kp_admin`：`unique_urls=1056`
- `FDE_GOLDEN_REPO=/Users/cfj/projects/kp_admin cargo test golden_kp_admin -- --ignored --nocapture`：**PASS**
  - 冷启动耗时：`22.02s`（≤ 60s 门禁通过）
  - 增量重扫耗时：`2.71s`（≤ 10s 门禁通过）
  - 文件扫描：`parsed=1789`，`text_fallback=29`（`html: 28, sh: 1`），`excluded=618`，`failed=0`
  - 接口召回：`call_sites.total=1610`，`unique_operations=1189`（≥ 95% 基线通过）
  - 入口与路由追踪：`entry_files=["src/main.js"]`，`router_files=30`，`fallback_heuristic=false`
  - 骨架产出：`domains=28`，`features=307`，`subpages=12`，`title_from_route=281`（91.5% 中文路由标题），`duplicate_conflicts=2`
  - 接口归属率：`owned_operations=1140`，`unassigned_operations=49`，`binding_rate=95.9%`（≥ 85% 门禁通过）
  - 命名质量：`verb_only_titles=0`
  - 节点 ID 稳定性：重跑新增 `0` 节点，`0` ID 漂移
  - 抽样报告：`studio/src-tauri/target/golden-kp_admin-sample.md`（20 个功能页 → 绑定接口）
