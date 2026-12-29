import React, { useEffect, useMemo, useState } from 'react';
import {
  clampWorkbenchLayout,
  type WorkbenchLayoutState,
} from '../../../state/workbenchLayoutStore';

export interface WorkbenchMapLayoutProps {
  layout: WorkbenchLayoutState;
  onChangeLayout: (updater: (prev: WorkbenchLayoutState) => WorkbenchLayoutState) => void;
  topBar: React.ReactNode;
  leftPane: React.ReactNode;
  centerPane: React.ReactNode;
  /** Default evidence-driven CapabilityWorkbench + LiveVerifyRunner pane (Spec Kit 006/008). */
  workbenchPane?: React.ReactNode;
  defaultCenterMode?: 'workbench' | 'canvas';
  centerMode?: 'workbench' | 'canvas';
  onChangeCenterMode?: (mode: 'workbench' | 'canvas') => void;
  splitRightPane?: React.ReactNode;
  rightPane: React.ReactNode;
  bottomPane: React.ReactNode;
  hasCommandPaletteOpen: boolean;
  hasSplitEditorOpen: boolean;
  hasSelection: boolean;
  onOpenCommandPalette: () => void;
  onCloseCommandPalette: () => void;
  onCloseSplitEditor: () => void;
  onClearSelection: () => void;
  onFitViewport: () => void;
  onSimulateSelected: () => void;
}

function isEditable(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  return (
    el.tagName === 'INPUT' ||
    el.tagName === 'TEXTAREA' ||
    el.tagName === 'SELECT' ||
    el.isContentEditable
  );
}

