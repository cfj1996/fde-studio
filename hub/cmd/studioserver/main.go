package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/studioserver"
)

const (
	defaultServerAddr   = "127.0.0.1:8093"
	defaultSigningKeyID = "studio-local-v1"
	corsAllowedMethods  = "GET, POST, OPTIONS"
	corsAllowedHeaders  = "Content-Type, X-Studio-Local-Token, Authorization"
)

type serverConfig struct {
	Addr         string
	AllowedRoot  string
	SigningKeyID string
	SigningKey   ed25519.PrivateKey
	EphemeralKey bool
}

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "fde-studioserver: %v\n", err)
		os.Exit(1)
	}
}

func run(parentCtx context.Context) error {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	cfg, err := loadConfigFromEnv()
	if err != nil {
		return err
	}
	svc, err := studioserver.NewService(studioserver.Config{
		AllowedRoot:  cfg.AllowedRoot,
		SigningKeyID: cfg.SigningKeyID,
		SigningKey:   cfg.SigningKey,
	})
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           newRootHandler(svc),
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCtx, stop := signal.NotifyContext(parentCtx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("fde-studioserver listening", "addr", cfg.Addr, "allowed_root", cfg.AllowedRoot,
			"signing_key_id", cfg.SigningKeyID, "ephemeral_key", cfg.EphemeralKey)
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
		logger.Info("shutdown signal received; draining connections")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		return <-errCh
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadConfigFromEnv() (serverConfig, error) {
	key, ephemeral, err := loadSigningKey(os.Getenv("STUDIO_SIGNING_KEY_HEX"))
	if err != nil {
		return serverConfig{}, err
	}
	return serverConfig{
		Addr:         envOrDefault("STUDIO_SERVER_ADDR", defaultServerAddr),
		AllowedRoot:  strings.TrimSpace(os.Getenv("STUDIO_ALLOWED_ROOT")),
		SigningKeyID: envOrDefault("STUDIO_SIGNING_KEY_ID", defaultSigningKeyID),
		SigningKey:   key,
		EphemeralKey: ephemeral,
	}, nil
}

func loadSigningKey(rawHex string) (ed25519.PrivateKey, bool, error) {
	trimmed := strings.TrimSpace(rawHex)
	if trimmed == "" {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, false, fmt.Errorf("generate ephemeral ed25519 key: %w", err)
		}
		return priv, true, nil
	}
	raw, err := hex.DecodeString(trimmed)
	if err != nil {
		return nil, false, fmt.Errorf("invalid STUDIO_SIGNING_KEY_HEX: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), false, nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), false, nil
	default:
		return nil, false, fmt.Errorf("STUDIO_SIGNING_KEY_HEX must be %d or %d bytes, got %d",
			ed25519.SeedSize, ed25519.PrivateKeySize, len(raw))
	}
}

func newRootHandler(svc *studioserver.Service) http.Handler {
	studioHandler := studioserver.NewHandler(svc)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", handleHealthz)
	mux.Handle("/studio/v2/", studioHandler)
	mux.Handle("/", studioHandler)
	return withLoopbackCORS(mux)
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "method_not_allowed", "message": "only GET is supported"}})
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "fde-studioserver"})
}

func withLoopbackCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			w.Header().Add("Vary", "Origin")
			if isAllowedOrigin(origin) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Methods", corsAllowedMethods)
				w.Header().Set("Access-Control-Allow-Headers", corsAllowedHeaders)
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isAllowedOrigin(origin string) bool {
	if origin == "tauri://localhost" || origin == "http://tauri.localhost" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" {
		return false
	}
	n, err := strconv.Atoi(u.Port())
	return err == nil && n >= 1 && n <= 65535
}
