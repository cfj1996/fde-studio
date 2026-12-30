package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type staticTokenProvider struct {
	token string
	err   error
	calls atomic.Int32
}

func (s *staticTokenProvider) AccessToken(_ context.Context, _ Principal, _ string) (string, error) {
	s.calls.Add(1)
	if s.err != nil {
		return "", s.err
	}
	return s.token, nil
}

func cloneKpMallPack(t *testing.T) *bizpack.Pack {
	t.Helper()
	p, _ := mustLoadKpMallPack(t)
	return p
}

func TestHTTPSandboxSSRFRedirectAndResponseLimit(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	t.Run("path_params_rejects_traversal_and_special_chars", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"prod_id":"1","prod_nm":"ok","min_prc":100,"sale_sts":1}}`))
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		badParams := []string{
			"../reset",
			"..",
			".",
			"%2f",
			"1;jsessionid=x",
			"a?b=c",
			"a#f",
			"a/b",
			`a\b`,
			"123\x004",
			"123\r\n4",
			"123 4",
			"123\t4",
			"",
		}
		for _, bad := range badParams {
			_, err := exec.Execute(ctx, principal, "mall.product.raw_detail", map[string]any{"id": bad}, nil, "")
			if err == nil {
				t.Fatalf("Execute with unsafe path param %q unexpectedly succeeded", bad)
			}
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 upstream hits for unsafe path params, got %d", got)
		}
	})

	t.Run("blocks_302_redirect_to_metadata", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		_, err = exec.Execute(ctx, principal, "mall.tag.list_all", nil, nil, "")
		if err == nil {
			t.Fatalf("expected redirect to be rejected, got nil error")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "redirect") {
			t.Fatalf("expected redirect error message, got: %v", err)
		}
	})

	t.Run("default_allow_private_net_false_blocks_loopback_and_localhost", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		for _, baseURL := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
			exec, err := NewRequestExecutor(pack, RuntimeConfig{
				BaseURL:         baseURL,
				AllowPrivateNet: false,
			}, nil)
			if err != nil {
				t.Fatalf("NewRequestExecutor(%q) failed: %v", baseURL, err)
			}
			_, err = exec.Execute(ctx, principal, "mall.tag.list_all", nil, nil, "")
			if err == nil {
				t.Fatalf("expected private/loopback URL %q to be blocked by Dialer.Control", baseURL)
			}
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 upstream hits when AllowPrivateNet=false, got %d", got)
		}
	})

	t.Run("isBlockedIP_matrix", func(t *testing.T) {
		blocked := []string{
			"127.0.0.1",
			"127.0.0.2",
			"10.0.0.1",
			"10.255.255.254",
			"172.16.0.1",
			"172.31.255.254",
			"192.168.0.1",
			"192.168.1.100",
			"169.254.169.254",
			"100.100.100.200",
			"0.0.0.0",
			"::1",
			"fc00::1",
			"fd00::1",
			"::ffff:127.0.0.1",
			"::ffff:169.254.169.254",
			"::ffff:10.0.0.1",
			"fe80::1",
			"::",
		}
		for _, s := range blocked {
			ip := net.ParseIP(s)
			if ip == nil {
				t.Fatalf("failed to parse test IP %q", s)
			}
			if !isBlockedIP(ip) {
				t.Fatalf("isBlockedIP(%q) = false, want true", s)
			}
		}

		allowed := []string{
			"8.8.8.8",
			"1.1.1.1",
			"2606:4700:4700::1111",
		}
		for _, s := range allowed {
			ip := net.ParseIP(s)
			if ip == nil {
				t.Fatalf("failed to parse test IP %q", s)
			}
			if isBlockedIP(ip) {
				t.Fatalf("isBlockedIP(%q) = true, want false", s)
			}
		}
	})

	t.Run("response_exceeding_max_response_bytes_is_rejected", func(t *testing.T) {
		const maxLimit = 2 * 1024 * 1024
		oversized := `{"code":0,"data":{"pad":"` + strings.Repeat("a", maxLimit+1) + `"}}`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, oversized)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		_, err = exec.Execute(ctx, principal, "mall.tag.list_all", nil, nil, "")
		if err == nil {
			t.Fatalf("expected error for oversized response (>2 MiB), got nil")
		}
	})

	t.Run("forbidden_declared_headers_rejected_zero_requests", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":[]}`))
		}))
		defer srv.Close()

		for _, forbidden := range []string{"Authorization", "Host", "Cookie", "Transfer-Encoding", "Content-Length"} {
			pack := cloneKpMallPack(t)
			for i := range pack.Requests {
				if pack.Requests[i].ID == "mall.tag.list_all" {
					pack.Requests[i].Headers = map[string]string{
						forbidden: "'evil'",
					}
				}
			}
			exec, err := NewRequestExecutor(pack, RuntimeConfig{
				BaseURL:         srv.URL,
				AllowPrivateNet: true,
			}, nil)
			if err != nil {
				t.Fatalf("NewRequestExecutor failed: %v", err)
			}
			_, err = exec.Execute(ctx, principal, "mall.tag.list_all", nil, nil, "")
			if err == nil {
				t.Fatalf("expected forbidden header %q to be rejected", forbidden)
			}
		}
		if got := hits.Load(); got != 0 {
			t.Fatalf("expected 0 upstream hits for forbidden headers, got %d", got)
		}
	})
}

