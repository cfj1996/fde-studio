package security

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

var (
	// ErrSSRFBlockedIP is returned when a resolved upstream IP falls in a forbidden private/loopback/link-local/IMDS CIDR.
	ErrSSRFBlockedIP = errors.New("security: SSRF_BLOCKED_IP: resolved address is forbidden")
	// ErrSSRFRedirectBlocked is returned when an upstream responds with an HTTP redirect blocked by SSRF policy.
	ErrSSRFRedirectBlocked = errors.New("security: SSRF_REDIRECT_BLOCKED: automatic HTTP redirects are disabled")
)

var (
	cgnatPrefix    = netip.MustParsePrefix("100.64.0.0/10")
	ietfProtoPref  = netip.MustParsePrefix("192.0.0.0/24")
	reservedV4Pref = netip.MustParsePrefix("240.0.0.0/4")
	benchV4Pref    = netip.MustParsePrefix("198.18.0.0/15")
)

// IPResolver abstracts DNS lookups so DNS pinning & rebinding tests can inject deterministic resolvers.
type IPResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// SSRFClientConfig configures an SSRF-hardened, DNS-pinned HTTP client with automatic redirects disabled.
type SSRFClientConfig struct {
	Timeout time.Duration
	// AllowPrivateForTests explicitly permits loopback/private IPs for unit/integration mock servers (httptest).
	// MUST remain false in production.
	AllowPrivateForTests bool
	// AllowedHosts optionally exempts explicit hostnames/IPs from private CIDR checks.
	AllowedHosts []string
	// Resolver overrides net.DefaultResolver for deterministic DNS lookup testing.
	Resolver IPResolver
	// Dialer overrides the base net.Dialer used to connect to the pinned IP.
	Dialer *net.Dialer
}

// IsBlockedIP reports whether ip is a loopback, RFC1918 private, link-local/IMDS (169.254.0.0/16),
// CGNAT (100.64.0.0/10), unspecified, multicast, or reserved address (including IPv4-mapped IPv6).
func IsBlockedIP(ip net.IP) bool {
	if len(ip) == 0 {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return true
	}
	if !addr.IsGlobalUnicast() {
		return true
	}
	if addr.Is4() {
		if cgnatPrefix.Contains(addr) ||
			ietfProtoPref.Contains(addr) ||
			reservedV4Pref.Contains(addr) ||
			benchV4Pref.Contains(addr) {
			return true
		}
	}
	return false
}

// NewSSRFProtectedTransport returns an *http.Transport with DNS-pinned DialContext validation.
func NewSSRFProtectedTransport(cfg SSRFClientConfig) *http.Transport {
	resolver := cfg.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	baseDialer := cfg.Dialer
	if baseDialer == nil {
		baseDialer = &net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}
	}
	allowHostSet := make(map[string]struct{}, len(cfg.AllowedHosts))
	for _, h := range cfg.AllowedHosts {
		if norm := strings.ToLower(strings.TrimSpace(h)); norm != "" {
			allowHostSet[norm] = struct{}{}
		}
	}

	dialContext := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid address %q: %v", ErrSSRFBlockedIP, addr, err)
		}
		normHost := strings.ToLower(strings.TrimSpace(host))
		_, hostExplicitlyAllowed := allowHostSet[normHost]
		allowPrivate := cfg.AllowPrivateForTests || hostExplicitlyAllowed

		ips, err := resolveAndValidateIPs(ctx, resolver, host, allowPrivate)
		if err != nil {
			return nil, err
		}

		// DNS pinning: dial the validated resolved IP directly to prevent DNS rebinding TOCTOU.
		var lastErr error
		for _, pinned := range ips {
			target := net.JoinHostPort(pinned.String(), port)
			conn, dErr := baseDialer.DialContext(ctx, network, target)
			if dErr == nil {
				return conn, nil
			}
			lastErr = dErr
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("%w: no reachable resolved IP for %q", ErrSSRFBlockedIP, host)
		}
		return nil, lastErr
	}

	return &http.Transport{
		Proxy:                 nil, // Never silently bypass SSRF dialer via environment HTTP_PROXY
		DialContext:           dialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func resolveAndValidateIPs(ctx context.Context, resolver IPResolver, host string, allowPrivate bool) ([]net.IP, error) {
	if literal := net.ParseIP(strings.Trim(host, "[]")); literal != nil {
		if !allowPrivate && IsBlockedIP(literal) {
			return nil, fmt.Errorf("%w: host=%q ip=%s", ErrSSRFBlockedIP, host, literal.String())
		}
		return []net.IP{literal}, nil
	}

	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("security: dns lookup %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: no DNS records for %q", ErrSSRFBlockedIP, host)
	}

	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if !allowPrivate && IsBlockedIP(a.IP) {
			return nil, fmt.Errorf("%w: host=%q resolved blocked ip=%s", ErrSSRFBlockedIP, host, a.IP.String())
		}
		ips = append(ips, a.IP)
	}
	return ips, nil
}

// NewSSRFProtectedHTTPClient builds an *http.Client with DNS-pinned SSRF IP filtering
// and automatic redirect following disabled (CheckRedirect returns http.ErrUseLastResponse).
func NewSSRFProtectedHTTPClient(cfg SSRFClientConfig) *http.Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: NewSSRFProtectedTransport(cfg),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
