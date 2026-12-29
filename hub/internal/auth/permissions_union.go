package auth

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

// CheckPermissionRequirement evaluates a single- or multi-connector PermissionRequirement
// (Match="ALL" default or "ANY") across every referenced connector's PermissionProvider (Fail-Closed).
func (pc *PermissionClient) CheckPermissionRequirement(
	ctx context.Context,
	p *pack.Pack,
	req pack.PermissionRequirement,
	principal *Principal,
	bypassCache bool,
) (*PermissionSet, error) {
	if principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return nil, fmt.Errorf("%w: missing principal", ErrPermissionProviderFailed)
	}
	qKeys := req.QualifiedKeys()
	if len(qKeys) == 0 {
		return &PermissionSet{UserID: principal.Sub, FetchedAt: time.Now().UTC()}, nil
	}
	if p == nil {
		return nil, fmt.Errorf("%w: nil pack", ErrPermissionProviderFailed)
	}

	byConn := make(map[string][]string)
	for _, qk := range qKeys {
		connID := strings.TrimSpace(req.ConnectorID)
		if idx := strings.Index(qk, "::"); idx > 0 {
			connID = strings.TrimSpace(qk[:idx])
		}
		if connID == "" {
			return nil, fmt.Errorf("%w: permission key %q missing connector prefix", ErrPermissionProviderFailed, qk)
		}
		byConn[connID] = append(byConn[connID], qk)
	}

	connIDs := make([]string, 0, len(byConn))
	for cid := range byConn {
		connIDs = append(connIDs, cid)
	}
	sort.Strings(connIDs)

	matchAny := strings.EqualFold(strings.TrimSpace(req.Match), "ANY")
	merged := &PermissionSet{
		UserID:    principal.Sub,
		FetchedAt: time.Now().UTC(),
	}
	if len(connIDs) == 1 {
		merged.ConnectorID = connIDs[0]
	}
	permSeen := make(map[string]struct{})
	matchedAny := false
	var lastProviderErr error

	for _, cid := range connIDs {
		conn, ok := p.Connectors[cid]
		if !ok {
			err := fmt.Errorf("%w: connector %q not found", ErrPermissionProviderFailed, cid)
			if matchAny {
				lastProviderErr = err
				continue
			}
			return nil, err
		}
		if conn.ID == "" {
			conn.ID = cid
		}
		pset, err := pc.FetchPermissions(ctx, conn, principal, bypassCache)
		if err != nil {
			if matchAny {
				lastProviderErr = err
				continue
			}
			return nil, err
		}
		mergePermissionSet(merged, pset, permSeen)
		subReq := pack.PermissionRequirement{
			ConnectorID: cid,
			Match:       req.Match,
			Keys:        byConn[cid],
		}
		if pset.Satisfies(cid, subReq) {
			if matchAny {
				matchedAny = true
				break
			}
		} else if !matchAny {
			return merged, fmt.Errorf("%w: user %q lacks required permissions on connector %q", ErrPermissionDenied, principal.Sub, cid)
		}
	}

	if matchAny && !matchedAny {
		if lastProviderErr != nil {
			return nil, lastProviderErr
		}
		return merged, fmt.Errorf("%w: user %q lacks any required permissions", ErrPermissionDenied, principal.Sub)
	}
	return merged, nil
}

func mergePermissionSet(dst, src *PermissionSet, seen map[string]struct{}) {
	if dst == nil || src == nil {
		return
	}
	for _, perm := range src.Permissions {
		if _, dup := seen[perm]; dup {
			continue
		}
		seen[perm] = struct{}{}
		dst.Permissions = append(dst.Permissions, perm)
	}
	if len(src.DataScopes) > 0 {
		if dst.DataScopes == nil {
			dst.DataScopes = make(map[string][]string, len(src.DataScopes))
		}
		for k, vals := range src.DataScopes {
			existing := dst.DataScopes[k]
			valSeen := make(map[string]struct{}, len(existing))
			for _, ev := range existing {
				valSeen[ev] = struct{}{}
			}
			for _, v := range vals {
				if _, dup := valSeen[v]; !dup {
					valSeen[v] = struct{}{}
					existing = append(existing, v)
				}
			}
			dst.DataScopes[k] = existing
		}
	}
}
