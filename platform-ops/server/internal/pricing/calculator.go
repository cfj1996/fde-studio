package pricing

import (
	"math"
	"sort"
	"time"
)

// Calculate computes a deterministic CostBreakdown in CNY (base ledger currency)
// for a given PricingVersion, NormalizedUsage, and FX rate (1 pv.Currency = rateToCNY CNY).
func Calculate(pv PricingVersion, usage NormalizedUsage, rateToCNY float64) CostBreakdown {
	currency := pv.Currency
	if currency == "" {
		currency = BaseCurrency
	}
	if currency == BaseCurrency || rateToCNY <= 0 {
		if currency == BaseCurrency {
			rateToCNY = 1.0
		} else {
			rateToCNY = 1.0
		}
	}

	var raw float64
	switch pv.BillingUnit {
	case UnitToken, "":
		inRate := pv.InputPer1M
		outRate := pv.OutputPer1M
		cachedRate := pv.CachedInputPer1M
		reasoningRate := pv.ReasoningPer1M

		// Apply highest matching context tier rule when prompt tokens exceed threshold.
		if len(pv.PricingRules.ContextTiers) > 0 {
			tiers := append([]ContextTierRule(nil), pv.PricingRules.ContextTiers...)
			sort.Slice(tiers, func(i, j int) bool { return tiers[i].GtTokens < tiers[j].GtTokens })
			for _, tr := range tiers {
				if usage.PromptTokens > tr.GtTokens {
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
		}

		// Non-cached prompt tokens avoid double-charging cached tokens.
		billableInput := usage.PromptTokens - usage.CachedTokens
		if billableInput < 0 {
			billableInput = 0
		}
		if reasoningRate == 0 {
			reasoningRate = outRate
		}

		raw = (float64(billableInput)/1_000_000.0)*inRate +
			(float64(usage.CachedTokens)/1_000_000.0)*cachedRate +
			(float64(usage.CacheWriteTokens)/1_000_000.0)*pv.CacheWritePer1M +
			(float64(usage.CompletionTokens)/1_000_000.0)*outRate +
			(float64(usage.ReasoningTokens)/1_000_000.0)*reasoningRate

	default:
		// Non-token units: image, video_second, audio_second, audio_char, request.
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
		raw = units * price
	}

	raw = round6(raw)
	costCNY := round6(raw * rateToCNY)
	return CostBreakdown{
		PricingVersionID: pv.ID,
		RawCurrency:      currency,
		RawCost:          raw,
		FxRateToCNY:      rateToCNY,
		CostCNY:          costCNY,
	}
}

// ResolveActiveVersion returns the pricing version effective at timestamp `at`.
func ResolveActiveVersion(versions []PricingVersion, at time.Time) (PricingVersion, bool) {
	if len(versions) == 0 {
		return PricingVersion{}, false
	}
	target := at.UTC()
	var best PricingVersion
	found := false
	for _, v := range versions {
		effFrom := v.EffectiveFrom.UTC()
		if effFrom.After(target) {
			continue
		}
		if v.EffectiveTo != nil && !target.Before(v.EffectiveTo.UTC()) {
			continue
		}
		if !found || effFrom.After(best.EffectiveFrom.UTC()) ||
			(effFrom.Equal(best.EffectiveFrom.UTC()) && v.Version > best.Version) {
			best = v
			found = true
		}
	}
	return best, found
}

func round6(v float64) float64 {
	return math.Round(v*1_000_000) / 1_000_000
}
