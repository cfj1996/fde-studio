/**
 * Deterministic kp-mall product management demo state & verification/simulation helpers.
 */

import type {
  BizObjectDraft,
  BizObjectValidation,
  BizOperationDraft,
  BizPackProjectSummary,
  BizPackWorkspaceSnapshot,
  ConflictRecord,
  DiffProposal,
  EvidenceItem,
  OAuthConformanceReport,
  PackBuildResponse,
  RescanReport,
  ScopeItem,
  SimulateTurnRequest,
  SimulateTurnResponse,
  TestRunResponse,
  ValidateResponse,
} from './bizPackStudioTypes';

export const KP_MALL_PACK_DIR = '/workspace/packs/kp-mall';

export function createKpMallProjectSummary(): BizPackProjectSummary {
  return {
    id: 'kp-mall',
    name: 'KP 商城 · 商品管理',
    packDir: KP_MALL_PACK_DIR,
    version: '1.0.0',
    currentProdVersion: '0.9.0',
    inScopeCount: 1,
    totalScopeCount: 2,
    unresolvedConflicts: 1,
    driftedCount: 1,
    updatedAt: '2026-12-30T10:00:00Z',
  };
}

function buildProductObject(): BizObjectDraft {
  return {
    id: 'mall.product',
    scopeRef: 'product_mgmt',
    title: '商品',
    identityKey: 'id',
    identityDisplay: 'name',
    summaryFields: ['id', 'spu_code', 'name', 'status', 'price'],
    mappingId: 'mall.product_wire',
    fields: [
      { name: 'id', title: '商品 ID', type: 'string', wire: 'prod_id', codec: 'mall.snowflake_str', required: true },
      { name: 'spu_code', title: '商品编码', type: 'string', wire: 'spu_cd', required: true },
      { name: 'name', title: '商品名称', type: 'string', wire: 'prod_nm', required: true },
      { name: 'status', title: '上下架状态', type: 'string', wire: 'sale_sts', codec: 'mall.sale_status', enumValues: ['on_sale', 'off_sale', 'draft'] },
      { name: 'price', title: '原价', type: 'Money', ref: 'type:mall.Money', wire: 'min_prc', codec: 'mall.money_fen', required: true },
      { name: 'cost_price', title: '成本价', type: 'Money', ref: 'type:mall.Money', wire: 'cost_prc', codec: 'mall.money_fen', sensitivity: 'confidential' },
      { name: 'category_id', title: '商品分类', type: 'string', wire: 'cat_id', codec: 'mall.snowflake_str', required: true },
      { name: 'tag_ids', title: '商品标签', type: 'array<string>', ref: 'value_set:mall.product_tags', wire: 'tag_id_lst' },
      { name: 'images', title: '商品图片', type: 'array<image>', wire: 'img_list' },
      { name: 'detail_html', title: '商品详情', type: 'string', wire: 'detail_html', opaqueToLlm: true },
      { name: 'version', title: '乐观锁版本', type: 'integer', wire: 'ver' },
    ],
    relations: [
      { name: 'skus', to: 'mall.sku', cardinality: 'many', loadRequest: 'mall.sku.list' },
      { name: 'category', to: 'mall.category', cardinality: 'one' },
      { name: 'materials', to: 'mall.material', cardinality: 'many', outOfScope: true, fallbackHint: '本期直接上传图片或前往老后台选择', legacyPagePath: '/admin/material/pick' },
    ],
    evidence: ['mall.ev.product_entity'],
    a2uiPreview: {
      id: 'mall.ui.level_price_section',
      forOperation: 'mall.product.set_level_price',
      preferredSurface: 'side_panel',
      widget: 'table_editor',
      rowLabelField: 'name',
      columns: ['普通价', 'VIP 价', 'SVIP 价'],
      batchFill: ['按列统一设价', '按列折扣换算'],
      disabledRule: "row.status != 'on_sale'",
      disabledReason: '已下架规格不可调价',
      mobileCompact: 'accordion_cards',
      sampleRows: [
        { id: 'sku-1', label: '标准版 / 白色', status: 'on_sale', values: { 普通价: '129.00', 'VIP 价': '99.00', 'SVIP 价': '89.00' } },
        { id: 'sku-2', label: '礼盒版 / 限量黑', status: 'off_sale', values: { 普通价: '199.00', 'VIP 价': '159.00', 'SVIP 价': '149.00' } },
      ],
    },
    validation: { structureOk: true, evidenceOk: false, testedOk: true, issues: ['存在 1 条未裁决的代码-文档冲突'] },
  };
}

