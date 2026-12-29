import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StudioIrWorkbenchPane } from '../StudioIrWorkbenchPane';
import type { StudioIrClient } from '../../../ipc/bridge/irClient';
import type { BusinessPack } from '../../../types/packContract';
import type {
  CatalogSearchUnitsResponse,
  EnrolledModuleView,
  EnrollmentProposalEnvelope,
  StagingAuthProfile,
} from '../../../types/workbench/enrollment';

const EMPTY_PACK: BusinessPack = {
  manifest: {
    id: 'pack.kp_goods',
    version: '0.1.0-draft',
    namespace: 'goods',
    name: '聚宝赞商品域',
  },
  connectors: {},
  capabilities: {},
  triggers: [],
  knowledge_docs: {},
};

function createGoodsCatalog(): CatalogSearchUnitsResponse {
  return {
    summary: {
      codeRepoCount: 2,
      openapiCount: 1,
      trafficCount: 1,
      candidateUnitCount: 2,
      totalOpsCount: 512,
      enrolledModuleCount: 0,
      unresolvedCount: 3,
      failedFilesCount: 1,
    },
    facets: { route: 2, directory: 2, openapiTag: 1, trafficPrefix: 1 },
    items: [
      {
        unitId: 'unit_goods_manage',
        title: '商品管理',
        slug: 'goods_manage',
        facet: 'route',
        sourceKinds: ['code_repo', 'openapi'],
        sourceGlobs: ['src/pages/goods/**'],
        opCount: 14,
        primaryOpCount: 9,
        sharedOpCount: 3,
        externalOpCount: 2,
        enrolled: false,
        samplePaths: ['/goods/goods/page', '/goods/supSave'],
      },
      {
        unitId: 'unit_postfee',
        title: '运费模板',
        slug: 'postfee',
        facet: 'route',
        sourceKinds: ['code_repo'],
        sourceGlobs: ['src/pages/postfee/**'],
        opCount: 5,
        primaryOpCount: 4,
        sharedOpCount: 1,
        externalOpCount: 0,
        enrolled: false,
        samplePaths: ['/postfee/list'],
      },
    ],
    total: 2,
    unresolvedCallSites: [
      {
        siteId: 'site_dyn_1',
        sourceId: 'src_kp_admin',
        filePath: 'src/pages/goods/dynamic.js',
        line: 88,
        rawUrl: '`${baseUrl}/${action}`',
        method: 'UNKNOWN',
        style: 'dynamic',
        reason: '模板字符串包含运行态变量',
      },
    ],
    failedFiles: [
      {
        sourceId: 'src_kp_admin',
        filePath: 'src/legacy/broken.tpl',
        ext: '.tpl',
        reason: 'Unsupported template syntax',
      },
    ],
  };
}

