package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const (
	hubHeaderTimestamp = "X-Hub-Timestamp"
	hubHeaderNonce     = "X-Hub-Nonce"
	hubHeaderTenantID  = "X-Hub-Tenant-ID"
	hubHeaderSignature = "X-Hub-Signature"
	hubHeaderActor     = "X-Hub-Actor"

	hubHMACMaxSkewSec int64 = 300
)

// ComputeHubBillingSignature computes the canonical HMAC-SHA256 signature for Hub <-> Ops internal billing calls.
func ComputeHubBillingSignature(secret, ts, nonce, method, path, tenantID string, body []byte) string {
	bodyHash := sha256.Sum256(body)
	canonical := ts + "." + nonce + "." + strings.ToUpper(method) + "." + path + "." + tenantID + "." + hex.EncodeToString(bodyHash[:])
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) registerInternalBillingRoutes() {
	s.mux.HandleFunc("GET /internal/v1/billing/overview", s.requireHubHMAC(s.handleInternalBillingOverview))
	s.mux.HandleFunc("GET /internal/v1/billing/usage", s.requireHubHMAC(s.handleInternalBillingUsage))
	s.mux.HandleFunc("GET /internal/v1/billing/packages", s.requireHubHMAC(s.handleInternalBillingPackages))
	s.mux.HandleFunc("GET /internal/v1/billing/orders", s.requireHubHMAC(s.handleInternalBillingListOrders))
	s.mux.HandleFunc("POST /internal/v1/billing/orders", s.requireHubHMAC(s.handleInternalBillingCreateOrder))
	s.mux.HandleFunc("GET /internal/v1/billing/ledger", s.requireHubHMAC(s.handleInternalBillingLedger))
	s.mux.HandleFunc("PUT /internal/v1/billing/controls", s.requireHubHMAC(s.handleInternalBillingControls))
}

func (s *Server) requireHubHMAC(next func(http.ResponseWriter, *http.Request, string, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(s.opsHubSharedSecret) == "" {
			writeJSONError(w, http.StatusServiceUnavailable, "INTERNAL_AUTH_UNCONFIGURED", "OPS_HUB_SHARED_SECRET is not configured")
			return
		}
		tsStr := strings.TrimSpace(r.Header.Get(hubHeaderTimestamp))
		nonce := strings.TrimSpace(r.Header.Get(hubHeaderNonce))
		tenantID := strings.TrimSpace(r.Header.Get(hubHeaderTenantID))
		sig := strings.TrimSpace(r.Header.Get(hubHeaderSignature))
		if tsStr == "" || nonce == "" || tenantID == "" || sig == "" {
			writeJSONError(w, http.StatusUnauthorized, "MISSING_HMAC_HEADERS", "missing required Hub HMAC headers")
			return
		}
		ts, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, "INVALID_TIMESTAMP", "invalid X-Hub-Timestamp")
			return
		}
		nowSec := s.now().UTC().Unix()
		if diff := nowSec - ts; diff > hubHMACMaxSkewSec || diff < -hubHMACMaxSkewSec {
			writeJSONError(w, http.StatusUnauthorized, "TIMESTAMP_EXPIRED", "request timestamp outside ±300s window")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxAPIBodyBytes+1))
		if err != nil || len(body) > maxAPIBodyBytes {
			writeJSONError(w, http.StatusBadRequest, "INVALID_BODY", "unable to read request body")
			return
		}
		expected := ComputeHubBillingSignature(s.opsHubSharedSecret, tsStr, nonce, r.Method, r.URL.Path, tenantID, body)
		if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
			writeJSONError(w, http.StatusUnauthorized, "INVALID_SIGNATURE", "HMAC signature mismatch")
			return
		}
		if !s.claimHMACNonce(nonce, nowSec) {
			writeJSONError(w, http.StatusUnauthorized, "NONCE_REPLAYED", "request nonce already used")
			return
		}
		if r.URL.Path != "/internal/v1/billing/packages" {
			if _, err := s.store.GetTenant(r.Context(), tenantID); err != nil {
				writeJSONError(w, http.StatusNotFound, "TENANT_NOT_FOUND", "tenant is not registered in platform-ops")
				return
			}
		}
		next(w, r, tenantID, body)
	}
}