func TestRequestExecutorSearchCodecMappingAndDLP(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	detailHTML := "<p>" + strings.Repeat("商详内容", 15000) + "</p>" // > 50KB UTF-8

	t.Run("search_omit_if_null_clamp_headers_mapping_and_dlp", func(t *testing.T) {
		var capturedBody map[string]any
		var capturedClientType, capturedShopID string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/admin/product/page" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			capturedClientType = r.Header.Get("X-Client-Type")
			capturedShopID = r.Header.Get("X-Shop-Id")

			rawReq, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				return
			}
			dec := json.NewDecoder(strings.NewReader(string(rawReq)))
			dec.UseNumber()
			if err := dec.Decode(&capturedBody); err != nil {
				t.Errorf("decode request body: %v", err)
				return
			}

			w.Header().Set("Content-Type", "application/json")
			respPayload := map[string]any{
				"code": 0,
				"data": map[string]any{
					"records": []map[string]any{
						{
							"prod_id":     "1874938291047281664",
							"prod_nm":     "纯棉T恤",
							"min_prc":     19900,
							"cost_prc":    5000,
							"sale_sts":    1,
							"detail_html": detailHTML,
						},
					},
					"total": 1,
				},
			}
			_ = json.NewEncoder(w).Encode(respPayload)
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		res, err := exec.Execute(ctx, principal, "mall.product.search", map[string]any{
			"keyword":  "纯棉",
			"pageSize": 9999,
		}, map[string]any{
			"shop_id": "shop-99",
		}, "")
		if err != nil {
			t.Fatalf("Execute(mall.product.search) failed: %v", err)
		}

		if capturedClientType != "fde-agent" {
			t.Fatalf("X-Client-Type = %q, want %q", capturedClientType, "fde-agent")
		}
		if capturedShopID != "shop-99" {
			t.Fatalf("X-Shop-Id = %q, want %q", capturedShopID, "shop-99")
		}
		if _, exists := capturedBody["saleSts"]; exists {
			t.Fatalf("expected omitted status (saleSts) to be absent due to omit_if_null, got %v", capturedBody)
		}
		if _, exists := capturedBody["categoryIds"]; exists {
			t.Fatalf("expected omitted category_ids (categoryIds) to be absent due to omit_if_null, got %v", capturedBody)
		}
		if capturedBody["keyword"] != "纯棉" {
			t.Fatalf("keyword = %v, want 纯棉", capturedBody["keyword"])
		}
		if gotSize, ok := capturedBody["pageSize"].(json.Number); !ok || gotSize.String() != "100" {
			t.Fatalf("pageSize = %v (%T), want 100 (clamped)", capturedBody["pageSize"], capturedBody["pageSize"])
		}

		if res.Total == nil || *res.Total != 1 {
			t.Fatalf("Total = %v, want 1", res.Total)
		}

		rows, ok := res.Data.([]any)
		if !ok || len(rows) != 1 {
			t.Fatalf("Data = %#v (%T), want []any of len 1", res.Data, res.Data)
		}
		item, ok := rows[0].(map[string]any)
		if !ok {
			t.Fatalf("Data[0] = %T, want map[string]any", rows[0])
		}
		if item["id"] != "1874938291047281664" ||
			item["name"] != "纯棉T恤" ||
			item["price"] != "199.00" ||
			item["cost_price"] != "50.00" ||
			item["status"] != "on_sale" ||
			item["detail_html"] != detailHTML {
			t.Fatalf("decoded Data[0] mismatch: id=%v name=%v price=%v cost_price=%v status=%v detail_len=%d",
				item["id"], item["name"], item["price"], item["cost_price"], item["status"], len(fmt.Sprint(item["detail_html"])))
		}

		// Verify LLMPreview DLP redaction and opaque folding without mutating Data
		previewRows, ok := res.LLMPreview.([]any)
		if !ok || len(previewRows) != 1 {
			t.Fatalf("LLMPreview = %#v (%T), want []any of len 1", res.LLMPreview, res.LLMPreview)
		}
		pItem, ok := previewRows[0].(map[string]any)
		if !ok {
			t.Fatalf("LLMPreview[0] = %T, want map[string]any", previewRows[0])
		}
		if pItem["cost_price"] != "***" {
			t.Fatalf("LLMPreview[0].cost_price = %v, want ***", pItem["cost_price"])
		}
		wantOpaque := fmt.Sprintf("[opaque: %d bytes]", len(detailHTML))
		if pItem["detail_html"] != wantOpaque {
			t.Fatalf("LLMPreview[0].detail_html = %q, want %q", pItem["detail_html"], wantOpaque)
		}
		previewBytes, err := json.Marshal(res.LLMPreview)
		if err != nil {
			t.Fatalf("marshal LLMPreview: %v", err)
		}
		if len(previewBytes) > 16384 {
			t.Fatalf("LLMPreview serialized size %d exceeds 16384", len(previewBytes))
		}
	})

	t.Run("llm_preview_trims_max_rows_and_max_bytes_and_nested_slices", func(t *testing.T) {
		var bigMode atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			records := make([]map[string]any, 25)
			namePad := ""
			if bigMode.Load() {
				namePad = strings.Repeat("描述", 300) // ~1.8KB per row, 25 rows ~48KB (<2MB, >16KB)
			}
			for i := range records {
				records[i] = map[string]any{
					"prod_id":     fmt.Sprintf("187493829104728%04d", i),
					"prod_nm":     fmt.Sprintf("商品-%02d-%s", i, namePad),
					"min_prc":     19900,
					"cost_prc":    5000,
					"sale_sts":    1,
					"detail_html": "<p>rich-detail</p>",
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"records": records,
					"total":   25,
				},
			})
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		// Case 1: 25 compact rows -> trimmed strictly to llm_max_rows (20)
		resCompact, err := exec.Execute(ctx, principal, "mall.product.search", map[string]any{"keyword": "商品"}, nil, "")
		if err != nil {
			t.Fatalf("Execute (compact 25 rows) failed: %v", err)
		}
		if len(resCompact.Data.([]any)) != 25 {
			t.Fatalf("Data len = %d, want 25", len(resCompact.Data.([]any)))
		}
		compactPreview := resCompact.LLMPreview.([]any)
		if len(compactPreview) != 20 {
			t.Fatalf("compact LLMPreview rows = %d, want exactly 20 (llm_max_rows)", len(compactPreview))
		}

		// Case 2: 25 large rows -> trimmed strictly below llm_max_bytes (16384)
		bigMode.Store(true)
		res, err := exec.Execute(ctx, principal, "mall.product.search", map[string]any{"keyword": "商品"}, nil, "")
		if err != nil {
			t.Fatalf("Execute (large 25 rows) failed: %v", err)
		}
		allRows := res.Data.([]any)
		if len(allRows) != 25 {
			t.Fatalf("Data len = %d, want 25", len(allRows))
		}
		previewRows, ok := res.LLMPreview.([]any)
		if !ok {
			t.Fatalf("LLMPreview = %T, want []any", res.LLMPreview)
		}
		if len(previewRows) == 0 || len(previewRows) >= 20 {
			t.Fatalf("expected large LLMPreview rows to be byte-trimmed below 20, got %d", len(previewRows))
		}
		rawPreview, err := json.Marshal(res.LLMPreview)
		if err != nil {
			t.Fatalf("marshal LLMPreview: %v", err)
		}
		if len(rawPreview) > 16384 {
			t.Fatalf("LLMPreview bytes = %d, want <= 16384", len(rawPreview))
		}

		// Verify recursive DLP covers nested []any and []map[string]any leaf fields
		policy := buildDLPPolicy(pack, "mall.product", nil)
		nestedInput := map[string]any{
			"groups": []any{
				map[string]any{
					"items": []map[string]any{
						{
							"id":          "1",
							"cost_price":  "88.00",
							"detail_html": "<p>secret-rich-text</p>",
						},
					},
				},
			},
			"flat_list": []map[string]any{
				{
					"cost_price":  "12.34",
					"detail_html": "<div>abc</div>",
				},
			},
		}
		sanitized := sanitizeForLLM(nestedInput, policy, 20, 16384).(map[string]any)

		// Original input must remain untouched
		origFlat := nestedInput["flat_list"].([]map[string]any)[0]
		if origFlat["cost_price"] != "12.34" {
			t.Fatalf("sanitizeForLLM mutated original input: %v", origFlat)
		}

		sanGroups := sanitized["groups"].([]any)
		sanGroup0 := sanGroups[0].(map[string]any)
		sanItems := sanGroup0["items"].([]map[string]any)
		if sanItems[0]["cost_price"] != "***" {
			t.Fatalf("nested []any -> []map[string]any cost_price = %v, want ***", sanItems[0]["cost_price"])
		}
		if sanItems[0]["detail_html"] != fmt.Sprintf("[opaque: %d bytes]", len("<p>secret-rich-text</p>")) {
			t.Fatalf("nested []any -> []map[string]any detail_html = %v", sanItems[0]["detail_html"])
		}

		sanFlat := sanitized["flat_list"].([]map[string]any)
		if sanFlat[0]["cost_price"] != "***" {
			t.Fatalf("nested []map[string]any cost_price = %v, want ***", sanFlat[0]["cost_price"])
		}
		if sanFlat[0]["detail_html"] != fmt.Sprintf("[opaque: %d bytes]", len("<div>abc</div>")) {
			t.Fatalf("nested []map[string]any detail_html = %v", sanFlat[0]["detail_html"])
		}
	})

	t.Run("raw_detail_keep_raw_deep_copies_wire_json", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/product/1874938291047281664" {
				http.Error(w, "wrong path", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"prod_id":     "1874938291047281664",
					"prod_nm":     "纯棉T恤",
					"min_prc":     19900,
					"cost_prc":    5000,
					"sale_sts":    1,
					"detail_html": detailHTML,
					"img_list": []map[string]any{
						{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": 1},
					},
					"ver":          7,
					"legacy_extra": "preserve-me",
				},
			})
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		res, err := exec.Execute(ctx, principal, "mall.product.raw_detail", map[string]any{
			"id": "1874938291047281664",
		}, nil, "")
		if err != nil {
			t.Fatalf("Execute(raw_detail) failed: %v", err)
		}

		if res.Raw == nil {
			t.Fatalf("expected non-nil Raw for keep_raw: true")
		}
		if res.Raw["prod_id"] != "1874938291047281664" || res.Raw["legacy_extra"] != "preserve-me" {
			t.Fatalf("Raw missing wire fields: %v", res.Raw)
		}
		if res.Raw["min_prc"] != int64(19900) {
			t.Fatalf("Raw[min_prc] = %v (%T), want int64(19900)", res.Raw["min_prc"], res.Raw["min_prc"])
		}
		if res.Raw["detail_html"] != detailHTML {
			t.Fatalf("Raw[detail_html] was corrupted or truncated, len=%d", len(fmt.Sprint(res.Raw["detail_html"])))
		}

		// Verify deep copy independence between Data, LLMPreview, and Raw
		dataMap := res.Data.(map[string]any)
		imgs := dataMap["images"].([]any)
		imgs[0].(map[string]any)["url"] = "mutated"
		rawImgs := res.Raw["img_list"].([]any)
		if rawImgs[0].(map[string]any)["url"] != "https://cdn.example.com/1.png" {
			t.Fatalf("mutating Data affected Raw; expected deep copy")
		}

		previewMap := res.LLMPreview.(map[string]any)
		if previewMap["cost_price"] != "***" {
			t.Fatalf("LLMPreview[cost_price] = %v, want ***", previewMap["cost_price"])
		}
		if previewMap["detail_html"] != fmt.Sprintf("[opaque: %d bytes]", len(detailHTML)) {
			t.Fatalf("LLMPreview[detail_html] = %v, want opaque summary", previewMap["detail_html"])
		}
		if res.Raw["detail_html"] != detailHTML {
			t.Fatalf("LLMPreview affected Raw[detail_html]")
		}
	})
}

