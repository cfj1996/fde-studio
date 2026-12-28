# Feature Specification: FDE Studio 账号登录与双模式认证体系

**Feature Branch**: `003-studio-auth`

**Created**: 2026-12-28

**Status**: Draft

**Input**: User description: "studio 账号登录 体系呢？在这个版本全部对齐"

## User Scenarios & Testing *(mandatory)*

### User Story 1 - 账号密码登录与角色准入校验 (Priority: P1)

作为企业内的 FDE 开发者或企业主管理员，我希望在 FDE Studio 中直接输入中台地址、邮箱（租户标识可选）和密码登录，登录后自动将凭证用于目录同步与能力包提交审核，不再需要手动去管理台申请并粘贴长令牌。

**Why this priority**: 这是将 Studio 纳入统一用户体系的核心入口，消除手填令牌的繁琐与泄露风险。

**Independent Test**: 在 Studio 启动页或顶部身份栏点击登录 → 输入中台地址、邮箱与密码 → 验证成功进入已登录状态并展示姓名/邮箱、租户与角色；普通业务员工或审计员登录时被拒绝并提示无研发台权限。

**Acceptance Scenarios**:

1. **Given** 用户为活跃的 `fde_developer` 或 `tenant_admin`，**When** 在 Studio 登录弹窗提交正确的 Hub 地址、邮箱与密码（唯一邮箱可免填租户 ID），**Then** 登录成功、展示当前账号信息（姓名/邮箱、租户、角色），后续「同步 Hub 目录」与「提交审核」自动携带实时访问凭证。
2. **Given** 用户邮箱归属多个企业租户且未填写租户 ID，**When** 提交登录，**Then** 系统提示输入企业租户 ID，并自动展开/高亮租户 ID 输入框。
3. **Given** 用户角色为 `member`、`operator` 或 `auditor`（无 Studio 研发权限），**When** 提交登录，**Then** 系统拒绝建立 Studio 登录态并给出明确提示「仅限 FDE 开发者或企业主管理员使用」。
4. **Given** 账号已禁用或密码错误，**When** 提交登录，**Then** 展示清晰错误提示，不保存任何凭证。

---

### User Story 2 - 开发者令牌直连兼容（CI / 离线 / 无密码场景） (Priority: P1)

作为使用 CI 或受限环境的研发人员，我希望继续保留使用 `fdetok_*` 开发者令牌直连 Hub 的能力，作为账号密码登录的并列模式。

**Why this priority**: 保持与既有 `ProjectLauncher` 及自动化提交工作流的完全向后兼容。

**Independent Test**: 在登录弹窗切换到「开发者令牌直连」模式 → 输入 Hub 地址与令牌 → 验证顶部状态切换为「令牌直连」并可正常同步与提交。

**Acceptance Scenarios**:

1. **Given** 用户切换到「开发者令牌直连」模式，**When** 填入有效 Hub 地址与令牌并连接，**Then** Studio 进入令牌直连态，并在界面明确标注当前认证模式为令牌直连。

---

### User Story 3 - 无感续期、退出登录与纯本地离线模式 (Priority: P2)

作为开发者，我希望 Studio 在访问凭证过期时自动续期而不打断开发；点击退出登录后立即撤销服务端会话并清除本地凭证；同时不强制联网登录也能打开和编辑本地能力包。

**Why this priority**: 保证安全会话闭环的同时不破坏本地离线 authoring 体验。

**Independent Test**: 模拟 401 过期触发自动续期重试成功；模拟刷新失败自动退回未登录状态；点击登出验证清除凭证与调用注销接口；验证未登录状态仍可打开本地模板/能力包。

**Acceptance Scenarios**:

1. **Given** 用户处于账号密码登录态，**When** 发起请求遇到访问凭证过期，**Then** 自动使用刷新凭证续期并重试一次；若续期失败（如账号被禁用或会话被踢），则立即清空登录态并提示重新登录。
2. **Given** 用户点击「退出登录」，**When** 确认，**Then** 调用服务端注销接口、清空内存访问凭证及本地存储刷新凭证，身份栏恢复为「未登录 / 离线」。
3. **Given** 用户未登录任何 Hub，**When** 在启动页选择本地目录或基准模板，**Then** 仍可正常编辑和仿真本地能力包。

---

### Edge Cases

- 禁止将长期刷新凭证写入浏览器 `localStorage`。
- 切换 Hub 地址时应清除上一个 Hub 的登录态，防止凭证跨环境发送。
- 已有 Studio 启动页与工作台测试必须保持全部通过，不破坏既有交互路径。

## Requirements *(mandatory)*

- **FR-001**: Studio MUST 支持「账号密码登录」与「开发者令牌直连」双模式认证。
- **FR-002**: 账号密码登录 MUST 携带桌面端标识向 Hub 申请短期访问凭证与可轮换刷新凭证，且长期凭证禁存 `localStorage`。
- **FR-003**: Studio MUST 校验证书/身份角色仅限 `fde_developer` 与 `tenant_admin` 登录使用。
- **FR-004**: Studio MUST 支持访问凭证过期时自动续期并重试一次，并在登出或续期失败时彻底清除登录态。
- **FR-005**: Studio 顶部导航栏 MUST 清晰展示当前登录身份（或令牌直连/离线状态）并提供登录/切换/登出入口。
- **FR-006**: Studio MUST 允许在未登录状态下继续离线打开、编辑与本地仿真能力包。

## Success Criteria *(mandatory)*

- **SC-001**: 开发者可通过「邮箱 + 密码」在 15 秒内完成 Studio 登录并自动对接 Hub 目录同步与提交。
- **SC-002**: `member` / `auditor` / `operator` 角色 100% 被阻断登录 Studio。
- **SC-003**: 登出或账号被中台禁用后，旧访问凭证 100% 失效且本地登录态被清除。
- **SC-004**: `studio` 全量现有与新增测试及生产构建 100% 通过。

## Assumptions

- 桌面端 OS Keychain 原生 Rust 绑定在后续 Tauri 打包阶段可替换 `CredentialStore` 适配层，本版本先提供安全内存实现与可插拔适配器（绝不落盘到 `localStorage`）。
