package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type failingIntentAuditSink struct {
	err error
}

func (f failingIntentAuditSink) Record(_ context.Context, ev AuditEvent) error {
	if ev.Kind == AuditWriteIntent {
		return f.err
	}
	return nil
}

type recordingDriftReporter struct {
	mu      sync.Mutex
	reports []string
}

func (r *recordingDriftReporter) ReportDrift(_ context.Context, tenantID, packID, opID, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, tenantID+"/"+packID+"/"+opID+":"+reason)
}

func (r *recordingDriftReporter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reports)
}

func TestReadModifyWritePreservesOpaqueAndPrecheckBlocksStale(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "kp-u1", SessionID: "s1", PolicyEpoch: 1}
	perms := []string{"product:create", "price:set", "product:edit"}

	bigHTML := strings.Repeat("<section><p>富文本详情内容</p></section>", 1400) // ~50KB
	threeImages := []any{
		map[string]any{"url": "https://img.example.com/1.png", "is_cover": true, "sort": float64(1)},
		map[string]any{"url": "https://img.example.com/2.png", "is_cover": false, "sort": float64(2)},
		map[string]any{"url": "https://img.example.com/3.png", "is_cover": false, "sort": float64(3)},
	}

	makeBackend := func(wipeImages bool) (*httptest.Server, *atomic.Int32, *sync.Mutex, map[string]any, *map[string]any) {
		var mu sync.Mutex
		var saveHits atomic.Int32
		state := map[string]any{
			"prod_id":     "1001",
			"spu_cd":      "SPU-1001",
			"prod_nm":     "羊绒大衣",
			"sale_sts":    1,
			"min_prc":     19900,
			"cost_prc":    6000,
			"cat_id":      "cat-1",
			"img_list":    threeImages,
			"detail_html": bigHTML,
			"ver":         int64(3),
			"levelPrices": []any{
				map[string]any{"sku_id": "sku_1", "level": "normal", "price": "199.00"},
			},
		}
		var lastSaved map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/"):
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": state})
			case r.Method == http.MethodPost && r.URL.Path == "/admin/product/save":
				saveHits.Add(1)
				body, _ := io.ReadAll(r.Body)
				var payload map[string]any
				_ = json.Unmarshal(body, &payload)
				lastSaved = payload
				// Legacy backend overwrites full state from payload.
				next := deepCloneMap(payload)
				if wipeImages {
					next["img_list"] = []any{}
				}
				state = next
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "1001"}})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		return srv, &saveHits, &mu, state, &lastSaved
	}

	t.Run("preserves_50kb_detail_html_and_3_images_passes_readback", func(t *testing.T) {
		srv, saveHits, mu, _, lastSaved := makeBackend(false)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		audit := NewMemoryAuditSink()
		store := NewMemoryConfirmStore()
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           audit,
		}, store)
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}

		sess := &SessionContext{}
		sess.PushFocus(FocusItem{PackID: pack.Manifest.ID, ObjectID: "mall.product", Key: "1001", Display: "羊绒大衣", Fields: map[string]any{"id": "1001"}})

		draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		if err := exec.Drafts().PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "159.00"},
		}); err != nil {
			t.Fatalf("PatchDraft: %v", err)
		}
		confirmMsg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}

		report, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, confirmMsg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute: %v", err)
		}
		if report.Status != DraftCompleted || len(report.Steps) != 1 || report.Steps[0].Status != StepSucceeded || !report.Steps[0].ReadbackVerified {
			t.Fatalf("unexpected report: %+v", report)
		}
		if saveHits.Load() != 1 {
			t.Fatalf("saveHits = %d, want 1", saveHits.Load())
		}
		mu.Lock()
		saved := *lastSaved
		mu.Unlock()
		if saved["detail_html"] != bigHTML {
			t.Fatalf("50KB detail_html was NOT preserved verbatim on save")
		}
		if imgs, ok := saved["img_list"].([]any); !ok || len(imgs) != 3 {
			t.Fatalf("3 images were NOT preserved on save: %#v", saved["img_list"])
		}
		// Audit trail must have WRITE_INTENT, WRITE_RESULT, READBACK.
		events := audit.Events()
		if len(events) < 3 || events[0].Kind != AuditWriteIntent || events[1].Kind != AuditWriteResult || events[2].Kind != AuditReadback {
			t.Fatalf("unexpected audit events: %+v", events)
		}
	})

	t.Run("legacy_wipes_images_caught_by_preserve_assert_unknown_outcome", func(t *testing.T) {
		srv, _, _, _, _ := makeBackend(true)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		// Speed up readback retry backoff for unit tests.
		for i := range pack.Operations {
			if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
				pack.Operations[i].Readback.Retry.BackoffMS = []int{1, 1, 1}
			}
		}
		audit := NewMemoryAuditSink()
		store := NewMemoryConfirmStore()
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           audit,
		}, store)
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}

		sess := &SessionContext{}
		sess.PushFocus(FocusItem{PackID: pack.Manifest.ID, ObjectID: "mall.product", Key: "1001", Fields: map[string]any{"id": "1001"}})
		draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		_ = exec.Drafts().PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "159.00"},
		})
		confirmMsg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}

		report, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, confirmMsg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute returned unexpected fatal err (expected unknown report): %v", err)
		}
		if report.Status != DraftUnknown || report.Steps[0].Status != StepUnknownOutcome || report.Steps[0].ReadbackVerified {
			t.Fatalf("expected DraftUnknown / StepUnknownOutcome when images wiped, got %+v", report)
		}
	})

	t.Run("stale_version_blocked_by_precheck_with_zero_write_calls", func(t *testing.T) {
		srv, saveHits, mu, state, _ := makeBackend(false)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		audit := NewMemoryAuditSink()
		store := NewMemoryConfirmStore()
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           audit,
		}, store)
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}

		sess := &SessionContext{}
		sess.PushFocus(FocusItem{PackID: pack.Manifest.ID, ObjectID: "mall.product", Key: "1001", Fields: map[string]any{"id": "1001"}})
		draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		_ = exec.Drafts().PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "159.00"},
		})
		confirmMsg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}

		// Simulate concurrent modification by another operator between confirm and execute!
		mu.Lock()
		state["ver"] = int64(4)
		mu.Unlock()

		report, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, confirmMsg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute returned unexpected error: %v", err)
		}
		if saveHits.Load() != 0 {
			t.Fatalf("stale version MUST block write with 0 save calls, got %d", saveHits.Load())
		}
		if report.Status != DraftPartialFailed || report.Steps[0].Status != StepFailedDefinite || !strings.Contains(strings.ToLower(report.Steps[0].Error), "conflict") {
			t.Fatalf("expected conflict StepFailedDefinite, got %+v", report)
		}
	})

	t.Run("concurrent_price_drop_caught_by_fresh_rule_recheck_zero_writes", func(t *testing.T) {
		srv, saveHits, mu, state, _ := makeBackend(false)
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Operations {
			if pack.Operations[i].ID == "mall.product.set_level_price" {
				pack.Operations[i].Commit.OptimisticLock = nil
			}
		}
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           NewMemoryAuditSink(),
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}

		sess := &SessionContext{}
		sess.PushFocus(FocusItem{PackID: pack.Manifest.ID, ObjectID: "mall.product", Key: "1001", Fields: map[string]any{"id": "1001"}})
		draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{"mall.product.set_level_price"}, nil)
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		_ = exec.Drafts().PatchDraft(ctx, draft, draft.Revision, []DraftPatch{
			{SectionAspect: "level_price", Field: "items", CellKey: "sku_1:vip", Value: "159.00"},
		})
		confirmMsg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}

		// Concurrently drop upstream base price from 199.00 -> 100.00 (without optimistic_lock).
		mu.Lock()
		state["min_prc"] = 10000
		mu.Unlock()

		report, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, confirmMsg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute returned unexpected error: %v", err)
		}
		if saveHits.Load() != 0 {
			t.Fatalf("fresh rule recheck MUST block write with 0 save calls, got %d", saveHits.Load())
		}
		if report.Status != DraftPartialFailed || report.Steps[0].Status != StepFailedDefinite || !strings.Contains(report.Steps[0].Error, "r_not_exceed_base") {
			t.Fatalf("expected r_not_exceed_base StepFailedDefinite, got %+v", report)
		}
	})
}

