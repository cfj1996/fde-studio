import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { A2UIForm } from '@fde/a2ui-kit';
import { OpsSimulatorDrawer } from '../bizpack/components/OpsSimulatorDrawer';
import type { SimulateTurnResponse } from '../bizpack/bizPackStudioTypes';
import {
  bindStudioAppStateInvoke,
  hydrateStudioAppState,
  loadAppEnvironments,
  loadAppMcpServers,
  loadAppProjects,
  saveAppMcpServers,
  saveAppProjects,
  type StudioAppStateSnapshot,
} from '../bizpack/client/appStateBridge';

describe('D4: Studio Simulator live value-sets/uploads & Tauri AppData metadata bridge', () => {
  it('wires OpsSimulatorDrawer remote_select and media_gallery to simulateValueSet and simulateUpload', async () => {
    const user = userEvent.setup();
    const formWithAssets: A2UIForm = {
      draft_id: 'drf_assets',
      revision: 1,
      preferred_surface: 'right_pane',
      submit_action: 'finish_draft',
      sections: [
        {
          aspect: 'basic',
          op_id: 'mall.product.create_basic',
          title: '商品基础与素材',
          preferred_surface: 'right_pane',
          missing: [],
          rule_errors: [],
          fields: [
            {
              name: 'brand_id',
              label: '品牌',
              type: 'string',
              required: false,
              widget: 'remote_select',
              value_set: 'mall.product_tags',
              value: '',
            },
            {
              name: 'images',
              label: '商品主图',
              type: 'array',
              required: false,
              widget: 'media_gallery',
              upload_channel: 'mall.product_image_oss',
              value: [],
            },
          ],
        },
      ],
    };

    const simResp: SimulateTurnResponse = {
      session_id: 'sim_assets_1',
      reply: '已打开带远程搜索与图片上传的草稿。',
      raw_a2ui_form: formWithAssets,
      trace: [{ stage: 'draft', status: 'ok', summary: 'draft opened' }],
    };

    const onSimulateTurn = vi.fn(async () => simResp);
    const onSimulateValueSet = vi.fn(async () => ({
      items: [{ value: 'tag_1', label: '秋季热卖' }],
    }));
    const onSimulateUpload = vi.fn(async () => ({
      asset_id: 'sim_asset_01',
      url: 'https://sim.local/assets/mall.product_image_oss/hero.png',
    }));

    render(
      <OpsSimulatorDrawer
        packDir="/tmp/kp-mall"
        localEnv={{ baseUrl: 'http://127.0.0.1:8088', contextDefaults: { shop_id: 'S1' }, hasToken: true }}
        open
        fullscreen={false}
        inline
        onToggleOpen={() => {}}
        onToggleFullscreen={() => {}}
        onOpenLocalEnv={() => {}}
        onSimulateTurn={onSimulateTurn}
        onSimulateValueSet={onSimulateValueSet}
        onSimulateUpload={onSimulateUpload}
      />,
    );

    await user.click(screen.getByRole('button', { name: /场景 1/ }));
    await waitFor(() => expect(screen.getByTestId('sim-a2ui-form')).toBeInTheDocument());

    // Trigger remote_select search
    const searchInput = screen.getByPlaceholderText(/搜索|关键词/i);
    await user.type(searchInput, '热卖');
    await waitFor(() => {
      expect(onSimulateValueSet).toHaveBeenCalledWith(
        expect.objectContaining({
          pack_dir: '/tmp/kp-mall',
          value_set_id: 'mall.product_tags',
          q: '热卖',
        }),
      );
    });

    // Trigger media_gallery file upload
    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    expect(fileInput).toBeTruthy();
    const pngFile = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], 'hero.png', { type: 'image/png' });
    await user.upload(fileInput, pngFile);
    await waitFor(() => {
      expect(onSimulateUpload).toHaveBeenCalledWith(
        expect.objectContaining({
          pack_dir: '/tmp/kp-mall',
          channel_id: 'mall.product_image_oss',
          filename: 'hero.png',
        }),
        pngFile,
      );
    });
  });

  it('persists projects, environments, and MCP servers to Tauri AppData commands instead of localStorage', async () => {
    window.localStorage.clear();
    let diskState: StudioAppStateSnapshot = {
      projects: [{
        id: 'mall', packDir: '/disk/mall', name: 'Disk Mall', version: '1.0.0', currentProdVersion: '1.0.0',
        inScopeCount: 1, totalScopeCount: 1, unresolvedConflicts: 0, driftedCount: 0, updatedAt: '2026-12-31T00:00:00Z',
      }],
      environments: {
        '/disk/mall': {
          activeEnvId: 'env_local',
          environments: [{ id: 'env_local', name: '本地环境', kind: 'local', baseUrl: 'http://127.0.0.1:8088', contextDefaults: {}, hasToken: false }],
        },
      },
      mcpServers: { '/disk/mall': [] },
    };

    const mockInvoke = async <T,>(cmd: string, args?: Record<string, unknown>): Promise<T> => {
      if (cmd === 'studio_load_app_state') {
        return structuredClone(diskState) as unknown as T;
      }
      if (cmd === 'studio_save_app_state') {
        diskState = structuredClone(args?.state as StudioAppStateSnapshot);
        return structuredClone(diskState) as unknown as T;
      }
      throw new Error(`unexpected cmd ${cmd}`);
    };

    try {
      await hydrateStudioAppState(mockInvoke);
      expect(loadAppProjects()).toHaveLength(1);
      expect(loadAppProjects()[0].packDir).toBe('/disk/mall');
      expect(loadAppEnvironments()['/disk/mall'].activeEnvId).toBe('env_local');

      saveAppProjects([
        ...loadAppProjects(),
        {
          id: 'wms', packDir: '/disk/wms', name: 'Disk WMS', version: '1.0.0', currentProdVersion: '',
          inScopeCount: 0, totalScopeCount: 0, unresolvedConflicts: 0, driftedCount: 0, updatedAt: '2026-12-31T00:00:00Z',
        },
      ]);
      saveAppMcpServers('/disk/mall', [{ id: 'm1', name: 'ERP MCP', transport: 'http', endpoint: 'http://127.0.0.1:9000/mcp', enabled: true }]);

      await waitFor(() => expect(diskState.projects).toHaveLength(2));
      expect(loadAppMcpServers('/disk/mall')[0].name).toBe('ERP MCP');
      // Zero leakage to browser localStorage when Tauri AppData bridge is bound!
      expect(window.localStorage.length).toBe(0);
    } finally {
      bindStudioAppStateInvoke(null);
    }
  });
});
