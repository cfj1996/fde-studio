import { describe, expect, it } from 'vitest';
import type { BusinessPack, Capability } from '../types/packContract';
import type { GlobalKnowledgeDoc } from '../types/workbench';
import {
  evaluateCapabilityLighting,
  resolveNextLightState,
} from '../utils/lightingEvaluator';

function createValidWritePack(): { pack: BusinessPack; cap: Capability } {
  const cap: Capability = {
    id: 'mall.orders.refund',
    name: '发起订单退款',
    domain: 'dom.orders',
    required_permissions: {
      connector_id: 'order-api',
      match: 'ALL',
      keys: ['order:refund'],
    },
    query_pipeline: {
      timeout: '10s',
      steps: [
        {
          id: 'fetch_order',
          op: 'call',
          connector_id: 'order-api',
          endpoint_id: 'get_order',
          timeout: '4s',
          retry: 1,
        },
      ],
    },
    save_endpoint: {
      connector_id: 'order-api',
      endpoint_id: 'submit_refund',
    },
    readback_endpoint: {
      connector_id: 'order-api',
      endpoint_id: 'get_order',
    },
    surface_id: 'refund_confirm_surface',
    guardrails: [
      {
        id: 'refund_cap',
        expr: 'draft.refund_amount <= 1000',
        message: '单笔退款不得超过 1000 元',
        source_doc_ref: 'global://refund-compliance#section-1',
      },
    ],
  };

  const pack: BusinessPack = {
    manifest: {
      id: 'mall-pack',
      name: '商城系统',
      namespace: 'mall',
      version: '0.0.0-draft',
    },
    connectors: {
      'order-api': {
        id: 'order-api',
        name: 'Order API',
        env: 'dev',
        base_url: 'https://order.dev.internal',
        auth_mode: 'hub_signed_header',
        endpoints: {
          get_order: {
            id: 'get_order',
            method: 'GET',
            path: '/api/v1/orders/{id}',
            kind: 'query',
            idempotent: true,
          },
          submit_refund: {
            id: 'submit_refund',
            method: 'POST',
            path: '/api/v1/orders/{id}/refund',
            kind: 'mutation',
            idempotent: false,
          },
        },
      },
    },
    capabilities: {
      'mall.orders.refund': cap,
    },
    surfaces: {
      refund_confirm_surface: {
        id: 'refund_confirm_surface',
        title: '退款确认页',
      },
    },
    global_kb_refs: [
      {
        doc_id: 'refund-compliance',
        base_revision: 5,
        override_policy: 'locked',
        linked_capabilities: ['mall.orders.refund'],
      },
    ],
  };
  return { pack, cap };
}

const LIVE_GLOBAL_DOCS: GlobalKnowledgeDoc[] = [
  {
    doc_id: 'refund-compliance',
    tenant_id: 'tenant_a',
    scope: 'global',
    category: 'compliance',
    override_policy: 'locked',
    title: '退款合规红线',
    revision: 5,
    content: '单笔退款不可超过 1000 元',
    required_permissions: { match: 'ALL', keys: ['order:refund'] },
    data_scopes: ['store_ids'],
    anchors: ['section-1'],
    updated_by: 'admin@acme.com',
    updated_at: '2026-12-28T10:00:00Z',
  },
];

