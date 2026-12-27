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
  const [selectedChannel, setSelectedChannel] = useState<IMChannelType>('wecom_ws');
  const [chatMode, setChatMode] = useState<'dm' | 'group_mention'>('dm');
  const [testText, setTestText] = useState('查一下华东旗舰店临期鲜奶库存和调价草稿状态');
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
      setErrorMsg(err instanceof Error ? err.message : '双向长连接测试失败');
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
            <strong>国内 IM 双向 WebSocket 长连接机器人通道（出站 WSS · 零公网回调暴露）</strong>
            <span className="wb-badge wb-badge-success">
              <ShieldCheck size={12} />
              仅限双向长连接 · 零单向通知 Webhook 机器人
            </span>
          </div>
          <div style={{ marginTop: 4, fontSize: 12.5 }}>
            统一对接企业微信智能机器人长连接（`aibot_subscribe`）、钉钉 Stream 长连接（`ticket` +
            `SYSTEM/ping` + `CALLBACK`）、飞书官方长连接（Event v2 ACK + 卡片流式更新），支持私聊与群聊
            `@` 双向流式交互，共用同一套 Enterprise Hub MCP（`read/stage` 封顶）。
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
                心跳延迟：<strong>{bot.heartbeatLatencyMs} ms</strong>
              </span>
              <span className="wb-muted">
                最近心跳 {bot.lastHeartbeatAt} · 重连 {bot.reconnectCount} 次
              </span>
            </div>

            {/* DM & Group @ Bidirectional Status */}
            <div className="wb-row">
              <span className="wb-badge wb-badge-success">
                <CheckCircle2 size={11} />
                私聊双向：{bot.dmBidirectional ? '已开启' : '未开启'}
              </span>
              <span className="wb-badge wb-badge-info">
                <MessageSquare size={11} />
                群聊 @机器人双向：{bot.groupMentionBidirectional ? '已开启' : '未开启'}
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
                  aria-label={`${bot.displayName} 流式输出开关`}
                  onChange={(e) => void onToggleStreaming(bot.channelType, e.target.checked)}
                />
                流式输出回复
              </label>

              <div className="wb-row">
                {bot.connectionStatus !== 'CONNECTED' ? (
                  <button
                    type="button"
                    className="wb-btn wb-btn-primary wb-btn-sm"
                    onClick={() => void onChangeConnection(bot.channelType, 'CONNECTED')}
                  >
                    <RefreshCw size={12} />
                    建立长连接
                  </button>
                ) : (
                  <button
                    type="button"
                    className="wb-btn wb-btn-sm"
                    onClick={() => void onChangeConnection(bot.channelType, 'DISCONNECTED')}
                  >
                    断开测试
                  </button>
                )}
              </div>
            </div>
          </article>
        ))}
      </div>

      {/* Live Bidirectional Two-Way WebSocket Test Message Simulator */}
      <section className="wb-card wb-stack" aria-label="双向长连接实时测试模拟器">
        <div className="wb-card-header" style={{ marginBottom: 0 }}>
          <h2 className="wb-card-title">
            <Send size={16} color="#1d4ed8" />
            双向长连接实时对话模拟器（端到端帧追踪）
          </h2>
          <span className="wb-badge wb-badge-neutral">验证出站 WSS 帧 + 流式回复</span>
        </div>

        <form className="wb-stack" onSubmit={handleTestSend} data-testid="im-test-simulator-form">
          <div className="wb-grid-2">
            <div>
              <label htmlFor="sim-channel" className="wb-muted">
                选择双向长连接通道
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
                会话触发方式
              </label>
              <select
                id="sim-mode"
                className="wb-select"
                value={chatMode}
                onChange={(e) => setChatMode(e.target.value as 'dm' | 'group_mention')}
              >
                <option value="dm">私聊双向对话（DM / P2P）</option>
                <option value="group_mention">群聊 @机器人双向对话（Group @Mention）</option>
              </select>
            </div>
          </div>

          <div className="wb-command-form">
            <input
              id="sim-message-input"
              aria-label="测试消息内容"
              className="wb-input"
              value={testText}
              onChange={(e) => setTestText(e.target.value)}
              placeholder="输入模拟从企微/钉钉/飞书发来的业务消息..."
            />
            <button
              type="submit"
              className="wb-btn wb-btn-primary"
              disabled={isSending || !testText.trim()}
              data-testid="im-sim-send-btn"
            >
              <Send size={14} />
              {isSending ? '模拟收发中...' : '发送双向测试消息'}
            </button>
          </div>
        </form>

        {lastExchange && (
          <div className="wb-stack" data-testid="im-test-result">
            <div className="wb-banner wb-banner-success">
              <div>
                <strong>
                  往返完成 · {lastExchange.channelType}（
                  {lastExchange.mode === 'dm' ? '私聊 DM' : '群聊 @机器人'}）
                </strong>
                <div style={{ marginTop: 4 }}>{lastExchange.outboundReply}</div>
              </div>
              <span className="wb-badge wb-badge-success">
                {lastExchange.latencyMs} ms · {lastExchange.streamChunks} 流式分片
              </span>
            </div>

            <div className="wb-frame-log" aria-label="WebSocket 协议帧日志">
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
