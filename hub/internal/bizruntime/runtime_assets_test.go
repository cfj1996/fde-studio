package bizruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRuntimeHandlerValueSetUploadAndReadViewSecurity(t *testing.T) {
	h := newRuntimeTestHarness(t, nil)
	h.kp.mu.Lock()
	h.kp.products["1001"] = map[string]any{"id": "1001", "name": "春季风衣", "price": "299.00", "status": "on_sale"}
	h.kp.mu.Unlock()

	auth := &staticEmployeeAuth{
		tokens: map[string]EmployeePrincipal{
			"tok_alice": {TenantID: "ten-1", UserID: "fde_alice", PolicyEpoch: 1},
			"tok_bob":   {TenantID: "ten-2", UserID: "fde_bob", PolicyEpoch: 1},
		},
	}
	mux := http.NewServeMux()
	NewRuntimeHandler(h.runtime, h.oauth, auth).RegisterRoutes(mux)

	// 1. Unauthenticated request returns 401
	req401 := httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/packs/kp-mall/value-sets/mall.tags", nil)
	rec401 := httptest.NewRecorder()
	mux.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec401.Code)
	}

	// 2. Unknown value_set returns 404
	req404 := httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/packs/kp-mall/value-sets/mall.missing_set?q=test", nil)
	req404.Header.Set("Authorization", "Bearer tok_alice")
	rec404 := httptest.NewRecorder()
	mux.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 unknown value_set, got %d: %s", rec404.Code, rec404.Body.String())
	}

	// 3. Cross-tenant isolation returns 404
	reqCross := httptest.NewRequest(http.MethodGet, "/api/v2/bizruntime/packs/kp-mall/value-sets/mall.tags", nil)
	reqCross.Header.Set("Authorization", "Bearer tok_bob")
	recCross := httptest.NewRecorder()
	mux.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 cross-tenant isolation, got %d: %s", recCross.Code, recCross.Body.String())
	}

	// 4. Unknown upload_channel returns 404
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "demo.png")
	_, _ = fw.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0})
	_ = mw.Close()
	reqUp := httptest.NewRequest(http.MethodPost, "/api/v2/bizruntime/packs/kp-mall/uploads/mall.missing_channel", &body)
	reqUp.Header.Set("Content-Type", mw.FormDataContentType())
	reqUp.Header.Set("Authorization", "Bearer tok_alice")
	recUp := httptest.NewRecorder()
	mux.ServeHTTP(recUp, reqUp)
	if recUp.Code != http.StatusNotFound {
		t.Fatalf("expected 404 unknown upload channel, got %d: %s", recUp.Code, recUp.Body.String())
	}

	// 5. Read operation projects auto-derived A2UIView
	res, err := h.runtime.RunReadOperation(context.Background(), "ten-1", "fde_alice", "kp-mall", "mall.product.get_detail", map[string]any{"product_id": "1001"}, nil)
	if err != nil {
		t.Fatalf("RunReadOperation: %v", err)
	}
	if res.A2UIView == nil || len(res.A2UIView.Blocks) == 0 {
		raw, _ := json.Marshal(res)
		t.Fatalf("expected auto-derived A2UIView on ReadResultView, got %s", string(raw))
	}
}
