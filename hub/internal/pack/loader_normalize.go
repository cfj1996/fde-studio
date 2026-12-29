package pack

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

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
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".md") {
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
	text := string(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")))
	if strings.HasPrefix(text, "---\n") {
		rest := text[len("---\n"):]
		idx := strings.Index(rest, "\n---\n")
		endLen := len("\n---\n")
		if idx < 0 && strings.HasSuffix(rest, "\n---") {
			idx = len(rest) - len("\n---")
			endLen = len("\n---")
		}
		if idx >= 0 {
			if err := yaml.Unmarshal([]byte(rest[:idx]), &doc); err != nil {
				return KnowledgeDocSpec{}, fmt.Errorf("frontmatter yaml: %w", err)
			}
			doc.Content = strings.TrimSpace(rest[idx+endLen:])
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
