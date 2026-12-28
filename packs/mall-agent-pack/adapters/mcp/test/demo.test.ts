import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import path from "node:path";
import { after, before, describe, it } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const SERVER_PATH = path.resolve(HERE, "../src/server.ts");

interface JsonRpcResponse {
  jsonrpc: "2.0";
  id: number;
  result?: Record<string, unknown>;
  error?: { code: number; message: string };
}

class McpTestClient {
  private proc: ReturnType<typeof spawn> | null = null;
  private nextId = 1;
  private buffer = "";
  private pending = new Map<number, { resolve: (v: JsonRpcResponse) => void; reject: (e: Error) => void }>();
  stderrLog = "";
  private readonly extraEnv: Record<string, string>;

  constructor(extraEnv: Record<string, string> = {}) {
    this.extraEnv = extraEnv;
  }

  async start(): Promise<void> {
    this.proc = spawn(process.execPath, [SERVER_PATH], {
      stdio: ["pipe", "pipe", "pipe"],
      env: { ...process.env, ...this.extraEnv },
    });

    this.proc.stdout!.setEncoding("utf8");
    this.proc.stdout!.on("data", (chunk: string) => {
      this.buffer += chunk;
      let idx = this.buffer.indexOf("\n");
      while (idx !== -1) {
        const line = this.buffer.slice(0, idx).trim();
        this.buffer = this.buffer.slice(idx + 1);
        if (line) {
          const msg = JSON.parse(line) as JsonRpcResponse;
          const waiter = this.pending.get(msg.id);
          if (waiter) {
            this.pending.delete(msg.id);
            waiter.resolve(msg);
          }
        }
        idx = this.buffer.indexOf("\n");
      }
    });

    this.proc.stderr!.setEncoding("utf8");
    this.proc.stderr!.on("data", (chunk: string) => {
      this.stderrLog += chunk;
    });

    // Wait until hosted HTTP server is up (indicated by stderr ready message)
    await new Promise<void>((resolve, reject) => {
      const timeout = setTimeout(() => reject(new Error(`Server start timeout. stderr=${this.stderrLog}`)), 5000);
      const check = () => {
        if (this.stderrLog.includes("MCP stdio server ready")) {
          clearTimeout(timeout);
          resolve();
        }
      };
      this.proc!.stderr!.on("data", check);
      this.proc!.once("exit", (code) => {
        clearTimeout(timeout);
        reject(new Error(`Server exited early with code ${code}. stderr=${this.stderrLog}`));
      });
      check();
    });
  }

  async request(method: string, params?: Record<string, unknown>): Promise<JsonRpcResponse> {
    if (!this.proc || !this.proc.stdin) {
      throw new Error("Client not started");
    }
    const id = this.nextId++;
    const payload = JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n";
    return await new Promise<JsonRpcResponse>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`Timeout waiting for response to ${method}`));
      }, 5000);
      this.pending.set(id, {
        resolve: (res) => {
          clearTimeout(timer);
          resolve(res);
        },
        reject: (err) => {
          clearTimeout(timer);
          reject(err);
        },
      });
      this.proc!.stdin!.write(payload);
    });
  }

  async callTool(name: string, args: Record<string, unknown>): Promise<{ isError: boolean; data: Record<string, unknown> }> {
    const res = await this.request("tools/call", { name, arguments: args });
    assert.equal(res.error, undefined, `Unexpected RPC error: ${JSON.stringify(res.error)}`);
    const result = res.result as {
      isError?: boolean;
      content: Array<{ type: string; text: string }>;
      structuredContent?: Record<string, unknown>;
    };
    const data = result.structuredContent ?? (JSON.parse(result.content[0].text) as Record<string, unknown>);
    return { isError: Boolean(result.isError), data };
  }

  async stop(): Promise<void> {
    if (!this.proc) return;
    const p = this.proc;
    this.proc = null;
    p.stdin?.end();
    await new Promise<void>((resolve) => {
      const timer = setTimeout(() => {
        p.kill("SIGKILL");
        resolve();
      }, 2000);
      p.once("exit", () => {
        clearTimeout(timer);
        resolve();
      });
    });
  }
}

