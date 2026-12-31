package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/notify"
)

func TestAppNotifyScheduler_EvaluateTriggerAuthAndDeduplication(t *testing.T) {
	app, err := BuildApp(AppConfig{
		Env:           "dev",
		BaseURL:       "http://127.0.0.1:8090",
		AdminToken:    "admin-notify-token",
		OperatorToken: "operator-notify-token",
		AuditorToken:  "auditor-notify-token",
	})
	if err != nil {
		t.Fatalf("BuildApp: %v", err)
	}
	defer app.Close()

	if app.NotifyScheduler == nil {
		t.Fatalf("expected App.NotifyScheduler to be wired")
	}
	if app.NotifyTriggers == nil || app.NotifyDispatcher == nil {
		t.Fatalf("expected App.NotifyTriggers and App.NotifyDispatcher to be wired")
	}

	app.NotifyTriggers.RegisterTrigger(notify.TriggerSpec{
		ID:              "morning-low-stock",
		PackID:          "store-replenish",
		PackVersion:     "1.0.0",
		OperationID:     "store.replenish",
		Type:            "cron",
		Schedule:        "0 8 * * *",
		AlertCondition:  "data.stock < 10",
		Channel:         "wecom",
		CardTitleExpr:   `"Low Stock: " + data.sku`,
		CardSummaryExpr: `"Stock=" + string(data.stock)`,
		Recipients:      []string{"mgr-01"},
	})

	const evalPath = "/api/v2/bizruntime/triggers/store-replenish/morning-low-stock/evaluate"
	validBody := `{"time_slot":"2026-12-31T08:00","payload":{"sku":"SKU-MILK-01","stock":3}}`

	// 1. Unauthenticated request must be rejected with 401.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, evalPath, bytes.NewBufferString(validBody))
	req.Header.Set("Content-Type", "application/json")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2. Auditor role (non-admin/non-operator) must be rejected with 403.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, evalPath, bytes.NewBufferString(validBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer auditor-notify-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for auditor role, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. Authenticated admin evaluation triggers card dispatch on first time_slot.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, evalPath, bytes.NewBufferString(validBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer admin-notify-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for authenticated evaluate, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		Triggered bool   `json:"triggered"`
		TimeSlot  string `json:"time_slot"`
		PackID    string `json:"pack_id"`
		TriggerID string `json:"trigger_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode evaluate response: %v", err)
	}
	if !resp.Triggered || resp.TimeSlot != "2026-12-31T08:00" {
		t.Fatalf("expected triggered=true time_slot=2026-12-31T08:00, got %+v", resp)
	}
	cards := app.NotifyDispatcher.Cards()
	if len(cards) != 1 || cards[0].Title != "Low Stock: SKU-MILK-01" || cards[0].Summary != "Stock=3" {
		t.Fatalf("unexpected dispatched cards: %+v", cards)
	}

	// 4. Duplicate time_slot with operator auth must be deduplicated (triggered: false).
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, evalPath, bytes.NewBufferString(validBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer operator-notify-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on duplicate time_slot, got %d (%s)", rec.Code, rec.Body.String())
	}
	resp = struct {
		Triggered bool   `json:"triggered"`
		TimeSlot  string `json:"time_slot"`
		PackID    string `json:"pack_id"`
		TriggerID string `json:"trigger_id"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode duplicate evaluate response: %v", err)
	}
	if resp.Triggered {
		t.Fatalf("expected triggered=false on duplicate time_slot, got %+v", resp)
	}
	if len(app.NotifyDispatcher.Cards()) != 1 {
		t.Fatalf("expected still 1 dispatched card after dedup, got %d", len(app.NotifyDispatcher.Cards()))
	}

	// 5. Missing time_slot -> 400; unknown trigger -> 404.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, evalPath, bytes.NewBufferString(`{"time_slot":"","payload":{}}`))
	req.Header.Set("Authorization", "Bearer admin-notify-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing time_slot, got %d (%s)", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v2/bizruntime/triggers/store-replenish/unknown/evaluate", bytes.NewBufferString(validBody))
	req.Header.Set("Authorization", "Bearer admin-notify-token")
	app.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown trigger, got %d (%s)", rec.Code, rec.Body.String())
	}
}
