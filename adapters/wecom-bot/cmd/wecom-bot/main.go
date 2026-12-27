package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/bot"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/mcpclient"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/multimodal"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/wecomapi"
)

// AppConfig holds runtime configuration loaded from environment variables.
type AppConfig struct {
	ListenAddr            string
	WeComBaseURL          string
	WeComCorpID           string
	WeComCorpSecret       string
	WeComAgentID          int64
	WeComCallbackToken    string
	WeComEncodingAESKey   string
	HubBaseURL            string
	HubMCPEndpoint        string
	HubTokenEndpoint      string
	HubOAuthClientID      string
	HubOAuthClientSecret  string
	HubTokenExchangeMode  string
	HubH5SigningSecret    string
	HubApprovalHMACSecret string
	ASREndpoint           string
	ASRAPIKey             string
	VisionEndpoint        string
	VisionAPIKey          string
	UploadImageToR2       bool
	DefaultTool           string
	DefaultNamespace      string
	OAuthCallbackURL      string
	Workers               int
	QueueSize             int
}

// LoadConfigFromEnv reads configuration from environment variables with safe dev defaults.
func LoadConfigFromEnv() AppConfig {
	hubBase := envOrDefault("HUB_BASE_URL", "http://127.0.0.1:8080")
	return AppConfig{
		ListenAddr:            envOrDefault("WECOM_BOT_LISTEN_ADDR", ":8090"),
		WeComBaseURL:          envOrDefault("WECOM_API_BASE_URL", "https://qyapi.weixin.qq.com"),
		WeComCorpID:           envOrDefault("WECOM_CORP_ID", "dev-corp-id"),
		WeComCorpSecret:       envOrDefault("WECOM_CORP_SECRET", "dev-corp-secret"),
		WeComAgentID:          envInt64("WECOM_AGENT_ID", 1000001),
		WeComCallbackToken:    envOrDefault("WECOM_CALLBACK_TOKEN", "dev-callback-token"),
		WeComEncodingAESKey:   os.Getenv("WECOM_ENCODING_AES_KEY"),
		HubBaseURL:            hubBase,
		HubMCPEndpoint:        envOrDefault("HUB_MCP_ENDPOINT", strings.TrimRight(hubBase, "/")+"/mcp"),
		HubTokenEndpoint:      envOrDefault("HUB_TOKEN_ENDPOINT", strings.TrimRight(hubBase, "/")+"/oauth/token"),
		HubOAuthClientID:      envOrDefault("HUB_OAUTH_CLIENT_ID", "wecom-bot-adapter"),
		HubOAuthClientSecret:  os.Getenv("HUB_OAUTH_CLIENT_SECRET"),
		HubTokenExchangeMode:  envOrDefault("HUB_TOKEN_EXCHANGE_MODE", "trusted_userid"),
		HubH5SigningSecret:    envOrDefault("HUB_H5_SIGNING_SECRET", "dev-h5-signing-secret"),
		HubApprovalHMACSecret: envOrDefault("HUB_APPROVAL_HMAC_SECRET", "dev-approval-bridge-secret"),
		ASREndpoint:           os.Getenv("MULTIMODAL_ASR_ENDPOINT"),
		ASRAPIKey:             os.Getenv("MULTIMODAL_ASR_API_KEY"),
		VisionEndpoint:        os.Getenv("MULTIMODAL_VISION_ENDPOINT"),
		VisionAPIKey:          os.Getenv("MULTIMODAL_VISION_API_KEY"),
		UploadImageToR2:       envBool("UPLOAD_IMAGE_TO_R2", true),
		DefaultTool:           envOrDefault("HUB_DEFAULT_TOOL", "hub.discover_domain"),
		DefaultNamespace:      envOrDefault("HUB_DEFAULT_NAMESPACE", "default"),
		OAuthCallbackURL:      os.Getenv("WECOM_OAUTH_CALLBACK_URL"),
		Workers:               int(envInt64("CALLBACK_WORKERS", 8)),
		QueueSize:             int(envInt64("CALLBACK_QUEUE_SIZE", 256)),
	}
}

// App bundles the HTTP mux and graceful shutdown handle for the standalone WeCom adapter.
type App struct {
	Handler  http.Handler
	Callback *callback.Server
}

