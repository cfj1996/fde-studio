import React, { useState } from 'react';
import { isBase64DataUri, sanitizeMediaUrl } from '../../security/safeUrl';
import type { A2UIField, UploadMediaResult } from '../../types';

export interface MediaGalleryWidgetProps {
  field: A2UIField;
  value: unknown;
  disabled?: boolean;
  onChange: (value: string[], immediate?: boolean) => void;
  onUploadMedia?: (channelId: string, file: File) => Promise<UploadMediaResult>;
}

export const MediaGalleryWidget: React.FC<MediaGalleryWidgetProps> = ({
  field,
  value,
  disabled = false,
  onChange,
  onUploadMedia,
}) => {
  const isDisabled = disabled || field.disabled || field.read_only;
  const channelId = field.upload_channel ?? '';
  const urls = Array.isArray(value)
    ? value.map(String).filter((u) => sanitizeMediaUrl(u) !== null)
    : [];

  const [uploading, setUploading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? []);
    e.target.value = '';
    if (files.length === 0) return;
    if (!onUploadMedia || !channelId) {
      setError('未配置实时上传通道（严禁使用本地伪造链接或 base64 内嵌）');
      return;
    }
    setUploading(true);
    setError(null);
    const uploaded: string[] = [];
    try {
      for (const file of files) {
        const res = await onUploadMedia(channelId, file);
        const safe = sanitizeMediaUrl(res.url);
        if (!safe || isBase64DataUri(res.url)) {
          throw new Error('上传返回的资源地址不合法（禁止 data: base64 或非安全协议）');
        }
        uploaded.push(safe);
      }
      onChange([...urls, ...uploaded], true);
    } catch (err) {
      setError(err instanceof Error ? err.message : '文件上传失败');
    } finally {
      setUploading(false);
    }
  };

  const removeAt = (idx: number) => {
    onChange(
      urls.filter((_, i) => i !== idx),
      true,
    );
  };

  const moveLeft = (idx: number) => {
    if (idx <= 0) return;
    const next = [...urls];
    [next[idx - 1], next[idx]] = [next[idx], next[idx - 1]];
    onChange(next, true);
  };

  return (
    <div className="a2ui-media-gallery" data-testid={`a2ui-media-gallery-${field.name}`}>
      <div className="a2ui-media-grid">
        {urls.map((url, idx) => (
          <div key={`${url}-${idx}`} className="a2ui-media-item">
            <img src={url} alt={`${field.label} ${idx + 1}`} className="a2ui-media-thumb" />
            {!isDisabled && (
              <div className="a2ui-media-actions">
                {idx > 0 && (
                  <button
                    type="button"
                    className="a2ui-btn-mini"
                    aria-label="前移图片"
                    onClick={() => moveLeft(idx)}
                  >
                    ←
                  </button>
                )}
                <button
                  type="button"
                  className="a2ui-btn-mini a2ui-btn-danger"
                  aria-label="删除图片"
                  onClick={() => removeAt(idx)}
                >
                  ×
                </button>
              </div>
            )}
          </div>
        ))}
      </div>

      {!isDisabled && (
        <label className="a2ui-upload-trigger">
          <input
            type="file"
            multiple
            accept="image/*,.pdf"
            disabled={uploading}
            aria-label={`上传${field.label}`}
            onChange={(e) => void handleFileChange(e)}
          />
          <span>{uploading ? '正在上传…' : '+ 上传文件'}</span>
        </label>
      )}

      {error && (
        <div className="a2ui-inline-error" role="alert">
          {error}
        </div>
      )}
    </div>
  );
};
