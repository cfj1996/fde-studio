import type {
  BizAuditRecord, BizPackSlotItem, CapabilityGrantItem, ConformanceReport, DiffChange, DiffReport,
  KillSwitchRule, PackContractStub, PackEnvOverview, ProdEnvConfigView, ReleaseAuditEvent,
  ReleaseRequestItem,
} from './bizRuntimeTypes';

export interface DemoState {
  packs: BizPackSlotItem[];
  envs: Record<string, ProdEnvConfigView>;
  packEnvs: Record<string, PackEnvOverview[]>;
  killSwitches: KillSwitchRule[];
  audits: BizAuditRecord[];
  releaseRequests: ReleaseRequestItem[];
  releaseAudits: ReleaseAuditEvent[];
  contractStubs: Record<string, PackContractStub>;
  capabilityGrants: CapabilityGrantItem[];
  actor: string;
}

const DEFAULT_DEMO_CHANGES: DiffChange[] = [
  { kind: 'operation', id: 'set_member_tier_prices', action: 'added', breaking: false, risk_level: 'high', reason: '新增会员等级价批量设置写操作' },
  { kind: 'operation', id: 'create_product', action: 'modified', breaking: true, risk_level: 'high', reason: '必填字段 category_id 类型由 string 变更为 int' },
  { kind: 'ui_section', id: 'mall.product.summary_card', action: 'modified', breaking: false, risk_level: 'low', reason: '优化商品摘要卡片展示字段' },
];

export function buildDemoDiffReport(changes: DiffChange[] = DEFAULT_DEMO_CHANGES): DiffReport {
  const cloned = structuredClone(changes);
  const breakingCount = cloned.filter((c) => c.breaking).length;
  const highRiskCount = cloned.filter((c) => c.breaking || c.risk_level === 'high').length;
  const hasMedium = cloned.some((c) => c.risk_level === 'medium');
  const highestRisk = highRiskCount > 0 ? 'high' : hasMedium ? 'medium' : 'low';
  return { changes: cloned, breaking_count: breakingCount, high_risk_count: highRiskCount, highest_risk: highestRisk };
}

export function buildDemoConformanceReport(): ConformanceReport {
  return {
    passed: true,
    checks: [
      { id: 'discovery_rfc8414', title: 'RFC 8414 发现文档与 PKCE S256', status: 'passed', duration: 18_000_000, detail: '发现元数据完整且启用 S256 与 iss 参数' },
      { id: 'authorize_pkce_redirect', title: '授权重定向与 iss 防混用校验', status: 'passed', duration: 24_000_000, detail: '返回授权码与匹配 issuer' },
      { id: 'token_exchange_replay', title: '授权码换取与防重放校验', status: 'passed', duration: 31_000_000, detail: '首次换取成功，重复提交授权码被拒绝' },
      { id: 'refresh_rotation_replay', title: 'Refresh Token 轮换与重放吊销', status: 'passed', duration: 29_000_000, detail: '旧 RT 重放已触发会话族吊销' },
      { id: 'revoke_rfc7009', title: 'RFC 7009 主动撤销接口', status: 'passed', duration: 15_000_000, detail: '撤销后访问令牌立即失效' },
      { id: 'permission_keys_contract', title: '权限点契约与上游身份映射', status: 'passed', duration: 19_000_000, detail: '返回合法 upstream_user_id 与 permission_keys' },
    ],
  };
}

