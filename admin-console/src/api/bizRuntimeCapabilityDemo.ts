import type { DemoState } from './bizRuntimeDemoFixtures';
import { BizRuntimeApiError } from './bizRuntimeErrors';
import type {
  CapabilityGrantItem,
  CreateCapabilityGrantInput,
  ListCapabilityGrantsParams,
  PackContractStub,
} from './bizRuntimeTypes';

export function hasWildcardExport(exportsList: string[]): boolean {
  return exportsList.some((item) => {
    const trimmed = item.trim();
    return trimmed === '*' || trimmed.includes('*');
  });
}

export function demoGetPackContractStub(
  state: DemoState,
  packId: string,
  version: string,
): PackContractStub {
  const pack = state.packs.find((p) => p.pack_id === packId);
  const meta = pack?.versions.find((v) => v.version === version);
  if (!meta) {
    throw new BizRuntimeApiError('not_found', `未找到业务包版本 ${packId}@${version}`, 404);
  }
  if (meta.status === 'revoked') {
    throw new BizRuntimeApiError('version_revoked', `版本 ${packId}@${version} 已被吊销，无法查看类型存根`, 409);
  }
  const key = `${packId}@${version}`;
  const existing = state.contractStubs[key];
  if (existing) {
    return structuredClone(existing);
  }
  return {
    pack_id: packId,
    version,
    bundle_sha256: meta.bundle_sha256,
    exported_contract_sha256: `sha256:${meta.bundle_sha256.slice(0, 32)}`,
    exports: {},
  };
}

export function demoListCapabilityGrants(
  state: DemoState,
  params?: ListCapabilityGrantsParams,
): { items: CapabilityGrantItem[] } {
  const includeRevoked = Boolean(params?.include_revoked);
  const items = state.capabilityGrants.filter((g) => {
    if (params?.consumer_pack_id && g.consumer_pack_id !== params.consumer_pack_id) return false;
    if (params?.provider_pack_id && g.provider_pack_id !== params.provider_pack_id) return false;
    if (!includeRevoked && g.revoked_at) return false;
    return true;
  });
  return { items: structuredClone(items) };
}

export function demoCreateCapabilityGrant(
  state: DemoState,
  input: CreateCapabilityGrantInput,
): CapabilityGrantItem {
  const consumer = input.consumer_pack_id?.trim() ?? '';
  const provider = input.provider_pack_id?.trim() ?? '';
  const allowed = Array.from(
    new Set((input.allowed_exports ?? []).map((e) => e.trim()).filter(Boolean)),
  );
  if (!consumer || !provider) {
    throw new BizRuntimeApiError('invalid_input', '消费方与提供方业务包 ID 不能为空', 400);
  }
  if (consumer === provider) {
    throw new BizRuntimeApiError('invalid_input', '消费方业务包不能与提供方业务包相同', 400);
  }
  if (allowed.length === 0) {
    throw new BizRuntimeApiError('invalid_input', '至少需要指定一项允许调用的导出能力', 400);
  }
  if (hasWildcardExport(allowed)) {
    throw new BizRuntimeApiError(
      'wildcard_forbidden',
      '禁止使用通配符 "*" 授权，必须逐项指定导出能力名称',
      400,
    );
  }
  const grant: CapabilityGrantItem = {
    id: `cgrant_${Date.now().toString(16)}_${Math.random().toString(16).slice(2, 6)}`,
    tenant_id: 'tenant-demo',
    consumer_pack_id: consumer,
    provider_pack_id: provider,
    provider_version: input.provider_version?.trim() || undefined,
    allowed_exports: allowed,
    granted_by: state.actor,
    granted_at: new Date().toISOString(),
  };
  state.capabilityGrants.unshift(grant);
  return structuredClone(grant);
}

export function demoRevokeCapabilityGrant(
  state: DemoState,
  id: string,
  reason?: string,
): CapabilityGrantItem {
  const grant = state.capabilityGrants.find((g) => g.id === id);
  if (!grant) {
    throw new BizRuntimeApiError('not_found', '跨包能力授权记录不存在', 404);
  }
  if (grant.revoked_at) {
    throw new BizRuntimeApiError('already_revoked', '该授权记录已处于吊销状态', 409);
  }
  grant.revoked_at = new Date().toISOString();
  grant.revoked_by = state.actor;
  grant.revoked_reason = reason?.trim() || '管理员主动吊销';
  return structuredClone(grant);
}
