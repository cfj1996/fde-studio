import {
  demoCreateCapabilityGrant,
  demoGetPackContractStub,
  demoListCapabilityGrants,
  demoRevokeCapabilityGrant,
} from './bizRuntimeCapabilityDemo';
import {
  buildDemoConformanceReport,
  buildDemoDiffReport,
  createInitialDemoState,
  type DemoState,
} from './bizRuntimeDemoFixtures';
import { BizRuntimeApiError } from './bizRuntimeErrors';
import type {
  ApproveReleaseInput, AssignCandidateInput, BizAuditListResponse, BizAuditQuery,
  CapabilityGrantItem, CreateCapabilityGrantInput, DeployEnvInput, KillSwitchRule,
  ListCapabilityGrantsParams, ListReleaseRequestsParams, PackContractStub, PackDiffResponse,
  PackEnvConfigView, PackEnvOverview, PackEnvRelease, PackVersionSummary, ProdEnvConfigView,
  RejectReleaseInput, ReleaseAuditEvent, ReleaseRequestItem, SavePackEnvInput,
  SubmitReleaseRequestInput, TenantPackSlot, UploadPackResponse, UpsertKillSwitchInput,
  UpsertProdEnvInput,
} from './bizRuntimeTypes';

export { buildDemoConformanceReport, buildDemoDiffReport, createInitialDemoState };
export type { DemoState };

export class BizRuntimeDemoStore {
  readonly state: DemoState;

  constructor(initial?: DemoState) {
    this.state = initial ?? createInitialDemoState();
  }

  private findVersion(packId: string, version: string): PackVersionSummary | undefined {
    return this.state.packs.find((p) => p.pack_id === packId)?.versions.find((v) => v.version === version);
  }

  private isStagingVerified(packId: string, sha256: string): boolean {
    const envs = this.state.packEnvs[packId] ?? [];
    const staging = envs.find((e) => e.env_class === 'staging' || e.env_id === 'staging');
    if (!staging) return false;
    const candidates = [staging.release.active_version, staging.release.prev_version].filter(Boolean);
    return candidates.some((ver) => {
      const m = this.findVersion(packId, ver);
      return m && m.bundle_sha256 === sha256 && m.status !== 'revoked';
    });
  }

  private pushAudit(ev: Omit<ReleaseAuditEvent, 'event_id' | 'tenant_id' | 'created_at'>): void {
    this.state.releaseAudits.unshift({
      event_id: `raud_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 6)}`,
      tenant_id: 'tenant-demo',
      created_at: new Date().toISOString(),
      ...ev,
    });
  }

  uploadPack(filename: string): UploadPackResponse {
    const stem = filename.replace(/\.fdepack$/i, '');
    const packId = stem.split('-v')[0] || 'kp-mall';
    const version = stem.includes('-v') ? stem.split('-v')[1] : `0.${(this.state.packs[0]?.versions.length ?? 1) + 1}.0`;
    const summary: UploadPackResponse = {
      pack_id: packId, version, bundle_sha256: `sha256demo${Date.now().toString(16)}`,
      security_epoch: 2, prerelease: version.includes('-'), status: 'uploaded',
      uploaded_by: this.state.actor, uploaded_at: new Date().toISOString(),
    };
    const existing = this.state.packs.find((p) => p.pack_id === packId);
    if (existing) existing.versions.unshift(summary);
    else this.state.packs.push({ pack_id: packId, prod_version: '', prev_prod_version: '', candidate_version: '', candidate_testers: [], updated_by: this.state.actor, updated_at: summary.uploaded_at, versions: [summary] });
    this.pushAudit({ pack_id: packId, version, action: 'upload', actor: this.state.actor, bundle_sha256: summary.bundle_sha256 });
    return structuredClone(summary);
  }

  diffVersions(packId: string, fromVersion: string, toVersion: string): PackDiffResponse {
    const report = fromVersion === toVersion ? buildDemoDiffReport([]) : buildDemoDiffReport();
    return {
      pack_id: packId, from_version: fromVersion, to_version: toVersion,
      changes: report.changes, highest_risk: report.highest_risk,
      high_risk_count: report.high_risk_count, breaking_count: report.breaking_count,
    };
  }

