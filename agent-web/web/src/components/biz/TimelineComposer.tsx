import { useEffect, useRef, useState, type ClipboardEvent, type DragEvent, type KeyboardEvent } from 'react';
import {
  AttachmentPrefillTrigger,
  type PrefillExtractionResult,
  type TimelineAttachmentRef,
} from '@fde/a2ui-kit';
import { CheckCircle2, Mic, Send, Sparkles, Square } from 'lucide-react';

export interface QuickSkillOption {
  id: string;
  command: string;
  label: string;
  packId?: string;
  opId?: string;
  description?: string;
}

export interface TimelineComposerProps {
  draftInput: string;
  busy: boolean;
  streaming: boolean;
  showDegradedFinish?: boolean;
  quickSkills: QuickSkillOption[];
  attachments: TimelineAttachmentRef[];
  onChange: (val: string) => void;
  onSend: (text: string, opts?: { trigger_op_id?: string; pack_id?: string }) => void;
  onCancelRun: () => void;
  onStartNewTopic: () => void;
  onFinishDraft?: () => void;
  onAttachmentsChange: (items: TimelineAttachmentRef[]) => void;
  onUploadAttachment: (file: File) => Promise<TimelineAttachmentRef>;
  onExtractPrefill?: (attachments: TimelineAttachmentRef[]) => Promise<PrefillExtractionResult | void>;
  onVoiceTranscribe?: () => Promise<string> | string;
}

