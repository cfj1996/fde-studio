import { useState } from 'react';
import type { ConflictDecision, ConflictRecord, EvidenceItem } from '../bizPackStudioTypes';

export interface EvidenceConflictsPanelProps {
  conflicts: ConflictRecord[];
  evidence: EvidenceItem[];
  onResolveConflict: (conflictId: string, decision: ConflictDecision, note: string) => void;
}

function ConflictCard({
  conflict,
  onResolve,
}: {
  conflict: ConflictRecord;
  onResolve: (conflictId: string, decision: ConflictDecision, note: string) => void;
}) {
  const [note, setNote] = useState(conflict.resolution?.note ?? '');

  return (
    <div className={`sub-card step-panel ${conflict.status === 'open' ? 'gate-fail' : 'gate-pass'}`} data-testid={`conflict-${conflict.id}`}>
      <div className="inline-header">
        <strong className="small mono">{conflict.id}</strong>
        <span className={`pill ${conflict.status === 'open' ? 'pill-danger' : 'pill-ok'}`}>
          {conflict.status === 'open' ? '待裁决（阻断发布）' : `已裁决：${conflict.resolution?.adopted}`}
        </span>
      </div>
      <div className="muted small mono">{conflict.subject}</div>
      <div className="dual-view-grid">
        <div className="bound-box small">
          <strong>代码主张</strong>
          <div>{conflict.codeSays.text}</div>
          <div className="muted mono">{conflict.codeSays.evidence}</div>
        </div>
        <div className="bound-box small">
          <strong>文档主张</strong>
          <div>{conflict.docSays.text}</div>
          <div className="muted mono">{conflict.docSays.evidence}</div>
        </div>
      </div>
      {conflict.status === 'open' ? (
        <div className="step-panel">
          <input type="text" placeholder="裁决说明（如：产品文档已过期，以代码为准）" value={note} onChange={(e) => setNote(e.target.value)} />
          <div className="button-strip">
            <button type="button" className="btn-sm" onClick={() => onResolve(conflict.id, 'code', note || '代码为准')}>代码为准</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => onResolve(conflict.id, 'doc', note || '文档为准')}>文档为准</button>
            <button type="button" className="btn-secondary btn-sm" onClick={() => onResolve(conflict.id, 'custom', note || '人工覆写')}>人工覆写</button>
          </div>
        </div>
      ) : (
        <div className="notice-ok small">
          裁决人：{conflict.resolution?.resolvedBy} · 备注：{conflict.resolution?.note}
        </div>
      )}
    </div>
  );
}

export function EvidenceConflictsPanel({ conflicts, evidence, onResolveConflict }: EvidenceConflictsPanelProps) {
  return (
    <div className="step-panel" aria-label="证据与冲突面板">
      {conflicts.length === 0 ? (
        <div className="sub-card muted small">当前无待决冲突，所有代码与文档主张均已对齐 ✓</div>
      ) : (
        <div className="action-list">
          {conflicts.map((c) => (
            <ConflictCard key={c.id} conflict={c} onResolve={onResolveConflict} />
          ))}
        </div>
      )}
      <div className="sub-card">
        <strong className="small">源码与文档证据（{evidence.length}）</strong>
        {evidence.length === 0 ? (
          <div className="muted small top-gap">暂无挂载证据锚点。可在左侧挂载代码目录或文档后触发 AI 分析。</div>
        ) : (
          <div className="action-list top-gap">
            {evidence.map((ev) => (
              <div key={ev.id} className="catalog-item small">
                <div>
                  <span className="op-badge">{ev.sourceType}</span>
                  <strong className="mono">{ev.symbol}</strong>
                  <div className="muted mono">{ev.file}:{ev.lines}</div>
                </div>
                <span className={`pill ${ev.status === 'ok' ? 'pill-ok' : ev.status === 'shifted' ? 'pill-info' : 'pill-danger'}`}>
                  {ev.status}
                </span>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
