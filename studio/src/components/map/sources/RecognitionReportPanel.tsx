import React from 'react';
import type { RecognitionReport } from '../../../types/workbench';

export interface RecognitionReportPanelProps {
  report: RecognitionReport;
}

export const RecognitionReportPanel: React.FC<RecognitionReportPanelProps> = ({ report }) => {
  const unparsedEntries = Object.entries(report.files.unparsedByExt ?? {});
  const bindingPct = Math.round((report.binding.bindingRate ?? 0) * 1000) / 10;

  return (
    <div
      className="sub-card"
      data-testid="recognition-report-panel"
      style={{ display: 'flex', flexDirection: 'column', gap: 8 }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong>识别质量报告</strong>
        <span className={`pill ${report.entry.fallbackHeuristic ? 'pill-warn' : 'pill-ok'}`}>
          {report.entry.fallbackHeuristic ? '启发式路由扫描' : '入口精准追踪'}
        </span>
      </div>

      <div
        style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(4, minmax(0, 1fr))',
          gap: 6,
          fontSize: 12,
        }}
      >
        <div className="sub-card" style={{ padding: 6 }}>
          <div className="muted">功能页 / 子页</div>
          <strong>
            {report.routes.features} / {report.routes.subpages}
          </strong>
        </div>
        <div className="sub-card" style={{ padding: 6 }}>
          <div className="muted">独立接口 / 归属率</div>
          <strong>
            {report.callSites.uniqueOperations} ({bindingPct}%)
          </strong>
        </div>
        <div className="sub-card" style={{ padding: 6 }}>
          <div className="muted">契约确认 / 草稿</div>
          <strong>
            {report.contracts.confirmed} / {report.contracts.draft}
          </strong>
        </div>
        <div className="sub-card" style={{ padding: 6 }}>
          <div className="muted">AST / 降级 / 排除</div>
          <strong>
            {report.files.parsed} / {report.files.textFallback} / {report.files.excluded}
          </strong>
        </div>
      </div>

      {report.entry.entryFiles.length > 0 && (
        <div className="small muted mono">
          入口：{report.entry.entryFiles.join(', ')} · 路由文件：{report.entry.routerFiles.length} 个
        </div>
      )}

      {unparsedEntries.length > 0 && (
        <div className="small muted" data-testid="unparsed-by-ext">
          文本降级后缀：
          {unparsedEntries.map(([ext, cnt]) => (
            <span key={ext} className="pill" style={{ marginLeft: 4 }}>
              .{ext}: {cnt}
            </span>
          ))}
        </div>
      )}
    </div>
  );
};
