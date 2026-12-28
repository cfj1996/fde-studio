import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SubsetReleaseModal } from '../components/release/SubsetReleaseModal';
import { VersionHistoryDrawer } from '../components/release/VersionHistoryDrawer';
import type {
  DraftSnapshotRecord,
  MapNodeView,
  ReleaseClosurePreview,
  ReleaseHardGate,
  ReleasePackageResult,
  ReleaseRecord,
} from '../types/workbench';

const ALL_GREEN_GATES: ReleaseHardGate[] = [
  { id: 'static_contract', label: '静态契约校验', passed: true, detail: '通过' },
  { id: 'secret_scan', label: '零敏感密钥扫描', passed: true, detail: '通过' },
  { id: 'permissions_and_kb_policy', label: '权限与红线合规', passed: true, detail: '通过' },
  { id: 'zero_unreviewed', label: '零未复核节点', passed: true, detail: '通过' },
  { id: 'widget_build', label: '界面组件构建', passed: true, detail: '通过' },
];

function makeNode(nodeId: string, title: string, lightState: MapNodeView['lightState']): MapNodeView {
  return {
    nodeId,
    parentId: 'mod.mall.core',
    level: 2,
    domainId: 'dom.mall',
    title,
    lightState,
    excluded: lightState === 'dark',
    origin: 'extracted',
    reviewStatus: lightState === 'lit' || lightState === 'released' ? 'reviewed' : 'unreviewed',
    lockedFields: [],
    missing: [],
    missingCount: 0,
    factCount: 1,
    litChildCount: 0,
    totalChildCount: 0,
    x: 0,
    y: 0,
    w: 240,
    h: 112,
    updatedAt: '2026-12-28T10:00:00Z',
  };
}

