import { useCallback, useEffect, useState } from 'react';
import {
  Alert, Button, Card, Descriptions, Drawer, Empty, Popconfirm, Select, Space, Table, Tag, Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { BizPackSlotItem, PackDiffResponse } from '../../api/bizRuntimeTypes';
import { CandidateModal } from './CandidateModal';
import { PackDetailDrawer } from './PackDetailDrawer';
import { ReleaseDiffTable } from './ReleaseDiffTable';
import { UploadPackModal } from './UploadPackModal';
import { formatReleaseGovernanceError } from './releaseGovernanceUtils';

export interface BizPacksPageProps {
  client: BizRuntimeClient;
  onReleasesChanged?: () => void;
}

function PackDiffDrawer({
  open,
  pack,
  client,
  onClose,
}: {
  open: boolean;
  pack: BizPackSlotItem | null;
  client: BizRuntimeClient;
  onClose: () => void;
}) {
  const [fromVer, setFromVer] = useState('');
  const [toVer, setToVer] = useState('');
  const [diff, setDiff] = useState<PackDiffResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const loadDiff = useCallback(
    async (packId: string, from: string, to: string) => {
      if (!from || !to) return;
      setLoading(true);
      setErrorMsg(null);
      try {
        setDiff(await client.diffVersions(packId, from, to));
      } catch (err) {
        setErrorMsg(formatReleaseGovernanceError(err, '拉取版本 Diff 失败'));
      } finally {
        setLoading(false);
      }
    },
    [client],
  );

  useEffect(() => {
    if (!open || !pack) return;
    const vers = pack.versions.map((v) => v.version);
    const from = pack.prod_version || vers[1] || vers[0] || '';
    const to = pack.candidate_version || vers[0] || '';
    setFromVer(from);
    setToVer(to);
    setDiff(null);
    if (from && to) void loadDiff(pack.pack_id, from, to);
  }, [open, pack, loadDiff]);

  const versionOpts = (pack?.versions ?? []).map((v) => ({ label: v.version, value: v.version }));

  return (
    <Drawer open={open} title={`版本变更对比（Diff）${pack ? `：${pack.pack_id}` : ''}`} size="large" onClose={onClose}>
      <Space orientation="vertical" size={14} style={{ width: '100%' }}>
        <Space wrap>
          <Typography.Text>基线版本：</Typography.Text>
          <Select style={{ width: 140 }} value={fromVer} options={versionOpts} onChange={setFromVer} />
          <Typography.Text>目标版本：</Typography.Text>
          <Select style={{ width: 140 }} value={toVer} options={versionOpts} onChange={setToVer} />
          <Button type="primary" loading={loading} disabled={!pack || !fromVer || !toVer} onClick={() => pack && void loadDiff(pack.pack_id, fromVer, toVer)}>
            对比变更
          </Button>
        </Space>
        {errorMsg && <Alert type="error" showIcon title={errorMsg} />}
        {diff && (
          <Descriptions size="small" bordered column={3}>
            <Descriptions.Item label="业务包">{diff.pack_id}</Descriptions.Item>
            <Descriptions.Item label="版本区间">{diff.from_version} → {diff.to_version}</Descriptions.Item>
            <Descriptions.Item label="变更总数">{diff.changes.length}</Descriptions.Item>
          </Descriptions>
        )}
        <ReleaseDiffTable
          changes={diff?.changes ?? []}
          highestRisk={diff?.highest_risk}
          highRiskCount={diff?.high_risk_count}
          breakingCount={diff?.breaking_count}
          fromVersion={diff?.from_version}
          toVersion={diff?.to_version}
          loading={loading}
        />
      </Space>
    </Drawer>
  );
}

interface PackColumnHandlers {
  onOpenDetail: (row: BizPackSlotItem) => void;
  onAssignCandidate: (row: BizPackSlotItem) => void;
  onOpenDiff: (row: BizPackSlotItem) => void;
  onSubmitProdReview: (row: BizPackSlotItem) => void;
  onRollback: (packId: string) => void;
}

function buildPackColumns(h: PackColumnHandlers): ColumnsType<BizPackSlotItem> {
  return [
    {
      title: '业务包 ID',
      dataIndex: 'pack_id',
      key: 'pack_id',
      render: (id: string, row) => (
        <Space orientation="vertical" size={2}>
          <Typography.Text strong>{id}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            已入库 {row.versions.length} 个不可变版本
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: '正式槽位（prod）',
      dataIndex: 'prod_version',
      key: 'prod_version',
      render: (ver: string, row) => (
        <Space orientation="vertical" size={2}>
          {ver ? <Tag color="green">{ver}</Tag> : <Tag>未发布</Tag>}
          {row.prev_prod_version && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              上一版：{row.prev_prod_version}
            </Typography.Text>
          )}
        </Space>
      ),
    },
    {
      title: '候选灰度槽位（candidate）',
      dataIndex: 'candidate_version',
      key: 'candidate_version',
      render: (ver: string, row) =>
        ver ? (
          <Space orientation="vertical" size={4}>
            <Tag color="blue">{ver}</Tag>
            <Space size={[4, 4]} wrap>
              {row.candidate_testers.map((tester) => (
                <Tag key={tester} color="cyan">{tester}</Tag>
              ))}
            </Space>
          </Space>
        ) : (
          <Typography.Text type="secondary">未指定候选版</Typography.Text>
        ),
    },
    {
      title: '操作',
      key: 'actions',
      render: (_, row) => (
        <Space wrap size={6}>
          <Button size="small" type="primary" ghost data-testid={`pack-detail-${row.pack_id}`} onClick={() => h.onOpenDetail(row)}>
            环境与发布
          </Button>
          <Button size="small" onClick={() => h.onAssignCandidate(row)}>指定灰度</Button>
          <Button size="small" onClick={() => h.onOpenDiff(row)}>查看 Diff</Button>
          <Popconfirm
            title={`确认将候选版 ${row.candidate_version} 提交生产发布审核？`}
            description="提交后将进入「发布审核」队列，由其他管理员复核高危 Diff 后生效（SoD）。"
            okText="确认提审"
            cancelText="取消"
            disabled={!row.candidate_version}
            onConfirm={() => h.onSubmitProdReview(row)}
          >
            <Button size="small" type="primary" disabled={!row.candidate_version} data-testid={`submit-candidate-review-${row.pack_id}`}>
              提交生产审核
            </Button>
          </Popconfirm>
          <Popconfirm
            title={`确认将 ${row.pack_id} 回滚至上一正式版 ${row.prev_prod_version}？`}
            okText="确认回滚"
            cancelText="取消"
            disabled={!row.prev_prod_version}
            onConfirm={() => h.onRollback(row.pack_id)}
          >
            <Button size="small" danger disabled={!row.prev_prod_version}>版本回滚</Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];
}

export function BizPacksPage({ client, onReleasesChanged }: BizPacksPageProps) {
  const [packs, setPacks] = useState<BizPackSlotItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [banner, setBanner] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [candidatePack, setCandidatePack] = useState<BizPackSlotItem | null>(null);
  const [candidateSaving, setCandidateSaving] = useState(false);
  const [diffPack, setDiffPack] = useState<BizPackSlotItem | null>(null);
  const [detailPackId, setDetailPackId] = useState<string | null>(null);

  const loadPacks = useCallback(async () => {
    setLoading(true);
    try {
      setPacks(await client.listPacks());
    } catch (err) {
      setBanner({ type: 'error', text: formatReleaseGovernanceError(err, '加载业务包列表失败') });
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => { void loadPacks(); }, [loadPacks]);

  const runAction = async (fn: () => Promise<string>) => {
    try {
      setBanner({ type: 'success', text: await fn() });
      await loadPacks();
      onReleasesChanged?.();
    } catch (err) {
      setBanner({ type: 'error', text: formatReleaseGovernanceError(err, '操作失败') });
    }
  };

  const detailPack = detailPackId ? packs.find((p) => p.pack_id === detailPackId) ?? null : null;

  const columns = buildPackColumns({
    onOpenDetail: (row) => setDetailPackId(row.pack_id),
    onAssignCandidate: setCandidatePack,
    onOpenDiff: setDiffPack,
    onSubmitProdReview: (row) =>
      void runAction(async () => {
        const meta = row.versions.find((v) => v.version === row.candidate_version);
        const req = await client.createReleaseRequest({
          pack_id: row.pack_id,
          version: row.candidate_version,
          env_id: 'prod',
          release_notes: meta?.release_notes || `灰度候选版 ${row.candidate_version} 申请转正发布`,
        });
        return `已为 ${row.pack_id}@${row.candidate_version} 创建生产发布审核单（${req.id}），请前往「发布审核」页审批`;
      }),
    onRollback: (id) =>
      void runAction(async () => `${id} 已回滚至正式版本 ${(await client.rollbackProd(id)).prod_version}`),
  });

  return (
    <Card
      title="业务包与灰度发布"
      extra={
        <Space>
          <Button onClick={() => void loadPacks()}>刷新</Button>
          <Button type="primary" onClick={() => setUploadOpen(true)}>上传 .fdepack 包</Button>
        </Space>
      }
    >
      <Space orientation="vertical" size={14} style={{ width: '100%' }}>
        {banner && (
          <Alert type={banner.type} showIcon closable title={banner.text} onClose={() => setBanner(null)} />
        )}
        <Table<BizPackSlotItem>
          rowKey="pack_id"
          loading={loading}
          columns={columns}
          dataSource={packs}
          pagination={false}
          locale={{ emptyText: <Empty description="暂无已入库业务包" /> }}
        />
      </Space>
      <UploadPackModal
        open={uploadOpen}
        client={client}
        onCancel={() => setUploadOpen(false)}
        onUploaded={(s) => {
          setUploadOpen(false);
          setBanner({ type: 'success', text: `业务包 ${s.pack_id}@${s.version} 验签入库成功` });
          void loadPacks();
          onReleasesChanged?.();
        }}
      />
      <CandidateModal
        open={Boolean(candidatePack)}
        pack={candidatePack}
        submitting={candidateSaving}
        onCancel={() => setCandidatePack(null)}
        onSubmit={async (packId, version, testers) => {
          setCandidateSaving(true);
          try {
            await client.assignCandidate(packId, { version, testers });
            setCandidatePack(null);
            setBanner({ type: 'success', text: `已为 ${packId} 配置候选版本 ${version}` });
            await loadPacks();
          } finally {
            setCandidateSaving(false);
          }
        }}
      />
      <PackDiffDrawer open={Boolean(diffPack)} pack={diffPack} client={client} onClose={() => setDiffPack(null)} />
      <PackDetailDrawer
        open={Boolean(detailPack)}
        pack={detailPack}
        client={client}
        onClose={() => setDetailPackId(null)}
        onMutated={loadPacks}
        onReleasesChanged={onReleasesChanged}
      />
    </Card>
  );
}
