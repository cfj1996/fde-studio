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

type feishuEventEnvelope struct {
	Schema string          `json:"schema,omitempty"`
	Header feishuEventHdr  `json:"header"`
	Event  json.RawMessage `json:"event"`
}

type feishuAckFrame struct {
	Type    string            `json:"type"`
	FrameID string            `json:"frame_id,omitempty"`
	EventID string            `json:"event_id,omitempty"`
	Code    int               `json:"code"`
	Headers map[string]string `json:"headers,omitempty"`
	Data    map[string]any    `json:"data,omitempty"`
}

type feishuMsgReceiveEvent struct {
	Sender struct {
		SenderID struct {
			OpenID  string `json:"open_id"`
			UserID  string `json:"user_id"`
			UnionID string `json:"union_id"`
		} `json:"sender_id"`
		SenderType string `json:"sender_type"`
	} `json:"sender"`
	Message struct {
		MessageID   string `json:"message_id"`
		ChatID      string `json:"chat_id"`
		ChatType    string `json:"chat_type"` // "p2p" | "group"
		MessageType string `json:"message_type"`
		Content     string `json:"content"` // JSON string e.g. {"text":"..."}
	} `json:"message"`
}

type feishuCardActionEvent struct {
	Operator struct {
		OpenID string `json:"open_id"`
		UserID string `json:"user_id"`
	} `json:"operator"`
	Context struct {
		OpenMessageID string `json:"open_message_id"`
		OpenChatID    string `json:"open_chat_id"`
	} `json:"context"`
	Action struct {
		Tag   string         `json:"tag"`
		Value map[string]any `json:"value"`
	} `json:"action"`
}

// SendProactiveBriefing delivers a proactive Interactive Card briefing to a Feishu user via Open API.
func (d *FeishuWSDriver) SendProactiveBriefing(ctx context.Context, userID, title, body, workspaceURL string) error {
	cardJSON := buildFeishuInteractiveCard(title, body, workspaceURL, true)
	targetURL := fmt.Sprintf("%s/open-apis/im/v1/messages?receive_id_type=open_id", d.apiBaseURL)
	payload := map[string]any{
		"receive_id": strings.TrimSpace(userID),
		"msg_type":   "interactive",
		"content":    cardJSON,
	}
	_, err := d.doFeishuJSON(ctx, http.MethodPost, targetURL, payload)
	return err
}

func (d *FeishuWSDriver) dispatchFrame(ctx context.Context, conn *feishuActiveConn, frame feishuWSFrame) {
	ftype := strings.ToLower(strings.TrimSpace(frame.Type))
	switch ftype {
	case "pong":
		d.recordPingAck(frame.FrameID)
		return
	case "ping":
		wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = conn.writeJSON(wCtx, feishuWSFrame{
			Type:    "pong",
			FrameID: frame.FrameID,
			SeqID:   frame.SeqID,
		})
		cancel()
		return
	}

	var hdr feishuEventHdr
	var eventBody json.RawMessage
	if frame.Header != nil {
		hdr = *frame.Header
		eventBody = frame.Event
	} else if len(frame.Payload) > 0 {
		var env feishuEventEnvelope
		if err := json.Unmarshal(frame.Payload, &env); err != nil {
			return
		}
		hdr = env.Header
		eventBody = env.Event
	} else {
		return
	}

	eventID := strings.TrimSpace(hdr.EventID)
	eventType := strings.TrimSpace(hdr.EventType)

	// Send immediate Event v2 frame ACK over WebSocket (<3s platform SLA).
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = conn.writeJSON(wCtx, feishuAckFrame{
		Type:    "ack",
		FrameID: frame.FrameID,
		EventID: eventID,
		Code:    200,
		Headers: map[string]string{"biz_rt": "1"},
	})
	cancel()

	// Deduplicate by event_id across retries / reconnects.
	if eventID != "" && d.dedup.SeenOrAdd(eventID) {
		return
	}

	switch eventType {
	case "im.message.receive_v1":
		d.dispatchMessageEvent(ctx, eventID, eventType, eventBody)
	case "card.action.trigger":
		d.dispatchCardActionEvent(ctx, eventID, eventType, eventBody)
	}
}