func TestRequestExecutorEnvelopeErrorsAndReadOnlyKillSwitch(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	t.Run("envelope_error_classification_and_html_502", func(t *testing.T) {
		var mode atomic.Value
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			switch mode.Load().(string) {
			case "code401":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":401,"msg":"登录态已过期"}`))
			case "code409":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":409,"msg":"数据已被他人修改"}`))
			case "html502":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`<html><body>Bad Gateway</body></html>`))
			case "corrupt_json":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":0,"data":`))
			case "missing_code":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"unexpected":"shape"}`))
			}
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		cases := []struct {
			mode          string
			wantCat       ErrorCategory
			wantRetryable bool
			wantStatus    int
		}{
			{mode: "code401", wantCat: ErrAuthExpired, wantRetryable: false, wantStatus: 200},
			{mode: "code409", wantCat: ErrConflict, wantRetryable: false, wantStatus: 200},
			{mode: "html502", wantCat: ErrUpstream, wantRetryable: true, wantStatus: 502},
			{mode: "corrupt_json", wantCat: ErrSchemaDrift, wantRetryable: false, wantStatus: 200},
			{mode: "missing_code", wantCat: ErrSchemaDrift, wantRetryable: false, wantStatus: 200},
		}

		for _, tc := range cases {
			mode.Store(tc.mode)
			_, err := exec.Execute(ctx, principal, "mall.tag.list_all", nil, nil, "")
			if err == nil {
				t.Fatalf("case %s: expected error, got nil", tc.mode)
			}
			var ue *UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("case %s: expected *UpstreamError, got %T: %v", tc.mode, err, err)
			}
			if ue.Category != tc.wantCat || ue.Retryable != tc.wantRetryable || ue.Status != tc.wantStatus {
				t.Fatalf("case %s: got %+v, want category=%s retryable=%v status=%d",
					tc.mode, ue, tc.wantCat, tc.wantRetryable, tc.wantStatus)
			}
		}
	})

	t.Run("kill_switch_readonly_and_disabled", func(t *testing.T) {
		var writeHits, readHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/admin/product/save" {
				writeHits.Add(1)
				_, _ = w.Write([]byte(`{"code":0,"data":{"id":"1"}}`))
				return
			}
			readHits.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"records":[],"total":0}}`))
		}))
		defer srv.Close()

		pack := cloneKpMallPack(t)

		// ReadOnly blocks write before HTTP, allows read
		ksRO := &staticKillSwitch{mode: KillSwitchReadOnly}
		execRO, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			KillSwitch:      ksRO,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}

		if _, err := execRO.Execute(ctx, principal, "mall.product.save_full", map[string]any{
			"payload": map[string]any{"prod_nm": "test"},
		}, nil, "idem-1"); err == nil {
			t.Fatalf("expected KillSwitchReadOnly to block effect:write request")
		}
		if writeHits.Load() != 0 {
			t.Fatalf("expected 0 write hits under KillSwitchReadOnly, got %d", writeHits.Load())
		}

		if _, err := execRO.Execute(ctx, principal, "mall.product.search", map[string]any{}, nil, ""); err != nil {
			t.Fatalf("expected KillSwitchReadOnly to allow effect:read request, got: %v", err)
		}
		if readHits.Load() != 1 {
			t.Fatalf("expected 1 read hit under KillSwitchReadOnly, got %d", readHits.Load())
		}

		// Disabled blocks all requests
		ksDis := &staticKillSwitch{mode: KillSwitchDisabled}
		execDis, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
			KillSwitch:      ksDis,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		if _, err := execDis.Execute(ctx, principal, "mall.product.search", map[string]any{}, nil, ""); err == nil {
			t.Fatalf("expected KillSwitchDisabled to block read request")
		}
		if _, err := execDis.Execute(ctx, principal, "mall.product.save_full", map[string]any{
			"payload": map[string]any{"prod_nm": "test"},
		}, nil, "idem-2"); err == nil {
			t.Fatalf("expected KillSwitchDisabled to block write request")
		}
		if readHits.Load() != 1 || writeHits.Load() != 0 {
			t.Fatalf("expected no additional HTTP hits under KillSwitchDisabled, got read=%d write=%d", readHits.Load(), writeHits.Load())
		}
	})

	t.Run("idempotency_header_and_none_modes", func(t *testing.T) {
		var gotHeader string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotHeader = r.Header.Get("X-Request-Id")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":"p-100"}}`))
		}))
		defer srv.Close()

		// mode: header -> forwards non-empty idempotencyKey
		pack := cloneKpMallPack(t)
		exec, err := NewRequestExecutor(pack, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		if _, err := exec.Execute(ctx, principal, "mall.product.save_full", map[string]any{
			"payload": map[string]any{"prod_nm": "A"},
		}, nil, "idem-key-123"); err != nil {
			t.Fatalf("Execute(save_full) failed: %v", err)
		}
		if gotHeader != "idem-key-123" {
			t.Fatalf("X-Request-Id = %q, want %q", gotHeader, "idem-key-123")
		}

		// mode: none -> does not forward idempotencyKey
		packNone := cloneKpMallPack(t)
		for i := range packNone.Requests {
			if packNone.Requests[i].ID == "mall.product.save_full" {
				packNone.Requests[i].Idempotency = &bizpack.IdempotencySpec{Mode: "none", Key: "X-Request-Id"}
			}
		}
		execNone, err := NewRequestExecutor(packNone, RuntimeConfig{
			BaseURL:         srv.URL,
			AllowPrivateNet: true,
		}, nil)
		if err != nil {
			t.Fatalf("NewRequestExecutor failed: %v", err)
		}
		gotHeader = ""
		if _, err := execNone.Execute(ctx, principal, "mall.product.save_full", map[string]any{
			"payload": map[string]any{"prod_nm": "B"},
		}, nil, "idem-key-should-not-send"); err != nil {
			t.Fatalf("Execute(save_full mode=none) failed: %v", err)
		}
		if gotHeader != "" {
			t.Fatalf("expected empty X-Request-Id when idempotency.mode=none, got %q", gotHeader)
		}
	})
}

