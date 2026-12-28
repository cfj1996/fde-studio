import http from "node:http";
import type { AddressInfo } from "node:net";
import { RuntimeError } from "./runtime.ts";
import type { MallDemoRuntime } from "./runtime.ts";

function sendJson(res: http.ServerResponse, statusCode: number, body: unknown): void {
  const text = JSON.stringify(body, null, 2);
  res.writeHead(statusCode, {
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
    "X-Content-Type-Options": "nosniff",
  });
  res.end(text);
}

function sendHtml(res: http.ServerResponse, statusCode: number, html: string): void {
  res.writeHead(statusCode, {
    "Content-Type": "text/html; charset=utf-8",
    "Cache-Control": "no-store",
    "X-Content-Type-Options": "nosniff",
  });
  res.end(html);
}

async function readJsonBody(req: http.IncomingMessage): Promise<Record<string, unknown>> {
  const chunks: Buffer[] = [];
  let total = 0;
  for await (const chunk of req) {
    const buf = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    total += buf.length;
    if (total > 64 * 1024) {
      throw new RuntimeError("PAYLOAD_TOO_LARGE", "请求体超出限制。", 413);
    }
    chunks.push(buf);
  }
  const raw = Buffer.concat(chunks).toString("utf8").trim();
  if (!raw) {
    return {};
  }
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      throw new Error("not an object");
    }
    return parsed as Record<string, unknown>;
  } catch {
    throw new RuntimeError("INVALID_JSON", "请求体不是合法 JSON 对象。", 400);
  }
}

