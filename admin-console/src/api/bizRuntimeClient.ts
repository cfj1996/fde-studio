import { BizRuntimeDemoStore, buildDemoConformanceReport } from './bizRuntimeDemoStore';
import { BizRuntimeApiError } from './bizRuntimeErrors';
import type {
  ApproveReleaseInput, AssignCandidateInput, BizAuditListResponse, BizAuditQuery,
  BizPackSlotItem, BizRuntimeClientOptions, BizRuntimeErrorEnvelope, CapabilityGrantItem,
  ConformanceReport, CreateCapabilityGrantInput, DeployEnvInput, KillSwitchRule,
  ListCapabilityGrantsParams, ListReleaseRequestsParams, PackContractStub, PackDiffResponse,
  PackEnvConfigView, PackEnvOverview, PackEnvRelease, PackVersionSummary, ProdEnvConfigView,
  RejectReleaseInput, ReleaseAuditEvent, ReleaseRequestItem, RunConformanceInput,
  SavePackEnvInput, SlotMutationResponse, SubmitReleaseRequestInput, TenantPackSlot,
  UploadPackResponse, UpsertKillSwitchInput, UpsertProdEnvInput,
} from './bizRuntimeTypes';

export { BizRuntimeApiError } from './bizRuntimeErrors';

export class BizRuntimeClient {
  private baseUrl: string;
  private accessToken: string | null;
  private mode: 'live' | 'demo';
  private readonly fetchImpl: typeof fetch;
  private readonly demoStore: BizRuntimeDemoStore;

