/**
 * Typed Tauri IPC bridge for Spec Kit 006 Evidence-Driven IR Compiler commands (contracts/tauri-ipc.md · T045).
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
  };
}
