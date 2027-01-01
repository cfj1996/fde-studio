import { beforeEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {
  compileFlowLangSpec,
  completeFlowLang,
  dryRunFlowLang,
  evalFlowLangExpression,
  formatFlowLangSource,
  importFlowLangAPI,
  listFlowLangFiles,
  resetDemoFlowLangStore,
  saveFlowLangFile,
} from '../bizpack/flowLangClient';
import { FlowLangDagView } from '../bizpack/components/FlowLangDagView';
import { FlowLangDryRunPanel } from '../bizpack/components/FlowLangDryRunPanel';
import { FlowLangEditorPane } from '../bizpack/components/FlowLangEditorPane';
import { PublishAndRescanModal } from '../bizpack/components/PublishAndRescanModal';
import {
  CapabilityStubError,
  fetchHubContractStub,
  previewHubCapability,
} from '../bizpack/client/capabilityStubClient';
import { executeStudioAiAction } from '../bizpack/client/studioActionExecutor';
import { createKpMallWorkspaceSnapshot } from '../bizpack/bizPackStudioDemo';
import type {
  CapabilityPackageStub,
  FlowLangExecutionPlan,
  FlowLangModuleConfig,
  FlowLangPlanCall,
} from '../bizpack/flowLangTypes';
import type { ProjectEnvironmentProfile } from '../bizpack/bizPackStudioTypes';

describe('Wave 2: FlowLang Online IDE, SVG DAG, Mock Dry-Run, AI Diff & Hub Release Approval', () => {
  beforeEach(() => {
    resetDemoFlowLangStore();
  });

  it('parses exact Go PlanCall[][] stages, eval type field, and surfaces HTTP 5xx without masking behind offline fallback', async () => {
    const goStages: FlowLangPlanCall[][] = [
      [
        {
          node_id: 'orders',
          kind: 'fetch',
          endpoint_id: 'mall.orders.list',
          protocol: 'http',
          effect: 'read',
          worst_case_calls: 1,
          concurrency: 1,
        },
        {
          node_id: 'coupons',
          kind: 'fetch',
          endpoint_id: 'mall.coupons.list',
          protocol: 'http',
          effect: 'read',
          worst_case_calls: 1,
          concurrency: 1,
          degradable: true,
        },
      ],
      [
        {
          node_id: 'stores',
          kind: 'fetch',
          endpoint_id: 'mall.stores.batch_get',
          protocol: 'http',
          effect: 'read',
          worst_case_calls: 5,
          concurrency: 4,
        },
      ],
    ];

    const liveFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        version: 'v1',
        ok: true,
        result: {
          digest: 'sha256:live_dag_001',
          plan: {
            flow_name: 'orders_with_store',
            title: '订单与门店聚合',
            stages: goStages,
            worst_case_read_calls: 7,
            worst_case_write_calls: 0,
            has_commit: false,
            sensitive_lineage: [
              { field_path: 'cost_fen', sensitivity: 'confidential', disposition: 'omitted' },
              { field_path: 'store.contact_phone', sensitivity: 'pii', disposition: 'masked' },
            ],
            dependencies: {
              endpoints: ['mall.orders.list', 'mall.coupons.list', 'mall.stores.batch_get'],
              features: ['parallel', 'for_each_batch'],
            },
            ir_digest: 'sha256:live_dag_001',
          },
        },
      }),
    });

    const compiled = await compileFlowLangSpec('apis/mall.api', 'endpoint mall.orders.list {}', 'flows/orders.flow', 'flow orders_with_store {}', undefined, {
      baseUrl: 'http://127.0.0.1:8093',
      fetchImpl: liveFetch as unknown as typeof fetch,
    });

    expect(compiled.ok).toBe(true);
    expect(compiled.mode).toBe('live');
    expect(compiled.plan?.stages).toHaveLength(2);
    expect(compiled.plan?.stages[0]).toHaveLength(2);
    expect(compiled.plan?.stages[1][0].worst_case_calls).toBe(5);

    // Render SVG/column DAG view directly with Go PlanCall[][] plan
    render(<FlowLangDagView plan={compiled.plan as FlowLangExecutionPlan} digest={compiled.digest} />);
    const dag = screen.getByTestId('flowlang-dag-view');
    expect(dag).toHaveTextContent('orders_with_store');
    expect(dag).toHaveTextContent('最坏读调用: 7 次');
    expect(screen.getByTestId('flowlang-dag-stage-0')).toHaveTextContent('并发 ×2');
    expect(screen.getByTestId('flowlang-dag-node-coupons')).toHaveTextContent('可降级');
    expect(screen.getByTestId('flowlang-dag-node-stores')).toHaveTextContent('批次上限 ×5');
    expect(screen.getByTestId('flowlang-taint-lineage')).toHaveTextContent('cost_fen (@confidential)');
    expect(screen.getByTestId('flowlang-taint-lineage')).toHaveTextContent('masked');

    // Eval reads Go's `result.type`
    const evalFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => ({ version: 'v1', ok: true, result: { value: true, type: 'bool' } }),
    });
    const evalRes = await evalFlowLangExpression(`decimal('99.00') <= decimal(price)`, `{"price":"199.00"}`, {
      baseUrl: 'http://127.0.0.1:8093',
      fetchImpl: evalFetch as unknown as typeof fetch,
    });
    expect(evalRes.ok).toBe(true);
    expect(evalRes.mode).toBe('live');
    expect(evalRes.outputType).toBe('bool');

    // HTTP 500 from live backend MUST NOT be silently masked behind offline_fallback
    const errFetch = vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 500,
      json: async () => ({ error: { message: 'compiler internal panic' } }),
    });
    const failed = await compileFlowLangSpec('mall.api', '', 'orders.flow', 'flow broken {}', undefined, {
      baseUrl: 'http://127.0.0.1:8093',
      fetchImpl: errFetch as unknown as typeof fetch,
    });
    expect(failed.ok).toBe(false);
    expect(failed.mode).toBe('live');
    expect(failed.error).toContain('compiler internal panic');
  });

  it('lists and saves real FlowLang files via studioserver HTTP and Tauri invoke, plus format, import_api, complete, and dry_run_flow', async () => {
    const httpFetch = vi.fn(async (url: string, init?: RequestInit) => {
      if (url.includes('/studio/v2/flowlang/files?')) {
        return {
          ok: true,
          json: async () => ({
            pack_dir: '/tmp/pack-a',
            apis: [{ path: 'apis/erp.api', content: 'connector erp { protocol: http }\n' }],
            flows: [{ path: 'flows/sync.flow', content: 'flow sync { return { ok: true } }\n' }],
          }),
        };
      }
      if (url.includes('/studio/v2/flowlang/files/save')) {
        const body = JSON.parse(String(init?.body ?? '{}')) as { path: string; content: string };
        return {
          ok: true,
          json: async () => ({ ok: true, pack_dir: '/tmp/pack-a', path: body.path, bytes: body.content.length }),
        };
      }
      const req = JSON.parse(String(init?.body ?? '{}')) as { method: string };
      if (req.method === 'format') {
        return { ok: true, json: async () => ({ version: 'v1', ok: true, result: { formatted: 'flow formatted {}\n' } }) };
      }
      if (req.method === 'import_api') {
        return {
          ok: true,
          json: async () => ({
            version: 'v1',
            ok: true,
            result: { api_source: 'connector crm { protocol: http }\nendpoint crm.users.list { connector: crm effect: read method: GET path: "/users" output: any }\n', endpoint_count: 1 },
          }),
        };
      }
      if (req.method === 'complete') {
        return {
          ok: true,
          json: async () => ({
            version: 'v1',
            ok: true,
            result: { items: [{ label: 'crm.users.list', kind: 'endpoint', detail: 'GET /users', insert_text: 'crm.users.list' }] },
          }),
        };
      }
      if (req.method === 'dry_run_flow') {
        return {
          ok: true,
          json: async () => ({
            version: 'v1',
            ok: true,
            result: {
              output: [{ id: 'O1', amount_yuan: 19.9 }],
              steps: [
                { stage: 0, call_id: 'orders', endpoint_id: 'mall.orders.list', status: 200, duration_ms: 3, mock_hit: true, output_preview: '[{"id":"O1"}]' },
              ],
            },
          }),
        };
      }
      return { ok: false, status: 404, json: async () => ({ error: 'not found' }) };
    });

    const opts = { baseUrl: 'http://127.0.0.1:8093', fetchImpl: httpFetch as unknown as typeof fetch };

    const files = await listFlowLangFiles('/tmp/pack-a', opts);
    expect(files.source).toBe('http');
    expect(files.apis[0].path).toBe('apis/erp.api');

    const saved = await saveFlowLangFile('/tmp/pack-a', 'flows/sync.flow', 'flow sync { return { ok: true } }\n', opts);
    expect(saved.ok).toBe(true);
    expect(saved.path).toBe('flows/sync.flow');

    const fmt = await formatFlowLangSource('flow   formatted  {}', opts);
    expect(fmt.formatted).toBe('flow formatted {}\n');

    const imp = await importFlowLangAPI('curl', 'curl https://api.example.com/users', 'crm', opts);
    expect(imp.ok).toBe(true);
    expect(imp.endpoint_count).toBe(1);
    expect(imp.api_source).toContain('crm.users.list');

    const comp = await completeFlowLang({ fileKind: 'flow', apiSources: { 'apis/crm.api': imp.api_source }, prefix: 'crm.' }, opts);
    expect(comp.items[0].label).toBe('crm.users.list');

    const dry = await dryRunFlowLang(
      { apiSources: { 'apis/mall.api': '' }, flowName: 'orders.flow', flowSource: 'flow orders {}', inputs: { status: 'paid' }, mocks: { 'mall.orders.list': { status: 200, body: [{ id: 'O1' }] } } },
      opts,
    );
    expect(dry.ok).toBe(true);
    expect(dry.steps[0].mock_hit).toBe(true);
    expect(dry.output).toEqual([{ id: 'O1', amount_yuan: 19.9 }]);

    // Verify Tauri invoke path as well
    const tauriInvoke = vi.fn(async (cmd: string, _args?: Record<string, unknown>) => {
      if (cmd === 'bizpack_list_flowlang_files') {
        return { pack_dir: '/tmp/tauri-pack', apis: [{ path: 'apis/t.api', content: 'connector t { protocol: http }' }], flows: [] };
      }
      return { path: 'apis/t.api', content: 'connector t { protocol: http }' };
    });
    const tauriSnap = await listFlowLangFiles('/tmp/tauri-pack', {
      tauriInvoke: (<T,>(c: string, a?: Record<string, unknown>) => tauriInvoke(c, a) as Promise<T>),
    });
    expect(tauriSnap.source).toBe('tauri');
    expect(tauriInvoke).toHaveBeenCalledWith('bizpack_list_flowlang_files', { packDir: '/tmp/tauri-pack' });
  });

  it('supports FlowLangEditorPane file create/save, inline curl import, Mock Dry-Run UI, and AI propose_flowlang_diff action', async () => {
    const user = userEvent.setup();
    render(<FlowLangEditorPane packDir="/tmp/demo-ide" packTitle="KP 商城" envKeys={['shop_id']} />);

    expect(await screen.findByTestId('flowlang-editor-pane')).toBeInTheDocument();
    expect(screen.getByLabelText('FlowLang API 契约源码')).toBeInTheDocument();
    expect(screen.getByLabelText('FlowLang 编排源码')).toBeInTheDocument();

    // Create a new .flow file and save it
    await user.click(screen.getByRole('button', { name: '+ 新建 .flow' }));
    await user.type(screen.getByLabelText('新建 Flow 文件名'), 'refund_guard');
    await user.click(screen.getByRole('button', { name: '创建' }));
    await user.click(screen.getByLabelText('保存 Flow 文件'));
    expect(await screen.findByTestId('flowlang-status-banner')).toHaveTextContent('已保存 flows/refund_guard.flow');

    // Inline OpenAPI / HAR / curl -> .api import
    await user.click(screen.getByRole('button', { name: '导入 OpenAPI / HAR / curl → .api' }));
    const importBox = screen.getByTestId('flowlang-import-api-box');
    await user.clear(within(importBox).getByLabelText('目标模块名'));
    await user.type(within(importBox).getByLabelText('目标模块名'), 'shipping');
    await user.type(within(importBox).getByLabelText('导入源内容'), 'curl -X POST https://api.ship.test/v1/dispatch');
    await user.click(within(importBox).getByRole('button', { name: '生成并载入 .api' }));
    expect(await screen.findByTestId('flowlang-status-banner')).toHaveTextContent('已生成 apis/shipping.api');

    // Switch to Mock Dry-Run panel and run a dry-run with custom mock
    const dryRunner = vi.fn().mockResolvedValue({
      ok: true,
      mode: 'live',
      output: { dispatched: true },
      steps: [
        { stage: 0, call_id: 'orders', endpoint_id: 'mall.orders.list', status: 200, duration_ms: 4, mock_hit: true, output_preview: '[{"id":"1"}]' },
      ],
      diagnostics: [],
    });
    render(
      <FlowLangDryRunPanel
        apiSources={{ 'apis/mall.api': 'endpoint mall.orders.list { effect: read }' }}
        flowName="flows/orders.flow"
        flowSource="flow orders { return {} }"
        onDryRun={dryRunner}
      />,
    );
    await user.click(screen.getByRole('button', { name: '运行 Mock 试跑' }));
    const dryOut = await screen.findByTestId('flowlang-dryrun-result');
    expect(dryOut).toHaveTextContent('试跑成功');
    expect(dryOut).toHaveTextContent('mall.orders.list');
    expect(dryOut).toHaveTextContent('Mock 命中');
    expect(screen.getByTestId('flowlang-dryrun-output')).toHaveTextContent('"dispatched": true');

    // AI propose_flowlang_diff action writes file through saveFlowLangFile
    const ws = createKpMallWorkspaceSnapshot();
    const saveSpy = vi.fn(async () => {});
    const actionMsg = await executeStudioAiAction(
      {
        id: 'act_fl_1',
        kind: 'propose_flowlang_diff',
        title: '新增库存预警编排',
        summary: '写入 flows/stock_alert.flow',
        payload: { path: 'flows/stock_alert.flow', content: 'flow stock_alert { return { ok: true } }\n', summary: '库存预警' },
        status: 'pending',
      },
      {
        ws,
        environments: [],
        mcpServers: [],
        onSaveEnvironments: async () => {},
        onSaveLocalEnv: async () => {},
        onAddMaterial: () => {},
        onSaveMcpServers: () => {},
        onSaveScopes: async () => {},
        onSaveObject: async () => {},
        onSaveOperation: async () => {},
        onSaveFlowLangFile: saveSpy,
        onOpenImportModal: () => {},
        onValidatePack: async () => ({ valid: true, publishable: true, pack_id: 'kp-mall', version: '1.0.0', issues: [], unresolved_conflicts: 0 }),
      },
    );
    expect(saveSpy).toHaveBeenCalledWith('flows/stock_alert.flow', 'flow stock_alert { return { ok: true } }\n');
    expect(actionMsg).toContain('已写入 FlowLang 变更 flows/stock_alert.flow');
  });

  it('displays Hub release approval metadata after prod upload and refreshes rejected/active status with decision_note', async () => {
    const user = userEvent.setup();
    const envs: ProjectEnvironmentProfile[] = [
      { id: 'env_local', name: '本地环境', kind: 'local', baseUrl: 'http://127.0.0.1:18080', contextDefaults: {}, hasToken: false },
      { id: 'env_prod', name: '生产环境', kind: 'prod', baseUrl: 'https://api.kp.prod', hubUrl: 'https://hub.kp.prod', contextDefaults: {}, hasToken: true },
    ];

    const listReleaseRequests = vi.fn().mockResolvedValue([
      {
        id: 'rel_prod_8899',
        pack_id: 'kp-mall',
        version: '1.2.0',
        env_id: 'prod',
        status: 'rejected',
        risk_level: 'high',
        staging_verified: false,
        reviewed_by: 'admin@kp.com',
        decision_note: '请先完成预发环境压测并补充回滚预案',
      },
    ]);

    render(
      <PublishAndRescanModal
        open
        packDir="/workspace/packs/kp-mall"
        unresolvedConflicts={0}
        environments={envs}
        hubSession={{ mode: 'token', hubUrl: 'https://hub.kp.prod', tenantId: 'default', accessToken: 'tok-dev' }}
        onClose={() => {}}
        onJumpToConflicts={() => {}}
        onOpenEnvManager={() => {}}
        onValidate={async () => ({ valid: true, publishable: true, pack_id: 'kp-mall', version: '1.2.0', issues: [], unresolved_conflicts: 0 })}
        onRescan={async () => ({ scanned_at: '', total_evidence: 0, drifted_count: 0, shifted_count: 0, entries: [], affected_objects: [], affected_operations: [] })}
        onRunTests={async () => ({ passed: true, offline_results: [], online_results: [] })}
        onRunOAuth={async () => ({ passed: true, checks: [] })}
        onBuildPack={async () => ({
          pack_id: 'kp-mall',
          version: '1.2.0',
          filename: 'kp-mall-1.2.0.fdepack',
          bundle_sha256: 'abcdef1234567890',
          archive_base64: 'YWJj',
          size_bytes: 128,
          diff: [],
        })}
        onUploadToHub={async () => ({
          uploaded: true,
          packId: 'kp-mall',
          version: '1.2.0',
          hubUrl: 'https://hub.kp.prod',
          message: '已上传并提交生产发布审批',
          releaseRequestId: 'rel_prod_8899',
          approvalStatus: 'pending_review',
          riskLevel: 'high',
          stagingVerified: false,
        })}
        onListReleaseRequests={listReleaseRequests}
      />,
    );

    await user.click(screen.getByRole('button', { name: '签发签名 .fdepack' }));
    const packPanel = await screen.findByTestId('publish-pack-result');
    await user.click(within(packPanel).getByRole('button', { name: '一键上传至 Hub' }));

    const approvalBanner = await screen.findByTestId('publish-approval-status');
    expect(approvalBanner).toHaveTextContent('待审核 (pending_review)');
    expect(approvalBanner).toHaveTextContent('rel_prod_8899');
    expect(approvalBanner).toHaveTextContent('高风险 (high)');
    expect(approvalBanner).toHaveTextContent('预发未验证');

    // Click 刷新审批状态 -> queries GET /control/v2/bizruntime/release-requests -> shows rejected + decision_note
    await user.click(within(approvalBanner).getByRole('button', { name: '刷新审批状态' }));
    await waitFor(() => {
      expect(listReleaseRequests).toHaveBeenCalledWith('https://hub.kp.prod', 'tok-dev', 'kp-mall', 'prod');
    });
    expect(approvalBanner).toHaveTextContent('已驳回 (rejected)');
    expect(approvalBanner).toHaveTextContent('admin@kp.com');
    expect(screen.getByTestId('publish-decision-note')).toHaveTextContent('请先完成预发环境压测并补充回滚预案');
  });
});

