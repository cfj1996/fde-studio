import type {
  AuthBindingDraft,
  BizObjectDraft,
  BizOperationDraft,
  BizPackWorkspaceSnapshot,
  McpServerConfig,
  ProjectEnvKind,
  ProjectEnvironmentProfile,
  ReferenceMaterial,
  ScopeItem,
  StudioAiActionCard,
  ValidateResponse,
} from '../bizPackStudioTypes';

import { saveFlowLangFile } from '../flowLangClient';

export interface StudioActionHandlers {
  ws: BizPackWorkspaceSnapshot;
  environments: ProjectEnvironmentProfile[];
  mcpServers: McpServerConfig[];
  onSaveEnvironments: (next: ProjectEnvironmentProfile[]) => Promise<void>;
  onSaveLocalEnv: (baseUrl: string, contextDefaults: Record<string, string>) => Promise<void>;
  onAddMaterial: (kind: ReferenceMaterial['kind'], label: string, locator: string) => void;
  onSaveMcpServers: (next: McpServerConfig[]) => void;
  onSaveScopes: (scopes: ScopeItem[]) => Promise<void>;
  onSaveObject: (obj: BizObjectDraft) => Promise<void>;
  onSaveOperation: (op: BizOperationDraft) => Promise<void>;
  onSaveUISection?: (sec: import('../bizPackStudioTypes').BizUISectionDraft) => Promise<void>;
  onSaveUIView?: (view: import('../bizPackStudioTypes').BizUIViewDraft) => Promise<void>;
  onSaveFlowLangFile?: (path: string, content: string) => Promise<void>;
  onOpenImportModal: () => void;
  onValidatePack: () => Promise<ValidateResponse>;
}

