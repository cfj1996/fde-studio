import { useState, type FormEvent } from 'react';
import { ChevronDown, ChevronUp, MessageCircleQuestion, Mic, Send } from 'lucide-react';

export interface FollowUpReply {
  question: string;
  answer: string;
  createdAt?: string;
}

export interface H5FollowUpBarProps {
  contextLabel?: string;
  busy?: boolean;
  onAskReadOnly: (question: string) => Promise<string>;
  onVoiceTranscript?: () => Promise<string> | string;
}

export function H5FollowUpBar({
  contextLabel,
  busy = false,
  onAskReadOnly,
  onVoiceTranscript,
}: H5FollowUpBarProps) {
  const [expanded, setExpanded] = useState(false);
  const [question, setQuestion] = useState('');
  const [asking, setAsking] = useState(false);
  const [listening, setListening] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [replies, setReplies] = useState<FollowUpReply[]>([]);

  const handleAsk = async (e: FormEvent) => {
    e.preventDefault();
    const trimmed = question.trim();
    if (!trimmed || asking || busy) return;
    setAsking(true);
    setError(null);
    try {
      const answer = await onAskReadOnly(trimmed);
      setReplies((prev) => [...prev, { question: trimmed, answer, createdAt: new Date().toISOString() }]);
      setQuestion('');
    } catch (err) {
      setError(err instanceof Error ? err.message : '追问失败，请稍后重试');
    } finally {
      setAsking(false);
    }
  };

  const handleVoice = async () => {
    setError(null);
    if (onVoiceTranscript) {
      setListening(true);
      try {
        const text = await onVoiceTranscript();
        if (text) setQuestion((prev) => (prev ? `${prev} ${text}` : text));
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
      setError('当前浏览器暂不支持语音转写，请直接输入只读追问。');
      return;
    }
    setListening(true);
    const rec = new Rec();
    rec.lang = 'zh-CN';
    rec.onresult = (ev) => {
      const text = ev.results?.[0]?.[0]?.transcript?.trim() ?? '';
      if (text) setQuestion((prev) => (prev ? `${prev} ${text}` : text));
    };
    rec.onerror = () => setListening(false);
    rec.onend = () => setListening(false);
    rec.start();
  };

  return (
    <section className="h5-followup-bar" data-testid="h5-followup-bar" aria-label="轻量只读追问">
      <button
        type="button"
        className="h5-followup-toggle"
        aria-expanded={expanded}
        onClick={() => setExpanded((v) => !v)}
        data-testid="h5-followup-toggle"
      >
        <span className="h5-card-head">
          <MessageCircleQuestion size={16} aria-hidden="true" />
          <span>{contextLabel ? `只读追问 AI · ${contextLabel}` : '顺手问 AI 查辅助数据（只读，不打断审批）'}</span>
        </span>
        {expanded ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronUp size={16} aria-hidden="true" />}
      </button>

      {expanded && (
        <div className="h5-followup-body" data-testid="h5-followup-body">
          {replies.length > 0 && (
            <div className="h5-followup-replies" data-testid="h5-followup-replies">
              {replies.map((item, idx) => (
                <div key={idx} className="h5-followup-reply">
                  <div className="h5-followup-q">问：{item.question}</div>
                  <div className="h5-followup-a">{item.answer}</div>
                </div>
              ))}
            </div>
          )}

          {error && (
            <div className="h5-alert is-danger" role="alert">
              {error}
            </div>
          )}

          <form className="h5-followup-form" onSubmit={handleAsk}>
            <button
              type="button"
              className="h5-btn-secondary"
              disabled={asking || busy || listening}
              onClick={() => void handleVoice()}
              aria-label="语音转写预填"
              data-testid="h5-followup-voice-btn"
            >
              <Mic size={15} aria-hidden="true" />
            </button>
            <input
              type="text"
              className="h5-followup-input"
              placeholder="输入只读追问（如：查该商品近 7 天销量）…"
              value={question}
              disabled={asking || busy}
              onChange={(e) => setQuestion(e.target.value)}
              data-testid="h5-followup-input"
            />
            <button
              type="submit"
              className="h5-btn-primary"
              disabled={asking || busy || !question.trim()}
              data-testid="h5-followup-send-btn"
            >
              <Send size={14} aria-hidden="true" />
              <span>{asking ? '查询中' : '追问'}</span>
            </button>
          </form>
        </div>
      )}
    </section>
  );
}
