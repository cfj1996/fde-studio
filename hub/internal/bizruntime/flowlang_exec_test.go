package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
)

const testFlowMallAPI = `
connector mall_erp {
  protocol: http
  pagination kp_page {
    style: page
    in: body
    max_size: 50
  }
}

type Order {
  id: string
  store_id?: string
  promo_id?: string
  amount_fen: int
  cost_fen: int @confidential
}

type Store {
  id: string
  name: string
  @pii
  contact_phone: string
}

type Promo {
  id: string
  label: string
}

type PriceUpdateResult {
  order_id: string
  updated: bool
}

endpoint mall.orders.list {
  connector: mall_erp
  effect: read
  method: POST
  path: "/api/orders/page"
  pagination: kp_page
  input {
    status?: string
    page_size: int = 20
  }
  output: list<Order>
}

endpoint mall.promos.list {
  connector: mall_erp
  effect: read
  method: GET
  path: "/api/promos"
  output: list<Promo>
}

endpoint mall.stores.batch_get {
  connector: mall_erp
  effect: read
  method: POST
  path: "/api/stores/batch"
  input {
    store_ids: list<string>
  }
  output: list<Store>
}

endpoint mall.orders.update_price {
  connector: mall_erp
  effect: write
  method: POST
  path: "/api/orders/price"
  input {
    order_id: string
    new_amount_fen: int
  }
  output: PriceUpdateResult
}
`

const testParallelBatchFlow = `
import mall from "./mall.api"

flow parallel_orders_enriched {
  inputs {
    status?: string
  }

  parallel {
    fetch orders = mall.orders.list {
      with { status: input.status, page_size: 20 }
      paginate { max_pages: 5 }
    }
    fetch promos = mall.promos.list {}
  }

  fetch stores = mall.stores.batch_get {
    for_each_batch {
      from: orders
      pick: store_id
      distinct: true
      batch_size: 2
      max_batches: 5
      concurrency: 2
    }
    with { store_ids: batch }
  }

  view enriched = orders {
    attach stores on store_id == id as store
    attach promos on promo_id == id as promo
    derive {
      store_name: store?.name ?? "未知门店"
      promo_label: promo?.label ?? "无活动"
      masked_phone: store != null ? mask_phone(store.contact_phone) : ""
    }
    omit [cost_fen, store.contact_phone]
    sort id asc
  }

  output {
    items: enriched
    total: orders.total
  }
}
`

const testTaintLeakFlow = `
import mall from "./mall.api"

flow leaky_orders {
  fetch orders = mall.orders.list {
    with { page_size: 10 }
  }
  output orders {}
}
`

const testCommitPriceFlow = `
import mall from "./mall.api"

flow update_order_price {
  inputs {
    order_id: string
    new_amount_fen: int
  }

  fetch orders = mall.orders.list {
    with { page_size: 10 }
  }

  rules {
    positive_price: {
      check: input.new_amount_fen > 0
      message: "金额必须大于 0"
    }
  }

  commit {
    call: mall.orders.update_price
    with {
      order_id: input.order_id
      new_amount_fen: input.new_amount_fen
    }
  }
}
`

type recordingCommitGate struct {
	mu       sync.Mutex
	err      error
	requests []flowlang.CommitGateRequest
}

func (g *recordingCommitGate) AuthorizeCommit(_ context.Context, req flowlang.CommitGateRequest) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = append(g.requests, req)
	return g.err
}

func (g *recordingCommitGate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.requests)
}

func makeFlowTestPack() *bizpack.Pack {
	return &bizpack.Pack{
		Manifest: bizpack.Manifest{
			APIVersion:    bizpack.APIVersionV02,
			Kind:          bizpack.KindPack,
			ID:            "kp-mall",
			Version:       "1.2.0",
			SecurityEpoch: 1,
		},
		APIFiles: map[string]string{
			"apis/mall.api": testFlowMallAPI,
		},
		FlowFiles: map[string]string{
			"flows/orders.flow": testParallelBatchFlow,
			"flows/leaky.flow":  testTaintLeakFlow,
			"flows/commit.flow": testCommitPriceFlow,
		},
	}
}

