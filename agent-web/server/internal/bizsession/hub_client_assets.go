package bizsession

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
)

// AssetClient is an optional extension implemented by HubClient to proxy value-sets and media uploads.
type AssetClient interface {
	QueryValueSet(ctx context.Context, token, packID, valueSetID string, rawQuery string) (map[string]any, error)
	UploadAsset(ctx context.Context, token, packID, channelID, filename string, data []byte) (map[string]any, error)
}

var _ AssetClient = (*HubClient)(nil)

func (c *HubClient) QueryValueSet(ctx context.Context, token, packID, valueSetID, rawQuery string) (map[string]any, error) {
	path := fmt.Sprintf("%s/packs/%s/value-sets/%s", bizRuntimeAPIBasePath, url.PathEscape(packID), url.PathEscape(valueSetID))
	if strings.TrimSpace(rawQuery) != "" {
		path += "?" + rawQuery
	}
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, path, token, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *HubClient) UploadAsset(ctx context.Context, token, packID, channelID, filename string, data []byte) (map[string]any, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", firstNonBlank(filename, "upload.bin"))
	if err != nil {
		return nil, fmt.Errorf("%w: build multipart: %v", ErrBadRequest, err)
	}
	if _, err := fw.Write(data); err != nil {
		return nil, fmt.Errorf("%w: write multipart: %v", ErrBadRequest, err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("%w: close multipart: %v", ErrBadRequest, err)
	}
	endpoint := fmt.Sprintf("%s%s/packs/%s/uploads/%s", c.baseURL, bizRuntimeAPIBasePath, url.PathEscape(packID), url.PathEscape(channelID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, fmt.Errorf("%w: build upload request: %v", ErrUpstream, err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	bearer := firstNonBlank(token, c.defaultToken)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxHubResponseBytes))
	if resp.StatusCode >= 400 {
		return nil, mapHubError(resp.StatusCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: decode upload response: %v", ErrUpstream, err)
	}
	return out, nil
}
