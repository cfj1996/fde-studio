package control

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	opsHeaderTimestamp = "X-Hub-Timestamp"
	opsHeaderNonce     = "X-Hub-Nonce"
	opsHeaderTenantID  = "X-Hub-Tenant-ID"
	opsHeaderSignature = "X-Hub-Signature"
	opsHeaderActor     = "X-Hub-Actor"
)

func (a *API) registerBillingRoutes() {
	a.mux.HandleFunc("GET /control/v1/billing/overview", a.requireRole(a.handleBillingOverview, RolePlatformAdmin, RoleOperator, RoleAuditor, RolePackSubmitter))
	a.mux.HandleFunc("GET /control/v1/billing/usage", a.requireRole(a.handleBillingUsage, RolePlatformAdmin, RoleOperator, RoleAuditor))
	a.mux.HandleFunc("GET /control/v1/billing/packages", a.requireRole(a.handleBillingPackages, RolePlatformAdmin, RoleOperator, RoleAuditor))
	a.mux.HandleFunc("GET /control/v1/billing/orders", a.requireRole(a.handleBillingListOrders, RolePlatformAdmin, RoleOperator, RoleAuditor))
	a.mux.HandleFunc("POST /control/v1/billing/orders", a.requireRole(a.handleBillingCreateOrder, RolePlatformAdmin, RoleOperator))
	a.mux.HandleFunc("GET /control/v1/billing/ledger", a.requireRole(a.handleBillingLedger, RolePlatformAdmin, RoleOperator, RoleAuditor))
	a.mux.HandleFunc("PUT /control/v1/billing/controls", a.requireRole(a.handleBillingControls, RolePlatformAdmin))
}

func (a *API) handleBillingOverview(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	a.proxyOpsBilling(w, r, admin, http.MethodGet, "/internal/v1/billing/overview", "", nil)
}

func (a *API) handleBillingUsage(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	q := ""
	if days := strings.TrimSpace(r.URL.Query().Get("days")); days != "" {
		q = "days=" + url.QueryEscape(days)
	}
	a.proxyOpsBilling(w, r, admin, http.MethodGet, "/internal/v1/billing/usage", q, nil)
}

func (a *API) handleBillingPackages(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	a.proxyOpsBilling(w, r, admin, http.MethodGet, "/internal/v1/billing/packages", "", nil)
}

func (a *API) handleBillingListOrders(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	q := ""
	if status := strings.TrimSpace(r.URL.Query().Get("status")); status != "" {
		q = "status=" + url.QueryEscape(status)
	}
	a.proxyOpsBilling(w, r, admin, http.MethodGet, "/internal/v1/billing/orders", q, nil)
}

func (a *API) handleBillingCreateOrder(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	body, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	a.proxyOpsBilling(w, r, admin, http.MethodPost, "/internal/v1/billing/orders", "", body)
}

func (a *API) handleBillingLedger(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	q := ""
	if limit := strings.TrimSpace(r.URL.Query().Get("limit")); limit != "" {
		q = "limit=" + url.QueryEscape(limit)
	}
	a.proxyOpsBilling(w, r, admin, http.MethodGet, "/internal/v1/billing/ledger", q, nil)
}

func (a *API) handleBillingControls(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal) {
	body, err := readLimitedBody(r)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "INVALID_BODY", err.Error())
		return
	}
	a.proxyOpsBilling(w, r, admin, http.MethodPut, "/internal/v1/billing/controls", "", body)
}

func (a *API) resolveOpsBillingBaseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(a.cfg.OpsInternalURL), "/"); u != "" {
		return u
	}
	gw := strings.TrimRight(strings.TrimSpace(a.cfg.LLMGatewayURL), "/")
	if gw == "" {
		return ""
	}
	if strings.HasSuffix(gw, "/ops/api") {
		return gw
	}
	// If LLMGatewayURL points at the unified reverse proxy (no explicit port on http://127.0.0.1), route via /ops/api.
	if parsed, err := url.Parse(gw); err == nil && parsed.Port() == "" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost") {
		return gw + "/ops/api"
	}
	return gw
}

func computeOpsHMAC(secret, ts, nonce, method, path, tenantID string, body []byte) string {
	bodyHash := sha256.Sum256(body)
	canonical := ts + "." + nonce + "." + strings.ToUpper(method) + "." + path + "." + tenantID + "." + hex.EncodeToString(bodyHash[:])
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

func newBillingNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *API) proxyOpsBilling(w http.ResponseWriter, r *http.Request, admin *AdminPrincipal, method, internalPath, rawQuery string, body []byte) {
	baseURL := a.resolveOpsBillingBaseURL()
	secret := strings.TrimSpace(a.cfg.OpsHubSharedSecret)
	if baseURL == "" || secret == "" {
		writeErrorJSON(w, http.StatusServiceUnavailable, "BILLING_PROXY_UNCONFIGURED", "Ops billing proxy URL or shared secret is not configured")
		return
	}

	targetURL := baseURL + internalPath
	if rawQuery != "" {
		targetURL += "?" + rawQuery
	}
	upReq, err := http.NewRequestWithContext(r.Context(), method, targetURL, bytes.NewReader(body))
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "PROXY_BUILD_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}

	tenantID := normalizeTenantID(admin.TenantID)
	ts := strconv.FormatInt(a.cfg.Now().UTC().Unix(), 10)
	nonce := newBillingNonce()
	sig := computeOpsHMAC(secret, ts, nonce, method, internalPath, tenantID, body)
	actor := strings.TrimSpace(admin.DisplayName)
	if actor == "" {
		actor = admin.UserID
	}

	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set(opsHeaderTimestamp, ts)
	upReq.Header.Set(opsHeaderNonce, nonce)
	upReq.Header.Set(opsHeaderTenantID, tenantID)
	upReq.Header.Set(opsHeaderSignature, sig)
	upReq.Header.Set(opsHeaderActor, actor)

	client := a.cfg.LLMHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(upReq)
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, "OPS_BILLING_UNREACHABLE", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxControlBodyBytes))
	if err != nil {
		writeErrorJSON(w, http.StatusBadGateway, "OPS_BILLING_READ_ERROR", a.cfg.Sanitizer.SanitizeError(err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}
