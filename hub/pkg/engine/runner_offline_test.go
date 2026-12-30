package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func TestOfflineSamplesDecoderAndEnvelope(t *testing.T) {
	ctx := context.Background()
	pack := cloneKpMallPack(t)

	// Add an envelope-less request to verify 204 No Content empty body handling cleanly.
	packNoEnv := cloneKpMallPack(t)
	packNoEnv.Manifest.Defaults.Envelope = ""
	packNoEnv.Requests = append(packNoEnv.Requests, bizpack.Request{
		APIVersion: bizpack.APIVersionV02,
		Kind:       bizpack.KindRequest,
		ID:         "mall.health.ping",
		Effect:     "read",
		Method:     "GET",
		Path:       "/admin/ping",
	})

	t.Run("kp_mall_search_detail_and_envelope_errors", func(t *testing.T) {
		samples := []OfflineSample{
			{
				Name:      "product_search_fen_snowflake_enum_and_total",
				RequestID: "mall.product.search",
				Status:    200,
				Headers:   map[string]string{"Content-Type": "application/json"},
				RawBody: `{
					"code": 0,
					"data": {
						"total": 42,
						"records": [
							{
								"prod_id": "1874938291047281664",
								"spu_cd": "SPU-001",
								"prod_nm": "纯棉T恤",
								"min_prc": 19900,
								"cost_prc": 5000,
								"sale_sts": 1,
								"ver": 7
							}
						]
					}
				}`,
				ExpectDecoded: map[string]any{
					"total": 42,
					"items": []map[string]any{
						{
							"id":         "1874938291047281664",
							"spu_code":   "SPU-001",
							"name":       "纯棉T恤",
							"price":      "199.00",
							"cost_price": "50.00",
							"status":     "on_sale",
							"version":    7,
						},
					},
				},
			},
			{
				Name:      "product_raw_detail_decode",
				RequestID: "mall.product.raw_detail",
				Status:    200,
				Headers:   map[string]string{"Content-Type": "application/json"},
				RawBody: `{
					"code": 0,
					"data": {
						"prod_id": "1874938291047281664",
						"prod_nm": "纯棉T恤",
						"min_prc": 29950,
						"sale_sts": 0,
						"ver": 3
					}
				}`,
				ExpectDecoded: map[string]any{
					"id":      "1874938291047281664",
					"name":    "纯棉T恤",
					"price":   "299.50",
					"status":  "off_sale",
					"version": int64(3),
				},
			},
			{
				Name:        "envelope_code_401_auth_expired",
				RequestID:   "mall.product.raw_detail",
				Status:      200,
				Headers:     map[string]string{"Content-Type": "application/json"},
				RawBody:     `{"code":401,"msg":"token expired"}`,
				ExpectError: string(ErrAuthExpired),
			},
			{
				Name:        "envelope_code_409_conflict",
				RequestID:   "mall.product.save_full",
				Status:      200,
				Headers:     map[string]string{"Content-Type": "application/json"},
				RawBody:     `{"code":409,"msg":"optimistic lock conflict"}`,
				ExpectError: string(ErrConflict),
			},
			{
				Name:        "http_502_html_retryable_upstream",
				RequestID:   "mall.product.search",
				Status:      502,
				Headers:     map[string]string{"Content-Type": "text/html; charset=utf-8"},
				RawBody:     `<html><body><h1>502 Bad Gateway</h1></body></html>`,
				ExpectError: string(ErrUpstream),
			},
			{
				Name:        "malformed_json_200_schema_drift",
				RequestID:   "mall.product.raw_detail",
				Status:      200,
				Headers:     map[string]string{"Content-Type": "application/json"},
				RawBody:     `{"code":0,"data":`,
				ExpectError: string(ErrSchemaDrift),
			},
		}

		results := RunOfflineSamples(ctx, pack, samples)
		if len(results) != len(samples) {
			t.Fatalf("got %d results, want %d", len(results), len(samples))
		}
		for i, r := range results {
			if r.Name != samples[i].Name {
				t.Errorf("result[%d].Name = %q, want %q", i, r.Name, samples[i].Name)
			}
			if !r.Passed {
				t.Errorf("sample %q failed unexpectedly: %s", r.Name, r.Error)
			}
		}
	})

	t.Run("no_content_204_without_envelope", func(t *testing.T) {
		results := RunOfflineSamples(ctx, packNoEnv, []OfflineSample{
			{
				Name:      "empty_204_ok",
				RequestID: "mall.health.ping",
				Status:    204,
				RawBody:   "",
			},
		})
		if len(results) != 1 || !results[0].Passed {
			t.Fatalf("expected 204 sample to pass, got %+v", results)
		}
	})

	t.Run("mismatch_unknown_request_and_nil_pack_reporting", func(t *testing.T) {
		samples := []OfflineSample{
			{
				Name:      "price_mismatch",
				RequestID: "mall.product.raw_detail",
				Status:    200,
				RawBody:   `{"code":0,"data":{"prod_id":"1","prod_nm":"A","min_prc":19900,"sale_sts":1}}`,
				ExpectDecoded: map[string]any{
					"price": "99.00",
				},
			},
			{
				Name:      "snowflake_string_not_int",
				RequestID: "mall.product.raw_detail",
				Status:    200,
				RawBody:   `{"code":0,"data":{"prod_id":"1874938291047281664","prod_nm":"A","min_prc":100,"sale_sts":1}}`,
				ExpectDecoded: map[string]any{
					"id": int64(1874938291047281664),
				},
			},
			{
				Name:        "wrong_error_category",
				RequestID:   "mall.product.raw_detail",
				Status:      200,
				RawBody:     `{"code":401,"msg":"expired"}`,
				ExpectError: string(ErrConflict),
			},
			{
				Name:        "expected_error_got_success",
				RequestID:   "mall.product.raw_detail",
				Status:      200,
				RawBody:     `{"code":0,"data":{"prod_id":"1","prod_nm":"A","min_prc":100,"sale_sts":1}}`,
				ExpectError: string(ErrAuthExpired),
			},
			{
				Name:      "unknown_request_id",
				RequestID: "mall.does.not_exist",
				Status:    200,
				RawBody:   `{}`,
			},
		}
		results := RunOfflineSamples(ctx, pack, samples)
		if len(results) != len(samples) {
			t.Fatalf("got %d results, want %d", len(results), len(samples))
		}
		for _, r := range results {
			if r.Passed {
				t.Errorf("sample %q unexpectedly passed", r.Name)
			}
			if strings.TrimSpace(r.Error) == "" {
				t.Errorf("sample %q failed without error message", r.Name)
			}
		}

		// Nil pack reports clean failure per sample without panic.
		nilResults := RunOfflineSamples(ctx, nil, []OfflineSample{{Name: "nil_pack_case", RequestID: "mall.product.search"}})
		if len(nilResults) != 1 || nilResults[0].Passed || nilResults[0].Error == "" {
			t.Fatalf("expected failure for nil pack, got %+v", nilResults)
		}
	})
}
