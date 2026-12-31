import {
  BizApiError, UNKNOWN_VALUE_LABEL,
  type A2UIForm, type A2UISection, type AvailablePack, type BizSessionMessage, type BizSessionState,
  type ConfirmMessage, type CreateBizSessionRequest, type DiffRow, type DisambiguateCandidate,
  type FallbackPrompt, type OAuthDisconnectResponse, type OAuthExchangeRequest,
  type OAuthStartResponse, type OAuthStatus, type PackCapabilities,
  type PatchDraftRequest, type RuleError, type SendBizMessageRequest,
} from './bizSessionTypes';

interface DemoDraft {
  id: string; revision: number; aspects: Array<'basic' | 'level_price'>;
  values: { basic: Record<string, unknown>; level_price: Record<string, unknown> }; baseOriginalPrice: number;
}
interface DemoRecord { state: BizSessionState; draft: DemoDraft | null; tokens: Map<string, { messageId: string; revision: number; used: boolean }>; }

const DEMO_CANDIDATES: DisambiguateCandidate[] = [
  { id: 'prod_101', label: '春季休闲外套（深蓝）', fields: { spu: 'SPU-101', price: '199.00', status: '在售' } },
  { id: 'prod_102', label: '春季休闲外套（炭黑）', fields: { spu: 'SPU-102', price: '219.00', status: '在售' } },
];
const LEVEL_COLS = [{ value: 'silver_card', label: '银卡' }, { value: 'gold_card', label: '金卡' }, { value: 'black_card', label: '黑卡' }];
const SC1_ROWS = [{ id: 'sku_s', name: 'S码', status: 'on_sale' }, { id: 'sku_m', name: 'M码', status: 'on_sale' }, { id: 'sku_off', name: '已下架规格', status: 'off_sale' }];
const mkMsg = (p: Omit<BizSessionMessage, 'id' | 'created_at'>, seq: number): BizSessionMessage => ({ id: `msg_${seq}`, created_at: new Date().toISOString(), ...p });

function evalPriceRules(items: unknown, orig: number): RuleError[] {
  if (!items || typeof items !== 'object' || Number.isNaN(orig) || orig <= 0) return [];
  const errs: RuleError[] = [];
  for (const [rk, rv] of Object.entries(items as Record<string, unknown>)) {
    if (!rv || typeof rv !== 'object') continue;
    for (const [col, raw] of Object.entries(rv as Record<string, unknown>)) {
      const n = Number(raw);
      if (raw !== '' && raw !== undefined && !Number.isNaN(n) && n > orig) {
        errs.push({ rule_id: 'rule.level_price_lte_original', message: `规格 ${rk} 的 ${col} 等级价 (${n}) 不可高于商品原价 (${orig})`, severity: 'error' });
      }
    }
  }
  return errs;
}

