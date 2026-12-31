package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/asset"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/cfj1996/fde-studio/hub/internal/workspace"
)

func (a *App) buildMux() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeAppJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"env":    a.Config.Env,
		})
	})

	mcpHandler := a.MCPServer.Handler()
	mux.Handle("GET /.well-known/oauth-protected-resource", mcpHandler)
	mux.Handle("POST /mcp", mcpHandler)
	mux.Handle("DELETE /mcp", mcpHandler)

	mux.HandleFunc("GET /api/v1/workspaces/{id}/ws", a.handleWorkspaceWS)
	mux.HandleFunc("GET /api/v1/workspaces/{id}/sse", a.handleWorkspaceSSE)
	mux.HandleFunc("GET /api/v1/workspaces/{id}", a.handleWorkspaceGet)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/actions", a.handleWorkspaceApplyAction)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/undo", a.handleWorkspaceUndo)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/activate", a.handleWorkspaceActivate)
	mux.HandleFunc("POST /api/v1/workspaces/{id}/stage", a.handleWorkspaceStage)

	assetHandler := a.AssetService.Handler()
	mux.Handle("/api/v1/assets/", assetHandler)

	if memBlobs, ok := a.BlobStore.(*asset.InMemoryBlobStore); ok {
		mux.HandleFunc("GET /blobs/{key...}", a.handleSignedBlobPreview(memBlobs))
	}

	mux.HandleFunc("POST /api/v1/approvals/{id}/confirm", a.handleApprovalConfirm)
	mux.HandleFunc("POST /api/v1/approvals/{id}/reject", a.handleApprovalReject)
	mux.HandleFunc("GET /api/v1/approvals/{id}/snapshot", a.handleApprovalSnapshot)

	mux.HandleFunc("GET /api/v1/inbox/drafts", a.handleInboxDrafts)
	mux.HandleFunc("GET /api/v1/inbox/approvals", a.handleInboxApprovals)
	mux.HandleFunc("GET /api/v1/inbox/history", a.handleInboxHistory)

	if a.AuthHTTP != nil {
		a.AuthHTTP.RegisterPublicRoutes(mux)
		a.AuthHTTP.RegisterAdminRoutes(mux)
	}

	controlHandler := a.ControlAPI.Handler()
	mux.Handle("/control/v1/", controlHandler)
	mux.Handle("/assets/widgets/", controlHandler)
	mux.Handle("GET /metrics", controlHandler)

	if a.BizRuntime != nil {
		a.BizRuntime.RegisterRoutes(mux)
	}

	if adminDir := strings.TrimSpace(a.Config.StaticAdminDir); adminDir != "" {
		mux.Handle("/admin/", http.StripPrefix("/admin/", spaFileServer(adminDir)))
		mux.Handle("/hub/", http.StripPrefix("/hub/", spaFileServer(adminDir)))
	}
	if uiDir := strings.TrimSpace(a.Config.StaticUIDir); uiDir != "" {
		uiFS := spaFileServer(uiDir)
		mux.Handle("/h5/", http.StripPrefix("/h5/", uiFS))
	}

	return stripServicePrefix(mux, "/hub/api", "/hub")
}

func stripServicePrefix(next http.Handler, prefixes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, p := range prefixes {
			if r.URL.Path == p || strings.HasPrefix(r.URL.Path, p+"/") {
				r2 := r.Clone(r.Context())
				trimmed := strings.TrimPrefix(r.URL.Path, p)
				if trimmed == "" {
					trimmed = "/"
				}
				r2.URL.Path = trimmed
				if r.URL.RawPath != "" {
					rawTrimmed := strings.TrimPrefix(r.URL.RawPath, p)
					if rawTrimmed == "" {
						rawTrimmed = "/"
					}
					r2.URL.RawPath = rawTrimmed
				}
				next.ServeHTTP(w, r2)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) authenticateMCPPrincipal(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
	bearer, err := extractRequestBearer(r)
	if err != nil {
		a.Verifier.Challenge401(w)
		return nil, false
	}
	principal, err := a.Verifier.VerifyMCPToken(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, auth.ErrApproveScopeForbiddenOnMCP) || errors.Is(err, auth.ErrKillSwitchBlocked) {
			writeAppError(w, http.StatusForbidden, "FORBIDDEN", a.Sanitizer.SanitizeError(err))
			return nil, false
		}
		a.Verifier.Challenge401(w)
		return nil, false
	}
	return principal, true
}

func (a *App) handleWorkspaceWS(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if ns == "" {
		ns = strings.TrimSpace(r.Header.Get("X-Workspace-Namespace"))
	}
	ctx := workspace.WithRequestIdentity(r.Context(), principal.Sub, ns)
	a.WorkspaceBus.ServeWS(w, r.WithContext(ctx))
}

func (a *App) handleWorkspaceSSE(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	if ns == "" {
		ns = strings.TrimSpace(r.Header.Get("X-Workspace-Namespace"))
	}
	ctx := workspace.WithRequestIdentity(r.Context(), principal.Sub, ns)
	a.WorkspaceBus.ServeSSE(w, r.WithContext(ctx))
}

func (a *App) handleWorkspaceGet(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	ns := strings.TrimSpace(r.URL.Query().Get("namespace"))
	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, ns)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, ws)
}

