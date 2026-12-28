package pack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var namespaceSlugRe = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// LoadPackFromDir loads pack.yaml (or pack.yml / pack.json) from dir, merges optional modular
// subdirectories (connectors/, policies/, capabilities/, surfaces/, triggers/, exports/, knowledge/*.md),
// and normalizes map IDs. Single-file pack.yaml directories remain 100% backward compatible.
func LoadPackFromDir(dir string) (*Pack, error) {
	candidates := []string{
		filepath.Join(dir, "pack.yaml"),
		filepath.Join(dir, "pack.yml"),
		filepath.Join(dir, "pack.json"),
	}
	var data []byte
	var foundPath string
	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err == nil {
			data = b
			foundPath = p
			break
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("pack: read %s: %w", p, err)
		}
	}
	if foundPath == "" {
		return nil, fmt.Errorf("pack: no pack.yaml, pack.yml, or pack.json found in %s", dir)
	}
	p, err := LoadPackFromBytes(data)
	if err != nil {
		return nil, err
	}

	if err := mergeModularSubdirs(dir, p); err != nil {
		return nil, err
	}
	normalizePack(p)
	return p, nil
}

// LoadPackDepsLock loads pack-deps.lock.yaml (or .yml / .json) from dir.
// Returns os.ErrNotExist if no lockfile is present in dir.
func LoadPackDepsLock(dir string) (*PackDepsLock, error) {
	candidates := []string{
		filepath.Join(dir, "pack-deps.lock.yaml"),
		filepath.Join(dir, "pack-deps.lock.yml"),
		filepath.Join(dir, "pack-deps.lock.json"),
	}
	var data []byte
	var foundPath string
	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err == nil {
			data = b
			foundPath = p
			break
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("pack: read %s: %w", p, err)
		}
	}
	if foundPath == "" {
		return nil, fmt.Errorf("pack: pack-deps.lock.yaml not found in %s: %w", dir, os.ErrNotExist)
	}

	var lock PackDepsLock
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal(data, &lock); err != nil {
			return nil, fmt.Errorf("pack: decode lockfile json: %w", err)
		}
	} else {
		if err := yaml.Unmarshal(data, &lock); err != nil {
			return nil, fmt.Errorf("pack: decode lockfile yaml: %w", err)
		}
	}

	for pid, lp := range lock.Packs {
		if lp.PackID == "" {
			lp.PackID = pid
		}
		for eid, le := range lp.Exports {
			if le.PackID == "" {
				le.PackID = lp.PackID
			}
			if le.ExportID == "" {
				le.ExportID = eid
			}
			if le.Version == "" {
				le.Version = lp.Version
			}
			lp.Exports[eid] = le
		}
		lock.Packs[pid] = lp
	}
	for k, le := range lock.Exports {
		if le.ExportID == "" {
			if parts := strings.SplitN(k, "::", 2); len(parts) == 2 {
				if le.PackID == "" {
					le.PackID = parts[0]
				}
				le.ExportID = parts[1]
			} else {
				le.ExportID = k
			}
		}
		lock.Exports[k] = le
	}
	return &lock, nil
}

// LookupExport finds a locked export contract for (packID, exportID) in PackDepsLock.
func (l *PackDepsLock) LookupExport(packID, exportID string) (LockedExport, bool) {
	if l == nil {
		return LockedExport{}, false
	}
	if lp, ok := l.Packs[packID]; ok {
		if le, exists := lp.Exports[exportID]; exists {
			return le, true
		}
	}
	if le, ok := l.Exports[packID+"::"+exportID]; ok {
		return le, true
	}
	for _, le := range l.Exports {
		if le.PackID == packID && le.ExportID == exportID {
			return le, true
		}
	}
	return LockedExport{}, false
}

// LoadPackFromBytes unmarshals YAML or JSON pack definitions and normalizes embedded ID fields.
func LoadPackFromBytes(data []byte) (*Pack, error) {
	var p Pack
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("pack: decode json: %w", err)
		}
	} else {
		if err := yaml.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("pack: decode yaml: %w", err)
		}
	}
	normalizePack(&p)
	return &p, nil
}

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
	if err := mergeKnowledgeDir(filepath.Join(dir, "knowledge"), p); err != nil {
		return err
	}
	return nil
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
	ext := filepath.Ext(base)
	return strings.TrimSuffix(base, ext)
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

func mergeTriggersDir(dir string, p *Pack) error {
	files, err := listConfigFiles(dir)
	if err != nil {
		return fmt.Errorf("pack: read triggers dir: %w", err)
	}
	if len(files) == 0 {
		return nil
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
		if node.Kind == yaml.SequenceNode {
			var list []TriggerSpec
			if err := node.Decode(&list); err != nil {
				return fmt.Errorf("pack: decode triggers list %s: %w", f, err)
			}
			p.Triggers = append(p.Triggers, list...)
		} else if mappingHasAnyKey(node, "triggers") {
			var wrapper struct {
				Triggers []TriggerSpec `yaml:"triggers" json:"triggers"`
			}
			if err := node.Decode(&wrapper); err != nil {
				return fmt.Errorf("pack: decode %s: %w", f, err)
			}
			p.Triggers = append(p.Triggers, wrapper.Triggers...)
		} else {
			var trig TriggerSpec
			if err := node.Decode(&trig); err != nil {
				return fmt.Errorf("pack: decode trigger %s: %w", f, err)
			}
			if trig.ID == "" {
				trig.ID = fileStem(f)
			}
			p.Triggers = append(p.Triggers, trig)
		}
	}
	return nil
}

