package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/redis/go-redis/v9"
)

const (
	// DefaultPermissionCacheTTL is the short lazy cache TTL (3 minutes, within spec §3.5 2–5m range).
	DefaultPermissionCacheTTL = 180 * time.Second
	maxPermissionRespBytes    = 1 << 20 // 1 MiB safety cap
)

var (
	// ErrPermissionDenied is returned when a user lacks required federated permission keys.
	ErrPermissionDenied = errors.New("auth: federated permission denied")
	// ErrPermissionProviderFailed is returned on any upstream error/timeout/misconfig (Fail-Closed).
	ErrPermissionProviderFailed = errors.New("auth: federated permission provider failed (fail-closed)")
)

// PermissionSet holds a user's federated permission keys (strictly isolated with <connector_id>::<perm_key>)
// and optional data_scopes extracted from a single SystemConnector.
type PermissionSet struct {
	ConnectorID string              `json:"connector_id"`
	UserID      string              `json:"user_id"`
	Permissions []string            `json:"permissions"`
	DataScopes  map[string][]string `json:"data_scopes,omitempty"`
	FetchedAt   time.Time           `json:"fetched_at"`
}

// QualifyPermissionKey isolates a permission key inside its connector namespace: <connector_id>::<perm_key>.
// If key already carries a connector prefix (contains "::"), it is returned unchanged to preserve cross-connector isolation.
func QualifyPermissionKey(connectorID, key string) string {
	k := strings.TrimSpace(key)
	if strings.Contains(k, "::") {
		return k
	}
	return connectorID + "::" + k
}

// Has checks whether the PermissionSet contains an exact qualified permission key (<connector_id>::<perm_key>).
func (ps *PermissionSet) Has(qualifiedKey string) bool {
	if ps == nil {
		return false
	}
	for _, p := range ps.Permissions {
		if p == qualifiedKey {
			return true
		}
	}
	return false
}

// Satisfies evaluates a PermissionRequirement ("ALL" or "ANY") using namespace-isolated keys.
func (ps *PermissionSet) Satisfies(connectorID string, req pack.PermissionRequirement) bool {
	if len(req.Keys) == 0 {
		return true
	}
	if ps == nil {
		return false
	}
	cID := req.ConnectorID
	if cID == "" {
		cID = connectorID
	}
	match := strings.ToUpper(strings.TrimSpace(req.Match))
	if match == "" {
		match = "ALL"
	}

	if match == "ANY" {
		for _, k := range req.Keys {
			if ps.Has(QualifyPermissionKey(cID, k)) {
				return true
			}
		}
		return false
	}

	// Default: ALL
	for _, k := range req.Keys {
		if !ps.Has(QualifyPermissionKey(cID, k)) {
			return false
		}
	}
	return true
}

// PermissionCache caches per-connector, per-user PermissionSets with short TTL.
type PermissionCache interface {
	Get(ctx context.Context, connectorID, userID string) (*PermissionSet, bool, error)
	Set(ctx context.Context, set *PermissionSet, ttl time.Duration) error
	Invalidate(ctx context.Context, connectorID, userID string) error
}

type memPermEntry struct {
	set       *PermissionSet
	expiresAt time.Time
}

// InMemoryPermissionCache is a thread-safe TTL cache for unit tests and single-instance dev mode.
type InMemoryPermissionCache struct {
	mu      sync.RWMutex
	entries map[string]memPermEntry
	now     func() time.Time
}

// NewInMemoryPermissionCache creates an InMemoryPermissionCache.
func NewInMemoryPermissionCache() *InMemoryPermissionCache {
	return &InMemoryPermissionCache{
		entries: make(map[string]memPermEntry),
		now:     time.Now,
	}
}

func permCacheKey(connectorID, userID string) string {
	return "fde:perm:" + connectorID + ":" + userID
}

func (c *InMemoryPermissionCache) Get(_ context.Context, connectorID, userID string) (*PermissionSet, bool, error) {
	key := permCacheKey(connectorID, userID)
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if c.now().After(entry.expiresAt) {
		c.mu.Lock()
		delete(c.entries, key)
		c.mu.Unlock()
		return nil, false, nil
	}
	return clonePermissionSet(entry.set), true, nil
}

func (c *InMemoryPermissionCache) Set(_ context.Context, set *PermissionSet, ttl time.Duration) error {
	if set == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = DefaultPermissionCacheTTL
	}
	key := permCacheKey(set.ConnectorID, set.UserID)
	c.mu.Lock()
	c.entries[key] = memPermEntry{
		set:       clonePermissionSet(set),
		expiresAt: c.now().Add(ttl),
	}
	c.mu.Unlock()
	return nil
}

func (c *InMemoryPermissionCache) Invalidate(_ context.Context, connectorID, userID string) error {
	c.mu.Lock()
	delete(c.entries, permCacheKey(connectorID, userID))
	c.mu.Unlock()
	return nil
}

// RedisPermissionCache stores per-connector permission sets at key fde:perm:{connector_id}:{user_id}.
type RedisPermissionCache struct {
	client redis.UniversalClient
}