function buildSection(draft: DemoDraft, aspect: 'basic' | 'level_price'): A2UISection {
  if (aspect === 'basic') {
    const v = draft.values.basic;
    return {
      op_id: 'mall.product.create_basic', aspect: 'basic', title: '基本信息', preferred_surface: 'side_panel',
      missing: ['title', 'original_price'].filter((k) => !String(v[k] ?? '').trim()), rule_errors: [],
      fields: [
        { name: 'title', label: '商品名称', type: 'string', widget: 'text_input', required: true, placeholder: '请输入商品标题', value: v.title ?? '' },
        { name: 'original_price', label: '商品原价', type: 'decimal', widget: 'decimal_input', required: true, unit: '元', scale: 2, value: v.original_price ?? '' },
        { name: 'category_id', label: '商品类目', type: 'string', widget: 'tree_select', required: false, value: v.category_id ?? '' },
        { name: 'tags', label: '商品标签', type: 'array', widget: 'remote_select', required: false, value_set: 'mall.product_tags', multiple: true, value: v.tags ?? [] },
        { name: 'images', label: '商品主图', type: 'array', widget: 'media_gallery', required: false, upload_channel: 'mall.oss_direct', value: v.images ?? [] },
      ],
    };
  }
  const v = draft.values.level_price;
  const multi = draft.aspects.includes('basic');
  const orig = multi ? Number(draft.values.basic.original_price || draft.baseOriginalPrice) : draft.baseOriginalPrice;
  const items = (v.items as Record<string, Record<string, string>> | undefined) ?? {};
  const filled = Object.values(items).some((r) => r && Object.values(r).some((x) => String(x ?? '').trim() !== ''));
  return {
    op_id: 'mall.product.set_level_price', aspect: 'level_price', title: '等级价格', preferred_surface: 'side_panel',
    missing: filled ? [] : ['items'], rule_errors: evalPriceRules(items, orig),
    legacy_pages: [{ id: 'legacy_lp', title: '前往旧后台等级价页', path: '/legacy/mall/level-price' }],
    fields: [
      { name: 'product_id', label: '商品ID', type: 'string', widget: 'text_input', required: true, hidden: multi, read_only: !multi, value: multi ? '$pending' : (v.product_id ?? 'prod_101') },
      {
        name: 'items', label: '会员等级价格', type: 'object', widget: 'table_editor', required: true, row_key: 'id', row_label: 'name',
        columns: LEVEL_COLS, rows: multi ? [{ id: 'default', name: '默认规格', status: 'on_sale' }] : SC1_ROWS,
        cell: { value_type: 'type:mall.Money', dirty_only: true, disabled_when: "row.status != 'on_sale'", disabled_reason: '已下架规格不可调价' },
        batch_fill: ['column_set', 'column_discount'], mobile_compact: 'accordion_cards', value: items,
      },
    ],
  };
}

function nextFallback(sections: A2UISection[]): FallbackPrompt | null {
  for (const sec of sections) {
    if (sec.missing.length === 0) continue;
    const f = sec.fields.find((x) => x.name === sec.missing[0]);
    return { section_aspect: sec.aspect, field: sec.missing[0], title: f?.label ?? sec.missing[0], hint: sec.missing[0] === 'items' ? '请回复如「黑卡价 158」' : `请输入${f?.label ?? sec.missing[0]}` };
  }
  return null;
}

function projectDraft(rec: DemoRecord): void {
  const { draft, state } = rec;
  if (!draft) {
    state.active_draft_id = undefined; state.active_draft_revision = undefined; state.a2ui_form = null; state.fallback_prompt = null;
    return;
  }
  const sections = draft.aspects.map((a) => buildSection(draft, a));
  state.active_draft_id = draft.id; state.active_draft_revision = draft.revision;
  if (state.degraded) { state.a2ui_form = null; state.fallback_prompt = nextFallback(sections); return; }
  state.fallback_prompt = null;
  const form: A2UIForm = { draft_id: draft.id, revision: draft.revision, preferred_surface: 'side_panel', submit_action: 'finish_draft', sections };
  state.a2ui_form = form;
}

function applyDictation(draft: DemoDraft, text: string): boolean {
  let hit = false;
  const pm = text.match(/(?:原价|价格)[^\d]*(\d+(?:\.\d{1,2})?)/);
  if (pm && draft.aspects.includes('basic')) { draft.values.basic.original_price = pm[1]; hit = true; }
  const tm = text.match(/(?:名称改为|商品名(?:称)?(?:改为|为)?)\s*([^\s，,。]+)/);
  if (tm && draft.aspects.includes('basic')) { draft.values.basic.title = tm[1]; hit = true; }
  const rk = draft.aspects.includes('basic') ? 'default' : 'sku_s';
  const items = { ...((draft.values.level_price.items as Record<string, Record<string, string>>) ?? {}) };
  for (const [re, col] of [[/黑卡价?[^\d]*(\d+(?:\.\d{1,2})?)/, 'black_card'], [/金卡价?[^\d]*(\d+(?:\.\d{1,2})?)/, 'gold_card'], [/银卡价?[^\d]*(\d+(?:\.\d{1,2})?)/, 'silver_card']] as const) {
    const m = text.match(re);
    if (m && draft.aspects.includes('level_price')) { items[rk] = { ...(items[rk] ?? {}), [col]: m[1] }; hit = true; }
  }
  if (hit && draft.aspects.includes('level_price')) draft.values.level_price.items = items;
  return hit;
}

