package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// LiveGuardConfig enforces strict non-production allowlist and redirect safety for `fde-cli` (Spec Kit 006 · T024).
type LiveGuardConfig struct {
	Env                  string
	AllowedTestHosts     []string
	AllowLoopbackForTest bool
	Timeout              time.Duration
}

// ParseAllowedTestHostsFlag parses comma-separated `--allowed-test-hosts` flag values.
func ParseAllowedTestHostsFlag(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// IsHTTPMethodMutation treats anything outside GET/HEAD/OPTIONS as a mutation regardless of declared kind.
func IsHTTPMethodMutation(method string) bool {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

func isBareIPOrMetadataHost(host string, allowLoopback bool) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	if h == "" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		if allowLoopback && ip.IsLoopback() {
			return false
		}
		return true
	}
	switch h {
	case "localhost":
		return !allowLoopback
	case "metadata.google.internal", "metadata", "instance-data", "instance-data.ec2.internal":
		return true
	}
	return false
}

func matchesAllowedHost(host string, allowed []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || len(allowed) == 0 {
		return false
	}
	for _, entry := range allowed {
		pat := strings.ToLower(strings.TrimSpace(entry))
		if pat == "" {
			continue
		}
		if strings.HasPrefix(pat, "*.") {
			suffix := strings.TrimPrefix(pat, "*.")
			if suffix != "" && strings.HasSuffix(h, "."+suffix) {
				return true
			}
		} else if h == pat {
			return true
		}
	}
	return false
}

// EnforceLiveTarget validates env, allowlist, bare IP/metadata ban, and real HTTP method vs declared kind.
func (c LiveGuardConfig) EnforceLiveTarget(rawURL, method, declaredKind string) error {
	env := strings.ToLower(strings.TrimSpace(c.Env))
	if env != "dev" && env != "staging" {
		return fmt.Errorf("PROD_ENV_FORBIDDEN: live execution is restricted to dev/staging, got %q", c.Env)
	}
	if len(c.AllowedTestHosts) == 0 {
		return fmt.Errorf("HOST_NOT_IN_ALLOWLIST: --allowed-test-hosts must be configured")
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("HOST_NOT_IN_ALLOWLIST: invalid URL %q", rawURL)
	}
	host := strings.ToLower(u.Hostname())
	if isBareIPOrMetadataHost(host, c.AllowLoopbackForTest) {
		return fmt.Errorf("BARE_IP_FORBIDDEN: host %q is bare IP or metadata endpoint", host)
	}
	if !matchesAllowedHost(host, c.AllowedTestHosts) {
		return fmt.Errorf("HOST_NOT_IN_ALLOWLIST: host %q is not in --allowed-test-hosts", host)
	}
	if IsHTTPMethodMutation(method) && strings.EqualFold(strings.TrimSpace(declaredKind), "query") {
		return fmt.Errorf("DISGUISED_MUTATION_BLOCKED: HTTP method %s cannot be declared as query", method)
	}
	return nil
}

// NewGuardedHTTPClient builds an HTTP client that blocks cross-origin 302/307 write redirects
// and rejects redirects to non-allowlisted or bare-IP hosts.
func NewGuardedHTTPClient(cfg LiveGuardConfig) *http.Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) == 0 {
				return nil
			}
			origin := via[0]
			sameOrigin := origin.URL.Scheme == req.URL.Scheme &&
				strings.EqualFold(origin.URL.Host, req.URL.Host)
			if IsHTTPMethodMutation(origin.Method) && !sameOrigin {
				return fmt.Errorf("CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED: write redirect from %s to %s blocked", origin.URL.Host, req.URL.Host)
			}
			if err := cfg.EnforceLiveTarget(req.URL.String(), req.Method, "mutation"); err != nil {
				return err
			}
			if len(via) >= 5 {
				return fmt.Errorf("REDIRECT_LIMIT_EXCEEDED")
			}
			return nil
		},
	}
}

// ScrubbedTraceRecord holds zero-PII structured execution telemetry emitted by live verification.
type ScrubbedTraceRecord struct {
	Method        string         `json:"method"`
	Path          string         `json:"path"`
	StatusCode    int            `json:"statusCode"`
	ResponseShape map[string]any `json:"responseShape"`
	TraceDigest   string         `json:"traceDigest"`
}

