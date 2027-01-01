package studioserver

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/flowlang"
)

const maxStudioFlowLangFolderDepth = 4

// FlowLangFileEntry represents one .api, .fn, or .flow source file inside a pack directory.
type FlowLangFileEntry struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// FlowLangFilesResponse is returned by GET /api/v1/flowlang/files (and /studio/v2/flowlang/files).
type FlowLangFilesResponse struct {
	PackDir      string                 `json:"pack_dir"`
	APIs         []FlowLangFileEntry    `json:"apis"`
	Fns          []FlowLangFileEntry    `json:"fns"`
	Flows        []FlowLangFileEntry    `json:"flows"`
	ModuleConfig *flowlang.ModuleConfig `json:"module_config,omitempty"`
}

// FlowLangSaveRequest is accepted by POST /api/v1/flowlang/files/save.
type FlowLangSaveRequest struct {
	PackDir string `json:"pack_dir"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

// FlowLangSaveResponse is returned by POST /api/v1/flowlang/files/save.
type FlowLangSaveResponse struct {
	OK      bool   `json:"ok"`
	PackDir string `json:"pack_dir"`
	Path    string `json:"path"`
	Bytes   int    `json:"bytes"`
}

type secretRedlineRule struct {
	re   *regexp.Regexp
	desc string
}

var flowLangSecretRules = []secretRedlineRule{
	{re: regexp.MustCompile(`(?im)^\s*['"]?(baseUrl|base_url)['"]?\s*:`), desc: "environment baseUrl/base_url"},
	{re: regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-+/=]{6,}`), desc: "Bearer token"},
	{re: regexp.MustCompile(`(?im)^\s*['"]?x-c3-token['"]?\s*:\s*['"]?\S+`), desc: "x-c3-token credential header"},
	{re: regexp.MustCompile(`(?i)\b(access_token|refresh_token|client_secret|api_key)\b\s*[:=]`), desc: "raw secret/token field"},
	{re: regexp.MustCompile(`(?im)^\s*['"]?authorization['"]?\s*:\s*['"]?\S+`), desc: "Authorization header"},
	{re: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`), desc: "private key material"},
	{re: regexp.MustCompile(`\b(sk-[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{12,}|fde_dev_[A-Za-z0-9_\-]{8,})\b`), desc: "raw API/dev token"},
}

func (h *Handler) handleFlowLangProtocol(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxStudioRequestBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return
	}
	if len(raw) > maxStudioRequestBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds maximum allowed size")
		return
	}
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must not be empty")
		return
	}
	resp := flowlang.HandleProtocolJSON(raw)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp)
}

func (h *Handler) handleFlowLangFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only GET is supported")
		return
	}
	packDir := r.URL.Query().Get("pack_dir")
	resp, err := h.svc.ListFlowLangFiles(packDir)
	writeResult(w, resp, err)
}

func (h *Handler) handleFlowLangFilesSave(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req FlowLangSaveRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.SaveFlowLangFile(req)
	writeResult(w, resp, err)
}

// ListFlowLangFiles recursively reads apis/**/*.api, fns/**/*.fn, and flows/**/*.flow
// (or configured pack.yaml roots) under packDir without creating any directories or files.
func (s *Service) ListFlowLangFiles(packDir string) (*FlowLangFilesResponse, error) {
	cleanDir, err := s.cleanDir(packDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	modCfg, err := bizpack.LoadFlowLangModuleConfig(os.DirFS(cleanDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_pack_manifest", Message: err.Error()}
	}
	apiRoot, fnRoot, flowRoot := resolveStudioModuleRoots(modCfg)
	apis, err := scanFlowLangSubdir(cleanDir, apiRoot, ".api")
	if err != nil {
		return nil, err
	}
	fns, err := scanFlowLangSubdir(cleanDir, fnRoot, ".fn")
	if err != nil {
		return nil, err
	}
	flows, err := scanFlowLangSubdir(cleanDir, flowRoot, ".flow")
	if err != nil {
		return nil, err
	}
	return &FlowLangFilesResponse{
		PackDir:      cleanDir,
		APIs:         apis,
		Fns:          fns,
		Flows:        flows,
		ModuleConfig: modCfg,
	}, nil
}

// SaveFlowLangFile validates path (apis/**/*.api, fns/**/*.fn, flows/**/*.flow; depth <= 4)
// and secret redlines, then atomically writes the file, safely creating subfolders.
func (s *Service) SaveFlowLangFile(req FlowLangSaveRequest) (*FlowLangSaveResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	modCfg, cfgErr := bizpack.LoadFlowLangModuleConfig(os.DirFS(cleanDir))
	if cfgErr != nil {
		modCfg = nil
	}
	apiRoot, fnRoot, flowRoot := resolveStudioModuleRoots(modCfg)
	cleanRel, err := validateFlowLangSavePath(req.Path, apiRoot, fnRoot, flowRoot)
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: err.Error()}
	}
	if err := assertNoFlowLangSecrets(cleanRel, req.Content); err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "secret_redline_violation", Message: err.Error()}
	}

	target := filepath.Join(cleanDir, filepath.FromSlash(cleanRel))
	parent := filepath.Dir(target)
	if err := ensureSafeParentDir(cleanDir, parent); err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: err.Error()}
	}
	if info, lerr := os.Lstat(target); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: "refusing to overwrite symbolic link"}
	}
	if err := writeFileAtomic(target, []byte(req.Content)); err != nil {
		return nil, &ServiceError{Status: http.StatusInternalServerError, Code: "write_failed", Message: err.Error()}
	}
	return &FlowLangSaveResponse{
		OK:      true,
		PackDir: cleanDir,
		Path:    cleanRel,
		Bytes:   len(req.Content),
	}, nil
}

