import { useEffect, useMemo, useState } from 'react';
import { Alert, Button, Card, Descriptions, Empty, Select, Space, Table, Tag, Typography } from 'antd';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type {
  BizPackSlotItem,
  CapabilityExportStub,
  CapabilityStubFieldSpec,
  PackContractStub,
} from '../../api/bizRuntimeTypes';
import { formatReleaseGovernanceError } from './releaseGovernanceUtils';

export interface ContractStubSectionProps {
  pack: BizPackSlotItem;
  client: BizRuntimeClient;
  onStubLoaded?: (stub: PackContractStub | null) => void;
}

interface FlatFieldRow {
  path: string;
  type: string;
  required?: boolean;
  sensitivity?: string;
}

interface ExportRow {
  key: string;
  stub: CapabilityExportStub;
}

const SENSITIVITY_META: Record<string, { color: string; label: string }> = {
  pii: { color: 'volcano', label: '@pii' },
  confidential: { color: 'red', label: '@confidential' },
  opaque: { color: 'purple', label: '@opaque' },
};

function formatFieldType(spec: CapabilityStubFieldSpec): string {
  if (spec.type === 'array' && spec.elem) {
    return `${formatFieldType(spec.elem)}[]`;
  }
  return spec.type || 'any';
}

function flattenFields(
  fields: Record<string, CapabilityStubFieldSpec> | undefined,
  prefix = '',
): FlatFieldRow[] {
  if (!fields) return [];
  const rows: FlatFieldRow[] = [];
  for (const [name, spec] of Object.entries(fields)) {
    const path = prefix ? `${prefix}.${name}` : name;
    rows.push({
      path,
      type: formatFieldType(spec),
      required: spec.required,
      sensitivity: spec.sensitivity,
    });
    if (spec.fields) {
      rows.push(...flattenFields(spec.fields, path));
    }
    if (spec.elem?.fields) {
      rows.push(...flattenFields(spec.elem.fields, `${path}[]`));
    }
  }
  return rows;
}

function renderFieldList(
  fields: Record<string, CapabilityStubFieldSpec> | undefined,
  fallbackType?: string,
) {
  const flat = flattenFields(fields);
  if (flat.length === 0) {
    return <Typography.Text type="secondary">{fallbackType || '—'}</Typography.Text>;
  }
  return (
    <Space orientation="vertical" size={4} style={{ width: '100%' }}>
      {flat.map((f) => {
        const taint = f.sensitivity ? SENSITIVITY_META[f.sensitivity] : undefined;
        return (
          <Space key={f.path} wrap size={4}>
            <Typography.Text code style={{ fontSize: 12 }}>
              {f.path}
              {f.required ? '*' : ''}: {f.type}
            </Typography.Text>
            {taint && <Tag color={taint.color}>{taint.label}</Tag>}
          </Space>
        );
      })}
    </Space>
  );
}

