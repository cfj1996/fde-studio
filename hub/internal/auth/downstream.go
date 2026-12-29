package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/security"
)

const (
	// HeaderHubSig carries the HMAC-SHA256 delegation signature in hub_signed_header mode.
	HeaderHubSig = "X-Hub-Sig"
	// HeaderHubTimestamp carries the Unix timestamp bound into X-Hub-Sig to prevent replay.
	HeaderHubTimestamp = "X-Hub-Timestamp"
	// HeaderActAsUser carries the mapped legacy system user ID.
	HeaderActAsUser = "X-Act-As-User"
	// HeaderSiteID carries the caller's site/store context.
	HeaderSiteID = "X-Site-Id"
)

var (
	// ErrSecretNotFound is returned when a connector's signing/service credential cannot be resolved.
	ErrSecretNotFound = errors.New("auth: connector secret not found")
	// ErrUnsupportedAuthMode is returned for unknown connector auth modes.
	ErrUnsupportedAuthMode = errors.New("auth: unsupported downstream connector auth mode")
	// ErrOBOExchangerNotConfigured is returned when oauth_obo is requested without an OBOTokenExchanger.
	ErrOBOExchangerNotConfigured = errors.New("auth: oauth_obo token exchanger not configured")
)

// DownstreamAuthProvider applies downstream credentials to outbound connector requests
// while strictly enforcing No Token Passthrough.
type DownstreamAuthProvider interface {
	Apply(ctx context.Context, req *http.Request, conn pack.Connector, principal *Principal) error
}

// SecretResolver resolves decrypted credentials for a connector ID.
type SecretResolver interface {
	ResolveSecret(ctx context.Context, connectorID string) (string, error)
}

// ScopedSecretResolver resolves decrypted credentials isolated by (tenant_id, env, connector_id).
type ScopedSecretResolver interface {
	ResolveScopedSecret(ctx context.Context, tenantID, env, connectorID string) (string, error)
}

// ScopedSecretKey builds the canonical AAD and lookup key bound to (tenant_id, env, connector_id).
func ScopedSecretKey(tenantID, env, connectorID string) string {
	tid := strings.TrimSpace(tenantID)
	e := strings.ToLower(strings.TrimSpace(env))
	cid := strings.TrimSpace(connectorID)
	return fmt.Sprintf("tenant:%s:env:%s:connector:%s", tid, e, cid)
}

// StaticSecretResolver serves plaintext secrets for unit tests and local dev.
type StaticSecretResolver struct {
	mu      sync.RWMutex
	secrets map[string]string
}

// NewStaticSecretResolver creates a StaticSecretResolver from a map of connectorID -> secret.
func NewStaticSecretResolver(secrets map[string]string) *StaticSecretResolver {
	cp := make(map[string]string, len(secrets))
	for k, v := range secrets {
		cp[k] = v
	}
	return &StaticSecretResolver{secrets: cp}
}

func (r *StaticSecretResolver) ResolveSecret(_ context.Context, connectorID string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.secrets[connectorID]
	if !ok || v == "" {
		return "", fmt.Errorf("%w: %s", ErrSecretNotFound, connectorID)
	}
	return v, nil
}

// ResolveScopedSecret checks the tenant+env scoped key first, then falls back to legacy connectorID if present.
func (r *StaticSecretResolver) ResolveScopedSecret(_ context.Context, tenantID, env, connectorID string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	scoped := ScopedSecretKey(tenantID, env, connectorID)
	if v, ok := r.secrets[scoped]; ok && v != "" {
		return v, nil
	}
	if v, ok := r.secrets[connectorID]; ok && v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%w: %s", ErrSecretNotFound, scoped)
}

// EncryptedSecretResolver decrypts AES-256-GCM envelope-encrypted connector secrets on demand.
type EncryptedSecretResolver struct {
	cipher    *security.EnvelopeCipher
	mu        sync.RWMutex
	envelopes map[string]string // scoped or legacy key -> JSON EncryptedEnvelope
}

// NewEncryptedSecretResolver creates an envelope-encrypted secret resolver.
func NewEncryptedSecretResolver(cipher *security.EnvelopeCipher, envelopes map[string]string) *EncryptedSecretResolver {
	cp := make(map[string]string, len(envelopes))
	for k, v := range envelopes {
		cp[k] = v
	}
	return &EncryptedSecretResolver{cipher: cipher, envelopes: cp}
}