func (d *FeishuWSDriver) dispatchMessageEvent(ctx context.Context, eventID, eventType string, eventBody json.RawMessage) {
	var ev feishuMsgReceiveEvent
	if err := json.Unmarshal(eventBody, &ev); err != nil {
		return
	}
	chatType := "dm"
	if strings.EqualFold(strings.TrimSpace(ev.Message.ChatType), "group") {
		chatType = "group"
	}
	text := extractFeishuTextContent(ev.Message.Content)
	if chatType == "group" {
		text = stripBotMentions(text)
	}
	if text == "" {
		return
	}
	senderID := strings.TrimSpace(ev.Sender.SenderID.OpenID)
	if senderID == "" {
		senderID = strings.TrimSpace(ev.Sender.SenderID.UserID)
	}
	if senderID == "" {
		senderID = "feishu_user"
	}
	chatID := strings.TrimSpace(ev.Message.ChatID)
	if chatID == "" {
		chatID = senderID
	}

	d.recordLastMessage()
	inbound := InboundMessage{
		ChannelID:   d.cfg.ChannelID,
		ChannelType: store.IMChannelFeishuWS,
		MessageID:   strings.TrimSpace(ev.Message.MessageID),
		ChatID:      chatID,
		ChatType:    chatType,
		SenderID:    senderID,
		Text:        text,
		RawMeta: map[string]any{
			"event_id":     eventID,
			"event_type":   eventType,
			"message_type": ev.Message.MessageType,
		},
	}

	d.workers.Add(1)
	go func() {
		defer d.workers.Done()
		d.handleInbound(ctx, inbound)
	}()
}

func (d *FeishuWSDriver) dispatchCardActionEvent(ctx context.Context, eventID, eventType string, eventBody json.RawMessage) {
	var ev feishuCardActionEvent
	if err := json.Unmarshal(eventBody, &ev); err != nil {
		return
	}
	senderID := strings.TrimSpace(ev.Operator.OpenID)
	if senderID == "" {
		senderID = strings.TrimSpace(ev.Operator.UserID)
	}
	if senderID == "" {
		senderID = "feishu_user"
	}
	text, wsID := "", ""
	if ev.Action.Value != nil {
		if t, ok := ev.Action.Value["text"].(string); ok {
			text = strings.TrimSpace(t)
		}
		if w, ok := ev.Action.Value["workspace_id"].(string); ok {
			wsID = strings.TrimSpace(w)
		}
	}
	if text == "" {
		text = fmt.Sprintf("执行卡片动作: %s", ev.Action.Tag)
	}

	d.recordLastMessage()
	inbound := InboundMessage{
		ChannelID:   d.cfg.ChannelID,
		ChannelType: store.IMChannelFeishuWS,
		MessageID:   strings.TrimSpace(ev.Context.OpenMessageID),
		ChatID:      strings.TrimSpace(ev.Context.OpenChatID),
		ChatType:    "dm",
		SenderID:    senderID,
		Text:        text,
		WorkspaceID: wsID,
		RawMeta: map[string]any{
			"event_id":   eventID,
			"event_type": eventType,
			"action":     ev.Action.Value,
		},
	}

	d.workers.Add(1)
	go func() {
		defer d.workers.Done()
		d.handleInbound(ctx, inbound)
	}()
}

func (d *FeishuWSDriver) recordLastMessage() {
	now := d.now().UTC()
	d.mu.Lock()
	d.status.LastMessageAt = &now
	d.mu.Unlock()
}

func (d *FeishuWSDriver) deliverCardReply(ctx context.Context, msg InboundMessage, replyMsgID *string, finish bool, content, linkURL string) {
	cardJSON := buildFeishuInteractiveCard("FDE 智能助手", content, linkURL, finish)

	if *replyMsgID == "" {
		targetURL := fmt.Sprintf("%s/open-apis/im/v1/messages/%s/reply", d.apiBaseURL, msg.MessageID)
		if strings.TrimSpace(msg.MessageID) == "" {
			targetURL = fmt.Sprintf("%s/open-apis/im/v1/messages?receive_id_type=open_id", d.apiBaseURL)
		}
		payload := map[string]any{
			"msg_type":   "interactive",
			"content":    cardJSON,
			"receive_id": msg.SenderID,
			"finish":     finish,
		}
		respBytes, err := d.doFeishuJSON(ctx, http.MethodPost, targetURL, payload)
		if err == nil && len(respBytes) > 0 {
			var parsed struct {
				Data struct {
					MessageID string `json:"message_id"`
				} `json:"data"`
				MessageID string `json:"message_id"`
			}
			if json.Unmarshal(respBytes, &parsed) == nil {
				if parsed.Data.MessageID != "" {
					*replyMsgID = parsed.Data.MessageID
				} else if parsed.MessageID != "" {
					*replyMsgID = parsed.MessageID
				}
			}
		}
		return
	}

	patchURL := fmt.Sprintf("%s/open-apis/im/v1/messages/%s", d.apiBaseURL, *replyMsgID)
	_, _ = d.doFeishuJSON(ctx, http.MethodPatch, patchURL, map[string]any{
		"content": cardJSON,
		"finish":  finish,
	})
}

