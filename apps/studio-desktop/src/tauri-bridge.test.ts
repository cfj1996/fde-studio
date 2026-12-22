import { afterEach, describe, expect, it, vi } from "vitest";
import {
  DEFAULT_RUNTIME_CONFIG,
  getRuntimeConfig,
  isTauriRuntime,
  type RuntimeConfig,
  type TauriInvoker,
} from "./tauri-bridge.js";

describe("tauri-bridge", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("detects non-Tauri runtime and falls back to browser defaults", async () => {
    expect(isTauriRuntime()).toBe(false);

    const config = await getRuntimeConfig();
    expect(config).toEqual(DEFAULT_RUNTIME_CONFIG);
    expect(config).toEqual({
      auth_center_url: "http://localhost:4001",
      approval_center_url: "http://localhost:4003",
      studio_api_url: "http://localhost:4004",
      platform: "web",
    });
  });

  it("detects Tauri runtime when __TAURI_INTERNALS__ exists on window", () => {
    vi.stubGlobal("window", { __TAURI_INTERNALS__: {} });
    expect(isTauriRuntime()).toBe(true);
  });

  it("calls invoke('get_runtime_config') when using a Tauri invoker", async () => {
    const mockedConfig: RuntimeConfig = {
      auth_center_url: "https://auth.prod.internal",
      approval_center_url: "https://approval.prod.internal",
      studio_api_url: "https://studio.prod.internal",
      platform: "macos",
    };

    const mockInvoker = vi.fn(async <T,>(_cmd: string): Promise<T> => mockedConfig as T) as TauriInvoker;

    const config = await getRuntimeConfig(mockInvoker);
    expect(mockInvoker).toHaveBeenCalledTimes(1);
    expect(mockInvoker).toHaveBeenCalledWith("get_runtime_config");
    expect(config).toEqual(mockedConfig);
  });

  it("falls back to browser defaults if Tauri invoke rejects", async () => {
    const failingInvoker = vi.fn(async <T,>(): Promise<T> => {
      throw new Error("IPC unavailable");
    }) as TauriInvoker;

    const config = await getRuntimeConfig(failingInvoker);
    expect(failingInvoker).toHaveBeenCalledWith("get_runtime_config");
    expect(config).toEqual(DEFAULT_RUNTIME_CONFIG);
  });
});
