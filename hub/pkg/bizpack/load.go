package bizpack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var defaultLayerDirs = []string{
	"shared",
	"requests",
	"objects",
	"operations",
	"ui",
	"evidence",
}

func newEmptyPack() *Pack {
	return &Pack{
		Shared:         make([]Shared, 0),
		Requests:       make([]Request, 0),
		UploadChannels: make([]UploadChannel, 0),
		ValueSets:      make([]ValueSet, 0),
		Objects:        make([]Object, 0),
		Mappings:       make([]Mapping, 0),
		Operations:     make([]Operation, 0),
		UISections:     make([]UISection, 0),
		Evidence:       make([]Evidence, 0),
		Conflicts:      make([]Conflict, 0),
		Sources:        make(map[string]string),
	}
}

// LoadSingleFile strictly decodes a single multi-document YAML 1.2 stream into a Pack.
func LoadSingleFile(r io.Reader, sourceName string) (*Pack, error) {
	if sourceName == "" {
		sourceName = "<stream>"
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s: read failed: %w", sourceName, err)
	}
	p := newEmptyPack()
	hasManifest := false
	if err := decodeStreamIntoPack(p, data, sourceName, &hasManifest); err != nil {
		return nil, err
	}
	if !hasManifest {
		return nil, fmt.Errorf("%s: missing kind: pack manifest", sourceName)
	}
	return p, nil
}

// LoadDir strictly loads `pack.yaml` and all included (or default layer) YAML files from fsys.
func LoadDir(fsys fs.FS) (*Pack, error) {
	packBytes, err := fs.ReadFile(fsys, "pack.yaml")
	if err != nil {
		return nil, fmt.Errorf("pack.yaml: %w", err)
	}
	p := newEmptyPack()
	hasManifest := false
	if err := decodeStreamIntoPack(p, packBytes, "pack.yaml", &hasManifest); err != nil {
		return nil, err
	}
	if !hasManifest {
		return nil, fmt.Errorf("pack.yaml: missing kind: pack manifest")
	}

	files, err := resolveIncludeFiles(fsys, p.Manifest.Includes)
	if err != nil {
		return nil, err
	}
	for _, relPath := range files {
		data, err := fs.ReadFile(fsys, relPath)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", relPath, err)
		}
		if err := decodeStreamIntoPack(p, data, relPath, &hasManifest); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func resolveIncludeFiles(fsys fs.FS, includes []string) ([]string, error) {
	var result []string
	seen := map[string]bool{"pack.yaml": true}
	addFile := func(f string) {
		if !seen[f] {
			seen[f] = true
			result = append(result, f)
		}
	}

	if len(includes) == 0 {
		for _, dir := range defaultLayerDirs {
			files, err := collectYAMLFilesInDir(fsys, dir)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				addFile(f)
			}
		}
		return result, nil
	}

	for _, rawInc := range includes {
		if err := validateIncludePattern(rawInc); err != nil {
			return nil, err
		}
		expanded, err := expandIncludeEntry(fsys, rawInc)
		if err != nil {
			return nil, err
		}
		for _, f := range expanded {
			addFile(f)
		}
	}
	return result, nil
}

func validateIncludePattern(inc string) error {
	if inc == "" || strings.HasPrefix(inc, "/") || strings.Contains(inc, "\\") {
		return fmt.Errorf("pack.yaml: unsafe include path %q", inc)
	}
	for _, seg := range strings.Split(inc, "/") {
		if seg == ".." {
			return fmt.Errorf("pack.yaml: parent directory traversal in include %q", inc)
		}
	}
	return nil
}

func expandIncludeEntry(fsys fs.FS, inc string) ([]string, error) {
	if strings.ContainsAny(inc, "*?[") {
		matches, err := fs.Glob(fsys, inc)
		if err != nil {
			return nil, fmt.Errorf("pack.yaml: invalid include glob %q: %w", inc, err)
		}
		sort.Strings(matches)
		var files []string
		for _, m := range matches {
			if info, statErr := fs.Stat(fsys, m); statErr == nil && !info.IsDir() {
				files = append(files, m)
			}
		}
		return files, nil
	}
	clean := path.Clean(inc)
	info, err := fs.Stat(fsys, clean)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", clean, err)
	}
	if info.IsDir() {
		return collectYAMLFilesInDir(fsys, clean)
	}
	return []string{clean}, nil
}

func collectYAMLFilesInDir(fsys fs.FS, dir string) ([]string, error) {
	if _, err := fs.Stat(fsys, dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	var files []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(path.Ext(p))
		if ext == ".yaml" || ext == ".yml" {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	sort.Strings(files)
	return files, nil
}

type docHeader struct {
	empty bool
	kind  string
}

func decodeStreamIntoPack(p *Pack, data []byte, sourceName string, hasManifest *bool) error {
	headers, err := inspectDocuments(data, sourceName)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	for _, h := range headers {
		if err := decodeOneDocument(p, dec, h, sourceName, hasManifest); err != nil {
			return err
		}
	}
	return nil
}

func inspectDocuments(data []byte, sourceName string) ([]docHeader, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var headers []docHeader
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sourceName, err)
		}
		if isEmptyDocument(&doc) {
			headers = append(headers, docHeader{empty: true})
			continue
		}
		if err := validateYAML12Node(&doc, sourceName); err != nil {
			return nil, err
		}
		hdr, err := extractHeader(&doc, sourceName)
		if err != nil {
			return nil, err
		}
		headers = append(headers, hdr)
	}
	return headers, nil
}

