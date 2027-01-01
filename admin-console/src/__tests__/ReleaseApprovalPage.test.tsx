import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { describe, expect, it, vi } from 'vitest';
import { BizRuntimeApiError, createBizRuntimeClient } from '../api/bizRuntimeClient';
import { buildDemoDiffReport } from '../api/bizRuntimeDemoFixtures';
import type { ReleaseRequestItem } from '../api/bizRuntimeTypes';
import { BizPacksPage } from '../pages/biz/BizPacksPage';
import { PackReleaseModal } from '../pages/biz/PackReleaseModal';
import { ReleaseApprovalPage } from '../pages/biz/ReleaseApprovalPage';

function renderWithAntd(ui: React.ReactElement) {
  return render(
    <ConfigProvider locale={zhCN} button={{ autoInsertSpace: false }}>
      {ui}
    </ConfigProvider>,
  );
}

describe('ReleaseApprovalPage — Queue, Pre-Flight High-Risk Diff, SoD, Approve & Reject', () => {
  it('displays default-visible Pre-Flight High-Risk Diff, enforces high-risk confirm, and approves release + audit trail', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const approveSpy = vi.spyOn(client, 'approveReleaseRequest');
    const onChanged = vi.fn();

    renderWithAntd(<ReleaseApprovalPage client={client} onReleasesChanged={onChanged} />);

    expect(await screen.findByText('发布审核与治理')).toBeInTheDocument();
    expect(await screen.findByText('rel_demo_001')).toBeInTheDocument();

    // Open Review Drawer
    fireEvent.click(screen.getByTestId('review-detail-rel_demo_001'));

    // Pre-Flight High-Risk Diff is visible by default without waiting for a 409
    expect(await screen.findByTestId('release-diff-table')).toBeInTheDocument();
    expect(screen.getByText(/Pre-Flight 高危变更预警/)).toBeInTheDocument();
    expect(screen.getByText('set_member_tier_prices')).toBeInTheDocument();
    expect(screen.getByText('create_product')).toBeInTheDocument();
    expect(screen.getByText('破坏性变更')).toBeInTheDocument();
    expect(screen.getByText('已通过 staging 同指纹验证')).toBeInTheDocument();

    // Clicking approve without checking confirm-high-risk blocks locally
    fireEvent.click(screen.getByTestId('approve-release-btn'));
    expect(await screen.findByTestId('review-error-alert')).toHaveTextContent('高危变更需二次确认');
    expect(approveSpy).not.toHaveBeenCalled();

    // Check high-risk acknowledgement, enter decision note, and approve
    fireEvent.click(screen.getByTestId('confirm-high-risk-checkbox'));
    fireEvent.change(screen.getByTestId('decision-note-input'), {
      target: { value: '高危写操作已逐项核对通过' },
    });
    fireEvent.click(screen.getByTestId('approve-release-btn'));

    await waitFor(() =>
      expect(approveSpy).toHaveBeenCalledWith(
        'rel_demo_001',
        expect.objectContaining({
          confirm_high_risk: true,
          confirm_breaking: true,
          decision_note: '高危写操作已逐项核对通过',
        }),
      ),
    );
    expect(await screen.findByText(/已批准发布单 rel_demo_001/)).toBeInTheDocument();
    expect(onChanged).toHaveBeenCalled();

    // Switch to 发布审计流水 tab and verify audit trail
    fireEvent.click(screen.getByText('发布审计流水'));
    expect(await screen.findAllByText('批准发布')).not.toHaveLength(0);
  }, 15000);

  it('surfaces sod_violation (403) clearly as 职责分离拦截：不能审批自己提交的发布单', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    vi.spyOn(client, 'approveReleaseRequest').mockRejectedValueOnce(
      new BizRuntimeApiError(
        'sod_violation',
        'separation of duties violation: reviewer cannot approve own release request',
        403,
      ),
    );

    renderWithAntd(<ReleaseApprovalPage client={client} />);
    fireEvent.click(await screen.findByTestId('review-detail-rel_demo_001'));
    fireEvent.click(await screen.findByTestId('confirm-high-risk-checkbox'));
    fireEvent.click(screen.getByTestId('approve-release-btn'));

    expect(await screen.findByTestId('review-error-alert')).toHaveTextContent(
      '职责分离拦截：不能审批自己提交的发布单',
    );
  }, 15000);

  it('enforces mandatory rejection reason and transitions rejected request to 已驳回 tab', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const rejectSpy = vi.spyOn(client, 'rejectReleaseRequest');

    renderWithAntd(<ReleaseApprovalPage client={client} />);
    fireEvent.click(await screen.findByTestId('review-detail-rel_demo_001'));

    // Reject without reason -> validation error
    fireEvent.click(await screen.findByTestId('reject-release-btn'));
    expect(await screen.findByTestId('review-error-alert')).toHaveTextContent('驳回发布单必须填写驳回原因');
    expect(rejectSpy).not.toHaveBeenCalled();

    // Fill reason and reject
    fireEvent.change(screen.getByTestId('decision-note-input'), {
      target: { value: '请补充新写操作的回归用例' },
    });
    fireEvent.click(screen.getByTestId('reject-release-btn'));

    await waitFor(() =>
      expect(rejectSpy).toHaveBeenCalledWith('rel_demo_001', { decision_note: '请补充新写操作的回归用例' }),
    );
    expect(await screen.findByText(/已驳回发布单 rel_demo_001/)).toBeInTheDocument();

    fireEvent.click(screen.getByText('已驳回'));
    expect(await screen.findByText('rel_demo_001')).toBeInTheDocument();
  }, 15000);

  it('enforces staging verification gate and supports emergency_override with mandatory reason', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const unverifiedReq: ReleaseRequestItem = {
      id: 'rel_unverified_01',
      tenant_id: 'tenant-demo',
      pack_id: 'kp-mall',
      version: '0.2.0',
      env_id: 'prod',
      bundle_sha256: 'abc123',
      status: 'pending_review',
      candidate_only: false,
      candidate_testers: [],
      release_notes: '紧急热修复补丁',
      risk_level: 'low',
      diff_summary: buildDemoDiffReport([]),
      staging_verified: false,
      emergency_override: false,
      requested_by: 'studio-dev@acme.com',
      requested_at: '2026-12-30T11:00:00Z',
    };
    vi.spyOn(client, 'listReleaseRequests').mockResolvedValue([unverifiedReq]);
    const approveSpy = vi.spyOn(client, 'approveReleaseRequest').mockResolvedValue({
      release_request: { ...unverifiedReq, status: 'active', emergency_override: true },
      release: {
        pack_id: 'kp-mall', env_id: 'prod', env_class: 'prod', active_version: '0.2.0',
        prev_version: '0.1.0', candidate_version: '', candidate_testers: [],
        release_notes: '紧急热修复补丁', breaking_acknowledged: false,
        updated_by: 'admin@acme.com', updated_at: '2026-12-30T11:05:00Z',
      },
    });

    renderWithAntd(<ReleaseApprovalPage client={client} />);
    fireEvent.click(await screen.findByTestId('review-detail-rel_unverified_01'));
    expect(await screen.findByText('该版本尚未在 staging 环境完成同指纹验证')).toBeInTheDocument();

    // Approve without override blocked
    fireEvent.click(screen.getByTestId('approve-release-btn'));
    expect(await screen.findByTestId('review-error-alert')).toHaveTextContent('未通过预发验证');

    // Enable emergency override + reason
    fireEvent.click(screen.getByTestId('emergency-override-switch'));
    fireEvent.change(await screen.findByTestId('override-reason-input'), {
      target: { value: 'P0 线上故障紧急止血' },
    });
    fireEvent.click(screen.getByTestId('approve-release-btn'));

    await waitFor(() =>
      expect(approveSpy).toHaveBeenCalledWith(
        'rel_unverified_01',
        expect.objectContaining({
          emergency_override: true,
          override_reason: 'P0 线上故障紧急止血',
        }),
      ),
    );
  }, 15000);
});