  assignCandidate(packId: string, input: AssignCandidateInput): { slot: TenantPackSlot } {
    const t = this.state.packs.find((p) => p.pack_id === packId);
    if (!t) throw new BizRuntimeApiError('not_found', '业务包不存在', 404);
    t.candidate_version = input.version;
    t.candidate_testers = [...input.testers];
    t.updated_at = new Date().toISOString();
    return { slot: structuredClone(t) };
  }

  promoteCandidate(packId: string): { slot: TenantPackSlot } {
    const t = this.state.packs.find((p) => p.pack_id === packId);
    if (!t || !t.candidate_version) throw new BizRuntimeApiError('no_candidate', '当前无候选版本可转正', 400);
    t.prev_prod_version = t.prod_version;
    t.prod_version = t.candidate_version;
    t.candidate_version = '';
    t.candidate_testers = [];
    t.updated_at = new Date().toISOString();
    return { slot: structuredClone(t) };
  }

  rollbackProd(packId: string): { slot: TenantPackSlot } {
    const t = this.state.packs.find((p) => p.pack_id === packId);
    if (!t || !t.prev_prod_version) throw new BizRuntimeApiError('no_prev_version', '无历史正式版本可回滚', 400);
    [t.prod_version, t.prev_prod_version] = [t.prev_prod_version, t.prod_version];
    t.updated_at = new Date().toISOString();
    return { slot: structuredClone(t) };
  }

  saveProdEnv(packId: string, input: UpsertProdEnvInput): ProdEnvConfigView {
    const prev = this.state.envs[packId];
    const next: ProdEnvConfigView = {
      pack_id: packId, base_url: input.base_url, allowed_hosts: [...input.allowed_hosts],
      oauth_discovery_url: input.oauth_discovery_url, oauth_client_id: input.oauth_client_id,
      has_client_secret: Boolean(input.oauth_client_secret?.trim()) || Boolean(prev?.has_client_secret),
      permission_keys_path: input.permission_keys_path || '/api/permission-keys',
      context_defaults: { ...(input.context_defaults ?? {}) }, allow_private_net: Boolean(input.allow_private_net),
      updated_by: this.state.actor, updated_at: new Date().toISOString(),
    };
    this.state.envs[packId] = next;
    return structuredClone(next);
  }

  listPackEnvs(packId: string): { envs: PackEnvOverview[] } {
    const existing = this.state.packEnvs[packId];
    if (existing) return { envs: structuredClone(existing) };
    const mk = (id: 'test' | 'staging' | 'prod'): PackEnvOverview => ({
      env_id: id, env_class: id,
      config: { pack_id: packId, env_id: id, env_class: id, base_url: '', allowed_hosts: [], auth_mode: 'oauth2_1', oauth_discovery_url: '', oauth_client_id: '', has_client_secret: false, auth_header_name: '', auth_prefix: '', has_tenant_secret: false, permission_keys_path: '/api/permission-keys', context_defaults: {}, updated_by: '', updated_at: '' },
      release: { pack_id: packId, env_id: id, env_class: id, active_version: '', prev_version: '', candidate_version: '', candidate_testers: [], release_notes: '', breaking_acknowledged: false, updated_by: '', updated_at: '' },
    });
    this.state.packEnvs[packId] = [mk('test'), mk('staging'), mk('prod')];
    return { envs: structuredClone(this.state.packEnvs[packId]) };
  }

  savePackEnv(packId: string, envId: string, input: SavePackEnvInput): PackEnvConfigView {
    const list = this.state.packEnvs[packId] ?? [];
    const item = list.find((e) => e.env_id === envId);
    const next: PackEnvConfigView = {
      pack_id: packId, env_id: envId, env_class: input.env_class ?? (envId === 'prod' ? 'prod' : envId === 'staging' ? 'staging' : 'test'),
      base_url: input.base_url, allowed_hosts: [...input.allowed_hosts], auth_mode: input.auth_mode,
      oauth_discovery_url: input.oauth_discovery_url ?? '', oauth_client_id: input.oauth_client_id ?? '',
      has_client_secret: Boolean(input.oauth_client_secret?.trim()) || Boolean(item?.config.has_client_secret),
      auth_header_name: input.auth_header_name ?? '', auth_prefix: input.auth_prefix ?? '',
      has_tenant_secret: Boolean(input.tenant_secret?.trim()) || Boolean(item?.config.has_tenant_secret),
      permission_keys_path: input.permission_keys_path || '/api/permission-keys',
      context_defaults: { ...(input.context_defaults ?? {}) }, updated_by: this.state.actor, updated_at: new Date().toISOString(),
    };
    if (item) item.config = next;
    return structuredClone(next);
  }

