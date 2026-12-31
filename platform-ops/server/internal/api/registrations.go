package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/tenant"
)

func (s *Server) writeRegistrationErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, tenant.ErrInvalidInput):
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", err.Error())
	case errors.Is(err, tenant.ErrRegistrationInvalid):
		writeJSONError(w, http.StatusUnauthorized, "REGISTRATION_INVALID", err.Error())
	case errors.Is(err, tenant.ErrRegistrationState):
		writeJSONError(w, http.StatusConflict, "INVALID_STATE", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "NOT_FOUND", err.Error())
	default:
		writeServiceError(w, err)
	}
}

func (s *Server) handlePublicCreateRegistration(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CompanyName string `json:"company_name"`
		Email       string `json:"email"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	res, err := s.tenants.CreateRegistration(r.Context(), tenant.CreateRegistrationInput{
		CompanyName: body.CompanyName,
		Email:       body.Email,
		Source:      store.RegistrationSourceSelfService,
		TTL:         72 * time.Hour,
	})
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handlePublicInspectRegistration(w http.ResponseWriter, r *http.Request) {
	regID := strings.TrimSpace(r.URL.Query().Get("reg_id"))
	rawToken := strings.TrimSpace(r.URL.Query().Get("token"))
	if regID == "" || rawToken == "" {
		writeJSONError(w, http.StatusBadRequest, "INVALID_INPUT", "reg_id and token are required")
		return
	}
	preview, err := s.tenants.InspectRegistration(r.Context(), regID, rawToken)
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handlePublicCompleteRegistration(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RegID       string `json:"reg_id"`
		Token       string `json:"token"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	reg, err := s.tenants.CompleteRegistration(r.Context(), body.RegID, body.Token, body.DisplayName, body.Password)
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registration": reg})
}

func (s *Server) handleListRegistrations(w http.ResponseWriter, r *http.Request, _ VendorPrincipal) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	list, err := s.tenants.ListRegistrations(r.Context(), status)
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"registrations": list})
}

func (s *Server) handleOpsCreateRegistration(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	var body struct {
		CompanyName string `json:"company_name"`
		Email       string `json:"email"`
		TTLHours    int    `json:"ttl_hours"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	ttl := 72 * time.Hour
	if body.TTLHours > 0 {
		ttl = time.Duration(body.TTLHours) * time.Hour
	}
	res, err := s.tenants.CreateRegistration(r.Context(), tenant.CreateRegistrationInput{
		CompanyName: body.CompanyName,
		Email:       body.Email,
		Source:      store.RegistrationSourceOpsAssisted,
		TTL:         ttl,
	})
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "registration.create", "registration", res.Registration.RegID,
		fmt.Sprintf("Created registration link for %s (%s)", res.Registration.CompanyName, res.Registration.Email),
		map[string]string{"source": res.Registration.Source})
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleResendRegistration(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	regID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		TTLHours int `json:"ttl_hours"`
	}
	_ = decodeOptionalJSON(r, &body)
	ttl := 72 * time.Hour
	if body.TTLHours > 0 {
		ttl = time.Duration(body.TTLHours) * time.Hour
	}
	res, err := s.tenants.ResendRegistration(r.Context(), regID, ttl)
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "registration.resend", "registration", regID,
		fmt.Sprintf("Resent registration link for %s (%s)", res.Registration.CompanyName, res.Registration.Email), nil)
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleApproveRegistration(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	regID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Plan             string  `json:"plan"`
		SeatLimit        int     `json:"seat_limit"`
		KeyMode          string  `json:"key_mode"`
		DailyBudgetUSD   float64 `json:"daily_budget_usd"`
		MonthlyBudgetUSD float64 `json:"monthly_budget_usd"`
		DailyTokenLimit  int64   `json:"daily_token_limit"`
	}
	_ = decodeOptionalJSON(r, &body)
	res, err := s.tenants.ApproveRegistration(r.Context(), regID, p.Actor, tenant.ApproveRegistrationInput{
		Plan:             body.Plan,
		SeatLimit:        body.SeatLimit,
		KeyMode:          body.KeyMode,
		DailyBudgetUSD:   body.DailyBudgetUSD,
		MonthlyBudgetUSD: body.MonthlyBudgetUSD,
		DailyTokenLimit:  body.DailyTokenLimit,
	})
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	if s.billing != nil && !strings.EqualFold(res.Tenant.KeyMode, "byo_key") {
		_, _ = s.billing.EnsureOnboardingGift(r.Context(), res.Tenant.ID, p.Actor)
	}
	s.appendAudit(r.Context(), p, "registration.approve", "registration", regID,
		fmt.Sprintf("Approved %s -> tenant %s (%s)", res.Registration.CompanyName, res.Tenant.ID, res.Registration.Email),
		map[string]string{"tenant_id": res.Tenant.ID, "plan": res.Tenant.Plan})
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRejectRegistration(w http.ResponseWriter, r *http.Request, p VendorPrincipal) {
	regID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decodeOptionalJSON(r, &body)
	reg, err := s.tenants.RejectRegistration(r.Context(), regID, p.Actor, body.Reason)
	if err != nil {
		s.writeRegistrationErr(w, err)
		return
	}
	s.appendAudit(r.Context(), p, "registration.reject", "registration", regID,
		fmt.Sprintf("Rejected registration %s (%s): %s", reg.CompanyName, reg.Email, reg.RejectReason), nil)
	writeJSON(w, http.StatusOK, map[string]any{"registration": reg})
}
