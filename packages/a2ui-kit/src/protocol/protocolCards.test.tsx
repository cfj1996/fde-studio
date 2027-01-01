import React from 'react';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  A2UIFieldRenderer,
  AttachmentPrefillTrigger,
  ConfirmDiffCard,
  DataTableBlock,
  ExecutionReceiptCard,
  MobileBottomSheet,
  PrefillReviewBadge,
  RecordSubDrawer,
  buildUtf8BomCsv,
} from '../index';

afterEach(() => {
  cleanup();
});

describe('ConfirmDiffCard', () => {
  const sampleRows = [
    {
      section_aspect: 'pricing',
      field: 'price',
      label: '零售价',
      before: '100.00',
      after: '85.00',
      delta: '-15%',
      high_risk: true,
      risk_reason: '降价幅度超过 10%',
    },
    {
      section_aspect: 'basic',
      field: 'remark',
      label: '备注',
      before: '原价',
      after: '大促调价',
    },
  ];

  it('renders Before/After/Delta diff, high-risk badge, self-confirm, return-to-edit and abandon', () => {
    const onConfirm = vi.fn();
    const onReturnToEdit = vi.fn();
    const onAbandon = vi.fn();

    render(
      <ConfirmDiffCard
        title="商品调价确认"
        subtitle="草稿 d_1 · v2"
        rows={sampleRows}
        hasHighRisk
        confirmToken="tok_123"
        showReasonInput
        onConfirm={onConfirm}
        onReturnToEdit={onReturnToEdit}
        onAbandon={onAbandon}
      />,
    );

    expect(screen.getByText('商品调价确认')).toBeTruthy();
    expect(screen.getByText(/含高风险变更/)).toBeTruthy();
    expect(screen.getByText('-15%')).toBeTruthy();
    expect(screen.getByText(/降价幅度超过 10%/)).toBeTruthy();

    fireEvent.change(screen.getByLabelText('审批/变更说明'), { target: { value: '双十一调价' } });
    fireEvent.click(screen.getByRole('button', { name: /确认保存/ }));
    expect(onConfirm).toHaveBeenCalledWith('tok_123', '双十一调价');

    fireEvent.click(screen.getByRole('button', { name: '退回修改' }));
    expect(onReturnToEdit).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: '放弃' }));
    expect(onAbandon).toHaveBeenCalledTimes(1);
  });

  it('supports approval mode: approve, reject requiring reason, and controlled revise on editableFields', () => {
    const onApprove = vi.fn();
    const onReject = vi.fn();
    const onRevise = vi.fn();

    render(
      <ConfirmDiffCard
        title="跨人审批：商品调价"
        mode="approval"
        status="pending_approval"
        rows={sampleRows}
        editableFields={['price']}
        onApprove={onApprove}
        onReject={onReject}
        onRevise={onRevise}
      />,
    );

    // Reject without reason shows validation error and does not call onReject
    fireEvent.click(screen.getByRole('button', { name: '驳回' }));
    expect(onReject).not.toHaveBeenCalled();
    expect(screen.getByRole('alert').textContent).toContain('驳回理由');

    // Fill reason and reject
    fireEvent.change(screen.getByLabelText('审批/变更说明'), { target: { value: '毛利过低' } });
    fireEvent.click(screen.getByRole('button', { name: '驳回' }));
    expect(onReject).toHaveBeenCalledWith('毛利过低');

    // Approve
    fireEvent.click(screen.getByRole('button', { name: '批准执行' }));
    expect(onApprove).toHaveBeenCalledWith('毛利过低');

    // Controlled revise mode only opens input for editableFields ('price'), not 'remark'
    fireEvent.click(screen.getByRole('button', { name: '修订字段' }));
    const priceInput = screen.getByLabelText('修订 零售价') as HTMLInputElement;
    expect(priceInput.value).toBe('85.00');
    expect(screen.queryByLabelText('修订 备注')).toBeNull();

    fireEvent.change(priceInput, { target: { value: '92.00' } });
    fireEvent.click(screen.getByRole('button', { name: '提交修订' }));
    expect(onRevise).toHaveBeenCalledWith({ price: '92.00' }, '毛利过低');
  });

  it('handles initiator_pending withdraw, oauth_pending resume, and superseded/executed disabled states', () => {
    const onWithdraw = vi.fn();
    const onResumeOAuth = vi.fn();
    const { rerender } = render(
      <ConfirmDiffCard
        title="待主管审批"
        mode="initiator_pending"
        status="pending_approval"
        rows={sampleRows}
        onWithdraw={onWithdraw}
      />,
    );

    expect(screen.queryByRole('button', { name: '批准执行' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '撤回申请' }));
    expect(onWithdraw).toHaveBeenCalledTimes(1);

    rerender(
      <ConfirmDiffCard
        title="授权过期待续跑"
        mode="initiator_pending"
        status="oauth_pending"
        rows={sampleRows}
        onResumeOAuth={onResumeOAuth}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /重新授权并继续执行/ }));
    expect(onResumeOAuth).toHaveBeenCalledTimes(1);

    rerender(
      <ConfirmDiffCard
        title="已失效确认卡"
        rows={sampleRows}
        superseded
        onConfirm={vi.fn()}
      />,
    );
    const btn = screen.getByRole('button', { name: /已失效/ }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
  });
});

