package security

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

const (
	// RedactedPlaceholder replaces stripped credentials, headers, and secret fields.
	RedactedPlaceholder = "[REDACTED]"
)

var (
	// Inline secret header/token patterns in free-form strings and error logs.
	bearerTokenRe   = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9\-._~+/]+=*`)
	hubSigRe        = regexp.MustCompile(`(?i)(X-Hub-Sig\s*[:=]\s*)[^\s,;]+`)
	cookieHeaderRe  = regexp.MustCompile(`(?i)((?:Set-)?Cookie\s*[:=]\s*)[^\s,;]+`)
	authHeaderValRe = regexp.MustCompile(`(?i)(Authorization\s*[:=]\s*)(?:Basic\s+|Bearer\s+)?[^\s,;]+`)

	// PII patterns: Chinese 18-digit ID card (must run before phone), 11-digit mobile, email.
	cnIDCardRe = regexp.MustCompile(`\b([1-9]\d{5})(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`)
	cnPhoneRe  = regexp.MustCompile(`\b(1[3-9]\d)\d{4}(\d{4})\b`)
	emailRe    = regexp.MustCompile(`\b([A-Za-z0-9._%+\-])[A-Za-z0-9._%+\-]*(@[A-Za-z0-9.\-]+\.[A-Za-z]{2,})\b`)
)

// Sanitizer scrubs auth headers, secrets, and PII from HTTP headers, maps, strings, and structured logs.
type Sanitizer struct {
	sensitiveHeaders map[string]struct{}
	secretKeyTerms   []string
	phoneKeyTerms    []string
	idCardKeyTerms   []string
	emailKeyTerms    []string
}

// NewSanitizer creates a production-configured Log & Audit PII Sanitizer.
func NewSanitizer() *Sanitizer {
	headers := map[string]struct{}{
		"authorization":       {},
		"proxy-authorization": {},
		"x-hub-sig":           {},
		"cookie":              {},
		"set-cookie":          {},
		"x-api-key":           {},
		"x-auth-token":        {},
	}
	return &Sanitizer{
		sensitiveHeaders: headers,
		secretKeyTerms: []string{
			"authorization", "x-hub-sig", "cookie", "set-cookie",
			"secret", "password", "passwd", "token", "api_key", "apikey",
			"private_key", "credential", "wrapped_dek", "kek", "dek",
		},
		phoneKeyTerms:  []string{"phone", "mobile", "tel"},
		idCardKeyTerms: []string{"id_card", "idcard", "identity_no", "ssn"},
		emailKeyTerms:  []string{"email", "e_mail"},
	}
}

// SanitizeHeaders clones HTTP headers and replaces sensitive auth/cookie/signature headers with [REDACTED].
func (s *Sanitizer) SanitizeHeaders(h http.Header) http.Header {
	if h == nil {
		return nil
	}
	out := make(http.Header, len(h))
	for k, vals := range h {
		if _, sensitive := s.sensitiveHeaders[strings.ToLower(k)]; sensitive {
			out[k] = []string{RedactedPlaceholder}
			continue
		}
		cp := make([]string, len(vals))
		for i, v := range vals {
			cp[i] = s.SanitizeString(v)
		}
		out[k] = cp
	}
	return out
}

// SanitizeMap deep-copies m, redacts secret fields, and masks PII values without mutating m.
func (s *Sanitizer) SanitizeMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = s.sanitizeField(k, v)
	}
	return out
}

func (s *Sanitizer) sanitizeField(key string, val any) any {
	lowerKey := strings.ToLower(strings.TrimSpace(key))
	if s.isSecretKey(lowerKey) {
		return RedactedPlaceholder
	}
	switch typed := val.(type) {
	case string:
		if s.matchesAny(lowerKey, s.idCardKeyTerms) {
			return maskIDCard(typed)
		}
		if s.matchesAny(lowerKey, s.phoneKeyTerms) {
			return maskPhone(typed)
		}
		if s.matchesAny(lowerKey, s.emailKeyTerms) {
			return maskEmail(typed)
		}
		return s.SanitizeString(typed)
	case map[string]any:
		return s.SanitizeMap(typed)
	case map[string]string:
		out := make(map[string]string, len(typed))
		for k, v := range typed {
			out[k] = s.sanitizeField(k, v).(string)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i, elem := range typed {
			out[i] = s.SanitizeMap(elem)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = s.sanitizeField(key, elem)
		}
		return out
	case []string:
		out := make([]string, len(typed))
		for i, elem := range typed {
			out[i] = s.sanitizeField(key, elem).(string)
		}
		return out
	default:
		return val
	}
}

// SanitizeString scrubs inline credentials/headers and masks embedded PII values in raw text.
func (s *Sanitizer) SanitizeString(raw string) string {
	if raw == "" {
		return ""
	}
	out := raw
	out = bearerTokenRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = authHeaderValRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = hubSigRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = cookieHeaderRe.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = cnIDCardRe.ReplaceAllStringFunc(out, maskIDCard)
	out = cnPhoneRe.ReplaceAllString(out, "${1}****${2}")
	out = emailRe.ReplaceAllString(out, "${1}***${2}")
	return out
}

// SanitizeError returns a sanitized error message safe for logging and audit storage.
func (s *Sanitizer) SanitizeError(err error) string {
	if err == nil {
		return ""
	}
	return s.SanitizeString(err.Error())
}

func (s *Sanitizer) isSecretKey(lowerKey string) bool {
	return s.matchesAny(lowerKey, s.secretKeyTerms)
}

func (s *Sanitizer) matchesAny(lowerKey string, terms []string) bool {
	for _, t := range terms {
		if strings.Contains(lowerKey, t) {
			return true
		}
	}
	return false
}

func maskPhone(v string) string {
	trimmed := strings.TrimSpace(v)
	if len(trimmed) >= 7 {
		return trimmed[:3] + "****" + trimmed[len(trimmed)-4:]
	}
	return RedactedPlaceholder
}

func maskIDCard(v string) string {
	trimmed := strings.TrimSpace(v)
	if len(trimmed) >= 10 {
		return trimmed[:6] + "********" + trimmed[len(trimmed)-4:]
	}
	return RedactedPlaceholder
}

func maskEmail(v string) string {
	trimmed := strings.TrimSpace(v)
	at := strings.IndexByte(trimmed, '@')
	if at > 0 {
		return trimmed[:1] + "***" + trimmed[at:]
	}
	return RedactedPlaceholder
}

// SanitizingSlogHandler wraps any slog.Handler so all logged messages and attributes pass through Sanitizer.
type SanitizingSlogHandler struct {
	base      slog.Handler
	sanitizer *Sanitizer
}

// NewSanitizingSlogHandler wraps base with automatic secret redaction and PII masking.
func NewSanitizingSlogHandler(base slog.Handler, sanitizer *Sanitizer) slog.Handler {
	if sanitizer == nil {
		sanitizer = NewSanitizer()
	}
	return &SanitizingSlogHandler{base: base, sanitizer: sanitizer}
}

func (h *SanitizingSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.base.Enabled(ctx, level)
}

func (h *SanitizingSlogHandler) Handle(ctx context.Context, rec slog.Record) error {
	cleanRec := slog.NewRecord(rec.Time, rec.Level, h.sanitizer.SanitizeString(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		cleanRec.AddAttrs(h.sanitizeAttr(a))
		return true
	})
	return h.base.Handle(ctx, cleanRec)
}

func (h *SanitizingSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = h.sanitizeAttr(a)
	}
	return &SanitizingSlogHandler{base: h.base.WithAttrs(clean), sanitizer: h.sanitizer}
}

func (h *SanitizingSlogHandler) WithGroup(name string) slog.Handler {
	return &SanitizingSlogHandler{base: h.base.WithGroup(name), sanitizer: h.sanitizer}
}

func (h *SanitizingSlogHandler) sanitizeAttr(a slog.Attr) slog.Attr {
	lowerKey := strings.ToLower(a.Key)
	if h.sanitizer.isSecretKey(lowerKey) {
		return slog.String(a.Key, RedactedPlaceholder)
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.sanitizer.sanitizeField(a.Key, a.Value.String()).(string))
	case slog.KindGroup:
		groupAttrs := a.Value.Group()
		clean := make([]any, len(groupAttrs))
		for i, ga := range groupAttrs {
			clean[i] = h.sanitizeAttr(ga)
		}
		return slog.Group(a.Key, clean...)
	case slog.KindAny:
		if m, ok := a.Value.Any().(map[string]any); ok {
			return slog.Any(a.Key, h.sanitizer.SanitizeMap(m))
		}
		if err, ok := a.Value.Any().(error); ok {
			return slog.String(a.Key, h.sanitizer.SanitizeError(err))
		}
	}
	return a
}