func TestWriteIntentFailClosedAndUnknownOutcomeStops(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "kp-u1", SessionID: "s1", PolicyEpoch: 1}
	perms := []string{"product:create", "price:set"}

	t.Run("write_intent_audit_failure_hard_blocks_with_zero_writes", func(t *testing.T) {
		var saveHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			saveHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "new-1"}})
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           failingIntentAuditSink{err: errors.New("audit disk full")},
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}
		draft, err := exec.Drafts().OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, map[string]map[string]any{
			"basic": {"name": "新品", "category_id": "cat-1", "price": "199.00"},
		})
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}
		report, err := exec.ConfirmAndExecute(ctx, principal, nil, draft, msg.ConfirmToken, perms)
		if err == nil && (report == nil || report.Status == DraftCompleted) {
			t.Fatalf("expected audit WRITE_INTENT failure to block execution")
		}
		if saveHits.Load() != 0 {
			t.Fatalf("WRITE_INTENT failure MUST result in 0 write HTTP calls, got %d", saveHits.Load())
		}
	})

	t.Run("non_idempotent_timeout_marks_unknown_no_retry_and_skips_step2", func(t *testing.T) {
		var writeHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				writeHits.Add(1)
				time.Sleep(250 * time.Millisecond)
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		// Set idempotency.mode = "none" on mall.product.save_full.
		for i := range pack.Requests {
			if pack.Requests[i].ID == "mall.product.save_full" {
				pack.Requests[i].Idempotency = &bizpack.IdempotencySpec{Mode: "none"}
			}
		}
		audit := NewMemoryAuditSink()
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			HTTPTimeout:     60 * time.Millisecond,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           audit,
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}
		draft, err := exec.Drafts().OpenDraft(ctx, principal, nil, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
		}, map[string]map[string]any{
			"basic":       {"name": "超时测试", "category_id": "cat-1", "price": "199.00"},
			"level_price": {"items": []any{map[string]any{"level": "vip", "price": "99.00"}}},
		})
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}
		report, err := exec.ConfirmAndExecute(ctx, principal, nil, draft, msg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute unexpected err: %v", err)
		}
		if writeHits.Load() != 1 {
			t.Fatalf("non-idempotent timeout MUST NOT retry write; got %d attempts", writeHits.Load())
		}
		if report.Status != DraftUnknown || len(report.Steps) != 2 {
			t.Fatalf("unexpected report: %+v", report)
		}
		if report.Steps[0].Status != StepUnknownOutcome || report.Steps[1].Status != StepSkipped {
			t.Fatalf("step statuses = [%s, %s], want [unknown_outcome, skipped]", report.Steps[0].Status, report.Steps[1].Status)
		}
	})

	t.Run("readback_retries_past_replica_lag_and_succeeds", func(t *testing.T) {
		var rbHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "new-99"}})
				return
			}
			n := rbHits.Add(1)
			name := "旧副本名称"
			if n >= 2 {
				name = "新商品"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"prod_id": "new-99", "prod_nm": name, "min_prc": 19900, "sale_sts": 1, "ver": 1},
			})
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Operations {
			if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
				pack.Operations[i].Readback.Retry.BackoffMS = []int{5, 5, 5}
			}
		}
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           NewMemoryAuditSink(),
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}
		draft, err := exec.Drafts().OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, map[string]map[string]any{
			"basic": {"name": "新商品", "category_id": "cat-1", "price": "199.00"},
		})
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}
		report, err := exec.ConfirmAndExecute(ctx, principal, nil, draft, msg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute: %v", err)
		}
		if report.Status != DraftCompleted || !report.Steps[0].ReadbackVerified || rbHits.Load() != 2 {
			t.Fatalf("expected readback to pass on 2nd attempt: status=%q verified=%v rbHits=%d", report.Status, report.Steps[0].ReadbackVerified, rbHits.Load())
		}
	})
}

