import { describe, expect, it } from "vitest";
import { resolveBindingPath } from "./UiSpecRenderer.js";

describe("UiSpecRenderer resolveBindingPath", () => {
  it("resolves upstream max_amount and distinguishes null from 0", () => {
    const normalCtx = { refund_options: { max_amount: 100, reasons: [{ label: "缺货", value: "OOS" }] } };
    const nullCtx = { refund_options: { max_amount: null, reasons: [] } };
    const zeroCtx = { refund_options: { max_amount: 0, reasons: [] } };

    expect(resolveBindingPath(normalCtx, "upstream.refund_options.max_amount")).toBe(100);
    expect(resolveBindingPath(nullCtx, "upstream.refund_options.max_amount")).toBeNull();
    expect(resolveBindingPath(zeroCtx, "upstream.refund_options.max_amount")).toBe(0);
    expect(resolveBindingPath(normalCtx, "upstream.refund_options.reasons")).toEqual([
      { label: "缺货", value: "OOS" },
    ]);
  });

  it("resolves readback truth_bindings", () => {
    const readback = { readback: { refund_id: "RF-1001", refund_status: "SUCCESS", refunded_amount: 50 } };
    expect(resolveBindingPath(readback, "readback.refund_id")).toBe("RF-1001");
    expect(resolveBindingPath(readback, "readback.refunded_amount")).toBe(50);
    expect(resolveBindingPath(readback, "readback.missing")).toBeUndefined();
  });
});