function buildDemoOperations(): BizOperationDraft[] {
  return [
    {
      id: 'mall.product.create_basic', object: 'mall.product', role: 'create', aspect: 'basic',
      title: '创建商品基本信息', whenToUse: '新建商品并填写名称、分类、原价、主图等基础属性',
      permissionKeys: ['product:create'], confirm: 'required', commitMode: 'direct', commitCall: 'mall.product.save_full',
      rules: [{ id: 'r_price_pos', expr: "decimal(input.price) > decimal('0.00')", message: '商品原价必须大于 0', evidence: ['mall.ev.product_save_validator'] }],
      evidence: ['mall.ev.product_save_ctrl'],
    },
    {
      id: 'mall.product.set_level_price', object: 'mall.product', role: 'action', aspect: 'level_price',
      title: '配置等级价格', whenToUse: '设置或修改商品各 SKU / 会员等级（普通、VIP、SVIP）的价格',
      permissionKeys: ['price:set'], confirm: 'required', commitMode: 'read_modify_write', commitCall: 'mall.product.save_full', mergeGroup: 'product_full_save',
      rules: [{ id: 'r_not_exceed_base', expr: 'input.items.all(it, decimal(it.price) <= decimal(base_price))', message: '等级价格不能高于商品原价', evidence: ['mall.ev.sku_price_validator'] }],
      evidence: ['mall.ev.level_price_ctrl', 'mall.ev.level_price_doc'],
    },
    {
      id: 'mall.product.set_tags', object: 'mall.product', role: 'update', aspect: 'tags',
      title: '设置商品标签', whenToUse: '为商品绑定或更新运营标签',
      permissionKeys: ['product:edit'], confirm: 'required', commitMode: 'read_modify_write', commitCall: 'mall.product.save_full', mergeGroup: 'product_full_save',
      rules: [{ id: 'r_tag_limit', expr: 'size(input.tag_ids) <= 10', message: '单个商品最多绑定 10 个标签', evidence: ['mall.ev.product_tag_validator'] }],
      evidence: ['mall.ev.product_save_ctrl'],
    },
  ];
}

function buildDemoEvidence(): EvidenceItem[] {
  return [
    { id: 'mall.ev.product_entity', sourceType: 'code', material: 'kp-backend', file: 'src/main/java/com/kp/mall/entity/ProductDO.java', symbol: 'ProductDO', lines: '12-78', contentHash: 'sha256:88888888', status: 'ok' },
    { id: 'mall.ev.product_save_ctrl', sourceType: 'code', material: 'kp-backend', file: 'src/main/java/com/kp/mall/controller/ProductController.java', symbol: 'ProductController.save', lines: '84-128', contentHash: 'sha256:77777777', status: 'shifted' },
    { id: 'mall.ev.sku_price_validator', sourceType: 'code', material: 'kp-backend', file: 'src/main/java/com/kp/mall/validator/SkuPriceValidator.java', symbol: 'SkuPriceValidator.validateLevelPrice', lines: '42-58', contentHash: 'sha256:01234567', status: 'drifted' },
    { id: 'mall.ev.level_price_doc', sourceType: 'doc', material: 'kp-product-docs', file: 'docs/product/level-pricing.md', symbol: '会员等级价格规则', lines: '15-32', contentHash: 'sha256:dddddddd', status: 'ok' },
  ];
}

function buildDemoProposals(): DiffProposal[] {
  return [
    {
      id: 'prop_svip_rule', targetKind: 'rule', targetId: 'mall.product.set_level_price',
      title: '补齐 SVIP 价格护栏规则', summary: '根据 @kp-backend 与 @kp-product-docs 建议增加 SVIP 价 ≤ VIP 价的 CEL 规则',
      beforeSnippet: 'rules: [r_not_exceed_base]', afterSnippet: 'rules: [r_not_exceed_base, r_svip_le_vip (SVIP 价不能高于 VIP 价)]',
      mentions: ['@kp-backend', '@kp-product-docs'], status: 'pending',
      rulePatch: {
        operationId: 'mall.product.set_level_price',
        rule: { id: 'r_svip_le_vip', expr: 'decimal(svip.price) <= decimal(vip.price)', message: 'SVIP 价不能高于 VIP 价', evidence: ['mall.ev.sku_price_validator'], confirmedBy: 'dev@kp' },
      },
    },
    {
      id: 'prop_brand_field', targetKind: 'field', targetId: 'mall.product',
      title: '补充商品品牌字段映射', summary: '从 @kp-swagger-mcp 识别到 brand_nm 响应字段，建议加入 mall.product',
      beforeSnippet: 'fields: [id, spu_code, name, ...]', afterSnippet: '+ brand_name: { type: string, wire: brand_nm, title: 品牌名称 }',
      mentions: ['@kp-swagger-mcp'], status: 'pending',
      fieldPatch: { objectId: 'mall.product', field: { name: 'brand_name', title: '品牌名称', type: 'string', wire: 'brand_nm' } },
    },
  ];
}

