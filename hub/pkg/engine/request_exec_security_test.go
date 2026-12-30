package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func TestDLPWireFieldNamesFromMapping(t *testing.T) {
	pack := cloneKpMallPack(t)
	policy := buildDLPPolicy(pack, "mall.product", nil)

	// Unmapped wire payload still uses wire keys (cost_prc, detail_html)
	rawWire := map[string]any{
		"prod_id":     "1874938291047281664",
		"cost_prc":    int64(5000),
		"detail_html": "<p>wire-rich-detail</p>",
		"nested": []any{
			map[string]any{
				"cost_prc": int64(8800),
			},
		},
	}

	sanitized := sanitizeForLLM(rawWire, policy, 20, 16384).(map[string]any)
	if sanitized["cost_prc"] != "***" {
		t.Fatalf("wire field cost_prc = %v, want ***", sanitized["cost_prc"])
	}
	wantOpaque := fmt.Sprintf("[opaque: %d bytes]", len("<p>wire-rich-detail</p>"))
	if sanitized["detail_html"] != wantOpaque {
		t.Fatalf("wire field detail_html = %v, want %s", sanitized["detail_html"], wantOpaque)
	}
	nested := sanitized["nested"].([]any)[0].(map[string]any)
	if nested["cost_prc"] != "***" {
		t.Fatalf("nested wire field cost_prc = %v, want ***", nested["cost_prc"])
	}
}

func TestJSONLargeIntegerNoFloat64Degradation(t *testing.T) {
	raw := []byte(`{
		"i64": 9223372036854775807,
		"u64": 18446744073709551615,
		"huge": 99999999999999999999999999,
		"neg_huge": -99999999999999999999999999,
		"flt": 12.5
	}`)
	val, err := decodeJSONPreservingNumbers(raw)
	if err != nil {
		t.Fatalf("decodeJSONPreservingNumbers failed: %v", err)
	}
	m := val.(map[string]any)

	if i64, ok := m["i64"].(int64); !ok || i64 != math.MaxInt64 {
		t.Fatalf("i64 = %v (%T), want int64(MaxInt64)", m["i64"], m["i64"])
	}
	if u64, ok := m["u64"].(uint64); !ok || u64 != math.MaxUint64 {
		t.Fatalf("u64 = %v (%T), want uint64(MaxUint64)", m["u64"], m["u64"])
	}
	if huge, ok := m["huge"].(json.Number); !ok || huge.String() != "99999999999999999999999999" {
		t.Fatalf("huge = %v (%T), want json.Number preserving precision", m["huge"], m["huge"])
	}
	if negHuge, ok := m["neg_huge"].(json.Number); !ok || negHuge.String() != "-99999999999999999999999999" {
		t.Fatalf("neg_huge = %v (%T), want json.Number preserving precision", m["neg_huge"], m["neg_huge"])
	}
	if flt, ok := m["flt"].(float64); !ok || flt != 12.5 {
		t.Fatalf("flt = %v (%T), want float64(12.5)", m["flt"], m["flt"])
	}
}

func TestForbiddenProxyAndHopByHopHeaders(t *testing.T) {
	forbidden := []string{
		"X-Forwarded-For",
		"X-Forwarded-Host",
		"X-Forwarded-Proto",
		"x-forwarded-port",
		"X-Real-IP",
		"Forwarded",
		"Connection",
		"Keep-Alive",
		"Proxy-Connection",
		"TE",
		"Upgrade",
	}
	for _, h := range forbidden {
		if !isForbiddenHeader(h) {
			t.Fatalf("isForbiddenHeader(%q) = false, want true", h)
		}
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
	}))
	defer srv.Close()

	for _, h := range []string{"X-Forwarded-For", "X-Real-IP", "Forwarded", "Connection", "Upgrade"} {
		pack := cloneKpMallPack(t)
		for i := range pack.Requests {
			if pack.Requests[i].ID == "mall.tag.list_all" {
				pack.Requests[i].Headers = map[string]string{h: "'1.2.3.4'"}
			}
		}
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		if _, err := exec.Execute(context.Background(), Principal{TenantID: "t1"}, "mall.tag.list_all", nil, nil, ""); err == nil {
			t.Fatalf("expected forbidden proxy/hop-by-hop header %q to be rejected", h)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 hits, got %d", hits.Load())
	}
}

