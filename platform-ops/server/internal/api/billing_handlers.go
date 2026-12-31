package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
)

func (s *Server) registerBillingRoutes() {
	if s.billing == nil {
		return
	}
	// Vendor Ops commercial billing management routes
	s.mux.HandleFunc("GET /platform/v1/billing/profit-summary", s.requireVendor(s.handleOpsProfitSummary, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("GET /platform/v1/billing/retail-pricing", s.requireVendor(s.handleOpsListRetailPricing, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("PUT /platform/v1/billing/retail-pricing", s.requireVendor(s.handleOpsUpsertRetailPricing, RoleVendorSuperAdmin, RoleVendorBilling))
	s.mux.HandleFunc("GET /platform/v1/billing/packages", s.requireVendor(s.handleOpsListPackages, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/billing/packages", s.requireVendor(s.handleOpsUpsertPackage, RoleVendorSuperAdmin, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/billing/tenants/{id}/grant", s.requireVendor(s.handleOpsGrantTenant, RoleVendorSuperAdmin, RoleVendorBilling, RoleVendorOps))
	s.mux.HandleFunc("POST /platform/v1/billing/tenants/{id}/adjust", s.requireVendor(s.handleOpsAdjustTenant, RoleVendorSuperAdmin, RoleVendorBilling))
	s.mux.HandleFunc("PUT /platform/v1/billing/tenants/{id}/account", s.requireVendor(s.handleOpsUpdateTenantAccount, RoleVendorSuperAdmin, RoleVendorBilling, RoleVendorOps))
	s.mux.HandleFunc("GET /platform/v1/billing/tenants/{id}/ledger", s.requireVendor(s.handleOpsTenantLedger, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("GET /platform/v1/billing/orders", s.requireVendor(s.handleOpsListOrders, RoleVendorSuperAdmin, RoleVendorOps, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/billing/orders/{order_id}/approve", s.requireVendor(s.handleOpsApproveOrder, RoleVendorSuperAdmin, RoleVendorBilling))
	s.mux.HandleFunc("POST /platform/v1/billing/orders/{order_id}/reject", s.requireVendor(s.handleOpsRejectOrder, RoleVendorSuperAdmin, RoleVendorBilling))

	// Internal Hub -> Ops HMAC-authenticated billing proxy routes
	s.registerInternalBillingRoutes()
}

func writeBillingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, billing.ErrInvalidInput):
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, billing.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	case errors.Is(err, billing.ErrInvalidState):
		writeJSONError(w, http.StatusConflict, "INVALID_STATE", err.Error())
	case errors.Is(err, billing.ErrInsufficientBalance):
		writeJSONError(w, http.StatusPaymentRequired, "INSUFFICIENT_BALANCE", err.Error())
	case errors.Is(err, billing.ErrActorQuotaExceeded):
		writeJSONError(w, http.StatusTooManyRequests, "ACTOR_QUOTA_EXCEEDED", err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, "BILLING_ERROR", err.Error())
	}
}

type opsProfitRowDTO struct {
	billing.OpsTenantProfitRow
	TenantName string `json:"tenant_name"`
	KeyMode    string `json:"key_mode"`
	Plan       string `json:"plan"`
}

func (s *Server) handleOpsProfitSummary(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	days := parsePositiveInt(r.URL.Query().Get("days"), 30, 365)
	tenants, err := s.tenants.ListTenants(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "STORE_ERROR", err.Error())
		return
	}
	tenantIDs := make([]string, 0, len(tenants))
	metaByID := make(map[string]struct{ Name, KeyMode, Plan string }, len(tenants))
	for _, t := range tenants {
		tenantIDs = append(tenantIDs, t.ID)
		metaByID[t.ID] = struct{ Name, KeyMode, Plan string }{t.Name, t.KeyMode, t.Plan}
	}
	rows, err := s.billing.GetOpsProfitSummary(r.Context(), tenantIDs, days)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	out := make([]opsProfitRowDTO, 0, len(rows))
	var totalCost, totalRev, totalProfit, totalAvail int64
	for _, row := range rows {
		m := metaByID[row.TenantID]
		name := m.Name
		if name == "" {
			name = row.TenantID
		}
		out = append(out, opsProfitRowDTO{
			OpsTenantProfitRow: row,
			TenantName:         name,
			KeyMode:            m.KeyMode,
			Plan:               m.Plan,
		})
		totalCost += row.CostCNYMicros
		totalRev += row.RetailRevenueMicros
		totalProfit += row.GrossProfitMicros
		totalAvail += row.TotalAvailableMicros
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"days":                  days,
		"total_cost_cny_micros": totalCost,
		"total_revenue_micros":  totalRev,
		"total_profit_micros":   totalProfit,
		"total_balance_micros":  totalAvail,
		"tenants":               out,
	})
}

func (s *Server) handleOpsListRetailPricing(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	rules, err := s.billing.Repo().ListRetailPricingRules(r.Context())
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) handleOpsUpsertRetailPricing(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var body billing.RetailPricingRule
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	body.SceneCode = strings.TrimSpace(body.SceneCode)
	if body.SceneCode == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "scene_code is required")
		return
	}
	if body.BillingUnit == "" {
		body.BillingUnit = "token"
	}
	if body.MarkupBps <= 0 {
		body.MarkupBps = 13000
	}
	if body.Title == "" {
		body.Title = body.SceneCode
	}
	body.UpdatedBy = p.Actor
	body.UpdatedAt = s.now().UTC()
	if err := s.billing.Repo().UpsertRetailPricingRule(r.Context(), body); err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.retail_pricing.upsert", "retail_pricing", body.SceneCode,
		fmt.Sprintf("Updated retail pricing for scene %s (in=%d, out=%d, markup_bps=%d)", body.SceneCode, body.InputMicrosPer1M, body.OutputMicrosPer1M, body.MarkupBps), nil)
	writeJSON(w, http.StatusOK, map[string]any{"rule": body})
}

func (s *Server) handleOpsListPackages(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	activeOnly := strings.EqualFold(r.URL.Query().Get("active_only"), "true")
	pkgs, err := s.billing.Repo().ListPackages(r.Context(), activeOnly)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": pkgs})
}

func (s *Server) handleOpsUpsertPackage(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var body billing.BillingPackage
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	body.Code = strings.TrimSpace(body.Code)
	body.Title = strings.TrimSpace(body.Title)
	if body.Code == "" || body.Title == "" || body.PriceFen <= 0 || body.GrantMicros <= 0 {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "code, title, positive price_fen and grant_micros are required")
		return
	}
	if strings.TrimSpace(body.ID) == "" {
		body.ID, _ = crypto.GeneratePrefixedToken("pkg_", 6)
	}
	if body.Status == "" {
		body.Status = "active"
	}
	body.UpdatedAt = s.now().UTC()
	if err := s.billing.Repo().UpsertPackage(r.Context(), body); err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.package.upsert", "billing_package", body.ID,
		fmt.Sprintf("Upserted SKU package %s (%s, price_fen=%d)", body.Title, body.Code, body.PriceFen), nil)
	writeJSON(w, http.StatusOK, map[string]any{"package": body})
}