export function ContractStubSection({ pack, client, onStubLoaded }: ContractStubSectionProps) {
  const activeVersions = useMemo(
    () => pack.versions.filter((v) => v.status !== 'revoked'),
    [pack.versions],
  );
  const [selectedVersion, setSelectedVersion] = useState<string>(
    () => activeVersions[0]?.version ?? '',
  );
  const [stub, setStub] = useState<PackContractStub | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const next = activeVersions.some((v) => v.version === selectedVersion)
      ? selectedVersion
      : (activeVersions[0]?.version ?? '');
    setSelectedVersion(next);
  }, [activeVersions, selectedVersion]);

  useEffect(() => {
    setStub(null);
    setError(null);
    onStubLoaded?.(null);
  }, [pack.pack_id, onStubLoaded]);

  async function handleLoadStub() {
    if (!selectedVersion) return;
    setLoading(true);
    setError(null);
    try {
      const data = await client.getPackContractStub(pack.pack_id, selectedVersion);
      setStub(data);
      onStubLoaded?.(data);
    } catch (err) {
      setStub(null);
      onStubLoaded?.(null);
      setError(formatReleaseGovernanceError(err, '加载对外类型声明存根失败'));
    } finally {
      setLoading(false);
    }
  }

  const exportRows: ExportRow[] = useMemo(
    () => Object.entries(stub?.exports ?? {}).map(([key, item]) => ({ key, stub: item })),
    [stub],
  );

  return (
    <Card
      size="small"
      title="对外类型声明存根（零源码下发）"
      extra={
        <Space size={8}>
          <Select
            size="small"
            style={{ width: 140 }}
            value={selectedVersion || undefined}
            placeholder="选择非吊销版本"
            aria-label="选择存根版本"
            data-testid="stub-version-select"
            onChange={(ver) => {
              setSelectedVersion(ver);
              setStub(null);
              setError(null);
            }}
            options={activeVersions.map((v) => ({
              value: v.version,
              label: `v${v.version}`,
            }))}
          />
          <Button
            size="small"
            type="primary"
            loading={loading}
            disabled={!selectedVersion}
            data-testid="load-contract-stub-btn"
            onClick={() => void handleLoadStub()}
          >
            查看类型存根
          </Button>
        </Space>
      }
    >
      <Space orientation="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title="零源码契约边界：仅含类型签名，不含任何源码与密钥"
          description="对外类型声明存根仅下发只读导出能力（effect=read）的入参/出参结构、@pii/@confidential 污点标记及最坏读预算，绝不包含业务实现或上游凭证。"
        />
        {error && <Alert type="error" showIcon title={error} data-testid="stub-error-alert" />}

        {stub && (
          <>
            <Descriptions size="small" column={1} bordered data-testid="contract-stub-meta">
              <Descriptions.Item label="版本与包指纹">
                <Space wrap size={6}>
                  <Tag color="blue">{`${stub.pack_id}@${stub.version}`}</Tag>
                  {stub.bundle_sha256 && (
                    <Typography.Text code style={{ fontSize: 12 }}>
                      bundle: {stub.bundle_sha256}
                    </Typography.Text>
                  )}
                </Space>
              </Descriptions.Item>
              <Descriptions.Item label="契约指纹 (exported_contract_sha256)">
                <Typography.Text code data-testid="stub-contract-sha256" style={{ fontSize: 12 }}>
                  {stub.exported_contract_sha256 || '—'}
                </Typography.Text>
              </Descriptions.Item>
            </Descriptions>

            {exportRows.length === 0 ? (
              <Empty description="该版本未声明任何对外只读导出能力" image={Empty.PRESENTED_IMAGE_SIMPLE} />
            ) : (
              <Table<ExportRow>
                rowKey="key"
                size="small"
                pagination={false}
                data-testid="contract-stub-table"
                dataSource={exportRows}
                columns={[
                  {
                    title: '导出能力 (read-only)',
                    dataIndex: 'key',
                    width: 200,
                    render: (key: string, r) => (
                      <Space orientation="vertical" size={2}>
                        <Space wrap size={4}>
                          <Typography.Text strong code>{key}</Typography.Text>
                          <Tag color="blue">{r.stub.effect || 'read'}</Tag>
                          {r.stub.deprecated && <Tag color="warning">已废弃</Tag>}
                        </Space>
                        {r.stub.summary && (
                          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                            {r.stub.summary}
                          </Typography.Text>
                        )}
                      </Space>
                    ),
                  },
                  {
                    title: '输入参数',
                    render: (_, r) => renderFieldList(r.stub.inputs),
                  },
                  {
                    title: '输出字段与污点标记',
                    render: (_, r) => renderFieldList(r.stub.output, r.stub.output_type),
                  },
                  {
                    title: '最坏读预算',
                    width: 118,
                    render: (_, r) => (
                      <Tag color="cyan" data-testid={`stub-read-budget-${r.key}`}>
                        {`最多 ${r.stub.worst_case_read_calls} 次读调用`}
                      </Tag>
                    ),
                  },
                ]}
              />
            )}
          </>
        )}
      </Space>
    </Card>
  );
}