func TestDLPUnmarshalableAndReflectPointersStructsArrays(t *testing.T) {
	pack := cloneKpMallPack(t)
	policy := buildDLPPolicy(pack, "mall.product", nil)

	// 1) jsonByteLen must return error on unmarshalable values (not 0)
	if _, err := jsonByteLen(map[string]any{"bad": math.NaN()}); err == nil {
		t.Fatalf("jsonByteLen(NaN) expected error, got nil")
	}

	// 2) sanitizeForLLM on unmarshalable values must still produce valid JSON <= maxBytes
	unmarshalable := map[string]any{
		"ok":         "hello",
		"bad_nan":    math.NaN(),
		"cost_price": "99.00",
	}
	sanBad := sanitizeForLLM(unmarshalable, policy, 20, 1024)
	encoded, err := json.Marshal(sanBad)
	if err != nil {
		t.Fatalf("sanitized output must be JSON-marshalable, got err: %v (val=%#v)", err, sanBad)
	}
	if len(encoded) > 1024 {
		t.Fatalf("sanitized output bytes %d > 1024", len(encoded))
	}

	// 3) Struct, pointer, fixed array, and cyclic pointer safety
	type itemStruct struct {
		ID         string      `json:"id"`
		CostPrice  string      `json:"cost_price"`
		DetailHTML string      `json:"detail_html"`
		Next       *itemStruct `json:"next,omitempty"`
		Ignored    string      `json:"-"`
	}
	nodeA := &itemStruct{
		ID:         "1",
		CostPrice:  "55.00",
		DetailHTML: "<p>secret-html</p>",
		Ignored:    "should-not-appear",
	}
	nodeA.Next = nodeA // cycle!

	arr := [2]*itemStruct{nodeA, {ID: "2", CostPrice: "66.00", DetailHTML: "<b>x</b>"}}
	sanArr := sanitizeForLLM(arr, policy, 20, 16384)
	arrOut, ok := sanArr.([]any)
	if !ok || len(arrOut) != 2 {
		t.Fatalf("sanitized array = %#v (%T), want []any len 2", sanArr, sanArr)
	}
	first := arrOut[0].(map[string]any)
	if first["cost_price"] != "***" {
		t.Fatalf("struct ptr cost_price = %v, want ***", first["cost_price"])
	}
	if first["detail_html"] != fmt.Sprintf("[opaque: %d bytes]", len("<p>secret-html</p>")) {
		t.Fatalf("struct ptr detail_html = %v", first["detail_html"])
	}
	if _, hasIgnored := first["Ignored"]; hasIgnored {
		t.Fatalf("json:\"-\" field should be omitted, got %v", first)
	}
	if first["next"] == nil {
		t.Fatalf("expected cyclic next field to hold safe marker, got nil")
	}
	if _, err := json.Marshal(sanArr); err != nil {
		t.Fatalf("cyclic struct output failed json.Marshal: %v", err)
	}

	// 4) deepCloneValue depth guard does not stack-overflow
	deep := map[string]any{"leaf": "ok"}
	for i := 0; i < 100; i++ {
		deep = map[string]any{"child": deep}
	}
	cloned := deepCloneValue(deep)
	if cloned == nil {
		t.Fatalf("deepCloneValue returned nil")
	}
}