func (s *Server) handleOpsGrantTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		AmountMicros int64  `json:"amount_micros"`
		ValidDays    int    `json:"valid_days"`
		Reason       string `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	grant, entry, err := s.billing.GrantManualCredits(r.Context(), tenantID, body.AmountMicros, body.ValidDays, p.Actor, body.Reason)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.grant.manual", "tenant", tenantID,
		fmt.Sprintf("Granted %d micros to %s (%d days): %s", body.AmountMicros, tenantID, body.ValidDays, body.Reason),
		map[string]string{"grant_id": grant.ID, "ledger_id": entry.ID})
	writeJSON(w, http.StatusCreated, map[string]any{"grant": grant, "ledger_entry": entry})
}

func (s *Server) handleOpsAdjustTenant(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		EntryType   string `json:"entry_type"`
		DeltaMicros int64  `json:"delta_micros"`
		RefLedgerID string `json:"ref_ledger_id"`
		Reason      string `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if body.EntryType == "" {
		body.EntryType = billing.LedgerTypeAdjustment
	}
	entry, err := s.billing.AdjustTenantBalance(r.Context(), tenantID, body.EntryType, body.DeltaMicros, body.RefLedgerID, p.Actor, body.Reason)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.ledger.adjust", "tenant", tenantID,
		fmt.Sprintf("Ledger %s %+d micros for %s: %s", body.EntryType, body.DeltaMicros, tenantID, body.Reason),
		map[string]string{"ledger_id": entry.ID, "ref_ledger_id": body.RefLedgerID})
	writeJSON(w, http.StatusCreated, map[string]any{"ledger_entry": entry})
}

