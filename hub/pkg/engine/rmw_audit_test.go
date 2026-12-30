package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

type failingAuditSink struct {
	err error
}

func (f failingAuditSink) Record(_ context.Context, _ AuditEvent) error {
	return f.err
}

func TestReadModifyWritePatch(t *testing.T) {
	ctx := context.Background()
	pack := cloneKpMallPack(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator failed: %v", err)
	}

	t.Run("preserves_50kb_detail_html_images_and_merges_by_key_without_mutating_raw", func(t *testing.T) {
		detailHTML := "<p>" + strings.Repeat("商品详情防置空测试内容", 2000) + "</p>"
		if len(detailHTML) < 50*1024 {
			t.Fatalf("expected >= 50KB detailHTML, got %d", len(detailHTML))
		}
		origImages := []any{
			map[string]any{"url": "https://cdn.example.com/1.png", "is_cover": true, "sort": int64(1)},
			map[string]any{"url": "https://cdn.example.com/2.png", "is_cover": false, "sort": int64(2)},
			map[string]any{"url": "https://cdn.example.com/3.png", "is_cover": false, "sort": int64(3)},
		}
		rawDTO := map[string]any{
			"prod_id":     "1874938291047281664",
			"prod_nm":     "纯棉T恤",
			"detail_html": detailHTML,
			"img_list":    origImages,
			"ver":         int64(5),
			"levelPrices": []any{
				map[string]any{"sku_id": "sku_1", "level": "vip", "price": "150.00", "legacy_meta": "keep-me"},
				map[string]any{"sku_id": "sku_1", "level": "svip", "price": "120.00"},
			},
			"nested": map[string]any{
				"keep": "untouched",
				"flag": false,
			},
		}

		patches := []bizpack.CommitPatch{
			{
				Path:    "levelPrices",
				Value:   "input.items",
				MergeBy: "sku_id + ':' + level",
			},
			{
				Path:  "tagIdLst",
				Value: "input.tag_ids",
			},
			{
				Path:  "nested.flag",
				Value: "true",
			},
			{
				Path:  "skipped_field",
				Value: "'should_not_appear'",
				When:  "false",
			},
		}
		evalVars := map[string]any{
			"input": map[string]any{
				"items": []any{
					map[string]any{"sku_id": "sku_1", "level": "vip", "price": "99.00"},
					map[string]any{"sku_id": "sku_2", "level": "vip", "price": "88.00"},
				},
				"tag_ids": []any{"10", "20"},
			},
		}

		patched, err := ApplyReadModifyWritePatch(ctx, eval, rawDTO, patches, evalVars)
		if err != nil {
			t.Fatalf("ApplyReadModifyWritePatch failed: %v", err)
		}

		// Untouched fields preserved 100%.
		if patched["detail_html"] != detailHTML {
			t.Fatalf("detail_html was not preserved verbatim")
		}
		gotImgs, ok := patched["img_list"].([]any)
		if !ok || len(gotImgs) != 3 {
			t.Fatalf("img_list was not preserved: %#v", patched["img_list"])
		}
		if patched["ver"] != int64(5) {
			t.Fatalf("ver = %v, want 5", patched["ver"])
		}
		if _, exists := patched["skipped_field"]; exists {
			t.Fatalf("patch with when=false should not be applied")
		}

		// Dotted path updated without dropping sibling keys.
		nested := patched["nested"].(map[string]any)
		if nested["keep"] != "untouched" || nested["flag"] != true {
			t.Fatalf("unexpected nested map: %#v", nested)
		}

		// merge_by upserted sku_1:vip (keeping legacy_meta), preserved sku_1:svip, appended sku_2:vip.
		lps, ok := patched["levelPrices"].([]any)
		if !ok || len(lps) != 3 {
			t.Fatalf("expected 3 merged levelPrices, got %#v", patched["levelPrices"])
		}
		lp0 := lps[0].(map[string]any)
		if lp0["sku_id"] != "sku_1" || lp0["level"] != "vip" || lp0["price"] != "99.00" || lp0["legacy_meta"] != "keep-me" {
			t.Fatalf("unexpected merged lp[0]: %#v", lp0)
		}
		lp1 := lps[1].(map[string]any)
		if lp1["sku_id"] != "sku_1" || lp1["level"] != "svip" || lp1["price"] != "120.00" {
			t.Fatalf("unexpected preserved lp[1]: %#v", lp1)
		}
		lp2 := lps[2].(map[string]any)
		if lp2["sku_id"] != "sku_2" || lp2["level"] != "vip" || lp2["price"] != "88.00" {
			t.Fatalf("unexpected appended lp[2]: %#v", lp2)
		}

		// Original rawDTO must NOT be mutated!
		origLPs := rawDTO["levelPrices"].([]any)
		if len(origLPs) != 2 {
			t.Fatalf("rawDTO.levelPrices was mutated: len=%d", len(origLPs))
		}
		if origLPs[0].(map[string]any)["price"] != "150.00" {
			t.Fatalf("rawDTO.levelPrices[0].price was mutated to %v", origLPs[0].(map[string]any)["price"])
		}
		if rawDTO["nested"].(map[string]any)["flag"] != false {
			t.Fatalf("rawDTO.nested.flag was mutated")
		}
		if _, exists := rawDTO["tagIdLst"]; exists {
			t.Fatalf("rawDTO gained tagIdLst key")
		}
	})

	t.Run("merge_by_defaults_omitted_or_nil_optional_key_fields_without_collision", func(t *testing.T) {
		rawDTO := map[string]any{
			"levelPrices": []any{
				map[string]any{"sku_id": "sku_1", "level": "vip", "price": "150.00"},
				map[string]any{"level": "vip", "price": "180.00"},
			},
		}
		patches := []bizpack.CommitPatch{
			{Path: "levelPrices", Value: "input.items", MergeBy: "sku_id + ':' + level"},
		}
		evalVars := map[string]any{
			"input": map[string]any{
				"items": []any{
					map[string]any{"sku_id": nil, "level": "vip", "price": "99.00"},
					map[string]any{"level": "svip", "price": "79.00"},
				},
			},
		}
		patched, err := ApplyReadModifyWritePatch(ctx, eval, rawDTO, patches, evalVars)
		if err != nil {
			t.Fatalf("ApplyReadModifyWritePatch with omitted/nil sku_id failed: %v", err)
		}
		lps := patched["levelPrices"].([]any)
		if len(lps) != 3 {
			t.Fatalf("expected 3 items (sku_1:vip preserved, :vip updated, :svip appended), got %#v", lps)
		}
		if lps[0].(map[string]any)["sku_id"] != "sku_1" || lps[0].(map[string]any)["price"] != "150.00" {
			t.Fatalf("sku_1:vip must not collide with :vip: %#v", lps[0])
		}
		if lps[1].(map[string]any)["level"] != "vip" || lps[1].(map[string]any)["price"] != "99.00" {
			t.Fatalf("expected :vip updated in-place to 99.00, got %#v", lps[1])
		}
		if lps[2].(map[string]any)["level"] != "svip" || lps[2].(map[string]any)["price"] != "79.00" {
			t.Fatalf("expected :svip appended, got %#v", lps[2])
		}
	})
}

