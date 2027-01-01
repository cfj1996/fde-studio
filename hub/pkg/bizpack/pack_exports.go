package bizpack

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultFlowLangAPIRoot  = "apis"
	DefaultFlowLangFnRoot   = "fns"
	DefaultFlowLangFlowRoot = "flows"

	DependencyModeVendor     = "vendor"
	DependencyModeCapability = "capability"
)

// FlowLangRootsConfig declares custom workspace directories for .api, .fn, and .flow files.
type FlowLangRootsConfig struct {
	API  string `yaml:"api,omitempty" json:"api,omitempty"`
	Fn   string `yaml:"fn,omitempty" json:"fn,omitempty"`
	Flow string `yaml:"flow,omitempty" json:"flow,omitempty"`
}

// FlowLangWorkspaceConfig configures logical roots and workspace import aliases in pack.yaml.
type FlowLangWorkspaceConfig struct {
	Roots   FlowLangRootsConfig `yaml:"roots,omitempty" json:"roots,omitempty"`
	Aliases map[string]string   `yaml:"aliases,omitempty" json:"aliases,omitempty"`
}

// EffectiveFlowLangRoots returns normalized root directory names defaulting to apis/fns/flows.
func EffectiveFlowLangRoots(cfg *FlowLangWorkspaceConfig) FlowLangRootsConfig {
	roots := FlowLangRootsConfig{
		API:  DefaultFlowLangAPIRoot,
		Fn:   DefaultFlowLangFnRoot,
		Flow: DefaultFlowLangFlowRoot,
	}
	if cfg == nil {
		return roots
	}
	if s := strings.Trim(strings.TrimSpace(cfg.Roots.API), "/"); s != "" {
		roots.API = s
	}
	if s := strings.Trim(strings.TrimSpace(cfg.Roots.Fn), "/"); s != "" {
		roots.Fn = s
	}
	if s := strings.Trim(strings.TrimSpace(cfg.Roots.Flow), "/"); s != "" {
		roots.Flow = s
	}
	return roots
}

// PackDependency declares a pinned external pack dependency in pack.yaml.
type PackDependency struct {
	Version string `yaml:"version" json:"version"`
	Mode    string `yaml:"mode" json:"mode"` // "vendor" | "capability"
}

// PackExportEntry declares an exported FlowLang module in pack.yaml.
// Supports both shorthand string form (`"fn/discount": "fns/pricing/discount.fn"`)
// and full object form (`{ from, symbols, effect, summary, deprecated }`).
type PackExportEntry struct {
	From       string   `yaml:"from" json:"from"`
	Symbols    []string `yaml:"symbols,omitempty" json:"symbols,omitempty"`
	Effect     string   `yaml:"effect,omitempty" json:"effect,omitempty"`
	Summary    string   `yaml:"summary,omitempty" json:"summary,omitempty"`
	Deprecated string   `yaml:"deprecated,omitempty" json:"deprecated,omitempty"`
}

type packExportEntryObject struct {
	From       string   `yaml:"from"`
	Symbols    []string `yaml:"symbols,omitempty"`
	Effect     string   `yaml:"effect,omitempty"`
	Summary    string   `yaml:"summary,omitempty"`
	Deprecated string   `yaml:"deprecated,omitempty"`
}

var allowedPackExportKeys = map[string]bool{
	"from":       true,
	"symbols":    true,
	"effect":     true,
	"summary":    true,
	"deprecated": true,
}

// UnmarshalYAML decodes either a shorthand string path or a structured export object.
func (e *PackExportEntry) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		return nil
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			return fmt.Errorf("line %d: export entry cannot be null", value.Line)
		}
		if value.Tag != "" && value.Tag != "!!str" {
			return fmt.Errorf("line %d: shorthand export entry must be a string (got %s)", value.Line, value.Tag)
		}
		var from string
		if err := value.Decode(&from); err != nil {
			return fmt.Errorf("line %d: decode shorthand export: %w", value.Line, err)
		}
		*e = PackExportEntry{From: from}
		return nil
	case yaml.MappingNode:
		for i := 0; i+1 < len(value.Content); i += 2 {
			k := value.Content[i]
			if k.Kind != yaml.ScalarNode || !allowedPackExportKeys[k.Value] {
				return fmt.Errorf("line %d: unknown field %q in export entry", k.Line, k.Value)
			}
		}
		var obj packExportEntryObject
		if err := value.Decode(&obj); err != nil {
			return fmt.Errorf("line %d: decode export object: %w", value.Line, err)
		}
		*e = PackExportEntry{
			From:       obj.From,
			Symbols:    obj.Symbols,
			Effect:     obj.Effect,
			Summary:    obj.Summary,
			Deprecated: obj.Deprecated,
		}
		return nil
	default:
		return fmt.Errorf("line %d: export entry must be a string or mapping", value.Line)
	}
}
