package engine

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func testConfirmSecret() []byte {
	return []byte("0123456789abcdef0123456789abcdef_secret")
}

func TestConfirmMessageDiffNullAndHighRisk(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "kp-1", SessionID: "s1", PolicyEpoch: 1}
	pack, digests := loadKpMallWithDigests(t)

	// Constructor guard rails.
	store := NewMemoryConfirmStore()
	if _, err := NewConfirmManager(nil, digests, testConfirmSecret(), 5*time.Minute, store, nil); err == nil {
		t.Fatalf("expected error for nil pack")
	}
	if _, err := NewConfirmManager(pack, digests, []byte("short-secret"), 5*time.Minute, store, nil); err == nil {
		t.Fatalf("expected error for secret < 32 bytes")
	}
	if _, err := NewConfirmManager(pack, digests, testConfirmSecret(), 0, store, nil); err == nil {
		t.Fatalf("expected error for ttl <= 0")
	}
	if _, err := NewConfirmManager(pack, digests, testConfirmSecret(), 5*time.Minute, nil, nil); err == nil {
		t.Fatalf("expected error for nil store")
	}

	// Add an update op with status, price, cost_price, detail_html to test all diff & DLP rules.
	pack.Operations = append(pack.Operations, bizpack.Operation{
		APIVersion:     bizpack.APIVersionV02,
		Kind:           bizpack.KindOperation,
		ID:             "mall.product.update_pricing",
		Object:         "mall.product",
		Role:           "update",
		Aspect:         "pricing",
		Title:          "调整商品价格与状态",
		PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"product:edit"}},
		Confirm:        "required",
		Input: &bizpack.SchemaDef{
			Type:     "object",
			Required: []string{"product_id"},
			Properties: map[string]bizpack.SchemaDef{
				"product_id":  {Type: "string", Title: "商品ID"},
				"price":       {Ref: "type:mall.Money", Title: "原价"},
				"status":      {Type: "string", Title: "状态", Enum: []any{"on_sale", "off_sale", "draft"}},
				"cost_price":  {Ref: "type:mall.Money", Title: "成本价", Sensitivity: "confidential"},
				"detail_html": {Type: "string", Title: "商品详情", OpaqueToLLM: true},
				"note":        {Type: "string", Title: "备注"},
			},
		},
	})
	digests.OperationDigests["mall.product.update_pricing"] = "sha256:update_pricing_v1"

	mgr, err := NewConfirmManager(pack, digests, testConfirmSecret(), 5*time.Minute, store, func() time.Time { return now })
	if err != nil {
		t.Fatalf("NewConfirmManager: %v", err)
	}

	t.Run("null_before_uses_unknown_label_price_drop_and_dlp_masking", func(t *testing.T) {
		bigHTML := strings.Repeat("<p>detail</p>", 4000)
		draft := &SessionPlanDraft{
			ID:         "draft_hr_1",
			TenantID:   principal.TenantID,
			UserID:     principal.FDEUserID,
			SessionID:  principal.SessionID,
			PackID:     pack.Manifest.ID,
			PackDigest: digests.SemanticDigest,
			Revision:   2,
			Status:     DraftEditing,
			Ready:      true,
			Sections: []DraftSection{
				{
					OpID:   "mall.product.update_pricing",
					Aspect: "pricing",
					Title:  "调整商品价格与状态",
					Values: map[string]any{
						"product_id":  "1001",
						"price":       "99.00",
						"status":      "off_sale",
						"cost_price":  "50.00",
						"detail_html": bigHTML,
						"note":        "大促下架",
					},
					Prepare: &PrepareOutcome{
						Status: PrepareStatusReady,
						Steps: map[string]any{
							"product": map[string]any{
								"id":          "1001",
								"price":       "199.00",
								"status":      "on_sale",
								"cost_price":  "60.00",
								"detail_html": "<p>old</p>",
								"note":        nil, // explicitly null -> must render UnknownValueLabel, NEVER "0"!
							},
						},
					},
				},
			},
		}

		msg, err := mgr.BuildConfirmMessage(ctx, principal, draft)
		if err != nil {
			t.Fatalf("BuildConfirmMessage: %v", err)
		}
		if !msg.HasHighRisk {
			t.Fatalf("expected HasHighRisk=true for 199.00 -> 99.00 drop and off_sale")
		}
		if draft.Status != DraftAwaitingConfirm {
			t.Fatalf("draft.Status = %q, want %q", draft.Status, DraftAwaitingConfirm)
		}

		// High-risk rows must appear at the top.
		if len(msg.Rows) == 0 || !msg.Rows[0].HighRisk {
			t.Fatalf("expected high-risk row pinned at top, got %+v", msg.Rows)
		}

		rowByField := make(map[string]DiffRow, len(msg.Rows))
		for _, r := range msg.Rows {
			rowByField[r.Field] = r
		}
		noteRow, ok := rowByField["note"]
		if !ok || noteRow.Before != UnknownValueLabel {
			t.Fatalf("note row Before = %q (ok=%v), want %q", noteRow.Before, ok, UnknownValueLabel)
		}
		priceRow, ok := rowByField["price"]
		if !ok || !priceRow.HighRisk || priceRow.Before != "199.00" || priceRow.After != "99.00" {
			t.Fatalf("price row unexpected: %+v", priceRow)
		}
		statusRow, ok := rowByField["status"]
		if !ok || !statusRow.HighRisk || statusRow.After != "off_sale" {
			t.Fatalf("status row unexpected: %+v", statusRow)
		}
		// Confidential & opaque fields must be redacted in DiffRows and CanonicalPayload.
		if costRow, ok := rowByField["cost_price"]; ok && (costRow.After != "***" || costRow.Before != "***") {
			t.Fatalf("confidential cost_price leaked in diff row: %+v", costRow)
		}
		rawPayload, _ := json.Marshal(msg.CanonicalPayload)
		payloadStr := string(rawPayload)
		if strings.Contains(payloadStr, `"50.00"`) {
			t.Fatalf("confidential cost_price leaked in CanonicalPayload: %s", payloadStr)
		}
		if strings.Contains(payloadStr, "<p>detail</p>") {
			t.Fatalf("50KB opaque detail_html leaked in CanonicalPayload")
		}
		if !strings.Contains(payloadStr, "[opaque:") {
			t.Fatalf("expected opaque summary in CanonicalPayload, got %s", payloadStr)
		}
	})

	t.Run("exact_decimal_30_percent_boundary_no_float64", func(t *testing.T) {
		checkDrop := func(before, after string) bool {
			d := &SessionPlanDraft{
				ID:         "draft_drop_" + after,
				TenantID:   principal.TenantID,
				UserID:     principal.FDEUserID,
				SessionID:  principal.SessionID,
				PackID:     pack.Manifest.ID,
				PackDigest: digests.SemanticDigest,
				Revision:   1,
				Status:     DraftEditing,
				Ready:      true,
				Sections: []DraftSection{
					{
						OpID:   "mall.product.update_pricing",
						Aspect: "pricing",
						Title:  "调价",
						Values: map[string]any{"product_id": "1001", "price": after},
						Prepare: &PrepareOutcome{
							Status: PrepareStatusReady,
							Steps:  map[string]any{"product": map[string]any{"id": "1001", "price": before}},
						},
					},
				},
			}
			msg, err := mgr.BuildConfirmMessage(ctx, principal, d)
			if err != nil {
				t.Fatalf("BuildConfirmMessage(%s->%s): %v", before, after, err)
			}
			return msg.HasHighRisk
		}
		// Exact 30% drop (100.00 -> 70.00) is NOT >30%.
		if checkDrop("100.00", "70.00") {
			t.Fatalf("exact 30%% drop (100.00 -> 70.00) must NOT trigger >30%% high risk")
		}
		// 30.01% drop (100.00 -> 69.99) IS >30%.
		if !checkDrop("100.00", "69.99") {
			t.Fatalf("30.01%% drop (100.00 -> 69.99) MUST trigger >30%% high risk")
		}
	})
}