func TestPreserveAssertions(t *testing.T) {
	ctx := context.Background()
	pack := cloneKpMallPack(t)
	eval, err := NewCELEvaluator(pack, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		t.Fatalf("NewCELEvaluator failed: %v", err)
	}

	asserts := []string{"detail_html", "size(images)"}
	before := map[string]any{
		"detail_html": "<p>rich detail</p>",
		"images": []any{
			map[string]any{"url": "https://cdn.example.com/1.png"},
			map[string]any{"url": "https://cdn.example.com/2.png"},
		},
	}

	t.Run("passes_when_preserved", func(t *testing.T) {
		after := deepCloneMap(before)
		after["price"] = "99.00"
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, after); err != nil {
			t.Fatalf("expected preserve_assert to pass, got: %v", err)
		}
	})

	t.Run("passes_when_optional_fields_absent_or_nil_in_both", func(t *testing.T) {
		beforeEmpty := map[string]any{"id": "p1", "name": "新品"}
		afterEmpty := map[string]any{"id": "p1", "name": "新品", "detail_html": nil, "images": nil}
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, beforeEmpty, afterEmpty); err != nil {
			t.Fatalf("expected absent/nil optional fields in both to pass, got: %v", err)
		}
	})

	t.Run("fails_when_images_wiped_omitted_or_nulled", func(t *testing.T) {
		afterEmpty := deepCloneMap(before)
		afterEmpty["images"] = []any{}
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, afterEmpty); err == nil {
			t.Fatalf("expected preserve_assert to catch empty images")
		}
		afterOmitted := deepCloneMap(before)
		delete(afterOmitted, "images")
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, afterOmitted); err == nil {
			t.Fatalf("expected preserve_assert to catch omitted images")
		}
		afterNil := deepCloneMap(before)
		afterNil["images"] = nil
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, afterNil); err == nil {
			t.Fatalf("expected preserve_assert to catch nil images")
		}
	})

	t.Run("fails_when_detail_html_truncated_omitted_or_nulled", func(t *testing.T) {
		after := deepCloneMap(before)
		after["detail_html"] = ""
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, after); err == nil {
			t.Fatalf("expected preserve_assert to catch cleared detail_html")
		}
		afterOmitted := deepCloneMap(before)
		delete(afterOmitted, "detail_html")
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, afterOmitted); err == nil {
			t.Fatalf("expected preserve_assert to catch omitted detail_html")
		}
		afterNil := deepCloneMap(before)
		afterNil["detail_html"] = nil
		if err := EvaluatePreserveAssertions(ctx, eval, asserts, before, afterNil); err == nil {
			t.Fatalf("expected preserve_assert to catch nil detail_html")
		}
	})
}

