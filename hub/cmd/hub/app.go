package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/asset"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/mcp"
	"github.com/cfj1996/fde-studio/hub/internal/notify"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
	"github.com/redis/go-redis/v9"
)

// AppConfig configures the complete Enterprise Hub runtime (zero LLM loop, zero container sandbox).
type AppConfig struct {
	Env                 string // "dev" | "staging" | "prod"
	ListenAddr          string
	ResourceURI         string
	BaseURL             string
	DatabaseURL         string
	RedisURL            string
	AuthEd25519KeyHex   string
	OpsHubSharedSecret  string
	SigningSecret       string
	AdminToken          string
	OperatorToken       string
	AuditorToken        string
	SubmitterToken      string
	AllowPersonalBYOKey *bool
	LLMGatewayURL       string
	LLMGatewayKey       string
	Issuer              string
	AuthServers         []string
	JWKSURL             string
	KeyProvider         auth.KeyProvider
	EnvelopeCipher      *security.EnvelopeCipher
	KEKVersion          string
	KEK                 []byte
	StaticSecrets       map[string]string
	OBOExchanger        auth.OBOTokenExchanger
	StaticUIDir         string
	StaticAdminDir      string
	HTTPClient          *http.Client
	AuthStore           auth.AuthStore
	PermissionCache     auth.PermissionCache
	WorkspaceStore      workspace.WorkspaceStore
	Broadcaster         workspace.EventBroadcaster
	ApprovalStore       approval.ApprovalStore
	AssetStore          asset.AssetStore
	BlobStore           asset.ObjectBlobStore
	PackStore           control.PackStore
	ConnectorStore      control.ConnectorStore
	UserMappingStore    control.UserMappingStore
	SubmissionStore     control.SubmissionStore
	KnowledgeStore      control.KnowledgeStore
	WidgetBundleStore   control.WidgetBundleStore
	StudioPolicyStore   control.StudioPolicyStore
	CronLockStore       notify.CronLockStore
	Dispatcher          notify.ChannelDispatcher
	Logger              *slog.Logger
	Now                 func() time.Time
}

// App holds all wired Enterprise Hub subsystems sharing a single pack registry, secret resolver, and stores.
type App struct {
	Config         AppConfig
	Logger         *slog.Logger
	Sanitizer      *security.Sanitizer
	CEL            *celengine.Engine
	EnvelopeCipher *security.EnvelopeCipher
	SecretResolver *auth.EncryptedSecretResolver
	AuthStore      auth.AuthStore
	AccountService *auth.AccountService
	SessionManager *auth.SessionManager
	AuthHTTP       *auth.AuthHTTPHandler
	Verifier       *auth.Verifier
	DownstreamAuth auth.DownstreamAuthProvider
	Permissions    *auth.PermissionClient
	Resilience     *pipeline.ResilienceManager
	Executor       *pipeline.Executor
	PackBridge     *packStoreRegistryBridge
	WorkspaceBus   *workspace.StateBus
	ApprovalStore  approval.ApprovalStore
	ApprovalEngine *approval.Engine
	AssetService   *asset.Service
	BlobStore      asset.ObjectBlobStore
	MCPServer      *mcp.Server
	ControlAPI     *control.API
	Scheduler      *notify.Scheduler
	Postgres       *storage.PostgresStores
	handler        http.Handler
}

// Close releases background resources such as PostgreSQL connection pools.
func (a *App) Close() {
	if a != nil && a.Postgres != nil {
		a.Postgres.Close()
	}
}

// pipelineWriteExecutor bridges pipeline.Executor to approval.WriteExecutor,
// invoking cap.SaveEndpoint and cap.ReadbackEndpoint through the allowlisted,
// resilient, No-Token-Passthrough pipeline executor.
type pipelineWriteExecutor struct {
	exec *pipeline.Executor
}

func (w *pipelineWriteExecutor) ExecuteWrite(
	ctx context.Context,
	p *pack.Pack,
	cap pack.Capability,
	payload map[string]any,
	principal *auth.Principal,
) (map[string]any, error) {
	var ref pack.EndpointRef
	switch {
	case cap.SaveEndpoint != nil:
		ref = *cap.SaveEndpoint
	case len(cap.SaveEndpoints) == 1:
		ref = cap.SaveEndpoints[0]
	default:
		return nil, fmt.Errorf("%w: capability %q has no single save_endpoint", approval.ErrInvalidWriteEndpoint, cap.ID)
	}
	res, err := w.exec.CallEndpoint(ctx, p, ref, payload, payload, principal)
	if err != nil {
		return nil, err
	}
	return anyToMap(res), nil
}

func (w *pipelineWriteExecutor) ExecuteReadback(
	ctx context.Context,
	p *pack.Pack,
	cap pack.Capability,
	payload map[string]any,
	principal *auth.Principal,
) (map[string]any, error) {
	if cap.ReadbackEndpoint == nil {
		return nil, nil
	}
	res, err := w.exec.CallEndpoint(ctx, p, *cap.ReadbackEndpoint, payload, nil, principal)
	if err != nil {
		return nil, err
	}
	return anyToMap(res), nil
}

func anyToMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"result": v}
}