describe("mall-agent-pack local Codex MCP demo E2E (mock mode)", () => {
  const client = new McpTestClient({ MALL_DEMO_MODE: "mock" });

  before(async () => {
    await client.start();
  });

  after(async () => {
    await client.stop();
  });

  it("initializes MCP stdio, exposes ONLY the 4 safe tools, and mounts ui:// resources", async () => {
    const init = await client.request("initialize", {
      protocolVersion: "2025-03-26",
      capabilities: {},
      clientInfo: { name: "codex-test", version: "1.0.0" },
    });
    assert.equal((init.result as Record<string, unknown>).protocolVersion, "2025-03-26");

    const listRes = await client.request("tools/list");
    const tools = (listRes.result as { tools: Array<{ name: string }> }).tools;
    const names = tools.map((t) => t.name);
    assert.deepEqual(names, [
      "discover_module",
      "read_module",
      "stage_mutation",
      "get_change_status",
    ]);

    // Ensure no confirm/execute mutation tool can ever be invoked by the model
    const forbidden = await client.callTool("confirm_refund", { change_id: "chg_fake" });
    assert.equal(forbidden.isError, true);
    assert.equal(forbidden.data.code, "UNKNOWN_TOOL");

    // Verify ui:// MCP Apps resources
    const resList = await client.request("resources/list");
    const resources = (resList.result as { resources: Array<{ uri: string }> }).resources;
    assert.ok(resources.some((r) => r.uri === "ui://mall-agent-pack/refund-confirm"));

    const resRead = await client.request("resources/read", {
      uri: "ui://mall-agent-pack/refund-confirm",
    });
    const contents = (resRead.result as { contents: Array<{ text: string; mimeType: string }> }).contents;
    assert.equal(contents[0].mimeType, "text/html;profile=mcp-app");
    assert.match(contents[0].text, /http:\/\/127\.0\.0\.1:\d+\/s\//);
  });

  it("Scenario 1: after-sale list returns redacted PII, projection counts, enforces page_size<=20, and blocks cross-site queries", async () => {
    // 1. Discover after-sale list module
    const disc = await client.callTool("discover_module", {
      query: "查一下杭州西湖店最近的售后列表",
    });
    assert.equal(disc.isError, false);
    assert.equal(disc.data.status, "matched");
    const matched = disc.data.matched_modules as Array<{ module_id: string }>;
    assert.equal(matched[0].module_id, "mall.orders.after-sale-list");

    // 2. Read after-sale list for current bound site (杭州西湖店)
    const listCall = await client.callTool("read_module", {
      module_id: "mall.orders.after-sale-list",
      arguments: { site_name: "杭州西湖店", page: 1, page_size: 5 },
    });
    assert.equal(listCall.isError, false);
    assert.equal(listCall.data.total_count, 12);
    assert.equal(listCall.data.returned_count, 5);
    assert.equal(listCall.data.truncated, true);

    const records = listCall.data.records as Array<Record<string, unknown>>;
    assert.equal(records.length, 5);
    assert.equal(records[0].refund_id, "RF-20261222-0012");
    assert.equal(records[0].order_no, "ORD-20261222-003");
    assert.equal(records[0].refund_status, "success");
    assert.equal(records[0].refunded_amount, 68);
    assert.equal(records[0].buyer_phone, "138****8000");
    assert.ok(!String(records[0].receiver_address).includes("文三路259号"));

    // 3. Enforce page_size <= 20
    const badPage = await client.callTool("read_module", {
      module_id: "mall.orders.after-sale-list",
      arguments: { page: 1, page_size: 25 },
    });
    assert.equal(badPage.isError, true);
    assert.equal(badPage.data.code, "INVALID_PAGE_SIZE");

    // 4. Cross-site query by site_name and site_id must be blocked
    const crossName = await client.callTool("read_module", {
      module_id: "mall.orders.after-sale-list",
      arguments: { site_name: "上海静安店" },
    });
    assert.equal(crossName.isError, true);
    assert.equal(crossName.data.code, "CROSS_SITE_FORBIDDEN");

    const crossId = await client.callTool("read_module", {
      module_id: "mall.orders.after-sale-list",
      arguments: { site_id: "site_sh_jingan" },
    });
    assert.equal(crossId.isError, true);
    assert.equal(crossId.data.code, "CROSS_SITE_FORBIDDEN");

    const crossOrder = await client.callTool("read_module", {
      module_id: "mall.orders.detail",
      arguments: { order_no: "ORD-SH-20261222-001" },
    });
    assert.equal(crossOrder.isError, true);
    assert.equal(crossOrder.data.code, "CROSS_SITE_FORBIDDEN");
  });

  it("Scenario 2: merchant refund enforces authoritative max_amount, human hosted confirm, readback consistency, and anti-replay", async () => {
    // 1. Discover refund module + upstreams
    const disc = await client.callTool("discover_module", {
      query: "给订单 ORD-20261222-001 退 50 块",
    });
    assert.equal(disc.isError, false);
    const matched = disc.data.matched_modules as Array<{ module_id: string }>;
    const upstreams = disc.data.upstream_modules as Array<{ module_id: string }>;
    assert.equal(matched[0].module_id, "mall.orders.refund");
    assert.deepEqual(
      upstreams.map((u) => u.module_id).sort(),
      ["mall.orders.detail", "mall.orders.refund-options"],
    );

    // 2. Read upstream order detail & authoritative refund options
    const detailCall = await client.callTool("read_module", {
      module_id: "mall.orders.detail",
      arguments: { order_no: "ORD-20261222-001" },
    });
    assert.equal(detailCall.isError, false);
    const detailData = detailCall.data.data as Record<string, unknown>;
    assert.equal(detailData.buyer_phone, "138****8000");
    assert.equal(detailData.suborder_id, "SUB-20261222-001-A");

    const optCall = await client.callTool("read_module", {
      module_id: "mall.orders.refund-options",
      arguments: { order_no: "ORD-20261222-001" },
    });
    assert.equal(optCall.isError, false);
    const optData = optCall.data.data as { max_amount: number; reasons: Array<{ value: string }> };
    assert.equal(optData.max_amount, 100);
    assert.ok(optData.reasons.length >= 3);

    // 3. Stage refund mutation (even if model tries to pass fake max_amount, runtime ignores it)
    const staged = await client.callTool("stage_mutation", {
      module_id: "mall.orders.refund",
      arguments: {
        order_no: "ORD-20261222-001",
        refund_mode: "partial",
        refund_amount: 50,
        max_amount: 999999,
      },
    });
    assert.equal(staged.isError, false);
    assert.equal(staged.data.status, "awaiting_approval");
    assert.equal(staged.data.blocked, false);
    const changeId = String(staged.data.change_id);
    const approvalUrl = new URL(String(staged.data.approval_url));
    assert.equal(approvalUrl.hostname, "127.0.0.1");
    const token = approvalUrl.searchParams.get("token")!;
    assert.ok(token.length >= 16);

    // 4. Verify hosted 375px HTML page (zero cookies)
    const htmlRes = await fetch(approvalUrl);
    assert.equal(htmlRes.status, 200);
    assert.equal(htmlRes.headers.get("set-cookie"), null);
    const html = await htmlRes.text();
    assert.match(html, /max-width:\s*375px/);
    assert.match(html, /\/api\/changes\//);

    // 5. Verify GET /api/changes/:id returns ui-spec and authoritative upstream max_amount=100
    const apiBase = approvalUrl.origin;
    const getRes = await fetch(`${apiBase}/api/changes/${changeId}?token=${encodeURIComponent(token)}`);
    assert.equal(getRes.status, 200);
    const hostedData = (await getRes.json()) as {
      ui_spec: { module_id: string; views: { input_form: { fields: Array<{ id: string }> } } };
      upstream: { refund_options: { max_amount: number; reasons: Array<{ value: string }> } };
    };
    assert.equal(hostedData.ui_spec.module_id, "mall.orders.refund");
    assert.equal(hostedData.upstream.refund_options.max_amount, 100);
    assert.ok(hostedData.upstream.refund_options.reasons.some((r) => r.value === "R01"));

    // 6. Reject out-of-range amount (> 100) and forged token before consuming valid token
    const badTokenRes = await fetch(`${apiBase}/api/changes/${changeId}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token: "forged-token",
        values: { refund_mode: "partial", refund_amount: 50, reason_code: "R01" },
      }),
    });
    assert.equal(badTokenRes.status, 403);

    const overAmountRes = await fetch(`${apiBase}/api/changes/${changeId}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token,
        values: { refund_mode: "partial", refund_amount: 100.01, reason_code: "R01" },
      }),
    });
    assert.equal(overAmountRes.status, 400);
    const overBody = (await overAmountRes.json()) as { code: string };
    assert.equal(overBody.code, "AMOUNT_OUT_OF_RANGE");

    // 7. Human clicks "确认退款" -> writes new after-sale + forced readback + locks
    const confirmRes = await fetch(`${apiBase}/api/changes/${changeId}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token,
        values: {
          refund_mode: "partial",
          refund_amount: 50,
          reason_code: "R01",
          include_freight: false,
        },
      }),
    });
    assert.equal(confirmRes.status, 200);
    const confirmBody = (await confirmRes.json()) as {
      status: string;
      locked: boolean;
      readback: Record<string, unknown>;
    };
    assert.equal(confirmBody.status, "applied");
    assert.equal(confirmBody.locked, true);
    const newRefundId = String(confirmBody.readback.refund_id);
    assert.match(newRefundId, /^RF-20261223-/);
    assert.equal(confirmBody.readback.refunded_amount, 50);
    assert.equal(confirmBody.readback.refund_status, "success");
    assert.equal(confirmBody.readback.buyer_phone, "138****8000");

    // 8. Replaying the exact same single-use token is strictly rejected (409)
    const replayRes = await fetch(`${apiBase}/api/changes/${changeId}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token,
        values: { refund_mode: "partial", refund_amount: 50, reason_code: "R01" },
      }),
    });
    assert.equal(replayRes.status, 409);
    const replayBody = (await replayRes.json()) as { code: string };
    assert.equal(replayBody.code, "TOKEN_ALREADY_CONSUMED");

    // 9. Codex queries get_change_status -> exact consistent readback
    const statusCall = await client.callTool("get_change_status", { change_id: changeId });
    assert.equal(statusCall.isError, false);
    assert.equal(statusCall.data.status, "applied");
    const statusReadback = statusCall.data.readback as Record<string, unknown>;
    assert.equal(statusReadback.refund_id, newRefundId);
    assert.equal(statusReadback.refunded_amount, 50);
    assert.equal(statusReadback.buyer_phone, "138****8000");

    // 10. Querying after-sale list now shows the new refund record at the top (total_count = 13)
    const updatedList = await client.callTool("read_module", {
      module_id: "mall.orders.after-sale-list",
      arguments: { site_name: "杭州西湖店", page: 1, page_size: 5 },
    });
    assert.equal(updatedList.isError, false);
    assert.equal(updatedList.data.total_count, 13);
    const updatedRecords = updatedList.data.records as Array<Record<string, unknown>>;
    assert.equal(updatedRecords[0].refund_id, newRefundId);
    assert.equal(updatedRecords[0].order_no, "ORD-20261222-001");
    assert.equal(updatedRecords[0].refunded_amount, 50);
    assert.equal(updatedRecords[0].buyer_phone, "138****8000");
  });

  it("Scenario 2 (edge case): ORD-NULL-001 (max_amount: null) renders blocked state and hard-rejects confirmation", async () => {
    const optCall = await client.callTool("read_module", {
      module_id: "mall.orders.refund-options",
      arguments: { order_no: "ORD-NULL-001" },
    });
    assert.equal(optCall.isError, false);
    const optData = optCall.data.data as { max_amount: number | null };
    assert.equal(optData.max_amount, null);
    assert.match(String(optCall.data.null_guard_notice), /null ≠ 0/);

    const staged = await client.callTool("stage_mutation", {
      module_id: "mall.orders.refund",
      arguments: { order_no: "ORD-NULL-001", refund_mode: "partial", refund_amount: 10 },
    });
    assert.equal(staged.isError, false);
    assert.equal(staged.data.status, "blocked");
    assert.equal(staged.data.blocked, true);
    assert.equal(staged.data.blocked_code, "MAX_AMOUNT_UNVERIFIED");

    const changeId = String(staged.data.change_id);
    const approvalUrl = new URL(String(staged.data.approval_url));
    const token = approvalUrl.searchParams.get("token")!;

    // Hosted API returns blocked=true and max_amount=null so page displays red alert & disables submit
    const getRes = await fetch(
      `${approvalUrl.origin}/api/changes/${changeId}?token=${encodeURIComponent(token)}`,
    );
    assert.equal(getRes.status, 200);
    const getBody = (await getRes.json()) as {
      change: { blocked: boolean; blocked_reason: string };
      upstream: { refund_options: { max_amount: number | null } };
    };
    assert.equal(getBody.change.blocked, true);
    assert.equal(getBody.upstream.refund_options.max_amount, null);
    assert.match(getBody.change.blocked_reason, /null ≠ 0/);

    // Even if someone bypasses disabled UI button and POSTs directly, server hard-blocks with 422
    const confirmRes = await fetch(`${approvalUrl.origin}/api/changes/${changeId}/confirm`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        token,
        values: { refund_mode: "partial", refund_amount: 10, reason_code: "R01" },
      }),
    });
    assert.equal(confirmRes.status, 422);
    const confirmErr = (await confirmRes.json()) as { code: string };
    assert.equal(confirmErr.code, "MAX_AMOUNT_UNVERIFIED");
  });
});

