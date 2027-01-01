import { useState } from 'react';
import type { StudioAuthSession } from '../../auth/studioAuth';
import { fetchHubContractStub, parseCapabilityStubJson } from '../client/capabilityStubClient';
import type { CapabilityPackageStub } from '../flowLangTypes';

export interface CapabilityStubAttachBoxProps {
  hubSession?: StudioAuthSession | null;
  attachedCapabilities?: Record<string, CapabilityPackageStub>;
  onFetchContractStub?: typeof fetchHubContractStub;
  onAttach: (pkgKey: string, stub: CapabilityPackageStub) => void;
  onClose: () => void;
}

export function CapabilityStubAttachBox({
  hubSession,
  attachedCapabilities,
  onFetchContractStub,
  onAttach,
  onClose,
}: CapabilityStubAttachBoxProps) {
  const [packIdInput, setPackIdInput] = useState('@sf-express/logistics');
  const [versionInput, setVersionInput] = useState('1.0.0');
  const [pasteJson, setPasteJson] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const canFetchHub = Boolean((hubSession?.hubUrl && hubSession?.accessToken) || onFetchContractStub);

  async function handleFetchFromHub() {
    setError('');
    setNotice('');
    if (!canFetchHub) {
      setError('请先登录 Hub，或使用下方离线 JSON 粘贴挂载契约存根');
      return;
    }
    const fetcher = onFetchContractStub ?? fetchHubContractStub;
    setBusy(true);
    try {
      const stub = await fetcher(
        hubSession?.hubUrl ?? '',
        hubSession?.accessToken ?? '',
        packIdInput,
        versionInput,
      );
      const pkgKey = stub.pack_id || packIdInput.trim();
      onAttach(pkgKey, stub);
      setNotice(`已挂载零源码契约存根 ${pkgKey} (${Object.keys(stub.exports).length} 个只读导出)`);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  function handleAttachPasted() {
    setError('');
    setNotice('');
    try {
      const stub = parseCapabilityStubJson(pasteJson);
      onAttach(stub.pack_id, stub);
      setNotice(`已解析并挂载零源码契约存根 ${stub.pack_id}`);
      setPasteJson('');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }

  const attachedEntries = Object.entries(attachedCapabilities ?? {});

  return (
    <div
      data-testid="capability-stub-attach-box"
      className="sub-card small"
      style={{ display: 'flex', flexDirection: 'column', gap: 8 }}
    >
      <div className="inline-header" style={{ marginBottom: 0 }}>
        <strong>拉取 / 粘贴第三方零源码契约存根</strong>
        <button type="button" className="btn-ghost btn-sm" onClick={onClose}>
          收起
        </button>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 84px auto', gap: 6 }}>
        <input
          type="text"
          aria-label="第三方能力包 ID"
          placeholder="@org/pkg"
          value={packIdInput}
          onChange={(e) => setPackIdInput(e.target.value)}
          className="mono"
          style={{ fontSize: 12, padding: '4px 6px' }}
        />
        <input
          type="text"
          aria-label="第三方能力包版本"
          placeholder="1.0.0"
          value={versionInput}
          onChange={(e) => setVersionInput(e.target.value)}
          className="mono"
          style={{ fontSize: 12, padding: '4px 6px' }}
        />
        <button
          type="button"
          className="btn-secondary btn-sm"
          disabled={busy}
          onClick={() => void handleFetchFromHub()}
        >
          {busy ? '拉取中...' : '拉取契约存根'}
        </button>
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
        <textarea
          aria-label="契约存根 JSON"
          rows={3}
          placeholder='或离线粘贴 CapabilityPackageStub JSON（如 {"pack_id":"@sf-express/logistics","exports":{...}}）'
          value={pasteJson}
          onChange={(e) => setPasteJson(e.target.value)}
          className="mono"
          spellCheck={false}
          style={{ fontSize: 11.5, padding: 6 }}
        />
        <div>
          <button
            type="button"
            className="btn-ghost btn-sm"
            disabled={!pasteJson.trim()}
            onClick={handleAttachPasted}
          >
            解析并挂载 JSON 存根
          </button>
        </div>
      </div>

      {error && <div className="notice-danger small" role="alert">{error}</div>}
      {notice && <div className="notice-ok small" role="status">{notice}</div>}

      {attachedEntries.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <span className="muted">已挂载能力存根（零源码 · 只读）：</span>
          {attachedEntries.map(([pkgKey, stub]) => (
            <div key={pkgKey} className="mono" style={{ fontSize: 11.5 }}>
              <strong>{pkgKey}</strong>
              {stub.version ? ` v${stub.version}` : ''} → {Object.keys(stub.exports).join(', ') || '(无导出)'}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