describe('lightingEvaluator (6 hard lighting checks & 4-state transitions)', () => {
  it('passes all 6 checks and recommends lit when contract, write safety, locked KB, and human review are satisfied', () => {
    const { pack, cap } = createValidWritePack();
    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'reviewed',
      excluded: false,
      globalDocs: LIVE_GLOBAL_DOCS,
    });

    expect(res.canLight).toBe(true);
    expect(res.missing).toHaveLength(0);
    expect(res.checks.map((c) => c.code)).toEqual([
      'INVALID_ID_OR_DOMAIN',
      'MISSING_PERMISSIONS',
      'PIPELINE_CONTRACT_ERROR',
      'WRITE_SAFETY_INCOMPLETE',
      'LOCKED_GLOBAL_KB_VIOLATION',
      'UNREVIEWED_CHANGES',
    ]);
    expect(res.recommendedState).toBe('lit');
  });

  it('blocks lighting with INVALID_ID_OR_DOMAIN when namespace prefix, domain, or name is invalid', () => {
    const { pack, cap } = createValidWritePack();
    cap.name = '   ';
    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'other.refund',
      capability: cap,
      domainId: '',
      reviewStatus: 'reviewed',
    });

    expect(res.canLight).toBe(false);
    expect(res.missing.some((m) => m.code === 'INVALID_ID_OR_DOMAIN')).toBe(true);
    expect(res.recommendedState).toBe('warm');
  });

  it('blocks lighting with MISSING_PERMISSIONS when required_permissions.keys is empty', () => {
    const { pack, cap } = createValidWritePack();
    cap.required_permissions = { match: 'ALL', keys: [] };
    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'reviewed',
    });

    expect(res.canLight).toBe(false);
    expect(res.missing.some((m) => m.code === 'MISSING_PERMISSIONS')).toBe(true);
  });

  it('blocks lighting with PIPELINE_CONTRACT_ERROR on missing timeout, undeclared endpoint, or mutation inside loop/retry', () => {
    const { pack, cap } = createValidWritePack();
    cap.query_pipeline = {
      timeout: '',
      steps: [
        {
          id: 'loop_mut',
          op: 'for_each',
          items_expr: 'input.items',
          max_items: 10,
          concurrency: 2,
          steps: [
            {
              id: 'bad_write',
              op: 'call',
              connector_id: 'order-api',
              endpoint_id: 'submit_refund',
              retry: 2,
            },
          ],
        },
      ],
    };

    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'reviewed',
    });

    expect(res.canLight).toBe(false);
    expect(res.missing.some((m) => m.code === 'PIPELINE_CONTRACT_ERROR')).toBe(true);
  });

  it('blocks lighting with WRITE_SAFETY_INCOMPLETE when write capability lacks readback_endpoint, surface_id, or violates single-write', () => {
    const { pack, cap } = createValidWritePack();
    cap.readback_endpoint = undefined;
    cap.surface_id = '';
    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'reviewed',
    });

    expect(res.canLight).toBe(false);
    const writeErr = res.missing.find((m) => m.code === 'WRITE_SAFETY_INCOMPLETE');
    expect(writeErr).toBeDefined();
    expect(writeErr?.detail).toContain('readback_endpoint');
    expect(writeErr?.detail).toContain('surface_id');
  });

  it('blocks lighting with LOCKED_GLOBAL_KB_VIOLATION when locked global KB revision is stale or violated', () => {
    const { pack, cap } = createValidWritePack();
    const staleDocs: GlobalKnowledgeDoc[] = [
      { ...LIVE_GLOBAL_DOCS[0], revision: 6 },
    ];
    const res = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'reviewed',
      globalDocs: staleDocs,
    });

    expect(res.canLight).toBe(false);
    expect(res.missing.some((m) => m.code === 'LOCKED_GLOBAL_KB_VIOLATION')).toBe(true);
  });

  it('blocks lighting with UNREVIEWED_CHANGES and regresses lit/released to warm after unreviewed edits, while dark excludes node', () => {
    const { pack, cap } = createValidWritePack();
    const unreviewed = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'unreviewed',
      globalDocs: LIVE_GLOBAL_DOCS,
    });
    expect(unreviewed.canLight).toBe(false);
    expect(unreviewed.missing.map((m) => m.code)).toEqual(['UNREVIEWED_CHANGES']);
    expect(resolveNextLightState('released', unreviewed, false, false)).toBe('warm');
    expect(resolveNextLightState('lit', unreviewed, false, false)).toBe('warm');

    // Marking dark overrides all checks
    const dark = evaluateCapabilityLighting({
      pack,
      capabilityId: 'mall.orders.refund',
      capability: cap,
      domainId: 'dom.orders',
      reviewStatus: 'unreviewed',
      excluded: true,
    });
    expect(dark.recommendedState).toBe('dark');
    expect(resolveNextLightState('warm', dark, true, false)).toBe('dark');
  });
});
