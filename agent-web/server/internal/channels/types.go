package channels

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// ConnectionState represents the live lifecycle state of a two-way IM long-connection driver.
type ConnectionState string

const (
	StateConnected    ConnectionState = "CONNECTED"
	StateReconnecting ConnectionState = "RECONNECTING"
	StateDisconnected ConnectionState = "DISCONNECTED"
)

// Default connection and timing parameters for outbound IM WebSocket drivers.
const (
	DefaultPingInterval      = 30 * time.Second
	DefaultReconnectBase     = 200 * time.Millisecond
	DefaultReconnectMax      = 30 * time.Second
	DefaultDedupTTL          = 10 * time.Minute
	DefaultHandshakeTimeout  = 15 * time.Second
	DefaultProactiveTimeout  = 15 * time.Second
	DefaultInboundRunTimeout = 90 * time.Second
)

var (
	// ErrUnsupportedChannelType is returned whenever a non-long-connection channel type (e.g. one-way "webhook") is supplied.
	ErrUnsupportedChannelType = fmt.Errorf("%w: one-way webhook bots are forbidden", store.ErrInvalidIMChannelType)
	// ErrChannelNotFound is returned when looking up an unregistered channel ID or type.
	ErrChannelNotFound = errors.New("channels: channel not found")
	// ErrDriverNotConnected is returned when proactive delivery is attempted while disconnected.
	ErrDriverNotConnected = errors.New("channels: long-connection driver is not connected")
	// ErrInvalidChannelConfig is returned when required driver credentials or endpoints are missing.
	ErrInvalidChannelConfig = errors.New("channels: invalid channel configuration")
)

// ChannelStatus reports real-time connection and streaming telemetry for an IM long-connection driver.
type ChannelStatus struct {
	ChannelID          string              `json:"channel_id"`
	ChannelType        store.IMChannelType `json:"channel_type"`
	State              ConnectionState     `json:"state"`
	HeartbeatLatencyMs int64               `json:"heartbeat_latency_ms"`
	ConnectedAt        *time.Time          `json:"connected_at,omitempty"`
	LastMessageAt      *time.Time          `json:"last_message_at,omitempty"`
	LastError          string              `json:"last_error,omitempty"`
	StreamingEnabled   bool                `json:"streaming_enabled"`
}

// InboundMessage is the normalized bidirectional message envelope produced by all 3 IM long-connection protocols.
type InboundMessage struct {
	ChannelID   string              `json:"channel_id"`
	ChannelType store.IMChannelType `json:"channel_type"`
	MessageID   string              `json:"message_id"`
	ChatID      string              `json:"chat_id"`
	ChatType    string              `json:"chat_type"` // "dm" | "group"
	SenderID    string              `json:"sender_id"`
	Text        string              `json:"text"`
	WorkspaceID string              `json:"workspace_id,omitempty"`
	Media       []brain.MediaInput  `json:"-"`
	RawMeta     map[string]any      `json:"raw_meta,omitempty"`
}

// LongConnDriver is implemented by every genuine two-way outbound WebSocket IM channel driver
// (WeCom Smart Bot WS, DingTalk Stream WS, and Feishu Official WS).
type LongConnDriver interface {
	Start(ctx context.Context) error
	Stop() error
	Status() ChannelStatus
	SendProactiveBriefing(ctx context.Context, userID, title, body, workspaceURL string) error
}

// ValidateLongConnChannelType strictly permits only the three domestic two-way WebSocket long-connection protocols.
func ValidateLongConnChannelType(ct store.IMChannelType) error {
	if !store.ValidIMChannelType(ct) {
		return fmt.Errorf("%w: got %q", ErrUnsupportedChannelType, ct)
	}
	return nil
}

func backoffDuration(attempt int, base, maxDelay time.Duration) time.Duration {
	if base <= 0 {
		base = DefaultReconnectBase
	}
	if maxDelay <= 0 {
		maxDelay = DefaultReconnectMax
	}
	if attempt <= 0 {
		return base
	}
	delay := base
	for i := 0; i < attempt; i++ {
		if delay >= maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

var (
	feishuMentionRe = regexp.MustCompile(`@_user_\d+\s*`)
	genericAtRe     = regexp.MustCompile(`(^|\s)@[^\s@]+\s*`)
)

// stripBotMentions cleans leading/inline @mentions from group chat messages so the LLM receives clean intent text.
func stripBotMentions(text string) string {
	cleaned := feishuMentionRe.ReplaceAllString(text, " ")
	cleaned = genericAtRe.ReplaceAllString(cleaned, " ")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return strings.TrimSpace(text)
	}
	return cleaned
}

func formatWorkspaceURL(baseURL, workspaceID string) string {
	wsID := strings.TrimSpace(workspaceID)
	if wsID == "" {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://agent.fde-studio.local"
	}
	return fmt.Sprintf("%s/workspaces/%s", base, wsID)
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
