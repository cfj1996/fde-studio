import { useState } from 'react';
import { Alert, Modal, Space, Tag, Typography, Upload } from 'antd';
import type { UploadFile } from 'antd';
import { Upload as UploadIcon } from 'lucide-react';
import type { BizRuntimeClient } from '../../api/bizRuntimeClient';
import type { PackVersionSummary } from '../../api/bizRuntimeTypes';

const MAX_PACK_BYTES = 20 * 1024 * 1024;

export interface UploadPackModalProps {
  open: boolean;
  client: BizRuntimeClient;
  onCancel: () => void;
  onUploaded: (summary: PackVersionSummary) => void;
}

export function validatePackFile(file: File): string | null {
  if (!file.name.toLowerCase().endsWith('.fdepack')) {
    return '仅支持上传 .fdepack 签名业务包文件';
  }
  if (file.size > MAX_PACK_BYTES) {
    return '业务包体积超过 20 MiB 上限';
  }
  return null;
}

function PackUploadTrigger() {
  return (
    <div
      style={{
        border: '1px dashed #94a3b8',
        borderRadius: 8,
        padding: '20px 16px',
        textAlign: 'center',
        cursor: 'pointer',
        background: '#f8fafc',
      }}
    >
      <UploadIcon size={20} style={{ marginBottom: 6 }} />
      <div>点击选择 .fdepack 业务包文件</div>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        仅支持 .fdepack 格式，单包不超过 20 MiB
      </Typography.Text>
    </div>
  );
}

export function UploadPackModal({ open, client, onCancel, onUploaded }: UploadPackModalProps) {
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [fileList, setFileList] = useState<UploadFile[]>([]);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  const clearSelection = () => {
    setSelectedFile(null);
    setFileList([]);
    setErrorMsg(null);
  };

  const handleBeforeUpload = (file: File) => {
    const err = validatePackFile(file);
    if (err) {
      setErrorMsg(err);
      setSelectedFile(null);
      setFileList([]);
      return Upload.LIST_IGNORE;
    }
    setErrorMsg(null);
    setSelectedFile(file);
    setFileList([{ uid: file.name, name: file.name, status: 'done' }]);
    return false;
  };

  const handleConfirm = async () => {
    if (!selectedFile) return setErrorMsg('请先选择待上传的 .fdepack 文件');
    setSubmitting(true);
    setErrorMsg(null);
    try {
      const summary = await client.uploadPack(selectedFile, selectedFile.name);
      clearSelection();
      onUploaded(summary);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '上传验签失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      title="上传签名业务包（.fdepack）"
      okText="上传并验签入库"
      cancelText="取消"
      confirmLoading={submitting}
      okButtonProps={{ disabled: !selectedFile }}
      onCancel={() => { if (!submitting) { clearSelection(); onCancel(); } }}
      onOk={() => void handleConfirm()}
      destroyOnHidden
    >
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Alert type="info" showIcon message="Ed25519 验签与不可变版本约束" description="服务端将校验包体签名与安全纪元（security_epoch），同一版本号不可覆盖重复上传。" />
        {errorMsg && <Alert type="error" showIcon message={errorMsg} />}
        <Upload beforeUpload={handleBeforeUpload} fileList={fileList} maxCount={1} accept=".fdepack" onRemove={() => { setSelectedFile(null); setFileList([]); }}>
          <PackUploadTrigger />
        </Upload>
        {selectedFile && (
          <Space>
            <Tag color="blue">已选文件</Tag>
            <Typography.Text code>{selectedFile.name}</Typography.Text>
          </Space>
        )}
      </Space>
    </Modal>
  );
}
