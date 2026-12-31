package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const DefaultDingTalkOpenConnURL = "https://api.dingtalk.com/v1.0/gateway/connections/open"

// DingTalkStreamConfig configures the official DingTalk Stream Mode long-connection driver (dingtalk_stream).
type DingTalkStreamConfig struct {
	ChannelID          string
	ClientID           string
	ClientSecret       string
	OpenConnectionURL  string // Step 1 registration POST URL returning {endpoint, ticket}
	CardUpdateURL      string // Optional streaming AI Card update endpoint
	ProactiveSendURL   string // Optional proactive message HTTP endpoint
	WebBaseURL         string
	Assistant          *brain.Assistant
	BizBridge          *BizBridge
	HTTPClient         *http.Client
	ReconnectBaseDelay time.Duration
	ReconnectMaxDelay  time.Duration
	DedupTTL           time.Duration
	HandshakeTimeout   time.Duration
	StreamingEnabled   *bool
	DialOptions        *websocket.DialOptions
	Now                func() time.Time
}

type dingtalkSubscription struct {
	Type  string `json:"type"`
	Topic string `json:"topic"`
}

type dingtalkOpenConnReq struct {
	ClientID      string                 `json:"clientId"`
	ClientSecret  string                 `json:"clientSecret"`
	Subscriptions []dingtalkSubscription `json:"subscriptions"`
	UA            string                 `json:"ua,omitempty"`
}

type dingtalkOpenConnResp struct {
	Endpoint string `json:"endpoint"`
	Ticket   string `json:"ticket"`
}