function createGoodsProposalEnvelope(
  opts: {
    mode?: 'new_module' | 'incremental_add';
    revision?: number;
    canUndo?: boolean;
    postConfirmed?: boolean;
    priceLocked?: boolean;
    writeBlocker?: string | null;
    splitAccepted?: boolean;
  } = {},
): EnrollmentProposalEnvelope {
  const {
    mode = 'new_module',
    revision = 1,
    canUndo = revision > 1,
    postConfirmed = false,
    priceLocked = false,
    writeBlocker = null,
    splitAccepted = true,
  } = opts;
  return {
    proposalId: 'prop_goods_1',
    jobId: 'job_enroll_1',
    revision,
    canUndo,
    cached: false,
    tokensUsed: 3850,
    toolTrace: [
      {
        step: 1,
        toolName: 'resolve_constant_bindings',
        argsSummary: 'file=api/goodsManage.js symbol=goodsManageApi',
        resultSummary: '解析到 9 个商品接口常量路径',
        durationMs: 28,
        evidenceRefs: ['api/goodsManage.js:12'],
      },
      {
        step: 2,
        toolName: 'trace_http_client',
        argsSummary: 'instance=microServer.goodsAPI',
        resultSummary: '识别双客户端 goods-api + mall-api',
        durationMs: 19,
        evidenceRefs: ['server.js:45'],
      },
    ],
    pendingPatches: [
      {
        patchId: 'patch_price_override',
        op: 'replace',
        path: 'outputMappings.salePriceYuan',
        value: '分→元(保留1位小数)',
        summary: '覆盖售价单位换算',
        touchesLockedField: priceLocked,
      },
      {
        patchId: 'patch_mask_phone',
        op: 'replace',
        path: 'outputMappings.supplierPhone.visibility',
        value: 'mask',
        summary: '供应商手机号默认脱敏',
        touchesLockedField: false,
      },
    ],
    proposal: {
      proposalId: 'prop_goods_1',
      mode,
      targetModuleId: mode === 'incremental_add' ? 'mod_goods' : null,
      moduleId: 'mod_goods',
      moduleTitle: '商品管理',
      moduleSlug: 'goods_manage',
      objectId: 'goods.product',
      primaryKey: 'numIid',
      sourceKinds: ['code_repo', 'openapi'],
      moduleScopeGlobs: ['src/pages/goods/**'],
      splitSuggestions: [
        {
          suggestedModuleId: 'mod_goods_group',
          title: '商品分组',
          reason: '独立聚合根与独立写接口 saveGoodsGroup',
          opIds: ['op:POST /goods/group/save'],
          accepted: splitAccepted,
        },
      ],
      capabilities: [
        {
          capabilityId: 'goods.detail_with_level',
          name: '查询商品详情与会员价',
          actionKind: 'query',
          executionMode: 'declarative',
          escalationReasons: [],
          sideEffectClass: 'unknown_needs_review',
          requiresPostReadOnlyConfirm: true,
          postReadOnlyConfirmed: postConfirmed,
          alreadyEnrolled: mode === 'incremental_add',
          pipelineSteps: [
            {
              stepId: 'step_goods_detail',
              opId: 'op:POST /goods/goods/getSjGoodsById',
              connectorId: 'goods-api',
              method: 'POST',
              normPath: '/goods/goods/getSjGoodsById',
              role: 'query',
              parallelGroup: null,
              dependsOn: [],
              required: true,
              paramWiring: [],
            },
            {
              stepId: 'step_retail_level',
              opId: 'op:GET /merchant/retail/getRetailLevelList',
              connectorId: 'mall-api',
              method: 'GET',
              normPath: '/merchant/retail/getRetailLevelList',
              role: 'enrich',
              parallelGroup: 'p_enrich',
              dependsOn: ['step_goods_detail'],
              required: false,
              paramWiring: [{ targetParam: 'goodsId', sourceExpr: 'Step1.numIid' }],
            },
          ],
          permissionUnion: {
            match: 'ALL',
            keys: ['goods-api::goods:read', 'mall-api::retail:level:read'],
            connectors: ['goods-api', 'mall-api'],
          },
          inputMappings: [
            {
              field: 'numIid',
              target: 'query',
              encoding: 'uri_component',
              required: true,
              evidenceAnchor: 'goodsManage.js:18',
              locked: false,
            },
          ],
          outputMappings: [
            {
              sourceField: 'salePriceFen',
              targetField: 'salePriceYuan',
              label: '销售价(元)',
              visibility: 'show',
              transformKind: 'unit',
              transformLabel: '÷100 分→元',
              unitScale: 0.01,
              reversible: true,
              evidenceAnchor: 'goodsManage.js:42',
              locked: priceLocked,
            },
            {
              sourceField: 'supplierPhone',
              targetField: 'supplierPhone',
              label: '供应商电话',
              visibility: 'mask',
              reversible: true,
              evidenceAnchor: 'goodsManage.js:55',
              locked: false,
            },
          ],
          prunedFieldCount: 34,
          writeBlockers: writeBlocker ? [writeBlocker] : [],
          lockedFields: priceLocked ? ['outputMappings.salePriceYuan'] : [],
        },
        ...(mode === 'incremental_add'
          ? [
              {
                capabilityId: 'goods.save_info',
                name: '保存商品基础信息',
                actionKind: 'mutation' as const,
                executionMode: 'declarative' as const,
                escalationReasons: [],
                sideEffectClass: 'mutation' as const,
                requiresPostReadOnlyConfirm: false,
                postReadOnlyConfirmed: false,
                alreadyEnrolled: false,
                pipelineSteps: [
                  {
                    stepId: 'step_save_goods',
                    opId: 'op:POST /goods/supSave',
                    connectorId: 'goods-api',
                    method: 'POST',
                    normPath: '/goods/supSave',
                    role: 'save',
                    dependsOn: [],
                    required: true,
                    paramWiring: [],
                  },
                ],
                permissionUnion: {
                  match: 'ALL',
                  keys: ['goods-api::goods:write'],
                  connectors: ['goods-api'],
                },
                inputMappings: [
                  {
                    field: 'goodsPayload',
                    target: 'body',
                    encoding: 'json',
                    required: true,
                    evidenceAnchor: 'goodsManage.js:70',
                    locked: false,
                  },
                ],
                outputMappings: [
                  {
                    sourceField: 'numIid',
                    targetField: 'numIid',
                    label: '商品ID',
                    visibility: 'show' as const,
                    reversible: true,
                    locked: false,
                  },
                ],
                prunedFieldCount: 12,
                writeBlockers: writeBlocker ? [writeBlocker] : [],
                lockedFields: [],
              },
            ]
          : []),
      ],
      sharedDependencies: [
        {
          opId: 'op:POST /oss/upload',
          connectorId: 'common-api',
          method: 'POST',
          normPath: '/oss/upload',
          ownership: 'shared_ref',
          targetModuleId: 'common.shared',
          fanInModules: 3,
        },
      ],
      externalDependencies: [
        {
          opId: 'op:GET /postfee/list',
          connectorId: 'goods-api',
          method: 'GET',
          normPath: '/postfee/list',
          ownership: 'external_dep',
          targetModuleId: 'mod_postfee',
          fanInModules: 1,
        },
      ],
      objectLinks: [
        {
          name: 'uses_postfee',
          targetObject: 'postfee.template',
          joinKey: 'postfeeId',
          cardinality: 'many_to_one',
        },
      ],
    },
  };
}