// packStoreRegistryBridge unifies control.PackStore, mcp.PackRegistry, approval.PackProvider,
// and notify.PackLookup so pack installs and rollbacks via /control/v1/packs/* immediately
// reflect across MCP, Approval, Asset, and Notify.
type packStoreRegistryBridge struct {
	store control.PackStore
}

func newPackStoreRegistryBridge(store control.PackStore) *packStoreRegistryBridge {
	if store == nil {
		store = control.NewInMemoryPackStore()
	}
	return &packStoreRegistryBridge{store: store}
}

func (b *packStoreRegistryBridge) InstallPack(ctx context.Context, p *pack.Pack, installedBy string, activate bool) (*control.InstalledPackRecord, error) {
	return b.store.InstallPack(ctx, p, installedBy, activate)
}

func (b *packStoreRegistryBridge) RollbackPack(ctx context.Context, packID, targetVersion string) (*control.InstalledPackRecord, error) {
	return b.store.RollbackPack(ctx, packID, targetVersion)
}

func (b *packStoreRegistryBridge) GetPack(ctx context.Context, packID, packVersion string) (*pack.Pack, error) {
	p, err := b.store.GetPack(ctx, packID, packVersion)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) GetActivePack(ctx context.Context, packID string) (*pack.Pack, error) {
	p, err := b.store.GetActivePack(ctx, packID)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) ListPacks(ctx context.Context) ([]control.PackSummary, error) {
	return b.store.ListPacks(ctx)
}

func (b *packStoreRegistryBridge) ResolvePackVersion(ctx context.Context, packID, semverRange string) (*pack.Pack, error) {
	p, err := b.store.ResolvePackVersion(ctx, packID, semverRange)
	if err != nil {
		if errors.Is(err, control.ErrPackNotFound) || errors.Is(err, control.ErrPackVersionNotFound) {
			return nil, fmt.Errorf("%w: %v", mcp.ErrPackNotFound, err)
		}
		return nil, err
	}
	return p, nil
}

func (b *packStoreRegistryBridge) ValidateDependencyGraph(ctx context.Context, candidate *pack.Pack) error {
	return b.store.ValidateDependencyGraph(ctx, candidate)
}

