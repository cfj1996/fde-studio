package channels

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// Ensure Manager implements automation.ResultNotifier at compile time.
var _ automation.ResultNotifier = (*Manager)(nil)

// DriverFactory creates a LongConnDriver from a persisted store.IMChannelConfig.
type DriverFactory func(cfg *store.IMChannelConfig) (LongConnDriver, error)

// ManagerConfig configures the IM long-connection channel supervisor.
type ManagerConfig struct {
	Store         store.Store
	Assistant     *brain.Assistant
	BizBridge     *BizBridge
	LeaderLock    func(ctx context.Context, key string, ttl time.Duration) (bool, error)
	WebBaseURL    string
	H5BaseURL     string
	HTTPClient    *http.Client
	DriverFactory DriverFactory
	Now           func() time.Time
}

// TestMessageRequest describes a live round-trip test message sent via a two-way IM channel.
type TestMessageRequest struct {
	ChannelID   string              `json:"channel_id,omitempty"`
	ChannelType store.IMChannelType `json:"channel_type"`
	UserID      string              `json:"user_id"`
	Mode        string              `json:"mode,omitempty"` // "dm" | "group_mention"
	Text        string              `json:"text"`
	WorkspaceID string              `json:"workspace_id,omitempty"`
	PackID      string              `json:"pack_id,omitempty"`
}

// TestMessageResult reports the bidirectional response from a two-way IM channel test.
type TestMessageResult struct {
	ChannelID    string              `json:"channel_id"`
	ChannelType  store.IMChannelType `json:"channel_type"`
	Mode         string              `json:"mode"`
	RunID        string              `json:"run_id"`
	SessionID    string              `json:"session_id,omitempty"`
	H5URL        string              `json:"h5_url,omitempty"`
	InboundText  string              `json:"inbound_text"`
	OutboundText string              `json:"outbound_text"`
	StreamChunks int                 `json:"stream_chunks"`
	WorkspaceID  string              `json:"workspace_id,omitempty"`
	LatencyMs    int64               `json:"latency_ms"`
	Status       ChannelStatus       `json:"status"`
}

type managedDriver struct {
	channelID   string
	channelType store.IMChannelType
	driver      LongConnDriver
}

// Manager supervises genuine two-way outbound WebSocket IM channel drivers
// (strictly wecom_ws, dingtalk_stream, feishu_ws; explicitly rejecting one-way webhook bots)
// and implements automation.ResultNotifier to deliver Cloud Automation findings over IM.
type Manager struct {
	store      store.Store
	assistant  *brain.Assistant
	bizBridge  *BizBridge
	leaderLock func(ctx context.Context, key string, ttl time.Duration) (bool, error)
	webBaseURL string
	h5BaseURL  string
	httpClient *http.Client
	factory    DriverFactory
	now        func() time.Time

	mu      sync.RWMutex
	drivers map[string]*managedDriver
	runCtx  context.Context
}

// NewManager creates an IM long-connection Manager.
func NewManager(cfg ManagerConfig) *Manager {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	m := &Manager{
		store:      cfg.Store,
		assistant:  cfg.Assistant,
		bizBridge:  cfg.BizBridge,
		leaderLock: cfg.LeaderLock,
		webBaseURL: strings.TrimRight(strings.TrimSpace(cfg.WebBaseURL), "/"),
		h5BaseURL:  strings.TrimRight(strings.TrimSpace(cfg.H5BaseURL), "/"),
		httpClient: cfg.HTTPClient,
		now:        nowFn,
		drivers:    make(map[string]*managedDriver),
	}
	if cfg.DriverFactory != nil {
		m.factory = cfg.DriverFactory
	} else {
		m.factory = m.defaultDriverFactory
	}
	return m
}

// RegisterDriver attaches a pre-constructed LongConnDriver under channelID after validating channelType.
// Strictly rejects any non-long-connection type such as "webhook".
func (m *Manager) RegisterDriver(channelID string, channelType store.IMChannelType, driver LongConnDriver) error {
	if err := ValidateLongConnChannelType(channelType); err != nil {
		return err
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return fmt.Errorf("%w: channel_id is required", ErrInvalidChannelConfig)
	}
	if driver == nil {
		return fmt.Errorf("%w: driver is required", ErrInvalidChannelConfig)
	}

	m.mu.Lock()
	old := m.drivers[channelID]
	m.drivers[channelID] = &managedDriver{
		channelID:   channelID,
		channelType: channelType,
		driver:      driver,
	}
	m.mu.Unlock()

	if old != nil {
		_ = old.driver.Stop()
	}
	return nil
}

