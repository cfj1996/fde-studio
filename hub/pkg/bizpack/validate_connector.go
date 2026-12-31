package bizpack

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	connectorIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	headerTokenPattern = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+\-.^_` + "`" + `|~]+$`)
)

var smugglingHeaders = map[string]bool{
	"host":              true,
	"content-length":    true,
	"transfer-encoding": true,
	"connection":        true,
	"upgrade":           true,
	"cookie":            true,
	"te":                true,
	"trailer":           true,
}

func isTransportSmugglingHeader(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return smugglingHeaders[lower] || strings.HasPrefix(lower, "x-forwarded-")
}

func validateConnectorsAndAuthBindings(p *Pack, idx *packIndex, c *issueCollector) {
	if p.Manifest.Auth.AuthBinding != nil {
		validateAuthBinding(p.Manifest.Auth.AuthBinding, "manifest.auth.auth_binding", c)
	}
	for _, cid := range sortedMapKeys(p.Manifest.Connectors) {
		conn := p.Manifest.Connectors[cid]
		base := fmt.Sprintf("manifest.connectors[%s]", cid)
		if !connectorIDPattern.MatchString(cid) {
			c.addf(CodeInvalidID, base, "invalid connector id %q", cid)
		}
		checkOptRef(conn.HeadersProfile, base+".headers_profile", "headers_profile", idx.sharedHeaders, c)
		if conn.AuthBinding != nil {
			validateAuthBinding(conn.AuthBinding, base+".auth_binding", c)
		}
	}
	for i, req := range p.Requests {
		base := fmt.Sprintf("requests[%s]", elemKey(req.ID, i))
		if req.Connector != "" {
			if _, ok := p.Manifest.Connectors[req.Connector]; !ok {
				c.addf(CodeRefUnknown, base+".connector", "unknown connector %q", req.Connector)
			}
		}
		if req.AuthBinding != nil {
			validateAuthBinding(req.AuthBinding, base+".auth_binding", c)
		}
	}
}

func validateAuthBinding(ab *AuthBinding, path string, c *issueCollector) {
	src := strings.TrimSpace(ab.Source)
	if src != "user_oauth" && src != "tenant_secret" {
		c.addf(CodeInvalidAuthBinding, path+".source",
			"auth_binding.source must be 'user_oauth' or 'tenant_secret' (got %q)", ab.Source)
	}
	loc := strings.ToLower(strings.TrimSpace(ab.In))
	switch loc {
	case "header":
		name := strings.TrimSpace(ab.Name)
		if name == "" || !headerTokenPattern.MatchString(name) {
			c.addf(CodeInvalidAuthBinding, path+".name", "invalid header name %q in auth_binding", ab.Name)
		} else if isTransportSmugglingHeader(name) {
			c.addf(CodeInvalidAuthBinding, path+".name", "forbidden transport/cookie header %q in auth_binding", ab.Name)
		}
	case "query", "body":
		if strings.TrimSpace(ab.Name) == "" {
			c.addf(CodeInvalidAuthBinding, path+".name", "auth_binding.name is required when in=%s", loc)
		}
	case "path":
		c.add(CodeInvalidAuthBinding, path+".in",
			"carrying credentials in URL path_params is forbidden (metrics/access-log leakage)")
	default:
		c.addf(CodeInvalidAuthBinding, path+".in",
			"auth_binding.in must be 'header', 'query', or 'body' (got %q)", ab.In)
	}
	if strings.ContainsAny(ab.Prefix, "\r\n") {
		c.add(CodeInvalidAuthBinding, path+".prefix", "auth_binding.prefix must not contain CR/LF")
	}
}

// AuthBindingWarnings returns non-blocking security advisories (e.g. credentials in query string).
func AuthBindingWarnings(p *Pack) []Issue {
	if p == nil {
		return nil
	}
	var c issueCollector
	check := func(ab *AuthBinding, path string) {
		if ab != nil && strings.EqualFold(strings.TrimSpace(ab.In), "query") {
			c.add(CodeQuerySecretWarning, path+".in",
				"carrying credentials in query string risks proxy/access-log exposure; prefer in=header when upstream supports it")
		}
	}
	check(p.Manifest.Auth.AuthBinding, "manifest.auth.auth_binding")
	for _, cid := range sortedMapKeys(p.Manifest.Connectors) {
		check(p.Manifest.Connectors[cid].AuthBinding, fmt.Sprintf("manifest.connectors[%s].auth_binding", cid))
	}
	for i, req := range p.Requests {
		check(req.AuthBinding, fmt.Sprintf("requests[%s].auth_binding", elemKey(req.ID, i)))
	}
	return c.sorted()
}
