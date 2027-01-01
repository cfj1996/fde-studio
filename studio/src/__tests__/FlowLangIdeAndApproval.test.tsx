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
import { executeStudioAiAction } from '../bizpack/client/studioActionExecutor';
import { createKpMallWorkspaceSnapshot } from '../bizpack/bizPackStudioDemo';
import type { FlowLangExecutionPlan, FlowLangPlanCall } from '../bizpack/flowLangTypes';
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
