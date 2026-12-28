import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { AiMapGeneratorPanel } from '../sources/AiMapGeneratorPanel';
import { NodeCallChainSection } from '../NodeCallChainSection';
import {
  createInMemoryStudioEngineBridge,
  createStudioEngineBridge,
} from '../../../ipc/studioEngineBridge';
import type { MapPlanPreview, NodeCallChainResponse, SourceRecord } from '../../../types/workbench';

const SAMPLE_SOURCES: SourceRecord[] = [
  {
    sourceId: 'src_code_1',
    kind: 'code_repo',
    name: 'order-service',
    locator: '/repo/order-service',
    digest: 'abc',
    status: 'ready',
    factCount: 12,
    lastSyncedAt: '2026-12-28T00:00:00Z',
  },
  {
    sourceId: 'src_mcp_1',
    kind: 'mcp_dev',
    name: 'yapi-mcp',
    locator: 'stdio://npx',
    digest: 'def',
    status: 'ready',
    factCount: 8,
    lastSyncedAt: '2026-12-28T00:00:00Z',
  },
];

const SAMPLE_PREVIEW: MapPlanPreview = {
  modeUsed: 'hub_gateway',
  thinkingLevel: 'high',
  userIntent: '重点梳理订单查询与退款链路',
  matchedFactsCount: 20,
  graphSymbolsCount: 64,
  alignedRoutesCount: 9,
  verifiedEdgesCount: 3,
  rejectedEdgesCount: 1,
  isExistingMap: false,
  domains: [{ domainId: 'dom.order', title: 'order', capabilityCount: 2 }],
  capabilities: [
    {
      nodeId: 'order.order.query',
      domainId: 'dom.order',
      moduleId: 'mod.order.core',
      title: '查询订单详情',
      subtitle: 'GET /api/v1/orders/{id}',
      factIds: ['fact_1'],
      role: 'query',
      readbackFactId: null,
      guardrailHints: [],
    },
    {
      nodeId: 'order.order.refund',
      domainId: 'dom.order',
      moduleId: 'mod.order.core',
      title: '发起订单退款',
      subtitle: 'POST /api/v1/orders/{id}/refund',
      factIds: ['fact_2'],
      role: 'save',
      readbackFactId: 'fact_1',
      guardrailHints: ['需人工确认退款金额'],
    },
  ],
  edges: [
    {
      fromNodeId: 'order.order.query',
      toNodeId: 'order.order.refund',
      title: '查单后发起退款',
      reason: '同域读写流转',
    },
  ],
  warnings: [],
};

describe('AiMapGeneratorPanel', () => {
  it('submits user intent with selected thinking tier and applies confirmed preview', async () => {
    const onPlan = vi.fn().mockResolvedValue(SAMPLE_PREVIEW);
    const onApply = vi.fn().mockResolvedValue({
      createdNodes: 2,
      createdEdges: 1,
      proposalsCreated: 0,
      appliedMode: 'initialize',
    });

    render(
      <AiMapGeneratorPanel
        packDir="/packs/order"
        sources={SAMPLE_SOURCES}
        hubUrl="https://hub.example.com"
        accessToken="tok_123"
        onPlanMapWithAi={onPlan}
        onApplyPlanPreview={onApply}
      />,
    );

    fireEvent.change(screen.getByTestId('ai-plan-intent-input'), {
      target: { value: '重点梳理订单查询与退款链路' },
    });
    fireEvent.click(screen.getByTestId('thinking-level-high'));
    fireEvent.click(screen.getByTestId('ai-plan-start-btn'));

    await waitFor(() => expect(onPlan).toHaveBeenCalledTimes(1));
    expect(onPlan).toHaveBeenCalledWith({
      packDir: '/packs/order',
      userIntent: '重点梳理订单查询与退款链路',
      verifyLowConfidenceEdges: true,
      llm: {
        mode: 'hub_gateway',
        hubUrl: 'https://hub.example.com',
        accessToken: 'tok_123',
        ollamaUrl: undefined,
        ollamaModel: undefined,
        thinkingLevel: 'high',
      },
    });

    await waitFor(() => expect(screen.getByTestId('ai-plan-preview-card')).toBeTruthy());
    expect(screen.getByText(/源码↔文档对齐 9/)).toBeTruthy();
    expect(screen.getByText(/边复核 ✓3 \/ ✕1/)).toBeTruthy();
    expect(screen.getByText('发起订单退款')).toBeTruthy();

    fireEvent.click(screen.getByTestId('ai-plan-apply-btn'));
    await waitFor(() => expect(onApply).toHaveBeenCalledWith(SAMPLE_PREVIEW));
  });
});