export const WorkbenchMapLayout: React.FC<WorkbenchMapLayoutProps> = ({
  layout,
  onChangeLayout,
  topBar,
  leftPane,
  centerPane,
  workbenchPane,
  defaultCenterMode = 'workbench',
  centerMode: controlledCenterMode,
  onChangeCenterMode,
  splitRightPane,
  rightPane,
  bottomPane,
  hasCommandPaletteOpen,
  hasSplitEditorOpen,
  hasSelection,
  onOpenCommandPalette,
  onCloseCommandPalette,
  onCloseSplitEditor,
  onClearSelection,
  onFitViewport,
  onSimulateSelected,
}) => {
  const [uncontrolledCenterMode, setUncontrolledCenterMode] = useState<'workbench' | 'canvas'>(
    workbenchPane ? defaultCenterMode : 'canvas',
  );
  const centerMode = controlledCenterMode ?? uncontrolledCenterMode;
  const setCenterMode = (next: 'workbench' | 'canvas') => {
    setUncontrolledCenterMode(next);
    onChangeCenterMode?.(next);
  };
  const [splitRatio, setSplitRatio] = useState(0.45);
  const [windowWidth, setWindowWidth] = useState(() =>
    typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440,
  );
  useEffect(() => {
    const onResize = () => {
      if (window.innerWidth > 0) setWindowWidth(window.innerWidth);
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  const isNarrow = windowWidth < 1280;
  const effLayout = useMemo(() => clampWorkbenchLayout(layout, windowWidth), [layout, windowWidth]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      const mod = e.metaKey || e.ctrlKey;

      if (mod && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        onOpenCommandPalette();
        return;
      }
      if (mod && e.altKey && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        onChangeLayout((p) => ({ ...p, inspectorOpen: !p.inspectorOpen }));
        return;
      }
      if (mod && !e.altKey && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        onChangeLayout((p) => ({ ...p, outlineOpen: !p.outlineOpen }));
        return;
      }
      if (mod && e.key.toLowerCase() === 'j') {
        e.preventDefault();
        onChangeLayout((p) => ({ ...p, problemsOpen: !p.problemsOpen }));
        return;
      }
      if (e.key === 'Escape') {
        if (hasCommandPaletteOpen) {
          onCloseCommandPalette();
        } else if (hasSplitEditorOpen) {
          onCloseSplitEditor();
        } else if (hasSelection) {
          onClearSelection();
        }
        return;
      }
      if (isEditable(e.target)) return;
      if (!mod && !e.altKey && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        onFitViewport();
        return;
      }
      if (mod && e.key === 'Enter' && hasSelection) {
        const insideProblems =
          e.target instanceof HTMLElement && e.target.closest('[data-testid="problems-panel"]');
        if (!insideProblems) {
          e.preventDefault();
          onSimulateSelected();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    onChangeLayout,
    onOpenCommandPalette,
    onCloseCommandPalette,
    onCloseSplitEditor,
    onClearSelection,
    onFitViewport,
    onSimulateSelected,
    hasCommandPaletteOpen,
    hasSplitEditorOpen,
    hasSelection,
  ]);

  const startResize = (axis: 'outline' | 'inspector' | 'problems' | 'split', startClient: number) => {
    const startVal =
      axis === 'outline'
        ? layout.outlineWidth
        : axis === 'inspector'
          ? layout.inspectorWidth
          : axis === 'problems'
            ? layout.problemsHeight
            : splitRatio;

    const onMove = (ev: PointerEvent) => {
      if (axis === 'outline') {
        const next = Math.max(180, Math.min(420, startVal + (ev.clientX - startClient)));
        onChangeLayout((p) => ({ ...p, outlineWidth: next }));
      } else if (axis === 'inspector') {
        const next = Math.max(260, Math.min(520, startVal - (ev.clientX - startClient)));
        onChangeLayout((p) => ({ ...p, inspectorWidth: next }));
      } else if (axis === 'problems') {
        const next = Math.max(120, Math.min(420, startVal - (ev.clientY - startClient)));
        onChangeLayout((p) => ({ ...p, problemsHeight: next }));
      } else {
        const delta = (ev.clientX - startClient) / Math.max(600, window.innerWidth || 1280);
        setSplitRatio(Math.max(0.25, Math.min(0.75, startVal + delta)));
      }
    };
    const onUp = () => {
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
    };
    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
  };

  const isWorkbenchActive = Boolean(workbenchPane && centerMode === 'workbench');

  return (
    <div
      data-testid="fullscreen-map-stage"
      style={{
        display: 'flex',
        flexDirection: 'column',
        width: '100vw',
        height: '100vh',
        overflow: 'hidden',
        background: '#f8fafc',
      }}
    >
      {!isWorkbenchActive && topBar}

      <div style={{ flex: 1, minHeight: 0, display: 'flex', overflow: 'hidden' }}>
        {!isWorkbenchActive && effLayout.outlineOpen && (
          <>
            {leftPane}
            <div
              role="separator"
              aria-orientation="vertical"
              onPointerDown={(e) => startResize('outline', e.clientX)}
              style={{ width: 4, cursor: 'col-resize', background: 'transparent', flexShrink: 0 }}
            />
          </>
        )}

        <div style={{ flex: 1, minWidth: 320, height: '100%', display: 'flex', position: 'relative', overflow: 'hidden' }}>
          {(!splitRightPane || !isNarrow) && (
            <div
              data-testid="workbench-center-canvas-slot"
              style={{
                flex: splitRightPane ? `0 0 ${Math.round(splitRatio * 100)}%` : 1,
                minWidth: 0,
                height: '100%',
                display: 'flex',
                flexDirection: 'column',
                position: 'relative',
                overflow: 'hidden',
              }}
            >
              {workbenchPane && !isWorkbenchActive && (
                <div
                  data-testid="workbench-center-mode-bar"
                  style={{
                    display: 'flex',
                    gap: 8,
                    padding: '6px 12px',
                    borderBottom: '1px solid #e2e8f0',
                    background: '#ffffff',
                  }}
                >
                  <button
                    type="button"
                    data-testid="center-mode-workbench-btn"
                    className={centerMode === 'workbench' ? 'btn-sm' : 'btn-secondary btn-sm'}
                    onClick={() => setCenterMode('workbench')}
                  >
                    能力工作台
                  </button>
                  <button
                    type="button"
                    data-testid="center-mode-canvas-btn"
                    className={centerMode === 'canvas' ? 'btn-sm' : 'btn-secondary btn-sm'}
                    onClick={() => setCenterMode('canvas')}
                  >
                    高维对象血缘画布
                  </button>
                </div>
              )}
              {isWorkbenchActive ? (
                <div style={{ flex: 1, minHeight: 0, overflow: 'hidden' }}>{workbenchPane}</div>
              ) : (
                centerPane
              )}
            </div>
          )}

          {splitRightPane && !isNarrow && (
            <div
              role="separator"
              aria-orientation="vertical"
              data-testid="split-editor-divider"
              onPointerDown={(e) => startResize('split', e.clientX)}
              style={{ width: 5, cursor: 'col-resize', background: '#cbd5e1', flexShrink: 0 }}
            />
          )}

          {splitRightPane && (
            <div
              data-testid="l3-split-editor"
              style={{
                flex: 1,
                minWidth: 0,
                height: '100%',
                overflowY: 'auto',
                background: '#ffffff',
                padding: '14px 18px',
                borderLeft: isNarrow ? 'none' : '1px solid #cbd5e1',
              }}
            >
              {splitRightPane}
            </div>
          )}
        </div>

        {!isWorkbenchActive && effLayout.inspectorOpen && rightPane && (
          <>
            <div
              role="separator"
              aria-orientation="vertical"
              onPointerDown={(e) => startResize('inspector', e.clientX)}
              style={{ width: 4, cursor: 'col-resize', background: 'transparent', flexShrink: 0 }}
            />
            {rightPane}
          </>
        )}
      </div>

      {!isWorkbenchActive && effLayout.problemsOpen && (
        <>
          <div
            role="separator"
            aria-orientation="horizontal"
            onPointerDown={(e) => startResize('problems', e.clientY)}
            style={{ height: 4, cursor: 'row-resize', background: 'transparent', flexShrink: 0 }}
          />
          {bottomPane}
        </>
      )}
    </div>
  );
};
