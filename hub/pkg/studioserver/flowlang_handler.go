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

	"github.com/cfj1996/flowlang"
)

// FlowLangFileEntry represents one .api or .flow source file inside a pack directory.
type FlowLangFileEntry struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// FlowLangFilesResponse is returned by GET /api/v1/flowlang/files (and /studio/v2/flowlang/files).
type FlowLangFilesResponse struct {
	PackDir string              `json:"pack_dir"`
	APIs    []FlowLangFileEntry `json:"apis"`
	Flows   []FlowLangFileEntry `json:"flows"`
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

// ListFlowLangFiles reads apis/*.api and flows/*.flow under packDir without creating any files.
func (s *Service) ListFlowLangFiles(packDir string) (*FlowLangFilesResponse, error) {
	cleanDir, err := s.cleanDir(packDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	apis, err := scanFlowLangSubdir(cleanDir, "apis", ".api")
	if err != nil {
		return nil, err
	}
	flows, err := scanFlowLangSubdir(cleanDir, "flows", ".flow")
	if err != nil {
		return nil, err
	}
	return &FlowLangFilesResponse{
		PackDir: cleanDir,
		APIs:    apis,
		Flows:   flows,
	}, nil
}

// SaveFlowLangFile validates path and secret redlines, then atomically writes apis/*.api or flows/*.flow.
func (s *Service) SaveFlowLangFile(req FlowLangSaveRequest) (*FlowLangSaveResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	cleanRel, err := validateFlowLangSavePath(req.Path)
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

func scanFlowLangSubdir(cleanRoot, subdir, ext string) ([]FlowLangFileEntry, error) {
	dirPath := filepath.Join(cleanRoot, subdir)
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
		name := d.Name()
		if p != dirPath && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || strings.ToLower(filepath.Ext(name)) != ext {
			return nil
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

func validateFlowLangSavePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") ||
		strings.ContainsAny(p, `\:`+"\x00") || hasControlOrTraversal(p) {
		return "", fmt.Errorf("unsafe flowlang file path %q", raw)
	}
	isAPI := strings.HasPrefix(p, "apis/") && strings.HasSuffix(p, ".api")
	isFlow := strings.HasPrefix(p, "flows/") && strings.HasSuffix(p, ".flow")
	if !isAPI && !isFlow {
		return "", fmt.Errorf("path %q must match apis/*.api or flows/*.flow", raw)
	}
	segs := strings.Split(p, "/")
	if len(segs) < 2 {
		return "", fmt.Errorf("invalid flowlang file path %q", raw)
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("forbidden path segment %q in %q", seg, raw)
		}
	}
	extLen := 4
	if isFlow {
		extLen = 5
	}
	if len(segs[len(segs)-1]) <= extLen {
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