func (s *Server) claimHMACNonce(nonce string, nowSec int64) bool {
	s.hmacNonceMu.Lock()
	defer s.hmacNonceMu.Unlock()
	if s.hmacNonces == nil {
		s.hmacNonces = make(map[string]int64)
	}
	cutoff := nowSec - (hubHMACMaxSkewSec * 2)
	for k, seenAt := range s.hmacNonces {
		if seenAt < cutoff {
			delete(s.hmacNonces, k)
		}
	}
	if _, exists := s.hmacNonces[nonce]; exists {
		return false
	}
	s.hmacNonces[nonce] = nowSec
	return true
}

func (s *Server) handleInternalBillingOverview(w http.ResponseWriter, r *http.Request, tenantID string, _ []byte) {
	summary, err := s.billing.GetTenantBalanceSummary(r.Context(), tenantID)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	keyMode := "platform_managed"
	if t, err := s.store.GetTenant(r.Context(), tenantID); err == nil && t.KeyMode != "" {
		keyMode = t.KeyMode
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary":  summary,
		"key_mode": keyMode,
	})
}

func (s *Server) handleInternalBillingUsage(w http.ResponseWriter, r *http.Request, tenantID string, _ []byte) {
	days := parsePositiveInt(r.URL.Query().Get("days"), 30, 90)
	analytics, err := s.billing.GetTenantUsageAnalytics(r.Context(), tenantID, days)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, analytics)
}

func (s *Server) handleInternalBillingPackages(w http.ResponseWriter, r *http.Request, _ string, _ []byte) {
	pkgs, err := s.billing.Repo().ListPackages(r.Context(), true)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (s *Server) handleInternalBillingListOrders(w http.ResponseWriter, r *http.Request, tenantID string, _ []byte) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	orders, err := s.billing.Repo().ListOrders(r.Context(), tenantID, status)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
}

func (s *Server) handleInternalBillingCreateOrder(w http.ResponseWriter, r *http.Request, tenantID string, body []byte) {
	var req struct {
		PackageID       string `json:"package_id"`
		TransferVoucher string `json:"transfer_voucher"`
		TransferNote    string `json:"transfer_note"`
		InvoiceTitle    string `json:"invoice_title"`
		IdempotencyKey  string `json:"idempotency_key"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", "invalid JSON body")
		return
	}
	actor := strings.TrimSpace(r.Header.Get(hubHeaderActor))
	if actor == "" {
		actor = "hub-admin"
	}
	ord, err := s.billing.CreateCorporateOrder(
		r.Context(), tenantID, req.PackageID, req.TransferVoucher, req.TransferNote, req.InvoiceTitle, actor, req.IdempotencyKey,
	)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"order": ord})
}

func (s *Server) handleInternalBillingLedger(w http.ResponseWriter, r *http.Request, tenantID string, _ []byte) {
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 100, 300)
	entries, err := s.billing.Repo().ListLedgerEntries(r.Context(), tenantID, limit)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleInternalBillingControls(w http.ResponseWriter, r *http.Request, tenantID string, body []byte) {
	var req struct {
		DailyAlertMicros      *int64 `json:"daily_alert_micros"`
		ActorDailyLimitMicros *int64 `json:"actor_daily_limit_micros"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", "invalid JSON body")
		return
	}
	dailyAlert := int64(-1)
	if req.DailyAlertMicros != nil {
		dailyAlert = *req.DailyAlertMicros
	}
	actorLimit := int64(-1)
	if req.ActorDailyLimitMicros != nil {
		actorLimit = *req.ActorDailyLimitMicros
	}
	// Customer self-service can ONLY configure alert & per-actor daily caps; never credit_limit or billing_mode.
	acc, err := s.billing.UpdateTenantAccountControl(r.Context(), tenantID, "", -1, nil, dailyAlert, actorLimit)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": acc})
}
