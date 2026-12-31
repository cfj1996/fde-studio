package bizsession

import (
	"context"
	"net/http"
)

// AccessiblePackItem describes one BizPack visible to the authenticated employee.
type AccessiblePackItem struct {
	PackID         string `json:"pack_id"`
	Title          string `json:"title"`
	Version        string `json:"version"`
	Slot           string `json:"slot"`
	OAuthConnected bool   `json:"oauth_connected"`
	Description    string `json:"description,omitempty"`
}

// PackLister is an optional RuntimeClient extension for listing employee-accessible packs.
type PackLister interface {
	ListPacks(ctx context.Context, token string) ([]AccessiblePackItem, error)
}

var _ PackLister = (*HubClient)(nil)

// ListPacks proxies GET /api/v2/bizruntime/packs to Enterprise Hub using the caller's server-side Hub token.
func (c *HubClient) ListPacks(ctx context.Context, token string) ([]AccessiblePackItem, error) {
	var resp struct {
		Packs []AccessiblePackItem `json:"packs"`
	}
	if err := c.doJSON(ctx, http.MethodGet, bizRuntimeAPIBasePath+"/packs", token, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Packs == nil {
		return []AccessiblePackItem{}, nil
	}
	return resp.Packs, nil
}
