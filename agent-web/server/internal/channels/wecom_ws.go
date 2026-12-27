package channels

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const DefaultWeComWSEndpoint = "wss://openws.work.weixin.qq.com"

// WeComWSConfig configures the official WeCom Smart Bot outbound WebSocket long-connection driver (wecom_ws).
type WeComWSConfig struct {
	ChannelID          string
	BotID              string
	Secret             string
	WSEndpoint         string
	WebBaseURL         string
	Assistant          *brain.Assistant
	PingInterval       time.Duration
	ReconnectBaseDelay time.Duration
	ReconnectMaxDelay  time.Duration
	DedupTTL           time.Duration
	HandshakeTimeout   time.Duration
	StreamingEnabled   *bool
	DialOptions        *websocket.DialOptions
	Now                func() time.Time
}

type wecomHeaders struct {
	ReqID string `json:"req_id,omitempty"`
}

type wecomFrame struct {
	Cmd     string          `json:"cmd,omitempty"`
	Headers wecomHeaders    `json:"headers,omitempty"`
	ErrCode int             `json:"errcode,omitempty"`
	ErrMsg  string          `json:"errmsg,omitempty"`
	Body    json.RawMessage `json:"body,omitempty"`
}

type wecomSubscribeBody struct {
	BotID  string `json:"bot_id"`
	Secret string `json:"secret"`
}

type wecomInboundBody struct {
	MsgID       string `json:"msgid"`
	AIBotID     string `json:"aibotid,omitempty"`
	ChatID      string `json:"chatid,omitempty"`
	ChatType    string `json:"chattype,omitempty"` // "single" | "group"
	WorkspaceID string `json:"workspace_id,omitempty"`
	From        struct {
		UserID string `json:"userid"`
	} `json:"from"`
	MsgType string `json:"msgtype,omitempty"`
	Text    struct {
		Content string `json:"content"`
	} `json:"text"`
}

type wecomStreamPayload struct {
	ID           string `json:"id"`
	Finish       bool   `json:"finish"`
	Content      string `json:"content"`
	WorkspaceURL string `json:"workspace_url,omitempty"`
}

type wecomTemplateCard struct {
	CardType     string            `json:"card_type"`
	MainTitle    map[string]string `json:"main_title"`
	SubTitleText string            `json:"sub_title_text,omitempty"`
	CardAction   map[string]any    `json:"card_action,omitempty"`
}

type wecomRespondBody struct {
	MsgType      string              `json:"msgtype"`
	Stream       *wecomStreamPayload `json:"stream,omitempty"`
	TemplateCard *wecomTemplateCard  `json:"template_card,omitempty"`
}

type wecomProactiveBody struct {
	ToUser       string             `json:"touser"`
	MsgType      string             `json:"msgtype"`
	WorkspaceURL string             `json:"workspace_url,omitempty"`
	TemplateCard *wecomTemplateCard `json:"template_card,omitempty"`
	Markdown     map[string]string  `json:"markdown,omitempty"`
}

type wecomActiveConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
}

func (c *wecomActiveConn) writeJSON(ctx context.Context, v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return wsjson.Write(ctx, c.ws, v)
}

// WeComWSDriver implements LongConnDriver for official WeCom Smart Bot WebSocket long-connections.
// No public inbound callback URL is ever required; the agent opens an outbound WSS connection,
// sends aibot_subscribe, maintains periodic ping heartbeats, and streams native stream.content deltas.
type WeComWSDriver struct {
	cfg              WeComWSConfig
	streamingEnabled bool
	dedup            *DedupCache
	now              func() time.Time

	mu      sync.RWMutex
	status  ChannelStatus
	conn    *wecomActiveConn
	cancel  context.CancelFunc
	started bool
	doneCh  chan struct{}

	pingMu      sync.Mutex
	pendingPing map[string]time.Time
	reqSeq      atomic.Uint64
	workers     sync.WaitGroup
}

