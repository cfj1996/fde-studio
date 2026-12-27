package mcpclient

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

const (
	// Scopes strictly permitted on outbound MCP calls to Enterprise Hub (spec §6.5).
	// "approve" is NEVER permitted on agent MCP tokens.
	ScopeRead    = "read"
	ScopeStage   = "stage"
	ScopeApprove = "approve"

	// Wire headers matching Enterprise Hub (hub/internal/mcp/server.go & hub/internal/pipeline/executor.go).
	HeaderHubTraceID      = "X-Hub-Trace-Id"
	HeaderTraceparent     = "traceparent"
	HeaderMCPSessionID    = "Mcp-Session-Id"
	HeaderHostLevel       = "X-Host-Level"
	HeaderFDEHostLevel    = "X-FDE-Host-Level"
	HeaderMCPCapabilities = "X-MCP-Capabilities"

	// MCP Apps (SEP-1865) & protocol constants matching Enterprise Hub.
	MCPAppsExtensionKey    = "io.modelcontextprotocol/ui"
	MCPAppsMIMEType        = "text/html;profile=mcp-app"
	DefaultProtocolVersion = "2026-07-28"

	// Built-in Enterprise Hub MCP tool names.
	ToolDiscoverDomain       = "hub.discover_domain"
	ToolWorkspaceApplyAction = "hub.workspace.apply_action"
	ToolWorkspaceStage       = "hub.workspace.stage"
	ToolWorkspaceUndo        = "hub.workspace.undo"
	ToolWorkspaceGet         = "hub.workspace.get"
)

// HostLevel declares the client presentation tier propagated to Enterprise Hub.
type HostLevel string

const (
	HostLevelL3Web   HostLevel = "L3_WEB"
	HostLevelL2IM    HostLevel = "L2_IM"
	HostLevelL1Basic HostLevel = "L1_BASIC"
	HostLevelL0Text  HostLevel = "L0_TEXT"
)

var (
	// ErrApproveScopeForbidden is returned whenever any caller or token attempts to request or forward "approve" scope.
	ErrApproveScopeForbidden = errors.New("mcpclient: approve scope is strictly forbidden on agent MCP tokens (max read/stage)")
	// ErrInvalidScope is returned when an unknown scope outside read/stage is requested.
	ErrInvalidScope = errors.New("mcpclient: unsupported scope; only read and stage are permitted")
	// ErrRawMediaBlobForbidden is returned when inline Base64 data URIs are detected in outbound tool arguments or metadata.
	ErrRawMediaBlobForbidden = errors.New("mcpclient: inline Base64 media blobs are strictly forbidden; upload via Hub R1/R2 Asset Service and pass AssetRef")
	// ErrMissingTokenExchanger is returned when HTTPClient is created without a TokenExchanger.
	ErrMissingTokenExchanger = errors.New("mcpclient: TokenExchanger is required")
	// ErrMissingHubURL is returned when HTTPClient is created without a Hub base URL.
	ErrMissingHubURL = errors.New("mcpclient: Hub base URL is required")
	// ErrRPCError wraps JSON-RPC 2.0 error responses returned by Enterprise Hub.
	ErrRPCError = errors.New("mcpclient: JSON-RPC error")
)

var inlineBase64Re = regexp.MustCompile(`(?i)data:[a-z0-9.+-]+/[a-z0-9.+-]+(?:;[a-z0-9.+-]+=[^;,]+)*;base64,[a-z0-9+/=\s]{8,}`)

type traceCtxKey struct{}

type traceValue struct {
	traceID     string
	traceparent string
}

// WithTraceContext attaches X-Hub-Trace-Id and W3C traceparent values to ctx.
func WithTraceContext(ctx context.Context, traceID, traceparent string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, traceCtxKey{}, traceValue{
		traceID:     strings.TrimSpace(traceID),
		traceparent: strings.TrimSpace(traceparent),
	})
}

// TraceContextFromContext retrieves any trace ID and W3C traceparent stored in ctx.
func TraceContextFromContext(ctx context.Context) (traceID, traceparent string) {
	if ctx == nil {
		return "", ""
	}
	if tv, ok := ctx.Value(traceCtxKey{}).(traceValue); ok {
		return tv.traceID, tv.traceparent
	}
	return "", ""
}

