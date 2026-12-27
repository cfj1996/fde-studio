import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { App } from '../App';
import { createAgentClient } from '../api/agentClient';

describe('IMChannelsView — Domestic IM Two-Way WebSocket Long-Connection Bots Only', () => {
  it('displays all 3 two-way WebSocket long-connection bots with ZERO one-way webhook bots', async () => {
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="im-channels" />);

    await waitFor(() => {
      expect(screen.getByTestId('backend-mode-badge')).toBeInTheDocument();
    });

    expect(screen.getByTestId('im-channels-view')).toBeInTheDocument();
    expect(screen.getByTestId('im-protocol-policy-banner')).toHaveTextContent(
      '仅限双向长连接 · 零单向通知 Webhook 机器人',
    );

    const cardsContainer = screen.getByTestId('im-channel-cards');
    const cards = cardsContainer.querySelectorAll('article');
    expect(cards).toHaveLength(3);

    // 1. WeCom intelligent bot long connection
    const wecom = screen.getByTestId('im-channel-wecom_ws');
    expect(wecom).toHaveAttribute('data-transport-mode', 'outbound_websocket_long_connection');
    expect(wecom).toHaveTextContent('企业微信智能机器人长连接');
    expect(wecom).toHaveTextContent('aibot_subscribe');
    expect(wecom).toHaveTextContent('wss://');
    expect(wecom).toHaveTextContent('CONNECTED');

    // 2. DingTalk Stream long connection
    const dingtalk = screen.getByTestId('im-channel-dingtalk_stream');
    expect(dingtalk).toHaveAttribute('data-transport-mode', 'outbound_websocket_long_connection');
    expect(dingtalk).toHaveTextContent('钉钉 Stream 长连接');
    expect(dingtalk).toHaveTextContent('ticket');
    expect(dingtalk).toHaveTextContent('wss://');

    // 3. Feishu official long connection
    const feishu = screen.getByTestId('im-channel-feishu_ws');
    expect(feishu).toHaveAttribute('data-transport-mode', 'outbound_websocket_long_connection');
    expect(feishu).toHaveTextContent('飞书官方长连接');
    expect(feishu).toHaveTextContent('Event v2');
    expect(feishu).toHaveTextContent('wss://');
    expect(feishu).toHaveTextContent('RECONNECTING');

    // Explicitly verify ZERO one-way notification webhook bot options exist
    const simSelect = screen.getByLabelText('选择双向长连接通道') as HTMLSelectElement;
    const channelValues = Array.from(simSelect.options).map((o) => o.value);
    expect(channelValues).toEqual(['wecom_ws', 'dingtalk_stream', 'feishu_ws']);
    expect(channelValues.some((v) => v.includes('webhook'))).toBe(false);
  });

  it('supports toggling streaming reply, reconnecting channel, and live bidirectional test message round-trip', async () => {
    const user = userEvent.setup();
    const client = createAgentClient({ mode: 'demo', demoStreamDelayMs: 0 });
    render(<App client={client} initialView="im-channels" />);

    // Toggle streaming reply on DingTalk
    const dingtalkToggle = screen.getByLabelText('钉钉 Stream 长连接 流式输出开关') as HTMLInputElement;
    expect(dingtalkToggle.checked).toBe(true);
    await user.click(dingtalkToggle);
    await waitFor(() => {
      expect(dingtalkToggle.checked).toBe(false);
    });

    // Run live bidirectional test message on Feishu in group @mention mode
    await user.selectOptions(screen.getByLabelText('选择双向长连接通道'), 'feishu_ws');
    await user.selectOptions(screen.getByLabelText('会话触发方式'), 'group_mention');

    const msgInput = screen.getByLabelText('测试消息内容');
    await user.clear(msgInput);
    await user.type(msgInput, '@助理 帮我确认龙井礼盒活动价是否触发成本红线');
    await user.click(screen.getByTestId('im-sim-send-btn'));

    await waitFor(() => {
      const result = screen.getByTestId('im-test-result');
      expect(result).toHaveTextContent('feishu_ws');
      expect(result).toHaveTextContent('群聊 @机器人');
      expect(result).toHaveTextContent('Event v2 ACK');
      expect(result).toHaveTextContent('双向长连接回复');
    });

    // Feishu connection becomes CONNECTED after successful round-trip
    expect(screen.getByTestId('im-status-feishu_ws')).toHaveTextContent('CONNECTED');
  });
});