// NewWeComWSDriver constructs a WeCom Smart Bot long-connection driver.
func NewWeComWSDriver(cfg WeComWSConfig) (*WeComWSDriver, error) {
	if strings.TrimSpace(cfg.BotID) == "" {
		return nil, fmt.Errorf("%w: wecom_ws bot_id is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.Secret) == "" {
		return nil, fmt.Errorf("%w: wecom_ws secret is required", ErrInvalidChannelConfig)
	}
	if cfg.Assistant == nil {
		return nil, fmt.Errorf("%w: wecom_ws Assistant is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.ChannelID) == "" {
		cfg.ChannelID = "wecom_ws_" + strings.TrimSpace(cfg.BotID)
	}
	if strings.TrimSpace(cfg.WSEndpoint) == "" {
		cfg.WSEndpoint = DefaultWeComWSEndpoint
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = DefaultPingInterval
	}
	if cfg.ReconnectBaseDelay <= 0 {
		cfg.ReconnectBaseDelay = DefaultReconnectBase
	}
	if cfg.ReconnectMaxDelay <= 0 {
		cfg.ReconnectMaxDelay = DefaultReconnectMax
	}
	if cfg.HandshakeTimeout <= 0 {
		cfg.HandshakeTimeout = DefaultHandshakeTimeout
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	streaming := true
	if cfg.StreamingEnabled != nil {
		streaming = *cfg.StreamingEnabled
	}

	return &WeComWSDriver{
		cfg:              cfg,
		streamingEnabled: streaming,
		dedup:            NewDedupCache(cfg.DedupTTL, nowFn),
		now:              nowFn,
		status: ChannelStatus{
			ChannelID:        cfg.ChannelID,
			ChannelType:      store.IMChannelWeComWS,
			State:            StateDisconnected,
			StreamingEnabled: streaming,
		},
		pendingPing: make(map[string]time.Time),
	}, nil
}

// Start launches the outbound WeCom WebSocket supervisor loop with automatic reconnect.
func (d *WeComWSDriver) Start(ctx context.Context) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	d.cancel = cancel
	d.started = true
	d.doneCh = make(chan struct{})
	d.status.State = StateReconnecting
	d.mu.Unlock()

	go d.runLoop(runCtx)
	return nil
}

// Stop cleanly closes the active WebSocket connection and stops reconnection.
func (d *WeComWSDriver) Stop() error {
	d.mu.Lock()
	if !d.started {
		d.status.State = StateDisconnected
		d.mu.Unlock()
		return nil
	}
	cancel := d.cancel
	conn := d.conn
	doneCh := d.doneCh
	d.started = false
	d.conn = nil
	d.status.State = StateDisconnected
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.ws.Close(websocket.StatusNormalClosure, "shutdown")
	}
	if doneCh != nil {
		<-doneCh
	}
	d.workers.Wait()
	return nil
}

// Status returns a snapshot of the driver's live connection status.
func (d *WeComWSDriver) Status() ChannelStatus {
	d.mu.RLock()
	defer d.mu.RUnlock()
	st := d.status
	st.ConnectedAt = cloneTimePtr(st.ConnectedAt)
	st.LastMessageAt = cloneTimePtr(st.LastMessageAt)
	return st
}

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

func (d *WeComWSDriver) runLoop(ctx context.Context) {
	defer close(d.doneCh)
	attempt := 0

	for {
		if ctx.Err() != nil {
			d.setState(StateDisconnected, "")
			return
		}

		connected, err := d.connectAndServe(ctx)
		if ctx.Err() != nil {
			d.setState(StateDisconnected, "")
			return
		}
		if connected {
			attempt = 0
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		d.setState(StateReconnecting, errMsg)

		delay := backoffDuration(attempt, d.cfg.ReconnectBaseDelay, d.cfg.ReconnectMaxDelay)
		attempt++
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			d.setState(StateDisconnected, "")
			return
		case <-timer.C:
		}
	}
}

func (d *WeComWSDriver) connectAndServe(ctx context.Context) (bool, error) {
	dialCtx, dialCancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	ws, _, err := websocket.Dial(dialCtx, d.cfg.WSEndpoint, d.cfg.DialOptions)
	dialCancel()
	if err != nil {
		return false, fmt.Errorf("wecom_ws dial: %w", err)
	}

	active := &wecomActiveConn{ws: ws}
	defer func() {
		d.clearConn(active)
		_ = ws.Close(websocket.StatusNormalClosure, "reconnect")
	}()

	// Step 1: Immediately send aibot_subscribe handshake frame with bot_id + secret.
	subReqID := d.nextReqID("sub")
	subBody, _ := json.Marshal(wecomSubscribeBody{
		BotID:  d.cfg.BotID,
		Secret: d.cfg.Secret,
	})
	subCtx, subCancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	err = active.writeJSON(subCtx, wecomFrame{
		Cmd:     "aibot_subscribe",
		Headers: wecomHeaders{ReqID: subReqID},
		Body:    subBody,
	})
	if err != nil {
		subCancel()
		return false, fmt.Errorf("wecom_ws subscribe write: %w", err)
	}

	// Wait for subscribe ACK frame.
	var ack wecomFrame
	if err := wsjson.Read(subCtx, ws, &ack); err != nil {
		subCancel()
		return false, fmt.Errorf("wecom_ws subscribe ack read: %w", err)
	}
	subCancel()
	if ack.ErrCode != 0 {
		return false, fmt.Errorf("wecom_ws subscribe rejected (errcode=%d): %s", ack.ErrCode, ack.ErrMsg)
	}

	now := d.now().UTC()
	d.mu.Lock()
	d.conn = active
	d.status.State = StateConnected
	d.status.ConnectedAt = &now
	d.status.LastError = ""
	d.mu.Unlock()

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	// Step 2: Periodic ping heartbeat loop.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(d.cfg.PingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				reqID := d.nextReqID("ping")
				d.recordPingSent(reqID)
				wCtx, wCancel := context.WithTimeout(connCtx, d.cfg.HandshakeTimeout)
				err := active.writeJSON(wCtx, wecomFrame{
					Cmd:     "ping",
					Headers: wecomHeaders{ReqID: reqID},
				})
				wCancel()
				if err != nil {
					_ = ws.Close(websocket.StatusGoingAway, "ping write failed")
					return
				}
			}
		}
	}()

	// Step 3: Inbound message & heartbeat ACK read loop.
	var readErr error
	for {
		var frame wecomFrame
		if err := wsjson.Read(connCtx, ws, &frame); err != nil {
			readErr = err
			break
		}
		d.dispatchFrame(connCtx, active, frame)
	}

	connCancel()
	<-pingDone
	return true, readErr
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

