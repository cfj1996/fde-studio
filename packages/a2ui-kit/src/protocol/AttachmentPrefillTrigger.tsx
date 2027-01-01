import React, { useState } from 'react';
import { containsRawBase64Media } from '../security/base64Guard';
import { isBase64DataUri } from '../security/safeUrl';
import type { TimelineAttachmentRef } from '../types/protocol';

export interface PrefillExtractionResult {
  fields: Record<string, unknown>;
  low_confidence_fields?: string[];
  summary?: string;
}

export interface AttachmentPrefillTriggerProps {
  accept?: string;
  maxSizeBytes?: number;
  maxFiles?: number;
  disabled?: boolean;
  attachments?: TimelineAttachmentRef[];
  extractLabel?: string;
  uploadLabel?: string;
  onUpload: (file: File) => Promise<TimelineAttachmentRef>;
  onAttachmentsChange?: (attachments: TimelineAttachmentRef[]) => void;
  onExtractPrefill?: (
    attachments: TimelineAttachmentRef[],
  ) => Promise<PrefillExtractionResult | void> | PrefillExtractionResult | void;
}

const DEFAULT_ACCEPT = 'image/*,.xlsx,.xls,.csv,.pdf';
const DEFAULT_MAX_BYTES = 10 * 1024 * 1024;

function formatBytes(size?: number): string {
  if (!size || size <= 0) return '';
  if (size < 1024) return `${size}B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)}KB`;
  return `${(size / (1024 * 1024)).toFixed(1)}MB`;
}

function validateUploadedAsset(ref: TimelineAttachmentRef): string | null {
  if (!ref || !ref.asset_id || !ref.asset_id.trim()) {
    return '上传响应缺少对象存储 asset_id，已阻断提交。';
  }
  if (isBase64DataUri(ref.asset_id) || (ref.url && isBase64DataUri(ref.url)) || containsRawBase64Media(ref)) {
    return '附件严禁携带 raw base64 内容，请仅返回对象存储 asset_id。';
  }
  return null;
}

export const AttachmentPrefillTrigger: React.FC<AttachmentPrefillTriggerProps> = ({
  accept = DEFAULT_ACCEPT,
  maxSizeBytes = DEFAULT_MAX_BYTES,
  maxFiles = 5,
  disabled = false,
  attachments: controlledAttachments,
  extractLabel = 'AI 识别预填',
  uploadLabel = '+ 上传单据/表格/图片',
  onUpload,
  onAttachmentsChange,
  onExtractPrefill,
}) => {
  const [innerAttachments, setInnerAttachments] = useState<TimelineAttachmentRef[]>([]);
  const [uploading, setUploading] = useState(false);
  const [extracting, setExtracting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const items = controlledAttachments ?? innerAttachments;

  const setItems = (next: TimelineAttachmentRef[]) => {
    if (controlledAttachments === undefined) {
      setInnerAttachments(next);
    }
    onAttachmentsChange?.(next);
  };

  const handleFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? []);
    e.target.value = '';
    if (files.length === 0) return;

    if (items.length + files.length > maxFiles) {
      setError(`最多上传 ${maxFiles} 个附件。`);
      return;
    }

    setError(null);
    setUploading(true);
    const uploaded: TimelineAttachmentRef[] = [];
    try {
      for (const file of files) {
        if (file.size > maxSizeBytes) {
          throw new Error(`文件「${file.name}」超过 ${formatBytes(maxSizeBytes)} 大小限制。`);
        }
        const ref = await onUpload(file);
        const validationErr = validateUploadedAsset(ref);
        if (validationErr) throw new Error(validationErr);
        uploaded.push({
          ...ref,
          filename: ref.filename || ref.name || file.name,
          mime: ref.mime || ref.mime_type || file.type || 'application/octet-stream',
          size: ref.size ?? file.size,
        });
      }
      setItems([...items, ...uploaded]);
    } catch (err) {
      setError(err instanceof Error ? err.message : '附件上传失败');
    } finally {
      setUploading(false);
    }
  };

  const removeAttachment = (assetId: string) => {
    setItems(items.filter((a) => a.asset_id !== assetId));
  };

  const handleExtract = async () => {
    if (!onExtractPrefill || items.length === 0) return;
    setError(null);
    setExtracting(true);
    try {
      await onExtractPrefill(items);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'AI 预填识别失败');
    } finally {
      setExtracting(false);
    }
  };

  return (
    <div className="a2ui-attachment-prefill" data-testid="attachment-prefill-trigger">
      <div className="a2ui-attachment-controls">
        <label className="a2ui-upload-chip-btn">
          <input
            type="file"
            multiple
            accept={accept}
            disabled={disabled || uploading}
            aria-label="上传附件"
            onChange={(e) => void handleFileChange(e)}
          />
          <span>{uploading ? '正在上传…' : uploadLabel}</span>
        </label>

        {onExtractPrefill && items.length > 0 && (
          <button
            type="button"
            className="a2ui-btn-secondary"
            disabled={disabled || uploading || extracting}
            onClick={() => void handleExtract()}
          >
            {extracting ? '正在识别预填…' : extractLabel}
          </button>
        )}
      </div>

      {items.length > 0 && (
        <div className="a2ui-attachment-chips">
          {items.map((item) => (
            <span key={item.asset_id} className="a2ui-tag-chip" data-asset-id={item.asset_id}>
              <span>{item.filename || item.name}</span>
              {item.size ? <span className="a2ui-field-help">{formatBytes(item.size)}</span> : null}
              {!disabled && (
                <button
                  type="button"
                  className="a2ui-tag-remove"
                  aria-label={`移除附件 ${item.filename || item.name}`}
                  onClick={() => removeAttachment(item.asset_id)}
                >
                  ×
                </button>
              )}
            </span>
          ))}
        </div>
      )}

      {error && (
        <div className="a2ui-inline-error" role="alert">
          {error}
        </div>
      )}
    </div>
  );
};