  constructor(options: BizRuntimeClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '/hub/api').replace(/\/+$/, '');
    this.accessToken = options.accessToken ?? null;
    this.mode = options.mode ?? 'demo';
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.demoStore = new BizRuntimeDemoStore();
  }

  getMode(): 'live' | 'demo' { return this.mode; }

  configure(partial: { baseUrl?: string; accessToken?: string | null; mode?: 'live' | 'demo' }): void {
    if (partial.baseUrl !== undefined) this.baseUrl = partial.baseUrl.replace(/\/+$/, '');
    if (partial.accessToken !== undefined) this.accessToken = partial.accessToken;
    if (partial.mode !== undefined) this.mode = partial.mode;
  }

  private async request<T>(method: string, path: string, body: unknown, demoFn: () => T): Promise<T> {
    if (this.mode === 'demo') return demoFn();
    const headers: Record<string, string> = { Accept: 'application/json' };
    if (this.accessToken) headers.Authorization = `Bearer ${this.accessToken}`;
    const init: RequestInit = { method, headers, credentials: 'include' };
    if (body instanceof FormData) init.body = body;
    else if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    const res = await this.fetchImpl(`${this.baseUrl}${path}`, init);
    if (!res.ok) {
      const err = (await res.json().catch(() => ({}))) as BizRuntimeErrorEnvelope;
      throw new BizRuntimeApiError(
        err.error?.code ?? err.code ?? `HTTP_${res.status}`,
        err.error?.message ?? err.message ?? (res.statusText || '请求失败'),
        res.status,
        err.error?.breaking_changes,
        err.error?.diff_summary,
      );
    }
    return (await res.json()) as T;
  }

  async listPacks(): Promise<BizPackSlotItem[]> {
    const res = await this.request<{ items: BizPackSlotItem[] }>('GET', '/control/v2/bizruntime/packs', undefined, () => ({
      items: structuredClone(this.demoStore.state.packs),
    }));
    return res.items ?? [];
  }

  async uploadPack(file: File | Blob, filename = 'bundle.fdepack'): Promise<UploadPackResponse> {
    const form = new FormData();
    form.append('file', file, filename);
    return this.request<UploadPackResponse>('POST', '/control/v2/bizruntime/packs/upload', form, () =>
      this.demoStore.uploadPack(filename),
    );
  }

  async diffVersions(packId: string, fromVersion: string, toVersion: string): Promise<PackDiffResponse> {
    const qs = new URLSearchParams({ from: fromVersion, to: toVersion }).toString();
    return this.request<PackDiffResponse>(
      'GET',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/diff?${qs}`,
      undefined,
      () => this.demoStore.diffVersions(packId, fromVersion, toVersion),
    );
  }

  async assignCandidate(packId: string, input: AssignCandidateInput): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>(
      'PUT',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/candidate`,
      input,
      () => this.demoStore.assignCandidate(packId, input),
    );
    return res.slot;
  }

  async promoteCandidate(packId: string): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/promote`,
      {},
      () => this.demoStore.promoteCandidate(packId),
    );
    return res.slot;
  }

  async rollbackProd(packId: string): Promise<TenantPackSlot> {
    const res = await this.request<SlotMutationResponse>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/rollback`,
      {},
      () => this.demoStore.rollbackProd(packId),
    );
    return res.slot;
  }

  async getProdEnv(packId: string): Promise<ProdEnvConfigView> {
    return this.request<ProdEnvConfigView>('GET', `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/env`, undefined, () =>
      structuredClone(
        this.demoStore.state.envs[packId] ?? {
          pack_id: packId, base_url: '', allowed_hosts: [], oauth_discovery_url: '', oauth_client_id: '',
          has_client_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {},
          allow_private_net: false, updated_by: '', updated_at: '',
        },
      ),
    );
  }

  async saveProdEnv(packId: string, input: UpsertProdEnvInput): Promise<ProdEnvConfigView> {
    return this.request<ProdEnvConfigView>(
      'PUT',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/env`,
      input,
      () => this.demoStore.saveProdEnv(packId, input),
    );
  }

  async runConformance(packId: string, input: RunConformanceInput = {}): Promise<ConformanceReport> {
    return this.request<ConformanceReport>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/conformance`,
      input,
      () => buildDemoConformanceReport(),
    );
  }

  async listPackEnvs(packId: string): Promise<PackEnvOverview[]> {
    const res = await this.request<{ envs: PackEnvOverview[] }>(
      'GET',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs`,
      undefined,
      () => this.demoStore.listPackEnvs(packId),
    );
    return res.envs ?? [];
  }

  async savePackEnv(packId: string, envId: string, input: SavePackEnvInput): Promise<PackEnvConfigView> {
    return this.request<PackEnvConfigView>(
      'PUT',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}`,
      input,
      () => this.demoStore.savePackEnv(packId, envId, input),
    );
  }

  async deployPackEnv(packId: string, envId: string, input: DeployEnvInput): Promise<PackEnvRelease> {
    const res = await this.request<{ release: PackEnvRelease }>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}/deploy`,
      input,
      () => this.demoStore.deployPackEnv(packId, envId, input),
    );
    return res.release;
  }

  async rollbackPackEnv(packId: string, envId: string, targetVersion?: string): Promise<PackEnvRelease> {
    const body = targetVersion?.trim() ? { target_version: targetVersion.trim() } : {};
    const res = await this.request<{ release: PackEnvRelease }>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/envs/${encodeURIComponent(envId)}/rollback`,
      body,
      () => this.demoStore.rollbackPackEnv(packId, envId, targetVersion),
    );
    return res.release;
  }

  async listReleaseRequests(params?: ListReleaseRequestsParams): Promise<ReleaseRequestItem[]> {
    const sp = new URLSearchParams();
    if (params?.status) sp.set('status', params.status);
    if (params?.pack_id) sp.set('pack_id', params.pack_id);
    if (params?.env_id) sp.set('env_id', params.env_id);
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    const res = await this.request<{ items: ReleaseRequestItem[] }>(
      'GET',
      `/control/v2/bizruntime/release-requests${qs}`,
      undefined,
      () => this.demoStore.listReleaseRequests(params),
    );
    return res.items ?? [];
  }

  async createReleaseRequest(payload: SubmitReleaseRequestInput): Promise<ReleaseRequestItem> {
    const res = await this.request<{ release_request: ReleaseRequestItem }>(
      'POST',
      '/control/v2/bizruntime/release-requests',
      payload,
      () => this.demoStore.createReleaseRequest(payload),
    );
    return res.release_request;
  }

  async approveReleaseRequest(
    id: string,
    payload: ApproveReleaseInput,
  ): Promise<{ release_request: ReleaseRequestItem; release: PackEnvRelease }> {
    return this.request<{ release_request: ReleaseRequestItem; release: PackEnvRelease }>(
      'POST',
      `/control/v2/bizruntime/release-requests/${encodeURIComponent(id)}/approve`,
      payload,
      () => this.demoStore.approveReleaseRequest(id, payload),
    );
  }

  async rejectReleaseRequest(id: string, payload: RejectReleaseInput): Promise<ReleaseRequestItem> {
    const res = await this.request<{ release_request: ReleaseRequestItem }>(
      'POST',
      `/control/v2/bizruntime/release-requests/${encodeURIComponent(id)}/reject`,
      payload,
      () => this.demoStore.rejectReleaseRequest(id, payload),
    );
    return res.release_request;
  }

  async revokePackVersion(packId: string, version: string, reason: string): Promise<PackVersionSummary> {
    const res = await this.request<{ version: PackVersionSummary }>(
      'POST',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/versions/${encodeURIComponent(version)}/revoke`,
      { reason },
      () => this.demoStore.revokePackVersion(packId, version, reason),
    );
    return res.version;
  }

  async listReleaseAudit(packId?: string, limit?: number): Promise<ReleaseAuditEvent[]> {
    const sp = new URLSearchParams();
    if (packId) sp.set('pack_id', packId);
    if (limit !== undefined && limit > 0) sp.set('limit', String(limit));
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    const res = await this.request<{ items: ReleaseAuditEvent[] }>(
      'GET',
      `/control/v2/bizruntime/release-audit${qs}`,
      undefined,
      () => this.demoStore.listReleaseAudit(packId),
    );
    return res.items ?? [];
  }

  async listKillSwitches(packId?: string): Promise<KillSwitchRule[]> {
    const qs = packId ? `?pack_id=${encodeURIComponent(packId)}` : '';
    const res = await this.request<{ items: KillSwitchRule[] }>(
      'GET',
      `/control/v2/bizruntime/kill-switches${qs}`,
      undefined,
      () => ({
        items: structuredClone(
          packId
            ? this.demoStore.state.killSwitches.filter((k) => k.pack_id === packId)
            : this.demoStore.state.killSwitches,
        ),
      }),
    );
    return res.items ?? [];
  }

  async upsertKillSwitch(input: UpsertKillSwitchInput): Promise<KillSwitchRule> {
    const res = await this.request<{ rule: KillSwitchRule }>(
      'PUT',
      '/control/v2/bizruntime/kill-switches',
      input,
      () => this.demoStore.upsertKillSwitch(input),
    );
    return res.rule;
  }

  async deleteKillSwitch(packId: string, opId = ''): Promise<{ deleted: boolean }> {
    const qs = new URLSearchParams({ pack_id: packId, op_id: opId }).toString();
    return this.request<{ deleted: boolean }>('DELETE', `/control/v2/bizruntime/kill-switches?${qs}`, undefined, () => {
      this.demoStore.state.killSwitches = this.demoStore.state.killSwitches.filter(
        (k) => !(k.pack_id === packId && k.op_id === opId),
      );
      return { deleted: true };
    });
  }

  async queryAudit(query: BizAuditQuery = {}): Promise<BizAuditListResponse> {
    const params = new URLSearchParams();
    (['pack_id', 'fde_user_id', 'op_id', 'kind'] as const).forEach((k) => {
      if (query[k]) params.set(k, String(query[k]));
    });
    if (query.limit !== undefined) params.set('limit', String(query.limit));
    if (query.offset !== undefined) params.set('offset', String(query.offset));
    const qs = params.toString() ? `?${params.toString()}` : '';
    return this.request<BizAuditListResponse>('GET', `/control/v2/bizruntime/audit${qs}`, undefined, () =>
      this.demoStore.queryAudit(query),
    );
  }

  async getPackContractStub(packId: string, version: string): Promise<PackContractStub> {
    const res = await this.request<PackContractStub | { stub: PackContractStub }>(
      'GET',
      `/control/v2/bizruntime/packs/${encodeURIComponent(packId)}/versions/${encodeURIComponent(version)}/contract-stub`,
      undefined,
      () => this.demoStore.getPackContractStub(packId, version),
    );
    return 'stub' in res && res.stub ? res.stub : (res as PackContractStub);
  }

  async listCapabilityGrants(params?: ListCapabilityGrantsParams): Promise<CapabilityGrantItem[]> {
    const sp = new URLSearchParams();
    if (params?.consumer_pack_id) sp.set('consumer_pack_id', params.consumer_pack_id);
    if (params?.provider_pack_id) sp.set('provider_pack_id', params.provider_pack_id);
    if (params?.include_revoked) sp.set('include_revoked', 'true');
    const qs = sp.toString() ? `?${sp.toString()}` : '';
    const res = await this.request<{ items: CapabilityGrantItem[] }>(
      'GET',
      `/control/v2/bizruntime/capability-grants${qs}`,
      undefined,
      () => this.demoStore.listCapabilityGrants(params),
    );
    return res.items ?? [];
  }

  async createCapabilityGrant(input: CreateCapabilityGrantInput): Promise<CapabilityGrantItem> {
    const res = await this.request<CapabilityGrantItem | { grant: CapabilityGrantItem }>(
      'POST',
      '/control/v2/bizruntime/capability-grants',
      input,
      () => this.demoStore.createCapabilityGrant(input),
    );
    return 'grant' in res && res.grant ? res.grant : (res as CapabilityGrantItem);
  }

  async revokeCapabilityGrant(id: string, reason?: string): Promise<CapabilityGrantItem> {
    const body = reason?.trim() ? { reason: reason.trim() } : undefined;
    const res = await this.request<CapabilityGrantItem | { grant: CapabilityGrantItem }>(
      'DELETE',
      `/control/v2/bizruntime/capability-grants/${encodeURIComponent(id)}`,
      body,
      () => this.demoStore.revokeCapabilityGrant(id, reason),
    );
    return 'grant' in res && res.grant ? res.grant : (res as CapabilityGrantItem);
  }
}

export function createBizRuntimeClient(options?: BizRuntimeClientOptions): BizRuntimeClient {
  return new BizRuntimeClient(options);
}
