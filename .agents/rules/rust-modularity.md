---
description: "Rust / Tauri 代码模块拆分与架构规范（单源码文件 ≤ 500 行）"
---

# Rust / Tauri 模块拆分规范

## 1. 硬指标
- 任意非测试 `.rs` 源码文件 **≤ 500 行**（理想 150–350 行）。
- 目录入口 `mod.rs` 仅作模块声明、公共类型重导出（`pub use`）与极薄门面，**≤ 150 行**。
- 单元测试超过 100 行时，**禁止内联在业务源码文件底部**，必须抽离为同级 `tests.rs`（`#[cfg(test)] mod tests;`）或 `src-tauri/tests/*.rs`。

## 2. 标准目录模块化模式（Directory Module）
当一个领域模块超过 400 行时，必须从单文件 `foo.rs` 升级为目录模块 `foo/`：

```text
src-tauri/src/
├── lib.rs                    # 仅模块声明与 tauri::generate_handler! 注册（≤ 200 行）
├── map_db/                   # SQLite 万级地图存储引擎
│   ├── mod.rs                # 门面与 pub use（≤ 150 行）
│   ├── types.rs              # 结构体 / DTO / 序列化定义
│   ├── schema.rs             # 建表 DDL、WAL/R-Tree/FTS5 初始化
│   ├── viewport.rs           # L0/L1/L2 视口查询与 FTS5 检索
│   ├── lighting.rs           # 6 项点亮检查码与 map_mutate_node
│   └── tests.rs              # 单元测试与 bench_50k_nodes
├── ingestion/                # 全模态资料抽取管道
│   ├── mod.rs                # 门面与 SourceExtractor trait（≤ 150 行）
│   ├── types.rs              # SourceRecord / ExtractedFact / Progress DTO
│   ├── blob_store.rs         # 内容寻址 .fde/blobs/<sha256>
│   ├── scrub.rs              # 云端密钥与内网 IP 脱敏
│   ├── remote.rs             # HTTP/HTTPS 远程拉取与 SSRF 清洗
│   ├── mcp.rs                # HTTP/SSE 与 Stdio 两段式握手探测与抽取
│   ├── runner.rs             # 后台多线程任务队列（pause/resume/cancel）
│   ├── commands.rs           # Tauri #[tauri::command] 薄适配层
│   ├── openapi.rs / docs.rs / code_repo.rs / image_blob.rs
│   └── tests.rs              # 抽取器、MCP 握手与 10k 文件基准测试
├── workspace/                # 租户工作区与双轨持久化（registry / overrides / releases / archive / commands / tests）
├── diff/                     # 地图初始化与 3-Way Diff（init / three_way / resolve / tests）
└── packager/                 # 原生裁剪打包（closure / gates / archive / commands / tests）
```

## 3. 分层职责铁律
1. **Tauri 命令层（`commands.rs`）与纯业务逻辑解耦**：`#[tauri::command]` 函数只做参数转换与调用纯 Rust 核心函数，保持 `≤ 30` 行，使核心逻辑在无 Tauri 运行时下 100% 可单测。
2. **禁止在 `lib.rs` 堆积命令实现**：各领域模块导出自己的 `commands`，`lib.rs` 仅装配 `invoke_handler`。
3. **跨模块共享类型单源化**：共享 DTO（如 `ViewportState`、`GlobalKBRef`）独立定义在对应 `types.rs`，避免循环引用或重复结构体。
