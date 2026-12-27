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
	"sync/atomic"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const DefaultFeishuAPIBaseURL = "https://open.feishu.cn"

// FeishuWSConfig configures the official Feishu WebSocket long-connection driver (feishu_ws).
type FeishuWSConfig struct {
	ChannelID          string
	AppID              string
	AppSecret          string
	APIBaseURL         string // Base URL hosting /callback/ws/endpoint and /open-apis/im/v1/messages/...
	EndpointURL        string // Optional explicit override for /callback/ws/endpoint
	WebBaseURL         string
	Assistant          *brain.Assistant
	HTTPClient         *http.Client
	PingInterval       time.Duration // Fallback if server ClientConfig.PingInterval <= 0
	ReconnectBaseDelay time.Duration
	ReconnectMaxDelay  time.Duration
	DedupTTL           time.Duration
	HandshakeTimeout   time.Duration
	StreamingEnabled   *bool
	DialOptions        *websocket.DialOptions
	Now                func() time.Time
}

type feishuEndpointReq struct {
	AppID     string `json:"AppID"`
	AppSecret string `json:"AppSecret"`
}

type feishuClientConfig struct {
	ReconnectCount    int `json:"ReconnectCount"`
	ReconnectInterval int `json:"ReconnectInterval"` // seconds
	ReconnectNonce    int `json:"ReconnectNonce"`    // seconds
	PingInterval      int `json:"PingInterval"`      // seconds
}

type feishuEndpointData struct {
	URL          string             `json:"URL"`
	ClientConfig feishuClientConfig `json:"ClientConfig"`
}

type feishuEndpointResp struct {
	Code         int                 `json:"code"`
	Msg          string              `json:"msg"`
	Data         *feishuEndpointData `json:"data,omitempty"`
	URL          string              `json:"URL,omitempty"`
	ClientConfig feishuClientConfig  `json:"ClientConfig,omitempty"`
}

