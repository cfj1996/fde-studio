import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import { SourcesDrawer } from '../../map/SourcesDrawer';
import { FeatureOperationsSection } from '../../map/inspector/FeatureOperationsSection';
import { EvidenceUpgradeCard } from '../EvidenceUpgradeCard';

describe('WorkbenchIntegrity (T042 · FR-006 / FR-014)', () => {
  it('renders ZERO legacy 3-way full-map generation buttons or ai_plan tab in SourcesDrawer', () => {
    render(
      <SourcesDrawer
        open
        packDir="/tmp/pack"
        sources={[
          {
            sourceId: 's1',
            kind: 'code_repo',
            name: 'mall-repo',
            locator: '/tmp/mall',
            digest: 'sha256:abcdef0123456789abcdef',
            status: 'ready',
            factCount: 120,
            lastSyncedAt: '2026-12-29T00:00:00Z',
          },
        ]}
        activeJobs={{}}
        onClose={vi.fn()}
        onAddSource={vi.fn()}
        onControlJob={vi.fn()}
        onImportTraffic={vi.fn()}
      />,
    );

    // Legacy 3-way map generation buttons MUST NOT exist
    expect(screen.queryByTestId('trigger-initialize-map-btn')).toBeNull();
    expect(screen.queryByTestId('trigger-incremental-diff-btn')).toBeNull();
    expect(screen.queryByTestId('open-ai-intent-plan-btn')).toBeNull();
    expect(screen.queryByTestId('sources-tab-ai-plan')).toBeNull();

    // New whitelist HAR/cURL traffic import tab MUST exist
    expect(screen.getByTestId('sources-tab-traffic')).toBeTruthy();
  });

  it('renders ZERO manual click-to-light buttons without runtime_receipts', () => {
    render(
      <div>
        <FeatureOperationsSection
          operations={[
            {
              opKey: 'op:POST /api/inventory/adjust',
              method: 'POST',
              path: '/api/inventory/adjust',
              relation: 'owned',
              lightState: 'dark',
              contractStatus: 'confirmed',
              paramSkeleton: [],
              callSites: [],
            },
          ]}
        />
        <EvidenceUpgradeCard evidenceTier="source_confirmed" receipt={null} />
      </div>,
    );

    expect(screen.queryByTestId('op-light-toggle-op:POST /api/inventory/adjust')).toBeNull();
    expect(screen.queryByRole('button', { name: /点亮/ })).toBeNull();
    expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('source_confirmed');
  });
});
