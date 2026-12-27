import type {
  GuardrailResult,
  WorkspaceSkuItem,
  WorkspaceTab,
  WorkbenchSnapshot,
} from '../types/workbench';

/**
 * Deterministic CEL guardrail evaluator mirroring Enterprise Hub `cel-go` rules:
 *   1. Hard block: `sale_price >= cost_price * 0.8` (below 80% cost floor blocks submission)
 *   2. Finance route warning: `sale_price < cost_price * 0.9` (routes to finance manager)
 */
export function evaluateWorkspaceGuardrails(items: WorkspaceSkuItem[]): GuardrailResult[] {
  const costFloorViolations = items
    .filter((item) => item.salePrice < Number((item.costPrice * 0.8).toFixed(2)))
    .map((item) => item.skuId);

  const lowMarginItems = items
    .filter(
      (item) =>
        item.salePrice >= Number((item.costPrice * 0.8).toFixed(2)) &&
        item.salePrice < Number((item.costPrice * 0.9).toFixed(2)),
    )
    .map((item) => item.skuId);

  const qtyViolations = items
    .filter((item) => item.suggestedQty < 0 || item.suggestedQty > 500)
    .map((item) => item.skuId);

  const results: GuardrailResult[] = [
    {
      ruleId: 'cel_cost_floor_80',
      name: '售价成本底线护栏（≥ 成本价 80%）',
      passed: costFloorViolations.length === 0,
      severity: 'hard_block',
      celExpr: 'items.all(i, i.sale_price >= i.cost_price * 0.8)',
      violatingSkuIds: costFloorViolations,
      message:
        costFloorViolations.length === 0
          ? '全部 SKU 调后售价均高于 80% 成本红线，允许提交审批'
          : `触发硬护栏阻断：${costFloorViolations.join('、')} 售价低于成本价 80%，已禁止提交落库`,
    },
    {
      ruleId: 'cel_qty_upper_bound',
      name: '单品补货上限校验（0 ~ 500 件）',
      passed: qtyViolations.length === 0,
      severity: 'hard_block',
      celExpr: 'items.all(i, i.suggested_qty >= 0 && i.suggested_qty <= 500)',
      violatingSkuIds: qtyViolations,
      message:
        qtyViolations.length === 0
          ? '全部补货数量处于安全区间内'
          : `补货数量越界：${qtyViolations.join('、')} 超出 0~500 范围`,
    },
  ];

  if (lowMarginItems.length > 0) {
    results.push({
      ruleId: 'cel_finance_route_90',
      name: '低毛利自动路由财务经理',
      passed: true,
      severity: 'warning',
      celExpr: 'items.exists(i, i.sale_price < i.cost_price * 0.9)',
      violatingSkuIds: lowMarginItems,
      message: `${lowMarginItems.join('、')} 售价低于成本 90%，提交后将自动附加财务经理复核节点（ROUTE_FINANCE_MANAGER）`,
    });
  }

  return results;
}

export function countWorkspaceDirtyFields(ws: WorkspaceTab): number {
  let count = 0;
  for (const item of ws.items) {
    if (item.salePrice !== item.originalSalePrice) count += 1;
    if (item.suggestedQty !== item.originalSuggestedQty) count += 1;
  }
  return count;
}

