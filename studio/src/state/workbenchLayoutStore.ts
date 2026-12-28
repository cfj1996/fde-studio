import type { EditorPreset } from '../types/workbench';

export interface WorkbenchLayoutState {
  outlineOpen: boolean;
  outlineWidth: number;
  inspectorOpen: boolean;
  inspectorWidth: number;
  problemsOpen: boolean;
  problemsHeight: number;
}

const DEFAULT_LAYOUT: WorkbenchLayoutState = {
  outlineOpen: true,
  outlineWidth: 260,
  inspectorOpen: false,
  inspectorWidth: 360,
  problemsOpen: true,
  problemsHeight: 180,
};

const MIN_CENTER_WIDTH = 360;
const MIN_OUTLINE = 180;
const MAX_OUTLINE = 420;
const MIN_INSPECTOR = 260;
const MAX_INSPECTOR = 520;
const MIN_PROBLEMS = 120;
const MAX_PROBLEMS = 420;

const layoutKey = (projectId: string) => `fde.workbench.layout.v1.${projectId}`;
const EDITOR_PREF_KEY = 'fde.workbench.preferred_editor.v1';

function clamp(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.max(min, Math.min(max, Math.round(v)));
}

export function clampWorkbenchLayout(
  raw: Partial<WorkbenchLayoutState>,
  windowWidth = 1440,
): WorkbenchLayoutState {
  const safeWinW = Number.isFinite(windowWidth) && windowWidth > 0 ? windowWidth : 1440;
  let outlineOpen = typeof raw.outlineOpen === 'boolean' ? raw.outlineOpen : DEFAULT_LAYOUT.outlineOpen;
  let inspectorOpen = typeof raw.inspectorOpen === 'boolean' ? raw.inspectorOpen : DEFAULT_LAYOUT.inspectorOpen;
  const problemsOpen = typeof raw.problemsOpen === 'boolean' ? raw.problemsOpen : DEFAULT_LAYOUT.problemsOpen;

  if (safeWinW < 1280) {
    outlineOpen = false;
  }

  let outlineWidth = clamp(raw.outlineWidth ?? DEFAULT_LAYOUT.outlineWidth, MIN_OUTLINE, MAX_OUTLINE);
  let inspectorWidth = clamp(
    raw.inspectorWidth ?? DEFAULT_LAYOUT.inspectorWidth,
    MIN_INSPECTOR,
    MAX_INSPECTOR,
  );
  const problemsHeight = clamp(
    raw.problemsHeight ?? DEFAULT_LAYOUT.problemsHeight,
    MIN_PROBLEMS,
    MAX_PROBLEMS,
  );

  const usedSide = (outlineOpen ? outlineWidth : 0) + (inspectorOpen ? inspectorWidth : 0);
  const maxSide = Math.max(0, safeWinW - MIN_CENTER_WIDTH);
  if (usedSide > maxSide) {
    if (inspectorOpen && outlineOpen) {
      const ratio = maxSide / usedSide;
      outlineWidth = Math.max(MIN_OUTLINE, Math.floor(outlineWidth * ratio));
      inspectorWidth = Math.max(MIN_INSPECTOR, Math.floor(maxSide - outlineWidth));
    } else if (inspectorOpen) {
      inspectorWidth = Math.min(inspectorWidth, maxSide);
    } else if (outlineOpen) {
      outlineWidth = Math.min(outlineWidth, maxSide);
    }
    if ((outlineOpen ? outlineWidth : 0) + (inspectorOpen ? inspectorWidth : 0) > maxSide) {
      outlineOpen = false;
      if (inspectorOpen && inspectorWidth > maxSide) {
        inspectorOpen = false;
      }
    }
  }

  return { outlineOpen, outlineWidth, inspectorOpen, inspectorWidth, problemsOpen, problemsHeight };
}

export function loadWorkbenchLayout(projectId: string, windowWidth?: number): WorkbenchLayoutState {
  const winW = windowWidth ?? (typeof window !== 'undefined' && window.innerWidth > 0 ? window.innerWidth : 1440);
  try {
    const raw = typeof localStorage !== 'undefined' ? localStorage.getItem(layoutKey(projectId)) : null;
    if (!raw) return clampWorkbenchLayout(DEFAULT_LAYOUT, winW);
    const parsed = JSON.parse(raw) as Partial<WorkbenchLayoutState>;
    if (!parsed || typeof parsed !== 'object') return clampWorkbenchLayout(DEFAULT_LAYOUT, winW);
    return clampWorkbenchLayout(parsed, winW);
  } catch {
    return clampWorkbenchLayout(DEFAULT_LAYOUT, winW);
  }
}

export function saveWorkbenchLayout(projectId: string, state: WorkbenchLayoutState): void {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(layoutKey(projectId), JSON.stringify(state));
    }
  } catch {
    // ignore storage quota errors
  }
}

export function loadPreferredEditor(): EditorPreset {
  try {
    const v = typeof localStorage !== 'undefined' ? localStorage.getItem(EDITOR_PREF_KEY) : null;
    if (v === 'vscode' || v === 'cursor' || v === 'jetbrains' || v === 'system') return v;
  } catch {
    // ignore
  }
  return 'vscode';
}

export function savePreferredEditor(editor: EditorPreset): void {
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(EDITOR_PREF_KEY, editor);
    }
  } catch {
    // ignore
  }
}
