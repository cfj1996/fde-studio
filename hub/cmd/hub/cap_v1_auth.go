package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
)

// HumanApprovalAuthenticator verifies out-of-band human approver sessions (never MCP agent tokens)
// for minting single-use change-bound approval_session tokens.
type HumanApprovalAuthenticator interface {
	AuthenticateHumanApprover(r *http.Request) (*auth.Principal, error)
}

// HumanApprovalAuthenticatorFunc adapts a plain function to HumanApprovalAuthenticator.
type HumanApprovalAuthenticatorFunc func(r *http.Request) (*auth.Principal, error)

func (f HumanApprovalAuthenticatorFunc) AuthenticateHumanApprover(r *http.Request) (*auth.Principal, error) {
	if f == nil {
		return nil, auth.ErrMissingToken
	}
	return f(r)
}

type signedApprovalPayload struct {
	Sub       string   `json:"sub"`
	TenantID  string   `json:"tenant_id"`
	Env       string   `json:"env"`
	ChangeID  string   `json:"change_id"`
	JTI       string   `json:"jti"`
	TokenUse  string   `json:"token_use"`
	Scopes    []string `json:"scopes"`
	ExpiresAt int64    `json:"exp"`
}

// resolvePrincipal strictly requires a cryptographically verified Bearer JWT (ZERO X-FDE-* header fallback).
func (rt *CAPv1Runtime) resolvePrincipal(r *http.Request) (*auth.Principal, error) {
	if rt.cfg.Verifier == nil {
		return nil, auth.ErrMissingToken
	}
	bearer, err := auth.ExtractBearer(r)
	if err != nil {
		return nil, err
	}
	p, err := rt.cfg.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err != nil {
		return nil, err
	}
	if _, _, err := auth.RequirePrincipalTenantEnv(p); err != nil {
		return nil, err
	}
	return p, nil
}

// authenticateHumanForSession verifies an authenticated out-of-band human approver
// (via configured HumanAuth, EdDSA Hub SessionManager, or OAuth approval_session JWT).
// Pure MCP agent tokens without human approval privilege are strictly rejected with 401/403.
func (rt *CAPv1Runtime) authenticateHumanForSession(r *http.Request, changeID string) (*auth.Principal, error) {
	if rt.cfg.HumanAuth != nil {
		p, err := rt.cfg.HumanAuth.AuthenticateHumanApprover(r)
		if err != nil {
			return nil, err
		}
		if _, _, err := auth.RequirePrincipalTenantEnv(p); err != nil {
			return nil, err
		}
		return p, nil
	}

	if rt.cfg.SessionManager != nil {
		if rawTok := extractHumanSessionToken(r); rawTok != "" {
			claims, err := rt.cfg.SessionManager.VerifyAccessToken(r.Context(), rawTok)
			if err == nil && claims != nil {
				env := rt.cfg.Env
				if env == "" {
					env = "prod"
				}
				p := &auth.Principal{
					Sub:         claims.Subject,
					TenantID:    claims.TenantID,
					Env:         env,
					PolicyEpoch: claims.PolicyEpoch,
					Scopes:      []string{"approve"},
				}
				if _, _, err := auth.RequirePrincipalTenantEnv(p); err != nil {
					return nil, err
				}
				return p, nil
			}
		}
	}

	if rt.cfg.Verifier != nil {
		if bearer, err := auth.ExtractBearer(r); err == nil {
			p, vErr := rt.cfg.Verifier.VerifyApprovalToken(r.Context(), bearer, "", "", changeID)
			if vErr == nil {
				if _, _, err := auth.RequirePrincipalTenantEnv(p); err != nil {
					return nil, err
				}
				return p, nil
			}
		}
	}
	return nil, auth.ErrMissingToken
}

func extractHumanSessionToken(r *http.Request) string {
	if bearer, err := auth.ExtractBearer(r); err == nil && bearer != "" {
		return bearer
	}
	if ck, err := r.Cookie("fde_access_token"); err == nil && strings.TrimSpace(ck.Value) != "" {
		return strings.TrimSpace(ck.Value)
	}
	return ""
}