export function renderHostedPageHtml(changeId: string): string {
  const safeId = JSON.stringify(changeId);
  return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>FDE Studio 托管确认页 — 商家主动退款</title>
  <style>
    :root {
      --bg: #f3f5f9;
      --card: #ffffff;
      --text: #111827;
      --muted: #6b7280;
      --border: #e5e7eb;
      --primary: #1d4ed8;
      --primary-hover: #1e40af;
      --danger-bg: #fef2f2;
      --danger-border: #fca5a5;
      --danger-text: #b91c1c;
      --warn-bg: #fffbeb;
      --warn-border: #fcd34d;
      --warn-text: #92400e;
      --ok-bg: #ecfdf5;
      --ok-border: #6ee7b7;
      --ok-text: #065f46;
    }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: 20px 12px 40px;
      background: var(--bg);
      color: var(--text);
      font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", Arial, sans-serif;
      display: flex;
      justify-content: center;
    }
    .shell {
      width: 100%;
      max-width: 375px;
      background: var(--card);
      border: 1px solid var(--border);
      border-radius: 16px;
      box-shadow: 0 10px 30px rgba(17, 24, 39, 0.08);
      overflow: hidden;
    }
    .header {
      padding: 16px 18px 14px;
      border-bottom: 1px solid var(--border);
      background: linear-gradient(135deg, #0f172a, #1e293b);
      color: #fff;
    }
    .badge {
      display: inline-block;
      font-size: 11px;
      padding: 2px 8px;
      border-radius: 999px;
      background: rgba(255, 255, 255, 0.16);
      margin-bottom: 6px;
    }
    .header h1 {
      margin: 0;
      font-size: 17px;
      line-height: 1.35;
    }
    .header .sub {
      margin-top: 4px;
      font-size: 12px;
      color: #cbd5e1;
    }
    .body {
      padding: 16px 18px 20px;
    }
    .alert {
      padding: 10px 12px;
      border-radius: 10px;
      font-size: 13px;
      line-height: 1.5;
      margin-bottom: 14px;
      border: 1px solid transparent;
    }
    .alert.danger {
      background: var(--danger-bg);
      border-color: var(--danger-border);
      color: var(--danger-text);
      font-weight: 600;
    }
    .alert.warn {
      background: var(--warn-bg);
      border-color: var(--warn-border);
      color: var(--warn-text);
    }
    .alert.ok {
      background: var(--ok-bg);
      border-color: var(--ok-border);
      color: var(--ok-text);
      font-weight: 600;
    }
    .kv-card {
      background: #f9fafb;
      border: 1px solid var(--border);
      border-radius: 10px;
      padding: 10px 12px;
      margin-bottom: 14px;
      font-size: 13px;
    }
    .kv-row {
      display: flex;
      justify-content: space-between;
      gap: 8px;
      padding: 4px 0;
      border-bottom: 1px dashed #e5e7eb;
    }
    .kv-row:last-child { border-bottom: none; }
    .kv-key { color: var(--muted); flex-shrink: 0; }
    .kv-val { font-weight: 500; text-align: right; word-break: break-all; }
    .kv-val.danger { color: var(--danger-text); font-weight: 700; }
    .field { margin-bottom: 14px; }
    .field label.title {
      display: block;
      font-size: 13px;
      font-weight: 600;
      margin-bottom: 6px;
    }
    .req { color: #dc2626; margin-left: 2px; }
    .radio-group {
      display: grid;
      grid-template-columns: 1fr 1fr;
      gap: 8px;
    }
    .radio-opt {
      display: flex;
      align-items: center;
      gap: 6px;
      padding: 9px 10px;
      border: 1px solid var(--border);
      border-radius: 10px;
      font-size: 13px;
      cursor: pointer;
      background: #fff;
    }
    .radio-opt input { margin: 0; }
    input[type="number"], select {
      width: 100%;
      padding: 9px 10px;
      border: 1px solid #d1d5db;
      border-radius: 10px;
      font-size: 14px;
      background: #fff;
    }
    input[type="number"]:focus, select:focus {
      outline: 2px solid #93c5fd;
      border-color: var(--primary);
    }
    .hint {
      font-size: 12px;
      color: var(--muted);
      margin-top: 4px;
    }
    .checkbox-opt {
      display: flex;
      align-items: center;
      gap: 8px;
      font-size: 13px;
      cursor: pointer;
    }
    .btn {
      width: 100%;
      border: none;
      border-radius: 10px;
      padding: 12px 14px;
      font-size: 15px;
      font-weight: 600;
      color: #fff;
      background: var(--primary);
      cursor: pointer;
      transition: background 0.15s ease;
    }
    .btn:hover:not(:disabled) { background: var(--primary-hover); }
    .btn:disabled {
      background: #9ca3af;
      cursor: not-allowed;
    }
    .footer-note {
      margin-top: 12px;
      font-size: 11px;
      color: var(--muted);
      text-align: center;
    }
    .hidden { display: none !important; }
  </style>
</head>
<body>
  <main class="shell">
    <header class="header">
      <div class="badge" id="hdr-badge">零 Cookie · 单次确认令牌</div>
      <h1 id="hdr-title">加载中…</h1>
      <div class="sub" id="hdr-sub"></div>
    </header>
    <section class="body" id="app">
      <div class="hint">正在从本机安全运行时拉取 ui-spec 与权威上限…</div>
    </section>
  </main>

  <script>
    const CHANGE_ID = ${safeId};
    const urlParams = new URLSearchParams(window.location.search);
    const TOKEN = urlParams.get("token") || "";

    function resolvePath(root, dottedPath) {
      if (!dottedPath) return undefined;
      return dottedPath.split(".").reduce((acc, part) => (acc == null ? undefined : acc[part]), root);
    }

    function escapeHtml(str) {
      return String(str ?? "")
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;");
    }

    function renderError(msg) {
      document.getElementById("hdr-title").textContent = "无法加载确认页";
      document.getElementById("app").innerHTML = '<div class="alert danger">' + escapeHtml(msg) + '</div>';
    }

    function renderLockedResult(change, readback, uiSpec) {
      const card = (uiSpec && uiSpec.views && uiSpec.views.result_card) || { title: "主动退款处理结果" };
      document.getElementById("hdr-badge").textContent = "已锁定 · 强制回读完成";
      document.getElementById("hdr-title").textContent = card.title || "主动退款处理结果";
      document.getElementById("hdr-sub").textContent = change.site_name + " · " + change.change_id;

      const rows = [
        ["售后主键 (refund_id)", readback.refund_id],
        ...(readback.refund_no ? [["售后单号 (refund_no)", readback.refund_no]] : []),
        ["关联订单号", readback.order_no],
        ["子订单号", readback.suborder_id],
        ["售后状态", readback.refund_status],
        ["退款方式", readback.refund_mode === "full" ? "全款退回" : "部分退款"],
        ["实退金额", "¥" + Number(readback.refunded_amount).toFixed(2)],
        ["退款原因", readback.reason_label || readback.reason_code],
        ["买家手机（已脱敏）", readback.buyer_phone],
        ["退款去向", readback.refund_channel || "原路退回"],
        ["创建时间", readback.created_at],
      ];

      document.getElementById("app").innerHTML =
        '<div class="alert ok" id="locked-banner">退款已写入并完成强制回读。单次令牌已失效，本页已原地锁定为只读结果卡。</div>' +
        '<div class="kv-card">' +
        rows.map(([k, v]) =>
          '<div class="kv-row"><span class="kv-key">' + escapeHtml(k) + '</span><span class="kv-val">' + escapeHtml(v) + '</span></div>'
        ).join("") +
        '</div>' +
        '<div class="footer-note">可返回 Codex 对话调用 get_change_status 或查询售后列表核对同一结果。</div>';
    }

    function renderForm(payload) {
      const { change, ui_spec, upstream } = payload;
      if (change.status === "applied" && change.readback) {
        renderLockedResult(change, change.readback, ui_spec);
        return;
      }

      const formSpec = ui_spec.views.input_form;
      const approvalCard = ui_spec.views.approval_card;
      const detail = upstream.order_detail || {};
      const opts = upstream.refund_options || {};
      const maxAmount = opts.max_amount;
      const isNullMax = maxAmount === null || maxAmount === undefined;
      const isBlocked = Boolean(change.blocked) || isNullMax;

      document.getElementById("hdr-badge").textContent =
        (payload.mode === "live" ? "LIVE 测试环境" : "MOCK 本地") + " · 零 Cookie · 单次确认令牌";
      document.getElementById("hdr-title").textContent = formSpec.title || "发起商家主动退款";
      document.getElementById("hdr-sub").textContent = change.site_name + " · " + change.change_id;

      const bindingContext = { upstream };
      const state = {
        refund_mode: (change.draft && change.draft.refund_mode) || "partial",
        refund_amount: change.draft && change.draft.refund_amount != null ? String(change.draft.refund_amount) : "",
        reason_code: (change.draft && change.draft.reason_code) || "",
        include_freight: Boolean(change.draft && change.draft.include_freight),
      };

      const app = document.getElementById("app");
      const maxLabel = isNullMax ? "null（未核实，null ≠ 0）" : "¥" + Number(maxAmount).toFixed(2);

      let html = "";
      if (isBlocked) {
        html += '<div class="alert danger" id="blocked-banner">' +
          escapeHtml(change.blocked_reason || "权威上游返回 max_amount: null（未核实，null ≠ 0），已强制阻断提交！") +
          '</div>';
      } else if (approvalCard && approvalCard.risk_notice) {
        html += '<div class="alert warn">' + escapeHtml(approvalCard.risk_notice) + '</div>';
      }

      html += '<div class="kv-card">' +
        '<div class="kv-row"><span class="kv-key">门店</span><span class="kv-val">' + escapeHtml(change.site_name) + '</span></div>' +
        '<div class="kv-row"><span class="kv-key">订单号</span><span class="kv-val">' + escapeHtml(detail.order_no) + '</span></div>' +
        '<div class="kv-row"><span class="kv-key">子订单号</span><span class="kv-val">' + escapeHtml(detail.suborder_id) + '</span></div>' +
        '<div class="kv-row"><span class="kv-key">商品</span><span class="kv-val">' + escapeHtml(detail.item_title) + '</span></div>' +
        '<div class="kv-row"><span class="kv-key">买家手机</span><span class="kv-val">' + escapeHtml(detail.buyer_phone) + '</span></div>' +
        '<div class="kv-row"><span class="kv-key">权威可退上限</span><span class="kv-val ' + (isNullMax ? "danger" : "") + '">' + escapeHtml(maxLabel) + '</span></div>' +
        '</div>';

      html += '<form id="refund-form" novalidate>';
      for (const field of formSpec.fields) {
        html += '<div class="field" data-field-wrap="' + escapeHtml(field.id) + '">';
        if (field.type === "radio") {
          html += '<label class="title">' + escapeHtml(field.label) + (field.required ? '<span class="req">*</span>' : '') + '</label>';
          html += '<div class="radio-group">';
          for (const opt of field.options || []) {
            const checked = String(state[field.id]) === String(opt.value) ? "checked" : "";
            html += '<label class="radio-opt">' +
              '<input type="radio" name="' + escapeHtml(field.id) + '" value="' + escapeHtml(opt.value) + '" ' + checked + (isBlocked ? " disabled" : "") + ' />' +
              '<span>' + escapeHtml(opt.label) + '</span></label>';
          }
          html += '</div>';
        } else if (field.type === "number") {
          const resolvedMax = resolvePath(bindingContext, field.max_from);
          const minVal = field.min != null ? field.min : 0.01;
          html += '<label class="title" for="f-' + escapeHtml(field.id) + '">' + escapeHtml(field.label) + (field.required ? '<span class="req">*</span>' : '') + '</label>';
          html += '<input id="f-' + escapeHtml(field.id) + '" name="' + escapeHtml(field.id) + '" type="number" step="0.01" min="' + escapeHtml(minVal) + '"' +
            (resolvedMax != null ? ' max="' + escapeHtml(resolvedMax) + '"' : '') +
            ' value="' + escapeHtml(state[field.id] || "") + '" placeholder="请输入退款金额"' + (isBlocked ? " disabled" : "") + ' />';
          if (resolvedMax != null) {
            html += '<div class="hint">允许范围：' + escapeHtml(minVal) + ' ~ ' + escapeHtml(resolvedMax) + ' 元（取自权威前置接口）</div>';
          }
        } else if (field.type === "select") {
          const dynamicOpts = resolvePath(bindingContext, field.options_from) || field.options || [];
          html += '<label class="title" for="f-' + escapeHtml(field.id) + '">' + escapeHtml(field.label) + (field.required ? '<span class="req">*</span>' : '') + '</label>';
          html += '<select id="f-' + escapeHtml(field.id) + '" name="' + escapeHtml(field.id) + '"' + (isBlocked ? " disabled" : "") + '>';
          html += '<option value="">请选择退款原因</option>';
          for (const opt of dynamicOpts) {
            const sel = String(state[field.id]) === String(opt.value) ? "selected" : "";
            html += '<option value="' + escapeHtml(opt.value) + '" ' + sel + '>' + escapeHtml(opt.label) + '</option>';
          }
          html += '</select>';
        } else if (field.type === "checkbox") {
          html += '<label class="checkbox-opt">' +
            '<input type="checkbox" id="f-' + escapeHtml(field.id) + '" name="' + escapeHtml(field.id) + '"' + (state[field.id] ? " checked" : "") + (isBlocked ? " disabled" : "") + ' />' +
            '<span>' + escapeHtml(field.label) + '</span></label>';
        }
        html += '</div>';
      }

      html += '<div id="form-error" class="alert danger hidden"></div>';
      html += '<button type="submit" class="btn" id="submit-btn"' + (isBlocked ? " disabled" : "") + '>' +
        (isNullMax ? "已阻断提交（max_amount 未核实）" : (isBlocked ? "已阻断提交（当前不可退款）" : "确认退款")) +
        '</button>';
      html += '</form>';
      html += '<div class="footer-note">本页运行于 127.0.0.1，零 Cookie；确认后将自动消耗单次令牌并强制回读。</div>';

      app.innerHTML = html;

      const form = document.getElementById("refund-form");
      const errBox = document.getElementById("form-error");
      const submitBtn = document.getElementById("submit-btn");

      function showFormError(msg) {
        if (!msg) {
          errBox.classList.add("hidden");
          errBox.textContent = "";
        } else {
          errBox.classList.remove("hidden");
          errBox.textContent = msg;
        }
      }

      function syncVisibility() {
        const modeInput = form.querySelector('input[name="refund_mode"]:checked');
        const currentMode = modeInput ? modeInput.value : "partial";
        for (const field of formSpec.fields) {
          if (!field.visible_when) continue;
          const wrap = form.querySelector('[data-field-wrap="' + field.id + '"]');
          if (!wrap) continue;
          const visible = field.visible_when.field === "refund_mode" && String(currentMode) === String(field.visible_when.equals);
          wrap.classList.toggle("hidden", !visible);
        }
      }

      form.addEventListener("change", () => {
        syncVisibility();
        showFormError("");
      });
      syncVisibility();

      form.addEventListener("submit", async (evt) => {
        evt.preventDefault();
        if (isBlocked) return;
        showFormError("");

        const modeInput = form.querySelector('input[name="refund_mode"]:checked');
        const refund_mode = modeInput ? modeInput.value : "";
        const amountInput = form.querySelector('input[name="refund_amount"]');
        const reasonSelect = form.querySelector('select[name="reason_code"]');
        const freightCheck = form.querySelector('input[name="include_freight"]');

        const reason_code = reasonSelect ? reasonSelect.value : "";
        if (!refund_mode) {
          showFormError("请选择退款方式。");
          return;
        }
        if (!reason_code) {
          showFormError("请选择退款原因。");
          return;
        }

        let refund_amount;
        if (refund_mode === "partial") {
          const val = Number(amountInput ? amountInput.value : "");
          if (!Number.isFinite(val) || val < 0.01 || val > Number(maxAmount)) {
            showFormError("部分退款金额必须在 0.01 ~ " + maxAmount + " 元之间。");
            return;
          }
          refund_amount = val;
        }

        submitBtn.disabled = true;
        submitBtn.textContent = "提交并强制回读中…";

        try {
          const res = await fetch("/api/changes/" + encodeURIComponent(CHANGE_ID) + "/confirm", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({
              token: TOKEN,
              values: {
                refund_mode,
                refund_amount,
                reason_code,
                include_freight: Boolean(freightCheck && freightCheck.checked),
              },
            }),
          });
          const data = await res.json();
          if (!res.ok) {
            showFormError(data.message || "提交失败");
            submitBtn.disabled = false;
            submitBtn.textContent = "确认退款";
            return;
          }
          renderLockedResult(change, data.readback, ui_spec);
        } catch (err) {
          showFormError("网络错误：" + (err && err.message ? err.message : String(err)));
          submitBtn.disabled = false;
          submitBtn.textContent = "确认退款";
        }
      });
    }

    async function boot() {
      if (!TOKEN) {
        renderError("链接缺少单次确认令牌（token），已拒绝加载。");
        return;
      }
      try {
        const res = await fetch("/api/changes/" + encodeURIComponent(CHANGE_ID) + "?token=" + encodeURIComponent(TOKEN));
        const data = await res.json();
        if (!res.ok) {
          renderError(data.message || "加载确认页失败");
          return;
        }
        renderForm(data);
      } catch (err) {
        renderError("无法连接本机托管服务：" + (err && err.message ? err.message : String(err)));
      }
    }

    boot();
  </script>
</body>
</html>`;
}

export function renderMcpAppRefundResourceHtml(baseUrl: string): string {
  return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>mall.orders.refund — MCP Apps 托管表单资源</title>
  <style>
    body { font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif; margin: 0; padding: 16px; background: #f8fafc; color: #0f172a; }
    .card { max-width: 375px; margin: 0 auto; background: #fff; border: 1px solid #e2e8f0; border-radius: 12px; padding: 16px; }
    h2 { margin: 0 0 8px; font-size: 16px; }
    p { margin: 0 0 10px; font-size: 13px; color: #475569; line-height: 1.5; }
    code { background: #f1f5f9; padding: 2px 6px; border-radius: 6px; font-size: 12px; }
  </style>
</head>
<body>
  <div class="card">
    <h2>商家主动退款（mall.orders.refund）</h2>
    <p>本资源由本机 FDE Studio Demo MCP 进程挂载。请打开 <code>stage_mutation</code> 返回的本机单次签名链接完成人工表单填写与确认：</p>
    <p><code>${baseUrl}/s/&lt;change_id&gt;?token=&lt;single_use_token&gt;</code></p>
  </div>
</body>
</html>`;
}

