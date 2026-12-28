import path from "node:path";
import { pathToFileURL } from "node:url";
import { HostedUiServer, renderMcpAppRefundResourceHtml } from "./hosted-ui.ts";
import { loadMallPack } from "./pack-loader.ts";
import { createRuntimeFromEnv, MallDemoRuntime, RuntimeError } from "./runtime.ts";

interface JsonRpcRequest {
  jsonrpc: "2.0";
  id?: string | number | null;
  method: string;
  params?: Record<string, unknown>;
}

const TOOL_DEFINITIONS = [
  {
    name: "discover_module",
    description:
      "按用户意图在当前登录账号可见权限内发现匹配的商城业务模块，返回核心模块、前置依赖（upstream）、下游推荐（downstream）与业务规则（guide.md）。",
    inputSchema: {
      type: "object",
      required: ["query"],
      additionalProperties: false,
      properties: {
        query: {
          type: "string",
          description: "用户业务意图或关键词，例如“查售后列表”、“订单退款”",
        },
        limit: {
          type: "integer",
          minimum: 1,
          maximum: 5,
          default: 3,
        },
      },
    },
  },
  {
    name: "read_module",
    description:
      "执行只读商城模块查询（如 mall.orders.after-sale-list、mall.orders.detail、mall.orders.refund-options、mall.orders.after-sale-detail）。服务端自动执行门店隔离（跨店拦截）、PII 脱敏与分页投影（total_count / returned_count / truncated）。",
    inputSchema: {
      type: "object",
      required: ["module_id"],
      additionalProperties: false,
      properties: {
        module_id: {
          type: "string",
          enum: [
            "mall.orders.after-sale-list",
            "mall.orders.detail",
            "mall.orders.refund-options",
            "mall.orders.after-sale-detail",
          ],
          description: "要调用的只读模块 ID",
        },
        arguments: {
          type: "object",
          description: "模块查询参数（如 site_name / page / page_size / order_no / refund_id）",
          default: {},
        },
      },
    },
  },
  {
    name: "stage_mutation",
    description:
      "暂存写操作草稿（如 mall.orders.refund）并生成本机 375px 托管表单与人工确认链接。绝不直接执行退款，必须由真人在页面点击「确认退款」触发；退款上限 max_amount 与原因字典由服务端从前置接口权威拉取，max_amount 为 null 时阻断提交。",
    inputSchema: {
      type: "object",
      required: ["module_id", "arguments"],
      additionalProperties: false,
      properties: {
        module_id: {
          type: "string",
          enum: ["mall.orders.refund"],
          description: "写操作模块 ID",
        },
        arguments: {
          type: "object",
          required: ["order_no"],
          properties: {
            order_no: { type: "string", description: "唯一订单号" },
            suborder_id: { type: "string", description: "子订单号（可选，默认取权威主子单）" },
            refund_mode: { type: "string", enum: ["full", "partial"], description: "建议的退款方式" },
            refund_amount: { type: "number", description: "建议的部分退款金额（元）" },
            reason_code: { type: "string", description: "建议的退款原因编码" },
            include_freight: { type: "boolean", description: "是否退运费" },
            site_id: { type: "string", description: "可选显式门店 ID（跨店将被拦截）" },
            site_name: { type: "string", description: "可选显式门店名（跨店将被拦截）" },
          },
        },
      },
    },
    _meta: {
      ui: {
        resourceUri: "ui://mall-agent-pack/refund-confirm",
      },
    },
  },
  {
    name: "get_change_status",
    description:
      "查询已暂存变更（change_id）的当前状态与确认后的权威回读结果（mall.orders.after-sale-detail）。",
    inputSchema: {
      type: "object",
      required: ["change_id"],
      additionalProperties: false,
      properties: {
        change_id: {
          type: "string",
          description: "stage_mutation 返回的变更单 ID",
        },
      },
    },
  },
];

export class StdioMcpServer {
  private readonly runtime: MallDemoRuntime;
  private readonly hostedUi: HostedUiServer;
  private useContentLengthFraming: boolean;
  private inputBuffer: Buffer;

  constructor(runtime: MallDemoRuntime, hostedUi: HostedUiServer) {
    this.runtime = runtime;
    this.hostedUi = hostedUi;
    this.useContentLengthFraming = false;
    this.inputBuffer = Buffer.alloc(0);
  }

  private writeMessage(message: Record<string, unknown>): void {
    const json = JSON.stringify(message);
    if (this.useContentLengthFraming) {
      const bytes = Buffer.byteLength(json, "utf8");
      process.stdout.write(`Content-Length: ${bytes}\r\n\r\n${json}`);
    } else {
      process.stdout.write(`${json}\n`);
    }
  }

