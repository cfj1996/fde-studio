package pricing

import (
	"fmt"
	"math"
	"sort"
)

const (
	// MicrosPerCNY represents 1.000000 CNY in integer micro-units (10^-6 CNY).
	MicrosPerCNY int64 = 1_000_000
	// BpsBase represents 1.00x (100.00%) in basis points.
	BpsBase int64 = 10_000
)

// RetailPriceRule defines customer-facing CNY pricing for a semantic scene.
// Stored strictly as integer micro-CNY and basis points (never float64 in ledger).
type RetailPriceRule struct {
	SceneCode        string `json:"scene_code"`
	BillingUnit      string `json:"billing_unit"`
	InputMicrosPer1M int64  `json:"input_micros_per_1m"`
	OutputMicrosPer1M int64 `json:"output_micros_per_1m"`
	UnitMicros       int64  `json:"unit_micros"`
	MarkupBps        int64  `json:"markup_bps"` // e.g. 13000 = 1.30x cost when fixed rates are 0
}

// MicroCostBreakdown holds exact integer micro-CNY cost and FX snapshot.
type MicroCostBreakdown struct {
	CostCNYMicros        int64
	FxRateSnapshotMicros int64
}

// CalculateStrictMicros computes upstream cost in integer micro-CNY.
// Fails closed if currency != CNY and rateToCNYMicros <= 0 (eliminates silent 1.0 fallback bug).
func CalculateStrictMicros(pv PricingVersion, usage NormalizedUsage, rateToCNYMicros int64) (MicroCostBreakdown, error) {
	currency := pv.Currency
	if currency == "" {
		currency = BaseCurrency
	}
	if currency == BaseCurrency {
		rateToCNYMicros = MicrosPerCNY
	} else if rateToCNYMicros <= 0 {
		return MicroCostBreakdown{}, fmt.Errorf("pricing: missing or invalid FX rate to CNY for currency %q", currency)
	}

	rawUnitsMicros := computeRawCostMicros(pv, usage)
	// Scale raw currency micro-units by FX rate (also in micro-units per 1 currency unit).
	// Use rounded float only at final division with integer input bounds to avoid int64 overflow on huge inputs.
	costCNY := int64(math.Round((float64(rawUnitsMicros) * float64(rateToCNYMicros)) / float64(MicrosPerCNY)))
	if costCNY < 0 {
		costCNY = 0
	}
	return MicroCostBreakdown{
		CostCNYMicros:        costCNY,
		FxRateSnapshotMicros: rateToCNYMicros,
	}, nil
}

// CalculateRetailMicros computes customer-facing CNY charge in integer micro-CNY.
// If fixed scene token/unit prices are configured, uses them; otherwise applies MarkupBps to costCNYMicros.
func CalculateRetailMicros(rule RetailPriceRule, costCNYMicros int64, usage NormalizedUsage) int64 {
	if rule.InputMicrosPer1M > 0 || rule.OutputMicrosPer1M > 0 {
		inCost := (float64(maxInt64(0, usage.PromptTokens)) / 1_000_000.0) * float64(rule.InputMicrosPer1M)
		outCost := (float64(maxInt64(0, usage.CompletionTokens+usage.ReasoningTokens)) / 1_000_000.0) * float64(rule.OutputMicrosPer1M)
		total := int64(math.Round(inCost + outCost))
		if total < 1 && (usage.PromptTokens+usage.CompletionTokens+usage.ReasoningTokens) > 0 {
			return 1
		}
		return maxInt64(0, total)
	}
	if rule.UnitMicros > 0 {
		units := usage.MediaUnits
		if units <= 0 {
			units = 1
		}
		return maxInt64(0, int64(math.Round(units*float64(rule.UnitMicros))))
	}
	markup := rule.MarkupBps
	if markup <= 0 {
		markup = 13_000 // Default 1.30x (30% margin + FX buffer)
	}
	retail := int64(math.Round((float64(maxInt64(0, costCNYMicros)) * float64(markup)) / float64(BpsBase)))
	if retail < 1 && costCNYMicros > 0 {
		return 1
	}
	return retail
}

func computeRawCostMicros(pv PricingVersion, usage NormalizedUsage) int64 {
	switch pv.BillingUnit {
	case UnitToken, "":
		inRate, outRate, cachedRate, reasoningRate := resolveTokenRates(pv, usage.PromptTokens)
		billableInput := maxInt64(0, usage.PromptTokens-usage.CachedTokens)
		if reasoningRate == 0 {
			reasoningRate = outRate
		}
		raw := (float64(billableInput)/1_000_000.0)*inRate +
			(float64(maxInt64(0, usage.CachedTokens))/1_000_000.0)*cachedRate +
			(float64(maxInt64(0, usage.CacheWriteTokens))/1_000_000.0)*pv.CacheWritePer1M +
			(float64(maxInt64(0, usage.CompletionTokens))/1_000_000.0)*outRate +
			(float64(maxInt64(0, usage.ReasoningTokens))/1_000_000.0)*reasoningRate
		return maxInt64(0, int64(math.Round(raw*float64(MicrosPerCNY))))
	default:
		price := pv.UnitPrice
		if usage.VariantKey != "" && len(pv.PricingRules.VariantPrices) > 0 {
			if vp, ok := pv.PricingRules.VariantPrices[usage.VariantKey]; ok {
				price = vp
			}
		}
		units := usage.MediaUnits
		if units <= 0 && pv.BillingUnit == UnitRequest {
			units = 1
		}
		return maxInt64(0, int64(math.Round(units*price*float64(MicrosPerCNY))))
	}
}

func resolveTokenRates(pv PricingVersion, promptTokens int64) (inRate, outRate, cachedRate, reasoningRate float64) {
	inRate, outRate, cachedRate, reasoningRate = pv.InputPer1M, pv.OutputPer1M, pv.CachedInputPer1M, pv.ReasoningPer1M
	if len(pv.PricingRules.ContextTiers) == 0 {
		return
	}
	tiers := append([]ContextTierRule(nil), pv.PricingRules.ContextTiers...)
	sort.Slice(tiers, func(i, j int) bool { return tiers[i].GtTokens < tiers[j].GtTokens })
	for _, tr := range tiers {
		if promptTokens > tr.GtTokens {
			inRate = tr.InputPer1M
			outRate = tr.OutputPer1M
			if tr.CachedInputPer1M > 0 {
				cachedRate = tr.CachedInputPer1M
			}
			if tr.ReasoningPer1M > 0 {
				reasoningRate = tr.ReasoningPer1M
			}
		}
	}
	return
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
