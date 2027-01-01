import type {
  A2UIView,
  ApprovalPlanView,
  ConfirmMessagePayload,
  ExecutionReceipt,
  PackCatalogSummary,
  TimelineAttachmentRef,
  TimelineMessage,
} from '@fde/a2ui-kit';
import type { QuickSkillOption } from '../components/biz/TimelineComposer';

export interface DisambiguateCandidate {
  id: string;
  label: string;
  fields?: Record<string, string>;
}

export interface FallbackPrompt {
  section_aspect: string;
  field: string;
  title: string;
  hint?: string;
  options?: string[];
}

export const COMPOSER_DRAFT_STORAGE_KEY = 'fde_agent_composer_draft';

export function loadSavedComposerDraft(): string {
  if (typeof window === 'undefined') return '';
  try {
    return window.sessionStorage.getItem(COMPOSER_DRAFT_STORAGE_KEY) ?? '';
  } catch {
    return '';
  }
}

export function persistComposerDraft(value: string): void {
  if (typeof window === 'undefined') return;
  try {
    if (value) {
      window.sessionStorage.setItem(COMPOSER_DRAFT_STORAGE_KEY, value);
    } else {
      window.sessionStorage.removeItem(COMPOSER_DRAFT_STORAGE_KEY);
    }
  } catch {
    // Ignore storage errors in restricted contexts.
  }
}

export function deriveQuickSkillsFromPacks(packs: PackCatalogSummary[]): QuickSkillOption[] {
  const skills: QuickSkillOption[] = [];
  const seen = new Set<string>();
  for (const pack of packs) {
    for (const op of pack.top_ops ?? []) {
      const key = `${pack.pack_id}:${op.op_id}`;
      if (seen.has(key)) continue;
      seen.add(key);
      skills.push({
        id: key,
        command: `/${op.op_id}`,
        label: op.title || op.op_id,
        packId: pack.pack_id,
        opId: op.op_id,
        description: pack.title || pack.pack_id,
      });
      if (skills.length >= 12) return skills;
    }
  }
  return skills;
}

export function extractMessageContent(msg: TimelineMessage): string {
  if (typeof msg.content === 'string' && msg.content.length > 0) return msg.content;
  const p = msg.payload;
  if (p && typeof p.content === 'string') return p.content;
  if (p && typeof p.text === 'string') return p.text;
  return '';
}

export function extractConfirmPayload(msg: TimelineMessage): {
  confirm?: ConfirmMessagePayload;
  superseded?: boolean;
  executed?: boolean;
} {
  const p = msg.payload ?? {};
  const confirm = (p.confirm as ConfirmMessagePayload | undefined) ?? undefined;
  return {
    confirm,
    superseded: Boolean(p.confirm_superseded),
    executed: Boolean(p.confirm_executed),
  };
}

export function extractApprovalPayload(msg: TimelineMessage): ApprovalPlanView | undefined {
  const p = msg.payload ?? {};
  if (p.approval && typeof p.approval === 'object') return p.approval as ApprovalPlanView;
  if (typeof p.approval_id === 'string') return p as unknown as ApprovalPlanView;
  return undefined;
}

export function extractExecutionReceipt(msg: TimelineMessage): ExecutionReceipt | undefined {
  const p = msg.payload ?? {};
  const raw = (p.execution_report ?? p.receipt) as ExecutionReceipt | undefined;
  if (!raw || typeof raw !== 'object') return undefined;
  return {
    ...raw,
    steps: Array.isArray(raw.steps) ? raw.steps : [],
    readback_verified: Boolean(raw.readback_verified),
  };
}

export function extractA2UIView(msg: TimelineMessage): A2UIView | undefined {
  const p = msg.payload ?? {};
  return p.a2ui_view as A2UIView | undefined;
}

export async function uploadTimelineAttachment(
  file: File,
  baseUrl = '/api/v2/agent',
  fetchImpl?: typeof fetch,
): Promise<TimelineAttachmentRef> {
  const fetcher = fetchImpl ?? (typeof fetch !== 'undefined' ? fetch.bind(globalThis) : undefined);
  if (!fetcher) {
    return {
      asset_id: `asset_local_${Date.now()}`,
      filename: file.name,
      mime: file.type || 'application/octet-stream',
      size: file.size,
    };
  }
  const fd = new FormData();
  fd.append('file', file);
  const res = await fetcher(`${baseUrl.replace(/\/$/, '')}/timeline/attachments`, {
    method: 'POST',
    credentials: 'include',
    body: fd,
  });
  if (!res.ok) {
    throw new Error(`附件上传失败 (HTTP ${res.status})`);
  }
  const body = (await res.json()) as Partial<TimelineAttachmentRef>;
  if (!body.asset_id) {
    throw new Error('上传响应缺少 asset_id');
  }
  return {
    asset_id: body.asset_id,
    filename: body.filename || file.name,
    mime: body.mime || file.type || 'application/octet-stream',
    size: body.size ?? file.size,
    url: body.url,
  };
}
