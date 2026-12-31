package channels

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

const maxIMSessionBindings = 4096

// LeaseLocker acquires/releases distributed leader leases so only one replica owns each IM WS connection.
type LeaseLocker interface {
	AcquireKey(ctx context.Context, key string, ttlMinutes int64) (bool, error)
}

// InboundBizRequest represents a user message arriving from a two-way IM long-connection channel.
type InboundBizRequest struct {
	ChannelType store.IMChannelType
	UserID      string
	PackID      string
	Text        string
}

// InboundBizReply is the formatted IM response plus v2 BizSession ID and /h5/ deep-link.
type InboundBizReply struct {
	SessionID string
	PackID    string
	H5URL     string
	Text      string
	State     *bizsession.BizSessionState
}

// BizBridgeConfig wires two-way IM channels directly into v2 bizsession.Orchestrator + /h5/ deep-links.
type BizBridgeConfig struct {
	Orchestrator  *bizsession.Orchestrator
	Client        bizsession.RuntimeClient
	BindingStore  IMUserBindingStore
	H5BaseURL     string
	DefaultPackID string
	ResolveCaller func(ctx context.Context, imUserID string) (*bizsession.CallerIdentity, error)
}

// BizBridge routes IM messages into persistent v2 BizPack sessions (degraded conversational mode + /h5/ handoff).
type BizBridge struct {
	orch          *bizsession.Orchestrator
	client        bizsession.RuntimeClient
	bindingStore  IMUserBindingStore
	h5BaseURL     string
	defaultPackID string
	resolveCaller func(ctx context.Context, imUserID string) (*bizsession.CallerIdentity, error)

	mu       sync.RWMutex
	bindings map[string]string // "<channel>:<userID>" -> biz_session_id
}

// NewBizBridge creates an IM-to-BizPack bridge. Returns nil when Orchestrator is nil.
func NewBizBridge(cfg BizBridgeConfig) *BizBridge {
	if cfg.Orchestrator == nil {
		return nil
	}
	h5 := strings.TrimRight(strings.TrimSpace(cfg.H5BaseURL), "/")
	if h5 == "" {
		h5 = "/h5"
	}
	return &BizBridge{
		orch:          cfg.Orchestrator,
		client:        cfg.Client,
		bindingStore:  cfg.BindingStore,
		h5BaseURL:     h5,
		defaultPackID: strings.TrimSpace(cfg.DefaultPackID),
		resolveCaller: cfg.ResolveCaller,
		bindings:      make(map[string]string),
	}
}

// BuildH5SessionURL constructs the canonical Hosted H5 deep-link for a v2 BizPack session.
func (b *BizBridge) BuildH5SessionURL(sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return b.h5BaseURL + "/"
	}
	return fmt.Sprintf("%s/?session_id=%s", b.h5BaseURL, url.QueryEscape(sid))
}

// BuildH5BindURL constructs the Hosted H5 deep-link guiding an unbound IM user to log in and bind their account.
func (b *BizBridge) BuildH5BindURL(channelType store.IMChannelType, externalUserID string) string {
	return fmt.Sprintf("%s/?bind_im_channel=%s&bind_im_user=%s",
		b.h5BaseURL,
		url.QueryEscape(strings.TrimSpace(string(channelType))),
		url.QueryEscape(strings.TrimSpace(externalUserID)),
	)
}

