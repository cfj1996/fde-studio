package bizpack

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

const (
	maxFlowLangFolderDepth = 4
	maxVendorFolderDepth   = 8
)

func loadFlowLangFilesIntoPack(fsys fs.FS, p *Pack) error {
	roots, err := validatedEffectiveRoots(p.Manifest.FlowLang)
	if err != nil {
		return err
	}
	if err := loadRootFlowLangFiles(fsys, roots.API, ".api", p.APIFiles); err != nil {
		return err
	}
	if err := loadRootFlowLangFiles(fsys, roots.Fn, ".fn", p.FnFiles); err != nil {
		return err
	}
	if err := loadRootFlowLangFiles(fsys, roots.Flow, ".flow", p.FlowFiles); err != nil {
		return err
	}
	lock, err := LoadPackLock(fsys)
	if err != nil {
		return err
	}
	p.Lock = lock
	if err := loadVendorFilesIntoPack(fsys, p); err != nil {
		return err
	}
	return nil
}

func validatedEffectiveRoots(cfg *FlowLangWorkspaceConfig) (FlowLangRootsConfig, error) {
	roots := EffectiveFlowLangRoots(cfg)
	for _, item := range []struct{ label, dir string }{
		{"flowlang.roots.api", roots.API},
		{"flowlang.roots.fn", roots.Fn},
		{"flowlang.roots.flow", roots.Flow},
	} {
		if err := validateSafeRootDir(item.dir); err != nil {
			return FlowLangRootsConfig{}, fmt.Errorf("pack.yaml: invalid %s %q: %w", item.label, item.dir, err)
		}
	}
	return roots, nil
}

func validateSafeRootDir(dir string) error {
	if dir == "" || strings.HasPrefix(dir, "/") || strings.HasSuffix(dir, "/") || strings.ContainsAny(dir, `\:`+"\x00") {
		return errors.New("must be a safe relative directory")
	}
	for _, seg := range strings.Split(dir, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("unsafe directory segment %q", seg)
		}
	}
	if dir == "vendor" || strings.HasPrefix(dir, "vendor/") {
		return errors.New("root directory cannot overlap vendor/")
	}
	return nil
}

func loadRootFlowLangFiles(fsys fs.FS, rootDir, ext string, dst map[string]string) error {
	files, err := collectFlowLangFilesInDir(fsys, rootDir, ext)
	if err != nil {
		return err
	}
	prefix := rootDir + "/"
	for _, rel := range files {
		if err := validateFlowLangRelPath(rel, prefix, ext); err != nil {
			return err
		}
		data, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		dst[rel] = string(data)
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
	prefix := dir + "/"
	err = fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symbolic links are forbidden in BizPack", p)
		}
		if p == dir {
			return nil
		}
		sub := strings.TrimPrefix(p, prefix)
		for _, seg := range strings.Split(sub, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
				return fmt.Errorf("%s: hidden or unsafe path segment %q is forbidden", p, seg)
			}
		}
		if d.IsDir() {
			if len(strings.Split(sub, "/")) > maxFlowLangFolderDepth {
				return fmt.Errorf("%s: directory exceeds max folder depth %d beneath %s/", p, maxFlowLangFolderDepth, dir)
			}
			return nil
		}
		if strings.ToLower(path.Ext(p)) == ext {
			if err := validateFlowLangRelPath(p, prefix, ext); err != nil {
				return err
			}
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
		return fmt.Errorf("bizpack: invalid FlowLang file path %q (must match %s**/*%s)", rel, prefix, ext)
	}
	sub := strings.TrimPrefix(rel, prefix)
	subSegs := strings.Split(sub, "/")
	if len(subSegs) == 0 {
		return fmt.Errorf("bizpack: invalid FlowLang file path %q", rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("bizpack: unsafe segment %q in FlowLang file path %q", seg, rel)
		}
	}
	folderDepth := len(subSegs) - 1
	if folderDepth > maxFlowLangFolderDepth {
		return fmt.Errorf("bizpack: FlowLang file %q exceeds max folder depth %d beneath %s (got %d)",
			rel, maxFlowLangFolderDepth, prefix, folderDepth)
	}
	base := subSegs[len(subSegs)-1]
	if len(base) <= len(ext) {
		return fmt.Errorf("bizpack: empty filename stem in FlowLang file path %q", rel)
	}
	return nil
}

var forbiddenVendorTopDirs = map[string]bool{
	"evidence":   true,
	"objects":    true,
	"operations": true,
	"ui":         true,
	"tests":      true,
	"shared":     true,
	"requests":   true,
	"conflicts":  true,
	"vendor":     true,
}

