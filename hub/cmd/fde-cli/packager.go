package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

const (
	maxWidgetGzipBytes = 300 * 1024 // 300 KB
)

// PackageCheck records the outcome of one of the 5 pre-submission gates.
type PackageCheck struct {
	Name    string   `json:"name"`
	Passed  bool     `json:"passed"`
	Message string   `json:"message,omitempty"`
	Details []string `json:"details,omitempty"`
}

// PackageReport is the structured JSON output of `fde-cli package`.
type PackageReport struct {
	OK          bool           `json:"ok"`
	ArchivePath string         `json:"archive_path,omitempty"`
	SHA256      string         `json:"sha256,omitempty"`
	FilesCount  int            `json:"files_count"`
	Checks      []PackageCheck `json:"checks"`
	Errors      []string       `json:"errors"`
}

var secretPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"bearer_token", regexp.MustCompile(`Bearer\s+[A-Za-z0-9._\-]{8,}`)},
	{"openai_api_key", regexp.MustCompile(`\bsk-[A-Za-z0-9]{16,}\b`)},
	{"github_pat", regexp.MustCompile(`\b(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)},
	{"aws_access_key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"private_key_pem", regexp.MustCompile(`-----BEGIN (RSA |EC |DSA |OPENSSH )?PRIVATE KEY-----`)},
	{"inline_secret_value", regexp.MustCompile(`(?i)\b(api_key|secret_key|access_token|client_secret)\s*[:=]\s*["']?[A-Za-z0-9_\-\.]{16,}["']?`)},
}

func runPackage(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, nil)
	fs := flag.NewFlagSet("package", flag.ContinueOnError)
	fs.SetOutput(stderr)

	outPath := fs.String("out", "", "output .fdepack.tar.gz archive path")
	widgetDistDir := fs.String("widget-dist-dir", "", "optional directory containing precompiled widget bundles")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(stderr, "package: <packDir> is required")
		return 2
	}
	packDir := fs.Arg(0)
	if strings.TrimSpace(*outPath) == "" {
		fmt.Fprintln(stderr, "package: --out <tar.gz> is required")
		return 2
	}

	report := executePackage(packDir, strings.TrimSpace(*outPath), strings.TrimSpace(*widgetDistDir))
	if report.Errors == nil {
		report.Errors = []string{}
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)

	if !report.OK {
		for _, e := range report.Errors {
			fmt.Fprintf(stderr, "package: %s\n", e)
		}
		return 1
	}
	return 0
}