describe('Wave 3: FlowLang 3-Root Subfolder IDE, .fn Editing & Logical Import Autocomplete', () => {
  beforeEach(() => {
    resetDemoFlowLangStore();
  });

  it('renders collapsible 3-root tree (apis/, fns/, flows/) with nested subfolders and opens .fn files in CodeMirror 6', async () => {
    const user = userEvent.setup();
    const packDir = '/tmp/wave3-nested';
    await saveFlowLangFile(packDir, 'apis/order/core.api', 'connector order_svc { protocol: http }\n');
    await saveFlowLangFile(packDir, 'fns/pricing/discount.fn', 'fn vip_discount(fen: int) -> decimal = fen * 0.85 / 100\n');
    await saveFlowLangFile(packDir, 'flows/sub/order_enrich.flow', 'import order from "api/order/core"\nflow order_enrich { return { ok: true } }\n');

    render(<FlowLangEditorPane packDir={packDir} packTitle="Wave 3 商城" envKeys={['tenant_id']} />);

    const tree = await screen.findByTestId('flowlang-file-tree');
    expect(within(tree).getByTestId('flowlang-root-api')).toHaveTextContent('apis/');
    expect(within(tree).getByTestId('flowlang-root-fn')).toHaveTextContent('fns/');
    expect(within(tree).getByTestId('flowlang-root-flow')).toHaveTextContent('flows/');

    // Nested subfolders and files are grouped under their respective roots
    expect(await screen.findByTestId('flowlang-folder-apis/order')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-file-apis/order/core.api')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-folder-fns/pricing')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-file-fns/pricing/discount.fn')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-folder-flows/sub')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-file-flows/sub/order_enrich.flow')).toBeInTheDocument();

    // Collapse & re-expand nested subfolder
    const pricingFolderBtn = within(screen.getByTestId('flowlang-folder-fns/pricing')).getByRole('button', { name: /pricing\// });
    expect(pricingFolderBtn).toHaveAttribute('aria-expanded', 'true');
    await user.click(pricingFolderBtn);
    expect(pricingFolderBtn).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByTestId('flowlang-file-fns/pricing/discount.fn')).toBeNull();
    await user.click(pricingFolderBtn);
    expect(screen.getByTestId('flowlang-file-fns/pricing/discount.fn')).toBeInTheDocument();

    // Select nested .fn file -> switches module editor to FlowLang 函数库源码
    await user.click(screen.getByTestId('flowlang-file-fns/pricing/discount.fn'));
    expect(await screen.findByLabelText('FlowLang 函数库源码')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-active-module-path')).toHaveTextContent('fns/pricing/discount.fn');

    // Select nested .flow file -> switches flow editor path
    await user.click(screen.getByTestId('flowlang-file-flows/sub/order_enrich.flow'));
    expect(screen.getByTestId('flowlang-active-flow-path')).toHaveTextContent('flows/sub/order_enrich.flow');
    expect(screen.getByLabelText('FlowLang 编排源码')).toBeInTheDocument();

    // Select nested .api file -> switches back to FlowLang API 契约源码
    await user.click(screen.getByTestId('flowlang-file-apis/order/core.api'));
    expect(screen.getByLabelText('FlowLang API 契约源码')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-active-module-path')).toHaveTextContent('apis/order/core.api');
  });

  it('creates and saves nested .fn file (pricing/vip -> fns/pricing/vip.fn) while rejecting ../evil, implicit index, and depth > 4', async () => {
    const user = userEvent.setup();
    const packDir = '/tmp/wave3-create-fn';
    render(<FlowLangEditorPane packDir={packDir} packTitle="Wave 3 函数库" />);
    await screen.findByTestId('flowlang-file-tree');

    await user.click(screen.getByRole('button', { name: '+ 新建文件' }));
    const rootSelect = screen.getByLabelText('新建文件根目录');
    const pathInput = screen.getByLabelText('新建文件路径');
    await user.selectOptions(rootSelect, 'fn');

    // Reject path traversal ../evil
    await user.type(pathInput, '../evil');
    await user.click(screen.getByRole('button', { name: '确认创建' }));
    expect(screen.getByTestId('flowlang-new-file-error')).toHaveTextContent('..');

    // Reject depth > 4 beneath root (a/b/c/d/deep -> 5 segments under fns/)
    await user.clear(pathInput);
    await user.type(pathInput, 'a/b/c/d/deep');
    await user.click(screen.getByRole('button', { name: '确认创建' }));
    expect(screen.getByTestId('flowlang-new-file-error')).toHaveTextContent('深度超限');

    // Reject implicit index module
    await user.clear(pathInput);
    await user.type(pathInput, 'pricing/index');
    await user.click(screen.getByRole('button', { name: '确认创建' }));
    expect(screen.getByTestId('flowlang-new-file-error')).toHaveTextContent('index');

    // Also verify saveFlowLangFile directly rejects ../evil and depth > 4
    await expect(saveFlowLangFile(packDir, 'fns/../evil.fn', 'fn x() -> int = 1\n')).rejects.toThrow();
    await expect(saveFlowLangFile(packDir, 'fns/a/b/c/d/deep.fn', 'fn x() -> int = 1\n')).rejects.toThrow();

    // Valid nested .fn path creates and saves fns/pricing/vip.fn
    await user.clear(pathInput);
    await user.type(pathInput, 'pricing/vip');
    await user.click(screen.getByRole('button', { name: '确认创建' }));

    expect(await screen.findByLabelText('FlowLang 函数库源码')).toBeInTheDocument();
    expect(screen.getByTestId('flowlang-file-fns/pricing/vip.fn')).toBeInTheDocument();
    await user.click(screen.getByLabelText('保存 Fn 文件'));
    expect(await screen.findByTestId('flowlang-status-banner')).toHaveTextContent('已保存 fns/pricing/vip.fn');

    const snap = await listFlowLangFiles(packDir);
    expect(snap.fns.some((f) => f.path === 'fns/pricing/vip.fn')).toBe(true);
    expect(snap.fns.some((f) => f.path === 'fns/common.fn')).toBe(true);
  });

  it('completes logical api/, fn/, flow/ paths inside from " without .. and forwards 3-root module_config to live protocol', async () => {
    const apiSources = {
      'apis/mall.api': 'endpoint mall.orders.list { effect: read }\n',
      'apis/order/core.api': 'endpoint order.get { effect: read }\n',
    };
    const fnSources = {
      'fns/common.fn': 'fn fen_to_yuan(fen: int) -> decimal = fen / 100\n',
      'fns/pricing/discount.fn': 'fn vip_price(fen: int) -> decimal = fen / 100\n',
    };
    const flowSources = {
      'flows/sub/order_enrich.flow': 'flow order_enrich { return {} }\n',
    };

    // Offline fallback: cursor right after `import x from "`
    const flowLine = 'import x from "';
    const allModules = await completeFlowLang(
      {
        fileKind: 'flow',
        apiSources,
        fnSources,
        flowSources,
        flowSource: flowLine,
        prefix: '',
        line: 1,
        col: flowLine.length + 1,
      },
      { baseUrl: '' },
    );
    const labels = allModules.items.map((it) => it.label);
    expect(labels).toContain('api/mall');
    expect(labels).toContain('api/order/core');
    expect(labels).toContain('fn/common');
    expect(labels).toContain('fn/pricing/discount');
    expect(labels).toContain('flow/sub/order_enrich');
    expect(labels.every((l) => !l.includes('..'))).toBe(true);

    // Filtered `from "fn/` prefix returns only fn/* logical modules
    const fnOnly = await completeFlowLang(
      {
        fileKind: 'flow',
        apiSources,
        fnSources,
        flowSources,
        flowSource: 'import p from "fn/',
        prefix: 'fn/',
        line: 1,
        col: 19,
      },
      { baseUrl: '' },
    );
    expect(fnOnly.items.map((it) => it.label)).toEqual(['fn/common', 'fn/pricing/discount']);

    // Imported `.fn` alias. completion works offline too
    const aliasComp = await completeFlowLang(
      {
        fileKind: 'flow',
        apiSources,
        fnSources,
        flowSources,
        flowSource: 'import pricing from "fn/pricing/discount"\npricing.',
        prefix: 'pricing.',
        line: 2,
        col: 9,
      },
      { baseUrl: '' },
    );
    expect(aliasComp.items.some((it) => it.label === 'pricing.vip_price')).toBe(true);

    // Live protocol forwarding sends api_sources, fn_sources, flow_sources, and module_config
    const capturedBodies: Array<Record<string, unknown>> = [];
    const liveFetch = vi.fn(async (_url: string, init?: RequestInit) => {
      const parsed = JSON.parse(String(init?.body ?? '{}')) as { method: string; params: Record<string, unknown> };
      capturedBodies.push(parsed);
      return { ok: true, json: async () => ({ version: 'v1', ok: true, result: { items: [], steps: [] } }) };
    });
    const moduleConfig = { roots: { api: 'apis', fn: 'fns', flow: 'flows' } };
    const liveOpts = { baseUrl: 'http://127.0.0.1:8093', fetchImpl: liveFetch as unknown as typeof fetch };

    await completeFlowLang({ fileKind: 'flow', apiSources, fnSources, flowSources, moduleConfig, prefix: 'fn/' }, liveOpts);
    await compileFlowLangSpec('apis/mall.api', apiSources['apis/mall.api'], 'flows/main.flow', 'flow main { return {} }', undefined, {
      ...liveOpts,
      apiSources,
      fnSources,
      flowSources,
      moduleConfig,
    });

    expect((capturedBodies[0].params as Record<string, unknown>).fn_sources).toEqual(fnSources);
    expect((capturedBodies[0].params as Record<string, unknown>).flow_sources).toEqual(flowSources);
    expect((capturedBodies[0].params as Record<string, unknown>).module_config).toEqual(moduleConfig);
    expect((capturedBodies[1].params as Record<string, unknown>).fn_sources).toEqual(fnSources);
    expect((capturedBodies[1].params as Record<string, unknown>).module_config).toEqual(moduleConfig);
  });
});

describe('Wave 2 SaaS Capabilities: Zero-Source Contract Stubs & Dual-Mode Preview', () => {
  const sfLogisticsStub: CapabilityPackageStub = {
    pack_id: '@sf-express/logistics',
    version: '1.0.0',
    bundle_sha256: 'sha256:bundle_sf_100',
    exported_contract_sha256: 'sha256:contract_sf_100',
    exports: {
      'flow/track': {
        effect: 'read',
        inputs: { waybill_no: { type: 'string', required: true } },
        output: {
          waybill_no: { type: 'string', required: true },
          status: { type: 'string', required: true },
          recipient_phone: { type: 'string', sensitivity: 'pii' },
        },
        output_type: 'object',
        worst_case_read_calls: 1,
        summary: '查询顺丰运单实时轨迹',
        example_mock: {
          waybill_no: 'sample_waybill_no',
          status: 'in_transit',
          recipient_phone: '[REDACTED_PII]',
        },
      },
    },
  };

  it('completes @sf-express/logistics/flow/track from zero-source moduleConfig.capabilities with zero vendor files and suggests imported aliases', async () => {
    const moduleConfig: FlowLangModuleConfig = {
      capabilities: { '@sf-express/logistics': sfLogisticsStub },
    };

    const importLine = 'import sf_track from "@sf';
    const importComp = await completeFlowLang(
      {
        fileKind: 'flow',
        apiSources: {},
        fnSources: {},
        flowSources: {},
        moduleConfig,
        flowSource: importLine,
        prefix: '@sf',
        line: 1,
        col: importLine.length + 1,
      },
      { baseUrl: '' },
    );

    expect(importComp.ok).toBe(true);
    expect(importComp.mode).toBe('offline_fallback');
    const trackItem = importComp.items.find((it) => it.label === '@sf-express/logistics/flow/track');
    expect(trackItem).toBeDefined();
    expect(trackItem?.kind).toBe('module');
    expect(trackItem?.detail).toBe('第三方能力存根 (只读 · 零源码)');

    // Imported capability alias completion works outside quotes too
    const aliasComp = await completeFlowLang(
      {
        fileKind: 'flow',
        apiSources: {},
        moduleConfig,
        flowSource: 'import sf_track from "@sf-express/logistics/flow/track"\nuse res = sf_',
        prefix: 'sf_',
        line: 2,
        col: 14,
      },
      { baseUrl: '' },
    );
    expect(aliasComp.items.some((it) => it.label === 'sf_track' && it.detail.includes('第三方能力存根 (只读 · 零源码)'))).toBe(true);
  });

  it('fetches zero-source contract stubs, rejects leaked source fields, and blocks prod env client-side in previewHubCapability', async () => {
    const stubFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => sfLogisticsStub,
    });
    const stub = await fetchHubContractStub('https://hub.example.test', 'tok-dev', '@sf-express/logistics', '1.0.0', {
      fetchImpl: stubFetch as unknown as typeof fetch,
    });
    expect(stub.pack_id).toBe('@sf-express/logistics');
    expect(stub.exports['flow/track'].effect).toBe('read');
    expect(stubFetch).toHaveBeenCalledWith(
      'https://hub.example.test/control/v2/bizruntime/packs/%40sf-express%2Flogistics/versions/1.0.0/contract-stub',
      expect.objectContaining({
        method: 'GET',
        headers: expect.objectContaining({ Authorization: 'Bearer tok-dev' }),
      }),
    );

    // Rejects payload leaking source code fields
    const leakyFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => ({ ...sfLogisticsStub, flow_source: 'flow secret_impl {}' }),
    });
    await expect(
      fetchHubContractStub('https://hub.example.test', 'tok-dev', '@sf-express/logistics', '1.0.0', {
        fetchImpl: leakyFetch as unknown as typeof fetch,
      }),
    ).rejects.toMatchObject({ code: 'source_leak_forbidden' });

    // Cleanly surfaces 401/403/409 errors
    const err409Fetch = vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 409,
      json: async () => ({ error: { code: 'version_conflict', message: '版本未发布契约存根' } }),
    });
    await expect(
      fetchHubContractStub('https://hub.example.test', 'tok-dev', '@sf-express/logistics', '1.0.0', {
        fetchImpl: err409Fetch as unknown as typeof fetch,
      }),
    ).rejects.toMatchObject({ code: 'version_conflict', status: 409 });

    // Client-side defense-in-depth rejects env_id: "prod" BEFORE calling fetch
    const prodSpy = vi.fn();
    await expect(
      previewHubCapability(
        'https://hub.example.test',
        'tok-dev',
        {
          consumer_pack_id: 'kp-mall',
          provider_pack_id: '@sf-express/logistics',
          export_key: 'flow/track',
          env_id: 'prod' as unknown as 'test',
          inputs: { waybill_no: 'SF001' },
        },
        { fetchImpl: prodSpy as unknown as typeof fetch },
      ),
    ).rejects.toBeInstanceOf(CapabilityStubError);
    expect(prodSpy).not.toHaveBeenCalled();

    // Valid non-prod "test" request succeeds with Bearer auth
    const previewFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        ok: true,
        provider_pack_id: '@sf-express/logistics',
        provider_version: '1.0.0',
        export_key: 'flow/track',
        env_id: 'test',
        output: { waybill_no: 'SF889900', status: 'delivered' },
      }),
    });
    const preview = await previewHubCapability(
      'https://hub.example.test',
      'tok-dev',
      {
        consumer_pack_id: 'kp-mall',
        provider_pack_id: '@sf-express/logistics',
        export_key: 'flow/track',
        env_id: 'test',
        inputs: { waybill_no: 'SF889900' },
      },
      { fetchImpl: previewFetch as unknown as typeof fetch },
    );
    expect(preview.ok).toBe(true);
    expect(preview.env_id).toBe('test');
    expect(preview.output).toEqual({ waybill_no: 'SF889900', status: 'delivered' });
    expect(previewFetch).toHaveBeenCalledWith(
      'https://hub.example.test/api/v2/bizruntime/capability-preview',
      expect.objectContaining({
        method: 'POST',
        headers: expect.objectContaining({ Authorization: 'Bearer tok-dev' }),
      }),
    );
  });

  it('supports FlowLangDryRunPanel Dual-Mode Preview: Offline Mock mode works offline and Hub Test Proxy feeds live server output', async () => {
    const user = userEvent.setup();
    const capFlow = [
      'import sf_track from "@sf-express/logistics/flow/track"',
      'flow order_track {',
      '  inputs { waybill_no: string }',
      '  use tracking = sf_track {',
      '    with { waybill_no: input.waybill_no }',
      '  }',
      '  return tracking',
      '}',
    ].join('\n');

    const proxyFetch = vi.fn().mockResolvedValueOnce({
      ok: true,
      json: async () => ({
        ok: true,
        provider_pack_id: '@sf-express/logistics',
        provider_version: '1.0.0',
        export_key: 'flow/track',
        env_id: 'test',
        output: {
          waybill_no: 'SF889900',
          status: 'delivered',
          carrier: 'SF-Live-Test-Proxy',
          recipient_phone: '[REDACTED_PII]',
        },
      }),
    });

    const stubFetchMock = vi.fn().mockResolvedValueOnce(sfLogisticsStub);

    render(
      <FlowLangDryRunPanel
        apiSources={{}}
        flowName="flows/order_track.flow"
        flowSource={capFlow}
        packId="kp-mall"
        hubSession={{ mode: 'token', hubUrl: 'https://hub.example.test', tenantId: 'default', accessToken: 'tok-live' }}
        onDryRun={(req) => dryRunFlowLang(req, { baseUrl: '' })}
        onFetchContractStub={stubFetchMock}
        onPreviewCapability={(h, t, req) => previewHubCapability(h, t, req, { fetchImpl: proxyFetch as unknown as typeof fetch })}
      />,
    );

    // Attach zero-source stub via "+ 拉取第三方契约存根"
    await user.click(screen.getByRole('button', { name: '+ 拉取第三方契约存根' }));
    await user.click(screen.getByRole('button', { name: '拉取契约存根' }));
    expect(await screen.findByText(/已挂载零源码契约存根 @sf-express\/logistics/)).toBeInTheDocument();

    // Update inputs JSON with waybill_no
    const inputsArea = screen.getByLabelText('Dry-Run Inputs JSON');
    await user.clear(inputsArea);
    await user.click(inputsArea);
    await user.paste('{"waybill_no": "SF889900"}');

    // Mode 1: Default Offline Mock mode runs offline using stub.example_mock
    await user.click(screen.getByRole('button', { name: '运行 Mock 试跑' }));
    const mockOut = await screen.findByTestId('flowlang-dryrun-output');
    expect(mockOut).toHaveTextContent('"status": "in_transit"');
    expect(mockOut).toHaveTextContent('[REDACTED_PII]');
    expect(proxyFetch).not.toHaveBeenCalled();

    // Mode 2: Switch to Hub Test Proxy mode
    await user.click(screen.getByRole('tab', { name: 'Hub 测试代理联调' }));
    const infoBanner = screen.getByTestId('hub-proxy-info-banner');
    expect(infoBanner).toHaveTextContent('仅限非生产只读代理 · 密钥与源码不出 Hub');

    // Verify dropdown has ONLY test and staging (NO prod option!)
    const envSelect = screen.getByLabelText('Hub 代理环境') as HTMLSelectElement;
    const optionValues = Array.from(envSelect.options).map((o) => o.value);
    expect(optionValues).toEqual(['test', 'staging']);
    expect(optionValues).not.toContain('prod');

    // Run Hub Proxy Preview -> calls POST /api/v2/bizruntime/capability-preview with env_id: "test"
    await user.click(screen.getByRole('button', { name: '运行 Hub 代理联调' }));
    await waitFor(() => {
      expect(proxyFetch).toHaveBeenCalledTimes(1);
    });
    const [calledUrl, calledInit] = proxyFetch.mock.calls[0] as [string, RequestInit];
    expect(calledUrl).toBe('https://hub.example.test/api/v2/bizruntime/capability-preview');
    expect(JSON.parse(String(calledInit.body))).toEqual({
      consumer_pack_id: 'kp-mall',
      provider_pack_id: '@sf-express/logistics',
      export_key: 'flow/track',
      env_id: 'test',
      inputs: { waybill_no: 'SF889900' },
    });

    // Live redacted output from Hub proxy is fed into local dry-run result
    await waitFor(() => {
      expect(screen.getByTestId('flowlang-dryrun-output')).toHaveTextContent('SF-Live-Test-Proxy');
    });
    expect(screen.getByTestId('flowlang-dryrun-output')).toHaveTextContent('"status": "delivered"');
  });
});
