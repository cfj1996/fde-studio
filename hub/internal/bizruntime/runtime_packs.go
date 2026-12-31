package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// AccessiblePackItem summarizes one BizPack accessible to an authenticated employee
// via either an active prod slot or an explicit candidate tester assignment.
type AccessiblePackItem struct {
	PackID         string `json:"pack_id"`
	Title          string `json:"title"`
	Version        string `json:"version"`
	Slot           string `json:"slot"`
	OAuthConnected bool   `json:"oauth_connected"`
	Description    string `json:"description,omitempty"`
}

// ListAccessiblePacks returns all packs in tenantID that have an active prod version
// or a candidate version explicitly assigned to fdeUserID, enriched with manifest
// metadata and the employee's per-pack OAuth connection status.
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

	items := make([]AccessiblePackItem, 0, len(slots))
	for i := range slots {
		slot := slots[i]
		ver, slotName, err := ResolveRoute(&slot, uid)
		if err != nil {
			if errors.Is(err, ErrNoActiveVersion) {
				continue
			}
			return nil, err
		}

		title := slot.PackID
		desc := ""
		resolved, err := s.packs.GetVerifiedVersion(ctx, tid, slot.PackID, ver)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, err
		}
		if resolved != nil && resolved.Pack != nil {
			if t := strings.TrimSpace(resolved.Pack.Manifest.Title); t != "" {
				title = t
			}
			desc = strings.TrimSpace(resolved.Pack.Manifest.Description)
		}

		connected := false
		if status, statusErr := s.oauth.GetStatus(ctx, tid, uid, slot.PackID); statusErr == nil && status != nil {
			connected = status.Connected
		}

		items = append(items, AccessiblePackItem{
			PackID:         slot.PackID,
			Title:          title,
			Version:        ver,
			Slot:           slotName,
			OAuthConnected: connected,
			Description:    desc,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].PackID < items[j].PackID
	})
	return items, nil
}
