package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// SendProactiveBriefing pushes a proactive briefing (e.g. Cloud Automation finding) over the live WeCom WS connection.
func (d *WeComWSDriver) SendProactiveBriefing(ctx context.Context, userID, title, body, workspaceURL string) error {
	d.mu.RLock()
	conn := d.conn
	state := d.status.State
	d.mu.RUnlock()

	if conn == nil || state != StateConnected {
		return fmt.Errorf("%w: channel=%s", ErrDriverNotConnected, d.cfg.ChannelID)
	}

	writeCtx, cancel := context.WithTimeout(ctx, DefaultProactiveTimeout)
	defer cancel()

	md := fmt.Sprintf("**%s**\n%s", strings.TrimSpace(title), strings.TrimSpace(body))
	if strings.TrimSpace(workspaceURL) != "" {
		md += fmt.Sprintf("\n\n[打开工作区](%s)", strings.TrimSpace(workspaceURL))
	}

	card := &wecomTemplateCard{
		CardType:     "text_notice",
		MainTitle:    map[string]string{"title": strings.TrimSpace(title)},
		SubTitleText: strings.TrimSpace(body),
	}
	if strings.TrimSpace(workspaceURL) != "" {
		card.CardAction = map[string]any{
			"type": 1,
			"url":  strings.TrimSpace(workspaceURL),
		}
	}

	payload, err := json.Marshal(wecomProactiveBody{
		ToUser:       strings.TrimSpace(userID),
		MsgType:      "template_card",
		WorkspaceURL: strings.TrimSpace(workspaceURL),
		TemplateCard: card,
		Markdown:     map[string]string{"content": md},
	})
	if err != nil {
		return err
	}

	frame := wecomFrame{
		Cmd:     "aibot_send_msg",
		Headers: wecomHeaders{ReqID: d.nextReqID("proactive")},
		Body:    payload,
	}
	return conn.writeJSON(writeCtx, frame)
}

func (d *WeComWSDriver) dispatchFrame(ctx context.Context, conn *wecomActiveConn, frame wecomFrame) {
	cmd := strings.ToLower(strings.TrimSpace(frame.Cmd))
	switch cmd {
	case "pong", "":
		if frame.Headers.ReqID != "" {
			d.recordPingAck(frame.Headers.ReqID)
		}
		return
	case "ping":
		if d.recordPingAck(frame.Headers.ReqID) {
			return
		}
		// Server-initiated ping -> respond with pong.
		wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = conn.writeJSON(wCtx, wecomFrame{
			Cmd:     "pong",
			Headers: wecomHeaders{ReqID: frame.Headers.ReqID},
		})
		cancel()
		return
	case "aibot_msg_callback", "aibot_event_callback":
		var body wecomInboundBody
		if err := json.Unmarshal(frame.Body, &body); err != nil {
			return
		}
		msgID := strings.TrimSpace(body.MsgID)
		if msgID != "" && d.dedup.SeenOrAdd(msgID) {
			return
		}

		chatType := "dm"
		if strings.EqualFold(strings.TrimSpace(body.ChatType), "group") {
			chatType = "group"
		}
		text := strings.TrimSpace(body.Text.Content)
		if chatType == "group" {
			text = stripBotMentions(text)
		}
		if text == "" {
			return
		}
		senderID := strings.TrimSpace(body.From.UserID)
		if senderID == "" {
			senderID = "wecom_user"
		}
		chatID := strings.TrimSpace(body.ChatID)
		if chatID == "" {
			chatID = senderID
		}

		now := d.now().UTC()
		d.mu.Lock()
		d.status.LastMessageAt = &now
		d.mu.Unlock()

		inbound := InboundMessage{
			ChannelID:   d.cfg.ChannelID,
			ChannelType: store.IMChannelWeComWS,
			MessageID:   msgID,
			ChatID:      chatID,
			ChatType:    chatType,
			SenderID:    senderID,
			Text:        text,
			WorkspaceID: strings.TrimSpace(body.WorkspaceID),
			RawMeta: map[string]any{
				"req_id":   frame.Headers.ReqID,
				"msg_type": body.MsgType,
				"aibotid":  body.AIBotID,
			},
		}

		reqID := frame.Headers.ReqID
		d.workers.Add(1)
		go func() {
			defer d.workers.Done()
			d.handleInbound(ctx, conn, reqID, inbound)
		}()
	}
}

