package bizpack

import (
	"archive/zip"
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
		UIViews:        make([]UIView, 0),
		Evidence:       make([]Evidence, 0),
		Conflicts:      make([]Conflict, 0),
		APIFiles:       make(map[string]string),
		FlowFiles:      make(map[string]string),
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

// LoadDir strictly loads `pack.yaml`, all included (or default layer) YAML files,
// and any FlowLang `apis/*.api` and `flows/*.flow` files from fsys (disk or ZIP).
func LoadDir(fsys fs.FS) (*Pack, error) {
	if zr, ok := fsys.(*zip.Reader); ok {
		if err := validateZipReaderPaths(zr); err != nil {
			return nil, err
		}
	}
	if _, err := ensureNoSymlinkChain(fsys, "pack.yaml"); err != nil {
		return nil, err
	}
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
	if err := loadFlowLangFilesIntoPack(fsys, p); err != nil {
		return nil, err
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
			files, err := collectYAMLFilesInDir(fsys, dir, true)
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
	if inc == "" || strings.HasPrefix(inc, "/") || strings.HasSuffix(inc, "/") || strings.Contains(inc, "\\") {
		return fmt.Errorf("pack.yaml: unsafe include path %q", inc)
	}
	if strings.Contains(inc, "**") {
		return fmt.Errorf("pack.yaml: recursive '**' glob is forbidden in include %q", inc)
	}
	segs := strings.Split(inc, "/")
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("pack.yaml: non-canonical segment %q in include %q", seg, inc)
		}
		if i == 0 && strings.HasPrefix(seg, ".") {
			return fmt.Errorf("pack.yaml: hidden path is forbidden in include %q", inc)
		}
		if i == 0 && seg == "tests" {
			return fmt.Errorf("pack.yaml: tests/ directory is excluded from pack includes (%q)", inc)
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
			if isExcludedRelPath(m) {
				continue
			}
			info, err := ensureNoSymlinkChain(fsys, m)
			if err != nil {
				return nil, err
			}
			if !info.IsDir() && isYAMLPath(m) {
				files = append(files, m)
			}
		}
		return files, nil
	}

	info, err := ensureNoSymlinkChain(fsys, inc)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return collectYAMLFilesInDir(fsys, inc, false)
	}
	if !isYAMLPath(inc) {
		return nil, fmt.Errorf("pack.yaml: included file %q must end with .yaml or .yml", inc)
	}
	return []string{inc}, nil
}

func collectYAMLFilesInDir(fsys fs.FS, dir string, ignoreMissing bool) ([]string, error) {
	info, err := ensureNoSymlinkChain(fsys, dir)
	if err != nil {
		if ignoreMissing && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected directory", dir)
	}
	var files []string
	err = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symbolic links are forbidden in BizPack", p)
		}
		if p != dir && isExcludedRelPath(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() && isYAMLPath(p) {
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

func ensureNoSymlinkChain(fsys fs.FS, rel string) (fs.FileInfo, error) {
	segs := strings.Split(rel, "/")
	var cur string
	var lastInfo fs.FileInfo
	for i, seg := range segs {
		if i == 0 {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		info, err := fs.Lstat(fsys, cur)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", cur, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s: symbolic links are forbidden in BizPack", cur)
		}
		lastInfo = info
	}
	return lastInfo, nil
}

func isExcludedRelPath(rel string) bool {
	if rel == "tests" || strings.HasPrefix(rel, "tests/") {
		return true
	}
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func isYAMLPath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return ext == ".yaml" || ext == ".yml"
}

func validateZipReaderPaths(zr *zip.Reader) error {
	for _, f := range zr.File {
		name := f.Name
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, `\:`+"\x00") {
			return fmt.Errorf("bizpack: unsafe zip entry path %q", name)
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("bizpack: symbolic link zip entry %q is forbidden", name)
		}
		trimmed := strings.TrimSuffix(name, "/")
		for _, seg := range strings.Split(trimmed, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return fmt.Errorf("bizpack: non-canonical zip entry path %q", name)
			}
		}
	}
	return nil
}

func loadFlowLangFilesIntoPack(fsys fs.FS, p *Pack) error {
	apiFiles, err := collectFlowLangFilesInDir(fsys, "apis", ".api")
	if err != nil {
		return err
	}
	for _, rel := range apiFiles {
		if err := validateFlowLangRelPath(rel, "apis/", ".api"); err != nil {
			return err
		}
		data, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		p.APIFiles[rel] = string(data)
	}
	flowFiles, err := collectFlowLangFilesInDir(fsys, "flows", ".flow")
	if err != nil {
		return err
	}
	for _, rel := range flowFiles {
		if err := validateFlowLangRelPath(rel, "flows/", ".flow"); err != nil {
			return err
		}
		data, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		p.FlowFiles[rel] = string(data)
	}
	return nil
}

func collectFlowLangFilesInDir(fsys fs.FS, dir, ext string) ([]string, error) {
	info, err := ensureNoSymlinkChain(fsys, dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected directory", dir)
	}
	var files []string
	err = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symbolic links are forbidden in BizPack", p)
		}
		if p != dir && isExcludedRelPath(p) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() && strings.ToLower(path.Ext(p)) == ext {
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

func validateFlowLangRelPath(rel, prefix, ext string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") ||
		strings.ContainsAny(rel, `\:`+"\x00") || !strings.HasPrefix(rel, prefix) || !strings.HasSuffix(rel, ext) {
		return fmt.Errorf("bizpack: invalid FlowLang file path %q (must match %s*%s)", rel, prefix, ext)
	}
	segs := strings.Split(rel, "/")
	if len(segs) < 2 {
		return fmt.Errorf("bizpack: invalid FlowLang file path %q", rel)
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("bizpack: unsafe segment %q in FlowLang file path %q", seg, rel)
		}
	}
	base := segs[len(segs)-1]
	if len(base) <= len(ext) {
		return fmt.Errorf("bizpack: empty filename stem in FlowLang file path %q", rel)
	}
	return nil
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
	case KindUIView:
		return decodeAndAppend(dec, sourceName, KindUIView, &p.UIViews, func(v UIView) string { return v.ID }, p)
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
