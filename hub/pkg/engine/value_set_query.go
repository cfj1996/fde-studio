package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// ValueSetQuery specifies remote search, lazy tree expansion, pagination, ID resolution, and cascading deps.
type ValueSetQuery struct {
	Query    string            `json:"q,omitempty"`
	ParentID string            `json:"parent_id,omitempty"`
	Cursor   string            `json:"cursor,omitempty"`
	Limit    int               `json:"limit,omitempty"`
	IDs      []string          `json:"ids,omitempty"`
	Deps     map[string]string `json:"deps,omitempty"`
}

// ValueSetItem represents one option or lazy tree node returned by ValueSetCache.Query.
type ValueSetItem struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Path        string `json:"path,omitempty"`
	HasChildren bool   `json:"has_children,omitempty"`
}

// ValueSetPage is a paginated response for remote select, tree_lazy, cascader, or ID resolution.
type ValueSetPage struct {
	Items      []ValueSetItem `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	HasMore    bool           `json:"has_more"`
}

// Query executes a tenant/user/policy-epoch isolated value_set lookup supporting
// remote keyword search, lazy tree parent expansion, ID label resolution, and cascading deps.
func (v *ValueSetCache) Query(ctx context.Context, p Principal, valueSetID string, q ValueSetQuery, envCtx ...map[string]any) (*ValueSetPage, error) {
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
	var envMap map[string]any
	if len(envCtx) > 0 {
		envMap = envCtx[0]
	}

	reqID, params := selectValueSetRequest(vs, q)
	req, ok := v.exec.requests[reqID]
	if !ok {
		return nil, fmt.Errorf("engine: value_set %q references unknown request %q", vs.ID, reqID)
	}
	if req.Effect != "read" {
		return nil, fmt.Errorf("engine: value_set %q request %q must have effect: read", vs.ID, req.ID)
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
		valueSetID:   valueSetID + "|" + reqID + "|" + canonicalEnvDigest(params),
		envDigest:    canonicalEnvDigest(envMap),
	}
	if ttl > 0 && len(q.IDs) == 0 {
		if cached, hit := v.getCachedPage(cacheKey); hit {
			return cached, nil
		}
	}

	res, err := v.exec.Execute(ctx, p, req.ID, params, envMap, "")
	if err != nil {
		return nil, err
	}
	items, err := v.extractQueryItems(ctx, vs, res.Data, envMap)
	if err != nil {
		return nil, err
	}
	// If backend returned full list for flat mode, filter client-side by query/ids cleanly.
	items = filterFallbackItems(vs, reqID, items, q)
	page := paginateValueSetItems(items, q.Limit)
	if ttl > 0 && len(q.IDs) == 0 {
		v.putCachedPage(cacheKey, page, v.now().Add(ttl))
	}
	return page, nil
}

func selectValueSetRequest(vs *bizpack.ValueSet, q ValueSetQuery) (string, map[string]any) {
	params := make(map[string]any)
	for k, val := range q.Deps {
		if strings.TrimSpace(val) != "" {
			params[k] = val
		}
	}
	if q.Limit > 0 {
		if q.Limit > 100 {
			params["limit"] = 100
		} else {
			params["limit"] = q.Limit
		}
	}
	if strings.TrimSpace(q.Cursor) != "" {
		params["cursor"] = strings.TrimSpace(q.Cursor)
	}
	if len(q.IDs) > 0 && strings.TrimSpace(vs.ResolveRequest) != "" {
		params["ids"] = strings.Join(q.IDs, ",")
		return vs.ResolveRequest, params
	}
	if strings.TrimSpace(q.Query) != "" && strings.TrimSpace(vs.SearchRequest) != "" {
		params["q"] = strings.TrimSpace(q.Query)
		return vs.SearchRequest, params
	}
	if strings.TrimSpace(q.ParentID) != "" {
		parentKey := strings.TrimSpace(vs.ParentParam)
		if parentKey == "" {
			parentKey = "parent_id"
		}
		params[parentKey] = strings.TrimSpace(q.ParentID)
	}
	return vs.LoadRequest, params
}

func (v *ValueSetCache) extractQueryItems(ctx context.Context, vs *bizpack.ValueSet, data any, envCtx map[string]any) ([]ValueSetItem, error) {
	envMap := nonNilMap(envCtx)
	rawItems := data
	if strings.TrimSpace(vs.ItemsExpr) != "" {
		vars := map[string]any{"data": data, "resp": map[string]any{"data": data}, "ctx": envMap}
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
	out := make([]ValueSetItem, 0, len(items))
	for i, item := range items {
		vars := map[string]any{"item": item, "data": data, "ctx": envMap}
		val, err := v.exec.eval.Eval(ctx, vs.ValueExpr, vars)
		if err != nil || val == nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] value_expr failed", vs.ID, i)
		}
		lbl, err := v.exec.eval.Eval(ctx, vs.LabelExpr, vars)
		if err != nil || lbl == nil {
			return nil, fmt.Errorf("engine: value_set %q item[%d] label_expr failed", vs.ID, i)
		}
		entry := ValueSetItem{Value: formatScalarString(val), Label: formatScalarString(lbl)}
		if strings.TrimSpace(vs.PathExpr) != "" {
			if pVal, err := v.exec.eval.Eval(ctx, vs.PathExpr, vars); err == nil && pVal != nil {
				entry.Path = formatScalarString(pVal)
			}
		}
		if strings.TrimSpace(vs.HasChildrenExpr) != "" {
			if hc, err := v.exec.eval.EvalBool(ctx, vs.HasChildrenExpr, vars); err == nil {
				entry.HasChildren = hc
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func filterFallbackItems(vs *bizpack.ValueSet, reqID string, items []ValueSetItem, q ValueSetQuery) []ValueSetItem {
	if len(q.IDs) > 0 && reqID != vs.ResolveRequest {
		want := make(map[string]bool, len(q.IDs))
		for _, id := range q.IDs {
			want[id] = true
		}
		filtered := make([]ValueSetItem, 0, len(q.IDs))
		for _, it := range items {
			if want[it.Value] {
				filtered = append(filtered, it)
			}
		}
		return filtered
	}
	if strings.TrimSpace(q.Query) != "" && reqID != vs.SearchRequest {
		needle := strings.ToLower(strings.TrimSpace(q.Query))
		filtered := make([]ValueSetItem, 0, len(items))
		for _, it := range items {
			if strings.Contains(strings.ToLower(it.Label), needle) || strings.Contains(strings.ToLower(it.Value), needle) {
				filtered = append(filtered, it)
			}
		}
		return filtered
	}
	return items
}

func paginateValueSetItems(items []ValueSetItem, limit int) *ValueSetPage {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if len(items) > limit {
		return &ValueSetPage{Items: items[:limit], HasMore: true}
	}
	return &ValueSetPage{Items: items, HasMore: false}
}

func (v *ValueSetCache) getCachedPage(key valueSetCacheKey) (*ValueSetPage, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pages == nil {
		return nil, false
	}
	entry, ok := v.pages[key]
	if !ok || !v.now().Before(entry.expiresAt) {
		delete(v.pages, key)
		return nil, false
	}
	cp := append([]ValueSetItem(nil), entry.page.Items...)
	return &ValueSetPage{Items: cp, NextCursor: entry.page.NextCursor, HasMore: entry.page.HasMore}, true
}

func (v *ValueSetCache) putCachedPage(key valueSetCacheKey, page *ValueSetPage, expiresAt time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pages == nil {
		v.pages = make(map[valueSetCacheKey]valueSetPageEntry)
	}
	if len(v.pages) >= maxValueSetCacheEntries {
		for k := range v.pages {
			delete(v.pages, k)
			break
		}
	}
	cp := append([]ValueSetItem(nil), page.Items...)
	v.pages[key] = valueSetPageEntry{
		page:      ValueSetPage{Items: cp, NextCursor: page.NextCursor, HasMore: page.HasMore},
		expiresAt: expiresAt,
	}
}