func TestOptimisticLock(t *testing.T) {
	lock := &bizpack.OptimisticLock{Field: "version"}

	t.Run("passes_when_version_matches", func(t *testing.T) {
		before := map[string]any{"version": int64(3)}
		fresh := map[string]any{"version": 3}
		if err := VerifyOptimisticLock(lock, before, fresh); err != nil {
			t.Fatalf("expected matching version to pass, got: %v", err)
		}
	})

	t.Run("supports_wire_ver_alias_when_domain_version_absent", func(t *testing.T) {
		before := map[string]any{"ver": int64(7)}
		fresh := map[string]any{"ver": int64(7)}
		if err := VerifyOptimisticLock(lock, before, fresh); err != nil {
			t.Fatalf("expected matching ver alias to pass, got: %v", err)
		}
	})

	t.Run("returns_conflict_on_stale_version", func(t *testing.T) {
		before := map[string]any{"version": int64(3)}
		fresh := map[string]any{"version": int64(4)}
		err := VerifyOptimisticLock(lock, before, fresh)
		if err == nil {
			t.Fatalf("expected conflict error on stale version")
		}
		var upErr *UpstreamError
		if !errors.As(err, &upErr) || upErr.Category != ErrConflict {
			t.Fatalf("expected UpstreamError with ErrConflict, got %T (%v)", err, err)
		}
	})

	t.Run("nil_lock_is_noop", func(t *testing.T) {
		if err := VerifyOptimisticLock(nil, nil, nil); err != nil {
			t.Fatalf("expected nil lock to pass, got: %v", err)
		}
	})
}

func TestAuditWriteIntentFailClosedAndSanitization(t *testing.T) {
	ctx := context.Background()
	pack := cloneKpMallPack(t)

	t.Run("fail_closed_when_sink_nil_or_errors", func(t *testing.T) {
		if err := recordWriteIntent(ctx, nil, AuditEvent{OpID: "mall.product.set_tags"}); err == nil {
			t.Fatalf("expected recordWriteIntent with nil sink to fail closed")
		}
		boom := errors.New("db disk full")
		err := recordWriteIntent(ctx, failingAuditSink{err: boom}, AuditEvent{OpID: "mall.product.set_tags"})
		if !errors.Is(err, boom) {
			t.Fatalf("expected error wrapping %v, got %v", boom, err)
		}
	})

	t.Run("sanitizes_confidential_and_opaque_fields_and_memory_sink_is_race_safe", func(t *testing.T) {
		rawInput := map[string]any{
			"name":        "纯棉T恤",
			"cost_price":  "50.00",
			"cost_prc":    int64(5000),
			"detail_html": strings.Repeat("A", 1024),
			"nested": map[string]any{
				"cost_price": "42.00",
			},
		}
		sanitized := sanitizeAuditInput(pack, rawInput)
		if sanitized["cost_price"] != "***" || sanitized["cost_prc"] != "***" {
			t.Fatalf("expected confidential fields masked as ***, got %#v", sanitized)
		}
		if sanitized["nested"].(map[string]any)["cost_price"] != "***" {
			t.Fatalf("expected nested confidential field masked, got %#v", sanitized["nested"])
		}
		if sanitized["detail_html"] != "[opaque: 1024 bytes]" {
			t.Fatalf("expected opaque summary, got %v", sanitized["detail_html"])
		}
		if rawInput["cost_price"] != "50.00" {
			t.Fatalf("sanitizeAuditInput mutated caller input map")
		}

		sink := NewMemoryAuditSink()
		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := recordWriteIntent(ctx, sink, AuditEvent{OpID: "mall.product.set_tags", SanitizedInput: sanitized}); err != nil {
					t.Errorf("recordWriteIntent failed: %v", err)
				}
				if err := recordWriteResult(ctx, sink, AuditEvent{OpID: "mall.product.set_tags", Status: "succeeded"}); err != nil {
					t.Errorf("recordWriteResult failed: %v", err)
				}
				verified := true
				if err := recordReadback(ctx, sink, AuditEvent{OpID: "mall.product.set_tags", Status: "succeeded", ReadbackVerified: &verified}); err != nil {
					t.Errorf("recordReadback failed: %v", err)
				}
			}()
		}
		wg.Wait()

		events := sink.Events()
		if len(events) != 18 {
			t.Fatalf("expected 18 recorded events, got %d", len(events))
		}
		// Mutating returned slice/maps must not affect sink internals.
		events[0].OpID = "MUTATED"
		if sink.Events()[0].OpID == "MUTATED" {
			t.Fatalf("MemoryAuditSink.Events did not clone returned events")
		}
	})
}