// UpsertChannel validates and saves a two-way IM channel config (strictly rejecting "webhook" or unknown types),
// replaces any running driver for that ID, and starts it when Enabled is true and credentials are provided.
func (m *Manager) UpsertChannel(ctx context.Context, cfg *store.IMChannelConfig) (*store.IMChannelConfig, ChannelStatus, error) {
	if cfg == nil {
		return nil, ChannelStatus{}, fmt.Errorf("%w: config is required", ErrInvalidChannelConfig)
	}
	if err := ValidateLongConnChannelType(cfg.ChannelType); err != nil {
		return nil, ChannelStatus{}, err
	}

	saved := cfg
	if m.store != nil {
		var err error
		saved, err = m.store.SaveIMChannelConfig(ctx, cfg)
		if err != nil {
			return nil, ChannelStatus{}, err
		}
	} else if strings.TrimSpace(saved.ID) == "" {
		saved.ID = string(saved.ChannelType) + "_default"
	}

	// Stop existing driver if replacing.
	m.mu.Lock()
	old := m.drivers[saved.ID]
	delete(m.drivers, saved.ID)
	runCtx := m.runCtx
	m.mu.Unlock()
	if old != nil {
		_ = old.driver.Stop()
	}

	status := ChannelStatus{
		ChannelID:        saved.ID,
		ChannelType:      saved.ChannelType,
		State:            StateDisconnected,
		StreamingEnabled: boolOption(saved.Options, "streaming_enabled", true),
	}

	if !saved.Enabled {
		return saved, status, nil
	}

	// Only build & start live driver when credentials + assistant are available.
	drv, err := m.factory(saved)
	if err != nil {
		// Config is saved; if credentials are placeholder/incomplete, keep status disconnected with LastError.
		status.LastError = err.Error()
		return saved, status, nil
	}

	m.mu.Lock()
	m.drivers[saved.ID] = &managedDriver{
		channelID:   saved.ID,
		channelType: saved.ChannelType,
		driver:      drv,
	}
	m.mu.Unlock()

	startCtx := runCtx
	if startCtx == nil {
		startCtx = context.Background()
	}
	if err := drv.Start(startCtx); err != nil {
		status.LastError = err.Error()
		return saved, status, err
	}
	return saved, drv.Status(), nil
}

// RemoveChannel stops and removes a registered driver (and deletes from store if configured).
func (m *Manager) RemoveChannel(ctx context.Context, channelID string) error {
	channelID = strings.TrimSpace(channelID)
	m.mu.Lock()
	md, ok := m.drivers[channelID]
	if ok {
		delete(m.drivers, channelID)
	}
	m.mu.Unlock()
	if ok && md != nil {
		_ = md.driver.Stop()
	}
	if m.store != nil {
		if err := m.store.DeleteIMChannelConfig(ctx, channelID); err != nil && err != store.ErrNotFound {
			return err
		}
	}
	return nil
}

