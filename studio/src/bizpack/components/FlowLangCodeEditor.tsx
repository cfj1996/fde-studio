import { useEffect, useRef } from 'react';
import { autocompletion, completionKeymap, type Completion, type CompletionContext } from '@codemirror/autocomplete';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { defaultHighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language';
import { lintGutter, setDiagnostics, type Diagnostic as CmDiagnostic } from '@codemirror/lint';
import { EditorState } from '@codemirror/state';
import { EditorView, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers } from '@codemirror/view';
import type { FlowLangCompletionItem, FlowLangDiagnostic, FlowLangFileKind } from '../flowLangTypes';

const FLOWLANG_KEYWORDS = new Set([
  'connector', 'endpoint', 'type', 'protocol', 'effect', 'method', 'path',
  'input', 'inputs', 'output', 'body', 'pagination', 'envelope',
  'import', 'from', 'fn', 'flow', 'fetch', 'use', 'parallel', 'let', 'view',
  'rules', 'return', 'commit', 'with', 'when', 'on_error', 'paginate',
  'for_each_batch', 'transform', 'where', 'attach', 'attach_many', 'on',
  'as', 'derive', 'select', 'omit', 'distinct', 'by', 'sort', 'asc', 'desc',
  'take', 'skip', 'group_by', 'flatten', 'window', 'in',
]);

const FLOWLANG_TYPES = new Set([
  'string', 'int', 'decimal', 'bool', 'list', 'map', 'any',
  'read', 'write', 'destructive', 'GET', 'POST', 'PUT', 'PATCH', 'DELETE',
]);

const FLOWLANG_ATOMS = new Set(['true', 'false', 'null']);

const flowLangStreamLanguage = StreamLanguage.define({
  token(stream) {
    if (stream.eatSpace()) return null;
    if (stream.match('///')) {
      stream.skipToEnd();
      return 'docComment';
    }
    if (stream.match('//')) {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.match(/"(?:[^"\\]|\\.)*"/) || stream.match(/'(?:[^'\\]|\\.)*'/)) {
      return 'string';
    }
    if (stream.match(/@[a-zA-Z_][a-zA-Z0-9_]*/)) {
      return 'meta';
    }
    if (stream.match(/\b(?:env|apis|input)\.[a-zA-Z0-9_.]+/)) {
      return 'variableName.special';
    }
    if (stream.match(/\b\d+(?:\.\d+)?\b/)) {
      return 'number';
    }
    if (stream.match(/^(?:->|=>|==|!=|<=|>=|&&|\|\||[+\-*/%<>=!?:.,{}()[\]])/)) {
      return 'operator';
    }
    if (stream.match(/[a-zA-Z_][a-zA-Z0-9_]*/)) {
      const word = stream.current();
      if (FLOWLANG_KEYWORDS.has(word)) return 'keyword';
      if (FLOWLANG_TYPES.has(word)) return 'typeName';
      if (FLOWLANG_ATOMS.has(word)) return 'atom';
      if (/^[A-Z]/.test(word)) return 'typeName';
      return 'variableName';
    }
    stream.next();
    return null;
  },
});

const studioCodeMirrorTheme = EditorView.theme({
  '&': {
    backgroundColor: 'var(--surface)',
    color: 'var(--text)',
    border: '1px solid var(--border-strong)',
    borderRadius: 'var(--radius, 8px)',
    fontFamily: 'var(--font-mono, monospace)',
    fontSize: '12.5px',
    height: '100%',
    minHeight: '340px',
    overflow: 'hidden',
  },
  '&.cm-focused': {
    outline: '2px solid var(--accent-ring, rgba(37,99,235,0.2))',
    borderColor: 'var(--accent)',
  },
  '.cm-scroller': {
    fontFamily: 'var(--font-mono, monospace)',
    lineHeight: '1.6',
    overflow: 'auto',
  },
  '.cm-content': {
    padding: '8px 0',
    caretColor: 'var(--accent)',
  },
  '.cm-gutters': {
    backgroundColor: 'var(--surface-alt)',
    color: 'var(--muted)',
    borderRight: '1px solid var(--border)',
  },
  '.cm-activeLine': {
    backgroundColor: 'var(--accent-soft)',
  },
  '.cm-activeLineGutter': {
    backgroundColor: 'var(--accent-soft)',
    color: 'var(--text)',
  },
  '.cm-tooltip': {
    backgroundColor: 'var(--surface)',
    color: 'var(--text)',
    border: '1px solid var(--border-strong)',
    borderRadius: '6px',
  },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': {
    backgroundColor: 'var(--accent-soft)',
    color: 'var(--text)',
  },
});

function mapCompletionKind(kind: string): Completion['type'] {
  switch (kind) {
    case 'endpoint': return 'method';
    case 'type': return 'type';
    case 'connector':
    case 'module':
      return 'namespace';
    case 'env': return 'constant';
    case 'function': return 'function';
    case 'variable': return 'variable';
    default: return 'keyword';
  }
}

