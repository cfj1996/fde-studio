import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { loadWorkbenchLayout, saveWorkbenchLayout } from '../../../state/workbenchLayoutStore';
import { GlobalSearchModal, type CommandPaletteAction } from '../../shell/GlobalSearchModal';
import { FullscreenMapStage } from '../FullscreenMapStage';
import { createInMemoryStudioEngineBridge } from '../../../ipc/studioEngineBridge';
import type { BusinessPack } from '../../../types/packContract';
import type { ProjectCardSummary } from '../../../types/workbench';

const DEMO_PACK: BusinessPack = {
  manifest: { id: 'demo', name: 'Demo', namespace: 'order', version: '0.0.0-draft' },
  capabilities: {},
  connectors: {},
  surfaces: {},
  knowledge_docs: {},
};

const DEMO_PROJECT: ProjectCardSummary = {
  projectId: 'proj_ide_test',
  tenantId: 't1',
  name: 'IDE 工作台测试',
  namespace: 'order',
  packDir: './packs/ide-test',
  sourceCount: 1,
  litCount: 0,
  totalCount: 0,
  pendingProposalCount: 0,
  updatedAt: '2026-12-28T00:00:00Z',
};

describe('Task 11: WorkbenchLayoutStore, Command Palette & IDE Shell (BDD #9, #19, #20; Review Focus #2 & #3)', () => {
  it('persists layout per project and clamps/recovers safely from corrupt JSON or narrow viewport (Review Focus #3)', () => {
    localStorage.setItem('fde.workbench.layout.v1.corrupt', '{not-valid-json');
    const recovered = loadWorkbenchLayout('corrupt', 1440);
    expect(recovered.outlineOpen).toBe(true);
    expect(recovered.outlineWidth).toBe(260);
    expect(recovered.problemsOpen).toBe(true);

    // Narrow window (< 1280px) auto-collapses outline and guarantees center canvas >= 360px
    saveWorkbenchLayout('proj_wide', {
      outlineOpen: true,
      outlineWidth: 700,
      inspectorOpen: true,
      inspectorWidth: 700,
      problemsOpen: true,
      problemsHeight: 200,
    });
    const clamped = loadWorkbenchLayout('proj_wide', 1024);
    expect(clamped.outlineOpen).toBe(false);
    expect(1024 - (clamped.inspectorOpen ? clamped.inspectorWidth : 0)).toBeGreaterThanOrEqual(360);
  });

  it('filters and executes commands in unified ⌘K Command Palette (BDD #20)', async () => {
    const onGlobalKb = vi.fn();
    const onHistory = vi.fn();
    const commands: CommandPaletteAction[] = [
      { id: 'global_kb', label: '切换至公司知识库', keywords: '公司知识库 global kb', run: onGlobalKb },
      { id: 'history', label: '版本历史', keywords: '版本 history', run: onHistory },
    ];

    render(
      <GlobalSearchModal
        open
        commands={commands}
        onClose={vi.fn()}
        onSearch={async () => ({ hits: [], elapsedMs: 1 })}
        onSelectHit={vi.fn()}
      />,
    );

    const input = screen.getByTestId('global-search-input');
    fireEvent.change(input, { target: { value: '公司知识库' } });
    expect(screen.getByTestId('palette-cmd-global_kb')).toBeInTheDocument();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onGlobalKb).toHaveBeenCalledTimes(1);

    fireEvent.change(input, { target: { value: '版本' } });
    expect(screen.getByTestId('palette-cmd-history')).toBeInTheDocument();
    fireEvent.click(screen.getByTestId('palette-cmd-history'));
    expect(onHistory).toHaveBeenCalledTimes(1);
  });

  it('renders IDE workbench without ☰ menu (BDD #19), toggles outline with ⌘B (BDD #9), and ignores F inside input (Review Focus #2)', async () => {
    localStorage.clear();
    Object.defineProperty(window, 'innerWidth', { value: 1440, configurable: true });
    const bridge = createInMemoryStudioEngineBridge({
      projects: [{ summary: DEMO_PROJECT, pack: DEMO_PACK, nodes: [], edges: [] }],
    });

    const { unmount } = render(
      <FullscreenMapStage
        project={DEMO_PROJECT}
        pack={DEMO_PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('ide-step-bar')).toBeInTheDocument());
    expect(screen.queryByTestId('map-menu-trigger')).toBeNull();
    expect(screen.getByTestId('outline-tree-panel')).toBeInTheDocument();

    // ⌘B collapses outline and persists per project
    fireEvent.keyDown(window, { key: 'b', metaKey: true });
    expect(screen.queryByTestId('outline-tree-panel')).toBeNull();
    unmount();

    render(
      <FullscreenMapStage
        project={DEMO_PROJECT}
        pack={DEMO_PACK}
        globalDocs={[]}
        localOverrides={{}}
        engineBridge={bridge}
        onPackChange={vi.fn()}
        onLocalOverridesChange={vi.fn()}
        onBackToProjects={vi.fn()}
        onOpenGlobalKb={vi.fn()}
        onPromoteToGlobalKb={vi.fn()}
      />,
    );
    await waitFor(() => expect(screen.getByTestId('ide-step-bar')).toBeInTheDocument());
    expect(screen.queryByTestId('outline-tree-panel')).toBeNull();

    // Review Focus #2: typing F inside an input MUST NOT trigger fit
    const zoomBefore = screen.getByTestId('map-zoom-pct').textContent;
    const inp = document.createElement('input');
    document.body.appendChild(inp);
    inp.focus();
    fireEvent.keyDown(inp, { key: 'f' });
    expect(screen.getByTestId('map-zoom-pct').textContent).toBe(zoomBefore);
    inp.remove();
  });
});
