import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import {
  ChangeRadarStore,
  ObservabilityStore,
  createStudioApiServer,
} from "../src/index.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "../../..");

describe("Change Radar & Observability", () => {
  describe("ChangeRadarStore unit behavior", () => {
    it("indexes mall-agent-pack and wms-agent-pack endpoints with owner lineage", () => {
      const radar = new ChangeRadarStore();
      const mallResult = radar.indexPack(
        path.join(REPO_ROOT, "packs/mall-agent-pack"),
        "company/mall-backend",
      );
      const wmsResult = radar.indexPack(
        path.join(REPO_ROOT, "packs/wms-agent-pack"),
        "company/wms-backend",
      );

      expect(mallResult.indexed_modules).toBeGreaterThanOrEqual(4);
      expect(wmsResult.indexed_modules).toBeGreaterThanOrEqual(3);

      const refundEntries = radar.listLineage({
        repo: "company/mall-backend",
        endpoint_path: "/micro/mall-extend/merchant/refund",
      });
      expect(refundEntries).toHaveLength(1);
      expect(refundEntries[0]?.module_id).toBe("mall.orders.refund");
      expect(refundEntries[0]?.owner_business).toBe("mall_li");
      expect(refundEntries[0]?.owner_fde).toBe("fde_zhang");

      const adjustEntries = radar.listLineage({
        repo: "company/wms-backend",
        endpoint_path: "/micro/wms-inventory/stock/adjust",
      });
      expect(adjustEntries).toHaveLength(1);
      expect(adjustEntries[0]?.module_id).toBe("wms.inventory.adjust");
      expect(adjustEntries[0]?.owner_business).toBe("wms_chen");
      expect(adjustEntries[0]?.owner_fde).toBe("fde_wang");
    });

    it("classifies breaking vs advisory changes and matches by endpoint, file_path, or symbol", () => {
      const radar = new ChangeRadarStore();
      radar.indexPack(
        path.join(REPO_ROOT, "packs/mall-agent-pack"),
        "company/mall-backend",
      );
      radar.registerLineage({
        repo: "company/mall-backend",
        file_path: "src/main/java/com/mall/refund/RefundController.java",
        symbol: "RefundController#createMerchantRefund",
        endpoint_path: "/micro/mall-extend/merchant/refund",
        module_id: "mall.orders.refund",
        owner_business: "mall_li",
        owner_fde: "fde_zhang",
      });

      const breakingResult = radar.analyzeChanges({
        repo: "company/mall-backend",
        commit_sha: "abc1234",
        changes: [
          {
            file_path: "src/main/java/com/mall/refund/RefundRequestDTO.java",
            endpoint_path: "/micro/mall-extend/merchant/refund",
            change_kind: "field_removed",
            detail: "Removed field refund_amount from RefundRequestDTO",
          },
        ],
      });

      expect(breakingResult.impacted_modules).toEqual(["mall.orders.refund"]);
      expect(breakingResult.alerts).toHaveLength(1);
      expect(breakingResult.alerts[0]).toMatchObject({
        repo: "company/mall-backend",
        commit_sha: "abc1234",
        module_id: "mall.orders.refund",
        severity: "breaking",
        change_kind: "field_removed",
        needs_review: true,
        status: "open",
      });
      expect(breakingResult.alerts[0]?.notify_owners).toEqual(
        expect.arrayContaining(["mall_li", "fde_zhang"]),
      );

      // Match by symbol/file_path without endpoint_path for advisory change
      const advisoryResult = radar.analyzeChanges({
        repo: "company/mall-backend",
        commit_sha: "def5678",
        changes: [
          {
            file_path: "src/main/java/com/mall/refund/RefundController.java",
            symbol: "RefundController#createMerchantRefund",
            change_kind: "optional_field_added",
            detail: "Added optional field operator_note to refund request",
          },
        ],
      });

      expect(advisoryResult.impacted_modules).toEqual(["mall.orders.refund"]);
      expect(advisoryResult.alerts).toHaveLength(1);
      expect(advisoryResult.alerts[0]).toMatchObject({
        severity: "advisory",
        change_kind: "optional_field_added",
        needs_review: false,
        status: "open",
      });
    });
  });

  describe("Change Radar HTTP API", () => {
    it("auto-indexes packs on startup, registers explicit lineage, analyzes breaking/advisory changes, and handles ack/resolve lifecycle", async () => {
      const app = createStudioApiServer({ workspaceRoot: REPO_ROOT });

      // Register explicit source-level lineage
      const lineageRes = await app.inject({
        method: "POST",
        url: "/api/v1/radar/lineage",
        payload: {
          repo: "company/wms-backend",
          file_path: "src/main/java/com/wms/stock/StockAdjustController.java",
          symbol: "StockAdjustController#adjustStock",
          endpoint_path: "/micro/wms-inventory/stock/adjust",
          module_id: "wms.inventory.adjust",
          owner_business: "wms_chen",
          owner_fde: "fde_wang",
        },
      });
      expect(lineageRes.statusCode).toBe(200);
      const lineageBody = lineageRes.json();
      expect(lineageBody.entry.module_id).toBe("wms.inventory.adjust");

      // Analyze breaking change against auto-indexed mall pack endpoint
      const analyzeRes = await app.inject({
        method: "POST",
        url: "/api/v1/radar/analyze",
        payload: {
          repo: "company/mall-backend",
          commit_sha: "9f8e7d6",
          changes: [
            {
              file_path: "src/main/java/com/mall/refund/RefundController.java",
              endpoint_path: "/micro/mall-extend/merchant/refund",
              change_kind: "field_removed",
              detail: "Removed refund_amount field from /micro/mall-extend/merchant/refund",
            },
            {
              file_path: "src/main/java/com/mall/refund/RefundController.java",
              endpoint_path: "/micro/mall-extend/merchant/refund",
              change_kind: "optional_field_added",
              detail: "Added optional trace_tag field",
            },
          ],
        },
      });
      expect(analyzeRes.statusCode).toBe(200);
      const analyzeBody = analyzeRes.json();
      expect(analyzeBody.impacted_modules).toEqual(["mall.orders.refund"]);
      expect(analyzeBody.alerts).toHaveLength(2);

      const breakingAlert = analyzeBody.alerts.find(
        (a: { severity: string }) => a.severity === "breaking",
      );
      const advisoryAlert = analyzeBody.alerts.find(
        (a: { severity: string }) => a.severity === "advisory",
      );
      expect(breakingAlert).toBeDefined();
      expect(breakingAlert.needs_review).toBe(true);
      expect(breakingAlert.notify_owners).toEqual(
        expect.arrayContaining(["mall_li", "fde_zhang"]),
      );
      expect(advisoryAlert).toBeDefined();
      expect(advisoryAlert.needs_review).toBe(false);

      // List alerts with severity filter
      const listBreakingRes = await app.inject({
        method: "GET",
        url: "/api/v1/radar/alerts?severity=breaking&status=open",
      });
      expect(listBreakingRes.statusCode).toBe(200);
      const listBreakingBody = listBreakingRes.json();
      expect(listBreakingBody.total).toBe(1);
      expect(listBreakingBody.breaking_count).toBe(1);

      // Acknowledge breaking alert
      const ackRes = await app.inject({
        method: "POST",
        url: `/api/v1/radar/alerts/${breakingAlert.alert_id}/ack`,
        payload: { actor_id: "fde_zhang" },
      });
      expect(ackRes.statusCode).toBe(200);
      expect(ackRes.json().alert).toMatchObject({
        alert_id: breakingAlert.alert_id,
        status: "acknowledged",
        acknowledged_by: "fde_zhang",
      });

      // Resolve breaking alert
      const resolveRes = await app.inject({
        method: "POST",
        url: `/api/v1/radar/alerts/${breakingAlert.alert_id}/resolve`,
        payload: { actor_id: "mall_li" },
      });
      expect(resolveRes.statusCode).toBe(200);
      expect(resolveRes.json().alert).toMatchObject({
        alert_id: breakingAlert.alert_id,
        status: "resolved",
        needs_review: false,
        resolved_by: "mall_li",
      });

      // Unknown alert returns 404
      const missingRes = await app.inject({
        method: "POST",
        url: "/api/v1/radar/alerts/alert_missing/ack",
        payload: { actor_id: "fde_zhang" },
      });
      expect(missingRes.statusCode).toBe(404);

      await app.close();
    });
  });

  describe("ObservabilityStore & HTTP API", () => {
    it("computes summary rates and per-module breakdown accurately", () => {
      const obs = new ObservabilityStore();

      obs.recordEvent({
        event_type: "discovery_hit",
        module_id: "mall.orders.refund",
        system_id: "mall",
        site_id: "store_001",
        actor_id: "u_mgr_01",
      });
      obs.recordEvent({
        event_type: "discovery_hit",
        module_id: "mall.orders.refund",
        system_id: "mall",
      });
      obs.recordEvent({
        event_type: "discovery_hit",
        module_id: "mall.orders.refund",
        system_id: "mall",
      });
      obs.recordEvent({
        event_type: "unauthorized_block",
        module_id: "mall.orders.refund",
        system_id: "mall",
        actor_id: "u_clerk_01",
      });

      // 4 staged, 3 applied, 1 uncertain -> approval_rate=0.75, uncertain_rate=0.25
      for (let i = 0; i < 4; i++) {
        obs.recordEvent({
          event_type: "change_staged",
          module_id: "mall.orders.refund",
          system_id: "mall",
        });
      }
      for (let i = 0; i < 3; i++) {
        obs.recordEvent({
          event_type: "change_applied",
          module_id: "mall.orders.refund",
          system_id: "mall",
        });
      }
      obs.recordEvent({
        event_type: "change_uncertain",
        module_id: "mall.orders.refund",
        system_id: "mall",
      });
      obs.recordEvent({
        event_type: "manual_review",
        module_id: "mall.orders.refund",
        system_id: "mall",
      });

      const summary = obs.getSummary();
      expect(summary.total_events).toBe(13);
      expect(summary.totals).toEqual({
        discovery_hit: 3,
        unauthorized_block: 1,
        change_staged: 4,
        change_applied: 3,
        change_uncertain: 1,
        manual_review: 1,
      });
      expect(summary.approval_rate).toBeCloseTo(0.75);
      expect(summary.unauthorized_block_rate).toBeCloseTo(0.25);
      expect(summary.uncertain_rate).toBeCloseTo(0.25);
      expect(summary.by_module["mall.orders.refund"]?.approval_rate).toBeCloseTo(0.75);
    });

    it("ingests events, serves summary, and creates/lists gap tickets via HTTP", async () => {
      const app = createStudioApiServer({
        workspaceRoot: REPO_ROOT,
        autoIndexPacks: false,
      });

      const events = [
        {
          event_type: "discovery_hit",
          module_id: "mall.orders.refund",
          system_id: "mall",
          site_id: "store_001",
          actor_id: "u_mgr_01",
        },
        {
          event_type: "unauthorized_block",
          module_id: "mall.orders.refund",
          system_id: "mall",
          site_id: "store_001",
          actor_id: "u_clerk_01",
        },
        {
          event_type: "change_staged",
          module_id: "mall.orders.refund",
          system_id: "mall",
          actor_id: "u_mgr_01",
        },
        {
          event_type: "change_staged",
          module_id: "mall.orders.refund",
          system_id: "mall",
          actor_id: "u_mgr_01",
        },
        {
          event_type: "change_applied",
          module_id: "mall.orders.refund",
          system_id: "mall",
          actor_id: "u_mgr_01",
        },
        {
          event_type: "change_uncertain",
          module_id: "mall.orders.refund",
          system_id: "mall",
          actor_id: "u_mgr_01",
        },
      ];

      for (const payload of events) {
        const res = await app.inject({
          method: "POST",
          url: "/api/v1/observability/events",
          payload,
        });
        expect(res.statusCode).toBe(200);
        expect(res.json().event.timestamp).toBeTruthy();
      }

      // Report two capability gap tickets
      const gap1Res = await app.inject({
        method: "POST",
        url: "/api/v1/observability/gaps",
        payload: {
          user_utterance: "帮我批量修改商品价格",
          system_id: "mall",
          actor_id: "u_mgr_01",
          notes: "No batch pricing module exists yet",
        },
      });
      expect(gap1Res.statusCode).toBe(200);
      const gap1 = gap1Res.json().gap;
      expect(gap1.gap_id).toMatch(/^gap_/);
      expect(gap1.status).toBe("open");

      const gap2Res = await app.inject({
        method: "POST",
        url: "/api/v1/observability/gaps",
        payload: {
          user_utterance: "导出本月调拨单明细",
          system_id: "wms",
          actor_id: "u_wms_01",
        },
      });
      expect(gap2Res.statusCode).toBe(200);

      // Summary endpoint
      const summaryRes = await app.inject({
        method: "GET",
        url: "/api/v1/observability/summary",
      });
      expect(summaryRes.statusCode).toBe(200);
      const summary = summaryRes.json();
      expect(summary.total_events).toBe(6);
      expect(summary.approval_rate).toBeCloseTo(0.5);
      expect(summary.unauthorized_block_rate).toBeCloseTo(0.5);
      expect(summary.uncertain_rate).toBeCloseTo(0.5);
      expect(summary.open_gaps_count).toBe(2);
      expect(summary.by_module["mall.orders.refund"]).toBeDefined();

      // List gaps filtered by system_id
      const mallGapsRes = await app.inject({
        method: "GET",
        url: "/api/v1/observability/gaps?system_id=mall",
      });
      expect(mallGapsRes.statusCode).toBe(200);
      const mallGaps = mallGapsRes.json();
      expect(mallGaps.total).toBe(1);
      expect(mallGaps.gaps[0].user_utterance).toBe("帮我批量修改商品价格");

      const allGapsRes = await app.inject({
        method: "GET",
        url: "/api/v1/observability/gaps",
      });
      expect(allGapsRes.statusCode).toBe(200);
      expect(allGapsRes.json().total).toBe(2);

      await app.close();
    });
  });
});
