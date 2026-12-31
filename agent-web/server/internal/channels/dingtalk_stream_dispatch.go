package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// SendProactiveBriefing delivers a proactive briefing (e.g. Cloud Automation triage alert) via DingTalk.
func (d *DingTalkStreamDriver) SendProactiveBriefing(ctx context.Context, userID, title, body, workspaceURL string) error {
	d.mu.RLock()
	conn := d.conn
	state := d.status.State
	d.mu.RUnlock()

	if state != StateConnected && strings.TrimSpace(d.cfg.ProactiveSendURL) == "" {
		return fmt.Errorf("%w: channel=%s", ErrDriverNotConnected, d.cfg.ChannelID)
	}

	payload := map[string]any{
		"userId":       strings.TrimSpace(userID),
		"msgtype":      "actionCard",
		"title":        strings.TrimSpace(title),
		"text":         strings.TrimSpace(body),
		"workspaceUrl": strings.TrimSpace(workspaceURL),
		"actionCard": map[string]any{
			"title":          strings.TrimSpace(title),
			"text":           formatDingTalkMarkdown(title, body, workspaceURL),
			"singleTitle":    "打开协同工作区",
			"singleURL":      strings.TrimSpace(workspaceURL),
			"btnOrientation": "0",
		},
	}

	if target := strings.TrimSpace(d.cfg.ProactiveSendURL); target != "" {
		return d.postJSON(ctx, target, payload)
	}
	if conn == nil {
		return fmt.Errorf("%w: channel=%s", ErrDriverNotConnected, d.cfg.ChannelID)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	wCtx, cancel := context.WithTimeout(ctx, DefaultProactiveTimeout)
	defer cancel()
	return conn.writeJSON(wCtx, dingtalkStreamFrame{
		SpecVersion: "1.0",
		Type:        "PROACTIVE",
		Headers: dingtalkStreamHeaders{
			AppID:       d.cfg.ClientID,
			ContentType: "application/json",
			Topic:       "/v1.0/im/bot/messages/proactive",
		},
		Data: string(raw),
	})
}

func (d *DingTalkStreamDriver) handleFrame(ctx context.Context, conn *dingtalkActiveConn, frame dingtalkStreamFrame) bool {
	frameType := strings.ToUpper(strings.TrimSpace(frame.Type))
	topic := strings.TrimSpace(frame.Headers.Topic)

	switch frameType {
	case "SYSTEM":
		switch strings.ToLower(topic) {
		case "ping":
			started := d.now()
			echoData := echoOpaqueJSON(frame.Data)
			ack := dingtalkStreamAck{
				Code: 200,
				Headers: dingtalkStreamHeaders{
					ContentType: "application/json",
					MessageID:   frame.Headers.MessageID,
				},
				Message: "OK",
				Data:    echoData,
			}
			wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.writeJSON(wCtx, ack)
			cancel()
			latency := d.now().Sub(started).Milliseconds()
			if latency < 0 {
				latency = 0
			}
			d.mu.Lock()
			d.status.HeartbeatLatencyMs = latency
			d.mu.Unlock()
			return false
		case "disconnect":
			ack := dingtalkStreamAck{
				Code: 200,
				Headers: dingtalkStreamHeaders{
					ContentType: "application/json",
					MessageID:   frame.Headers.MessageID,
				},
				Message: "OK",
				Data:    `{"response":"reconnecting"}`,
			}
			wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_ = conn.writeJSON(wCtx, ack)
			cancel()
			return true
		}
	case "CALLBACK":
		// ACK CALLBACK frame immediately so DingTalk does not retry.
		ack := dingtalkStreamAck{
			Code: 200,
			Headers: dingtalkStreamHeaders{
				ContentType: "application/json",
				MessageID:   frame.Headers.MessageID,
			},
			Message: "OK",
			Data:    `{"response":null}`,
		}
		wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = conn.writeJSON(wCtx, ack)
		cancel()

		if topic != "" && topic != "/v1.0/im/bot/messages/get" {
			return false
		}

		var msg dingtalkCallbackMsg
		if err := json.Unmarshal([]byte(frame.Data), &msg); err != nil {
			return false
		}

		dedupKey := strings.TrimSpace(frame.Headers.MessageID)
		if dedupKey == "" {
			dedupKey = strings.TrimSpace(msg.MsgID)
		}
		if dedupKey != "" && d.dedup.SeenOrAdd(dedupKey) {
			return false
		}

		chatType := "dm"
		if strings.TrimSpace(msg.ConversationType) == "2" {
			chatType = "group"
		}
		text := strings.TrimSpace(msg.Text.Content)
		if chatType == "group" {
			text = stripBotMentions(text)
		}
		if text == "" {
			return false
		}

		senderID := strings.TrimSpace(msg.SenderStaffID)
		if senderID == "" {
			senderID = strings.TrimSpace(msg.SenderID)
		}
		if senderID == "" {
			senderID = "dingtalk_user"
		}
		chatID := strings.TrimSpace(msg.ConversationID)
		if chatID == "" {
			chatID = senderID
		}

		now := d.now().UTC()
		d.mu.Lock()
		d.status.LastMessageAt = &now
		d.mu.Unlock()

		inbound := InboundMessage{
			ChannelID:   d.cfg.ChannelID,
			ChannelType: store.IMChannelDingTalkStream,
			MessageID:   dedupKey,
			ChatID:      chatID,
			ChatType:    chatType,
			SenderID:    senderID,
			Text:        text,
			WorkspaceID: strings.TrimSpace(msg.WorkspaceID),
			RawMeta: map[string]any{
				"conversation_type": msg.ConversationType,
				"session_webhook":   msg.SessionWebhook,
				"is_in_at_list":     msg.IsInAtList,
			},
		}

		sessionWebhook := strings.TrimSpace(msg.SessionWebhook)
		d.workers.Add(1)
		go func() {
			defer d.workers.Done()
			d.handleInbound(ctx, sessionWebhook, inbound)
		}()
	}
	return false
}

func (d *DingTalkStreamDriver) postCardUpdate(ctx context.Context, cardUpdateURL string, msg InboundMessage, finish bool, content, linkURL string) {
	if cardUpdateURL == "" {
		return
	}
	_ = d.postJSON(ctx, cardUpdateURL, map[string]any{
		"messageId":    msg.MessageID,
		"chatId":       msg.ChatID,
		"senderId":     msg.SenderID,
		"content":      content,
		"finish":       finish,
		"streaming":    d.streamingEnabled,
		"workspaceUrl": linkURL,
	})
}

func (d *DingTalkStreamDriver) postFinalReply(ctx context.Context, cardUpdateURL, sessionWebhook string, msg InboundMessage, content, linkURL string) {
	if cardUpdateURL != "" {
		d.postCardUpdate(ctx, cardUpdateURL, msg, true, content, linkURL)
	}
	if sessionWebhook == "" {
		return
	}
	md := content
	if linkURL != "" && !strings.Contains(md, linkURL) {
		if md != "" {
			md += "\n\n"
		}
		md += fmt.Sprintf("[打开协同工作区](%s)", linkURL)
	}
	replyPayload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": "FDE 智能助手回复",
			"text":  md,
		},
		"chatType":     msg.ChatType,
		"replyToMsgId": msg.MessageID,
		"workspaceUrl": linkURL,
	}
	_ = d.postJSON(ctx, sessionWebhook, replyPayload)
}

