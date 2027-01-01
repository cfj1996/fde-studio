package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/notify"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
	"github.com/redis/go-redis/v9"
)

// AppConfig configures the unified Enterprise Hub runtime (FlowLang + FDE Pack + Auth + Knowledge Base).
type AppConfig struct {
	Env                     string // "dev" | "staging" | "prod"
	ListenAddr              string
	ResourceURI             string
	BaseURL                 string
	DatabaseURL             string
	RedisURL                string
	AuthEd25519KeyHex       string
	OpsHubSharedSecret      string
	SigningSecret           string
	AdminToken              string
	OperatorToken           string
	AuditorToken            string
	SubmitterToken          string
	AllowPersonalBYOKey     *bool
	LLMGatewayURL           string
	LLMGatewayKey           string
	OpsInternalURL          string
	Issuer                  string
	AuthServers             []string
	JWKSURL                 string
	KeyProvider             auth.KeyProvider
	EnvelopeCipher          *security.EnvelopeCipher
	KEKVersion              string
	KEK                     []byte
	StaticUIDir             string
	StaticAdminDir          string
	HTTPClient              *http.Client
	AuthStore               auth.AuthStore
	KnowledgeStore          control.KnowledgeStore
	StudioPolicyStore       control.StudioPolicyStore
	BizPackTrustedKeys      map[string]ed25519.PublicKey
	BizPackMinSecurityEpoch int
	Logger                  *slog.Logger
	Now                     func() time.Time
}

// App holds all wired unified Enterprise Hub subsystems.
type App struct {
	Config           AppConfig
	Logger           *slog.Logger
	Sanitizer        *security.Sanitizer
	EnvelopeCipher   *security.EnvelopeCipher
	AuthStore        auth.AuthStore
	AccountService   *auth.AccountService
	SessionManager   *auth.SessionManager
	AuthHTTP         *auth.AuthHTTPHandler
	Verifier         *auth.Verifier
	ControlAPI       *control.API
	BizRuntime       *hubBizRuntime
	NotifyScheduler  *notify.Scheduler
	NotifyTriggers   *hubPackTriggerLookup
	NotifyDispatcher *hubNotifyDispatcher
	adminAuth        control.AdminAuthenticator
	Postgres         *storage.PostgresStores
	RedisClient      redis.UniversalClient
	handler          http.Handler
}

// Close releases background resources such as PostgreSQL and Redis pools.
func (a *App) Close() {
	if a != nil && a.Postgres != nil {
		a.Postgres.Close()
	}
	if a != nil && a.RedisClient != nil {
		_ = a.RedisClient.Close()
	}
}

// Handler returns the root HTTP handler with CORS and /hub/api prefix support.
func (a *App) Handler() http.Handler { return a.handler }

