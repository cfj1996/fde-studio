import type { VendorRole } from '../types/platform';

export interface RolePermissions {
  role: VendorRole;
  label: string;
  badgeTone: 'super' | 'ops' | 'billing';
  description: string;
  canProvisionTenant: boolean;
  canSuspendTenant: boolean;
  canIssueAdminInvite: boolean;
  canManageProviders: boolean;
  canRotateKeys: boolean;
  canEditRoutingPolicies: boolean;
  canEditBudgets: boolean;
  canPublishPacks: boolean;
  canManageEntitlements: boolean;
}

const ROLE_MATRIX: Record<VendorRole, RolePermissions> = {
  vendor_super_admin: {
    role: 'vendor_super_admin',
    label: 'vendor_super_admin',
    badgeTone: 'super',
    description: '厂商超级管理员 · 全量运维、KMS 密钥轮换、路由与计费控制权',
    canProvisionTenant: true,
    canSuspendTenant: true,
    canIssueAdminInvite: true,
    canManageProviders: true,
    canRotateKeys: true,
    canEditRoutingPolicies: true,
    canEditBudgets: true,
    canPublishPacks: true,
    canManageEntitlements: true,
  },
  vendor_ops: {
    role: 'vendor_ops',
    label: 'vendor_ops',
    badgeTone: 'ops',
    description: '厂商平台运维 · 租户开通/冻结、模型网关路由、密钥轮换与能力包分发',
    canProvisionTenant: true,
    canSuspendTenant: true,
    canIssueAdminInvite: true,
    canManageProviders: true,
    canRotateKeys: true,
    canEditRoutingPolicies: true,
    canEditBudgets: true,
    canPublishPacks: true,
    canManageEntitlements: true,
  },
  vendor_billing: {
    role: 'vendor_billing',
    label: 'vendor_billing',
    badgeTone: 'billing',
    description: '厂商计费财务 · 仅允许查看计量与调整预算熔断阈值（密钥轮换与租户停服只读受限）',
    canProvisionTenant: false,
    canSuspendTenant: false,
    canIssueAdminInvite: false,
    canManageProviders: false,
    canRotateKeys: false,
    canEditRoutingPolicies: false,
    canEditBudgets: true,
    canPublishPacks: false,
    canManageEntitlements: false,
  },
};

export function getRolePermissions(role: VendorRole): RolePermissions {
  return ROLE_MATRIX[role];
}

export const ALL_VENDOR_ROLES: VendorRole[] = [
  'vendor_super_admin',
  'vendor_ops',
  'vendor_billing',
];
