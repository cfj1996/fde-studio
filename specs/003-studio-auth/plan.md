# Implementation Plan: FDE Studio 账号登录与双模式认证体系（003-studio-auth）

**Branch**: `003-studio-auth` | **Date**: 2026-12-28 | **Spec**: [spec.md](./spec.md)

## Technical Context
- **Frontend**: `studio/`（React 19 + TypeScript + Vite 6 + Vitest + `@testing-library/react`）
- **Backend API**: 复用 `hub/` 已有的 `/api/v1/auth/login`、`POST /api/v1/auth/refresh`、`POST /api/v1/auth/logout`（已支持 `X-Client-Type: desktop` 在响应体返回 `refresh_token`）
- **Security**: Access Token 仅驻留内存；Refresh Token 通过 `CredentialStore` 接口管理（默认内存实现，预留 Tauri OS Keychain 适配），**严禁写入 `localStorage`**。

## Architecture & Affected Files
```text
studio/src/
├── auth/
│   └── studioAuth.ts              # 登录/令牌直连/刷新/登出/角色校验/401自动重试/CredentialStore
├── components/shell/
│   ├── StudioAuthModal.tsx        # 双模式登录弹窗（账号密码 / 开发者令牌直连）
│   ├── GlobalHeader.tsx           # 右侧展示登录身份徽章 + 登录/登出入口
│   ├── ProjectLauncher.tsx        # Hub 卡片增加「账号登录」快捷按钮
│   └── WorkbenchShell.tsx         # 透传 authSession / onOpenAuth / onLogout
├── App.tsx                        # 统一维护 StudioAuthSession，自动将 bearer token 注入 hubConfig
└── __tests__/
    └── studioAuth.test.tsx        # 单元 + 组件测试（覆盖全部验收场景）
```
