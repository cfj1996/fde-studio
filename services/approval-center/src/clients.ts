import type { KillSwitchRule } from "@fde/protocol";
import type { JSONWebKeySet } from "jose";

export interface AuthClient {
  getJwks(): Promise<JSONWebKeySet>;
  getUserPolicyEpoch(userId: string): Promise<number>;
  getKillSwitches(): Promise<KillSwitchRule[]>;
}

export interface ExecuteRefundResult {
  status: number;
  data?: Record<string, unknown>;
  timedOut?: boolean;
}

export interface BackendClient {
  getOrderDetail(params: {
    order_no: string;
    site_id: string;
    authHeader?: string;
  }): Promise<Record<string, unknown>>;
  getRefundOptions(params: {
    order_no: string;
    suborder_id: string;
    site_id: string;
    authHeader?: string;
  }): Promise<Record<string, unknown>>;
  executeRefund(params: {
    site_id: string;
    body: Record<string, unknown>;
    change_id: string;
    idempotent: boolean;
  }): Promise<ExecuteRefundResult>;
  getAfterSaleDetail(params: {
    refund_id?: string;
    order_no?: string;
    site_id: string;
  }): Promise<Record<string, unknown> | null>;
}

export const DEFAULT_APPROVAL_EXECUTION_SECRET = "fde-approval-center-exec-secret";

export function createHttpAuthClient(
  authCenterUrl: string,
  fetchImpl: typeof fetch = fetch,
): AuthClient {
  const baseUrl = authCenterUrl.replace(/\/+$/, "");

  return {
    async getJwks(): Promise<JSONWebKeySet> {
      const res = await fetchImpl(`${baseUrl}/.well-known/jwks.json`);
      if (!res.ok) {
        throw new Error(`Failed to fetch JWKS: HTTP ${res.status}`);
      }
      return (await res.json()) as JSONWebKeySet;
    },

    async getUserPolicyEpoch(userId: string): Promise<number> {
      const res = await fetchImpl(
        `${baseUrl}/api/v1/users/${encodeURIComponent(userId)}/policy-epoch`,
      );
      if (!res.ok) {
        throw new Error(`Failed to fetch policy epoch for ${userId}: HTTP ${res.status}`);
      }
      const data = (await res.json()) as Record<string, unknown>;
      const pe = data.pe ?? data.policy_epoch;
      if (typeof pe !== "number") {
        throw new Error(`Invalid policy epoch response for ${userId}`);
      }
      return pe;
    },

    async getKillSwitches(): Promise<KillSwitchRule[]> {
      const res = await fetchImpl(`${baseUrl}/api/v1/kill-switches`);
      if (!res.ok) {
        throw new Error(`Failed to fetch kill switches: HTTP ${res.status}`);
      }
      const data = (await res.json()) as unknown;
      if (Array.isArray(data)) {
        return data as KillSwitchRule[];
      }
      if (data && typeof data === "object") {
        const obj = data as Record<string, unknown>;
        if (Array.isArray(obj.rules)) return obj.rules as KillSwitchRule[];
        if (Array.isArray(obj.kill_switches)) return obj.kill_switches as KillSwitchRule[];
        if (Array.isArray(obj.items)) return obj.items as KillSwitchRule[];
      }
      return [];
    },
  };
}

export function createHttpBackendClient(
  mallApiUrl: string,
  options: {
    approvalExecutionSecret?: string;
    fetchImpl?: typeof fetch;
  } = {},
): BackendClient {
  const baseUrl = mallApiUrl.replace(/\/+$/, "");
  const execSecret =
    options.approvalExecutionSecret ??
    process.env.APPROVAL_EXECUTION_SECRET ??
    DEFAULT_APPROVAL_EXECUTION_SECRET;
  const fetchImpl = options.fetchImpl ?? fetch;

  return {
    async getOrderDetail({ order_no, site_id, authHeader }) {
      const url = new URL(`${baseUrl}/micro/mall-extend/order/detail`);
      url.searchParams.set("order_no", order_no);
      url.searchParams.set("site_id", site_id);

      const headers: Record<string, string> = {};
      if (authHeader) {
        headers.authorization = authHeader;
      } else {
        headers["x-approval-center-token"] = execSecret;
      }

      const res = await fetchImpl(url.toString(), { headers });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(`Upstream order detail failed (HTTP ${res.status}): ${text}`);
      }
      return (await res.json()) as Record<string, unknown>;
    },

    async getRefundOptions({ order_no, suborder_id, site_id, authHeader }) {
      const url = new URL(`${baseUrl}/micro/mall-extend/merchant/refund/options`);
      url.searchParams.set("order_no", order_no);
      url.searchParams.set("suborder_id", suborder_id);
      url.searchParams.set("site_id", site_id);

      const headers: Record<string, string> = {};
      if (authHeader) {
        headers.authorization = authHeader;
      } else {
        headers["x-approval-center-token"] = execSecret;
      }

      const res = await fetchImpl(url.toString(), { headers });
      if (!res.ok) {
        const text = await res.text();
        throw new Error(`Upstream refund options failed (HTTP ${res.status}): ${text}`);
      }
      return (await res.json()) as Record<string, unknown>;
    },

    async executeRefund({ site_id, body, change_id, idempotent }) {
      const headers: Record<string, string> = {
        "content-type": "application/json",
        "x-approval-center-token": execSecret,
        "x-site-id": site_id,
      };
      if (idempotent) {
        headers["idempotency-key"] = change_id;
      }

      try {
        const res = await fetchImpl(`${baseUrl}/micro/mall-extend/merchant/refund`, {
          method: "POST",
          headers,
          body: JSON.stringify({ ...body, site_id }),
        });

        if (res.status === 504) {
          return { status: 504, timedOut: true };
        }

        const data = (await res.json().catch(() => undefined)) as
          | Record<string, unknown>
          | undefined;
        return { status: res.status, data };
      } catch {
        return { status: 504, timedOut: true };
      }
    },

    async getAfterSaleDetail({ refund_id, order_no, site_id }) {
      const url = new URL(`${baseUrl}/micro/mall-extend/refund/combine/getByRefundId`);
      if (refund_id) url.searchParams.set("refund_id", refund_id);
      if (order_no) url.searchParams.set("order_no", order_no);
      url.searchParams.set("site_id", site_id);

      const res = await fetchImpl(url.toString(), {
        headers: {
          "x-approval-center-token": execSecret,
        },
      });

      if (res.status === 404) {
        return null;
      }
      if (!res.ok) {
        const text = await res.text();
        throw new Error(`Upstream after-sale readback failed (HTTP ${res.status}): ${text}`);
      }
      return (await res.json()) as Record<string, unknown>;
    },
  };
}