type dingtalkStreamHeaders struct {
	AppID        string `json:"appId,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
	ContentType  string `json:"contentType,omitempty"`
	MessageID    string `json:"messageId,omitempty"`
	Time         string `json:"time,omitempty"`
	Topic        string `json:"topic,omitempty"`
}

type dingtalkStreamFrame struct {
	SpecVersion string                `json:"specVersion,omitempty"`
	Type        string                `json:"type"`
	Headers     dingtalkStreamHeaders `json:"headers"`
	Data        string                `json:"data"`
}

type dingtalkStreamAck struct {
	Code    int                   `json:"code"`
	Headers dingtalkStreamHeaders `json:"headers"`
	Message string                `json:"message"`
	Data    string                `json:"data"`
}

type dingtalkCallbackMsg struct {
	MsgID            string `json:"msgId"`
	ConversationID   string `json:"conversationId"`
	ConversationType string `json:"conversationType"` // "1"=DM, "2"=Group
	SenderStaffID    string `json:"senderStaffId"`
	SenderID         string `json:"senderId"`
	SenderNick       string `json:"senderNick,omitempty"`
	SessionWebhook   string `json:"sessionWebhook"`
	IsInAtList       bool   `json:"isInAtList,omitempty"`
	WorkspaceID      string `json:"workspaceId,omitempty"`
	Text             struct {
		Content string `json:"content"`
	} `json:"text"`
}

type dingtalkActiveConn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex
}

func (c *dingtalkActiveConn) writeJSON(ctx context.Context, v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return wsjson.Write(ctx, c.ws, v)
}

// DingTalkStreamDriver implements LongConnDriver for official DingTalk Stream Mode WebSocket long-connections.
// Step 1: HTTP POST open-connection returning {endpoint, ticket}.
// Step 2: Outbound WS dial to <endpoint>?ticket=<ticket>, handling SYSTEM/ping, SYSTEM/disconnect,
// and CALLBACK /v1.0/im/bot/messages/get with immediate ACK and two-way replies.
type DingTalkStreamDriver struct {
	cfg              DingTalkStreamConfig
	streamingEnabled bool
	httpClient       *http.Client
	dedup            *DedupCache
	now              func() time.Time

	mu      sync.RWMutex
	status  ChannelStatus
	conn    *dingtalkActiveConn
	cancel  context.CancelFunc
	started bool
	doneCh  chan struct{}
	workers sync.WaitGroup
}

// NewDingTalkStreamDriver constructs a DingTalk Stream long-connection driver.
func NewDingTalkStreamDriver(cfg DingTalkStreamConfig) (*DingTalkStreamDriver, error) {
	if strings.TrimSpace(cfg.ClientID) == "" {
		return nil, fmt.Errorf("%w: dingtalk_stream client_id is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.ClientSecret) == "" {
		return nil, fmt.Errorf("%w: dingtalk_stream client_secret is required", ErrInvalidChannelConfig)
	}
	if cfg.Assistant == nil && cfg.BizBridge == nil {
		return nil, fmt.Errorf("%w: dingtalk_stream Assistant is required", ErrInvalidChannelConfig)
	}
	if strings.TrimSpace(cfg.ChannelID) == "" {
		cfg.ChannelID = "dingtalk_stream_" + strings.TrimSpace(cfg.ClientID)
	}
	if strings.TrimSpace(cfg.OpenConnectionURL) == "" {
		cfg.OpenConnectionURL = DefaultDingTalkOpenConnURL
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

	return &DingTalkStreamDriver{
		cfg:              cfg,
		streamingEnabled: streaming,
		httpClient:       hc,
		dedup:            NewDedupCache(cfg.DedupTTL, nowFn),
		now:              nowFn,
		status: ChannelStatus{
			ChannelID:        cfg.ChannelID,
			ChannelType:      store.IMChannelDingTalkStream,
			State:            StateDisconnected,
			StreamingEnabled: streaming,
		},
	}, nil
}

// Start launches the DingTalk Stream open-connection + WebSocket supervisor loop.
func (d *DingTalkStreamDriver) Start(ctx context.Context) error {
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

// Stop terminates the DingTalk Stream connection and stops reconnecting.
func (d *DingTalkStreamDriver) Stop() error {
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

// Status returns the live connection status snapshot.
func (d *DingTalkStreamDriver) Status() ChannelStatus {
	d.mu.RLock()
	defer d.mu.RUnlock()
	st := d.status
	st.ConnectedAt = cloneTimePtr(st.ConnectedAt)
	st.LastMessageAt = cloneTimePtr(st.LastMessageAt)
	return st
}

func (d *DingTalkStreamDriver) runLoop(ctx context.Context) {
	defer close(d.doneCh)
	attempt := 0

	for {
		if ctx.Err() != nil {
			d.setState(StateDisconnected, "")
			return
		}

		connected, cleanReconnect, err := d.connectAndServe(ctx)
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

		if cleanReconnect {
			// SYSTEM/disconnect requests immediate clean reconnect with a fresh ticket.
			continue
		}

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

func (d *DingTalkStreamDriver) openConnection(ctx context.Context) (*dingtalkOpenConnResp, error) {
	reqBody := dingtalkOpenConnReq{
		ClientID:     d.cfg.ClientID,
		ClientSecret: d.cfg.ClientSecret,
		Subscriptions: []dingtalkSubscription{
			{Type: "CALLBACK", Topic: "/v1.0/im/bot/messages/get"},
			{Type: "EVENT", Topic: "*"},
		},
		UA: "fde-agent-web/1.0",
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, d.cfg.OpenConnectionURL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := d.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("dingtalk open-connection POST: %w", err)
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("dingtalk open-connection HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}
	var parsed dingtalkOpenConnResp
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return nil, fmt.Errorf("dingtalk open-connection decode: %w", err)
	}
	if strings.TrimSpace(parsed.Endpoint) == "" || strings.TrimSpace(parsed.Ticket) == "" {
		return nil, fmt.Errorf("dingtalk open-connection missing endpoint or ticket")
	}
	return &parsed, nil
}

func (d *DingTalkStreamDriver) connectAndServe(ctx context.Context) (bool, bool, error) {
	// Step 1: Register via HTTP POST open-connection to obtain {endpoint, ticket}.
	ticketResp, err := d.openConnection(ctx)
	if err != nil {
		return false, false, err
	}

	wsURL, err := appendQueryParam(ticketResp.Endpoint, "ticket", ticketResp.Ticket)
	if err != nil {
		return false, false, fmt.Errorf("dingtalk build ws url: %w", err)
	}

	// Step 2: Outbound WebSocket dial to <endpoint>?ticket=<ticket>.
	dialCtx, dialCancel := context.WithTimeout(ctx, d.cfg.HandshakeTimeout)
	ws, _, err := websocket.Dial(dialCtx, wsURL, d.cfg.DialOptions)
	dialCancel()
	if err != nil {
		return false, false, fmt.Errorf("dingtalk_stream dial: %w", err)
	}

	active := &dingtalkActiveConn{ws: ws}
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

	for {
		var frame dingtalkStreamFrame
		if err := wsjson.Read(ctx, ws, &frame); err != nil {
			return true, false, err
		}
		if shouldReconnect := d.handleFrame(ctx, active, frame); shouldReconnect {
			return true, true, nil
		}
	}
}

func (d *DingTalkStreamDriver) setState(state ConnectionState, lastErr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.State = state
	if lastErr != "" {
		d.status.LastError = lastErr
	}
}

func (d *DingTalkStreamDriver) clearConn(c *dingtalkActiveConn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.conn == c {
		d.conn = nil
	}
}

func appendQueryParam(rawURL, key, val string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set(key, val)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
