package pack

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

func mergeModularSubdirs(dir string, p *Pack) error {
	if err := mergeConnectorsDir(filepath.Join(dir, "connectors"), p); err != nil {
		return err
	}
	if err := mergePoliciesDir(filepath.Join(dir, "policies"), p); err != nil {
		return err
	}
	if err := mergeCapabilitiesDir(filepath.Join(dir, "capabilities"), p); err != nil {
		return err
	}
	if err := mergeExportsDir(filepath.Join(dir, "exports"), p); err != nil {
		return err
	}
	if err := mergeSurfacesDir(filepath.Join(dir, "surfaces"), p); err != nil {
		return err
	}
	if err := mergeTriggersDir(filepath.Join(dir, "triggers"), p); err != nil {
		return err
	}
	return mergeKnowledgeDir(filepath.Join(dir, "knowledge"), p)
}

func listConfigFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".yaml" || ext == ".yml" || ext == ".json" {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

func fileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func decodeNode(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		return doc.Content[0], nil
	}
	return &doc, nil
}

func mappingHasAnyKey(node *yaml.Node, keys ...string) bool {
	if node == nil || node.Kind != yaml.MappingNode {
		return false
	}
	keySet := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		keySet[k] = struct{}{}
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if _, ok := keySet[node.Content[i].Value]; ok {
			return true
		}
	}
	return false
}

func mergeConnectorsDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read connectors dir: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	if p.Connectors == nil {
		p.Connectors = make(map[string]SystemConnector)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read %s: %w", f, err)
		}
		node, err := decodeNode(raw)
		if err != nil {
			return fmt.Errorf("pack: parse %s: %w", f, err)
		}
		if node.Kind == 0 {
			continue
		}
		if mappingHasAnyKey(node, "connectors") {
			var wrapper struct {
				Connectors map[string]SystemConnector `yaml:"connectors" json:"connectors"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			for k, v := range wrapper.Connectors {
				p.Connectors[k] = v
			}
		} else if mappingHasAnyKey(node, "env", "base_url", "auth_mode", "endpoints") {
			var conn SystemConnector
			if err := node.Decode(&conn); err != nil {
				return fmt.Errorf("pack: decode connector %s: %w", f, err)
			}
			key := conn.ID
			if key == "" {
				key = fileStem(f)
				conn.ID = key
			}
			p.Connectors[key] = conn
		} else {
			var m map[string]SystemConnector
			if err := node.Decode(&m); err != nil {
				return fmt.Errorf("pack: decode connectors map %s: %w", f, err)
			}
			for k, v := range m {
				p.Connectors[k] = v
			}
		}
	}
	return nil
}

func mergePoliciesDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read policies dir: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	if p.AssetPolicies == nil {
		p.AssetPolicies = make(map[string]AssetPolicy)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read %s: %w", f, err)
		}
		node, err := decodeNode(raw)
		if err != nil {
			return fmt.Errorf("pack: parse %s: %w", f, err)
		}
		if node.Kind == 0 {
			continue
		}
		if mappingHasAnyKey(node, "asset_policies") {
			var wrapper struct {
				AssetPolicies map[string]AssetPolicy `yaml:"asset_policies" json:"asset_policies"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			for k, v := range wrapper.AssetPolicies {
				p.AssetPolicies[k] = v
			}
		} else if mappingHasAnyKey(node, "mode", "allowed_mimes", "max_size_bytes") {
			var ap AssetPolicy
			if err := node.Decode(&ap); err != nil {
				return fmt.Errorf("pack: decode policy %s: %w", f, err)
			}
			key := ap.ID
			if key == "" {
				key = fileStem(f)
				ap.ID = key
			}
			p.AssetPolicies[key] = ap
		} else {
			var m map[string]AssetPolicy
			if err := node.Decode(&m); err != nil {
				return fmt.Errorf("pack: decode policies map %s: %w", f, err)
			}
			for k, v := range m {
				p.AssetPolicies[k] = v
			}
		}
	}
	return nil
}

func mergeCapabilitiesDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read capabilities dir: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	if p.Capabilities == nil {
		p.Capabilities = make(map[string]Capability)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read %s: %w", f, err)
		}
		node, err := decodeNode(raw)
		if err != nil {
			return fmt.Errorf("pack: parse %s: %w", f, err)
		}
		if node.Kind == 0 {
			continue
		}
		if mappingHasAnyKey(node, "capabilities") {
			var wrapper struct {
				Capabilities map[string]Capability `yaml:"capabilities" json:"capabilities"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			for k, v := range wrapper.Capabilities {
				p.Capabilities[k] = v
			}
		} else if mappingHasAnyKey(node, "query_pipeline", "save_endpoint", "save_endpoints", "surface_id", "guardrails", "required_permissions", "entities", "handoff_edges", "atomic_actions", "name", "id") {
			var capSpec Capability
			if err := node.Decode(&capSpec); err != nil {
				return fmt.Errorf("pack: decode capability %s: %w", f, err)
			}
			key := capSpec.ID
			if key == "" {
				key = fileStem(f)
				capSpec.ID = key
			}
			p.Capabilities[key] = capSpec
		} else {
			var m map[string]Capability
			if err := node.Decode(&m); err != nil {
				return fmt.Errorf("pack: decode capabilities map %s: %w", f, err)
			}
			for k, v := range m {
				p.Capabilities[k] = v
			}
		}
	}
	return nil
}

func mergeExportsDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read exports dir: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	if p.Exports == nil {
		p.Exports = make(map[string]ExportedNode)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read %s: %w", f, err)
		}
		node, err := decodeNode(raw)
		if err != nil {
			return fmt.Errorf("pack: parse %s: %w", f, err)
		}
		if node.Kind == 0 {
			continue
		}
		if mappingHasAnyKey(node, "exports") {
			var wrapper struct {
				Exports map[string]ExportedNode `yaml:"exports" json:"exports"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			for k, v := range wrapper.Exports {
				p.Exports[k] = v
			}
		} else if mappingHasAnyKey(node, "pipeline", "capability_id", "required_permissions", "sample_response", "id") {
			var exp ExportedNode
			if err := node.Decode(&exp); err != nil {
				return fmt.Errorf("pack: decode export %s: %w", f, err)
			}
			key := exp.ID
			if key == "" {
				key = fileStem(f)
				exp.ID = key
			}
			p.Exports[key] = exp
		} else {
			var m map[string]ExportedNode
			if err := node.Decode(&m); err != nil {
				return fmt.Errorf("pack: decode exports map %s: %w", f, err)
			}
			for k, v := range m {
				p.Exports[k] = v
			}
		}
	}
	return nil
}

func mergeSurfacesDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read surfaces dir: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	if p.Surfaces == nil {
		p.Surfaces = make(map[string]A2UISurface)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read %s: %w", f, err)
		}
		node, err := decodeNode(raw)
		if err != nil {
			return fmt.Errorf("pack: parse %s: %w", f, err)
		}
		if node.Kind == 0 {
			continue
		}
		if mappingHasAnyKey(node, "surfaces") {
			var wrapper struct {
				Surfaces map[string]A2UISurface `yaml:"surfaces" json:"surfaces"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			for k, v := range wrapper.Surfaces {
				p.Surfaces[k] = v
			}
		} else if mappingHasAnyKey(node, "root", "components", "actions", "catalog", "title", "custom_widget", "id") {
			var surf A2UISurface
			if err := node.Decode(&surf); err != nil {
				return fmt.Errorf("pack: decode surface %s: %w", f, err)
			}
			key := surf.ID
			if key == "" {
				key = fileStem(f)
				surf.ID = key
			}
			p.Surfaces[key] = surf
		} else {
			var m map[string]A2UISurface
			if err := node.Decode(&m); err != nil {
				return fmt.Errorf("pack: decode surfaces map %s: %w", f, err)
			}
			for k, v := range m {
				p.Surfaces[k] = v
			}
		}
	}
	return nil
}