func mergeKnowledgeDir(dir string, p *Pack) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("pack: read knowledge dir: %w", err)
	}
	var mdFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			mdFiles = append(mdFiles, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(mdFiles)
	if len(mdFiles) == 0 {
		return nil
	}
	if p.KnowledgeDocs == nil {
		p.KnowledgeDocs = make(map[string]KnowledgeDocSpec)
	}
	for _, f := range mdFiles {
		raw, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("pack: read knowledge doc %s: %w", f, err)
		}
		doc, err := parseKnowledgeMarkdown(raw, fileStem(f), filepath.ToSlash(filepath.Join("knowledge", filepath.Base(f))))
		if err != nil {
			return fmt.Errorf("pack: parse knowledge doc %s: %w", f, err)
		}
		p.KnowledgeDocs[doc.DocID] = doc
	}
	return nil
}

func parseKnowledgeMarkdown(raw []byte, fallbackID, sourcePath string) (KnowledgeDocSpec, error) {
	var doc KnowledgeDocSpec
	// Normalize CRLF to LF for deterministic frontmatter splitting.
	normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	text := string(normalized)

	if strings.HasPrefix(text, "---\n") {
		rest := text[len("---\n"):]
		idx := strings.Index(rest, "\n---\n")
		endLen := len("\n---\n")
		if idx < 0 {
			if strings.HasSuffix(rest, "\n---") {
				idx = len(rest) - len("\n---")
				endLen = len("\n---")
			}
		}
		if idx >= 0 {
			frontmatter := rest[:idx]
			body := rest[idx+endLen:]
			if err := yaml.Unmarshal([]byte(frontmatter), &doc); err != nil {
				return KnowledgeDocSpec{}, fmt.Errorf("frontmatter yaml: %w", err)
			}
			doc.Content = strings.TrimSpace(body)
		} else {
			doc.Content = strings.TrimSpace(text)
		}
	} else {
		doc.Content = strings.TrimSpace(text)
	}

	if strings.TrimSpace(doc.DocID) == "" {
		doc.DocID = fallbackID
	}
	doc.SourcePath = sourcePath
	return doc, nil
}

func normalizePack(p *Pack) {
	if p == nil {
		return
	}
	for id, conn := range p.Connectors {
		if conn.ID == "" {
			conn.ID = id
		}
		for epID, ep := range conn.Endpoints {
			if ep.ID == "" {
				ep.ID = epID
			}
			ep.Method = strings.ToUpper(strings.TrimSpace(ep.Method))
			conn.Endpoints[epID] = ep
		}
		p.Connectors[id] = conn
	}
	for id, ap := range p.AssetPolicies {
		if ap.ID == "" {
			ap.ID = id
		}
		p.AssetPolicies[id] = ap
	}
	for id, surf := range p.Surfaces {
		if surf.ID == "" {
			surf.ID = id
		}
		p.Surfaces[id] = surf
	}
	for id, cap := range p.Capabilities {
		if cap.ID == "" {
			cap.ID = id
		}
		p.Capabilities[id] = cap
	}
	for id, exp := range p.Exports {
		if exp.ID == "" {
			exp.ID = id
		}
		p.Exports[id] = exp
	}
	for id, doc := range p.KnowledgeDocs {
		if doc.DocID == "" {
			doc.DocID = id
		}
		p.KnowledgeDocs[id] = doc
	}
}

// ResolveEndpoint looks up an allowlisted connector + endpoint by explicit IDs or shorthand "conn.ep".
// Raw URLs containing "://" are strictly rejected to prevent SSRF.
func (p *Pack) ResolveEndpoint(connID, epID, callShorthand string) (SystemConnector, EndpointSpec, bool) {
	if p == nil {
		return SystemConnector{}, EndpointSpec{}, false
	}
	cID := strings.TrimSpace(connID)
	eID := strings.TrimSpace(epID)
	shorthand := strings.TrimSpace(callShorthand)

	if strings.Contains(cID, "://") || strings.Contains(eID, "://") || strings.Contains(shorthand, "://") {
		return SystemConnector{}, EndpointSpec{}, false
	}

	if cID == "" && eID == "" && shorthand != "" {
		if strings.Contains(shorthand, "::") {
			return SystemConnector{}, EndpointSpec{}, false
		}
		parts := strings.SplitN(shorthand, ".", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return SystemConnector{}, EndpointSpec{}, false
		}
		cID = parts[0]
		eID = parts[1]
	}
	if cID == "" || eID == "" {
		return SystemConnector{}, EndpointSpec{}, false
	}

	conn, ok := p.Connectors[cID]
	if !ok {
		return SystemConnector{}, EndpointSpec{}, false
	}
	ep, ok := conn.Endpoints[eID]
	if !ok {
		return SystemConnector{}, EndpointSpec{}, false
	}
	if ep.ID == "" {
		ep.ID = eID
	}
	if conn.ID == "" {
		conn.ID = cID
	}
	return conn, ep, true
}

