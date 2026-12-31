import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { BizObjectDraft, BizOperationDraft, SimulateTurnResponse } from '../bizpack/bizPackStudioTypes';
import { executeStudioAiAction } from '../bizpack/client/studioActionExecutor';
import { OpsSimulatorDrawer } from '../bizpack/components/OpsSimulatorDrawer';
import { UiDesignerPane } from '../bizpack/components/UiDesignerPane';

const sampleObject: BizObjectDraft = {
  id: 'mall.order',
  scopeRef: 'order_mgr',
  title: '采购单',
  identityKey: 'id',
  identityDisplay: 'order_no',
  summaryFields: ['id', 'order_no'],
  mappingId: 'mall.order_wire',
  fields: [
    { name: 'order_no', title: '单号', type: 'string', required: true },
    { name: 'items', title: '采购明细', type: 'array', required: true },
  ],
  relations: [],
  evidence: [],
  validation: { structureOk: true, evidenceOk: true, testedOk: true, issues: [] },
};

const sampleOps: BizOperationDraft[] = [
  {
    id: 'mall.order.create',
    object: 'mall.order',
    role: 'create',
    aspect: 'basic',
    title: '新建采购单',
    whenToUse: '创建采购单',
    permissionKeys: ['order:create'],
    confirm: 'required',
    commitMode: 'direct',
    commitCall: 'mall.order.save',
    rules: [],
    evidence: [],
  },
];

describe('Studio UiDesignerPane & live OpsSimulatorDrawer', () => {
  it('configures core-v1 widgets including record_list, toggles Desktop/Mobile/Degraded preview, and saves ui_section & ui_view', async () => {
    const onSaveUISection = vi.fn();
    const onSaveUIView = vi.fn();

    render(
      <UiDesignerPane
        object={sampleObject}
        operations={sampleOps}
        uiSections={[]}
        uiViews={[]}
        onSaveUISection={onSaveUISection}
        onSaveUIView={onSaveUIView}
      />,
    );

    // Array field defaults to record_list editable table in live preview
    expect(screen.getByTestId('a2ui-record-list-items')).toBeInTheDocument();

    // Switch preview viewport to mobile 375px and degraded
    fireEvent.click(screen.getByRole('button', { name: '移动端 375px' }));
    expect(screen.getByTestId('a2ui-live-preview')).toHaveAttribute('data-viewport', 'mobile');
    fireEvent.click(screen.getByRole('button', { name: '纯对话降级' }));
    expect(screen.getByText(/纯对话降级预览/)).toBeInTheDocument();

    // Save ui_section
    fireEvent.click(screen.getByRole('button', { name: '保存至 ui/*.yaml' }));
    await waitFor(() => expect(onSaveUISection).toHaveBeenCalledTimes(1));
    expect(onSaveUISection.mock.calls[0][0].forOperation).toBe('mall.order.create');

    // Switch to ui_view and save
    fireEvent.click(screen.getByRole('button', { name: /只读视图/ }));
    fireEvent.click(screen.getByRole('button', { name: '桌面端' }));
    expect(screen.getByTestId('a2ui-view-renderer')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '保存至 ui/*.yaml' }));
    await waitFor(() => expect(onSaveUIView).toHaveBeenCalledTimes(1));
  });

  it('OpsSimulatorDrawer renders live interactive @fde/a2ui-kit form & view and dispatches draft_patch', async () => {
    const simResp: SimulateTurnResponse = {
      session_id: 'sim_1',
      reply: '已打开表单',
      raw_a2ui_form: {
        draft_id: 'dr_sim',
        revision: 1,
        preferred_surface: 'side_panel',
        submit_action: 'finish_draft',
        sections: [
          {
            op_id: 'mall.order.create',
            aspect: 'basic',
            title: '新建采购单',
            preferred_surface: 'side_panel',
            missing: [],
            rule_errors: [],
            fields: [
              { name: 'order_no', label: '单号', type: 'string', widget: 'text_input', required: true, value: '' },
            ],
          },
        ],
      },
      trace: [{ stage: 'draft_compose', status: 'ok', summary: 'ok' }],
    };
    const onSimulateTurn = vi.fn(async () => simResp);

    render(
      <OpsSimulatorDrawer
        packDir="/tmp/demo"
        localEnv={{ baseUrl: 'http://localhost:8080', contextDefaults: {}, hasToken: false }}
        open
        fullscreen={false}
        inline
        onToggleOpen={vi.fn()}
        onToggleFullscreen={vi.fn()}
        onOpenLocalEnv={vi.fn()}
        onSimulateTurn={onSimulateTurn}
      />,
    );

    const promptInput = screen.getByPlaceholderText(/输入运营指令/);
    fireEvent.change(promptInput, { target: { value: '新建采购单' } });
    fireEvent.click(screen.getByRole('button', { name: '发送' }));

    const fieldInput = await screen.findByLabelText('单号');
    fireEvent.change(fieldInput, { target: { value: 'PO-2026-01' } });
    fireEvent.click(screen.getByRole('button', { name: '完成填写' }));

    await waitFor(() =>
      expect(onSimulateTurn).toHaveBeenCalledWith(
        expect.objectContaining({
          draft_patch: { section_aspect: 'basic', values: { order_no: 'PO-2026-01' } },
        }),
      ),
    );
  });

  it('executeStudioAiAction handles upsert_ui_section and upsert_ui_view', async () => {
    const onSaveUISection = vi.fn(async () => {});
    const onSaveUIView = vi.fn(async () => {});
    const handlers = {
      ws: {
        packDir: '/tmp/p',
        manifest: { apiVersion: 'v0.2', id: 'p', title: 'P', version: '0.1.0', securityEpoch: 1, includes: [] },
        scopes: [],
        objects: [sampleObject],
        requests: [],
        operations: sampleOps,
        conflicts: [],
        evidence: [],
        localEnv: { baseUrl: '', contextDefaults: {}, hasToken: false },
        materials: [],
        proposals: [],
      },
      environments: [],
      mcpServers: [],
      onSaveEnvironments: vi.fn(async () => {}),
      onSaveLocalEnv: vi.fn(async () => {}),
      onAddMaterial: vi.fn(),
      onSaveMcpServers: vi.fn(),
      onSaveScopes: vi.fn(async () => {}),
      onSaveObject: vi.fn(async () => {}),
      onSaveOperation: vi.fn(async () => {}),
      onSaveUISection,
      onSaveUIView,
      onOpenImportModal: vi.fn(),
      onValidatePack: vi.fn(async () => ({ valid: true, publishable: true, pack_id: 'p', version: '0.1.0', issues: [], unresolved_conflicts: 0 })),
    };

    const msg1 = await executeStudioAiAction(
      { id: 'a1', kind: 'upsert_ui_section', title: '表单', summary: '', payload: { forOperation: 'mall.order.create', preferredSurface: 'hosted_view' }, status: 'pending' },
      handlers,
    );
    expect(msg1).toContain('ui/');
    expect(onSaveUISection).toHaveBeenCalledTimes(1);

    const msg2 = await executeStudioAiAction(
      { id: 'a2', kind: 'upsert_ui_view', title: '视图', summary: '', payload: { forOperation: 'mall.order.create', blocks: [{ id: 'k', type: 'kpi_grid' }] }, status: 'pending' },
      handlers,
    );
    expect(msg2).toContain('ui/');
    expect(onSaveUIView).toHaveBeenCalledTimes(1);
  });
});
