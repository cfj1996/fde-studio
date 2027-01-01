package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

func TestRunPackFlow_EnforcesPermissionKeysAndCommitGate(t *testing.T) {
	ctx := context.Background()
	var writeCalls atomic.Int32
	var allowPerm atomic.Bool
	var sawBearer atomic.Value

	h := newRuntimeTestHarness(t, nil)
	origHandler := h.kp.server.Config.Handler
	h.kp.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/admin/auth/permission-keys":
			perms := []string{}
			if allowPerm.Load() {
				perms = []string{"price:set", "product:read"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"user_id":         "op_alice",
					"permission_keys": perms,
				},
			})
			return
		case "/api/orders/page":
			sawBearer.Store(r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []map[string]any{{"id": "o1", "amount_fen": 1990, "cost_fen": 800}},
				"total":    1,
				"has_more": false,
			})
			return
		case "/api/orders/price":
			writeCalls.Add(1)
			var body struct {
				OrderID      string `json:"order_id"`
				NewAmountFen int64  `json:"new_amount_fen"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"order_id": body.OrderID,
				"updated":  true,
			})
			return
		}
		origHandler.ServeHTTP(w, r)
	})

	// Build a signed pack combining kp-mall OAuth/permission_keys with FlowLang commit flow.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h.packs.trustedKeys["k-flow"] = pub
	flowArchive := buildSignedKpMallArchive(t, priv, "k-flow", "0.4.0", 1, func(p *bizpack.Pack) {
		p.APIFiles = map[string]string{"apis/mall.api": testFlowMallAPI}
		p.FlowFiles = map[string]string{"flows/commit.flow": testCommitPriceFlow}
		writeReqCall := p.Operations[0].Commit.Call
		p.Operations = append(p.Operations, bizpack.Operation{
			APIVersion:     bizpack.APIVersionV02,
			Kind:           bizpack.KindOperation,
			ID:             "mall.update_order_price",
			Object:         "mall.product",
			Role:           "write",
			Title:          "修改订单价格",
			PermissionKeys: bizpack.PermissionKeySet{AllOf: []string{"price:set"}},
			Confirm:        "required",
			ConfirmedBy:    "test",
			Commit:         &bizpack.CommitSpec{Mode: "direct", Call: writeReqCall},
		})
	})
	if _, err := h.packs.UploadAndVerifyPack(ctx, "ten-1", flowArchive, "admin"); err != nil {
		t.Fatalf("upload flow archive: %v", err)
	}
	if _, err := h.packs.AssignCandidate(ctx, "ten-1", "kp-mall", "0.4.0", []string{"fde_alice"}, "admin"); err != nil {
		t.Fatalf("assign candidate: %v", err)
	}
	if _, err := h.packs.PromoteCandidate(ctx, "ten-1", "kp-mall", "admin"); err != nil {
		t.Fatalf("promote flow archive: %v", err)
	}

	// 1. Unauthorized employee (empty permission_keys) -> MUST fail closed with ErrOperationBlocked (403)!
	allowPerm.Store(false)
	_, err = h.runtime.RunPackFlow(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, false)
	if !errors.Is(err, ErrOperationBlocked) {
		t.Fatalf("expected ErrOperationBlocked for unauthorized employee, got %v", err)
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("unauthorized RunPackFlow issued %d writes, want 0", writeCalls.Load())
	}

	// 2. Authorized employee WITHOUT confirm_token/approval_id -> HubFlowCommitGate blocks write!
	allowPerm.Store(true)
	_, err = h.runtime.RunPackFlow(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, false)
	if err == nil || !strings.Contains(err.Error(), ErrFlowCommitApprovalRequired.Error()) {
		t.Fatalf("expected CommitGate approval error, got %v", err)
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("unapproved write flow issued %d writes, want 0", writeCalls.Load())
	}
	if gotAuth, _ := sawBearer.Load().(string); !strings.HasPrefix(gotAuth, "Bearer ") {
		t.Fatalf("expected user OAuth Bearer token attached to FlowLang transport, got %q", gotAuth)
	}

	// 3. DryRun succeeds with PlannedCommit and ZERO writes!
	dryAny, err := h.runtime.RunPackFlow(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, true)
	if err != nil {
		t.Fatalf("DryRun RunPackFlow failed: %v", err)
	}
	dryRes, ok := dryAny.(*flowlang.DryRunResult)
	if !ok || dryRes.PlannedCommit == nil || writeCalls.Load() != 0 {
		t.Fatalf("unexpected dry run result: %+v writes=%d", dryRes, writeCalls.Load())
	}

	// 4. Authorized employee WITH valid single-use confirm token -> CommitGate approves and write executes!
	if err := h.stores.Confirm.SavePending(ctx, engine.ConfirmRecord{
		TokenID:   "tok-flow-001",
		TenantID:  "ten-1",
		UserID:    "fde_alice",
		PackID:    "kp-mall",
		ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
		Status:    engine.ConfirmStatusPending,
	}); err != nil {
		t.Fatalf("SavePending: %v", err)
	}
	runAny, err := h.runtime.RunPackFlowWithOptions(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, false, FlowRunOptions{ConfirmToken: "tok-flow-001"})
	if err != nil {
		t.Fatalf("RunPackFlowWithOptions with confirm_token failed: %v", err)
	}
	runRes, ok := runAny.(*flowlang.RunResult)
	if !ok || runRes.CommitOutcome == nil || !runRes.CommitOutcome.Executed || writeCalls.Load() != 1 {
		t.Fatalf("expected executed commit outcome with 1 write, got %+v writes=%d", runRes, writeCalls.Load())
	}

	// 5. Replaying the same confirm_token fails closed!
	if _, err := h.runtime.RunPackFlowWithOptions(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2600)}, false, FlowRunOptions{ConfirmToken: "tok-flow-001"}); err == nil {
		t.Fatal("expected replayed confirm_token to be rejected by CommitGate")
	}
	if writeCalls.Load() != 1 {
		t.Fatalf("replayed confirm_token issued extra write: %d", writeCalls.Load())
	}

	// 6. Kill-switch readonly blocks write flow commit even with valid confirm_token!
	if err := h.stores.KillSwitches.UpsertRule(ctx, KillSwitchRule{
		TenantID: "ten-1", PackID: "kp-mall", OpID: "", Mode: engine.KillSwitchReadOnly, UpdatedBy: "ops",
	}); err != nil {
		t.Fatalf("UpsertRule: %v", err)
	}
	_ = h.stores.Confirm.SavePending(ctx, engine.ConfirmRecord{
		TokenID: "tok-flow-002", TenantID: "ten-1", UserID: "fde_alice", PackID: "kp-mall",
		ExpiresAt: time.Now().UTC().Add(5 * time.Minute), Status: engine.ConfirmStatusPending,
	})
	if _, err := h.runtime.RunPackFlowWithOptions(ctx, "ten-1", "fde_alice", "kp-mall", "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2700)}, false, FlowRunOptions{ConfirmToken: "tok-flow-002"}); err == nil {
		t.Fatal("expected readonly kill-switch to block write flow commit")
	}
	if writeCalls.Load() != 1 {
		t.Fatalf("kill-switched flow issued extra write: %d", writeCalls.Load())
	}
}