func (s *Server) handleOpsUpdateTenantAccount(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		BillingMode           string `json:"billing_mode"`
		CreditLimitMicros     *int64 `json:"credit_limit_micros"`
		CreditExpiresAt       string `json:"credit_expires_at"`
		DailyAlertMicros      *int64 `json:"daily_alert_micros"`
		ActorDailyLimitMicros *int64 `json:"actor_daily_limit_micros"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	creditLimit := int64(-1)
	if body.CreditLimitMicros != nil {
		creditLimit = *body.CreditLimitMicros
	}
	dailyAlert := int64(-1)
	if body.DailyAlertMicros != nil {
		dailyAlert = *body.DailyAlertMicros
	}
	actorLimit := int64(-1)
	if body.ActorDailyLimitMicros != nil {
		actorLimit = *body.ActorDailyLimitMicros
	}
	var exp *time.Time
	if strings.TrimSpace(body.CreditExpiresAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(body.CreditExpiresAt))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "credit_expires_at must be RFC3339")
			return
		}
		exp = &parsed
	}
	acc, err := s.billing.UpdateTenantAccountControl(r.Context(), tenantID, body.BillingMode, creditLimit, exp, dailyAlert, actorLimit)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.account.update", "tenant", tenantID,
		fmt.Sprintf("Updated billing account %s (mode=%s, credit_limit=%d)", tenantID, acc.BillingMode, acc.CreditLimitMicros), nil)
	writeJSON(w, http.StatusOK, map[string]any{"account": acc})
}

func (s *Server) handleOpsTenantLedger(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	tenantID := strings.TrimSpace(r.PathValue("id"))
	limit := parsePositiveInt(r.URL.Query().Get("limit"), 100, 500)
	summary, err := s.billing.GetTenantBalanceSummary(r.Context(), tenantID)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	entries, err := s.billing.Repo().ListLedgerEntries(r.Context(), tenantID, limit)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": summary,
		"entries": entries,
	})
}

func (s *Server) handleOpsListOrders(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	tenantID := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	orders, err := s.billing.Repo().ListOrders(r.Context(), tenantID, status)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
}

func (s *Server) handleOpsApproveOrder(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	orderID := strings.TrimSpace(r.PathValue("order_id"))
	ord, err := s.billing.ApproveOrder(r.Context(), orderID, p.Actor)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.order.approve", "billing_order", orderID,
		fmt.Sprintf("Approved corporate order %s for tenant %s (grant=%d, bonus=%d)", orderID, ord.TenantID, ord.GrantMicros, ord.BonusMicros),
		map[string]string{"tenant_id": ord.TenantID, "package_id": ord.PackageID})
	writeJSON(w, http.StatusOK, map[string]any{"order": ord})
}

func (s *Server) handleOpsRejectOrder(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	orderID := strings.TrimSpace(r.PathValue("order_id"))
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	ord, err := s.billing.RejectOrder(r.Context(), orderID, p.Actor, body.Reason)
	if err != nil {
		writeBillingError(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "billing.order.reject", "billing_order", orderID,
		fmt.Sprintf("Rejected corporate order %s for tenant %s: %s", orderID, ord.TenantID, body.Reason),
		map[string]string{"tenant_id": ord.TenantID})
	writeJSON(w, http.StatusOK, map[string]any{"order": ord})
}

func parsePositiveInt(raw string, fallback, maxVal int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return fallback
	}
	if n > maxVal {
		return maxVal
	}
	return n
}
