package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

var defaultBearerAuthBinding = &bizpack.AuthBinding{
	Source: "user_oauth",
	Key:    "token",
	In:     "header",
	Name:   "Authorization",
	Prefix: "Bearer ",
}

func isAuthSmugglingHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "host", "content-length", "transfer-encoding", "connection", "upgrade", "cookie", "te", "trailer":
		return true
	default:
		return strings.HasPrefix(lower, "x-forwarded-")
	}
}

func (r *RequestExecutor) resolveRequestConnector(req *bizpack.Request) (*bizpack.ConnectorDef, *url.URL, error) {
	if req.Connector == "" {
		return nil, r.baseURL, nil
	}
	conn, ok := r.pack.Manifest.Connectors[req.Connector]
	if !ok {
		return nil, nil, fmt.Errorf("engine: unknown connector %q on request %q", req.Connector, req.ID)
	}
	base := r.baseURL
	var rawOverride string
	if r.cfg.ConnectorBaseURLs != nil {
		if u := strings.TrimSpace(r.cfg.ConnectorBaseURLs[req.Connector]); u != "" {
			rawOverride = u
		} else if conn.BaseURLSlot != "" {
			rawOverride = strings.TrimSpace(r.cfg.ConnectorBaseURLs[conn.BaseURLSlot])
		}
	}
	if rawOverride != "" {
		parsed, err := url.Parse(rawOverride)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, nil, fmt.Errorf("engine: invalid connector base URL %q for connector %q", rawOverride, req.Connector)
		}
		base = parsed
	}
	return &conn, base, nil
}

func (r *RequestExecutor) resolveEffectiveAuthBinding(req *bizpack.Request, conn *bizpack.ConnectorDef) *bizpack.AuthBinding {
	if req.AuthBinding != nil {
		return req.AuthBinding
	}
	if conn != nil && conn.AuthBinding != nil {
		return conn.AuthBinding
	}
	if r.pack.Manifest.Auth.AuthBinding != nil {
		return r.pack.Manifest.Auth.AuthBinding
	}
	return defaultBearerAuthBinding
}

func (r *RequestExecutor) resolveAuthCredential(ctx context.Context, p Principal, req *bizpack.Request, binding *bizpack.AuthBinding) (string, string, error) {
	if binding == nil {
		return "", "", nil
	}
	if strings.EqualFold(strings.TrimSpace(binding.In), "path") {
		return "", "", errors.New("engine: auth_binding in=path is forbidden")
	}
	key := strings.TrimSpace(binding.Key)
	if key == "" {
		key = "token"
	}
	var raw string
	var err error
	switch strings.TrimSpace(binding.Source) {
	case "user_oauth":
		if r.cfg.Tokens == nil {
			return "", "", nil
		}
		raw, err = r.cfg.Tokens.AccessToken(ctx, p, r.pack.Manifest.ID)
		if err != nil {
			return "", "", fmt.Errorf("engine: fetch upstream access token: %w", err)
		}
	case "tenant_secret":
		if r.cfg.Secrets == nil {
			return "", "", fmt.Errorf("engine: tenant_secret %q requires SecretProvider (fail-closed)", key)
		}
		raw, err = r.cfg.Secrets.TenantSecret(ctx, p.TenantID, r.pack.Manifest.ID, req.Connector, key)
		if err != nil {
			return "", "", fmt.Errorf("engine: fetch tenant secret %q: %w", key, err)
		}
		if raw == "" {
			return "", "", fmt.Errorf("engine: tenant_secret %q is empty", key)
		}
	default:
		return "", "", fmt.Errorf("engine: unsupported auth_binding.source %q", binding.Source)
	}
	if raw == "" {
		return "", "", nil
	}
	return raw, binding.Prefix + raw, nil
}

func injectAuthIntoHeaderOrQuery(binding *bizpack.AuthBinding, formatted string, hdr http.Header, qVals url.Values) error {
	if binding == nil || formatted == "" {
		return nil
	}
	loc := strings.ToLower(strings.TrimSpace(binding.In))
	switch loc {
	case "header":
		if isAuthSmugglingHeader(binding.Name) {
			return fmt.Errorf("engine: forbidden transport header %q in auth_binding", binding.Name)
		}
		if err := validateHeaderKV(binding.Name, formatted); err != nil {
			return err
		}
		hdr.Set(binding.Name, formatted)
	case "query":
		if strings.TrimSpace(binding.Name) == "" {
			return errors.New("engine: auth_binding.name is required when in=query")
		}
		qVals.Set(binding.Name, formatted)
	case "body":
		// Applied after request body encoding.
	case "path":
		return errors.New("engine: auth_binding in=path is forbidden")
	default:
		return fmt.Errorf("engine: unsupported auth_binding.in %q", binding.In)
	}
	return nil
}

func injectAuthIntoBody(binding *bizpack.AuthBinding, formatted string, bodyBytes []byte, contentType string) ([]byte, string, error) {
	if binding == nil || formatted == "" || !strings.EqualFold(strings.TrimSpace(binding.In), "body") {
		return bodyBytes, contentType, nil
	}
	field := strings.TrimSpace(binding.Name)
	if field == "" {
		return nil, "", errors.New("engine: auth_binding.name is required when in=body")
	}
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") {
		vals, err := url.ParseQuery(string(bodyBytes))
		if err != nil {
			return nil, "", fmt.Errorf("engine: parse form body for auth_binding: %w", err)
		}
		vals.Set(field, formatted)
		return []byte(vals.Encode()), contentType, nil
	}
	bodyMap := make(map[string]any)
	if len(bodyBytes) > 0 {
		if err := json.Unmarshal(bodyBytes, &bodyMap); err != nil {
			return nil, "", fmt.Errorf("engine: auth_binding in=body requires JSON object body: %w", err)
		}
	}
	bodyMap[field] = formatted
	out, err := json.Marshal(bodyMap)
	if err != nil {
		return nil, "", fmt.Errorf("engine: encode JSON body for auth_binding: %w", err)
	}
	if contentType == "" {
		contentType = "application/json"
	}
	return out, contentType, nil
}

func redactSecretsInError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	replaced := false
	for _, s := range secrets {
		if s == "" {
			continue
		}
		for _, variant := range []string{s, url.QueryEscape(s)} {
			if variant != "" && strings.Contains(msg, variant) {
				msg = strings.ReplaceAll(msg, variant, "[REDACTED]")
				replaced = true
			}
		}
	}
	if !replaced {
		return err
	}
	return errors.New(msg)
}
