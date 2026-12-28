import { useMemo, useState } from 'react';
import { ExternalLink, ShieldAlert } from 'lucide-react';
import type { ExecutionRecord } from '../types/a2ui';
import { useI18n } from '../i18n';
import {
  AlertBanner,
  Badge,
  DetailDrawer,
  DiffViewer,
  EmptyState,
  FilterBar,
  StatusTimeline,
  type BadgeTone,
} from '../catalog';

export interface ExecutionAuditViewProps {
  records: ExecutionRecord[];
}

function statusTone(status: ExecutionRecord['status']): BadgeTone {
  switch (status) {
    case 'succeeded':
      return 'success';
    case 'pending_approval':
      return 'info';
    case 'executing':
      return 'info';
    case 'manual_review':
      return 'warning';
    case 'rejected':
      return 'danger';
    default:
      return 'danger';
  }
}

function readbackTone(status: ExecutionRecord['readbackStatus']): BadgeTone {
  switch (status) {
    case 'verified':
      return 'success';
    case 'mismatch':
      return 'danger';
    case 'pending':
      return 'warning';
    default:
      return 'neutral';
  }
}

export function ExecutionAuditView({ records }: ExecutionAuditViewProps) {
  const { t } = useI18n();
  const [searchQuery, setSearchQuery] = useState('');
  const [statusFilter, setStatusFilter] = useState('all');
  const [selectedRecord, setSelectedRecord] = useState<ExecutionRecord | null>(null);

  const filtered = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return records.filter((rec) => {
      if (statusFilter !== 'all' && rec.status !== statusFilter) return false;
      if (!q) return true;
      return (
        rec.title.toLowerCase().includes(q) ||
        rec.changeId.toLowerCase().includes(q) ||
        rec.traceId.toLowerCase().includes(q) ||
        rec.namespace.toLowerCase().includes(q) ||
        (rec.businessObjectKey ?? '').toLowerCase().includes(q)
      );
    });
  }, [records, searchQuery, statusFilter]);

  const manualReviewCount = records.filter((r) => r.status === 'manual_review').length;

  return (
    <div className="fde-stack" data-testid="view-execution-audit">
      <div className="fde-row-between">
        <div>
          <h2 style={{ margin: 0, fontSize: 18 }}>{t('audit.title')}</h2>
          <div className="fde-muted">
            {t('audit.subtitle')}
          </div>
        </div>
        <div className="fde-row">
          <Badge tone="neutral">{t('audit.totalRuns', { count: records.length })}</Badge>
          {manualReviewCount > 0 && (
            <Badge tone="warning">
              <ShieldAlert size={11} />
              {t('audit.manualReviewCount', { count: manualReviewCount })}
            </Badge>
          )}
        </div>
      </div>

      <FilterBar
        searchQuery={searchQuery}
        searchPlaceholder={t('audit.searchPlaceholder')}
        onSearchChange={setSearchQuery}
        facets={[
          {
            id: 'status',
            label: t('common.status'),
            value: statusFilter,
            options: [
              { label: t('common.allStatuses'), value: 'all' },
              { label: t('status.succeeded'), value: 'succeeded' },
              { label: t('status.pending_approval'), value: 'pending_approval' },
              { label: t('status.manual_review_short'), value: 'manual_review' },
              { label: t('status.rejected'), value: 'rejected' },
              { label: t('status.failed'), value: 'failed' },
            ],
          },
        ]}
        onFacetChange={(_, val) => setStatusFilter(val)}
        onReset={() => {
          setSearchQuery('');
          setStatusFilter('all');
        }}
      />

      {filtered.length === 0 ? (
        <EmptyState
          title={t('audit.emptyTitle')}
          description={t('audit.emptyDesc')}
        />
      ) : (
        <div className="fde-stack">
          {filtered.map((rec) => {
            const stTone = statusTone(rec.status);
            const rbTone = readbackTone(rec.readbackStatus);

            return (
              <div
                key={rec.executionId}
                className="fde-card fde-stack"
                data-testid={`execution-record-${rec.executionId}`}
              >
                <div className="fde-row-between">
                  <div>
                    <div className="fde-row">
                      <span style={{ fontWeight: 600, fontSize: 14 }}>{rec.title}</span>
                      <Badge tone={stTone}>{t(`status.${rec.status}`)}</Badge>
                      <Badge tone={rbTone}>{t(`readback.${rec.readbackStatus}`)}</Badge>
                      <Badge tone="neutral">{rec.namespace}</Badge>
                    </div>
                    <div className="fde-muted" style={{ marginTop: 3 }}>
                      {t('audit.meta', {
                        changeId: rec.changeId,
                        traceId: rec.traceId,
                        diffCount: rec.diffCount,
                        updatedAt: rec.updatedAt,
                      })}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="fde-btn fde-btn-sm"
                    onClick={() => setSelectedRecord(rec)}
                  >
                    {t('audit.inspectAudit')}
                    <ExternalLink size={12} />
                  </button>
                </div>

                {rec.status === 'manual_review' && (
                  <AlertBanner
                    tone="warning"
                    title={t('audit.lockedTitle', { key: rec.businessObjectKey ?? 'locked' })}
                    description={
                      rec.manualReviewReason ??
                      t('audit.lockedFallbackDesc')
                    }
                  />
                )}

                <StatusTimeline title="" steps={rec.approvalSteps} />
              </div>
            );
          })}
        </div>
      )}

      <DetailDrawer
        open={Boolean(selectedRecord)}
        title={selectedRecord?.title ?? t('audit.drawerDefaultTitle')}
        subtitle={
          selectedRecord
            ? t('audit.drawerSubtitle', {
                changeId: selectedRecord.changeId,
                traceId: selectedRecord.traceId,
              })
            : undefined
        }
        onClose={() => setSelectedRecord(null)}
      >
        {selectedRecord && (
          <div className="fde-stack">
            <div className="fde-row">
              <Badge tone={statusTone(selectedRecord.status)}>
                {t(`status.${selectedRecord.status}`)}
              </Badge>
              <Badge tone={readbackTone(selectedRecord.readbackStatus)}>
                {t(`readback.${selectedRecord.readbackStatus}`)}
              </Badge>
              <Badge tone="neutral">{t('audit.packBadge', { packVersion: selectedRecord.packVersion })}</Badge>
            </div>
            <StatusTimeline steps={selectedRecord.approvalSteps} />
            {selectedRecord.baseSnapshot && selectedRecord.finalSnapshot && (
              <DiffViewer
                title={t('audit.diffSnapshotTitle')}
                baseSnapshot={selectedRecord.baseSnapshot}
                draftState={selectedRecord.finalSnapshot}
                compact
              />
            )}
          </div>
        )}
      </DetailDrawer>
    </div>
  );
}