func (b *packStoreRegistryBridge) ListActivePacks(ctx context.Context) ([]*pack.Pack, error) {
	summaries, err := b.store.ListPacks(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(summaries, func(i, j int) bool {
		return summaries[i].PackID < summaries[j].PackID
	})
	out := make([]*pack.Pack, 0, len(summaries))
	for _, s := range summaries {
		p, err := b.store.GetActivePack(ctx, s.PackID)
		if err != nil || p == nil {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func (b *packStoreRegistryBridge) FindCapability(ctx context.Context, capabilityID string) (*pack.Pack, pack.Capability, bool, error) {
	activePacks, err := b.ListActivePacks(ctx)
	if err != nil {
		return nil, pack.Capability{}, false, err
	}
	for _, p := range activePacks {
		if capSpec, ok := p.Capabilities[capabilityID]; ok {
			if capSpec.ID == "" {
				capSpec.ID = capabilityID
			}
			return p, capSpec, true, nil
		}
	}
	return nil, pack.Capability{}, false, nil
}

// chainSecretResolver checks the live KMS-backed EncryptedSecretResolver first and falls back
// to an optional StaticSecretResolver (useful for local dev or bootstrap secrets).
type chainSecretResolver struct {
	primary  auth.SecretResolver
	fallback auth.SecretResolver
}

func (c *chainSecretResolver) ResolveSecret(ctx context.Context, connectorID string) (string, error) {
	if c.primary != nil {
		if s, err := c.primary.ResolveSecret(ctx, connectorID); err == nil {
			return s, nil
		}
	}
	if c.fallback != nil {
		return c.fallback.ResolveSecret(ctx, connectorID)
	}
	return "", fmt.Errorf("%w: %s", auth.ErrSecretNotFound, connectorID)
}

// loggingChannelDispatcher logs proactive notification cards via the PII-sanitized logger when no external channel is wired.
type loggingChannelDispatcher struct {
	logger *slog.Logger
}

func (d loggingChannelDispatcher) SendCard(_ context.Context, msg notify.NotificationCard) error {
	if d.logger != nil {
		d.logger.Info("proactive notification card dispatched",
			"trigger_id", msg.TriggerID,
			"pack_id", msg.PackID,
			"channel", msg.Channel,
			"workspace_id", msg.WorkspaceID,
			"title", msg.Title,
		)
	}
	return nil
}

// BuildApp wires the complete Enterprise Hub runtime with strict zero-LLM-loop, zero-sandbox boundaries.
func BuildApp(cfg AppConfig) (*App, error) {
	if strings.TrimSpace(cfg.Env) == "" {
		cfg.Env = pack.EnvDev
	}
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		cfg.ListenAddr = ":8080"
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = "http://localhost:8080"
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

	sanitizer := security.NewSanitizer()
	logger := cfg.Logger
	if logger == nil {
		baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
		logger = slog.New(security.NewSanitizingSlogHandler(baseHandler, sanitizer))
	}

	celEng, err := celengine.NewEngine()
	if err != nil {
		return nil, fmt.Errorf("hub: init cel engine: %w", err)
	}

	envelopeCipher := cfg.EnvelopeCipher
	if envelopeCipher == nil {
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
		envelopeCipher, err = security.NewEnvelopeCipher(kekVer, map[string][]byte{kekVer: kek})
		if err != nil {
			return nil, fmt.Errorf("hub: init envelope cipher: %w", err)
		}
	}

	encSecrets := auth.NewEncryptedSecretResolver(envelopeCipher, nil)
	var secretResolver auth.SecretResolver = encSecrets
	if len(cfg.StaticSecrets) > 0 {
		secretResolver = &chainSecretResolver{
			primary:  encSecrets,
			fallback: auth.NewStaticSecretResolver(cfg.StaticSecrets),
		}
	}

	authStore := cfg.AuthStore
	var rateLimiter auth.LoginRateLimiter
	if authStore == nil {
		if rurl := strings.TrimSpace(cfg.RedisURL); rurl != "" {
			ropts, err := redis.ParseURL(rurl)
			if err != nil {
				return nil, fmt.Errorf("hub: parse HUB_REDIS_URL: %w", err)
			}
			rc := redis.NewClient(ropts)
			if err := rc.Ping(context.Background()).Err(); err != nil {
				_ = rc.Close()
				return nil, fmt.Errorf("hub: ping redis: %w", err)
			}
			authStore = auth.NewRedisAuthStore(rc, "fde:auth")
			rateLimiter = auth.NewRedisLoginRateLimiter(rc, auth.DefaultLoginMaxFailures, auth.DefaultLoginWindow)
		} else {
			authStore = auth.NewInMemoryAuthStore()
		}
	}
	if rateLimiter == nil {
		rateLimiter = auth.NewInMemoryLoginRateLimiter(auth.DefaultLoginMaxFailures, auth.DefaultLoginWindow)
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: pack.MaxPipelineTimeout}
	}

	keyProvider := cfg.KeyProvider
	if keyProvider == nil {
		if strings.TrimSpace(cfg.JWKSURL) != "" {
			keyProvider = auth.NewRemoteJWKSProvider(cfg.JWKSURL, httpClient, 5*time.Minute)
		} else {
			// Ephemeral RSA key for local startup without external OIDC/JWKS.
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

	verifier, err := auth.NewVerifier(auth.VerifierConfig{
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

	downstreamAuth := auth.NewDownstreamAuthProvider(auth.DownstreamAuthConfig{
		Store:        authStore,
		Secrets:      secretResolver,
		OBOExchanger: cfg.OBOExchanger,
		Now:          cfg.Now,
	})

	permCache := cfg.PermissionCache
	if permCache == nil {
		permCache = auth.NewInMemoryPermissionCache()
	}
	permClient := auth.NewPermissionClient(httpClient, celEng, downstreamAuth, permCache)

	var pgStores *storage.PostgresStores
	if dsn := strings.TrimSpace(cfg.DatabaseURL); dsn != "" {
		pgCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		pool, err := storage.OpenPool(pgCtx, dsn)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("hub: open postgres: %w", err)
		}
		if err := storage.ApplySchema(pgCtx, pool); err != nil {
			cancel()
			pool.Close()
			return nil, fmt.Errorf("hub: apply postgres schema: %w", err)
		}
		cancel()
		pgStores = storage.NewPostgresStores(pool, cfg.Env)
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
	}

	packBridge := newPackStoreRegistryBridge(cfg.PackStore)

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

	connectorResolver := pipeline.ConnectorResolverFunc(func(ctx context.Context, connectorID string) (pack.SystemConnector, bool) {
		rec, err := connectorStore.GetConnector(ctx, connectorID)
		if err != nil || rec == nil {
			return pack.SystemConnector{}, false
		}
		return rec.Connector, true
	})

	resilience := pipeline.NewResilienceManager(cfg.Now)
	executor := pipeline.NewExecutorWithConfig(celEng, httpClient, downstreamAuth, pipeline.ExecutorConfig{
		LocalDevMode:         false,
		Now:                  cfg.Now,
		Resilience:           resilience,
		PackResolver:         packBridge,
		PermissionAuthorizer: pipeline.NewPermissionClientAuthorizer(permClient, connectorResolver),
		ConnectorResolver:    connectorResolver,
		MaxCrossPackDepth:    pipeline.DefaultMaxCrossPackDepth,
	})

	wsStore := cfg.WorkspaceStore
	if wsStore == nil {
		wsStore = workspace.NewInMemoryWorkspaceStore()
	}
	broadcaster := cfg.Broadcaster
	if broadcaster == nil {
		broadcaster = workspace.NewInMemoryBroadcaster()
	}
	wsBus := workspace.NewStateBus(wsStore, broadcaster, celEng)

	approvalStore := cfg.ApprovalStore
	if approvalStore == nil {
		approvalStore = approval.NewInMemoryApprovalStore()
	}

	approvalEngine, err := approval.NewEngine(approval.EngineConfig{
		Store:           approvalStore,
		WorkspaceBus:    wsBus,
		CEL:             celEng,
		Verifier:        verifier,
		Permissions:     permClient,
		Executor:        &pipelineWriteExecutor{exec: executor},
		Packs:           packBridge,
		Sanitizer:       sanitizer,
		ApprovalBaseURL: cfg.BaseURL + "/h5/approvals",
	})
	if err != nil {
		if pgStores != nil {
			pgStores.Close()
		}
		return nil, fmt.Errorf("hub: init approval engine: %w", err)
	}

	blobStore := cfg.BlobStore
	if blobStore == nil {
		blobStore = asset.NewInMemoryBlobStore(cfg.BaseURL, cfg.SigningSecret, cfg.Now)
	}
	assetStore := cfg.AssetStore
	if assetStore == nil {
		assetStore = asset.NewInMemoryAssetStoreWithClock(cfg.Now)
	}

	assetService := asset.NewService(asset.ServiceConfig{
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
		Now: cfg.Now,
	})

	wsBaseURL := httpToWSBaseURL(cfg.BaseURL) + "/api/v1"
	mcpServer := mcp.NewServer(mcp.Deps{
		Registry:          packBridge,
		Verifier:          verifier,
		Permissions:       permClient,
		CEL:               celEng,
		Executor:          executor,
		WorkspaceBus:      wsBus,
		ApprovalEngine:    approvalEngine,
		KnowledgeStore:    knowledgeStore,
		ConnectorResolver: connectorResolver,
		Sanitizer:         sanitizer,
		HostedH5BaseURL:   cfg.BaseURL + "/h5",
		WSBaseURL:         wsBaseURL,
		SigningSecret:     cfg.SigningSecret,
		Now:               cfg.Now,
	})

	adminTokens := make(map[string]control.AdminPrincipal)
	if tok := strings.TrimSpace(cfg.AdminToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{
			UserID:      "platform-admin",
			Role:        control.RolePlatformAdmin,
			DisplayName: "Platform Administrator",
		}
	}
	if tok := strings.TrimSpace(cfg.OperatorToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{
			UserID:      "platform-operator",
			Role:        control.RoleOperator,
			DisplayName: "Platform Operator",
		}
	}
	if tok := strings.TrimSpace(cfg.AuditorToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{
			UserID:      "platform-auditor",
			Role:        control.RoleAuditor,
			DisplayName: "Compliance Auditor",
		}
	}
	if tok := strings.TrimSpace(cfg.SubmitterToken); tok != "" {
		adminTokens[tok] = control.AdminPrincipal{
			UserID:      "fde-pack-submitter",
			Role:        control.RolePackSubmitter,
			DisplayName: "FDE Pack Submitter",
		}
	}
	var adminAuth control.AdminAuthenticator
	if len(adminTokens) > 0 {
		adminAuth = control.NewStaticTokenAuthenticator(adminTokens)
	}

	var edPriv ed25519.PrivateKey
	if keyHex := strings.TrimSpace(cfg.AuthEd25519KeyHex); keyHex != "" {
		raw, decErr := hex.DecodeString(keyHex)
		if decErr != nil || (len(raw) != ed25519.PrivateKeySize && len(raw) != ed25519.SeedSize) {
			if pgStores != nil {
				pgStores.Close()
			}
			return nil, fmt.Errorf("hub: invalid HUB_AUTH_ED25519_KEY_HEX")
		}
		if len(raw) == ed25519.SeedSize {
			edPriv = ed25519.NewKeyFromSeed(raw)
		} else {
			edPriv = ed25519.PrivateKey(raw)
		}
	} else {
		_, edPriv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			if pgStores != nil {
				pgStores.Close()
			}
			return nil, fmt.Errorf("hub: generate ed25519 session key: %w", err)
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
		if pgStores != nil {
			pgStores.Close()
		}
		return nil, fmt.Errorf("hub: init session manager: %w", err)
	}
	authHTTP := auth.NewAuthHTTPHandler(accountSvc, sessionMgr)
	authHTTP.RateLimiter = rateLimiter
	authHTTP.OpsHubSharedSecret = cfg.OpsHubSharedSecret
	authHTTP.SecureCookies = strings.HasPrefix(strings.ToLower(cfg.BaseURL), "https://")

	// Composite authenticator: static operator tokens + Hub EdDSA JWTs + revocable fdetok_* developer tokens.
	compositeAuth := &control.CompositeAuthenticator{
		Static:   adminAuth,
		Sessions: sessionMgr,
		Accounts: accountSvc,
	}

	controlAPI, err := control.NewAPI(control.Config{
		HubEnv:              cfg.Env,
		Authenticator:       compositeAuth,
		PackStore:           packBridge,
		ConnectorStore:      connectorStore,
		UserMappingStore:    userMappingStore,
		SubmissionStore:     submissionStore,
		KnowledgeStore:      knowledgeStore,
		WidgetBundleStore:   widgetStore,
		StudioPolicyStore:   policyStore,
		AuthStore:           authStore,
		ApprovalEngine:      approvalEngine,
		ApprovalStore:       approvalStore,
		PermissionClient:    permClient,
		EnvelopeCipher:      envelopeCipher,
		SecretResolver:      encSecrets,
		Resilience:          resilience,
		Sanitizer:           sanitizer,
		SigningSecret:       cfg.SigningSecret,
		AllowPersonalBYOKey: cfg.AllowPersonalBYOKey,
		LLMGatewayURL:       cfg.LLMGatewayURL,
		LLMGatewayKey:       cfg.LLMGatewayKey,
		Now:                 cfg.Now,
	})
	if err != nil {
		if pgStores != nil {
			pgStores.Close()
		}
		return nil, fmt.Errorf("hub: init control plane api: %w", err)
	}

	dispatcher := cfg.Dispatcher
	if dispatcher == nil {
		dispatcher = loggingChannelDispatcher{logger: logger}
	}
	lockStore := cfg.CronLockStore
	if lockStore == nil {
		lockStore = notify.NewInMemoryCronLockStoreWithClock(cfg.Now)
	}
	scheduler, err := notify.NewScheduler(notify.SchedulerConfig{
		Packs:            packBridge,
		Executor:         executor,
		CEL:              celEng,
		WorkspaceBus:     wsBus,
		Dispatcher:       dispatcher,
		LockStore:        lockStore,
		WorkspaceBaseURL: cfg.BaseURL + "/h5",
		Now:              cfg.Now,
	})
	if err != nil {
		if pgStores != nil {
			pgStores.Close()
		}
		return nil, fmt.Errorf("hub: init notify scheduler: %w", err)
	}

	app := &App{
		Config:         cfg,
		Logger:         logger,
		Sanitizer:      sanitizer,
		CEL:            celEng,
		EnvelopeCipher: envelopeCipher,
		SecretResolver: encSecrets,
		AuthStore:      authStore,
		AccountService: accountSvc,
		SessionManager: sessionMgr,
		AuthHTTP:       authHTTP,
		Verifier:       verifier,
		DownstreamAuth: downstreamAuth,
		Permissions:    permClient,
		Resilience:     resilience,
		Executor:       executor,
		PackBridge:     packBridge,
		WorkspaceBus:   wsBus,
		ApprovalStore:  approvalStore,
		ApprovalEngine: approvalEngine,
		AssetService:   assetService,
		BlobStore:      blobStore,
		MCPServer:      mcpServer,
		ControlAPI:     controlAPI,
		Scheduler:      scheduler,
		Postgres:       pgStores,
	}
	app.handler = withStudioCORS(app.buildMux())
	return app, nil
}

// NewHandler builds an Enterprise Hub App and returns its root http.Handler.
func NewHandler(cfg AppConfig) (http.Handler, error) {
	app, err := BuildApp(cfg)
	if err != nil {
		return nil, err
	}
	return app.Handler(), nil
}

// Handler returns the wired root http.Handler for the Enterprise Hub.
func (a *App) Handler() http.Handler {
	return a.handler
}

func (a *App) buildMux() http.Handler {
	mux := http.NewServeMux()

	// Health check
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeAppJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"env":    a.Config.Env,
		})
	})

	// RFC 9728 metadata + Streamable HTTP Remote MCP
	mcpHandler := a.MCPServer.Handler()
	mux.Handle("GET /.well-known/oauth-protected-resource", mcpHandler)
	mux.Handle("POST /mcp", mcpHandler)
	mux.Handle("DELETE /mcp", mcpHandler)

	// Workspace State Bus WS / SSE + Hosted H5 REST operations (authenticated principal identity)
	mux.HandleFunc("GET /api/v1/workspaces/{id}/ws", a.handleWorkspaceWS)
	mux.HandleFunc("GET /api/v1/workspaces/{id}/sse", a.handleWorkspaceSSE)
	mux.HandleFunc("GET /api/v1/workspaces/{id}", a.handleWorkspaceGet)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/actions", a.handleWorkspaceApplyAction)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/undo", a.handleWorkspaceUndo)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/activate", a.handleWorkspaceActivate)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/stage", a.handleWorkspaceStage)

	// Dual-Mode Resource & Asset Service (R1 Direct-to-OSS & R2 Ephemeral Staging Bucket)
	assetHandler := a.AssetService.Handler()
	mux.Handle("/api/v1/assets/", assetHandler)

	// Signed <=60s R2 preview blob reader when backed by InMemoryBlobStore
	if memBlobs, ok := a.BlobStore.(*asset.InMemoryBlobStore); ok {
		mux.HandleFunc("GET /blobs/{key...}", a.handleSignedBlobPreview(memBlobs))
	}

	// Two-phase human approval endpoints
	mux.HandleFunc("POST /api/v1/approvals/{id}/confirm", a.handleApprovalConfirm)
	mux.HandleFunc("POST /api/v1/approvals/{id}/reject", a.handleApprovalReject)
	mux.HandleFunc("GET /api/v1/approvals/{id}/snapshot", a.handleApprovalSnapshot)

	// End-user Actionable Inbox & Execution History (spec §3.3)
	mux.HandleFunc("GET /api/v1/inbox/drafts", a.handleInboxDrafts)
	mux.HandleFunc("GET /api/v1/inbox/approvals", a.handleInboxApprovals)
	mux.HandleFunc("GET /api/v1/inbox/history", a.handleInboxHistory)

	// Tenant Identity, Login (EdDSA + Rotating RT), Invites & Access Requests
	if a.AuthHTTP != nil {
		a.AuthHTTP.RegisterPublicRoutes(mux)
		a.AuthHTTP.RegisterAdminRoutes(mux)
	}

	// Control Plane API, Hosted CustomWidgetSlot Assets & Prometheus /metrics
	controlHandler := a.ControlAPI.Handler()
	mux.Handle("/control/v1/", controlHandler)
	mux.Handle("/assets/widgets/", controlHandler)
	mux.Handle("GET /metrics", controlHandler)

	// Optional static hosting for Admin Console & Hosted H5 UI
	if adminDir := strings.TrimSpace(a.Config.StaticAdminDir); adminDir != "" {
		mux.Handle("/admin/", http.StripPrefix("/admin/", spaFileServer(adminDir)))
		mux.Handle("/hub/", http.StripPrefix("/hub/", spaFileServer(adminDir)))
	}
	if uiDir := strings.TrimSpace(a.Config.StaticUIDir); uiDir != "" {
		uiFS := spaFileServer(uiDir)
		mux.Handle("/h5/", http.StripPrefix("/h5/", uiFS))
	}

	return stripServicePrefix(mux, "/hub/api", "/hub")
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

func (a *App) authenticateMCPPrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	bearer, err := extractRequestBearer(r)
	if err != nil {
		a.Verifier.Challenge401(w)
		return nil, false
	}
	principal, err := a.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) || errors.Is(err, auth.ErrKillSwitchBlocked) {
			writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
			return nil, false
		}
		a.Verifier.Challenge401(w)
		return nil, false
	}
	return principal, true
}