// StartAll loads any enabled persisted channel configs and starts all registered long-connection drivers.
func (m *Manager) StartAll(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	m.runCtx = ctx
	m.mu.Unlock()

	if m.store != nil {
		cfgs, err := m.store.ListIMChannelConfigs(ctx, "", true)
		if err != nil {
			return err
		}
		for _, cfg := range cfgs {
			if err := ValidateLongConnChannelType(cfg.ChannelType); err != nil {
				return err
			}
			m.mu.RLock()
			_, exists := m.drivers[cfg.ID]
			m.mu.RUnlock()
			if exists {
				continue
			}
			if drv, err := m.factory(cfg); err == nil {
				_ = m.RegisterDriver(cfg.ID, cfg.ChannelType, drv)
			}
		}
	}

	m.mu.RLock()
	list := make([]*managedDriver, 0, len(m.drivers))
	for _, md := range m.drivers {
		list = append(list, md)
	}
	m.mu.RUnlock()

	var firstErr error
	for _, md := range list {
		if m.leaderLock != nil {
			won, lErr := m.leaderLock(ctx, "im:channel:"+md.channelID, 2*time.Minute)
			if lErr != nil || !won {
				continue
			}
		}
		if err := md.driver.Start(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// StopAll gracefully stops every supervised IM long-connection driver.
func (m *Manager) StopAll() error {
	m.mu.RLock()
	list := make([]*managedDriver, 0, len(m.drivers))
	for _, md := range m.drivers {
		list = append(list, md)
	}
	m.mu.RUnlock()

	var firstErr error
	for _, md := range list {
		if err := md.driver.Stop(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// GetDriver looks up a registered driver by channel ID.
func (m *Manager) GetDriver(channelID string) (LongConnDriver, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	md, ok := m.drivers[strings.TrimSpace(channelID)]
	if !ok {
		return nil, false
	}
	return md.driver, true
}

// GetDriverByType returns the first connected (or registered) driver matching channelType.
func (m *Manager) GetDriverByType(ct store.IMChannelType) (LongConnDriver, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var fallback LongConnDriver
	for _, md := range m.drivers {
		if md.channelType != ct {
			continue
		}
		if md.driver.Status().State == StateConnected {
			return md.driver, true
		}
		if fallback == nil {
			fallback = md.driver
		}
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

// ListStatuses returns sorted live status snapshots of all supervised two-way IM drivers.
func (m *Manager) ListStatuses() []ChannelStatus {
	m.mu.RLock()
	out := make([]ChannelStatus, 0, len(m.drivers))
	for _, md := range m.drivers {
		out = append(out, md.driver.Status())
	}
	m.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].ChannelType != out[j].ChannelType {
			return out[i].ChannelType < out[j].ChannelType
		}
		return out[i].ChannelID < out[j].ChannelID
	})
	return out
}

// SendTestMessage executes a genuine bidirectional test round-trip, preferring the v2 BizPack
// BizBridge (with /h5/?session_id=... deep-link) when configured, falling back to brain.Assistant.
func (m *Manager) SendTestMessage(ctx context.Context, req TestMessageRequest) (*TestMessageResult, error) {
	if err := ValidateLongConnChannelType(req.ChannelType); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, fmt.Errorf("%w: test message text is required", ErrInvalidChannelConfig)
	}
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		userID = "im_test_user"
	}
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "dm"
	}

	started := m.now()
	status := m.resolveStatus(req.ChannelID, req.ChannelType)

	if m.bizBridge != nil {
		reply, err := m.bizBridge.HandleInbound(ctx, InboundBizRequest{
			ChannelType: req.ChannelType,
			UserID:      userID,
			PackID:      req.PackID,
			Text:        text,
		})
		if err != nil {
			return nil, err
		}
		latency := m.now().Sub(started).Milliseconds()
		if latency < 0 {
			latency = 0
		}
		return &TestMessageResult{
			ChannelID:    status.ChannelID,
			ChannelType:  req.ChannelType,
			Mode:         mode,
			RunID:        "biz_" + reply.SessionID,
			SessionID:    reply.SessionID,
			H5URL:        reply.H5URL,
			InboundText:  text,
			OutboundText: reply.Text,
			StreamChunks: 1,
			WorkspaceID:  reply.SessionID,
			LatencyMs:    latency,
			Status:       status,
		}, nil
	}

	if m.assistant == nil {
		return nil, fmt.Errorf("%w: Assistant is not configured", ErrInvalidChannelConfig)
	}
	var (
		chunks int
		mu     sync.Mutex
	)
	handle, err := m.assistant.StartRun(ctx, brain.AskRequest{
		UserID:      userID,
		WorkspaceID: strings.TrimSpace(req.WorkspaceID),
		Text:        text,
		Channel:     string(req.ChannelType),
		HostLevel:   mcpclient.HostLevelL2IM,
		Scopes:      mcpclient.DefaultScopes(),
		OnDelta: func(evt store.StreamEvent) {
			if evt.Type == store.StreamEventDelta {
				mu.Lock()
				chunks++
				mu.Unlock()
			}
		},
	})
	if err != nil {
		return nil, err
	}
	res, err := handle.Wait(ctx)
	if err != nil {
		return nil, err
	}

	replyText := ""
	wsID := strings.TrimSpace(req.WorkspaceID)
	if res != nil {
		if res.AssistantMessage != nil {
			replyText = res.AssistantMessage.Content
		}
		if res.WorkspaceID != "" {
			wsID = res.WorkspaceID
		}
	}

	latency := m.now().Sub(started).Milliseconds()
	if latency < 0 {
		latency = 0
	}
	return &TestMessageResult{
		ChannelID:    status.ChannelID,
		ChannelType:  req.ChannelType,
		Mode:         mode,
		RunID:        handle.RunID,
		InboundText:  text,
		OutboundText: replyText,
		StreamChunks: chunks,
		WorkspaceID:  wsID,
		LatencyMs:    latency,
		Status:       status,
	}, nil
}

func (m *Manager) resolveStatus(channelID string, channelType store.IMChannelType) ChannelStatus {
	status := ChannelStatus{
		ChannelID:        channelID,
		ChannelType:      channelType,
		State:            StateDisconnected,
		StreamingEnabled: true,
	}
	if channelID != "" {
		if drv, ok := m.GetDriver(channelID); ok {
			return drv.Status()
		}
	} else if drv, ok := m.GetDriverByType(channelType); ok {
		return drv.Status()
	}
	return status
}