func (d *FeishuWSDriver) handleInbound(ctx context.Context, msg InboundMessage) {
	runCtx, cancel := context.WithTimeout(ctx, DefaultInboundRunTimeout)
	defer cancel()

	var replyMsgID string
	if d.cfg.BizBridge != nil {
		reply, err := d.cfg.BizBridge.HandleInbound(runCtx, InboundBizRequest{
			ChannelType: store.IMChannelFeishuWS,
			UserID:      msg.SenderID,
			Text:        msg.Text,
		})
		if err != nil {
			d.deliverCardReply(runCtx, msg, &replyMsgID, true, "请求处理失败："+err.Error(), "")
			return
		}
		d.deliverCardReply(runCtx, msg, &replyMsgID, true, reply.Text, reply.H5URL)
		return
	}

	var (
		cardMu      sync.Mutex
		cumulative  strings.Builder
		workspaceID = msg.WorkspaceID
		sentFinal   bool
	)

	deliverCard := func(finish bool, content, wsID string) {
		wsURL := formatWorkspaceURL(d.cfg.WebBaseURL, wsID)
		d.deliverCardReply(runCtx, msg, &replyMsgID, finish, content, wsURL)
	}

	handle, err := d.cfg.Assistant.StartRun(runCtx, brain.AskRequest{
		UserID:      msg.SenderID,
		WorkspaceID: msg.WorkspaceID,
		Text:        msg.Text,
		Media:       msg.Media,
		Channel:     string(store.IMChannelFeishuWS),
		HostLevel:   mcpclient.HostLevelL2IM,
		Scopes:      mcpclient.DefaultScopes(),
		OnDelta: func(evt store.StreamEvent) {
			cardMu.Lock()
			defer cardMu.Unlock()
			if evt.WorkspaceID != "" {
				workspaceID = evt.WorkspaceID
			}
			switch evt.Type {
			case store.StreamEventDelta:
				cumulative.WriteString(evt.Delta)
				if d.streamingEnabled {
					deliverCard(false, cumulative.String(), workspaceID)
				}
			case store.StreamEventDone:
				if !sentFinal {
					sentFinal = true
					deliverCard(true, cumulative.String(), workspaceID)
				}
			case store.StreamEventError:
				if !sentFinal {
					sentFinal = true
					text := cumulative.String()
					if text == "" {
						text = "处理失败：" + evt.Error
					}
					deliverCard(true, text, workspaceID)
				}
			}
		},
	})
	if err != nil {
		deliverCard(true, "请求处理失败："+err.Error(), workspaceID)
		return
	}

	res, waitErr := handle.Wait(runCtx)
	cardMu.Lock()
	defer cardMu.Unlock()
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
		deliverCard(true, content, workspaceID)
	}
}

func (d *FeishuWSDriver) doFeishuJSON(ctx context.Context, method, targetURL string, payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, DefaultProactiveTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return bodyBytes, fmt.Errorf("feishu API %s %s HTTP %d: %s", method, targetURL, resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	return bodyBytes, nil
}

func extractFeishuTextContent(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var obj struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && strings.TrimSpace(obj.Text) != "" {
		return strings.TrimSpace(obj.Text)
	}
	return trimmed
}

func buildFeishuInteractiveCard(title, body, workspaceURL string, finish bool) string {
	elements := []map[string]any{
		{
			"tag":     "markdown",
			"content": strings.TrimSpace(body),
		},
	}
	if strings.TrimSpace(workspaceURL) != "" {
		elements = append(elements, map[string]any{
			"tag": "action",
			"actions": []map[string]any{
				{
					"tag":  "button",
					"type": "primary",
					"text": map[string]string{
						"tag":     "plain_text",
						"content": "打开协同工作区",
					},
					"url": strings.TrimSpace(workspaceURL),
				},
			},
		})
	}
	card := map[string]any{
		"config": map[string]any{
			"wide_screen_mode": true,
			"update_multi":     true,
			"streaming_mode":   !finish,
		},
		"header": map[string]any{
			"title": map[string]string{
				"tag":     "plain_text",
				"content": strings.TrimSpace(title),
			},
		},
		"elements": elements,
	}
	b, _ := json.Marshal(card)
	return string(b)
}