describe('PackDetailDrawer & PackReleaseModal — Revoke, Historical Rollback & Pre-Flight Diff', () => {
  it('revokes a pack version with mandatory reason and rolls back to a non-revoked historical version', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const revokeSpy = vi.spyOn(client, 'revokePackVersion');
    const rollbackSpy = vi.spyOn(client, 'rollbackPackEnv');

    renderWithAntd(<BizPacksPage client={client} />);
    fireEvent.click(await screen.findByTestId('pack-detail-kp-mall'));

    // Switch to 不可变版本池 tab and revoke 0.2.0
    fireEvent.click(await screen.findByText(/不可变版本池/));
    expect(await screen.findByTestId('version-status-0.2.0')).toHaveTextContent('已入库');
    fireEvent.click(screen.getByTestId('revoke-version-0.2.0'));

    const revokeModal = (await screen.findByText(/吊销不可变版本 · kp-mall@0\.2\.0/)).closest('.ant-modal') as HTMLElement;
    fireEvent.click(within(revokeModal).getByText('确认吊销'));
    expect(await within(revokeModal).findByText('吊销版本必须填写吊销原因')).toBeInTheDocument();

    fireEvent.change(within(revokeModal).getByTestId('revoke-reason-input'), {
      target: { value: '发现权限范围过宽缺陷' },
    });
    fireEvent.click(within(revokeModal).getByText('确认吊销'));

    await waitFor(() =>
      expect(revokeSpy).toHaveBeenCalledWith('kp-mall', '0.2.0', '发现权限范围过宽缺陷'),
    );
    expect(await screen.findByTestId('version-status-0.2.0')).toHaveTextContent('已吊销');

    // Switch back to 环境与认证配置 and roll back test env to non-revoked historical version
    fireEvent.click(screen.getByText('环境与认证配置'));
    const rollbackBtn = await screen.findByTestId('rollback-version-btn');
    fireEvent.click(rollbackBtn);
    const confirmRollback = await screen.findByText('确认回滚');
    fireEvent.click(confirmRollback.closest('button') ?? confirmRollback);

    await waitFor(() =>
      expect(rollbackSpy).toHaveBeenCalledWith('kp-mall', 'test', '0.1.0'),
    );
  }, 15000);

  it('auto-loads Pre-Flight High-Risk Diff and displays visible release_notes in PackReleaseModal for prod', async () => {
    const client = createBizRuntimeClient({ mode: 'demo' });
    const diffSpy = vi.spyOn(client, 'diffVersions');
    const submitSpy = vi.spyOn(client, 'createReleaseRequest');
    const packs = await client.listPacks();
    const envs = await client.listPackEnvs('kp-mall');

    renderWithAntd(
      <PackReleaseModal
        open
        packId="kp-mall"
        versions={packs[0].versions}
        envs={envs}
        initialEnvId="prod"
        initialVersion="0.2.0"
        client={client}
        onClose={vi.fn()}
        onDeployed={vi.fn(async () => {})}
      />,
    );

    // Automatically loads Pre-Flight Diff comparing prod active (0.1.0) -> target (0.2.0)
    await waitFor(() => expect(diffSpy).toHaveBeenCalledWith('kp-mall', '0.1.0', '0.2.0'));
    expect(await screen.findByTestId('release-diff-table')).toBeInTheDocument();
    expect(screen.getByText(/Pre-Flight 高危变更预警（0\.1\.0 → 0\.2\.0）/)).toBeInTheDocument();

    // release_notes is directly visible (not buried in Collapse) for prod
    const notesInput = screen.getByTestId('prod-release-notes-input');
    expect(notesInput).toBeInTheDocument();
    expect(notesInput.closest('.ant-collapse')).toBeNull();
    fireEvent.change(notesInput, { target: { value: '生产发布说明：已完成预发全量回归' } });

    fireEvent.click(screen.getByText('提交生产审核'));
    await waitFor(() =>
      expect(submitSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          pack_id: 'kp-mall',
          version: '0.2.0',
          env_id: 'prod',
          release_notes: '生产发布说明：已完成预发全量回归',
        }),
      ),
    );
  }, 15000);
});