func executePackage(packDir, outPath, widgetDistDir string) PackageReport {
	report := PackageReport{
		Checks: make([]PackageCheck, 0, 5),
		Errors: []string{},
	}

	absPackDir, err := filepath.Abs(packDir)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("resolve packDir: %v", err))
		return report
	}
	absOutPath, err := filepath.Abs(outPath)
	if err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("resolve outPath: %v", err))
		return report
	}

	// Gate 1: Static validation (draft mode + optional pack-deps.lock.yaml + CEL compilation)
	p, loadErr := pack.LoadPackFromDir(absPackDir)
	var lock *pack.PackDepsLock
	if loadErr == nil {
		var lockErr error
		lock, lockErr = pack.LoadPackDepsLock(absPackDir)
		if lockErr != nil && !errors.Is(lockErr, os.ErrNotExist) {
			loadErr = lockErr
		}
	}
	gate1 := PackageCheck{Name: "static_validate", Passed: true}
	if loadErr != nil {
		gate1.Passed = false
		gate1.Message = fmt.Sprintf("failed to load pack: %v", loadErr)
		report.Errors = append(report.Errors, gate1.Message)
	} else {
		valErrs := pack.ValidatePackWithOptions(p, pack.ValidateOptions{DraftMode: true, DepsLock: lock})
		if celEng, celErr := celengine.NewEngine(); celErr != nil {
			valErrs = append(valErrs, pack.ValidationError{Code: errCodeInvalidCELExpression, Path: "cel", Message: celErr.Error()})
		} else {
			valErrs = append(valErrs, validatePackCEL(p, celEng)...)
		}
		if len(valErrs) > 0 {
			gate1.Passed = false
			gate1.Message = fmt.Sprintf("static validation failed with %d error(s)", len(valErrs))
			for _, ve := range valErrs {
				gate1.Details = append(gate1.Details, ve.Error())
				report.Errors = append(report.Errors, ve.Error())
			}
		} else {
			gate1.Message = "static validation passed with 0 errors"
		}
	}
	report.Checks = append(report.Checks, gate1)

	// Gate 2: CustomWidgetSlot security (real SHA-256 SRI + gzip <= 300KB + AST/lexer forbidden-API scan)
	gate2, resolvedWidgets := checkWidgetsSecurity(p, absPackDir, widgetDistDir)
	if !gate2.Passed {
		report.Errors = append(report.Errors, gate2.Details...)
		if len(gate2.Details) == 0 && gate2.Message != "" {
			report.Errors = append(report.Errors, gate2.Message)
		}
	}
	report.Checks = append(report.Checks, gate2)

	// Collect packable files while strictly excluding .fde-local.json, .git, *.secret*, etc.
	packFiles, collectErr := collectPackageFiles(absPackDir, absOutPath)
	if collectErr == nil && len(resolvedWidgets) > 0 {
		existing := make(map[string]bool, len(packFiles))
		for _, pf := range packFiles {
			existing[pf.relPath] = true
		}
		for _, wf := range resolvedWidgets {
			if !existing[wf.relPath] {
				packFiles = append(packFiles, wf)
				existing[wf.relPath] = true
			}
		}
		sort.Slice(packFiles, func(i, j int) bool {
			return packFiles[i].relPath < packFiles[j].relPath
		})
	}
	gate3 := PackageCheck{Name: "secret_and_dirty_scan", Passed: true}
	if collectErr != nil {
		gate3.Passed = false
		gate3.Message = fmt.Sprintf("scan pack directory: %v", collectErr)
		report.Errors = append(report.Errors, gate3.Message)
	} else {
		var secretHits []string
		for _, pf := range packFiles {
			if hits := scanFileForSecrets(pf.absPath, pf.relPath); len(hits) > 0 {
				secretHits = append(secretHits, hits...)
			}
		}
		if len(secretHits) > 0 {
			gate3.Passed = false
			gate3.Message = fmt.Sprintf("secret scan detected %d potential secret(s)", len(secretHits))
			gate3.Details = secretHits
			report.Errors = append(report.Errors, secretHits...)
		} else {
			gate3.Message = fmt.Sprintf("scanned %d file(s), 0 secrets found; local overrides excluded", len(packFiles))
		}
	}
	report.Checks = append(report.Checks, gate3)

	// Gate 4: Knowledge docs mandatory required_permissions check
	gate4 := PackageCheck{Name: "knowledge_permissions", Passed: true}
	if p != nil {
		var missingDocs []string
		docKeys := make([]string, 0, len(p.KnowledgeDocs))
		for k := range p.KnowledgeDocs {
			docKeys = append(docKeys, k)
		}
		sort.Strings(docKeys)
		for _, k := range docKeys {
			doc := p.KnowledgeDocs[k]
			if len(doc.RequiredPermissions.QualifiedKeys()) == 0 {
				missingDocs = append(missingDocs, fmt.Sprintf("knowledge doc %q missing required_permissions", k))
			}
		}
		if len(missingDocs) > 0 {
			gate4.Passed = false
			gate4.Message = fmt.Sprintf("%d knowledge doc(s) missing required_permissions", len(missingDocs))
			gate4.Details = missingDocs
			report.Errors = append(report.Errors, missingDocs...)
		} else {
			gate4.Message = fmt.Sprintf("all %d knowledge doc(s) declare required_permissions", len(docKeys))
		}
	} else {
		gate4.Passed = false
		gate4.Message = "skipped: pack failed to load"
	}
	report.Checks = append(report.Checks, gate4)

	// Gate 5: Simulation fixtures summary
	gate5 := checkSimulationFixtures(absPackDir)
	if !gate5.Passed {
		report.Errors = append(report.Errors, gate5.Details...)
	}
	report.Checks = append(report.Checks, gate5)

	// Abort before writing archive if any gate failed.
	for _, ch := range report.Checks {
		if !ch.Passed {
			return report
		}
	}

	// Build deterministic .tar.gz archive & write <out>.sha256 manifest
	shaHex, filesCount, err := writePackArchive(absOutPath, packFiles)
	if err != nil {
		report.Errors = append(report.Errors, err.Error())
		return report
	}

	manifestLine := fmt.Sprintf("%s  %s\n", shaHex, filepath.Base(absOutPath))
	if err := os.WriteFile(absOutPath+".sha256", []byte(manifestLine), 0o600); err != nil {
		report.Errors = append(report.Errors, fmt.Sprintf("write sha256 manifest: %v", err))
		return report
	}

	report.OK = true
	report.ArchivePath = absOutPath
	report.SHA256 = shaHex
	report.FilesCount = filesCount
	return report
}

