package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/asset"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
	"github.com/redis/go-redis/v9"
)

func initEnvelopeCipher(cfg AppConfig) (*security.EnvelopeCipher, error) {
	if cfg.EnvelopeCipher != nil {
		return cfg.EnvelopeCipher, nil
	}
	kekVer := strings.TrimSpace(cfg.KEKVersion)
	if kekVer == "" {
		kekVer = "v1"
	}
	kek := cfg.KEK
	if len(kek) == 0 {
		kek = make([]byte, 32)
		if _, err := io.ReadFull(rand.Reader, kek); err != nil {
			return nil, fmt.Errorf("hub: generate ephemeral KEK: %w", err)
		}
	}
	c, err := security.NewEnvelopeCipher(kekVer, map[string][]byte{kekVer: kek})
	if err != nil {
		return nil, fmt.Errorf("hub: init envelope cipher: %w", err)
	}
	return c, nil
}

func initAuthAndRedis(cfg AppConfig) (auth.AuthStore, auth.LoginRateLimiter, redis.UniversalClient, error) {
	authStore := cfg.AuthStore
	var rateLimiter auth.LoginRateLimiter
	var redisClient redis.UniversalClient
	if authStore == nil {
		if rurl := strings.TrimSpace(cfg.RedisURL); rurl != "" {
			ropts, err := redis.ParseURL(rurl)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("hub: parse HUB_REDIS_URL: %w", err)
			}
			rc := redis.NewClient(ropts)
			if err := rc.Ping(context.Background()).Err(); err != nil {
				_ = rc.Close()
				return nil, nil, nil, fmt.Errorf("hub: ping redis: %w", err)
			}
			redisClient = rc
			authStore = auth.NewRedisAuthStore(rc, "fde:auth")
			rateLimiter = auth.NewRedisLoginRateLimiter(rc, auth.DefaultLoginMaxFailures, auth.DefaultLoginWindow)
		} else {
			authStore = auth.NewInMemoryAuthStore()
		}
	}
	if rateLimiter == nil {
		rateLimiter = auth.NewInMemoryLoginRateLimiter(auth.DefaultLoginMaxFailures, auth.DefaultLoginWindow)
	}
	return authStore, rateLimiter, redisClient, nil
}

func initOAuthVerifier(cfg AppConfig, httpClient *http.Client, authStore auth.AuthStore) (*auth.Verifier, error) {
	keyProvider := cfg.KeyProvider
	if keyProvider == nil {
		if strings.TrimSpace(cfg.JWKSURL) != "" {
			keyProvider = auth.NewRemoteJWKSProvider(cfg.JWKSURL, httpClient, 5*time.Minute)
		} else {
			priv, kErr := rsa.GenerateKey(rand.Reader, 2048)
			if kErr != nil {
				return nil, fmt.Errorf("hub: generate ephemeral RSA key: %w", kErr)
			}
			keyProvider = auth.NewStaticJWKSProvider(map[string]*rsa.PublicKey{"ephemeral-dev": &priv.PublicKey})
		}
	}
	authServers := cfg.AuthServers
	if len(authServers) == 0 {
		if strings.TrimSpace(cfg.Issuer) != "" {
			authServers = []string{cfg.Issuer}
		} else {
			authServers = []string{cfg.ResourceURI + "/oauth"}
		}
	}
	v, err := auth.NewVerifier(auth.VerifierConfig{
		CanonicalResourceURI: cfg.ResourceURI,
		AuthorizationServers: authServers,
		ScopesSupported:      []string{"read", "stage", "mcp"},
		Issuer:               cfg.Issuer,
		Keys:                 keyProvider,
		Store:                authStore,
	})
	if err != nil {
		return nil, fmt.Errorf("hub: init oauth verifier: %w", err)
	}
	return v, nil
}

