---
description: "TypeScript / React 前端模块与组件拆分规范（单文件 ≤ 400 行，组件 ≤ 300 行）"
---

# TypeScript / React 模块拆分规范

## 1. 硬指标
- 任意非测试 `.ts` / `.tsx` 文件 **≤ 400 行**。
- React 视图组件（`.tsx`）建议 **≤ 300 行**；单一组件 JSX 渲染块超过 150 行必须拆出子组件。
- 单个函数或 Hook **≤ 80 行**；纯算法/解析/校验逻辑不得内联在 `.tsx` 中。

## 2. 按职责强制拆分模式

### A. 复杂页面 / 抽屉组件（目录化拆分）
凡含多个 Tab、表单区或浮层交互的组件，必须拆为目录模块而非千行单文件：

```text
components/map/
├── sources/                       # 资料源管理抽屉
│   ├── SourcesDrawer.tsx          # 外壳、Tab 切换与底部建图条（≤ 200 行）
│   ├── LocalSourcesTab.tsx        # 拖拽投放区 + 原生选择 + 本地源列表
│   ├── RemoteSourcesTab.tsx       # 远程 URL 表单 + 可选鉴权 + 远程源列表
│   ├── McpConfigTab.tsx           # HTTP/Stdio 配置 + 探测工具预览 + MCP 列表
│   └── sourceCommandUtils.ts      # 命令行分词、破折号规范化、KEY=VALUE 解析（纯 TS）
└── stage/                         # 全屏地图主舞台
    ├── FullscreenMapStage.tsx     # 画布壳层与浮层组合（≤ 280 行）
    ├── MapCornerControls.tsx      # 四角悬浮胶囊（左上菜单/右上操作/左下筛选/右下缩放）
    ├── EmptyMapGuide.tsx          # 空项目居中引导卡
    └── useMapStageController.ts   # 状态编排、快捷键 ⌘K 与抽屉联动 Hook
```

### B. IPC / API 桥接层（按领域分文件）
严禁把所有 Tauri IPC 命令、响应归一化器和浏览器内存兜底实现全塞进一个千行 `Bridge.ts`：

```text
ipc/
├── studioEngineBridge.ts          # 极薄门面与工厂导出（≤ 120 行）
├── normalizers.ts                 # Rust camelCase <-> TS 视图模型归一化（纯函数）
├── tauriEngineClient.ts           # Tauri invoke/listen 薄包装
└── fallback/                      # 浏览器预览 & Vitest 内存适配器（按域拆）
    ├── index.ts
    ├── workspaceFallback.ts
    ├── mapFallback.ts
    ├── ingestionFallback.ts
    └── releaseFallback.ts
```

### C. 状态与渲染解耦
- 画布几何变换、LOD、命中测试、LRU 缓存等重逻辑一律放纯 TS（`state/*.ts`），保证无 GPU 的 `vitest` + `jsdom` 可 100% 单元测试。
- 样式复用统一走 CSS 变量/类名，禁止在 `.tsx` 中大段重复内联 `style={{ ... }}`。