func isForbiddenVendorDir(seg string) bool {
	return forbiddenVendorTopDirs[strings.ToLower(strings.TrimSpace(seg))]
}

func loadVendorFilesIntoPack(fsys fs.FS, p *Pack) error {
	info, err := ensureNoSymlinkChain(fsys, "vendor")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return errors.New("vendor: expected directory")
	}
	var files []string
	err = fs.WalkDir(fsys, "vendor", func(pPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symbolic links are forbidden in vendor/", pPath)
		}
		if pPath == "vendor" {
			return nil
		}
		segs := strings.Split(pPath, "/")
		for _, seg := range segs {
			if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
				return fmt.Errorf("%s: hidden or unsafe path segment %q is forbidden in vendor/", pPath, seg)
			}
		}
		if d.IsDir() {
			if len(segs) >= 4 && len(segs)-3 > maxVendorFolderDepth {
				return fmt.Errorf("%s: vendor directory exceeds max depth %d", pPath, maxVendorFolderDepth)
			}
			if len(segs) >= 4 && isForbiddenVendorDir(segs[3]) {
				return fmt.Errorf("%s: forbidden directory %q in vendor/", pPath, segs[3])
			}
			return nil
		}
		if err := validateVendorRelPath(pPath); err != nil {
			return err
		}
		files = append(files, pPath)
		return nil
	})
	if err != nil {
		return fmt.Errorf("vendor: %w", err)
	}
	sort.Strings(files)
	for _, rel := range files {
		raw, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		p.VendorFiles[rel] = string(raw)
	}
	return nil
}

func validateVendorRelPath(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") ||
		strings.ContainsAny(rel, `\:`+"\x00") || !strings.HasPrefix(rel, "vendor/") {
		return fmt.Errorf("bizpack: invalid vendor file path %q", rel)
	}
	segs := strings.Split(rel, "/")
	if len(segs) < 4 {
		return fmt.Errorf("bizpack: vendor file %q must live under vendor/@org/pkg/...", rel)
	}
	if !strings.HasPrefix(segs[1], "@") || len(segs[1]) < 2 || segs[2] == "" {
		return fmt.Errorf("bizpack: vendor file %q must use scoped package path vendor/@org/pkg/...", rel)
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return fmt.Errorf("bizpack: unsafe segment %q in vendor path %q", seg, rel)
		}
	}
	folderDepth := len(segs) - 4 // subfolders beneath vendor/@org/pkg/
	if folderDepth > maxVendorFolderDepth {
		return fmt.Errorf("bizpack: vendor file %q exceeds max depth %d under vendor/@org/pkg/ (got %d)",
			rel, maxVendorFolderDepth, folderDepth)
	}
	base := segs[len(segs)-1]
	if len(segs) == 4 {
		if base != "pack.yaml" {
			return fmt.Errorf("bizpack: unsupported root vendor file %q (only pack.yaml is allowed at vendor/@org/pkg/)", rel)
		}
		return nil
	}
	if isForbiddenVendorDir(segs[3]) {
		return fmt.Errorf("bizpack: forbidden directory %q in vendor path %q", segs[3], rel)
	}
	if base == "pack.yaml" || base == PackLockFilename {
		return fmt.Errorf("bizpack: %s is forbidden in vendor subdirectory %q", base, rel)
	}
	ext := strings.ToLower(path.Ext(base))
	if ext != ".api" && ext != ".fn" && ext != ".flow" {
		return fmt.Errorf("bizpack: unsupported vendor file %q (allowed: pack.yaml, .api, .fn, .flow)", rel)
	}
	if len(base) <= len(ext) {
		return fmt.Errorf("bizpack: empty filename stem in vendor path %q", rel)
	}
	return nil
}

// isGenericFlowLangEntryPath validates a FlowLang .api/.fn/.flow path before bundle.jcs.json is decoded
// (supporting custom flowlang.roots while strictly enforcing relative segments, no hidden paths, and depth <= 4).
func isGenericFlowLangEntryPath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.ContainsAny(name, `\:`+"\x00") {
		return false
	}
	ext := strings.ToLower(path.Ext(name))
	if ext != ".api" && ext != ".fn" && ext != ".flow" {
		return false
	}
	segs := strings.Split(name, "/")
	if len(segs) < 2 {
		return false
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	base := segs[len(segs)-1]
	if len(base) <= len(ext) {
		return false
	}
	// Beneath a 1-segment root dir, depth <= 4 means len(segs) <= 6; allow up to 2-segment custom root too (max 7)
	// and strictly enforce exact configured root + depth <= 4 after bundle.jcs.json is decoded.
	return len(segs) <= maxFlowLangFolderDepth+3
}