// ResolvePackRef looks up a declared PackRef by PackID or Alias.
func (p *Pack) ResolvePackRef(refName string) (PackRef, bool) {
	if p == nil {
		return PackRef{}, false
	}
	needle := strings.TrimSpace(refName)
	if needle == "" {
		return PackRef{}, false
	}
	for _, r := range p.PackRefs {
		if r.RefName() == needle || r.PackID == needle {
			return r, true
		}
	}
	return PackRef{}, false
}

// ResolveGlobalKBRef looks up a declared GlobalKBRef by doc_id.
func (p *Pack) ResolveGlobalKBRef(docID string) (GlobalKBRef, bool) {
	if p == nil {
		return GlobalKBRef{}, false
	}
	needle := strings.TrimSpace(docID)
	if needle == "" {
		return GlobalKBRef{}, false
	}
	for _, ref := range p.GlobalKBRefs {
		if strings.TrimSpace(ref.DocID) == needle {
			return ref, true
		}
	}
	return GlobalKBRef{}, false
}

// ParseSourceDocRef parses a GuardrailRule.SourceDocRef into (scope, docID, anchor).
// Supported forms:
//   - "global://<doc_id>[#<anchor>]" -> scope "global"
//   - "pack://<doc_id>[#<anchor>]"   -> scope "pack"
//   - "<doc_id>[#<anchor>]"          -> scope "pack" (backward-compatible default)
// Any other URI scheme (e.g. "http://") or empty doc_id returns an error.
func ParseSourceDocRef(raw string) (scope, docID, anchor string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", nil
	}
	var rest string
	switch {
	case strings.HasPrefix(trimmed, "global://"):
		scope = "global"
		rest = strings.TrimPrefix(trimmed, "global://")
	case strings.HasPrefix(trimmed, "pack://"):
		scope = "pack"
		rest = strings.TrimPrefix(trimmed, "pack://")
	case strings.Contains(trimmed, "://"):
		return "", "", "", fmt.Errorf("unsupported source_doc_ref scheme in %q (must be global://, pack://, or unprefixed)", trimmed)
	default:
		scope = "pack"
		rest = trimmed
	}
	parts := strings.SplitN(rest, "#", 2)
	docID = strings.TrimSpace(parts[0])
	if len(parts) == 2 {
		anchor = strings.TrimSpace(parts[1])
	}
	if docID == "" {
		return "", "", "", fmt.Errorf("source_doc_ref %q must specify a non-empty doc_id", trimmed)
	}
	return scope, docID, anchor, nil
}

// ParseCrossPackCall extracts (packRef, exportID, isCrossPack) from a StepSpec.
func ParseCrossPackCall(step StepSpec) (string, string, bool) {
	if strings.TrimSpace(step.PackRef) != "" || strings.TrimSpace(step.ExportID) != "" {
		return strings.TrimSpace(step.PackRef), strings.TrimSpace(step.ExportID), true
	}
	if strings.Contains(step.Call, "::") {
		parts := strings.SplitN(strings.TrimSpace(step.Call), "::", 2)
		if len(parts) == 2 {
			return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), true
		}
	}
	return "", "", false
}

// ValidateEnvMatch verifies every connector in p matches the target Hub runtime environment.
func ValidateEnvMatch(p *Pack, hubEnv string) error {
	if p == nil {
		return fmt.Errorf("%w: nil pack", ErrEnvMismatch)
	}
	if !isValidEnv(hubEnv) {
		return fmt.Errorf("%w: invalid hub env %q", ErrEnvMismatch, hubEnv)
	}
	for id, conn := range p.Connectors {
		if conn.Env != hubEnv {
			return fmt.Errorf("%w: connector %q env=%q != hub env=%q", ErrEnvMismatch, id, conn.Env, hubEnv)
		}
	}
	return nil
}

// ValidatePack runs all deterministic static security, governance, SSRF, cap, and single-write-endpoint checks
// under strict Hub installation semantics (DraftMode: false).
func ValidatePack(p *Pack) []ValidationError {
	return ValidatePackWithOptions(p, ValidateOptions{DraftMode: false})
}

