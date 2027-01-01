package channels

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func (m *Manager) startLeaderHeartbeat(parentCtx context.Context, md *managedDriver, lockKey string, ttl time.Duration) {
	interval := ttl / 3
	if interval < 20*time.Millisecond {
		interval = 20 * time.Millisecond
	}
	hbCtx, cancel := context.WithCancel(parentCtx)
	m.mu.Lock()
	if prev := m.leaderCancel[md.channelID]; prev != nil {
		prev()
	}
	m.leaderCancel[md.channelID] = cancel
	m.mu.Unlock()

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				won, err := m.leaderLock(hbCtx, lockKey, ttl)
				if err != nil || !won {
					_ = md.driver.Stop()
					return
				}
			}
		}
	}()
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