func resolveStudioModuleRoots(cfg *flowlang.ModuleConfig) (apiRoot, fnRoot, flowRoot string) {
	apiRoot = bizpack.DefaultFlowLangAPIRoot
	fnRoot = bizpack.DefaultFlowLangFnRoot
	flowRoot = bizpack.DefaultFlowLangFlowRoot
	if cfg == nil {
		return apiRoot, fnRoot, flowRoot
	}
	if v := strings.Trim(strings.TrimSpace(cfg.Roots.API), "/"); v != "" {
		apiRoot = v
	}
	if v := strings.Trim(strings.TrimSpace(cfg.Roots.Fn), "/"); v != "" {
		fnRoot = v
	}
	if v := strings.Trim(strings.TrimSpace(cfg.Roots.Flow), "/"); v != "" {
		flowRoot = v
	}
	return apiRoot, fnRoot, flowRoot
}

func scanFlowLangSubdir(cleanRoot, subdir, ext string) ([]FlowLangFileEntry, error) {
	dirPath := filepath.Join(cleanRoot, filepath.FromSlash(subdir))
	info, err := os.Lstat(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			return []FlowLangFileEntry{}, nil
		}
		return nil, &ServiceError{Status: http.StatusInternalServerError, Code: "read_failed", Message: err.Error()}
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: subdir + " must be a regular directory"}
	}
	entries := make([]FlowLangFileEntry, 0)
	walkErr := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symbolic link forbidden at %s", p)
		}
		if p == dirPath {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		relUnderSub, err := filepath.Rel(dirPath, p)
		if err != nil {
			return err
		}
		subSegs := strings.Split(filepath.ToSlash(relUnderSub), "/")
		if d.IsDir() {
			if len(subSegs) > maxStudioFlowLangFolderDepth {
				return fmt.Errorf("directory %s exceeds max folder depth %d beneath %s/", filepath.ToSlash(relUnderSub), maxStudioFlowLangFolderDepth, subdir)
			}
			return nil
		}
		if strings.ToLower(filepath.Ext(name)) != ext {
			return nil
		}
		if len(subSegs)-1 > maxStudioFlowLangFolderDepth {
			return fmt.Errorf("file %s exceeds max folder depth %d beneath %s/", filepath.ToSlash(relUnderSub), maxStudioFlowLangFolderDepth, subdir)
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || !isPathWithin(resolved, cleanRoot) {
			return fmt.Errorf("file escapes pack_dir: %s", p)
		}
		raw, err := os.ReadFile(resolved)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(cleanRoot, p)
		if err != nil {
			return err
		}
		entries = append(entries, FlowLangFileEntry{
			Path:    filepath.ToSlash(rel),
			Content: string(raw),
		})
		return nil
	})
	if walkErr != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "read_failed", Message: walkErr.Error()}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	return entries, nil
}

func validateFlowLangSavePath(raw, apiRoot, fnRoot, flowRoot string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") ||
		strings.ContainsAny(p, `\:`+"\x00") || hasControlOrTraversal(p) {
		return "", fmt.Errorf("unsafe flowlang file path %q", raw)
	}
	var rootPrefix, ext string
	switch {
	case strings.HasPrefix(p, apiRoot+"/") && strings.HasSuffix(p, ".api"):
		rootPrefix, ext = apiRoot+"/", ".api"
	case strings.HasPrefix(p, fnRoot+"/") && strings.HasSuffix(p, ".fn"):
		rootPrefix, ext = fnRoot+"/", ".fn"
	case strings.HasPrefix(p, flowRoot+"/") && strings.HasSuffix(p, ".flow"):
		rootPrefix, ext = flowRoot+"/", ".flow"
	default:
		return "", fmt.Errorf("path %q must match %s/**/*.api, %s/**/*.fn, or %s/**/*.flow", raw, apiRoot, fnRoot, flowRoot)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("forbidden path segment %q in %q", seg, raw)
		}
	}
	sub := strings.TrimPrefix(p, rootPrefix)
	subSegs := strings.Split(sub, "/")
	if len(subSegs) == 0 {
		return "", fmt.Errorf("invalid flowlang file path %q", raw)
	}
	if folderDepth := len(subSegs) - 1; folderDepth > maxStudioFlowLangFolderDepth {
		return "", fmt.Errorf("path %q exceeds max folder depth %d beneath %s (got %d)", raw, maxStudioFlowLangFolderDepth, rootPrefix, folderDepth)
	}
	if len(subSegs[len(subSegs)-1]) <= len(ext) {
		return "", fmt.Errorf("empty filename stem in %q", raw)
	}
	return p, nil
}

func assertNoFlowLangSecrets(label, content string) error {
	for _, rule := range flowLangSecretRules {
		if rule.re.MatchString(content) {
			return fmt.Errorf("security redline violation in %q: forbidden %s", label, rule.desc)
		}
	}
	return nil
}

func ensureSafeParentDir(cleanRoot, parent string) error {
	rel, err := filepath.Rel(cleanRoot, parent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("target directory escapes pack_dir")
	}
	cur := cleanRoot
	if rel != "." {
		for _, seg := range strings.Split(rel, string(filepath.Separator)) {
			cur = filepath.Join(cur, seg)
			if info, err := os.Lstat(cur); err == nil {
				if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
					return fmt.Errorf("unsafe non-directory or symlink segment %q", seg)
				}
			} else if os.IsNotExist(err) {
				if err := os.Mkdir(cur, 0o755); err != nil {
					return err
				}
			} else {
				return err
			}
		}
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || !isPathWithin(resolved, cleanRoot) {
		return fmt.Errorf("resolved target directory escapes pack_dir")
	}
	return nil
}

func writeFileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".flowlang-save-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