// NewRedisPermissionCache creates a Redis-backed PermissionCache.
func NewRedisPermissionCache(client redis.UniversalClient) *RedisPermissionCache {
	return &RedisPermissionCache{client: client}
}

func (c *RedisPermissionCache) Get(ctx context.Context, connectorID, userID string) (*PermissionSet, bool, error) {
	raw, err := c.client.Get(ctx, permCacheKey(connectorID, userID)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var set PermissionSet
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return nil, false, err
	}
	return &set, true, nil
}

func (c *RedisPermissionCache) Set(ctx context.Context, set *PermissionSet, ttl time.Duration) error {
	if set == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = DefaultPermissionCacheTTL
	}
	b, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, permCacheKey(set.ConnectorID, set.UserID), string(b), ttl).Err()
}

func (c *RedisPermissionCache) Invalidate(ctx context.Context, connectorID, userID string) error {
	return c.client.Del(ctx, permCacheKey(connectorID, userID)).Err()
}

// PermissionClient queries business systems' getUserPermissions endpoints via connectors,
// caches lazily per connector, bypasses cache live on high-risk writes, isolates keys with
// <connector_id>::<perm_key>, extracts optional data_scopes, and enforces Fail-Closed semantics.
type PermissionClient struct {
	httpClient *http.Client
	cel        *celengine.Engine
	downstream DownstreamAuthProvider
	cache      PermissionCache
}

// NewPermissionClient constructs a federated PermissionClient.
func NewPermissionClient(httpClient *http.Client, cel *celengine.Engine, downstream DownstreamAuthProvider, cache PermissionCache) *PermissionClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	if cache == nil {
		cache = NewInMemoryPermissionCache()
	}
	return &PermissionClient{
		httpClient: httpClient,
		cel:        cel,
		downstream: downstream,
		cache:      cache,
	}
}

// InvalidateCache removes cached permissions for (connectorID, userID), e.g. from a business permission-change webhook.
func (pc *PermissionClient) InvalidateCache(ctx context.Context, connectorID, userID string) error {
	if pc.cache == nil {
		return nil
	}
	return pc.cache.Invalidate(ctx, connectorID, userID)
}

// FetchPermissions lazily loads a user's federated permission keys from conn.PermissionProvider.
// When bypassCache is true (mandatory on high-risk write confirmations), it ALWAYS calls the live upstream API.
// Fail-Closed: any upstream/network/CEL error returns ErrPermissionProviderFailed and NEVER falls back to stale cache.
func (pc *PermissionClient) FetchPermissions(ctx context.Context, conn pack.Connector, principal *Principal, bypassCache bool) (*PermissionSet, error) {
	if principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return nil, fmt.Errorf("%w: missing principal", ErrPermissionProviderFailed)
	}
	if conn.PermissionProvider == nil {
		return nil, fmt.Errorf("%w: connector %q has no permission_provider configured", ErrPermissionProviderFailed, conn.ID)
	}
	ep, ok := conn.Endpoints[conn.PermissionProvider.EndpointID]
	if !ok {
		return nil, fmt.Errorf("%w: connector %q missing endpoint %q", ErrPermissionProviderFailed, conn.ID, conn.PermissionProvider.EndpointID)
	}
	if ep.Kind != pack.EndpointKindQuery {
		return nil, fmt.Errorf("%w: permission_provider endpoint %q must be query", ErrPermissionProviderFailed, ep.ID)
	}
	if pc.cel == nil {
		return nil, fmt.Errorf("%w: cel engine not configured", ErrPermissionProviderFailed)
	}

	if !bypassCache && pc.cache != nil {
		if cached, hit, err := pc.cache.Get(ctx, conn.ID, principal.Sub); err == nil && hit {
			return cached, nil
		}
	}

	targetURL := strings.TrimRight(conn.BaseURL, "/") + ep.Path
	method := ep.Method
	if method == "" {
		method = http.MethodGet
	}

	req, err := http.NewRequestWithContext(ctx, method, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrPermissionProviderFailed, err)
	}
	q := req.URL.Query()
	q.Set("user_id", principal.Sub)
	req.URL.RawQuery = q.Encode()

	for k, v := range ep.Headers {
		req.Header.Set(k, v)
	}
	if pc.downstream != nil {
		if err := pc.downstream.Apply(ctx, req, conn, principal); err != nil {
			return nil, fmt.Errorf("%w: downstream auth: %v", ErrPermissionProviderFailed, err)
		}
	}

	resp, err := pc.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: upstream request: %v", ErrPermissionProviderFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: upstream status %d", ErrPermissionProviderFailed, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPermissionRespBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %v", ErrPermissionProviderFailed, err)
	}

	var parsedResp any
	if err := json.Unmarshal(body, &parsedResp); err != nil {
		return nil, fmt.Errorf("%w: decode json: %v", ErrPermissionProviderFailed, err)
	}

	evalCtx := celengine.EvalContext{
		User: map[string]any{
			"sub":     principal.Sub,
			"site_id": principal.SiteID,
		},
		Resp: parsedResp,
	}

	permProg, err := pc.cel.Compile(conn.PermissionProvider.PermissionsExpr, celengine.KindAny)
	if err != nil {
		return nil, fmt.Errorf("%w: compile permissions_expr: %v", ErrPermissionProviderFailed, err)
	}
	rawPerms, err := permProg.EvalStringSlice(evalCtx)
	if err != nil {
		return nil, fmt.Errorf("%w: eval permissions_expr: %v", ErrPermissionProviderFailed, err)
	}

	isolated := make([]string, 0, len(rawPerms))
	seen := make(map[string]struct{}, len(rawPerms))
	for _, rk := range rawPerms {
		rk = strings.TrimSpace(rk)
		if rk == "" {
			continue
		}
		qk := QualifyPermissionKey(conn.ID, rk)
		if _, dup := seen[qk]; !dup {
			seen[qk] = struct{}{}
			isolated = append(isolated, qk)
		}
	}

	var dataScopes map[string][]string
	if expr := strings.TrimSpace(conn.PermissionProvider.DataScopesExpr); expr != "" {
		dsVal, err := pc.cel.Eval(expr, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("%w: eval data_scopes_expr: %v", ErrPermissionProviderFailed, err)
		}
		dataScopes, err = toDataScopes(dsVal)
		if err != nil {
			return nil, fmt.Errorf("%w: parse data_scopes: %v", ErrPermissionProviderFailed, err)
		}
	}

	set := &PermissionSet{
		ConnectorID: conn.ID,
		UserID:      principal.Sub,
		Permissions: isolated,
		DataScopes:  dataScopes,
		FetchedAt:   time.Now().UTC(),
	}

	if pc.cache != nil {
		ttl := DefaultPermissionCacheTTL
		if conn.PermissionProvider.CacheTTLSeconds > 0 {
			ttl = time.Duration(conn.PermissionProvider.CacheTTLSeconds) * time.Second
		}
		_ = pc.cache.Set(ctx, set, ttl)
	}

	return set, nil
}

