import type { UploadMediaResult, ValueSetQueryParams, ValueSetQueryResult } from '@fde/a2ui-kit';
import type { SimulateUploadRequest, SimulateValueSetRequest } from '../bizPackStudioTypes';

type CallServerFn = <T>(path: string, body: unknown, packDir: string, fallback: () => T) => Promise<T>;

async function fileToBase64(file: File): Promise<string> {
  const buf = typeof file.arrayBuffer === 'function' ? await file.arrayBuffer() : new Uint8Array(0).buffer;
  const bytes = new Uint8Array(buf);
  let binary = '';
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]);
  }
  if (typeof btoa === 'function') {
    return btoa(binary);
  }
  return '';
}

function buildDemoValueSetResult(req: SimulateValueSetRequest): ValueSetQueryResult {
  const id = req.value_set_id || 'options';
  const q = (req.q ?? '').trim();
  const base = req.parent_id
    ? [
        { value: `${req.parent_id}_leaf_1`, label: '子类目 1', path: `${req.parent_id} / 子类目 1`, has_children: false },
        { value: `${req.parent_id}_leaf_2`, label: '子类目 2', path: `${req.parent_id} / 子类目 2`, has_children: false },
      ]
    : [
        { value: `${id}_opt_1`, label: `${id} 演示选项 1`, has_children: true },
        { value: `${id}_opt_2`, label: `${id} 演示选项 2`, has_children: false },
      ];
  if (!q) return { items: base };
  const filtered = base.filter((it) => it.label.toLowerCase().includes(q.toLowerCase()) || it.value.toLowerCase().includes(q.toLowerCase()));
  return {
    items: filtered.length > 0 ? filtered : [{ value: `${id}_match_${q}`, label: `${id}（演示匹配：${q}）` }],
  };
}

function buildDemoUploadResult(channelId: string, file: File): UploadMediaResult {
  const safeName = (file.name || 'upload.bin').replace(/[^a-zA-Z0-9._-]/g, '_');
  const id = `sim_${Date.now().toString(36)}`;
  return {
    asset_id: id,
    url: `https://sim.local/assets/${encodeURIComponent(channelId)}/${id}-${safeName}`,
  };
}

export function createSimulateAssetMethods(
  callServer: CallServerFn,
  getBaseUrl: (packDir: string) => string | undefined,
) {
  return {
    simulateValueSet: async (req: SimulateValueSetRequest): Promise<ValueSetQueryResult> => {
      const payload: SimulateValueSetRequest = req.base_url ? req : { ...req, base_url: getBaseUrl(req.pack_dir) };
      return callServer<ValueSetQueryResult>(
        '/studio/v2/simulate/value-sets',
        payload,
        req.pack_dir,
        () => buildDemoValueSetResult(payload),
      );
    },
    simulateUpload: async (req: SimulateUploadRequest, file: File): Promise<UploadMediaResult> => {
      const contentBase64 = await fileToBase64(file);
      const payload = {
        pack_dir: req.pack_dir,
        session_id: req.session_id,
        base_url: req.base_url ?? getBaseUrl(req.pack_dir),
        context_params: req.context_params,
        channel_id: req.channel_id,
        filename: req.filename || file.name || 'upload.bin',
        content_base64: contentBase64,
      };
      return callServer<UploadMediaResult>(
        '/studio/v2/simulate/uploads',
        payload,
        req.pack_dir,
        () => buildDemoUploadResult(req.channel_id, file),
      );
    },
  };
}

export function toSimulateValueSetRequest(
  packDir: string,
  params: ValueSetQueryParams,
  opts: { sessionId?: string; baseUrl?: string; contextParams?: Record<string, string> },
): SimulateValueSetRequest {
  return {
    pack_dir: packDir,
    session_id: opts.sessionId,
    base_url: opts.baseUrl || undefined,
    context_params: opts.contextParams,
    value_set_id: params.valueSetId,
    q: params.q,
    parent_id: params.parentId,
    limit: params.pageSize,
    ids: params.ids,
    deps: params.deps,
  };
}
