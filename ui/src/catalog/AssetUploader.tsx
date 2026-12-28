import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, Eye, FileImage, Trash2, UploadCloud } from 'lucide-react';
import type { AssetPolicy, AssetRef } from '../types/a2ui';
import {
  AssetClient,
  type AssetClientLike,
  type PreviewUrlResult,
  validateFileAgainstPolicy,
} from '../bus/assetClient';
import { assertNoRawBase64Media, isBase64DataUri, RawMediaBlobForbiddenError } from '../bus/base64Guard';
import { useI18n } from '../i18n';
import { AlertBanner } from './AlertBanner';
import { Badge } from './Badge';

export interface AssetUploaderProps {
  title?: string;
  policy: AssetPolicy;
  workspaceId: string;
  namespace: string;
  ownerId: string;
  assets: AssetRef[];
  readOnly?: boolean;
  assetClient?: AssetClientLike;
  onChange?: (nextAssets: AssetRef[]) => void;
  /** Optional hook invoked if a raw Base64 payload is detected/rejected. */
  onBase64Rejected?: (error: RawMediaBlobForbiddenError) => void;
}

export function AssetUploader({
  title,
  policy,
  workspaceId,
  namespace,
  ownerId,
  assets,
  readOnly = false,
  assetClient,
  onChange,
  onBase64Rejected,
}: AssetUploaderProps) {
  const { t } = useI18n();
  const resolvedTitle = title ?? t('assetUploader.defaultTitle');
  const inputRef = useRef<HTMLInputElement | null>(null);
  const clientRef = useRef<AssetClientLike>(assetClient ?? new AssetClient());
  if (assetClient && clientRef.current !== assetClient) {
    clientRef.current = assetClient;
  }

  const [uploading, setUploading] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [previews, setPreviews] = useState<Record<string, PreviewUrlResult>>({});
  const [nowMs, setNowMs] = useState(() => Date.now());

  // Enforce Base64 rejection even on incoming DataModel values
  let base64Violation: RawMediaBlobForbiddenError | null = null;
  try {
    assertNoRawBase64Media(assets);
  } catch (err) {
    if (err instanceof RawMediaBlobForbiddenError) {
      base64Violation = err;
    }
  }

  useEffect(() => {
    if (base64Violation) {
      onBase64Rejected?.(base64Violation);
    }
  }, [base64Violation, onBase64Rejected]);

  useEffect(() => {
    if (Object.keys(previews).length === 0) return;
    const timer = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [previews]);

  const safeAssets = assets.filter((item) => {
    if (!item || typeof item !== 'object') return false;
    return !isBase64DataUri((item as unknown as Record<string, unknown>).objectKey);
  });

  const handleFileChange = async (file: File | null) => {
    if (!file || readOnly) return;
    setErrorMsg(null);
    try {
      validateFileAgainstPolicy(file, policy, safeAssets.length);
      setUploading(true);
      const ctx = { workspaceId, namespace, ownerId, policy };
      const ref =
        policy.mode === 'r1_direct_oss'
          ? await clientRef.current.uploadR1DirectToOss(file, ctx)
          : await clientRef.current.uploadR2HubStaging(file, ctx);

      assertNoRawBase64Media(ref);
      onChange?.([...safeAssets, ref]);
    } catch (err) {
      if (err instanceof RawMediaBlobForbiddenError) {
        onBase64Rejected?.(err);
      }
      setErrorMsg(err instanceof Error ? err.message : t('assetUploader.uploadFailedFallback'));
    } finally {
      setUploading(false);
      if (inputRef.current) {
        inputRef.current.value = '';
      }
    }
  };

  const handleLoadPreview = async (assetId: string) => {
    setErrorMsg(null);
    try {
      const result = await clientRef.current.getPreviewUrl(assetId);
      setPreviews((prev) => ({ ...prev, [assetId]: result }));
      setNowMs(Date.now());
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t('assetUploader.previewFailedFallback'));
    }
  };

  const handleRemove = (assetId: string) => {
    if (readOnly) return;
    onChange?.(safeAssets.filter((a) => a.assetId !== assetId));
  };

  return (
    <div className="fde-card fde-stack" data-testid="asset-uploader">
      <div className="fde-row-between">
        <div className="fde-row">
          <h4 className="fde-card-title">{resolvedTitle}</h4>
          <Badge tone={policy.mode === 'r1_direct_oss' ? 'info' : 'purple'}>
            {policy.mode === 'r1_direct_oss' ? t('assetUploader.modeR1') : t('assetUploader.modeR2')}
          </Badge>
          <Badge tone="neutral">
            {safeAssets.length}/{policy.maxCount}
          </Badge>
        </div>

        {!readOnly && (
          <div>
            <input
              ref={inputRef}
              type="file"
              aria-label={t('assetUploader.uploadAria', { title: resolvedTitle })}
              accept={policy.allowedMimes.join(',')}
              style={{ display: 'none' }}
              onChange={(e) => void handleFileChange(e.target.files?.[0] ?? null)}
            />
            <button
              type="button"
              className="fde-btn fde-btn-primary fde-btn-sm"
              disabled={uploading || safeAssets.length >= policy.maxCount}
              onClick={() => inputRef.current?.click()}
            >
              <UploadCloud size={14} />
              {uploading ? t('assetUploader.uploading') : t('assetUploader.uploadFile')}
            </button>
          </div>
        )}
      </div>

      {policy.mode === 'r1_direct_oss' && policy.directFinalBucket && (
        <AlertBanner
          tone="warning"
          title={t('assetUploader.directFinalBucketTitle')}
          description={t('assetUploader.directFinalBucketDesc')}
        />
      )}

      {base64Violation && (
        <AlertBanner
          tone="danger"
          title={t('assetUploader.base64RejectedTitle')}
          description={base64Violation.message}
        />
      )}

      {errorMsg && <AlertBanner tone="danger" title={t('assetUploader.uploadErrorTitle')} description={errorMsg} />}

      {safeAssets.length === 0 ? (
        <div className="fde-muted" style={{ padding: '6px 0' }}>
          {t('assetUploader.emptyHint', {
            mimes: policy.allowedMimes.join(', '),
            maxMb: (policy.maxSizeBytes / (1024 * 1024)).toFixed(1),
          })}
        </div>
      ) : (
        <div className="fde-stack" style={{ gap: 8 }}>
          {safeAssets.map((asset) => {
            const preview = previews[asset.assetId];
            const remainingSec = preview
              ? Math.max(0, Math.ceil((new Date(preview.expiresAt).getTime() - nowMs) / 1000))
              : 0;
            return (
              <div
                key={asset.assetId}
                data-asset-id={asset.assetId}
                style={{
                  border: '1px solid var(--fde-border)',
                  borderRadius: 'var(--fde-radius-sm)',
                  padding: 10,
                }}
                className="fde-stack"
              >
                <div className="fde-row-between">
                  <div className="fde-row">
                    <FileImage size={16} color="var(--fde-primary)" />
                    <div>
                      <div style={{ fontWeight: 600, fontSize: 13 }}>
                        {asset.fileName ?? asset.objectKey}
                      </div>
                      <div className="fde-muted fde-mono">
                        {asset.assetId} · {asset.mime} · {(asset.sizeBytes / 1024).toFixed(1)} KB
                      </div>
                    </div>
                    {asset.directFinalBucket && (
                      <Badge tone="warning">
                        <AlertTriangle size={11} />
                        direct_final_bucket
                      </Badge>
                    )}
                  </div>
                  <div className="fde-row">
                    {asset.mode === 'r2_hub_staging' && (
                      <button
                        type="button"
                        className="fde-btn fde-btn-sm"
                        onClick={() => void handleLoadPreview(asset.assetId)}
                      >
                        <Eye size={13} />
                        {t('assetUploader.preview60s')}
                      </button>
                    )}
                    {!readOnly && (
                      <button
                        type="button"
                        className="fde-btn fde-btn-ghost fde-btn-sm"
                        aria-label={t('assetUploader.removeAria', { assetId: asset.assetId })}
                        onClick={() => handleRemove(asset.assetId)}
                      >
                        <Trash2 size={13} />
                      </button>
                    )}
                  </div>
                </div>

                {preview && (
                  <div
                    style={{
                      padding: 8,
                      background: 'var(--fde-surface-subtle)',
                      borderRadius: 'var(--fde-radius-sm)',
                    }}
                    className="fde-row-between"
                  >
                    <a
                      href={preview.previewUrl}
                      target="_blank"
                      rel="noreferrer"
                      className="fde-mono"
                      style={{ color: 'var(--fde-primary)' }}
                    >
                      {preview.previewUrl}
                    </a>
                    <Badge tone={remainingSec > 10 ? 'success' : 'warning'}>
                      {t('assetUploader.expiresIn', { seconds: remainingSec })}
                    </Badge>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