describe('ExecutionReceiptCard', () => {
  it('renders steps, authoritative readback table, audit_id provenance, and read-only reconcile on manual_review', () => {
    const onReconcile = vi.fn();
    render(
      <ExecutionReceiptCard
        receipt={{
          approval_id: 'ap_88',
          status: 'manual_review',
          readback_verified: false,
          audit_id: 'aud_20270101_009',
          data_source: 'ERP 商品中心',
          executed_at: '2027-01-01T10:00:00Z',
          steps: [
            { aspect: 'pricing', op_id: 'goods.price.save', title: '更新商品零售价', status: 'unknown_outcome', error: '上游超时' },
          ],
          readback_rows: [
            { field: 'price', label: '零售价', expected: '85.00', actual: '100.00', matched: false },
          ],
        }}
        onReconcile={onReconcile}
      />,
    );

    expect(screen.getByText('更新商品零售价')).toBeTruthy();
    expect(screen.getByText('aud_20270101_009')).toBeTruthy();
    expect(screen.getByText(/ERP 商品中心/)).toBeTruthy();
    expect(screen.getByText('不一致')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /只读对账/ }));
    expect(onReconcile).toHaveBeenCalledTimes(1);
  });
});

describe('DataTableBlock v2', () => {
  const tableBlock = {
    id: 'tbl_1',
    type: 'data_table' as const,
    title: '商品列表',
    columns: [
      { field: 'sku', label: '商品编码', sortable: true },
      { field: 'name', label: '商品名称', sortable: true },
      { field: 'price', label: '售价', sortable: true },
    ],
    rows: [
      { id: '1', sku: 'SKU-1', name: '有机苹果,红富士', price: 29.9 },
      { id: '2', sku: 'SKU-2', name: '高山香梨', price: 18.5 },
    ],
    truncated: true,
    total_rows: 120,
    data_source: '商城 ERP',
    fetched_at: '2027-01-01 17:30:00',
  };

  it('builds UTF-8 BOM CSV with clean Chinese headers and RFC4180 escaping', () => {
    const csv = buildUtf8BomCsv(tableBlock.columns, tableBlock.rows);
    expect(csv.startsWith('\uFEFF商品编码,商品名称,售价\r\n')).toBe(true);
    expect(csv).toContain('SKU-1,"有机苹果,红富士",29.9');
  });

  it('supports server-side onQueryChange, load-more, source footer, and CSV export trigger', () => {
    const onQueryChange = vi.fn();
    const onLoadMore = vi.fn();
    const onExport = vi.fn();

    render(
      <DataTableBlock
        block={tableBlock}
        enableColumnFilters
        page={1}
        pageSize={2}
        totalRows={120}
        onQueryChange={onQueryChange}
        onLoadMore={onLoadMore}
        onExportCsv={onExport}
      />,
    );

    expect(screen.getAllByText(/共 120 行/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/商城 ERP/)).toBeTruthy();
    expect(screen.getByText(/2027-01-01 17:30:00/)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /商品编码/ }));
    expect(onQueryChange).toHaveBeenCalledWith(
      expect.objectContaining({ page: 1, sortField: 'sku', sortOrder: 'asc' }),
    );

    fireEvent.change(screen.getByLabelText('筛选 商品名称'), { target: { value: '苹果' } });
    expect(onQueryChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ columnFilters: { name: '苹果' } }),
    );

    fireEvent.click(screen.getByRole('button', { name: '加载更多' }));
    expect(onLoadMore).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: '导出 CSV' }));
    expect(onExport).toHaveBeenCalledTimes(1);
    expect((onExport.mock.calls[0] as [string])[0].startsWith('\uFEFF')).toBe(true);
  });
});

