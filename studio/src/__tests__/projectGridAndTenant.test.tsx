import React, { useEffect, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createInMemoryStudioEngineBridge } from '../ipc/studioEngineBridge';
import { DEFAULT_TENANTS, TenantStore } from '../state/tenantStore';
import { TopEntryShell } from '../components/shell/TopEntryShell';
import { ProjectGridPage } from '../components/shell/ProjectGridPage';
import type { ProjectCardSummary, TopEntryTab } from '../types/workbench';

function buildSeedBridge() {
  return createInMemoryStudioEngineBridge({
    projects: [
      {
        summary: {
          projectId: 'proj_mall_a',
          tenantId: 'tenant_acme',
          name: '商城履约系统',
          namespace: 'mall',
          packDir: './packs/mall',
          sourceCount: 4,
          sourceSummary: '4 个资料源（OpenAPI / 文档）',
          litCount: 6,
          totalCount: 24,
          pendingProposalCount: 2,
          latestReleaseVersion: '1.0.0',
          updatedAt: '2026-12-28T10:00:00Z',
        },
      },
      {
        summary: {
          projectId: 'proj_wms_b',
          tenantId: 'tenant_nova',
          name: '诺瓦仓储中台',
          namespace: 'wms',
          packDir: './packs/wms',
          sourceCount: 2,
          sourceSummary: '2 个资料源',
          litCount: 1,
          totalCount: 8,
          pendingProposalCount: 0,
          latestReleaseVersion: null,
          updatedAt: '2026-12-28T09:00:00Z',
        },
      },
    ],
  });
}

