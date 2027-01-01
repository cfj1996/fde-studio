import { BizRuntimeApiError } from '../../api/bizRuntimeClient';
import type { DiffChange, ReleaseRequestStatus, RiskLevel } from '../../api/bizRuntimeTypes';

export interface TagMeta {
  color: string;
  label: string;
}

export const RISK_TAG_META: Record<RiskLevel, TagMeta> = {
  high: { color: 'red', label: '高危风险' },
  medium: { color: 'orange', label: '中风险' },
  low: { color: 'default', label: '低风险' },
};

export const RELEASE_STATUS_META: Record<ReleaseRequestStatus, TagMeta> = {
  pending_review: { color: 'processing', label: '待审核' },
  approved: { color: 'blue', label: '灰度已批准' },
  active: { color: 'green', label: '已生效' },
  rejected: { color: 'error', label: '已驳回' },
  superseded: { color: 'default', label: '已被替代' },
  cancelled: { color: 'warning', label: '已取消' },
};

export const AUDIT_ACTION_META: Record<string, TagMeta> = {
  upload: { color: 'geekblue', label: '验签入库' },
  submit_review: { color: 'processing', label: '提交审核' },
  approve: { color: 'green', label: '批准发布' },
  reject: { color: 'error', label: '驳回发布' },
  deploy: { color: 'cyan', label: '环境部署' },
  rollback: { color: 'orange', label: '版本回滚' },
  revoke: { color: 'red', label: '版本吊销' },
};

export function resolveRiskMeta(level?: string): TagMeta {
  if (level === 'high' || level === 'medium' || level === 'low') {
    return RISK_TAG_META[level];
  }
  return RISK_TAG_META.low;
}

export function resolveStatusMeta(status?: string): TagMeta {
  if (status && status in RELEASE_STATUS_META) {
    return RELEASE_STATUS_META[status as ReleaseRequestStatus];
  }
  return { color: 'default', label: status || '未知状态' };
}

export function resolveAuditActionMeta(action: string): TagMeta {
  return AUDIT_ACTION_META[action] ?? { color: 'default', label: action };
}

export function computeDiffStats(
  changes: DiffChange[],
  explicitHighRisk?: number,
  explicitBreaking?: number,
  explicitHighest?: string,
): { highRiskCount: number; breakingCount: number; highestRisk: RiskLevel } {
  const breakingCount = explicitBreaking ?? changes.filter((c) => c.breaking).length;
  const highRiskCount =
    explicitHighRisk ?? changes.filter((c) => c.breaking || c.risk_level === 'high').length;
  let highestRisk: RiskLevel = 'low';
  if (explicitHighest === 'high' || explicitHighest === 'medium' || explicitHighest === 'low') {
    highestRisk = explicitHighest;
  } else if (highRiskCount > 0 || breakingCount > 0) {
    highestRisk = 'high';
  } else if (changes.some((c) => c.risk_level === 'medium')) {
    highestRisk = 'medium';
  }
  return { highRiskCount, breakingCount, highestRisk };
}

export function formatReleaseGovernanceError(err: unknown, fallback = '操作失败'): string {
  if (err instanceof BizRuntimeApiError) {
    switch (err.code) {
      case 'sod_violation':
        return '职责分离拦截：不能审批自己提交的发布单';
      case 'version_revoked':
        return '版本已吊销：该不可变版本已被吊销，无法发布或回滚';
      case 'staging_verification_required':
      case 'staging_not_verified':
        return '未通过预发验证：生产发布须先在 staging 环境验证同指纹版本，或开启紧急特批并填写原因';
      case 'high_risk_confirm_required':
        return '高危变更需二次确认：请核对 Pre-Flight 高危 Diff 并勾选确认后再批准';
      case 'invalid_release_state':
        return '发布单状态已变更，请刷新列表后重试';
      case 'prerelease_forbidden_in_prod':
        return '非生产测试版本（含预发布后缀）禁止发布到生产环境';
      case 'wildcard_forbidden':
        return '禁止使用通配符 "*" 授权，必须逐项指定导出能力键名';
      case 'already_revoked':
        return '该授权记录已处于吊销状态';
      default:
        return err.message || fallback;
    }
  }
  return err instanceof Error ? err.message : fallback;
}

export function formatShortTime(ts?: string): string {
  if (!ts) return '—';
  return ts.replace('T', ' ').replace(/\.\d+Z$/, 'Z').replace(/Z$/, ' UTC');
}
