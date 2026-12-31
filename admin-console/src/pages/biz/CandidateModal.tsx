import { useEffect, useState } from 'react';
import { Alert, Form, Modal, Select, Space, Typography } from 'antd';
import type { BizPackSlotItem } from '../../api/bizRuntimeTypes';

const DEFAULT_TESTER_SUGGESTIONS = ['fde_alice', 'fde_bob', 'fde_qa_lead'];

export interface CandidateModalProps {
  open: boolean;
  pack: BizPackSlotItem | null;
  submitting: boolean;
  onCancel: () => void;
  onSubmit: (packId: string, version: string, testers: string[]) => Promise<void>;
}

interface CandidateFormValues {
  version: string;
  testers: string[];
}

function buildCandidateOptions(pack: BizPackSlotItem | null) {
  const testerOptions = Array.from(
    new Set([...DEFAULT_TESTER_SUGGESTIONS, ...(pack?.candidate_testers ?? [])]),
  ).map((id) => ({ label: id, value: id }));
  const versionOptions = (pack?.versions ?? []).map((item) => ({
    value: item.version,
    label:
      item.version === pack?.prod_version
        ? `${item.version}（当前正式版）`
        : `${item.version}（epoch ${item.security_epoch}）`,
  }));
  const defaultVersion =
    pack?.candidate_version ||
    pack?.versions.find((v) => v.version !== pack.prod_version)?.version ||
    pack?.versions[0]?.version ||
    '';
  return { testerOptions, versionOptions, defaultVersion };
}

export function CandidateModal({ open, pack, submitting, onCancel, onSubmit }: CandidateModalProps) {
  const [form] = Form.useForm<CandidateFormValues>();
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const { testerOptions, versionOptions, defaultVersion } = buildCandidateOptions(pack);

  useEffect(() => {
    if (!open || !pack) return;
    setErrorMsg(null);
    form.setFieldsValue({ version: defaultVersion, testers: pack.candidate_testers ?? [] });
  }, [open, pack, defaultVersion, form]);

  const handleOk = async () => {
    if (!pack) return;
    try {
      const values = await form.validateFields();
      setErrorMsg(null);
      await onSubmit(pack.pack_id, values.version, values.testers ?? []);
    } catch (err) {
      if (err instanceof Error) setErrorMsg(err.message);
    }
  };

  return (
    <Modal
      open={open}
      title={`指定候选版本与验收账号${pack ? `：${pack.pack_id}` : ''}`}
      okText="保存灰度路由"
      cancelText="取消"
      confirmLoading={submitting}
      onCancel={onCancel}
      onOk={() => void handleOk()}
      destroyOnHidden
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Alert type="info" showIcon message="正式槽位与候选槽位完全隔离" description="指定验收账号将命中候选版本，其余员工继续稳定路由至正式版本。" />
        {errorMsg && <Alert type="error" showIcon message={errorMsg} />}
        <Form form={form} layout="vertical">
          <Form.Item label="候选版本号" name="version" rules={[{ required: true, message: '请选择候选版本号' }]}>
            <Select placeholder="选择已验签入库的版本" options={versionOptions} />
          </Form.Item>
          <Form.Item label="指定验收人员（FDE 账号）" name="testers" extra="支持下拉多选或直接输入 FDE 账号 ID 后回车">
            <Select mode="tags" placeholder="例如 fde_alice" options={testerOptions} tokenSeparators={[',', ' ']} />
          </Form.Item>
        </Form>
        {pack?.prod_version && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>当前正式版本：{pack.prod_version}</Typography.Text>
        )}
      </Space>
    </Modal>
  );
}
