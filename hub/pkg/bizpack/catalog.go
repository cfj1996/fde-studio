package bizpack

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed catalog_core_v1.json
var embeddedCoreCatalogJSON []byte

// UICatalogComponent defines one approved platform component in core-v1.json.
type UICatalogComponent struct {
	ID        string `json:"id"`
	Category  string `json:"category"` // layout | input | composite_input | view | protocol
	WhenToUse string `json:"when_to_use"`
}

// UICatalog is the single source of truth for approved A2UI components and aliases.
type UICatalog struct {
	Version         string               `json:"version"`
	ProtocolVersion string               `json:"protocol_version"`
	Surfaces        []string             `json:"surfaces"`
	Aliases         map[string]string    `json:"aliases"`
	Components      []UICatalogComponent `json:"components"`

	byID map[string]UICatalogComponent
}

var (
	coreCatalogOnce sync.Once
	coreCatalogInst *UICatalog
)

// CoreUICatalog returns the immutable embedded core-v1 A2UI component catalog.
func CoreUICatalog() *UICatalog {
	coreCatalogOnce.Do(func() {
		var cat UICatalog
		if err := json.Unmarshal(embeddedCoreCatalogJSON, &cat); err != nil {
			panic("bizpack: invalid embedded catalog_core_v1.json: " + err.Error())
		}
		cat.byID = make(map[string]UICatalogComponent, len(cat.Components))
		for _, comp := range cat.Components {
			cat.byID[comp.ID] = comp
		}
		coreCatalogInst = &cat
	})
	return coreCatalogInst
}

// ResolveComponent normalizes aliases and returns the canonical component ID if allowed.
func (c *UICatalog) ResolveComponent(raw string) (string, bool) {
	if c == nil {
		return "", false
	}
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", false
	}
	if aliasTarget, ok := c.Aliases[name]; ok {
		name = aliasTarget
	}
	if _, ok := c.byID[name]; ok {
		return name, true
	}
	return "", false
}

// HasCategory checks whether raw resolves to an allowed component in any of categories.
func (c *UICatalog) HasCategory(raw string, categories ...string) bool {
	canon, ok := c.ResolveComponent(raw)
	if !ok {
		return false
	}
	comp := c.byID[canon]
	for _, cat := range categories {
		if comp.Category == cat {
			return true
		}
	}
	return false
}
