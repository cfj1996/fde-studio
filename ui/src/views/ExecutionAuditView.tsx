import { useMemo, useState } from 'react';
import { ExternalLink, ShieldAlert } from 'lucide-react';
import type { ExecutionRecord } from '../types/a2ui';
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

function statusBadge(status: ExecutionRecord['status']): { tone: BadgeTone; label: string } {
  switch (status) {
    case 'succeeded':
      return { tone: 'success', label: 'Succeeded' };
    case 'pending_approval':
      return { tone: 'info', label: 'Pending Approval' };
    case 'executing':
      return { tone: 'info', label: 'Executing' };
    case 'manual_review':
      return { tone: 'warning', label: 'Manual Review Locked' };
    case 'rejected':
      return { tone: 'danger', label: 'Rejected' };
    default:
      return { tone: 'danger', label: 'Failed' };
  }
}

function readbackBadge(status: ExecutionRecord['readbackStatus']): { tone: BadgeTone; label: string } {
  switch (status) {
    case 'verified':
      return { tone: 'success', label: 'Readback Verified' };
    case 'mismatch':
      return { tone: 'danger', label: 'Readback Mismatch' };
    case 'pending':
      return { tone: 'warning', label: 'Readback Pending' };
    default:
      return { tone: 'neutral', label: 'N/A' };
  }
}

export function ExecutionAuditView({ records }: ExecutionAuditViewProps) {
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
          <h2 style={{ margin: 0, fontSize: 18 }}>Execution &amp; Audit History</h2>
          <div className="fde-muted">
            End-to-end traceability of staged plans, approval progress, post-write readback verification, and non-idempotent manual_review locks.
          </div>
        </div>
        <div className="fde-row">
          <Badge tone="neutral">{records.length} total runs</Badge>
          {manualReviewCount > 0 && (
            <Badge tone="warning">
              <ShieldAlert size={11} />
              {manualReviewCount} manual_review
            </Badge>
          )}
        </div>
      </div>

      <FilterBar
        searchQuery={searchQuery}
        searchPlaceholder="Search by title, change ID, X-Hub-Trace-Id, or business object key..."
        onSearchChange={setSearchQuery}
        facets={[
          {
            id: 'status',
            label: 'Status',
            value: statusFilter,
            options: [
              { label: 'All Statuses', value: 'all' },
              { label: 'Succeeded', value: 'succeeded' },
              { label: 'Pending Approval', value: 'pending_approval' },
              { label: 'Manual Review', value: 'manual_review' },
              { label: 'Rejected', value: 'rejected' },
              { label: 'Failed', value: 'failed' },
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
          title="No execution records match your filters"
          description="Try clearing your search query or status filter."
        />
      ) : (
        <div className="fde-stack">
          {filtered.map((rec) => {
            const st = statusBadge(rec.status);
            const rb = readbackBadge(rec.readbackStatus);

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
                      <Badge tone={st.tone}>{st.label}</Badge>
                      <Badge tone={rb.tone}>{rb.label}</Badge>
                      <Badge tone="neutral">{rec.namespace}</Badge>
                    </div>
                    <div className="fde-muted" style={{ marginTop: 3 }}>
                      Change <span className="fde-mono">{rec.changeId}</span> · Trace{' '}
                      <span className="fde-mono">{rec.traceId}</span> · {rec.diffCount} diffs · Updated {rec.updatedAt}
                    </div>
                  </div>
                  <button
                    type="button"
                    className="fde-btn fde-btn-sm"
                    onClick={() => setSelectedRecord(rec)}
                  >
                    Inspect Audit
                    <ExternalLink size={12} />
                  </button>
                </div>

                {rec.status === 'manual_review' && (
                  <AlertBanner
                    tone="warning"
                    title={`Non-Idempotent Write Timeout — Object Locked (${rec.businessObjectKey ?? 'locked'})`}
                    description={
                      rec.manualReviewReason ??
                      'Downstream write timed out without confirmed readback. Duplicate submissions are locked until reconciled and unlocked in Hub Admin Console.'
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
        title={selectedRecord?.title ?? 'Execution Detail'}
        subtitle={
          selectedRecord
            ? `Change ${selectedRecord.changeId} · X-Hub-Trace-Id: ${selectedRecord.traceId}`
            : undefined
        }
        onClose={() => setSelectedRecord(null)}
      >
        {selectedRecord && (
          <div className="fde-stack">
            <div className="fde-row">
              <Badge tone={statusBadge(selectedRecord.status).tone}>
                {statusBadge(selectedRecord.status).label}
              </Badge>
              <Badge tone={readbackBadge(selectedRecord.readbackStatus).tone}>
                {readbackBadge(selectedRecord.readbackStatus).label}
              </Badge>
              <Badge tone="neutral">Pack {selectedRecord.packVersion}</Badge>
            </div>
            <StatusTimeline steps={selectedRecord.approvalSteps} />
            {selectedRecord.baseSnapshot && selectedRecord.finalSnapshot && (
              <DiffViewer
                title="Immutable Audit Diff Snapshot"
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
