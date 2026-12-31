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
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config holds runtime configuration for the agent-web server process.
type Config struct {
	Env              string // "dev" | "test" | "staging" | "prod"
	ListenAddr       string
	DatabaseURL      string
	SessionKEKBase64 string
	HubBaseURL       string
	HubToken         string
	LLMBaseURL       string
	LLMAPIKey        string
	LLMModel         string
	StaticDir        string
	WebBaseURL       string
	H5BaseURL        string
	DefaultBizPackID string
	SecureCookies    bool
}

func loadConfigFromEnv() Config {
	env := envOrDefault("AGENT_ENV", "dev")
	defaultToken := devFallbackHubToken
	if isProductionEnv(env) {
		defaultToken = ""
	}
	return Config{
		Env:              env,
		ListenAddr:       envOrDefault("AGENT_WEB_ADDR", ":8092"),
		DatabaseURL:      strings.TrimSpace(os.Getenv("AGENT_DATABASE_URL")),
		SessionKEKBase64: strings.TrimSpace(os.Getenv("AGENT_SESSION_KEK_BASE64")),
		HubBaseURL:       envOrDefault("HUB_BASE_URL", envOrDefault("ENTERPRISE_HUB_URL", "http://127.0.0.1:8090")),
		HubToken:         envOrDefault("HUB_ACCESS_TOKEN", defaultToken),
		LLMBaseURL:       strings.TrimSpace(os.Getenv("LLM_BASE_URL")),
		LLMAPIKey:        strings.TrimSpace(os.Getenv("LLM_API_KEY")),
		LLMModel:         envOrDefault("LLM_MODEL", "gpt-4o-mini"),
		StaticDir:        strings.TrimSpace(os.Getenv("AGENT_WEB_STATIC_DIR")),
		WebBaseURL:       envOrDefault("AGENT_WEB_BASE_URL", "http://127.0.0.1:8092/agent"),
		H5BaseURL:        envOrDefault("H5_BASE_URL", "http://127.0.0.1:5178/h5"),
		DefaultBizPackID: strings.TrimSpace(os.Getenv("DEFAULT_BIZ_PACK_ID")),
		SecureCookies:    strings.EqualFold(strings.TrimSpace(os.Getenv("AGENT_WEB_SECURE_COOKIES")), "true"),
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
	PGPool      *pgxpool.Pool
	MCPClient   mcpclient.Client
	Assistant   *brain.Assistant
	UserChecker *automation.StaticUserActiveChecker
	Scheduler   *automation.Scheduler
	Channels    *channels.Manager
	BizSession  *bizsession.Handler
	HTTPAPI     *httpapi.Server
}

// Close releases background database connections held by App.
func (a *App) Close() {
	if a != nil && a.PGPool != nil {
		a.PGPool.Close()
	}
}

func initPersistence(cfg Config) (store.Store, *pgxpool.Pool, httpapi.SessionBackend, bizsession.SessionRepo, *automation.PostgresLockStore, error) {
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return store.NewInMemoryStore(), nil, nil, nil, nil, nil
	}
	var tokenCipher *httpapi.TokenCipher
	if strings.TrimSpace(cfg.SessionKEKBase64) != "" {
		var err error
		tokenCipher, err = httpapi.NewTokenCipherFromBase64(cfg.SessionKEKBase64)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("init session token cipher: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := store.OpenPostgresPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("init postgres pool: %w", err)
	}
	pgStore, err := store.NewPostgresStore(pool, nil)
	if err != nil {
		pool.Close()
		return nil, nil, nil, nil, nil, fmt.Errorf("init postgres store: %w", err)
	}
	if err := pgStore.EnsureSchema(ctx); err != nil {
		pool.Close()
		return nil, nil, nil, nil, nil, fmt.Errorf("ensure agent_db schema: %w", err)
	}
	sessBackend := httpapi.NewPostgresSessionStoreWithCipher(pool, tokenCipher)
	lockStore := automation.NewPostgresLockStore(pool, "", nil)
	return pgStore, pool, sessBackend, bizsession.NewPostgresSessionRepo(pool), lockStore, nil
}

// BuildApp wires store, mcpclient, brain, channels.Manager, automation.Scheduler, bizsession, and httpapi.Server.
func BuildApp(cfg Config, llm brain.LLMProvider) (*App, error) {
	if err := ValidateStartupConfig(cfg); err != nil {
		return nil, err
	}
	st, pgPool, sessBackend, bizRepo, pgLocks, err := initPersistence(cfg)
	if err != nil {
		return nil, err
	}
	closeOnErr := func(e error) (*App, error) {
		if pgPool != nil {
			pgPool.Close()
		}
		return nil, e
	}

	mcpClient, err := mcpclient.NewHTTPClient(mcpclient.HTTPClientConfig{
		HubBaseURL: cfg.HubBaseURL,
		TokenExchanger: &mcpclient.StaticTokenExchanger{
			Token:  cfg.HubToken,
			Scopes: mcpclient.DefaultScopes(), // Strictly read/stage; never approve
		},
	})
	if err != nil {
		return closeOnErr(fmt.Errorf("init mcpclient: %w", err))
	}

	if llm == nil {
		if cfg.LLMBaseURL != "" {
			llm, err = brain.NewOpenAICompatProvider(brain.OpenAICompatConfig{
				BaseURL:      cfg.LLMBaseURL,
				APIKey:       cfg.LLMAPIKey,
				DefaultModel: cfg.LLMModel,
			})
			if err != nil {
				return closeOnErr(fmt.Errorf("init llm provider: %w", err))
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
		return closeOnErr(fmt.Errorf("init assistant: %w", err))
	}

	hubAuth := httpapi.NewHubAuthClient(cfg.HubBaseURL, nil)
	sessStore := httpapi.NewSessionStoreWithBackend(httpapi.DefaultSessionTTL, nil, sessBackend)
	bizHandler, bizOrch, bizHubClient, err := buildBizSessionHandler(cfg, sessStore, hubAuth, bizRepo, llm)
	if err != nil {
		return closeOnErr(err)
	}

	var leaderLock func(ctx context.Context, key string, ttl time.Duration) (bool, error)
	var autoLocks automation.AutomationLockStore
	if pgLocks != nil {
		autoLocks = pgLocks
		leaderLock = pgLocks.AcquireKey
	}

	var imBindings channels.IMUserBindingStore
	if pgPool != nil {
		imBindings = channels.NewPostgresIMUserBindingStore(pgPool)
	} else {
		imBindings = channels.NewMemoryIMUserBindingStore()
	}

	resolveCaller := func(_ context.Context, userID string) (*bizsession.CallerIdentity, error) {
		if u, ok := sessStore.FindLatestByUser(userID); ok {
			return &bizsession.CallerIdentity{
				UserID: u.UserID, TenantID: u.TenantID, DisplayName: u.DisplayName, HubToken: u.HubToken,
			}, nil
		}
		if isProductionEnv(cfg.Env) {
			return nil, bizsession.ErrUnauthorized
		}
		return &bizsession.CallerIdentity{UserID: userID, TenantID: "default", HubToken: cfg.HubToken}, nil
	}

	bizBridge := channels.NewBizBridge(channels.BizBridgeConfig{
		Orchestrator:  bizOrch,
		Client:        bizHubClient,
		BindingStore:  imBindings,
		H5BaseURL:     cfg.H5BaseURL,
		DefaultPackID: cfg.DefaultBizPackID,
		ResolveCaller: resolveCaller,
	})

	chMgr := channels.NewManager(channels.ManagerConfig{
		Store:      st,
		Assistant:  asst,
		BizBridge:  bizBridge,
		LeaderLock: leaderLock,
		WebBaseURL: cfg.WebBaseURL,
		H5BaseURL:  cfg.H5BaseURL,
	})

	checker := automation.NewStaticUserActiveChecker()
	sched, err := automation.NewScheduler(automation.SchedulerConfig{
		Store:       st,
		Locks:       autoLocks,
		UserChecker: checker,
		Runner: &automation.BizAutomationRunner{
			Orchestrator:  bizOrch,
			Client:        bizHubClient,
			H5BaseURL:     cfg.H5BaseURL,
			ResolveCaller: resolveCaller,
			Fallback:      &automation.BrainAutomationRunner{Assistant: asst},
		},
		Notifier:      chMgr,
		AllowedScopes: mcpclient.DefaultScopes(),
	})
	if err != nil {
		return closeOnErr(fmt.Errorf("init automation scheduler: %w", err))
	}

	apiServer, err := httpapi.NewServer(httpapi.ServerConfig{
		Store:           st,
		Assistant:       asst,
		Scheduler:       sched,
		Channels:        chMgr,
		IMBindings:      imBindings,
		BizSession:      bizHandler,
		Sessions:        sessStore,
		HubAuth:         hubAuth,
		SecureCookies:   cfg.SecureCookies,
		DisableDevLogin: isProductionEnv(cfg.Env),
		StaticDir:       cfg.StaticDir,
	})
	if err != nil {
		return closeOnErr(fmt.Errorf("init httpapi server: %w", err))
	}

	return &App{
		Store:       st,
		PGPool:      pgPool,
		MCPClient:   mcpClient,
		Assistant:   asst,
		UserChecker: checker,
		Scheduler:   sched,
		Channels:    chMgr,
		BizSession:  bizHandler,
		HTTPAPI:     apiServer,
	}, nil
}

type brainChatCompleter struct {
	llm   brain.LLMProvider
	model string
}

func (b *brainChatCompleter) CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	temp := 0.0
	resp, err := b.llm.StreamChat(ctx, brain.ChatRequest{
		Model: b.model,
		Messages: []brain.ChatMessage{
			{Role: string(store.RoleSystem), Content: systemPrompt},
			{Role: string(store.RoleUser), Content: userPrompt},
		},
		Temperature: &temp,
		MaxTokens:   512,
	}, nil)
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

func buildBizSessionHandler(
	cfg Config,
	sessStore *httpapi.SessionStore,
	hubAuth *httpapi.HubAuthClient,
	repo bizsession.SessionRepo,
	llm brain.LLMProvider,
) (*bizsession.Handler, *bizsession.Orchestrator, bizsession.RuntimeClient, error) {
	hubClient, err := bizsession.NewHubClient(bizsession.HubClientConfig{
		BaseURL:      cfg.HubBaseURL,
		DefaultToken: cfg.HubToken,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("init bizsession hub client: %w", err)
	}
	var parser bizsession.IntentParser
	if strings.TrimSpace(cfg.LLMBaseURL) != "" && llm != nil {
		parser = bizsession.NewLLMIntentParser(&brainChatCompleter{llm: llm, model: cfg.LLMModel}, nil)
	}
	orch := bizsession.NewOrchestratorWithRepo(hubClient, parser, repo, nil)
	handler := bizsession.NewHandler(bizsession.HandlerConfig{
		Client:            hubClient,
		Orchestrator:      orch,
		SessionCookieName: httpapi.SessionCookieName,
		DefaultHubToken:   cfg.HubToken,
		StrictAuth:        isProductionEnv(cfg.Env),
		SessionLookupCtx: func(ctx context.Context, sid string) (*bizsession.CallerIdentity, bool) {
			u, ok := sessStore.EnsureFreshHubToken(ctx, sid, hubAuth, false)
			if !ok {
				return nil, false
			}
			return &bizsession.CallerIdentity{
				UserID:      u.UserID,
				TenantID:    u.TenantID,
				DisplayName: u.DisplayName,
				HubToken:    u.HubToken,
			}, true
		},
	})
	return handler, orch, hubClient, nil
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
	defer app.Close()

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
