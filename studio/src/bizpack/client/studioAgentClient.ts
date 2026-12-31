/**
 * Unified Hub LLM Gateway client for FDE Studio Left AI Copilot.
 * Routes strictly through Hub `/control/v1/llm/chat` -> Platform Ops `/v1/chat/completions`.
 * Zero vendor API keys or plaintext credentials ever enter Studio or LLM prompts.
 */

import type { StudioAuthClient } from '../../auth/studioAuth';
import type {
  BizPackWorkspaceSnapshot,
  McpServerConfig,
  ProjectEnvironmentProfile,
  StudioAiActionCard,
  StudioAiActionKind,
} from '../bizPackStudioTypes';

const MCP_STORAGE_KEY = 'fde_studio_bizpack_mcp_v1';

const ALLOWED_ACTION_KINDS = new Set<StudioAiActionKind>([
  'upsert_environment',
  'set_env_vars',
  'attach_material',
  'upsert_mcp_server',
  'update_scope',
  'create_object',
  'propose_rule',
  'upsert_ui_section',
  'upsert_ui_view',
  'open_import',
  'run_validation',
]);

export interface StudioAgentTurnResult {
  reply: string;
  mode: 'gateway' | 'local-intent';
  actions: StudioAiActionCard[];
  gatewayWarning?: string;
}

export interface StudioAgentRequest {
  prompt: string;
  mentions: string[];
  thinkingLevel?: 'low' | 'medium' | 'high';
  workspace: BizPackWorkspaceSnapshot;
  environments: ProjectEnvironmentProfile[];
  mcpServers: McpServerConfig[];
  authClient?: StudioAuthClient | null;
  isHubAuthenticated?: boolean;
}

const SYSTEM_PROMPT = `你是 FDE Studio 全能研发 Agent。你不仅能梳理业务对象/接口/规则，还能帮用户操作整个项目工作台。
严格遵守安全红线：绝不要在回复或参数中包含明文 Token/密码/密钥；发布上传动作只能由真人操作，不可生成发布动作。

请始终输出严格 JSON 对象（不要输出多余解释）：
{
  "reply": "给用户的简洁中文回复",
  "actions": [
    {
      "kind": "upsert_environment | set_env_vars | attach_material | upsert_mcp_server | update_scope | create_object | propose_rule | upsert_ui_section | upsert_ui_view | open_import | run_validation",
      "title": "卡片短标题",
      "summary": "变更摘要",
      "payload": { ... }
    }
  ]
}

各 kind 的 payload 约定：
- upsert_environment: { "name": "预发环境", "kind": "test|staging|prod", "baseUrl": "https://...", "hubUrl": "http://127.0.0.1:8090", "authHeader": "x-c3-token", "authIn": "header|query|body", "authPrefix": "", "authSource": "user_oauth|tenant_secret" }
- set_env_vars: { "envName": "本地环境", "vars": { "shop_id": "S001" } }
- attach_material: { "kind": "folder|doc|openapi|mcp", "label": "kp-backend", "locator": "/path/or/url" }
- upsert_mcp_server: { "name": "kp-docs-mcp", "transport": "http|stdio", "endpoint": "http://127.0.0.1:8090/mcp", "purpose": "查询接口文档" }
- update_scope: { "menu": "商品管理/分类", "status": "in_scope|out_of_scope", "fallbackNote": "本期直接上传" }
- create_object: { "title": "订单", "id": "mall.order", "fields": [{ "name": "order_no", "title": "订单号", "type": "string", "required": true }] }
- propose_rule: { "operationId": "mall.product.set_level_price", "expr": "input.vip_price <= current.price", "message": "VIP价不能高于原价" }
- upsert_ui_section: { "id": "ui.order.create", "forOperation": "mall.order.create", "title": "新建订单", "preferredSurface": "hosted_view", "overrides": { "fields": { "items": { "widget": "record_list" } } } }
- upsert_ui_view: { "id": "ui.sales.overview", "forOperation": "mall.sales.summary", "title": "销售概览", "preferredSurface": "side_panel", "blocks": [{ "id": "trend", "type": "chart", "chart_type": "line" }] }
- open_import: { "hint": "打开 OpenAPI / HAR / curl 导入器" }
- run_validation: { "check": "validate|rescan" }`;

