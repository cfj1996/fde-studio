# Spec 013: 业务包多环境发布治理与跨公司包联邦（Release, Multi-Env & Pack Federation）

> **状态**：已评审拍板（产品 + 高级架构师联合评审通过 D1–D6），进入 **Phase 1** 实施  
> **唯一落盘路径**：`specs/013-release-env-and-federation/spec.md`  
> **开发范式**：DDD → BDD → TDD → 门禁（严格遵守 `AGENTS.md`）

---

## 1. 核心架构原则与已拍板决策（D1–D6）

- **单包单平台边界**：1 个 FDE 业务包仅对接 1 个目标平台；跨平台 / 跨公司调用统一通过「FDE 包调 FDE 包」完成。
- **Build Once, Promote Anywhere**：同一份 Ed25519 签名 `.fdepack` 制品不含任何真实域名与密钥，先入版本库并在 `test/staging` 验通，再原包 SHA-256 晋级到 `prod`。
- **三层权责切分**：
  - **L1（Studio 研发打包）**：自动预检 + SemVer 版本/Release Notes + 签发上传（可直布 `test`，绝不碰 `prod` 配置）。
  - **L2（Hub 本企业多环境发布）**：环境与认证配置收归「业务包详情」跟着包走，按 `(tenant_id, pack_id, env_id)` 隔离；发布抽屉默认 3 字段，高风险自动升格。
  - **L3（跨公司包联邦，Phase 2–3）**：提供方 B 双通道（`External Sandbox / Prod`）暴露白名单方法 + 消费方 A 锁死版本并按环境类强映射（`test → sandbox` / `prod → prod`）+ 双边审批。

| 决策 | 结论 |
| --- | --- |
| **D1 多环境模型** | 底层 `(tenant_id, pack_id, env_id)` + 固定 `env_class`（`test / sandbox / staging / prod`），前端默认预置 `test / staging / prod`。 |
| **D2 Studio 推送权限** | `test` 支持上传即自动部署；`staging / prod` 必须在 Hub 晋级审批；`local` 服务端+客户端双端硬拒绝。 |
| **D3 跨公司调用路径** | `A Hub → B Hub` 联邦网关，严禁暴露 B 底层系统密钥。 |
| **D4 外部包升级策略** | 生产默认锁死精确版本（Pin），B 发新版推 Diff 通知由 A 审批升级。 |
| **D5 跨公司写审批** | B 签发 `federated_confirm_quote` 嵌入 A 确认卡，高危写支持 B 侧二次审批。 |
| **D6 分期节奏** | Phase 1（止血 P0/P1 + Hub 多环境底座 & 页面归并 + Studio 3 步发布 + SemVer/Breaking 门禁）→ Phase 2（同公司包调包）→ Phase 3（跨公司联邦）。 |

---

## 2. Phase 1 限界上下文与领域设计（DDD）

归属限界上下文：`bizruntime`（Hub 业务包运行时与发布控制面）+ `studio/bizpack`（研发台打包上传客户端）。

### 2.1 数据模型变更（`007_pack_multi_env_release.sql`）
1. **`biz_pack_env_configs`**：主键 `(tenant_id, pack_id, env_id)`
   - 支持双鉴权模式：`oauth2_1`（OAuth 2.1 PKCE）与 `tenant_secret` / `custom_header`（兼容 Studio `auth_binding` 自定义鉴权头如 `x-c3-token`，密钥使用 AES-256-GCM 加密存 `oauth_client_secret_env` / `tenant_secret_env`，绝不回传明文）。
   - `env_class` 强制为 `test | sandbox | staging | prod`；`prod` 严禁租户开启 `allow_private_net`（修复 P0 SSRF）。
2. **`biz_pack_env_releases`**：主键 `(tenant_id, pack_id, env_id)`
   - 每环境独立维护 `active_version`、`prev_version`、`candidate_version`、`candidate_testers`、`release_notes`、`breaking_acknowledged`。
   - 保持对历史 `biz_pack_slots` / `biz_prod_env_configs`（`env_id='prod'`）的双向兼容同步。
3. **性能优化与防 OOM（修复 P1）**：
   - 新增 `ListVersionSummaries` 元数据查询（SQL **不查询** `archive_bytes`），`ListPacks` 严禁把 20 MiB 二进制加载进内存。
   - `PackService` 内存缓存改为有界 LRU（默认 128 条 / 256 MiB 字节上限）。

