/**
 * Typed Tauri IPC bridge for Spec Kit 006/008 Evidence-Driven IR Compiler
 * & Dual-Track Module Enrollment commands (1:1 aligned with Rust Tauri commands).
 */
import type {
  AssembleCapabilityRequest,
  AssembleCapabilityResponse,
  BusinessObjectSpec,
  BusinessObjectSummary,
  ImportTrafficRequest,
  ImportTrafficResponse,
  IncrementalInvalidationRequest,
  IncrementalInvalidationResponse,
  ListOperationsRequest,
  ListOperationsResponse,
  LiveVerifyCapabilityRequest,
  LiveVerifyCapabilityResponse,
  PreflightSevenGatesResponse,
} from '../../types/workbench/ir';
import type {
  AcceptEnrollmentProposalRequest,
  AcceptEnrollmentProposalResponse,
  CapabilityYamlDocument,
  CatalogSearchUnitsRequest,
  CatalogSearchUnitsResponse,
  EnrollmentListModulesResponse,
  EnrollmentProposalEnvelope,
  HydrateHotIndexResponse,
  PatchEnrollmentProposalRequest,
  StagingAuthProfile,
  StartEnrollmentProposalRequest,
} from '../../types/workbench/enrollment';
import type {
  AgentChatResponse,
  AgentChatTurnRequest,
  LocalLlmSettingsInput,
  LocalLlmSettingsView,
} from '../../types/workbench/agentChat';

export type IrInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export interface StudioIrClient {
  irImportTraffic(request: ImportTrafficRequest): Promise<ImportTrafficResponse>;
  irListOperations(request: ListOperationsRequest): Promise<ListOperationsResponse>;
  irUpsertObject(packDir: string, object: BusinessObjectSpec): Promise<BusinessObjectSpec>;
  irListObjects(packDir: string): Promise<{ objects: BusinessObjectSummary[] }>;
  irAssembleCapability(request: AssembleCapabilityRequest): Promise<AssembleCapabilityResponse>;
  irLiveVerifyCapability(request: LiveVerifyCapabilityRequest): Promise<LiveVerifyCapabilityResponse>;
  irRunIncrementalInvalidation(
    request: IncrementalInvalidationRequest,
  ): Promise<IncrementalInvalidationResponse>;
  packagerPreflightSevenGates(
    packDir: string,
    version: string,
    capabilityIds: string[],
  ): Promise<PreflightSevenGatesResponse>;

  // Spec 008 Cold Catalog, Dual-Track Enrollment Agent, Staging Auth & Disk SSOT YAML
  catalogSearchUnits?(request: CatalogSearchUnitsRequest): Promise<CatalogSearchUnitsResponse>;
  enrollmentStartProposal?(
    request: StartEnrollmentProposalRequest,
  ): Promise<EnrollmentProposalEnvelope>;
  enrollmentPatchProposal?(
    request: PatchEnrollmentProposalRequest,
  ): Promise<EnrollmentProposalEnvelope>;
  enrollmentCancelJob?(jobId: string): Promise<{ jobId: string; cancelled: boolean }>;
  enrollmentAcceptProposal?(
    request: AcceptEnrollmentProposalRequest,
  ): Promise<AcceptEnrollmentProposalResponse>;
  enrollmentListModules?(packDir: string): Promise<EnrollmentListModulesResponse>;
  stagingAuthGetProfile?(packDir: string): Promise<StagingAuthProfile>;
  stagingAuthSetProfile?(packDir: string, profile: StagingAuthProfile): Promise<StagingAuthProfile>;
  irLoadCapabilityYaml?(packDir: string, capabilityId: string): Promise<CapabilityYamlDocument>;
  irSaveCapabilityYaml?(
    packDir: string,
    capabilityId: string,
    yamlText: string,
    lockedFields?: string[],
  ): Promise<CapabilityYamlDocument>;
  hydrateHotIndexFromGitSsot?(packDir: string): Promise<HydrateHotIndexResponse>;
  agentChatTurn?(request: AgentChatTurnRequest): Promise<AgentChatResponse>;
  llmSettingsGet?(packDir: string): Promise<LocalLlmSettingsView>;
  llmSettingsSet?(
    packDir: string,
    settings: LocalLlmSettingsInput,
  ): Promise<LocalLlmSettingsView>;
}