func (d *WeComWSDriver) sendStreamFrame(ctx context.Context, conn *wecomActiveConn, reqID, streamID string, finish bool, content, linkURL string) {
	finalContent := content
	if finish && linkURL != "" && !strings.Contains(finalContent, linkURL) {
		if finalContent != "" {
			finalContent += "\n\n"
		}
		finalContent += fmt.Sprintf("[打开协同工作区](%s)", linkURL)
	}
	respBody := wecomRespondBody{
		MsgType: "stream",
		Stream: &wecomStreamPayload{
			ID:           streamID,
			Finish:       finish,
			Content:      finalContent,
			WorkspaceURL: linkURL,
		},
	}
	if finish && linkURL != "" {
		respBody.TemplateCard = &wecomTemplateCard{
			CardType:     "text_notice",
			MainTitle:    map[string]string{"title": "协同工作区已就绪"},
			SubTitleText: content,
			CardAction:   map[string]any{"type": 1, "url": linkURL},
		}
	}
	rawBody, err := json.Marshal(respBody)
	if err != nil {
		return
	}
	wCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
	defer wCancel()
	_ = conn.writeJSON(wCtx, wecomFrame{
		Cmd:     "aibot_respond_msg",
		Headers: wecomHeaders{ReqID: reqID},
		Body:    rawBody,
	})
}

func (d *WeComWSDriver) handleInbound(ctx context.Context, conn *wecomActiveConn, reqID string, msg InboundMessage) {
	runCtx, cancel := context.WithTimeout(ctx, DefaultInboundRunTimeout)
	defer cancel()

	streamID := "stream_" + msg.MessageID
	if msg.MessageID == "" {
		streamID = d.nextReqID("stream")
	}

	if d.cfg.BizBridge != nil {
		reply, err := d.cfg.BizBridge.HandleInbound(runCtx, InboundBizRequest{
			ChannelType: store.IMChannelWeComWS,
			UserID:      msg.SenderID,
			Text:        msg.Text,
		})
		if err != nil {
			d.sendStreamFrame(runCtx, conn, reqID, streamID, true, "请求处理失败："+err.Error(), "")
			return
		}
		d.sendStreamFrame(runCtx, conn, reqID, streamID, true, reply.Text, reply.H5URL)
		return
	}

	var (
		streamMu    sync.Mutex
		cumulative  strings.Builder
		workspaceID = msg.WorkspaceID
		sentFinal   bool
	)

	sendForWorkspace := func(finish bool, content, wsID string) {
		wsURL := formatWorkspaceURL(d.cfg.WebBaseURL, wsID)
		d.sendStreamFrame(runCtx, conn, reqID, streamID, finish, content, wsURL)
	}

	handle, err := d.cfg.Assistant.StartRun(runCtx, brain.AskRequest{
		UserID:      msg.SenderID,
		WorkspaceID: msg.WorkspaceID,
		Text:        msg.Text,
		Media:       msg.Media,
		Channel:     string(store.IMChannelWeComWS),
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
				if d.streamingEnabled {
					sendForWorkspace(false, cumulative.String(), workspaceID)
				}
			case store.StreamEventDone:
				if !sentFinal {
					sentFinal = true
					sendForWorkspace(true, cumulative.String(), workspaceID)
				}
			case store.StreamEventError:
				if !sentFinal {
					sentFinal = true
					errText := cumulative.String()
					if errText == "" {
						errText = "处理失败：" + evt.Error
					}
					sendForWorkspace(true, errText, workspaceID)
				}
			}
		},
	})
	if err != nil {
		sendForWorkspace(true, "请求处理失败："+err.Error(), workspaceID)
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
		sendForWorkspace(true, content, workspaceID)
	}
}
