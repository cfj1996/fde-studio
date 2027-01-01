import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  A2UIForm,
  A2UIView,
  EmployeeTimelineState,
  StartRunRequest,
  TimelineClient,
  TimelineMessage,
} from '@fde/a2ui-kit';
import type { ToolProgressStep } from '../components/biz/LiveRunStatusBar';

export interface UseTimelineSseRunOptions {
  timelineClient: TimelineClient;
  onTimelineUpdate: (updater: (prev: EmployeeTimelineState | null) => EmployeeTimelineState | null) => void;
  onAppendMessage: (msg: TimelineMessage) => void;
  onArtifactView: (view: A2UIView) => void;
  onFormOpened: () => void;
  onStreamFinished: () => void;
  onError: (err: unknown) => Promise<void> | void;
  onAlert: (msg: string | null) => void;
}

export function useTimelineSseRun({
  timelineClient,
  onTimelineUpdate,
  onAppendMessage,
  onArtifactView,
  onFormOpened,
  onStreamFinished,
  onError,
  onAlert,
}: UseTimelineSseRunOptions) {
  const [activeRunId, setActiveRunId] = useState<string | null>(null);
  const [thinkingText, setThinkingText] = useState('');
  const [toolSteps, setToolSteps] = useState<ToolProgressStep[]>([]);
  const [cancelingRun, setCancelingRun] = useState(false);
  const streamAbortRef = useRef<AbortController | null>(null);
  const lastEventIdRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    return () => {
      streamAbortRef.current?.abort();
    };
  }, []);

  const executeRun = useCallback(
    async (req: StartRunRequest) => {
      setThinkingText('');
      setToolSteps([]);
      try {
        const started = await timelineClient.startRun(req);
        setActiveRunId(started.run_id);
        lastEventIdRef.current = undefined;
        const ac = new AbortController();
        streamAbortRef.current = ac;

        await timelineClient.subscribeRunStream(
          started.run_id,
          undefined,
          {
            onEvent: (ev) => {
              if (ev.id) lastEventIdRef.current = ev.id;
            },
            onThinking: (ev) => {
              const delta = typeof ev.data.delta === 'string' ? ev.data.delta : '';
              if (delta) setThinkingText((prev) => (prev ? `${prev}${delta}` : delta));
            },
            onToolProgress: (ev) => {
              const step: ToolProgressStep = {
                step: String(ev.data.step ?? ev.id ?? 'step'),
                label: String(ev.data.label ?? ev.data.op_id ?? '调用业务能力'),
                packId: typeof ev.data.pack_id === 'string' ? ev.data.pack_id : undefined,
                opId: typeof ev.data.op_id === 'string' ? ev.data.op_id : undefined,
                status: String(ev.data.status ?? 'running'),
              };
              setToolSteps((prev) => {
                const idx = prev.findIndex((s) => s.step === step.step);
                if (idx >= 0) {
                  const next = [...prev];
                  next[idx] = step;
                  return next;
                }
                return [...prev, step];
              });
            },
            onA2UIPatch: (ev) => {
              const form = ev.data.a2ui_form as A2UIForm | undefined;
              const view = ev.data.a2ui_view as A2UIView | undefined;
              if (form) {
                onTimelineUpdate((prev) => (prev ? { ...prev, a2ui_form: form } : prev));
                onFormOpened();
              }
              if (view) onArtifactView(view);
            },
            onFinal: (ev) => {
              const finalTimeline = ev.data.timeline as EmployeeTimelineState | undefined;
              const finalMsg = ev.data.message as TimelineMessage | undefined;
              if (finalTimeline) onTimelineUpdate(() => finalTimeline);
              if (finalMsg) onAppendMessage(finalMsg);
              onStreamFinished();
            },
            onError: (ev) => {
              const msg = typeof ev.data.message === 'string' ? ev.data.message : '流式执行异常';
              onAlert(msg);
            },
          },
          ac.signal,
        );
      } catch (err) {
        if (!(err instanceof DOMException && err.name === 'AbortError')) {
          await onError(err);
        }
      } finally {
        setActiveRunId(null);
        setThinkingText('');
        setToolSteps([]);
        setCancelingRun(false);
      }
    },
    [
      onAlert,
      onAppendMessage,
      onArtifactView,
      onError,
      onFormOpened,
      onStreamFinished,
      onTimelineUpdate,
      timelineClient,
    ],
  );

  const cancelRun = useCallback(async () => {
    if (!activeRunId) return;
    setCancelingRun(true);
    try {
      await timelineClient.cancelRun(activeRunId);
      streamAbortRef.current?.abort();
    } catch (err) {
      await onError(err);
    } finally {
      setCancelingRun(false);
    }
  }, [activeRunId, onError, timelineClient]);

  return {
    activeRunId,
    thinkingText,
    toolSteps,
    cancelingRun,
    executeRun,
    cancelRun,
  };
}