describe('US5: SubsetReleaseModal & VersionHistoryDrawer', () => {
  it('disables release buttons and shows zero-lit warning when 0 nodes are lit', () => {
    const nodes = [
      makeNode('mall.a', '未纳入能力', 'dark'),
      makeNode('mall.b', '待完善能力', 'warm'),
    ];
    render(
      <SubsetReleaseModal
        open
        packDir="./packs/mall"
        namespace="mall"
        nodes={nodes}
        gates={ALL_GREEN_GATES}
        onClose={vi.fn()}
        onPreviewClosure={vi.fn()}
        onExecuteRelease={vi.fn()}
      />,
    );

    expect(screen.getByTestId('release-zero-lit-alert')).toBeInTheDocument();
    expect(screen.getByTestId('release-export-offline-btn')).toBeDisabled();
    expect(screen.getByTestId('release-submit-hub-btn')).toBeDisabled();
  });

  it('defaults to selecting ONLY lit nodes, previews closure & stripped dangling edges, blocks when any gate fails, and succeeds when all 5 gates pass', async () => {
    const user = userEvent.setup();
    const nodes = [
      makeNode('mall.orders.detail', '查订单', 'lit'),
      makeNode('mall.orders.refund', '发起退款', 'lit'),
      makeNode('mall.orders.export', '导出报表', 'warm'),
      makeNode('mall.internal.cleanup', '内部清理', 'dark'),
    ];

    const previewClosure = vi.fn(
      async (capabilityIds: string[]): Promise<ReleaseClosurePreview> => ({
        includedCapabilities: capabilityIds,
        includedConnectors: ['order-api'],
        includedSurfaces: ['refund-confirm'],
        includedPackDocs: ['mall-refund-rules'],
        includedGlobalKBRefs: [{ doc_id: 'refund-compliance', base_revision: 5, override_policy: 'locked' }],
        strippedDanglingEdges: [
          { from: 'mall.orders.refund', to: 'mall.orders.export', reason: 'target_not_lit' },
        ],
      }),
    );

    const executeRelease = vi.fn(
      async (input): Promise<ReleasePackageResult> => ({
        release: {
          version: input.version,
          releasedAt: '2026-12-28T14:00:00Z',
          releaseNotes: input.releaseNotes,
          capabilityIds: input.capabilityIds,
          sourcesDigest: 'sha256:src',
          globalKBRefs: [],
          archivePath: input.outPath,
          sha256: 'sha256-deadbeef',
        },
        packageReport: {
          ok: true,
          archive_path: input.outPath,
          sha256: 'sha256-deadbeef',
          files_count: 6,
          checks: [],
          errors: [],
        },
      }),
    );

    // First render with Gate 2 failed -> blocked
    const failingGates = ALL_GREEN_GATES.map((g) =>
      g.id === 'secret_scan' ? { ...g, passed: false, detail: '发现明文 sk-live 密钥' } : g,
    );
    const { rerender } = render(
      <SubsetReleaseModal
        open
        packDir="./packs/mall"
        namespace="mall"
        nodes={nodes}
        gates={failingGates}
        onClose={vi.fn()}
        onPreviewClosure={previewClosure}
        onExecuteRelease={executeRelease}
      />,
    );

    expect(screen.getByTestId('release-cap-checkbox-mall.orders.detail')).toBeChecked();
    expect(screen.getByTestId('release-cap-checkbox-mall.orders.refund')).toBeChecked();
    expect(screen.getByTestId('release-cap-checkbox-mall.orders.export')).not.toBeChecked();
    expect(screen.getByTestId('release-cap-checkbox-mall.orders.export')).toBeDisabled();
    expect(screen.getByTestId('release-export-offline-btn')).toBeDisabled();

    await waitFor(() => {
      expect(screen.getByTestId('stripped-edges-notice')).toHaveTextContent(
        'mall.orders.refund → mall.orders.export',
      );
    });

    // Re-render with all 5 gates green -> export succeeds
    rerender(
      <SubsetReleaseModal
        open
        packDir="./packs/mall"
        namespace="mall"
        nodes={nodes}
        gates={ALL_GREEN_GATES}
        onClose={vi.fn()}
        onPreviewClosure={previewClosure}
        onExecuteRelease={executeRelease}
      />,
    );

    expect(screen.getByTestId('release-export-offline-btn')).toBeEnabled();
    await user.click(screen.getByTestId('release-export-offline-btn'));

    await waitFor(() => {
      expect(executeRelease).toHaveBeenCalledWith(
        expect.objectContaining({
          version: '1.0.0',
          capabilityIds: ['mall.orders.detail', 'mall.orders.refund'],
          submitToHub: false,
        }),
      );
    });
    expect(screen.getByTestId('release-success-receipt')).toHaveTextContent('v1.0.0');
  });

  it('displays packageReport.errors when backend returns release: null with failed hard gate', async () => {
    const user = userEvent.setup();
    const nodes = [makeNode('mall.orders.detail', '查订单', 'lit')];
    const executeRelease = vi.fn(
      async (): Promise<ReleasePackageResult> => ({
        release: null,
        packageReport: {
          ok: false,
          files_count: 0,
          checks: [{ name: 'secret_scan', passed: false }],
          errors: ['检出明文密钥 sk-live-xxx，打包阻断'],
        },
      }),
    );

    render(
      <SubsetReleaseModal
        open
        packDir="./packs/mall"
        namespace="mall"
        nodes={nodes}
        gates={ALL_GREEN_GATES}
        onClose={vi.fn()}
        onPreviewClosure={async (capabilityIds) => ({
          includedCapabilities: capabilityIds,
          includedConnectors: [],
          includedSurfaces: [],
          includedPackDocs: [],
          includedGlobalKBRefs: [],
          strippedDanglingEdges: [],
        })}
        onExecuteRelease={executeRelease}
      />,
    );

    await user.click(screen.getByTestId('release-export-offline-btn'));
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('检出明文密钥 sk-live-xxx');
    });
    expect(screen.queryByTestId('release-success-receipt')).toBeNull();
  });

  it('displays dual-layer version history (SemVer releases + draft snapshots) with diff comparison and rollback fork', async () => {
    const user = userEvent.setup();
    const onPreview = vi.fn();
    const onFork = vi.fn();

    const releases: ReleaseRecord[] = [
      {
        version: '1.0.0',
        releasedAt: '2026-12-28T12:00:00Z',
        releaseNotes: '首版发布',
        capabilityIds: ['mall.orders.detail'],
        sourcesDigest: 'sha256:s1',
        globalKBRefs: [],
        archivePath: './dist/mall-v1.0.0.fdepack.tar.gz',
        sha256: 'sha256-100',
      },
    ];
    const drafts: DraftSnapshotRecord[] = [
      {
        snapshotId: 'snap_1',
        commitHash: 'abc1234',
        message: 'feat: 新增退款能力草稿',
        createdAt: '2026-12-28T13:00:00Z',
        changedFiles: ['capabilities/mall.orders.refund.yaml'],
      },
    ];

    render(
      <VersionHistoryDrawer
        open
        releases={releases}
        drafts={drafts}
        currentCapabilityIds={['mall.orders.detail', 'mall.orders.refund']}
        onClose={vi.fn()}
        onPreviewVersion={onPreview}
        onForkVersion={onFork}
      />,
    );

    expect(screen.getByTestId('history-release-1.0.0')).toBeInTheDocument();
    await user.click(screen.getByTestId('history-diff-1.0.0'));
    expect(screen.getByTestId('history-diff-panel')).toHaveTextContent('mall.orders.refund');

    await user.click(screen.getByTestId('history-fork-1.0.0'));
    expect(onFork).toHaveBeenCalledWith('1.0.0');

    await user.click(screen.getByTestId('history-tab-drafts'));
    expect(screen.getByTestId('history-draft-snap_1')).toBeInTheDocument();
  });
});
