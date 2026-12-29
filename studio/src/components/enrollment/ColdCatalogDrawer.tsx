import React, { useState } from 'react';
import type { OperationIRView } from '../../types/workbench/ir';
import type {
  FailedParseFileView,
  UnresolvedCallSiteView,
} from '../../types/workbench/enrollment';
import { OperationCatalogPane } from '../workbench/OperationCatalogPane';

export interface ColdCatalogDrawerProps {
  open: boolean;
  operations: OperationIRView[];
  unresolvedCallSites: UnresolvedCallSiteView[];
  failedFiles: FailedParseFileView[];
  onClose: () => void;
}

/**
 * On-demand Cold Catalog & Diagnostics Drawer (Spec 008):
 * Keeps the raw 10k OperationCatalogPane and unresolved/dynamic APIs out of the permanent
 * main workbench while remaining accessible in 1 click from the quiet footer stats.
 */
export const ColdCatalogDrawer: React.FC<ColdCatalogDrawerProps> = ({
  open,
  operations,
  unresolvedCallSites,
  failedFiles,
  onClose,
}) => {
  const [tab, setTab] = useState<'ops' | 'unresolved' | 'failed'>('ops');

  if (!open) return null;

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="冷底账与未归属接口抽屉"
      data-testid="cold-catalog-drawer"
      className="studio-light-surface"
      style={{
        position: 'fixed',
        inset: 0,
        zIndex: 55,
        background: 'rgba(15, 23, 42, 0.4)',
        display: 'flex',
        justifyContent: 'flex-end',
      }}
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        style={{
          width: 'min(760px, 92vw)',
          height: '100vh',
          background: '#ffffff',
          color: '#0f172a',
          display: 'flex',
          flexDirection: 'column',
          boxShadow: '-12px 0 32px rgba(15, 23, 42, 0.2)',
        }}
      >
        <header
          style={{
            padding: '12px 16px',
            borderBottom: '1px solid #e2e8f0',
            display: 'flex',
            justifyContent: 'space-between',
            alignItems: 'center',
          }}
        >
          <strong style={{ fontSize: 15 }}>冷底账底表 & 动态接口诊断</strong>
          <button
            type="button"
            className="btn-secondary btn-sm"
            data-testid="close-cold-catalog-drawer-btn"
            onClick={onClose}
          >
            关闭
          </button>
        </header>

        <div style={{ display: 'flex', gap: 8, padding: '10px 16px', borderBottom: '1px solid #e2e8f0' }}>
          <button
            type="button"
            data-testid="cold-drawer-tab-ops"
            className={tab === 'ops' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setTab('ops')}
          >
            底层接口 ({operations.length})
          </button>
          <button
            type="button"
            data-testid="cold-drawer-tab-unresolved"
            className={tab === 'unresolved' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setTab('unresolved')}
          >
            未归属/动态接口 ({unresolvedCallSites.length})
          </button>
          <button
            type="button"
            data-testid="cold-drawer-tab-failed"
            className={tab === 'failed' ? 'btn-sm' : 'btn-secondary btn-sm'}
            onClick={() => setTab('failed')}
          >
            解析失败文件 ({failedFiles.length})
          </button>
        </div>

        <div style={{ flex: 1, overflowY: 'auto', padding: 12 }}>
          {tab === 'ops' && <OperationCatalogPane operations={operations} viewportHeight={520} />}

          {tab === 'unresolved' && (
            <div data-testid="cold-drawer-unresolved-list" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {unresolvedCallSites.length === 0 ? (
                <div className="small muted">暂无未归属或动态拼接接口。</div>
              ) : (
                unresolvedCallSites.map((item) => (
                  <div
                    key={item.siteId}
                    style={{
                      border: '1px solid #e2e8f0',
                      borderRadius: 8,
                      padding: 10,
                      fontSize: 12,
                    }}
                  >
                    <div className="mono" style={{ fontWeight: 600 }}>
                      {item.method} {item.rawUrl}
                    </div>
                    <div className="small muted">
                      {item.filePath}:{item.line} · style={item.style} · {item.reason}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}

          {tab === 'failed' && (
            <div data-testid="cold-drawer-failed-list" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {failedFiles.length === 0 ? (
                <div className="small muted">暂无解析失败文件。</div>
              ) : (
                failedFiles.map((f) => (
                  <div
                    key={`${f.sourceId}-${f.filePath}`}
                    style={{
                      border: '1px solid #fde68a',
                      background: '#fffbeb',
                      borderRadius: 8,
                      padding: 10,
                      fontSize: 12,
                    }}
                  >
                    <div className="mono" style={{ fontWeight: 600 }}>
                      {f.filePath}
                    </div>
                    <div className="small" style={{ color: '#92400e' }}>
                      {f.reason}
                    </div>
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