type packageFile struct {
	relPath string
	absPath string
}

func isExcludedPackagePath(relPath string) bool {
	slashed := filepath.ToSlash(relPath)
	parts := strings.Split(slashed, "/")
	base := parts[len(parts)-1]
	lowerBase := strings.ToLower(base)

	for _, seg := range parts {
		if seg == ".git" || seg == "node_modules" || seg == ".DS_Store" {
			return true
		}
	}
	if lowerBase == ".fde-local.json" ||
		strings.Contains(lowerBase, ".secret") ||
		strings.HasPrefix(lowerBase, ".env") ||
		strings.HasSuffix(lowerBase, ".pem") ||
		strings.HasSuffix(lowerBase, ".key") ||
		strings.HasSuffix(lowerBase, ".tar.gz") {
		return true
	}
	return false
}

func collectPackageFiles(absPackDir, absOutPath string) ([]packageFile, error) {
	var files []packageFile
	err := filepath.WalkDir(absPackDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == absPackDir {
			return nil
		}
		rel, err := filepath.Rel(absPackDir, path)
		if err != nil {
			return err
		}
		slashed := filepath.ToSlash(rel)
		if isExcludedPackagePath(slashed) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if path == absOutPath || path == absOutPath+".sha256" {
			return nil
		}
		files = append(files, packageFile{relPath: slashed, absPath: path})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].relPath < files[j].relPath
	})
	return files, nil
}

func scanFileForSecrets(absPath, relPath string) []string {
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil
	}
	// Skip binary files containing NUL bytes.
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil
	}
	content := string(raw)
	var hits []string
	for _, sp := range secretPatterns {
		if match := sp.re.FindString(content); match != "" {
			if strings.Contains(match, "${") || strings.Contains(match, "{{") {
				continue
			}
			hits = append(hits, fmt.Sprintf("secret pattern %s matched in %s", sp.name, relPath))
		}
	}
	return hits
}