// PutEncrypted stores an already envelope-encrypted secret string for legacy unscoped connectorID.
func (r *EncryptedSecretResolver) PutEncrypted(connectorID, encryptedEnvelope string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.envelopes[connectorID] = encryptedEnvelope
}

// PutScopedEncrypted stores an envelope encrypted with AAD = ScopedSecretKey(tenantID, env, connectorID).
func (r *EncryptedSecretResolver) PutScopedEncrypted(tenantID, env, connectorID, encryptedEnvelope string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.envelopes[ScopedSecretKey(tenantID, env, connectorID)] = encryptedEnvelope
}

// ResolveScopedSecret decrypts a secret strictly isolated to (tenantID, env, connectorID) and its AAD.
func (r *EncryptedSecretResolver) ResolveScopedSecret(_ context.Context, tenantID, env, connectorID string) (string, error) {
	key := ScopedSecretKey(tenantID, env, connectorID)
	r.mu.RLock()
	enc, ok := r.envelopes[key]
	r.mu.RUnlock()
	if !ok || enc == "" {
		return "", fmt.Errorf("%w: %s", ErrSecretNotFound, key)
	}
	if r.cipher == nil {
		return "", errors.New("auth: envelope cipher not configured")
	}
	return r.cipher.DecryptString(enc, key)
}

func (r *EncryptedSecretResolver) ResolveSecret(_ context.Context, connectorID string) (string, error) {
	r.mu.RLock()
	enc, ok := r.envelopes[connectorID]
	r.mu.RUnlock()
	if !ok || enc == "" {
		return "", fmt.Errorf("%w: %s", ErrSecretNotFound, connectorID)
	}
	if r.cipher == nil {
		return "", errors.New("auth: envelope cipher not configured")
	}
	return r.cipher.DecryptString(enc, "connector:"+connectorID)
}

// OBOTokenExchanger exchanges a verified caller identity for a downstream-scoped OAuth 2.1 OBO token.
type OBOTokenExchanger interface {
	Exchange(ctx context.Context, conn pack.Connector, principal *Principal) (string, error)
}

// OBOTokenExchangerFunc adapts a function to OBOTokenExchanger.
type OBOTokenExchangerFunc func(ctx context.Context, conn pack.Connector, principal *Principal) (string, error)

func (f OBOTokenExchangerFunc) Exchange(ctx context.Context, conn pack.Connector, principal *Principal) (string, error) {
	return f(ctx, conn, principal)
}

// DownstreamAuthConfig configures DefaultDownstreamAuthProvider.
type DownstreamAuthConfig struct {
	Store              AuthStore
	Secrets            SecretResolver
	OBOExchanger       OBOTokenExchanger
	RequireUserMapping bool
	Now                func() time.Time
}

// DefaultDownstreamAuthProvider implements all 3 spec §6.5 downstream auth modes:
// oauth_obo, hub_signed_header (HMAC-SHA256), and service_account.
type DefaultDownstreamAuthProvider struct {
	cfg DownstreamAuthConfig
}

// NewDownstreamAuthProvider constructs a DefaultDownstreamAuthProvider.
func NewDownstreamAuthProvider(cfg DownstreamAuthConfig) *DefaultDownstreamAuthProvider {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &DefaultDownstreamAuthProvider{cfg: cfg}
}

