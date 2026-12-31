package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fde-hub: %v\n", err)
		os.Exit(1)
	}
}

func run(parentCtx context.Context) error {
	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	demoMode := strings.EqualFold(strings.TrimSpace(os.Getenv("HUB_DEMO_MODE")), "true") ||
		strings.TrimSpace(os.Getenv("HUB_DEMO_MODE")) == "1"
	if err := ValidateHubStartupConfig(cfg, demoMode); err != nil {
		return err
	}

	app, err := BuildApp(cfg)
	if err != nil {
		return err
	}
	defer app.Close()

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(parentCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		app.Logger.Info("enterprise hub listening",
			"addr", cfg.ListenAddr,
			"env", cfg.Env,
			"resource_uri", cfg.ResourceURI,
			"base_url", cfg.BaseURL,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
		app.Logger.Info("shutdown signal received; draining connections")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		return <-errCh
	}
}

func configFromEnv() (AppConfig, error) {
	env := strings.TrimSpace(os.Getenv("HUB_ENV"))
	if env == "" {
		env = "dev"
	}
	listenAddr := strings.TrimSpace(os.Getenv("HUB_LISTEN_ADDR"))
	if listenAddr == "" {
		listenAddr = ":8090"
	}
	baseURL := strings.TrimSpace(os.Getenv("HUB_BASE_URL"))
	if baseURL == "" {
		baseURL = "http://localhost:8090"
	}
	resourceURI := strings.TrimSpace(os.Getenv("HUB_RESOURCE_URI"))
	if resourceURI == "" {
		resourceURI = baseURL
	}

	var authServers []string
	if raw := strings.TrimSpace(os.Getenv("HUB_AUTH_SERVERS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(part); s != "" {
				authServers = append(authServers, s)
			}
		}
	}

	var kek []byte
	if rawKEK := strings.TrimSpace(os.Getenv("HUB_KEK_BASE64")); rawKEK != "" {
		decoded, err := base64.StdEncoding.DecodeString(rawKEK)
		if err != nil {
			return AppConfig{}, fmt.Errorf("invalid HUB_KEK_BASE64: %w", err)
		}
		kek = decoded
	}

	httpTimeout := 15 * time.Second
	if rawTimeout := strings.TrimSpace(os.Getenv("HUB_HTTP_TIMEOUT")); rawTimeout != "" {
		d, err := time.ParseDuration(rawTimeout)
		if err != nil || d <= 0 {
			return AppConfig{}, fmt.Errorf("invalid HUB_HTTP_TIMEOUT %q", rawTimeout)
		}
		httpTimeout = d
	}

	var allowBYO *bool
	if rawBYO := strings.TrimSpace(os.Getenv("HUB_ALLOW_PERSONAL_BYO_KEY")); rawBYO != "" {
		v := !strings.EqualFold(rawBYO, "false") && rawBYO != "0"
		allowBYO = &v
	}

	sanitizer := security.NewSanitizer()
	logger := slog.New(security.NewSanitizingSlogHandler(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}),
		sanitizer,
	))

	demoMode := strings.EqualFold(strings.TrimSpace(os.Getenv("HUB_DEMO_MODE")), "true") ||
		strings.TrimSpace(os.Getenv("HUB_DEMO_MODE")) == "1"
	allowPrivate := demoMode ||
		strings.EqualFold(env, "dev") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("HUB_ALLOW_PRIVATE_UPSTREAM")), "true")
	httpClient := security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
		Timeout:              httpTimeout,
		AllowPrivateForTests: allowPrivate,
	})

	return AppConfig{
		Env:                 env,
		ListenAddr:          listenAddr,
		ResourceURI:         resourceURI,
		BaseURL:             baseURL,
		DatabaseURL:         strings.TrimSpace(os.Getenv("HUB_DATABASE_URL")),
		RedisURL:            strings.TrimSpace(os.Getenv("HUB_REDIS_URL")),
		AuthEd25519KeyHex:   strings.TrimSpace(os.Getenv("HUB_AUTH_ED25519_KEY_HEX")),
		OpsHubSharedSecret:  strings.TrimSpace(os.Getenv("OPS_HUB_SHARED_SECRET")),
		SigningSecret:       strings.TrimSpace(os.Getenv("HUB_SIGNING_SECRET")),
		AdminToken:          strings.TrimSpace(os.Getenv("HUB_ADMIN_TOKEN")),
		OperatorToken:       strings.TrimSpace(os.Getenv("HUB_OPERATOR_TOKEN")),
		AuditorToken:        strings.TrimSpace(os.Getenv("HUB_AUDITOR_TOKEN")),
		SubmitterToken:      strings.TrimSpace(os.Getenv("HUB_SUBMITTER_TOKEN")),
		AllowPersonalBYOKey: allowBYO,
		LLMGatewayURL:       strings.TrimSpace(os.Getenv("FDE_OPS_GATEWAY_URL")),
		LLMGatewayKey:       strings.TrimSpace(os.Getenv("FDE_OPS_GATEWAY_KEY")),
		OpsInternalURL:      strings.TrimSpace(os.Getenv("OPS_INTERNAL_URL")),
		Issuer:              strings.TrimSpace(os.Getenv("HUB_ISSUER")),
		AuthServers:         authServers,
		JWKSURL:             strings.TrimSpace(os.Getenv("HUB_JWKS_URL")),
		KEKVersion:          strings.TrimSpace(os.Getenv("HUB_KEK_VERSION")),
		KEK:                 kek,
		StaticUIDir:         strings.TrimSpace(os.Getenv("HUB_STATIC_UI_DIR")),
		StaticAdminDir:      strings.TrimSpace(os.Getenv("HUB_STATIC_ADMIN_DIR")),
		HTTPClient:          httpClient,
		Logger:              logger,
	}, nil
}