export async function executeStudioAiAction(action: StudioAiActionCard, h: StudioActionHandlers): Promise<string> {
  const p = action.payload;
  switch (action.kind) {
    case 'upsert_environment': {
      const name = String(p.name || '预发环境').trim();
      const rawKind = String(p.kind || 'staging');
      const kind: ProjectEnvKind = rawKind === 'local' || rawKind === 'test' || rawKind === 'staging' || rawKind === 'prod' ? rawKind : 'staging';
      const baseUrl = String(p.baseUrl || '').trim();
      const hubUrl = p.hubUrl ? String(p.hubUrl).trim() : undefined;
      const authBinding: AuthBindingDraft | undefined = p.authHeader
        ? {
          source: p.authSource === 'tenant_secret' ? 'tenant_secret' : 'user_oauth',
          key: 'token',
          in: p.authIn === 'query' || p.authIn === 'body' ? p.authIn : 'header',
          name: String(p.authHeader),
          prefix: p.authPrefix !== undefined ? String(p.authPrefix) : '',
        }
        : undefined;
      const existing = h.environments.find((e) => e.name === name);
      const nextProfile: ProjectEnvironmentProfile = existing
        ? { ...existing, baseUrl: baseUrl || existing.baseUrl, hubUrl: hubUrl ?? existing.hubUrl, authBinding: authBinding ?? existing.authBinding, updatedAt: new Date().toISOString() }
        : { id: `env_${Date.now().toString(36)}`, name, kind, baseUrl, hubUrl, authBinding, contextDefaults: {}, hasToken: false, updatedAt: new Date().toISOString() };
      const nextList = existing ? h.environments.map((e) => (e.id === existing.id ? nextProfile : e)) : [...h.environments, nextProfile];
      await h.onSaveEnvironments(nextList);
      return `已保存环境「${nextProfile.name}」(${nextProfile.baseUrl || '未填地址'})；密钥请前往环境弹窗加密托管。`;
    }
    case 'set_env_vars': {
      const targetName = String(p.envName || '本地环境');
      const varsRaw = (p.vars && typeof p.vars === 'object' && !Array.isArray(p.vars)) ? (p.vars as Record<string, unknown>) : {};
      const incoming: Record<string, string> = {};
      for (const [k, v] of Object.entries(varsRaw)) {
        if (k.trim()) incoming[k.trim()] = String(v ?? '');
      }
      const target = h.environments.find((e) => e.name === targetName) ?? h.environments.find((e) => e.kind === 'local') ?? h.environments[0];
      if (!target) return '未找到可更新的环境';
      const merged = { ...(target.contextDefaults ?? {}), ...incoming };
      const nextList = h.environments.map((e) => (e.id === target.id ? { ...e, contextDefaults: merged, updatedAt: new Date().toISOString() } : e));
      await h.onSaveEnvironments(nextList);
      if (target.kind === 'local') await h.onSaveLocalEnv(target.baseUrl, merged);
      return `已向「${target.name}」写入 ${Object.keys(incoming).length} 个环境变量：${Object.keys(incoming).map((k) => `env.${k}`).join(', ')}`;
    }
    case 'attach_material': {
      const rawKind = String(p.kind || 'folder');
      const kind: ReferenceMaterial['kind'] = rawKind === 'doc' || rawKind === 'mcp' || rawKind === 'openapi' ? rawKind : 'folder';
      const label = String(p.label || 'material').trim();
      const locator = String(p.locator || '').trim();
      h.onAddMaterial(kind, label, locator);
      return `已挂载资料 @${label} (${locator})`;
    }
    case 'upsert_mcp_server': {
      const name = String(p.name || 'studio-mcp').trim();
      const endpoint = String(p.endpoint || '').trim();
      const transport = p.transport === 'stdio' ? 'stdio' : 'http';
      const purpose = p.purpose ? String(p.purpose) : '辅助查询文档与接口';
      const existing = h.mcpServers.find((m) => m.name === name);
      const nextItem: McpServerConfig = existing
        ? { ...existing, transport, endpoint, purpose, enabled: true }
        : { id: `mcp_${Date.now().toString(36)}`, name, transport, endpoint, purpose, enabled: true };
      const nextList = existing ? h.mcpServers.map((m) => (m.id === existing.id ? nextItem : m)) : [...h.mcpServers, nextItem];
      h.onSaveMcpServers(nextList);
      h.onAddMaterial('mcp', name, endpoint);
      return `已配置并启用 MCP 服务「${name}」(${endpoint})`;
    }
    case 'update_scope': {
      const menu = String(p.menu || '').trim();
      if (!menu) return '缺少菜单名称';
      const status: 'in_scope' | 'out_of_scope' = p.status === 'out_of_scope' ? 'out_of_scope' : 'in_scope';
      const fallbackNote = p.fallbackNote ? String(p.fallbackNote) : undefined;
      const existing = h.ws.scopes.find((s) => s.menu === menu);
      const nextScopes = existing
        ? h.ws.scopes.map((s) => (s.id === existing.id ? { ...s, status, fallbackNote } : s))
        : [...h.ws.scopes, { id: `scope_${Date.now().toString(36)}`, menu, status, phase: 1, fallbackNote, objectIds: [] }];
      await h.onSaveScopes(nextScopes);
      return `已更新菜单范围「${menu}」为 ${status === 'in_scope' ? '已纳入' : '范围外'}`;
    }
    case 'create_object': {
      const title = String(p.title || '新业务对象').trim();
      const id = String(p.id || `obj.${Date.now().toString(36)}`).trim();
      const rawFields = Array.isArray(p.fields) ? (p.fields as Array<Record<string, unknown>>) : [];
      const fields = rawFields.length > 0
        ? rawFields.map((f) => ({ name: String(f.name || 'id'), title: String(f.title || f.name || 'ID'), type: String(f.type || 'string'), required: Boolean(f.required) }))
        : [{ name: 'id', title: 'ID', type: 'string', required: true }];
      await h.onSaveObject({
        id, scopeRef: h.ws.scopes[0]?.id ?? 'default', title, identityKey: fields[0].name,
        identityDisplay: fields[0].name, summaryFields: fields.slice(0, 3).map((f) => f.name),
        mappingId: `${id}_wire`, fields, relations: [], evidence: [],
        validation: { structureOk: true, evidenceOk: false, testedOk: false, issues: ['缺少源码/文档证据引用'] },
      });
      return `已创建并落盘业务对象「${title}」(${id})`;
    }
    case 'propose_rule': {
      const opId = String(p.operationId || h.ws.operations[0]?.id || '');
      const op = h.ws.operations.find((o) => o.id === opId);
      if (!op) return '未找到目标业务操作';
      const expr = String(p.expr || '').trim();
      const message = String(p.message || '业务规则校验').trim();
      await h.onSaveOperation({ ...op, rules: [...op.rules, { id: `r_ai_${op.rules.length + 1}`, expr, message, evidence: [] }] });
      return `已为操作「${op.title}」写入规则：${message}`;
    }
    case 'upsert_ui_section': {
      if (!h.onSaveUISection) return '当前工作台未启用 UI 表单配置保存';
      const forOperation = String(p.forOperation || h.ws.operations[0]?.id || '').trim();
      const id = String(p.id || `ui.${forOperation || Date.now().toString(36)}`).trim();
      const title = String(p.title || '表单配置').trim();
      const preferredSurface = String(p.preferredSurface || 'side_panel').trim();
      const overrides = (p.overrides && typeof p.overrides === 'object' && !Array.isArray(p.overrides))
        ? (p.overrides as Record<string, unknown>)
        : {};
      await h.onSaveUISection({ id, forOperation, extends: 'auto', title, preferredSurface, overrides });
      return `已落盘 A2UI 表单配置「${title}」(ui/${id}.yaml)`;
    }
    case 'upsert_ui_view': {
      if (!h.onSaveUIView) return '当前工作台未启用只读视图配置保存';
      const forOperation = String(p.forOperation || h.ws.operations[0]?.id || '').trim();
      const id = String(p.id || `view.${forOperation || Date.now().toString(36)}`).trim();
      const title = String(p.title || '数据视图').trim();
      const preferredSurface = String(p.preferredSurface || 'side_panel').trim();
      const blocks = Array.isArray(p.blocks) ? (p.blocks as Array<Record<string, unknown>>) : [];
      await h.onSaveUIView({ id, forOperation, title, preferredSurface, blocks });
      return `已落盘 A2UI 只读视图「${title}」(ui/${id}.yaml)`;
    }
    case 'propose_flowlang_diff': {
      const path = String(p.path || '').trim();
      const content = typeof p.content === 'string' ? p.content : '';
      const summary = String(p.summary || action.summary || '').trim();
      if (!path) return '缺少目标 FlowLang 文件路径（需为 apis/*.api 或 flows/*.flow）';
      if (!content.trim()) return `FlowLang 文件 ${path} 内容不能为空`;
      if (h.onSaveFlowLangFile) {
        await h.onSaveFlowLangFile(path, content);
      } else {
        await saveFlowLangFile(h.ws.packDir, path, content);
      }
      return `已写入 FlowLang 变更 ${path}${summary ? `（${summary}）` : ''}`;
    }
    case 'open_import':
      h.onOpenImportModal();
      return '已打开 OpenAPI / HAR / curl 导入器';
    case 'run_validation': {
      const res = await h.onValidatePack();
      return res.publishable ? `静态校验通过 ✓（无阻断问题）` : `静态校验发现 ${res.issues.length} 个问题、${res.unresolved_conflicts} 条未决冲突`;
    }
    default:
      return '暂不支持该操作类型';
  }
}