func checkWidgetsSecurity(p *pack.Pack, absPackDir, widgetDistDir string) (PackageCheck, []packageFile) {
	check := PackageCheck{Name: "widget_security", Passed: true}
	var resolved []packageFile
	if p == nil {
		check.Passed = false
		check.Message = "skipped: pack failed to load"
		return check, nil
	}

	checked := 0
	surfKeys := make([]string, 0, len(p.Surfaces))
	for k := range p.Surfaces {
		surfKeys = append(surfKeys, k)
	}
	sort.Strings(surfKeys)

	for _, surfID := range surfKeys {
		surf := p.Surfaces[surfID]
		if surf.CustomWidget == nil {
			continue
		}
		checked++
		cw := surf.CustomWidget
		bundlePath, archiveRel, err := resolveWidgetBundlePath(cw.URL, absPackDir, widgetDistDir)
		if err != nil {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("surface %q widget: %v", surfID, err))
			continue
		}
		raw, err := os.ReadFile(bundlePath)
		if err != nil {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("surface %q widget read %s: %v", surfID, bundlePath, err))
			continue
		}

		// 1. Real SHA-256 SRI verification
		sum := sha256.Sum256(raw)
		actualSRI := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
		if strings.TrimSpace(cw.SRIHash) == "" || strings.TrimSpace(cw.SRIHash) != actualSRI {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("surface %q widget SRI mismatch (declared=%q actual=%q)", surfID, cw.SRIHash, actualSRI))
		}

		// 2. Gzip size <= 300KB check
		var gzBuf bytes.Buffer
		gzw := gzip.NewWriter(&gzBuf)
		_, _ = gzw.Write(raw)
		_ = gzw.Close()
		limit := int64(maxWidgetGzipBytes)
		if cw.MaxGzipBytes > 0 && cw.MaxGzipBytes < limit {
			limit = cw.MaxGzipBytes
		}
		if int64(gzBuf.Len()) > limit {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("surface %q widget gzip size %d bytes exceeds limit %d bytes", surfID, gzBuf.Len(), limit))
		}

		// 3. Lexer/AST-aware forbidden API scan (strips JS comments & string literals before scanning)
		if forbidden := scanWidgetForbiddenAPIs(string(raw)); len(forbidden) > 0 {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("surface %q widget uses forbidden APIs: %s", surfID, strings.Join(forbidden, ", ")))
		}

		resolved = append(resolved, packageFile{relPath: archiveRel, absPath: bundlePath})
	}

	if !check.Passed {
		check.Message = fmt.Sprintf("widget security check failed with %d issue(s)", len(check.Details))
	} else if checked == 0 {
		check.Message = "no custom widgets enabled"
	} else {
		check.Message = fmt.Sprintf("verified %d custom widget bundle(s) (SRI, <=300KB gzip, zero forbidden APIs)", checked)
	}
	return check, resolved
}

func resolveWidgetBundlePath(rawURL, absPackDir, widgetDistDir string) (string, string, error) {
	u := strings.TrimSpace(rawURL)
	if strings.HasPrefix(u, "widget://") {
		trimmed := strings.TrimPrefix(u, "widget://")
		parts := strings.SplitN(trimmed, "/", 2)
		slotID := parts[0]
		fileRel := "bundle.js"
		if len(parts) == 2 && parts[1] != "" {
			fileRel = parts[1]
		}
		archiveRel := filepath.ToSlash(filepath.Join("widgets", slotID, "dist", fileRel))
		var candidates []string
		if widgetDistDir != "" {
			candidates = append(candidates,
				filepath.Join(widgetDistDir, slotID, "dist", fileRel),
				filepath.Join(widgetDistDir, slotID, fileRel),
				filepath.Join(widgetDistDir, fileRel),
			)
		}
		candidates = append(candidates,
			filepath.Join(absPackDir, "widgets", slotID, "dist", fileRel),
			filepath.Join(absPackDir, "widgets", slotID, fileRel),
		)
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c, archiveRel, nil
			}
		}
		return "", "", fmt.Errorf("bundle for %q not found under widgets/%s/dist/", u, slotID)
	}
	return "", "", fmt.Errorf("custom_widget.url %q must use logical pack path widget://<slot_id>/bundle.js", u)
}

var forbiddenWidgetAPIs = []struct {
	name string
	re   *regexp.Regexp
}{
	{"fetch", regexp.MustCompile(`\bfetch\s*\(`)},
	{"XMLHttpRequest", regexp.MustCompile(`\bXMLHttpRequest\b`)},
	{"WebSocket", regexp.MustCompile(`\bWebSocket\b`)},
	{"eval", regexp.MustCompile(`\beval\s*\(`)},
	{"new Function", regexp.MustCompile(`\bnew\s+Function\s*\(`)},
	{"Function", regexp.MustCompile(`\bFunction\s*\(`)},
}

