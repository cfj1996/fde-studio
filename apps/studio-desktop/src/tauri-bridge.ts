import { invoke } from "@tauri-apps/api/core";

export interface RuntimeConfig {
  auth_center_url: string;
  approval_center_url: string;
  studio_api_url: string;
  platform: string;
}

export const DEFAULT_RUNTIME_CONFIG: RuntimeConfig = {
  auth_center_url: "http://localhost:4001",
  approval_center_url: "http://localhost:4003",
  studio_api_url: "http://localhost:4004",
  platform: "web",
};

export type TauriInvoker = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

export function isTauriRuntime(): boolean {
  return typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
}

export async function getRuntimeConfig(invoker?: TauriInvoker): Promise<RuntimeConfig> {
  if (!invoker && !isTauriRuntime()) {
    return { ...DEFAULT_RUNTIME_CONFIG };
  }

  try {
    const callInvoke = invoker ?? invoke;
    const result = await callInvoke<Partial<RuntimeConfig>>("get_runtime_config");
    return {
      auth_center_url: result?.auth_center_url || DEFAULT_RUNTIME_CONFIG.auth_center_url,
      approval_center_url: result?.approval_center_url || DEFAULT_RUNTIME_CONFIG.approval_center_url,
      studio_api_url: result?.studio_api_url || DEFAULT_RUNTIME_CONFIG.studio_api_url,
      platform: result?.platform || DEFAULT_RUNTIME_CONFIG.platform,
    };
  } catch {
    return { ...DEFAULT_RUNTIME_CONFIG };
  }
}