  async handleRequest(req: JsonRpcRequest): Promise<Record<string, unknown> | null> {
    const { id, method, params } = req;

    // Notifications (no id) do not require a response
    if (id === undefined) {
      return null;
    }

    try {
      if (method === "initialize") {
        const clientVersion =
          params && typeof params.protocolVersion === "string"
            ? params.protocolVersion
            : "2025-03-26";
        return {
          jsonrpc: "2.0",
          id,
          result: {
            protocolVersion: clientVersion,
            capabilities: {
              tools: { listChanged: false },
              resources: { listChanged: false },
            },
            serverInfo: {
              name: "mall-agent-pack-local-demo",
              version: "1.0.0",
            },
            instructions:
              "本服务仅暴露 4 个安全工具（discover_module、read_module、stage_mutation、get_change_status）。写操作必须由真人在本机托管确认页点击确认，绝不向模型暴露确认/执行退款工具。",
          },
        };
      }

      if (method === "ping") {
        return { jsonrpc: "2.0", id, result: {} };
      }

      if (method === "tools/list") {
        return {
          jsonrpc: "2.0",
          id,
          result: {
            tools: TOOL_DEFINITIONS,
          },
        };
      }

      if (method === "resources/list") {
        return {
          jsonrpc: "2.0",
          id,
          result: {
            resources: [
              {
                uri: "ui://mall-agent-pack/refund-confirm",
                name: "商家主动退款确认页（MCP Apps 资源）",
                description: "对应 mall.orders.refund 的 375px 托管表单与人工确认卡说明资源",
                mimeType: "text/html;profile=mcp-app",
              },
              {
                uri: "ui://mall-agent-pack/after-sale-list-spec",
                name: "售后列表 DataTable UI Spec",
                description: "mall.orders.after-sale-list 的声明式 ui-spec.json",
                mimeType: "application/json",
              },
            ],
          },
        };
      }

      if (method === "resources/read") {
        const uri = params && typeof params.uri === "string" ? params.uri : "";
        if (uri === "ui://mall-agent-pack/refund-confirm") {
          return {
            jsonrpc: "2.0",
            id,
            result: {
              contents: [
                {
                  uri,
                  mimeType: "text/html;profile=mcp-app",
                  text: renderMcpAppRefundResourceHtml(this.hostedUi.getBaseUrl()),
                },
              ],
            },
          };
        }
        if (uri === "ui://mall-agent-pack/after-sale-list-spec") {
          const mod = this.runtime.pack.modules.get("mall.orders.after-sale-list");
          return {
            jsonrpc: "2.0",
            id,
            result: {
              contents: [
                {
                  uri,
                  mimeType: "application/json",
                  text: JSON.stringify(mod?.ui_spec ?? {}, null, 2),
                },
              ],
            },
          };
        }
        return {
          jsonrpc: "2.0",
          id,
          error: { code: -32602, message: `Unknown resource URI: ${uri}` },
        };
      }

      if (method === "tools/call") {
        const toolName = params && typeof params.name === "string" ? params.name : "";
        const toolArgs =
          params && params.arguments && typeof params.arguments === "object"
            ? (params.arguments as Record<string, unknown>)
            : {};

        try {
          let output: Record<string, unknown>;
          if (toolName === "discover_module") {
            output = this.runtime.discoverModule(
              String(toolArgs.query ?? ""),
              toolArgs.limit !== undefined ? Number(toolArgs.limit) : 3,
            );
          } else if (toolName === "read_module") {
            const moduleId = String(toolArgs.module_id ?? "");
            const modArgs =
              toolArgs.arguments && typeof toolArgs.arguments === "object"
                ? (toolArgs.arguments as Record<string, unknown>)
                : {};
            output = await this.runtime.readModule(moduleId, modArgs);
          } else if (toolName === "stage_mutation") {
            const moduleId = String(toolArgs.module_id ?? "");
            const modArgs =
              toolArgs.arguments && typeof toolArgs.arguments === "object"
                ? (toolArgs.arguments as Record<string, unknown>)
                : {};
            output = await this.runtime.stageMutation(moduleId, modArgs);
          } else if (toolName === "get_change_status") {
            output = this.runtime.getChangeStatus(String(toolArgs.change_id ?? ""));
          } else {
            throw new RuntimeError(
              "UNKNOWN_TOOL",
              `工具 ${toolName} 不存在或禁止暴露。本服务仅暴露 discover_module、read_module、stage_mutation、get_change_status。`,
              404,
            );
          }

          return {
            jsonrpc: "2.0",
            id,
            result: {
              content: [{ type: "text", text: JSON.stringify(output, null, 2) }],
              structuredContent: output,
              isError: false,
            },
          };
        } catch (err) {
          const errorPayload =
            err instanceof RuntimeError
              ? { code: err.code, message: err.message, details: err.details }
              : { code: "TOOL_EXECUTION_ERROR", message: err instanceof Error ? err.message : String(err) };

          return {
            jsonrpc: "2.0",
            id,
            result: {
              content: [{ type: "text", text: JSON.stringify(errorPayload, null, 2) }],
              structuredContent: errorPayload,
              isError: true,
            },
          };
        }
      }

      return {
        jsonrpc: "2.0",
        id,
        error: { code: -32601, message: `Method not found: ${method}` },
      };
    } catch (err) {
      return {
        jsonrpc: "2.0",
        id,
        error: {
          code: -32603,
          message: err instanceof Error ? err.message : String(err),
        },
      };
    }
  }

