package bizsession

import (
	"context"
	"net/http"
)

// AccessiblePackOpSummary is a compact operation descriptor returned in the batched pack catalog
// for Stage 1 cross-pack routing (max 8 per pack).
type AccessiblePackOpSummary struct {
	OpID        string `json:"op_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Role        string `json:"role,omitempty"`
	Kind        string `json:"kind,omitempty"`
	ObjectID    string `json:"object_id,omitempty"`
	Domain      string `json:"domain,omitempty"`
}

// AccessiblePackItem describes one BizPack visible to the authenticated employee.
type AccessiblePackItem struct {
	PackID         string                    `json:"pack_id"`
	Title          string                    `json:"title"`
	Version        string                    `json:"version"`
	Slot           string                    `json:"slot"`
	OAuthConnected bool                      `json:"oauth_connected"`
	Description    string                    `json:"description,omitempty"`
	DomainTags     []string                  `json:"domain_tags,omitempty"`
	TopOps         []AccessiblePackOpSummary `json:"top_ops,omitempty"`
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