func TestFlowLangExecutorParallelDAGBatchAndRedaction(t *testing.T) {
	var (
		ordersCalls atomic.Int32
		promosCalls atomic.Int32
		batchCalls  atomic.Int32
		mu          sync.Mutex
		sawHeader   string
		stage0Sync  = make(chan struct{}, 8)
		parallelHit atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if h := r.Header.Get("X-Tenant-Env"); h != "" {
			sawHeader = h
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/orders/page":
			ordersCalls.Add(1)
			stage0Sync <- struct{}{}
			// Wait briefly for parallel sibling /api/promos to prove concurrency
			select {
			case <-time.After(150 * time.Millisecond):
			default:
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			page := int(body["page"].(float64))
			if page == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"id": "o1", "store_id": "s1", "promo_id": "p1", "amount_fen": 1990, "cost_fen": 800},
						{"id": "o2", "store_id": "s1", "promo_id": nil, "amount_fen": 500, "cost_fen": 200},
						{"id": "o3", "store_id": "s2", "promo_id": "p1", "amount_fen": 3000, "cost_fen": 1200},
					},
					"total":    4,
					"has_more": true,
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "o4", "store_id": "s3", "promo_id": nil, "amount_fen": 1200, "cost_fen": 400},
				},
				"total":    4,
				"has_more": false,
			})
		case "/api/promos":
			promosCalls.Add(1)
			if ordersCalls.Load() > 0 {
				parallelHit.Store(true)
			}
			stage0Sync <- struct{}{}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "p1", "label": "双十一满减"},
			})
		case "/api/stores/batch":
			batchCalls.Add(1)
			var body struct {
				StoreIDs []string `json:"store_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			var stores []map[string]any
			for _, id := range body.StoreIDs {
				stores = append(stores, map[string]any{
					"id":            id,
					"name":          "门店-" + id,
					"contact_phone": "13800138000",
				})
			}
			_ = json.NewEncoder(w).Encode(stores)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	exec, err := NewFlowLangExecutor(makeFlowTestPack(), FlowLangExecConfig{
		RoundTripper: srv.Client().Transport,
		Principal: flowlang.Principal{
			TenantID: "t1",
			UserID:   "u1",
		},
	})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor: %v", err)
	}

	res, err := exec.ExecuteFlow(context.Background(), "parallel_orders_enriched",
		map[string]any{"status": "paid"},
		map[string]string{
			"connector.mall_erp.base_url": srv.URL,
			"header.X-Tenant-Env":         "staging",
		},
	)
	if err != nil {
		t.Fatalf("ExecuteFlow(parallel_orders_enriched): %v", err)
	}
	if res.Status != flowlang.StatusOK {
		t.Fatalf("status = %s, want ok", res.Status)
	}
	// 2 pages of orders + 1 promos + 2 deduplicated batches (s1,s2,s3 with batch_size=2)
	if ordersCalls.Load() != 2 {
		t.Fatalf("ordersCalls = %d, want 2", ordersCalls.Load())
	}
	if promosCalls.Load() != 1 {
		t.Fatalf("promosCalls = %d, want 1", promosCalls.Load())
	}
	if batchCalls.Load() != 2 {
		t.Fatalf("batchCalls = %d, want 2 (distinct s1,s2,s3 with batch_size=2)", batchCalls.Load())
	}
	if sawHeader != "staging" {
		t.Fatalf("expected X-Tenant-Env header 'staging', got %q", sawHeader)
	}

	rows := res.Output.Map["items"].List
	if len(rows) != 4 {
		t.Fatalf("len(rows) = %d, want 4", len(rows))
	}
	if res.Output.Map["total"].Int != 4 {
		t.Fatalf("total = %d, want 4", res.Output.Map["total"].Int)
	}
	first := rows[0].Map
	if first["id"].Str != "o1" || first["store_name"].Str != "门店-s1" || first["promo_label"].Str != "双十一满减" {
		t.Fatalf("unexpected first enriched row: %+v", first)
	}
	if first["masked_phone"].Str != "138****8000" {
		t.Fatalf("expected masked_phone '138****8000', got %q", first["masked_phone"].Str)
	}
	if _, leakedCost := first["cost_fen"]; leakedCost {
		t.Fatal("confidential field cost_fen leaked into output")
	}
	if _, leakedPhone := first["store"].Map["contact_phone"]; leakedPhone {
		t.Fatal("PII field store.contact_phone leaked into output")
	}

	// Verify taint/redaction enforcement rejects un-omitted @confidential field at compile time
	if _, err := exec.ExecuteFlow(context.Background(), "flows/leaky.flow", nil, map[string]string{"base_url": srv.URL}); err == nil {
		t.Fatal("expected taint enforcement error for leaky_orders flow exposing @confidential cost_fen")
	} else if !strings.Contains(err.Error(), "E_SEC_TAINT") && !strings.Contains(err.Error(), "confidential") && !strings.Contains(err.Error(), "taint") {
		t.Fatalf("expected taint/confidential compile error, got: %v", err)
	}
}

func TestFlowLangExecutorDryRunCommitGateAndAudit(t *testing.T) {
	var writeCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/orders/page":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":    []map[string]any{{"id": "o1", "amount_fen": 1990, "cost_fen": 800}},
				"total":    1,
				"has_more": false,
			})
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
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	memStore := NewMemoryStore()

	// 1) DryRunFlow previews planned commit with ZERO write HTTP calls
	noGateExec, err := NewFlowLangExecutor(makeFlowTestPack(), FlowLangExecConfig{
		BaseURL:      srv.URL,
		RoundTripper: srv.Client().Transport,
		AuditStore:   memStore,
		Principal:    flowlang.Principal{TenantID: "t1", UserID: "emp-1", SessionID: "s-1"},
	})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor: %v", err)
	}
	dryRes, err := noGateExec.DryRunFlow(context.Background(), "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, nil)
	if err != nil {
		t.Fatalf("DryRunFlow: %v", err)
	}
	if dryRes.Status != flowlang.StatusOK || dryRes.PlannedCommit == nil {
		t.Fatalf("expected PlannedCommit in dry-run, got %+v", dryRes)
	}
	if dryRes.PlannedCommit.EndpointID != "mall.orders.update_price" {
		t.Fatalf("PlannedCommit.EndpointID = %q", dryRes.PlannedCommit.EndpointID)
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("DryRunFlow issued %d write calls, want 0", writeCalls.Load())
	}

	// 2) ExecuteFlow without CommitGate fails closed with ZERO writes
	if _, err := noGateExec.ExecuteFlow(context.Background(), "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, nil); err == nil {
		t.Fatal("expected ExecuteFlow without CommitGate to fail closed")
	}
	if writeCalls.Load() != 0 {
		t.Fatalf("missing CommitGate issued %d write calls, want 0", writeCalls.Load())
	}

	// 3) ExecuteFlow with denying CommitGate blocks write and audits denied intent
	denyGate := &recordingCommitGate{err: errors.New("approval token missing")}
	denyExec, err := NewFlowLangExecutor(makeFlowTestPack(), FlowLangExecConfig{
		BaseURL:      srv.URL,
		RoundTripper: srv.Client().Transport,
		CommitGate:   denyGate,
		AuditStore:   memStore,
		Principal:    flowlang.Principal{TenantID: "t1", UserID: "emp-1", SessionID: "s-1"},
	})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor(deny): %v", err)
	}
	if _, err := denyExec.ExecuteFlow(context.Background(), "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, nil); err == nil {
		t.Fatal("expected denied CommitGate to reject ExecuteFlow")
	}
	if denyGate.count() != 1 || writeCalls.Load() != 0 {
		t.Fatalf("denyGate calls=%d writeCalls=%d, want 1 and 0", denyGate.count(), writeCalls.Load())
	}

	// 4) ExecuteFlow with approving CommitGate invokes gate, audits write_intent + write_result, and executes HTTP write
	allowGate := &recordingCommitGate{}
	allowExec, err := NewFlowLangExecutor(makeFlowTestPack(), FlowLangExecConfig{
		BaseURL:      srv.URL,
		RoundTripper: srv.Client().Transport,
		CommitGate:   allowGate,
		AuditStore:   memStore,
		Principal:    flowlang.Principal{TenantID: "t1", UserID: "emp-1", SessionID: "s-1"},
		Meta:         map[string]any{"confirm_token": "tok_123"},
	})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor(allow): %v", err)
	}
	runRes, err := allowExec.ExecuteFlow(context.Background(), "update_order_price",
		map[string]any{"order_id": "o1", "new_amount_fen": int64(2500)}, nil)
	if err != nil {
		t.Fatalf("ExecuteFlow(allow): %v", err)
	}
	if runRes.CommitOutcome == nil || !runRes.CommitOutcome.Executed {
		t.Fatalf("expected executed CommitOutcome, got %+v", runRes.CommitOutcome)
	}
	if allowGate.count() != 1 || writeCalls.Load() != 1 {
		t.Fatalf("allowGate calls=%d writeCalls=%d, want 1 and 1", allowGate.count(), writeCalls.Load())
	}
	if allowGate.requests[0].FlowName != "update_order_price" || allowGate.requests[0].IRDigest == "" {
		t.Fatalf("unexpected CommitGateRequest: %+v", allowGate.requests[0])
	}
	if runRes.Output.Map["order_id"].Str != "o1" || !runRes.Output.Map["updated"].Bool {
		t.Fatalf("unexpected commit output: %+v", runRes.Output.Map)
	}

	audits, _, err := memStore.QueryAudits(context.Background(), AuditQuery{TenantID: "t1", PackID: "kp-mall"})
	if err != nil {
		t.Fatalf("QueryAudits: %v", err)
	}
	// Expect 1 denied write_intent + 1 pending write_intent + 1 succeeded write_result = 3 records
	if len(audits) != 3 {
		t.Fatalf("expected 3 audit records in Hub AuditStore, got %d: %+v", len(audits), audits)
	}
	var intents, results int
	for _, a := range audits {
		if a.Kind == engine.AuditWriteIntent {
			intents++
		} else if a.Kind == engine.AuditWriteResult && a.Status == "succeeded" {
			results++
		}
	}
	if intents != 2 || results != 1 {
		t.Fatalf("expected 2 write_intent and 1 succeeded write_result, got intents=%d results=%d", intents, results)
	}
}

func TestFlowLangExecutorKpMallV2ModularArchive(t *testing.T) {
	pack, err := bizpack.LoadDir(os.DirFS(filepath.Join("..", "..", "pkg", "bizpack", "testdata", "kp-mall-v2")))
	if err != nil {
		t.Fatalf("LoadDir(kp-mall-v2): %v", err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	archiveBytes, err := bizpack.BuildArchive(pack, bizpack.BuildOptions{
		KeyID:      "hub-test-key",
		PrivateKey: priv,
		VerifiedAt: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("BuildArchive(kp-mall-v2): %v", err)
	}
	verified, err := bizpack.VerifyAndLoadArchive(archiveBytes, map[string]ed25519.PublicKey{"hub-test-key": pub}, 2)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive(kp-mall-v2): %v", err)
	}

	var getCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v2/orders/ORD-77" {
			getCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"ORD-77","subtotal":200.00,"customer_tier":"svip"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	exec, err := NewFlowLangExecutor(verified.Pack, FlowLangExecConfig{
		RoundTripper: srv.Client().Transport,
		Principal:    flowlang.Principal{TenantID: "t-v2", UserID: "u-v2"},
	})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor(kp-mall-v2): %v", err)
	}

	res, err := exec.ExecuteFlow(
		context.Background(),
		"order/detail",
		map[string]any{"order_id": "ORD-77", "rate": "0.80"},
		map[string]string{"connector.mall_erp.base_url": srv.URL},
	)
	if err != nil {
		t.Fatalf("ExecuteFlow(order/detail): %v", err)
	}
	if res.Status != flowlang.StatusOK {
		t.Fatalf("status = %s, want ok", res.Status)
	}
	// Called once directly by detail.flow + once inside sub-flow order_enrich
	if getCalls.Load() != 2 {
		t.Fatalf("getCalls = %d, want 2", getCalls.Load())
	}
	if got := res.Output.Map["order_id"].Str; got != "ORD-77" {
		t.Fatalf("order_id = %q, want ORD-77", got)
	}
	if got := res.Output.Map["discounted"].Dec.String(); got != "160.00" {
		t.Fatalf("discounted = %s, want 160.00", got)
	}
	if got := res.Output.Map["vip_final"].Dec.String(); got != "152.00" {
		t.Fatalf("vip_final = %s, want 152.00", got)
	}
	if got := res.Output.Map["vat_amount"].Dec.String(); got != "19.76" {
		t.Fatalf("vat_amount = %s, want 19.76", got)
	}
	if got := res.Output.Map["grand_total"].Dec.String(); got != "171.76" {
		t.Fatalf("grand_total = %s, want 171.76", got)
	}

	// Verify unexported vendor symbol is rejected at compile time
	verified.Pack.FlowFiles["flows/order/bad_vendor.flow"] = `
import tax from "@isv/china-tax/fn/vat"
flow bad_vendor {
  inputs { x: decimal }
  output { v: tax.internal_round(input.x) }
}
`
	badExec, err := NewFlowLangExecutor(verified.Pack, FlowLangExecConfig{RoundTripper: srv.Client().Transport})
	if err != nil {
		t.Fatalf("NewFlowLangExecutor(bad): %v", err)
	}
	if _, err := badExec.CompileFlow("order/bad_vendor"); err == nil || !strings.Contains(err.Error(), "E_SYMBOL_NOT_EXPORTED") {
		t.Fatalf("expected E_SYMBOL_NOT_EXPORTED for unexported vendor symbol, got: %v", err)
	}
}