  deployPackEnv(packId: string, envId: string, input: DeployEnvInput): { release: PackEnvRelease } {
    if (envId === 'prod' && input.version.includes('-')) {
      throw new BizRuntimeApiError('prerelease_forbidden_in_prod', '非生产版本禁止发布到生产环境', 400);
    }
    const verMeta = this.findVersion(packId, input.version);
    if (verMeta?.status === 'revoked') {
      throw new BizRuntimeApiError('version_revoked', `版本 ${packId}@${input.version} 已被吊销`, 409);
    }
    const item = (this.state.packEnvs[packId] ?? []).find((e) => e.env_id === envId);
    if (!item) throw new BizRuntimeApiError('not_found', '目标环境不存在', 404);
    const now = new Date().toISOString();
    if (input.candidate_only) {
      item.release.candidate_version = input.version;
      item.release.candidate_testers = [...(input.candidate_testers ?? [])];
    } else {
      if (item.release.active_version && item.release.active_version !== input.version) {
        item.release.prev_version = item.release.active_version;
      }
      item.release.active_version = input.version;
    }
    item.release.release_notes = input.release_notes ?? '';
    item.release.updated_at = now;
    if (envId === 'prod') {
      const pack = this.state.packs.find((p) => p.pack_id === packId);
      if (pack) {
        pack.prod_version = item.release.active_version;
        pack.prev_prod_version = item.release.prev_version;
      }
    }
    this.pushAudit({ pack_id: packId, version: input.version, env_id: envId, action: 'deploy', actor: this.state.actor, bundle_sha256: verMeta?.bundle_sha256 });
    return { release: structuredClone(item.release) };
  }

  rollbackPackEnv(packId: string, envId: string, targetVersion?: string): { release: PackEnvRelease } {
    const item = (this.state.packEnvs[packId] ?? []).find((e) => e.env_id === envId);
    const dest = targetVersion?.trim() || item?.release.prev_version || '';
    if (!item || !dest) throw new BizRuntimeApiError('no_prev_version', '该环境无历史版本可回滚', 400);
    const meta = this.findVersion(packId, dest);
    if (meta?.status === 'revoked') {
      throw new BizRuntimeApiError('version_revoked', `目标版本 ${dest} 已被吊销，禁止回滚`, 409);
    }
    item.release.prev_version = item.release.active_version;
    item.release.active_version = dest;
    item.release.updated_at = new Date().toISOString();
    if (envId === 'prod') {
      const pack = this.state.packs.find((p) => p.pack_id === packId);
      if (pack) {
        pack.prev_prod_version = item.release.prev_version;
        pack.prod_version = item.release.active_version;
      }
    }
    this.pushAudit({ pack_id: packId, version: dest, env_id: envId, action: 'rollback', actor: this.state.actor, bundle_sha256: meta?.bundle_sha256 });
    return { release: structuredClone(item.release) };
  }

  listReleaseRequests(params?: ListReleaseRequestsParams): { items: ReleaseRequestItem[] } {
    const items = this.state.releaseRequests.filter((r) =>
      (!params?.status || r.status === params.status) &&
      (!params?.pack_id || r.pack_id === params.pack_id) &&
      (!params?.env_id || r.env_id === params.env_id),
    );
    return { items: structuredClone(items) };
  }

