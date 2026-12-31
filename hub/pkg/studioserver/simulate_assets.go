package studioserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

const maxSimUploadBytes = 20 << 20 // 20 MiB hard cap for Studio simulator uploads

// SimulateValueSetRequest queries a declared value_set inside Studio's OpsSimulatorDrawer.
type SimulateValueSetRequest struct {
	PackDir       string            `json:"pack_dir"`
	SessionID     string            `json:"session_id,omitempty"`
	BaseURL       string            `json:"base_url,omitempty"`
	ContextParams map[string]string `json:"context_params,omitempty"`
	ValueSetID    string            `json:"value_set_id"`
	Query         string            `json:"q,omitempty"`
	ParentID      string            `json:"parent_id,omitempty"`
	Cursor        string            `json:"cursor,omitempty"`
	Limit         int               `json:"limit,omitempty"`
	IDs           []string          `json:"ids,omitempty"`
	Deps          map[string]string `json:"deps,omitempty"`
}

// SimulateUploadRequest uploads a file through a declared upload_channel in Studio's OpsSimulatorDrawer.
type SimulateUploadRequest struct {
	PackDir       string            `json:"pack_dir"`
	SessionID     string            `json:"session_id,omitempty"`
	BaseURL       string            `json:"base_url,omitempty"`
	ContextParams map[string]string `json:"context_params,omitempty"`
	ChannelID     string            `json:"channel_id"`
	Filename      string            `json:"filename"`
	ContentBase64 string            `json:"content_base64"`
}

// SimulateValueSet executes a live or offline-simulated value_set lookup for Studio.
func (s *Service) SimulateValueSet(ctx context.Context, req SimulateValueSetRequest, localToken string) (*engine.ValueSetPage, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	vsID := strings.TrimSpace(req.ValueSetID)
	if vsID == "" {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "value_set_id is required"}
	}
	sess, err := s.getOrCreateSimSession(cleanDir, req.SessionID, req.BaseURL, localToken)
	if err != nil {
		return nil, err
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.lastUsed = s.now().UTC()
	if strings.TrimSpace(localToken) != "" {
		sess.tokens.Set(localToken)
	}
	mergeContextParams(sess.sessCtx, req.ContextParams)

	vs, ok := findValueSetSpec(sess.pack, vsID)
	if !ok {
		return nil, &ServiceError{Status: http.StatusNotFound, Code: "value_set_not_found", Message: fmt.Sprintf("unknown value_set %q", vsID)}
	}

	query := engine.ValueSetQuery{
		Query:    strings.TrimSpace(req.Query),
		ParentID: strings.TrimSpace(req.ParentID),
		Cursor:   strings.TrimSpace(req.Cursor),
		Limit:    req.Limit,
		IDs:      req.IDs,
		Deps:     req.Deps,
	}

	if sess.hasLiveBaseURL {
		page, qErr := sess.exec.ValueSets().Query(ctx, sess.principal, vsID, query, sess.sessCtx.EnvParams)
		if qErr != nil {
			return nil, &ServiceError{Status: http.StatusBadGateway, Code: "value_set_query_failed", Message: qErr.Error()}
		}
		return page, nil
	}

	return synthesizeOfflineValueSetPage(vs, query), nil
}

// SimulateUpload validates and uploads a file through a declared upload_channel (live or offline-simulated).
func (s *Service) SimulateUpload(ctx context.Context, req SimulateUploadRequest, rawData []byte, localToken string) (*engine.UploadedAsset, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	chID := strings.TrimSpace(req.ChannelID)
	if chID == "" {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "channel_id is required"}
	}
	if len(rawData) == 0 && strings.TrimSpace(req.ContentBase64) != "" {
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.ContentBase64))
		if decErr != nil {
			return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_base64", Message: "content_base64 must be valid base64"}
		}
		rawData = decoded
	}
	if len(rawData) == 0 {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "upload file payload is empty"}
	}
	if len(rawData) > maxSimUploadBytes {
		return nil, &ServiceError{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "upload exceeds 20 MiB simulator cap"}
	}

	sess, err := s.getOrCreateSimSession(cleanDir, req.SessionID, req.BaseURL, localToken)
	if err != nil {
		return nil, err
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.lastUsed = s.now().UTC()
	if strings.TrimSpace(localToken) != "" {
		sess.tokens.Set(localToken)
	}
	mergeContextParams(sess.sessCtx, req.ContextParams)

	chSpec, ok := findUploadChannelSpec(sess.pack, chID)
	if !ok {
		return nil, &ServiceError{Status: http.StatusNotFound, Code: "upload_channel_not_found", Message: fmt.Sprintf("unknown upload_channel %q", chID)}
	}
	filename := sanitizeSimFilename(req.Filename)

	if sess.hasLiveBaseURL {
		asset, uErr := sess.exec.Requests().UploadAsset(ctx, sess.principal, chID, engine.UploadInput{
			Filename: filename,
			Data:     rawData,
		}, sess.sessCtx.EnvParams)
		if uErr != nil {
			low := strings.ToLower(uErr.Error())
			status := http.StatusBadGateway
			if strings.Contains(low, "rejected detected mime") || strings.Contains(low, "exceeds") || strings.Contains(low, "empty") {
				status = http.StatusBadRequest
			}
			return nil, &ServiceError{Status: status, Code: "upload_failed", Message: uErr.Error()}
		}
		return asset, nil
	}

	return synthesizeOfflineUpload(chSpec, filename, rawData)
}

func (h *Handler) handleSimulateValueSet(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	var req SimulateValueSetRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.SimulateValueSet(r.Context(), req, r.Header.Get(HeaderLocalToken))
	writeResult(w, resp, err)
}

