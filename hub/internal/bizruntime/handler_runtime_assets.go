package bizruntime

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

const maxMultipartUploadBytes = 12 << 20 // 12 MiB envelope around default 10 MiB file cap

func (h *RuntimeHandler) handleQueryValueSet(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	valueSetID := strings.TrimSpace(r.PathValue("valueSetId"))
	qv := r.URL.Query()
	limit := 0
	if rawLim := strings.TrimSpace(qv.Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			limit = n
		}
	}
	var ids []string
	if rawIDs := strings.TrimSpace(qv.Get("ids")); rawIDs != "" {
		for _, part := range strings.Split(rawIDs, ",") {
			if p := strings.TrimSpace(part); p != "" && len(ids) < 50 {
				ids = append(ids, p)
			}
		}
	}
	deps := make(map[string]string)
	for k, vals := range qv {
		if strings.HasPrefix(k, "dep.") && len(vals) > 0 {
			depKey := strings.TrimPrefix(k, "dep.")
			if depKey != "" && strings.TrimSpace(vals[0]) != "" {
				deps[depKey] = strings.TrimSpace(vals[0])
			}
		}
	}
	page, err := h.runtime.QueryValueSet(r.Context(), tenantID, userID, packID, valueSetID, engine.ValueSetQuery{
		Query:    strings.TrimSpace(qv.Get("q")),
		ParentID: strings.TrimSpace(qv.Get("parent_id")),
		Cursor:   strings.TrimSpace(qv.Get("cursor")),
		Limit:    limit,
		IDs:      ids,
		Deps:     deps,
	})
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, page)
}

func (h *RuntimeHandler) handleUploadAsset(w http.ResponseWriter, r *http.Request, tenantID, userID string) {
	packID := strings.TrimSpace(r.PathValue("packId"))
	channelID := strings.TrimSpace(r.PathValue("channelId"))
	r.Body = http.MaxBytesReader(w, r.Body, maxMultipartUploadBytes)
	if err := r.ParseMultipartForm(maxMultipartUploadBytes); err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "invalid multipart upload payload")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "multipart field 'file' is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxMultipartUploadBytes))
	if err != nil || len(data) == 0 {
		writeControlError(w, http.StatusBadRequest, "invalid_input", "uploaded file must not be empty")
		return
	}
	filename := "upload.bin"
	if header != nil && strings.TrimSpace(header.Filename) != "" {
		filename = header.Filename
	}
	asset, err := h.runtime.UploadAsset(r.Context(), tenantID, userID, packID, channelID, filename, data)
	if err != nil {
		writeRuntimeDomainError(w, err)
		return
	}
	writeControlJSON(w, http.StatusOK, asset)
}