// BuildApp wires the unified Enterprise Hub runtime.
func BuildApp(cfg AppConfig) (*App, error) {
	normalizeAppConfig(&cfg)

	sanitizer := security.NewSanitizer()
	logger := cfg.Logger
	if logger == nil {
		baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
		logger = slog.New(security.NewSanitizingSlogHandler(baseHandler, sanitizer))
	}

	envelopeCipher, err := initEnvelopeCipher(cfg)
	if err != nil {
		return nil, err
	}
	authStore, rateLimiter, redisClient, err := initAuthAndRedis(cfg)
	if err != nil {
		return nil, err
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
			Timeout:              15 * time.Second,
			AllowPrivateForTests: strings.EqualFold(cfg.Env, "dev"),
		})
	}
	verifier, err := initOAuthVerifier(cfg, httpClient, authStore)
	if err != nil {
		return nil, err
	}
	pgStores, err := initPostgresStores(&cfg)
	if err != nil {
		return nil, err
	}
	accountSvc, sessionMgr, authHTTP, compositeAuth, err := initIdentityAndControlAuth(cfg, pgStores, authStore, rateLimiter)
	if err != nil {
		return nil, err
	}
	knowledgeStore, policyStore := initControlStores(cfg)

	controlAPI, err := control.NewAPI(control.Config{
		HubEnv:              cfg.Env,
		Authenticator:       compositeAuth,
		KnowledgeStore:      knowledgeStore,
		StudioPolicyStore:   policyStore,
		AllowPersonalBYOKey: cfg.AllowPersonalBYOKey,
		LLMGatewayURL:       cfg.LLMGatewayURL,
		LLMGatewayKey:       cfg.LLMGatewayKey,
		OpsInternalURL:      cfg.OpsInternalURL,
		OpsHubSharedSecret:  cfg.OpsHubSharedSecret,
		LLMHTTPClient:       httpClient,
		Sanitizer:           sanitizer,
		Now:                 cfg.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("hub: init control api: %w", err)
	}

	bizRt, err := initHubBizRuntime(cfg, pgStores, redisClient, authStore, envelopeCipher, compositeAuth, sessionMgr)
	if err != nil {
		return nil, err
	}
	notifySched, notifyTriggers, notifyDisp, err := initHubNotifyScheduler(cfg, logger, redisClient, httpClient, bizRt)
	if err != nil {
		return nil, err
	}

	app := &App{
		Config:           cfg,
		Logger:           logger,
		Sanitizer:        sanitizer,
		EnvelopeCipher:   envelopeCipher,
		AuthStore:        authStore,
		AccountService:   accountSvc,
		SessionManager:   sessionMgr,
		AuthHTTP:         authHTTP,
		Verifier:         verifier,
		ControlAPI:       controlAPI,
		BizRuntime:       bizRt,
		NotifyScheduler:  notifySched,
		NotifyTriggers:   notifyTriggers,
		NotifyDispatcher: notifyDisp,
		adminAuth:        compositeAuth,
		Postgres:         pgStores,
		RedisClient:      redisClient,
	}
	app.handler = withStudioCORS(app.buildMux())
	return app, nil
}

func normalizeAppConfig(cfg *AppConfig) {
	if strings.TrimSpace(cfg.Env) == "" {
		cfg.Env = "dev"
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = ":8090"
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = "http://localhost:8090"
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if strings.TrimSpace(cfg.ResourceURI) == "" {
		cfg.ResourceURI = cfg.BaseURL
	}
	cfg.ResourceURI = strings.TrimRight(strings.TrimSpace(cfg.ResourceURI), "/")
	if strings.TrimSpace(cfg.SigningSecret) == "" {
		cfg.SigningSecret = randomHexString(32)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
}

// ValidateHubStartupConfig refuses silent in-memory fallback or ephemeral keys in non-demo staging/prod environments.
func ValidateHubStartupConfig(cfg AppConfig, demoMode bool) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.Env))
	if demoMode || mode == "dev" || mode == "test" {
		return nil
	}
	if err := storage.ValidateProductionStorageConfig(storage.ProductionStorageConfig{
		Mode:           cfg.Env,
		PostgresDSN:    cfg.DatabaseURL,
		RedisAddr:      cfg.RedisURL,
		SigningKeyPath: cfg.AuthEd25519KeyHex,
	}); err != nil {
		return err
	}
	var missing []string
	if len(cfg.KEK) != 32 {
		missing = append(missing, "HUB_KEK_BASE64 (32-byte AES-256 key)")
	}
	if len(strings.TrimSpace(cfg.SigningSecret)) < 32 {
		missing = append(missing, "HUB_SIGNING_SECRET (>= 32 chars)")
	}
	if len(missing) > 0 {
		return fmt.Errorf("hub: production startup blocked, missing or invalid %s", strings.Join(missing, ", "))
	}
	return nil
}

func randomHexString(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = io.ReadFull(rand.Reader, buf)
	return hex.EncodeToString(buf)
}

func extractRequestBearer(r *http.Request) (string, error) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(raw) >= 7 && strings.EqualFold(raw[:7], "Bearer ") {
		tok := strings.TrimSpace(raw[7:])
		if tok != "" {
			return tok, nil
		}
	}
	return "", errors.New("missing bearer token")
}

func writeAppJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func spaFileServer(dir string) http.Handler {
	fsys := http.Dir(dir)
	fileSrv := http.FileServer(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := filepath.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
		if clean != "/" {
			if st, err := os.Stat(filepath.Join(dir, clean)); err == nil && !st.IsDir() {
				fileSrv.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}