func (h *Handler) handleSimulateUpload(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxSimUploadBytes); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", "failed to parse multipart upload")
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing_file", "multipart field 'file' is required")
			return
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, maxSimUploadBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_file", "failed to read uploaded file")
			return
		}
		req := SimulateUploadRequest{
			PackDir:   r.FormValue("pack_dir"),
			SessionID: r.FormValue("session_id"),
			BaseURL:   r.FormValue("base_url"),
			ChannelID: r.FormValue("channel_id"),
			Filename:  hdr.Filename,
		}
		resp, sErr := h.svc.SimulateUpload(r.Context(), req, raw, r.Header.Get(HeaderLocalToken))
		writeResult(w, resp, sErr)
		return
	}
	var req SimulateUploadRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	resp, err := h.svc.SimulateUpload(r.Context(), req, nil, r.Header.Get(HeaderLocalToken))
	writeResult(w, resp, err)
}

func findValueSetSpec(pack *bizpack.Pack, id string) (*bizpack.ValueSet, bool) {
	if pack == nil {
		return nil, false
	}
	for i := range pack.ValueSets {
		if pack.ValueSets[i].ID == id {
			return &pack.ValueSets[i], true
		}
	}
	return nil, false
}

func findUploadChannelSpec(pack *bizpack.Pack, id string) (*bizpack.UploadChannel, bool) {
	if pack == nil {
		return nil, false
	}
	for i := range pack.UploadChannels {
		if pack.UploadChannels[i].ID == id {
			return &pack.UploadChannels[i], true
		}
	}
	return nil, false
}

func synthesizeOfflineValueSetPage(vs *bizpack.ValueSet, q engine.ValueSetQuery) *engine.ValueSetPage {
	prefix := vs.ID
	var base []engine.ValueSetItem
	if vs.Mode == "tree_lazy" || vs.Mode == "cascader" {
		if q.ParentID == "" {
			base = []engine.ValueSetItem{
				{Value: prefix + "_root_1", Label: "默认分类 A", Path: "默认分类 A", HasChildren: true},
				{Value: prefix + "_root_2", Label: "默认分类 B", Path: "默认分类 B", HasChildren: true},
			}
		} else {
			base = []engine.ValueSetItem{
				{Value: q.ParentID + "_leaf_1", Label: "子类目 1", Path: q.ParentID + " / 子类目 1", HasChildren: false},
				{Value: q.ParentID + "_leaf_2", Label: "子类目 2", Path: q.ParentID + " / 子类目 2", HasChildren: false},
			}
		}
	} else {
		base = []engine.ValueSetItem{
			{Value: prefix + "_opt_1", Label: fmt.Sprintf("%s 演示选项 1", vs.ID)},
			{Value: prefix + "_opt_2", Label: fmt.Sprintf("%s 演示选项 2", vs.ID)},
			{Value: prefix + "_opt_3", Label: fmt.Sprintf("%s 演示选项 3", vs.ID)},
		}
	}
	if q.Query == "" {
		return &engine.ValueSetPage{Items: base}
	}
	kw := strings.ToLower(q.Query)
	filtered := make([]engine.ValueSetItem, 0, len(base))
	for _, it := range base {
		if strings.Contains(strings.ToLower(it.Label), kw) || strings.Contains(strings.ToLower(it.Value), kw) {
			filtered = append(filtered, it)
		}
	}
	if len(filtered) == 0 {
		filtered = append(filtered, engine.ValueSetItem{
			Value: prefix + "_match_" + sanitizeSimFilename(q.Query),
			Label: fmt.Sprintf("%s（离线匹配：%s）", vs.ID, q.Query),
		})
	}
	return &engine.ValueSetPage{Items: filtered}
}

func synthesizeOfflineUpload(ch *bizpack.UploadChannel, filename string, data []byte) (*engine.UploadedAsset, error) {
	if ch.MaxMB > 0 && int64(len(data)) > int64(ch.MaxMB)*1024*1024 {
		return nil, &ServiceError{
			Status:  http.StatusBadRequest,
			Code:    "file_too_large",
			Message: fmt.Sprintf("file exceeds upload_channel %q limit of %d MiB", ch.ID, ch.MaxMB),
		}
	}
	detected := strings.Split(http.DetectContentType(data), ";")[0]
	if len(ch.Accept) > 0 && !mimeMatchesAllowlist(detected, ch.Accept) {
		return nil, &ServiceError{
			Status:  http.StatusBadRequest,
			Code:    "mime_rejected",
			Message: fmt.Sprintf("rejected detected mime %q for upload_channel %q", detected, ch.ID),
		}
	}
	sum := sha256.Sum256(data)
	shortHex := hex.EncodeToString(sum[:8])
	return &engine.UploadedAsset{
		AssetID:   "sim_asset_" + shortHex,
		ObjectURL: fmt.Sprintf("https://sim.local/assets/%s/%s-%s", ch.ID, shortHex, filename),
		MIMEType:  detected,
		SizeBytes: int64(len(data)),
	}, nil
}

func mimeMatchesAllowlist(detected string, allow []string) bool {
	d := strings.ToLower(strings.TrimSpace(detected))
	for _, pat := range allow {
		p := strings.ToLower(strings.TrimSpace(pat))
		if p == d || p == "*/*" {
			return true
		}
		if strings.HasSuffix(p, "/*") && strings.HasPrefix(d, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

func sanitizeSimFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == "/" {
		return "upload.bin"
	}
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "upload.bin"
	}
	return b.String()
}
