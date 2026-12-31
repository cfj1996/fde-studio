package main

import (
	"net/http"
	"strings"
)

func (a *App) buildMux() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeAppJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"env":    a.Config.Env,
		})
	})

	if a.AuthHTTP != nil {
		a.AuthHTTP.RegisterPublicRoutes(mux)
		a.AuthHTTP.RegisterAdminRoutes(mux)
	}

	controlHandler := a.ControlAPI.Handler()
	mux.Handle("/control/v1/", controlHandler)
	mux.Handle("GET /metrics", controlHandler)

	if a.BizRuntime != nil {
		a.BizRuntime.RegisterRoutes(mux)
	}
	if a.NotifyScheduler != nil {
		mux.HandleFunc("POST /api/v2/bizruntime/triggers/{packId}/{triggerId}/evaluate", a.handleEvaluateNotifyTrigger)
	}

	if adminDir := strings.TrimSpace(a.Config.StaticAdminDir); adminDir != "" {
		mux.Handle("/admin/", http.StripPrefix("/admin/", spaFileServer(adminDir)))
		mux.Handle("/hub/", http.StripPrefix("/hub/", spaFileServer(adminDir)))
	}
	if uiDir := strings.TrimSpace(a.Config.StaticUIDir); uiDir != "" {
		mux.Handle("/h5/", http.StripPrefix("/h5/", spaFileServer(uiDir)))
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