func (d *DingTalkStreamDriver) handleInbound(ctx context.Context, sessionWebhook string, msg InboundMessage) {
	runCtx, cancel := context.WithTimeout(ctx, DefaultInboundRunTimeout)
	defer cancel()

	cardUpdateURL := strings.TrimSpace(d.cfg.CardUpdateURL)

	if d.cfg.BizBridge != nil {
		reply, err := d.cfg.BizBridge.HandleInbound(runCtx, InboundBizRequest{
			ChannelType: store.IMChannelDingTalkStream,
			UserID:      msg.SenderID,
			Text:        msg.Text,
		})
		if err != nil {
			d.postFinalReply(runCtx, cardUpdateURL, sessionWebhook, msg, "请求处理失败："+err.Error(), "")
			return
		}
		d.postFinalReply(runCtx, cardUpdateURL, sessionWebhook, msg, reply.Text, reply.H5URL)
		return
	}

	var (
		streamMu    sync.Mutex
		cumulative  strings.Builder
		workspaceID = msg.WorkspaceID
		sentFinal   bool
	)

	sendFinalForWorkspace := func(content, wsID string) {
		d.postFinalReply(runCtx, cardUpdateURL, sessionWebhook, msg, content, formatWorkspaceURL(d.cfg.WebBaseURL, wsID))
	}

	handle, err := d.cfg.Assistant.StartRun(runCtx, brain.AskRequest{
		UserID:      msg.SenderID,
		WorkspaceID: msg.WorkspaceID,
		Text:        msg.Text,
		Media:       msg.Media,
		Channel:     string(store.IMChannelDingTalkStream),
		HostLevel:   mcpclient.HostLevelL2IM,
		Scopes:      mcpclient.DefaultScopes(),
		OnDelta: func(evt store.StreamEvent) {
			streamMu.Lock()
			defer streamMu.Unlock()
			if evt.WorkspaceID != "" {
				workspaceID = evt.WorkspaceID
			}
			switch evt.Type {
			case store.StreamEventDelta:
				cumulative.WriteString(evt.Delta)
				if d.streamingEnabled && cardUpdateURL != "" {
					d.postCardUpdate(runCtx, cardUpdateURL, msg, false, cumulative.String(), formatWorkspaceURL(d.cfg.WebBaseURL, workspaceID))
				}
			case store.StreamEventDone:
				if !sentFinal {
					sentFinal = true
					sendFinalForWorkspace(cumulative.String(), workspaceID)
				}
			case store.StreamEventError:
				if !sentFinal {
					sentFinal = true
					text := cumulative.String()
					if text == "" {
						text = "处理失败：" + evt.Error
					}
					sendFinalForWorkspace(text, workspaceID)
				}
			}
		},
	})
	if err != nil {
		sendFinalForWorkspace("请求处理失败："+err.Error(), workspaceID)
		return
	}

	res, waitErr := handle.Wait(runCtx)
	streamMu.Lock()
	defer streamMu.Unlock()
	if !sentFinal {
		sentFinal = true
		content := cumulative.String()
		if content == "" && res != nil && res.AssistantMessage != nil {
			content = res.AssistantMessage.Content
		}
		if content == "" && waitErr != nil {
			content = "请求处理失败：" + waitErr.Error()
		}
		if res != nil && res.WorkspaceID != "" {
			workspaceID = res.WorkspaceID
		}
		sendFinalForWorkspace(content, workspaceID)
	}
}

func (d *DingTalkStreamDriver) postJSON(ctx context.Context, targetURL string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, DefaultProactiveTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("dingtalk HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func echoOpaqueJSON(raw string) string {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		if opaque, ok := parsed["opaque"]; ok {
			b, err := json.Marshal(map[string]any{"opaque": opaque})
			if err == nil {
				return string(b)
			}
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		return trimmed
	}
	return `{"opaque":""}`
}

func formatDingTalkMarkdown(title, body, workspaceURL string) string {
	md := fmt.Sprintf("### %s\n\n%s", strings.TrimSpace(title), strings.TrimSpace(body))
	if strings.TrimSpace(workspaceURL) != "" {
		md += fmt.Sprintf("\n\n[查看协同工作区](%s)", strings.TrimSpace(workspaceURL))
	}
	return md
}
