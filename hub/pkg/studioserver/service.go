package studioserver

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

const defaultOAuthRedirectURI = "http://127.0.0.1:8090/hub/api/oauth/callback"

// Service implements the pure-Go Studio engine operations backed directly by
// hub/pkg/bizpack, hub/pkg/engine, and hub/pkg/oauthconformance.
type Service struct {
	cfg         Config
	allowedRoot string
	now         func() time.Time

	simMu    sync.Mutex
	sessions map[string]*simSession
}

// NewService constructs a Studio Service from cfg.
func NewService(cfg Config) (*Service, error) {
	if len(cfg.SigningKey) > 0 && len(cfg.SigningKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("studioserver: invalid signing key size %d", len(cfg.SigningKey))
	}
	var resolvedRoot string
	if strings.TrimSpace(cfg.AllowedRoot) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(cfg.AllowedRoot))
		if err != nil {
			return nil, fmt.Errorf("studioserver: resolve allowed_root: %w", err)
		}
		if eval, err := filepath.EvalSymlinks(abs); err == nil {
			abs = eval
		}
		resolvedRoot = filepath.Clean(abs)
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		cfg:         cfg,
		allowedRoot: resolvedRoot,
		now:         nowFn,
		sessions:    make(map[string]*simSession),
	}, nil
}

// Validate loads pack_dir and runs static validation and publish-gate checks.
func (s *Service) Validate(_ context.Context, req ValidateRequest) (*ValidateResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	pack, err := bizpack.LoadDir(os.DirFS(cleanDir))
	if err != nil {
		return &ValidateResponse{
			Valid:       false,
			Publishable: false,
			Issues: []ValidationIssue{{
				Code:     "load_error",
				Severity: "error",
				Path:     "pack.yaml",
				Message:  err.Error(),
			}},
			UnresolvedConflicts: 0,
		}, nil
	}

	staticIssues := bizpack.Validate(pack)
	pubIssues := bizpack.CheckPublishable(pack, req.ApprovedLocalEvidence)
	unresolved := countUnresolvedConflicts(pack.Conflicts)

	warnings := bizpack.PackWarnings(pack)
	issues := make([]ValidationIssue, 0, len(pubIssues)+len(warnings))
	for _, iss := range pubIssues {
		issues = append(issues, ValidationIssue{
			Code:     iss.Code,
			Severity: "error",
			Path:     iss.Path,
			Message:  iss.Message,
		})
	}
	for _, warn := range warnings {
		issues = append(issues, ValidationIssue{
			Code:     warn.Code,
			Severity: "warning",
			Path:     warn.Path,
			Message:  warn.Message,
		})
	}
	return &ValidateResponse{
		Valid:               len(staticIssues) == 0,
		Publishable:         len(pubIssues) == 0 && unresolved == 0,
		PackID:              pack.Manifest.ID,
		Version:             pack.Manifest.Version,
		Issues:              issues,
		UnresolvedConflicts: unresolved,
	}, nil
}

