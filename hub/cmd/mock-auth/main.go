package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
)

const defaultAddr = "127.0.0.1:8099"

func resolveAddr(flagAddr, envAddr string) string {
	if v := strings.TrimSpace(flagAddr); v != "" {
		return v
	}
	if v := strings.TrimSpace(envAddr); v != "" {
		return v
	}
	return defaultAddr
}

func resolveIssuer(flagIssuer, envIssuer, addr string) string {
	if v := strings.TrimSpace(flagIssuer); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(envIssuer); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://" + addr
}

func newHandler(issuer, autoApproveUser string) (http.Handler, error) {
	cfg := mockauth.DefaultKPConfig(issuer)
	cfg.AutoApproveUser = strings.TrimSpace(autoApproveUser)
	return mockauth.NewServer(cfg)
}

func main() {
	addrFlag := flag.String("addr", "", "listen address (env MOCK_AUTH_ADDR, default 127.0.0.1:8099)")
	issuerFlag := flag.String("issuer", "", "OAuth 2.1 issuer URL (env MOCK_AUTH_ISSUER, default http://<addr>)")
	autoUserFlag := flag.String("auto-approve-user", "", "optional user_id to auto-approve on GET /oauth/authorize (env MOCK_AUTH_AUTO_APPROVE_USER)")
	flag.Parse()

	addr := resolveAddr(*addrFlag, os.Getenv("MOCK_AUTH_ADDR"))
	issuer := resolveIssuer(*issuerFlag, os.Getenv("MOCK_AUTH_ISSUER"), addr)
	autoUser := strings.TrimSpace(*autoUserFlag)
	if autoUser == "" {
		autoUser = strings.TrimSpace(os.Getenv("MOCK_AUTH_AUTO_APPROVE_USER"))
	}

	handler, err := newHandler(issuer, autoUser)
	if err != nil {
		log.Fatalf("mock-auth init failed: %v", err)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("mock-auth listening on %s (issuer=%s)\n", addr, issuer)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("mock-auth server failed: %v", err)
	}
}