describe(
  "mall-agent-pack live testbk.jubaozan.cn read-only integration",
  { skip: !process.env.MALL_TOKEN || !process.env.MALL_SJID },
  () => {
    const liveClient = new McpTestClient({
      MALL_DEMO_MODE: "live",
      MALL_DEMO_DRY_RUN: "1",
    });

    before(async () => {
      await liveClient.start();
    });

    after(async () => {
      await liveClient.stop();
    });

    it("queries real refund/pageQuery, detailInfo, queryRefund, and getByRefundId with PII redaction and cross-site guard", async () => {
      await liveClient.request("initialize", {
        protocolVersion: "2025-03-26",
        capabilities: {},
        clientInfo: { name: "live-readonly-test", version: "1.0.0" },
      });

      // 1. Live after-sale list query
      const listCall = await liveClient.callTool("read_module", {
        module_id: "mall.orders.after-sale-list",
        arguments: { page: 1, page_size: 3 },
      });
      assert.equal(listCall.isError, false);
      assert.equal(listCall.data.mode, "live");
      assert.ok(Number(listCall.data.total_count) >= 1);
      assert.equal(listCall.data.returned_count, 3);
      assert.equal(listCall.data.truncated, true);

      const records = listCall.data.records as Array<Record<string, unknown>>;
      assert.equal(records.length, 3);
      const sample = records[0];
      assert.ok(sample.refund_id);
      assert.ok(sample.order_no);
      if (sample.buyer_phone) {
        assert.match(String(sample.buyer_phone), /\*\*\*\*/);
        assert.ok(!/^\d{11}$/.test(String(sample.buyer_phone)), "Raw 11-digit phone must never leak to LLM");
      }

      // 2. Cross-sjid query must be blocked
      const crossSjid = await liveClient.callTool("read_module", {
        module_id: "mall.orders.after-sale-list",
        arguments: { site_id: "999999" },
      });
      assert.equal(crossSjid.isError, true);
      assert.equal(crossSjid.data.code, "CROSS_SITE_FORBIDDEN");

      // 3. Live order detail query
      const detailCall = await liveClient.callTool("read_module", {
        module_id: "mall.orders.detail",
        arguments: { order_no: String(sample.order_no) },
      });
      assert.equal(detailCall.isError, false);
      const detailData = detailCall.data.data as Record<string, unknown>;
      assert.equal(detailData.order_no, sample.order_no);
      if (detailData.buyer_phone) {
        assert.match(String(detailData.buyer_phone), /\*\*\*\*/);
      }

      // 4. Live refund-options query
      const optCall = await liveClient.callTool("read_module", {
        module_id: "mall.orders.refund-options",
        arguments: {
          order_no: String(sample.order_no),
          suborder_id: String(sample.suborder_id || "1"),
        },
      });
      assert.equal(optCall.isError, false);
      const optData = optCall.data.data as { reasons: Array<{ value: string; label: string }> };
      assert.ok(Array.isArray(optData.reasons) && optData.reasons.length > 0);

      // 5. Live after-sale detail readback (supports both numeric refund_id and refund_no)
      const asDetail = await liveClient.callTool("read_module", {
        module_id: "mall.orders.after-sale-detail",
        arguments: { refund_id: String(sample.refund_id) },
      });
      assert.equal(asDetail.isError, false);
      const asData = asDetail.data.data as Record<string, unknown>;
      assert.equal(asData.refund_id, sample.refund_id);
      if (asData.buyer_phone) {
        assert.match(String(asData.buyer_phone), /\*\*\*\*/);
      }
    });
  },
);