function toCodeMirrorDiagnostics(doc: EditorState['doc'], list: FlowLangDiagnostic[]): CmDiagnostic[] {
  if (doc.lines === 0) return [];
  return list.map((d) => {
    const lineNum = Math.max(1, Math.min(doc.lines, d.span?.line ?? 1));
    const line = doc.line(lineNum);
    const colOffset = Math.max(0, (d.span?.col ?? 1) - 1);
    const from = Math.min(line.to, line.from + colOffset);
    const to = Math.min(line.to, Math.max(from + 1, line.to));
    return {
      from,
      to,
      severity: d.severity === 'warning' ? 'warning' : 'error',
      message: `[${d.code}] ${d.message}${d.help ? ` (${d.help})` : ''}`,
    };
  });
}

function ensureJsdomMeasurementPolyfill(): void {
  if (typeof Range === 'undefined') return;
  if (typeof Range.prototype.getClientRects !== 'function') {
    Range.prototype.getClientRects = (() => ({
      length: 0,
      item: () => null,
      [Symbol.iterator]: function* () {},
    })) as unknown as Range['getClientRects'];
  }
  if (typeof Range.prototype.getBoundingClientRect !== 'function') {
    Range.prototype.getBoundingClientRect = () => new DOMRect(0, 0, 0, 0);
  }
}

export interface FlowLangCodeEditorProps {
  kind?: FlowLangFileKind;
  value: string;
  onChange: (next: string) => void;
  ariaLabel: string;
  testId?: string;
  diagnostics?: FlowLangDiagnostic[];
  onSave?: () => void;
  onRequestCompletions?: (prefix: string, line: number, col: number) => Promise<FlowLangCompletionItem[]>;
}

export function FlowLangCodeEditor({
  kind = 'flow',
  value,
  onChange,
  ariaLabel,
  testId,
  diagnostics = [],
  onSave,
  onRequestCompletions,
}: FlowLangCodeEditorProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const viewRef = useRef<EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  const onSaveRef = useRef(onSave);
  const onCompleteRef = useRef(onRequestCompletions);

  onChangeRef.current = onChange;
  onSaveRef.current = onSave;
  onCompleteRef.current = onRequestCompletions;

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    ensureJsdomMeasurementPolyfill();

    const completionSource = async (ctx: CompletionContext) => {
      const fn = onCompleteRef.current;
      if (!fn) return null;
      const posLine = ctx.state.doc.lineAt(ctx.pos);
      const col = ctx.pos - posLine.from + 1;
      const beforeCursor = posLine.text.slice(0, col - 1);
      const importMatch = beforeCursor.match(/^\s*import\b.*\bfrom\s+"([^"]*)$/);
      if (importMatch) {
        const typed = importMatch[1];
        const items = await fn(typed, posLine.number, col).catch(() => []);
        if (items.length === 0) return null;
        return {
          from: ctx.pos - typed.length,
          validFor: /^[a-zA-Z0-9_@./-]*$/,
          options: items.map((it): Completion => ({
            label: it.label,
            type: mapCompletionKind(it.kind),
            detail: it.detail,
            apply: it.insert_text || it.label,
          })),
        };
      }
      const word = ctx.matchBefore(/[a-zA-Z0-9_.]+/);
      if (!word && !ctx.explicit) return null;
      const items = await fn(word?.text ?? '', posLine.number, col).catch(() => []);
      if (items.length === 0) return null;
      return {
        from: word ? word.from : ctx.pos,
        validFor: /^[a-zA-Z0-9_.]*$/,
        options: items.map((it): Completion => ({
          label: it.label,
          type: mapCompletionKind(it.kind),
          detail: it.detail,
          apply: it.insert_text || it.label,
        })),
      };
    };

    const state = EditorState.create({
      doc: value,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightActiveLine(),
        history(),
        lintGutter(),
        flowLangStreamLanguage,
        syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
        studioCodeMirrorTheme,
        autocompletion({ override: [completionSource], activateOnTyping: true }),
        keymap.of([
          {
            key: 'Mod-s',
            preventDefault: true,
            run: () => {
              onSaveRef.current?.();
              return true;
            },
          },
          ...completionKeymap,
          ...defaultKeymap,
          ...historyKeymap,
          indentWithTab,
        ]),
        EditorView.contentAttributes.of({ 'aria-label': ariaLabel, spellcheck: 'false' }),
        EditorView.updateListener.of((update) => {
          if (update.docChanged) {
            onChangeRef.current(update.state.doc.toString());
          }
        }),
      ],
    });

    const view = new EditorView({ state, parent: host });
    viewRef.current = view;
    return () => {
      view.destroy();
      viewRef.current = null;
    };
  }, [ariaLabel]);

  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    const current = view.state.doc.toString();
    if (current !== value) {
      view.dispatch({ changes: { from: 0, to: current.length, insert: value } });
    }
  }, [value]);

  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    const cmDiags = toCodeMirrorDiagnostics(view.state.doc, diagnostics);
    view.dispatch(setDiagnostics(view.state, cmDiags));
  }, [diagnostics, value]);

  return (
    <div
      ref={hostRef}
      data-testid={testId}
      data-flowlang-kind={kind}
      className="flowlang-cm-host"
      style={{ flex: 1, minHeight: 340, display: 'flex', flexDirection: 'column' }}
    />
  );
}
