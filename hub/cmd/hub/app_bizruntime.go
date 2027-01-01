package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/bizruntime"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
	"github.com/redis/go-redis/v9"
)

type hubBizRuntime struct {
	Stores    *bizruntime.Stores
	Packs     *bizruntime.PackService
	OAuth     *bizruntime.OAuthService
	Runtime   *bizruntime.RuntimeService
	Approvals *bizruntime.ApprovalService
	Control   *bizruntime.ControlHandler
	API       *bizruntime.RuntimeHandler
}

func (r *hubBizRuntime) RegisterRoutes(mux *http.ServeMux) {
	if r == nil || mux == nil {
		return
	}
	if r.Control != nil {
		r.Control.RegisterRoutes(mux)
	}
	if r.API != nil {
		r.API.RegisterRoutes(mux)
	}
}

type sessionEmployeeAuthenticator struct {
	sessions *auth.SessionManager
}

func (a *sessionEmployeeAuthenticator) AuthenticateEmployee(r *http.Request) (*bizruntime.EmployeePrincipal, error) {
	if a == nil || a.sessions == nil {
		return nil, fmt.Errorf("session manager unavailable")
	}
	rawTok, err := extractRequestBearer(r)
	if err != nil || strings.TrimSpace(rawTok) == "" {
		if ck, ckErr := r.Cookie("fde_access_token"); ckErr == nil && strings.TrimSpace(ck.Value) != "" {
			rawTok = strings.TrimSpace(ck.Value)
		} else {
			return nil, fmt.Errorf("missing access token")
		}
	}
	claims, err := a.sessions.VerifyAccessToken(r.Context(), rawTok)
	if err != nil || claims == nil {
		return nil, fmt.Errorf("invalid access token: %w", err)
	}
	return &bizruntime.EmployeePrincipal{
		TenantID:    claims.TenantID,
		UserID:      claims.Subject,
		PolicyEpoch: claims.PolicyEpoch,
	}, nil
}

type authStorePolicyEpochResolver struct {
	store auth.AuthStore
}

func (r *authStorePolicyEpochResolver) CurrentPolicyEpoch(ctx context.Context, _, userID string) (int64, error) {
	if r == nil || r.store == nil {
		return 0, nil
	}
	return r.store.GetPolicyEpoch(ctx, userID)
}

func initHubBizRuntime(
	cfg AppConfig,
	pgStores *storage.PostgresStores,
	redisClient redis.UniversalClient,
	authStore auth.AuthStore,
	cipher *security.EnvelopeCipher,
	adminAuth control.AdminAuthenticator,
	sessionMgr *auth.SessionManager,
) (*hubBizRuntime, error) {
	var stores *bizruntime.Stores
	var oauthLocker bizruntime.DistributedLocker
	if pgStores != nil && pgStores.Pool != nil {
		stores = bizruntime.NewPostgresStores(pgStores.Pool)
		oauthLocker = bizruntime.NewPGAdvisoryLocker(pgStores.Pool)
	} else {
		stores = bizruntime.NewMemoryStores()
	}
	if redisClient != nil {
		oauthLocker = bizruntime.NewRedisDistributedLocker(redisClient, "fde:oauth:lock", 0)
	}

	trustedKeys, err := resolveBizPackTrustedKeys(cfg.BizPackTrustedKeys, os.Getenv("HUB_BIZPACK_TRUSTED_KEYS"))
	if err != nil {
		return nil, err
	}
	minEpoch := cfg.BizPackMinSecurityEpoch
	if minEpoch <= 0 {
		minEpoch = 1
	}

	packs := bizruntime.NewPackService(stores, trustedKeys, minEpoch, cfg.Now)
	oauth := bizruntime.NewOAuthService(stores, cipher, bizruntime.OAuthServiceOptions{
		Now:                cfg.Now,
		DefaultRedirectURI: cfg.BaseURL + "/api/v2/bizruntime/oauth/callback",
		Locker:             oauthLocker,
	})
	confirmKey := sha256.Sum256([]byte("bizruntime-confirm:" + cfg.SigningSecret))
	runtimeSvc, err := bizruntime.NewRuntimeService(stores, packs, oauth, confirmKey[:], cfg.Now)
	if err != nil {
		return nil, fmt.Errorf("hub: init bizruntime service: %w", err)
	}

	capSvc := bizruntime.NewCapabilityGrantService(stores, packs, cipher, cfg.Now)
	runtimeSvc.SetCapabilityService(capSvc)

	approvalSvc := bizruntime.NewApprovalService(stores, runtimeSvc, packs, oauth, cfg.Now)
	if authStore != nil {
		approvalSvc.SetPolicyEpochResolver(&authStorePolicyEpochResolver{store: authStore})
	}

	ctrlHandler := bizruntime.NewControlHandler(packs, oauth, stores, adminAuth)
	allowPrivNonProd := strings.EqualFold(cfg.Env, "dev") || strings.EqualFold(cfg.Env, "test")
	relSvc := bizruntime.NewReleaseService(stores, packs, cipher, allowPrivNonProd, cfg.Now)
	ctrlHandler.SetReleaseService(relSvc)
	ctrlHandler.SetCapabilityService(capSvc)
	ctrlHandler.SetStrictProdSSRF(strings.EqualFold(cfg.Env, "prod"))

	apiHandler := bizruntime.NewRuntimeHandler(runtimeSvc, oauth, &sessionEmployeeAuthenticator{sessions: sessionMgr})
	apiHandler.SetCapabilityService(capSvc)
	apiHandler.SetApprovalService(approvalSvc)

	return &hubBizRuntime{
		Stores:    stores,
		Packs:     packs,
		OAuth:     oauth,
		Runtime:   runtimeSvc,
		Approvals: approvalSvc,
		Control:   ctrlHandler,
		API:       apiHandler,
	}, nil
}

func resolveBizPackTrustedKeys(configured map[string]ed25519.PublicKey, envSpec string) (map[string]ed25519.PublicKey, error) {
	out := make(map[string]ed25519.PublicKey, len(configured))
	for kid, pub := range configured {
		if strings.TrimSpace(kid) == "" || len(pub) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("hub: invalid configured bizpack trusted key %q", kid)
		}
		out[strings.TrimSpace(kid)] = append(ed25519.PublicKey(nil), pub...)
	}
	for _, entry := range strings.Split(strings.TrimSpace(envSpec), ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		kid, rawPub, ok := strings.Cut(entry, "=")
		kid, rawPub = strings.TrimSpace(kid), strings.TrimSpace(rawPub)
		if !ok || kid == "" || rawPub == "" {
			return nil, fmt.Errorf("hub: malformed HUB_BIZPACK_TRUSTED_KEYS entry %q", entry)
		}
		pub, err := decodeEd25519PubKey(rawPub)
		if err != nil {
			return nil, fmt.Errorf("hub: decode HUB_BIZPACK_TRUSTED_KEYS key %q: %w", kid, err)
		}
		out[kid] = pub
	}
	return out, nil
}

func decodeEd25519PubKey(raw string) (ed25519.PublicKey, error) {
	if b, err := hex.DecodeString(raw); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	return nil, fmt.Errorf("expected 32-byte hex or base64 Ed25519 public key")
}
