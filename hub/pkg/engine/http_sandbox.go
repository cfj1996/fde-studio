package engine

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// DefaultMaxResponseBytes is the default 2 MiB upper bound on a single upstream HTTP response body.
	DefaultMaxResponseBytes = 2 * 1024 * 1024
	// DefaultQueryPageMax is the default maximum page size when Pack.Manifest.Limits.QueryPageMax is unset.
	DefaultQueryPageMax = 100
	// DefaultLLMMaxBytes is the default 16 KiB serialized budget for LLMPreview payloads.
	DefaultLLMMaxBytes = 16384
	// DefaultLLMMaxRows is the default maximum row count retained in LLMPreview slices.
	DefaultLLMMaxRows = 20
	// DefaultPageSize is the default page size when pagination is active and caller omits size.
	DefaultPageSize = 20
)

var (
	errRedirectDisallowed = errors.New("engine: outbound HTTP redirects are forbidden")
	blockedCIDRPrefixes   = mustParsePrefixes(
		"0.0.0.0/8",
		"100.64.0.0/10",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"240.0.0.0/4",
		"64:ff9b::/96",
		"64:ff9b:1::/48",
		"100::/64",
		"2001:db8::/32",
		"fec0::/10",
		"2002::/16",
		"2001::/32",
	)
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// isBlockedIP returns true for loopback, private (RFC1918 / ULA), link-local/metadata,
// CGNAT, multicast, unspecified, reserved, or IPv4-mapped versions of those addresses.
func isBlockedIP(ip net.IP) bool {
	if len(ip) == 0 {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok || !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, pfx := range blockedCIDRPrefixes {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// newSandboxedHTTPClient builds an outbound HTTP client with redirect blocking and
// post-DNS Dialer.Control IP sandboxing (skipped only when cfg.AllowPrivateNet is true).
func newSandboxedHTTPClient(cfg RuntimeConfig) *http.Client {
	cfg = cfg.withDefaults()
	dialer := &net.Dialer{
		Timeout:   cfg.HTTPTimeout,
		KeepAlive: 30 * time.Second,
	}
	if !cfg.AllowPrivateNet {
		dialer.Control = func(_ string, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("engine: invalid dial address %q: %w", address, err)
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("engine: dial address %q is not a literal IP", host)
			}
			if isBlockedIP(ip) {
				return fmt.Errorf("engine: outbound dial to blocked IP %s denied", ip.String())
			}
			return nil
		}
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Timeout:   cfg.HTTPTimeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errRedirectDisallowed
		},
	}
}

func parseBaseURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("engine: RuntimeConfig.BaseURL must not be empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("engine: invalid BaseURL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("engine: BaseURL scheme %q must be http or https", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("engine: BaseURL %q must include host", raw)
	}
	if u.User != nil {
		return nil, errors.New("engine: BaseURL must not contain userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("engine: BaseURL must not contain query or fragment")
	}
	return u, nil
}

// validateOutboundURL validates an external URL (e.g. OSS presign upload target) against
// HTTPS requirements, allowed host whitelist, and non-private IP checks.
func validateOutboundURL(rawURL string, allowedHosts []string, allowPrivateNet bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("engine: invalid outbound URL %q: %w", rawURL, err)
	}
	if u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("engine: outbound URL %q must have host and no userinfo", rawURL)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowPrivateNet {
			return nil, fmt.Errorf("engine: outbound URL %q must use https", rawURL)
		}
	default:
		return nil, fmt.Errorf("engine: outbound URL %q has unsupported scheme %q", rawURL, u.Scheme)
	}
	if !isAllowedHost(u, allowedHosts) {
		return nil, fmt.Errorf("engine: outbound URL host %q is not in AllowedHosts", u.Host)
	}
	if !allowPrivateNet {
		if ip := net.ParseIP(u.Hostname()); ip != nil && isBlockedIP(ip) {
			return nil, fmt.Errorf("engine: outbound URL IP %s is blocked", ip.String())
		}
	}
	return u, nil
}

func isAllowedHost(u *url.URL, allowedHosts []string) bool {
	if len(allowedHosts) == 0 {
		return false
	}
	hostWithPort := strings.ToLower(u.Host)
	hostname := strings.ToLower(u.Hostname())
	for _, raw := range allowedHosts {
		pattern := strings.ToLower(strings.TrimSpace(raw))
		if pattern == "" {
			continue
		}
		if pattern == hostWithPort || pattern == hostname {
			return true
		}
		if strings.HasPrefix(pattern, "*.") {
			suffix := pattern[1:]
			if strings.HasSuffix(hostname, suffix) && len(hostname) > len(suffix) {
				return true
			}
		}
	}
	return false
}

// validatePathParam enforces strict single-segment safety before RFC3986 path escaping.
func validatePathParam(val string) error {
	if val == "" {
		return errors.New("engine: path param must not be empty")
	}
	if !utf8.ValidString(val) {
		return errors.New("engine: path param contains invalid UTF-8")
	}
	if val == "." || strings.Contains(val, "..") {
		return fmt.Errorf("engine: path param %q must not contain dot traversal", val)
	}
	if strings.ContainsAny(val, `/\%?;#{}`) {
		return fmt.Errorf("engine: path param %q contains forbidden characters", val)
	}
	for _, r := range val {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("engine: path param %q contains control or whitespace characters", val)
		}
	}
	return nil
}

