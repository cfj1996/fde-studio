import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { createBizSessionClient, BizApiError } from '../../api/bizSessionClient';
import { containsRawBase64Media } from '../../api/base64Guard';
import type { A2UIField, A2UIForm, MediaGalleryItem, SpecAxis, SpecSkuRow } from '../../api/bizSessionTypes';
import { TableEditorWidget } from './widgets/TableEditorWidget';
import { SpecMatrixWidget } from './widgets/SpecMatrixWidget';
import { TreeSelectWidget } from './widgets/TreeSelectWidget';
import { RemoteSelectWidget } from './widgets/RemoteSelectWidget';
import { MediaGalleryWidget } from './widgets/MediaGalleryWidget';
import { A2UIFormPanel } from './A2UIFormPanel';

describe('A2UI 5 E-Commerce Widgets (A6)', () => {
  it('TableEditorWidget edits cells, batch-fills column, disables off-sale rows, and falls back to mobile accordion cards', () => {
    const field: A2UIField = {
      name: 'items',
      label: '会员等级价格',
      type: 'object',
      widget: 'table_editor',
      required: true,
      row_key: 'id',
      row_label: 'name',
      rows: [
        { id: 'sku_s', name: 'S码', status: 'on_sale' },
        { id: 'sku_m', name: 'M码', status: 'on_sale' },
        { id: 'sku_off', name: '已下架规格', status: 'off_sale' },
      ],
      columns: [
        { value: 'silver_card', label: '银卡' },
        { value: 'black_card', label: '黑卡' },
      ],
      cell: {
        value_type: 'type:mall.Money',
        disabled_when: "row.status != 'on_sale'",
        disabled_reason: '已下架规格不可调价',
      },
      batch_fill: ['column_set', 'column_discount'],
      mobile_compact: 'accordion_cards',
    };
    const onChange = vi.fn();

    const { rerender } = render(
      <TableEditorWidget
        field={field}
        value={{ sku_s: { silver_card: '188', black_card: '168' } }}
        onChange={onChange}
        mobileMode={false}
      />,
    );

    expect(screen.getByTestId('table-editor-table')).toBeInTheDocument();
    expect(screen.getByText('已下架规格不可调价')).toBeInTheDocument();

    // Off-sale row input is disabled
    const offSaleInput = screen.getByLabelText('已下架规格-银卡') as HTMLInputElement;
    expect(offSaleInput.disabled).toBe(true);

    // Direct cell edit
    const mBlackInput = screen.getByLabelText('M码-黑卡');
    fireEvent.change(mBlackInput, { target: { value: '158' } });
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        sku_m: expect.objectContaining({ black_card: '158' }),
      }),
    );

    // Batch fill column across enabled rows only
    fireEvent.change(screen.getByLabelText('批量填充列'), { target: { value: 'black_card' } });
    fireEvent.change(screen.getByLabelText('批量填充值'), { target: { value: '150' } });
    fireEvent.click(screen.getByRole('button', { name: '一键填充' }));
    const lastBatch = onChange.mock.calls.at(-1)?.[0] as Record<string, Record<string, string>>;
    expect(lastBatch.sku_s.black_card).toBe('150');
    expect(lastBatch.sku_m.black_card).toBe('150');
    expect(lastBatch.sku_off?.black_card).toBeUndefined();

    // Mobile PWA collapsible accordion card fallback
    rerender(
      <TableEditorWidget
        field={field}
        value={{ sku_s: { silver_card: '188', black_card: '150' } }}
        onChange={onChange}
        mobileMode={true}
      />,
    );
    expect(screen.getByTestId('table-editor-accordion')).toBeInTheDocument();
    const sToggle = screen.getByRole('button', { name: /S码/ });
    expect(sToggle).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(sToggle);
    expect(sToggle).toHaveAttribute('aria-expanded', 'false');

    // Plural mobile_compact='accordion_cards' (as emitted by kp-mall) triggers accordion when mobileMode omitted
    rerender(
      <TableEditorWidget
        field={field}
        value={{ sku_s: { silver_card: '188', black_card: '150' } }}
        onChange={onChange}
      />,
    );
    expect(screen.getByTestId('table-editor-accordion')).toBeInTheDocument();
  });

  it('SpecMatrixWidget generates Cartesian SKU rows preserving sku_id, supports batch fill and mobile accordion mode', () => {
    const field: A2UIField = {
      name: 'specs',
      label: '多规格 SKU 矩阵',
      type: 'object',
      widget: 'spec_matrix',
      required: false,
      mobile_compact: 'accordion_card',
    };
    const initialValue: { axes: SpecAxis[]; skus: SpecSkuRow[] } = {
      axes: [
        { name: '颜色', values: ['蓝色', '黑色'] },
        { name: '尺码', values: ['M'] },
      ],
      skus: [
        { sku_id: 'SKU-BLUE-M', key: '颜色:蓝色|尺码:M', specs: { 颜色: '蓝色', 尺码: 'M' }, label: '蓝色 / M', price: '199', stock: '20' },
        { sku_id: 'SKU-BLACK-M', key: '颜色:黑色|尺码:M', specs: { 颜色: '黑色', 尺码: 'M' }, label: '黑色 / M', price: '199', stock: '15' },
      ],
    };
    const onChange = vi.fn();

    const { rerender } = render(
      <SpecMatrixWidget field={field} value={initialValue} onChange={onChange} mobileMode={false} />,
    );

    expect(screen.getByTestId('spec-matrix-table')).toBeInTheDocument();
    expect(screen.getByText('蓝色 / M')).toBeInTheDocument();

    // Add value 'L' to 尺码 axis -> 2x2 = 4 SKUs preserving existing sku_id
    fireEvent.change(screen.getByLabelText('新增尺码选项'), { target: { value: 'L' } });
    fireEvent.click(screen.getByRole('button', { name: '添加尺码' }));
    const afterAdd = onChange.mock.calls.at(-1)?.[0] as { axes: SpecAxis[]; skus: SpecSkuRow[] };
    expect(afterAdd.skus).toHaveLength(4);
    expect(afterAdd.skus.find((s) => s.label === '蓝色 / M')?.sku_id).toBe('SKU-BLUE-M');

    // Batch fill price & stock
    rerender(<SpecMatrixWidget field={field} value={afterAdd} onChange={onChange} mobileMode={false} />);
    fireEvent.change(screen.getByLabelText('批量售价'), { target: { value: '219' } });
    fireEvent.change(screen.getByLabelText('批量库存'), { target: { value: '50' } });
    fireEvent.click(screen.getByRole('button', { name: '批量填充' }));
    const afterBatch = onChange.mock.calls.at(-1)?.[0] as { skus: SpecSkuRow[] };
    expect(afterBatch.skus.every((s) => s.price === '219' && s.stock === '50')).toBe(true);

    // Mobile accordion card mode (explicit mobileMode=true and plural mobile_compact='accordion_cards')
    rerender(<SpecMatrixWidget field={field} value={afterBatch} onChange={onChange} mobileMode={true} />);
    expect(screen.getByTestId('spec-matrix-accordion')).toBeInTheDocument();

    rerender(
      <SpecMatrixWidget
        field={{ ...field, mobile_compact: 'accordion_cards' }}
        value={afterBatch}
        onChange={onChange}
      />,
    );
    expect(screen.getByTestId('spec-matrix-accordion')).toBeInTheDocument();
  });

  it('TreeSelectWidget searches nested category tree and displays full path breadcrumb', () => {
    const field: A2UIField = {
      name: 'category_id',
      label: '商品类目',
      type: 'string',
      widget: 'tree_select',
      required: true,
      tree_nodes: [
        {
          id: 'cat_apparel',
          label: '服饰鞋包',
          children: [
            {
              id: 'cat_men',
              label: '男装',
              children: [{ id: 'cat_coat', label: '外套' }],
            },
          ],
        },
        { id: 'cat_digital', label: '数码家电', children: [] },
      ],
    };
    const onChange = vi.fn();

    const { rerender } = render(<TreeSelectWidget field={field} value="" onChange={onChange} />);
    fireEvent.change(screen.getByPlaceholderText('搜索分类名称...'), { target: { value: '外套' } });
    expect(screen.queryByText('数码家电')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '选择 外套' }));
    expect(onChange).toHaveBeenCalledWith('cat_coat');

    rerender(<TreeSelectWidget field={field} value="cat_coat" onChange={onChange} />);
    expect(screen.getByTestId('tree-select-breadcrumb')).toHaveTextContent('服饰鞋包 / 男装 / 外套');
  });

  it('RemoteSelectWidget debounces remote search and supports multi-select tag chips', async () => {
    const field: A2UIField = {
      name: 'tags',
      label: '商品标签',
      type: 'array',
      widget: 'remote_select',
      required: false,
      value_set: 'mall.product_tags',
      multiple: true,
    };
    const onSearchRemote = vi.fn(async (_vs: string, q: string) => [
      { value: 'spring_new', label: '春季新品' },
      { value: 'hot_sale', label: '爆款推荐' },
    ].filter((opt) => !q || opt.label.includes(q)));
    const onChange = vi.fn();

    const { rerender } = render(
      <RemoteSelectWidget
        field={field}
        value={['spring_new']}
        onChange={onChange}
        onSearchRemote={onSearchRemote}
        debounceMs={0}
      />,
    );

    fireEvent.change(screen.getByPlaceholderText('搜索商品标签...'), { target: { value: '爆款' } });
    await waitFor(() => {
      expect(onSearchRemote).toHaveBeenCalledWith('mall.product_tags', '爆款');
    });

    fireEvent.click(await screen.findByRole('button', { name: /爆款推荐/ }));
    expect(onChange).toHaveBeenCalledWith(['spring_new', 'hot_sale']);

    rerender(
      <RemoteSelectWidget
        field={field}
        value={['spring_new', 'hot_sale']}
        onChange={onChange}
        onSearchRemote={onSearchRemote}
        debounceMs={0}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: '移除 春季新品' }));
    expect(onChange).toHaveBeenLastCalledWith(['hot_sale']);
  });

  it('MediaGalleryWidget uploads via channel callback with zero base64, supports reorder, set cover, and remove', async () => {
    const field: A2UIField = {
      name: 'images',
      label: '商品主图',
      type: 'array',
      widget: 'media_gallery',
      required: false,
      upload_channel: 'mall.oss_direct',
    };
    const initial: MediaGalleryItem[] = [
      { asset_id: 'ast_1', url: 'https://cdn.example.com/1.jpg', name: '图1.jpg' },
      { asset_id: 'ast_2', url: 'https://cdn.example.com/2.jpg', name: '图2.jpg' },
    ];
    const onUpload = vi.fn(async (file: File) => ({
      asset_id: 'ast_3',
      url: `https://cdn.example.com/${file.name}`,
      name: file.name,
    }));
    const onChange = vi.fn();

    render(
      <MediaGalleryWidget field={field} value={initial} onChange={onChange} onUpload={onUpload} />,
    );

    // Upload file -> only {asset_id, url, name}, strictly zero base64
    const fileInput = screen.getByLabelText('上传商品主图') as HTMLInputElement;
    const file = new File(['binary'], 'coat.png', { type: 'image/png' });
    fireEvent.change(fileInput, { target: { files: [file] } });

    await waitFor(() => expect(onUpload).toHaveBeenCalledWith(file, 'mall.oss_direct'));
    const uploadedList = onChange.mock.calls.at(-1)?.[0] as MediaGalleryItem[];
    expect(uploadedList).toHaveLength(3);
    expect(uploadedList[2]).toEqual({
      asset_id: 'ast_3',
      url: 'https://cdn.example.com/coat.png',
      name: 'coat.png',
    });
    expect(containsRawBase64Media(uploadedList)).toBe(false);

    // Set cover on second image
    fireEvent.click(screen.getAllByRole('button', { name: '设为首图' })[0]);
    const reorderedCover = onChange.mock.calls.at(-1)?.[0] as MediaGalleryItem[];
    expect(reorderedCover[0].asset_id).toBe('ast_2');

    // Move first image right
    fireEvent.click(screen.getAllByRole('button', { name: '右移' })[0]);
    const movedRight = onChange.mock.calls.at(-1)?.[0] as MediaGalleryItem[];
    expect(movedRight[0].asset_id).toBe('ast_2');

    // Reject base64 data URI if buggy uploader returns one
    const badUpload = vi.fn(async () => ({
      asset_id: 'ast_bad',
      url: 'data:image/png;base64,iVBORw0KGgo=',
      name: 'bad.png',
    }));
    onChange.mockClear();
    render(
      <MediaGalleryWidget field={field} value={initial} onChange={onChange} onUpload={badUpload} />,
    );
    const badInput = screen.getAllByLabelText('上传商品主图')[1];
    fireEvent.change(badInput, { target: { files: [file] } });
    expect(await screen.findByRole('alert')).toHaveTextContent(/Base64/);
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe('A2UIFormPanel Scenario 2 Composition & D26 Redline (A3)', () => {
  it('composes basic + level_price into ONE form, hides hidden product_id, renders rule_errors, and finish button ONLY triggers onFinishDraft', () => {
    const form: A2UIForm = {
      draft_id: 'draft_sc2',
      revision: 3,
      preferred_surface: 'side_panel',
      submit_action: 'finish_draft',
      sections: [
        {
          op_id: 'mall.product.create_basic',
          aspect: 'basic',
          title: '基本信息',
          preferred_surface: 'side_panel',
          missing: [],
          rule_errors: [],
          fields: [
            { name: 'title', label: '商品名称', type: 'string', widget: 'text_input', required: true, value: '春季轻薄外套' },
            { name: 'original_price', label: '商品原价', type: 'decimal', widget: 'decimal_input', required: true, unit: '元', value: '199' },
            { name: 'sku_code', label: '内部编码', type: 'string', widget: 'text_input', required: false, disabled: true, disabled_reason: '由系统自动生成' },
          ],
        },
        {
          op_id: 'mall.product.set_level_price',
          aspect: 'level_price',
          title: '等级价格',
          preferred_surface: 'side_panel',
          missing: [],
          rule_errors: [{ rule_id: 'rule.level_price_lte_original', message: '等级价不可高于商品原价 (199)' }],
          legacy_pages: [{ id: 'legacy_lp', title: '前往旧后台等级价页', path: '/legacy/level-price' }],
          fields: [
            { name: 'product_id', label: '商品ID', type: 'string', widget: 'text_input', required: true, hidden: true, value: '$pending' },
            {
              name: 'items',
              label: '会员等级价格',
              type: 'object',
              widget: 'table_editor',
              required: true,
              rows: [{ id: 'default', name: '默认规格', status: 'on_sale' }],
              columns: [{ value: 'black_card', label: '黑卡' }],
              value: { default: { black_card: '220' } },
            },
          ],
        },
      ],
    };
    const onPatchDraft = vi.fn();
    const onFinishDraft = vi.fn();

    render(
      <A2UIFormPanel
        form={form}
        onPatchDraft={onPatchDraft}
        onFinishDraft={onFinishDraft}
        mobileMode={false}
      />,
    );

    expect(screen.getByText('基本信息')).toBeInTheDocument();
    expect(screen.getByText('等级价格')).toBeInTheDocument();
    expect(screen.getByText(/v3/)).toBeInTheDocument();
    expect(screen.queryByLabelText('商品ID')).not.toBeInTheDocument();
    expect(screen.getByText('由系统自动生成')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent('等级价不可高于商品原价');
    expect(screen.getByRole('link', { name: /前往旧后台等级价页/ })).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText(/商品名称/), { target: { value: '春季防风外套' } });
    expect(onPatchDraft).toHaveBeenCalledWith('basic', { title: '春季防风外套' }, 3);

    const finishBtn = screen.getByRole('button', { name: '完成填写' });
    fireEvent.click(finishBtn);
    expect(onFinishDraft).toHaveBeenCalledTimes(1);
  });
});

describe('BizSessionClient Live Contract & Demo Engine', () => {
  it('calls exact /api/v2/agent/* REST endpoints in live mode and maps 401/409 error envelopes', async () => {
    const calls: Array<{ url: string; method: string; body?: string }> = [];
    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      calls.push({ url, method, body: typeof init?.body === 'string' ? init.body : undefined });
      if (url.endsWith('/draft')) {
        return new Response(
          JSON.stringify({ error: { code: 'draft_revision_conflict', message: 'revision mismatch' } }),
          { status: 409, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/capabilities')) {
        return new Response(
          JSON.stringify({ error: { code: 'oauth_reconnect_required', message: 'token expired' } }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response(
        JSON.stringify({
          session_id: 'sess_1',
          pack_id: 'kp-mall',
          pack_version: '0.2.1',
          slot: 'prod',
          degraded: false,
          oauth_required: false,
          messages: [],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      );
    });

    const client = createBizSessionClient({
      mode: 'live',
      baseUrl: '/api/v2/agent',
      fetchImpl: mockFetch as unknown as typeof fetch,
    });

    await client.createSession({ pack_id: 'kp-mall', degraded: false });
    await client.finishDraft('sess_1');
    await client.confirmDraft('sess_1', 'tok_abc');

    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'POST /api/v2/agent/sessions',
      'POST /api/v2/agent/sessions/sess_1/draft/finish',
      'POST /api/v2/agent/sessions/sess_1/confirm',
    ]);

    await expect(client.getCapabilities('kp-mall')).rejects.toMatchObject({
      status: 401,
      code: 'oauth_reconnect_required',
    });
    await expect(
      client.patchDraft('sess_1', { expected_revision: 1, section_aspect: 'basic', values: { title: 'x' } }),
    ).rejects.toBeInstanceOf(BizApiError);
  });

  it('demo engine supports Scenario 2 composition, CEL validation, text-confirm refusal, invalidation on edit, and degraded FallbackPrompt', async () => {
    const client = createBizSessionClient({ mode: 'demo' });
    const session = await client.createSession({ pack_id: 'kp-mall' });

    // Scenario 2: create product + level price -> 2 sections in ONE A2UIForm, product_id hidden
    const s2 = await client.sendMessage(session.session_id, { content: '创建商品并带等级价格' });
    expect(s2.a2ui_form?.sections).toHaveLength(2);
    const lpSection = s2.a2ui_form?.sections.find((s) => s.aspect === 'level_price');
    expect(lpSection?.fields.find((f) => f.name === 'product_id')?.hidden).toBe(true);

    // Trigger cross-section CEL error: level_price (250) > original_price (199)
    const badPatch = await client.patchDraft(session.session_id, {
      expected_revision: s2.active_draft_revision!,
      section_aspect: 'level_price',
      values: { items: { default: { silver_card: '250', black_card: '158' } } },
    });
    expect(badPatch.a2ui_form?.sections[1].rule_errors.length).toBeGreaterThan(0);

    // Fix via chat dictation
    const fixed = await client.sendMessage(session.session_id, { content: '把价格改成 260，黑卡价 158' });
    expect(fixed.a2ui_form?.sections[1].rule_errors).toHaveLength(0);

    // Finish draft -> confirm_diff card in messages (NEVER executes directly)
    const withConfirm = await client.finishDraft(session.session_id);
    const confirmMsg = withConfirm.messages.find((m) => m.kind === 'confirm_diff');
    expect(confirmMsg?.confirm?.confirm_token).toBeTruthy();

    // Text "确认" / "确认保存" / "confirm" MUST be refused and NEVER execute
    const refused = await client.sendMessage(session.session_id, { content: '确认' });
    expect(refused.messages.some((m) => m.kind === 'execution_report')).toBe(false);
    expect(refused.messages.at(-1)?.content).toMatch(/确认保存/);
    const refusedEn = await client.sendMessage(session.session_id, { content: 'confirm' });
    expect(refusedEn.messages.some((m) => m.kind === 'execution_report')).toBe(false);
    const refusedSave = await client.sendMessage(session.session_id, { content: '确认保存' });
    expect(refusedSave.messages.some((m) => m.kind === 'execution_report')).toBe(false);

    // Editing draft supersedes previous confirm card
    const edited = await client.patchDraft(session.session_id, {
      expected_revision: refusedSave.active_draft_revision!,
      section_aspect: 'basic',
      values: { title: '春季新款夹克' },
    });
    const oldCard = edited.messages.find((m) => m.id === confirmMsg?.id);
    expect(oldCard?.confirm_superseded).toBe(true);

    // Finish again & confirm with token -> execution_report with readback_verified + recommendations
    const reConfirmed = await client.finishDraft(session.session_id);
    const latestCard = [...reConfirmed.messages].reverse().find((m) => m.kind === 'confirm_diff');
    const executed = await client.confirmDraft(session.session_id, latestCard!.confirm!.confirm_token);
    const report = executed.messages.find((m) => m.kind === 'execution_report')?.execution_report;
    expect(report?.readback_verified).toBe(true);
    expect(report?.recommendations?.length).toBeGreaterThan(0);

    // Opening a new draft supersedes any unexecuted pending confirm card
    const s3 = await client.createSession({ pack_id: 'kp-mall' });
    await client.sendMessage(s3.session_id, { content: '配置等级价格' });
    const s3Pending = await client.finishDraft(s3.session_id);
    const s3CardId = s3Pending.messages.at(-1)?.id;
    const s3NewDraft = await client.sendMessage(s3.session_id, { content: '创建商品' });
    expect(s3NewDraft.messages.find((m) => m.id === s3CardId)?.confirm_superseded).toBe(true);

    // Degraded mode -> sequential FallbackPrompt Q&A, no A2UIForm
    const degradedSession = await client.setSessionMode(session.session_id, true);
    const ask1 = await client.sendMessage(degradedSession.session_id, { content: '创建商品' });
    expect(ask1.a2ui_form).toBeNull();
    expect(ask1.fallback_prompt?.field).toBeTruthy();

    // Disambiguation candidates & OAuth 401 reconnect simulation
    const stdSession = await client.createSession({ pack_id: 'kp-mall' });
    const disamb = await client.sendMessage(stdSession.session_id, { content: '春季外套同名消歧' });
    expect(disamb.messages.at(-1)?.kind).toBe('disambiguate');
    expect(disamb.messages.at(-1)?.candidates?.length).toBeGreaterThanOrEqual(2);
    const picked = await client.sendMessage(stdSession.session_id, { content: '', select_candidate_id: 'prod_102' });
    expect(picked.a2ui_form?.sections[0].aspect).toBe('level_price');

    client.getDemoEngine().simulateOAuth401(true);
    await expect(client.getCapabilities('kp-mall')).rejects.toMatchObject({ status: 401, code: 'oauth_reconnect_required' });
    const started = await client.startOAuth('kp-mall', 'https://app.local/agent/oauth/callback');
    expect(started.authorize_url).toContain('demo_code_kp-mall');
    const exchanged = await client.exchangeOAuth('kp-mall', { code: 'demo', state: started.state, iss: 'https://kp-mall.demo' });
    expect(exchanged.connected).toBe(true);
  });

  it('exercises all 12 /api/v2/agent/* endpoints and blocks base64 payloads in sendMessage/patchDraft', async () => {
    const endpoints: string[] = [];
    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      endpoints.push(`${init?.method ?? 'GET'} ${String(input)}`);
      return new Response(JSON.stringify({ ok: true, disconnected: true, messages: [] }), { status: 200 });
    });
    const client = createBizSessionClient({ mode: 'live', baseUrl: '/api/v2/agent', fetchImpl: mockFetch as unknown as typeof fetch });

    await client.getOAuthStatus('kp-mall');
    await client.startOAuth('kp-mall', '/agent/oauth/callback');
    await client.exchangeOAuth('kp-mall', { code: 'c', state: 's', iss: 'i' });
    await client.disconnectOAuth('kp-mall');
    await client.getCapabilities('kp-mall');
    await client.createSession({ pack_id: 'kp-mall' });
    await client.getSession('s1');
    await client.setSessionMode('s1', true);
    await client.sendMessage('s1', { content: 'hi' });
    await client.patchDraft('s1', { expected_revision: 1, section_aspect: 'basic', values: { title: 'A' } });
    await client.finishDraft('s1');
    await client.confirmDraft('s1', 'tok_1');

    expect(endpoints).toEqual([
      'GET /api/v2/agent/oauth/kp-mall/status',
      'POST /api/v2/agent/oauth/kp-mall/start',
      'POST /api/v2/agent/oauth/kp-mall/exchange',
      'POST /api/v2/agent/oauth/kp-mall/disconnect',
      'GET /api/v2/agent/packs/kp-mall/capabilities',
      'POST /api/v2/agent/sessions',
      'GET /api/v2/agent/sessions/s1',
      'PATCH /api/v2/agent/sessions/s1/mode',
      'POST /api/v2/agent/sessions/s1/messages',
      'PATCH /api/v2/agent/sessions/s1/draft',
      'POST /api/v2/agent/sessions/s1/draft/finish',
      'POST /api/v2/agent/sessions/s1/confirm',
    ]);

    expect(() =>
      client.patchDraft('s1', {
        expected_revision: 1,
        section_aspect: 'basic',
        values: { images: [{ asset_id: 'x', url: 'data:image/png;base64,AAAA' }] },
      }),
    ).toThrow(/Base64/);
  });
});
