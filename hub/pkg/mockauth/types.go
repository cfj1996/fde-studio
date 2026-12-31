package mockauth

import (
	"errors"
	"strings"
	"time"
)

const (
	defaultAccessTokenTTL  = 10 * time.Minute
	defaultRefreshTokenTTL = 24 * time.Hour
	defaultAuthCodeTTL     = 2 * time.Minute
)

var (
	// ErrInvalidToken indicates an access token is missing, malformed, expired,
	// revoked, bound to another resource, or belongs to a disabled user.
	ErrInvalidToken = errors.New("mockauth: invalid or expired access token")
)

// Client describes a registered OAuth 2.1 client.
type Client struct {
	ClientID      string
	ClientSecret  string   // Empty indicates a public client.
	RedirectURIs  []string // Exact string match whitelist.
	AllowedScopes []string
}

// User describes a local mock business-platform employee account.
type User struct {
	UserID         string
	DisplayName    string
	Password       string // Used only by the local interactive mock login form.
	PermissionKeys []string
	Disabled       bool
}

// Config configures a mock OAuth 2.1 Authorization Server and Protected Resource.
type Config struct {
	Issuer           string        // e.g. "http://127.0.0.1:8099"
	Resource         string        // RFC 8707 resource URI for this server's protected endpoints
	AllowedResources []string      // Optional extra resources this AS may issue tokens for
	AccessTokenTTL   time.Duration // Defaults to 10m
	RefreshTokenTTL  time.Duration // Defaults to 24h
	AuthCodeTTL      time.Duration // Defaults to 2m
	Clients          []Client
	Users            []User
	AutoApproveUser  string // Non-empty enables auto-approval in test mode (+ X-Mock-Auto-Approve-User)
	Now              func() time.Time
}

// AccessTokenInfo contains validated metadata for an active Bearer access token.
type AccessTokenInfo struct {
	UserID         string
	ClientID       string
	Scope          string
	Resource       string
	PermissionKeys []string
	ExpiresAt      time.Time
}

// AuthorizationServerMetadata represents RFC 8414 server discovery metadata.
type AuthorizationServerMetadata struct {
	Issuer                                   string   `json:"issuer"`
	AuthorizationEndpoint                    string   `json:"authorization_endpoint"`
	TokenEndpoint                            string   `json:"token_endpoint"`
	RevocationEndpoint                       string   `json:"revocation_endpoint"`
	ResponseTypesSupported                   []string `json:"response_types_supported"`
	GrantTypesSupported                      []string `json:"grant_types_supported"`
	CodeChallengeMethodsSupported            []string `json:"code_challenge_methods_supported"`
	AuthorizationResponseIssParameterSupported bool   `json:"authorization_response_iss_parameter_supported"`
	TokenEndpointAuthMethodsSupported        []string `json:"token_endpoint_auth_methods_supported"`
	ScopesSupported                          []string `json:"scopes_supported,omitempty"`
}

// ProtectedResourceMetadata represents RFC 9728 protected resource metadata.
type ProtectedResourceMetadata struct {
	Resource               string   `json:"resource"`
	AuthorizationServers   []string `json:"authorization_servers"`
	ScopesSupported        []string `json:"scopes_supported"`
	BearerMethodsSupported []string `json:"bearer_methods_supported"`
}

// TokenResponse is the RFC 6749 / OAuth 2.1 token endpoint JSON response.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// PermissionKeysResponse is returned by GET /api/permission-keys.
type PermissionKeysResponse struct {
	UserID         string   `json:"user_id"`
	PermissionKeys []string `json:"permission_keys"`
}

// OAuthErrorResponse is a standard OAuth 2.1 JSON error payload.
type OAuthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description,omitempty"`
}

// DefaultKPConfig returns a ready-to-use kp-mall demo configuration for local
// integration and end-to-end tests.
func DefaultKPConfig(issuer string) Config {
	cleanIssuer := strings.TrimRight(strings.TrimSpace(issuer), "/")
	return Config{
		Issuer:          cleanIssuer,
		Resource:        cleanIssuer,
		AccessTokenTTL:  defaultAccessTokenTTL,
		RefreshTokenTTL: defaultRefreshTokenTTL,
		AuthCodeTTL:     defaultAuthCodeTTL,
		Clients: []Client{
			{
				ClientID: "fde-hub",
				RedirectURIs: []string{
					"http://127.0.0.1:8090/hub/api/oauth/callback",
				},
				AllowedScopes: []string{
					"openid",
					"profile",
					"offline_access",
					"product:read",
					"product:write",
					"permission:read",
				},
			},
		},
		Users: []User{
			{
				UserID:      "op_alice",
				DisplayName: "运营 Alice",
				Password:    "alice123",
				PermissionKeys: []string{
					"product:view",
					"product:create",
					"product:edit",
					"price:set",
				},
			},
			{
				UserID:         "mgr_bob",
				DisplayName:    "店长 Bob",
				Password:       "bob123",
				PermissionKeys: []string{"product:view"},
			},
			{
				UserID:         "disabled_eve",
				DisplayName:    "离职 Eve",
				Password:       "eve123",
				PermissionKeys: []string{"product:view"},
				Disabled:       true,
			},
		},
	}
}