export function createInitialDemoState(): DemoState {
  const now = '2026-12-30T10:30:00Z';
  const diff020 = buildDemoDiffReport();
  return {
    actor: 'admin@acme.com',
    packs: [{
      pack_id: 'kp-mall', prod_version: '0.1.0', prev_prod_version: '0.0.9',
      candidate_version: '0.2.0', candidate_testers: ['fde_alice'],
      updated_by: 'admin@acme.com', updated_at: now,
      versions: [
        { pack_id: 'kp-mall', version: '0.2.0', bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210', security_epoch: 2, release_notes: '新增会员等级价批量设置与商品分类字段升级', prerelease: false, status: 'uploaded', uploaded_by: 'studio-dev@acme.com', uploaded_at: now },
        { pack_id: 'kp-mall', version: '0.1.0', bundle_sha256: '1a2b3c4d5e6f708090a0b0c0d0e0f011', security_epoch: 1, release_notes: '首个生产稳定版', prerelease: false, status: 'uploaded', uploaded_by: 'studio-dev@acme.com', uploaded_at: '2026-12-28T08:00:00Z' },
        { pack_id: 'kp-mall', version: '0.0.9', bundle_sha256: '00998877665544332211aabbccddeeff', security_epoch: 1, release_notes: '历史基线版本', prerelease: false, status: 'uploaded', uploaded_by: 'studio-dev@acme.com', uploaded_at: '2026-12-20T08:00:00Z' },
      ],
    }],
    envs: {
      'kp-mall': {
        pack_id: 'kp-mall', base_url: 'https://mall.example.com',
        allowed_hosts: ['mall.example.com', 'auth.example.com'],
        oauth_discovery_url: 'https://auth.example.com/.well-known/oauth-authorization-server',
        oauth_client_id: 'fde-hub-kp-mall', has_client_secret: true,
        permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' },
        allow_private_net: false, updated_by: 'admin@acme.com', updated_at: now,
      },
    },
    packEnvs: {
      'kp-mall': [
        {
          env_id: 'test', env_class: 'test',
          config: { pack_id: 'kp-mall', env_id: 'test', env_class: 'test', base_url: 'https://test-mall.example.com', allowed_hosts: ['test-mall.example.com'], auth_mode: 'custom_header', oauth_discovery_url: '', oauth_client_id: '', has_client_secret: false, auth_header_name: 'x-c3-token', auth_prefix: '', has_tenant_secret: true, permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' }, updated_by: 'dev@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'test', env_class: 'test', active_version: '0.2.0', prev_version: '0.1.0', candidate_version: '', candidate_testers: [], release_notes: '测试联调版', breaking_acknowledged: false, updated_by: 'dev@acme.com', updated_at: now },
        },
        {
          env_id: 'staging', env_class: 'staging',
          config: { pack_id: 'kp-mall', env_id: 'staging', env_class: 'staging', base_url: 'https://staging-mall.example.com', allowed_hosts: ['staging-mall.example.com'], auth_mode: 'oauth2_1', oauth_discovery_url: 'https://auth-staging.example.com/.well-known/oauth-authorization-server', oauth_client_id: 'fde-hub-staging', has_client_secret: true, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {}, updated_by: 'admin@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'staging', env_class: 'staging', active_version: '0.2.0', prev_version: '0.1.0', candidate_version: '', candidate_testers: [], release_notes: '预发回归完成', breaking_acknowledged: false, updated_by: 'admin@acme.com', updated_at: now },
        },
        {
          env_id: 'prod', env_class: 'prod',
          config: { pack_id: 'kp-mall', env_id: 'prod', env_class: 'prod', base_url: 'https://mall.example.com', allowed_hosts: ['mall.example.com', 'auth.example.com'], auth_mode: 'oauth2_1', oauth_discovery_url: 'https://auth.example.com/.well-known/oauth-authorization-server', oauth_client_id: 'fde-hub-kp-mall', has_client_secret: true, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: { store_id: 'S001' }, updated_by: 'admin@acme.com', updated_at: now },
          release: { pack_id: 'kp-mall', env_id: 'prod', env_class: 'prod', active_version: '0.1.0', prev_version: '0.0.9', candidate_version: '0.2.0', candidate_testers: ['fde_alice'], release_notes: '首个生产稳定版', breaking_acknowledged: false, updated_by: 'admin@acme.com', updated_at: now },
        },
      ],
    },
    killSwitches: [
      { pack_id: 'kp-mall', op_id: 'set_member_tier_prices', mode: 'readonly', source: 'manual', reason: '大促期间临时冻结会员等级调价写入', updated_by: 'admin@acme.com', updated_at: now },
      { pack_id: 'kp-mall', op_id: 'sync_flash_coupon', mode: 'disabled', source: 'drift_auto', reason: '上游响应结构连续 3 次漂移，自动熔断停用', updated_by: 'system:drift-guard', updated_at: now },
    ],
    audits: [
      { audit_id: 'aud_001', kind: 'WRITE_INTENT', created_at: '2026-12-30T10:15:00Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { sku_code: 'KP-2026-01', title: '有机牛奶礼盒' }, status: 'intent', readback_verified: null },
      { audit_id: 'aud_002', kind: 'WRITE_RESULT', created_at: '2026-12-30T10:15:02Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { sku_code: 'KP-2026-01', product_id: 'P-10086' }, status: 'succeeded', readback_verified: null },
      { audit_id: 'aud_003', kind: 'READBACK', created_at: '2026-12-30T10:15:03Z', fde_user_id: 'fde_alice', upstream_user_id: 'op_alice', pack_id: 'kp-mall', pack_version: '0.2.0', confirm_token_id: 'cfm_9a8b7c6d', op_id: 'create_product_and_tier_prices', sanitized_input: { product_id: 'P-10086', verified_prices: 3 }, status: 'succeeded', readback_verified: true },
    ],
    releaseRequests: [
      {
        id: 'rel_demo_001', tenant_id: 'tenant-demo', pack_id: 'kp-mall', version: '0.2.0', env_id: 'prod',
        bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210', status: 'pending_review',
        candidate_only: false, candidate_testers: [],
        release_notes: '新增会员等级价批量写入与商品分类字段升级，已在 staging 回归通过',
        risk_level: diff020.highest_risk ?? 'high', diff_summary: diff020,
        staging_verified: true, emergency_override: false,
        requested_by: 'studio-dev@acme.com', requested_at: now,
      },
      {
        id: 'rel_demo_002', tenant_id: 'tenant-demo', pack_id: 'kp-mall', version: '0.1.0', env_id: 'prod',
        bundle_sha256: '1a2b3c4d5e6f708090a0b0c0d0e0f011', status: 'active',
        candidate_only: false, candidate_testers: [],
        release_notes: '首个生产稳定版',
        risk_level: 'low', diff_summary: buildDemoDiffReport([]),
        staging_verified: true, emergency_override: false,
        requested_by: 'studio-dev@acme.com', requested_at: '2026-12-28T09:00:00Z',
        reviewed_by: 'admin@acme.com', reviewed_at: '2026-12-28T09:15:00Z', decision_note: '首版全量上线验收通过',
      },
    ],
    releaseAudits: [
      { event_id: 'raud_003', tenant_id: 'tenant-demo', pack_id: 'kp-mall', version: '0.2.0', env_id: 'prod', request_id: 'rel_demo_001', action: 'submit_review', actor: 'studio-dev@acme.com', bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210', risk_level: 'high', detail: { staging_verified: true, high_risk_count: 2 }, created_at: now },
      { event_id: 'raud_002', tenant_id: 'tenant-demo', pack_id: 'kp-mall', version: '0.2.0', env_id: 'staging', action: 'deploy', actor: 'admin@acme.com', bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210', detail: { release_notes: '预发回归完成' }, created_at: '2026-12-30T10:00:00Z' },
      { event_id: 'raud_001', tenant_id: 'tenant-demo', pack_id: 'kp-mall', version: '0.1.0', env_id: 'prod', request_id: 'rel_demo_002', action: 'approve', actor: 'admin@acme.com', bundle_sha256: '1a2b3c4d5e6f708090a0b0c0d0e0f011', risk_level: 'low', detail: { decision_note: '首版全量上线验收通过' }, created_at: '2026-12-28T09:15:00Z' },
    ],
    contractStubs: {
      'kp-mall@0.2.0': {
        pack_id: 'kp-mall',
        version: '0.2.0',
        bundle_sha256: '9f8e7d6c5b4a3210fedcba9876543210',
        exported_contract_sha256: 'sha256:6c4d2e8f1a9b3c5d7e0f2a4b6c8d0e1f3a5b7c9d1e3f5a7b9c1d3e5f7a9b0c2d',
        exports: {
          get_member_profile: {
            effect: 'read',
            summary: '按会员 ID 查询会员等级、脱敏手机号与授信额度',
            worst_case_read_calls: 2,
            inputs: {
              member_id: { type: 'string', required: true },
              store_id: { type: 'string', required: false },
            },
            output: {
              member_id: { type: 'string' },
              phone: { type: 'string', sensitivity: 'pii' },
              tier_code: { type: 'string' },
              credit_limit: { type: 'number', sensitivity: 'confidential' },
            },
            output_type: 'object',
            example_mock: {
              member_id: 'M-10086',
              phone: '[REDACTED:pii]',
              tier_code: 'GOLD',
              credit_limit: '[REDACTED:confidential]',
            },
          },
          list_sku_inventory: {
            effect: 'read',
            summary: '查询门店维度 SKU 实时可售库存',
            worst_case_read_calls: 1,
            inputs: {
              store_id: { type: 'string', required: true },
              sku_codes: { type: 'array', required: true, elem: { type: 'string' } },
            },
            output: {
              items: {
                type: 'array',
                elem: {
                  type: 'object',
                  fields: {
                    sku_code: { type: 'string' },
                    available_qty: { type: 'int' },
                  },
                },
              },
            },
            output_type: 'object',
          },
        },
      },
      'kp-mall@0.1.0': {
        pack_id: 'kp-mall',
        version: '0.1.0',
        bundle_sha256: '1a2b3c4d5e6f708090a0b0c0d0e0f011',
        exported_contract_sha256: 'sha256:11223344556677889900aabbccddeeff11223344556677889900aabbccddeeff',
        exports: {
          get_member_profile: {
            effect: 'read',
            summary: '按会员 ID 查询基础档案（0.1.0 稳定版）',
            worst_case_read_calls: 1,
            inputs: { member_id: { type: 'string', required: true } },
            output: {
              member_id: { type: 'string' },
              phone: { type: 'string', sensitivity: 'pii' },
              tier_code: { type: 'string' },
            },
            output_type: 'object',
          },
        },
      },
    },
    capabilityGrants: [
      {
        id: 'cgrant_demo_001',
        tenant_id: 'tenant-demo',
        consumer_pack_id: 'kp-crm',
        provider_pack_id: 'kp-mall',
        provider_version: '0.2.0',
        allowed_exports: ['get_member_profile'],
        granted_by: 'admin@acme.com',
        granted_at: '2026-12-30T09:00:00Z',
      },
    ],
  };
}
