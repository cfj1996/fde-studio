package bizsession

import (
	"io"
	"net/http"
	"strings"
)

const maxSessionUploadBytes = 12 << 20

func (h *Handler) handleSessionQueryValueSet(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	sessionID := strings.TrimSpace(r.PathValue("sessionId"))
	valueSetID := strings.TrimSpace(r.PathValue("valueSetId"))
	st, err := h.orch.GetSession(r.Context(), caller, sessionID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	ac, ok := h.client.(AssetClient)
	if !ok || ac == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "value_set proxy is not configured on runtime client")
		return
	}
	res, err := ac.QueryValueSet(r.Context(), caller.HubToken, st.PackID, valueSetID, r.URL.RawQuery)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) handleSessionUploadAsset(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	sessionID := strings.TrimSpace(r.PathValue("sessionId"))
	channelID := strings.TrimSpace(r.PathValue("channelId"))
	st, err := h.orch.GetSession(r.Context(), caller, sessionID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	ac, ok := h.client.(AssetClient)
	if !ok || ac == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "upload proxy is not configured on runtime client")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSessionUploadBytes)
	if err := r.ParseMultipartForm(maxSessionUploadBytes); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid multipart upload payload")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "multipart field 'file' is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSessionUploadBytes))
	if err != nil || len(data) == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "uploaded file must not be empty")
		return
	}
	filename := "upload.bin"
	if header != nil && strings.TrimSpace(header.Filename) != "" {
		filename = header.Filename
	}
	res, err := ac.UploadAsset(r.Context(), caller.HubToken, st.PackID, channelID, filename, data)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