// ValidatePackWithOptions runs all static checks with configurable DraftMode and optional PackDepsLock.
func ValidatePackWithOptions(p *Pack, opts ValidateOptions) []ValidationError {
	if p == nil {
		return []ValidationError{{
			Code:    ErrCodeInvalidManifest,
			Path:    "pack",
			Message: "pack is nil",
		}}
	}
	normalizePack(p)

	var errs []ValidationError
	addErr := func(code, path, msg string) {
		errs = append(errs, ValidationError{Code: code, Path: path, Message: msg})
	}

	// 1. Manifest validation
	if strings.TrimSpace(p.Manifest.ID) == "" {
		addErr(ErrCodeInvalidManifest, "manifest.id", "manifest.id is required")
	}
	ver := strings.TrimSpace(p.Manifest.Version)
	if opts.DraftMode {
		if ver != "" && ver != DraftVersionSentinel {
			if _, err := ParseSemver(ver); err != nil {
				addErr(ErrCodeInvalidManifest, "manifest.version", fmt.Sprintf("invalid version %q: %v", ver, err))
			}
		}
	} else {
		if !IsFormalSemver(ver) {
			addErr(ErrCodeInvalidManifest, "manifest.version", fmt.Sprintf("manifest.version %q must be a formal semver (e.g. 1.0.0) for non-draft validation", ver))
		}
	}
	if !namespaceSlugRe.MatchString(p.Manifest.Namespace) {
		addErr(ErrCodeNamespaceViolation, "manifest.namespace", fmt.Sprintf("invalid namespace %q (must match ^[a-z][a-z0-9_-]*$)", p.Manifest.Namespace))
	}

	// 2. PackRefs validation & transitive cross-pack cycle detection
	for i, ref := range p.PackRefs {
		rPath := fmt.Sprintf("pack_refs[%d]", i)
		if strings.TrimSpace(ref.PackID) == "" {
			addErr(ErrCodeUndeclaredExport, rPath+".pack_id", "pack_ref.pack_id is required")
			continue
		}
		if ref.PackID == p.Manifest.ID {
			addErr(ErrCodeCrossPackCycle, rPath, fmt.Sprintf("pack %q cannot depend on itself", p.Manifest.ID))
		}
		if c := ref.Constraint(); c != "" {
			if _, err := MatchSemverRange("1.0.0", c); err != nil {
				addErr(ErrCodeInvalidManifest, rPath+".version", fmt.Sprintf("invalid semver constraint %q: %v", c, err))
			}
		}
	}
	if cycle := detectCrossPackCycle(p, opts.DepsLock); len(cycle) > 0 {
		addErr(ErrCodeCrossPackCycle, "pack_refs", fmt.Sprintf("cross-pack dependency cycle detected: %s", strings.Join(cycle, " -> ")))
	}

	// 2b. GlobalKBRefs validation (data-model.md §6)
	seenGlobalKB := make(map[string]struct{}, len(p.GlobalKBRefs))
	for i, ref := range p.GlobalKBRefs {
		gPath := fmt.Sprintf("global_kb_refs[%d]", i)
		docID := strings.TrimSpace(ref.DocID)
		if docID == "" {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".doc_id", "global_kb_ref.doc_id is required")
		} else {
			if _, dup := seenGlobalKB[docID]; dup {
				addErr(ErrCodeInvalidGlobalKBRef, gPath+".doc_id", fmt.Sprintf("duplicate global_kb_ref doc_id %q", docID))
			}
			seenGlobalKB[docID] = struct{}{}
		}
		if ref.BaseRevision < 0 {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".base_revision", fmt.Sprintf("global_kb_ref.base_revision (%d) must be >= 0", ref.BaseRevision))
		}
		if ref.OverridePolicy != "" && ref.OverridePolicy != GlobalKBPolicyLocked && ref.OverridePolicy != GlobalKBPolicyOverridable {
			addErr(ErrCodeInvalidGlobalKBRef, gPath+".override_policy", fmt.Sprintf("invalid override_policy %q (must be locked or overridable)", ref.OverridePolicy))
		}
	}

	// 3. SystemConnectors validation
	for connKey, conn := range p.Connectors {
		cPath := "connectors." + connKey
		if !isValidEnv(conn.Env) {
			addErr(ErrCodeInvalidEnv, cPath+".env", fmt.Sprintf("invalid env %q (must be dev, staging, or prod)", conn.Env))
		}
		if !isValidBaseURL(conn.BaseURL) {
			addErr(ErrCodeInvalidConnector, cPath+".base_url", fmt.Sprintf("invalid base_url %q (must be http/https with host)", conn.BaseURL))
		}
		if !isValidAuthMode(conn.AuthMode) {
			addErr(ErrCodeInvalidAuthMode, cPath+".auth_mode", fmt.Sprintf("invalid auth_mode %q", conn.AuthMode))
		}
		for epKey, ep := range conn.Endpoints {
			epPath := cPath + ".endpoints." + epKey
			if !isValidHTTPMethod(ep.Method) {
				addErr(ErrCodeInvalidConnector, epPath+".method", fmt.Sprintf("invalid HTTP method %q", ep.Method))
			}
			if !isSafeRelativePath(ep.Path) {
				addErr(ErrCodeUndeclaredEndpoint, epPath+".path", fmt.Sprintf("endpoint path %q must be a relative path starting with '/' without scheme", ep.Path))
			}
			if ep.Kind != EndpointKindQuery && ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidConnector, epPath+".kind", fmt.Sprintf("invalid endpoint kind %q (must be query or mutation)", ep.Kind))
			}
			if ep.Timeout != "" {
				d, err := time.ParseDuration(ep.Timeout)
				if err != nil || d <= 0 || d > MaxPipelineTimeout {
					addErr(ErrCodeCapExceeded, epPath+".timeout", fmt.Sprintf("endpoint timeout %q must be > 0 and <= %s", ep.Timeout, MaxPipelineTimeout))
				}
			}
		}

		// PermissionProvider validation
		if pp := conn.PermissionProvider; pp != nil {
			ppPath := cPath + ".permission_provider"
			ep, ok := conn.Endpoints[pp.EndpointID]
			if !ok {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".endpoint_id", fmt.Sprintf("permission_provider endpoint %q not declared in connector %q", pp.EndpointID, connKey))
			} else if ep.Kind != EndpointKindQuery {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".endpoint_id", fmt.Sprintf("permission_provider endpoint %q must have kind=query", pp.EndpointID))
			}
			if strings.TrimSpace(pp.PermissionsExpr) == "" {
				addErr(ErrCodeInvalidPermissionProvider, ppPath+".permissions_expr", "permission_provider.permissions_expr is required")
			}
		}
	}

	// 4. AssetPolicies validation
	for apKey, ap := range p.AssetPolicies {
		apPath := "asset_policies." + apKey
		if ap.Mode != AssetModeR1DirectOSS && ap.Mode != AssetModeR2HubStaging {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".mode", fmt.Sprintf("invalid mode %q (must be r1_direct_oss or r2_hub_staging)", ap.Mode))
		}
		if len(ap.AllowedMIMEs) == 0 {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".allowed_mimes", "allowed_mimes must be non-empty")
		}
		if ap.MaxSizeBytes <= 0 || ap.MaxSizeBytes > MaxAssetSizeBytes {
			addErr(ErrCodeInvalidAssetPolicy, apPath+".max_size_bytes", fmt.Sprintf("max_size_bytes (%d) must be in (0, %d]", ap.MaxSizeBytes, MaxAssetSizeBytes))
		}
		if ap.Mode == AssetModeR1DirectOSS {
			if _, _, ok := p.ResolveEndpoint(ap.ConnectorID, ap.PresignEndpointID, ""); !ok {
				addErr(ErrCodeInvalidAssetPolicy, apPath+".presign_endpoint_id", fmt.Sprintf("r1_direct_oss requires declared connector %q and presign endpoint %q", ap.ConnectorID, ap.PresignEndpointID))
			}
		}
	}

	// 5. Capabilities validation
	nsPrefix := p.Manifest.Namespace + "."
	for capKey, cap := range p.Capabilities {
		capPath := "capabilities." + capKey
		capID := cap.ID
		if capID == "" {
			capID = capKey
		}
		if p.Manifest.Namespace != "" && (!strings.HasPrefix(capKey, nsPrefix) || !strings.HasPrefix(capID, nsPrefix)) {
			addErr(ErrCodeNamespaceViolation, capPath, fmt.Sprintf("capability %q must be prefixed with namespace %q", capID, nsPrefix))
		}
		if cap.SurfaceID != "" {
			if _, ok := p.Surfaces[cap.SurfaceID]; !ok {
				addErr(ErrCodeUnknownSurface, capPath+".surface_id", fmt.Sprintf("surface %q not declared", cap.SurfaceID))
			}
		}
		if cap.AssetPolicy != "" {
			if _, ok := p.AssetPolicies[cap.AssetPolicy]; !ok {
				addErr(ErrCodeUnknownAssetPolicy, capPath+".asset_policy", fmt.Sprintf("asset policy %q not declared", cap.AssetPolicy))
			}
		}

		// Strict single-write-endpoint rule
		mutationCount := 0
		if len(cap.SaveEndpoints) > 1 || (cap.SaveEndpoint != nil && len(cap.SaveEndpoints) > 0) {
			addErr(ErrCodeMultipleWriteEndpoints, capPath+".save_endpoints", "strict single-write-endpoint rule violated: at most 1 save_endpoint is allowed per capability")
		}
		if cap.SaveEndpoint != nil {
			mutationCount++
			_, ep, ok := p.ResolveEndpoint(cap.SaveEndpoint.ConnectorID, cap.SaveEndpoint.EndpointID, cap.SaveEndpoint.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".save_endpoint", "save_endpoint references undeclared connector/endpoint or raw URL")
			} else if ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidWriteEndpoint, capPath+".save_endpoint", fmt.Sprintf("save_endpoint %q must have kind=mutation", ep.ID))
			}
		} else if len(cap.SaveEndpoints) == 1 {
			mutationCount++
			ref := cap.SaveEndpoints[0]
			_, ep, ok := p.ResolveEndpoint(ref.ConnectorID, ref.EndpointID, ref.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".save_endpoints[0]", "save_endpoints[0] references undeclared connector/endpoint")
			} else if ep.Kind != EndpointKindMutation {
				addErr(ErrCodeInvalidWriteEndpoint, capPath+".save_endpoints[0]", fmt.Sprintf("save_endpoints[0] %q must have kind=mutation", ep.ID))
			}
		}

		if cap.ReadbackEndpoint != nil {
			_, _, ok := p.ResolveEndpoint(cap.ReadbackEndpoint.ConnectorID, cap.ReadbackEndpoint.EndpointID, cap.ReadbackEndpoint.Call)
			if !ok {
				addErr(ErrCodeUndeclaredEndpoint, capPath+".readback_endpoint", "readback_endpoint references undeclared connector/endpoint")
			}
		}

		if cap.QueryPipeline != nil {
			pipeMutations := 0
			validatePipelineWithOptions(p, cap.QueryPipeline, capPath+".query_pipeline", opts, &pipeMutations, &errs)
			if mutationCount+pipeMutations > 1 {
				addErr(ErrCodeMultipleWriteEndpoints, capPath, "strict single-write-endpoint rule violated: capability cannot invoke multiple mutation endpoints")
			}
		}

		// Guardrails source_doc_ref validation (supports global://, pack://, and backward-compatible unprefixed refs)
		for gi, gr := range cap.Guardrails {
			rawRef := strings.TrimSpace(gr.SourceDocRef)
			if rawRef == "" {
				continue
			}
			gPath := fmt.Sprintf("%s.guardrails[%d].source_doc_ref", capPath, gi)
			scope, docID, _, err := ParseSourceDocRef(rawRef)
			if err != nil {
				addErr(ErrCodeInvalidSourceDocRef, gPath, err.Error())
				continue
			}
			if scope == "global" {
				if _, ok := p.ResolveGlobalKBRef(docID); !ok {
					addErr(ErrCodeInvalidSourceDocRef, gPath, fmt.Sprintf("global source_doc_ref %q references undeclared global_kb_refs doc_id %q", rawRef, docID))
				}
			} else if strings.HasPrefix(rawRef, "pack://") {
				if _, ok := p.KnowledgeDocs[docID]; !ok {
					addErr(ErrCodeInvalidSourceDocRef, gPath, fmt.Sprintf("pack source_doc_ref %q references undeclared knowledge_docs doc_id %q", rawRef, docID))
				}
			}
		}

		// HandoffEdges validation
		for hi, edge := range cap.HandoffEdges {
			hPath := fmt.Sprintf("%s.handoff_edges[%d]", capPath, hi)
			target := strings.TrimSpace(edge.Target)
			if target == "" {
				addErr(ErrCodeInvalidHandoffEdge, hPath+".target", "handoff_edge target is required")
				continue
			}
			if strings.Contains(target, "::") {
				parts := strings.SplitN(target, "::", 2)
				packRefName := strings.TrimSpace(parts[0])
				exportID := strings.TrimSpace(parts[1])
				if packRefName == "" || exportID == "" {
					addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("malformed cross-pack handoff target %q", target))
					continue
				}
				ref, ok := p.ResolvePackRef(packRefName)
				if !ok {
					addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("handoff target references undeclared pack_ref %q", packRefName))
					continue
				}
				if opts.DepsLock != nil {
					if lp, hasPack := opts.DepsLock.Packs[ref.PackID]; hasPack && len(lp.Exports) > 0 {
						if _, ok := opts.DepsLock.LookupExport(ref.PackID, exportID); !ok {
							addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("handoff target export %q not found in pack-deps.lock for %q", exportID, ref.PackID))
						}
					}
				}
			} else if p.Manifest.Namespace != "" && strings.HasPrefix(target, nsPrefix) {
				if _, ok := p.Capabilities[target]; !ok {
					addErr(ErrCodeInvalidHandoffEdge, hPath+".target", fmt.Sprintf("local handoff target capability %q not declared in pack", target))
				}
			}
		}
	}

	// 6. Exports validation (strictly read-only invariant)
	for expKey, exp := range p.Exports {
		expPath := "exports." + expKey
		if exp.Pipeline == nil && strings.TrimSpace(exp.CapabilityID) == "" {
			addErr(ErrCodeInvalidManifest, expPath, "exported node must declare either pipeline or capability_id")
			continue
		}
		if exp.Pipeline != nil {
			expMutations := 0
			validatePipelineWithOptions(p, exp.Pipeline, expPath+".pipeline", opts, &expMutations, &errs)
			if expMutations > 0 {
				addErr(ErrCodeExportMutationForbidden, expPath+".pipeline", fmt.Sprintf("exported node %q must be strictly read-only (mutation endpoints forbidden)", expKey))
			}
		}
		if cid := strings.TrimSpace(exp.CapabilityID); cid != "" {
			targetCap, ok := p.Capabilities[cid]
			if !ok {
				addErr(ErrCodeUndeclaredExport, expPath+".capability_id", fmt.Sprintf("exported node %q references unknown capability %q", expKey, cid))
			} else {
				if targetCap.SaveEndpoint != nil || len(targetCap.SaveEndpoints) > 0 {
					addErr(ErrCodeExportMutationForbidden, expPath+".capability_id", fmt.Sprintf("exported node %q cannot wrap capability %q that declares save_endpoint", expKey, cid))
				} else if targetCap.QueryPipeline != nil {
					capMutations := 0
					var dummy []ValidationError
					validatePipelineWithOptions(p, targetCap.QueryPipeline, expPath+".capability_id", opts, &capMutations, &dummy)
					if capMutations > 0 {
						addErr(ErrCodeExportMutationForbidden, expPath+".capability_id", fmt.Sprintf("exported node %q cannot wrap capability %q containing mutation steps", expKey, cid))
					}
				}
			}
		}
	}

	// 7. KnowledgeDocs validation (mandatory required_permissions to prevent accidental exposure)
	for docKey, doc := range p.KnowledgeDocs {
		docPath := "knowledge_docs." + docKey
		if len(doc.RequiredPermissions.QualifiedKeys()) == 0 {
			addErr(ErrCodeKnowledgeMissingPermissions, docPath+".required_permissions", fmt.Sprintf("knowledge doc %q must explicitly declare required_permissions.keys", docKey))
		}
	}

	// 8. Triggers validation
	for i, trig := range p.Triggers {
		tPath := fmt.Sprintf("triggers[%d]", i)
		trigMutations := 0
		validatePipelineWithOptions(p, &trig.Pipeline, tPath+".pipeline", opts, &trigMutations, &errs)
		if trigMutations > 0 {
			addErr(ErrCodeMutationInLoopOrRetry, tPath+".pipeline", "proactive trigger inspection pipelines must be read-only")
		}
	}

	return errs
}

