import { useCallback, useEffect, useRef, useState } from 'react';
import type { A2UIForm, DraftRowPatch } from '../types';

export interface UseDraftPatchQueueOptions {
  form: A2UIForm;
  debounceMs?: number;
  onPatch: (
    expectedRevision: number,
    sectionAspect: string,
    values: Record<string, unknown>,
  ) => Promise<number | void> | number | void;
  onPatchRows?: (
    expectedRevision: number,
    patches: DraftRowPatch[],
  ) => Promise<number | void> | number | void;
}

export interface DraftPatchQueueState {
  getValue: (aspect: string, fieldName: string, fallback: unknown) => unknown;
  getSectionValues: (aspect: string) => Record<string, unknown>;
  enqueueFieldChange: (aspect: string, fieldName: string, value: unknown, immediate?: boolean) => void;
  enqueueRowPatch: (patch: DraftRowPatch) => void;
  flushNow: () => Promise<void>;
  syncing: boolean;
  syncError: string | null;
  pendingCount: number;
}

function buildInitialMap(form: A2UIForm): Record<string, Record<string, unknown>> {
  const out: Record<string, Record<string, unknown>> = {};
  for (const sec of form.sections) {
    const map: Record<string, unknown> = {};
    for (const f of sec.fields) {
      map[f.name] = f.value;
    }
    out[sec.aspect] = map;
  }
  return out;
}

/**
 * Local-buffer + debounced single-flight serial PATCH queue.
 * Guarantees at most 1 in-flight PATCH per draft and chains the latest revision,
 * eliminating 409 draft_revision_conflict storms during rapid typing or editing.
 */
export function useDraftPatchQueue({
  form,
  debounceMs = 350,
  onPatch,
  onPatchRows,
}: UseDraftPatchQueueOptions): DraftPatchQueueState {
  const [localValues, setLocalValues] = useState<Record<string, Record<string, unknown>>>(() =>
    buildInitialMap(form),
  );
  const [syncing, setSyncing] = useState(false);
  const [syncError, setSyncError] = useState<string | null>(null);
  const [pendingCount, setPendingCount] = useState(0);

  const revisionRef = useRef<number>(form.revision);
  const draftIdRef = useRef<string>(form.draft_id);
  const pendingFieldsRef = useRef<Map<string, Record<string, unknown>>>(new Map());
  const pendingRowsRef = useRef<DraftRowPatch[]>([]);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const inFlightRef = useRef<Promise<void> | null>(null);
  const onPatchRef = useRef(onPatch);
  const onPatchRowsRef = useRef(onPatchRows);
  onPatchRef.current = onPatch;
  onPatchRowsRef.current = onPatchRows;

  // Sync authoritative server values while preserving any unsent local edits.
  useEffect(() => {
    const draftChanged = draftIdRef.current !== form.draft_id;
    draftIdRef.current = form.draft_id;
    revisionRef.current = form.revision;
    if (draftChanged) {
      pendingFieldsRef.current.clear();
      pendingRowsRef.current = [];
      if (timerRef.current) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      setPendingCount(0);
      setSyncError(null);
      setLocalValues(buildInitialMap(form));
      return;
    }
    setLocalValues((prev) => {
      const next = buildInitialMap(form);
      for (const [aspect, dirty] of pendingFieldsRef.current.entries()) {
        next[aspect] = { ...(next[aspect] ?? {}), ...dirty };
      }
      // Preserve untouched object references where identical
      return { ...prev, ...next };
    });
  }, [form]);

  const recalcPending = useCallback(() => {
    let count = pendingRowsRef.current.length;
    for (const map of pendingFieldsRef.current.values()) {
      count += Object.keys(map).length;
    }
    setPendingCount(count);
  }, []);

  const drainLoop = useCallback(async () => {
    if (inFlightRef.current) {
      await inFlightRef.current;
      return;
    }
    const run = (async () => {
      setSyncing(true);
      setSyncError(null);
      try {
        while (pendingFieldsRef.current.size > 0 || pendingRowsRef.current.length > 0) {
          if (pendingFieldsRef.current.size > 0) {
            const firstEntry = pendingFieldsRef.current.entries().next().value as
              | [string, Record<string, unknown>]
              | undefined;
            if (firstEntry) {
              const [aspect, values] = firstEntry;
              pendingFieldsRef.current.delete(aspect);
              recalcPending();
              const nextRev = await onPatchRef.current(revisionRef.current, aspect, values);
              if (typeof nextRev === 'number' && Number.isFinite(nextRev)) {
                revisionRef.current = nextRev;
              }
            }
          }
          if (pendingRowsRef.current.length > 0 && onPatchRowsRef.current) {
            const batch = pendingRowsRef.current.splice(0, pendingRowsRef.current.length);
            recalcPending();
            const nextRev = await onPatchRowsRef.current(revisionRef.current, batch);
            if (typeof nextRev === 'number' && Number.isFinite(nextRev)) {
              revisionRef.current = nextRev;
            }
          } else if (pendingRowsRef.current.length > 0) {
            pendingRowsRef.current = [];
            recalcPending();
          }
        }
      } catch (err) {
        setSyncError(err instanceof Error ? err.message : '同步草稿失败');
        throw err;
      } finally {
        setSyncing(false);
        inFlightRef.current = null;
      }
    })();
    inFlightRef.current = run;
    await run;
  }, [recalcPending]);

  const flushNow = useCallback(async () => {
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (inFlightRef.current) {
      await inFlightRef.current;
    }
    if (pendingFieldsRef.current.size > 0 || pendingRowsRef.current.length > 0) {
      await drainLoop();
    }
  }, [drainLoop]);

  const scheduleDrain = useCallback(
    (immediate: boolean) => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
      if (immediate || debounceMs <= 0) {
        void drainLoop().catch(() => {});
        return;
      }
      timerRef.current = setTimeout(() => {
        timerRef.current = null;
        void drainLoop().catch(() => {});
      }, debounceMs);
    },
    [debounceMs, drainLoop],
  );

  useEffect(() => {
    return () => {
      if (timerRef.current) {
        clearTimeout(timerRef.current);
      }
    };
  }, []);

  const enqueueFieldChange = useCallback(
    (aspect: string, fieldName: string, value: unknown, immediate = false) => {
      setLocalValues((prev) => ({
        ...prev,
        [aspect]: { ...(prev[aspect] ?? {}), [fieldName]: value },
      }));
      const bucket = pendingFieldsRef.current.get(aspect) ?? {};
      bucket[fieldName] = value;
      pendingFieldsRef.current.set(aspect, bucket);
      recalcPending();
      scheduleDrain(immediate);
    },
    [recalcPending, scheduleDrain],
  );

  const enqueueRowPatch = useCallback(
    (patch: DraftRowPatch) => {
      pendingRowsRef.current.push(patch);
      recalcPending();
      scheduleDrain(true);
    },
    [recalcPending, scheduleDrain],
  );

  const getValue = useCallback(
    (aspect: string, fieldName: string, fallback: unknown): unknown => {
      const sec = localValues[aspect];
      if (sec && Object.prototype.hasOwnProperty.call(sec, fieldName)) {
        return sec[fieldName];
      }
      return fallback;
    },
    [localValues],
  );

  const getSectionValues = useCallback(
    (aspect: string): Record<string, unknown> => localValues[aspect] ?? {},
    [localValues],
  );

  return {
    getValue,
    getSectionValues,
    enqueueFieldChange,
    enqueueRowPatch,
    flushNow,
    syncing,
    syncError,
    pendingCount,
  };
}
