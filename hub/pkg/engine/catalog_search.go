package engine

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// Search performs progressive discovery over visible operations, pre-filtering by domain and
// ranking matches against ID, Title, WhenToUse, and Intents while penalizing Intents.NotFor hits.
func (c *Catalog) Search(ctx context.Context, p Principal, permKeys []string, domain, query string, topK int) []OperationSummary {
	if c == nil || c.pack == nil {
		return []OperationSummary{}
	}
	permSet := toStringSet(permKeys)
	wantDomain := strings.TrimSpace(domain)
	q := strings.ToLower(strings.TrimSpace(query))

	type scoredOp struct {
		summary OperationSummary
		score   int
	}
	matched := make([]scoredOp, 0, len(c.sortedOpIDs))
	for _, opID := range c.sortedOpIDs {
		op := c.opsByID[opID]
		if wantDomain != "" && !strings.EqualFold(strings.TrimSpace(op.Domain), wantDomain) {
			continue
		}
		if !c.canExecuteOp(ctx, p, permSet, op) {
			continue
		}
		if q == "" {
			matched = append(matched, scoredOp{summary: c.toSummary(op), score: 1})
			continue
		}
		sc := scoreOperation(op, q)
		if sc <= 0 {
			continue
		}
		matched = append(matched, scoredOp{summary: c.toSummary(op), score: sc})
	}

	sort.Slice(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].summary.ID < matched[j].summary.ID
	})
	if topK > 0 && len(matched) > topK {
		matched = matched[:topK]
	}
	out := make([]OperationSummary, len(matched))
	for i, m := range matched {
		out[i] = m.summary
	}
	return out
}

func scoreOperation(op *bizpack.Operation, q string) int {
	if matchesNotFor(op, q) {
		return -200
	}
	return scoreDirectFields(op, q) + scoreIntentFields(op, q) + scoreTokensAndBigrams(op, q)
}

func matchesNotFor(op *bizpack.Operation, q string) bool {
	if op.Intents == nil {
		return false
	}
	for _, nf := range op.Intents.NotFor {
		if nfLow := strings.ToLower(strings.TrimSpace(nf)); nfLow != "" && (q == nfLow || strings.Contains(q, nfLow)) {
			return true
		}
	}
	return false
}

func scoreDirectFields(op *bizpack.Operation, q string) int {
	score := 0
	idLow, titleLow, whenLow := strings.ToLower(op.ID), strings.ToLower(op.Title), strings.ToLower(op.WhenToUse)
	switch {
	case idLow == q:
		score += 120
	case strings.Contains(idLow, q):
		score += 60
	}
	switch {
	case titleLow == q:
		score += 110
	case strings.Contains(titleLow, q):
		score += 80
	}
	if strings.Contains(whenLow, q) {
		score += 50
	}
	if strings.Contains(strings.ToLower(op.Aspect), q) || strings.Contains(strings.ToLower(op.Object), q) {
		score += 30
	}
	return score
}

func scoreIntentFields(op *bizpack.Operation, q string) int {
	if op.Intents == nil {
		return 0
	}
	score := 0
	for _, p := range op.Intents.Phrases {
		pLow := strings.ToLower(strings.TrimSpace(p))
		switch {
		case pLow == "":
		case pLow == q:
			score += 100
		case strings.Contains(pLow, q) || strings.Contains(q, pLow):
			score += 75
		}
	}
	for _, ex := range op.Intents.Examples {
		if exLow := strings.ToLower(strings.TrimSpace(ex.Text)); exLow != "" && (strings.Contains(exLow, q) || strings.Contains(q, exLow)) {
			score += 45
		}
	}
	return score
}

func scoreTokensAndBigrams(op *bizpack.Operation, q string) int {
	haystack := strings.ToLower(op.ID + " " + op.Title + " " + op.WhenToUse + " " + op.Aspect)
	if op.Intents != nil {
		for _, p := range op.Intents.Phrases {
			haystack += " " + strings.ToLower(p)
		}
	}
	score := 0
	if tokens := strings.Fields(q); len(tokens) > 1 {
		for _, tok := range tokens {
			if strings.Contains(haystack, tok) {
				score += 20
			}
		}
	}
	for _, bg := range extractBigrams(q) {
		if strings.Contains(haystack, bg) {
			score += 10
		}
	}
	return score
}

func extractBigrams(q string) []string {
	runes := []rune(q)
	if len(runes) < 2 {
		return nil
	}
	seen := make(map[string]struct{}, len(runes)-1)
	out := make([]string, 0, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		if unicode.IsSpace(runes[i]) || unicode.IsSpace(runes[i+1]) {
			continue
		}
		bg := string(runes[i : i+2])
		if _, dup := seen[bg]; !dup {
			seen[bg] = struct{}{}
			out = append(out, bg)
		}
	}
	return out
}