func (d *WeComWSDriver) handleInbound(ctx context.Context, conn *wecomActiveConn, reqID string, msg InboundMessage) {
	runCtx, cancel := context.WithTimeout(ctx, DefaultInboundRunTimeout)
	defer cancel()

	streamID := "stream_" + msg.MessageID
	if msg.MessageID == "" {
		streamID = d.nextReqID("stream")
	}

	var (
		streamMu    sync.Mutex
		cumulative  strings.Builder
		workspaceID = msg.WorkspaceID
		sentFinal   bool
	)

	sendStreamFrame := func(finish bool, content string, wsID string) {
		wsURL := formatWorkspaceURL(d.cfg.WebBaseURL, wsID)
		finalContent := content
		if finish && wsURL != "" && !strings.Contains(finalContent, wsURL) {
			if finalContent != "" {
				finalContent += "\n\n"
			}
			finalContent += fmt.Sprintf("[打开协同工作区](%s)", wsURL)
		}
		respBody := wecomRespondBody{
			MsgType: "stream",
			Stream: &wecomStreamPayload{
				ID:           streamID,
				Finish:       finish,
				Content:      finalContent,
				WorkspaceURL: wsURL,
			},
		}
		if finish && wsURL != "" {
			respBody.TemplateCard = &wecomTemplateCard{
				CardType:     "text_notice",
				MainTitle:    map[string]string{"title": "协同工作区已就绪"},
				SubTitleText: content,
				CardAction:   map[string]any{"type": 1, "url": wsURL},
			}
		}
		rawBody, err := json.Marshal(respBody)
		if err != nil {
			return
		}
		wCtx, wCancel := context.WithTimeout(runCtx, 10*time.Second)
		defer wCancel()
		_ = conn.writeJSON(wCtx, wecomFrame{
			Cmd:     "aibot_respond_msg",
			Headers: wecomHeaders{ReqID: reqID},
			Body:    rawBody,
		})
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
					sendStreamFrame(false, cumulative.String(), workspaceID)
				}
			case store.StreamEventDone:
				if !sentFinal {
					sentFinal = true
					sendStreamFrame(true, cumulative.String(), workspaceID)
				}
			case store.StreamEventError:
				if !sentFinal {
					sentFinal = true
					errText := cumulative.String()
					if errText == "" {
						errText = "处理失败：" + evt.Error
					}
					sendStreamFrame(true, errText, workspaceID)
				}
			}
		},
	})
	if err != nil {
		sendStreamFrame(true, "请求处理失败："+err.Error(), workspaceID)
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
		sendStreamFrame(true, content, workspaceID)
	}
}

func (d *WeComWSDriver) setState(state ConnectionState, lastErr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.State = state
	if lastErr != "" {
		d.status.LastError = lastErr
	}
}

func (d *WeComWSDriver) clearConn(c *wecomActiveConn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn == c {
		d.conn = nil
	}
}

func (d *WeComWSDriver) recordPingSent(reqID string) {
	d.pingMu.Lock()
	defer d.pingMu.Unlock()
	d.pendingPing[reqID] = d.now()
}

func (d *WeComWSDriver) recordPingAck(reqID string) bool {
	if reqID == "" {
		return false
	}
	d.pingMu.Lock()
	sentAt, ok := d.pendingPing[reqID]
	if ok {
		delete(d.pendingPing, reqID)
	}
	d.pingMu.Unlock()
	if !ok {
		return false
	}
	latency := d.now().Sub(sentAt).Milliseconds()
	if latency < 0 {
		latency = 0
	}
	d.mu.Lock()
	d.status.HeartbeatLatencyMs = latency
	d.mu.Unlock()
	return true
}

func (d *WeComWSDriver) nextReqID(prefix string) string {
	n := d.reqSeq.Add(1)
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%d_%s", prefix, n, hex.EncodeToString(b[:]))
}