func (a *App) handleWorkspaceApplyAction(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var act workspace.AtomicAction
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&act); err != nil {
		writeAppError(w, http.StatusBadRequest, "INVALID_JSON", "invalid atomic action payload")
		return
	}
	if act.ActorKind == "" {
		act.ActorKind = "human"
	}

	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, "")
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	if err := a.Verifier.CheckKillSwitch(r.Context(), ws.PackID, ws.CapabilityID, true); err != nil {
		writeAppError(w, http.StatusForbidden, "KILL_SWITCH_BLOCKED", a.Sanitizer.SanitizeError(err))
		return
	}

	if p, perr := a.PackBridge.GetPack(r.Context(), ws.PackID, ws.PackVersion); perr == nil && p != nil {
		if c, ok := p.Capabilities[ws.CapabilityID]; ok {
			for i := range c.AtomicActions {
				if c.AtomicActions[i].ID == act.ActionID {
					sp := c.AtomicActions[i]
					act.ActionSpec = &sp
					break
				}
			}
		}
	}

	updated, err := a.WorkspaceBus.ApplyAction(r.Context(), ws.ID, principal.Sub, ws.Namespace, act)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleWorkspaceUndo(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	updated, err := a.WorkspaceBus.Undo(r.Context(), wsID, principal.Sub)
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, updated)
}

func (a *App) handleWorkspaceActivate(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		ConversationID string `json:"conversation_id"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	if err := a.WorkspaceBus.SetActive(r.Context(), req.ConversationID, wsID, principal.Sub); err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"workspace_id": wsID, "is_active": true})
}

func (a *App) handleWorkspaceStage(w http.ResponseWriter, r *http.Request) {
	principal, ok := a.authenticateMCPPrincipal(w, r)
	if !ok {
		return
	}
	wsID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		CapabilityID      string `json:"capability_id"`
		BusinessObjectKey string `json:"business_object_key"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)

	ws, err := a.WorkspaceBus.Get(r.Context(), wsID, principal.Sub, "")
	if err != nil {
		a.writeWorkspaceError(w, err)
		return
	}
	capID := strings.TrimSpace(req.CapabilityID)
	if capID == "" {
		capID = ws.CapabilityID
	}

	p, err := a.PackBridge.GetPack(r.Context(), ws.PackID, ws.PackVersion)
	if err != nil {
		writeAppError(w, http.StatusNotFound, "PACK_NOT_FOUND", a.Sanitizer.SanitizeError(err))
		return
	}
	if capSpec, exists := p.Capabilities[capID]; exists && len(capSpec.EffectiveRequiredPermissions(p).QualifiedKeys()) > 0 {
		if _, err := a.Permissions.CheckCapabilityAccess(r.Context(), p, capID, principal, false, false); err != nil {
			a.writeApprovalError(w, err)
			return
		}
	}

	plan, err := a.ApprovalEngine.StageFromWorkspace(r.Context(), approval.StageRequest{
		Pack:              p,
		WorkspaceID:       ws.ID,
		CapabilityID:      capID,
		Actor:             principal,
		BusinessObjectKey: req.BusinessObjectKey,
		TraceID:           r.Header.Get(pipeline.HeaderHubTraceID),
	})
	if err != nil {
		a.writeApprovalError(w, err)
		return
	}
	writeAppJSON(w, http.StatusCreated, plan)
}