// HandleInbound routes an IM message into the user's active v2 BizPack session, auto-creating
// a degraded-mode session if needed, and returns a formatted IM reply with /h5/?session_id=... handoff.
func (b *BizBridge) HandleInbound(ctx context.Context, req InboundBizRequest) (*InboundBizReply, error) {
	if b == nil || b.orch == nil {
		return nil, fmt.Errorf("%w: BizBridge orchestrator unavailable", ErrInvalidChannelConfig)
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, fmt.Errorf("%w: inbound text is required", ErrInvalidChannelConfig)
	}
	userID := strings.TrimSpace(req.UserID)
	if userID == "" {
		userID = "im_user"
	}

	caller, err := b.lookupCaller(ctx, req.ChannelType, userID)
	if err != nil {
		if errors.Is(err, bizsession.ErrUnauthorized) {
			bindURL := b.BuildH5BindURL(req.ChannelType, userID)
			return &InboundBizReply{
				H5URL: bindURL,
				Text:  fmt.Sprintf("🔗 您的 IM 账号尚未绑定 FDE 员工身份，请先打开链接登录并完成绑定：\n%s", bindURL),
			}, nil
		}
		return nil, err
	}

	bindKey := string(req.ChannelType) + ":" + caller.UserID
	if switchedPack, isCmd := parsePackSwitchCommand(text); isCmd {
		b.clearBinding(bindKey)
		if switchedPack == "" {
			return &InboundBizReply{
				Text: "已重置当前业务会话，请直接发送新的业务需求。",
			}, nil
		}
		st, err := b.orch.CreateSession(ctx, *caller, switchedPack, true)
		if err != nil {
			return nil, err
		}
		b.setBinding(bindKey, st.SessionID)
		h5URL := b.BuildH5SessionURL(st.SessionID)
		return &InboundBizReply{
			SessionID: st.SessionID,
			PackID:    st.PackID,
			H5URL:     h5URL,
			Text:      formatIMBizReply(st, h5URL),
			State:     st,
		}, nil
	}

	sid := b.getBinding(bindKey)
	var st *bizsession.BizSessionState
	if sid != "" {
		st, err = b.orch.HandleMessage(ctx, *caller, sid, bizsession.SendMessageRequest{Content: text})
		if err != nil {
			// Session expired or not found -> recreate cleanly below
			sid = ""
		}
	}
	if sid == "" {
		packID, pErr := b.resolvePackID(ctx, caller.HubToken, req.PackID)
		if pErr != nil {
			return nil, pErr
		}
		created, cErr := b.orch.CreateSession(ctx, *caller, packID, true)
		if cErr != nil {
			return nil, cErr
		}
		b.setBinding(bindKey, created.SessionID)
		if created.OAuthRequired {
			st = created
		} else {
			st, err = b.orch.HandleMessage(ctx, *caller, created.SessionID, bizsession.SendMessageRequest{Content: text})
			if err != nil {
				return nil, err
			}
		}
	}

	h5URL := b.BuildH5SessionURL(st.SessionID)
	return &InboundBizReply{
		SessionID: st.SessionID,
		PackID:    st.PackID,
		H5URL:     h5URL,
		Text:      formatIMBizReply(st, h5URL),
		State:     st,
	}, nil
}

func (b *BizBridge) lookupCaller(ctx context.Context, channelType store.IMChannelType, externalUserID string) (*bizsession.CallerIdentity, error) {
	resolvedUserID := externalUserID
	var bound *IMUserBinding
	if b.bindingStore != nil && channelType != "" {
		binding, found, err := b.bindingStore.GetBinding(ctx, channelType, externalUserID)
		if err != nil {
			return nil, err
		}
		if found && binding != nil && strings.TrimSpace(binding.FDEUserID) != "" {
			bound = binding
			resolvedUserID = strings.TrimSpace(binding.FDEUserID)
		}
	}
	if b.resolveCaller != nil {
		c, err := b.resolveCaller(ctx, resolvedUserID)
		if err != nil {
			return nil, err
		}
		if c != nil && strings.TrimSpace(c.UserID) != "" {
			cp := *c
			if bound != nil {
				cp.UserID = resolvedUserID
				if strings.TrimSpace(bound.TenantID) != "" && (strings.TrimSpace(cp.TenantID) == "" || strings.TrimSpace(cp.TenantID) == "default") {
					cp.TenantID = strings.TrimSpace(bound.TenantID)
				}
				if strings.TrimSpace(bound.DisplayName) != "" && strings.TrimSpace(cp.DisplayName) == "" {
					cp.DisplayName = strings.TrimSpace(bound.DisplayName)
				}
			}
			return &cp, nil
		}
	}
	if bound != nil {
		tenantID := strings.TrimSpace(bound.TenantID)
		if tenantID == "" {
			tenantID = "default"
		}
		return &bizsession.CallerIdentity{
			UserID:      resolvedUserID,
			TenantID:    tenantID,
			DisplayName: strings.TrimSpace(bound.DisplayName),
		}, nil
	}
	return &bizsession.CallerIdentity{UserID: externalUserID, TenantID: "default"}, nil
}

