package studioserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const maxStudioRequestBytes = 4 << 20 // 4 MiB

// Handler exposes the loopback /studio/v2/* HTTP API for FDE Studio.
type Handler struct {
	svc *Service
	mux *http.ServeMux
}

// NewHandler constructs an http.Handler wired to svc for all /studio/v2/* endpoints.
func NewHandler(svc *Service) http.Handler {
	h := &Handler{
		svc: svc,
		mux: http.NewServeMux(),
	}
	h.mux.HandleFunc("/studio/v2/validate", h.handleValidate)
	h.mux.HandleFunc("/studio/v2/rescan", h.handleRescan)
	h.mux.HandleFunc("/studio/v2/test-run", h.handleTestRun)
	h.mux.HandleFunc("/studio/v2/oauth-conformance", h.handleOAuthConformance)
	h.mux.HandleFunc("/studio/v2/pack", h.handlePack)
	h.mux.HandleFunc("/studio/v2/simulate/turn", h.handleSimulateTurn)
	h.mux.HandleFunc("/studio/v2/simulate/value-sets", h.handleSimulateValueSet)
	h.mux.HandleFunc("/studio/v2/simulate/uploads", h.handleSimulateUpload)
	h.mux.HandleFunc("/studio/v2/flowlang/protocol", h.handleFlowLangProtocol)
	h.mux.HandleFunc("/studio/v2/flowlang/files", h.handleFlowLangFiles)
	h.mux.HandleFunc("/studio/v2/flowlang/files/save", h.handleFlowLangFilesSave)
	h.mux.HandleFunc("/api/v1/flowlang/protocol", h.handleFlowLangProtocol)
	h.mux.HandleFunc("/api/v1/flowlang/files", h.handleFlowLangFiles)
	h.mux.HandleFunc("/api/v1/flowlang/files/save", h.handleFlowLangFilesSave)
	h.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "studio endpoint not found")
	})
	return h
}

// ServeHTTP enforces Cache-Control: no-store on every response and dispatches requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if h.svc == nil {
		writeError(w, http.StatusInternalServerError, "service_unavailable", "studio service is not initialized")
		return
	}
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) handleValidate(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req ValidateRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.Validate(r.Context(), req)
	writeResult(w, resp, err)
}

func (h *Handler) handleRescan(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req RescanRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.Rescan(r.Context(), req)
	writeResult(w, resp, err)
}

func (h *Handler) handleTestRun(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req TestRunRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	token := r.Header.Get(HeaderLocalToken)
	resp, err := h.svc.TestRun(r.Context(), req, token)
	writeResult(w, resp, err)
}

func (h *Handler) handleOAuthConformance(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req OAuthConformanceRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.OAuthConformance(r.Context(), req)
	writeResult(w, resp, err)
}

func (h *Handler) handlePack(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req PackRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.Pack(r.Context(), req)
	writeResult(w, resp, err)
}

func (h *Handler) handleSimulateTurn(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req SimulateTurnRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	token := r.Header.Get(HeaderLocalToken)
	resp, err := h.svc.SimulateTurn(r.Context(), req, token)
	writeResult(w, resp, err)
}

func requirePOST(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST is supported")
		return false
	}
	return true
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, maxStudioRequestBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return false
	}
	if len(raw) > maxStudioRequestBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds maximum allowed size")
		return false
	}
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must not be empty")
		return false
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON request body")
		return false
	}
	return true
}

func writeResult(w http.ResponseWriter, payload any, err error) {
	if err != nil {
		var svcErr *ServiceError
		if errors.As(err, &svcErr) {
			status := svcErr.Status
			if status == 0 {
				status = http.StatusInternalServerError
			}
			writeError(w, status, svcErr.Code, svcErr.Message)
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{
		Error: ErrorBody{
			Code:    code,
			Message: message,
		},
	})
}