func TestBodyIdempotencyRawExprPaginationAndFailClosedConfig(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1"}

	var gotBody map[string]any
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		raw, _ := io.ReadAll(r.Body)
		gotBody = nil
		if len(raw) > 0 {
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.UseNumber()
			_ = dec.Decode(&gotBody)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"id":"ok","records":[],"total":0}}`))
	}))
	defer srv.Close()

	// 1) body_field with req.Body == nil initializes JSON object body
	t.Run("body_field_with_nil_body", func(t *testing.T) {
		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests, bizpack.Request{
			APIVersion:  bizpack.APIVersionV02,
			Kind:        bizpack.KindRequest,
			ID:          "mall.test.nil_body_idem",
			Effect:      "write",
			Method:      "POST",
			Path:        "/admin/test/idem",
			Idempotency: &bizpack.IdempotencySpec{Mode: "body_field", Key: "reqId"},
		})
		exec, err := NewRequestExecutor(pack, RuntimeConfig{BaseURL: srv.URL, AllowPrivateNet: true}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}
		if _, err := exec.Execute(ctx, principal, "mall.test.nil_body_idem", nil, nil, "idem-nil-1"); err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if gotBody == nil || gotBody["reqId"] != "idem-nil-1" {
			t.Fatalf("gotBody = %#v, want reqId=idem-nil-1", gotBody)
		}
	})

	// 2) body_field with raw_expr: non-map errors, conflicting existing value errors, pagination injected
	t.Run("raw_expr_body_field_and_pagination", func(t *testing.T) {
		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests, bizpack.Request{
			APIVersion:  bizpack.APIVersionV02,
			Kind:        bizpack.KindRequest,
			ID:          "mall.test.raw_body_idem_page",
			Effect:      "write",
			Method:      "POST",
			Path:        "/admin/test/raw",
			Pagination:  "mall.kp_post_page",
			Idempotency: &bizpack.IdempotencySpec{Mode: "body_field", Key: "reqId"},
			Body:        &bizpack.RequestBody{RawExpr: "params.payload"},
		})
		exec, err := NewRequestExecutor(pack, RuntimeConfig{BaseURL: srv.URL, AllowPrivateNet: true}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}

		// Non-map raw_expr must error
		if _, err := exec.Execute(ctx, principal, "mall.test.raw_body_idem_page", map[string]any{
			"payload": []any{"not-a-map"},
		}, nil, "idem-1"); err == nil {
			t.Fatalf("expected error when raw_expr returns non-map with body_field idempotency")
		}

		// Conflicting existing reqId must error
		if _, err := exec.Execute(ctx, principal, "mall.test.raw_body_idem_page", map[string]any{
			"payload": map[string]any{"reqId": "different-key"},
		}, nil, "idem-1"); err == nil {
			t.Fatalf("expected error when body_field idempotency key conflicts with existing payload value")
		}

		// Empty existing reqId + pageSize=9999 -> injects reqId and clamps pageSize=100
		if _, err := exec.Execute(ctx, principal, "mall.test.raw_body_idem_page", map[string]any{
			"payload":  map[string]any{"reqId": "", "name": "ok"},
			"pageSize": 9999,
		}, nil, "idem-2"); err != nil {
			t.Fatalf("Execute valid raw_expr failed: %v", err)
		}
		if gotBody["reqId"] != "idem-2" {
			t.Fatalf("reqId = %v, want idem-2", gotBody["reqId"])
		}
		if ps, ok := gotBody["pageSize"].(json.Number); !ok || ps.String() != "100" {
			t.Fatalf("raw_expr pageSize = %v (%T), want clamped 100", gotBody["pageSize"], gotBody["pageSize"])
		}
	})

	// 3) asInt64 overflow & NaN/Inf safety
	t.Run("asInt64_overflow_guards", func(t *testing.T) {
		badVals := []any{
			uint64(math.MaxUint64),
			uint64(math.MaxInt64) + 1,
			math.NaN(),
			math.Inf(1),
			math.Inf(-1),
			float64(1 << 63),
			float64(-1e20),
		}
		for _, v := range badVals {
			if n, ok := asInt64(v); ok {
				t.Fatalf("asInt64(%v [%T]) = (%d, true), want (_, false)", v, v, n)
			}
		}
		if n, ok := asInt64(uint64(math.MaxInt64)); !ok || n != math.MaxInt64 {
			t.Fatalf("asInt64(MaxInt64 uint64) = (%d, %v), want (MaxInt64, true)", n, ok)
		}
	})

	// 4) Unknown HeadersProfile / Pagination must fail-closed with zero requests
	t.Run("unknown_headers_profile_and_pagination_fail_closed", func(t *testing.T) {
		before := hits.Load()
		pack := cloneKpMallPack(t)
		pack.Requests = append(pack.Requests,
			bizpack.Request{
				APIVersion:     bizpack.APIVersionV02,
				Kind:           bizpack.KindRequest,
				ID:             "mall.test.bad_profile",
				Effect:         "read",
				Method:         "GET",
				Path:           "/admin/test/1",
				HeadersProfile: "mall.nonexistent_profile",
			},
			bizpack.Request{
				APIVersion: bizpack.APIVersionV02,
				Kind:       bizpack.KindRequest,
				ID:         "mall.test.bad_pagination",
				Effect:     "read",
				Method:     "GET",
				Path:       "/admin/test/2",
				Pagination: "mall.nonexistent_page",
			},
		)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{BaseURL: srv.URL, AllowPrivateNet: true}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor: %v", err)
		}
		if _, err := exec.Execute(ctx, principal, "mall.test.bad_profile", nil, nil, ""); err == nil {
			t.Fatalf("expected error for unknown headers_profile")
		}
		if _, err := exec.Execute(ctx, principal, "mall.test.bad_pagination", nil, nil, ""); err == nil {
			t.Fatalf("expected error for unknown pagination")
		}
		if hits.Load() != before {
			t.Fatalf("expected 0 hits for unknown profile/pagination, got %d", hits.Load()-before)
		}
	})
}

func TestPathTemplateDotSegmentsHeaderRFC7230AndExtraBlockedIPs(t *testing.T) {
	base, err := url.Parse("https://api.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, badTpl := range []string{"/admin/../secret", "/admin/./secret", "/admin/{}", "/admin/{a{b}}"} {
		if _, err := buildRequestURL(base, badTpl, map[string]string{"a": "1"}); err == nil {
			t.Fatalf("buildRequestURL(%q) expected error, got nil", badTpl)
		}
	}

	// RFC 7230 header name and value validation
	for _, badName := range []string{"X Bad", "X:Bad", "X\tBad", "X(Bad)", "中文头", ""} {
		if err := validateHeaderKV(badName, "ok"); err == nil {
			t.Fatalf("validateHeaderKV name=%q expected error", badName)
		}
	}
	for _, badVal := range []string{"a\x01b", "a\x7fb", "a\x1bb", "a\rb", "a\nb", "a\x00b"} {
		if err := validateHeaderKV("X-Custom", badVal); err == nil {
			t.Fatalf("validateHeaderKV val=%q expected error", badVal)
		}
	}
	if err := validateHeaderKV("X-Custom_1.0", "val\tok"); err != nil {
		t.Fatalf("expected valid RFC7230 header with tab value to pass, got: %v", err)
	}

	// Extra IPv6 special ranges
	for _, ipStr := range []string{"fec0::1", "2002:c000:0201::1", "2001:0000:4136:e378::1"} {
		if !isBlockedIP(net.ParseIP(ipStr)) {
			t.Fatalf("isBlockedIP(%q) = false, want true", ipStr)
		}
	}
}

func TestContextCancelNotSchemaDriftAndNoContent204(t *testing.T) {
	pack := cloneKpMallPack(t)
	pack.Requests = append(pack.Requests, bizpack.Request{
		APIVersion: bizpack.APIVersionV02,
		Kind:       bizpack.KindRequest,
		ID:         "mall.test.no_content",
		Effect:     "write",
		Method:     "DELETE",
		Path:       "/admin/test/delete",
		Envelope:   "mall.empty_204",
	})
	pack.Shared[0].Envelopes["empty_204"] = bizpack.EnvelopeDef{
		Success: "resp.status == 204",
		Data:    "",
	}

	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         "https://api.example.com",
		AllowPrivateNet: true,
	}, nil)
	if err != nil {
		t.Fatalf("NewRequestExecutor: %v", err)
	}

	// 1) Pre-canceled context during processResponse must NOT become ErrSchemaDrift
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	req := exec.requests["mall.tag.list_all"]
	_, err = exec.processResponse(canceledCtx, req, 200, http.Header{"Content-Type": {"application/json"}}, []byte(`{"code":0,"data":[]}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled processResponse err = %v, want context.Canceled", err)
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		t.Fatalf("canceled context must not be classified as *UpstreamError: %+v", ue)
	}

	// 2) 204 No Content with empty body and empty envDef.Data returns Data == nil, err == nil
	req204 := exec.requests["mall.test.no_content"]
	res204, err := exec.processResponse(context.Background(), req204, http.StatusNoContent, http.Header{}, nil)
	if err != nil {
		t.Fatalf("204 No Content failed: %v", err)
	}
	if res204.Data != nil {
		t.Fatalf("204 No Content Data = %#v, want nil", res204.Data)
	}
}