func TestFetchPermissionKeys(t *testing.T) {
	ctx := context.Background()
	principal := Principal{TenantID: "t1", FDEUserID: "u1", SessionID: "s1"}

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/admin/auth/permission-keys" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"user_id":"kp_u_9001","permission_keys":["product:create","price:set"]}}`))
	}))
	defer srv.Close()

	tokens := &staticTokenProvider{token: "tok-secret-123"}
	pack := cloneKpMallPack(t)
	exec, err := NewRequestExecutor(pack, RuntimeConfig{
		BaseURL:         srv.URL,
		AllowPrivateNet: true,
		Tokens:          tokens,
	}, nil)
	if err != nil {
		t.Fatalf("NewRequestExecutor failed: %v", err)
	}

	userID, keys, err := exec.FetchPermissionKeys(ctx, principal)
	if err != nil {
		t.Fatalf("FetchPermissionKeys failed: %v", err)
	}
	if gotAuth != "Bearer tok-secret-123" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer tok-secret-123")
	}
	if userID != "kp_u_9001" {
		t.Fatalf("upstreamUserID = %q, want %q", userID, "kp_u_9001")
	}
	wantKeys := []string{"product:create", "price:set"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("keys = %v, want %v", keys, wantKeys)
	}
	if tokens.calls.Load() != 1 {
		t.Fatalf("TokenProvider calls = %d, want 1", tokens.calls.Load())
	}
}