func initPostgresStores(cfg *AppConfig) (*storage.PostgresStores, error) {
	dsn := strings.TrimSpace(cfg.DatabaseURL)
	if dsn == "" {
		return nil, nil
	}
	pgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := storage.OpenPool(pgCtx, dsn)
	if err != nil {
		return nil, fmt.Errorf("hub: open postgres: %w", err)
	}
	if err := storage.ApplySchema(pgCtx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("hub: apply postgres schema: %w", err)
	}
	pgStores := storage.NewPostgresStores(pool, cfg.Env)
	if cfg.PackStore == nil {
		cfg.PackStore = pgStores.Packs
	}
	if cfg.ConnectorStore == nil {
		cfg.ConnectorStore = pgStores.Connectors
	}
	if cfg.UserMappingStore == nil {
		cfg.UserMappingStore = pgStores.UserMappings
	}
	if cfg.SubmissionStore == nil {
		cfg.SubmissionStore = pgStores.Submissions
	}
	if cfg.KnowledgeStore == nil {
		cfg.KnowledgeStore = pgStores.Knowledge
	}
	if cfg.WidgetBundleStore == nil {
		cfg.WidgetBundleStore = pgStores.Widgets
	}
	if cfg.StudioPolicyStore == nil {
		cfg.StudioPolicyStore = pgStores.Policies
	}
	if cfg.ApprovalStore == nil {
		cfg.ApprovalStore = approval.NewPostgresRedisApprovalStore(pool, nil, "")
	}
	return pgStores, nil
}

func initIdentityAndControlAuth(
	cfg AppConfig,
	pgStores *storage.PostgresStores,
	authStore auth.AuthStore,
	rateLimiter auth.LoginRateLimiter,
) (*auth.AccountService, *auth.SessionManager, *auth.AuthHTTPHandler, control.AdminAuthenticator, error) {
	adminTokens := make(map[string]control.AdminPrincipal)
	if tok := strings.TrimSpace(cfg.AdminToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{UserID: "platform-admin", Role: control.RolePlatformAdmin, DisplayName: "Platform Administrator"}
	}
	if tok := strings.TrimSpace(cfg.OperatorToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{UserID: "platform-operator", Role: control.RoleOperator, DisplayName: "Platform Operator"}
	}
	if tok := strings.TrimSpace(cfg.AuditorToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{UserID: "platform-auditor", Role: control.RoleAuditor, DisplayName: "Compliance Auditor"}
	}
	if tok := strings.TrimSpace(cfg.SubmitterToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{UserID: "fde-pack-submitter", Role: control.RolePackSubmitter, DisplayName: "FDE Pack Submitter"}
	}
	var adminAuth control.AdminAuthenticator
	if len(adminTokens) > 0 {
		adminAuth = control.NewStaticTokenAuthenticator(adminTokens)
	}

	var edPriv ed25519.PrivateKey
	if keyHex := strings.TrimSpace(cfg.AuthEd25519KeyHex); keyHex != "" {
		raw, decErr := hex.DecodeString(keyHex)
		if decErr != nil || (len(raw) != ed25519.PrivateKeySize && len(raw) != ed25519.SeedSize) {
			return nil, nil, nil, nil, fmt.Errorf("hub: invalid HUB_AUTH_ED25519_KEY_HEX")
		}
		if len(raw) == ed25519.SeedSize {
			edPriv = ed25519.NewKeyFromSeed(raw)
		} else {
			edPriv = ed25519.PrivateKey(raw)
		}
	} else {
		var err error
		_, edPriv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("hub: generate ed25519 session key: %w", err)
		}
	}

	var accountStore auth.AccountStore = auth.NewInMemoryAccountStore()
	var sessionStore auth.SessionStore = auth.NewInMemorySessionStore()
	if pgStores != nil {
		accountStore = storage.NewPostgresAccountStore(pgStores.Pool)
		sessionStore = storage.NewPostgresSessionStore(pgStores.Pool)
	}
	accountSvc := auth.NewAccountService(accountStore, authStore)
	accountSvc.SetSessionStore(sessionStore)
	sessionMgr, err := auth.NewSessionManager(sessionStore, authStore, auth.SessionConfig{
		PrivateKey: edPriv,
		Issuer:     cfg.BaseURL,
	})
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("hub: init session manager: %w", err)
	}
	authHTTP := auth.NewAuthHTTPHandler(accountSvc, sessionMgr)
	authHTTP.RateLimiter = rateLimiter
	authHTTP.OpsHubSharedSecret = cfg.OpsHubSharedSecret
	authHTTP.SecureCookies = strings.HasPrefix(strings.ToLower(cfg.BaseURL), "https://")

	compositeAuth := &control.CompositeAuthenticator{
		Static:   adminAuth,
		Sessions: sessionMgr,
		Accounts: accountSvc,
	}
	return accountSvc, sessionMgr, authHTTP, compositeAuth, nil
}