function buildDiffRows(draft: DemoDraft): DiffRow[] {
  const rows: DiffRow[] = [];
  if (draft.aspects.includes('basic')) {
    rows.push(
      { section_aspect: 'basic', field: 'title', label: '商品名称', before: UNKNOWN_VALUE_LABEL, after: String(draft.values.basic.title ?? ''), high_risk: false },
      { section_aspect: 'basic', field: 'original_price', label: '商品原价', before: UNKNOWN_VALUE_LABEL, after: String(draft.values.basic.original_price ?? ''), high_risk: false },
    );
  }
  if (draft.aspects.includes('level_price')) {
    const orig = Number(draft.values.basic.original_price || draft.baseOriginalPrice || 199);
    const items = (draft.values.level_price.items as Record<string, Record<string, string>>) ?? {};
    for (const [rk, cols] of Object.entries(items)) {
      for (const [col, val] of Object.entries(cols ?? {})) {
        if (!String(val ?? '').trim()) continue;
        const drop = orig > 0 && Number(val) < orig * 0.7;
        rows.push({ section_aspect: 'level_price', field: `items.${rk}.${col}`, label: `${rk}/${col}`, before: UNKNOWN_VALUE_LABEL, after: String(val), high_risk: drop, risk_reason: drop ? '折扣幅度超过 30%' : undefined });
      }
    }
  }
  return rows;
}

export class BizSessionDemoEngine {
  private sessions = new Map<string, DemoRecord>();
  private oauth = new Map<string, OAuthStatus>();
  private force401 = false;
  private seq = 1;