export function createInitialDemoSnapshot(): WorkbenchSnapshot {
  const replenishItems: WorkspaceSkuItem[] = [
    {
      skuId: 'SKU-MILK-001',
      skuName: '鲜活高钙鲜奶 950ml',
      category: '低温乳品',
      currentStock: 18,
      daysToExpiry: 2,
      costPrice: 15.0,
      originalSalePrice: 22.8,
      salePrice: 14.5,
      originalSuggestedQty: 40,
      suggestedQty: 60,
    },
    {
      skuId: 'SKU-YOGURT-012',
      skuName: '零蔗糖风味酸奶 4连杯',
      category: '低温乳品',
      currentStock: 11,
      daysToExpiry: 3,
      costPrice: 12.0,
      originalSalePrice: 19.9,
      salePrice: 13.8,
      originalSuggestedQty: 30,
      suggestedQty: 45,
    },
    {
      skuId: 'SKU-BREAD-088',
      skuName: '黄金厚切鲜奶吐司 400g',
      category: '短保烘焙',
      currentStock: 7,
      daysToExpiry: 1,
      costPrice: 9.5,
      originalSalePrice: 16.5,
      salePrice: 10.5,
      originalSuggestedQty: 25,
      suggestedQty: 25,
    },
  ];

  const mallItems: WorkspaceSkuItem[] = [
    {
      skuId: 'SKU-TEA-301',
      skuName: '明前特级西湖龙井礼盒 250g',
      category: '春季大促·茶饮',
      currentStock: 140,
      costPrice: 180.0,
      originalSalePrice: 298.0,
      salePrice: 268.0,
      originalSuggestedQty: 80,
      suggestedQty: 120,
      slotCode: 'FLOOR-01-A',
    },
    {
      skuId: 'SKU-COFFEE-405',
      skuName: '精品手冲挂耳咖啡 20包',
      category: '春季大促·咖啡',
      currentStock: 92,
      costPrice: 46.0,
      originalSalePrice: 79.0,
      salePrice: 69.0,
      originalSuggestedQty: 60,
      suggestedQty: 60,
      slotCode: 'FLOOR-01-B',
    },
    {
      skuId: 'SKU-SNACK-519',
      skuName: '每日混合坚果家庭装 750g',
      category: '春季大促·零食',
      currentStock: 210,
      costPrice: 58.0,
      originalSalePrice: 99.0,
      salePrice: 99.0,
      originalSuggestedQty: 100,
      suggestedQty: 100,
      slotCode: 'FLOOR-02-A',
    },
  ];

  const wsReplenish: WorkspaceTab = {
    workspaceId: 'ws-replenish-001',
    title: '华东旗舰店·效期调价与补货草稿',
    namespace: 'store-replenish',
    packId: 'pack-store-replenish',
    packVersion: '1.4.0',
    surfaceId: 'surface-store-replenish',
    surfaceVersion: '1.2.0',
    ownerId: 'u_lin_storemgr',
    status: 'draft',
    version: 4,
    approverRoute: '区域督导 + 财务复核（低于成本90%时触发）',
    updatedAt: '2026-12-27 05:18',
    summary: '3 个临期乳品/烘焙 SKU 调价清库并联动早间补货，已修改 4 项字段',
    items: replenishItems,
    guardrails: evaluateWorkspaceGuardrails(replenishItems),
    assets: [],
  };

  const wsMall: WorkspaceTab = {
    workspaceId: 'ws-mall-002',
    title: '春季大促·商城首页选品与主图草稿',
    namespace: 'mall-listing',
    packId: 'pack-mall-listing',
    packVersion: '2.1.0',
    surfaceVersion: '2.0.0',
    surfaceId: 'surface-mall-listing',
    ownerId: 'u_lin_storemgr',
    status: 'draft',
    version: 2,
    approverRoute: '电商运营主管审批（单写端点落库）',
    updatedAt: '2026-12-27 04:52',
    summary: '春季大促首页楼层 3 款核心单品调价与 R1 OSS 主图替换',
    items: mallItems,
    guardrails: evaluateWorkspaceGuardrails(mallItems),
    assets: [
      {
        assetId: 'ast-r1-tea-01',
        mode: 'r1_direct_oss',
        provider: 'aliyun-oss',
        bucket: 'mall-media-staging',
        objectKey: 'staging/mall-listing/ws-mall-002/tea-hero-2026.jpg',
        mime: 'image/jpeg',
        sizeBytes: 248320,
        sha256: '9f86d081884c7d659a2feaa0c55ad015',
        workspaceId: 'ws-mall-002',
        namespace: 'mall-listing',
        ownerId: 'u_lin_storemgr',
        fileName: 'tea-hero-2026.jpg',
      },
    ],
  };

  return {
    user: {
      userId: 'u_lin_storemgr',
      displayName: '林晓晨',
      roleLabel: '华东区旗舰店店长',
      storeLabel: '上海徐汇01号店',
      tokenScopeCap: 'read/stage',
    },
    globalThread: {
      threadId: 'thr-global-u_lin_storemgr',
      windowTurns: 12,
      memoryCount: 4,
      messages: [
        {
          id: 'msg-global-1',
          threadId: 'thr-global-u_lin_storemgr',
          scopeKind: 'global',
          role: 'assistant',
          content:
            '早上好，林店长。08:30 云端早间巡检已生成 1 份临期乳品调价补货草稿（ws-replenish-001），另有 2 笔待审批单据等待确认。您可以直接点击下方卡片进入工作区，或在顶部指令栏语音/拍照下达新任务。',
          createdAt: '05:18',
          toolCalls: [
            { name: 'hub.discover_domain(store-replenish)', scope: 'read', status: 'done' },
          ],
        },
      ],
    },
    workspaces: [wsReplenish, wsMall],
    workspaceThreads: {
      'ws-replenish-001': [
        {
          id: 'msg-ws1-1',
          threadId: 'thr-ws-replenish-001',
          scopeKind: 'workspace',
          workspaceId: 'ws-replenish-001',
          role: 'assistant',
          content:
            '已绑定「华东旗舰店·效期调价与补货草稿（ws-replenish-001）」独立上下文，仅挂载 store-replenish 域工具。您可以直接在左侧表格点击修改售价/补货量（0 延迟 0 Token），也可以让我按效期梯度批量重算。',
          createdAt: '05:15',
          toolCalls: [
            { name: 'store-replenish.fetch_expiry_baseline', scope: 'read', status: 'done' },
          ],
        },
      ],
      'ws-mall-002': [
        {
          id: 'msg-ws2-1',
          threadId: 'thr-ws-mall-002',
          scopeKind: 'workspace',
          workspaceId: 'ws-mall-002',
          role: 'assistant',
          content:
            '已切换至「春季大促·商城首页选品与主图草稿（ws-mall-002）」隔离上下文，历史乳品补货对话已自动隔离。当前已挂载 mall-listing 域工具及 R1 OSS 主图直传策略。',
          createdAt: '04:50',
          toolCalls: [
            { name: 'mall-listing.load_floor_slots', scope: 'read', status: 'done' },
          ],
        },
      ],
    },
    pendingApprovals: [
      {
        changeId: 'chg-appr-901',
        workspaceId: 'ws-replenish-001',
        title: '浦东分店·乳品临期 75 折清库调价单',
        namespace: 'store-replenish',
        packVersion: '1.4.0',
        requester: '陈思远（值班副店长）',
        approverRoute: '店长确认 + 财务复核',
        summary: '涉及 4 个低温奶 SKU，平均折扣 82%，已通过 CEL 成本红线校验',
        diffCount: 4,
        guardrailPassed: true,
        createdAt: '12 分钟前',
        status: 'pending',
      },
      {
        changeId: 'chg-appr-902',
        workspaceId: 'ws-mall-002',
        title: '春季茶饮楼层主图与活动价更新',
        namespace: 'mall-listing',
        packVersion: '2.1.0',
        requester: '赵明（线上运营）',
        approverRoute: '门店/运营负责人审批',
        summary: '替换 FLOOR-01-A 龙井礼盒主图（R1 OSS）并下调活动价 ¥30',
        diffCount: 2,
        guardrailPassed: true,
        createdAt: '36 分钟前',
        status: 'pending',
      },
    ],
    briefings: [
      {
        id: 'brief-001',
        source: 'automation',
        automationId: 'auto-morning-stock',
        title: '早间 08:30 缺货与临期自动巡检发现 3 项异常',
        summary:
          '鲜活高钙鲜奶（2天临期）与厚切吐司（1天临期）库存告急，云端已自动生成草稿 ws-replenish-001（未写库），等待您核验。',
        severity: 'critical',
        workspaceId: 'ws-replenish-001',
        suggestedAction: '打开补货草稿',
        createdAt: '05:18',
        read: false,
      },
      {
        id: 'brief-002',
        source: 'patrol',
        title: '春季大促首页坑位转化率波动提醒',
        summary:
          'FLOOR-01-A 明前龙井礼盒点击转化低于昨日均值 14%，建议在工作区微调活动价或替换高点击主图。',
        severity: 'warning',
        workspaceId: 'ws-mall-002',
        suggestedAction: '进入选品工作区',
        createdAt: '04:40',
        read: false,
      },
    ],
    capabilities: [
      {
        id: 'cap-replenish',
        title: '门店效期调价与补货',
        namespace: 'store-replenish',
        domainTag: 'POS + WMS + 财务',
        description: '拉取临期与缺货基线，结合 CEL 80% 成本护栏生成调价与补货草稿。',
        shortcutPrompt: '帮我排查徐汇店未来 3 天临期乳品并生成补货调价建议',
        targetWorkspaceId: 'ws-replenish-001',
        scopeCap: 'stage',
      },
      {
        id: 'cap-mall-listing',
        title: '商城大促选品与主图上架',
        namespace: 'mall-listing',
        domainTag: '商城 + R1 OSS',
        description: '在线微调楼层坑位价格并直传商品主图至业务 OSS，单端点提交。',
        shortcutPrompt: '检查春季大促首页坑位价格并准备龙井礼盒主图替换草稿',
        targetWorkspaceId: 'ws-mall-002',
        scopeCap: 'stage',
      },
      {
        id: 'cap-wms-patrol',
        title: '跨店库存异常只读巡检',
        namespace: 'store-replenish',
        domainTag: '只读巡检',
        description: '对比华东 3 家门店安全库存水位，输出结构化补货优先级简报。',
        shortcutPrompt: '只读汇总华东 3 家门店当前缺货率最高的 Top 5 SKU',
        scopeCap: 'read',
      },
      {
        id: 'cap-finance-voucher',
        title: '临期损耗凭证 R2 暂存归档',
        namespace: 'finance-voucher',
        domainTag: '财务 + R2 暂存',
        description: '拍照 OCR 提取条码与损耗单据，经 R2 暂存桶生成 AssetRef 提审。',
        shortcutPrompt: '整理今日临期核销单据并检查毛利审批路由条件',
        scopeCap: 'stage',
      },
    ],
    automations: [
      {
        id: 'auto-morning-stock',
        name: '早间 08:30 缺货与临期自动巡检',
        description: '每个工作日早间由服务端准时拉取 POS+WMS 临期和缺货清单，生成草稿并推送至待办收件箱与企微长连接。',
        cronExpression: '30 8 * * 1-5',
        cronHuman: '工作日 08:30（云端执行）',
        prompt: '查询上海徐汇01号店未来 3 天临期商品及低于安全水位 SKU，生成只读简报与补货草稿（严禁直接写库）',
        namespace: 'store-replenish',
        capabilityScope: 'stage',
        status: 'active',
        runsOnServer: true,
        lastRunAt: '2026-12-27 05:18',
        nextRunAt: '2026-12-28 08:30',
        notifyImChannel: 'wecom_ws',
        runs: [
          {
            runId: 'run-auto-101',
            automationId: 'auto-morning-stock',
            startedAt: '2026-12-27 05:18:01',
            finishedAt: '2026-12-27 05:18:06',
            status: 'findings_triaged',
            summary: '识别 3 个临期/低库存 SKU，已生成草稿 ws-replenish-001 并写入待办收件箱',
            inboxItemId: 'brief-001',
            draftWorkspaceId: 'ws-replenish-001',
          },
          {
            runId: 'run-auto-100',
            automationId: 'auto-morning-stock',
            startedAt: '2026-12-26 08:30:02',
            finishedAt: '2026-12-26 08:30:05',
            status: 'silent_archived',
            summary: '全部 SKU 库存与效期健康，无异常项，已静默归档不打扰',
          },
        ],
      },
      {
        id: 'auto-mall-price-watch',
        name: '夜间大促毛利红线巡检',
        description: '每日 22:00 服务端巡检商城次日生效活动价，提前预警低于 80% 成本线的配置。',
        cronExpression: '0 22 * * *',
        cronHuman: '每日 22:00（云端执行）',
        prompt: '只读核验明日大促商品活动价与财务成本价，若存在破线风险输出 Triage 简报',
        namespace: 'mall-listing',
        capabilityScope: 'read',
        status: 'active',
        runsOnServer: true,
        lastRunAt: '2026-12-26 22:00',
        nextRunAt: '2026-12-27 22:00',
        notifyImChannel: 'dingtalk_stream',
        runs: [
          {
            runId: 'run-auto-201',
            automationId: 'auto-mall-price-watch',
            startedAt: '2026-12-26 22:00:01',
            finishedAt: '2026-12-26 22:00:04',
            status: 'silent_archived',
            summary: '明日 48 个活动 SKU 均高于 80% 成本线，静默归档',
          },
        ],
      },
      {
        id: 'auto-revoked-south',
        name: '华南区周报库存异常草稿生成',
        description: '每周一 09:00 聚合华南门店调拨建议草稿。',
        cronExpression: '0 9 * * 1',
        cronHuman: '每周一 09:00（云端执行）',
        prompt: '汇总华南门店滞销品并生成跨店调拨建议草稿',
        namespace: 'store-replenish',
        capabilityScope: 'stage',
        status: 'auto_paused_revoked',
        pauseReason: '创建人原系统权限已撤权（pe revoked），服务端安全引擎已自动暂停并阻断执行',
        runsOnServer: true,
        lastRunAt: '2026-12-21 09:00',
        nextRunAt: '已自动暂停（等待权限恢复）',
        notifyImChannel: 'feishu_ws',
        runs: [
          {
            runId: 'run-auto-301',
            automationId: 'auto-revoked-south',
            startedAt: '2026-12-21 09:00:00',
            finishedAt: '2026-12-21 09:00:00',
            status: 'blocked_revoked',
            summary: 'UserActiveChecker 检测到创建人已撤权（pe revoked），拒绝执行并自动将任务置为暂停状态',
          },
        ],
      },
    ],
    imChannels: [
      {
        channelType: 'wecom_ws',
        displayName: '企业微信智能机器人长连接',
        vendorLabel: '企业微信',
        transportMode: 'outbound_websocket_long_connection',
        wsEndpoint: 'wss://openws.work.weixin.qq.com/aibot/ws',
        protocolDetail: '出站 WSS 长连接 · aibot_subscribe 订阅 + 原生流式输出 (finish=true)',
        connectionStatus: 'CONNECTED',
        heartbeatLatencyMs: 28,
        streamingReplyEnabled: true,
        dmBidirectional: true,
        groupMentionBidirectional: true,
        appId: 'aibot_ww8c9421f0e8',
        maskedSecret: 'wc_sec_••••••••9a4f',
        lastHeartbeatAt: '2 秒前',
        reconnectCount: 0,
        recentExchanges: [
          {
            id: 'im-ex-wc-1',
            channelType: 'wecom_ws',
            mode: 'dm',
            inboundText: '查一下徐汇店临期鲜奶还有几盒？',
            outboundReply: '徐汇01号店「鲜活高钙鲜奶 950ml」当前库存 18 盒（2天临期），草稿 ws-replenish-001 已就绪，售价建议 ¥14.50。',
            protocolFrames: [
              '← RECV aibot_msg_callback (msg_id=wc_8821, chat_type=single)',
              '→ SEND aibot_respond_msg (stream=true, chunk=1/3, finish=false)',
              '→ SEND aibot_respond_msg (stream=true, chunk=3/3, finish=true)',
            ],
            streamChunks: 3,
            latencyMs: 310,
            timestamp: '05:19:12',
          },
        ],
      },
      {
        channelType: 'dingtalk_stream',
        displayName: '钉钉 Stream 长连接',
        vendorLabel: '钉钉',
        transportMode: 'outbound_websocket_long_connection',
        wsEndpoint: 'wss://wss-open-connection.dingtalk.com/connect',
        protocolDetail: '出站 WSS Stream · ticket 建连 + SYSTEM/ping 心跳 + CALLBACK 双向对话',
        connectionStatus: 'CONNECTED',
        heartbeatLatencyMs: 41,
        streamingReplyEnabled: true,
        dmBidirectional: true,
        groupMentionBidirectional: true,
        appId: 'ding_oa_71f3k9p2',
        maskedSecret: 'dt_sec_••••••••3e1b',
        lastHeartbeatAt: '4 秒前',
        reconnectCount: 1,
        recentExchanges: [],
      },
      {
        channelType: 'feishu_ws',
        displayName: '飞书官方长连接',
        vendorLabel: '飞书',
        transportMode: 'outbound_websocket_long_connection',
        wsEndpoint: 'wss://open.feishu.cn/ws/v2',
        protocolDetail: '出站 WSS 官方长连接 · Event v2 立即 ACK + 卡片流式增量更新',
        connectionStatus: 'RECONNECTING',
        heartbeatLatencyMs: 36,
        streamingReplyEnabled: true,
        dmBidirectional: true,
        groupMentionBidirectional: true,
        appId: 'cli_a6f92d10e43b',
        maskedSecret: 'fs_sec_••••••••7c20',
        lastHeartbeatAt: '11 秒前',
        reconnectCount: 2,
        recentExchanges: [],
      },
    ],
  };
}
