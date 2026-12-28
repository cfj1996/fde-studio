# Tasks: 003-studio-auth（FDE Studio 账号登录与双模式认证体系）

- [x] T001 落盘 Spec Kit 文档（`spec.md` / `checklists/requirements.md` / `plan.md` / `contracts/studio-auth-api.md` / `tasks.md`）
- [x] T002 [P] 编写失败测试 `studio/src/__tests__/studioAuth.test.tsx`（密码登录、免填租户、多租户 409、非研发角色拦截、令牌直连、401 自动 refresh、登出清零）
- [x] T003 实现 `studio/src/auth/studioAuth.ts`（`CredentialStore`、`loginWithPassword`、`connectWithToken`、`refreshSession`、`logout`、`authFetch`）
- [x] T004 实现 `studio/src/components/shell/StudioAuthModal.tsx`（账号密码登录 / 开发者令牌直连 双模式弹窗）
- [x] T005 接入 `GlobalHeader.tsx`、`ProjectLauncher.tsx`、`WorkbenchShell.tsx` 与 `App.tsx`（身份徽章、登录/登出按钮、token 自动注入）
- [x] T006 运行 `cd studio && npx vitest run src/__tests__/studioAuth.test.tsx && npm run build` 确认全绿（既有 4 个历史测试文件仍为 en-US 文案断言，与默认中文语言包不一致）