// stripJSCommentsAndStrings strips line comments, block comments, and string literals so identifier scans
// operate strictly on executable JS syntax tokens rather than comments or display strings.
func stripJSCommentsAndStrings(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	for i := 0; i < n; i++ {
		c := src[i]
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			b.WriteByte(' ')
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			b.WriteByte(' ')
			i++
			for i < n {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == quote {
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func scanWidgetForbiddenAPIs(src string) []string {
	cleaned := stripJSCommentsAndStrings(src)
	var hits []string
	seen := map[string]bool{}
	for _, api := range forbiddenWidgetAPIs {
		if api.re.MatchString(cleaned) && !seen[api.name] {
			seen[api.name] = true
			hits = append(hits, api.name)
		}
	}
	return hits
}

func checkSimulationFixtures(absPackDir string) PackageCheck {
	check := PackageCheck{Name: "simulation_fixtures", Passed: true}
	fixturesDir := filepath.Join(absPackDir, "fixtures")
	entries, err := os.ReadDir(fixturesDir)
	if err != nil {
		if os.IsNotExist(err) {
			check.Message = "no fixtures directory present (0 regression fixtures)"
			return check
		}
		check.Passed = false
		check.Details = append(check.Details, fmt.Sprintf("read fixtures dir: %v", err))
		return check
	}
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(fixturesDir, e.Name()))
		if rErr != nil {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("read fixture %s: %v", e.Name(), rErr))
			continue
		}
		var tmp any
		if jErr := json.Unmarshal(raw, &tmp); jErr != nil {
			check.Passed = false
			check.Details = append(check.Details, fmt.Sprintf("invalid JSON in fixture %s: %v", e.Name(), jErr))
			continue
		}
		count++
	}
	if check.Passed {
		check.Message = fmt.Sprintf("verified %d simulation fixture file(s)", count)
	} else {
		check.Message = "invalid simulation fixture JSON detected"
	}
	return check
}

func writePackArchive(absOutPath string, files []packageFile) (string, int, error) {
	if err := os.MkdirAll(filepath.Dir(absOutPath), 0o755); err != nil {
		return "", 0, fmt.Errorf("create output directory: %w", err)
	}

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	for _, pf := range files {
		if isExcludedPackagePath(pf.relPath) {
			continue
		}
		data, err := os.ReadFile(pf.absPath)
		if err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return "", 0, fmt.Errorf("read %s: %w", pf.relPath, err)
		}
		hdr := &tar.Header{
			Name: pf.relPath,
			Mode: 0o644,
			Size: int64(len(data)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return "", 0, fmt.Errorf("write tar header %s: %w", pf.relPath, err)
		}
		if _, err := tw.Write(data); err != nil {
			_ = tw.Close()
			_ = gzw.Close()
			return "", 0, fmt.Errorf("write tar body %s: %w", pf.relPath, err)
		}
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return "", 0, fmt.Errorf("close tar: %w", err)
	}
	if err := gzw.Close(); err != nil {
		return "", 0, fmt.Errorf("close gzip: %w", err)
	}

	archiveBytes := buf.Bytes()
	if int64(len(archiveBytes)) > pack.MaxAssetSizeBytes {
		return "", 0, fmt.Errorf("archive size %d bytes exceeds max %d bytes", len(archiveBytes), pack.MaxAssetSizeBytes)
	}
	if err := os.WriteFile(absOutPath, archiveBytes, 0o600); err != nil {
		return "", 0, fmt.Errorf("write archive %s: %w", absOutPath, err)
	}
	sum := sha256.Sum256(archiveBytes)
	return hex.EncodeToString(sum[:]), len(files), nil
}