function buildWorkspaceContextSummary(req: StudioAgentRequest): string {
  const { workspace, environments, mcpServers } = req;
  return JSON.stringify({
    project: { id: workspace.manifest.id, title: workspace.manifest.title, version: workspace.manifest.version },
    scopes: workspace.scopes.map((s) => ({ id: s.id, menu: s.menu, status: s.status })),
    objects: workspace.objects.map((o) => ({ id: o.id, title: o.title, fieldCount: o.fields.length })),
    operations: workspace.operations.map((o) => ({ id: o.id, object: o.object, title: o.title, ruleCount: o.rules.length })),
    environments: environments.map((e) => ({
      name: e.name, kind: e.kind, baseUrl: e.baseUrl,
      authBinding: e.authBinding ? { source: e.authBinding.source, in: e.authBinding.in, name: e.authBinding.name } : undefined,
      envVarKeys: Object.keys(e.contextDefaults ?? {}),
    })),
    materials: workspace.materials.map((m) => ({ kind: m.kind, label: m.label, locator: m.locator, attached: m.attached })),
    mcpServers: mcpServers.map((m) => ({ name: m.name, transport: m.transport, endpoint: m.endpoint, enabled: m.enabled })),
  });
}

function normalizeActions(raw: unknown): StudioAiActionCard[] {
  if (!Array.isArray(raw)) return [];
  const out: StudioAiActionCard[] = [];
  for (let i = 0; i < raw.length; i += 1) {
    const item = raw[i] as Record<string, unknown>;
    const kind = String(item?.kind ?? '') as StudioAiActionKind;
    if (!ALLOWED_ACTION_KINDS.has(kind)) continue;
    const payload = (item?.payload && typeof item.payload === 'object' && !Array.isArray(item.payload))
      ? { ...(item.payload as Record<string, unknown>) }
      : {};
    // Strip any accidental plaintext secret keys from LLM output
    delete payload.token;
    delete payload.accessToken;
    delete payload.secret;
    delete payload.apiKey;
    out.push({
      id: `act_${Date.now().toString(36)}_${i}`,
      kind,
      title: String(item.title || kind),
      summary: String(item.summary || '待人工确认执行'),
      payload,
      status: 'pending',
    });
  }
  return out;
}

function parseGatewayJsonReply(content: string): { reply: string; actions: StudioAiActionCard[] } {
  const cleaned = content.trim().replace(/^```(?:json)?\s*/i, '').replace(/```\s*$/, '').trim();
  try {
    const parsed = JSON.parse(cleaned) as { reply?: unknown; actions?: unknown };
    return {
      reply: typeof parsed.reply === 'string' && parsed.reply.trim() ? parsed.reply.trim() : content.trim(),
      actions: normalizeActions(parsed.actions),
    };
  } catch {
    return { reply: content.trim() || '已完成分析。', actions: [] };
  }
}