func TestConfirmTokenSingleUseAndRevisionInvalidation(t *testing.T) {
	ctx := context.Background()
	currTime := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return currTime }

	principal := Principal{TenantID: "t1", FDEUserID: "u1", UpstreamUser: "kp-1", SessionID: "s1", PolicyEpoch: 3}
	pack, digests := loadKpMallWithDigests(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator: %v", err)
	}
	draftMgr := NewDraftManager(pack, digests, nil, eval)
	store := NewMemoryConfirmStore()
	confirmMgr, err := NewConfirmManager(pack, digests, testConfirmSecret(), 2*time.Minute, store, nowFn)
	if err != nil {
		t.Fatalf("NewConfirmManager: %v", err)
	}

	// 1. Unready draft must be rejected.
	unreadyDraft, err := draftMgr.OpenDraft(ctx, principal, nil, []string{"mall.product.create_basic"}, nil)
	if err != nil {
		t.Fatalf("OpenDraft: %v", err)
	}
	if _, err := confirmMgr.BuildConfirmMessage(ctx, principal, unreadyDraft); err == nil {
		t.Fatalf("BuildConfirmMessage must reject unready draft")
	}

	// Fill draft so it becomes Ready.
	if err := draftMgr.PatchDraft(ctx, unreadyDraft, unreadyDraft.Revision, []DraftPatch{
		{SectionAspect: "basic", Field: "name", Value: "羊毛衫"},
		{SectionAspect: "basic", Field: "category_id", Value: "cat-1"},
		{SectionAspect: "basic", Field: "price", Value: "199.00"},
	}); err != nil {
		t.Fatalf("PatchDraft ready: %v", err)
	}
	if !unreadyDraft.Ready {
		t.Fatalf("expected draft to be Ready")
	}

	// 2. PatchDraft after BuildConfirmMessage invalidates old token.
	msg1, err := confirmMgr.BuildConfirmMessage(ctx, principal, unreadyDraft)
	if err != nil {
		t.Fatalf("BuildConfirmMessage(1): %v", err)
	}
	if err := draftMgr.PatchDraft(ctx, unreadyDraft, unreadyDraft.Revision, []DraftPatch{
		{SectionAspect: "basic", Field: "price", Value: "189.00"},
	}); err != nil {
		t.Fatalf("PatchDraft bump revision: %v", err)
	}
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg1.ConfirmToken, digests); err == nil {
		t.Fatalf("old confirm_token must be rejected after PatchDraft bumped revision")
	}

	// 3. Re-issue token for new revision and test security rejections (tamper, cross-user, pe bump, op_digest upgrade, expiry).
	msg2, err := confirmMgr.BuildConfirmMessage(ctx, principal, unreadyDraft)
	if err != nil {
		t.Fatalf("BuildConfirmMessage(2): %v", err)
	}
	// Empty / tampered token.
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, "", digests); err == nil {
		t.Fatalf("empty token must be rejected")
	}
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg2.ConfirmToken+"x", digests); err == nil {
		t.Fatalf("tampered token must be rejected")
	}
	// Cross-user.
	otherUser := principal
	otherUser.FDEUserID = "u2"
	if _, err := confirmMgr.VerifyAndClaim(ctx, otherUser, unreadyDraft, msg2.ConfirmToken, digests); err == nil {
		t.Fatalf("cross-user VerifyAndClaim must be rejected")
	}
	// PolicyEpoch change.
	bumpedPE := principal
	bumpedPE.PolicyEpoch = 4
	if _, err := confirmMgr.VerifyAndClaim(ctx, bumpedPE, unreadyDraft, msg2.ConfirmToken, digests); err == nil {
		t.Fatalf("bumped PolicyEpoch must reject confirm_token")
	}
	// OperationDigest change (pack upgraded).
	upgradedDigests := digests
	upgradedDigests.OperationDigests = map[string]string{
		"mall.product.create_basic": "sha256:upgraded_op_digest",
	}
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg2.ConfirmToken, upgradedDigests); err == nil {
		t.Fatalf("changed op_digest must reject confirm_token")
	}
	// Expired token.
	currTime = currTime.Add(3 * time.Minute)
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg2.ConfirmToken, digests); err == nil {
		t.Fatalf("expired confirm_token must be rejected")
	}

	// 4. Concurrent single-use CAS: 20 goroutines race on ONE fresh valid token -> exactly 1 wins!
	msg3, err := confirmMgr.BuildConfirmMessage(ctx, principal, unreadyDraft)
	if err != nil {
		t.Fatalf("BuildConfirmMessage(3): %v", err)
	}
	const workers = 20
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	var claimedID string
	var idMu sync.Mutex
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg3.ConfirmToken, digests)
			if err == nil && rec != nil {
				wins.Add(1)
				idMu.Lock()
				claimedID = rec.TokenID
				idMu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent VerifyAndClaim wins = %d, want exactly 1", wins.Load())
	}
	// Sequential replay also rejected.
	if _, err := confirmMgr.VerifyAndClaim(ctx, principal, unreadyDraft, msg3.ConfirmToken, digests); err == nil {
		t.Fatalf("replayed confirm_token must be rejected")
	}
	if err := store.MarkFinished(ctx, claimedID, DraftCompleted); err != nil {
		t.Fatalf("MarkFinished: %v", err)
	}
}