// buildRequestURL substitutes validated path_params into pathTemplate, attaches it to baseURL,
// and verifies the resulting URL's scheme and host match baseURL verbatim.
func buildRequestURL(baseURL *url.URL, pathTemplate string, pathParams map[string]string) (*url.URL, error) {
	if baseURL == nil {
		return nil, errors.New("engine: baseURL is nil")
	}
	if err := validatePathTemplate(pathTemplate); err != nil {
		return nil, err
	}
	plainPath, rawPath, err := renderPathTemplate(pathTemplate, pathParams)
	if err != nil {
		return nil, err
	}
	u := *baseURL
	basePlain := strings.TrimSuffix(baseURL.Path, "/")
	baseRaw := strings.TrimSuffix(baseURL.EscapedPath(), "/")
	u.Path = basePlain + plainPath
	if rawPath != plainPath || baseRaw != basePlain {
		u.RawPath = baseRaw + rawPath
	} else {
		u.RawPath = ""
	}
	u.RawQuery = ""
	u.Fragment = ""

	parsed, err := url.Parse(u.String())
	if err != nil {
		return nil, fmt.Errorf("engine: invalid composed URL: %w", err)
	}
	if parsed.Scheme != baseURL.Scheme || !strings.EqualFold(parsed.Host, baseURL.Host) {
		return nil, fmt.Errorf("engine: composed URL host %q escaped BaseURL host %q", parsed.Host, baseURL.Host)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("engine: composed URL contains unexpected userinfo, query, or fragment")
	}
	return &u, nil
}

func validatePathTemplate(pathTemplate string) error {
	if !strings.HasPrefix(pathTemplate, "/") || strings.Contains(pathTemplate, "://") || strings.Contains(pathTemplate, "//") {
		return fmt.Errorf("engine: unsafe request path template %q", pathTemplate)
	}
	if strings.ContainsAny(pathTemplate, `\;#?%`) {
		return fmt.Errorf("engine: request path template %q contains forbidden characters", pathTemplate)
	}
	for _, r := range pathTemplate {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("engine: request path template %q contains control or whitespace", pathTemplate)
		}
	}
	for _, seg := range strings.Split(strings.TrimPrefix(pathTemplate, "/"), "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("engine: request path template %q must not contain dot segment %q", pathTemplate, seg)
		}
	}
	return nil
}

func renderPathTemplate(pathTemplate string, pathParams map[string]string) (string, string, error) {
	var plainBuf, rawBuf strings.Builder
	for i := 0; i < len(pathTemplate); {
		openIdx := strings.IndexByte(pathTemplate[i:], '{')
		closeIdx := strings.IndexByte(pathTemplate[i:], '}')
		if openIdx == -1 && closeIdx == -1 {
			plainBuf.WriteString(pathTemplate[i:])
			rawBuf.WriteString(pathTemplate[i:])
			break
		}
		if openIdx == -1 || closeIdx == -1 || closeIdx < openIdx {
			return "", "", fmt.Errorf("engine: malformed slot braces in path template %q", pathTemplate)
		}
		literal := pathTemplate[i : i+openIdx]
		plainBuf.WriteString(literal)
		rawBuf.WriteString(literal)

		slot := pathTemplate[i+openIdx+1 : i+closeIdx]
		if slot == "" || strings.ContainsAny(slot, "{}") {
			return "", "", fmt.Errorf("engine: invalid slot %q in path template %q", slot, pathTemplate)
		}
		val, ok := pathParams[slot]
		if !ok {
			return "", "", fmt.Errorf("engine: missing value for path slot {%s}", slot)
		}
		if err := validatePathParam(val); err != nil {
			return "", "", fmt.Errorf("path slot {%s}: %w", slot, err)
		}
		plainBuf.WriteString(val)
		rawBuf.WriteString(url.PathEscape(val))
		i += closeIdx + 1
	}
	return plainBuf.String(), rawBuf.String(), nil
}

// isForbiddenHeader reports whether a header name must not be overridden by business declarations.
func isForbiddenHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(lower, "x-forwarded-") {
		return true
	}
	switch lower {
	case "host", "authorization", "proxy-authorization", "cookie",
		"transfer-encoding", "content-length",
		"x-real-ip", "forwarded", "connection", "keep-alive",
		"proxy-connection", "te", "upgrade":
		return true
	default:
		return false
	}
}

func isRFC7230TokenChar(b byte) bool {
	if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
		return true
	}
	switch b {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}

func validateHeaderKV(name, val string) error {
	if len(name) == 0 {
		return errors.New("engine: header name must not be empty")
	}
	for i := 0; i < len(name); i++ {
		if !isRFC7230TokenChar(name[i]) {
			return fmt.Errorf("engine: invalid RFC 7230 header name %q", name)
		}
	}
	for i := 0; i < len(val); i++ {
		b := val[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return fmt.Errorf("engine: header %q value contains forbidden control byte 0x%02x", name, b)
		}
	}
	return nil
}

// readBoundedBody reads at most maxBytes from r, failing if the stream exceeds maxBytes.
func readBoundedBody(r io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxResponseBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("engine: read response body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("engine: response body exceeds limit of %d bytes", maxBytes)
	}
	return data, nil
}
