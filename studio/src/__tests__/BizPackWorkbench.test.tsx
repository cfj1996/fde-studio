import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { BizPackWorkbenchPage } from '../bizpack/BizPackWorkbenchPage';
import { createBizPackStudioClient } from '../bizpack/bizPackStudioClient';
import { App } from '../App';

async function openKpMallWorkspace(user: ReturnType<typeof userEvent.setup>) {
  render(<BizPackWorkbenchPage />);
  const card = await screen.findByTestId('bizpack-project-card-kp-mall');
  await user.click(within(card).getByRole('button', { name: '进入工作台' }));
  await screen.findByRole('heading', { name: /商品/ });
}

describe('FDE Studio Unified Workbench (S1-S7)', () => {
  it('S1: displays project home metrics, requires local env on creation, and opens left-AI right-workbench layout', async () => {
    const user = userEvent.setup();
    render(<BizPackWorkbenchPage />);

    const kpCard = await screen.findByTestId('bizpack-project-card-kp-mall');
    expect(kpCard).toHaveTextContent('线上版本 v0.9.0');
    expect(kpCard).toHaveTextContent('已接入 1/2');
    expect(kpCard).toHaveTextContent('待决冲突 1');
    expect(kpCard).toHaveTextContent('源码失效/漂移 1');

    await user.click(screen.getByRole('button', { name: '+ 新建项目' }));
    const dialog = screen.getByRole('dialog', { name: '新建 BizPack 项目' });

    await user.type(within(dialog).getByLabelText('项目名称'), 'KP 商城 · 订单管理');
    await user.type(within(dialog).getByLabelText('Git 包源码目录'), '/Users/dev/packs/kp-order');
    // Missing required local environment URL -> blocked
    await user.click(within(dialog).getByRole('button', { name: /创建空白 FDE Pack/ }));
    expect(within(dialog).getByRole('alert')).toHaveTextContent('创建项目必须填写合法的本地环境地址');

    await user.type(within(dialog).getByLabelText(/本地环境 Base URL/), 'http://127.0.0.1:18080');
    await user.click(within(dialog).getByRole('button', { name: /创建空白 FDE Pack/ }));

    expect(await screen.findByTestId('studio-left-right-layout')).toBeInTheDocument();
    expect(screen.getByTestId('ai-empty-guide')).toBeInTheDocument();
    expect(screen.getByTestId('right-empty-blueprint')).toBeInTheDocument();
  });

  it('S2: manages multiple environments, KV env vars (ctx.key insertion), and encrypted vault tokens without echoing plaintext', async () => {
    const user = userEvent.setup();
    await openKpMallWorkspace(user);

    await user.click(screen.getByRole('button', { name: /本地环境/ }));
    const dialog = screen.getByRole('dialog', { name: '本地测试环境覆盖' });
    expect(dialog).toHaveTextContent('仅存入加密密钥库，不写 .fde-local.json，不进包');

    // Configure custom Connector auth_binding (x-c3-token, no prefix) & add KV env variable
    await user.clear(within(dialog).getByLabelText('鉴权头或字段名'));
    await user.type(within(dialog).getByLabelText('鉴权头或字段名'), 'x-c3-token');
    await user.clear(within(dialog).getByLabelText('鉴权前缀'));
    await user.click(within(dialog).getByRole('button', { name: '+ shop_id' }));
    await user.clear(within(dialog).getByLabelText('测试环境 Base URL'));
    await user.type(within(dialog).getByLabelText('测试环境 Base URL'), 'http://127.0.0.1:18080');
    await user.type(within(dialog).getByLabelText(/本地测试令牌/), 'kp-super-secret-token-999');
    await user.click(within(dialog).getByRole('button', { name: '保存本地覆盖配置' }));

    await waitFor(() => {
      expect(screen.queryByRole('dialog', { name: '本地测试环境覆盖' })).toBeNull();
    });
    expect(screen.getByRole('button', { name: /钥匙串已托管/ })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('kp-super-secret-token-999');
    // env.shop_id chip is now available in Left AI Chat for one-click insertion
    expect(screen.getByRole('button', { name: 'env.shop_id' })).toBeInTheDocument();

    // Reopen modal: shows hasToken badge, never echoes plaintext, preserves custom x-c3-token binding
    await user.click(screen.getByRole('button', { name: /钥匙串已托管/ }));
    const reopened = screen.getByRole('dialog', { name: '本地测试环境覆盖' });
    expect((within(reopened).getByLabelText('鉴权头或字段名') as HTMLInputElement).value).toBe('x-c3-token');
    expect(within(reopened).getByTestId('local-env-token-status')).toHaveTextContent('钥匙串已托管令牌（密文不可回显）');
    expect((within(reopened).getByLabelText(/本地测试令牌/) as HTMLInputElement).value).toBe('');

    await user.click(within(reopened).getByRole('button', { name: '+ 添加环境' }));
    const addForm = within(reopened).getByRole('form', { name: '新增环境表单' });
    await user.type(within(addForm).getByLabelText('环境名称'), '线上生产环境');
    await user.type(within(addForm).getByLabelText('业务系统 Base URL'), 'https://api.kp.prod');
    await user.click(within(addForm).getByRole('button', { name: '确认添加环境' }));
    expect(await within(reopened).findByRole('tab', { name: /线上生产环境/ })).toBeInTheDocument();
  });

  it('S3: supports zero-AI route import, out_of_scope fallback, curl import stripping auth headers, and manual field add', async () => {
    const user = userEvent.setup();
    await openKpMallWorkspace(user);

    // Scope tree out_of_scope fallback declaration
    const materialScope = screen.getByTestId('scope-item-material_lib');
    expect(within(materialScope).getByLabelText('素材库 替代声明')).toHaveValue('本期直接上传');

    // Route import into scope tree
    await user.click(screen.getByRole('button', { name: '导入路由' }));
    await user.click(screen.getByRole('button', { name: '解析并写入菜单树' }));
    expect(await screen.findByTestId('scope-item-order_mgmt')).toBeInTheDocument();

    // Import curl with sensitive auth headers -> strips Authorization & x-c3-token
    await user.click(screen.getByRole('button', { name: '手动 / OpenAPI / HAR / curl' }));
    const modal = screen.getByRole('dialog', { name: '导入接口与操作' });
    await user.click(within(modal).getByRole('tab', { name: 'HAR / curl' }));
    await user.type(
      within(modal).getByRole('textbox'),
      'curl -X POST https://api.kp.test/admin/product/shelf -H "Authorization: Bearer leak-me" -H "x-c3-token: c3-secret"',
    );
    await user.click(within(modal).getByRole('button', { name: '确定性解析预览' }));

    const alert = await within(modal).findByRole('alert');
    expect(alert).toHaveTextContent('Authorization');
    expect(alert).toHaveTextContent('x-c3-token');
    expect(alert.textContent).not.toContain('leak-me');
    expect(alert.textContent).not.toContain('c3-secret');

    await user.click(within(modal).getByRole('button', { name: /写入 operations \/ requests/ }));
    await user.click(screen.getByRole('tab', { name: /操作与规则/ }));
    const importedOpCard = await screen.findByTestId('op-card-op.admin_product_shelf');
    expect(importedOpCard).toHaveTextContent('op.admin_product_shelf');

    // Manual field addition
    await user.click(screen.getByRole('tab', { name: '字段与映射' }));
    await user.click(screen.getByRole('button', { name: '+ 手动新增字段' }));
    await user.type(screen.getByPlaceholderText(/字段名/), 'subtitle');
    await user.type(screen.getByPlaceholderText(/中文标题/), '商品副标题');
    await user.click(screen.getByRole('button', { name: '保存字段' }));
    expect(await screen.findByText('商品副标题')).toBeInTheDocument();
  });

  it('S4 & S5: blocks publish on open conflict, resolves conflict, runs rescan/validate/test/OAuth 6/6, builds signed .fdepack and uploads to Hub', async () => {
    const user = userEvent.setup();
    await openKpMallWorkspace(user);

    // Open publish modal while conflict is unresolved -> blocked
    await user.click(screen.getByRole('button', { name: /校验与发布/ }));
    const blockedModal = screen.getByRole('dialog', { name: '校验、重扫与发布' });
    expect(within(blockedModal).getByTestId('publish-conflict-blocker')).toHaveTextContent('发布已阻断：存在 1 条未裁决');
    expect(within(blockedModal).getByRole('button', { name: '签发签名 .fdepack' })).toBeDisabled();

    // Jump to conflict panel and resolve conflict
    await user.click(within(blockedModal).getByRole('button', { name: '前往裁决冲突' }));
    const conflictCard = await screen.findByTestId('conflict-mall.conflict.level_price_floor');
    expect(conflictCard).toHaveTextContent('等级价 <= 原价');
    expect(conflictCard).toHaveTextContent('等级价 >= 成本价');
    await user.click(within(conflictCard).getByRole('button', { name: '代码为准' }));

    await waitFor(() => {
      expect(screen.getByRole('tab', { name: '待决冲突 ✓' })).toBeInTheDocument();
    });

    // Reopen publish modal -> conflict cleared -> run rescan + validate + tests + OAuth 6/6 + build + upload
    await user.click(screen.getByRole('button', { name: /校验与发布 ✓/ }));
    const modal = screen.getByRole('dialog', { name: '校验、重扫与发布' });
    expect(within(modal).queryByTestId('publish-conflict-blocker')).toBeNull();

    await user.click(within(modal).getByRole('button', { name: '触发源码重扫' }));
    expect(await within(modal).findByTestId('publish-rescan-result')).toHaveTextContent('受影响对象：mall.product');
    expect(within(modal).getByTestId('publish-rescan-result')).toHaveTextContent('mall.product.set_level_price');

    await user.click(within(modal).getByRole('button', { name: '静态校验' }));
    expect(await within(modal).findByTestId('publish-validate-result')).toHaveTextContent('可发布 ✓');

    await user.click(within(modal).getByRole('button', { name: '运行离线/在线实测' }));
    expect(await within(modal).findByTestId('publish-test-result')).toHaveTextContent('全部通过 ✓');

    await user.click(within(modal).getByRole('button', { name: 'OAuth 2.1 六项自检' }));
    expect(await within(modal).findByTestId('publish-oauth-result')).toHaveTextContent('6/6 通过');

    await user.click(within(modal).getByRole('button', { name: '签发签名 .fdepack' }));
    const packResult = await within(modal).findByTestId('publish-pack-result');
    expect(packResult).toHaveTextContent('kp-mall-1.0.0.fdepack');
    expect(packResult).toHaveTextContent('mall.product.set_level_price');

    // Local environment option MUST be disabled for publishing
    const envSelect = within(packResult).getByTestId('publish-env-select') as HTMLSelectElement;
    const localOpt = Array.from(envSelect.options).find((o) => o.value === 'env_local');
    expect(localOpt?.disabled).toBe(true);

    await user.click(within(packResult).getByRole('button', { name: '一键上传至 Hub' }));
    expect(await within(packResult).findByTestId('publish-upload-result')).toHaveTextContent('已签发并上传至');
  });

  it('S6: Dev Assistant supports @ material mention and per-item accept/reject diff without silent overwrite', async () => {
    const user = userEvent.setup();
    await openKpMallWorkspace(user);

    // Mention @kp-backend and request suggestion -> creates pending diff only
    await user.click(screen.getByRole('button', { name: '@kp-backend' }));
    const promptBox = screen.getByPlaceholderText(/参考 @kp-backend/);
    expect((promptBox as HTMLTextAreaElement).value).toContain('@kp-backend');
    await user.type(promptBox, '核对库存上限校验');
    await user.click(screen.getByRole('button', { name: '生成建议 Diff' }));
    expect(await screen.findByText(/AI 建议：@kp-backend/)).toBeInTheDocument();

    // Reject brand_name field proposal, accept SVIP rule proposal
    const rejectCard = screen.getByTestId('proposal-prop_brand_field');
    await user.click(within(rejectCard).getByRole('button', { name: '驳回' }));
    expect(rejectCard).toHaveTextContent('已驳回');

    const acceptCard = screen.getByTestId('proposal-prop_svip_rule');
    await user.click(within(acceptCard).getByRole('button', { name: '接受' }));
    expect(acceptCard).toHaveTextContent('已接受');

    // Verify accepted rule was applied while rejected field was NOT silently written
    expect(screen.queryByText('品牌名称')).toBeNull();
    await user.click(screen.getByRole('tab', { name: /操作与规则/ }));
    const levelOpCard = await screen.findByTestId('op-card-mall.product.set_level_price');
    expect(levelOpCard).toHaveTextContent('SVIP 价不能高于 VIP 价');
  });

  it('S7: Ops Simulator runs inline in right tab with A2UI form, diff confirm card, trace steps, and mandatory human confirm', async () => {
    const user = userEvent.setup();
    await openKpMallWorkspace(user);

    await user.click(screen.getByRole('tab', { name: '试跑验证' }));

    // Scenario 1: level price update -> confirm card shown, no execution before human click
    await user.click(screen.getByRole('button', { name: '场景 1：补齐等级价' }));
    expect(await screen.findByTestId('sim-confirm-card')).toHaveTextContent('确认更新商品等级价');
    expect(screen.queryByTestId('sim-execution-report')).toBeNull();
    expect(screen.getByLabelText('引擎执行轨迹')).toHaveTextContent('权限裁剪');
    expect(screen.getByLabelText('引擎执行轨迹')).toHaveTextContent('规则求值');

    // Scenario 2: create product + level price composed A2UI form
    await user.click(screen.getByRole('button', { name: '场景 2：创建商品并带等级价' }));
    const a2ui = await screen.findByTestId('sim-a2ui-form');
    expect(a2ui).toHaveTextContent('商品基本信息');
    expect(a2ui).toHaveTextContent('会员等级价格');

    // Human clicks 确认保存 -> executes HTTP & readback verification
    await user.click(screen.getByRole('button', { name: '确认保存' }));
    const execReport = await screen.findByTestId('sim-execution-report');
    expect(execReport).toHaveTextContent('提交成功');
    expect(execReport).toHaveTextContent('回读校验 ✓');
    expect(screen.getByLabelText('引擎执行轨迹')).toHaveTextContent('写后回读断言');
  });

  it('boots directly into unified FDE Studio with Company KB, FlowLang editor, and Go studioserver bridge', async () => {
    const user = userEvent.setup();
    render(<App />);

    // Unified FDE Studio is the sole default landing (no legacy switcher)
    expect(await screen.findByTestId('bizpack-workbench-page')).toBeInTheDocument();
    expect(screen.queryByText('返回传统控制台')).toBeNull();

    // Switch to Company Knowledge Base and back
    await user.click(screen.getByRole('button', { name: '公司知识库' }));
    expect(await screen.findByTestId('studio-global-kb-shell')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '返回业务工作台' }));
    expect(await screen.findByTestId('bizpack-workbench-page')).toBeInTheDocument();

    // Open project and switch to FlowLang editor pane -> run static check & ExecutionPlan
    const card = await screen.findByTestId('bizpack-project-card-kp-mall');
    await user.click(within(card).getByRole('button', { name: '进入工作台' }));
    await user.click(await screen.findByRole('tab', { name: 'FlowLang 编排' }));
    expect(await screen.findByTestId('flowlang-editor-pane')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '静态校验与执行计划' }));
    const compileRes = await screen.findByTestId('flowlang-compile-result');
    expect(compileRes).toHaveTextContent('编译通过');
    expect(compileRes).toHaveTextContent('orders_with_store');

    // Verify Tauri + Go studioserver bridge token/baseUrl sync and engine.* normalization
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        session_id: 'go-sim-1',
        reply: '请确认提交',
        a2ui_form: { draft_id: 'd1', preferred_surface: 'side_panel', sections: [{ aspect: 'basic', title: '基础信息', fields: [{ name: 'name', label: '商品名称' }] }] },
        confirm: { confirm_token: 'tok-go', summary_title: '确认创建商品', rows: [{ field: 'price', label: '原价', before: '-', after: '129.00' }] },
        execution_report: { status: 'completed', steps: [{ aspect: 'basic', op_id: 'mall.product.create_basic', status: 'succeeded', readback_verified: true }] },
        trace: [{ stage: 'permission_prune', status: 'ok', summary: 'ok' }],
      }),
    });
    const tauriInvoke = vi.fn().mockResolvedValue({ baseUrl: 'http://127.0.0.1:18080', contextDefaults: {}, hasToken: true });
    const client = createBizPackStudioClient({ studioServerUrl: 'http://127.0.0.1:8095', tauriInvoke, fetchImpl: fetchMock as unknown as typeof fetch });

    await client.setLocalEnv('/tmp/kp', 'http://127.0.0.1:18080', {}, 'ephemeral-tok');
    const sim = await client.simulateTurn({ pack_dir: '/tmp/kp', message: '创建商品' });

    expect(fetchMock).toHaveBeenCalledWith(
      'http://127.0.0.1:8095/studio/v2/simulate/turn',
      expect.objectContaining({
        headers: expect.objectContaining({ 'X-Studio-Local-Token': 'ephemeral-tok' }),
      }),
    );
    expect(sim.a2ui_form?.sections[0].fields).toEqual(['商品名称']);
    expect(sim.confirm?.title).toBe('确认创建商品');
    expect(sim.confirm?.diffs[0]).toEqual({ field: '原价 (price)', before: '-', after: '129.00' });
    expect(sim.execution_report?.status).toBe('succeeded');
    expect(sim.execution_report?.readback_ok).toBe(true);
  });

  it('falls back to built-in demo workspace in Tauri when virtual kp-mall path is absent on disk, and surfaces real workspace errors', async () => {
    const user = userEvent.setup();
    const missingDemoInvoke = vi.fn().mockRejectedValue('Failed to read pack.yaml: No such file or directory (os error 2)');
    const demoClient = createBizPackStudioClient({ tauriInvoke: missingDemoInvoke });

    const { unmount } = render(<BizPackWorkbenchPage client={demoClient} />);
    const card = await screen.findByTestId('bizpack-project-card-kp-mall');
    await user.click(within(card).getByRole('button', { name: '进入工作台' }));
    expect(await screen.findByRole('button', { name: '← 项目列表' })).toBeInTheDocument();
    expect(missingDemoInvoke).toHaveBeenCalledWith('bizpack_load_workspace', { packDir: '/workspace/packs/kp-mall' });
    unmount();

    // Non-demo real path failure must NOT be silently swallowed — must render an alert
    const failingInvoke = vi.fn(async (cmd: string, args?: Record<string, unknown>) => {
      if (cmd === 'bizpack_create_project') {
        return {
          id: 'broken-pack',
          name: '损坏项目',
          packDir: String(args?.packDir ?? '/tmp/broken'),
          version: '0.1.0',
          currentProdVersion: '',
          inScopeCount: 0,
          totalScopeCount: 0,
          unresolvedConflicts: 0,
          driftedCount: 0,
          updatedAt: '2026-12-31T00:00:00Z',
        };
      }
      if (cmd === 'bizpack_set_local_env') {
        return { baseUrl: 'http://127.0.0.1:18080', contextDefaults: {}, hasToken: false };
      }
      throw new Error('Invalid pack.yaml: unexpected EOF');
    });
    const failingClient = createBizPackStudioClient({
      tauriInvoke: (<T,>(cmd: string, args?: Record<string, unknown>) => failingInvoke(cmd, args) as Promise<T>),
    });

    render(<BizPackWorkbenchPage client={failingClient} />);
    await user.click(screen.getByRole('button', { name: '+ 新建项目' }));
    const dialog = screen.getByRole('dialog', { name: '新建 BizPack 项目' });
    await user.type(within(dialog).getByLabelText('项目名称'), '损坏项目');
    await user.type(within(dialog).getByLabelText('Git 包源码目录'), '/tmp/broken');
    await user.type(within(dialog).getByLabelText(/本地环境 Base URL/), 'http://127.0.0.1:18080');
    await user.click(within(dialog).getByRole('button', { name: /创建空白 FDE Pack/ }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Invalid pack.yaml: unexpected EOF');
    const brokenCard = await screen.findByTestId('bizpack-project-card-broken-pack');
    await user.click(within(brokenCard).getByRole('button', { name: '进入工作台' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('打开工作台失败：Invalid pack.yaml: unexpected EOF');
  });

  it('hard-blocks publishing to local environment both programmatically and in UI', async () => {
    const client = createBizPackStudioClient({ seedDemo: false, persistProjects: false });
    await expect(
      client.uploadToHub('http://127.0.0.1:8090', 'tok', 'YWJj', {
        id: 'env_local', name: '本地环境', kind: 'local', baseUrl: 'http://127.0.0.1:18080', contextDefaults: {}, hasToken: false,
      }),
    ).rejects.toThrow('本地环境禁止发布');
  });

  it('routes Left AI Agent through Hub unified gateway (/control/v1/llm/chat) and executes env, env-var, and MCP action cards', async () => {
    const user = userEvent.setup();
    window.localStorage.clear();
    const authFetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        choices: [{
          message: {
            content: JSON.stringify({
              reply: '已为你准备好预发环境、环境变量和 MCP 服务配置，请确认执行。',
              actions: [
                {
                  kind: 'upsert_environment',
                  title: '新增预发环境',
                  summary: '地址 https://stg.kp.test · 自定义头 x-c3-token',
                  payload: { name: '预发环境2', kind: 'staging', baseUrl: 'https://stg.kp.test', authHeader: 'x-c3-token', token: 'must-be-stripped' },
                },
                {
                  kind: 'set_env_vars',
                  title: '写入环境变量 env.region',
                  summary: '写入 region=cn-east',
                  payload: { envName: '本地环境', vars: { region: 'cn-east' } },
                },
                {
                  kind: 'upsert_mcp_server',
                  title: '配置 MCP 服务 kp-docs',
                  summary: '接入 http://127.0.0.1:8090/mcp',
                  payload: { name: 'kp-docs', transport: 'http', endpoint: 'http://127.0.0.1:8090/mcp' },
                },
              ],
            }),
          },
        }],
      }),
    });

    render(
      <BizPackWorkbenchPage
        authClient={{ authFetch } as unknown as import('../auth/studioAuth').StudioAuthClient}
        isHubAuthenticated
      />,
    );
    const card = await screen.findByTestId('bizpack-project-card-kp-mall');
    await user.click(within(card).getByRole('button', { name: '进入工作台' }));
    expect(screen.getByTestId('ai-gateway-badge')).toHaveTextContent('统一网关已连');

    const promptBox = screen.getByLabelText('向 AI 接入助手输入指令');
    await user.type(promptBox, '帮我新增预发环境、写入 region=cn-east 并配置 MCP');
    await user.click(screen.getByRole('button', { name: '生成建议 Diff' }));

    expect(authFetch).toHaveBeenCalledWith(
      '/control/v1/llm/chat',
      expect.objectContaining({ method: 'POST' }),
    );
    const envAction = await screen.findByTestId('ai-action-upsert_environment');
    const varsAction = await screen.findByTestId('ai-action-set_env_vars');
    const mcpAction = await screen.findByTestId('ai-action-upsert_mcp_server');

    await user.click(within(envAction).getByRole('button', { name: '确认执行' }));
    await user.click(within(varsAction).getByRole('button', { name: '确认执行' }));
    await user.click(within(mcpAction).getByRole('button', { name: '确认执行' }));

    expect(await screen.findByRole('button', { name: 'env.region' })).toBeInTheDocument();
    expect(screen.getByText('MCP:kp-docs')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('must-be-stripped');
  });

  it('removes KP Mall project from list and persists clean empty project list in Tauri mode', async () => {
    const user = userEvent.setup();
    window.localStorage.clear();

    // 1. Delete built-in KP Mall card from UI -> shows empty state
    const { unmount } = render(<BizPackWorkbenchPage />);
    const kpCard = await screen.findByTestId('bizpack-project-card-kp-mall');
    await user.click(within(kpCard).getByRole('button', { name: '移除' }));
    await waitFor(() => {
      expect(screen.queryByTestId('bizpack-project-card-kp-mall')).toBeNull();
    });
    expect(screen.getByText(/当前暂无/)).toBeInTheDocument();
    unmount();

    // 2. Tauri desktop mode (seedDemo: false, persistProjects: true) starts empty and persists created/deleted projects
    const desktopClient1 = createBizPackStudioClient({ seedDemo: false, persistProjects: true });
    expect(await desktopClient1.listProjects()).toEqual([]);

    await desktopClient1.createProject('新商城项目', '/tmp/new-mall-pack');
    const desktopClient2 = createBizPackStudioClient({ seedDemo: false, persistProjects: true });
    const persisted = await desktopClient2.listProjects();
    expect(persisted).toHaveLength(1);
    expect(persisted[0].name).toBe('新商城项目');
    expect(persisted[0].packDir).toBe('/tmp/new-mall-pack');

    await desktopClient2.deleteProject('/tmp/new-mall-pack');
    const desktopClient3 = createBizPackStudioClient({ seedDemo: false, persistProjects: true });
    expect(await desktopClient3.listProjects()).toEqual([]);
  });
});
