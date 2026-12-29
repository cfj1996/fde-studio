import { describe, expect, it, vi } from 'vitest';
import { createStudioIrClient } from '../../../ipc/bridge/irClient';

describe('Spec 008 StudioIrClient 1:1 Tauri IPC Contract', () => {
  it('invokes exact Rust Tauri command names and camelCase payload shapes', async () => {
    const invoke = vi.fn().mockResolvedValue({ ok: true });
    const client = createStudioIrClient(invoke);

    await client.catalogSearchUnits?.({
      packDir: '/packs/goods',
      query: '商品',
      facet: 'route',
      includeUnresolved: true,
      limit: 20,
      offset: 0,
    });
    expect(invoke).toHaveBeenLastCalledWith('catalog_search_units', {
      request: {
        packDir: '/packs/goods',
        query: '商品',
        facet: 'route',
        includeUnresolved: true,
        limit: 20,
        offset: 0,
      },
    });

    await client.enrollmentStartProposal?.({
      packDir: '/packs/goods',
      mode: 'new_module',
      seedUnitIds: ['unit_goods_manage'],
      prompt: '合并详情和会员价',
    });
    expect(invoke).toHaveBeenLastCalledWith('enrollment_start_proposal', {
      request: {
        packDir: '/packs/goods',
        mode: 'new_module',
        seedUnitIds: ['unit_goods_manage'],
        prompt: '合并详情和会员价',
      },
    });

    await client.enrollmentPatchProposal?.({
      packDir: '/packs/goods',
      proposalId: 'prop_1',
      action: 'toggle_lock',
      lockField: {
        capabilityId: 'goods.detail',
        fieldPath: 'outputMappings.salePriceYuan',
        locked: true,
      },
    });
    expect(invoke).toHaveBeenLastCalledWith('enrollment_patch_proposal', {
      request: {
        packDir: '/packs/goods',
        proposalId: 'prop_1',
        action: 'toggle_lock',
        lockField: {
          capabilityId: 'goods.detail',
          fieldPath: 'outputMappings.salePriceYuan',
          locked: true,
        },
      },
    });

    await client.enrollmentPatchProposal?.({
      packDir: '/packs/goods',
      proposalId: 'prop_1',
      action: 'toggle_include',
      includeDecisions: [
        { capabilityId: 'goods.detail', included: true },
        { capabilityId: 'goods.test_flush', included: false },
      ],
    });
    expect(invoke).toHaveBeenLastCalledWith('enrollment_patch_proposal', {
      request: {
        packDir: '/packs/goods',
        proposalId: 'prop_1',
        action: 'toggle_include',
        includeDecisions: [
          { capabilityId: 'goods.detail', included: true },
          { capabilityId: 'goods.test_flush', included: false },
        ],
      },
    });

    await client.enrollmentCancelJob?.('job_42');
    expect(invoke).toHaveBeenLastCalledWith('enrollment_cancel_job', { jobId: 'job_42' });

    await client.enrollmentAcceptProposal?.({
      packDir: '/packs/goods',
      proposalId: 'prop_1',
      postReadOnlyConfirmations: [{ capabilityId: 'goods.list', confirmed: true }],
      acceptedSplitModuleIds: ['goods_group'],
    });
    expect(invoke).toHaveBeenLastCalledWith('enrollment_accept_proposal', {
      request: {
        packDir: '/packs/goods',
        proposalId: 'prop_1',
        postReadOnlyConfirmations: [{ capabilityId: 'goods.list', confirmed: true }],
        acceptedSplitModuleIds: ['goods_group'],
      },
    });

    await client.enrollmentListModules?.('/packs/goods');
    expect(invoke).toHaveBeenLastCalledWith('enrollment_list_modules', {
      packDir: '/packs/goods',
    });

    await client.stagingAuthGetProfile?.('/packs/goods');
    expect(invoke).toHaveBeenLastCalledWith('staging_auth_get_profile', {
      packDir: '/packs/goods',
    });

    const profile = {
      env: 'staging' as const,
      actor: 'qa_01',
      role: 'store_mgr',
      allowedTestHosts: ['staging-goods.internal'],
      connectorUrls: { 'goods-api': 'https://staging-goods.internal' },
      connectorHeaders: {
        'goods-api': { 'x-c3-token': 'tok_local_only', Cookie: 'SESSION=abc' },
      },
    };
    await client.stagingAuthSetProfile?.('/packs/goods', profile);
    expect(invoke).toHaveBeenLastCalledWith('staging_auth_set_profile', {
      packDir: '/packs/goods',
      profile,
    });

    await client.irLoadCapabilityYaml?.('/packs/goods', 'goods.detail');
    expect(invoke).toHaveBeenLastCalledWith('ir_load_capability_yaml', {
      packDir: '/packs/goods',
      capabilityId: 'goods.detail',
    });

    await client.irSaveCapabilityYaml?.(
      '/packs/goods',
      'goods.detail',
      'policy:\n  require_approval: false\n',
      ['outputMappings.salePriceYuan'],
    );
    expect(invoke).toHaveBeenLastCalledWith('ir_save_capability_yaml', {
      packDir: '/packs/goods',
      capabilityId: 'goods.detail',
      yamlText: 'policy:\n  require_approval: false\n',
      lockedFields: ['outputMappings.salePriceYuan'],
    });

    await client.hydrateHotIndexFromGitSsot?.('/packs/goods');
    expect(invoke).toHaveBeenLastCalledWith('hydrate_hot_index_from_git_ssot', {
      packDir: '/packs/goods',
    });

    await client.agentChatTurn?.({
      packDir: '/packs/goods',
      message: '帮我收录商品管理核心功能',
      activeProposalId: 'prop_1',
    });
    expect(invoke).toHaveBeenLastCalledWith('agent_chat_turn', {
      request: {
        packDir: '/packs/goods',
        message: '帮我收录商品管理核心功能',
        activeProposalId: 'prop_1',
      },
    });

    await client.llmSettingsGet?.('/packs/goods');
    expect(invoke).toHaveBeenLastCalledWith('llm_settings_get', {
      packDir: '/packs/goods',
    });

    await client.llmSettingsSet?.('/packs/goods', {
      mode: 'openai_compatible',
      baseUrl: 'https://api.example.com/v1',
      model: 'gpt-4o-mini',
      apiKey: 'sk-test-local',
      thinkingLevel: 'medium',
    });
    expect(invoke).toHaveBeenLastCalledWith('llm_settings_set', {
      packDir: '/packs/goods',
      settings: {
        mode: 'openai_compatible',
        baseUrl: 'https://api.example.com/v1',
        model: 'gpt-4o-mini',
        apiKey: 'sk-test-local',
        thinkingLevel: 'medium',
      },
    });
  });
});
