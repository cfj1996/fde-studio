package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/agent-web/server/internal/automation"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/bizsession"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/brain"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/channels"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/httpapi"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/mcpclient"
	"github.com/cfj1996/fde-studio/agent-web/server/internal/store"
)

// Config holds runtime configuration for the agent-web server process.
type Config struct {
	ListenAddr    string
	HubBaseURL    string
	HubToken      string
	LLMBaseURL    string
	LLMAPIKey     string
	LLMModel      string
	StaticDir     string
	WebBaseURL    string
	SecureCookies bool
}

func loadConfigFromEnv() Config {
	return Config{
		ListenAddr:    envOrDefault("AGENT_WEB_ADDR", ":8092"),
		HubBaseURL:    envOrDefault("HUB_BASE_URL", envOrDefault("ENTERPRISE_HUB_URL", "http://127.0.0.1:8090")),
		HubToken:      envOrDefault("HUB_ACCESS_TOKEN", "dev-read-stage-token"),
		LLMBaseURL:    strings.TrimSpace(os.Getenv("LLM_BASE_URL")),
		LLMAPIKey:     strings.TrimSpace(os.Getenv("LLM_API_KEY")),
		LLMModel:      envOrDefault("LLM_MODEL", "gpt-4o-mini"),
		StaticDir:     strings.TrimSpace(os.Getenv("AGENT_WEB_STATIC_DIR")),
		WebBaseURL:    envOrDefault("AGENT_WEB_BASE_URL", "http://127.0.0.1:8092/agent"),
		SecureCookies: strings.EqualFold(strings.TrimSpace(os.Getenv("AGENT_WEB_SECURE_COOKIES")), "true"),
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func stripServicePrefix(next http.Handler, prefixes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range prefixes {
			if r.URL.Path == p || strings.HasPrefix(r.URL.Path, p+"/") {
				r2 := r.Clone(r.Context())
				trimmed := strings.TrimPrefix(r.URL.Path, p)
				if trimmed == "" {
					trimmed = "/"
				}
				r2.URL.Path = trimmed
				if r.URL.RawPath != "" {
					rawTrimmed := strings.TrimPrefix(r.URL.RawPath, p)
					if rawTrimmed == "" {
						rawTrimmed = "/"
					}
					r2.URL.RawPath = rawTrimmed
				}
				next.ServeHTTP(w, r2)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// App bundles all wired subsystems of the agent-web server.
type App struct {
	Store       store.Store
	MCPClient   mcpclient.Client
	Assistant   *brain.Assistant
	UserChecker *automation.StaticUserActiveChecker
	Scheduler   *automation.Scheduler
	Channels    *channels.Manager
	BizSession  *bizsession.Handler
	HTTPAPI     *httpapi.Server
}

// BuildApp wires store, mcpclient, brain, channels.Manager, automation.Scheduler, and httpapi.Server.
// All enterprise business calls route strictly through brain -> mcpclient -> Enterprise Hub /mcp.
func BuildApp(cfg Config, llm brain.LLMProvider) (*App, error) {
	st := store.NewInMemoryStore()

	mcpClient, err := mcpclient.NewHTTPClient(mcpclient.HTTPClientConfig{
		HubBaseURL: cfg.HubBaseURL,
		TokenExchanger: &mcpclient.StaticTokenExchanger{
			Token:  cfg.HubToken,
			Scopes: mcpclient.DefaultScopes(), // Strictly read/stage; never approve
		},
	})
	if err != nil {
		return nil, fmt.Errorf("init mcpclient: %w", err)
	}

	if llm == nil {
		if cfg.LLMBaseURL != "" {
			llm, err = brain.NewOpenAICompatProvider(brain.OpenAICompatConfig{
				BaseURL:      cfg.LLMBaseURL,
				APIKey:       cfg.LLMAPIKey,
				DefaultModel: cfg.LLMModel,
			})
			if err != nil {
				return nil, fmt.Errorf("init llm provider: %w", err)
			}
		} else {
			llm = newLocalFallbackLLM()
		}
	}

	asst, err := brain.NewAssistant(brain.AssistantConfig{
		Store: st,
		MCP:   mcpClient,
		LLM:   llm,
		Model: cfg.LLMModel,
	})
	if err != nil {
		return nil, fmt.Errorf("init assistant: %w", err)
	}

	chMgr := channels.NewManager(channels.ManagerConfig{
		Store:      st,
		Assistant:  asst,
		WebBaseURL: cfg.WebBaseURL,
	})

	checker := automation.NewStaticUserActiveChecker()
	sched, err := automation.NewScheduler(automation.SchedulerConfig{
		Store:         st,
		UserChecker:   checker,
		Runner:        &automation.BrainAutomationRunner{Assistant: asst},
		Notifier:      chMgr,
		AllowedScopes: mcpclient.DefaultScopes(),
	})
	if err != nil {
		return nil, fmt.Errorf("init automation scheduler: %w", err)
	}

	sessStore := httpapi.NewSessionStore(httpapi.DefaultSessionTTL, nil)
	bizHandler, err := buildBizSessionHandler(cfg, sessStore)
	if err != nil {
		return nil, err
	}

	apiServer, err := httpapi.NewServer(httpapi.ServerConfig{
		Store:         st,
		Assistant:     asst,
		Scheduler:     sched,
		Channels:      chMgr,
		BizSession:    bizHandler,
		Sessions:      sessStore,
		SecureCookies: cfg.SecureCookies,
		StaticDir:     cfg.StaticDir,
	})
	if err != nil {
		return nil, fmt.Errorf("init httpapi server: %w", err)
	}

	return &App{
		Store:       st,
		MCPClient:   mcpClient,
		Assistant:   asst,
		UserChecker: checker,
		Scheduler:   sched,
		Channels:    chMgr,
		BizSession:  bizHandler,
		HTTPAPI:     apiServer,
	}, nil
}

func buildBizSessionHandler(cfg Config, sessStore *httpapi.SessionStore) (*bizsession.Handler, error) {
	hubClient, err := bizsession.NewHubClient(bizsession.HubClientConfig{
		BaseURL:      cfg.HubBaseURL,
		DefaultToken: cfg.HubToken,
	})
	if err != nil {
		return nil, fmt.Errorf("init bizsession hub client: %w", err)
	}
	orch := bizsession.NewOrchestrator(hubClient, nil, nil)
	return bizsession.NewHandler(bizsession.HandlerConfig{
		Client:            hubClient,
		Orchestrator:      orch,
		SessionCookieName: httpapi.SessionCookieName,
		DefaultHubToken:   cfg.HubToken,
		SessionLookup: func(sid string) (*bizsession.CallerIdentity, bool) {
			u, ok := sessStore.Get(sid)
			if !ok {
				return nil, false
			}
			return &bizsession.CallerIdentity{
				UserID:      u.UserID,
				TenantID:    u.TenantID,
				DisplayName: u.DisplayName,
			}, true
		},
	}), nil
}

func newLocalFallbackLLM() brain.LLMProvider {
	return brain.NewMockLLMProviderFunc(func(_ context.Context, req brain.ChatRequest, onDelta func(brain.StreamDelta)) (*brain.ChatResponse, error) {
		userText := ""
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == string(store.RoleUser) {
				userText = req.Messages[i].Content
				break
			}
		}
		reply := "已收到请求（本地占位模型，配置 LLM_BASE_URL 可接入生产大模型）：" + userText
		if onDelta != nil {
			onDelta(brain.StreamDelta{Content: reply})
		}
		return &brain.ChatResponse{Content: reply, FinishReason: "stop"}, nil
	})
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

func main() {
	cfg := loadConfigFromEnv()
	app, err := BuildApp(cfg, nil)
	if err != nil {
		log.Fatalf("agent-web startup failed: %v", err)
	}

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	registerEnvIMChannels(rootCtx, app.Channels)
	if err := app.Channels.StartAll(rootCtx); err != nil {
		log.Printf("agent-web: warning starting IM long-connection drivers: %v", err)
	}

	go app.Scheduler.Start(rootCtx)

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           stripServicePrefix(app.HTTPAPI, "/agent/api", "/agent"),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("agent-web listening on %s (Enterprise Hub: %s)", cfg.ListenAddr, cfg.HubBaseURL)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-rootCtx.Done():
		log.Printf("agent-web shutting down gracefully...")
	case serveErr := <-errCh:
		if serveErr != nil {
			log.Fatalf("agent-web HTTP server error: %v", serveErr)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("agent-web HTTP shutdown error: %v", err)
	}
	if err := app.Channels.StopAll(); err != nil {
		log.Printf("agent-web IM channels shutdown error: %v", err)
	}
	log.Printf("agent-web stopped cleanly")
}
