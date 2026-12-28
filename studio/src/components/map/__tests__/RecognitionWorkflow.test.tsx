import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { RecognitionPreviewPanel } from '../sources/RecognitionPreviewPanel';
import { McpRoleSelect } from '../sources/McpRoleSelect';
import { RecognitionSettingsModal } from '../sources/RecognitionSettingsModal';
import { FeatureOperationsSection } from '../inspector/FeatureOperationsSection';
import { PermissionKeyField } from '../inspector/PermissionKeyField';
import { KnowledgeSection } from '../inspector/KnowledgeSection';
import type { RecognitionPreview } from '../../../types/workbench';

const MOCK_PREVIEW: RecognitionPreview = {
  previewId: 'prev_abc123',
  domains: [
    {
      key: 's1:dom:marketing',
      title: '营销域',
      titleSource: 'router_file',
      confidence: 0.9,
      modules: [
        {
          key: 's1:mod:marketing/coupon',
          title: '优惠券',
          titleSource: 'route_title',
          confidence: 0.95,
          features: [
            {
              key: 's1:feat:/coupon',
              title: '优惠券管理',
              titleSource: 'route_title',
              confidence: 0.95,
              routePath: '/coupon',
              componentFile: 'src/pages/marketing/coupon/index.vue',
              subPages: [{ key: 's1:sub:/coupon/detail/:id', routePath: '/coupon/detail/:id', title: '优惠券详情' }],
              ownedOperationCount: 4,
              refOperationCount: 1,
              knowledgeCount: 2,
            },
          ],
        },
      ],
    },
  ],
  unassignedOperations: [
    { key: 'op:POST /admin/orphan/cleanup', method: 'POST', path: '/admin/orphan/cleanup', callSiteCount: 1, sampleSite: 'src/unused/orphan.js:4' },
  ],
  report: {
    files: { parsed: 120, textFallback: 3, excluded: 10, failed: 0, unparsedByExt: { tpl: 3 } },
    callSites: { total: 40, uniqueOperations: 20, dynamic: 2, methodUnknown: 1 },
    routes: { total: 10, features: 8, subpages: 2, titleFromRoute: 8, duplicateConflicts: 0 },
    binding: { ownedOperations: 19, unassignedOperations: 1, bindingRate: 0.95 },
    naming: { duplicateTitleRate: 0, verbOnlyTitles: 0 },
    contracts: { confirmed: 5, draft: 14 },
    entry: { entryFiles: ['src/main.js'], routerFiles: ['src/router/index.js'], fallbackHeuristic: false },
  },
  warnings: [],
  isExistingMap: false,
};