func isEmptyDocument(doc *yaml.Node) bool {
	if doc == nil || doc.Kind == 0 {
		return true
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return true
		}
		c := doc.Content[0]
		return c.Kind == yaml.ScalarNode && c.Tag == "!!null" && c.Value == ""
	}
	return false
}

func validateYAML12Node(n *yaml.Node, sourceName string) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("%s:%d:%d: YAML aliases (*%s) are forbidden", sourceName, n.Line, n.Column, n.Value)
	}
	if n.Anchor != "" {
		return fmt.Errorf("%s:%d:%d: YAML anchors (&%s) are forbidden", sourceName, n.Line, n.Column, n.Anchor)
	}
	if n.Kind == yaml.ScalarNode && n.Style == 0 {
		lower := strings.ToLower(strings.TrimSpace(n.Value))
		switch lower {
		case "on", "off", "yes", "no":
			return fmt.Errorf("%s:%d:%d: unquoted YAML 1.1 implicit boolean %q is forbidden", sourceName, n.Line, n.Column, n.Value)
		}
		if n.Tag == "!!bool" && lower != "true" && lower != "false" {
			return fmt.Errorf("%s:%d:%d: non-YAML-1.2 boolean literal %q is forbidden", sourceName, n.Line, n.Column, n.Value)
		}
	}
	if n.Kind == yaml.MappingNode {
		seenKeys := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.ScalarNode {
				if _, dup := seenKeys[k.Value]; dup {
					return fmt.Errorf("%s:%d:%d: duplicate YAML key %q", sourceName, k.Line, k.Column, k.Value)
				}
				seenKeys[k.Value] = struct{}{}
			}
		}
	}
	for _, child := range n.Content {
		if err := validateYAML12Node(child, sourceName); err != nil {
			return err
		}
	}
	return nil
}

func extractHeader(doc *yaml.Node, sourceName string) (docHeader, error) {
	root := doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return docHeader{}, fmt.Errorf("%s:%d:%d: expected YAML mapping document", sourceName, root.Line, root.Column)
	}
	var apiVersion, kind string
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if k.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode {
			continue
		}
		switch k.Value {
		case "apiVersion":
			apiVersion = v.Value
		case "kind":
			kind = v.Value
		}
	}
	if apiVersion != APIVersionV02 {
		return docHeader{}, fmt.Errorf("%s:%d:%d: unsupported apiVersion %q (want %q)", sourceName, root.Line, root.Column, apiVersion, APIVersionV02)
	}
	if !isValidKind(kind) {
		return docHeader{}, fmt.Errorf("%s:%d:%d: unknown kind %q", sourceName, root.Line, root.Column, kind)
	}
	return docHeader{kind: kind}, nil
}

func isValidKind(kind string) bool {
	switch kind {
	case KindPack, KindShared, KindRequest, KindUploadChannel, KindValueSet,
		KindObject, KindMapping, KindOperation, KindUISection, KindEvidence, KindConflict:
		return true
	default:
		return false
	}
}

func decodeOneDocument(p *Pack, dec *yaml.Decoder, h docHeader, sourceName string, hasManifest *bool) error {
	if h.empty {
		var dummy any
		if err := dec.Decode(&dummy); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("%s: %w", sourceName, err)
		}
		return nil
	}
	switch h.kind {
	case KindPack:
		if *hasManifest {
			return fmt.Errorf("%s: duplicate kind: pack manifest", sourceName)
		}
		var m Manifest
		if err := dec.Decode(&m); err != nil {
			return fmt.Errorf("%s: %w", sourceName, err)
		}
		p.Manifest = m
		*hasManifest = true
		p.recordSource(KindPack, m.ID, sourceName)
	case KindShared:
		return decodeAndAppend(dec, sourceName, KindShared, &p.Shared, func(v Shared) string { return v.ID }, p)
	case KindRequest:
		return decodeAndAppend(dec, sourceName, KindRequest, &p.Requests, func(v Request) string { return v.ID }, p)
	case KindUploadChannel:
		return decodeAndAppend(dec, sourceName, KindUploadChannel, &p.UploadChannels, func(v UploadChannel) string { return v.ID }, p)
	case KindValueSet:
		return decodeAndAppend(dec, sourceName, KindValueSet, &p.ValueSets, func(v ValueSet) string { return v.ID }, p)
	case KindObject:
		return decodeAndAppend(dec, sourceName, KindObject, &p.Objects, func(v Object) string { return v.ID }, p)
	case KindMapping:
		return decodeAndAppend(dec, sourceName, KindMapping, &p.Mappings, func(v Mapping) string { return v.ID }, p)
	case KindOperation:
		return decodeAndAppend(dec, sourceName, KindOperation, &p.Operations, func(v Operation) string { return v.ID }, p)
	case KindUISection:
		return decodeAndAppend(dec, sourceName, KindUISection, &p.UISections, func(v UISection) string { return v.ID }, p)
	case KindEvidence:
		return decodeAndAppend(dec, sourceName, KindEvidence, &p.Evidence, func(v Evidence) string { return v.ID }, p)
	case KindConflict:
		return decodeAndAppend(dec, sourceName, KindConflict, &p.Conflicts, func(v Conflict) string { return v.ID }, p)
	}
	return nil
}

func decodeAndAppend[T any](dec *yaml.Decoder, sourceName, kind string, dst *[]T, idOf func(T) string, p *Pack) error {
	var item T
	if err := dec.Decode(&item); err != nil {
		return fmt.Errorf("%s: %w", sourceName, err)
	}
	*dst = append(*dst, item)
	p.recordSource(kind, idOf(item), sourceName)
	return nil
}
