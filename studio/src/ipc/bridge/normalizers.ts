/**
 * Pure Rust camelCase <-> TS view-model normalizers for Tauri IPC responses.
 */

import type {
  ChangeProposalView,
  JumpSection,
  LightingCheckCode,
  LightingCheckItem,
  MapNodeView,
  SourceFactView,
} from '../../types/workbench';

const CHECK_CODE_META: Record<
  LightingCheckCode,
  { label: string; jumpSection: JumpSection }
> = {
  INVALID_ID_OR_DOMAIN: { label: '标识或所属域不合法', jumpSection: 'basic' },
  MISSING_PERMISSIONS: { label: '缺权限标识', jumpSection: 'permissions' },
  PIPELINE_CONTRACT_ERROR: { label: '接口调用链契约错误', jumpSection: 'pipeline' },
  WRITE_SAFETY_INCOMPLETE: {
    label: '写操作缺审批或回读规则',
    jumpSection: 'surface_guardrails',
  },
  LOCKED_GLOBAL_KB_VIOLATION: {
    label: '违反公司知识库锁定规则',
    jumpSection: 'knowledge',
  },
  UNREVIEWED_CHANGES: { label: '待人工确认', jumpSection: 'review' },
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