describe('005 Recognition Workflow UI', () => {
  it('renders skeleton preview, quality report with unparsed extensions, and applies to map', async () => {
    const onPreview = vi.fn().mockResolvedValue(MOCK_PREVIEW);
    const onApply = vi.fn().mockResolvedValue({
      createdNodes: 3,
      updatedNodes: 0,
      preservedManualNodes: 0,
      proposalsCreated: 0,
      appliedMode: 'initialize',
    });

    render(<RecognitionPreviewPanel packDir="/tmp/pack" onPreview={onPreview} onApply={onApply} />);
    fireEvent.click(screen.getByTestId('recognition-scan-preview-btn'));

    await waitFor(() => expect(screen.getByTestId('recognition-preview-tree')).toBeInTheDocument());
    expect(screen.getByText('优惠券管理')).toBeInTheDocument();
    expect(screen.getByTestId('unparsed-by-ext')).toHaveTextContent('.tpl: 3');

    fireEvent.click(screen.getByTestId('recognition-apply-btn'));
    await waitFor(() => expect(onApply).toHaveBeenCalledWith('prev_abc123'));
    expect(screen.getByTestId('recognition-apply-msg')).toHaveTextContent('新增 3');
  });

  it('defaults MCP source to tooling and switches to contract when toggled', () => {
    const onChangeRole = vi.fn();
    render(
      <McpRoleSelect
        sourceId="src_yapi"
        kind="mcp_dev"
        role="auto"
        effectiveRole="tooling"
        onChangeRole={onChangeRole}
      />,
    );
    const checkbox = screen.getByTestId('mcp-contract-toggle-src_yapi') as HTMLInputElement;
    expect(checkbox.checked).toBe(false);
    fireEvent.click(checkbox);
    expect(onChangeRole).toHaveBeenCalledWith('src_yapi', 'contract');
  });

  it('loads and saves recognition settings including docExcludeGlobs', async () => {
    const onLoad = vi.fn().mockResolvedValue({
      langRules: [],
      aliases: { '@': 'src' },
      entryFiles: ['src/main.js'],
      docExcludeGlobs: ['**/code-review/**'],
    });
    const onSave = vi.fn().mockImplementation(async (_dir, s) => s);

    render(
      <RecognitionSettingsModal
        open={true}
        packDir="/tmp/pack"
        onClose={() => {}}
        onLoad={onLoad}
        onSave={onSave}
      />,
    );

    await waitFor(() =>
      expect((screen.getByTestId('settings-doc-exclude-input') as HTMLTextAreaElement).value).toBe('**/code-review/**'),
    );
    fireEvent.change(screen.getByTestId('settings-doc-exclude-input'), {
      target: { value: '**/code-review/**\n**/CHANGELOG*' },
    });
    fireEvent.click(screen.getByTestId('settings-save-btn'));
    await waitFor(() => expect(onSave).toHaveBeenCalled());
    expect(onSave.mock.calls[0][1].docExcludeGlobs).toEqual(['**/code-review/**', '**/CHANGELOG*']);
  });

  it('handles operation light gate feedback, permissionKey validation, and knowledge links', async () => {
    const onSetOpLight = vi
      .fn()
      .mockRejectedValueOnce(new Error('OPERATION_CONTRACT_REQUIRED: 写操作必须先对齐契约'))
      .mockResolvedValueOnce({
        opKey: 'op:GET /admin/coupon/list',
        lightState: 'lit',
        warning: '契约待确认',
        featureLightState: 'warm',
        featureLitCount: 1,
        featureTotalCount: 2,
      });

    render(
      <>
        <FeatureOperationsSection
          operations={[
            {
              opKey: 'op:POST /admin/coupon/save',
              method: 'POST',
              path: '/admin/coupon/save',
              relation: 'owned',
              callSites: [],
              lightState: 'dark',
              contractStatus: 'draft',
              paramSkeleton: [],
            },
            {
              opKey: 'op:GET /admin/coupon/list',
              method: 'GET',
              path: '/admin/coupon/list',
              relation: 'owned',
              callSites: [],
              lightState: 'dark',
              contractStatus: 'draft',
              paramSkeleton: [],
            },
          ]}
          onSetOperationLight={onSetOpLight}
        />
        <PermissionKeyField
          permissionKey=""
          lockedFields={[]}
          onSave={vi.fn().mockResolvedValue({ permissionKey: 'marketing:coupon:view', lockedFields: ['permissionKey'] })}
        />
        <KnowledgeSection
          items={[{ factId: 'f1', title: '优惠券设计文档', anchor: 'docs/coupon.md', score: 0.9, method: 'both' }]}
        />
      </>,
    );

    fireEvent.click(screen.getByTestId('op-light-toggle-op:POST /admin/coupon/save'));
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('OPERATION_CONTRACT_REQUIRED'));

    fireEvent.click(screen.getByTestId('op-light-toggle-op:GET /admin/coupon/list'));
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('契约待确认'));

    fireEvent.change(screen.getByTestId('permission-key-input'), { target: { value: 'invalid key!' } });
    fireEvent.click(screen.getByTestId('permission-key-save-btn'));
    expect(screen.getByText(/仅允许/)).toBeInTheDocument();

    expect(screen.getByTestId('feature-knowledge-section')).toHaveTextContent('优惠券设计文档');
  });
});
