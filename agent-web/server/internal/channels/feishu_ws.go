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
	BizBridge          *BizBridge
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
	if cfg.Assistant == nil && cfg.BizBridge == nil {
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