  simulateOAuth401(enabled: boolean): void { this.force401 = enabled; }
  getOAuthStatus(packId: string): OAuthStatus {
    if (this.force401) return { pack_id: packId, connected: false, status: 'expired' };
    return this.oauth.get(packId) ?? { pack_id: packId, connected: true, status: 'active', upstream_user_id: 'kp_emp_007', expires_at: new Date(Date.now() + 3600_000).toISOString() };
  }
  startOAuth(packId: string, redirectUri: string): OAuthStartResponse {
    const state = `demo_state_${this.seq++}`;
    return { authorize_url: `${redirectUri}?code=demo_code_${packId}&state=${state}&iss=https://kp-mall.demo`, state, expires_at: new Date(Date.now() + 300_000).toISOString() };
  }
  exchangeOAuth(packId: string, _req: OAuthExchangeRequest): OAuthStatus {
    this.force401 = false;
    const st: OAuthStatus = { pack_id: packId, connected: true, status: 'active', upstream_user_id: 'kp_emp_007', expires_at: new Date(Date.now() + 3600_000).toISOString() };
    this.oauth.set(packId, st);
    return st;
  }
  disconnectOAuth(packId: string): OAuthDisconnectResponse {
    this.oauth.set(packId, { pack_id: packId, connected: false, status: 'disconnected' });
    return { disconnected: true };
  }
  listPacks(): AvailablePack[] {
    return [
      {
        pack_id: 'kp-mall',
        title: '商城运营助手',
        version: '0.2.1',
        slot: 'candidate',
        oauth_connected: this.getOAuthStatus('kp-mall').connected,
        description: '商品创建、等级价格调整与促销配置',
      },
      {
        pack_id: 'erp-po',
        title: '采购订单助手',
        version: '0.1.4',
        slot: 'prod',
        oauth_connected: this.getOAuthStatus('erp-po').connected,
        description: '供应商询价、采购补货单起草与审批',
      },
    ];
  }
  getCapabilities(packId: string): PackCapabilities {
    const st = this.getOAuthStatus(packId);
    if (!st.connected) throw new BizApiError(401, 'oauth_reconnect_required', '业务平台 OAuth 授权已失效，请重新授权');
    if (packId === 'erp-po') {
      return {
        pack_id: packId, version: '0.1.4', slot: 'prod', upstream_user_id: st.upstream_user_id ?? 'erp_emp_007',
        permission_keys: ['erp:po:read', 'erp:po:write'],
        operations: [
          { id: 'erp.po.list', object: 'purchase_order', role: 'read', aspect: 'basic', title: '查询采购单', effect: 'read', read_only: true },
          { id: 'erp.po.create_draft', object: 'purchase_order', role: 'create', aspect: 'basic', title: '起草采购补货单', effect: 'write' },
          { id: 'erp.supplier.quote', object: 'supplier', role: 'read', aspect: 'quote', title: '核对供应商报价', effect: 'read', read_only: true },
        ],
      };
    }
    return {
      pack_id: packId, version: '0.2.1', slot: 'candidate', upstream_user_id: st.upstream_user_id ?? 'kp_emp_007',
      permission_keys: ['mall:product:read', 'mall:product:write', 'mall:price:write'],
      operations: [
        { id: 'mall.product.create_basic', object: 'product', role: 'create', aspect: 'basic', title: '创建商品', effect: 'write' },
        { id: 'mall.product.set_level_price', object: 'product', role: 'update', aspect: 'level_price', title: '配置等级价格', effect: 'write' },
        { id: 'mall.product.get', object: 'product', role: 'read', aspect: 'basic', title: '查询商品', effect: 'read', read_only: true },
      ],
    };
  }
  createSession(req: CreateBizSessionRequest): BizSessionState {
    const st = this.getOAuthStatus(req.pack_id);
    const meta = this.listPacks().find((p) => p.pack_id === req.pack_id);
    const version = meta?.version ?? '0.2.1';
    const slot = meta?.slot || 'candidate';
    const slotText = slot === 'prod' ? '正式版' : '候选验收版';
    const sid = `sess_demo_${this.seq++}`;
    const welcome = req.pack_id === 'kp-mall'
      ? `已接入 kp-mall (v${version} · ${slotText})。可说「创建商品并带等级价格」或「配置等级价格」。`
      : `已接入 ${meta?.title ?? req.pack_id} (${req.pack_id} v${version} · ${slotText})。可直接输入业务指令开始草稿协同。`;
    const state: BizSessionState = {
      session_id: sid, pack_id: req.pack_id, pack_version: version, slot,
      upstream_user_id: st.upstream_user_id, degraded: Boolean(req.degraded), oauth_required: !st.connected,
      a2ui_form: null, fallback_prompt: null,
      messages: [mkMsg({ role: 'assistant', kind: st.connected ? 'text' : 'oauth_prompt', content: st.connected ? welcome : '请先完成业务平台 OAuth 授权。' }, this.seq++)],
    };
    this.sessions.set(sid, { state, draft: null, tokens: new Map() });
    return structuredClone(state);
  }
  getSession(sessionId: string): BizSessionState { return structuredClone(this.mustGet(sessionId).state); }
  setMode(sessionId: string, degraded: boolean): BizSessionState {
    const rec = this.mustGet(sessionId);
    rec.state.degraded = degraded;
    projectDraft(rec);
    return structuredClone(rec.state);
  }
  sendMessage(sessionId: string, req: SendBizMessageRequest): BizSessionState {
    const rec = this.mustGet(sessionId);
    const text = req.content.trim();
    rec.state.messages.push(mkMsg({ role: 'user', kind: 'text', content: text || req.trigger_op_id || '选择候选项' }, this.seq++));
    if (!this.getOAuthStatus(rec.state.pack_id).connected) {
      rec.state.oauth_required = true;
      rec.state.messages.push(mkMsg({ role: 'assistant', kind: 'oauth_prompt', content: '业务平台授权已过期（401），请点击「重新授权」恢复会话。' }, this.seq++));
      return structuredClone(rec.state);
    }
    rec.state.oauth_required = false;
    const hasPendingConfirm = rec.state.messages.some((m) => m.kind === 'confirm_diff' && !m.confirm_superseded && !m.confirm_executed);
    if (/^(确认|确定|同意|好的确认|确认保存|确认提交|confirm)$/i.test(text) && hasPendingConfirm) {
      rec.state.messages.push(mkMsg({ role: 'assistant', kind: 'text', content: '口头文字「确认」不会执行写入，请点击上方确认卡片的「确认保存」按钮。' }, this.seq++));
      return structuredClone(rec.state);
    }
    this.routeTurn(rec, text, req);
    return structuredClone(rec.state);
  }
  patchDraft(sessionId: string, req: PatchDraftRequest): BizSessionState {
    const rec = this.mustGet(sessionId);
    if (!rec.draft) throw new BizApiError(404, 'not_found', '当前会话无活动草稿');
    if (req.expected_revision !== rec.draft.revision) throw new BizApiError(409, 'draft_revision_conflict', `草稿版本冲突：期望 v${req.expected_revision}，当前 v${rec.draft.revision}`);
    Object.assign(req.section_aspect === 'level_price' ? rec.draft.values.level_price : rec.draft.values.basic, req.values);
    rec.draft.revision += 1; this.supersedeConfirms(rec); projectDraft(rec);
    return structuredClone(rec.state);
  }
  finishDraft(sessionId: string): BizSessionState {
    const rec = this.mustGet(sessionId);
    if (!rec.draft) throw new BizApiError(404, 'not_found', '当前会话无活动草稿');
    const rows = buildDiffRows(rec.draft);
    const token = `cfm_demo_${this.seq++}_${rec.draft.revision}`;
    const confirm: ConfirmMessage = {
      draft_id: rec.draft.id, draft_revision: rec.draft.revision, confirm_token: token,
      expires_at: new Date(Date.now() + 300_000).toISOString(),
      summary_title: rec.draft.aspects.length > 1 ? '创建商品并配置等级价格' : '保存变更确认',
      rows, has_high_risk: rows.some((r) => r.high_risk),
    };
    const msg = mkMsg({ role: 'assistant', kind: 'confirm_diff', content: '请核对变更明细并点击「确认保存」：', confirm }, this.seq++);
    rec.state.messages.push(msg); rec.tokens.set(token, { messageId: msg.id, revision: rec.draft.revision, used: false });
    return structuredClone(rec.state);
  }
  confirmDraft(sessionId: string, token: string): BizSessionState {
    const rec = this.mustGet(sessionId);
    const entry = rec.tokens.get(token);
    if (!entry || entry.used || !rec.draft || entry.revision !== rec.draft.revision) throw new BizApiError(409, 'confirm_token_replayed', '确认令牌已失效或已使用');
    entry.used = true;
    const card = rec.state.messages.find((m) => m.id === entry.messageId);
    if (card) card.confirm_executed = true;
    const draft = rec.draft; rec.draft = null; projectDraft(rec);
    rec.state.messages.push(mkMsg({
      role: 'assistant', kind: 'execution_report', content: '写入已完成并通过回读核实。',
      execution_report: {
        draft_id: draft.id, status: 'completed', readback_verified: true,
        steps: draft.aspects.map((a) => ({ aspect: a, op_id: a === 'basic' ? 'mall.product.create_basic' : 'mall.product.set_level_price', status: 'succeeded', readback_verified: true })),
        recommendations: [{ id: 'rec_1', op_id: 'mall.product.set_level_price', priority: 1, title: '继续调整会员等级价', reason: '刚完成商品变更，可继续精调等级价格' }],
      },
    }, this.seq++));
    return structuredClone(rec.state);
  }
  private routeTurn(rec: DemoRecord, text: string, req: SendBizMessageRequest): void {
    if (rec.state.degraded && rec.draft && rec.state.fallback_prompt) {
      const fp = rec.state.fallback_prompt;
      const target = fp.section_aspect === 'level_price' ? rec.draft.values.level_price : rec.draft.values.basic;
      target[fp.field] = fp.field === 'items' ? { default: { black_card: text.replace(/[^\d.]/g, '') || '158' } } : text;
      rec.draft.revision += 1; this.supersedeConfirms(rec); projectDraft(rec);
      const next = rec.state.fallback_prompt;
      rec.state.messages.push(next ? mkMsg({ role: 'assistant', kind: 'fallback_question', content: next.hint ?? `请填写${next.title}`, fallback_prompt: next }, this.seq++) : mkMsg({ role: 'assistant', kind: 'text', content: '必填字段已齐备，点击「完成填写」生成确认卡。' }, this.seq++));
      return;
    }
    if (req.select_candidate_id) { this.openDraft(rec, ['level_price'], { product_id: req.select_candidate_id }, '已选定商品，打开等级价格表单。'); return; }
    if (rec.draft && applyDictation(rec.draft, text)) {
      rec.draft.revision += 1; this.supersedeConfirms(rec); projectDraft(rec);
      rec.state.messages.push(mkMsg({ role: 'assistant', kind: 'text', content: `已同步更新草稿至 v${rec.draft.revision}。` }, this.seq++));
      return;
    }
    if (/同名|消歧|春季外套/.test(text) && !/创建/.test(text)) {
      rec.state.messages.push(mkMsg({ role: 'assistant', kind: 'disambiguate', content: '匹配到多个同名商品，请点选目标对象：', candidates: DEMO_CANDIDATES }, this.seq++));
      return;
    }
    if ((/创建/.test(text) && /等级/.test(text)) || req.trigger_op_id === 'mall.product.create_with_level_price') {
      this.openDraft(rec, ['basic', 'level_price'], { title: '春季新款外套', original_price: '199' }, '已组合「基本信息 + 等级价格」复合表单（product_id 自动隐藏）。');
    } else if (/等级价/.test(text) || req.trigger_op_id === 'mall.product.set_level_price') {
      this.openDraft(rec, ['level_price'], { product_id: 'prod_101' }, '已打开单块「等级价格」表单，可手填或口述改价。');
    } else {
      this.openDraft(rec, ['basic'], {}, '已为您打开「创建商品」草稿。');
    }
  }
  private openDraft(rec: DemoRecord, aspects: Array<'basic' | 'level_price'>, init: Record<string, unknown>, reply: string): void {
    this.supersedeConfirms(rec);
    rec.draft = { id: `draft_demo_${this.seq++}`, revision: 1, aspects, baseOriginalPrice: 199, values: { basic: { title: init.title ?? '', original_price: init.original_price ?? '' }, level_price: { product_id: init.product_id ?? 'prod_101', items: {} } } };
    projectDraft(rec);
    const fp = rec.state.fallback_prompt;
    rec.state.messages.push(fp ? mkMsg({ role: 'assistant', kind: 'fallback_question', content: fp.hint ?? `请填写${fp.title}`, fallback_prompt: fp }, this.seq++) : mkMsg({ role: 'assistant', kind: 'text', content: reply }, this.seq++));
  }
  private supersedeConfirms(rec: DemoRecord): void { for (const m of rec.state.messages) if (m.kind === 'confirm_diff' && !m.confirm_executed) m.confirm_superseded = true; }
  private mustGet(sessionId: string): DemoRecord {
    const rec = this.sessions.get(sessionId);
    if (!rec) throw new BizApiError(404, 'not_found', `会话不存在: ${sessionId}`);
    return rec;
  }
}
