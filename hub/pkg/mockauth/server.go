package mockauth

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

const headerAutoApproveUser = "X-Mock-Auto-Approve-User"

var authorizeFormTmpl = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>Mock OAuth 2.1 Login</title></head>
<body>
<h1>Mock OAuth 2.1 Authorization</h1>
<p>Client: {{.ClientID}} | Scope: {{.Scope}}</p>
<form method="POST" action="/oauth/authorize">
  <input type="hidden" name="response_type" value="{{.ResponseType}}">
  <input type="hidden" name="client_id" value="{{.ClientID}}">
  <input type="hidden" name="redirect_uri" value="{{.RedirectURI}}">
  <input type="hidden" name="scope" value="{{.Scope}}">
  <input type="hidden" name="state" value="{{.State}}">
  <input type="hidden" name="code_challenge" value="{{.CodeChallenge}}">
  <input type="hidden" name="code_challenge_method" value="{{.CodeChallengeMethod}}">
  <input type="hidden" name="resource" value="{{.Resource}}">
  <label>Username: <input type="text" name="username" required></label><br>
  <label>Password: <input type="password" name="password" required></label><br>
  <button type="submit">Approve &amp; Sign In</button>
</form>
</body>
</html>
`))

// Server implements a standards-compliant mock OAuth 2.1 Authorization Server
// and Protected Resource as an http.Handler.
type Server struct {
	issuer           string
	resource         string
	allowedResources map[string]struct{}
	accessTokenTTL   time.Duration
	refreshTokenTTL  time.Duration
	authCodeTTL      time.Duration
	autoApproveUser  string
	scopesSupported  []string
	store            *memoryStore
	mux              *http.ServeMux
}

// NewServer creates a new mock OAuth 2.1 server from cfg.
func NewServer(cfg Config) (*Server, error) {
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if issuer == "" {
		return nil, errors.New("mockauth: issuer is required")
	}
	if _, err := url.ParseRequestURI(issuer); err != nil {
		return nil, errors.New("mockauth: invalid issuer URL")
	}

	s := &Server{
		issuer:           issuer,
		resource:         strings.TrimSpace(cfg.Resource),
		allowedResources: buildAllowedResources(cfg.Resource, cfg.AllowedResources),
		accessTokenTTL:   defaultDuration(cfg.AccessTokenTTL, defaultAccessTokenTTL),
		refreshTokenTTL:  defaultDuration(cfg.RefreshTokenTTL, defaultRefreshTokenTTL),
		authCodeTTL:      defaultDuration(cfg.AuthCodeTTL, defaultAuthCodeTTL),
		autoApproveUser:  strings.TrimSpace(cfg.AutoApproveUser),
		scopesSupported:  collectSupportedScopes(cfg.Clients),
		store:            newMemoryStore(cfg),
		mux:              http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/.well-known/oauth-authorization-server", s.handleASMetadata)
	s.mux.HandleFunc("/.well-known/oauth-protected-resource", s.handlePRMetadata)
	s.mux.HandleFunc("/oauth/authorize", s.handleAuthorize)
	s.mux.HandleFunc("/oauth/token", s.handleToken)
	s.mux.HandleFunc("/oauth/revoke", s.handleRevoke)
	s.mux.HandleFunc("/api/permission-keys", s.handlePermissionKeys)
}

// ServeHTTP dispatches incoming HTTP requests to the mock OAuth endpoints.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// DisableUser disables the user and immediately invalidates all active tokens.
func (s *Server) DisableUser(userID string) {
	s.store.disableUser(userID)
}

// EnableUser re-enables a previously disabled user.
func (s *Server) EnableUser(userID string) {
	s.store.enableUser(userID)
}

// SetUserPermissions replaces a user's permission keys immediately.
func (s *Server) SetUserPermissions(userID string, keys []string) {
	s.store.setUserPermissions(userID, keys)
}

// ValidateAccessToken validates a raw Bearer token against this server's store
// and configured resource, returning live user permission keys.
func (s *Server) ValidateAccessToken(rawToken string) (*AccessTokenInfo, error) {
	return s.store.validateAccessToken(rawToken, s.resource)
}

func (s *Server) handleASMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, AuthorizationServerMetadata{
		Issuer:                                     s.issuer,
		AuthorizationEndpoint:                      s.issuer + "/oauth/authorize",
		TokenEndpoint:                              s.issuer + "/oauth/token",
		RevocationEndpoint:                         s.issuer + "/oauth/revoke",
		ResponseTypesSupported:                     []string{"code"},
		GrantTypesSupported:                        []string{"authorization_code", "refresh_token"},
		CodeChallengeMethodsSupported:              []string{"S256"},
		AuthorizationResponseIssParameterSupported: true,
		TokenEndpointAuthMethodsSupported:          []string{"none", "client_secret_post", "client_secret_basic"},
		ScopesSupported:                            slices.Clone(s.scopesSupported),
	})
}

func (s *Server) handlePRMetadata(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	res := s.resource
	if res == "" {
		res = s.issuer
	}
	writeJSON(w, http.StatusOK, ProtectedResourceMetadata{
		Resource:               res,
		AuthorizationServers:   []string{s.issuer},
		ScopesSupported:        slices.Clone(s.scopesSupported),
		BearerMethodsSupported: []string{"header"},
	})
}

type authorizeParams struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resource            string
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleAuthorizeGET(w, r)
	case http.MethodPost:
		s.handleAuthorizePOST(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleAuthorizeGET(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	params := authorizeParams{
		ResponseType:        q.Get("response_type"),
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		Scope:               q.Get("scope"),
		State:               q.Get("state"),
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		Resource:            q.Get("resource"),
	}
	if errCode, errDesc := s.validateAuthorizeParams(params); errCode != "" {
		writeOAuthError(w, http.StatusBadRequest, errCode, errDesc)
		return
	}

	if s.autoApproveUser != "" {
		userID := s.autoApproveUser
		if hdr := strings.TrimSpace(r.Header.Get(headerAutoApproveUser)); hdr != "" {
			userID = hdr
		}
		s.issueCodeAndRedirect(w, r, params, userID)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = authorizeFormTmpl.Execute(w, params)
}

func (s *Server) handleAuthorizePOST(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}
	params := authorizeParams{
		ResponseType:        r.FormValue("response_type"),
		ClientID:            r.FormValue("client_id"),
		RedirectURI:         r.FormValue("redirect_uri"),
		Scope:               r.FormValue("scope"),
		State:               r.FormValue("state"),
		CodeChallenge:       r.FormValue("code_challenge"),
		CodeChallengeMethod: r.FormValue("code_challenge_method"),
		Resource:            r.FormValue("resource"),
	}
	if errCode, errDesc := s.validateAuthorizeParams(params); errCode != "" {
		writeOAuthError(w, http.StatusBadRequest, errCode, errDesc)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	user, ok := s.store.verifyUserCredentials(username, password)
	if !ok {
		writeOAuthError(w, http.StatusForbidden, "access_denied", "invalid credentials or disabled user")
		return
	}
	s.issueCodeAndRedirect(w, r, params, user.UserID)
}

func (s *Server) validateAuthorizeParams(p authorizeParams) (string, string) {
	client, ok := s.store.getClient(p.ClientID)
	if !ok {
		return "invalid_client", "unknown client_id"
	}
	if !slices.Contains(client.RedirectURIs, p.RedirectURI) {
		return "invalid_request", "redirect_uri does not exactly match registered URI"
	}
	if p.ResponseType != "code" {
		return "unsupported_response_type", "only response_type=code is supported"
	}
	if p.CodeChallenge == "" {
		return "invalid_request", "code_challenge is required"
	}
	if p.CodeChallengeMethod != "S256" {
		return "invalid_request", "code_challenge_method must be S256"
	}
	if !scopesAllowed(p.Scope, client.AllowedScopes) {
		return "invalid_scope", "requested scope is not allowed for client"
	}
	if !s.isResourceAllowed(p.Resource) {
		return "invalid_target", "resource is missing or not allowed"
	}
	return "", ""
}

func (s *Server) issueCodeAndRedirect(w http.ResponseWriter, r *http.Request, p authorizeParams, userID string) {
	user, ok := s.store.getUser(userID)
	if !ok || user.Disabled {
		writeOAuthError(w, http.StatusForbidden, "access_denied", "user is unknown or disabled")
		return
	}
	code, err := s.store.createAuthCode(
		p.ClientID,
		user.UserID,
		p.RedirectURI,
		p.Scope,
		p.CodeChallenge,
		p.Resource,
		s.authCodeTTL,
	)
	if err != nil {
		writeOAuthError(w, http.StatusForbidden, "access_denied", "failed to issue authorization code")
		return
	}
	cb, err := url.Parse(p.RedirectURI)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid redirect_uri")
		return
	}
	q := cb.Query()
	q.Set("code", code)
	q.Set("iss", s.issuer)
	if p.State != "" {
		q.Set("state", p.State)
	}
	cb.RawQuery = q.Encode()
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, cb.String(), http.StatusFound)
}

func (s *Server) isResourceAllowed(reqResource string) bool {
	if len(s.allowedResources) == 0 {
		return true
	}
	if reqResource == "" {
		return false
	}
	_, ok := s.allowedResources[reqResource]
	return ok
}

func buildAllowedResources(primary string, extra []string) map[string]struct{} {
	res := make(map[string]struct{})
	if p := strings.TrimSpace(primary); p != "" {
		res[p] = struct{}{}
	}
	for _, item := range extra {
		if v := strings.TrimSpace(item); v != "" {
			res[v] = struct{}{}
		}
	}
	return res
}

func scopesAllowed(requested string, allowed []string) bool {
	fields := strings.Fields(requested)
	if len(fields) == 0 || len(allowed) == 0 {
		return true
	}
	for _, f := range fields {
		if !slices.Contains(allowed, f) {
			return false
		}
	}
	return true
}

func collectSupportedScopes(clients []Client) []string {
	set := make(map[string]struct{})
	for _, c := range clients {
		for _, sc := range c.AllowedScopes {
			if sc != "" {
				set[sc] = struct{}{}
			}
		}
	}
	if len(set) == 0 {
		return []string{"openid", "profile", "offline_access"}
	}
	out := make([]string, 0, len(set))
	for sc := range set {
		out = append(out, sc)
	}
	sort.Strings(out)
	return out
}

func defaultDuration(v, fallback time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return fallback
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, OAuthErrorResponse{
		Error:            code,
		ErrorDescription: desc,
	})
}