export function createKpMallWorkspaceSnapshot(): BizPackWorkspaceSnapshot {
  const scopes: ScopeItem[] = [
    { id: 'product_mgmt', menu: '商品管理/商品列表', path: '/admin/product/list', status: 'in_scope', phase: 1, objectIds: ['mall.product', 'mall.category', 'mall.sku'] },
    { id: 'material_lib', menu: '素材库', path: '/admin/material/pick', status: 'out_of_scope', fallbackNote: '本期直接上传', legacyPagePath: '/admin/material/pick', objectIds: [] },
  ];
  return {
    packDir: KP_MALL_PACK_DIR,
    manifest: { apiVersion: 'bizpack.fde.dev/v0.2', id: 'kp-mall', title: 'KP 商城 · 商品管理', version: '1.0.0', securityEpoch: 1 },
    scopes,
    objects: [
      buildProductObject(),
      { id: 'mall.category', scopeRef: 'product_mgmt', title: '商品分类', identityKey: 'id', identityDisplay: 'name', summaryFields: ['id', 'name'], mappingId: 'mall.category_wire', fields: [{ name: 'id', title: '分类 ID', type: 'string', wire: 'cat_id', required: true }, { name: 'name', title: '分类名称', type: 'string', wire: 'cat_nm', required: true }], relations: [], evidence: ['mall.ev.product_entity'], validation: { structureOk: true, evidenceOk: true, testedOk: true, issues: [] } },
      { id: 'mall.sku', scopeRef: 'product_mgmt', title: '商品规格', identityKey: 'id', identityDisplay: 'name', summaryFields: ['id', 'name', 'price'], mappingId: 'mall.sku_wire', fields: [{ name: 'id', title: '规格 ID', type: 'string', wire: 'sku_id', required: true }, { name: 'name', title: '规格名称', type: 'string', wire: 'sku_nm', required: true }, { name: 'price', title: '规格售价', type: 'Money', wire: 'sale_prc', codec: 'mall.money_fen' }], relations: [], evidence: ['mall.ev.product_entity'], validation: { structureOk: true, evidenceOk: true, testedOk: true, issues: [] } },
    ],
    requests: [
      { id: 'mall.product.search', effect: 'read', method: 'POST', path: '/admin/product/page', contentType: 'json', evidence: ['mall.ev.product_save_ctrl'] },
      { id: 'mall.product.raw_detail', effect: 'read', method: 'GET', path: '/admin/product/{id}', evidence: ['mall.ev.product_save_ctrl'] },
      { id: 'mall.product.save_full', effect: 'write', method: 'POST', path: '/admin/product/save', contentType: 'json', evidence: ['mall.ev.product_save_ctrl'] },
      { id: 'mall.sku.list', effect: 'read', method: 'GET', path: '/admin/sku/list', evidence: ['mall.ev.product_entity'] },
    ],
    operations: buildDemoOperations(),
    conflicts: [{
      id: 'mall.conflict.level_price_floor',
      subject: 'operation:mall.product.set_level_price#/rules/r_not_exceed_base',
      codeSays: { text: '等级价 <= 原价（允许低于成本价促销）', evidence: 'mall.ev.sku_price_validator' },
      docSays: { text: '等级价 >= 成本价（不允许亏本定价）', evidence: 'mall.ev.level_price_doc' },
      status: 'open',
    }],
    evidence: buildDemoEvidence(),
    localEnv: { baseUrl: 'http://127.0.0.1:18080', contextDefaults: { tenant: 'kp-staging' }, hasToken: false },
    environments: [
      { id: 'env_local', name: '本地环境', kind: 'local', baseUrl: 'http://127.0.0.1:18080', contextDefaults: { tenant: 'kp-local' }, hasToken: false },
      { id: 'env_staging', name: '预发环境', kind: 'staging', baseUrl: 'https://staging-api.kp.test', hubUrl: 'http://127.0.0.1:8090', contextDefaults: { tenant: 'kp-staging' }, hasToken: false },
    ],
    activeEnvId: 'env_local',
    materials: [
      { id: 'mat-backend', kind: 'folder', label: 'kp-backend', locator: '/repos/kp-mall-backend', attached: true },
      { id: 'mat-docs', kind: 'doc', label: 'kp-product-docs', locator: '/docs/product/level-pricing.md', attached: true },
      { id: 'mat-mcp', kind: 'mcp', label: 'kp-swagger-mcp', locator: 'mcp://kp-mall/openapi', attached: false },
    ],
    proposals: buildDemoProposals(),
  };
}

