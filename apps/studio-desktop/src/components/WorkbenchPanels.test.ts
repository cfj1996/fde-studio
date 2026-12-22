import { describe, expect, it } from "vitest";
import { formatEvalSummary } from "./SourceAndEvalPanel.js";
import { summarizeRadarAlerts, type RadarAlertItem } from "./RadarAndMetricsPanel.js";

describe("SourceAndEvalPanel formatEvalSummary", () => {
  it("formats a passing L3 eval report at or above the 95% threshold", () => {
    const summary = formatEvalSummary({
      passedCases: 19,
      totalCases: 20,
      passRate: 0.95,
      minPassRate: 0.95,
      gatePassed: true,
    });

    expect(summary.gateStatus).toBe("PASSED");
    expect(summary.passRatePercent).toBe("95.0%");
    expect(summary.thresholdPercent).toBe("95%");
    expect(summary.progressWidth).toBe(95);
    expect(summary.headline).toContain("PASSED");
    expect(summary.headline).toContain("19/20");
    expect(summary.headline).toContain("95.0%");
  });

  it("formats a failing L3 eval report below threshold", () => {
    const summary = formatEvalSummary({
      passedCases: 18,
      totalCases: 20,
      passRate: 0.9,
      minPassRate: 0.95,
      gatePassed: false,
    });

    expect(summary.gateStatus).toBe("FAILED");
    expect(summary.passRatePercent).toBe("90.0%");
    expect(summary.thresholdPercent).toBe("95%");
    expect(summary.progressWidth).toBe(90);
    expect(summary.headline).toContain("FAILED");
    expect(summary.headline).toContain("18/20");
  });

  it("clamps out-of-range pass rates safely between 0% and 100%", () => {
    const over = formatEvalSummary({
      passedCases: 10,
      totalCases: 10,
      passRate: 1.25,
      minPassRate: 0.95,
      gatePassed: true,
    });
    const under = formatEvalSummary({
      passedCases: 0,
      totalCases: 10,
      passRate: -0.2,
      minPassRate: 0.95,
      gatePassed: false,
    });

    expect(over.passRatePercent).toBe("100.0%");
    expect(over.progressWidth).toBe(100);
    expect(under.passRatePercent).toBe("0.0%");
    expect(under.progressWidth).toBe(0);
  });
});

describe("RadarAndMetricsPanel summarizeRadarAlerts", () => {
  it("counts open/acknowledged breaking vs advisory alerts, excludes resolved, and deduplicates needsReviewModules", () => {
    const alerts: RadarAlertItem[] = [
      {
        alert_id: "r1",
        repo: "company/mall-backend",
        commit_sha: "abc1111",
        severity: "BREAKING",
        status: "open",
        summary: "Breaking change on refund_amount",
        affected_modules: ["mall.orders.refund", "mall.orders.detail"],
        notified_owners: ["@fde_zhang"],
        created_at: "2026-12-22T10:00:00Z",
      },
      {
        alert_id: "r2",
        repo: "company/mall-backend",
        commit_sha: "abc2222",
        severity: "BREAKING",
        status: "acknowledged",
        summary: "Second breaking change on refund_mode",
        affected_modules: ["mall.orders.refund"],
        notified_owners: ["@fde_zhang", "@mall_li"],
        created_at: "2026-12-22T11:00:00Z",
      },
      {
        alert_id: "r3",
        repo: "company/mall-frontend",
        commit_sha: "abc3333",
        severity: "ADVISORY",
        status: "open",
        summary: "Optional label tweak",
        affected_modules: ["mall.orders.detail", "wms.inventory.query"],
        notified_owners: ["@fde_zhang"],
        created_at: "2026-12-22T12:00:00Z",
      },
      {
        alert_id: "r4",
        repo: "company/mall-backend",
        commit_sha: "abc4444",
        severity: "BREAKING",
        status: "resolved",
        summary: "Already resolved breaking alert",
        affected_modules: ["wms.outbound.lock"],
        notified_owners: ["@fde_zhang"],
        created_at: "2026-12-22T09:00:00Z",
      },
      {
        alert_id: "r5",
        repo: "company/mall-frontend",
        commit_sha: "abc5555",
        severity: "ADVISORY",
        status: "resolved",
        summary: "Already resolved advisory alert",
        affected_modules: ["mall.legacy.module"],
        notified_owners: ["@fde_zhang"],
        created_at: "2026-12-22T08:00:00Z",
      },
    ];

    const summary = summarizeRadarAlerts(alerts);

    expect(summary.total).toBe(5);
    expect(summary.breakingOpen).toBe(2);
    expect(summary.advisoryOpen).toBe(1);
    expect(summary.resolvedCount).toBe(2);
    expect(summary.needsReviewModules).toEqual([
      "mall.orders.refund",
      "mall.orders.detail",
      "wms.inventory.query",
    ]);
  });

  it("returns zeroed summary for empty alerts list", () => {
    expect(summarizeRadarAlerts([])).toEqual({
      total: 0,
      breakingOpen: 0,
      advisoryOpen: 0,
      resolvedCount: 0,
      needsReviewModules: [],
    });
  });
});
