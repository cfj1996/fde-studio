package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"log"
	"os"
	"strings"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

func deriveIMBindSecret(cfg Config) []byte {
	if raw := strings.TrimSpace(os.Getenv("AGENT_IM_BIND_SECRET")); raw != "" {
		sum := sha256.Sum256([]byte("fde:im_bind:" + raw))
		return sum[:]
	}
	if kek := strings.TrimSpace(cfg.SessionKEKBase64); kek != "" {
		if decoded, err := base64.StdEncoding.DecodeString(kek); err == nil && len(decoded) >= 16 {
			sum := sha256.Sum256(append([]byte("fde:im_bind:"), decoded...))
			return sum[:]
		}
	}
	return nil
}

func registerEnvIMChannels(ctx context.Context, mgr *channels.Manager) {
	if botID, secret := strings.TrimSpace(os.Getenv("WECOM_BOT_ID")), strings.TrimSpace(os.Getenv("WECOM_BOT_SECRET")); botID != "" && secret != "" {
		_, _, err := mgr.UpsertChannel(ctx, &store.IMChannelConfig{
			ID:          "wecom_ws_env",
			ChannelType: store.IMChannelWeComWS,
			Name:        "WeCom Smart Bot (WS)",
			Enabled:     true,
			AppID:       botID,
			BotID:       botID,
			SecretRef:   secret,
			WSEndpoint:  strings.TrimSpace(os.Getenv("WECOM_WS_ENDPOINT")),
		})
		if err != nil {
			log.Printf("agent-web: failed to register wecom_ws from env: %v", err)
		}
	}
	if cid, csec := strings.TrimSpace(os.Getenv("DINGTALK_CLIENT_ID")), strings.TrimSpace(os.Getenv("DINGTALK_CLIENT_SECRET")); cid != "" && csec != "" {
		_, _, err := mgr.UpsertChannel(ctx, &store.IMChannelConfig{
			ID:          "dingtalk_stream_env",
			ChannelType: store.IMChannelDingTalkStream,
			Name:        "DingTalk Stream Bot",
			Enabled:     true,
			AppID:       cid,
			SecretRef:   csec,
			WSEndpoint:  strings.TrimSpace(os.Getenv("DINGTALK_OPEN_CONN_URL")),
		})
		if err != nil {
			log.Printf("agent-web: failed to register dingtalk_stream from env: %v", err)
		}
	}
	if appID, appSec := strings.TrimSpace(os.Getenv("FEISHU_APP_ID")), strings.TrimSpace(os.Getenv("FEISHU_APP_SECRET")); appID != "" && appSec != "" {
		_, _, err := mgr.UpsertChannel(ctx, &store.IMChannelConfig{
			ID:          "feishu_ws_env",
			ChannelType: store.IMChannelFeishuWS,
			Name:        "Feishu Official WS Bot",
			Enabled:     true,
			AppID:       appID,
			SecretRef:   appSec,
			WSEndpoint:  strings.TrimSpace(os.Getenv("FEISHU_WS_ENDPOINT")),
		})
		if err != nil {
			log.Printf("agent-web: failed to register feishu_ws from env: %v", err)
		}
	}
}
