package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const maxValueSetCacheEntries = 1024

// ValueSetOption represents a single selectable option loaded from a dynamic remote value_set.
type ValueSetOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type valueSetCacheKey struct {
	tenantID     string
	upstreamUser string
	fdeUserID    string
	policyEpoch  int64
	valueSetID   string
	envDigest    string
}

type valueSetCacheEntry struct {
	options   []ValueSetOption
	expiresAt time.Time
}

type valueSetPageEntry struct {
	page      ValueSetPage
	expiresAt time.Time
}

// ValueSetCache loads and caches remote BizPack value_sets with per-tenant/user isolation and TTL expiry.
type ValueSetCache struct {
	pack *bizpack.Pack
	exec *RequestExecutor
	now  func() time.Time
	sets map[string]*bizpack.ValueSet

	mu      sync.Mutex
	entries map[valueSetCacheKey]valueSetCacheEntry
	pages   map[valueSetCacheKey]valueSetPageEntry
}

// NewValueSetCache constructs a concurrency-safe ValueSetCache bound to pack and exec.
func NewValueSetCache(p *bizpack.Pack, exec *RequestExecutor, now func() time.Time) *ValueSetCache {
	if now == nil {
		if exec != nil && exec.cfg.Now != nil {
			now = exec.cfg.Now
		} else {
			now = time.Now
		}
	}
	sets := make(map[string]*bizpack.ValueSet)
	if p != nil {
		for i := range p.ValueSets {
			cp := p.ValueSets[i]
			sets[cp.ID] = &cp
		}
	}
	return &ValueSetCache{
		pack:    p,
		exec:    exec,
		now:     now,
		sets:    sets,
		entries: make(map[valueSetCacheKey]valueSetCacheEntry),
	}
}

// Options loads valueSetID for principal p, enforcing effect=="read" on load_request and serving
// cloned slices from the TTL cache keyed by (tenantID, upstreamUser/fdeUserID, valueSetID).
func (v *ValueSetCache) Options(ctx context.Context, p Principal, valueSetID string, envCtx map[string]any) ([]ValueSetOption, error) {
	if v == nil || v.pack == nil || v.exec == nil {
		return nil, errors.New("engine: value_set cache is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	vs, ok := v.sets[valueSetID]
	if !ok {
		return nil, fmt.Errorf("engine: unknown value_set %q", valueSetID)
	}
	req, ok := v.exec.requests[vs.LoadRequest]
	if !ok {
		return nil, fmt.Errorf("engine: value_set %q references unknown load_request %q", vs.ID, vs.LoadRequest)
	}
	if req.Effect != "read" {
		return nil, fmt.Errorf("engine: value_set %q load_request %q must have effect: read, got %q", vs.ID, req.ID, req.Effect)
	}
	if err := v.exec.checkKillSwitch(ctx, p, req); err != nil {
		return nil, err
	}

	ttl := time.Duration(vs.CacheTTLS) * time.Second
	cacheKey := valueSetCacheKey{
		tenantID:     p.TenantID,
		upstreamUser: p.UpstreamUser,
		fdeUserID:    p.FDEUserID,
		policyEpoch:  p.PolicyEpoch,
		valueSetID:   valueSetID,
		envDigest:    canonicalEnvDigest(envCtx),
	}
	if ttl > 0 {
		if cached, hit := v.getCached(cacheKey); hit {
			return cached, nil
		}
	}

	res, err := v.exec.Execute(ctx, p, req.ID, nil, envCtx, "")
	if err != nil {
		return nil, err
	}
	options, err := v.extractOptions(ctx, vs, res.Data, envCtx)
	if err != nil {
		return nil, err
	}
	if ttl > 0 {
		v.putCached(cacheKey, options, v.now().Add(ttl))
	}
	return cloneValueSetOptions(options), nil
}

func (v *ValueSetCache) getCached(key valueSetCacheKey) ([]ValueSetOption, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.entries[key]
	if !ok {
		return nil, false
	}
	if !v.now().Before(entry.expiresAt) {
		delete(v.entries, key)
		return nil, false
	}
	return cloneValueSetOptions(entry.options), true
}

func (v *ValueSetCache) putCached(key valueSetCacheKey, opts []ValueSetOption, expiresAt time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.entries) >= maxValueSetCacheEntries {
		now := v.now()
		for k, e := range v.entries {
			if !now.Before(e.expiresAt) {
				delete(v.entries, k)
			}
		}
		if len(v.entries) >= maxValueSetCacheEntries {
			for k := range v.entries {
				delete(v.entries, k)
				break
			}
		}
	}
	v.entries[key] = valueSetCacheEntry{
		options:   cloneValueSetOptions(opts),
		expiresAt: expiresAt,
	}
}

func (v *ValueSetCache) extractOptions(ctx context.Context, vs *bizpack.ValueSet, data any, envCtx map[string]any) ([]ValueSetOption, error) {
	envMap := nonNilMap(envCtx)
	rawItems := data
	if strings.TrimSpace(vs.ItemsExpr) != "" {
		vars := map[string]any{
			"data": data,
			"resp": map[string]any{"data": data},
			"ctx":  envMap,
		}
		var err error
		rawItems, err = v.exec.eval.Eval(ctx, vs.ItemsExpr, vars)
		if err != nil {
			return nil, fmt.Errorf("engine: value_set %q eval items_expr: %w", vs.ID, err)
		}
	}
	items, err := valueSetItemsSlice(rawItems)
	if err != nil {
		return nil, fmt.Errorf("engine: value_set %q items: %w", vs.ID, err)
	}
	out := make([]ValueSetOption, 0, len(items))
	for i, item := range items {
		itemVars := map[string]any{
			"item": item,
			"data": data,
			"ctx":  envMap,
		}
		val, err := v.exec.eval.Eval(ctx, vs.ValueExpr, itemVars)
		if err != nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] value_expr: %w", vs.ID, i, err)
		}
		if val == nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] value_expr evaluated to null", vs.ID, i)
		}
		lbl, err := v.exec.eval.Eval(ctx, vs.LabelExpr, itemVars)
		if err != nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] label_expr: %w", vs.ID, i, err)
		}
		if lbl == nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] label_expr evaluated to null", vs.ID, i)
		}
		out = append(out, ValueSetOption{
			Value: formatScalarString(val),
			Label: formatScalarString(lbl),
		})
	}
	return out, nil
}

func valueSetItemsSlice(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	switch tv := v.(type) {
	case []any:
		return tv, nil
	case []map[string]any:
		out := make([]any, len(tv))
		for i, m := range tv {
			out[i] = m
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected list, got %T", v)
	}
}

func cloneValueSetOptions(in []ValueSetOption) []ValueSetOption {
	if in == nil {
		return nil
	}
	cp := make([]ValueSetOption, len(in))
	copy(cp, in)
	return cp
}

func canonicalEnvDigest(envCtx map[string]any) string {
	if len(envCtx) == 0 {
		return ""
	}
	keys := sortedStringKeys(envCtx)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(formatScalarString(envCtx[k]))
		sb.WriteByte('\x00')
	}
	return sb.String()
}