func (a *App) handleWorkspaceWS(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if ns == "" {
		ns = strings.TrimSpace(r.Header.Get("X-Workspace-Namespace"))
	}
	ctx := workspace.WithRequestIdentity(r.Context(), principal.Sub, ns)
	a.WorkspaceBus.ServeWS(w, r.WithContext(ctx))
}

func (a *App) handleWorkspaceSSE(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if ns == "" {
		ns = strings.TrimSpace(r.Header.Get("X-Workspace-Namespace"))
	}
	ctx := workspace.WithRequestIdentity(r.Context(), principal.Sub, ns)
	a.WorkspaceBus.ServeSSE(w, r.WithContext(ctx))
}

func (a *App) handleWorkspaceGet(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, ns)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, ws)
}

func (a *App) handleWorkspaceApplyAction(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var act workspace.AtomicAction
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&act); err != nil {
		writeAppError(w, http.StatusBadRequest, "INVALID_JSON", "invalid atomic action payload")
		return
	}
	if act.ActorKind == "" {
		act.ActorKind = "human"
	}

	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, "")
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	if err := a.Verifier.CheckKillSwitch(r.Context(), ws.PackID, ws.CapabilityID, true); err != nil {
		writeAppError(w, http.StatusForbidden, "KILL_SWITCH_BLOCKED", a.Sanitizer.SanitizeError(err))
		return
	}

	// Attach pack-declared AtomicActionSpec if present on the pinned pack version.
	if p, perr := a.PackBridge.GetPack(r.Context(), ws.PackID, ws.PackVersion); perr == nil && p != nil {
		if c, ok := p.Capabilities[ws.CapabilityID]; ok {
			for i := range c.AtomicActions {
				if c.AtomicActions[i].ID == act.ActionID {
					sp := c.AtomicActions[i]
					act.ActionSpec = &sp
					break
				}
			}
		}
	}

	updated, err := a.WorkspaceBus.ApplyAction(r.Context(), ws.ID, principal.Sub, ws.Namespace, act)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleWorkspaceUndo(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	updated, err := a.WorkspaceBus.Undo(r.Context(), wsID, principal.Sub)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleWorkspaceActivate(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		ConversationID string `json:"conversation_id"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	if err := a.WorkspaceBus.SetActive(r.Context(), req.ConversationID, wsID, principal.Sub); err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"workspace_id": wsID, "is_active": true})
}

func (a *App) handleWorkspaceStage(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		CapabilityID      string `json:"capability_id"`
		BusinessObjectKey string `json:"business_object_key"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)

	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, "")
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	capID := strings.TrimSpace(req.CapabilityID)
	if capID == "" {
		capID = ws.CapabilityID
	}

	p, err := a.PackBridge.GetPack(r.Context(), ws.PackID, ws.PackVersion)
	if err != nil {
		writeAppError(w, http.StatusNotFound, "PACK_NOT_FOUND", a.Sanitizer.SanitizeError(err))
		return
	}
	if capSpec, exists := p.Capabilities[capID]; exists && len(capSpec.RequiredPermissions.Keys) > 0 {
		if _, err := a.Permissions.CheckCapabilityAccess(r.Context(), p, capID, principal, false, false); err != nil {
			a.writeApprovalError(w, err)
			return
		}
	}

	plan, err := a.ApprovalEngine.StageFromWorkspace(r.Context(), approval.StageRequest{
		Pack:              p,
		WorkspaceID:       ws.ID,
		CapabilityID:      capID,
		Actor:             principal,
		BusinessObjectKey: req.BusinessObjectKey,
		TraceID:           r.Header.Get(pipeline.HeaderHubTraceID),
	})
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusCreated, plan)
}