// Rescan computes LF-normalized SHA-256 slice hashes for all pack evidence
// under source_roots and propagates impact via bizpack.AnalyzeImpact.
func (s *Service) Rescan(_ context.Context, req RescanRequest) (*RescanResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	roots, fallbackRoot, err := s.prepareSourceRoots(cleanDir, req.SourceRoot, req.SourceRoots)
	if err != nil {
		return nil, err
	}
	pack, err := bizpack.LoadDir(os.DirFS(cleanDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_load_failed", Message: err.Error()}
	}

	entries := make([]RescanEntry, 0, len(pack.Evidence))
	currentHashes := make(map[string]string, len(pack.Evidence))
	shifted := make(map[string]bool)
	driftedCount, shiftedCount := 0, 0

	for _, ev := range pack.Evidence {
		root := pickEvidenceRoot(ev.Material, roots, fallbackRoot)
		entry, hashVal, isShifted := scanEvidenceItem(ev, root)
		entries = append(entries, entry)
		if hashVal != "" {
			currentHashes[ev.ID] = hashVal
		}
		if isShifted {
			shifted[ev.ID] = true
			shiftedCount++
		} else if entry.Status == "drifted" {
			driftedCount++
		}
	}

	impact := bizpack.AnalyzeImpact(pack, currentHashes, shifted)
	return &RescanResponse{
		ScannedAt:          s.now().UTC().Format(time.RFC3339),
		TotalEvidence:      len(pack.Evidence),
		DriftedCount:       driftedCount,
		ShiftedCount:       shiftedCount,
		Entries:            entries,
		AffectedObjects:    nonNilStrings(impact.Objects),
		AffectedOperations: nonNilStrings(impact.Operations),
		AffectedRules:      impact.Rules,
	}, nil
}

// OAuthConformance runs the 6-check OAuth 2.1 + PKCE + permission-keys suite.
func (s *Service) OAuthConformance(ctx context.Context, req OAuthConformanceRequest) (*oauthconformance.Report, error) {
	issuer := normalizeIssuer(req.DiscoveryURL, req.BaseURL)
	if issuer == "" {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "discovery_url or base_url is required"}
	}
	redirectURI := strings.TrimSpace(req.RedirectURI)
	if redirectURI == "" {
		redirectURI = defaultOAuthRedirectURI
	}
	var authHeaders map[string]string
	if user := strings.TrimSpace(req.TestUsername); user != "" {
		authHeaders = map[string]string{"X-Mock-Auto-Approve-User": user}
	}
	scopes := req.Scopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "product:read", "product:write", "permission:read"}
	}
	target := oauthconformance.TargetConfig{
		Issuer:             issuer,
		Resource:           strings.TrimSpace(req.BaseURL),
		ClientID:           strings.TrimSpace(req.ClientID),
		ClientSecret:       req.ClientSecret,
		RedirectURI:        redirectURI,
		Scopes:             scopes,
		PermissionKeysPath: strings.TrimSpace(req.PermissionKeysPath),
		AuthorizeHeaders:   authHeaders,
		AllowPrivateNet:    req.AllowPrivateNet,
		HTTPTimeout:        10 * time.Second,
	}
	report, err := oauthconformance.Run(ctx, target)
	if err != nil {
		return nil, &ServiceError{
			Status:  http.StatusBadRequest,
			Code:    "conformance_error",
			Message: redactSecret(err.Error(), req.ClientSecret),
		}
	}
	if req.ClientSecret != "" {
		for i := range report.Checks {
			report.Checks[i].Detail = redactSecret(report.Checks[i].Detail, req.ClientSecret)
		}
	}
	return report, nil
}

// Pack enforces publish-gate invariants, computes optional version diff, and
// signs a deterministic .fdepack archive using the configured Ed25519 key.
func (s *Service) Pack(_ context.Context, req PackRequest) (*PackResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	pack, err := bizpack.LoadDir(os.DirFS(cleanDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_load_failed", Message: err.Error()}
	}
	pubIssues := bizpack.CheckPublishable(pack, req.ApprovedLocalEvidence)
	unresolved := countUnresolvedConflicts(pack.Conflicts)
	if len(pubIssues) > 0 || unresolved > 0 {
		msg := fmt.Sprintf("pack is not publishable: %d issue(s), %d unresolved conflict(s)", len(pubIssues), unresolved)
		if len(pubIssues) > 0 {
			msg = fmt.Sprintf("%s (first: %s at %s: %s)", msg, pubIssues[0].Code, pubIssues[0].Path, pubIssues[0].Message)
		}
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_not_publishable", Message: msg}
	}

	keyID := strings.TrimSpace(req.KeyID)
	if keyID == "" {
		keyID = strings.TrimSpace(s.cfg.SigningKeyID)
	}
	if keyID == "" || len(s.cfg.SigningKey) != ed25519.PrivateKeySize {
		return nil, &ServiceError{Status: http.StatusInternalServerError, Code: "signing_key_missing", Message: "server ed25519 signing key is not configured"}
	}

	diff, err := s.computePackDiff(req.PreviousPackDir, pack)
	if err != nil {
		return nil, err
	}
	archiveBytes, err := bizpack.BuildArchive(pack, bizpack.BuildOptions{
		KeyID:                 keyID,
		PrivateKey:            s.cfg.SigningKey,
		VerifiedAt:            s.now().UTC(),
		ApprovedLocalEvidence: req.ApprovedLocalEvidence,
	})
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_build_failed", Message: err.Error()}
	}
	sum := sha256.Sum256(archiveBytes)
	return &PackResponse{
		PackID:        pack.Manifest.ID,
		Version:       pack.Manifest.Version,
		Filename:      fmt.Sprintf("%s-%s.fdepack", pack.Manifest.ID, pack.Manifest.Version),
		BundleSHA256:  "sha256:" + hex.EncodeToString(sum[:]),
		ArchiveBase64: base64.StdEncoding.EncodeToString(archiveBytes),
		SizeBytes:     len(archiveBytes),
		Diff:          diff,
	}, nil
}

