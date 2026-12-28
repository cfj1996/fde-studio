import { describe, expect, it, vi } from 'vitest';
import {
  createInMemoryStudioEngineBridge,
  createStudioEngineBridge,
} from '../ipc/studioEngineBridge';

describe('studioEngineBridge Tauri IPC response normalization', () => {
  it('normalizes Rust proposalsList (beforeJson/proposedJson), sourceListUnmappedFacts (payloadJson), mapRunDomainLayout (updatedNodes), and mapQueryViewport/mapMutateNode (MissingCheckItem)', async () => {
    const invokeMock = vi.fn(async (cmd: string) => {
      if (cmd === 'proposals_list') {
        return {
          items: [
            {
              proposalId: 'prop_1',
              sourceId: 'src_1',
              domainId: 'dom.orders',
              kind: 'conflict',
              targetType: 'node',
              targetId: 'order.refund',
              fieldPath: 'title',
              summary: '标题冲突',
              beforeJson: '人工标题',
              proposedJson: '新资料标题',
              manualLocked: true,
              status: 'pending',
              createdAt: '2026-12-28T10:00:00Z',
            },
          ],
          total: 1,
        };
      }
      if (cmd === 'source_list_unmapped_facts') {
        return {
          items: [
            {
              factId: 'openapi:mall:GET:/orders',
              sourceId: 'src_1',
              factType: 'endpoint',
              title: '查询订单',
              anchor: 'GET /orders',
              digest: 'sha256:1',
              payloadJson: JSON.stringify({ method: 'GET', path: '/orders' }),
              mappedCount: 0,
              ignored: false,
            },
          ],
          total: 1,
        };
      }
      if (cmd === 'map_run_domain_layout') {
        return { updatedNodes: 42, domainIds: ['dom.orders'], elapsedMs: 3.1 };
      }
      if (cmd === 'map_query_viewport') {
        return {
          lodLevel: 2,
          nodes: [
            {
              nodeId: 'order.refund',
              level: 2,
              domainId: 'dom.orders',
              title: '发起退款',
              lightState: 'warm',
              excluded: false,
              origin: 'extracted',
              reviewStatus: 'unreviewed',
              lockedFields: [],
              missing: [
                {
                  code: 'WRITE_SAFETY_INCOMPLETE',
                  message: '缺少 readback_endpoint',
                  fieldPath: 'readback_endpoint',
                },
              ],
              missingCount: 1,
              factCount: 2,
              litChildCount: 0,
              totalChildCount: 0,
              x: 0,
              y: 0,
              w: 240,
              h: 112,
              updatedAt: '2026-12-28T10:00:00Z',
            },
          ],
          edges: [],
          stats: { totalCount: 1, litCount: 0, releasedCount: 0, pendingProposals: 1 },
        };
      }
      if (cmd === 'map_mutate_node') {
        return {
          node: {
            nodeId: 'order.refund',
            level: 2,
            domainId: 'dom.orders',
            title: '发起部分退款',
            lightState: 'warm',
            excluded: false,
            origin: 'extracted',
            reviewStatus: 'unreviewed',
            lockedFields: ['title'],
            missing: [{ code: 'UNREVIEWED_CHANGES', message: '需人工复核' }],
            missingCount: 1,
            factCount: 2,
            litChildCount: 0,
            totalChildCount: 0,
            x: 0,
            y: 0,
            w: 240,
            h: 112,
            updatedAt: '2026-12-28T10:00:00Z',
          },
          domainStats: { domainId: 'dom.orders', litCount: 0, totalCount: 1 },
        };
      }
      if (cmd === 'release_package_and_record') {
        return {
          release: null,
          packageReport: {
            ok: false,
            files_count: 0,
            checks: [{ name: 'secret_scan', passed: false }],
            errors: ['secret_scan failed: leaked key'],
          },
        };
      }
      throw new Error(`Unexpected command ${cmd}`);
    });

    const bridge = createStudioEngineBridge(
      createInMemoryStudioEngineBridge(),
      invokeMock as unknown as <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>,
    );

    const propsRes = await bridge.proposalsList({ packDir: './p', page: 1, pageSize: 20 });
    expect(propsRes.items[0].beforeValue).toBe('人工标题');
    expect(propsRes.items[0].proposedValue).toBe('新资料标题');

    const factsRes = await bridge.sourceListUnmappedFacts({ packDir: './p', page: 1, pageSize: 20 });
    expect(factsRes.items[0].payload).toEqual({ method: 'GET', path: '/orders' });

    const layoutRes = await bridge.mapRunDomainLayout({ packDir: './p' });
    expect(layoutRes.updated).toBe(42);

    const vpRes = await bridge.mapQueryViewport({
      packDir: './p',
      bounds: { minX: -100, minY: -100, maxX: 500, maxY: 500 },
      zoom: 1,
    });
    expect(vpRes.nodes[0].missing[0]).toMatchObject({
      code: 'WRITE_SAFETY_INCOMPLETE',
      passed: false,
      detail: '缺少 readback_endpoint',
      jumpSection: 'surface_guardrails',
    });

    const mutRes = await bridge.mapMutateNode({
      packDir: './p',
      nodeId: 'order.refund',
      patch: { title: '发起部分退款' },
      lockFields: ['title'],
    });
    expect(mutRes.node.missing[0]).toMatchObject({
      code: 'UNREVIEWED_CHANGES',
      passed: false,
      detail: '需人工复核',
      jumpSection: 'review',
    });

    const pkgRes = await bridge.releasePackageAndRecord({
      packDir: './p',
      version: '1.0.0',
      capabilityIds: ['order.refund'],
      releaseNotes: 'test',
      outPath: './dist/p.fdepack.tar.gz',
    });
    expect(pkgRes.release).toBeNull();
    expect(pkgRes.packageReport.ok).toBe(false);
    expect(pkgRes.packageReport.errors).toContain('secret_scan failed: leaked key');
  });

  it('wires sourcePickLocalPaths, sourceInspectLocalPaths, sourceProbeMcp, and sourceRemove to exact Tauri command names and works in memory fallback', async () => {
    const calls: Array<{ cmd: string; args?: Record<string, unknown> }> = [];
    const invokeMock = vi.fn(async (cmd: string, args?: Record<string, unknown>) => {
      calls.push({ cmd, args });
      if (cmd === 'source_pick_local_paths') return { paths: ['/tmp/my-repo'] };
      if (cmd === 'source_inspect_local_paths') {
        return {
          items: [
            {
              path: '/tmp/my-repo',
              name: 'my-repo',
              isDir: true,
              detectedKind: 'code_repo',
              summary: '文件夹',
            },
          ],
        };
      }
      if (cmd === 'source_probe_mcp') {
        return {
          ok: true,
          serverName: 'dev-mcp',
          toolsCount: 1,
          resourcesCount: 0,
          tools: [{ name: 'ping' }],
        };
      }
      if (cmd === 'source_remove') return { removed: true };
      if (cmd === 'source_list') {
        return {
          sources: [
            {
              sourceId: 'src_1',
              kind: 'code_repo',
              name: 'my-repo',
              locator: '/tmp/my-repo',
              digest: 'sha256:repo',
              status: 'ready',
              factCount: 12,
              lastSyncedAt: '2026-12-28T16:00:00Z',
            },
          ],
        };
      }
      throw new Error(`Unexpected ${cmd}`);
    });

    const tauriBridge = createStudioEngineBridge(
      createInMemoryStudioEngineBridge(),
      invokeMock as unknown as <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>,
    );

    const picked = await tauriBridge.sourcePickLocalPaths('folder');
    expect(picked.paths).toEqual(['/tmp/my-repo']);
    const inspected = await tauriBridge.sourceInspectLocalPaths(picked.paths);
    expect(inspected.items[0].detectedKind).toBe('code_repo');
    const probed = await tauriBridge.sourceProbeMcp({
      transport: 'http',
      endpoint: 'http://127.0.0.1:8787/mcp',
    });
    expect(probed.ok).toBe(true);
    const listed = await tauriBridge.listSources?.('./p');
    expect(listed).toHaveLength(1);
    expect(listed?.[0].sourceId).toBe('src_1');
    const removed = await tauriBridge.sourceRemove('./p', 'src_1');
    expect(removed.removed).toBe(true);

    expect(calls.map((c) => c.cmd)).toEqual([
      'source_pick_local_paths',
      'source_inspect_local_paths',
      'source_probe_mcp',
      'source_list',
      'source_remove',
    ]);

    // Verify in-memory fallback removes source and cascades facts cleanly
    const mem = createInMemoryStudioEngineBridge();
    const added = await mem.sourceAddAndIndex({
      packDir: './mem-pack',
      kind: 'openapi',
      name: 'Test OAS',
      locator: './oas.yaml',
    });
    expect(await mem.listSources?.('./mem-pack')).toHaveLength(1);
    const del = await mem.sourceRemove('./mem-pack', added.source.sourceId);
    expect(del.removed).toBe(true);
    expect(await mem.listSources?.('./mem-pack')).toHaveLength(0);
  });

  it('wires mapListProblems, mapBatchMarkReviewed, mapListChildren, and openInEditor in both Tauri client and in-memory fallback', async () => {
    const mem = createInMemoryStudioEngineBridge({
      projects: [
        {
          summary: {
            projectId: 'p1',
            tenantId: 't1',
            name: 'Demo',
            namespace: 'order',
            packDir: './p1',
            sourceCount: 1,
            litCount: 0,
            totalCount: 2,
            pendingProposalCount: 0,
            updatedAt: '2026-12-28T00:00:00Z',
          },
          pack: {
            manifest: { id: 'p1', name: 'Demo', namespace: 'order', version: '0.0.0-draft' },
            capabilities: {},
            connectors: {},
            surfaces: {},
            knowledge_docs: {},
          },
          nodes: [
            {
              nodeId: 'dom.orders',
              parentId: null,
              level: 0,
              domainId: 'dom.orders',
              title: '订单域',
              lightState: 'warm',
              excluded: false,
              origin: 'extracted',
              reviewStatus: 'unreviewed',
              lockedFields: [],
              missing: [],
              missingCount: 0,
              factCount: 1,
              litChildCount: 0,
              totalChildCount: 2,
              x: 0,
              y: 0,
              w: 900,
              h: 500,
              updatedAt: '2026-12-28T00:00:00Z',
            },
            {
              nodeId: 'mod.orders.refund',
              parentId: 'dom.orders',
              level: 1,
              domainId: 'dom.orders',
              title: '售后模块',
              lightState: 'warm',
              excluded: false,
              origin: 'extracted',
              reviewStatus: 'unreviewed',
              lockedFields: [],
              missing: [],
              missingCount: 0,
              factCount: 1,
              litChildCount: 0,
              totalChildCount: 2,
              x: 40,
              y: 60,
              w: 400,
              h: 240,
              updatedAt: '2026-12-28T00:00:00Z',
            },
            {
              nodeId: 'order.cfg',
              parentId: 'mod.orders.refund',
              level: 2,
              domainId: 'dom.orders',
              title: '缺权限功能',
              lightState: 'warm',
              excluded: false,
              origin: 'extracted',
              reviewStatus: 'unreviewed',
              lockedFields: [],
              missing: [
                { code: 'MISSING_PERMISSIONS', passed: false, label: '缺权限标识', detail: '缺权限', jumpSection: 'permissions' },
                { code: 'UNREVIEWED_CHANGES', passed: false, label: '待人工确认', detail: '待审', jumpSection: 'review' },
              ],
              missingCount: 2,
              factCount: 1,
              litChildCount: 0,
              totalChildCount: 0,
              x: 60,
              y: 100,
              w: 264,
              h: 116,
              updatedAt: '2026-12-28T00:00:00Z',
            },
            {
              nodeId: 'order.rev',
              parentId: 'mod.orders.refund',
              level: 2,
              domainId: 'dom.orders',
              title: '仅待审功能',
              lightState: 'warm',
              excluded: false,
              origin: 'extracted',
              reviewStatus: 'unreviewed',
              lockedFields: [],
              missing: [
                { code: 'UNREVIEWED_CHANGES', passed: false, label: '待人工确认', detail: '待审', jumpSection: 'review' },
              ],
              missingCount: 1,
              factCount: 1,
              litChildCount: 0,
              totalChildCount: 0,
              x: 340,
              y: 100,
              w: 264,
              h: 116,
              updatedAt: '2026-12-28T00:00:00Z',
            },
          ],
          edges: [],
        },
      ],
    });

    const cfgPage = await mem.mapListProblems({ packDir: './p1', tab: 'config_missing', limit: 10 });
    expect(cfgPage.totals.configMissingNodes).toBe(1);
    expect(cfgPage.totals.unreviewedOnlyNodes).toBe(1);
    expect(cfgPage.items[0].nodeId).toBe('order.cfg');
    expect(cfgPage.items[0].breadcrumb).toEqual(['订单域', '售后模块']);

    const batch = await mem.mapBatchMarkReviewed({ packDir: './p1', nodeIds: ['order.rev'] });
    expect(batch.updatedCount).toBe(1);
    const revAfter = await mem.mapListProblems({ packDir: './p1', tab: 'unreviewed_only', limit: 10 });
    expect(revAfter.totals.unreviewedOnlyNodes).toBe(0);

    const rootChildren = await mem.mapListChildren({ packDir: './p1', parentId: null });
    expect(rootChildren.items).toHaveLength(1);
    expect(rootChildren.items[0]).toMatchObject({ nodeId: 'dom.orders', problemCount: 1, childCount: 1 });

    await expect(
      mem.openInEditor({ packDir: './p1', filePath: '../../etc/passwd' }),
    ).rejects.toThrow();
    const openRes = await mem.openInEditor({ packDir: './p1', filePath: 'src/refund.go', line: 42 });
    expect(openRes).toEqual({ opened: false, resolvedPath: 'src/refund.go:42', fallback: 'copied_to_clipboard' });

    // Critical #1 (fallback): featureUpdatePermissionKey clears MISSING_PERMISSIONS & moves node to unreviewed_only
    await mem.featureUpdatePermissionKey('./p1', 'order.cfg', 'order:refund');
    const afterPermCfg = await mem.mapListProblems({ packDir: './p1', tab: 'config_missing', limit: 10 });
    expect(afterPermCfg.totals.configMissingNodes).toBe(0);
    expect(afterPermCfg.totals.unreviewedOnlyNodes).toBe(1);

    // Important #4 (fallback): mapGetNode fetches single node by ID regardless of viewport
    const fetched = await mem.mapGetNode('./p1', 'order.cfg');
    expect(fetched?.nodeId).toBe('order.cfg');
  });
});