describe('Spec 008 Studio UI: 3-Pane Enrolled Workbench, Dual-Track Enrollment & SSOT', () => {
  it('completes empty state -> search -> AI proposal -> Pipeline + Mapping + 🔒 lock -> POST confirm -> SSOT save -> Raw->Mapped live verify -> Staging Auth Capsule', async () => {
    const user = userEvent.setup();
    let enrolledModules: EnrolledModuleView[] = [];
    let currentEnvelope = createGoodsProposalEnvelope();
    let stagingProfile: StagingAuthProfile = {
      env: 'staging',
      allowedTestHosts: ['staging-goods.internal'],
      connectorUrls: {},
      connectorHeaders: {},
    };
    let savedYamlText = 'policy:\n  require_approval: false\n  mask_sensitive_pii: true\n';

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(),
      irListOperations: vi.fn(async () => ({ items: [], total: 0 })),
      irUpsertObject: vi.fn(),
      irListObjects: vi.fn(async () => ({ objects: [] })),
      irAssembleCapability: vi.fn(),
      catalogSearchUnits: vi.fn(async () => createGoodsCatalog()),
      enrollmentListModules: vi.fn(async () => ({
        modules: enrolledModules,
        coldCatalogCount: 512,
        unresolvedCount: 3,
      })),
      enrollmentStartProposal: vi.fn(async () => {
        currentEnvelope = createGoodsProposalEnvelope({ revision: 1 });
        return currentEnvelope;
      }),
      enrollmentPatchProposal: vi.fn(async (req) => {
        if (req.action === 'toggle_lock') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: currentEnvelope.revision + 1,
            canUndo: true,
            priceLocked: Boolean(req.lockField?.locked),
            postConfirmed: currentEnvelope.proposal.capabilities[0].postReadOnlyConfirmed,
          });
        } else if (req.action === 'confirm_post_readonly') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: currentEnvelope.revision + 1,
            canUndo: true,
            priceLocked: currentEnvelope.proposal.capabilities[0].outputMappings[0].locked,
            postConfirmed: Boolean(req.postConfirmations?.[0]?.confirmed),
          });
        } else if (req.action === 'apply_patches') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: currentEnvelope.revision + 1,
            canUndo: true,
            priceLocked: currentEnvelope.proposal.capabilities[0].outputMappings[0].locked,
            postConfirmed: currentEnvelope.proposal.capabilities[0].postReadOnlyConfirmed,
          });
          currentEnvelope.pendingPatches = currentEnvelope.pendingPatches.filter(
            (p) => !req.patches?.some((ap: { patchId: string }) => ap.patchId === p.patchId),
          );
        } else if (req.action === 'ai_revise') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: currentEnvelope.revision + 1,
            canUndo: true,
            priceLocked: currentEnvelope.proposal.capabilities[0].outputMappings[0].locked,
            postConfirmed: currentEnvelope.proposal.capabilities[0].postReadOnlyConfirmed,
          });
        } else if (req.action === 'toggle_split') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: currentEnvelope.revision + 1,
            canUndo: true,
            priceLocked: currentEnvelope.proposal.capabilities[0].outputMappings[0].locked,
            postConfirmed: currentEnvelope.proposal.capabilities[0].postReadOnlyConfirmed,
            splitAccepted: Boolean(req.splitDecisions?.[0]?.accepted),
          });
        } else if (req.action === 'undo') {
          currentEnvelope = createGoodsProposalEnvelope({
            revision: Math.max(1, currentEnvelope.revision - 1),
            canUndo: false,
            priceLocked: true,
            postConfirmed: currentEnvelope.proposal.capabilities[0].postReadOnlyConfirmed,
          });
        }
        return currentEnvelope;
      }),
      enrollmentAcceptProposal: vi.fn(async () => {
        enrolledModules = [
          {
            moduleId: 'mod_goods',
            title: '商品管理',
            slug: 'goods_manage',
            objectId: 'goods.product',
            statusLight: 'yellow',
            driftStatus: 'clean',
            driftCount: 0,
            sourceGlobs: ['src/pages/goods/**'],
            connectors: ['goods-api', 'mall-api'],
            capabilities: [
              {
                capabilityId: 'goods.detail_with_level',
                name: '查询商品详情与会员价',
                actionKind: 'query',
                executionMode: 'declarative',
                evidenceTier: 'source_confirmed',
                sideEffectClass: 'unknown_needs_review',
                driftStatus: 'clean',
                lockedFields: ['outputMappings.salePriceYuan'],
              },
            ],
            objectLinks: [
              {
                name: 'uses_postfee',
                targetObject: 'postfee.template',
                joinKey: 'postfeeId',
                cardinality: 'many_to_one',
              },
            ],
            sharedDependencies: currentEnvelope.proposal.sharedDependencies,
            externalDependencies: currentEnvelope.proposal.externalDependencies,
          },
        ];
        return {
          moduleId: 'mod_goods',
          moduleYamlPath: 'modules/mod_goods.yaml',
          writtenCapabilities: ['goods.detail_with_level'],
          writtenConnectors: ['goods-api', 'mall-api'],
          writtenObjects: ['goods.product'],
          workspaceJsonUpdated: true,
          receiptsLockPath: 'receipts.lock.json',
        };
      }),
      stagingAuthGetProfile: vi.fn(async () => stagingProfile),
      stagingAuthSetProfile: vi.fn(async (_dir, next) => {
        stagingProfile = next;
        return next;
      }),
      irLoadCapabilityYaml: vi.fn(async () => ({
        capabilityId: 'goods.detail_with_level',
        yamlPath: 'capabilities/goods.detail_with_level.yaml',
        yamlText: savedYamlText,
        specHash: 'sha256:disk_ssot_v1',
        parsed: {
          pipelineSteps: currentEnvelope.proposal.capabilities[0].pipelineSteps,
          permissionUnion: currentEnvelope.proposal.capabilities[0].permissionUnion,
          inputMappings: currentEnvelope.proposal.capabilities[0].inputMappings,
          outputMappings: currentEnvelope.proposal.capabilities[0].outputMappings,
          prunedFieldCount: 34,
        },
        lockedFields: ['outputMappings.salePriceYuan'],
        sideEffectClass: 'unknown_needs_review' as const,
        postReadOnlyConfirmed: true,
        escalationReasons: [
          {
            code: 'MULTIPART_BINARY_STREAM',
            message: '检测到 uploadExcel 二进制流，建议升级至 managed_mcp',
            opId: 'op:POST /goods/uploadExcel',
          },
        ],
      })),
      irSaveCapabilityYaml: vi.fn(async (_dir, capId, yamlText, lockedFields) => {
        savedYamlText = yamlText;
        return {
          capabilityId: capId,
          yamlPath: `capabilities/${capId}.yaml`,
          yamlText,
          specHash: 'sha256:disk_ssot_v2',
          lockedFields: lockedFields ?? [],
          sideEffectClass: 'unknown_needs_review' as const,
          postReadOnlyConfirmed: true,
          escalationReasons: [],
        };
      }),
      irLiveVerifyCapability: vi.fn(async () => ({
        promoted: true,
        evidenceTier: 'runtime_validated' as const,
        receipt: {
          receiptId: 'rcpt_goods_001',
          opId: 'op:POST /goods/goods/getSjGoodsById',
          capabilityId: 'goods.detail_with_level',
          env: 'staging' as const,
          boundContractHash: 'sha256:op_hash',
          boundSpecHash: 'sha256:disk_ssot_v2',
          traceDigest: 'sha256:trace',
          readbackMatched: true,
          matchedFields: ['salePriceYuan'],
          scrubbedSummary: { code: 0 },
          validatedAt: '2026-12-29T16:00:00Z',
        },
        mappedRows: [
          {
            field: 'salePriceYuan',
            label: '销售价(元)',
            rawValue: '19900',
            mappedValue: '199.00',
            visibility: 'show',
            transformApplied: '÷100 分→元',
          },
          {
            field: 'supplierPhone',
            label: '供应商电话',
            rawValue: '13800138000',
            mappedValue: '138****8000',
            visibility: 'mask',
          },
          {
            field: 'onShelf',
            label: '上架状态',
            rawValue: true,
            mappedValue: false,
            visibility: 'show',
          },
          {
            field: 'tierMeta',
            label: '等级配置',
            rawValue: { level: 2, tags: ['vip', 'retail'] },
            mappedValue: { label: '黄金会员', discount: 0.9 },
            visibility: 'show',
          },
        ],
        receiptScope: {
          actor: 'qa_store_mgr',
          role: 'store_admin',
          tenantId: 'tenant_kp',
          env: 'staging' as const,
          attestationOrigin: 'studio_local',
        },
      })),
      irRunIncrementalInvalidation: vi.fn(async () => ({
        earlyCutoffFiles: 3,
        invalidatedOps: ['op:POST /goods/goods/getSjGoodsById'],
        staleCapabilities: ['goods.detail_with_level'],
        proposalsCreated: 1,
        changedFiles: ['src/pages/goods/api/goodsManage.js'],
        driftItems: [
          {
            driftKind: 'mapping_broken',
            capabilityId: 'goods.detail_with_level',
            filePath: 'src/pages/goods/api/goodsManage.js',
            fieldPath: 'salePriceFen',
            summary: '上游字段 salePriceFen 重命名为 retailPriceFen',
          },
        ],
      })),
      packagerPreflightSevenGates: vi.fn(async () => ({ ok: true, checks: [] })),
    };

    render(
      <StudioIrWorkbenchPane
        packDir="/tmp/kp-goods"
        namespace="goods"
        projectTitle="聚宝赞商品域"
        pack={EMPTY_PACK}
        irClient={irClient}
        onOpenTrafficImport={vi.fn()}
        onOpenRelease={vi.fn()}
      />,
    );

    // 1. Agent-First 2-pane workbench renders welcome state & quiet cold catalog footer, ZERO permanent OperationCatalogPane
    await waitFor(() => {
      expect(screen.getByTestId('agent-welcome-state')).toBeInTheDocument();
      expect(screen.getByTestId('agent-welcome-catalog-pill').textContent).toContain('2 源码');
      expect(screen.getByTestId('agent-welcome-catalog-pill').textContent).toContain('1 OpenAPI');
    });
    expect(screen.queryByTestId('operation-catalog-pane')).toBeNull();
    expect(screen.getByTestId('open-cold-catalog-drawer-btn').textContent).toContain('512 接口');

    // 2. Configure Staging Auth Capsule (staging env, base URL, x-c3-token, Cookie, local-only notice)
    await user.click(screen.getByTestId('staging-auth-capsule-btn'));
    expect(screen.getByTestId('staging-auth-local-only-notice').textContent).toContain('仅存本机，不入 Git');
    await user.type(screen.getByTestId('staging-auth-baseurl-input'), 'https://staging-goods.internal');
    await user.type(screen.getByTestId('staging-auth-header-value'), 'c3_secret_local_token');
    await user.type(screen.getByTestId('staging-auth-cookie-input'), 'SESSION=xyz');
    await user.click(screen.getByTestId('staging-auth-save-btn'));
    await waitFor(() => expect(irClient.stagingAuthSetProfile).toHaveBeenCalledTimes(1));

    // 3. Open Dual-Track Enrollment Drawer via left sidebar "+ 收录" & select goods unit
    await user.click(screen.getByTestId('enroll-new-module-btn'));
    await waitFor(() => expect(screen.getByTestId('cold-unit-unit_goods_manage')).toBeInTheDocument());
    await user.click(screen.getByTestId('cold-unit-unit_goods_manage'));
    await waitFor(() => {
      expect(screen.getByTestId('enrollment-drawer')).toBeInTheDocument();
      expect(screen.getByTestId('proposal-module-title').textContent).toBe('商品管理');
    });

    // Zero mandatory objectId input; collapsible slug only
    expect(screen.queryByTestId('new-object-id-input')).toBeNull();
    await user.click(screen.getByTestId('toggle-slug-btn'));
    expect(screen.getByTestId('proposal-slug-details').textContent).toContain('goods_manage');

    // Pipeline Strip shows param wiring & Permission Union; Semantic Mapping shows pruned count & anchor
    expect(screen.getByTestId('pipeline-step-wiring-step_retail_level').textContent).toContain(
      'goodsId ← Step1.numIid',
    );
    expect(screen.getByTestId('pipeline-permission-union').textContent).toContain(
      'goods-api::goods:read + mall-api::retail:level:read',
    );
    expect(screen.getByTestId('output-pruned-summary').textContent).toContain('已裁剪 34 个冗余字段');
    expect(screen.getByTestId('evidence-anchor-salePriceYuan').textContent).toContain('goodsManage.js:42');

    // 4. Toggle 🔒 lock on salePriceYuan -> patch touching locked field is blocked & never overwritten
    await user.click(screen.getByTestId('lock-toggle-goods.detail_with_level-outputMappings.salePriceYuan'));
    await waitFor(() => {
      expect(screen.getByTestId('proposal-revision-badge').textContent).toBe('Draft v2');
      expect(screen.getByTestId('patch-locked-warning-patch_price_override')).toBeInTheDocument();
    });
    // Apply all safe patches only applies non-locked patches; test Undo + Copilot tool trace + split chip
    expect(screen.getByTestId('tool-trace-step-1')).toBeInTheDocument();
    expect(screen.getByTestId('split-chip-mod_goods_group').textContent).toContain('已拆出: 商品分组');
    await user.click(screen.getByTestId('apply-all-patches-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proposal-revision-badge').textContent).toBe('Draft v3');
    });
    await user.click(screen.getByTestId('proposal-undo-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('proposal-revision-badge').textContent).toBe('Draft v2');
    });

    // 5. POST read-only human sign-off required before Accept button unlocks
    const acceptBtn = screen.getByTestId('accept-enrollment-btn') as HTMLButtonElement;
    expect(acceptBtn.disabled).toBe(true);
    await user.click(screen.getByTestId('post-readonly-checkbox-goods.detail_with_level'));
    await waitFor(() => expect(acceptBtn.disabled).toBe(false));

    // 6. Accept proposal -> writes Git SSOT & loads CapabilityWorkbench directly from disk YAML
    await user.click(acceptBtn);
    await waitFor(() => {
      expect(irClient.enrollmentAcceptProposal).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('capability-workbench')).toBeInTheDocument();
      expect(irClient.irLoadCapabilityYaml).toHaveBeenCalledWith(
        '/tmp/kp-goods',
        'goods.detail_with_level',
      );
    });

    // Save SSOT YAML back to disk
    await user.click(screen.getByTestId('save-ssot-yaml-btn'));
    await waitFor(() => {
      expect(irClient.irSaveCapabilityYaml).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('ssot-save-notice').textContent).toContain('capabilities/goods.detail_with_level.yaml');
    });

    // Check Tab 3 Escape Hatch auto-escalation warnings
    await user.click(screen.getByTestId('workbench-tab-escape'));
    expect(screen.getByTestId('escape-hatch-escalation-warnings').textContent).toContain(
      'MULTIPART_BINARY_STREAM',
    );

    // 7. Run Live Verify -> displays Raw -> Mapped reconciliation table & scoped receipt
    await user.click(screen.getByTestId('live-verify-run-btn'));
    await waitFor(() => {
      expect(screen.getByTestId('evidence-tier-badge').textContent).toContain('runtime_validated');
      expect(screen.getByTestId('live-verify-raw-mapped-table')).toBeInTheDocument();
      expect(screen.getByTestId('raw-mapped-row-salePriceYuan').textContent).toContain('199.00');
      expect(screen.getByTestId('raw-mapped-row-onShelf').textContent).toContain('true');
      expect(screen.getByTestId('raw-mapped-row-onShelf').textContent).toContain('false');
      expect(screen.getByTestId('raw-mapped-row-tierMeta').textContent).toContain('"level":2');
      expect(screen.getByTestId('raw-mapped-row-tierMeta').textContent).toContain('"discount":0.9');
      expect(screen.getByTestId('live-verify-receipt-scope').textContent).toContain('studio_local');
    });
  });

  it('supports incremental re-enrollment (already-enrolled locked), write-mapping red blocker, on-demand Cold Catalog drawer, and Enrolled Relations Graph (ONLY enrolled modules)', async () => {
    const user = userEvent.setup();
    const enrolledModules: EnrolledModuleView[] = [
      {
        moduleId: 'mod_goods',
        title: '商品管理',
        slug: 'goods_manage',
        objectId: 'goods.product',
        statusLight: 'green',
        driftStatus: 'stale',
        driftCount: 1,
        sourceGlobs: ['src/pages/goods/**'],
        connectors: ['goods-api'],
        capabilities: [
          {
            capabilityId: 'goods.detail_with_level',
            name: '查询商品详情与会员价',
            actionKind: 'query',
            executionMode: 'declarative',
            evidenceTier: 'runtime_validated',
            sideEffectClass: 'read_only',
            driftStatus: 'clean',
            lockedFields: [],
          },
        ],
        objectLinks: [
          {
            name: 'uses_postfee',
            targetObject: 'postfee.template',
            joinKey: 'postfeeId',
            cardinality: 'many_to_one',
          },
        ],
        sharedDependencies: [],
        externalDependencies: [
          {
            opId: 'op:GET /postfee/list',
            connectorId: 'goods-api',
            method: 'GET',
            normPath: '/postfee/list',
            ownership: 'external_dep',
            targetModuleId: 'mod_postfee',
            fanInModules: 1,
          },
        ],
      },
      {
        moduleId: 'mod_postfee',
        title: '运费模板',
        slug: 'postfee',
        objectId: 'postfee.template',
        statusLight: 'yellow',
        driftStatus: 'clean',
        driftCount: 0,
        sourceGlobs: ['src/pages/postfee/**'],
        connectors: ['goods-api'],
        capabilities: [],
        objectLinks: [],
        sharedDependencies: [],
        externalDependencies: [],
      },
    ];

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(),
      irListOperations: vi.fn(async () => ({ items: [], total: 0 })),
      irUpsertObject: vi.fn(),
      irListObjects: vi.fn(async () => ({ objects: [] })),
      irAssembleCapability: vi.fn(),
      irLiveVerifyCapability: vi.fn(),
      irRunIncrementalInvalidation: vi.fn(),
      packagerPreflightSevenGates: vi.fn(),
      catalogSearchUnits: vi.fn(async () => createGoodsCatalog()),
      enrollmentListModules: vi.fn(async () => ({
        modules: enrolledModules,
        coldCatalogCount: 512,
        unresolvedCount: 3,
      })),
      enrollmentStartProposal: vi.fn(async () =>
        createGoodsProposalEnvelope({
          mode: 'incremental_add',
          writeBlocker: '缺少必填写参数 skuCode',
        }),
      ),
      enrollmentPatchProposal: vi.fn(),
      enrollmentAcceptProposal: vi.fn(),
      stagingAuthGetProfile: vi.fn(async () => ({
        env: 'staging' as const,
        allowedTestHosts: [],
        connectorUrls: {},
        connectorHeaders: {},
      })),
    };

    render(
      <StudioIrWorkbenchPane
        packDir="/tmp/kp-goods"
        namespace="goods"
        projectTitle="聚宝赞商品域"
        pack={EMPTY_PACK}
        irClient={irClient}
        onOpenTrafficImport={vi.fn()}
      />,
    );

    // Enrolled module appears in left sidebar with drift badge
    await waitFor(() => {
      expect(screen.getByTestId('enrolled-module-item-mod_goods')).toBeInTheDocument();
      expect(screen.getByTestId('module-drift-badge-mod_goods').textContent).toContain('漂移 1');
    });

    // Switch to Enrolled Relations Graph via "更多视图 ▾": renders ONLY the 2 enrolled modules (never 512 cold ops!)
    await user.click(screen.getByTestId('more-views-menu-btn'));
    await user.click(screen.getByTestId('view-switch-relations'));
    expect(screen.getByTestId('enrolled-relations-view')).toBeInTheDocument();
    expect(screen.getAllByTestId(/^relation-node-/)).toHaveLength(2);
    expect(screen.getByTestId('relation-edge-object_link')).toBeInTheDocument();
    expect(screen.getByTestId('relation-edge-external_dep')).toBeInTheDocument();

    // Open on-demand Cold Catalog & Unresolved APIs drawer from quiet bottom stats
    await user.click(screen.getByTestId('open-cold-catalog-drawer-btn'));
    const coldDrawer = screen.getByTestId('cold-catalog-drawer');
    expect(within(coldDrawer).getByTestId('operation-catalog-pane')).toBeInTheDocument();
    await user.click(within(coldDrawer).getByTestId('cold-drawer-tab-unresolved'));
    expect(within(coldDrawer).getByTestId('cold-drawer-unresolved-list').textContent).toContain(
      'src/pages/goods/dynamic.js:88',
    );
    await user.click(within(coldDrawer).getByTestId('close-cold-catalog-drawer-btn'));

    // Click "+ 补录动作" -> Incremental Re-Enrollment mode with already-enrolled locked + red write blocker
    await user.click(screen.getByTestId('re-enroll-module-btn-mod_goods'));
    await waitFor(() => expect(screen.getByTestId('cold-unit-unit_goods_manage')).toBeInTheDocument());
    await user.click(screen.getByTestId('cold-unit-unit_goods_manage'));

    await waitFor(() => {
      expect(screen.getByTestId('proposal-cap-tab-goods.detail_with_level').textContent).toContain(
        '已收编 🔒',
      );
      expect(screen.getByTestId('mapping-write-blocker').textContent).toContain('缺少必填写参数 skuCode');
    });
    expect((screen.getByTestId('accept-enrollment-btn') as HTMLButtonElement).disabled).toBe(true);

    // Clicking the already-enrolled capability tab shows the locked banner
    await user.click(screen.getByTestId('proposal-cap-tab-goods.detail_with_level'));
    expect(screen.getByTestId('already-enrolled-lock-banner')).toBeInTheDocument();
  });

  it('uses compact scrollable capability checklist: unchecking an unconfirmed POST blocker unlocks Accept, and [全不选]/[仅选核心] dispatch toggle_include', async () => {
    const user = userEvent.setup();
    let currentEnv: EnrollmentProposalEnvelope = {
      ...createGoodsProposalEnvelope({ revision: 1, postConfirmed: false }),
    };
    currentEnv.proposal = {
      ...currentEnv.proposal,
      capabilities: [
        {
          ...currentEnv.proposal.capabilities[0],
          capabilityId: 'goods.post_search',
          name: '商品分页查询(POST待确认)',
          requiresPostReadOnlyConfirm: true,
          postReadOnlyConfirmed: false,
          included: true,
        },
        {
          ...currentEnv.proposal.capabilities[0],
          capabilityId: 'goods.get_summary',
          name: '商品汇总统计',
          sideEffectClass: 'read_only',
          requiresPostReadOnlyConfirm: false,
          postReadOnlyConfirmed: false,
          included: true,
          pipelineSteps: [
            {
              stepId: 'step_summary',
              opId: 'op:GET /goods/summary',
              connectorId: 'goods-api',
              method: 'GET',
              normPath: '/goods/summary',
              role: 'query',
              dependsOn: [],
              required: true,
              paramWiring: [],
            },
          ],
        },
        {
          ...currentEnv.proposal.capabilities[0],
          capabilityId: 'goods.test_flush',
          name: 'test-POST',
          sideEffectClass: 'read_only',
          requiresPostReadOnlyConfirm: false,
          postReadOnlyConfirmed: false,
          included: true,
          pipelineSteps: [
            {
              stepId: 'step_test',
              opId: 'op:GET /goods/test',
              connectorId: 'goods-api',
              method: 'GET',
              normPath: '/goods/test',
              role: 'query',
              dependsOn: [],
              required: true,
              paramWiring: [],
            },
          ],
        },
      ],
    };

    const patchSpy = vi.fn(async (req) => {
      if (req.action === 'toggle_include' && req.includeDecisions) {
        const decisionMap = new Map(
          req.includeDecisions.map((d: { capabilityId: string; included: boolean }) => [
            d.capabilityId,
            d.included,
          ]),
        );
        currentEnv = {
          ...currentEnv,
          revision: currentEnv.revision + 1,
          canUndo: true,
          proposal: {
            ...currentEnv.proposal,
            capabilities: currentEnv.proposal.capabilities.map((c) =>
              decisionMap.has(c.capabilityId)
                ? { ...c, included: Boolean(decisionMap.get(c.capabilityId)) }
                : c,
            ),
          },
        };
      }
      return currentEnv;
    });

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(),
      irListOperations: vi.fn(async () => ({ items: [], total: 0 })),
      irUpsertObject: vi.fn(),
      irListObjects: vi.fn(async () => ({ objects: [] })),
      irAssembleCapability: vi.fn(),
      irLiveVerifyCapability: vi.fn(),
      irRunIncrementalInvalidation: vi.fn(),
      packagerPreflightSevenGates: vi.fn(),
      catalogSearchUnits: vi.fn(async () => createGoodsCatalog()),
      enrollmentListModules: vi.fn(async () => ({
        modules: [],
        coldCatalogCount: 512,
        unresolvedCount: 3,
      })),
      enrollmentStartProposal: vi.fn(async () => currentEnv),
      enrollmentPatchProposal: patchSpy,
      enrollmentAcceptProposal: vi.fn(),
      stagingAuthGetProfile: vi.fn(async () => ({
        env: 'staging' as const,
        allowedTestHosts: [],
        connectorUrls: {},
        connectorHeaders: {},
      })),
    };

    render(
      <StudioIrWorkbenchPane
        packDir="/tmp/kp-goods"
        namespace="goods"
        projectTitle="聚宝赞商品域"
        pack={EMPTY_PACK}
        irClient={irClient}
        onOpenTrafficImport={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('enroll-new-module-btn')).toBeInTheDocument());
    await user.click(screen.getByTestId('enroll-new-module-btn'));
    await waitFor(() => expect(screen.getByTestId('cold-unit-unit_goods_manage')).toBeInTheDocument());
    await user.click(screen.getByTestId('cold-unit-unit_goods_manage'));

    // Compact scrollable checklist container renders with maxHeight 170px & POST blocker initially disables Accept
    await waitFor(() => expect(screen.getByTestId('proposal-capability-checklist')).toBeInTheDocument());
    expect(screen.getByTestId('proposal-checklist-scroll')).toHaveStyle({ maxHeight: '170px' });
    expect(screen.getByTestId('cap-post-badge-goods.post_search')).toBeInTheDocument();
    const acceptBtn = screen.getByTestId('accept-enrollment-btn') as HTMLButtonElement;
    expect(acceptBtn.disabled).toBe(true);
    expect(acceptBtn.textContent).toContain('确认收录 3 项');

    // Unchecking the unconfirmed POST capability calls toggle_include AND immediately unlocks Accept (2 items)
    await user.click(screen.getByTestId('proposal-cap-checkbox-goods.post_search'));
    await waitFor(() => {
      expect(patchSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          action: 'toggle_include',
          includeDecisions: [{ capabilityId: 'goods.post_search', included: false }],
        }),
      );
      expect(acceptBtn.disabled).toBe(false);
      expect(acceptBtn.textContent).toContain('确认收录 2 项');
    });

    // Clicking [全不选] calls toggle_include with all included:false and disables Accept (0 items)
    await user.click(screen.getByTestId('checklist-select-none-btn'));
    await waitFor(() => {
      expect(patchSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          action: 'toggle_include',
          includeDecisions: [
            { capabilityId: 'goods.post_search', included: false },
            { capabilityId: 'goods.get_summary', included: false },
            { capabilityId: 'goods.test_flush', included: false },
          ],
        }),
      );
      expect(acceptBtn.disabled).toBe(true);
      expect(acceptBtn.textContent).toContain('确认收录 0 项');
    });

    // Clicking [仅选核心] skips junk `test-POST` and selects core actions
    await user.click(screen.getByTestId('checklist-select-core-btn'));
    await waitFor(() => {
      expect(patchSpy).toHaveBeenLastCalledWith(
        expect.objectContaining({
          action: 'toggle_include',
          includeDecisions: [
            { capabilityId: 'goods.post_search', included: true },
            { capabilityId: 'goods.get_summary', included: true },
            { capabilityId: 'goods.test_flush', included: false },
          ],
        }),
      );
    });
  });
});