// Apply strips any inbound Authorization header (No Token Passthrough) and attaches
// the connector's configured downstream authentication headers.
func (p *DefaultDownstreamAuthProvider) Apply(ctx context.Context, req *http.Request, conn pack.Connector, principal *Principal) error {
	if req == nil {
		return errors.New("auth: nil http.Request")
	}
	// CRITICAL: No Token Passthrough — always strip inbound Authorization before applying downstream auth.
	req.Header.Del("Authorization")

	switch conn.AuthMode {
	case pack.AuthModeOAuthOBO:
		if p.cfg.OBOExchanger == nil {
			return ErrOBOExchangerNotConfigured
		}
		tok, err := p.cfg.OBOExchanger.Exchange(ctx, conn, principal)
		if err != nil {
			return fmt.Errorf("auth: oauth_obo exchange for %s: %w", conn.ID, err)
		}
		if principal != nil && principal.RawToken != "" && tok == principal.RawToken {
			return errors.New("auth: obo exchanger attempted token passthrough")
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		return nil

	case pack.AuthModeHubSignedHeader:
		secretKey, err := p.resolveConnectorSecret(ctx, conn, principal)
		if err != nil {
			return err
		}

		actAsUser := ""
		siteID := ""
		if principal != nil {
			actAsUser = principal.Sub
			siteID = principal.SiteID
			if p.cfg.Store != nil {
				sysID := conn.ID
				if mappedSys := conn.AuthConfig["system_id"]; mappedSys != "" {
					sysID = mappedSys
				}
				mapped, mapErr := p.cfg.Store.GetUserMapping(ctx, principal.Sub, sysID)
				if mapErr == nil && mapped != "" {
					actAsUser = mapped
				} else if p.cfg.RequireUserMapping {
					return fmt.Errorf("auth: user mapping required for %s/%s: %w", principal.Sub, sysID, mapErr)
				}
			}
		}

		ts := strconv.FormatInt(p.cfg.Now().UTC().Unix(), 10)
		req.Header.Set(HeaderActAsUser, actAsUser)
		req.Header.Set(HeaderSiteID, siteID)
		req.Header.Set(HeaderHubTimestamp, ts)
		req.Header.Set(HeaderHubSig, computeHubSignature(req.Method, req.URL.Path, actAsUser, siteID, ts, secretKey))
		return nil

	case pack.AuthModeServiceAccount:
		svcCred, err := p.resolveConnectorSecret(ctx, conn, principal)
		if err != nil {
			return err
		}
		headerName := conn.AuthConfig["header_name"]
		headerPrefix := conn.AuthConfig["header_prefix"]
		if headerName == "" {
			headerName = "Authorization"
			if headerPrefix == "" {
				headerPrefix = "Bearer "
			}
		}
		req.Header.Set(headerName, headerPrefix+svcCred)
		if principal != nil && principal.Sub != "" {
			req.Header.Set(HeaderActAsUser, principal.Sub)
			if principal.SiteID != "" {
				req.Header.Set(HeaderSiteID, principal.SiteID)
			}
		}
		return nil

	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedAuthMode, conn.AuthMode)
	}
}

func (p *DefaultDownstreamAuthProvider) resolveConnectorSecret(ctx context.Context, conn pack.Connector, principal *Principal) (string, error) {
	if p.cfg.Secrets == nil {
		return "", fmt.Errorf("%w: no secret resolver configured", ErrSecretNotFound)
	}
	if scoped, ok := p.cfg.Secrets.(ScopedSecretResolver); ok {
		tid := ""
		env := strings.ToLower(strings.TrimSpace(conn.Env))
		if principal != nil {
			tid = strings.TrimSpace(principal.TenantID)
			if env == "" {
				env = strings.ToLower(strings.TrimSpace(principal.Env))
			}
		}
		if tid != "" && env != "" {
			if s, err := scoped.ResolveScopedSecret(ctx, tid, env, conn.ID); err == nil {
				return s, nil
			} else if !errors.Is(err, ErrSecretNotFound) {
				// Decrypt / AAD mismatch MUST fail closed immediately.
				return "", err
			}
		}
	}
	return p.cfg.Secrets.ResolveSecret(ctx, conn.ID)
}

func computeHubSignature(method, path, actAsUser, siteID, ts, secret string) string {
	canonical := strings.Join([]string{
		ts,
		strings.ToUpper(method),
		path,
		actAsUser,
		siteID,
	}, "\n")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonical))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifyHubSignature validates an outbound/inbound hub_signed_header HMAC-SHA256 signature.
func VerifyHubSignature(req *http.Request, secret string) bool {
	if req == nil || secret == "" {
		return false
	}
	gotSig := req.Header.Get(HeaderHubSig)
	ts := req.Header.Get(HeaderHubTimestamp)
	actAs := req.Header.Get(HeaderActAsUser)
	siteID := req.Header.Get(HeaderSiteID)
	if gotSig == "" || ts == "" {
		return false
	}
	expected := computeHubSignature(req.Method, req.URL.Path, actAs, siteID, ts, secret)
	return hmac.Equal([]byte(gotSig), []byte(expected))
}
