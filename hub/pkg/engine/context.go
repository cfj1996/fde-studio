package engine

import (
	"strings"
	"time"
)

// DefaultFocusStackCap bounds the number of historical FocusItem entries retained per session.
const DefaultFocusStackCap = 20

// FocusItem captures a focused business object in the current conversation session.
type FocusItem struct {
	PackID    string         `json:"pack_id"`
	ObjectID  string         `json:"object_id"`
	Key       string         `json:"key"`
	Display   string         `json:"display"`
	Fields    map[string]any `json:"fields"`
	FetchedAt time.Time      `json:"fetched_at"`
}

// SessionContext maintains the active focus object, bounded focus history stack,
// optional focus TTL, and runtime environment parameters (such as shop_id).
type SessionContext struct {
	ActiveFocus *FocusItem     `json:"active_focus,omitempty"`
	FocusStack  []FocusItem    `json:"focus_stack,omitempty"`
	EnvParams   map[string]any `json:"env_params,omitempty"`
	FocusTTL    time.Duration  `json:"focus_ttl,omitempty"`
}

// PushFocus deep-clones item.Fields, sets ActiveFocus, and appends/deduplicates the item
// onto the bounded FocusStack (capped at DefaultFocusStackCap).
func (s *SessionContext) PushFocus(item FocusItem) {
	if s == nil {
		return
	}
	activeCopy := cloneFocusItem(item)
	stackCopy := cloneFocusItem(item)
	s.ActiveFocus = &activeCopy

	filtered := make([]FocusItem, 0, len(s.FocusStack)+1)
	for _, existing := range s.FocusStack {
		if sameFocusTarget(existing, stackCopy) {
			continue
		}
		filtered = append(filtered, existing)
	}
	filtered = append(filtered, stackCopy)
	if len(filtered) > DefaultFocusStackCap {
		trimmed := make([]FocusItem, DefaultFocusStackCap)
		copy(trimmed, filtered[len(filtered)-DefaultFocusStackCap:])
		filtered = trimmed
	}
	s.FocusStack = filtered
}

// ResolveFromContext resolves an x-from-context reference ("<object_id>.<field>",
// optional "<pack_id>:<object_id>.<field>", or an EnvParams key) against the session.
// When ActiveFocus carries a PackID, stack fallback is confined to that pack to prevent
// cross-pack object collisions.
func (s *SessionContext) ResolveFromContext(ref string) (any, bool) {
	return s.ResolveFromContextAt("", ref, time.Now())
}

// ResolveFromContextForPack resolves ref strictly within packID's object namespace
// (or from EnvParams for non-object context parameters).
func (s *SessionContext) ResolveFromContextForPack(packID, ref string) (any, bool) {
	return s.ResolveFromContextAt(packID, ref, time.Now())
}

// ResolveFromContextAt resolves ref at an explicit timestamp now so callers and tests
// can deterministically enforce FocusTTL expiration.
func (s *SessionContext) ResolveFromContextAt(packID, ref string, now time.Time) (any, bool) {
	if s == nil {
		return nil, false
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, false
	}
	targetPack := strings.TrimSpace(packID)
	if colon := strings.IndexByte(ref, ':'); colon > 0 {
		prefix := strings.TrimSpace(ref[:colon])
		rest := strings.TrimSpace(ref[colon+1:])
		if targetPack != "" && prefix != targetPack {
			return nil, false
		}
		targetPack = prefix
		ref = rest
		if ref == "" {
			return nil, false
		}
	}

	if dot := strings.LastIndexByte(ref, '.'); dot > 0 && dot < len(ref)-1 {
		objID := ref[:dot]
		field := ref[dot+1:]
		if val, ok := s.resolveFocusField(targetPack, objID, field, now); ok {
			return val, true
		}
		if val, ok := s.lookupEnvParam(ref); ok {
			return val, true
		}
		if strings.HasPrefix(ref, "env.") {
			if val, ok := s.lookupEnvParam(strings.TrimPrefix(ref, "env.")); ok {
				return val, true
			}
		}
		return nil, false
	}
	return s.lookupEnvParam(ref)
}

func (s *SessionContext) resolveFocusField(packID, objID, field string, now time.Time) (any, bool) {
	effectivePack := packID
	if effectivePack == "" && s.ActiveFocus != nil && s.ActiveFocus.PackID != "" {
		effectivePack = s.ActiveFocus.PackID
	}
	latest, found := s.findLatestFocusItem(effectivePack, objID)
	if !found || isFocusExpired(latest, now, s.FocusTTL) {
		return nil, false
	}
	return extractFocusField(latest, field)
}

func (s *SessionContext) findLatestFocusItem(packID, objID string) (FocusItem, bool) {
	if s.ActiveFocus != nil && matchesFocusScope(*s.ActiveFocus, packID, objID) {
		return *s.ActiveFocus, true
	}
	for i := len(s.FocusStack) - 1; i >= 0; i-- {
		if matchesFocusScope(s.FocusStack[i], packID, objID) {
			return s.FocusStack[i], true
		}
	}
	return FocusItem{}, false
}

func matchesFocusScope(item FocusItem, packID, objID string) bool {
	if item.ObjectID != objID {
		return false
	}
	return packID == "" || item.PackID == packID
}

func extractFocusField(item FocusItem, field string) (any, bool) {
	if item.Fields != nil {
		if v, ok := item.Fields[field]; ok && v != nil {
			return deepCloneValue(v), true
		}
	}
	if field == "id" && item.Key != "" {
		return item.Key, true
	}
	return nil, false
}

func isFocusExpired(item FocusItem, now time.Time, ttl time.Duration) bool {
	if ttl <= 0 || item.FetchedAt.IsZero() || now.IsZero() {
		return false
	}
	return now.Sub(item.FetchedAt) > ttl
}

func (s *SessionContext) lookupEnvParam(key string) (any, bool) {
	if len(s.EnvParams) == 0 || key == "" {
		return nil, false
	}
	if v, ok := s.EnvParams[key]; ok && v != nil {
		return deepCloneValue(v), true
	}
	return nil, false
}

func (s *SessionContext) envParamsClone() map[string]any {
	if s == nil || len(s.EnvParams) == 0 {
		return map[string]any{}
	}
	return deepCloneMap(s.EnvParams)
}

func (s *SessionContext) toCELMap(packID string) map[string]any {
	return s.toCELMapAt(packID, time.Now())
}

func (s *SessionContext) toCELMapAt(packID string, now time.Time) map[string]any {
	if s == nil {
		return map[string]any{"env": map[string]any{}}
	}
	envCopy := s.envParamsClone()
	out := make(map[string]any, len(envCopy)+2)
	for k, v := range envCopy {
		out[k] = v
	}
	out["env"] = deepCloneMap(envCopy)
	if s.ActiveFocus != nil && (packID == "" || s.ActiveFocus.PackID == packID) && !isFocusExpired(*s.ActiveFocus, now, s.FocusTTL) {
		out["active_focus"] = map[string]any{
			"pack_id":   s.ActiveFocus.PackID,
			"object_id": s.ActiveFocus.ObjectID,
			"key":       s.ActiveFocus.Key,
			"display":   s.ActiveFocus.Display,
			"fields":    nonNilMap(deepCloneMap(s.ActiveFocus.Fields)),
		}
	}
	return out
}

func cloneFocusItem(item FocusItem) FocusItem {
	cp := item
	cp.Fields = deepCloneMap(item.Fields)
	return cp
}

func sameFocusTarget(a, b FocusItem) bool {
	return a.PackID == b.PackID && a.ObjectID == b.ObjectID && a.Key == b.Key
}