func initControlStores(cfg AppConfig) (
	control.ConnectorStore,
	control.UserMappingStore,
	control.SubmissionStore,
	control.KnowledgeStore,
	control.WidgetBundleStore,
	control.StudioPolicyStore,
) {
	connectorStore := cfg.ConnectorStore
	if connectorStore == nil {
		connectorStore = control.NewInMemoryConnectorStore()
	}
	userMappingStore := cfg.UserMappingStore
	if userMappingStore == nil {
		userMappingStore = control.NewInMemoryUserMappingStore()
	}
	submissionStore := cfg.SubmissionStore
	if submissionStore == nil {
		submissionStore = control.NewInMemorySubmissionStore()
	}
	knowledgeStore := cfg.KnowledgeStore
	if knowledgeStore == nil {
		knowledgeStore = control.NewInMemoryKnowledgeStore()
	}
	widgetStore := cfg.WidgetBundleStore
	if widgetStore == nil {
		widgetStore = control.NewInMemoryWidgetBundleStore()
	}
	policyStore := cfg.StudioPolicyStore
	if policyStore == nil {
		allow := true
		if cfg.AllowPersonalBYOKey != nil {
			allow = *cfg.AllowPersonalBYOKey
		}
		policyStore = control.NewInMemoryStudioPolicyStore(&control.StudioPolicy{
			PolicyID:            "default",
			AllowPersonalBYOKey: allow,
		})
	}
	return connectorStore, userMappingStore, submissionStore, knowledgeStore, widgetStore, policyStore
}

func buildAssetService(
	assetStore asset.AssetStore,
	blobStore asset.ObjectBlobStore,
	httpClient *http.Client,
	downstreamAuth auth.DownstreamAuthProvider,
	packBridge *packStoreRegistryBridge,
	verifier *auth.Verifier,
	approvalEngine *approval.Engine,
	now func() time.Time,
) *asset.Service {
	return asset.NewService(asset.ServiceConfig{
		AssetStore:     assetStore,
		BlobStore:      blobStore,
		HTTPClient:     httpClient,
		DownstreamAuth: downstreamAuth,
		PackResolver:   packBridge.GetActivePack,
		PrincipalResolver: func(r *http.Request) (*auth.Principal, error) {
			bearer, err := extractRequestBearer(r)
			if err != nil {
				return nil, err
			}
			return verifier.VerifyMCPToken(r.Context(), bearer)
		},
		ApproverAuthorizer: func(ctx context.Context, ref *asset.AssetRef, viewer *auth.Principal) bool {
			if ref == nil || viewer == nil {
				return false
			}
			plans, err := approvalEngine.ListPendingForApprover(ctx, nil)
			if err != nil {
				return false
			}
			for _, pl := range plans {
				if pl.WorkspaceID == ref.WorkspaceID {
					if _, err := approvalEngine.GetFrozenSnapshot(ctx, pl.ChangeID, viewer); err == nil {
						return true
					}
				}
			}
			return false
		},
		Now: now,
	})
}