func scrubValueToShape(v any) any {
	switch val := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case string:
		return "string"
	case []any:
		if len(val) == 0 {
			return []any{"any"}
		}
		return []any{scrubValueToShape(val[0])}
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			if k == "code" || k == "errcode" || k == "statusCode" {
				out[k] = fmt.Sprintf("%v", item)
			} else {
				out[k] = scrubValueToShape(item)
			}
		}
		return out
	default:
		return "unknown"
	}
}

// BuildScrubbedTrace strips query parameters and scalar business values while preserving shape and business code.
func BuildScrubbedTrace(method, rawURL string, statusCode int, responseBody map[string]any) ScrubbedTraceRecord {
	pathOnly := "/"
	if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
		pathOnly = u.Path
	}
	shape, _ := scrubValueToShape(responseBody).(map[string]any)
	rec := ScrubbedTraceRecord{
		Method:        strings.ToUpper(strings.TrimSpace(method)),
		Path:          pathOnly,
		StatusCode:    statusCode,
		ResponseShape: shape,
	}
	raw, _ := json.Marshal(rec)
	sum := sha256.Sum256(raw)
	rec.TraceDigest = hex.EncodeToString(sum[:])
	return rec
}

func (r ScrubbedTraceRecord) JSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

// LiveVerifyReport is the zero-PII structured JSON output of `fde-cli live-verify`.
type LiveVerifyReport struct {
	Verified        bool                 `json:"verified"`
	EvidenceTier    string               `json:"evidenceTier"`
	Env             string               `json:"env"`
	ReadbackMatched bool                 `json:"readbackMatched"`
	ErrorCode       string               `json:"errorCode,omitempty"`
	ErrorMessage    string               `json:"errorMessage,omitempty"`
	PrimaryTrace    *ScrubbedTraceRecord `json:"primaryTrace,omitempty"`
	ReadbackTrace   *ScrubbedTraceRecord `json:"readbackTrace,omitempty"`
}

func extractGuardCode(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, code := range []string{
		"PROD_ENV_FORBIDDEN",
		"HOST_NOT_IN_ALLOWLIST",
		"BARE_IP_FORBIDDEN",
		"DISGUISED_MUTATION_BLOCKED",
		"CROSS_ORIGIN_WRITE_REDIRECT_BLOCKED",
		"REDIRECT_LIMIT_EXCEEDED",
		"READBACK_REQUIRED",
		"READBACK_KEY_MISMATCH",
	} {
		if strings.Contains(msg, code) {
			return code
		}
	}
	return "LIVE_VERIFY_FAILED"
}

