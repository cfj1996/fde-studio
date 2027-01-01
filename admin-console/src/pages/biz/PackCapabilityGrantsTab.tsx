import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert, Button, Card, Form, Input, Popconfirm, Select, Space, Table, Tag, Tooltip, Typography,
} from 'antd';
import { hasWildcardExport } from '../../api/bizRuntimeCapabilityDemo';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type {
  BizPackSlotItem,
  CapabilityGrantItem,
  PackContractStub,
} from '../../api/bizRuntimeTypes';
import { ContractStubSection } from './ContractStubSection';
import { formatReleaseGovernanceError, formatShortTime } from './releaseGovernanceUtils';

export interface PackCapabilityGrantsTabProps {
  pack: BizPackSlotItem;
  client: BizRuntimeClient;
}

export function PackCapabilityGrantsTab({ pack, client }: PackCapabilityGrantsTabProps) {
  const [loadedStub, setLoadedStub] = useState<PackContractStub | null>(null);
  const [grants, setGrants] = useState<CapabilityGrantItem[]>([]);
  const [loadingGrants, setLoadingGrants] = useState(false);
  const [creating, setCreating] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [revokeReasons, setRevokeReasons] = useState<Record<string, string>>({});
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  const [consumerPackId, setConsumerPackId] = useState('');
  const [providerVersion, setProviderVersion] = useState<string | undefined>(undefined);
  const [allowedExports, setAllowedExports] = useState<string[]>([]);

  const loadGrants = useCallback(async () => {
    setLoadingGrants(true);
    try {
      const list = await client.listCapabilityGrants({
        provider_pack_id: pack.pack_id,
        include_revoked: true,
      });
      setGrants(list);
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '加载跨包能力授权失败') });
    } finally {
      setLoadingGrants(false);
    }
  }, [client, pack.pack_id]);

  useEffect(() => {
    setNotice(null);
    setConsumerPackId('');
    setProviderVersion(undefined);
    setAllowedExports([]);
    void loadGrants();
  }, [loadGrants]);

  const activeVersions = useMemo(
    () => pack.versions.filter((v) => v.status !== 'revoked'),
    [pack.versions],
  );

  const exportSuggestions = useMemo(() => {
    const keys = new Set<string>(Object.keys(loadedStub?.exports ?? {}));
    grants.forEach((g) => g.allowed_exports.forEach((exp) => keys.add(exp)));
    return Array.from(keys).map((k) => ({ value: k, label: k }));
  }, [loadedStub, grants]);

  async function handleCreateGrant() {
    const consumer = consumerPackId.trim();
    const cleaned = Array.from(new Set(allowedExports.map((e) => e.trim()).filter(Boolean)));
    if (!consumer) return setNotice({ type: 'error', text: '请填写消费方业务包 ID（consumer_pack_id）' });
    if (consumer === pack.pack_id) return setNotice({ type: 'error', text: '消费方业务包不能与当前提供方业务包相同' });
    if (cleaned.length === 0) return setNotice({ type: 'error', text: '请至少指定一项允许调用的导出能力（allowed_exports）' });
    if (hasWildcardExport(cleaned)) {
      return setNotice({ type: 'error', text: '禁止使用通配符 "*" 授权，必须逐项指定具体导出能力键名' });
    }
    setCreating(true);
    setNotice(null);
    try {
      const created = await client.createCapabilityGrant({
        consumer_pack_id: consumer,
        provider_pack_id: pack.pack_id,
        provider_version: providerVersion || undefined,
        allowed_exports: cleaned,
      });
      setConsumerPackId('');
      setProviderVersion(undefined);
      setAllowedExports([]);
      setNotice({
        type: 'success',
        text: `已授予 ${created.consumer_pack_id} 调用 ${created.allowed_exports.join(', ')} 的跨包只读权限`,
      });
      await loadGrants();
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '创建跨包能力授权失败') });
    } finally {
      setCreating(false);
    }
  }

  async function handleRevokeGrant(id: string) {
    setRevokingId(id);
    setNotice(null);
    try {
      await client.revokeCapabilityGrant(id, revokeReasons[id]?.trim() || undefined);
      setRevokeReasons((prev) => {
        const next = { ...prev };
        delete next[id];
        return next;
      });
      setNotice({ type: 'success', text: `已吊销跨包授权记录 ${id}` });
      await loadGrants();
    } catch (err) {
      setNotice({ type: 'error', text: formatReleaseGovernanceError(err, '吊销跨包能力授权失败') });
    } finally {
      setRevokingId(null);
    }
  }

  return (
    <Space orientation="vertical" size={14} style={{ width: '100%' }}>
      <ContractStubSection pack={pack} client={client} onStubLoaded={setLoadedStub} />

      <Card
        size="small"
        title="跨包逐项授权管理"
        extra={<Button size="small" onClick={() => void loadGrants()} loading={loadingGrants}>刷新列表</Button>}
      >
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          {notice && (
            <Alert
              type={notice.type}
              showIcon
              closable
              title={notice.text}
              onClose={() => setNotice(null)}
              data-testid={notice.type === 'error' ? 'grant-error-alert' : 'grant-success-alert'}
            />
          )}

          <Form layout="vertical" onFinish={() => void handleCreateGrant()}>
            <Space wrap size={10} align="start" style={{ width: '100%' }}>
              <Form.Item label="消费方业务包 (consumer_pack_id)" style={{ marginBottom: 8, minWidth: 185 }}>
                <Input
                  placeholder="如 kp-crm"
                  value={consumerPackId}
                  onChange={(e) => setConsumerPackId(e.target.value)}
                  data-testid="grant-consumer-pack-input"
                />
              </Form.Item>
              <Form.Item label="锁定版本（可选）" style={{ marginBottom: 8, minWidth: 125 }}>
                <Select
                  allowClear
                  placeholder="不限版本"
                  value={providerVersion}
                  onChange={setProviderVersion}
                  data-testid="grant-provider-version-select"
                  options={activeVersions.map((v) => ({ value: v.version, label: `v${v.version}` }))}
                />
              </Form.Item>
              <Form.Item label="允许调用的导出能力（逐项指定，禁止 *）" style={{ marginBottom: 8, minWidth: 250, flex: 1 }}>
                <Select
                  mode="tags"
                  allowClear
                  tokenSeparators={[',']}
                  value={allowedExports}
                  onChange={setAllowedExports}
                  placeholder="选择或回车输入导出能力键名"
                  options={exportSuggestions}
                  data-testid="grant-exports-select"
                />
              </Form.Item>
              <Form.Item label=" " style={{ marginBottom: 8 }}>
                <Button type="primary" htmlType="submit" loading={creating} data-testid="create-grant-btn">
                  新增跨包授权
                </Button>
              </Form.Item>
            </Space>
          </Form>

          <Table<CapabilityGrantItem>
            rowKey="id"
            size="small"
            loading={loadingGrants}
            pagination={false}
            data-testid="capability-grants-table"
            dataSource={grants}
            columns={[
              {
                title: '消费方业务包',
                dataIndex: 'consumer_pack_id',
                render: (cid: string, r) => (
                  <Space wrap size={4}>
                    <Typography.Text strong>{cid}</Typography.Text>
                    {r.provider_version && <Tag>v{r.provider_version}</Tag>}
                  </Space>
                ),
              },
              {
                title: '允许导出能力',
                dataIndex: 'allowed_exports',
                render: (list: string[]) => (
                  <Space wrap size={4}>
                    {(list ?? []).map((exp) => <Tag key={exp} color="blue">{exp}</Tag>)}
                  </Space>
                ),
              },
              {
                title: '状态',
                width: 105,
                render: (_, r) => r.revoked_at ? (
                  <Tooltip title={r.revoked_reason ? `吊销原因：${r.revoked_reason}` : '已吊销'}>
                    <Tag color="red" data-testid={`grant-status-${r.id}`}>已吊销</Tag>
                  </Tooltip>
                ) : (
                  <Tag color="green" data-testid={`grant-status-${r.id}`}>生效中</Tag>
                ),
              },
              {
                title: '授权人 / 时间',
                width: 165,
                render: (_, r) => (
                  <Space orientation="vertical" size={0}>
                    <Typography.Text style={{ fontSize: 12 }}>{r.granted_by}</Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>{formatShortTime(r.granted_at)}</Typography.Text>
                  </Space>
                ),
              },
              {
                title: '操作',
                width: 96,
                render: (_, r) => r.revoked_at ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>{r.revoked_reason || '已吊销'}</Typography.Text>
                ) : (
                  <Popconfirm
                    title={`确认吊销 ${r.consumer_pack_id} 的跨包授权？`}
                    description={
                      <Input
                        size="small"
                        placeholder="填写吊销原因（可选）"
                        value={revokeReasons[r.id] ?? ''}
                        onChange={(e) => setRevokeReasons((prev) => ({ ...prev, [r.id]: e.target.value }))}
                        data-testid={`revoke-grant-reason-${r.id}`}
                      />
                    }
                    okText="确认吊销"
                    cancelText="取消"
                    okButtonProps={{ danger: true, loading: revokingId === r.id }}
                    onConfirm={() => void handleRevokeGrant(r.id)}
                  >
                    <Button size="small" danger type="link" data-testid={`revoke-grant-btn-${r.id}`}>吊销授权</Button>
                  </Popconfirm>
                ),
              },
            ]}
          />
        </Space>
      </Card>
    </Space>
  );
}
