package bizpack

import "testing"

func TestValidateConnectorAndAuthBinding(t *testing.T) {
	t.Run("accepts connector auth_binding custom header and env/ctx across all 4 request locations", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Connectors = map[string]ConnectorDef{
			"kp_main": {
				BaseURLSlot: "kp_mall_api",
				Headers:     map[string]string{"X-Env-Shop": "env.shop_id"},
				AuthBinding: &AuthBinding{
					Source: "user_oauth",
					Key:    "token",
					In:     "header",
					Name:   "x-c3-token",
					Prefix: "",
				},
			},
		}
		p.Requests[0].Connector = "kp_main"
		p.Requests[0].Path = "/api/{ver}/auth/permission-keys"
		p.Requests[0].PathParams = map[string]string{"ver": "env.api_ver"}
		p.Requests[0].Query = map[string]string{"tenant": "env.tenant_code"}
		p.Requests[0].Headers = map[string]string{"X-Biz-Line": "ctx.biz_line"}
		p.Requests[0].Body = &RequestBody{Fields: map[string]string{"shopId": "env.shop_id"}}

		if issues := Validate(p); len(issues) > 0 {
			t.Fatalf("unexpected validation issues: %+v", issues)
		}
	})

	t.Run("rejects path auth_binding, smuggling header, invalid source, and secret.* in expressions", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Connectors = map[string]ConnectorDef{
			"bad_conn": {
				AuthBinding: &AuthBinding{
					Source: "static_magic",
					In:     "path",
					Name:   "token",
				},
			},
			"smuggle_conn": {
				AuthBinding: &AuthBinding{
					Source: "tenant_secret",
					In:     "header",
					Name:   "Host",
				},
			},
		}
		p.Requests[0].Connector = "unknown_conn"
		p.Requests[0].Headers = map[string]string{"X-Leak": "secret.token"}

		issues := Validate(p)
		requireIssue(t, issues, CodeInvalidAuthBinding, "manifest.connectors[bad_conn].auth_binding.source")
		requireIssue(t, issues, CodeInvalidAuthBinding, "manifest.connectors[bad_conn].auth_binding.in")
		requireIssue(t, issues, CodeInvalidAuthBinding, "manifest.connectors[smuggle_conn].auth_binding.name")
		requireIssue(t, issues, CodeRefUnknown, "requests[mall.auth.permission_keys].connector")
		requireIssue(t, issues, CodeExprInvalid, "requests[mall.auth.permission_keys].headers[X-Leak]")
	})

	t.Run("emits non-blocking warning when auth_binding uses in=query", func(t *testing.T) {
		p := mustLoadKpMall(t)
		p.Manifest.Auth.AuthBinding = &AuthBinding{
			Source: "tenant_secret",
			Key:    "api_key",
			In:     "query",
			Name:   "access_token",
		}
		if issues := Validate(p); len(issues) > 0 {
			t.Fatalf("expected no hard errors for in=query, got %+v", issues)
		}
		warnings := AuthBindingWarnings(p)
		requireIssue(t, warnings, CodeQuerySecretWarning, "manifest.auth.auth_binding.in")
	})
}
