import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SourcesDrawer } from '../components/map/SourcesDrawer';
import { UnmappedFactsTray } from '../components/map/UnmappedFactsTray';
import { ChangeProposalsDrawer } from '../components/diff/ChangeProposalsDrawer';
import type {
  ChangeProposalView,
  IngestionProgressEvent,
  LocalPathInspection,
  McpProbeResult,
  SourceFactView,
  SourceRecord,
} from '../types/workbench';

describe('US3: Redesigned 3-Mode SourcesDrawer (Local Drag-Drop/Picker, Remote URL, Dedicated MCP) + Unmapped + Diff', () => {
  it('supports local folder drag-drop & native OS picker auto-detection, async job pause, source remove, and map init/diff', async () => {
    const user = userEvent.setup();
    const onAddSource = vi.fn();
    const onRemoveSource = vi.fn();
    const onControlJob = vi.fn();
    const onGenerateMap = vi.fn();
    const onPickLocalPaths = vi.fn(async (mode: 'folder' | 'files') =>
      mode === 'folder' ? ['/Users/dev/repos/mall-backend'] : ['/Users/dev/specs/mall-openapi.yaml'],
    );
    const onInspectLocalPaths = vi.fn(
      async (paths: string[]): Promise<LocalPathInspection[]> =>
        paths.map((p) =>
          p.endsWith('.yaml')
            ? {
                path: p,
                name: 'mall-openapi.yaml',
                isDir: false,
                detectedKind: 'openapi',
                summary: 'OpenAPI 3.0 契约',
              }
            : {
                path: p,
                name: 'mall-backend',
                isDir: true,
                detectedKind: 'code_repo',
                summary: '代码仓库（42 文件）',
              },
        ),
    );

    const sources: SourceRecord[] = [
      {
        sourceId: 'src_repo_1',
        kind: 'code_repo',
        name: '订单后端 Go 仓库',
        locator: '../order-service',
        digest: 'sha256:abc1234567890',
        status: 'indexing',
        factCount: 120,
        lastSyncedAt: '2026-12-28T10:00:00Z',
        activeJobId: 'job_repo_1',
      },
    ];
    const jobs: Record<string, IngestionProgressEvent> = {
      job_repo_1: {
        jobId: 'job_repo_1',
        sourceId: 'src_repo_1',
        status: 'running',
        processed: 45,
        total: 100,
        currentItem: 'internal/order/refund.go',
      },
    };

    render(
      <SourcesDrawer
        open
        sources={sources}
        activeJobs={jobs}
        onClose={vi.fn()}
        onAddSource={onAddSource}
        onRemoveSource={onRemoveSource}
        onPickLocalPaths={onPickLocalPaths}
        onInspectLocalPaths={onInspectLocalPaths}
        onControlJob={onControlJob}
        onGenerateMap={onGenerateMap}
      />,
    );

    // Pause active ingestion job & remove source
    expect(screen.getByTestId('job-progress-job_repo_1')).toHaveTextContent('45%');
    await user.click(screen.getByTestId('job-pause-job_repo_1'));
    expect(onControlJob).toHaveBeenCalledWith('job_repo_1', 'pause');

    await user.click(screen.getByTestId('source-remove-src_repo_1'));
    expect(onRemoveSource).toHaveBeenCalledWith('src_repo_1');

    // Pick local folder via native OS dialog -> inspect -> auto-add as code_repo
    await user.click(screen.getByTestId('pick-local-folder-btn'));
    await waitFor(() => {
      expect(onPickLocalPaths).toHaveBeenCalledWith('folder');
      expect(onInspectLocalPaths).toHaveBeenCalledWith(['/Users/dev/repos/mall-backend']);
      expect(onAddSource).toHaveBeenCalledWith({
        kind: 'code_repo',
        name: 'mall-backend',
        locator: '/Users/dev/repos/mall-backend',
      });
    });

    // HTML5 drag-drop onto dropzone -> auto-detects OpenAPI file
    const dropzone = screen.getByTestId('local-dropzone');
    fireEvent.drop(dropzone, {
      dataTransfer: {
        getData: (type: string) =>
          type === 'text/fde-local-paths'
            ? JSON.stringify(['/Users/dev/specs/mall-openapi.yaml'])
            : '',
        files: [],
      },
    });
    await waitFor(() => {
      expect(onAddSource).toHaveBeenCalledWith({
        kind: 'openapi',
        name: 'mall-openapi.yaml',
        locator: '/Users/dev/specs/mall-openapi.yaml',
      });
    });

    // Pinned footer: trigger deterministic offline initialization & incremental diff
    await user.click(screen.getByTestId('trigger-initialize-map-btn'));
    expect(onGenerateMap).toHaveBeenCalledWith('initialize', 'deterministic_only');

    await user.click(screen.getByTestId('trigger-incremental-diff-btn'));
    expect(onGenerateMap).toHaveBeenCalledWith('incremental_diff', 'deterministic_only');
  });

  it('adds remote OpenAPI / Git URL with optional Bearer Token auth in the Remote tab', async () => {
    const user = userEvent.setup();
    const onAddSource = vi.fn();

    render(
      <SourcesDrawer
        open
        initialTab="remote"
        sources={[
          {
            sourceId: 'src_remote_1',
            kind: 'openapi',
            name: '订单远程 Swagger',
            locator: 'https://api.corp.internal/openapi.yaml',
            digest: 'sha256:rem1',
            status: 'ready',
            factCount: 18,
            lastSyncedAt: '2026-12-28T10:00:00Z',
          },
        ]}
        activeJobs={{}}
        onClose={vi.fn()}
        onAddSource={onAddSource}
        onControlJob={vi.fn()}
        onGenerateMap={vi.fn()}
      />,
    );

    expect(screen.getByTestId('sources-panel-remote')).toBeInTheDocument();
    expect(screen.getByTestId('source-row-src_remote_1')).toBeInTheDocument();

    await user.selectOptions(screen.getByTestId('remote-kind-select'), 'openapi');
    await user.type(
      screen.getByTestId('remote-url-input'),
      'https://docs.acme.internal/v2/swagger.json',
    );
    await user.type(screen.getByTestId('remote-name-input'), 'Acme 订单契约');

    // Expand optional auth and set Bearer Token
    await user.click(screen.getByTestId('remote-auth-mode-bearer'));
    await user.type(screen.getByTestId('remote-bearer-input'), 'secret_bearer_xyz');

    await user.click(screen.getByTestId('remote-add-btn'));
    expect(onAddSource).toHaveBeenCalledWith({
      kind: 'openapi',
      name: 'Acme 订单契约',
      locator: 'https://docs.acme.internal/v2/swagger.json',
      options: { bearerToken: 'secret_bearer_xyz' },
    });
  });

  it('supports dedicated MCP tab for both HTTP and Stdio transport, live tool probing, and saving MCP server', async () => {
    const user = userEvent.setup();
    const onAddSource = vi.fn();
    const onProbeMcp = vi.fn(
      async (): Promise<McpProbeResult> => ({
        ok: true,
        serverName: 'order-dev-mcp',
        toolsCount: 3,
        resourcesCount: 2,
        tools: [
          { name: 'get_order_schema', description: '查询订单表结构' },
          { name: 'list_refund_apis', description: '列出退款接口' },
        ],
      }),
    );

    render(
      <SourcesDrawer
        open
        initialTab="mcp"
        sources={[]}
        activeJobs={{}}
        onClose={vi.fn()}
        onAddSource={onAddSource}
        onProbeMcp={onProbeMcp}
        onControlJob={vi.fn()}
        onGenerateMap={vi.fn()}
      />,
    );

    expect(screen.getByTestId('sources-panel-mcp')).toBeInTheDocument();

    // 1. HTTP MCP probe & save
    await user.type(screen.getByTestId('mcp-name-input'), '订单研发 MCP');
    await user.click(screen.getByTestId('mcp-probe-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('mcp-probe-result')).toHaveTextContent('发现 3 个工具');
      expect(screen.getByTestId('mcp-probe-result')).toHaveTextContent('get_order_schema');
    });

    await user.click(screen.getByTestId('mcp-save-btn'));
    expect(onAddSource).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'mcp_dev',
        name: '订单研发 MCP',
        locator: 'http://127.0.0.1:8787/mcp',
        options: expect.objectContaining({
          transport: 'http',
          endpoint: 'http://127.0.0.1:8787/mcp',
        }),
      }),
    );

    // 2. Switch to Stdio transport & save
    await user.click(screen.getByTestId('mcp-transport-stdio'));
    const cmdInput = screen.getByTestId('mcp-command-input');
    await user.clear(cmdInput);
    await user.type(cmdInput, 'uvx');
    const argsInput = screen.getByTestId('mcp-args-input');
    await user.clear(argsInput);
    await user.type(argsInput, 'mcp-server-git --repository /repo');

    await user.click(screen.getByTestId('mcp-probe-btn'));
    expect(onProbeMcp).toHaveBeenLastCalledWith(
      expect.objectContaining({
        transport: 'stdio',
        command: 'uvx',
        args: ['mcp-server-git', '--repository', '/repo'],
      }),
    );

    await user.click(screen.getByTestId('mcp-save-btn'));
    expect(onAddSource).toHaveBeenLastCalledWith(
      expect.objectContaining({
        kind: 'mcp_dev',
        locator: 'stdio://uvx mcp-server-git --repository /repo',
        options: expect.objectContaining({
          transport: 'stdio',
          command: 'uvx',
          args: ['mcp-server-git', '--repository', '/repo'],
        }),
      }),
    );
  });

  it('splits pasted full Stdio command line, normalizes Unicode em-dash —yes -> --yes, parses KEY=VALUE env, shows npx hint while probing, and renders scrollable multiline stderr', async () => {
    const user = userEvent.setup();
    const onAddSource = vi.fn();
    let resolveProbe!: (res: McpProbeResult) => void;
    const onProbeMcp = vi.fn(
      () =>
        new Promise<McpProbeResult>((resolve) => {
          resolveProbe = resolve;
        }),
    );

    render(
      <SourcesDrawer
        open
        initialTab="mcp"
        sources={[]}
        activeJobs={{}}
        onClose={vi.fn()}
        onAddSource={onAddSource}
        onProbeMcp={onProbeMcp}
        onControlJob={vi.fn()}
        onGenerateMap={vi.fn()}
      />,
    );

    await user.click(screen.getByTestId('mcp-transport-stdio'));
    const cmdInput = screen.getByTestId('mcp-command-input');
    const argsInput = screen.getByTestId('mcp-args-input');
    const envInput = screen.getByTestId('mcp-env-input');

    await user.clear(argsInput);
    await user.clear(cmdInput);
    fireEvent.change(cmdInput, {
      target: {
        value: 'npx —yes --registry=https://npm.jubaozan.cn/ --package=@zan/yapi-cli@latest zan-yapi-cli',
      },
    });
    fireEvent.change(envInput, {
      target: {
        value: '# local token\nYAPI_TOKEN=abc=123\nYAPI_BASE_URL=https://yapi.internal',
      },
    });

    // Click probe -> shows npx slow-runner hint while pending
    await user.click(screen.getByTestId('mcp-probe-btn'));
    expect(screen.getByTestId('mcp-probing-hint')).toHaveTextContent('15~45 秒');

    expect(onProbeMcp).toHaveBeenCalledWith({
      transport: 'stdio',
      command: 'npx',
      args: [
        '--yes',
        '--registry=https://npm.jubaozan.cn/',
        '--package=@zan/yapi-cli@latest',
        'zan-yapi-cli',
      ],
      env: {
        YAPI_TOKEN: 'abc=123',
        YAPI_BASE_URL: 'https://yapi.internal',
      },
    });

    // Resolve with multiline stderr diagnostic -> rendered with pre-wrap & scrollable maxHeight
    resolveProbe({
      ok: false,
      toolsCount: 0,
      resourcesCount: 0,
      tools: [],
      error: 'Process exited with status 1\nnpm ERR! 401 Unauthorized\nCheck YAPI_TOKEN env',
    });

    await waitFor(() => {
      const errPre = screen.getByTestId('mcp-probe-error-detail');
      expect(errPre).toHaveTextContent('npm ERR! 401 Unauthorized');
      expect(errPre.style.whiteSpace).toBe('pre-wrap');
      expect(errPre.style.maxHeight).toBe('160px');
    });

    // Save also passes normalized args + env in options
    await user.click(screen.getByTestId('mcp-save-btn'));
    expect(onAddSource).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'mcp_dev',
        options: expect.objectContaining({
          transport: 'stdio',
          command: 'npx',
          args: [
            '--yes',
            '--registry=https://npm.jubaozan.cn/',
            '--package=@zan/yapi-cli@latest',
            'zan-yapi-cli',
          ],
          env: {
            YAPI_TOKEN: 'abc=123',
            YAPI_BASE_URL: 'https://yapi.internal',
          },
        }),
      }),
    );
  });

  it('paginates & filters unmapped facts and adds a fact onto the map', async () => {
    const user = userEvent.setup();
    const onSearchChange = vi.fn();
    const onPageChange = vi.fn();
    const onAddFactToMap = vi.fn();

    const facts: SourceFactView[] = [
      {
        factId: 'openapi:mall:GET:/orders/export',
        sourceId: 'src_1',
        factType: 'endpoint',
        title: '导出订单列表',
        anchor: 'GET /api/v1/orders/export',
        digest: 'sha256:exp',
        payload: {},
        mappedCount: 0,
        ignored: false,
      },
    ];

    render(
      <UnmappedFactsTray
        open
        items={facts}
        total={25}
        page={1}
        pageSize={10}
        searchQuery=""
        onSearchChange={onSearchChange}
        onPageChange={onPageChange}
        onAddFactToMap={onAddFactToMap}
        onClose={vi.fn()}
      />,
    );

    await user.type(screen.getByTestId('unmapped-facts-search'), '导出');
    expect(onSearchChange).toHaveBeenCalled();

    await user.click(screen.getByTestId('add-fact-to-map-openapi:mall:GET:/orders/export'));
    expect(onAddFactToMap).toHaveBeenCalledWith(facts[0]);

    await user.click(screen.getByTestId('unmapped-next-page'));
    expect(onPageChange).toHaveBeenCalledWith(2);
  });

  it('disables add button and shows loading label while adding a fact to prevent duplicate clicks', async () => {
    const user = userEvent.setup();
    let resolveAdd!: () => void;
    const onAddFactToMap = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveAdd = resolve;
        }),
    );

    const facts: SourceFactView[] = [
      {
        factId: 'openapi:mall:GET:/orders/slow',
        sourceId: 'src_1',
        factType: 'endpoint',
        title: '慢接口测试',
        anchor: 'GET /api/v1/orders/slow',
        digest: 'sha256:slow',
        payload: {},
        mappedCount: 0,
        ignored: false,
      },
    ];

    render(
      <UnmappedFactsTray
        open
        items={facts}
        total={1}
        page={1}
        pageSize={10}
        searchQuery=""
        onSearchChange={vi.fn()}
        onPageChange={vi.fn()}
        onAddFactToMap={onAddFactToMap}
        onClose={vi.fn()}
      />,
    );

    const btn = screen.getByTestId('add-fact-to-map-openapi:mall:GET:/orders/slow');
    await user.click(btn);
    expect(btn).toBeDisabled();
    expect(btn).toHaveTextContent('添加中');
    await user.click(btn);
    expect(onAddFactToMap).toHaveBeenCalledTimes(1);

    resolveAdd();
    await waitFor(() => expect(btn).not.toBeDisabled());
  });

  it('displays side-by-side 3-Way Diff for manually locked conflicts and warns without auto-deleting removed sources', async () => {
    const user = userEvent.setup();
    const onResolve = vi.fn();

    const proposals: ChangeProposalView[] = [
      {
        proposalId: 'prop_conflict_1',
        sourceId: 'src_oas',
        domainId: 'dom.orders',
        kind: 'conflict',
        targetType: 'node',
        targetId: 'order.refund',
        fieldPath: 'title',
        summary: '节点「发起部分退款」已锁定标题与新资料冲突',
        beforeValue: '发起部分退款（人工精编）',
        proposedValue: '提交订单退款',
        manualLocked: true,
        status: 'pending',
        createdAt: '2026-12-28T11:00:00Z',
      },
      {
        proposalId: 'prop_removed_1',
        sourceId: 'src_oas',
        domainId: 'dom.orders',
        kind: 'removed',
        targetType: 'node',
        targetId: 'order.legacy_export',
        summary: '旧接口 /orders/legacy 已从 OpenAPI 移除',
        beforeValue: '/api/v1/orders/legacy',
        manualLocked: false,
        status: 'pending',
        createdAt: '2026-12-28T11:00:00Z',
      },
    ];

    render(
      <ChangeProposalsDrawer
        open
        proposals={proposals}
        onClose={vi.fn()}
        onResolve={onResolve}
      />,
    );

    const diffBox = screen.getByTestId('proposal-diff-prop_conflict_1');
    expect(diffBox).toHaveTextContent('当前人工锁定值 🔒');
    expect(diffBox).toHaveTextContent('发起部分退款（人工精编）');
    expect(diffBox).toHaveTextContent('提交订单退款');
    expect(screen.getByTestId('proposal-item-prop_removed_1')).toHaveTextContent('绝不会自动删除该能力节点');

    await user.click(screen.getByTestId('proposal-keep-manual-prop_conflict_1'));
    await waitFor(() => {
      expect(onResolve).toHaveBeenCalledWith([
        { proposalId: 'prop_conflict_1', action: 'keep_manual' },
      ]);
    });
  });
});