describe('NodeCallChainSection', () => {
  it('lazily loads and renders 3-hop Tree-sitter code call chain', async () => {
    const mockChain: NodeCallChainResponse = {
      nodeId: 'order.order.refund',
      totalSymbolsInGraph: 42,
      lowConfidenceCount: 2,
      entrySymbols: [
        {
          symbolId: 'sym_ctrl',
          kind: 'route',
          name: 'refundOrder',
          qualifiedName: 'OrderController.refundOrder',
          filePath: 'src/OrderController.java',
          startLine: 28,
          hop: 0,
          confidence: 'high',
          edgeKind: 'EXPOSES_HTTP',
          httpMethod: 'POST',
          httpPath: '/api/v1/orders/{id}/refund',
          alignedFactTitle: 'YApi: 发起订单退款',
        },
      ],
      chain: [
        {
          symbolId: 'sym_svc',
          kind: 'method',
          name: 'executeRefund',
          qualifiedName: 'RefundService.executeRefund',
          filePath: 'src/RefundService.java',
          startLine: 55,
          hop: 1,
          confidence: 'verified',
          edgeKind: 'CALLS',
        },
      ],
    };

    const onLoad = vi.fn().mockResolvedValue(mockChain);
    render(<NodeCallChainSection nodeId="order.order.refund" onLoadCallChain={onLoad} />);

    expect(onLoad).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('toggle-call-chain-btn'));

    await waitFor(() => expect(onLoad).toHaveBeenCalledWith('order.order.refund'));
    expect(await screen.findByText(/POST \/api\/v1\/orders\/\{id\}\/refund/)).toBeTruthy();
    expect(screen.getByText(/YApi: 发起订单退款/)).toBeTruthy();
    expect(screen.getByText(/RefundService\.java:55/)).toBeTruthy();
    expect(screen.getByText('AI已复核')).toBeTruthy();
  });
});

describe('StudioEngineBridge AI plan & manual node IPC', () => {
  it('invokes exact Tauri commands for new AI plan, call chain, and manual node APIs', async () => {
    const invokeMock = vi.fn().mockImplementation(async (cmd: string) => {
      if (cmd === 'map_plan_with_ai') return SAMPLE_PREVIEW;
      if (cmd === 'map_apply_plan_preview') {
        return { createdNodes: 2, createdEdges: 1, proposalsCreated: 0, appliedMode: 'initialize' };
      }
      if (cmd === 'code_graph_get_call_chain') {
        return { nodeId: 'n1', entrySymbols: [], chain: [], totalSymbolsInGraph: 5, lowConfidenceCount: 0 };
      }
      if (cmd === 'map_create_manual_node') {
        return {
          nodeId: 'demo.demo.first',
          level: 2,
          domainId: 'dom.demo',
          title: '首个业务能力',
          lightState: 'warm',
          excluded: false,
          origin: 'manual',
          reviewStatus: 'unreviewed',
          lockedFields: ['title'],
          missing: [],
          missingCount: 0,
          factCount: 0,
          litChildCount: 0,
          totalChildCount: 0,
          x: 60,
          y: 120,
          w: 240,
          h: 104,
          updatedAt: '2026-12-28T00:00:00Z',
        };
      }
      throw new Error(`unexpected cmd ${cmd}`);
    });

    const bridge = createStudioEngineBridge(createInMemoryStudioEngineBridge(), invokeMock);
    await bridge.mapPlanWithAi({
      packDir: '/p',
      userIntent: 'test',
      verifyLowConfidenceEdges: true,
      llm: { mode: 'hub_gateway', thinkingLevel: 'medium' },
    });
    await bridge.mapApplyPlanPreview('/p', SAMPLE_PREVIEW);
    await bridge.codeGraphGetCallChain('/p', 'n1', 3);
    const manual = await bridge.mapCreateManualNode('/p', '首个业务能力', 'demo');

    expect(invokeMock).toHaveBeenCalledWith('map_plan_with_ai', expect.objectContaining({ request: expect.any(Object) }));
    expect(invokeMock).toHaveBeenCalledWith('map_apply_plan_preview', { packDir: '/p', preview: SAMPLE_PREVIEW });
    expect(invokeMock).toHaveBeenCalledWith('code_graph_get_call_chain', { packDir: '/p', nodeId: 'n1', maxHops: 3 });
    expect(invokeMock).toHaveBeenCalledWith('map_create_manual_node', { packDir: '/p', title: '首个业务能力', domainSlug: 'demo' });
    expect(manual.nodeId).toBe('demo.demo.first');
  });

  it('creates a visible L2 manual node directly on an empty in-memory workspace', async () => {
    const bridge = createInMemoryStudioEngineBridge();
    const { project } = await bridge.workspaceCreateProject({
      tenantId: 'tenant-1',
      name: '空项目测试',
      namespace: 'emptytest',
      packDir: '/tmp/emptytest',
    });
    const created = await bridge.mapCreateManualNode(project.packDir, '首个业务能力', project.namespace);
    expect(created.level).toBe(2);
    expect(created.title).toBe('首个业务能力');

    const vp = await bridge.mapQueryViewport({
      packDir: project.packDir,
      bounds: { minX: -500, minY: -500, maxX: 2000, maxY: 2000 },
      zoom: 0.85,
    });
    expect(vp.nodes.some((n) => n.nodeId === created.nodeId)).toBe(true);
  });
});