### 2.2 新增 / 升级 HTTP 契约（Hub `/control/v2/bizruntime/*`）
- `GET /control/v2/bizruntime/packs/{packId}/envs`：返回该包下 `test / staging / prod` 全部环境配置（脱敏）与各环境运行版本槽位。
- `PUT /control/v2/bizruntime/packs/{packId}/envs/{envId}`：保存指定环境的域名、白名单、认证模式（OAuth 2.1 或自定义 Header/密钥）与环境变量；`prod` 硬拒 `allow_private_net=true` 与任何明文 `manual_token`。
- `POST /control/v2/bizruntime/packs/{packId}/envs/{envId}/deploy`：发布指定版本到指定环境；强制 SemVer 门禁（`prod` 禁 prerelease），自动跑 `bizpack.Diff()`，存在 `Breaking=true` 且未确认时返回 `409 BREAKING_CHANGE_CONFIRM_REQUIRED` 附详细变更清单。
- `POST /control/v2/bizruntime/packs/{packId}/envs/{envId}/rollback`：将该环境一键回滚至 `prev_version`。
- `POST /control/v2/bizruntime/packs/upload`：支持可选 `target_env`（禁 `local`）、`auto_deploy=true`（仅允许 `test`/`staging`，`prod` 强制 `403 PROD_AUTO_DEPLOY_FORBIDDEN`）、`release_notes`。

---

## 3. Phase 1 BDD 验收场景（Given / When / Then）

1. **BDD-01（OOM 防护：列表查询零二进制加载）**
   - `Given` 租户已上传多个包含大体积 `archive_bytes` 的 `.fdepack` 版本
   - `When` 调用 `PackService.ListPacks`
   - `Then` 仅执行 `ListVersionSummaries`（不读取 `archive_bytes`），且返回完整版本摘要与各环境状态；LRU 缓存在超出容量上限时自动淘汰最久未用项。
2. **BDD-02（SemVer 与非生产版禁上生产）**
   - `Given` 已上传 `v1.1.0-beta.1` 非生产版本
   - `When` 开发者将其部署到 `test` 环境
   - `Then` 返回 `200` 且 `test` 指针切换为 `v1.1.0-beta.1`；但尝试部署或转正到 `prod` 环境时返回 `400 prerelease_forbidden_in_prod`。
3. **BDD-03（Breaking Change 强制确认门禁）**
   - `Given` `prod` 当前运行 `v1.0.0`，新版本 `v2.0.0` 删除了一个操作（`bizpack.Diff()` 检出 `breaking=true`）
   - `When` 管理员未传 `confirm_breaking: true` 直接部署到 `prod`
   - `Then` 返回 `409 breaking_change_confirm_required` 并携带 `breaking_changes`；管理员确认后传入 `confirm_breaking: true` 方可成功发布。
4. **BDD-04（P0 SSRF 防护与多环境隔离）**
   - `Given` 租户管理员尝试在 `prod` 环境保存 `base_url: http://169.254.169.254` 或传 `allow_private_net: true`
   - `When` 调用 `PUT /control/v2/bizruntime/packs/{packId}/envs/prod`
   - `Then` 服务端硬拒绝返回 `400`，且 `test` 与 `prod` 的 `base_url` / OAuth / 密钥完全隔离互不覆盖。
5. **BDD-05（Studio 上传防呆与 `test` 自动部署）**
   - `Given` Studio 开发者上传签名包
   - `When` 传入 `target_env=local` → 返回 `400`；传入 `target_env=prod&auto_deploy=true` → 返回 `403`；传入 `target_env=test&auto_deploy=true` → 入库并自动把 `test` 环境指向新版本。
6. **BDD-06（Hub「业务包详情」跟着包走 + 自定义鉴权模式）**
   - `Given` 企业管理员打开 Hub「业务包与灰度」页面并点开某业务包详情抽屉
   - `When` 切换 `test / staging / prod` 环境并选择「OAuth 2.1」或「企业密钥 / 自定义 Header（如 `x-c3-token`）」保存
   - `Then` 密钥仅存密文不回显，各环境独立展示当前版本与发布/回滚操作，左侧菜单不再暴露割裂的独立 OAuth 页面。
7. **BDD-07（Studio 3 步极简发布流）**
   - `Given` 开发者在 Studio 打开「发布」弹窗且已登录 Hub
   - `When` 弹窗自动完成预检、AI/默认值填充版本与 Release Notes、选择非本地目标环境点击上传
   - `Then` 无需手贴 Bearer Token（自动复用 `StudioAuthClient`），真实携带 `target_env`、`auto_deploy`、`release_notes`，无硬编码 `kp.test` 地址。
