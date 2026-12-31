package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"log/slog"
	"net/http"
	"os"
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
	BizPackTrustedKeys      map[string]ed25519.PublicKey
	BizPackMinSecurityEpoch int
	Logger                  *slog.Logger
	Now                     func() time.Time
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
	BizRuntime     *hubBizRuntime
	Scheduler      *notify.Scheduler
	Postgres       *storage.PostgresStores
	RedisClient    redis.UniversalClient
	handler        http.Handler
}

// Close releases background resources such as PostgreSQL connection pools.
func (a *App) Close() {
	if a != nil && a.Postgres != nil {
		a.Postgres.Close()
	}
	if a != nil && a.RedisClient != nil {
		_ = a.RedisClient.Close()
	}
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

	envelopeCipher, err := initEnvelopeCipher(cfg)
	if err != nil {
		return nil, err
	}

	encSecrets := auth.NewEncryptedSecretResolver(envelopeCipher, nil)
	var secretResolver auth.SecretResolver = encSecrets
	if len(cfg.StaticSecrets) > 0 {
		secretResolver = &chainSecretResolver{
			primary:  encSecrets,
			fallback: auth.NewStaticSecretResolver(cfg.StaticSecrets),
		}
	}

	authStore, rateLimiter, redisClient, err := initAuthAndRedis(cfg)
	if err != nil {
		return nil, err
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
			Timeout:              pack.MaxPipelineTimeout,
			AllowPrivateForTests: strings.EqualFold(cfg.Env, pack.EnvDev),
		})
	}

	verifier, err := initOAuthVerifier(cfg, httpClient, authStore)
	if err != nil {
		return nil, err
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

	pgStores, err := initPostgresStores(&cfg)
	if err != nil {
		return nil, err
	}
	cleanupOnErr := func(e error) (*App, error) {
		if pgStores != nil {
			pgStores.Close()
		}
		return nil, e
	}

	packBridge := newPackStoreRegistryBridge(cfg.PackStore)
	connectorStore, userMappingStore, submissionStore, knowledgeStore, widgetStore, policyStore := initControlStores(cfg)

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
		return cleanupOnErr(fmt.Errorf("hub: init approval engine: %w", err))
	}

	blobStore := cfg.BlobStore
	if blobStore == nil {
		blobStore = asset.NewInMemoryBlobStore(cfg.BaseURL, cfg.SigningSecret, cfg.Now)
	}
	assetStore := cfg.AssetStore
	if assetStore == nil {
		assetStore = asset.NewInMemoryAssetStoreWithClock(cfg.Now)
	}
	assetService := buildAssetService(assetStore, blobStore, httpClient, downstreamAuth, packBridge, verifier, approvalEngine, cfg.Now)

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

	accountSvc, sessionMgr, authHTTP, compositeAuth, err := initIdentityAndControlAuth(cfg, pgStores, authStore, rateLimiter)
	if err != nil {
		return cleanupOnErr(err)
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
		return cleanupOnErr(fmt.Errorf("hub: init control plane api: %w", err))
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
		return cleanupOnErr(fmt.Errorf("hub: init notify scheduler: %w", err))
	}

	bizRT, err := initHubBizRuntime(cfg, pgStores, envelopeCipher, compositeAuth, sessionMgr)
	if err != nil {
		return cleanupOnErr(err)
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
		BizRuntime:     bizRT,
		Scheduler:      scheduler,
		Postgres:       pgStores,
		RedisClient:    redisClient,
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
