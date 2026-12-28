package main

import (
	"net/http"
	"strings"
)

func isAllowedStudioCORSOrigin(origin string) bool {
	o := strings.TrimSpace(origin)
	if o == "" {
		return false
	}
	return o == "tauri://localhost" ||
		o == "http://tauri.localhost" ||
		o == "https://tauri.localhost" ||
		o == "http://127.0.0.1" ||
		strings.HasPrefix(o, "http://127.0.0.1:") ||
		o == "http://localhost" ||
		strings.HasPrefix(o, "http://localhost:")
}

// withStudioCORS allows FDE Studio desktop WebView and local Nginx/Vite origins to call
// Hub APIs with cookies/Bearer tokens without permitting arbitrary third-party origins.
func withStudioCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if isAllowedStudioCORSOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Client-Type, X-Tenant-ID")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