  private async drainBuffer(): Promise<void> {
    while (this.inputBuffer.length > 0) {
      // Skip leading CR/LF whitespace
      while (
        this.inputBuffer.length > 0 &&
        (this.inputBuffer[0] === 0x0a || this.inputBuffer[0] === 0x0d)
      ) {
        this.inputBuffer = this.inputBuffer.subarray(1);
      }
      if (this.inputBuffer.length === 0) {
        return;
      }

      const preview = this.inputBuffer.subarray(0, 32).toString("ascii");
      if (/^Content-Length:/i.test(preview)) {
        this.useContentLengthFraming = true;
        const headerEnd = this.inputBuffer.indexOf("\r\n\r\n");
        if (headerEnd === -1) {
          return;
        }
        const headerText = this.inputBuffer.subarray(0, headerEnd).toString("ascii");
        const lenMatch = /Content-Length:\s*(\d+)/i.exec(headerText);
        if (!lenMatch) {
          this.inputBuffer = this.inputBuffer.subarray(headerEnd + 4);
          continue;
        }
        const contentLen = Number(lenMatch[1]);
        const bodyStart = headerEnd + 4;
        if (this.inputBuffer.length < bodyStart + contentLen) {
          return;
        }
        const bodyText = this.inputBuffer.subarray(bodyStart, bodyStart + contentLen).toString("utf8");
        this.inputBuffer = this.inputBuffer.subarray(bodyStart + contentLen);
        await this.processRawJson(bodyText);
      } else {
        const nlIdx = this.inputBuffer.indexOf(0x0a);
        if (nlIdx === -1) {
          return;
        }
        const line = this.inputBuffer.subarray(0, nlIdx).toString("utf8").trim();
        this.inputBuffer = this.inputBuffer.subarray(nlIdx + 1);
        if (line) {
          await this.processRawJson(line);
        }
      }
    }
  }

  private async processRawJson(raw: string): Promise<void> {
    let parsed: JsonRpcRequest;
    try {
      parsed = JSON.parse(raw) as JsonRpcRequest;
    } catch {
      this.writeMessage({
        jsonrpc: "2.0",
        id: null,
        error: { code: -32700, message: "Parse error" },
      });
      return;
    }
    const response = await this.handleRequest(parsed);
    if (response) {
      this.writeMessage(response);
    }
  }

  startStdio(): void {
    let chain = Promise.resolve();
    process.stdin.on("data", (chunk: Buffer) => {
      this.inputBuffer = Buffer.concat([this.inputBuffer, chunk]);
      chain = chain.then(() => this.drainBuffer());
    });
  }
}

async function main(): Promise<void> {
  const pack = loadMallPack();
  const { session, backend } = createRuntimeFromEnv();
  const runtime = new MallDemoRuntime(pack, backend, session);
  const hostedUi = new HostedUiServer(runtime);

  const requestedPort = process.env.MALL_DEMO_PORT ? Number(process.env.MALL_DEMO_PORT) : 0;
  const baseUrl = await hostedUi.start(Number.isFinite(requestedPort) ? requestedPort : 0);
  process.stderr.write(
    `[mall-agent-pack-demo] MCP stdio server ready | mode=${session.mode} | active_site=${session.active_site_name}(${session.active_site_id}) | hosted_ui=${baseUrl}\n`,
  );

  const mcp = new StdioMcpServer(runtime, hostedUi);
  mcp.startStdio();

  const shutdown = async () => {
    await hostedUi.stop();
    process.exit(0);
  };
  process.stdin.on("end", () => void shutdown());
  process.on("SIGINT", () => void shutdown());
  process.on("SIGTERM", () => void shutdown());
}

const isEntrypoint =
  Boolean(process.argv[1]) &&
  pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url;

if (isEntrypoint) {
  void main().catch((err) => {
    process.stderr.write(`[mall-agent-pack-demo] Fatal: ${err instanceof Error ? err.stack : String(err)}\n`);
    process.exit(1);
  });
}
