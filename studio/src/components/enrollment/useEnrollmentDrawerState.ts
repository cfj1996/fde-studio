import { useCallback, useEffect, useState } from 'react';
import type { StudioIrClient } from '../../ipc/bridge/irClient';
import type {
  AcceptEnrollmentProposalResponse,
  CatalogSearchUnitsResponse,
  ColdCatalogFacet,
  ColdCatalogUnitView,
  EnrollmentMode,
  EnrollmentProposalEnvelope,
  FieldVisibility,
  PatchEnrollmentProposalRequest,
} from '../../types/workbench/enrollment';

export interface UseEnrollmentDrawerStateParams {
  open: boolean;
  packDir: string;
  mode: EnrollmentMode;
  targetModuleId?: string;
  initialUnitIds: string[];
  irClient: StudioIrClient;
  onClose: () => void;
  onAccepted: (res: AcceptEnrollmentProposalResponse) => Promise<void> | void;
}

export function useEnrollmentDrawerState({
  open,
  packDir,
  mode,
  targetModuleId,
  initialUnitIds,
  irClient,
  onClose,
  onAccepted,
}: UseEnrollmentDrawerStateParams) {
  const [query, setQuery] = useState('');
  const [facet, setFacet] = useState<ColdCatalogFacet>('all');
  const [catalog, setCatalog] = useState<CatalogSearchUnitsResponse | null>(null);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [selectedUnitIds, setSelectedUnitIds] = useState<string[]>(initialUnitIds);
  const [envelope, setEnvelope] = useState<EnrollmentProposalEnvelope | null>(null);
  const [busy, setBusy] = useState(false);
  const [accepting, setAccepting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadCatalog = useCallback(async () => {
    if (!open || !irClient.catalogSearchUnits) return;
    setCatalogLoading(true);
    try {
      const res = await irClient.catalogSearchUnits({
        packDir,
        query: query.trim() || undefined,
        facet,
        includeUnresolved: true,
        limit: 50,
      });
      setCatalog(res);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setCatalogLoading(false);
    }
  }, [open, irClient, packDir, query, facet]);

  useEffect(() => {
    void loadCatalog();
  }, [loadCatalog]);

  const startProposal = useCallback(
    async (unitIds: string[], prompt?: string) => {
      if (!irClient.enrollmentStartProposal || unitIds.length === 0) return;
      setBusy(true);
      setError(null);
      try {
        const res = await irClient.enrollmentStartProposal({
          packDir,
          mode,
          seedUnitIds: unitIds,
          targetModuleId,
          prompt,
        });
        setEnvelope(res);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      } finally {
        setBusy(false);
      }
    },
    [irClient, packDir, mode, targetModuleId],
  );

  useEffect(() => {
    if (!open) {
      setEnvelope(null);
      setError(null);
      return;
    }
    setSelectedUnitIds(initialUnitIds);
    if (initialUnitIds.length > 0) void startProposal(initialUnitIds);
  }, [open, initialUnitIds, startProposal]);

  const handleSelectUnit = (unit: ColdCatalogUnitView) => {
    const nextIds = [unit.unitId];
    setSelectedUnitIds(nextIds);
    void startProposal(nextIds);
  };

  const runPatch = async (
    payload: Omit<PatchEnrollmentProposalRequest, 'packDir' | 'proposalId'>,
  ) => {
    if (!envelope || !irClient.enrollmentPatchProposal) return;
    setBusy(true);
    setError(null);
    try {
      const next = await irClient.enrollmentPatchProposal({
        packDir,
        proposalId: envelope.proposalId,
        ...payload,
      });
      setEnvelope(next);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleChangeVisibility = (
    capabilityId: string,
    field: string,
    visibility: FieldVisibility,
  ) => {
    setEnvelope((prev) =>
      !prev
        ? prev
        : {
            ...prev,
            proposal: {
              ...prev.proposal,
              capabilities: prev.proposal.capabilities.map((cap) =>
                cap.capabilityId !== capabilityId
                  ? cap
                  : {
                      ...cap,
                      outputMappings: cap.outputMappings.map((row) =>
                        row.targetField === field ? { ...row, visibility } : row,
                      ),
                    },
              ),
            },
          },
    );
  };

  const handleAccept = async () => {
    if (!envelope || !irClient.enrollmentAcceptProposal) return;
    setAccepting(true);
    setError(null);
    try {
      const confirmations = envelope.proposal.capabilities
        .filter((c) => c.requiresPostReadOnlyConfirm && c.postReadOnlyConfirmed)
        .map((c) => ({ capabilityId: c.capabilityId, confirmed: true }));
      const acceptedSplits = envelope.proposal.splitSuggestions
        .filter((s) => s.accepted)
        .map((s) => s.suggestedModuleId);
      const res = await irClient.enrollmentAcceptProposal({
        packDir,
        proposalId: envelope.proposalId,
        postReadOnlyConfirmations: confirmations,
        acceptedSplitModuleIds: acceptedSplits,
      });
      await onAccepted(res);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setAccepting(false);
    }
  };

  const handleCancelJob = async () => {
    if (!envelope?.jobId || !irClient.enrollmentCancelJob) return;
    await irClient.enrollmentCancelJob(envelope.jobId);
    setBusy(false);
  };

  return {
    query, setQuery, facet, setFacet, catalog, catalogLoading,
    selectedUnitIds, envelope, busy, accepting, error,
    handleSelectUnit, runPatch, handleChangeVisibility, handleAccept, handleCancelJob,
  };
}
