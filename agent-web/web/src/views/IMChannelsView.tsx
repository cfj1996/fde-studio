import React, { useState } from 'react';
import {
  Activity,
  CheckCircle2,
  MessageSquare,
  Radio,
  RefreshCw,
  Send,
  ShieldCheck,
  Wifi,
  WifiOff,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type {
  IMChannelBot,
  IMChannelType,
  IMConnectionStatus,
  IMTestExchange,
} from '../types/workbench';

export interface IMChannelsViewProps {
  channels: IMChannelBot[];
  onToggleStreaming: (channelType: IMChannelType, enabled: boolean) => Promise<void>;
  onChangeConnection: (
    channelType: IMChannelType,
    targetStatus: IMConnectionStatus,
  ) => Promise<void>;
  onSendTestMessage: (params: {
    channelType: IMChannelType;
    mode: 'dm' | 'group_mention';
    text: string;
  }) => Promise<IMTestExchange>;
}

function statusBadgeClass(status: IMConnectionStatus): string {
  switch (status) {
    case 'CONNECTED':
      return 'wb-badge-success';
    case 'RECONNECTING':
      return 'wb-badge-warning';
    case 'DISCONNECTED':
      return 'wb-badge-danger';
  }
}

export function IMChannelsView({
  channels,
  onToggleStreaming,
  onChangeConnection,
  onSendTestMessage,
}: IMChannelsViewProps) {
  const { t } = useI18n();
  const [selectedChannel, setSelectedChannel] = useState<IMChannelType>('wecom_ws');
  const [chatMode, setChatMode] = useState<'dm' | 'group_mention'>('dm');
  const [testText, setTestText] = useState(() => t('im.sim.defaultText'));
  const [lastExchange, setLastExchange] = useState<IMTestExchange | null>(null);
  const [isSending, setIsSending] = useState(false);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  async function handleTestSend(e: React.FormEvent) {
    e.preventDefault();
    if (!testText.trim() || isSending) return;
    setErrorMsg(null);
    setIsSending(true);
    try {
      const ex = await onSendTestMessage({
        channelType: selectedChannel,
        mode: chatMode,
        text: testText.trim(),
      });
      setLastExchange(ex);
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : t('im.errorTest'));
    } finally {
      setIsSending(false);
    }
  }

  return (
    <div className="wb-stack" data-testid="im-channels-view">
      {/* Architecture Guardrail Banner: Strictly Two-Way WebSocket Long-Connection Bots Only */}
      <div className="wb-banner wb-banner-info" data-testid="im-protocol-policy-banner">
        <div>
          <div className="wb-row">
            <Radio size={16} />
            <strong>{t('im.bannerTitle')}</strong>
            <span className="wb-badge wb-badge-success">
              <ShieldCheck size={12} />
              {t('im.policyBadge')}
            </span>
          </div>
          <div style={{ marginTop: 4, fontSize: 12.5 }}>
            {t('im.bannerDesc')}
          </div>
        </div>
      </div>

      {errorMsg && (
        <div className="wb-banner wb-banner-danger" role="alert">
          {errorMsg}
        </div>
      )}

      {/* Strictly the 3 Two-Way WebSocket Long-Connection Channel Cards */}
      <div className="wb-grid-3" data-testid="im-channel-cards">
        {channels.map((bot) => (
          <article
            key={bot.channelType}
            className="wb-card wb-stack"
            data-testid={`im-channel-${bot.channelType}`}
            data-transport-mode={bot.transportMode}
          >
            <div className="wb-row-between">
              <div>
                <h2 className="wb-card-title">{bot.displayName}</h2>
                <div className="wb-mono wb-muted" style={{ marginTop: 2 }}>
                  {bot.channelType}
                </div>
              </div>
              <span
                className={`wb-badge ${statusBadgeClass(bot.connectionStatus)}`}
                data-testid={`im-status-${bot.channelType}`}
              >
                {bot.connectionStatus === 'CONNECTED' ? <Wifi size={11} /> : <WifiOff size={11} />}
                {bot.connectionStatus}
              </span>
            </div>

            <div className="wb-list-tile" style={{ gap: 5 }}>
              <div className="wb-mono" style={{ fontSize: 11.5, wordBreak: 'break-all' }}>
                {bot.wsEndpoint}
              </div>
              <div className="wb-muted">{bot.protocolDetail}</div>
            </div>

            <div className="wb-row-between" style={{ fontSize: 12.5 }}>
              <span className="wb-row" style={{ gap: 5 }}>
                <Activity size={13} color="#047857" />
                {t('im.heartbeatLatency')}
                <strong>{t('common.units.ms', { count: bot.heartbeatLatencyMs })}</strong>
              </span>
              <span className="wb-muted">
                {t('im.heartbeatMeta', { time: bot.lastHeartbeatAt, count: bot.reconnectCount })}
              </span>
            </div>

            {/* DM & Group @ Bidirectional Status */}
            <div className="wb-row">
              <span className="wb-badge wb-badge-success">
                <CheckCircle2 size={11} />
                {t('im.dmLabel', {
                  state: bot.dmBidirectional ? t('im.enabled') : t('im.disabled'),
                })}
              </span>
              <span className="wb-badge wb-badge-info">
                <MessageSquare size={11} />
                {t('im.groupLabel', {
                  state: bot.groupMentionBidirectional ? t('im.enabled') : t('im.disabled'),
                })}
              </span>
            </div>

            {/* Credential & Streaming Reply Toggle */}
            <div className="wb-row-between" style={{ fontSize: 12 }}>
              <span className="wb-mono wb-muted">
                AppID: {bot.appId} ({bot.maskedSecret})
              </span>
            </div>

            <div className="wb-row-between">
              <label className="wb-row" style={{ fontSize: 12.5, cursor: 'pointer' }}>
                <input
                  type="checkbox"
                  checked={bot.streamingReplyEnabled}
                  aria-label={t('im.streamingToggleAria', { name: bot.displayName })}
                  onChange={(e) => void onToggleStreaming(bot.channelType, e.target.checked)}
                />
                {t('im.streamingLabel')}
              </label>

              <div className="wb-row">
                {bot.connectionStatus !== 'CONNECTED' ? (
                  <button
                    type="button"
                    className="wb-btn wb-btn-primary wb-btn-sm"
                    onClick={() => void onChangeConnection(bot.channelType, 'CONNECTED')}
                  >
                    <RefreshCw size={12} />
                    {t('im.connectBtn')}
                  </button>
                ) : (
                  <button
                    type="button"
                    className="wb-btn wb-btn-sm"
                    onClick={() => void onChangeConnection(bot.channelType, 'DISCONNECTED')}
                  >
                    {t('im.disconnectBtn')}
                  </button>
                )}
              </div>
            </div>
          </article>
        ))}
      </div>

      {/* Live Bidirectional Two-Way WebSocket Test Message Simulator */}
      <section className="wb-card wb-stack" aria-label={t('im.sim.aria')}>
        <div className="wb-card-header" style={{ marginBottom: 0 }}>
          <h2 className="wb-card-title">
            <Send size={16} color="#1d4ed8" />
            {t('im.sim.title')}
          </h2>
          <span className="wb-badge wb-badge-neutral">{t('im.sim.badge')}</span>
        </div>

        <form className="wb-stack" onSubmit={handleTestSend} data-testid="im-test-simulator-form">
          <div className="wb-grid-2">
            <div>
              <label htmlFor="sim-channel" className="wb-muted">
                {t('im.sim.channelLabel')}
              </label>
              <select
                id="sim-channel"
                className="wb-select"
                value={selectedChannel}
                onChange={(e) => setSelectedChannel(e.target.value as IMChannelType)}
              >
                {channels.map((bot) => (
                  <option key={bot.channelType} value={bot.channelType}>
                    {bot.displayName} ({bot.channelType})
                  </option>
                ))}
              </select>
            </div>

            <div>
              <label htmlFor="sim-mode" className="wb-muted">
                {t('im.sim.modeLabel')}
              </label>
              <select
                id="sim-mode"
                className="wb-select"
                value={chatMode}
                onChange={(e) => setChatMode(e.target.value as 'dm' | 'group_mention')}
              >
                <option value="dm">{t('im.sim.modeDm')}</option>
                <option value="group_mention">{t('im.sim.modeGroup')}</option>
              </select>
            </div>
          </div>

          <div className="wb-command-form">
            <input
              id="sim-message-input"
              aria-label={t('im.sim.inputAria')}
              className="wb-input"
              value={testText}
              onChange={(e) => setTestText(e.target.value)}
              placeholder={t('im.sim.inputPlaceholder')}
            />
            <button
              type="submit"
              className="wb-btn wb-btn-primary"
              disabled={isSending || !testText.trim()}
              data-testid="im-sim-send-btn"
            >
              <Send size={14} />
              {isSending ? t('im.sim.sendingBtn') : t('im.sim.sendBtn')}
            </button>
          </div>
        </form>

        {lastExchange && (
          <div className="wb-stack" data-testid="im-test-result">
            <div className="wb-banner wb-banner-success">
              <div>
                <strong>
                  {t('im.sim.roundTripTitle', {
                    channelType: lastExchange.channelType,
                    mode:
                      lastExchange.mode === 'dm'
                        ? t('im.sim.modeLabelDm')
                        : t('im.sim.modeLabelGroup'),
                  })}
                </strong>
                <div style={{ marginTop: 4 }}>{lastExchange.outboundReply}</div>
              </div>
              <span className="wb-badge wb-badge-success">
                {t('im.sim.chunksBadge', {
                  latency: lastExchange.latencyMs,
                  chunks: lastExchange.streamChunks,
                })}
              </span>
            </div>

            <div className="wb-frame-log" aria-label={t('im.sim.frameLogAria')}>
              {lastExchange.protocolFrames.map((frame, idx) => (
                <div key={`${lastExchange.id}-${idx}`}>{frame}</div>
              ))}
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