// CheckCapabilityAccess verifies a user's federated permission keys for a capability.
// When forApproval is true, it checks ApprovalPermissions and ALWAYS forces bypassCache=true
// (live upstream re-check on high-risk write confirmation per spec §3.5).
func (pc *PermissionClient) CheckCapabilityAccess(ctx context.Context, p *pack.Pack, capID string, principal *Principal, forApproval, bypassCache bool) (*PermissionSet, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrPermissionProviderFailed)
	}
	cap, ok := p.Capabilities[capID]
	if !ok {
		return nil, fmt.Errorf("%w: unknown capability %q", ErrPermissionDenied, capID)
	}

	req := cap.RequiredPermissions
	if forApproval {
		req = cap.ApprovalPermissions
		bypassCache = true // Mandatory live re-check on high-risk write confirmation.
	}
	if len(req.Keys) == 0 {
		return &PermissionSet{UserID: principal.Sub}, nil
	}

	connID := req.ConnectorID
	if connID == "" {
		// Derive connector from first qualified key "<connector_id>::<perm_key>" if present.
		if idx := strings.Index(req.Keys[0], "::"); idx > 0 {
			connID = req.Keys[0][:idx]
		}
	}
	conn, ok := p.Connectors[connID]
	if !ok {
		return nil, fmt.Errorf("%w: connector %q not found for capability %q", ErrPermissionProviderFailed, connID, capID)
	}

	pset, err := pc.FetchPermissions(ctx, conn, principal, bypassCache)
	if err != nil {
		return nil, err
	}
	if !pset.Satisfies(conn.ID, req) {
		return pset, fmt.Errorf("%w: user %q lacks required permissions on connector %q for %q", ErrPermissionDenied, principal.Sub, conn.ID, capID)
	}
	return pset, nil
}

func toDataScopes(raw any) (map[string][]string, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected map for data_scopes, got %T", raw)
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		switch vals := v.(type) {
		case []string:
			out[k] = append([]string(nil), vals...)
		case []any:
			sl := make([]string, 0, len(vals))
			for _, elem := range vals {
				sl = append(sl, fmt.Sprint(elem))
			}
			out[k] = sl
		case string:
			out[k] = []string{vals}
		default:
			return nil, fmt.Errorf("unsupported data_scopes[%q] type %T", k, v)
		}
	}
	return out, nil
}

func clonePermissionSet(src *PermissionSet) *PermissionSet {
	if src == nil {
		return nil
	}
	cp := &PermissionSet{
		ConnectorID: src.ConnectorID,
		UserID:      src.UserID,
		Permissions: append([]string(nil), src.Permissions...),
		FetchedAt:   src.FetchedAt,
	}
	if src.DataScopes != nil {
		cp.DataScopes = make(map[string][]string, len(src.DataScopes))
		for k, v := range src.DataScopes {
			cp.DataScopes[k] = append([]string(nil), v...)
		}
	}
	return cp
}
