package mockauth

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}

	client, usedBasic, errCode, errDesc := s.authenticateClient(r, true)
	if errCode != "" {
		if usedBasic {
			w.Header().Set("WWW-Authenticate", `Basic realm="mockauth"`)
		}
		writeOAuthError(w, http.StatusUnauthorized, errCode, errDesc)
		return
	}

	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		s.handleAuthCodeGrant(w, r, client)
	case "refresh_token":
		s.handleRefreshTokenGrant(w, r, client)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "supported grant_types: authorization_code, refresh_token")
	}
}

func (s *Server) handleAuthCodeGrant(w http.ResponseWriter, r *http.Request, client Client) {
	code := r.PostFormValue("code")
	redirectURI := r.PostFormValue("redirect_uri")
	verifier := r.PostFormValue("code_verifier")
	resource := strings.TrimSpace(r.PostFormValue("resource"))
	if code == "" || redirectURI == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code and redirect_uri are required")
		return
	}
	if resource != "" && !s.isResourceAllowed(resource) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource is not allowed")
		return
	}

	pair, err := s.store.exchangeAuthCode(
		code,
		client.ClientID,
		redirectURI,
		verifier,
		resource,
		s.accessTokenTTL,
		s.refreshTokenTTL,
	)
	if err != nil {
		writeGrantError(w, err)
		return
	}
	writeTokenPair(w, pair)
}

func (s *Server) handleRefreshTokenGrant(w http.ResponseWriter, r *http.Request, client Client) {
	refreshToken := r.PostFormValue("refresh_token")
	resource := strings.TrimSpace(r.PostFormValue("resource"))
	if refreshToken == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	if resource != "" && !s.isResourceAllowed(resource) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource is not allowed")
		return
	}

	pair, err := s.store.rotateRefreshToken(
		refreshToken,
		client.ClientID,
		resource,
		s.accessTokenTTL,
		s.refreshTokenTTL,
	)
	if err != nil {
		writeGrantError(w, err)
		return
	}
	writeTokenPair(w, pair)
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "malformed form body")
		return
	}

	client, usedBasic, errCode, errDesc := s.authenticateClient(r, false)
	if errCode != "" {
		if usedBasic {
			w.Header().Set("WWW-Authenticate", `Basic realm="mockauth"`)
		}
		writeOAuthError(w, http.StatusUnauthorized, errCode, errDesc)
		return
	}

	token := r.PostFormValue("token")
	s.store.revokeToken(token, client.ClientID)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handlePermissionKeys(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rawToken, ok := extractBearerToken(r.Header.Get("Authorization"))
	if !ok {
		s.writeUnauthorizedResource(w, "missing or malformed Bearer token")
		return
	}
	info, err := s.ValidateAccessToken(rawToken)
	if err != nil {
		s.writeUnauthorizedResource(w, "access token is invalid, expired, revoked, or user disabled")
		return
	}
	writeJSON(w, http.StatusOK, PermissionKeysResponse{
		UserID:         info.UserID,
		PermissionKeys: info.PermissionKeys,
	})
}

func (s *Server) writeUnauthorizedResource(w http.ResponseWriter, desc string) {
	prmURL := s.issuer + "/.well-known/oauth-protected-resource"
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, prmURL))
	writeOAuthError(w, http.StatusUnauthorized, "invalid_token", desc)
}

func (s *Server) authenticateClient(r *http.Request, required bool) (Client, bool, string, string) {
	basicID, basicSecret, hasBasic := parseBasicClientCredentials(r)
	formID := r.PostFormValue("client_id")
	formSecret := r.PostFormValue("client_secret")

	if hasBasic && formID != "" && formID != basicID {
		return Client{}, true, "invalid_client", "conflicting client_id in Authorization header and body"
	}

	clientID := formID
	secret := formSecret
	if hasBasic {
		clientID = basicID
		secret = basicSecret
	}
	if clientID == "" {
		if !required {
			return Client{}, false, "", ""
		}
		return Client{}, hasBasic, "invalid_client", "client_id is required"
	}

	client, ok := s.store.getClient(clientID)
	if !ok {
		return Client{}, hasBasic, "invalid_client", "unknown client_id"
	}
	if client.ClientSecret != "" {
		if secret == "" || !constantTimeEqual(secret, client.ClientSecret) {
			return Client{}, hasBasic, "invalid_client", "invalid client credentials"
		}
	}
	return client, hasBasic, "", ""
}

func parseBasicClientCredentials(r *http.Request) (string, string, bool) {
	rawID, rawSecret, ok := r.BasicAuth()
	if !ok {
		return "", "", false
	}
	if unescaped, err := url.QueryUnescape(rawID); err == nil {
		rawID = unescaped
	}
	if unescaped, err := url.QueryUnescape(rawSecret); err == nil {
		rawSecret = unescaped
	}
	return rawID, rawSecret, true
}

func extractBearerToken(authHeader string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(authHeader), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(parts[1])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func writeGrantError(w http.ResponseWriter, err error) {
	if errors.Is(err, errInvalidTarget) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource mismatch")
		return
	}
	writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid, expired, or replayed grant")
}

func writeTokenPair(w http.ResponseWriter, pair *issuedTokenPair) {
	writeJSON(w, http.StatusOK, TokenResponse{
		AccessToken:  pair.AccessToken,
		TokenType:    "Bearer",
		ExpiresIn:    pair.ExpiresIn,
		RefreshToken: pair.RefreshToken,
		Scope:        pair.Scope,
	})
}