export function createEmptyWorkspaceSnapshot(name: string, packDir: string): BizPackWorkspaceSnapshot {
  const slug = name.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'new-bizpack';
  return {
    packDir,
    manifest: { apiVersion: 'bizpack.fde.dev/v0.2', id: slug, title: name.trim(), version: '0.1.0', securityEpoch: 1 },
    scopes: [], objects: [], requests: [], operations: [], conflicts: [], evidence: [],
    localEnv: { baseUrl: '', contextDefaults: {}, hasToken: false },
    environments: [
      { id: 'env_local', name: '本地环境', kind: 'local', baseUrl: '', contextDefaults: {}, hasToken: false },
    ],
    activeEnvId: 'env_local',
    materials: [], proposals: [],
  };
}

export function computeObjectValidation(
  obj: BizObjectDraft,
  operations: BizOperationDraft[],
  conflicts: ConflictRecord[],
): BizObjectValidation {
  const issues: string[] = [];
  const structureOk = Boolean(obj.id && obj.identityKey && obj.fields.length > 0);
  if (!structureOk) issues.push('对象缺少标识字段或字段定义');
  const openForObj = conflicts.filter((c) => c.status === 'open' && c.subject.includes(obj.id));
  const evidenceOk = obj.evidence.length > 0 && openForObj.length === 0;
  if (obj.evidence.length === 0) issues.push('缺少源码/文档证据引用');
  if (openForObj.length > 0) issues.push(`存在 ${openForObj.length} 条未裁决的代码-文档冲突`);
  return { structureOk, evidenceOk, testedOk: operations.some((o) => o.object === obj.id) && structureOk, issues };
}

export function buildDemoValidateResponse(ws: BizPackWorkspaceSnapshot): ValidateResponse {
  const open = ws.conflicts.filter((c) => c.status === 'open');
  return {
    valid: open.length === 0,
    publishable: open.length === 0 && ws.objects.length > 0,
    pack_id: ws.manifest.id,
    version: ws.manifest.version,
    issues: open.map((c) => ({ code: 'UNRESOLVED_CONFLICT', severity: 'error', path: c.subject, message: `存在未裁决冲突 ${c.id}` })),
    unresolved_conflicts: open.length,
  };
}

export function buildDemoRescanReport(ws: BizPackWorkspaceSnapshot): RescanReport {
  const entries = ws.evidence.map((e) => ({
    evidence_id: e.id, file: e.file, symbol: e.symbol, status: e.status,
    expected_hash: e.contentHash, actual_hash: e.status === 'drifted' ? 'sha256:9999ffff' : e.contentHash,
  }));
  return {
    scanned_at: new Date().toISOString(),
    total_evidence: entries.length,
    drifted_count: entries.filter((e) => e.status === 'drifted').length,
    shifted_count: entries.filter((e) => e.status === 'shifted').length,
    entries,
    affected_objects: entries.some((e) => e.status !== 'ok') ? ['mall.product'] : [],
    affected_operations: entries.some((e) => e.status === 'drifted') ? ['mall.product.set_level_price'] : [],
  };
}

export function buildDemoTestRun(): TestRunResponse {
  return {
    passed: true,
    offline_results: [
      { name: 'kp-mall/offline/product_wire_roundtrip', passed: true },
      { name: 'kp-mall/offline/level_price_cel_rules', passed: true },
    ],
    online_results: [{ name: 'mall.product.search (read-only fixture)', kind: 'read', passed: true }],
  };
}