describe('US1: Dual-Entry TopEntryShell, Tenant Isolation & ProjectGridPage', () => {
  it('renders ONLY 2 top-level entries, creates a project via the first dashed card, filters cards, and imports an archive', async () => {
    const user = userEvent.setup();
    const bridge = buildSeedBridge();
    const tenantStore = new TenantStore(DEFAULT_TENANTS, 'tenant_acme');
    const onOpenProject = vi.fn();

    const Harness: React.FC = () => {
      const [activeEntry, setActiveEntry] = useState<TopEntryTab>('projects');
      const [projects, setProjects] = useState<ProjectCardSummary[]>([]);
      const [tenantId, setTenantId] = useState(tenantStore.getActiveTenant().tenantId);

      useEffect(() => {
        void bridge.workspaceListProjects(tenantId).then((res) => setProjects(res.projects));
      }, [tenantId]);

      const activeTenant = tenantStore.getActiveTenant();

      return (
        <TopEntryShell
          tenants={DEFAULT_TENANTS}
          activeTenant={activeTenant}
          activeEntry={activeEntry}
          authSession={null}
          onSelectEntry={setActiveEntry}
          onRequestSwitchTenant={(nextId) => {
            tenantStore.requestTenantSwitch(nextId);
            setTenantId(nextId);
          }}
          onOpenAuth={vi.fn()}
        >
          {activeEntry === 'projects' ? (
            <ProjectGridPage
              tenant={activeTenant}
              projects={projects}
              isOffline
              onCreateProject={async (input) => {
                const { project } = await bridge.workspaceCreateProject(input);
                setProjects((prev) => [project, ...prev]);
                onOpenProject(project);
              }}
              onOpenProject={onOpenProject}
              onImportArchive={async (input) => {
                const res = await bridge.workspaceImportArchive(input);
                setProjects((prev) => [res.project, ...prev]);
                onOpenProject(res.project);
              }}
              onRenameProject={async (projectId, newName) => {
                const { project } = await bridge.workspaceRenameProject(tenantId, projectId, newName);
                setProjects((prev) => prev.map((p) => (p.projectId === projectId ? project : p)));
              }}
              onRemoveProject={async (projectId) => {
                await bridge.workspaceRemoveProject(tenantId, projectId);
                setProjects((prev) => prev.filter((p) => p.projectId !== projectId));
              }}
            />
          ) : (
            <div data-testid="kb-placeholder">公司知识库视图</div>
          )}
        </TopEntryShell>
      );
    };

    render(<Harness />);

    // Verify ONLY 2 top-level entries exist
    const nav = screen.getByTestId('top-entry-nav');
    const navButtons = within(nav).getAllByRole('button');
    expect(navButtons).toHaveLength(2);
    expect(navButtons[0]).toHaveTextContent('项目管理');
    expect(navButtons[1]).toHaveTextContent('公司知识库');

    // Offline banner is visible when not signed in
    expect(screen.getByTestId('offline-mode-banner')).toBeInTheDocument();

    // Verify Company A sees ONLY its own project and NOT Company B's project
    await waitFor(() => {
      expect(screen.getByTestId('project-card-proj_mall_a')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('project-card-proj_wms_b')).toBeNull();
    expect(screen.getByTestId('lighting-progress-proj_mall_a')).toHaveTextContent('6 / 24');
    expect(screen.getByTestId('proposal-badge-proj_mall_a')).toHaveTextContent('2 待合并');
    expect(screen.getByTestId('release-badge-proj_mall_a')).toHaveTextContent('v1.0.0');

    // Verify first card is the dashed "新增项目" card
    const grid = screen.getByTestId('project-card-grid');
    expect(grid.firstElementChild).toHaveAttribute('data-testid', 'new-project-card');

    // Create a new blank project via modal
    await user.click(screen.getByTestId('new-project-card'));
    await user.type(screen.getByTestId('create-project-name-input'), '财务对账中心');
    const nsInput = screen.getByTestId('create-project-namespace-input');
    await user.clear(nsInput);
    await user.type(nsInput, 'finance');
    await user.click(screen.getByTestId('create-project-submit-btn'));

    await waitFor(() => {
      expect(onOpenProject).toHaveBeenCalledWith(
        expect.objectContaining({ name: '财务对账中心', namespace: 'finance' }),
      );
    });

    // Filter by status = released
    await user.selectOptions(screen.getByTestId('project-status-filter'), 'released');
    expect(screen.getByTestId('project-card-proj_mall_a')).toBeInTheDocument();
    expect(screen.queryByText('财务对账中心')).toBeNull();
    await user.selectOptions(screen.getByTestId('project-status-filter'), 'all');

    // Import archive in readonly_preview mode
    await user.click(screen.getByTestId('import-archive-btn'));
    await user.click(screen.getByTestId('import-archive-submit-btn'));
    await waitFor(() => {
      expect(onOpenProject).toHaveBeenCalledWith(
        expect.objectContaining({ readOnly: true }),
      );
    });

    // Switch top-level entry to 公司知识库
    await user.click(screen.getByTestId('top-entry-global-kb'));
    expect(screen.getByTestId('kb-placeholder')).toBeInTheDocument();
  });

  it('guards unsaved L3 draft before switching company tenant and wipes previous tenant caches on confirm', async () => {
    const user = userEvent.setup();
    const bridge = buildSeedBridge();
    const tenantStore = new TenantStore(DEFAULT_TENANTS, 'tenant_acme');
    tenantStore.setL3DraftDirty(true);

    const resetSpy = vi.fn();
    tenantStore.registerResetHook(resetSpy);
    const saveDraftSpy = vi.fn();

    const Harness: React.FC = () => {
      const [, setTick] = useState(0);
      const [projects, setProjects] = useState<ProjectCardSummary[]>([]);
      const activeTenant = tenantStore.getActiveTenant();
      const pendingId = tenantStore.getState().pendingSwitchTenantId;
      const pendingTenant = pendingId
        ? DEFAULT_TENANTS.find((t) => t.tenantId === pendingId) ?? null
        : null;

      useEffect(() => {
        return tenantStore.subscribe(() => setTick((t) => t + 1));
      }, []);

      useEffect(() => {
        setProjects([]);
        void bridge.workspaceListProjects(activeTenant.tenantId).then((r) => setProjects(r.projects));
      }, [activeTenant.tenantId]);

      return (
        <TopEntryShell
          tenants={DEFAULT_TENANTS}
          activeTenant={activeTenant}
          activeEntry="projects"
          authSession={null}
          pendingSwitchTenant={pendingTenant}
          onSelectEntry={vi.fn()}
          onRequestSwitchTenant={(nextId) => tenantStore.requestTenantSwitch(nextId)}
          onConfirmSwitchTenant={(saveFirst) => {
            if (saveFirst) saveDraftSpy();
            tenantStore.confirmPendingSwitch();
          }}
          onCancelSwitchTenant={() => tenantStore.cancelPendingSwitch()}
          onOpenAuth={vi.fn()}
        >
          <ProjectGridPage
            tenant={activeTenant}
            projects={projects}
            onCreateProject={vi.fn()}
            onOpenProject={vi.fn()}
            onImportArchive={vi.fn()}
            onRenameProject={vi.fn()}
            onRemoveProject={vi.fn()}
          />
        </TopEntryShell>
      );
    };

    render(<Harness />);
    await waitFor(() => {
      expect(screen.getByTestId('project-card-proj_mall_a')).toBeInTheDocument();
    });

    // Attempt switch while L3 draft is dirty -> confirmation modal blocks immediate switch
    await user.selectOptions(screen.getByTestId('tenant-switcher'), 'tenant_nova');
    expect(screen.getByTestId('tenant-switch-dirty-modal')).toBeInTheDocument();
    expect(resetSpy).not.toHaveBeenCalled();

    // Confirm auto-save & switch -> triggers saveDraft + reset hook + loads ONLY Company B assets
    await user.click(screen.getByTestId('tenant-switch-save-btn'));
    expect(saveDraftSpy).toHaveBeenCalledTimes(1);
    expect(resetSpy).toHaveBeenCalledWith('tenant_nova', 'tenant_acme');

    await waitFor(() => {
      expect(screen.getByTestId('project-card-proj_wms_b')).toBeInTheDocument();
    });
    expect(screen.queryByTestId('project-card-proj_mall_a')).toBeNull();
  });
});
