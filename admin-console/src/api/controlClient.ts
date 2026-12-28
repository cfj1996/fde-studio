import { ControlApiError, evaluateEnvMatch, isValidFormalSemver } from './controlErrors';
import { MockControlStore } from './mockStore';
import type {
  ActivateKillSwitchInput,
  ApproveSubmissionPayload,
  AuditQueryFilter,
  AuditRecordDTO,
  CanaryStrategy,
  ConnectorDTO,
  HubEnvironment,
  HubStatusSummaryDTO,
  IdentityOpsSnapshotDTO,
  InstalledPackDTO,
  KeyRotationResultDTO,
  KillSwitchDTO,
  LegacyUserMappingDTO,
  ManualReviewDecision,
  ManualReviewLockDTO,
  PackGovernanceSnapshotDTO,
  PackSubmissionDTO,
  PermissionProbeResultDTO,
  PlatformAdminDTO,
  PlatformAdminRole,
  RevocationRecordDTO,
  RuleDocumentDTO,
  RuleDocumentRevisionDTO,
  UpsertConnectorInput,
  UpsertKnowledgeDocPayload,
  UpsertLegacyMappingInput,
} from './types';

export { ControlApiError, evaluateEnvMatch, isValidFormalSemver };
export * from './types';

export interface ControlClientOptions {
  baseUrl?: string;
  adminToken?: string;
  mode?: 'live' | 'demo';
  fallbackToDemoOnNetworkError?: boolean;
  initialHubEnv?: HubEnvironment;
  fetchImpl?: typeof fetch;
}

export class ControlPlaneClient {
  private baseUrl: string;
  private adminToken: string;
  private mode: 'live' | 'demo';
  private fallbackToDemoOnNetworkError: boolean;
  private readonly fetchImpl: typeof fetch;
  private readonly mockStore: MockControlStore;