export function buildDemoOAuthReport(): OAuthConformanceReport {
  const titles = ['OIDC Discovery 元数据', 'PKCE S256 强制校验', 'Refresh Token 轮换', 'Permission Keys 端点映射', 'Scope 最小权限校验', 'Token 吊销即时生效'];
  return {
    passed: true,
    checks: titles.map((title, i) => ({ id: `oauth-${i + 1}`, title, status: 'passed', duration: 18 + i * 7, detail: '符合 OAuth 2.1 与权限契约规范' })),
  };
}

export function buildDemoPackBuild(ws: BizPackWorkspaceSnapshot): PackBuildResponse {
  return {
    pack_id: ws.manifest.id,
    version: ws.manifest.version,
    filename: `${ws.manifest.id}-${ws.manifest.version}.fdepack`,
    bundle_sha256: 'e3b0c44298fc1c149afbf4c8996fb924',
    archive_base64: 'RkRFUEFDS19WMF8yX1NJR05FRF9ERV9BUkNISVZF',
    size_bytes: 18432,
    diff: [
      { kind: 'object', id: 'mall.product', action: 'modified', breaking: false, reason: '更新等级价规则证据与素材库范围外声明' },
      { kind: 'operation', id: 'mall.product.set_level_price', action: 'modified', breaking: false, reason: '补齐 read_modify_write 合并组与 CEL 校验' },
    ],
  };
}

export function buildDemoSimulateTurn(req: SimulateTurnRequest): SimulateTurnResponse {
  const sid = req.session_id || 'sim-kp-01';
  const isScenario2 = req.message.includes('创建') || req.message.includes('新建');
  if (req.confirm_token) {
    return {
      session_id: sid,
      reply: isScenario2 ? '已完成商品创建与等级价格合并提交，回读校验一致。' : '已提交商品等级价格修改，回读校验一致。',
      execution_report: { status: 'succeeded', http_calls: ['POST /admin/product/save (200 OK)', 'GET /admin/product/SPU-2026 (readback ✓)'], readback_ok: true },
      trace: [
        { stage: '真人确认令牌核验', status: 'ok', summary: `confirm_token=${req.confirm_token} 校验通过` },
        { stage: 'HTTP 合并写执行', status: 'ok', summary: 'POST /admin/product/save (merge_group: product_full_save)' },
        { stage: '写后回读断言', status: 'ok', summary: 'readback.price 与 images 数量保持一致' },
      ],
    };
  }
  const sections = isScenario2
    ? [{ aspect: 'basic', title: '商品基本信息', fields: ['name', 'category_id', 'price'] }, { aspect: 'level_price', title: '会员等级价格', fields: ['vip_price', 'svip_price'] }]
    : [{ aspect: 'level_price', title: '会员等级价格', fields: ['vip_price', 'svip_price'] }];
  return {
    session_id: sid,
    reply: isScenario2 ? '已生成「创建商品 + 等级价」合表草稿与差异确认卡，请真人确认后执行。' : '已生成「补齐等级价」差异确认卡，请真人确认后提交。',
    a2ui_form: { title: isScenario2 ? '新建商品并配置等级价（合表）' : '商品等级价编辑', sections },
    confirm: {
      confirm_token: `cfm_${sid}_01`,
      title: isScenario2 ? '确认创建商品并写入等级价' : '确认更新商品等级价',
      diffs: isScenario2
        ? [{ field: 'name', before: '(新建)', after: '秋季限定手冲礼盒' }, { field: 'price', before: '-', after: '129.00' }, { field: 'level_price.vip', before: '-', after: '99.00' }]
        : [{ field: 'level_price.vip', before: '119.00', after: '99.00' }, { field: 'level_price.svip', before: '109.00', after: '89.00' }],
    },
    trace: [
      { stage: '权限裁剪', status: 'ok', summary: '保留 product:create / price:set，过滤未授权操作' },
      { stage: '草稿合并', status: 'ok', summary: isScenario2 ? '合并 basic + level_price 到 product_full_save' : '加载商品快照并合并 level_price 补丁' },
      { stage: 'CEL 规则求值', status: 'ok', summary: 'r_not_exceed_base 通过，r_svip_le_vip 通过' },
      { stage: '等待真人确认', status: 'warn', summary: '写操作强制生成差异确认卡，未确认前绝不发起写请求' },
    ],
  };
}