func decodeJSONMap(r io.Reader) map[string]any {
	raw, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil || len(raw) == 0 {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func runLiveVerifyCLI(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, map[string]bool{
		"allow-loopback-for-test": true,
	})
	fs := flag.NewFlagSet("live-verify", flag.ContinueOnError)
	fs.SetOutput(stderr)

	env := fs.String("env", "staging", "target environment (dev or staging only)")
	allowedHosts := fs.String("allowed-test-hosts", "", "comma-separated allowlisted test hosts")
	allowLoopback := fs.Bool("allow-loopback-for-test", false, "allow 127.0.0.1/localhost for local unit tests only")
	method := fs.String("method", http.MethodGet, "HTTP method")
	kind := fs.String("kind", "query", "declared capability kind: query or mutation")
	targetURL := fs.String("url", "", "primary target URL")
	body := fs.String("body", "", "optional JSON body for mutation")
	readbackURL := fs.String("readback-url", "", "authoritative GET readback URL (required for mutations)")
	expectKeys := fs.String("expect-keys", "", "comma-separated keys that must match between write and readback")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}

	emit := func(rep LiveVerifyReport, code int) int {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return code
	}

	cfg := LiveGuardConfig{
		Env:                  strings.TrimSpace(*env),
		AllowedTestHosts:     ParseAllowedTestHostsFlag(*allowedHosts),
		AllowLoopbackForTest: *allowLoopback,
	}
	if err := cfg.EnforceLiveTarget(*targetURL, *method, *kind); err != nil {
		return emit(LiveVerifyReport{
			Verified:     false,
			EvidenceTier: "source_confirmed",
			Env:          cfg.Env,
			ErrorCode:    extractGuardCode(err),
			ErrorMessage: err.Error(),
		}, 1)
	}

	isMutation := IsHTTPMethodMutation(*method)
	if isMutation && strings.TrimSpace(*readbackURL) == "" {
		return emit(LiveVerifyReport{
			Verified:     false,
			EvidenceTier: "source_confirmed",
			Env:          cfg.Env,
			ErrorCode:    "READBACK_REQUIRED",
			ErrorMessage: "mutation live-verify requires --readback-url for authoritative verification",
		}, 1)
	}
	if strings.TrimSpace(*readbackURL) != "" {
		if err := cfg.EnforceLiveTarget(*readbackURL, http.MethodGet, "query"); err != nil {
			return emit(LiveVerifyReport{
				Verified:     false,
				EvidenceTier: "source_confirmed",
				Env:          cfg.Env,
				ErrorCode:    extractGuardCode(err),
				ErrorMessage: err.Error(),
			}, 1)
		}
	}

	client := NewGuardedHTTPClient(cfg)
	var bodyReader io.Reader
	if strings.TrimSpace(*body) != "" {
		bodyReader = strings.NewReader(*body)
	}
	req, err := http.NewRequest(strings.ToUpper(strings.TrimSpace(*method)), strings.TrimSpace(*targetURL), bodyReader)
	if err != nil {
		return emit(LiveVerifyReport{Verified: false, EvidenceTier: "source_confirmed", Env: cfg.Env, ErrorCode: "INVALID_REQUEST", ErrorMessage: err.Error()}, 1)
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return emit(LiveVerifyReport{Verified: false, EvidenceTier: "source_confirmed", Env: cfg.Env, ErrorCode: extractGuardCode(err), ErrorMessage: err.Error()}, 1)
	}
	primaryBody := decodeJSONMap(resp.Body)
	_ = resp.Body.Close()
	primaryTrace := BuildScrubbedTrace(req.Method, req.URL.String(), resp.StatusCode, primaryBody)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return emit(LiveVerifyReport{
			Verified:     false,
			EvidenceTier: "source_confirmed",
			Env:          cfg.Env,
			ErrorCode:    "UPSTREAM_NON_2XX",
			ErrorMessage: fmt.Sprintf("primary target returned HTTP %d", resp.StatusCode),
			PrimaryTrace: &primaryTrace,
		}, 1)
	}

	rep := LiveVerifyReport{
		Verified:        true,
		EvidenceTier:    "runtime_validated",
		Env:             cfg.Env,
		ReadbackMatched: !isMutation,
		PrimaryTrace:    &primaryTrace,
	}

	if isMutation {
		rbReq, err := http.NewRequest(http.MethodGet, strings.TrimSpace(*readbackURL), nil)
		if err != nil {
			rep.Verified, rep.EvidenceTier, rep.ErrorCode, rep.ErrorMessage = false, "source_confirmed", "INVALID_READBACK_REQUEST", err.Error()
			return emit(rep, 1)
		}
		rbResp, err := client.Do(rbReq)
		if err != nil {
			rep.Verified, rep.EvidenceTier, rep.ErrorCode, rep.ErrorMessage = false, "source_confirmed", extractGuardCode(err), err.Error()
			return emit(rep, 1)
		}
		rbBody := decodeJSONMap(rbResp.Body)
		_ = rbResp.Body.Close()
		rbTrace := BuildScrubbedTrace(http.MethodGet, rbReq.URL.String(), rbResp.StatusCode, rbBody)
		rep.ReadbackTrace = &rbTrace

		if rbResp.StatusCode < 200 || rbResp.StatusCode >= 300 {
			rep.Verified, rep.EvidenceTier, rep.ErrorCode, rep.ErrorMessage = false, "source_confirmed", "READBACK_NON_2XX", fmt.Sprintf("readback returned HTTP %d", rbResp.StatusCode)
			return emit(rep, 1)
		}
		for _, k := range ParseAllowedTestHostsFlag(*expectKeys) {
			wv, wok := primaryBody[k]
			rv, rok := rbBody[k]
			if !rok || (wok && fmt.Sprintf("%v", wv) != fmt.Sprintf("%v", rv)) {
				rep.Verified, rep.EvidenceTier, rep.ReadbackMatched = false, "source_confirmed", false
				rep.ErrorCode = "READBACK_KEY_MISMATCH"
				rep.ErrorMessage = fmt.Sprintf("authoritative readback mismatch on key %q", k)
				return emit(rep, 1)
			}
		}
		rep.ReadbackMatched = true
	}

	return emit(rep, 0)
}

