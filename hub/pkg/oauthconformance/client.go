package oauthconformance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var blockedCIDRPrefixes = mustParsePrefixes(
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

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// isBlockedIP returns true for loopback, RFC1918/ULA private ranges, link-local/metadata,
// CGNAT, multicast, unspecified, reserved, or IPv4-mapped forms of those addresses.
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

type probeResponse struct {
	Status  int
	Headers http.Header
	Body    []byte
}

type probeClient struct {
	httpClient      *http.Client
	allowPrivateNet bool
}

func newProbeClient(cfg TargetConfig) *probeClient {
	dialer := &net.Dialer{
		Timeout:   cfg.HTTPTimeout,
		KeepAlive: 30 * time.Second,
	}
	if !cfg.AllowPrivateNet {
		dialer.Control = func(_ string, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("oauthconformance: invalid dial address %q: %w", address, err)
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return fmt.Errorf("oauthconformance: dial address %q is not a literal IP", host)
			}
			if isBlockedIP(ip) {
				return fmt.Errorf("oauthconformance: outbound dial to blocked IP %s denied", ip.String())
			}
			return nil
		}
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		Proxy:                 nil,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &probeClient{
		allowPrivateNet: cfg.AllowPrivateNet,
		httpClient: &http.Client{
			Timeout:   cfg.HTTPTimeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *probeClient) doRequest(
	ctx context.Context,
	method string,
	rawURL string,
	body io.Reader,
	contentType string,
	headers map[string]string,
) (*probeResponse, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("build request %s %s: %w", method, rawURL, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := readBoundedBody(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	return &probeResponse{
		Status:  resp.StatusCode,
		Headers: resp.Header.Clone(),
		Body:    data,
	}, nil
}

func (c *probeClient) postForm(
	ctx context.Context,
	rawURL string,
	form url.Values,
	cfg TargetConfig,
) (*probeResponse, error) {
	vals := make(url.Values, len(form)+2)
	for k, v := range form {
		vals[k] = append([]string(nil), v...)
	}
	if vals.Get("client_id") == "" {
		vals.Set("client_id", cfg.ClientID)
	}
	if cfg.ClientSecret != "" && vals.Get("client_secret") == "" {
		vals.Set("client_secret", cfg.ClientSecret)
	}
	return c.doRequest(
		ctx,
		http.MethodPost,
		rawURL,
		strings.NewReader(vals.Encode()),
		"application/x-www-form-urlencoded",
		nil,
	)
}

func readBoundedBody(r io.Reader, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response body exceeds limit of %d bytes", maxBytes)
	}
	return data, nil
}

func generateRandomToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("crypto/rand failure: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func generateCodeVerifier() (string, error) {
	return generateRandomToken(32)
}

func computeS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func generateState() (string, error) {
	return generateRandomToken(24)
}

// buildWellKnownURL inserts a /.well-known/<suffix> segment per RFC 8414 §3 / RFC 9728.
func buildWellKnownURL(baseRaw, wellKnownPath string) (string, error) {
	u, err := url.Parse(baseRaw)
	if err != nil {
		return "", err
	}
	trimmedPath := strings.TrimSuffix(u.Path, "/")
	out := *u
	out.Path = wellKnownPath + trimmedPath
	out.RawPath = ""
	out.RawQuery = ""
	out.Fragment = ""
	return out.String(), nil
}

func buildPermissionKeysURL(resourceRaw, permPath string) (string, error) {
	u, err := url.Parse(resourceRaw)
	if err != nil {
		return "", err
	}
	out := *u
	out.Path = strings.TrimSuffix(u.Path, "/") + permPath
	out.RawPath = ""
	out.RawQuery = ""
	out.Fragment = ""
	return out.String(), nil
}

func validateEndpointURL(raw string, issuerURL *url.URL, allowPrivateNet bool) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("endpoint URL is empty")
	}
	u, err := parseStrictHTTPURL(raw, "endpoint")
	if err != nil {
		return err
	}
	if u.Fragment != "" {
		return fmt.Errorf("endpoint %q must not contain fragment", raw)
	}
	if issuerURL != nil && issuerURL.Scheme == "https" && u.Scheme != "https" {
		return fmt.Errorf("endpoint %q downgrades scheme from https to %s", raw, u.Scheme)
	}
	if issuerURL != nil && u.Scheme == "http" && !strings.EqualFold(u.Host, issuerURL.Host) {
		return fmt.Errorf("plaintext http endpoint %q must share origin host with issuer %q", raw, issuerURL.Host)
	}
	if !allowPrivateNet {
		if ip := net.ParseIP(u.Hostname()); ip != nil && isBlockedIP(ip) {
			return fmt.Errorf("endpoint %q targets blocked IP %s", raw, ip.String())
		}
	}
	return nil
}
