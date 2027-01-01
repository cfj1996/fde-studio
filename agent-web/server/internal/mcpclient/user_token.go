package mcpclient

import (
	"context"
	"errors"
	"strings"
	"time"
)

type callerHubTokenKey struct{}

// ErrCallerTokenMissing is returned when no per-user Hub JWT is present for an employee MCP call.
var ErrCallerTokenMissing = errors.New("mcpclient: per-user hub token is required")

// WithCallerHubToken attaches an authenticated employee's short-lived Hub JWT to ctx.
func WithCallerHubToken(ctx context.Context, token string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callerHubTokenKey{}, strings.TrimSpace(token))
}

// CallerHubTokenFromContext extracts the per-user Hub JWT from ctx if present.
func CallerHubTokenFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(callerHubTokenKey{}).(string)
	return strings.TrimSpace(v)
}

// UserTokenLookup resolves a user's active short-lived Hub JWT from server-side session storage.
type UserTokenLookup func(ctx context.Context, userID string) (string, bool)

// PerUserTokenExchanger forwards each authenticated employee's own short-lived Hub JWT
// (from ctx or server-side session lookup) and NEVER falls back to a global static token.
type PerUserTokenExchanger struct {
	Lookup UserTokenLookup
	Scopes []string
}

var _ TokenExchanger = (*PerUserTokenExchanger)(nil)

// NewPerUserTokenExchanger constructs a per-user TokenExchanger capped strictly to read/stage scopes.
func NewPerUserTokenExchanger(lookup UserTokenLookup) *PerUserTokenExchanger {
	return &PerUserTokenExchanger{
		Lookup: lookup,
		Scopes: DefaultScopes(),
	}
}

// Exchange validates scopes and returns the caller's own short-lived Hub JWT.
func (e *PerUserTokenExchanger) Exchange(ctx context.Context, req TokenRequest) (*TokenResult, error) {
	reqScopes, err := ValidateScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	granted := e.Scopes
	if len(granted) == 0 {
		granted = reqScopes
	}
	granted, err = ValidateScopes(granted)
	if err != nil {
		return nil, err
	}
	tok := CallerHubTokenFromContext(ctx)
	if tok == "" && e.Lookup != nil && strings.TrimSpace(req.UserID) != "" {
		if resolved, ok := e.Lookup(ctx, strings.TrimSpace(req.UserID)); ok {
			tok = strings.TrimSpace(resolved)
		}
	}
	if tok == "" {
		return nil, ErrCallerTokenMissing
	}
	return &TokenResult{
		AccessToken: tok,
		Scopes:      granted,
		ExpiresAt:   time.Now().UTC().Add(5 * time.Minute),
	}, nil
}
