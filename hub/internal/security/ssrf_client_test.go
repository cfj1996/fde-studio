package security_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
)

type stubResolver struct {
	ips []net.IPAddr
	err error
}

func (r stubResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.ips, nil
}

func TestIsBlockedIP_CoversPrivateLoopbackIMDSAndMappedIPv6(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"127.255.255.254",
		"10.0.0.1",
		"172.16.0.1",
		"172.31.255.255",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"224.0.0.1",
		"240.0.0.1",
		"::1",
		"::",
		"fe80::1",
		"fc00::1",
		"fd12:3456:789a::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.5",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("failed to parse IP %q", raw)
		}
		if !security.IsBlockedIP(ip) {
			t.Errorf("expected IP %q to be blocked by SSRF policy", raw)
		}
	}

	allowed := []string{
		"8.8.8.8",
		"1.1.1.1",
		"93.184.216.34",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if security.IsBlockedIP(ip) {
			t.Errorf("expected public IP %q to be allowed", raw)
		}
	}
}

func TestSSRFClient_BlocksPrivateDNSAndLoopbackByDefault(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Default client MUST block direct loopback httptest server.
	client := security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
		Timeout: 2 * time.Second,
	})
	resp, err := client.Get(srv.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, security.ErrSSRFBlockedIP) {
		t.Fatalf("expected ErrSSRFBlockedIP for loopback URL, got err=%v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("blocked loopback server must never receive request, hits=%d", hits)
	}

	// DNS resolving to mixed public + IMDS IP MUST be blocked (fail-closed on any private IP).
	dnsClient := security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
		Timeout: 2 * time.Second,
		Resolver: stubResolver{ips: []net.IPAddr{
			{IP: net.ParseIP("93.184.216.34")},
			{IP: net.ParseIP("169.254.169.254")},
		}},
	})
	resp2, err := dnsClient.Get("http://rebind.example.test/api")
	if resp2 != nil {
		_ = resp2.Body.Close()
	}
	if !errors.Is(err, security.ErrSSRFBlockedIP) {
		t.Fatalf("expected ErrSSRFBlockedIP for DNS resolving to IMDS, got err=%v", err)
	}
}

func TestSSRFClient_DisablesAutomaticRedirectsAndSupportsTestOverride(t *testing.T) {
	var targetHits int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/secret", http.StatusFound)
	}))
	defer redirectSrv.Close()

	client := security.NewSSRFProtectedHTTPClient(security.SSRFClientConfig{
		Timeout:              2 * time.Second,
		AllowPrivateForTests: true,
	})
	resp, err := client.Get(redirectSrv.URL + "/start")
	if err != nil {
		t.Fatalf("expected 302 response without following redirect, got err=%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected HTTP 302, got %d", resp.StatusCode)
	}
	if atomic.LoadInt32(&targetHits) != 0 {
		t.Fatalf("redirect target must NOT be hit automatically, hits=%d", targetHits)
	}
}
