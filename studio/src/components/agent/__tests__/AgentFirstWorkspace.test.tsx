import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StudioIrWorkbenchPane } from '../../workbench/StudioIrWorkbenchPane';
import type { StudioIrClient } from '../../../ipc/bridge/irClient';
import type { BusinessPack } from '../../../types/packContract';
import type {
  EnrolledModuleView,
  EnrollmentProposalEnvelope,
  StagingAuthProfile,
} from '../../../types/workbench/enrollment';
import type { LocalLlmSettingsView } from '../../../types/workbench/agentChat';

const PACK: BusinessPack = {
  manifest: {
    id: 'pack.biz',
    version: '0.1.0-draft',
    namespace: 'goods',
    name: '商城',
  },
  connectors: {},
  capabilities: {},
  triggers: [],
  knowledge_docs: {},
};

function makeGoodsEnvelope(postConfirmed = false): EnrollmentProposalEnvelope {
  return {
    proposalId: 'prop_agent_goods',
    jobId: 'job_agent_1',
    revision: 1,
    canUndo: false,
    cached: false,
    tokensUsed: 1800,
    toolTrace: [
      {
        step: 1,
        toolName: 'search_catalog_ops',
        argsSummary: 'query=商品',
        resultSummary: '命中后台商品管理相关接口 (22 接口)',
        durationMs: 24,
        evidenceRefs: [],
      },
    ],
    pendingPatches: [],
    proposal: {
      proposalId: 'prop_agent_goods',
      mode: 'new_module',
      moduleId: 'mod_goods',
      moduleTitle: '后台商品管理',
      moduleSlug: 'goods_admin',
      objectId: 'goods.product',
      primaryKey: 'goodsId',
      sourceKinds: ['code_repo', 'openapi'],
      moduleScopeGlobs: ['src/pages/goods/**'],
      splitSuggestions: [],
      capabilities: [
        {
          capabilityId: 'goods.page_query',
          name: '商品分页查询',
          actionKind: 'query',
          executionMode: 'declarative',
          escalationReasons: [],
          sideEffectClass: postConfirmed ? 'read_only_confirmed' : 'unknown_needs_review',
          requiresPostReadOnlyConfirm: true,
          postReadOnlyConfirmed: postConfirmed,
          alreadyEnrolled: false,
          included: true,
          approvalRequired: false,
          pipelineSteps: [
            {
              stepId: 's1',
              opId: 'op:POST /admin-goods/page',
              connectorId: 'goods-api',
              method: 'POST',
              normPath: '/admin-goods/page',
              role: 'query',
              dependsOn: [],
              required: true,
              paramWiring: [],
            },
          ],
          permissionUnion: { match: 'ALL', keys: ['goods:read'], connectors: ['goods-api'] },
          inputMappings: [],
          outputMappings: [],
          prunedFieldCount: 18,
          writeBlockers: [],
          lockedFields: [],
        },
        {
          capabilityId: 'goods.edit',
          name: '编辑商品',
          actionKind: 'mutation',
          executionMode: 'declarative',
          escalationReasons: [],
          sideEffectClass: 'mutation',
          requiresPostReadOnlyConfirm: false,
          postReadOnlyConfirmed: false,
          alreadyEnrolled: false,
          included: true,
          approvalRequired: true,
          pipelineSteps: [
            {
              stepId: 's_edit',
              opId: 'op:POST /admin-goods',
              connectorId: 'goods-api',
              method: 'POST',
              normPath: '/admin-goods',
              role: 'save',
              dependsOn: [],
              required: true,
              paramWiring: [],
            },
          ],
          permissionUnion: { match: 'ALL', keys: ['goods:write'], connectors: ['goods-api'] },
          inputMappings: [],
          outputMappings: [],
          prunedFieldCount: 6,
          writeBlockers: [],
          lockedFields: [],
        },
        {
          capabilityId: 'goods.test_skipped',
          name: 'test-POST',
          actionKind: 'query',
          executionMode: 'declarative',
          escalationReasons: [],
          sideEffectClass: 'read_only',
          requiresPostReadOnlyConfirm: false,
          postReadOnlyConfirmed: false,
          alreadyEnrolled: false,
          included: false,
          pipelineSteps: [],
          permissionUnion: { match: 'ALL', keys: [], connectors: [] },
          inputMappings: [],
          outputMappings: [],
          prunedFieldCount: 0,
          writeBlockers: [],
          lockedFields: [],
        },
      ],
      sharedDependencies: [],
      externalDependencies: [],
      objectLinks: [],
    },
  };
}

