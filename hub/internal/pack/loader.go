package pack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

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
