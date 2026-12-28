/**
 * Pure Rust camelCase <-> TS view-model normalizers for Tauri IPC responses.
 */

import type {
  ChangeProposalView,
  LightingCheckCode,
  LightingCheckItem,
  MapNodeView,
  SourceFactView,
} from '../../types/workbench';

const CHECK_CODE_META: Record<
  LightingCheckCode,
  { label: string; jumpSection: NonNullable<LightingCheckItem['jumpSection']> }
> = {
  INVALID_ID_OR_DOMAIN: { label: '命名空间与业务域规范', jumpSection: 'permissions' },
  MISSING_PERMISSIONS: { label: '权限声明完备', jumpSection: 'permissions' },
  PIPELINE_CONTRACT_ERROR: { label: '编排契约与算子安全', jumpSection: 'pipeline' },
  WRITE_SAFETY_INCOMPLETE: {
    label: '写操作安全闭环（单写 + 回读 + 托管页）',
    jumpSection: 'surface_guardrails',
  },
  LOCKED_GLOBAL_KB_VIOLATION: {
    label: '公司强制合规红线校验',
    jumpSection: 'surface_guardrails',
  },
  UNREVIEWED_CHANGES: { label: '人工复核签字确认', jumpSection: 'review' },
};

export type RawMissingItem = Partial<LightingCheckItem> & {
  code: LightingCheckCode;
  message?: string;
  fieldPath?: string;
};

export function normalizeLightingCheckItem(raw: RawMissingItem): LightingCheckItem {
  const meta = CHECK_CODE_META[raw.code];
  return {
    code: raw.code,
    passed: raw.passed ?? false,
    label: raw.label || meta?.label || raw.code,
    detail: raw.detail ?? raw.message ?? '',
    jumpSection: raw.jumpSection ?? meta?.jumpSection,
  };
}

export function normalizeMapNodeView(
  raw: MapNodeView & { missing?: RawMissingItem[] },
): MapNodeView {
  return {
    ...raw,
    missing: Array.isArray(raw.missing) ? raw.missing.map(normalizeLightingCheckItem) : [],
  };
}

export function normalizeProposalView(
  raw: ChangeProposalView & { beforeJson?: unknown; proposedJson?: unknown },
): ChangeProposalView {
  return {
    ...raw,
    beforeValue: raw.beforeValue !== undefined ? raw.beforeValue : raw.beforeJson,
    proposedValue: raw.proposedValue !== undefined ? raw.proposedValue : raw.proposedJson,
  };
}

export function normalizeSourceFactView(
  raw: SourceFactView & { payloadJson?: unknown },
): SourceFactView {
  const rawPayload = raw.payload !== undefined ? raw.payload : raw.payloadJson;
  let payload: Record<string, unknown> = {};
  if (rawPayload && typeof rawPayload === 'object' && !Array.isArray(rawPayload)) {
    payload = rawPayload as Record<string, unknown>;
  } else if (typeof rawPayload === 'string' && rawPayload.trim()) {
    try {
      const parsed = JSON.parse(rawPayload);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        payload = parsed as Record<string, unknown>;
      }
    } catch {
      payload = { raw: rawPayload };
    }
  }
  return {
    ...raw,
    payload,
  };
}
