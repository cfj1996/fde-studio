import { useState, type ChangeEvent } from 'react';
import { ArrowLeft, ArrowRight, ImagePlus, Star, Trash2 } from 'lucide-react';
import { isBase64DataUri } from '../../../api/base64Guard';
import type { A2UIField, MediaGalleryItem, MediaUploadHandler } from '../../../api/bizSessionTypes';

export interface MediaGalleryWidgetProps {
  field: A2UIField;
  value: unknown;
  onChange: (nextValue: MediaGalleryItem[]) => void;
  onUpload?: MediaUploadHandler;
  disabled?: boolean;
}

function normalizeItems(value: unknown): MediaGalleryItem[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((raw) => {
    if (!raw || typeof raw !== 'object') return [];
    const rec = raw as Partial<MediaGalleryItem>;
    if (typeof rec.asset_id !== 'string' || typeof rec.url !== 'string' || isBase64DataUri(rec.url)) return [];
    return [{ asset_id: rec.asset_id, url: rec.url, ...(rec.name ? { name: rec.name } : {}) }];
  });
}

async function defaultChannelUpload(file: File): Promise<MediaGalleryItem> {
  const id = `ast_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`;
  return { asset_id: id, url: `https://assets.fde-agent.local/uploads/${id}/${encodeURIComponent(file.name)}`, name: file.name };
}

function sanitizeUploadedItem(item: MediaGalleryItem, fallbackName: string): MediaGalleryItem {
  if (!item.asset_id || !item.url || isBase64DataUri(item.url)) {
    throw new Error('上传通道禁止返回 Base64 Data URI，必须返回独立上传 URL 与 asset_id');
  }
  return { asset_id: item.asset_id, url: item.url, name: item.name ?? fallbackName };
}

function moveItem(items: MediaGalleryItem[], from: number, to: number): MediaGalleryItem[] {
  if (to < 0 || to >= items.length) return items;
  const next = [...items];
  const [picked] = next.splice(from, 1);
  next.splice(to, 0, picked);
  return next;
}

interface MediaCardProps {
  item: MediaGalleryItem;
  index: number;
  total: number;
  disabled?: boolean;
  onMove: (from: number, to: number) => void;
  onSetCover: (idx: number) => void;
  onRemove: (idx: number) => void;
}

function MediaCard({ item, index, total, disabled, onMove, onSetCover, onRemove }: MediaCardProps) {
  const isCover = index === 0;
  return (
    <div className="a2ui-media-card">
      <div className="a2ui-media-thumb">
        <img src={item.url} alt={item.name ?? item.asset_id} />
        {isCover && <span className="a2ui-media-cover-badge">首图</span>}
      </div>
      <div className="a2ui-media-meta" title={item.name ?? item.asset_id}>{item.name ?? item.asset_id}</div>
      <div className="a2ui-media-actions">
        <button type="button" aria-label="左移" disabled={disabled || index === 0} onClick={() => onMove(index, index - 1)}>
          <ArrowLeft size={13} />
        </button>
        <button type="button" aria-label="右移" disabled={disabled || index === total - 1} onClick={() => onMove(index, index + 1)}>
          <ArrowRight size={13} />
        </button>
        {!isCover && (
          <button type="button" aria-label="设为首图" disabled={disabled} onClick={() => onSetCover(index)}>
            <Star size={13} />
          </button>
        )}
        <button type="button" aria-label="删除" disabled={disabled} onClick={() => onRemove(index)}>
          <Trash2 size={13} />
        </button>
      </div>
    </div>
  );
}

export function MediaGalleryWidget({ field, value, onChange, onUpload, disabled }: MediaGalleryWidgetProps) {
  const items = normalizeItems(value);
  const [uploading, setUploading] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const handleFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const files = e.target.files ? Array.from(e.target.files) : [];
    e.target.value = '';
    if (files.length === 0) return;
    setUploading(true);
    setErrorMsg(null);
    try {
      const uploader = onUpload ?? defaultChannelUpload;
      const uploaded: MediaGalleryItem[] = [];
      for (const file of files) {
        uploaded.push(sanitizeUploadedItem(await uploader(file, field.upload_channel), file.name));
      }
      onChange([...items, ...uploaded]);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : '图片上传失败');
    } finally {
      setUploading(false);
    }
  };

  return (
    <div className="a2ui-media-gallery">
      <div className="a2ui-media-grid">
        {items.map((item, idx) => (
          <MediaCard
            key={item.asset_id}
            item={item}
            index={idx}
            total={items.length}
            disabled={disabled}
            onMove={(from, to) => onChange(moveItem(items, from, to))}
            onSetCover={(i) => onChange(moveItem(items, i, 0))}
            onRemove={(i) => onChange(items.filter((_, cur) => cur !== i))}
          />
        ))}
        <label className={`a2ui-media-upload${disabled ? ' is-disabled' : ''}`}>
          <ImagePlus size={18} aria-hidden="true" />
          <span>{uploading ? '上传中...' : '上传图片'}</span>
          <input
            aria-label={`上传${field.label}`}
            type="file"
            accept="image/*"
            multiple
            disabled={disabled || uploading}
            onChange={(e) => void handleFileChange(e)}
            style={{ display: 'none' }}
          />
        </label>
      </div>
      {errorMsg && <div className="a2ui-inline-error" role="alert">{errorMsg}</div>}
    </div>
  );
}
