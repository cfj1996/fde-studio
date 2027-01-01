import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Card,
  ConfigProvider,
  Drawer,
  Form,
  Input,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { CheckCircle2, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { RegistryClient } from '../api/registryClient';
import type {
  ApiMode,
  BillingUnit,
  FxRate,
  ModelCatalogEntry,
  ModelModality,
  ModelPricingVersion,
  ProviderAccount,
  ProviderProtocol,
  SceneConfig,
  VendorRole,
} from '../types/platform';
import { getRolePermissions } from '../utils/rbac';

interface ModelRegistryPanelProps {
  mode: ApiMode;
  role: VendorRole;
  getToken?: () => string;
  onNotify: (kind: 'info' | 'error', text: string) => void;
}

const PROTOCOL_DEFAULTS: Record<ProviderProtocol, { vendor: string; baseUrl: string; label: string }> = {
  gemini_native: { vendor: 'gemini', baseUrl: 'https://generativelanguage.googleapis.com', label: 'Gemini Native' },
  openai_compat: { vendor: 'openai', baseUrl: 'https://api.openai.com/v1', label: 'OpenAI 兼容（DeepSeek/GLM/Qwen/Kimi/豆包/MiniMax 等）' },
  openrouter: { vendor: 'openrouter', baseUrl: 'https://openrouter.ai', label: 'OpenRouter（含自动价格参考）' },
  anthropic_native: { vendor: 'anthropic', baseUrl: 'https://api.anthropic.com', label: 'Anthropic Claude' },
  custom_http: { vendor: 'custom', baseUrl: 'https://', label: '自定义 HTTP' },
};

interface VendorPreset {
  key: string;
  label: string;
  vendor: string;
  protocol: ProviderProtocol;
  baseUrl: string;
  group: 'domestic' | 'global' | 'private';
}

const VENDOR_PRESETS: VendorPreset[] = [
  // 国产主流模型厂商（均支持 OpenAI 兼容协议）
  { key: 'deepseek', label: 'DeepSeek（深度求索）', vendor: 'deepseek', protocol: 'openai_compat', baseUrl: 'https://api.deepseek.com/v1', group: 'domestic' },
  { key: 'zhipu', label: '智谱 GLM（BigModel）', vendor: 'zhipu', protocol: 'openai_compat', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', group: 'domestic' },
  { key: 'qwen', label: '通义千问 Qwen（阿里云百炼）', vendor: 'qwen', protocol: 'openai_compat', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', group: 'domestic' },
  { key: 'moonshot', label: '月之暗面 Kimi（Moonshot）', vendor: 'moonshot', protocol: 'openai_compat', baseUrl: 'https://api.moonshot.cn/v1', group: 'domestic' },
  { key: 'doubao', label: '字节豆包（火山方舟 Ark）', vendor: 'doubao', protocol: 'openai_compat', baseUrl: 'https://ark.cn-beijing.volces.com/api/v3', group: 'domestic' },
  { key: 'minimax', label: 'MiniMax（海螺）', vendor: 'minimax', protocol: 'openai_compat', baseUrl: 'https://api.minimax.chat/v1', group: 'domestic' },
  { key: 'siliconflow', label: '硅基流动 SiliconFlow', vendor: 'siliconflow', protocol: 'openai_compat', baseUrl: 'https://api.siliconflow.cn/v1', group: 'domestic' },
  { key: 'baichuan', label: '百川智能 Baichuan', vendor: 'baichuan', protocol: 'openai_compat', baseUrl: 'https://api.baichuan-ai.com/v1', group: 'domestic' },
  { key: 'yi', label: '零一万物 Yi', vendor: 'yi', protocol: 'openai_compat', baseUrl: 'https://api.lingyiwanwu.com/v1', group: 'domestic' },
  { key: 'stepfun', label: '阶跃星辰 StepFun', vendor: 'stepfun', protocol: 'openai_compat', baseUrl: 'https://api.stepfun.com/v1', group: 'domestic' },
  { key: 'spark', label: '讯飞星火 Spark', vendor: 'spark', protocol: 'openai_compat', baseUrl: 'https://spark-api-open.xf-yun.com/v1', group: 'domestic' },
  { key: 'qianfan', label: '百度千帆（文心）', vendor: 'qianfan', protocol: 'openai_compat', baseUrl: 'https://qianfan.baidubce.com/v2', group: 'domestic' },
  { key: 'hunyuan', label: '腾讯混元', vendor: 'hunyuan', protocol: 'openai_compat', baseUrl: 'https://api.hunyuan.cloud.tencent.com/v1', group: 'domestic' },
  // 海外主流厂商
  { key: 'openai', label: 'OpenAI', vendor: 'openai', protocol: 'openai_compat', baseUrl: 'https://api.openai.com/v1', group: 'global' },
  { key: 'gemini', label: 'Google Gemini', vendor: 'gemini', protocol: 'gemini_native', baseUrl: 'https://generativelanguage.googleapis.com', group: 'global' },
  { key: 'anthropic', label: 'Anthropic Claude', vendor: 'anthropic', protocol: 'anthropic_native', baseUrl: 'https://api.anthropic.com', group: 'global' },
  { key: 'openrouter', label: 'OpenRouter（聚合）', vendor: 'openrouter', protocol: 'openrouter', baseUrl: 'https://openrouter.ai', group: 'global' },
  // 私有化 / 自定义
  { key: 'vllm_private', label: '私有部署 vLLM / Ollama', vendor: 'vllm_private', protocol: 'openai_compat', baseUrl: 'http://127.0.0.1:8000/v1', group: 'private' },
  { key: 'custom', label: '自定义 HTTP', vendor: 'custom', protocol: 'custom_http', baseUrl: 'https://', group: 'private' },
];

const MODALITY_LABELS: Record<ModelModality, { label: string; color: string }> = {
  chat: { label: '对话/推理', color: 'geekblue' },
  image: { label: '图片生成', color: 'purple' },
  video: { label: '视频生成', color: 'magenta' },
  audio_tts: { label: '语音合成 TTS', color: 'cyan' },
  audio_asr: { label: '语音识别 ASR', color: 'blue' },
  embedding: { label: '向量 Embedding', color: 'green' },
  rerank: { label: '重排 Rerank', color: 'orange' },
};

const BILLING_UNIT_LABELS: Record<BillingUnit, string> = {
  token: 'Token（每 100 万）',
  image: '按张（/张）',
  video_second: '视频时长（/秒）',
  audio_second: '音频时长（/秒）',
  audio_char: '音频字符（/千字）',
  request: '按次（/次）',
};

export function ModelRegistryPanel({ mode, role, getToken, onNotify }: ModelRegistryPanelProps) {
  const client = useMemo(() => new RegistryClient(mode, '/ops/api', getToken), [mode, getToken]);
  const perms = getRolePermissions(role);
  const canEditPricing = role === 'vendor_super_admin' || role === 'vendor_billing';

  const [accounts, setAccounts] = useState<ProviderAccount[]>([]);
  const [models, setModels] = useState<ModelCatalogEntry[]>([]);
  const [fxRates, setFxRates] = useState<FxRate[]>([]);
  const [scenes, setScenes] = useState<SceneConfig[]>([]);
  const [modalityFilter, setModalityFilter] = useState<string>('all');
  const [syncingId, setSyncingId] = useState<string | null>(null);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [draftTesting, setDraftTesting] = useState(false);
  const [draftTestResult, setDraftTestResult] = useState<{
    ok: boolean;
    text: string;
  } | null>(null);

  const [accountDrawerOpen, setAccountDrawerOpen] = useState(false);
  const [editingAccount, setEditingAccount] = useState<ProviderAccount | null>(null);
  const [accountForm] = Form.useForm();

  const [pricingDrawerModel, setPricingDrawerModel] = useState<ModelCatalogEntry | null>(null);
  const [pricingHistory, setPricingHistory] = useState<ModelPricingVersion[]>([]);
  const [pricingForm] = Form.useForm();

  const [sceneDrawerOpen, setSceneDrawerOpen] = useState(false);
  const [sceneForm] = Form.useForm();
  const watchedSceneModality = (Form.useWatch('modality', sceneForm) ?? 'chat') as ModelModality;

  const reloadAll = useCallback(async () => {
    try {
      const [accs, mdls, rates, scs] = await Promise.all([
        client.listProviderAccounts(),
        client.listModels(),
        client.listFxRates(),
        client.listScenes(),
      ]);
      setAccounts(accs);
      setModels(mdls);
      setFxRates(rates);
      setScenes(scs);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '加载多模态模型中心失败');
    }
  }, [client, onNotify]);

  useEffect(() => {
    void reloadAll();
  }, [reloadAll]);

  async function handleSaveAccount(values: {
    name: string;
    protocol: ProviderProtocol;
    vendor: string;
    base_url: string;
    api_key?: string;
    region?: string;
    enabled?: boolean;
  }) {
    const rawKey = (values.api_key ?? '').trim();
    accountForm.setFieldValue('api_key', '');
    try {
      if (editingAccount) {
        const patch: {
          name?: string;
          base_url?: string;
          region?: string;
          api_key?: string;
          enabled?: boolean;
        } = {
          name: values.name,
          base_url: values.base_url,
          region: values.region,
          enabled: values.enabled,
        };
        if (rawKey) {
          patch.api_key = rawKey;
        }
        const updated = await client.updateProviderAccount(editingAccount.id, patch);
        setAccountDrawerOpen(false);
        setEditingAccount(null);
        accountForm.resetFields();
        await reloadAll();
        onNotify(
          'info',
          `已更新服务商「${updated.name}」${rawKey ? `（新密钥：${updated.masked_api_key}）` : '（保留原加密密钥）'}`,
        );
        return;
      }

      if (!rawKey) {
        onNotify('error', '新建服务商必须填写 API Key');
        return;
      }
      const created = await client.createProviderAccount({
        name: values.name,
        protocol: values.protocol,
        vendor: values.vendor,
        base_url: values.base_url,
        region: values.region,
        api_key: rawKey,
      });
      setAccountDrawerOpen(false);
      accountForm.resetFields();
      await reloadAll();
      onNotify('info', `已接入服务商「${created.name}」（脱敏密钥：${created.masked_api_key}）`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : editingAccount ? '更新服务商失败' : '接入服务商失败');
    }
  }

  function openCreateAccountDrawer() {
    setEditingAccount(null);
    setDraftTestResult(null);
    accountForm.resetFields();
    accountForm.setFieldsValue({
      preset: 'deepseek',
      protocol: 'openai_compat',
      vendor: 'deepseek',
      name: 'DeepSeek 官方',
      base_url: 'https://api.deepseek.com/v1',
      enabled: true,
    });
    setAccountDrawerOpen(true);
  }

  function openEditAccountDrawer(acc: ProviderAccount) {
    setEditingAccount(acc);
    setDraftTestResult(null);
    accountForm.resetFields();
    accountForm.setFieldsValue({
      protocol: acc.protocol,
      vendor: acc.vendor,
      name: acc.name,
      base_url: acc.base_url,
      region: acc.region ?? '',
      api_key: '',
      enabled: acc.enabled,
    });
    setAccountDrawerOpen(true);
  }

  async function handleTestDraftAccount() {
    setDraftTestResult(null);
    const values = accountForm.getFieldsValue(['protocol', 'vendor', 'base_url', 'region', 'api_key']);
    const rawKey = (values.api_key ?? '').trim();
    if (!values.protocol || !values.base_url) {
      setDraftTestResult({ ok: false, text: '请先填写协议类型与 API Base URL' });
      return;
    }
    setDraftTesting(true);
    try {
      const res = editingAccount && !rawKey
        ? await client.testProviderAccount(editingAccount.id)
        : await client.testProviderAccountDraft({
            protocol: values.protocol,
            vendor: values.vendor ?? '',
            base_url: values.base_url,
            region: values.region,
            api_key: rawKey,
          });
      setDraftTestResult({
        ok: true,
        text: `验证成功：上游连通正常，发现 ${res.discovered_count} 个可用模型`,
      });
    } catch (err) {
      setDraftTestResult({
        ok: false,
        text: `验证失败：${err instanceof Error ? err.message : '连接上游失败'}`,
      });
    } finally {
      setDraftTesting(false);
    }
  }

  async function handleToggleAccount(acc: ProviderAccount, checked: boolean) {
    try {
      await client.updateProviderAccount(acc.id, { enabled: checked });
      await reloadAll();
      onNotify('info', `${checked ? '已启用' : '已停用'}服务商「${acc.name}」`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '更新服务商状态失败');
    }
  }

  async function handleDeleteAccount(acc: ProviderAccount) {
    try {
      await client.deleteProviderAccount(acc.id);
      await reloadAll();
      onNotify('info', `已删除服务商「${acc.name}」`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '删除服务商失败');
    }
  }

  async function handleTestAccount(acc: ProviderAccount) {
    setTestingId(acc.id);
    try {
      const res = await client.testProviderAccount(acc.id);
      onNotify('info', `验证成功：「${acc.name}」连通正常，发现 ${res.discovered_count} 个可用模型`);
    } catch (err) {
      onNotify('error', `验证失败（${acc.name}）：${err instanceof Error ? err.message : '连接上游失败'}`);
    } finally {
      setTestingId(null);
    }
  }

  async function handleSync(accountId: string) {
    setSyncingId(accountId);
    try {
      const res = await client.syncAccountModels(accountId);
      await reloadAll();
      onNotify('info', `同步完成：共发现 ${res.discovered_total} 个模型（新增 ${res.created}，更新 ${res.updated}，软下线 ${res.removed}）`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '远程拉取模型失败');
    } finally {
      setSyncingId(null);
    }
  }

  async function handleToggleModel(entry: ModelCatalogEntry, checked: boolean) {
    try {
      await client.patchModel(entry.id, { enabled: checked });
      await reloadAll();
      onNotify('info', `${checked ? '已启用' : '已停用'}模型 ${entry.display_name}`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '更新模型状态失败');
    }
  }

  async function openPricingDrawer(entry: ModelCatalogEntry) {
    setPricingDrawerModel(entry);
    const defaultUnit: BillingUnit =
      entry.modality === 'image' ? 'image' :
      entry.modality === 'video' ? 'video_second' :
      entry.modality === 'audio_asr' ? 'audio_second' :
      entry.modality === 'audio_tts' ? 'audio_char' : 'token';
    pricingForm.setFieldsValue({
      currency: 'CNY',
      billing_unit: defaultUnit,
      input_per_1m: 0,
      output_per_1m: 0,
      cached_input_per_1m: 0,
      reasoning_per_1m: 0,
      unit_price: 0,
      notes: '',
    });
    const hist = await client.listModelPricing(entry.id);
    setPricingHistory(hist);
  }

  async function handleSavePricing(values: {
    currency: string;
    billing_unit: BillingUnit;
    input_per_1m?: number;
    output_per_1m?: number;
    cached_input_per_1m?: number;
    reasoning_per_1m?: number;
    unit_price?: number;
    notes?: string;
  }) {
    if (!pricingDrawerModel) return;
    try {
      const updated = await client.createModelPricing(pricingDrawerModel.id, values);
      setPricingHistory(updated);
      pricingForm.setFieldValue('notes', '');
      onNotify('info', `已为 ${pricingDrawerModel.display_name} 发布新计价版本（v${updated[0]?.version ?? ''}）`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '发布计价版本失败');
    }
  }

  async function handleSaveScene(values: {
    code: string;
    name: string;
    description?: string;
    modality: ModelModality;
    default_thinking_level?: string;
    allow_thinking_override?: boolean;
    model_ids: string[];
    timeout_ms?: number;
  }) {
    try {
      await client.upsertScene({
        code: values.code.trim(),
        name: values.name.trim(),
        description: values.description,
        modality: values.modality,
        default_params: values.modality === 'chat' && values.default_thinking_level
          ? { thinking_level: values.default_thinking_level }
          : {},
        allow_thinking_override: values.allow_thinking_override ?? true,
        allowed_thinking_levels: ['none', 'low', 'medium', 'high'],
        timeout_ms: values.timeout_ms ?? 30000,
        failover_on_429: true,
        failover_on_5xx: true,
        bindings: (values.model_ids ?? []).map((mid, idx) => ({ model_catalog_id: mid, priority: idx + 1 })),
      });
      setSceneDrawerOpen(false);
      sceneForm.resetFields();
      await reloadAll();
      onNotify('info', `已保存场景路由 ${values.code}`);
    } catch (err) {
      onNotify('error', err instanceof Error ? err.message : '保存场景路由失败');
    }
  }

  const filteredModels = modalityFilter === 'all'
    ? models
    : models.filter((m) => m.modality === modalityFilter);

  const enabledModelsByModality = models.filter((m) => m.enabled && m.modality === watchedSceneModality);

  const tabItems = [
    {
      key: 'accounts',
      label: `服务商接入 (${accounts.length})`,
      children: (
        <Space orientation="vertical" style={{ width: '100%' }} size="middle">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <Typography.Text type="secondary">
              接入服务商后点击「拉取远程模型」，系统自动识别对话/思考/图片/视频/语音/向量模态，无需手填模型 ID。
            </Typography.Text>
            <Button
              type="primary"
              icon={<Plus size={14} />}
              disabled={!perms.canManageProviders}
              onClick={openCreateAccountDrawer}
              data-testid="add-provider-account-btn"
            >
              接入新服务商
            </Button>
          </div>
          <Table
            rowKey="id"
            size="small"
            pagination={false}
            dataSource={accounts}
            columns={[
              { title: '服务商名称', dataIndex: 'name' },
              {
                title: '厂商',
                dataIndex: 'vendor',
                render: (v: string) => <Tag color="blue">{v}</Tag>,
              },
              {
                title: '协议',
                dataIndex: 'protocol',
                render: (p: ProviderProtocol) => <Tag>{p}</Tag>,
              },
              {
                title: '启用',
                dataIndex: 'enabled',
                render: (enabled: boolean, row) => (
                  <Switch
                    size="small"
                    checked={enabled}
                    disabled={!perms.canManageProviders}
                    onChange={(c) => void handleToggleAccount(row, c)}
                  />
                ),
              },
              {
                title: '脱敏密钥',
                dataIndex: 'masked_api_key',
                render: (k: string) => <code>{k || '-'}</code>,
              },
              {
                title: '同步状态',
                dataIndex: 'sync_status',
                render: (s: string) => (
                  <Tag color={s === 'ok' ? 'green' : s === 'failed' ? 'red' : 'default'}>{s}</Tag>
                ),
              },
              {
                title: '操作',
                key: 'actions',
                render: (_, row) => (
                  <Space size="small">
                    <Button
                      size="small"
                      icon={<Pencil size={13} />}
                      disabled={!perms.canManageProviders}
                      onClick={() => openEditAccountDrawer(row)}
                      data-testid={`edit-provider-account-${row.id}`}
                    >
                      编辑
                    </Button>
                    <Button
                      size="small"
                      icon={<CheckCircle2 size={13} />}
                      loading={testingId === row.id}
                      disabled={!perms.canManageProviders}
                      onClick={() => void handleTestAccount(row)}
                      data-testid={`test-provider-account-${row.id}`}
                    >
                      验证
                    </Button>
                    <Button
                      size="small"
                      icon={<RefreshCw size={13} />}
                      loading={syncingId === row.id}
                      disabled={!perms.canManageProviders}
                      onClick={() => void handleSync(row.id)}
                    >
                      拉取远程模型
                    </Button>
                    <Popconfirm
                      title={`确定删除「${row.name}」？`}
                      description="将同时清理该服务商下同步的模型目录记录。"
                      onConfirm={() => void handleDeleteAccount(row)}
                    >
                      <Button
                        size="small"
                        danger
                        icon={<Trash2 size={13} />}
                        disabled={!perms.canManageProviders}
                        data-testid={`delete-provider-account-${row.id}`}
                      >
                        删除
                      </Button>
                    </Popconfirm>
                  </Space>
                ),
              },
            ]}
          />
        </Space>
      ),
    },
    {
      key: 'models',
      label: `模型目录 (${models.length})`,
      children: (
        <Space orientation="vertical" style={{ width: '100%' }} size="middle">
          <Space wrap>
            <Select
              value={modalityFilter}
              onChange={setModalityFilter}
              style={{ width: 180 }}
              options={[
                { value: 'all', label: '全部模态' },
                ...Object.entries(MODALITY_LABELS).map(([k, v]) => ({ value: k, label: v.label })),
              ]}
            />
          </Space>
          <Table
            rowKey="id"
            size="small"
            pagination={{ pageSize: 10 }}
            dataSource={filteredModels}
            columns={[
              {
                title: '模型',
                key: 'model',
                render: (_, m) => (
                  <div>
                    <div style={{ fontWeight: 600 }}>{m.display_name}</div>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {m.remote_model_id}
                    </Typography.Text>
                  </div>
                ),
              },
              {
                title: '模态',
                dataIndex: 'modality',
                render: (mod: ModelModality) => (
                  <Tag color={MODALITY_LABELS[mod]?.color}>{MODALITY_LABELS[mod]?.label ?? mod}</Tag>
                ),
              },
              {
                title: '同步状态',
                dataIndex: 'sync_status',
                render: (st: string) => (
                  <Tag color={st === 'active' ? 'green' : st === 'removed' ? 'red' : 'gold'}>{st}</Tag>
                ),
              },
              {
                title: '启用',
                dataIndex: 'enabled',
                render: (en: boolean, m) => (
                  <Switch
                    checked={en}
                    disabled={!perms.canManageProviders}
                    onChange={(v) => void handleToggleModel(m, v)}
                  />
                ),
              },
              {
                title: '计价',
                key: 'pricing',
                render: (_, m) => (
                  <Button size="small" onClick={() => void openPricingDrawer(m)}>
                    CNY 计价版本
                  </Button>
                ),
              },
            ]}
          />
        </Space>
      ),
    },
    {
      key: 'fx',
      label: '汇率配置（CNY 基准）',
      children: (
        <Space orientation="vertical" style={{ width: '100%' }} size="middle">
          <Alert
            type="info"
            showIcon
            message="平台账本统一以人民币（CNY）为基准币种入账；外币模型按入账时的汇率快照自动折算为 CNY。"
          />
          <Table
            rowKey="currency"
            size="small"
            pagination={false}
            dataSource={fxRates}
            columns={[
              { title: '币种', dataIndex: 'currency' },
              {
                title: '折算 CNY 汇率（1 外币 = ? CNY）',
                dataIndex: 'rate_to_cny',
                render: (rate: number, row) => (
                  <InputNumber
                    min={0.0001}
                    step={0.05}
                    value={rate}
                    disabled={!canEditPricing || row.currency === 'CNY'}
                    onChange={(v) => {
                      if (typeof v === 'number' && v > 0) {
                        void client.upsertFxRate(row.currency, v).then(() => reloadAll());
                      }
                    }}
                  />
                ),
              },
              { title: '来源', dataIndex: 'source' },
            ]}
          />
        </Space>
      ),
    },
    {
      key: 'scenes',
      label: `场景路由 (${scenes.length})`,
      children: (
        <Space orientation="vertical" style={{ width: '100%' }} size="middle">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <Typography.Text type="secondary">
              业务端按场景编码（如 <code>scene:agent_reasoning</code>）调用；候选模型仅可从已启用的同模态目录中下拉选择。
            </Typography.Text>
            <Button
              type="primary"
              icon={<Plus size={14} />}
              disabled={!perms.canEditRoutingPolicies}
              onClick={() => {
                sceneForm.setFieldsValue({
                  modality: 'chat',
                  default_thinking_level: 'medium',
                  allow_thinking_override: true,
                  timeout_ms: 30000,
                  model_ids: [],
                });
                setSceneDrawerOpen(true);
              }}
              data-testid="add-scene-btn"
            >
              新增场景路由
            </Button>
          </div>
          <Table
            rowKey="code"
            size="small"
            pagination={false}
            dataSource={scenes}
            columns={[
              {
                title: '场景编码',
                key: 'code',
                render: (_, s) => (
                  <div>
                    <code style={{ fontWeight: 600 }}>scene:{s.code}</code>
                    <div style={{ fontSize: 12, color: '#64748b' }}>{s.name}</div>
                  </div>
                ),
              },
              {
                title: '模态',
                dataIndex: 'modality',
                render: (mod: ModelModality) => (
                  <Tag color={MODALITY_LABELS[mod]?.color}>{MODALITY_LABELS[mod]?.label ?? mod}</Tag>
                ),
              },
              {
                title: '默认思考等级',
                key: 'thinking',
                render: (_, s) => String(s.default_params?.thinking_level ?? '-'),
              },
              {
                title: '绑定模型数',
                key: 'bindings',
                render: (_, s) => s.bindings?.length ?? 0,
              },
            ]}
          />
        </Space>
      ),
    },
  ];

  return (
    <ConfigProvider locale={zhCN}>
      <Card
        title="多模态模型接入 · 远程发现 · CNY 计价与场景聚合"
        style={{ marginTop: 16 }}
        data-testid="multimodal-registry-panel"
      >
        <Tabs items={tabItems} />
      </Card>

      <Drawer
        title={
          editingAccount
            ? `编辑服务商 · ${editingAccount.name}`
            : '接入新服务商（密钥信封加密存储）'
        }
        open={accountDrawerOpen}
        forceRender
        onClose={() => {
          setAccountDrawerOpen(false);
          setEditingAccount(null);
        }}
        size={480}
      >
        <Form form={accountForm} layout="vertical" onFinish={(v) => void handleSaveAccount(v)}>
          {!editingAccount && (
            <Form.Item name="preset" label="快速选择厂商预设（含国产主流模型）">
              <Select
                showSearch
                optionFilterProp="label"
                placeholder="选择 DeepSeek / 智谱 GLM / 通义千问 / Kimi / 豆包..."
                options={[
                  {
                    label: '国产主流厂商',
                    options: VENDOR_PRESETS.filter((p) => p.group === 'domestic').map((p) => ({
                      value: p.key,
                      label: p.label,
                    })),
                  },
                  {
                    label: '海外主流厂商',
                    options: VENDOR_PRESETS.filter((p) => p.group === 'global').map((p) => ({
                      value: p.key,
                      label: p.label,
                    })),
                  },
                  {
                    label: '私有部署 / 自定义',
                    options: VENDOR_PRESETS.filter((p) => p.group === 'private').map((p) => ({
                      value: p.key,
                      label: p.label,
                    })),
                  },
                ]}
                onChange={(key: string) => {
                  const found = VENDOR_PRESETS.find((p) => p.key === key);
                  if (found) {
                    accountForm.setFieldsValue({
                      protocol: found.protocol,
                      vendor: found.vendor,
                      base_url: found.baseUrl,
                      name: found.label,
                    });
                  }
                }}
              />
            </Form.Item>
          )}
          <Form.Item name="protocol" label="协议类型" rules={[{ required: true }]}>
            <Select
              disabled={Boolean(editingAccount)}
              options={Object.entries(PROTOCOL_DEFAULTS).map(([k, v]) => ({ value: k, label: v.label }))}
              onChange={(p: ProviderProtocol) => {
                accountForm.setFieldsValue({
                  vendor: PROTOCOL_DEFAULTS[p].vendor,
                  base_url: PROTOCOL_DEFAULTS[p].baseUrl,
                });
              }}
            />
          </Form.Item>
          <Form.Item name="name" label="服务商名称" rules={[{ required: true }]}>
            <Input placeholder="例如：DeepSeek 生产主账号" />
          </Form.Item>
          <Form.Item name="vendor" label="厂商标识" rules={[{ required: true }]}>
            <Input
              disabled={Boolean(editingAccount)}
              placeholder="deepseek / zhipu / qwen / moonshot / doubao / minimax / openai / gemini"
            />
          </Form.Item>
          <Form.Item name="base_url" label="API Base URL" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="region" label="地域（可选）">
            <Input placeholder="例如：cn-beijing / global" />
          </Form.Item>
          <Form.Item
            name="api_key"
            label={
              editingAccount
                ? `API Key（留空保留原密钥 ${editingAccount.masked_api_key || ''}，填写则轮换加密）`
                : 'API Key（提交后立即清空且仅存密文）'
            }
            rules={editingAccount ? [] : [{ required: true, message: '请输入 API Key' }]}
          >
            <Input.Password
              autoComplete="new-password"
              placeholder={editingAccount ? '留空表示不修改密钥' : 'sk-... / AIza...'}
            />
          </Form.Item>
          {editingAccount && (
            <Form.Item name="enabled" label="启用状态" valuePropName="checked">
              <Switch checkedChildren="启用" unCheckedChildren="停用" />
            </Form.Item>
          )}
          {draftTestResult && (
            <Alert
              type={draftTestResult.ok ? 'success' : 'error'}
              showIcon
              title={draftTestResult.text}
              style={{ marginBottom: 12 }}
            />
          )}
          <Space style={{ width: '100%' }}>
            <Button
              icon={<CheckCircle2 size={14} />}
              loading={draftTesting}
              onClick={() => void handleTestDraftAccount()}
              data-testid="test-draft-provider-btn"
            >
              验证连接
            </Button>
            <Button type="primary" htmlType="submit" style={{ flex: 1 }}>
              {editingAccount ? '保存修改' : '保存服务商凭证'}
            </Button>
          </Space>
        </Form>
      </Drawer>

      <Drawer
        title={pricingDrawerModel ? `CNY 计价版本：${pricingDrawerModel.display_name}` : 'CNY 计价版本'}
        open={!!pricingDrawerModel}
        onClose={() => setPricingDrawerModel(null)}
        size={520}
      >
        <Form form={pricingForm} layout="vertical" onFinish={(v) => void handleSavePricing(v)}>
          <Space style={{ width: '100%' }} size="middle">
            <Form.Item name="currency" label="标价币种" style={{ width: 140 }}>
              <Select options={[{ value: 'CNY', label: 'CNY (¥)' }, { value: 'USD', label: 'USD ($)' }, { value: 'EUR', label: 'EUR (€)' }]} />
            </Form.Item>
            <Form.Item name="billing_unit" label="计费单位" style={{ width: 220 }}>
              <Select options={Object.entries(BILLING_UNIT_LABELS).map(([k, v]) => ({ value: k, label: v }))} />
            </Form.Item>
          </Space>
          <Space wrap>
            <Form.Item name="input_per_1m" label="输入价 / 1M">
              <InputNumber min={0} step={0.1} />
            </Form.Item>
            <Form.Item name="output_per_1m" label="输出价 / 1M">
              <InputNumber min={0} step={0.1} />
            </Form.Item>
            <Form.Item name="cached_input_per_1m" label="缓存读 / 1M">
              <InputNumber min={0} step={0.1} />
            </Form.Item>
            <Form.Item name="unit_price" label="非 Token 单价">
              <InputNumber min={0} step={0.01} />
            </Form.Item>
          </Space>
          <Form.Item name="notes" label="变更备注">
            <Input placeholder="例如：官方调价，仅对新请求生效" />
          </Form.Item>
          <Button type="primary" htmlType="submit" disabled={!canEditPricing} block>
            发布新计价版本（不修改历史账单）
          </Button>
        </Form>

        <Typography.Title level={5} style={{ marginTop: 24 }}>
          版本历史
        </Typography.Title>
        <Timeline
          items={pricingHistory.map((pv) => ({
            children: (
              <div>
                <strong>v{pv.version}</strong> · {pv.currency} / {pv.billing_unit} ·{' '}
                {pv.billing_unit === 'token'
                  ? `输入 ${pv.input_per_1m} / 输出 ${pv.output_per_1m}`
                  : `单价 ${pv.unit_price}`}
                <div style={{ fontSize: 12, color: '#64748b' }}>
                  {pv.notes || '无备注'} {pv.effective_to ? '（已归档）' : '（当前生效）'}
                </div>
              </div>
            ),
          }))}
        />
      </Drawer>

      <Drawer
        title="新增 / 编辑场景路由"
        open={sceneDrawerOpen}
        onClose={() => setSceneDrawerOpen(false)}
        size={500}
      >
        <Form form={sceneForm} layout="vertical" onFinish={(v) => void handleSaveScene(v)}>
          <Form.Item name="code" label="场景编码" rules={[{ required: true }]}>
            <Input placeholder="例如：agent_reasoning / image_gen / video_gen" />
          </Form.Item>
          <Form.Item name="name" label="场景名称" rules={[{ required: true }]}>
            <Input placeholder="例如：智能体深度推理" />
          </Form.Item>
          <Form.Item name="modality" label="场景模态" rules={[{ required: true }]}>
            <Select options={Object.entries(MODALITY_LABELS).map(([k, v]) => ({ value: k, label: v.label }))} />
          </Form.Item>
          {watchedSceneModality === 'chat' && (
            <>
              <Form.Item name="default_thinking_level" label="默认思考等级">
                <Select options={['none', 'low', 'medium', 'high'].map((l) => ({ value: l, label: l }))} />
              </Form.Item>
              <Form.Item name="allow_thinking_override" label="允许业务端覆盖思考等级" valuePropName="checked">
                <Switch />
              </Form.Item>
            </>
          )}
          <Form.Item
            name="model_ids"
            label="主备候选模型（从已启用的同模态目录选择）"
            rules={[{ required: true, message: '请至少选择一个已启用的同模态模型' }]}
          >
            <Select
              mode="multiple"
              placeholder="按优先级依次选择主备模型"
              options={enabledModelsByModality.map((m) => ({
                value: m.id,
                label: `${m.display_name} (${m.remote_model_id})`,
              }))}
            />
          </Form.Item>
          <Form.Item name="timeout_ms" label="超时阈值（ms）">
            <InputNumber min={1000} step={1000} style={{ width: '100%' }} />
          </Form.Item>
          <Button type="primary" htmlType="submit" block>
            保存场景路由
          </Button>
        </Form>
      </Drawer>
    </ConfigProvider>
  );
}
