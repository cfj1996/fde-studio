package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/api"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func main() {
	addr := envOrDefault("PLATFORM_OPS_ADDR", ":8090")

	var cipher *crypto.EnvelopeCipher
	var err error
	if masterHex := strings.TrimSpace(os.Getenv("PLATFORM_MASTER_KEY_HEX")); masterHex != "" {
		cipher, err = crypto.NewEnvelopeCipherFromHex(masterHex)
		if err != nil {
			log.Fatalf("platform-ops: invalid PLATFORM_MASTER_KEY_HEX: %v", err)
		}
	} else {
		key, genErr := crypto.GenerateMasterKey()
		if genErr != nil {
			log.Fatalf("platform-ops: generate ephemeral master key: %v", genErr)
		}
		cipher, err = crypto.NewEnvelopeCipher(key)
		clear(key)
		if err != nil {
			log.Fatalf("platform-ops: init envelope cipher: %v", err)
		}
		log.Printf("platform-ops: initialized ephemeral AES-256-GCM envelope master key (key_version=%d)", cipher.CurrentVersion())
	}

	vendorTokens := map[string]api.VendorPrincipal{
		envOrDefault("VENDOR_SUPER_ADMIN_TOKEN", "vendor-super-dev-token"): {
			Actor: "superadmin@fde-platform.local",
			Role:  api.RoleVendorSuperAdmin,
		},
		envOrDefault("VENDOR_OPS_TOKEN", "vendor-ops-dev-token"): {
			Actor: "ops@fde-platform.local",
			Role:  api.RoleVendorOps,
		},
		envOrDefault("VENDOR_BILLING_TOKEN", "vendor-billing-dev-token"): {
			Actor: "billing@fde-platform.local",
			Role:  api.RoleVendorBilling,
		},
	}

	st := store.NewInMemoryStore()
	tenantSvc := tenant.NewService(st)
	catalogSvc := catalog.NewService(st)
	gw := gateway.New(st, tenantSvc, cipher, &http.Client{Timeout: 60 * time.Second})

	srv, err := api.NewServer(api.Config{
		Store:        st,
		Cipher:       cipher,
		Tenants:      tenantSvc,
		Catalog:      catalogSvc,
		Gateway:      gw,
		VendorTokens: vendorTokens,
	})
	if err != nil {
		log.Fatalf("platform-ops: init server: %v", err)
	}

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("platform-ops: Vendor Control Plane & Unified Multi-Model LLM Gateway listening on %s", addr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("platform-ops: listen error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("platform-ops: shutdown error: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
