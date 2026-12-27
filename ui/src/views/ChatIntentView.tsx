import React, { useState } from 'react';
import { ArrowUpRight, Camera, Mic, QrCode, Send, Sparkles } from 'lucide-react';
import type { ChatIntentMessage, HostLevel, MultimodalHandoff } from '../types/a2ui';
import { AlertBanner, Badge, EmptyState } from '../catalog';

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
        setHandoffNotice(
          `Structured ${kind.toUpperCase()} handoff captured — forwarded as typed fields (no raw media sent to LLM).`,
        );
      }
    } finally {
      setBusyKind(null);
    }
  };

  return (
    <div className="fde-stack" data-testid="view-chat-intent">
      <div className="fde-row-between">
        <div>
          <h2 style={{ margin: 0, fontSize: 18 }}>Chat &amp; Multimodal Intent Bar</h2>
          <div className="fde-muted">
            Front-end ASR / OCR / Barcode converts input into structured fields before invoking Hub capabilities.
          </div>
        </div>
        <Badge tone="info">Host Level: {hostLevel}</Badge>
      </div>

      {handoffNotice && (
        <AlertBanner
          tone="success"
          title="Multimodal Pre-Processing Handoff Complete"
          description={handoffNotice}
          onDismiss={() => setHandoffNotice(null)}
        />
      )}

      <div className="fde-card fde-stack" style={{ minHeight: 260 }}>
        {messages.length === 0 ? (
          <EmptyState
            icon={<Sparkles size={26} />}
            title="Start with an intent or multimodal capture"
            description="Describe a task, dictate via voice, scan a shelf barcode, or snap a near-expiry receipt to open a governed workspace."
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
                  {msg.role === 'user' ? 'You' : 'FDE Capability Assistant'}
                </Badge>
                <span className="fde-muted">{msg.timestamp}</span>
              </div>

              <div style={{ fontSize: 13 }}>{msg.text}</div>

              {msg.handoff && (
                <div className="fde-row">
                  <Badge tone="purple">Handoff: {msg.handoff.kind}</Badge>
                  {msg.handoff.barcodeValue && (
                    <Badge tone="neutral">Barcode: {msg.handoff.barcodeValue}</Badge>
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
                    Open Workspace: {msg.linkedWorkspaceTitle ?? msg.linkedWorkspaceId}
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
            Voice ASR
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            disabled={busyKind !== null}
            onClick={() => void triggerMultimodal('photo')}
          >
            <Camera size={14} />
            Photo OCR
          </button>
          <button
            type="button"
            className="fde-btn fde-btn-sm"
            disabled={busyKind !== null}
            onClick={() => void triggerMultimodal('barcode')}
          >
            <QrCode size={14} />
            Scan Barcode
          </button>
          <span className="fde-muted">Structured hooks emit typed parameters + AssetRef (never raw Base64)</span>
        </div>

        <div className="fde-row">
          <input
            type="text"
            className="fde-input"
            style={{ flex: 1 }}
            aria-label="Intent message input"
            placeholder="Describe your operation (e.g., 'Replenish Store 018 low-stock dairy SKUs' or 'Swap hero slot SKU')..."
            value={input}
            onChange={(e) => setInput(e.target.value)}
          />
          <button type="submit" className="fde-btn fde-btn-primary" disabled={!input.trim()}>
            <Send size={14} />
            Send Intent
          </button>
        </div>
      </form>
    </div>
  );
}