  constructor(options: ControlClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? '').replace(/\/+$/, '');
    this.adminToken = options.adminToken ?? '';
    this.mode = options.mode ?? 'demo';
    this.fallbackToDemoOnNetworkError = options.fallbackToDemoOnNetworkError ?? true;
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
    this.mockStore = new MockControlStore(options.initialHubEnv ?? 'prod');
  }

  getMode(): 'live' | 'demo' {
    return this.mode;
  }

  configure(partial: {
    baseUrl?: string;
    adminToken?: string;
    mode?: 'live' | 'demo';
  }): void {
    if (partial.baseUrl !== undefined) {
      this.baseUrl = partial.baseUrl.replace(/\/+$/, '');
    }
    if (partial.adminToken !== undefined) {
      this.adminToken = partial.adminToken;
    }
    if (partial.mode !== undefined) {
      this.mode = partial.mode;
    }
  }

  setDemoHubEnv(env: HubEnvironment): void {
    this.mockStore.setHubEnv(env);
  }

  private async request<T>(
    method: string,
    path: string,
    body: unknown,
    demoFallback: () => T,
  ): Promise<T> {
    if (this.mode === 'demo') {
      return demoFallback();
    }

    const headers: Record<string, string> = {
      Accept: 'application/json',
      'X-Hub-Trace-Id': `admin-ui-${Date.now().toString(36)}`,
    };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
    }
    if (this.adminToken) {
      headers.Authorization = `Bearer ${this.adminToken}`;
    }

    try {
      const res = await this.fetchImpl(`${this.baseUrl}${path}`, {
        method,
        headers,
        body: body !== undefined ? JSON.stringify(body) : undefined,
      });

      if (!res.ok) {
        let code = `HTTP_${res.status}`;
        let message = res.statusText || 'Control Plane request failed';
        try {
          const payload = (await res.json()) as { code?: string; error?: string; message?: string };
          code = payload.code ?? payload.error ?? code;
          message = payload.message ?? payload.error ?? message;
        } catch {
          // keep default HTTP status error
        }
        throw new ControlApiError(res.status, code, message);
      }

      if (res.status === 204) {
        return undefined as T;
      }

      return (await res.json()) as T;
    } catch (err) {
      if (err instanceof ControlApiError) {
        throw err;
      }
      if (this.fallbackToDemoOnNetworkError) {
        this.mode = 'demo';
        return demoFallback();
      }
      throw new ControlApiError(
        0,
        'ErrHubUnreachable',
        err instanceof Error ? err.message : 'Unable to reach Enterprise Hub Control Plane',
      );
    }
  }

  async getStatusSummary(): Promise<HubStatusSummaryDTO> {
    return this.request('GET', '/control/v1/status', undefined, () =>
      this.mockStore.getStatusSummary(),
    );
  }

  // --- Workspace 1: Connectors & Secrets ---

  async listConnectors(): Promise<ConnectorDTO[]> {
    const raw = await this.request<ConnectorDTO[] | { connectors?: ConnectorDTO[] }>(
      'GET',
      '/control/v1/connectors',
      undefined,
      () => this.mockStore.listConnectors(),
    );
    return Array.isArray(raw) ? raw : (raw?.connectors ?? []);
  }

  async upsertConnector(input: UpsertConnectorInput): Promise<ConnectorDTO> {
    return this.request(
      'PUT',
      `/control/v1/connectors/${encodeURIComponent(input.id)}`,
      input,
      () => this.mockStore.upsertConnector(input),
    );
  }

  async rotateConnectorKey(connectorId: string): Promise<KeyRotationResultDTO> {
    return this.request(
      'POST',
      `/control/v1/connectors/${encodeURIComponent(connectorId)}/rotate-key`,
      {},
      () => this.mockStore.rotateConnectorKey(connectorId),
    );
  }

  async probeUserPermissions(
    connectorId: string,
    userId: string,
  ): Promise<PermissionProbeResultDTO> {
    return this.request(
      'POST',
      `/control/v1/connectors/${encodeURIComponent(connectorId)}/probe-permissions`,
      { userId, bypassCache: true },
      () => this.mockStore.probeUserPermissions(connectorId, userId),
    );
  }

  // --- Workspace 2: Packs & Release Governance ---

  async getPackGovernance(): Promise<PackGovernanceSnapshotDTO> {
    return this.request('GET', '/control/v1/packs', undefined, () =>
      this.mockStore.getPackGovernance(),
    );
  }

  async installPack(releaseId: string): Promise<InstalledPackDTO> {
    return this.request('POST', '/control/v1/packs/install', { releaseId }, () =>
      this.mockStore.installPack(releaseId),
    );
  }

  async updateCanaryRollout(
    packId: string,
    canaryVersion: string,
    strategy: CanaryStrategy,
  ): Promise<InstalledPackDTO> {
    return this.request(
      'POST',
      `/control/v1/packs/${encodeURIComponent(packId)}/canary`,
      { canaryVersion, strategy },
      () => this.mockStore.updateCanaryRollout(packId, canaryVersion, strategy),
    );
  }

  async rollbackPack(packId: string): Promise<InstalledPackDTO> {
    return this.request(
      'POST',
      `/control/v1/packs/${encodeURIComponent(packId)}/rollback`,
      {},
      () => this.mockStore.rollbackPack(packId),
    );
  }

  // --- Workspace 3: Identity & Platform Ops (ZERO business role table) ---

  async getIdentityOps(): Promise<IdentityOpsSnapshotDTO> {
    return this.request('GET', '/control/v1/identity/ops', undefined, () =>
      this.mockStore.getIdentityOps(),
    );
  }

  async upsertLegacyMapping(input: UpsertLegacyMappingInput): Promise<LegacyUserMappingDTO> {
    return this.request('PUT', '/control/v1/identity/user-mappings', input, () =>
      this.mockStore.upsertLegacyMapping(input),
    );
  }

  async deleteLegacyMapping(id: string): Promise<void> {
    return this.request(
      'DELETE',
      `/control/v1/identity/user-mappings/${encodeURIComponent(id)}`,
      undefined,
      () => this.mockStore.deleteLegacyMapping(id),
    );
  }

  async updatePlatformAdminRole(
    userId: string,
    role: PlatformAdminRole,
  ): Promise<PlatformAdminDTO> {
    return this.request(
      'PATCH',
      `/control/v1/identity/platform-admins/${encodeURIComponent(userId)}`,
      { role },
      () => this.mockStore.updatePlatformAdminRole(userId, role),
    );
  }

  async revokeUserEpoch(userId: string, reason: string): Promise<RevocationRecordDTO> {
    return this.request(
      'POST',
      `/control/v1/users/${encodeURIComponent(userId)}/revoke`,
      { reason },
      () => this.mockStore.revokeUserEpoch(userId, reason),
    );
  }

  // --- Workspace 4: Audit, Manual Review & Kill-Switch ---

  async listAuditLogs(filter?: AuditQueryFilter): Promise<AuditRecordDTO[]> {
    const params = new URLSearchParams();
    if (filter?.traceId) params.set('trace_id', filter.traceId);
    if (filter?.outcome && filter.outcome !== 'all') params.set('outcome', filter.outcome);
    if (filter?.packId) params.set('pack_id', filter.packId);
    const qs = params.toString() ? `?${params.toString()}` : '';

    const raw = await this.request<AuditRecordDTO[] | { records?: AuditRecordDTO[]; audit?: AuditRecordDTO[] }>(
      'GET',
      `/control/v1/audit${qs}`,
      undefined,
      () => this.mockStore.listAuditLogs(filter),
    );
    return Array.isArray(raw) ? raw : (raw?.records ?? raw?.audit ?? []);
  }

  async listManualReviewLocks(): Promise<ManualReviewLockDTO[]> {
    const raw = await this.request<ManualReviewLockDTO[] | { locks?: ManualReviewLockDTO[]; changes?: ManualReviewLockDTO[] }>(
      'GET',
      '/control/v1/changes/manual-review',
      undefined,
      () => this.mockStore.listManualReviewLocks(),
    );
    return Array.isArray(raw) ? raw : (raw?.locks ?? raw?.changes ?? []);
  }

  async resolveManualReview(
    changeId: string,
    decision: ManualReviewDecision,
    note: string,
  ): Promise<ManualReviewLockDTO> {
    return this.request(
      'POST',
      `/control/v1/changes/${encodeURIComponent(changeId)}/resolve-manual`,
      { decision, note },
      () => this.mockStore.resolveManualReview(changeId, decision, note),
    );
  }

  async listKillSwitches(): Promise<KillSwitchDTO[]> {
    const raw = await this.request<KillSwitchDTO[] | { kill_switches?: KillSwitchDTO[]; killSwitches?: KillSwitchDTO[] }>(
      'GET',
      '/control/v1/kill-switches',
      undefined,
      () => this.mockStore.listKillSwitches(),
    );
    return Array.isArray(raw) ? raw : (raw?.kill_switches ?? raw?.killSwitches ?? []);
  }

  async activateKillSwitch(input: ActivateKillSwitchInput): Promise<KillSwitchDTO> {
    return this.request('POST', '/control/v1/kill-switches', input, () =>
      this.mockStore.activateKillSwitch(input),
    );
  }

  async deactivateKillSwitch(id: string): Promise<KillSwitchDTO> {
    return this.request(
      'DELETE',
      `/control/v1/kill-switches/${encodeURIComponent(id)}`,
      undefined,
      () => this.mockStore.deactivateKillSwitch(id),
    );
  }

  // --- Workspace 5: Pack Submissions Review Queue ---

  async listSubmissions(): Promise<PackSubmissionDTO[]> {
    const raw = await this.request<PackSubmissionDTO[] | { submissions?: PackSubmissionDTO[] }>(
      'GET',
      '/control/v1/submissions',
      undefined,
      () => this.mockStore.listSubmissions(),
    );
    return Array.isArray(raw) ? raw : (raw.submissions ?? []);
  }

  async getSubmission(id: string): Promise<PackSubmissionDTO> {
    const raw = await this.request<PackSubmissionDTO | { submission: PackSubmissionDTO }>(
      'GET',
      `/control/v1/submissions/${encodeURIComponent(id)}`,
      undefined,
      () => this.mockStore.getSubmission(id),
    );
    return 'submission' in raw && raw.submission ? raw.submission : (raw as PackSubmissionDTO);
  }

  async approveSubmission(
    id: string,
    payload: ApproveSubmissionPayload,
  ): Promise<PackSubmissionDTO> {
    const body: ApproveSubmissionPayload = {
      formal_version: payload.formal_version,
      env: payload.env,
      knowledge_resolutions: payload.knowledge_resolutions ?? {},
    };
    const raw = await this.request<PackSubmissionDTO | { submission: PackSubmissionDTO }>(
      'POST',
      `/control/v1/submissions/${encodeURIComponent(id)}/approve`,
      body,
      () => this.mockStore.approveSubmission(id, body),
    );
    return 'submission' in raw && raw.submission ? raw.submission : (raw as PackSubmissionDTO);
  }

  async rejectSubmission(id: string, reason: string): Promise<PackSubmissionDTO> {
    const raw = await this.request<PackSubmissionDTO | { submission: PackSubmissionDTO }>(
      'POST',
      `/control/v1/submissions/${encodeURIComponent(id)}/reject`,
      { reason },
      () => this.mockStore.rejectSubmission(id, reason),
    );
    return 'submission' in raw && raw.submission ? raw.submission : (raw as PackSubmissionDTO);
  }

  // --- Workspace 6: Governed Rule Knowledge Base ---

  async listKnowledgeDocs(): Promise<RuleDocumentDTO[]> {
    const raw = await this.request<RuleDocumentDTO[] | { docs?: RuleDocumentDTO[] }>(
      'GET',
      '/control/v1/knowledge/docs',
      undefined,
      () => this.mockStore.listKnowledgeDocs(),
    );
    return Array.isArray(raw) ? raw : (raw.docs ?? []);
  }

  async upsertKnowledgeDoc(
    docId: string,
    payload: UpsertKnowledgeDocPayload,
  ): Promise<RuleDocumentDTO> {
    const raw = await this.request<RuleDocumentDTO | { doc: RuleDocumentDTO }>(
      'PUT',
      `/control/v1/knowledge/docs/${encodeURIComponent(docId)}`,
      payload,
      () => this.mockStore.upsertKnowledgeDoc(docId, payload),
    );
    return 'doc' in raw && raw.doc ? raw.doc : (raw as RuleDocumentDTO);
  }

  async listKnowledgeRevisions(docId: string): Promise<RuleDocumentRevisionDTO[]> {
    const raw = await this.request<
      RuleDocumentRevisionDTO[] | { revisions?: RuleDocumentRevisionDTO[] }
    >(
      'GET',
      `/control/v1/knowledge/docs/${encodeURIComponent(docId)}/revisions`,
      undefined,
      () => this.mockStore.listKnowledgeRevisions(docId),
    );
    return Array.isArray(raw) ? raw : (raw.revisions ?? []);
  }
}

export function createControlClient(options?: ControlClientOptions): ControlPlaneClient {
  return new ControlPlaneClient(options);
}