func (a *App) handleApprovalConfirm(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}

	var body struct {
		ApprovalToken string `json:"approval_token"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	}
	token := strings.TrimSpace(body.ApprovalToken)
	if token == "" {
		if bearer, err := extractRequestBearer(r); err == nil {
			token = bearer
		}
	}
	if token == "" {
		a.Verifier.Challenge401(w)
		return
	}

	ctx := r.Context()
	if tid, tp := r.Header.Get(pipeline.HeaderHubTraceID), r.Header.Get(pipeline.HeaderTraceparent); tid != "" || tp != "" {
		ctx = pipeline.WithTraceContext(ctx, tid, tp)
	}

	plan, err := a.ApprovalEngine.Confirm(ctx, changeID, token, nil)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	if plan.Status == approval.StatusManualReview {
		writeAppJSON(w, http.StatusAccepted, plan)
		return
	}
	writeAppJSON(w, http.StatusOK, plan)
}

func (a *App) handleApprovalReject(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}
	plan, err := a.ApprovalEngine.GetPlan(r.Context(), changeID)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	principal, ok := a.authenticateApprovalViewer(w, r, plan)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
	}
	updated, err := a.ApprovalEngine.Reject(r.Context(), changeID, body.Reason, principal)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleApprovalSnapshot(w http.ResponseWriter, r *http.Request) {
	changeID := strings.TrimSpace(r.PathValue("id"))
	if changeID == "" {
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", "change_id is required")
		return
	}
	plan, err := a.ApprovalEngine.GetPlan(r.Context(), changeID)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	viewer, ok := a.authenticateApprovalViewer(w, r, plan)
	if !ok {
		return
	}
	snapshot, err := a.ApprovalEngine.GetFrozenSnapshot(r.Context(), changeID, viewer)
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"change_id":           plan.ChangeID,
		"workspace_id":        plan.WorkspaceID,
		"namespace":           plan.Namespace,
		"pack_id":             plan.PackID,
		"pack_version":        plan.PackVersion,
		"surface_id":          plan.SurfaceID,
		"surface_version":     plan.SurfaceVersion,
		"capability_id":       plan.CapabilityID,
		"actor_id":            plan.ActorID,
		"approver_route":      plan.ApproverRoute,
		"status":              plan.Status,
		"business_object_key": plan.BusinessObjectKey,
		"frozen_snapshot":     snapshot,
		"diff":                plan.Diff,
		"read_only":           true,
	})
}

// authenticateApprovalViewer verifies either a standard MCP Bearer token or an out-of-band human approval_session JWT.
func (a *App) authenticateApprovalViewer(w http.ResponseWriter, r *http.Request, plan *approval.ChangePlan) (*auth.Principal, bool) {
	bearer, err := extractRequestBearer(r)
	if err != nil {
		a.Verifier.Challenge401(w)
		return nil, false
	}
	principal, err := a.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err == nil {
		return principal, true
	}
	if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) {
		p2, err2 := a.Verifier.VerifyApprovalToken(r.Context(), bearer, plan.CapabilityID, plan.SiteID, plan.ChangeID)
		if err2 == nil {
			return p2, true
		}
		a.writeApprovalError(w, err2)
		return nil, false
	}
	if errors.Is(err, auth.ErrKillSwitchBlocked) {
		writeAppError(w, http.StatusForbidden, "KILL_SWITCH_BLOCKED", a.Sanitizer.SanitizeError(err))
		return nil, false
	}
	a.Verifier.Challenge401(w)
	return nil, false
}

func (a *App) handleInboxDrafts(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	drafts, err := a.WorkspaceBus.ListByOwner(r.Context(), principal.Sub)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	if drafts == nil {
		drafts = []workspace.WorkspaceSummary{}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"drafts": drafts,
	})
}

func (a *App) handleInboxApprovals(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	var routes []string
	if raw := strings.TrimSpace(r.URL.Query().Get("routes")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				routes = append(routes, p)
			}
		}
	}
	pending, err := a.ApprovalEngine.ListPendingForApprover(r.Context(), routes)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	visible := make([]*approval.ChangePlan, 0, len(pending))
	for _, pl := range pending {
		if _, err := a.ApprovalEngine.GetFrozenSnapshot(r.Context(), pl.ChangeID, principal); err == nil {
			visible = append(visible, pl)
		}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"approvals": visible,
	})
}

func (a *App) handleInboxHistory(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	history, err := a.ApprovalEngine.ListHistoryByActor(r.Context(), principal.Sub, limit)
	if err != nil {
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
		return
	}
	if history == nil {
		history = []*approval.ChangePlan{}
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"history": history,
	})
}

func (a *App) handleSignedBlobPreview(blobs *asset.InMemoryBlobStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawKey := strings.TrimLeft(r.PathValue("key"), "/")
		key, err := url.PathUnescape(rawKey)
		if err != nil || strings.TrimSpace(key) == "" {
			writeAppError(w, http.StatusBadRequest, "INVALID_KEY", "invalid object key")
			return
		}
		expUnix, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("exp")), 10, 64)
		if err != nil {
			writeAppError(w, http.StatusForbidden, "INVALID_SIGNATURE", "missing or invalid exp")
			return
		}
		sig := strings.TrimSpace(r.URL.Query().Get("sig"))
		if !blobs.VerifyPreviewSignature(key, expUnix, sig) {
			writeAppError(w, http.StatusForbidden, "INVALID_SIGNATURE", "preview URL signature invalid or expired")
			return
		}
		rc, mimeType, size, err := blobs.Open(r.Context(), key)
		if err != nil {
			writeAppError(w, http.StatusNotFound, "NOT_FOUND", "blob not found")
			return
		}
		defer rc.Close()
		if mimeType != "" {
			w.Header().Set("Content-Type", mimeType)
		}
		if size > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		}
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)
	}
}

func (a *App) writeWorkspaceError(w http.ResponseWriter, err error) {
	var conflictErr *workspace.VersionConflictError
	if errors.As(err, &conflictErr) {
		writeAppJSON(w, http.StatusConflict, map[string]any{
			"code":             "VERSION_CONFLICT",
			"error":            conflictErr.Error(),
			"workspace_id":     conflictErr.WorkspaceID,
			"expected_version": conflictErr.ExpectedVersion,
			"current_version":  conflictErr.CurrentVersion,
			"latest":           conflictErr.Latest,
		})
		return
	}
	switch {
	case errors.Is(err, workspace.ErrWorkspaceNotFound):
		writeAppError(w, http.StatusNotFound, "NOT_FOUND", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrForbiddenOwner), errors.Is(err, workspace.ErrNamespaceViolation):
		writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrRawMediaBlobForbidden):
		writeAppError(w, http.StatusBadRequest, "RAW_MEDIA_BLOB_FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrArrayIndexPatchForbidden):
		writeAppError(w, http.StatusBadRequest, "ARRAY_INDEX_PATCH_FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, workspace.ErrWorkspaceArchived):
		writeAppError(w, http.StatusConflict, "WORKSPACE_ARCHIVED", a.Sanitizer.SanitizeError(err))
	default:
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", a.Sanitizer.SanitizeError(err))
	}
}

func (a *App) writeApprovalError(w http.ResponseWriter, err error) {
	var guardErr *approval.GuardrailBlockedError
	if errors.As(err, &guardErr) {
		writeAppJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "GUARDRAIL_BLOCKED",
			"rule_id": guardErr.RuleID,
			"message": guardErr.Message,
			"error":   a.Sanitizer.SanitizeError(err),
		})
		return
	}
	switch {
	case errors.Is(err, auth.ErrMissingToken),
		errors.Is(err, auth.ErrInvalidToken),
		errors.Is(err, auth.ErrUnsupportedAlgorithm),
		errors.Is(err, auth.ErrInvalidAudience),
		errors.Is(err, auth.ErrTokenRevoked),
		errors.Is(err, auth.ErrInvalidTokenUse):
		writeAppError(w, http.StatusUnauthorized, "UNAUTHORIZED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, auth.ErrPermissionDenied),
		errors.Is(err, auth.ErrKillSwitchBlocked),
		errors.Is(err, auth.ErrChangeIDMismatch),
		errors.Is(err, auth.ErrSiteMismatch),
		errors.Is(err, auth.ErrMissingApproveScope),
		errors.Is(err, approval.ErrForbidden):
		writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, auth.ErrPermissionProviderFailed):
		writeAppError(w, http.StatusServiceUnavailable, "PERMISSION_PROVIDER_UNAVAILABLE", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrChangePlanNotFound):
		writeAppError(w, http.StatusNotFound, "NOT_FOUND", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrBusinessObjectLocked):
		writeAppError(w, http.StatusConflict, "BUSINESS_OBJECT_LOCKED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrTokenAlreadyUsed):
		writeAppError(w, http.StatusConflict, "TOKEN_ALREADY_USED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrAlreadyDispatched),
		errors.Is(err, approval.ErrInvalidStateTransition):
		writeAppError(w, http.StatusConflict, "INVALID_STATE_TRANSITION", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrPlanExpired):
		writeAppError(w, http.StatusGone, "PLAN_EXPIRED", a.Sanitizer.SanitizeError(err))
	case errors.Is(err, approval.ErrInvalidRequest),
		errors.Is(err, approval.ErrMultipleWriteEndpoints),
		errors.Is(err, approval.ErrInvalidWriteEndpoint):
		writeAppError(w, http.StatusBadRequest, "INVALID_REQUEST", a.Sanitizer.SanitizeError(err))
	default:
		writeAppError(w, http.StatusInternalServerError, "INTERNAL_ERROR", a.Sanitizer.SanitizeError(err))
	}
}

func extractRequestBearer(r *http.Request) (string, error) {
	if tok, err := auth.ExtractBearer(r); err == nil {
		return tok, nil
	}
	if qTok := strings.TrimSpace(r.URL.Query().Get("access_token")); qTok != "" {
		return qTok, nil
	}
	return "", auth.ErrMissingToken
}

func httpToWSBaseURL(baseURL string) string {
	switch {
	case strings.HasPrefix(baseURL, "https://"):
		return "wss://" + strings.TrimPrefix(baseURL, "https://")
	case strings.HasPrefix(baseURL, "http://"):
		return "ws://" + strings.TrimPrefix(baseURL, "http://")
	default:
		return baseURL
	}
}

func spaFileServer(dir string) http.Handler {
	cleanDir := filepath.Clean(dir)
	fs := http.FileServer(http.Dir(cleanDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), "/")
		target := filepath.Join(cleanDir, rel)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		indexPath := filepath.Join(cleanDir, "index.html")
		if _, err := os.Stat(indexPath); err == nil {
			http.ServeFile(w, r, indexPath)
			return
		}
		http.NotFound(w, r)
	})
}

func writeAppJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAppError(w http.ResponseWriter, status int, code, msg string) {
	writeAppJSON(w, status, map[string]any{
		"code":  code,
		"error": msg,
	})
}

func randomHexString(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
