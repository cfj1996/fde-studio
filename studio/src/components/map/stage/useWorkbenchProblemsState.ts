import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  EditorPreset,
  JumpSection,
  LightingCheckCode,
  OutlineChildItem,
  ProblemsPageResult,
} from '../../../types/workbench';
import type { StudioEngineBridge } from '../../../ipc/studioEngineBridge';
import type { ProblemsPanelTab } from '../workbench/ProblemsPanel';
import { loadPreferredEditor, savePreferredEditor } from '../../../state/workbenchLayoutStore';

export function useWorkbenchProblemsState(params: {
  packDir: string;
  engineBridge: StudioEngineBridge;
  refreshViewport: () => Promise<unknown>;
}) {
  const { packDir, engineBridge, refreshViewport } = params;
  const [problemsTab, setProblemsTab] = useState<ProblemsPanelTab>('config_missing');
  const [problemPage, setProblemPage] = useState<ProblemsPageResult | null>(null);
  const [problemsLoading, setProblemsLoading] = useState(false);
  const [problemDomainFilter, setProblemDomainFilter] = useState('');
  const [problemCodeFilter, setProblemCodeFilter] = useState<LightingCheckCode | ''>('');
  const [rootDomains, setRootDomains] = useState<Array<{ id: string; title: string }>>([]);
  const [outlineRefreshToken, setOutlineRefreshToken] = useState(0);
  const [inspectorFocusSection, setInspectorFocusSection] = useState<JumpSection | null>(null);
  const [inspectorFocusReqId, setInspectorFocusReqId] = useState(0);
  const [simulatedPassedInSession, setSimulatedPassedInSession] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [preferredEditor, setPreferredEditorState] = useState<EditorPreset>(() => loadPreferredEditor());
  const [toastMessage, setToastMessage] = useState<string | null>(null);
  const problemReqSeqRef = useRef(0);

  const showToast = useCallback((msg: string) => {
    setToastMessage(msg);
    window.setTimeout(() => {
      setToastMessage((cur) => (cur === msg ? null : cur));
    }, 2600);
  }, []);

  const setPreferredEditor = useCallback((ed: EditorPreset) => {
    setPreferredEditorState(ed);
    savePreferredEditor(ed);
  }, []);

  const problemPageRef = useRef(problemPage);
  problemPageRef.current = problemPage;

  const refreshProblems = useCallback(
    async (cursor?: string, append = false) => {
      if (problemsTab === 'proposals' && !append && problemPageRef.current !== null) return;
      const tab = problemsTab === 'proposals' ? 'config_missing' : problemsTab;
      const seq = ++problemReqSeqRef.current;
      if (!append) {
        setProblemPage((prev) => (prev ? { ...prev, items: [] } : null));
      }
      setProblemsLoading(true);
      try {
        const res = await engineBridge.mapListProblems({
          packDir,
          tab,
          code: problemCodeFilter || undefined,
          domainId: problemDomainFilter || undefined,
          cursor,
          limit: 200,
        });
        if (seq !== problemReqSeqRef.current) return;
        setProblemPage((prev) =>
          append && prev ? { ...res, items: [...prev.items, ...res.items] } : res,
        );
      } catch {
        if (seq === problemReqSeqRef.current && !append) {
          setProblemPage(null);
        }
      } finally {
        if (seq === problemReqSeqRef.current) setProblemsLoading(false);
      }
    },
    [engineBridge, packDir, problemsTab, problemCodeFilter, problemDomainFilter],
  );

  useEffect(() => {
    void refreshProblems();
  }, [refreshProblems]);

  const bumpWorkbenchData = useCallback(async () => {
    await refreshViewport();
    await refreshProblems();
    setOutlineRefreshToken((t) => t + 1);
  }, [refreshViewport, refreshProblems]);

  const handleBatchMarkReviewed = useCallback(
    async (nodeIds: string[]) => {
      if (nodeIds.length === 0) return;
      await engineBridge.mapBatchMarkReviewed({ packDir, nodeIds });
      await bumpWorkbenchData();
    },
    [engineBridge, packDir, bumpWorkbenchData],
  );

  const loadOutlineChildren = useCallback(
    async (parentId: string | null): Promise<OutlineChildItem[]> => {
      const res = await engineBridge.mapListChildren({ packDir, parentId });
      if (parentId === null) {
        setRootDomains(res.items.map((d) => ({ id: d.nodeId, title: d.title })));
      }
      return res.items;
    },
    [engineBridge, packDir],
  );

  useEffect(() => {
    void loadOutlineChildren(null);
  }, [loadOutlineChildren, outlineRefreshToken]);

  const focusInspector = useCallback((section: JumpSection) => {
    setInspectorFocusSection(section);
    setInspectorFocusReqId((n) => n + 1);
  }, []);

  const handleOpenInEditor = useCallback(
    async (req: { sourceId?: string; filePath: string; line?: number }) => {
      try {
        const res = await engineBridge.openInEditor({
          packDir,
          sourceId: req.sourceId,
          filePath: req.filePath,
          line: req.line,
          editor: preferredEditor,
        });
        if (!res.opened && res.fallback === 'copied_to_clipboard') {
          const text = res.resolvedPath || `${req.filePath}${req.line ? `:${req.line}` : ''}`;
          try {
            await navigator.clipboard?.writeText(text);
          } catch {
            // clipboard may be unavailable in headless test
          }
          showToast(`已复制路径：${text}`);
        }
      } catch (err) {
        showToast(err instanceof Error ? err.message : String(err));
      }
    },
    [engineBridge, packDir, preferredEditor, showToast],
  );

  return {
    problemsTab, setProblemsTab,
    problemPage, problemsLoading,
    problemDomainFilter, setProblemDomainFilter,
    problemCodeFilter, setProblemCodeFilter,
    rootDomains,
    outlineRefreshToken, bumpWorkbenchData,
    inspectorFocusSection, inspectorFocusReqId, focusInspector,
    simulatedPassedInSession, setSimulatedPassedInSession,
    settingsOpen, setSettingsOpen,
    preferredEditor, setPreferredEditor,
    toastMessage, showToast,
    refreshProblems, handleBatchMarkReviewed, loadOutlineChildren, handleOpenInEditor,
  };
}