/** Deterministic local intent parser so Studio workspace commands still work cleanly when Hub is offline. */
export function parseLocalWorkspaceIntent(prompt: string): StudioAgentTurnResult {
  const text = prompt.trim();
  const actions: StudioAiActionCard[] = [];
  const urlMatch = text.match(/https?:\/\/[^\s，。,；;]+/i);
  const pathMatch = text.match(/(?:\/[A-Za-z0-9._-]+){2,}/);

  if (/mcp/i.test(text)) {
    const endpoint = urlMatch?.[0] || 'http://127.0.0.1:8090/mcp';
    const nameMatch = text.match(/mcp[^\w\u4e00-\u9fa5]*([\w-]{2,24})/i);
    actions.push({
      id: `act_mcp_${Date.now().toString(36)}`,
      kind: 'upsert_mcp_server',
      title: `配置 MCP 服务：${nameMatch?.[1] || 'studio-mcp'}`,
      summary: `接入 ${endpoint}（HTTP 传输），确认后立即可用于资料与接口检索`,
      payload: { name: nameMatch?.[1] || 'studio-mcp', transport: 'http', endpoint, purpose: '辅助检索业务文档与接口' },
      status: 'pending',
    });
  } else if (/(新增|添加|创建|配置).*(环境|预发|测试|生产)/.test(text) && !/环境变量/.test(text)) {
    const kind = /生产|prod/i.test(text) ? 'prod' : /测试|test/i.test(text) ? 'test' : 'staging';
    const name = kind === 'prod' ? '生产环境' : kind === 'test' ? '测试环境' : '预发环境';
    const headerMatch = text.match(/(?:头|header)[^\w-]*([A-Za-z0-9_-]{3,32})/i);
    actions.push({
      id: `act_env_${Date.now().toString(36)}`,
      kind: 'upsert_environment',
      title: `新增${name}`,
      summary: `地址 ${urlMatch?.[0] || 'https://staging-api.example.com'}${headerMatch ? ` · 鉴权头 ${headerMatch[1]}` : ''}`,
      payload: {
        name, kind, baseUrl: urlMatch?.[0] || 'https://staging-api.example.com', hubUrl: 'http://127.0.0.1:8090',
        ...(headerMatch ? { authHeader: headerMatch[1], authIn: 'header', authPrefix: '' } : {}),
      },
      status: 'pending',
    });
  } else if (/环境变量|[a-z][a-z0-9_]*\s*=\s*\S+/i.test(text)) {
    const vars: Record<string, string> = {};
    for (const m of text.matchAll(/([a-z][a-z0-9_]*)\s*=\s*([^\s,，;；]+)/gi)) {
      vars[m[1]] = m[2];
    }
    if (Object.keys(vars).length === 0) vars.shop_id = 'S001';
    actions.push({
      id: `act_vars_${Date.now().toString(36)}`,
      kind: 'set_env_vars',
      title: `写入环境变量 (${Object.keys(vars).map((k) => `env.${k}`).join(', ')})`,
      summary: `写入本地环境 KV 表，不进包源码，可在 4 个请求参数位置以 env.* 引用`,
      payload: { envName: '本地环境', vars },
      status: 'pending',
    });
  } else if (/(挂载|导入|添加).*(资料|代码|目录|文档)/.test(text) && (pathMatch || urlMatch)) {
    const locator = pathMatch?.[0] || urlMatch?.[0] || '/path/to/repo';
    const label = locator.split('/').filter(Boolean).pop() || 'project-material';
    actions.push({
      id: `act_mat_${Date.now().toString(36)}`,
      kind: 'attach_material',
      title: `挂载资料：@${label}`,
      summary: `定位：${locator}（仅本地按需引用，不打进 .fdepack）`,
      payload: { kind: urlMatch ? 'openapi' : 'folder', label, locator },
      status: 'pending',
    });
  } else if (/(openapi|swagger|har|curl)/i.test(text)) {
    actions.push({
      id: `act_imp_${Date.now().toString(36)}`,
      kind: 'open_import',
      title: '打开 OpenAPI / HAR / curl 导入器',
      summary: '确定性解析接口并自动剥离敏感鉴权头',
      payload: { hint: text },
      status: 'pending',
    });
  } else if (/(静态校验|源码重扫|运行校验|跑一遍校验|触发重扫)/.test(text)) {
    actions.push({
      id: `act_val_${Date.now().toString(36)}`,
      kind: 'run_validation',
      title: '运行业务包静态校验',
      summary: '检查六层结构、引用完整度与未决冲突状态',
      payload: { check: 'validate' },
      status: 'pending',
    });
  }

  return {
    reply: actions.length > 0
      ? `已为你生成 ${actions.length} 项工作台操作建议（确认后执行；登录 Hub 后将由平台统一模型网关提供深度推理）。`
      : `已记录指令「${text}」。登录 Hub 即可通过平台统一模型网关自动编排项目配置、环境、MCP 与业务对象。`,
    mode: 'local-intent',
    actions,
  };
}

