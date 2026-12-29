package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"sync"
	"time"
)

// KeyProvider resolves RSA public keys by JWT "kid" header.
type KeyProvider interface {
	GetPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error)
}

// StaticJWKSProvider serves a fixed in-memory map of kid -> *rsa.PublicKey.
type StaticJWKSProvider struct {
	mu   sync.RWMutex
	keys map[string]*rsa.PublicKey
}

// NewStaticJWKSProvider constructs a StaticJWKSProvider from a key map.
func NewStaticJWKSProvider(keys map[string]*rsa.PublicKey) *StaticJWKSProvider {
	cp := make(map[string]*rsa.PublicKey, len(keys))
	for k, v := range keys {
		cp[k] = v
	}
	return &StaticJWKSProvider{keys: cp}
}

func (p *StaticJWKSProvider) GetPublicKey(_ context.Context, kid string) (*rsa.PublicKey, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if k, ok := p.keys[kid]; ok {
		return k, nil
	}
	if kid == "" && len(p.keys) == 1 {
		for _, k := range p.keys {
			return k, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownKeyID, kid)
}

// RemoteJWKSProvider fetches and caches RSA public keys from an OIDC/OAuth2 JWKS endpoint.
type RemoteJWKSProvider struct {
	jwksURL    string
	httpClient *http.Client
	ttl        time.Duration

	mu        sync.RWMutex
	keys      map[string]*rsa.PublicKey
	fetchedAt time.Time
}

// NewRemoteJWKSProvider creates a cached JWKS fetcher.
func NewRemoteJWKSProvider(jwksURL string, httpClient *http.Client, ttl time.Duration) *RemoteJWKSProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &RemoteJWKSProvider{
		jwksURL:    jwksURL,
		httpClient: httpClient,
		ttl:        ttl,
		keys:       make(map[string]*rsa.PublicKey),
	}
}

func (p *RemoteJWKSProvider) GetPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	p.mu.RLock()
	if time.Since(p.fetchedAt) < p.ttl {
		if k, ok := p.keys[kid]; ok {
			p.mu.RUnlock()
			return k, nil
		}
	}
	p.mu.RUnlock()

	if err := p.refresh(ctx); err != nil {
		return nil, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	k, ok := p.keys[kid]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKeyID, kid)
	}
	return k, nil
}

func (p *RemoteJWKSProvider) refresh(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.jwksURL, nil)
	if err != nil {
		return err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth: jwks endpoint returned status %d", resp.StatusCode)
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return fmt.Errorf("auth: decode jwks: %w", err)
	}
	parsed := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, jwk := range doc.Keys {
		if jwk.Kty != "RSA" || jwk.N == "" || jwk.E == "" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(jwk.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(jwk.E)
		if err != nil {
			continue
		}
		var eInt int
		for _, b := range eb {
			eInt = eInt<<8 | int(b)
		}
		parsed[jwk.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nb),
			E: eInt,
		}
	}
	p.mu.Lock()
	p.keys = parsed
	p.fetchedAt = time.Now()
	p.mu.Unlock()
	return nil
}