async function resolveTauriInvoke(): Promise<IrInvokeFn | null> {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    __TAURI_INTERNALS__?: { invoke?: IrInvokeFn };
    __TAURI__?: { core?: { invoke?: IrInvokeFn } };
  };
  return w.__TAURI_INTERNALS__?.invoke ?? w.__TAURI__?.core?.invoke ?? null;
}

export function createStudioIrClient(customInvoke?: IrInvokeFn): StudioIrClient {
  async function call<T>(cmd: string, args: Record<string, unknown>): Promise<T> {
    const fn = customInvoke ?? (await resolveTauriInvoke());
    if (!fn) {
      throw new Error(`TAURI_IPC_UNAVAILABLE: cannot invoke '${cmd}' outside desktop runtime`);
    }
    return fn<T>(cmd, args);
  }

  return {
    irImportTraffic: (request) => call<ImportTrafficResponse>('ir_import_traffic', { request }),
    irListOperations: (request) => call<ListOperationsResponse>('ir_list_operations', { request }),
    irUpsertObject: (packDir, object) =>
      call<BusinessObjectSpec>('ir_upsert_object', { packDir, object }),
    irListObjects: (packDir) =>
      call<{ objects: BusinessObjectSummary[] }>('ir_list_objects', { packDir }),
    irAssembleCapability: (request) =>
      call<AssembleCapabilityResponse>('ir_assemble_capability', { request }),
    irLiveVerifyCapability: (request) =>
      call<LiveVerifyCapabilityResponse>('ir_live_verify_capability', { request }),
    irRunIncrementalInvalidation: (request) =>
      call<IncrementalInvalidationResponse>('ir_run_incremental_invalidation', { request }),
    packagerPreflightSevenGates: (packDir, version, capabilityIds) =>
      call<PreflightSevenGatesResponse>('packager_preflight_seven_gates', {
        packDir,
        version,
        capabilityIds,
      }),

    catalogSearchUnits: (request) =>
      call<CatalogSearchUnitsResponse>('catalog_search_units', { request }),
    enrollmentStartProposal: (request) =>
      call<EnrollmentProposalEnvelope>('enrollment_start_proposal', { request }),
    enrollmentPatchProposal: (request) =>
      call<EnrollmentProposalEnvelope>('enrollment_patch_proposal', { request }),
    enrollmentCancelJob: (jobId) =>
      call<{ jobId: string; cancelled: boolean }>('enrollment_cancel_job', { jobId }),
    enrollmentAcceptProposal: (request) =>
      call<AcceptEnrollmentProposalResponse>('enrollment_accept_proposal', { request }),
    enrollmentListModules: (packDir) =>
      call<EnrollmentListModulesResponse>('enrollment_list_modules', { packDir }),
    stagingAuthGetProfile: (packDir) =>
      call<StagingAuthProfile>('staging_auth_get_profile', { packDir }),
    stagingAuthSetProfile: (packDir, profile) =>
      call<StagingAuthProfile>('staging_auth_set_profile', { packDir, profile }),
    irLoadCapabilityYaml: (packDir, capabilityId) =>
      call<CapabilityYamlDocument>('ir_load_capability_yaml', { packDir, capabilityId }),
    irSaveCapabilityYaml: (packDir, capabilityId, yamlText, lockedFields) =>
      call<CapabilityYamlDocument>('ir_save_capability_yaml', {
        packDir,
        capabilityId,
        yamlText,
        lockedFields,
      }),
    hydrateHotIndexFromGitSsot: (packDir) =>
      call<HydrateHotIndexResponse>('hydrate_hot_index_from_git_ssot', { packDir }),
    agentChatTurn: (request) => call<AgentChatResponse>('agent_chat_turn', { request }),
    llmSettingsGet: (packDir) => call<LocalLlmSettingsView>('llm_settings_get', { packDir }),
    llmSettingsSet: (packDir, settings) =>
      call<LocalLlmSettingsView>('llm_settings_set', { packDir, settings }),
  };
}
