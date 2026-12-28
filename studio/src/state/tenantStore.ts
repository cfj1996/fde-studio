/**
 * Tenant isolation state store (US1 / FR-001).
 * Guarantees zero cross-company memory leakage on tenant switch and guards unsaved L3 drafts.
 */

import type { TenantProfile } from '../types/workbench';

export type TenantResetHook = (nextTenantId: string, prevTenantId: string) => void;

export interface TenantSwitchResult {
  switched: boolean;
  requiresConfirm: boolean;
  pendingTenantId?: string;
}

export interface TenantStoreState {
  tenants: TenantProfile[];
  activeTenantId: string;
  l3DraftDirty: boolean;
  pendingSwitchTenantId: string | null;
}

export class TenantStore {
  private state: TenantStoreState;
  private readonly listeners = new Set<() => void>();
  private readonly resetHooks = new Set<TenantResetHook>();

  constructor(initialTenants: TenantProfile[], initialTenantId?: string) {
    const tenants: TenantProfile[] =
      initialTenants.length > 0
        ? initialTenants
        : [
            {
              tenantId: 'tenant_default',
              tenantName: 'FDE 企业中台',
              hubUrl: 'http://127.0.0.1',
              role: 'fde_developer',
              offline: false,
            },
          ];
    this.state = {
      tenants,
      activeTenantId: initialTenantId ?? tenants[0].tenantId,
      l3DraftDirty: false,
      pendingSwitchTenantId: null,
    };
  }

  getState(): TenantStoreState {
    return this.state;
  }

  getActiveTenant(): TenantProfile {
    return (
      this.state.tenants.find((t) => t.tenantId === this.state.activeTenantId) ??
      this.state.tenants[0]
    );
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  registerResetHook(hook: TenantResetHook): () => void {
    this.resetHooks.add(hook);
    return () => {
      this.resetHooks.delete(hook);
    };
  }

  private emit(): void {
    for (const listener of this.listeners) {
      listener();
    }
  }

  upsertTenant(profile: TenantProfile, activate = false): void {
    const exists = this.state.tenants.some((t) => t.tenantId === profile.tenantId);
    const nextTenants = exists
      ? this.state.tenants.map((t) => (t.tenantId === profile.tenantId ? profile : t))
      : [...this.state.tenants, profile];
    const prevTenantId = this.state.activeTenantId;
    this.state = {
      ...this.state,
      tenants: nextTenants,
      activeTenantId: activate ? profile.tenantId : this.state.activeTenantId,
    };
    if (activate && prevTenantId !== profile.tenantId) {
      for (const hook of this.resetHooks) {
        hook(profile.tenantId, prevTenantId);
      }
    }
    this.emit();
  }

  setL3DraftDirty(dirty: boolean): void {
    if (this.state.l3DraftDirty === dirty) return;
    this.state = { ...this.state, l3DraftDirty: dirty };
    this.emit();
  }

  /**
   * Attempts to switch active company tenant.
   * If an L3 editor draft is dirty and `force` is false, holds the switch pending user confirmation.
   */
  requestTenantSwitch(nextTenantId: string, options?: { force?: boolean }): TenantSwitchResult {
    if (nextTenantId === this.state.activeTenantId) {
      return { switched: false, requiresConfirm: false };
    }
    const targetExists = this.state.tenants.some((t) => t.tenantId === nextTenantId);
    if (!targetExists) {
      throw new Error(`目标租户 ${nextTenantId} 不存在`);
    }

    if (this.state.l3DraftDirty && !options?.force) {
      this.state = { ...this.state, pendingSwitchTenantId: nextTenantId };
      this.emit();
      return {
        switched: false,
        requiresConfirm: true,
        pendingTenantId: nextTenantId,
      };
    }

    const prevTenantId = this.state.activeTenantId;
    this.state = {
      ...this.state,
      activeTenantId: nextTenantId,
      l3DraftDirty: false,
      pendingSwitchTenantId: null,
    };

    for (const hook of this.resetHooks) {
      hook(nextTenantId, prevTenantId);
    }
    this.emit();
    return { switched: true, requiresConfirm: false };
  }

  cancelPendingSwitch(): void {
    if (!this.state.pendingSwitchTenantId) return;
    this.state = { ...this.state, pendingSwitchTenantId: null };
    this.emit();
  }

  confirmPendingSwitch(): TenantSwitchResult {
    const pending = this.state.pendingSwitchTenantId;
    if (!pending) return { switched: false, requiresConfirm: false };
    return this.requestTenantSwitch(pending, { force: true });
  }
}

export const DEFAULT_TENANTS: TenantProfile[] = [
  {
    tenantId: 'tenant_acme',
    tenantName: '星辰零售集团',
    hubUrl: 'https://hub.acme.internal',
    role: 'fde_developer',
    displayName: '林研发',
    offline: false,
  },
  {
    tenantId: 'tenant_nova',
    tenantName: '诺瓦供应链科技',
    hubUrl: 'https://hub.nova.internal',
    role: 'tenant_admin',
    displayName: '陈管理员',
    offline: false,
  },
];