// handleCreateApprovalSession mints a short-lived single-use out-of-band approval_session token
// ONLY for an authenticated human approver (NEVER returned on /cap/prepare to the calling Agent).
func (rt *CAPv1Runtime) handleCreateApprovalSession(w http.ResponseWriter, r *http.Request, changeID string) {
	if r.Method != http.MethodPost {
		writeRuntimeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "METHOD_NOT_ALLOWED"})
		return
	}
	principal, err := rt.authenticateHumanForSession(r, changeID)
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}
	scope, err := auth.ScopeFromPrincipal(principal)
	if err != nil {
		writeRuntimeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}

	plan, err := rt.CAPService.GetPlan(r.Context(), principal, changeID)
	if err != nil {
		writeRuntimeErr(w, err)
		return
	}
	if plan.Status != "staged" {
		writeRuntimeJSON(w, http.StatusConflict, map[string]any{"error": approval.ErrCAPInvalidStatus.Error()})
		return
	}

	expiresAt := rt.now().UTC().Add(5 * time.Minute)
	tok := rt.signApprovalToken(signedApprovalPayload{
		Sub:       principal.Sub,
		TenantID:  scope.TenantID,
		Env:       scope.Env,
		ChangeID:  plan.ChangeID,
		JTI:       newRandomID("jti_"),
		TokenUse:  "approval_session",
		Scopes:    []string{plan.Kind + ":approve"},
		ExpiresAt: expiresAt.Unix(),
	})
	writeRuntimeJSON(w, http.StatusOK, map[string]any{
		"change_id":      plan.ChangeID,
		"approval_token": tok,
		"expires_at":     expiresAt.Format(time.RFC3339),
	})
}

func (rt *CAPv1Runtime) signApprovalToken(p signedApprovalPayload) string {
	if p.TokenUse == "" {
		p.TokenUse = "approval_session"
	}
	raw, _ := json.Marshal(p)
	b64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, rt.signingSecret)
	_, _ = mac.Write([]byte(b64))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return b64 + "." + sig
}

func (rt *CAPv1Runtime) verifySignedApprovalToken(rawToken string) (approval.ApprovalSessionToken, error) {
	parts := strings.Split(strings.TrimSpace(rawToken), ".")
	if len(parts) != 2 {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	mac := hmac.New(sha256.New, rt.signingSecret)
	_, _ = mac.Write([]byte(parts[0]))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(wantSig), []byte(parts[1])) {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	var payload signedApprovalPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	if payload.TokenUse != "approval_session" {
		return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
	}
	return approval.ApprovalSessionToken{
		Principal:       &auth.Principal{Sub: payload.Sub, TenantID: payload.TenantID, Env: payload.Env},
		TokenUse:        payload.TokenUse,
		BoundChangeID:   payload.ChangeID,
		JTI:             payload.JTI,
		ExpiresAt:       time.Unix(payload.ExpiresAt, 0),
		HasApproveScope: true,
	}, nil
}

func (rt *CAPv1Runtime) extractApprovalToken(r *http.Request) (approval.ApprovalSessionToken, error) {
	bearer, err := auth.ExtractBearer(r)
	if err != nil {
		return approval.ApprovalSessionToken{}, err
	}
	if strings.Count(bearer, ".") == 1 {
		return rt.verifySignedApprovalToken(bearer)
	}
	if rt.cfg.Verifier != nil {
		p, vErr := rt.cfg.Verifier.VerifyApprovalToken(r.Context(), bearer, "", "", "")
		if vErr != nil {
			return approval.ApprovalSessionToken{}, vErr
		}
		return approval.ApprovalSessionToken{
			Principal:       p,
			TokenUse:        p.TokenUse,
			BoundChangeID:   p.ChangeID,
			JTI:             p.JTI,
			ExpiresAt:       rt.now().Add(5 * time.Minute),
			HasApproveScope: true,
		}, nil
	}
	return approval.ApprovalSessionToken{}, approval.ErrCAPTokenRevoked
}

// isApprovalBearerToken inspects signed HMAC approval_session tokens and verified RS256 JWTs on `/mcp`.
func (rt *CAPv1Runtime) isApprovalBearerToken(r *http.Request) bool {
	bearer, err := auth.ExtractBearer(r)
	if err != nil || bearer == "" {
		return false
	}
	if strings.Count(bearer, ".") == 1 {
		if _, err := rt.verifySignedApprovalToken(bearer); err == nil {
			return true
		}
	}
	if rt.cfg.Verifier != nil {
		if _, err := rt.cfg.Verifier.VerifyMCPToken(context.Background(), bearer); errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) {
			return true
		}
	}
	return false
}