// BuildApp constructs all standalone WeCom adapter components and registers HTTP routes.
func BuildApp(cfg AppConfig, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}

	wecomClient, err := wecomapi.NewClient(wecomapi.ClientConfig{
		BaseURL:    cfg.WeComBaseURL,
		CorpID:     cfg.WeComCorpID,
		CorpSecret: cfg.WeComCorpSecret,
		AgentID:    cfg.WeComAgentID,
	})
	if err != nil {
		return nil, err
	}

	signer, err := wecomapi.NewHostedURLSigner(cfg.HubBaseURL, cfg.HubH5SigningSecret, 15*time.Minute)
	if err != nil {
		return nil, err
	}

	tokens, err := mcpclient.NewTokenExchanger(mcpclient.TokenExchangeConfig{
		TokenEndpoint: cfg.HubTokenEndpoint,
		ClientID:      cfg.HubOAuthClientID,
		ClientSecret:  cfg.HubOAuthClientSecret,
		Audience:      cfg.HubMCPEndpoint,
		Scopes:        []string{"read", "stage"}, // Strictly capped to read/stage (spec §6.5).
		Mode:          cfg.HubTokenExchangeMode,
	})
	if err != nil {
		return nil, err
	}

	mcpCli, err := mcpclient.NewClient(mcpclient.ClientConfig{
		HubMCPEndpoint: cfg.HubMCPEndpoint,
		ClientTier:     mcpclient.DefaultClientTier,
		Tokens:         tokens,
	})
	if err != nil {
		return nil, err
	}

	fetcher := multimodal.NewWeComMediaFetcher(cfg.WeComBaseURL, wecomClient.GetAccessToken, nil)
	var asr multimodal.ASRProvider
	if cfg.ASREndpoint != "" {
		asr = &multimodal.HTTPASRProvider{Endpoint: cfg.ASREndpoint, APIKey: cfg.ASRAPIKey}
	}
	var vision multimodal.VisionExtractor
	if cfg.VisionEndpoint != "" {
		vision = &multimodal.HTTPVisionExtractor{Endpoint: cfg.VisionEndpoint, APIKey: cfg.VisionAPIKey}
	}
	var uploader multimodal.AssetUploader
	if cfg.UploadImageToR2 {
		uploader = multimodal.NewHubR2Uploader(cfg.HubBaseURL, nil)
	}
	prep := multimodal.NewPreprocessor(fetcher, asr, vision, uploader)

	approvalBridge, err := wecomapi.NewApprovalBridge(cfg.HubBaseURL, cfg.HubApprovalHMACSecret, nil, nil)
	if err != nil {
		return nil, err
	}

	orch := bot.NewOrchestrator(bot.Config{
		DefaultTool:      cfg.DefaultTool,
		DefaultNamespace: cfg.DefaultNamespace,
		UploadImageToR2:  cfg.UploadImageToR2,
		CorpID:           cfg.WeComCorpID,
		AgentID:          cfg.WeComAgentID,
		OAuthCallbackURL: cfg.OAuthCallbackURL,
		Logger:           logger,
	}, prep, mcpCli, tokens, wecomClient, signer, approvalBridge)

	cbServer, err := callback.NewServer(callback.Config{
		Token:          cfg.WeComCallbackToken,
		EncodingAESKey: cfg.WeComEncodingAESKey,
		CorpID:         cfg.WeComCorpID,
		Workers:        cfg.Workers,
		QueueSize:      cfg.QueueSize,
		Logger:         logger,
	}, orch.HandleEvent)
	if err != nil {
		return nil, err
	}

	silentLogin := &wecomapi.SilentLoginHandler{
		Resolver: wecomClient,
		Lookup:   &wecomapi.HubWorkspaceLookup{HubBaseURL: cfg.HubBaseURL},
		Signer:   signer,
	}

	mux := http.NewServeMux()
	mux.Handle("/wecom/callback", cbServer)
	mux.Handle("/wecom/oauth2/callback", silentLogin)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":         "ok",
			"component":      "wecom-bot-adapter",
			"client_tier":    mcpclient.DefaultClientTier,
			"callback_stats": cbServer.Stats(),
		})
	})

	return &App{
		Handler:  mux,
		Callback: cbServer,
	}, nil
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := LoadConfigFromEnv()

	app, err := BuildApp(cfg, logger)
	if err != nil {
		logger.Error("failed to initialize wecom-bot adapter", "error", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           app.Handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("wecom-bot standalone adapter listening",
			"addr", cfg.ListenAddr,
			"hub_mcp_endpoint", cfg.HubMCPEndpoint,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down wecom-bot adapter")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	_ = app.Callback.Shutdown(shutdownCtx)
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
