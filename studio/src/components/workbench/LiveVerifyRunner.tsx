import React, { useState } from 'react';
import type {
  ActionKind,
  LiveVerifyCapabilityRequest,
  LiveVerifyCapabilityResponse,
  VerifyEnv,
} from '../../types/workbench/ir';

export interface LiveVerifyRunnerProps {
  packDir: string;
  capabilityId: string;
  actionKind: ActionKind;
  defaultAllowedHosts?: string[];
  onRunLiveVerify: (req: LiveVerifyCapabilityRequest) => Promise<LiveVerifyCapabilityResponse>;
  onReceiptPromoted?: (res: LiveVerifyCapabilityResponse) => void;
}

/**
 * Whitelisted staging/dev Live Verification Runner (Spec Kit 006 · T048 · FR-007/FR-008).
 * Replaces legacy hardcoded `order.refund` MultiTierSimulator.
 */
export const LiveVerifyRunner: React.FC<LiveVerifyRunnerProps> = ({
  packDir,
  capabilityId,
  actionKind,
  defaultAllowedHosts = ['test.internal'],
  onRunLiveVerify,
  onReceiptPromoted,
}) => {
  const [env, setEnv] = useState<VerifyEnv>('staging');
  const [hostsText, setHostsText] = useState(defaultAllowedHosts.join(', '));
  const [inputJson, setInputJson] = useState('{}');
  const [confirmWrite, setConfirmWrite] = useState(false);
  const [busy, setBusy] = useState(false);
  const [lastResult, setLastResult] = useState<LiveVerifyCapabilityResponse | null>(null);
  const [error, setError] = useState<string | null>(null);

  const run = async () => {
    setBusy(true);
    setError(null);
    try {
      const allowedTestHosts = hostsText
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await onRunLiveVerify({
        packDir,
        capabilityId,
        env,
        allowedTestHosts,
        inputJson,
        confirmWrite: actionKind === 'mutation' ? confirmWrite : false,
      });
      setLastResult(res);
      if (res.promoted) {
        onReceiptPromoted?.(res);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <section
      aria-label="白名单真机验真运行器"
      data-testid="live-verify-runner"
      style={{
        border: '1px solid var(--border, #d1d5db)',
        borderRadius: 10,
        padding: 12,
        display: 'flex',
        flexDirection: 'column',
        gap: 10,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <strong style={{ fontSize: 13 }}>真机实跑验真 · {capabilityId}</strong>
        <span className="small muted">仅限 dev / staging 白名单测站（严禁 prod）</span>
      </div>

      <div style={{ display: 'flex', gap: 10, flexWrap: 'wrap', alignItems: 'center' }}>
        <label className="small">
          测试环境：
          <select
            data-testid="live-verify-env"
            value={env}
            onChange={(e) => setEnv(e.target.value as VerifyEnv)}
          >
            <option value="dev">dev</option>
            <option value="staging">staging</option>
          </select>
        </label>
        <label className="small" style={{ flex: 1 }}>
          允许主机白名单：
          <input
            data-testid="live-verify-hosts"
            value={hostsText}
            onChange={(e) => setHostsText(e.target.value)}
            style={{ width: '100%', padding: '4px 6px' }}
          />
        </label>
      </div>

      <label className="small" style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
        <span>试跑入参 JSON（写操作可附带 expected 回读预期字段）</span>
        <textarea
          data-testid="live-verify-input"
          rows={4}
          value={inputJson}
          onChange={(e) => setInputJson(e.target.value)}
          style={{ fontFamily: 'monospace', fontSize: 12, padding: 8 }}
        />
      </label>

      {actionKind === 'mutation' && (
        <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
          <input
            type="checkbox"
            data-testid="live-verify-confirm-write"
            checked={confirmWrite}
            onChange={(e) => setConfirmWrite(e.target.checked)}
          />
          确认向白名单测试环境执行真实写入并触发独立权威回读全键核验
        </label>
      )}

      <div style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
        <button
          type="button"
          className="btn-sm"
          data-testid="live-verify-run-btn"
          disabled={busy || (actionKind === 'mutation' && !confirmWrite)}
          onClick={run}
        >
          {busy ? '真机验真中...' : '运行白名单真机验真'}
        </button>
      </div>

      {error && (
        <div role="alert" data-testid="live-verify-error" style={{ color: '#dc2626', fontSize: 12 }}>
          {error}
        </div>
      )}

      {lastResult && (
        <div
          data-testid="live-verify-result"
          style={{
            fontSize: 12,
            padding: 8,
            borderRadius: 6,
            background: lastResult.promoted ? 'rgba(22,163,74,0.08)' : 'rgba(220,38,38,0.08)',
            color: lastResult.promoted ? '#15803d' : '#b91c1c',
          }}
        >
          {lastResult.promoted
            ? `已晋升 runtime_validated（回执 ${lastResult.receipt?.receiptId ?? ''}）`
            : `未晋升（${lastResult.blockingReason ?? '验真未通过'}）`}
        </div>
      )}
    </section>
  );
};