describe('MobileBottomSheet & RecordSubDrawer mobile ergonomics', () => {
  it('renders MobileBottomSheet with drag handle, safe-area footer, and Esc/backdrop close', () => {
    const onClose = vi.fn();
    render(
      <MobileBottomSheet
        open
        title="移动填单"
        onClose={onClose}
        footer={<button type="button">保存提交</button>}
      >
        <div>表单内容</div>
      </MobileBottomSheet>,
    );

    expect(screen.getByRole('dialog', { name: '移动填单' })).toBeTruthy();
    expect(screen.getByText('保存提交')).toBeTruthy();

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('supports mobileBottomSheet prop on RecordSubDrawer', () => {
    render(
      <RecordSubDrawer
        open
        mobileBottomSheet
        title="阶梯价明细"
        columns={[{ name: 'qty', label: '起订量', type: 'number' }]}
        rows={[{ _row_id: 'r1', qty: 10 }]}
        onChange={vi.fn()}
        onClose={vi.fn()}
      />,
    );
    const dialog = screen.getByRole('dialog', { name: '阶梯价明细' });
    expect(dialog.className).toContain('is-mobile-sheet');
  });
});

describe('AttachmentPrefillTrigger & PrefillReviewBadge', () => {
  it('uploads via asset_id only, blocks base64 responses, and triggers AI prefill extraction', async () => {
    const onUpload = vi.fn().mockResolvedValue({
      asset_id: 'ast_excel_1',
      filename: '报价单.xlsx',
      mime: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
      size: 2048,
    });
    const onExtractPrefill = vi.fn().mockResolvedValue({ fields: { price: 88 }, low_confidence_fields: ['price'] });

    render(
      <AttachmentPrefillTrigger
        onUpload={onUpload}
        onExtractPrefill={onExtractPrefill}
      />,
    );

    const fileInput = screen.getByLabelText('上传附件') as HTMLInputElement;
    const file = new File(['dummy'], '报价单.xlsx', {
      type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    });
    fireEvent.change(fileInput, { target: { files: [file] } });

    await waitFor(() => {
      expect(screen.getByText('报价单.xlsx')).toBeTruthy();
    });

    fireEvent.click(screen.getByRole('button', { name: 'AI 识别预填' }));
    await waitFor(() => {
      expect(onExtractPrefill).toHaveBeenCalledWith([
        expect.objectContaining({ asset_id: 'ast_excel_1', filename: '报价单.xlsx' }),
      ]);
    });
  });

  it('rejects upload results containing raw base64 data URI', async () => {
    const badUpload = vi.fn().mockResolvedValue({
      asset_id: 'ast_bad',
      filename: 'pic.png',
      mime: 'image/png',
      url: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==',
    });

    render(<AttachmentPrefillTrigger onUpload={badUpload} />);
    const fileInput = screen.getByLabelText('上传附件') as HTMLInputElement;
    fireEvent.change(fileInput, {
      target: { files: [new File(['img'], 'pic.png', { type: 'image/png' })] },
    });

    await waitFor(() => {
      expect(screen.getByRole('alert').textContent).toContain('base64');
    });
  });

  it('renders PrefillReviewBadge standalone and on low-confidence A2UIField', () => {
    const onConfirm = vi.fn();
    render(
      <>
        <PrefillReviewBadge confidence={0.62} onConfirmReviewed={onConfirm} />
        <A2UIFieldRenderer
          field={{
            name: 'cost',
            label: '成本价',
            type: 'number',
            widget: 'number_input',
            required: false,
            prefill_low_confidence: true,
          }}
          value={50}
          onChange={vi.fn()}
        />
      </>,
    );

    expect(screen.getAllByText(/AI 预填待核对/).length).toBeGreaterThanOrEqual(2);
    fireEvent.click(screen.getByRole('button', { name: '已核对' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});
