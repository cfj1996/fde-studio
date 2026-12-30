package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
	"unicode"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	defaultUploadMaxMB     = 10
	defaultUploadFileField = "file"
)

var (
	multipartQuoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	verifiedMIMEExts      = map[string]string{
		"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp",
		"image/gif": ".gif", "application/pdf": ".pdf",
	}
)

// UploadInput carries the raw file payload and caller-supplied filename for UploadAsset.
type UploadInput struct {
	Filename string
	Data     []byte
}

// UploadedAsset is the sanitized result of a completed upload channel call.
// Presigned upload_url values are never included.
type UploadedAsset struct {
	AssetID   string `json:"asset_id"`
	ObjectURL string `json:"url"`
	MIMEType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
}

type uploadContext struct {
	assetID, mimeType, safeName string
	meta, env                   map[string]any
}

// UploadAsset validates size and real file magic bytes, executes the declared upload_channel
// (multipart_proxy, presigned_put, or post_policy), and returns the public UploadedAsset.
func (r *RequestExecutor) UploadAsset(ctx context.Context, p Principal, channelID string, in UploadInput, envCtx map[string]any) (*UploadedAsset, error) {
	if r == nil || r.pack == nil {
		return nil, errors.New("engine: request executor is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ch, ok := r.findUploadChannel(channelID)
	if !ok {
		return nil, fmt.Errorf("engine: unknown upload_channel %q", channelID)
	}
	if r.cfg.KillSwitch != nil {
		if mode := r.cfg.KillSwitch.Check(ctx, p.TenantID, r.pack.Manifest.ID, ch.ID); mode != KillSwitchNone {
			return nil, fmt.Errorf("engine: upload_channel %q blocked by kill-switch mode %q", ch.ID, mode)
		}
	}
	if err := validateUploadSize(ch, in.Data); err != nil {
		return nil, err
	}
	mimeType := detectVerifiedMIME(in.Data)
	if !isAcceptedUploadMIME(mimeType, ch.Accept) {
		return nil, fmt.Errorf("engine: upload_channel %q rejected detected MIME type %q", ch.ID, mimeType)
	}
	assetID, err := generateAssetUUID()
	if err != nil {
		return nil, fmt.Errorf("engine: generate asset id: %w", err)
	}
	ext := extensionForUpload(mimeType, in.Filename)
	safeName := sanitizeUploadFilename(in.Filename, ext)
	uctx := uploadContext{
		assetID: assetID, mimeType: mimeType, safeName: safeName, env: nonNilMap(envCtx),
		meta: map[string]any{"uuid": assetID, "ext": ext, "filename": safeName, "content_type": mimeType, "size": int64(len(in.Data))},
	}
	switch strings.ToLower(strings.TrimSpace(ch.Style)) {
	case "post_policy":
		return r.uploadPresignedExternal(ctx, p, ch, in.Data, uctx, true)
	case "presigned_put":
		return r.uploadPresignedExternal(ctx, p, ch, in.Data, uctx, false)
	case "multipart_proxy":
		return r.uploadMultipartProxy(ctx, p, ch, in.Data, uctx)
	default:
		return nil, fmt.Errorf("engine: upload_channel %q has unsupported style %q", ch.ID, ch.Style)
	}
}

func (r *RequestExecutor) uploadPresignedExternal(ctx context.Context, p Principal, ch *bizpack.UploadChannel, fileData []byte, uctx uploadContext, isPostPolicy bool) (*UploadedAsset, error) {
	presignData, err := r.executePresign(ctx, p, ch, uctx)
	if err != nil {
		return nil, err
	}
	ucVars := map[string]any{"data": presignData, "resp": map[string]any{"data": presignData}, "upload": uctx.meta, "ctx": uctx.env}
	targetURL, rawUploadURL, err := r.resolveAndValidateUploadURL(ctx, ch, ucVars, isPostPolicy)
	if err != nil {
		return nil, err
	}
	method, bodyBytes, contentType, formAny := http.MethodPut, fileData, uctx.mimeType, map[string]any{}
	if isPostPolicy {
		method = http.MethodPost
		bodyBytes, contentType, formAny, err = r.buildMultipartPayload(ctx, ch, ucVars, uctx, fileData)
		if err != nil {
			return nil, err
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, scrubUploadURLError(ch.ID, rawUploadURL, err)
	}
	httpReq.Header.Set("Content-Type", contentType)
	if err := r.evalHeadersInto(ctx, ch.Headers, ucVars, httpReq.Header); err != nil {
		return nil, err
	}
	if isPostPolicy {
		httpReq.Header.Set("Content-Type", contentType)
	}
	httpReq.Header.Del("Authorization")
	httpReq.Header.Del("Proxy-Authorization")
	httpReq.Header.Del("Cookie")

	status, respHdr, rawBody, err := r.doBoundedHTTP(httpReq)
	if err != nil {
		return nil, scrubUploadURLError(ch.ID, rawUploadURL, err)
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("engine: upload_channel %q external storage returned HTTP %d", ch.ID, status)
	}
	objectURL, err := r.evalUploadObjectURL(ctx, ch, presignData, formAny, uctx, status, respHdr, rawBody, targetURL, rawUploadURL)
	if err != nil {
		return nil, err
	}
	return &UploadedAsset{AssetID: uctx.assetID, ObjectURL: objectURL, MIMEType: uctx.mimeType, SizeBytes: int64(len(fileData))}, nil
}

func (r *RequestExecutor) uploadMultipartProxy(ctx context.Context, p Principal, ch *bizpack.UploadChannel, fileData []byte, uctx uploadContext) (*UploadedAsset, error) {
	uploadReq, ok := r.requests[ch.UploadRequest]
	if !ok {
		return nil, fmt.Errorf("engine: upload_channel %q references unknown upload_request %q", ch.ID, ch.UploadRequest)
	}
	if err := r.checkKillSwitch(ctx, p, uploadReq); err != nil {
		return nil, err
	}
	evalParams, err := prepareRequestParams(uploadReq, filterUploadMetaParams(uploadReq, uctx.meta))
	if err != nil {
		return nil, err
	}
	evalVars := map[string]any{"params": evalParams, "env": uctx.env, "upload": uctx.meta, "ctx": uctx.env}
	pathVals, err := r.evalStringMap(ctx, uploadReq.PathParams, evalVars)
	if err != nil {
		return nil, fmt.Errorf("engine: upload_channel %q path_params: %w", ch.ID, err)
	}
	targetURL, err := buildRequestURL(r.baseURL, uploadReq.Path, pathVals)
	if err != nil {
		return nil, err
	}
	hdr, qVals := make(http.Header), url.Values{}
	if err := r.applyHeadersAndContext(ctx, p, uploadReq, evalVars, uctx.env, "", hdr, qVals); err != nil {
		return nil, err
	}
	if err := r.evalHeadersInto(ctx, ch.Headers, evalVars, hdr); err != nil {
		return nil, err
	}
	if err := r.applyQueryExprs(ctx, uploadReq, evalVars, qVals); err != nil {
		return nil, err
	}
	targetURL.RawQuery = qVals.Encode()

	bodyBytes, contentType, formAny, err := r.buildMultipartPayload(ctx, ch, evalVars, uctx, fileData)
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(uploadReq.Method))
	if method == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("engine: build multipart_proxy request for %q: %w", ch.ID, err)
	}
	httpReq.Header = hdr
	httpReq.Header.Set("Content-Type", contentType)

	status, respHdr, rawBody, err := r.doBoundedHTTP(httpReq)
	if err != nil {
		return nil, fmt.Errorf("engine: multipart_proxy %q: %w", ch.ID, err)
	}
	res, err := r.processResponse(ctx, uploadReq, status, respHdr, rawBody)
	if err != nil {
		return nil, err
	}
	objectURL, err := r.evalUploadObjectURL(ctx, ch, res.Data, formAny, uctx, status, respHdr, rawBody, nil, "")
	if err != nil {
		return nil, err
	}
	return &UploadedAsset{AssetID: uctx.assetID, ObjectURL: objectURL, MIMEType: uctx.mimeType, SizeBytes: int64(len(fileData))}, nil
}

func (r *RequestExecutor) buildMultipartPayload(ctx context.Context, ch *bizpack.UploadChannel, evalVars map[string]any, uctx uploadContext, fileData []byte) ([]byte, string, map[string]any, error) {
	formStrings, err := r.evalStringMap(ctx, ch.FormFields, evalVars)
	if err != nil {
		return nil, "", nil, fmt.Errorf("engine: upload_channel %q eval form_fields: %w", ch.ID, err)
	}
	formAny := make(map[string]any, len(formStrings))
	for k, v := range formStrings {
		formAny[k] = v
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, k := range sortedStringKeys(formStrings) {
		if err := mw.WriteField(k, formStrings[k]); err != nil {
			return nil, "", nil, fmt.Errorf("engine: write multipart field %q: %w", k, err)
		}
	}
	field := strings.TrimSpace(ch.FileField)
	if field == "" {
		field = defaultUploadFileField
	}
	h := textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="%s"; filename="%s"`, multipartQuoteEscaper.Replace(field), multipartQuoteEscaper.Replace(uctx.safeName))},
		"Content-Type":        {uctx.mimeType},
	}
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, "", nil, fmt.Errorf("engine: create multipart file part: %w", err)
	}
	if _, err := part.Write(fileData); err != nil {
		return nil, "", nil, fmt.Errorf("engine: write multipart file bytes: %w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, "", nil, fmt.Errorf("engine: finalize multipart body: %w", err)
	}
	return buf.Bytes(), mw.FormDataContentType(), formAny, nil
}

func (r *RequestExecutor) executePresign(ctx context.Context, p Principal, ch *bizpack.UploadChannel, uctx uploadContext) (any, error) {
	presignReq, ok := r.requests[strings.TrimSpace(ch.PresignRequest)]
	if !ok {
		return nil, fmt.Errorf("engine: upload_channel %q references unknown presign_request %q", ch.ID, ch.PresignRequest)
	}
	if presignReq.Effect != "read" {
		return nil, fmt.Errorf("engine: upload_channel %q presign_request %q must have effect: read, got %q", ch.ID, presignReq.ID, presignReq.Effect)
	}
	res, err := r.Execute(ctx, p, presignReq.ID, filterUploadMetaParams(presignReq, uctx.meta), uctx.env, "")
	if err != nil {
		return nil, err
	}
	return res.Data, nil
}

func (r *RequestExecutor) resolveAndValidateUploadURL(ctx context.Context, ch *bizpack.UploadChannel, ucVars map[string]any, allowHostFallback bool) (*url.URL, string, error) {
	var rawURL string
	if strings.TrimSpace(ch.UploadURLExpr) != "" {
		val, err := r.eval.Eval(ctx, ch.UploadURLExpr, ucVars)
		if err != nil {
			return nil, "", fmt.Errorf("engine: upload_channel %q eval upload_url_expr: %w", ch.ID, err)
		}
		if val != nil {
			rawURL = strings.TrimSpace(formatScalarString(val))
		}
	} else if dataMap, ok := ucVars["data"].(map[string]any); ok {
		if allowHostFallback {
			rawURL = firstNonEmptyMapString(dataMap, "upload_url", "url", "host")
		} else {
			rawURL = firstNonEmptyMapString(dataMap, "upload_url", "url")
		}
	}
	targetURL, err := validateUploadTargetURL(ch.ID, rawURL, r.cfg.AllowedHosts, r.cfg.AllowPrivateNet)
	if err != nil {
		return nil, "", err
	}
	return targetURL, rawURL, nil
}

func validateUploadTargetURL(channelID, rawURL string, allowedHosts []string, allowPrivateNet bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("engine: upload_channel %q resolved empty upload target URL", channelID)
	}
	u, err := validateOutboundURL(trimmed, allowedHosts, allowPrivateNet)
	if err != nil {
		return nil, scrubUploadURLError(channelID, trimmed, err)
	}
	return u, nil
}

func (r *RequestExecutor) doBoundedHTTP(httpReq *http.Request) (int, http.Header, []byte, error) {
	resp, err := r.httpClient.Do(httpReq)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return 0, nil, nil, err
	}
	rawBody, err := readBoundedBody(resp.Body, r.maxRespBytes)
	if err != nil {
		return 0, nil, nil, err
	}
	return resp.StatusCode, resp.Header, rawBody, nil
}

func (r *RequestExecutor) evalUploadObjectURL(ctx context.Context, ch *bizpack.UploadChannel, data any, formAny map[string]any, uctx uploadContext, status int, respHdr http.Header, rawBody []byte, targetURL *url.URL, rawUploadURL string) (string, error) {
	decodedUploadBody, _ := decodeJSONBody(rawBody, respHdr.Get("Content-Type"))
	hdrMap := headersToAnyMap(respHdr)
	objVars := map[string]any{
		"data": data, "resp": map[string]any{"status": int64(status), "data": data, "headers": hdrMap},
		"upload": uctx.meta, "form": nonNilMap(formAny), "ctx": uctx.env,
		"upload_resp": map[string]any{"status": int64(status), "headers": hdrMap, "body": decodedUploadBody, "data": decodedUploadBody},
	}
	var objectURL string
	if strings.TrimSpace(ch.ObjectURLExpr) != "" {
		val, err := r.eval.Eval(ctx, ch.ObjectURLExpr, objVars)
		if err != nil {
			return "", fmt.Errorf("engine: upload_channel %q eval object_url_expr: %w", ch.ID, err)
		}
		if val != nil {
			objectURL = strings.TrimSpace(formatScalarString(val))
		}
	} else if dataMap, ok := data.(map[string]any); ok {
		objectURL = firstNonEmptyMapString(dataMap, "object_url", "url")
	}
	if objectURL == "" {
		return "", fmt.Errorf("engine: upload_channel %q produced empty object_url", ch.ID)
	}
	if rawUploadURL != "" && (objectURL == rawUploadURL || (targetURL != nil && targetURL.RawQuery != "" && strings.Contains(objectURL, targetURL.RawQuery))) {
		return "", fmt.Errorf("engine: upload_channel %q object_url must not expose presigned upload_url", ch.ID)
	}
	return objectURL, nil
}

func (r *RequestExecutor) findUploadChannel(channelID string) (*bizpack.UploadChannel, bool) {
	for i := range r.pack.UploadChannels {
		if r.pack.UploadChannels[i].ID == channelID {
			cp := r.pack.UploadChannels[i]
			return &cp, true
		}
	}
	return nil, false
}

func validateUploadSize(ch *bizpack.UploadChannel, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("engine: upload_channel %q rejects empty file", ch.ID)
	}
	maxMB := resolvePositiveInt(ch.MaxMB, defaultUploadMaxMB)
	if int64(len(data)) > int64(maxMB)*1024*1024 {
		return fmt.Errorf("engine: upload_channel %q file size %d exceeds max_mb %d", ch.ID, len(data), maxMB)
	}
	return nil
}

func detectVerifiedMIME(data []byte) string {
	switch {
	case len(data) == 0:
		return ""
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case len(data) >= 5 && bytes.HasPrefix(data, []byte("%PDF-")):
		return "application/pdf"
	}
	headLen := min(len(data), 512)
	lowerHead := strings.ToLower(strings.TrimSpace(string(bytes.TrimPrefix(data[:headLen], []byte{0xef, 0xbb, 0xbf}))))
	if strings.Contains(lowerHead, "<svg") {
		return "image/svg+xml"
	}
	if strings.HasPrefix(lowerHead, "<!doctype html") || strings.HasPrefix(lowerHead, "<html") || strings.Contains(lowerHead, "<script") {
		return "text/html"
	}
	detected := http.DetectContentType(data[:headLen])
	if semi := strings.IndexByte(detected, ';'); semi >= 0 {
		detected = detected[:semi]
	}
	return strings.ToLower(strings.TrimSpace(detected))
}

func isAcceptedUploadMIME(detected string, accept []string) bool {
	if detected == "" {
		return false
	}
	if len(accept) == 0 {
		return detected != "image/svg+xml" && detected != "text/html"
	}
	for _, raw := range accept {
		rule := strings.ToLower(strings.TrimSpace(raw))
		if rule == detected || (strings.HasSuffix(rule, "/*") && detected != "image/svg+xml" && detected != "text/html" && strings.HasPrefix(detected, strings.TrimSuffix(rule, "*"))) {
			return true
		}
	}
	return false
}

func generateAssetUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6], b[8] = (b[6]&0x0f)|0x40, (b[8]&0x3f)|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func extensionForUpload(mimeType, filename string) string {
	if mimeType == "image/jpeg" && strings.EqualFold(path.Ext(filename), ".jpeg") {
		return ".jpeg"
	}
	if ext, ok := verifiedMIMEExts[mimeType]; ok {
		return ext
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func sanitizeUploadFilename(filename, ext string) string {
	base := path.Base(strings.TrimSpace(strings.ReplaceAll(filename, `\`, "/")))
	var sb strings.Builder
	for _, r := range base {
		if !unicode.IsControl(r) && r != '/' && r != '\\' && r != '"' {
			sb.WriteRune(r)
		}
	}
	if res := strings.TrimSpace(sb.String()); res != "" && res != "." && res != ".." {
		return res
	}
	return "upload" + ext
}

func firstNonEmptyMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, exists := m[k]; exists && v != nil {
			if s := strings.TrimSpace(formatScalarString(v)); s != "" {
				return s
			}
		}
	}
	return ""
}

func filterUploadMetaParams(req *bizpack.Request, uploadMeta map[string]any) map[string]any {
	if req == nil || req.Params == nil || len(req.Params.Properties) == 0 {
		return nil
	}
	out := make(map[string]any)
	for k := range req.Params.Properties {
		if v, ok := uploadMeta[k]; ok {
			out[k] = v
		}
	}
	return out
}

func scrubUploadURLError(channelID, rawURL string, err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	msg := err.Error()
	if rawURL != "" {
		msg = strings.ReplaceAll(msg, rawURL, "[redacted-upload-url]")
		if u, parseErr := url.Parse(rawURL); parseErr == nil {
			if s := u.String(); s != "" {
				msg = strings.ReplaceAll(msg, s, "[redacted-upload-url]")
			}
			if u.RawQuery != "" {
				msg = strings.ReplaceAll(msg, u.RawQuery, "[redacted]")
			}
		}
	}
	return fmt.Errorf("engine: upload_channel %q: %s", channelID, msg)
}