func (b *BizBridge) resolvePackID(ctx context.Context, hubToken, explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		return p, nil
	}
	if b.defaultPackID != "" {
		return b.defaultPackID, nil
	}
	if lister, ok := b.client.(bizsession.PackLister); ok && lister != nil {
		packs, err := lister.ListPacks(ctx, hubToken)
		if err == nil && len(packs) > 0 && strings.TrimSpace(packs[0].PackID) != "" {
			return strings.TrimSpace(packs[0].PackID), nil
		}
	}
	return "", fmt.Errorf("%w: no active BizPack available for IM session", ErrInvalidChannelConfig)
}

func (b *BizBridge) getBinding(key string) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.bindings[key]
}

func (b *BizBridge) setBinding(key, sid string) {
	b.mu.Lock()
	if len(b.bindings) >= maxIMSessionBindings {
		for k := range b.bindings {
			delete(b.bindings, k)
			if len(b.bindings) < maxIMSessionBindings/2 {
				break
			}
		}
	}
	b.bindings[key] = sid
	b.mu.Unlock()
}

func (b *BizBridge) clearBinding(key string) {
	b.mu.Lock()
	delete(b.bindings, key)
	b.mu.Unlock()
}

func parsePackSwitchCommand(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	switch {
	case trimmed == "/reset" || trimmed == "重置会话":
		return "", true
	case strings.HasPrefix(trimmed, "/pack "):
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "/pack ")), true
	case strings.HasPrefix(trimmed, "切换业务包"):
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "切换业务包")), true
	default:
		return "", false
	}
}

func formatIMBizReply(st *bizsession.BizSessionState, h5URL string) string {
	if st == nil {
		return "处理完成。"
	}
	var lines []string
	var lastMsg *bizsession.BizSessionMessage
	for i := len(st.Messages) - 1; i >= 0; i-- {
		if st.Messages[i].Role == bizsession.RoleAssistant {
			lastMsg = &st.Messages[i]
			break
		}
	}
	if lastMsg != nil && strings.TrimSpace(lastMsg.Content) != "" {
		lines = append(lines, strings.TrimSpace(lastMsg.Content))
	}
	if lastMsg != nil && lastMsg.Kind == bizsession.KindDisambiguate && len(lastMsg.Candidates) > 0 {
		for i, c := range lastMsg.Candidates {
			lines = append(lines, fmt.Sprintf("%d. %s（%s）", i+1, c.Label, c.ID))
		}
	}
	if lastMsg != nil && lastMsg.Kind == bizsession.KindConfirmDiff && lastMsg.Confirm != nil {
		for _, row := range lastMsg.Confirm.Rows {
			lines = append(lines, fmt.Sprintf("- %s：%s → %s", row.Label, row.Before, row.After))
		}
		lines = append(lines, "⚠️ 为保障业务安全，IM 文字回复不会执行写入，请打开链接核对并点击 [确认保存]："+h5URL)
		return strings.Join(lines, "\n")
	}
	if st.OAuthRequired {
		lines = append(lines, "🔐 请点击链接完成业务平台 OAuth 授权："+h5URL)
		return strings.Join(lines, "\n")
	}
	if strings.TrimSpace(st.ActiveDraftID) != "" {
		lines = append(lines, "📝 可直接回复补充字段，或打开可视化表单填写："+h5URL)
		return strings.Join(lines, "\n")
	}
	if len(lines) == 0 {
		lines = append(lines, "已处理请求。")
	}
	lines = append(lines, "🔗 查看详情："+h5URL)
	return strings.Join(lines, "\n")
}