// EnsureTraceHeaders returns valid X-Hub-Trace-Id (32 hex) and W3C traceparent headers,
// reusing values from ctx when present or generating fresh trace/span IDs.
func EnsureTraceHeaders(ctx context.Context) (traceID, traceparent string) {
	traceID, traceparent = TraceContextFromContext(ctx)
	if traceparent != "" && traceID == "" {
		parts := strings.Split(traceparent, "-")
		if len(parts) == 4 && len(parts[1]) == 32 {
			traceID = parts[1]
		}
	}
	if len(traceID) != 32 || !isLowerHex(traceID) {
		traceID = randomHex(16)
	}
	if traceparent == "" {
		traceparent = fmt.Sprintf("00-%s-%s-01", traceID, randomHex(8))
	}
	return traceID, traceparent
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// DefaultScopes returns the maximum safe scope set for agent MCP requests ("read", "stage").
func DefaultScopes() []string {
	return []string{ScopeRead, ScopeStage}
}

// ValidateScopes enforces the read/stage cap on agent MCP scopes and rejects "approve".
func ValidateScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return DefaultScopes(), nil
	}
	seen := make(map[string]struct{}, len(scopes))
	normalized := make([]string, 0, len(scopes))
	for _, raw := range scopes {
		for _, tok := range strings.Fields(raw) {
			s := strings.ToLower(strings.TrimSpace(tok))
			if s == "" {
				continue
			}
			if isApproveScope(s) {
				return nil, fmt.Errorf("%w: %q", ErrApproveScopeForbidden, raw)
			}
			if s != ScopeRead && s != ScopeStage {
				return nil, fmt.Errorf("%w: %q", ErrInvalidScope, raw)
			}
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				normalized = append(normalized, s)
			}
		}
	}
	if len(normalized) == 0 {
		return DefaultScopes(), nil
	}
	return normalized, nil
}

func isApproveScope(s string) bool {
	if s == ScopeApprove {
		return true
	}
	if strings.HasSuffix(s, ":approve") || strings.HasSuffix(s, ".approve") || strings.HasPrefix(s, "approve:") || strings.HasPrefix(s, "approve.") {
		return true
	}
	return false
}

// ValidateTokenJWTScopes inspects an unverified JWT payload (if accessToken is a 3-part JWT)
// as a defense-in-depth check ensuring an "approve"-scoped token is never sent to Enterprise Hub /mcp.
func ValidateTokenJWTScopes(accessToken string) error {
	parts := strings.Split(strings.TrimSpace(accessToken), ".")
	if len(parts) != 3 {
		return nil
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil
	}
	var extracted []string
	for _, key := range []string{"scope", "scp", "scopes"} {
		switch v := claims[key].(type) {
		case string:
			extracted = append(extracted, strings.Fields(v)...)
		case []any:
			for _, elem := range v {
				if s, ok := elem.(string); ok {
					extracted = append(extracted, s)
				}
			}
		}
	}
	for _, s := range extracted {
		if isApproveScope(strings.ToLower(strings.TrimSpace(s))) {
			return fmt.Errorf("%w: JWT claim contains %q", ErrApproveScopeForbidden, s)
		}
	}
	return nil
}

// ContainsInlineBase64Blob recursively inspects any Go value (strings, maps, slices, structs, pointers)
// and returns true if an inline data:<mime>;base64,... media payload is present (spec §6.7).
func ContainsInlineBase64Blob(v any) bool {
	if v == nil {
		return false
	}
	return containsBase64Reflect(reflect.ValueOf(v), 0)
}

func containsBase64Reflect(rv reflect.Value, depth int) bool {
	if !rv.IsValid() || depth > 32 {
		return false
	}
	switch rv.Kind() {
	case reflect.String:
		return inlineBase64Re.MatchString(rv.String())
	case reflect.Interface, reflect.Pointer:
		if rv.IsNil() {
			return false
		}
		return containsBase64Reflect(rv.Elem(), depth+1)
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if containsBase64Reflect(iter.Key(), depth+1) || containsBase64Reflect(iter.Value(), depth+1) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			// Inspect []byte as string in case serialized JSON/text contains a data URI.
			if rv.Kind() == reflect.Slice {
				return inlineBase64Re.Match(rv.Bytes())
			}
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if containsBase64Reflect(rv.Index(i), depth+1) {
				return true
			}
		}
	case reflect.Struct:
		for i := 0; i < rv.NumField(); i++ {
			f := rv.Field(i)
			if !f.CanInterface() {
				continue
			}
			if containsBase64Reflect(f, depth+1) {
				return true
			}
		}
	}
	return false
}