export function TimelineComposer({
  draftInput,
  busy,
  streaming,
  showDegradedFinish = false,
  quickSkills,
  attachments,
  onChange,
  onSend,
  onCancelRun,
  onStartNewTopic,
  onFinishDraft,
  onAttachmentsChange,
  onUploadAttachment,
  onExtractPrefill,
  onVoiceTranscribe,
}: TimelineComposerProps) {
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const [listening, setListening] = useState(false);
  const [voiceNotice, setVoiceNotice] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);

  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 160)}px`;
  }, [draftInput]);

  const showSlashPalette = draftInput.startsWith('/');
  const slashQuery = showSlashPalette ? draftInput.slice(1).trim().toLowerCase() : '';
  const allSkills: QuickSkillOption[] = [
    { id: 'cmd-new', command: '/new', label: '开启新话题', description: '插入分割线并清空后续 AI 上下文' },
    ...quickSkills,
  ];
  const filteredSkills = showSlashPalette
    ? allSkills.filter(
        (s) =>
          !slashQuery ||
          s.command.toLowerCase().includes(slashQuery) ||
          s.label.toLowerCase().includes(slashQuery),
      )
    : [];

  const submitCurrent = () => {
    const trimmed = draftInput.trim();
    if (!trimmed || busy) return;
    if (trimmed === '/new') {
      onChange('');
      onStartNewTopic();
      return;
    }
    onChange('');
    onSend(trimmed);
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      submitCurrent();
    }
  };

  const handleSelectSkill = (skill: QuickSkillOption) => {
    if (skill.command === '/new') {
      onChange('');
      onStartNewTopic();
      return;
    }
    onChange('');
    onSend(skill.label, { trigger_op_id: skill.opId, pack_id: skill.packId });
  };

  const handleIncomingFiles = async (files: File[]) => {
    if (files.length === 0) return;
    const uploaded: TimelineAttachmentRef[] = [];
    for (const file of files) {
      try {
        const ref = await onUploadAttachment(file);
        uploaded.push(ref);
      } catch (err) {
        setVoiceNotice(err instanceof Error ? err.message : '附件上传失败');
      }
    }
    if (uploaded.length > 0) {
      onAttachmentsChange([...attachments, ...uploaded]);
    }
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    const files = Array.from(e.dataTransfer?.files ?? []);
    void handleIncomingFiles(files);
  };

  const handlePaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const files = Array.from(e.clipboardData?.files ?? []);
    if (files.length > 0) {
      e.preventDefault();
      void handleIncomingFiles(files);
    }
  };

  const handleVoice = async () => {
    setVoiceNotice(null);
    if (onVoiceTranscribe) {
      setListening(true);
      try {
        const transcript = (await onVoiceTranscribe()).trim();
        if (transcript) {
          onChange(draftInput ? `${draftInput} ${transcript}` : transcript);
          setVoiceNotice('语音已转写到输入框，请核对后点击发送。');
        }
      } finally {
        setListening(false);
      }
      return;
    }
    const w = window as unknown as {
      SpeechRecognition?: new () => {
        lang: string;
        onresult: ((ev: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
        onerror: (() => void) | null;
        onend: (() => void) | null;
        start: () => void;
      };
      webkitSpeechRecognition?: new () => {
        lang: string;
        onresult: ((ev: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
        onerror: (() => void) | null;
        onend: (() => void) | null;
        start: () => void;
      };
    };
    const Rec = w.SpeechRecognition ?? w.webkitSpeechRecognition;
    if (!Rec) {
      setVoiceNotice('当前浏览器暂不支持语音识别，请直接输入指令。');
      return;
    }
    setListening(true);
    const rec = new Rec();
    rec.lang = 'zh-CN';
    rec.onresult = (ev) => {
      const text = ev.results?.[0]?.[0]?.transcript?.trim() ?? '';
      if (text) {
        onChange(draftInput ? `${draftInput} ${text}` : text);
        setVoiceNotice('语音已转写到输入框，请核对后点击发送。');
      }
    };
    rec.onerror = () => setListening(false);
    rec.onend = () => setListening(false);
    rec.start();
  };

  return (
    <div
      className={`biz-composer-wrap${dragOver ? ' is-dragover' : ''}`}
      onDragOver={(e) => {
        e.preventDefault();
        setDragOver(true);
      }}
      onDragLeave={() => setDragOver(false)}
      onDrop={handleDrop}
      data-testid="timeline-composer"
    >
      <div className="biz-quick-starters" data-testid="biz-quick-prompts">
        {quickSkills.slice(0, 4).map((skill) => (
          <button
            key={skill.id}
            type="button"
            className="biz-chip-btn"
            disabled={busy}
            onClick={() => handleSelectSkill(skill)}
          >
            <Sparkles size={12} aria-hidden="true" />
            <span>{skill.label}</span>
          </button>
        ))}
        {showDegradedFinish && onFinishDraft && (
          <button type="button" className="biz-btn-primary" disabled={busy} onClick={onFinishDraft}>
            <CheckCircle2 size={14} aria-hidden="true" />
            完成填写
          </button>
        )}
      </div>

      <AttachmentPrefillTrigger
        attachments={attachments}
        disabled={busy}
        onUpload={onUploadAttachment}
        onAttachmentsChange={onAttachmentsChange}
        onExtractPrefill={onExtractPrefill}
      />

      {voiceNotice && (
        <div className="biz-confirm-hint" data-testid="voice-prefill-notice">
          {voiceNotice}
        </div>
      )}

      <div className="biz-composer-box">
        {showSlashPalette && filteredSkills.length > 0 && (
          <div className="biz-slash-palette" role="listbox" data-testid="slash-skill-palette">
            {filteredSkills.map((skill) => (
              <button
                key={skill.id}
                type="button"
                className="biz-slash-item"
                onClick={() => handleSelectSkill(skill)}
              >
                <span>
                  <strong>{skill.command}</strong> · {skill.label}
                </span>
                {skill.description && <span className="biz-meta-tag">{skill.description}</span>}
              </button>
            ))}
          </div>
        )}

        <div className="biz-composer-row">
          <button
            type="button"
            className="biz-btn-secondary"
            disabled={busy || listening}
            onClick={() => void handleVoice()}
            aria-label="语音输入预填"
            data-testid="composer-voice-btn"
          >
            <Mic size={15} aria-hidden="true" />
          </button>
          <textarea
            ref={textareaRef}
            rows={1}
            className="biz-composer-textarea"
            value={draftInput}
            disabled={busy}
            placeholder="输入业务指令（Enter 发送，Shift+Enter 换行，输入 / 唤起快捷技能）..."
            onChange={(e) => onChange(e.target.value)}
            onKeyDown={handleKeyDown}
            onPaste={handlePaste}
            data-testid="timeline-composer-input"
          />
          {streaming ? (
            <button
              type="button"
              className="biz-btn-stop"
              onClick={onCancelRun}
              data-testid="composer-stop-btn"
            >
              <Square size={14} aria-hidden="true" />
              <span>停止</span>
            </button>
          ) : (
            <button
              type="button"
              className="biz-btn-primary"
              disabled={busy || (!draftInput.trim() && attachments.length === 0)}
              onClick={submitCurrent}
              data-testid="composer-send-btn"
            >
              <Send size={14} aria-hidden="true" />
              <span>发送</span>
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
