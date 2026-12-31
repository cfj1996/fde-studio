import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import React from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  A2UIFormPanel,
  A2UIViewRenderer,
  CORE_CATALOG,
  MatrixEditorWidget,
  MediaGalleryWidget,
  RecordListWidget,
  RemoteSelectWidget,
  isSafeLegacyPageUrl,
  normalizeWidgetId,
} from './index';
import type { A2UIForm, A2UIView, DraftRowPatch } from './types';

afterEach(() => {
  cleanup();
});

describe('core-v1 catalog parity & normalization', () => {
  it('matches Go embedded catalog_core_v1.json byte-for-byte and resolves aliases', () => {
    const tsJson = readFileSync(resolve(__dirname, '../catalog/core-v1.json'), 'utf8').trim();
    const goJson = readFileSync(
      resolve(__dirname, '../../../hub/pkg/bizpack/catalog_core_v1.json'),
      'utf8',
    ).trim();
    expect(tsJson).toBe(goJson);
    expect(CORE_CATALOG.version).toBe('core-v1');
    expect(normalizeWidgetId('table_editor')).toBe('matrix_editor');
    expect(normalizeWidgetId('spec_matrix')).toBe('matrix_editor');
    expect(normalizeWidgetId('array_editor')).toBe('record_list');
    expect(normalizeWidgetId('cascader')).toBe('tree_select');
  });

  it('validates safe legacy_pages URLs strictly', () => {
    expect(isSafeLegacyPageUrl('/admin/products/1001')).toBe(true);
    expect(isSafeLegacyPageUrl('javascript:alert(1)')).toBe(false);
    expect(isSafeLegacyPageUrl('https://evil.example/phish')).toBe(false);
    expect(isSafeLegacyPageUrl('//evil.example/a')).toBe(false);
    expect(isSafeLegacyPageUrl('/admin/../etc/passwd')).toBe(false);
  });
});

describe('A2UIFormPanel debounced serial PATCH queue & security', () => {
  it('coalesces 10 rapid edits into serial non-conflicting PATCH calls and flushes before finish', async () => {
    let rev = 1;
    const seenRevs: number[] = [];
    const onPatch = vi.fn(async (expectedRev: number) => {
      seenRevs.push(expectedRev);
      rev += 1;
      return rev;
    });
    const onFinish = vi.fn(async () => {});

    const form: A2UIForm = {
      draft_id: 'dr_1',
      revision: 1,
      preferred_surface: 'side_panel',
      submit_action: 'finish_draft',
      sections: [
        {
          op_id: 'mall.product.create',
          aspect: 'basic',
          title: '基础信息',
          preferred_surface: 'side_panel',
          missing: [],
          rule_errors: [],
          fields: [
            {
              name: 'title',
              label: '商品名称',
              type: 'string',
              widget: 'text_input',
              required: true,
              value: '',
            },
          ],
          legacy_pages: [
            { id: 'safe', title: '旧版编辑页', path: '/admin/product/edit' },
            { id: 'xss', title: '恶意链接', path: 'javascript:alert(1)' },
          ],
        },
      ],
    };

    render(
      <A2UIFormPanel
        form={form}
        debounceMs={30}
        onPatchDraft={onPatch}
        onFinishDraft={onFinish}
      />,
    );

    // Malicious legacy_page link is never rendered
    expect(screen.getByText(/旧版编辑页/)).toBeTruthy();
    expect(screen.queryByText(/恶意链接/)).toBeNull();

    const input = screen.getByLabelText('商品名称');
    for (let i = 1; i <= 10; i++) {
      fireEvent.change(input, { target: { value: `风衣-${i}` } });
    }

    // Immediate finish flushes pending edits before calling onFinishDraft
    fireEvent.click(screen.getByRole('button', { name: /完成填写/ }));
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onPatch).toHaveBeenCalledTimes(1);
    expect(seenRevs).toEqual([1]);
    expect(onPatch).toHaveBeenCalledWith(1, 'basic', { title: '风衣-10' });
  });
});