  createReleaseRequest(input: SubmitReleaseRequestInput): { release_request: ReleaseRequestItem } {
    const envId = (input.env_id || 'prod').trim();
    if (envId === 'prod' && input.version.includes('-')) {
      throw new BizRuntimeApiError('prerelease_forbidden_in_prod', '非生产版本禁止提交生产审核', 400);
    }
    const meta = this.findVersion(input.pack_id, input.version);
    if (!meta) throw new BizRuntimeApiError('not_found', '目标业务包版本不存在', 404);
    if (meta.status === 'revoked') throw new BizRuntimeApiError('version_revoked', '已吊销版本无法提交发布审核', 409);
    const curEnv = (this.state.packEnvs[input.pack_id] ?? []).find((e) => e.env_id === envId);
    const diffSummary = curEnv?.release.active_version && curEnv.release.active_version !== input.version
      ? buildDemoDiffReport() : buildDemoDiffReport([]);
    const req: ReleaseRequestItem = {
      id: `rel_${Date.now().toString(16)}`, tenant_id: 'tenant-demo',
      pack_id: input.pack_id, version: input.version, env_id: envId,
      bundle_sha256: meta.bundle_sha256, status: 'pending_review',
      candidate_only: Boolean(input.candidate_only), candidate_testers: [...(input.candidate_testers ?? [])],
      release_notes: input.release_notes?.trim() || meta.release_notes || '',
      risk_level: diffSummary.highest_risk ?? 'low', diff_summary: diffSummary,
      staging_verified: this.isStagingVerified(input.pack_id, meta.bundle_sha256),
      emergency_override: false, requested_by: this.state.actor, requested_at: new Date().toISOString(),
    };
    this.state.releaseRequests.unshift(req);
    this.pushAudit({ pack_id: req.pack_id, version: req.version, env_id: req.env_id, request_id: req.id, action: 'submit_review', actor: req.requested_by, bundle_sha256: req.bundle_sha256, risk_level: req.risk_level });
    return { release_request: structuredClone(req) };
  }

  approveReleaseRequest(id: string, input: ApproveReleaseInput): { release_request: ReleaseRequestItem; release: PackEnvRelease } {
    const req = this.state.releaseRequests.find((r) => r.id === id);
    if (!req) throw new BizRuntimeApiError('not_found', '发布单不存在', 404);
    if (req.status !== 'pending_review') throw new BizRuntimeApiError('invalid_release_state', '发布单不处于待审核状态', 409);
    if (req.requested_by.toLowerCase() === this.state.actor.toLowerCase()) {
      throw new BizRuntimeApiError('sod_violation', 'separation of duties violation: reviewer cannot approve own release request', 403);
    }
    const meta = this.findVersion(req.pack_id, req.version);
    if (meta?.status === 'revoked') throw new BizRuntimeApiError('version_revoked', '版本已吊销，无法批准', 409);
    if (req.env_id === 'prod' && !req.staging_verified && (!input.emergency_override || !input.override_reason?.trim())) {
      throw new BizRuntimeApiError('staging_verification_required', 'prod release requires staging verification or emergency override with reason', 409);
    }
    if ((req.diff_summary?.high_risk_count ?? 0) > 0 && !input.confirm_high_risk) {
      throw new BizRuntimeApiError('high_risk_confirm_required', '高危变更必须确认 confirm_high_risk', 409, undefined, req.diff_summary);
    }
    const effNotes = input.release_notes?.trim() || req.release_notes;
    const decisionNote = input.decision_note?.trim() || '';
    if (!effNotes && !decisionNote) throw new BizRuntimeApiError('invalid_input', '批准时须提供发布说明或审批意见', 400);
    const { release } = this.deployPackEnv(req.pack_id, req.env_id, {
      version: req.version, candidate_only: input.candidate_only ?? req.candidate_only,
      candidate_testers: input.candidate_testers ?? req.candidate_testers, release_notes: effNotes, confirm_breaking: true,
    });
    req.status = (input.candidate_only ?? req.candidate_only) ? 'approved' : 'active';
    req.reviewed_by = this.state.actor;
    req.reviewed_at = new Date().toISOString();
    req.decision_note = decisionNote;
    req.emergency_override = Boolean(input.emergency_override);
    req.override_reason = input.override_reason?.trim();
    this.pushAudit({ pack_id: req.pack_id, version: req.version, env_id: req.env_id, request_id: req.id, action: 'approve', actor: this.state.actor, bundle_sha256: req.bundle_sha256, risk_level: req.risk_level, detail: { decision_note: decisionNote } });
    return { release_request: structuredClone(req), release };
  }