func TestDLPBudgetRecursiveTrimMaxRowsAndManyKeys(t *testing.T) {
	pack := cloneKpMallPack(t)
	policy := buildDLPPolicy(pack, "mall.product", nil)

	// 1) Nested slice obeys passed maxRows (3), not hardcoded 20
	rows := make([]any, 10)
	for i := range rows {
		rows[i] = map[string]any{"id": fmt.Sprintf("p-%d", i), "cost_price": "10.00"}
	}
	nested := map[string]any{"records": rows, "meta": "ok"}
	sanNested := sanitizeForLLM(nested, policy, 3, 16384).(map[string]any)
	trimmedRecs := sanNested["records"].([]any)
	if len(trimmedRecs) != 3 {
		t.Fatalf("nested records len = %d, want 3 (respecting maxRows)", len(trimmedRecs))
	}

	// 2) Large nested records exceeding maxBytes is recursively trimmed instead of deleted
	bigRows := make([]any, 20)
	for i := range bigRows {
		bigRows[i] = map[string]any{
			"id":   fmt.Sprintf("p-%02d", i),
			"desc": strings.Repeat("x", 1000),
		}
	}
	wrapped := map[string]any{"meta": "keep", "records": bigRows}
	sanWrapped := sanitizeForLLM(wrapped, policy, 20, 4096).(map[string]any)
	if sanWrapped["meta"] != "keep" {
		t.Fatalf("meta = %v, want keep", sanWrapped["meta"])
	}
	keptRecs, ok := sanWrapped["records"].([]any)
	if !ok || len(keptRecs) == 0 {
		t.Fatalf("expected non-empty recursively trimmed records slice, got %#v", sanWrapped["records"])
	}
	rawWrapped, err := json.Marshal(sanWrapped)
	if err != nil || len(rawWrapped) > 4096 {
		t.Fatalf("wrapped budget violated: len=%d err=%v", len(rawWrapped), err)
	}

	// 3) 15,000 tiny keys completes quickly with incremental estimation
	manyKeys := make(map[string]any, 15000)
	for i := 0; i < 15000; i++ {
		manyKeys[fmt.Sprintf("k_%05d", i)] = "v"
	}
	start := time.Now()
	sanMany := sanitizeForLLM(manyKeys, policy, 20, 4096).(map[string]any)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("15000-key trimMapToBudget took %v, expected < 500ms", elapsed)
	}
	rawMany, err := json.Marshal(sanMany)
	if err != nil || len(rawMany) > 4096 || len(sanMany) == 0 {
		t.Fatalf("manyKeys budget invalid: keys=%d bytes=%d err=%v", len(sanMany), len(rawMany), err)
	}
}