func TestDerivedIdempotencyKeysAndDriftAutoDisable(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "kp-u1", SessionID: "s1", PolicyEpoch: 1}
	perms := []string{"product:create", "price:set", "product:edit"}

	t.Run("multi_step_distinct_idempotency_keys_upstream_binding_and_focus", func(t *testing.T) {
		var mu sync.Mutex
		var idemKeys []string
		state := map[string]any{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			mu.Lock()
			defer mu.Unlock()
			if r.Method == http.MethodPost && r.URL.Path == "/admin/product/save" {
				idemKeys = append(idemKeys, r.Header.Get("X-Request-Id"))
				body, _ := io.ReadAll(r.Body)
				var payload map[string]any
				_ = json.Unmarshal(body, &payload)
				if _, hasID := payload["prod_id"]; !hasID || payload["prod_id"] == "" {
					payload["prod_id"] = "created-777"
					payload["ver"] = int64(1)
					payload["img_list"] = []any{}
					payload["detail_html"] = ""
				}
				state = payload
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": payload["prod_id"]}})
				return
			}
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/product/") {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": state})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for i := range pack.Operations {
			if pack.Operations[i].Readback != nil && pack.Operations[i].Readback.Retry != nil {
				pack.Operations[i].Readback.Retry.BackoffMS = []int{1, 1, 1}
			}
		}
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			ConfirmSecret:   testConfirmSecret(),
			Audit:           NewMemoryAuditSink(),
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}
		sess := &SessionContext{}
		draft, err := exec.Drafts().OpenDraft(ctx, principal, sess, []string{
			"mall.product.create_basic",
			"mall.product.set_level_price",
		}, map[string]map[string]any{
			"basic":       {"name": "联合新品", "category_id": "cat-1", "price": "199.00"},
			"level_price": {"items": []any{map[string]any{"level": "vip", "price": "129.00"}}},
		})
		if err != nil {
			t.Fatalf("OpenDraft: %v", err)
		}
		msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}
		report, err := exec.ConfirmAndExecute(ctx, principal, sess, draft, msg.ConfirmToken, perms)
		if err != nil {
			t.Fatalf("ConfirmAndExecute: %v", err)
		}
		if report.Status != DraftCompleted || len(report.Steps) != 2 {
			t.Fatalf("expected 2-step DraftCompleted, got %+v", report)
		}
		if report.Steps[0].Output["product_id"] != "created-777" || report.Steps[1].Output["product_id"] != "created-777" {
			t.Fatalf("upstream product_id binding failed: steps=%+v", report.Steps)
		}
		mu.Lock()
		keysCopy := append([]string(nil), idemKeys...)
		mu.Unlock()
		if len(keysCopy) != 2 || keysCopy[0] == "" || keysCopy[1] == "" || keysCopy[0] == keysCopy[1] {
			t.Fatalf("expected 2 distinct non-empty idempotency keys, got %v", keysCopy)
		}
		if idVal, ok := sess.ResolveFromContextForPack(pack.Manifest.ID, "mall.product.id"); !ok || idVal != "created-777" {
			t.Fatalf("expected SessionContext focus updated to created-777, got (%v, %v)", idVal, ok)
		}
	})

	t.Run("consecutive_3_schema_drifts_trips_auto_disable", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`not found`))
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		driftRep := &recordingDriftReporter{}
		exec, err := NewExecutor(pack, RuntimeConfig{
			BaseURL:            srv.URL,
			AllowPrivateNet:    true,
			ConfirmSecret:      testConfirmSecret(),
			DriftTripThreshold: 3,
			Audit:              NewMemoryAuditSink(),
			Drift:              driftRep,
		}, NewMemoryConfirmStore())
		if err != nil {
			t.Fatalf("NewExecutor: %v", err)
		}

		for attempt := 1; attempt <= 3; attempt++ {
			draft, err := exec.Drafts().OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, map[string]map[string]any{
				"basic": {"name": "漂移测试", "category_id": "cat-1", "price": "199.00"},
			})
			if err != nil {
				t.Fatalf("OpenDraft(%d): %v", attempt, err)
			}
			msg, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft)
			if err != nil {
				t.Fatalf("BuildConfirmMessage(%d): %v", attempt, err)
			}
			_, err = exec.ConfirmAndExecute(ctx, principal, nil, draft, msg.ConfirmToken, perms)
			if err != nil {
				t.Fatalf("ConfirmAndExecute(%d) unexpected err: %v", attempt, err)
			}
		}
		if !exec.IsDriftDisabled("mall.product.create_basic") {
			t.Fatalf("expected mall.product.create_basic to be auto-disabled after 3 consecutive 404 drifts")
		}
		if driftRep.count() != 1 {
			t.Fatalf("ReportDrift count = %d, want 1", driftRep.count())
		}

		// 4th attempt must be blocked immediately with ZERO additional HTTP calls!
		hitsBefore := hits.Load()
		draft4, err := exec.Drafts().OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, map[string]map[string]any{
			"basic": {"name": "漂移后拦截", "category_id": "cat-1", "price": "199.00"},
		})
		if err != nil {
			t.Fatalf("OpenDraft(4): %v", err)
		}
		msg4, err := exec.Confirm().BuildConfirmMessage(ctx, principal, draft4)
		if err != nil {
			t.Fatalf("BuildConfirmMessage(4): %v", err)
		}
		if _, err := exec.ConfirmAndExecute(ctx, principal, nil, draft4, msg4.ConfirmToken, perms); err == nil {
			t.Fatalf("expected auto-disabled operation to be blocked on 4th attempt")
		}
		if hits.Load() != hitsBefore {
			t.Fatalf("drift-disabled operation must make 0 HTTP calls, hits went %d -> %d", hitsBefore, hits.Load())
		}
	})
}