  rejectReleaseRequest(id: string, input: RejectReleaseInput): { release_request: ReleaseRequestItem } {
    const req = this.state.releaseRequests.find((r) => r.id === id);
    if (!req) throw new BizRuntimeApiError('not_found', '发布单不存在', 404);
    if (req.status !== 'pending_review') throw new BizRuntimeApiError('invalid_release_state', '发布单不处于待审核状态', 409);
    const note = input.decision_note?.trim() ?? '';
    if (!note) throw new BizRuntimeApiError('invalid_input', '驳回必须填写原因', 400);
    req.status = 'rejected';
    req.reviewed_by = this.state.actor;
    req.reviewed_at = new Date().toISOString();
    req.decision_note = note;
    this.pushAudit({ pack_id: req.pack_id, version: req.version, env_id: req.env_id, request_id: req.id, action: 'reject', actor: this.state.actor, bundle_sha256: req.bundle_sha256, risk_level: req.risk_level, detail: { decision_note: note } });
    return { release_request: structuredClone(req) };
  }

  revokePackVersion(packId: string, version: string, reason: string): { version: PackVersionSummary } {
    const trimmed = reason.trim();
    if (!trimmed) throw new BizRuntimeApiError('invalid_input', '吊销原因不能为空', 400);
    const meta = this.findVersion(packId, version);
    if (!meta) throw new BizRuntimeApiError('not_found', '版本不存在', 404);
    const now = new Date().toISOString();
    meta.status = 'revoked';
    meta.revoked_by = this.state.actor;
    meta.revoked_at = now;
    meta.revoked_reason = trimmed;
    this.state.releaseRequests.forEach((r) => {
      if (r.pack_id === packId && r.version === version && r.status === 'pending_review') {
        r.status = 'cancelled';
        r.decision_note = `version revoked: ${trimmed}`;
        r.reviewed_at = now;
      }
    });
    this.pushAudit({ pack_id: packId, version, action: 'revoke', actor: this.state.actor, bundle_sha256: meta.bundle_sha256, detail: { reason: trimmed } });
    return { version: structuredClone(meta) };
  }

  listReleaseAudit(packId?: string): { items: ReleaseAuditEvent[] } {
    const items = packId ? this.state.releaseAudits.filter((e) => e.pack_id === packId) : this.state.releaseAudits;
    return { items: structuredClone(items) };
  }

  upsertKillSwitch(input: UpsertKillSwitchInput): { rule: KillSwitchRule } {
    const opId = (input.op_id ?? '').trim();
    const rule: KillSwitchRule = { pack_id: input.pack_id, op_id: opId, mode: input.mode, source: 'manual', reason: input.reason, updated_by: this.state.actor, updated_at: new Date().toISOString() };
    const idx = this.state.killSwitches.findIndex((k) => k.pack_id === input.pack_id && k.op_id === opId);
    if (idx >= 0) this.state.killSwitches[idx] = rule;
    else this.state.killSwitches.unshift(rule);
    return { rule: structuredClone(rule) };
  }

  queryAudit(query: BizAuditQuery): BizAuditListResponse {
    const items = this.state.audits.filter((r) =>
      (!query.pack_id || r.pack_id === query.pack_id) &&
      (!query.fde_user_id || r.fde_user_id.includes(query.fde_user_id)) &&
      (!query.op_id || r.op_id.includes(query.op_id)) &&
      (!query.kind || r.kind === query.kind),
    );
    return { items: structuredClone(items), total: items.length };
  }

  getPackContractStub(packId: string, version: string): PackContractStub {
    return demoGetPackContractStub(this.state, packId, version);
  }

  listCapabilityGrants(params?: ListCapabilityGrantsParams): { items: CapabilityGrantItem[] } {
    return demoListCapabilityGrants(this.state, params);
  }

  createCapabilityGrant(input: CreateCapabilityGrantInput): CapabilityGrantItem {
    return demoCreateCapabilityGrant(this.state, input);
  }

  revokeCapabilityGrant(id: string, reason?: string): CapabilityGrantItem {
    return demoRevokeCapabilityGrant(this.state, id, reason);
  }
}
