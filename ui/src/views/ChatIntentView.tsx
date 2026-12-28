import React, { useState } from 'react';
import { ArrowUpRight, Camera, Mic, QrCode, Send, Sparkles } from 'lucide-react';
import type { ChatIntentMessage, HostLevel, MultimodalHandoff } from '../types/a2ui';
import { AlertBanner, Badge, EmptyState } from '../catalog';
import { useI18n } from '../i18n';

export interface ChatIntentViewProps {
  messages: ChatIntentMessage[];
  hostLevel?: HostLevel;
  onSendTextIntent: (text: string) => void;
  /** Structured front-end ASR handoff hook (Hub has zero multimodal inference). */
  onVoiceHandoff?: () => Promise<MultimodalHandoff | null> | MultimodalHandoff | null;
  /** Structured front-end OCR / photo evidence handoff hook. */
  onPhotoHandoff?: () => Promise<MultimodalHandoff | null> | MultimodalHandoff | null;
  /** Structured front-end barcode scan handoff hook. */
  onBarcodeHandoff?: () => Promise<MultimodalHandoff | null> | MultimodalHandoff | null;
  onMultimodalHandoff?: (handoff: MultimodalHandoff) => void;
  onOpenWorkspace?: (workspaceId: string) => void;
}

export function ChatIntentView({
  messages,
  hostLevel = 'L2_5_H5',
  onSendTextIntent,
  onVoiceHandoff,
  onPhotoHandoff,
  onBarcodeHandoff,
  onMultimodalHandoff,
  onOpenWorkspace,
}: ChatIntentViewProps) {
  const { t } = useI18n();
  const [input, setInput] = useState('');
  const [busyKind, setBusyKind] = useState<'voice' | 'photo' | 'barcode' | null>(null);
  const [handoffNotice, setHandoffNotice] = useState<string | null>(null);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = input.trim();
    if (!trimmed) return;
    onSendTextIntent(trimmed);
    setInput('');
  };

  const triggerMultimodal = async (kind: 'voice' | 'photo' | 'barcode') => {
    setBusyKind(kind);
    setHandoffNotice(null);
    try {
      const hook =
        kind === 'voice'
          ? onVoiceHandoff
          : kind === 'photo'
            ? onPhotoHandoff
            : onBarcodeHandoff;

      let handoff: MultimodalHandoff | null = null;
      if (hook) {
        handoff = await hook();
      } else {
        // Default structured handoff payload when host adapter injects client-side perception
        const now = new Date().toISOString();
        if (kind === 'voice') {
          handoff = {
            kind: 'voice',
            transcript: 'Check low-stock fresh milk SKUs and prepare morning replenishment draft',
            extractedFields: { category: 'dairy', storeId: 'STORE-SH-018' },
            timestamp: now,
          };
        } else if (kind === 'photo') {
          handoff = {
            kind: 'photo',
            extractedFields: { ocrDocumentType: 'near_expiry_label', batchNo: 'BATCH-20261227' },
            timestamp: now,
          };
        } else {
          handoff = {
            kind: 'barcode',
            barcodeValue: '6901234567890',
            extractedFields: { skuId: 'SKU-MILK-001', barcode: '6901234567890' },
            timestamp: now,
          };
        }
      }

      if (handoff) {
        onMultimodalHandoff?.(handoff);
        setHandoffNotice(t('chat.handoffNotice', { kind: kind.toUpperCase() }));
      }
    } finally {
      setBusyKind(null);
    }
  };

  return (
    <div className="fde-stack" data-testid="view-chat-intent">
      <div className="fde-row-between">
        <div>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t('chat.title')}</h2>
          <div className="fde-muted">
            {t('chat.subtitle')}
          </div>
        </div>
        <Badge tone="info">{t('chat.hostLevel', { level: hostLevel })}</Badge>
      </div>

      {handoffNotice && (
        <AlertBanner
          tone="success"
          title={t('chat.handoffDoneTitle')}
          description={handoffNotice}
          onDismiss={() => setHandoffNotice(null)}
        />
      )}

      <div className="fde-card fde-stack" style={{ minHeight: 260 }}>
        {messages.length === 0 ? (
          <EmptyState
            icon={<Sparkles size={26} />}
            title={t('chat.emptyTitle')}
            description={t('chat.emptyDesc')}
          />
        ) : (
          messages.map((msg) => (
            <div
              key={msg.id}
              data-message-role={msg.role}
              style={{
                alignSelf: msg.role === 'user' ? 'flex-end' : 'flex-start',
                maxWidth: '88%',
                padding: '10px 14px',
                borderRadius: 'var(--fde-radius-md)',
                background:
                  msg.role === 'user' ? 'var(--fde-primary-soft)' : 'var(--fde-surface-subtle)',
                border: `1px solid ${msg.role === 'user' ? '#bfdbfe' : 'var(--fde-border)'}`,
              }}
              className="fde-stack"
            >
              <div className="fde-row-between" style={{ gap: 12 }}>
                <Badge tone={msg.role === 'user' ? 'info' : 'neutral'}>
                  {msg.role === 'user' ? t('chat.roleUser') : t('chat.roleAssistant')}
                </Badge>
                <span className="fde-muted">{msg.timestamp}</span>
              </div>

              <div style={{ fontSize: 13 }}>{msg.text}</div>

              {msg.handoff && (
                <div className="fde-row">
                  <Badge tone="purple">{t('chat.handoffBadge', { kind: msg.handoff.kind })}</Badge>
                  {msg.handoff.barcodeValue && (
                    <Badge tone="neutral">{t('chat.barcodeBadge', { value: msg.handoff.barcodeValue })}</Badge>
                  )}
                  {msg.handoff.extractedFields && (
                    <span className="fde-mono fde-muted">
                      {JSON.stringify(msg.handoff.extractedFields)}
                    </span>
                  )}
                </div>
              )}

              {msg.linkedWorkspaceId && onOpenWorkspace && (
                <div>
                  <button
                    type="button"
                    className="fde-btn fde-btn-primary fde-btn-sm"
                    onClick={() => onOpenWorkspace(msg.linkedWorkspaceId!)}
                  >
                    {t('chat.openWorkspace', { title: msg.linkedWorkspaceTitle ?? msg.linkedWorkspaceId })}
                    <ArrowUpRight size={13} />
                  </button>
                </div>
              )}
            </div>
          ))
        )}
      </div>

      {/* Multimodal Intent Input Bar */}
      <form className="fde-card fde-stack" onSubmit={handleSubmit}>
        <div className="fde-row">
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            disabled={busyKind !== null}
            onClick={() => void triggerMultimodal('voice')}
          >
            <Mic size={14} />
            {t('chat.voiceAsr')}
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            disabled={busyKind !== null}
            onClick={() => void triggerMultimodal('photo')}
          >
            <Camera size={14} />
            {t('chat.photoOcr')}
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            disabled={busyKind !== null}
            onClick={() => void triggerMultimodal('barcode')}
          >
            <QrCode size={14} />
            {t('chat.scanBarcode')}
          </button>
          <span className="fde-muted">{t('chat.hooksHint')}</span>
        </div>

        <div className="fde-row">
          <input
            type="text"
            className="fde-input"
            style={{ flex: 1 }}
            aria-label={t('chat.inputAria')}
            placeholder={t('chat.inputPlaceholder')}
            value={input}
            onChange={(e) => setInput(e.target.value)}
          />
          <button type="submit" className="fde-btn fde-btn-primary" disabled={!input.trim()}>
            <Send size={14} />
            {t('chat.sendIntent')}
          </button>
        </div>
      </form>
    </div>
  );
}
