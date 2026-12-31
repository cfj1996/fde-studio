package studioserver

import (
	"io"
	"net/http"

	"github.com/cfj1996/flowlang"
)

func (h *Handler) handleFlowLangProtocol(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxStudioRequestBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "failed to read request body")
		return
	}
	if len(raw) > maxStudioRequestBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds maximum allowed size")
		return
	}
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must not be empty")
		return
	}
	resp := flowlang.HandleProtocolJSON(raw)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp)
}
