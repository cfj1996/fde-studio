package mcpclient

import (
	"context"
	"errors"
	"testing"
)

func TestPerUserTokenExchanger_ForwardsCallerJWTAndRejectsMissing(t *testing.T) {
	ex := NewPerUserTokenExchanger(func(_ context.Context, userID string) (string, bool) {
		if userID == "emp_lookup" {
			return "jwt_from_session_store", true
		}
		return "", false
	})

	// 1. Context per-user token takes precedence
	ctx := WithCallerHubToken(context.Background(), "jwt_emp_a")
	res, err := ex.Exchange(ctx, TokenRequest{UserID: "emp_a", Scopes: DefaultScopes()})
	if err != nil || res.AccessToken != "jwt_emp_a" {
		t.Fatalf("expected context jwt_emp_a, got res=%+v err=%v", res, err)
	}

	// 2. Fallback to per-user session lookup
	res2, err := ex.Exchange(context.Background(), TokenRequest{UserID: "emp_lookup", Scopes: DefaultScopes()})
	if err != nil || res2.AccessToken != "jwt_from_session_store" {
		t.Fatalf("expected lookup jwt, got res=%+v err=%v", res2, err)
	}

	// 3. Missing per-user token MUST fail closed (zero global static fallback!)
	if _, err := ex.Exchange(context.Background(), TokenRequest{UserID: "emp_unknown", Scopes: DefaultScopes()}); !errors.Is(err, ErrCallerTokenMissing) {
		t.Fatalf("expected ErrCallerTokenMissing, got %v", err)
	}

	// 4. Approve scope MUST still be forbidden
	if _, err := ex.Exchange(ctx, TokenRequest{UserID: "emp_a", Scopes: []string{"approve"}}); !errors.Is(err, ErrApproveScopeForbidden) {
		t.Fatalf("expected ErrApproveScopeForbidden, got %v", err)
	}
}
