package pricing

import (
	"math"
	"testing"
	"time"
)

func TestCalculate_TokenWithCacheReasoningAndUSDToCNY(t *testing.T) {
	pv := PricingVersion{
		ID:               "pv_gemini_v1",
		Currency:         CurrencyUSD,
		BillingUnit:      UnitToken,
		InputPer1M:       1.25,
		CachedInputPer1M: 0.3125,
		OutputPer1M:      10.0,
		ReasoningPer1M:   10.0,
	}
	usage := NormalizedUsage{
		PromptTokens:     1_000_000,
		CachedTokens:     400_000,
		CompletionTokens: 100_000,
		ReasoningTokens:  50_000,
	}
	got := Calculate(pv, usage, 7.2)
	// non-cached input: 0.6M * 1.25 = 0.75
	// cached input:     0.4M * 0.3125 = 0.125
	// completion:       0.1M * 10 = 1.0
	// reasoning:        0.05M * 10 = 0.5
	// raw USD = 2.375, CNY = 2.375 * 7.2 = 17.1
	if math.Abs(got.RawCost-2.375) > 1e-6 {
		t.Fatalf("expected raw USD 2.375, got %v", got.RawCost)
	}
	if math.Abs(got.CostCNY-17.1) > 1e-6 {
		t.Fatalf("expected cost CNY 17.1, got %v", got.CostCNY)
	}
	if got.RawCurrency != CurrencyUSD || got.FxRateToCNY != 7.2 {
		t.Fatalf("unexpected FX metadata: %+v", got)
	}
}

func TestCalculate_ContextTierOverride(t *testing.T) {
	pv := PricingVersion{
		ID:          "pv_tier",
		Currency:    CurrencyCNY,
		BillingUnit: UnitToken,
		InputPer1M:  9.0,
		OutputPer1M: 72.0,
		PricingRules: PricingRules{
			ContextTiers: []ContextTierRule{
				{GtTokens: 200_000, InputPer1M: 18.0, OutputPer1M: 108.0},
			},
		},
	}
	got := Calculate(pv, NormalizedUsage{
		PromptTokens:     300_000,
		CompletionTokens: 100_000,
	}, 1.0)
	// 0.3 * 18 + 0.1 * 108 = 5.4 + 10.8 = 16.2 CNY
	if math.Abs(got.CostCNY-16.2) > 1e-6 {
		t.Fatalf("expected 16.2 CNY, got %v", got.CostCNY)
	}
}

func TestCalculate_VideoVariantSeconds(t *testing.T) {
	pv := PricingVersion{
		ID:          "pv_veo_v1",
		Currency:    CurrencyUSD,
		BillingUnit: UnitVideoSecond,
		UnitPrice:   0.35,
		PricingRules: PricingRules{
			VariantPrices: map[string]float64{
				"720p":  0.35,
				"1080p": 0.50,
			},
		},
	}
	got := Calculate(pv, NormalizedUsage{
		MediaUnits: 8,
		UnitType:   UnitVideoSecond,
		VariantKey: "1080p",
	}, 7.2)
	// 8 * 0.50 = 4.0 USD * 7.2 = 28.8 CNY
	if math.Abs(got.RawCost-4.0) > 1e-6 || math.Abs(got.CostCNY-28.8) > 1e-6 {
		t.Fatalf("unexpected video cost breakdown: %+v", got)
	}
}

func TestResolveActiveVersion_Immutability(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	versions := []PricingVersion{
		{ID: "v1", Version: 1, EffectiveFrom: t0, EffectiveTo: &t1, InputPer1M: 10},
		{ID: "v2", Version: 2, EffectiveFrom: t1, InputPer1M: 20},
	}
	oldV, ok := ResolveActiveVersion(versions, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	if !ok || oldV.ID != "v1" {
		t.Fatalf("expected historical timestamp to resolve v1, got %+v (ok=%v)", oldV, ok)
	}
	newV, ok := ResolveActiveVersion(versions, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	if !ok || newV.ID != "v2" {
		t.Fatalf("expected new timestamp to resolve v2, got %+v (ok=%v)", newV, ok)
	}
}
