package channels

import (
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func (m *Manager) defaultDriverFactory(cfg *store.IMChannelConfig) (LongConnDriver, error) {
	if err := ValidateLongConnChannelType(cfg.ChannelType); err != nil {
		return nil, err
	}
	streaming := boolOption(cfg.Options, "streaming_enabled", true)
	switch cfg.ChannelType {
	case store.IMChannelWeComWS:
		botID := strings.TrimSpace(cfg.BotID)
		if botID == "" {
			botID = strings.TrimSpace(cfg.AppID)
		}
		return NewWeComWSDriver(WeComWSConfig{
			ChannelID:        cfg.ID,
			BotID:            botID,
			Secret:           strings.TrimSpace(cfg.SecretRef),
			WSEndpoint:       strings.TrimSpace(cfg.WSEndpoint),
			WebBaseURL:       m.webBaseURL,
			Assistant:        m.assistant,
			BizBridge:        m.bizBridge,
			StreamingEnabled: &streaming,
			Now:              m.now,
		})
	case store.IMChannelDingTalkStream:
		return NewDingTalkStreamDriver(DingTalkStreamConfig{
			ChannelID:         cfg.ID,
			ClientID:          strings.TrimSpace(cfg.AppID),
			ClientSecret:      strings.TrimSpace(cfg.SecretRef),
			OpenConnectionURL: strings.TrimSpace(cfg.WSEndpoint),
			CardUpdateURL:     stringOption(cfg.Options, "card_update_url"),
			ProactiveSendURL:  stringOption(cfg.Options, "proactive_send_url"),
			WebBaseURL:        m.webBaseURL,
			Assistant:         m.assistant,
			BizBridge:         m.bizBridge,
			HTTPClient:        m.httpClient,
			StreamingEnabled:  &streaming,
			Now:               m.now,
		})
	case store.IMChannelFeishuWS:
		return NewFeishuWSDriver(FeishuWSConfig{
			ChannelID:        cfg.ID,
			AppID:            strings.TrimSpace(cfg.AppID),
			AppSecret:        strings.TrimSpace(cfg.SecretRef),
			APIBaseURL:       stringOption(cfg.Options, "api_base_url"),
			EndpointURL:      strings.TrimSpace(cfg.WSEndpoint),
			WebBaseURL:       m.webBaseURL,
			Assistant:        m.assistant,
			BizBridge:        m.bizBridge,
			HTTPClient:       m.httpClient,
			StreamingEnabled: &streaming,
			Now:              m.now,
		})
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedChannelType, cfg.ChannelType)
	}
}

func boolOption(opts map[string]any, key string, fallback bool) bool {
	if opts == nil {
		return fallback
	}
	if v, ok := opts[key].(bool); ok {
		return v
	}
	return fallback
}

func stringOption(opts map[string]any, key string) string {
	if opts == nil {
		return ""
	}
	if v, ok := opts[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}