export async function runStudioAgentTurn(req: StudioAgentRequest): Promise<StudioAgentTurnResult> {
  if (req.authClient && req.isHubAuthenticated) {
    try {
      const resp = await req.authClient.authFetch('/control/v1/llm/chat', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'X-Pack-ID': req.workspace.manifest.id || 'workbench',
          'X-Client-App': 'studio',
        },
        body: JSON.stringify({
          scene: 'studio_map_plan',
          thinking_level: req.thinkingLevel ?? 'medium',
          response_format: { type: 'json_object' },
          messages: [
            { role: 'system', content: SYSTEM_PROMPT },
            { role: 'user', content: `当前工作区状态：${buildWorkspaceContextSummary(req)}\n\n用户指令：${req.prompt}\n引用资料：${req.mentions.join(', ') || '无'}` },
          ],
        }),
      });
      if (resp.ok) {
        const data = (await resp.json()) as { choices?: Array<{ message?: { content?: string } }> };
        const rawText = data.choices?.[0]?.message?.content ?? '';
        const parsed = parseGatewayJsonReply(rawText);
        return { reply: parsed.reply, mode: 'gateway', actions: parsed.actions };
      }
      const errJson = (await resp.json().catch(() => ({}))) as { error?: { code?: string; message?: string } | string; code?: string };
      const errCode = (typeof errJson.error === 'object' ? errJson.error?.code : errJson.code) ?? '';
      const errMsg = typeof errJson.error === 'string' ? errJson.error : errJson.error?.message || `HTTP ${resp.status}`;
      const local = parseLocalWorkspaceIntent(req.prompt);
      if (resp.status === 402 || errCode === 'INSUFFICIENT_BALANCE') {
        return {
          ...local,
          gatewayWarning: '企业 AI 额度不足（HTTP 402）：请联系企业管理员前往 FDE 中台「账单与额度」提交对公充值申请，或申请临时授信。当前已降级为本地基础意图模式。',
        };
      }
      if (resp.status === 429 || errCode === 'ACTOR_QUOTA_EXCEEDED') {
        return {
          ...local,
          gatewayWarning: '您今日个人 AI 额度已达企业内控上限（HTTP 429）：建议将思考强度切换为「低」，或联系企业管理员调高单人日限额。',
        };
      }
      return { ...local, gatewayWarning: `统一模型网关暂不可用（${errMsg}），已切换本地意图解析` };
    } catch (err) {
      const local = parseLocalWorkspaceIntent(req.prompt);
      return { ...local, gatewayWarning: `统一模型网关请求失败（${err instanceof Error ? err.message : String(err)}），已切换本地意图解析` };
    }
  }
  return parseLocalWorkspaceIntent(req.prompt);
}

export function loadPersistedMcpServers(packDir: string): McpServerConfig[] {
  if (typeof window === 'undefined' || !window.localStorage) return [];
  try {
    const raw = window.localStorage.getItem(MCP_STORAGE_KEY);
    if (!raw) return [];
    const map = JSON.parse(raw) as Record<string, McpServerConfig[]>;
    return Array.isArray(map?.[packDir]) ? map[packDir] : [];
  } catch {
    return [];
  }
}

export function savePersistedMcpServers(packDir: string, servers: McpServerConfig[]): void {
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    const raw = window.localStorage.getItem(MCP_STORAGE_KEY);
    const map = (raw ? JSON.parse(raw) : {}) as Record<string, McpServerConfig[]>;
    map[packDir] = servers;
    window.localStorage.setItem(MCP_STORAGE_KEY, JSON.stringify(map));
  } catch { /* ignore */ }
}
