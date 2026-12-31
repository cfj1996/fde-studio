package oauthconformance

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// CheckStatus represents the outcome of an individual conformance check.
type CheckStatus string

const (
	StatusPassed  CheckStatus = "passed"
	StatusFailed  CheckStatus = "failed"
	StatusSkipped CheckStatus = "skipped"
)

// Standard conformance check identifiers.
const (
	CheckDiscoveryRFC8414       = "discovery_rfc8414"
	CheckAuthorizePKCERedirect  = "authorize_pkce_redirect"
	CheckTokenExchangeReplay    = "token_exchange_replay"
	CheckRefreshRotationReplay  = "refresh_rotation_replay"
	CheckRevokeRFC7009          = "revoke_rfc7009"
	CheckPermissionKeysContract = "permission_keys_contract"
)

const (
	defaultHTTPTimeout        = 10 * time.Second
	defaultPermissionKeysPath = "/api/permission-keys"
	maxResponseBytes          = 1 << 20 // 1 MiB
)

// TargetConfig configures an OAuth 2.1 + PKCE + permission-keys conformance run.
type TargetConfig struct {
	Issuer             string
	Resource           string
	ClientID           string
	ClientSecret       string
	RedirectURI        string
	Scopes             []string
	PermissionKeysPath string
	AuthorizeHeaders   map[string]string
	ObtainCode         func(ctx context.Context, authorizeURL string) (callbackURL string, err error)
	AllowPrivateNet    bool
	HTTPTimeout        time.Duration
}

// CheckResult records the status, duration, and diagnostic details of one check.
type CheckResult struct {
	ID       string        `json:"id"`
	Title    string        `json:"title"`
	Status   CheckStatus   `json:"status"`
	Duration time.Duration `json:"duration"`
	Detail   string        `json:"detail"`
}

// Report aggregates all conformance check results into a deterministic verdict.
type Report struct {
	Passed bool          `json:"passed"`
	Checks []CheckResult `json:"checks"`
}

type asMetadata struct {
	Issuer                                     string   `json:"issuer"`
	AuthorizationEndpoint                      string   `json:"authorization_endpoint"`
	TokenEndpoint                              string   `json:"token_endpoint"`
	RevocationEndpoint                         string   `json:"revocation_endpoint"`
	ResponseTypesSupported                     []string `json:"response_types_supported"`
	GrantTypesSupported                        []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported"`
	AuthorizationResponseIssParameterSupported *bool    `json:"authorization_response_iss_parameter_supported"`
}

type prmMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type authGrant struct {
	code     string
	verifier string
}

type probeState struct {
	issuerURL    *url.URL
	meta         asMetadata
	permKeysURL  string
	initialGrant *authGrant
}

func (cfg TargetConfig) normalize() (TargetConfig, *url.URL, string, error) {
	out := cfg
	out.Issuer = strings.TrimSpace(out.Issuer)
	if out.Issuer == "" {
		return out, nil, "", errors.New("oauthconformance: Issuer must not be empty")
	}
	issuerURL, err := parseStrictHTTPURL(out.Issuer, "Issuer")
	if err != nil {
		return out, nil, "", err
	}
	if issuerURL.RawQuery != "" || issuerURL.Fragment != "" {
		return out, nil, "", errors.New("oauthconformance: Issuer must not contain query or fragment")
	}
	out.Resource = strings.TrimSpace(out.Resource)
	if out.Resource == "" {
		out.Resource = out.Issuer
	}
	if _, err := parseStrictHTTPURL(out.Resource, "Resource"); err != nil {
		return out, nil, "", err
	}
	out.ClientID = strings.TrimSpace(out.ClientID)
	if out.ClientID == "" {
		return out, nil, "", errors.New("oauthconformance: ClientID must not be empty")
	}
	out.RedirectURI = strings.TrimSpace(out.RedirectURI)
	if out.RedirectURI == "" {
		return out, nil, "", errors.New("oauthconformance: RedirectURI must not be empty")
	}
	if _, err := parseStrictHTTPURL(out.RedirectURI, "RedirectURI"); err != nil {
		return out, nil, "", err
	}
	out.PermissionKeysPath = strings.TrimSpace(out.PermissionKeysPath)
	if out.PermissionKeysPath == "" {
		out.PermissionKeysPath = defaultPermissionKeysPath
	}
	if err := validateRelativePath(out.PermissionKeysPath); err != nil {
		return out, nil, "", err
	}
	permKeysURL, err := buildPermissionKeysURL(out.Resource, out.PermissionKeysPath)
	if err != nil {
		return out, nil, "", err
	}
	if out.HTTPTimeout <= 0 {
		out.HTTPTimeout = defaultHTTPTimeout
	}
	return out, issuerURL, permKeysURL, nil
}

func parseStrictHTTPURL(raw, field string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("oauthconformance: invalid %s %q: %w", field, raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("oauthconformance: %s scheme %q must be http or https", field, u.Scheme)
	}
	if u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("oauthconformance: %s %q must include host and no userinfo", field, raw)
	}
	return u, nil
}

func validateRelativePath(p string) error {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "://") || strings.Contains(p, "//") {
		return fmt.Errorf("oauthconformance: unsafe PermissionKeysPath %q", p)
	}
	if strings.ContainsAny(p, `\;#?`) {
		return fmt.Errorf("oauthconformance: PermissionKeysPath %q contains forbidden characters", p)
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("oauthconformance: PermissionKeysPath %q contains control or whitespace", p)
		}
	}
	for _, seg := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("oauthconformance: PermissionKeysPath %q must not contain dot segments", p)
		}
	}
	return nil
}