describe('Agent-First Studio Workspace (Cursor/Claude Code style)', () => {
  it('completes plain-Chinese chat -> concise Action Card -> inline POST confirm -> 1-click Accept -> slide-over detail drawer & LLM settings', async () => {
    const user = userEvent.setup();
    let enrolled: EnrolledModuleView[] = [];
    let currentEnv = makeGoodsEnvelope(false);
    let profile: StagingAuthProfile = {
      env: 'staging',
      allowedTestHosts: [],
      connectorUrls: {},
      connectorHeaders: {},
    };
    let llmCfg: LocalLlmSettingsView = {
      mode: 'deterministic_only',
      thinkingLevel: 'medium',
      hasApiKey: false,
    };

    const irClient: StudioIrClient = {
      irImportTraffic: vi.fn(),
      irListOperations: vi.fn(async () => ({ items: [], total: 0 })),
      irUpsertObject: vi.fn(),
      irListObjects: vi.fn(async () => ({ objects: [] })),
      irAssembleCapability: vi.fn(),
      irLiveVerifyCapability: vi.fn(),
      irRunIncrementalInvalidation: vi.fn(),
      packagerPreflightSevenGates: vi.fn(async () => ({ ok: true, checks: [] })),
      enrollmentListModules: vi.fn(async () => ({
        modules: enrolled,
        coldCatalogCount: 1936,
        unresolvedCount: 4,
      })),
      catalogSearchUnits: vi.fn(async () => ({
        summary: {
          codeRepoCount: 1,
          openapiCount: 3,
          trafficCount: 0,
          candidateUnitCount: 152,
          totalOpsCount: 1936,
          enrolledModuleCount: enrolled.length,
          unresolvedCount: 4,
          failedFilesCount: 0,
        },
        facets: { route: 7, directory: 33, openapiTag: 112, trafficPrefix: 0 },
        items: [
          {
            unitId: 'tag:后台商品管理相关接口',
            title: '后台商品管理',
            slug: 'goods_admin',
            facet: 'openapi_tag',
            sourceKinds: ['code_repo', 'openapi'],
            sourceGlobs: ['src/pages/goods/**'],
            opCount: 22,
            primaryOpCount: 19,
            sharedOpCount: 2,
            externalOpCount: 1,
            enrolled: false,
            samplePaths: ['/admin-goods/page'],
          },
        ],
        total: 1,
        unresolvedCallSites: [],
        failedFiles: [],
      })),
      stagingAuthGetProfile: vi.fn(async () => profile),
      stagingAuthSetProfile: vi.fn(async (_d, next) => {
        profile = next;
        return next;
      }),
      llmSettingsGet: vi.fn(async () => llmCfg),
      llmSettingsSet: vi.fn(async (_d, input) => {
        llmCfg = {
          mode: input.mode,
          baseUrl: input.baseUrl,
          model: input.model,
          thinkingLevel: input.thinkingLevel || 'medium',
          hasApiKey: Boolean(input.apiKey),
          apiKeyMasked: input.apiKey ? 'sk-***' : undefined,
        };
        return llmCfg;
      }),
      agentChatTurn: vi.fn(async (req) => {
        if (req.message.includes('试跑')) {
          if (profile.allowedTestHosts.length === 0) {
            return {
              reply: '试跑前需要先配置一次本机测试站地址与鉴权头（仅存本机，不入 Git）。',
              intent: 'need_staging_auth' as const,
              toolTrace: [],
              card: {
                kind: 'staging_auth_prompt' as const,
                stagingAuthPrompt: {
                  capabilityId: 'goods.page_query',
                  connectorIds: ['goods-api'],
                  reason: '未检测到 goods-api 测试站地址与凭据。',
                },
              },
              suggestedPrompts: [],
            };
          }
          return {
            reply: '已连测试站试跑「商品分页查询」，返回结构验真通过！',
            intent: 'live_verify' as const,
            toolTrace: [],
            card: {
              kind: 'live_verify_result' as const,
              liveVerify: {
                capabilityId: 'goods.page_query',
                capabilityName: '商品分页查询',
                response: {
                  promoted: true,
                  evidenceTier: 'runtime_validated' as const,
                  mappedRows: [
                    { field: 'onShelf', label: '上架状态', rawValue: 1, mappedValue: true, visibility: 'show' },
                    { field: 'meta', label: '扩展信息', rawValue: { total: 42 }, mappedValue: { total: 42 }, visibility: 'show' },
                  ],
                },
              },
            },
            suggestedPrompts: [],
          };
        }
        return {
          reply: '我从冷底账为你整理了「后台商品管理」最核心的 2 项能力，已自动跳过 test 接口，编辑商品已开启人工审批。',
          intent: 'enroll_module' as const,
          toolTrace: currentEnv.toolTrace,
          card: {
            kind: 'enrollment_proposal' as const,
            proposalEnvelope: currentEnv,
          },
          suggestedPrompts: ['把成本价隐藏掉'],
        };
      }),
      enrollmentPatchProposal: vi.fn(async (req) => {
        if (req.action === 'confirm_post_readonly') {
          currentEnv = makeGoodsEnvelope(Boolean(req.postConfirmations?.[0]?.confirmed));
        }
        return currentEnv;
      }),
      enrollmentAcceptProposal: vi.fn(async () => {
        enrolled = [
          {
            moduleId: 'mod_goods',
            title: '后台商品管理',
            slug: 'goods_admin',
            objectId: 'goods.product',
            statusLight: 'yellow',
            driftStatus: 'clean',
            driftCount: 0,
            sourceGlobs: ['src/pages/goods/**'],
            connectors: ['goods-api'],
            capabilities: [
              {
                capabilityId: 'goods.page_query',
                name: '商品分页查询',
                actionKind: 'query',
                executionMode: 'declarative',
                evidenceTier: 'source_confirmed',
                sideEffectClass: 'read_only_confirmed',
                driftStatus: 'clean',
                lockedFields: [],
              },
              {
                capabilityId: 'goods.edit',
                name: '编辑商品',
                actionKind: 'mutation',
                executionMode: 'declarative',
                evidenceTier: 'source_confirmed',
                sideEffectClass: 'mutation',
                driftStatus: 'clean',
                lockedFields: [],
              },
            ],
            objectLinks: [],
            sharedDependencies: [],
            externalDependencies: [],
          },
        ];
        return {
          moduleId: 'mod_goods',
          moduleYamlPath: 'modules/mod_goods.yaml',
          writtenCapabilities: ['goods.page_query', 'goods.edit'],
          writtenConnectors: ['goods-api'],
          writtenObjects: ['goods.product'],
          workspaceJsonUpdated: true,
          receiptsLockPath: 'receipts.lock.json',
        };
      }),
      irLoadCapabilityYaml: vi.fn(async () => ({
        capabilityId: 'goods.edit',
        yamlPath: 'capabilities/goods.edit.yaml',
        yamlText: 'policy:\n  require_approval: true\n  mask_sensitive_pii: true\n',
        specHash: 'sha256:edit_v1',
        lockedFields: [],
        sideEffectClass: 'mutation' as const,
        postReadOnlyConfirmed: false,
        escalationReasons: [],
      })),
    };

    render(
      <StudioIrWorkbenchPane
        packDir="/tmp/biz-pack"
        namespace="goods"
        projectTitle="商城"
        sourcesCount={4}
        pack={PACK}
        irClient={irClient}
        onOpenTrafficImport={vi.fn()}
        onOpenRelease={vi.fn()}
      />,
    );

    // 1. Minimal 2-pane Agent-First layout: welcome state, quiet cold catalog footer, NO permanent right pane
    await waitFor(() => {
      expect(screen.getByTestId('agent-welcome-state')).toBeInTheDocument();
      expect(screen.getByTestId('open-cold-catalog-drawer-btn').textContent).toContain('152 模块');
      expect(screen.getByTestId('open-cold-catalog-drawer-btn').textContent).toContain('1936 接口');
    });
    expect(screen.queryByTestId('workbench-right-copilot-pane')).toBeNull();

    // 2. Configure local LLM settings via TopBar popover
    await user.click(screen.getByTestId('llm-settings-btn'));
    await user.selectOptions(screen.getByTestId('llm-mode-select'), 'openai_compatible');
    await user.type(screen.getByTestId('llm-baseurl-input'), 'https://api.example.com/v1');
    await user.type(screen.getByTestId('llm-model-input'), 'gpt-4o-mini');
    await user.type(screen.getByTestId('llm-apikey-input'), 'sk-local-key');
    await user.click(screen.getByTestId('llm-settings-save-btn'));
    await waitFor(() => expect(irClient.llmSettingsSet).toHaveBeenCalledTimes(1));

    // 3. Type plain Chinese enrollment prompt -> concise Action Card with ONLY checked items & collapsed tech details
    await user.type(
      screen.getByTestId('agent-chat-input'),
      '帮我收录商品管理的核心功能：查商品列表、编辑商品，跳过 test 接口',
    );
    await user.click(screen.getByTestId('agent-chat-send-btn'));

    await waitFor(() => expect(screen.getByTestId('agent-enrollment-card')).toBeInTheDocument());
    expect(screen.getByTestId('agent-card-cap-goods.page_query')).toBeInTheDocument();
    expect(screen.getByTestId('agent-card-cap-goods.edit').textContent).toContain('写 · 需审批+回读');
    // Unchecked test-POST is NOT cluttered into the clean summary list, and tech details stay collapsed
    expect(screen.queryByTestId('agent-card-cap-goods.test_skipped')).toBeNull();
    expect(screen.queryByTestId('agent-tech-details-panel')).toBeNull();

    // 4. Inline 1-click POST read-only confirm unlocks Accept CTA -> 1-click Accept writes SSOT & updates sidebar
    const acceptBtn = screen.getByTestId('agent-accept-enrollment-btn') as HTMLButtonElement;
    expect(acceptBtn.disabled).toBe(true);
    await user.click(screen.getByTestId('agent-post-confirm-goods.page_query'));
    await waitFor(() => expect(acceptBtn.disabled).toBe(false));
    await user.click(acceptBtn);

    await waitFor(() => {
      expect(irClient.enrollmentAcceptProposal).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId('enrolled-cap-item-goods.edit')).toBeInTheDocument();
      expect(screen.getByTestId('agent-enrollment-accepted-badge')).toBeInTheDocument();
    });

    // 5. Click enrolled capability in left sidebar -> opens light-themed Slide-Over Detail Drawer (center chat stays intact!)
    await user.click(screen.getByTestId('enrolled-cap-item-goods.edit'));
    await waitFor(() => expect(screen.getByTestId('capability-detail-drawer')).toBeInTheDocument());
    expect(screen.getByTestId('capability-detail-drawer')).toHaveClass('studio-light-surface');
    expect(screen.getByTestId('agent-workspace-pane')).toBeInTheDocument();
    await user.click(screen.getByTestId('close-capability-detail-drawer-btn'));

    // 6. Ask Agent to live verify -> shows inline StagingAuthCard -> save & auto-retry -> Raw->Mapped table!
    await user.type(screen.getByTestId('agent-chat-input'), '连测试站试跑商品分页查询');
    await user.click(screen.getByTestId('agent-chat-send-btn'));
    await waitFor(() => expect(screen.getByTestId('agent-staging-auth-card')).toBeInTheDocument());

    await user.type(screen.getByTestId('agent-staging-baseurl-input'), 'https://staging-goods.internal');
    await user.type(screen.getByTestId('agent-staging-header-value'), 'c3_tok_123');
    await user.click(screen.getByTestId('agent-staging-auth-submit-btn'));
    await waitFor(() => {
      const verifyCard = screen.getByTestId('agent-live-verify-card');
      expect(verifyCard).toBeInTheDocument();
      expect(within(verifyCard).getByText('true')).toBeInTheDocument();
      expect(verifyCard.textContent).toContain('"total":42');
    });
  });
});