func (s *Service) computePackDiff(previousPackDir string, newPack *bizpack.Pack) ([]bizpack.DiffChange, error) {
	diff := make([]bizpack.DiffChange, 0)
	if strings.TrimSpace(previousPackDir) == "" {
		return diff, nil
	}
	prevDir, err := s.cleanDir(previousPackDir, "previous_pack_dir")
	if err != nil {
		return nil, err
	}
	oldPack, err := bizpack.LoadDir(os.DirFS(prevDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "previous_pack_load_failed", Message: err.Error()}
	}
	if changes := bizpack.Diff(oldPack, newPack); len(changes) > 0 {
		return changes, nil
	}
	return diff, nil
}

func (s *Service) cleanDir(raw, field string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: field + " must not be empty"}
	}
	if hasControlOrTraversal(trimmed) {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: field + " contains forbidden control or traversal segments"}
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: fmt.Sprintf("resolve %s: %v", field, err)}
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: field + " does not exist or is not a directory"}
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "invalid_path", Message: fmt.Sprintf("resolve symlinks for %s: %v", field, err)}
	}
	resolved = filepath.Clean(resolved)
	if s.allowedRoot != "" && !isPathWithin(resolved, s.allowedRoot) {
		return "", &ServiceError{Status: http.StatusBadRequest, Code: "path_outside_root", Message: field + " escapes configured allowed root"}
	}
	return resolved, nil
}

func (s *Service) prepareSourceRoots(packDir, singleRoot string, rawRoots map[string]string) (map[string]string, string, error) {
	roots := make(map[string]string, len(rawRoots))
	for k, v := range rawRoots {
		if strings.TrimSpace(v) == "" {
			continue
		}
		clean, err := s.cleanDir(v, "source_roots."+k)
		if err != nil {
			return nil, "", err
		}
		roots[k] = clean
	}
	fallback := packDir
	if strings.TrimSpace(singleRoot) != "" {
		clean, err := s.cleanDir(singleRoot, "source_root")
		if err != nil {
			return nil, "", err
		}
		fallback = clean
	} else if r, ok := roots["default"]; ok {
		fallback = r
	} else if r, ok := roots["*"]; ok {
		fallback = r
	} else if len(roots) == 1 {
		for _, r := range roots {
			fallback = r
		}
	}
	return roots, fallback, nil
}

func pickEvidenceRoot(material string, roots map[string]string, fallback string) string {
	if r, ok := roots[material]; ok && r != "" {
		return r
	}
	return fallback
}

func scanEvidenceItem(ev bizpack.Evidence, root string) (RescanEntry, string, bool) {
	entry := RescanEntry{
		EvidenceID:   ev.ID,
		File:         ev.Locator.File,
		Symbol:       ev.Locator.Symbol,
		Status:       "missing",
		ExpectedHash: ev.ContentHash,
	}
	if root == "" || strings.TrimSpace(ev.Locator.File) == "" || hasControlOrTraversal(ev.Locator.File) || filepath.IsAbs(ev.Locator.File) {
		return entry, "", false
	}
	target := filepath.Join(root, filepath.FromSlash(ev.Locator.File))
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil || !isPathWithin(resolved, root) {
		return entry, "", false
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return entry, "", false
	}
	actualHash, isShifted, err := bizpack.NormalizeAndHashSlice(data, ev.Locator.Lines, ev.Locator.Symbol, ev.ContentHash)
	if err != nil {
		fullHash, _, _ := bizpack.NormalizeAndHashSlice(data, "", "", "")
		entry.Status = "drifted"
		entry.ActualHash = fullHash
		return entry, fullHash, false
	}
	entry.ActualHash = actualHash
	if actualHash == ev.ContentHash {
		entry.Status = "ok"
		return entry, actualHash, false
	}
	if isShifted {
		entry.Status = "shifted"
		return entry, actualHash, true
	}
	entry.Status = "drifted"
	return entry, actualHash, false
}

func countUnresolvedConflicts(conflicts []bizpack.Conflict) int {
	n := 0
	for _, cf := range conflicts {
		if cf.Status != "resolved" {
			n++
		}
	}
	return n
}

func normalizeIssuer(discoveryURL, baseURL string) string {
	raw := strings.TrimSpace(discoveryURL)
	if raw == "" {
		raw = strings.TrimSpace(baseURL)
	}
	raw = strings.TrimSuffix(raw, "/.well-known/oauth-authorization-server")
	return strings.TrimRight(raw, "/")
}

func hasControlOrTraversal(p string) bool {
	for _, r := range p {
		if unicode.IsControl(r) {
			return true
		}
	}
	normalized := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isPathWithin(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func redactSecret(text, secret string) string {
	if secret == "" || text == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return in
}
