import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { BusinessPack } from '../../types/packContract';
import type { OperationIRView } from '../../types/workbench/ir';
import type {
  CatalogSearchUnitsResponse,
  EnrolledModuleView,
  EnrollmentMode,
  EnrollmentProposalEnvelope,
  StagingAuthProfile,
} from '../../types/workbench/enrollment';
import type {
  LocalLlmSettingsInput,
  LocalLlmSettingsView,
} from '../../types/workbench/agentChat';
import type { StudioIrClient } from '../../ipc/bridge/irClient';
import type { WorkbenchViewTab } from './WorkbenchTopBar';
import type { AgentChatMessage } from '../agent/AgentWorkspacePane';
import type { IncludeDecision } from '../enrollment/ProposalCapabilityChecklist';

export interface UseIrWorkbenchStateParams {
  packDir: string;
  pack: BusinessPack;
  irClient: StudioIrClient;
  refreshToken: number;
  onDataMutated?: () => void;
}

export function useIrWorkbenchState({
  packDir,
  pack,
  irClient,
  refreshToken,
  onDataMutated,
}: UseIrWorkbenchStateParams) {
  const [activeView, setActiveView] = useState<WorkbenchViewTab>('workbench');
  const [modules, setModules] = useState<EnrolledModuleView[]>([]);
  const [coldCatalogCount, setColdCatalogCount] = useState(0);
  const [coldUnitCount, setColdUnitCount] = useState(0);
  const [unresolvedCount, setUnresolvedCount] = useState(0);
  const [catalogSnap, setCatalogSnap] = useState<CatalogSearchUnitsResponse | null>(null);
  const [operations, setOperations] = useState<OperationIRView[]>([]);
  const [stagingProfile, setStagingProfile] = useState<StagingAuthProfile | null>(null);
  const [llmSettings, setLlmSettings] = useState<LocalLlmSettingsView | null>(null);
  const [selectedModuleId, setSelectedModuleId] = useState<string | null>(null);
  const [detailCapId, setDetailCapId] = useState<string | null>(null);
  const [coldDrawerOpen, setColdDrawerOpen] = useState(false);
  const [enrollDrawer, setEnrollDrawer] = useState<{
    open: boolean;
    mode: EnrollmentMode;
    targetModuleId?: string;
    seedUnitIds: string[];
  }>({ open: false, mode: 'new_module', seedUnitIds: [] });

  const [messages, setMessages] = useState<AgentChatMessage[]>([]);
  const [chatBusy, setChatBusy] = useState(false);
  const [activeProposalId, setActiveProposalId] = useState<string | undefined>(undefined);
  const lastUserPromptRef = useRef<string>('');
  const msgSeqRef = useRef(0);
  const nextId = () => `msg_${++msgSeqRef.current}`;

  const loadWorkbenchState = useCallback(async () => {
    try {
      const [modRes, catRes, authRes, llmRes] = await Promise.all([
        irClient.enrollmentListModules?.(packDir) ??
          Promise.resolve({ modules: [], coldCatalogCount: 0, unresolvedCount: 0 }),
        irClient.catalogSearchUnits?.({ packDir, facet: 'all', includeUnresolved: true, limit: 24 }) ??
          Promise.resolve(null),
        irClient.stagingAuthGetProfile?.(packDir).catch(() => null) ?? Promise.resolve(null),
        irClient.llmSettingsGet?.(packDir).catch(() => null) ?? Promise.resolve(null),
      ]);
      setModules(modRes.modules);
      setColdCatalogCount(modRes.coldCatalogCount || catRes?.summary.totalOpsCount || 0);
      setColdUnitCount(catRes?.summary.candidateUnitCount ?? catRes?.items.length ?? 0);
      setUnresolvedCount(modRes.unresolvedCount || catRes?.summary.unresolvedCount || 0);
      if (catRes) setCatalogSnap(catRes);
      if (authRes) setStagingProfile(authRes);
      if (llmRes) setLlmSettings(llmRes);
      setSelectedModuleId((prev) =>
        prev && modRes.modules.some((m) => m.moduleId === prev)
          ? prev
          : modRes.modules[0]?.moduleId ?? null,
      );
    } catch {
      // Safe fallback outside desktop runtime
    }
  }, [irClient, packDir]);

  useEffect(() => {
    void loadWorkbenchState();
  }, [loadWorkbenchState, refreshToken]);

  const handleOpenColdCatalogDrawer = async () => {
    setColdDrawerOpen(true);
    try {
      const [opRes, catRes] = await Promise.all([
        irClient.irListOperations({ packDir }),
        irClient.catalogSearchUnits?.({ packDir, includeUnresolved: true, limit: 50 }) ??
          Promise.resolve(null),
      ]);
      setOperations(opRes.items);
      if (catRes) setCatalogSnap(catRes);
    } catch {
      // Ignore outside Tauri runtime
    }
  };

  const handleSaveStagingProfile = async (next: StagingAuthProfile): Promise<StagingAuthProfile> => {
    const saved = irClient.stagingAuthSetProfile
      ? await irClient.stagingAuthSetProfile(packDir, next)
      : next;
    setStagingProfile(saved);
    return saved;
  };

  const handleSaveLlmSettings = async (
    input: LocalLlmSettingsInput,
  ): Promise<LocalLlmSettingsView> => {
    const saved = irClient.llmSettingsSet
      ? await irClient.llmSettingsSet(packDir, input)
      : {
          mode: input.mode,
          baseUrl: input.baseUrl,
          model: input.model,
          thinkingLevel: input.thinkingLevel || 'medium',
          hasApiKey: Boolean(input.apiKey),
        };
    setLlmSettings(saved);
    return saved;
  };

  const updateProposalInMessages = (envelope: EnrollmentProposalEnvelope) => {
    setMessages((prev) =>
      prev.map((m) =>
        m.card?.kind === 'enrollment_proposal' &&
        m.card.proposalEnvelope?.proposalId === envelope.proposalId
          ? { ...m, card: { ...m.card, proposalEnvelope: envelope } }
          : m,
      ),
    );
  };

  const handleSendAgentMessage = async (text: string) => {
    lastUserPromptRef.current = text;
    setMessages((prev) => [...prev, { id: nextId(), role: 'user', text }]);
    setChatBusy(true);
    try {
      if (!irClient.agentChatTurn) {
        setMessages((prev) => [
          ...prev,
          { id: nextId(), role: 'assistant', text: '当前运行环境未连接 Agent IPC，请点击左侧「+ 收录」或底部冷底账浏览。' },
        ]);
        return;
      }
      const res = await irClient.agentChatTurn({
        packDir,
        message: text,
        activeProposalId,
        activeModuleId: selectedModuleId ?? undefined,
      });
      if (res.card.proposalEnvelope?.proposalId) {
        setActiveProposalId(res.card.proposalEnvelope.proposalId);
      }
      setMessages((prev) => [
        ...prev,
        {
          id: nextId(),
          role: 'assistant',
          text: res.reply,
          toolTrace: res.toolTrace,
          card: res.card,
          suggestedPrompts: res.suggestedPrompts,
        },
      ]);
      if (res.intent === 'modify_policy' || res.intent === 'live_verify') {
        await loadWorkbenchState();
      }
    } catch (e) {
      setMessages((prev) => [
        ...prev,
        { id: nextId(), role: 'assistant', text: `执行失败：${e instanceof Error ? e.message : String(e)}` },
      ]);
    } finally {
      setChatBusy(false);
    }
  };

  const handleAgentConfirmPostReadOnly = async (
    proposalId: string,
    capabilityId: string,
    confirmed: boolean,
  ) => {
    if (!irClient.enrollmentPatchProposal) return;
    setChatBusy(true);
    try {
      const updated = await irClient.enrollmentPatchProposal({
        packDir,
        proposalId,
        action: 'confirm_post_readonly',
        postConfirmations: [{ capabilityId, confirmed }],
      });
      updateProposalInMessages(updated);
    } finally {
      setChatBusy(false);
    }
  };

  const handleAgentToggleInclude = async (proposalId: string, decisions: IncludeDecision[]) => {
    if (!irClient.enrollmentPatchProposal) return;
    setChatBusy(true);
    try {
      const updated = await irClient.enrollmentPatchProposal({
        packDir,
        proposalId,
        action: 'toggle_include',
        includeDecisions: decisions,
      });
      updateProposalInMessages(updated);
    } finally {
      setChatBusy(false);
    }
  };

  const handleAgentAcceptProposal = async (
    envelope: EnrollmentProposalEnvelope,
    messageId: string,
  ) => {
    if (!irClient.enrollmentAcceptProposal) return;
    setChatBusy(true);
    try {
      const confirmations = envelope.proposal.capabilities
        .filter((c) => c.included !== false && c.requiresPostReadOnlyConfirm && c.postReadOnlyConfirmed)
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
      setMessages((prev) => [
        ...prev.map((m) => (m.id === messageId ? { ...m, accepted: true } : m)),
        {
          id: nextId(),
          role: 'assistant',
          text: `✅ 已成功收录「${envelope.proposal.moduleTitle}」（写入 ${res.writtenCapabilities.length} 项能力到 Git SSOT）。你可以点击左侧能力查看技术细节，或直接让我连测试站试跑验真。`,
          suggestedPrompts: ['连测试站试跑刚收录的查询能力', '检查发布 7 道门禁预检'],
        },
      ]);
      setActiveProposalId(undefined);
      await loadWorkbenchState();
      setSelectedModuleId(res.moduleId);
      onDataMutated?.();
    } finally {
      setChatBusy(false);
    }
  };

  const handleAgentSaveStagingAndRetry = async (profile: StagingAuthProfile) => {
    await handleSaveStagingProfile(profile);
    if (lastUserPromptRef.current) {
      await handleSendAgentMessage(lastUserPromptRef.current);
    }
  };

  const detailCapMeta = useMemo(() => {
    if (!detailCapId) return null;
    for (const m of modules) {
      const found = m.capabilities.find((c) => c.capabilityId === detailCapId);
      if (found) return found;
    }
    const legacy = pack.capabilities[detailCapId];
    if (!legacy) return null;
    return {
      capabilityId: detailCapId,
      name: legacy.description || detailCapId,
      actionKind: legacy.save_endpoint ? ('mutation' as const) : ('query' as const),
      executionMode: 'declarative' as const,
      evidenceTier: 'source_confirmed' as const,
      sideEffectClass: legacy.save_endpoint ? ('mutation' as const) : ('read_only' as const),
      driftStatus: 'clean',
      lockedFields: [],
    };
  }, [modules, detailCapId, pack.capabilities]);

  return {
    activeView, setActiveView, modules, coldUnitCount, coldCatalogCount, unresolvedCount,
    catalogSnap, operations, stagingProfile, llmSettings, selectedModuleId, setSelectedModuleId,
    detailCapId, setDetailCapId, detailCapMeta, coldDrawerOpen, setColdDrawerOpen,
    enrollDrawer, setEnrollDrawer, messages, chatBusy,
    loadWorkbenchState, handleOpenColdCatalogDrawer, handleSaveStagingProfile,
    handleSaveLlmSettings, handleSendAgentMessage, handleAgentConfirmPostReadOnly,
    handleAgentToggleInclude, handleAgentAcceptProposal, handleAgentSaveStagingAndRetry,
  };
}