describe('Composite widgets (MatrixEditor, RecordList, RemoteSelect, MediaGallery)', () => {
  it('MatrixEditor respects backend _row_disabled without hardcoded expressions', () => {
    const onChange = vi.fn();
    render(
      <MatrixEditorWidget
        field={{
          name: 'prices',
          label: '等级价矩阵',
          type: 'object',
          widget: 'matrix_editor',
          required: false,
          row_key: 'id',
          row_label: 'name',
          rows: [
            { id: 'sku_1', name: '黑色 M', _row_disabled: true, _row_disabled_reason: '审批锁定中' },
            { id: 'sku_2', name: '白色 L', _row_disabled: false },
          ],
          columns: [{ value: 'vip', label: 'VIP价' }],
        }}
        value={{}}
        onChange={onChange}
      />,
    );

    const disabledInput = screen.getByLabelText('黑色 M-VIP价') as HTMLInputElement;
    const enabledInput = screen.getByLabelText('白色 L-VIP价') as HTMLInputElement;
    expect(disabledInput.disabled).toBe(true);
    expect(enabledInput.disabled).toBe(false);
    expect(screen.getByText('审批锁定中')).toBeTruthy();

    fireEvent.change(enabledInput, { target: { value: '199.00' } });
    expect(onChange).toHaveBeenCalledWith({ 'sku_2:vip': '199.00' });
  });

  it('RecordListWidget adds/edits/deletes rows with stable _row_id and supports sub_drawer nested editing', () => {
    const rowPatches: DraftRowPatch[] = [];
    const onChange = vi.fn();
    const initial = [
      { _row_id: 'r_init', sku_code: 'SKU-1', qty: 2, allocations: [] },
    ];

    const Wrapper = () => {
      const [rows, setRows] = React.useState<Record<string, unknown>[]>(initial);
      return (
        <RecordListWidget
          field={{
            name: 'line_items',
            label: '订单明细',
            type: 'array',
            widget: 'record_list',
            required: true,
            record_columns: [
              { name: 'sku_code', label: 'SKU编码', type: 'string', widget: 'text_input' },
              { name: 'qty', label: '数量', type: 'integer', widget: 'number_input' },
              {
                name: 'allocations',
                label: '分仓批次',
                nested_mode: 'sub_drawer',
                sub_columns: [{ name: 'batch', label: '批次号', type: 'string' }],
              },
            ],
          }}
          sectionAspect="items"
          value={rows}
          onChange={(next) => {
            setRows(next);
            onChange(next);
          }}
          onPatchRow={(p) => rowPatches.push(p)}
        />
      );
    };

    render(<Wrapper />);
    fireEvent.click(screen.getByRole('button', { name: '+ 添加一行' }));
    expect(rowPatches[0]?.row_op).toBe('insert');
    expect(rowPatches[0]?.row_id).toBeTruthy();

    // Open sub-drawer on first row and add a nested batch row
    fireEvent.click(screen.getAllByRole('button', { name: '编辑明细' })[0]);
    expect(screen.getByRole('dialog', { name: '编辑 分仓批次' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '+ 添加子行' }));
    fireEvent.click(screen.getByRole('button', { name: '完成返回' }));
    expect(screen.getAllByText('共 1 项').length).toBeGreaterThan(0);

    // Delete first row emits delete patch with stable _row_id
    fireEvent.click(screen.getByRole('button', { name: '删除第 1 行' }));
    expect(rowPatches.some((p) => p.row_op === 'delete' && p.row_id === 'r_init')).toBe(true);
  });

  it('RemoteSelectWidget and MediaGalleryWidget show explicit errors instead of fake fallbacks', async () => {
    render(
      <RemoteSelectWidget
        field={{ name: 'supplier', label: '供应商', type: 'string', widget: 'remote_select', required: false, value_set: 'suppliers' }}
        value=""
        onChange={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: '搜索' }));
    expect(screen.getByRole('alert').textContent).toContain('未连接实时远程数据源');

    const onUploadBase64 = vi.fn(async () => ({ url: 'data:image/png;base64,AAAA' }));
    const onMediaChange = vi.fn();
    render(
      <MediaGalleryWidget
        field={{ name: 'images', label: '主图', type: 'array', widget: 'media_gallery', required: false, upload_channel: 'product_img' }}
        value={[]}
        onChange={onMediaChange}
        onUploadMedia={onUploadBase64}
      />,
    );
    const fileInput = screen.getByLabelText('上传主图');
    const file = new File(['png'], 'a.png', { type: 'image/png' });
    fireEvent.change(fileInput, { target: { files: [file] } });
    await waitFor(() => expect(screen.getAllByRole('alert').length).toBeGreaterThan(1));
    expect(onMediaChange).not.toHaveBeenCalled();
  });
});

describe('A2UIViewRenderer read/decision blocks', () => {
  it('renders charts, kpi, choice_cards, data_table actions, and escapes markdown HTML', () => {
    const onAction = vi.fn();
    const view: A2UIView = {
      view_id: 'sales.overview',
      title: '销售总览',
      preferred_surface: 'hosted_view',
      blocks: [
        { id: 'b1', type: 'kpi_grid', title: '核心指标', items: [{ label: 'GMV', value: '¥128,400', delta: '+12%' }] },
        {
          id: 'b2',
          type: 'chart',
          title: '趋势图',
          chart_type: 'line',
          x_field: 'day',
          y_fields: [{ field: 'gmv', label: 'GMV' }],
          rows: [
            { day: '周一', gmv: 100 },
            { day: '周二', gmv: 150 },
          ],
        },
        {
          id: 'b3',
          type: 'data_table',
          title: '异常单列表',
          row_key: 'id',
          columns: [
            { field: 'id', label: '单号', sortable: true },
            { field: 'amount', label: '金额' },
          ],
          rows: [{ id: 'ORD-9', amount: '299.00' }],
          row_actions: [{ id: 'act_fix', label: '立即处理', op: 'order.fix', prefill: { order_id: 'row.id' } }],
        },
        { id: 'b4', type: 'markdown_block', content: '<script>alert(1)</script>\n- 要点一' },
      ],
    };

    const { container } = render(<A2UIViewRenderer view={view} onAction={onAction} />);
    expect(screen.getByText('¥128,400')).toBeTruthy();
    expect(container.querySelector('svg polyline')).toBeTruthy();
    expect(container.querySelector('script')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: '立即处理' }));
    expect(onAction).toHaveBeenCalledWith({
      actionId: 'act_fix',
      label: '立即处理',
      opId: 'order.fix',
      prefill: { order_id: 'ORD-9' },
      selectedRows: [{ id: 'ORD-9', amount: '299.00' }],
    });
  });
});
