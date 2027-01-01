package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	maxAccessibleTopOps     = 8
	maxAccessibleDomainTags = 12
)

// AccessibleOpSummary is a compact capability summary returned in the accessible pack catalog
// for fast Stage-1 cross-pack routing without loading full schemas or per-pack permissions.
type AccessibleOpSummary struct {
	OpID        string `json:"op_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Role        string `json:"role,omitempty"`
	Kind        string `json:"kind"` // "read" | "write"
	ObjectID    string `json:"object_id,omitempty"`
	Domain      string `json:"domain,omitempty"`
}

// AccessiblePackItem summarizes one BizPack accessible to an authenticated employee
// via either an active prod slot or an explicit candidate tester assignment.
type AccessiblePackItem struct {
	PackID         string                `json:"pack_id"`
	Title          string                `json:"title"`
	Version        string                `json:"version"`
	Slot           string                `json:"slot"`
	OAuthConnected bool                  `json:"oauth_connected"`
	Description    string                `json:"description,omitempty"`
	DomainTags     []string              `json:"domain_tags,omitempty"`
	TopOps         []AccessibleOpSummary `json:"top_ops,omitempty"`
}

type routedSlotEntry struct {
	packID   string
	version  string
	slotName string
}

// ListAccessiblePacks returns all packs in tenantID that have an active prod version
// or a candidate version explicitly assigned to fdeUserID, enriched with manifest metadata,
// compact routing summaries (domain_tags + up to 8 top_ops), and OAuth status in O(1) DB round-trips.
func (s *RuntimeService) ListAccessiblePacks(ctx context.Context, tenantID, fdeUserID string) ([]AccessiblePackItem, error) {
	tid := strings.TrimSpace(tenantID)
	uid := strings.TrimSpace(fdeUserID)
	if tid == "" || uid == "" {
		return nil, fmt.Errorf("%w: tenant_id and fde_user_id are required", ErrInvalidInput)
	}

	slots, err := s.stores.Packs.ListSlots(ctx, tid)
	if err != nil {
		return nil, err
	}

	routed := make([]routedSlotEntry, 0, len(slots))
	refs := make([]PackVersionRef, 0, len(slots))
	for i := range slots {
		ver, slotName, routeErr := ResolveRoute(&slots[i], uid)
		if routeErr != nil {
			if errors.Is(routeErr, ErrNoActiveVersion) {
				continue
			}
			return nil, routeErr
		}
		routed = append(routed, routedSlotEntry{
			packID:   slots[i].PackID,
			version:  ver,
			slotName: slotName,
		})
		refs = append(refs, PackVersionRef{PackID: slots[i].PackID, Version: ver})
	}
	if len(routed) == 0 {
		return []AccessiblePackItem{}, nil
	}

	resolvedByRef, err := s.packs.GetVerifiedVersionsBatch(ctx, tid, refs)
	if err != nil {
		return nil, err
	}

	connectedByPack, err := s.loadUserOAuthConnectionMap(ctx, tid, uid)
	if err != nil {
		return nil, err
	}

	items := make([]AccessiblePackItem, 0, len(routed))
	for _, entry := range routed {
		resolved, ok := resolvedByRef[PackVersionRef{PackID: entry.packID, Version: entry.version}]
		if !ok || resolved == nil {
			continue
		}
		title := entry.packID
		desc := ""
		var domainTags []string
		var topOps []AccessibleOpSummary
		if resolved.Pack != nil {
			if t := strings.TrimSpace(resolved.Pack.Manifest.Title); t != "" {
				title = t
			}
			desc = strings.TrimSpace(resolved.Pack.Manifest.Description)
			domainTags = extractPackDomainTags(resolved.Pack)
			topOps = extractPackTopOps(resolved.Pack)
		}
		items = append(items, AccessiblePackItem{
			PackID:         entry.packID,
			Title:          title,
			Version:        entry.version,
			Slot:           entry.slotName,
			OAuthConnected: connectedByPack[entry.packID],
			Description:    desc,
			DomainTags:     domainTags,
			TopOps:         topOps,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].PackID < items[j].PackID
	})
	return items, nil
}

func (s *RuntimeService) loadUserOAuthConnectionMap(ctx context.Context, tenantID, fdeUserID string) (map[string]bool, error) {
	connected := make(map[string]bool)
	if s.stores == nil || s.stores.OAuth == nil {
		return connected, nil
	}
	bindings, err := s.stores.OAuth.ListBindingsByUser(ctx, tenantID, fdeUserID)
	if err != nil {
		return nil, err
	}
	for _, b := range bindings {
		if b.Status == BindingStatusActive && b.AccessTokenEnv != nil {
			connected[b.PackID] = true
		}
	}
	return connected, nil
}

func extractPackDomainTags(p *bizpack.Pack) []string {
	if p == nil {
		return nil
	}
	seen := make(map[string]struct{})
	tags := make([]string, 0, 8)
	addTag := func(raw string) {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			return
		}
		if _, dup := seen[tag]; dup {
			return
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	for _, op := range p.Operations {
		addTag(op.Domain)
		if obj := strings.TrimSpace(op.Object); obj != "" {
			if idx := strings.LastIndex(obj, "."); idx >= 0 && idx+1 < len(obj) {
				addTag(obj[idx+1:])
			} else {
				addTag(obj)
			}
		}
	}
	for _, sc := range p.Manifest.Scope {
		addTag(sc.ID)
	}
	sort.Strings(tags)
	if len(tags) > maxAccessibleDomainTags {
		tags = tags[:maxAccessibleDomainTags]
	}
	return tags
}

func extractPackTopOps(p *bizpack.Pack) []AccessibleOpSummary {
	if p == nil || len(p.Operations) == 0 {
		return nil
	}
	out := make([]AccessibleOpSummary, 0, min(len(p.Operations), maxAccessibleTopOps))
	for _, op := range p.Operations {
		if strings.EqualFold(strings.TrimSpace(op.Exposure), "internal") {
			continue
		}
		kind := "read"
		if op.Commit != nil || strings.EqualFold(strings.TrimSpace(op.Role), "write") || strings.EqualFold(strings.TrimSpace(op.Role), "mutate") {
			kind = "write"
		}
		title := strings.TrimSpace(op.Title)
		if title == "" {
			title = op.ID
		}
		out = append(out, AccessibleOpSummary{
			OpID:        op.ID,
			Title:       title,
			Description: strings.TrimSpace(op.WhenToUse),
			Role:        strings.TrimSpace(op.Role),
			Kind:        kind,
			ObjectID:    strings.TrimSpace(op.Object),
			Domain:      strings.TrimSpace(op.Domain),
		})
		if len(out) >= maxAccessibleTopOps {
			break
		}
	}
	return out
}