// detectCrossPackCycle performs DFS 3-color cycle detection starting from p.Manifest.ID using p.PackRefs
// and transitive dependency edges recorded in lock.
func detectCrossPackCycle(p *Pack, lock *PackDepsLock) []string {
	if p == nil || strings.TrimSpace(p.Manifest.ID) == "" || len(p.PackRefs) == 0 {
		return nil
	}

	adj := make(map[string][]string)
	addEdge := func(from, to string) {
		f := strings.TrimSpace(from)
		t := strings.TrimSpace(to)
		if f == "" || t == "" {
			return
		}
		for _, existing := range adj[f] {
			if existing == t {
				return
			}
		}
		adj[f] = append(adj[f], t)
	}

	for _, ref := range p.PackRefs {
		addEdge(p.Manifest.ID, ref.PackID)
	}
	if lock != nil {
		for pid, lp := range lock.Packs {
			from := lp.PackID
			if from == "" {
				from = pid
			}
			for _, dep := range lp.Dependencies {
				addEdge(from, dep)
			}
			for _, ref := range lp.PackRefs {
				addEdge(from, ref.PackID)
			}
			for _, le := range lp.Exports {
				for _, dep := range le.Dependencies {
					addEdge(from, dep)
				}
			}
		}
		for _, le := range lock.Exports {
			if le.PackID != "" {
				for _, dep := range le.Dependencies {
					addEdge(le.PackID, dep)
				}
			}
		}
	}

	for k := range adj {
		sort.Strings(adj[k])
	}

	const (
		colorWhite = 0
		colorGray  = 1
		colorBlack = 2
	)
	color := make(map[string]int)
	var stack []string

	var dfs func(node string) []string
	dfs = func(node string) []string {
		color[node] = colorGray
		stack = append(stack, node)
		for _, next := range adj[node] {
			switch color[next] {
			case colorGray:
				// Found cycle: extract slice from next..node + next.
				for i, n := range stack {
					if n == next {
						cycle := make([]string, 0, len(stack)-i+1)
						cycle = append(cycle, stack[i:]...)
						cycle = append(cycle, next)
						return cycle
					}
				}
			case colorWhite:
				if cyc := dfs(next); len(cyc) > 0 {
					return cyc
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = colorBlack
		return nil
	}

	return dfs(p.Manifest.ID)
}

func validatePipeline(p *Pack, spec *PipelineSpec, path string, mutationCount *int, errs *[]ValidationError) {
	validatePipelineWithOptions(p, spec, path, ValidateOptions{}, mutationCount, errs)
}

func validatePipelineWithOptions(p *Pack, spec *PipelineSpec, path string, opts ValidateOptions, mutationCount *int, errs *[]ValidationError) {
	addErr := func(code, pth, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: pth, Message: msg})
	}
	if strings.TrimSpace(spec.Timeout) == "" {
		addErr(ErrCodeMissingTimeout, path+".timeout", "pipeline timeout is mandatory")
	} else {
		d, err := time.ParseDuration(spec.Timeout)
		if err != nil || d <= 0 || d > MaxPipelineTimeout {
			addErr(ErrCodeCapExceeded, path+".timeout", fmt.Sprintf("pipeline timeout %q must be > 0 and <= %s", spec.Timeout, MaxPipelineTimeout))
		}
	}
	for i, step := range spec.Steps {
		validateStepWithOptions(p, step, fmt.Sprintf("%s.steps[%d]", path, i), false, opts, mutationCount, errs)
	}
}

func validateStepWithOptions(p *Pack, step StepSpec, path string, inLoop bool, opts ValidateOptions, mutationCount *int, errs *[]ValidationError) {
	addErr := func(code, pth, msg string) {
		*errs = append(*errs, ValidationError{Code: code, Path: pth, Message: msg})
	}

	if step.Timeout != "" {
		d, err := time.ParseDuration(step.Timeout)
		if err != nil || d <= 0 || d > MaxPipelineTimeout {
			addErr(ErrCodeCapExceeded, path+".timeout", fmt.Sprintf("step timeout %q must be > 0 and <= %s", step.Timeout, MaxPipelineTimeout))
		}
	}
	if step.Retry < 0 || step.Retry > MaxReadOnlyRetries {
		addErr(ErrCodeCapExceeded, path+".retry", fmt.Sprintf("retry (%d) must be in [0, %d]", step.Retry, MaxReadOnlyRetries))
	}

	switch step.Op {
	case OpCall:
		if packRefName, exportID, isCrossPack := ParseCrossPackCall(step); isCrossPack {
			if packRefName == "" || exportID == "" {
				addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("cross-pack call requires both pack_ref and export_id (pack_ref=%q export_id=%q)", packRefName, exportID))
				return
			}
			ref, ok := p.ResolvePackRef(packRefName)
			if !ok {
				addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("undeclared cross-pack pack_ref %q (export_id=%q)", packRefName, exportID))
				return
			}
			if opts.DepsLock != nil {
				if _, ok := opts.DepsLock.LookupExport(ref.PackID, exportID); !ok {
					addErr(ErrCodeUndeclaredExport, path, fmt.Sprintf("export %q not found in pack-deps.lock for pack %q", exportID, ref.PackID))
				}
			}
			return
		}

		_, ep, ok := p.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
		if !ok {
			addErr(ErrCodeUndeclaredEndpoint, path, fmt.Sprintf("undeclared endpoint or disallowed raw URL (connector=%q endpoint=%q call=%q)", step.ConnectorID, step.EndpointID, step.Call))
			return
		}
		if ep.Kind == EndpointKindMutation {
			*mutationCount++
			if inLoop || step.Retry > 0 {
				addErr(ErrCodeMutationInLoopOrRetry, path, fmt.Sprintf("mutation endpoint %q is forbidden inside for_each/paginate or with retry > 0", ep.ID))
			}
		}

	case OpSequence, OpParallel:
		for i, child := range step.Steps {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.steps[%d]", path, i), inLoop, opts, mutationCount, errs)
		}

	case OpForEach:
		if step.MaxItems <= 0 || step.MaxItems > MaxForEachItems {
			addErr(ErrCodeCapExceeded, path+".max_items", fmt.Sprintf("for_each max_items (%d) must be in [1, %d]", step.MaxItems, MaxForEachItems))
		}
		if step.Concurrency <= 0 || step.Concurrency > MaxForEachConcurrency {
			addErr(ErrCodeCapExceeded, path+".concurrency", fmt.Sprintf("for_each concurrency (%d) must be in [1, %d]", step.Concurrency, MaxForEachConcurrency))
		}
		for i, child := range step.Steps {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.steps[%d]", path, i), true, opts, mutationCount, errs)
		}

	case OpPaginate:
		if step.MaxPages <= 0 || step.MaxPages > MaxPaginatePages {
			addErr(ErrCodeCapExceeded, path+".max_pages", fmt.Sprintf("paginate max_pages (%d) must be in [1, %d]", step.MaxPages, MaxPaginatePages))
		}
		_, ep, ok := p.ResolveEndpoint(step.ConnectorID, step.EndpointID, step.Call)
		if !ok {
			addErr(ErrCodeUndeclaredEndpoint, path, fmt.Sprintf("paginate references undeclared endpoint (connector=%q endpoint=%q call=%q)", step.ConnectorID, step.EndpointID, step.Call))
		} else if ep.Kind == EndpointKindMutation {
			*mutationCount++
			addErr(ErrCodeMutationInLoopOrRetry, path, fmt.Sprintf("mutation endpoint %q is forbidden in paginate", ep.ID))
		}

	case OpSwitch:
		for ci, c := range step.Cases {
			for si, child := range c.Steps {
				validateStepWithOptions(p, child, fmt.Sprintf("%s.cases[%d].steps[%d]", path, ci, si), inLoop, opts, mutationCount, errs)
			}
		}
		for si, child := range step.Default {
			validateStepWithOptions(p, child, fmt.Sprintf("%s.default[%d]", path, si), inLoop, opts, mutationCount, errs)
		}

	default:
		addErr(ErrCodeInvalidOp, path+".op", fmt.Sprintf("unsupported pipeline operator %q", step.Op))
	}
}

func isValidEnv(env string) bool {
	return env == EnvDev || env == EnvStaging || env == EnvProd
}

func isValidAuthMode(mode ConnectorAuthMode) bool {
	return mode == AuthModeOAuthOBO || mode == AuthModeHubSignedHeader || mode == AuthModeServiceAccount
}

func isValidHTTPMethod(m string) bool {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
		return true
	default:
		return false
	}
}

func isValidBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

func isSafeRelativePath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "://") {
		return false
	}
	return true
}