type feishuWSFrame struct {
	Type    string            `json:"type,omitempty"` // "event" | "ping" | "pong" | "ack"
	FrameID string            `json:"frame_id,omitempty"`
	SeqID   int64             `json:"seq_id,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Schema  string            `json:"schema,omitempty"` // "2.0"
	Header  *feishuEventHdr   `json:"header,omitempty"`
	Event   json.RawMessage   `json:"event,omitempty"`
	Payload json.RawMessage   `json:"payload,omitempty"` // Optional nested Event v2 envelope
}

type feishuEventHdr struct {
	EventID    string `json:"event_id"`
	EventType  string `json:"event_type"`
	CreateTime string `json:"create_time,omitempty"`
	Token      string `json:"token,omitempty"`
	AppID      string `json:"app_id,omitempty"`
	TenantKey  string `json:"tenant_key,omitempty"`
}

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

type feishuActiveConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
}

func (c *feishuActiveConn) writeJSON(ctx context.Context, v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return wsjson.Write(ctx, c.ws, v)
}

// FeishuWSDriver implements LongConnDriver for official Feishu WebSocket long-connections (feishu_ws).
// Step 1: HTTP POST /callback/ws/endpoint with AppID + AppSecret returning {URL, ClientConfig}.
// Step 2: Outbound WebSocket dial to URL with periodic ping, Event v2 ACK + event_id dedup,
// and two-way Interactive Card / streaming card patch replies.
type FeishuWSDriver struct {
	cfg              FeishuWSConfig
	apiBaseURL       string
	endpointURL      string
	streamingEnabled bool
	httpClient       *http.Client
	dedup            *DedupCache
	now              func() time.Time

	mu      sync.RWMutex
	status  ChannelStatus
	conn    *feishuActiveConn
	cancel  context.CancelFunc
	started bool
	doneCh  chan struct{}

	pingMu      sync.Mutex
	pendingPing map[string]time.Time
	seqCounter  atomic.Int64
	workers     sync.WaitGroup
}

// NewFeishuWSDriver constructs a Feishu WebSocket long-connection driver.
func NewFeishuWSDriver(cfg FeishuWSConfig) (*FeishuWSDriver, error) {
	if strings.TrimSpace(cfg.AppID) == "" {
		return nil, fmt.Errorf("%w: feishu_ws app_id is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.AppSecret) == "" {
		return nil, fmt.Errorf("%w: feishu_ws app_secret is required", ErrInvalidChannelConfig)
	}
	if cfg.Assistant == nil {
		return nil, fmt.Errorf("%w: feishu_ws Assistant is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.ChannelID) == "" {
		cfg.ChannelID = "feishu_ws_" + strings.TrimSpace(cfg.AppID)
	}
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if apiBase == "" {
		apiBase = DefaultFeishuAPIBaseURL
	}
	endpointURL := strings.TrimSpace(cfg.EndpointURL)
	if endpointURL == "" {
		endpointURL = apiBase + "/callback/ws/endpoint"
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
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	streaming := true
	if cfg.StreamingEnabled != nil {
		streaming = *cfg.StreamingEnabled
	}

	return &FeishuWSDriver{
		cfg:              cfg,
		apiBaseURL:       apiBase,
		endpointURL:      endpointURL,
		streamingEnabled: streaming,
		httpClient:       hc,
		dedup:            NewDedupCache(cfg.DedupTTL, nowFn),
		now:              nowFn,
		status: ChannelStatus{
			ChannelID:        cfg.ChannelID,
			ChannelType:      store.IMChannelFeishuWS,
			State:            StateDisconnected,
			StreamingEnabled: streaming,
		},
		pendingPing: make(map[string]time.Time),
	}, nil
}

// Start launches the Feishu endpoint discovery + WebSocket supervisor loop.
func (d *FeishuWSDriver) Start(ctx context.Context) error {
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

// Stop closes the active Feishu WebSocket connection and stops reconnection.
func (d *FeishuWSDriver) Stop() error {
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
func (d *FeishuWSDriver) Status() ChannelStatus {
	d.mu.RLock()
	defer d.mu.RUnlock()
	st := d.status
	st.ConnectedAt = cloneTimePtr(st.ConnectedAt)
	st.LastMessageAt = cloneTimePtr(st.LastMessageAt)
	return st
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

func (d *FeishuWSDriver) runLoop(ctx context.Context) {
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

func (d *FeishuWSDriver) fetchEndpoint(ctx context.Context) (*feishuEndpointData, error) {
	raw, err := json.Marshal(feishuEndpointReq{
		AppID:     d.cfg.AppID,
		AppSecret: d.cfg.AppSecret,
	})
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, d.endpointURL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("feishu endpoint POST: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("feishu endpoint HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	var parsed feishuEndpointResp
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil, fmt.Errorf("feishu endpoint decode: %w", err)
	}
	if parsed.Code != 0 {
		return nil, fmt.Errorf("feishu endpoint error code=%d: %s", parsed.Code, parsed.Msg)
	}
	if parsed.Data != nil && strings.TrimSpace(parsed.Data.URL) != "" {
		return parsed.Data, nil
	}
	if strings.TrimSpace(parsed.URL) != "" {
		return &feishuEndpointData{
			URL:          parsed.URL,
			ClientConfig: parsed.ClientConfig,
		}, nil
	}
	return nil, fmt.Errorf("feishu endpoint response missing URL")
}

func (d *FeishuWSDriver) connectAndServe(ctx context.Context) (bool, error) {
	// Step 1: POST /callback/ws/endpoint to obtain dynamic WS URL & ClientConfig.
	ep, err := d.fetchEndpoint(ctx)
	if err != nil {
		return false, err
	}

	// Step 2: Outbound WebSocket dial to dynamic URL.
	dialCtx, dialCancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	ws, _, err := websocket.Dial(dialCtx, ep.URL, d.cfg.DialOptions)
	dialCancel()
	if err != nil {
		return false, fmt.Errorf("feishu_ws dial: %w", err)
	}

	active := &feishuActiveConn{ws: ws}
	defer func() {
		d.clearConn(active)
		_ = ws.Close(websocket.StatusNormalClosure, "reconnect")
	}()

	now := d.now().UTC()
	d.mu.Lock()
	d.conn = active
	d.status.State = StateConnected
	d.status.ConnectedAt = &now
	d.status.LastError = ""
	d.mu.Unlock()

	pingInterval := d.cfg.PingInterval
	if ep.ClientConfig.PingInterval > 0 {
		srvPing := time.Duration(ep.ClientConfig.PingInterval) * time.Second
		if d.cfg.PingInterval == DefaultPingInterval || srvPing < pingInterval {
			pingInterval = srvPing
		}
	}

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	// Periodic ping heartbeat goroutine.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				seq := d.seqCounter.Add(1)
				fid := fmt.Sprintf("ping_%d", seq)
				d.recordPingSent(fid)
				wCtx, wCancel := context.WithTimeout(connCtx, d.cfg.HandshakeTimeout)
				err := active.writeJSON(wCtx, feishuWSFrame{
					Type:    "ping",
					FrameID: fid,
					SeqID:   seq,
				})
				wCancel()
				if err != nil {
					_ = ws.Close(websocket.StatusGoingAway, "ping write failed")
					return
				}
			}
		}
	}()

	var readErr error
	for {
		var frame feishuWSFrame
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

	// Extract Event v2 header & event body (either top-level or nested inside frame.Payload).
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

		now := d.now().UTC()
		d.mu.Lock()
		d.status.LastMessageAt = &now
		d.mu.Unlock()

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

	case "card.action.trigger":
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
		text := ""
		wsID := ""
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

		now := d.now().UTC()
		d.mu.Lock()
		d.status.LastMessageAt = &now
		d.mu.Unlock()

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
}

func (d *FeishuWSDriver) handleInbound(ctx context.Context, msg InboundMessage) {
	runCtx, cancel := context.WithTimeout(ctx, DefaultInboundRunTimeout)
	defer cancel()

	var (
		cardMu      sync.Mutex
		cumulative  strings.Builder
		workspaceID = msg.WorkspaceID
		replyMsgID  string
		sentFinal   bool
	)

	deliverCard := func(finish bool, content, wsID string) {
		wsURL := formatWorkspaceURL(d.cfg.WebBaseURL, wsID)
		cardJSON := buildFeishuInteractiveCard("FDE 智能助手", content, wsURL, finish)

		if replyMsgID == "" {
			// Initial reply: POST /open-apis/im/v1/messages/{message_id}/reply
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
			respBytes, err := d.doFeishuJSON(runCtx, http.MethodPost, targetURL, payload)
			if err == nil && len(respBytes) > 0 {
				var parsed struct {
					Data struct {
						MessageID string `json:"message_id"`
					} `json:"data"`
					MessageID string `json:"message_id"`
				}
				if json.Unmarshal(respBytes, &parsed) == nil {
					if parsed.Data.MessageID != "" {
						replyMsgID = parsed.Data.MessageID
					} else if parsed.MessageID != "" {
						replyMsgID = parsed.MessageID
					}
				}
			}
			return
		}

		// Subsequent streaming updates or finalization: PATCH /open-apis/im/v1/messages/{reply_message_id}
		patchURL := fmt.Sprintf("%s/open-apis/im/v1/messages/%s", d.apiBaseURL, replyMsgID)
		_, _ = d.doFeishuJSON(runCtx, http.MethodPatch, patchURL, map[string]any{
			"content": cardJSON,
			"finish":  finish,
		})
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

func (d *FeishuWSDriver) setState(state ConnectionState, lastErr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.State = state
	if lastErr != "" {
		d.status.LastError = lastErr
	}
}

func (d *FeishuWSDriver) clearConn(c *feishuActiveConn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn == c {
		d.conn = nil
	}
}

func (d *FeishuWSDriver) recordPingSent(frameID string) {
	d.pingMu.Lock()
	defer d.pingMu.Unlock()
	d.pendingPing[frameID] = d.now()
}

func (d *FeishuWSDriver) recordPingAck(frameID string) {
	if frameID == "" {
		return
	}
	d.pingMu.Lock()
	sentAt, ok := d.pendingPing[frameID]
	if ok {
		delete(d.pendingPing, frameID)
	}
	d.pingMu.Unlock()
	if !ok {
		return
	}
	latency := d.now().Sub(sentAt).Milliseconds()
	if latency < 0 {
		latency = 0
	}
	d.mu.Lock()
	d.status.HeartbeatLatencyMs = latency
	d.mu.Unlock()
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