export class HostedUiServer {
  private readonly runtime: MallDemoRuntime;
  private server: http.Server | null;
  private baseUrl: string;

  constructor(runtime: MallDemoRuntime) {
    this.runtime = runtime;
    this.server = null;
    this.baseUrl = "";
  }

  async start(port: number = 0): Promise<string> {
    if (this.server) {
      return this.baseUrl;
    }
    this.server = http.createServer((req, res) => {
      void this.handleRequest(req, res);
    });

    await new Promise<void>((resolve, reject) => {
      this.server!.once("error", reject);
      this.server!.listen(port, "127.0.0.1", () => resolve());
    });

    const addr = this.server.address() as AddressInfo;
    this.baseUrl = `http://127.0.0.1:${addr.port}`;
    this.runtime.setHostedBaseUrl(this.baseUrl);
    return this.baseUrl;
  }

  async stop(): Promise<void> {
    if (!this.server) {
      return;
    }
    const srv = this.server;
    this.server = null;
    await new Promise<void>((resolve) => srv.close(() => resolve()));
  }

  getBaseUrl(): string {
    return this.baseUrl;
  }

  private async handleRequest(req: http.IncomingMessage, res: http.ServerResponse): Promise<void> {
    try {
      const method = req.method || "GET";
      const parsedUrl = new URL(req.url || "/", this.baseUrl || "http://127.0.0.1");
      const pathname = parsedUrl.pathname;

      if (method === "GET" && pathname === "/health") {
        sendJson(res, 200, { ok: true });
        return;
      }

      const pageMatch = /^\/s\/([a-zA-Z0-9_-]+)$/.exec(pathname);
      if (method === "GET" && pageMatch) {
        sendHtml(res, 200, renderHostedPageHtml(pageMatch[1]));
        return;
      }

      const getApiMatch = /^\/api\/changes\/([a-zA-Z0-9_-]+)$/.exec(pathname);
      if (method === "GET" && getApiMatch) {
        const token =
          parsedUrl.searchParams.get("token") ||
          (typeof req.headers["x-approval-token"] === "string" ? req.headers["x-approval-token"] : "");
        const data = this.runtime.getHostedChange(getApiMatch[1], token);
        sendJson(res, 200, data);
        return;
      }

      const confirmApiMatch = /^\/api\/changes\/([a-zA-Z0-9_-]+)\/confirm$/.exec(pathname);
      if (method === "POST" && confirmApiMatch) {
        const body = await readJsonBody(req);
        const token =
          (typeof body.token === "string" ? body.token : "") ||
          parsedUrl.searchParams.get("token") ||
          (typeof req.headers["x-approval-token"] === "string" ? req.headers["x-approval-token"] : "");
        const values =
          body.values && typeof body.values === "object" && !Array.isArray(body.values)
            ? (body.values as Record<string, unknown>)
            : body;
        const result = await this.runtime.confirmHostedChange(confirmApiMatch[1], token, values);
        sendJson(res, 200, result);
        return;
      }

      sendJson(res, 404, { code: "NOT_FOUND", message: "未找到对应路由。" });
    } catch (err) {
      if (err instanceof RuntimeError) {
        sendJson(res, err.statusCode, {
          code: err.code,
          message: err.message,
          details: err.details,
        });
        return;
      }
      sendJson(res, 500, {
        code: "INTERNAL_ERROR",
        message: err instanceof Error ? err.message : String(err),
      });
    }
  }
}
