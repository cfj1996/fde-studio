package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/api"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/catalog"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/gateway"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/vendorauth"
)

func main() {
	addr := envOrDefault("PLATFORM_OPS_ADDR", ":8091")
	env := envOrDefault("PLATFORM_OPS_ENV", "dev")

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

	var edPriv ed25519.PrivateKey
	if keyHex := strings.TrimSpace(os.Getenv("PLATFORM_OPS_ED25519_KEY_HEX")); keyHex != "" {
		raw, decErr := hex.DecodeString(keyHex)
		if decErr != nil || (len(raw) != ed25519.PrivateKeySize && len(raw) != ed25519.SeedSize) {
			log.Fatalf("platform-ops: invalid PLATFORM_OPS_ED25519_KEY_HEX")
		}
		if len(raw) == ed25519.SeedSize {
			edPriv = ed25519.NewKeyFromSeed(raw)
		} else {
			edPriv = ed25519.PrivateKey(raw)
		}
	} else {
		if env == "prod" {
			log.Fatal("platform-ops: PLATFORM_OPS_ED25519_KEY_HEX is required in prod")
		}
		_, edPriv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatalf("platform-ops: generate ed25519 key: %v", err)
		}
		log.Printf("platform-ops: using ephemeral ed25519 key (dev mode)")
	}

	var st store.Store
	var authStore store.VendorAuthStore
	var billingRepo billing.Repository
	var closeDB func()
	if dsn := strings.TrimSpace(os.Getenv("PLATFORM_OPS_DATABASE_URL")); dsn != "" {
		pgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		pool, err := store.OpenPool(pgCtx, dsn)
		if err != nil {
			cancel()
			log.Fatalf("platform-ops: open postgres: %v", err)
		}
		if err := store.ApplySchema(pgCtx, pool); err != nil {
			cancel()
			pool.Close()
			log.Fatalf("platform-ops: apply postgres schema: %v", err)
		}
		pgBilling := billing.NewPostgresRepository(pool)
		if err := pgBilling.ApplySchema(pgCtx); err != nil {
			cancel()
			pool.Close()
			log.Fatalf("platform-ops: apply billing schema: %v", err)
		}
		cancel()
		pgStore := store.NewPostgresStore(pool)
		st = pgStore
		authStore = pgStore
		billingRepo = pgBilling
		closeDB = pgStore.Close
		log.Printf("platform-ops: connected to PostgreSQL (fde_ops)")
	} else {
		if env == "prod" {
			log.Fatal("platform-ops: PLATFORM_OPS_DATABASE_URL is required in prod (silent InMemory fallback forbidden)")
		}
		mem := store.NewInMemoryStore()
		st = mem
		authStore = mem
		billingRepo = billing.NewMemoryRepository()
		log.Printf("platform-ops: WARNING running with InMemoryStore (dev mode only)")
	}
	if closeDB != nil {
		defer closeDB()
	}

	vendorAuthSvc, err := vendorauth.NewService(authStore, vendorauth.Config{
		PrivateKey: edPriv,
		Issuer:     "fde-ops",
	})
	if err != nil {
		log.Fatalf("platform-ops: init vendorauth: %v", err)
	}
	if bootUser := strings.TrimSpace(os.Getenv("VENDOR_ADMIN_USER")); bootUser != "" {
		bootPass := os.Getenv("VENDOR_ADMIN_PASSWORD")
		if len(bootPass) >= 8 {
			bootEmail := envOrDefault("VENDOR_ADMIN_EMAIL", bootUser+"@fde-platform.local")
			if _, err := vendorAuthSvc.EnsureBootstrapAdmin(context.Background(), bootUser, bootEmail, bootPass); err != nil {
				log.Printf("platform-ops: bootstrap operator warning: %v", err)
			}
		}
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

	tenantSvc := tenant.NewService(st)
	if hubURL := strings.TrimSpace(os.Getenv("HUB_INTERNAL_URL")); hubURL != "" {
		if secret := strings.TrimSpace(os.Getenv("OPS_HUB_SHARED_SECRET")); secret != "" {
			tenantSvc.ConfigureHubInviteSync(hubURL, secret, &http.Client{Timeout: 5 * time.Second})
			log.Printf("platform-ops: enabled HMAC admin-invite sync to hub (%s)", hubURL)
		}
	}
	catalogSvc := catalog.NewService(st)
	billingSvc := billing.NewService(billingRepo)
	gw := gateway.New(st, tenantSvc, cipher, &http.Client{Timeout: 60 * time.Second})
	gw.SetBilling(billingSvc)

	srv, err := api.NewServer(api.Config{
		Store:              st,
		Cipher:             cipher,
		Tenants:            tenantSvc,
		Catalog:            catalogSvc,
		Gateway:            gw,
		Billing:            billingSvc,
		OpsHubSharedSecret: strings.TrimSpace(os.Getenv("OPS_HUB_SHARED_SECRET")),
		VendorAuth:         vendorAuthSvc,
		SecureCookies:      env == "prod",
		VendorTokens:       vendorTokens,
	})
	if err != nil {
		log.Fatalf("platform-ops: init server: %v", err)
	}

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           stripServicePrefix(srv.Handler(), "/ops/api", "/ops"),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("platform-ops: Vendor Control Plane & Unified Multi-Model LLM Gateway listening on %s (prefix /ops/api)", addr)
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
