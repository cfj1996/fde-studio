package gateway

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/billing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/pricing"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

// SetBilling attaches the commercial billing ledger service to the gateway.
func (g *Gateway) SetBilling(svc *billing.Service) {
	g.billing = svc
}

func (g *Gateway) precheckBilling(w http.ResponseWriter, r *http.Request, ten store.Tenant) bool {
	if g.billing == nil {
		return true
	}
	actorID := strings.TrimSpace(r.Header.Get("X-FDE-User-ID"))
	err := g.billing.CheckCanConsume(r.Context(), ten.ID, ten.KeyMode, actorID)
	if err == nil {
		return true
	}
	switch {
	case errors.Is(err, billing.ErrInsufficientBalance):
		writeOpenAIError(w, http.StatusPaymentRequired, "insufficient_balance", "INSUFFICIENT_BALANCE",
			"企业账户可用额度不足，请前往 FDE 中台「账单与额度」充值或联系平台开通临时授信")
	case errors.Is(err, billing.ErrActorQuotaExceeded):
		writeOpenAIError(w, http.StatusTooManyRequests, "rate_limit_error", "ACTOR_QUOTA_EXCEEDED",
			"当前账号今日 AI 用量已达企业内控上限，请明日再试或联系企业管理员调整")
	default:
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", "BILLING_PRECHECK_ERROR",
			"failed to verify tenant billing balance")
	}
	return false
}

func (g *Gateway) requestIDFrom(r *http.Request) string {
	if rid := strings.TrimSpace(r.Header.Get("X-Request-ID")); rid != "" {
		return rid
	}
	rid, _ := crypto.GeneratePrefixedToken("req_", 8)
	return rid
}

func (g *Gateway) meterAndDebitBilling(
	ctx context.Context,
	r *http.Request,
	ten store.Tenant,
	sceneCode string,
	usage tokenUsage,
	costUSD float64,
	costCNYMicros int64,
	fxMicros int64,
) {
	if g.billing == nil {
		return
	}
	if strings.TrimSpace(sceneCode) == "" {
		sceneCode = "default"
	}
	if fxMicros <= 0 {
		fxMicros = 7_200_000 // default USD->CNY 7.20 when legacy USD cost path used
	}
	if costCNYMicros <= 0 && costUSD > 0 {
		costCNYMicros = int64(math.Round(costUSD * float64(fxMicros)))
	}
	totalTokens := usage.TotalTokens
	if totalTokens == 0 {
		totalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	normUsage := pricing.NormalizedUsage{
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
	}
	retailMicros, err := g.billing.CalculateRetailCharge(ctx, sceneCode, costCNYMicros, normUsage)
	if err != nil {
		log.Printf("gateway: calculate retail charge failed (tenant=%s scene=%s): %v", ten.ID, sceneCode, err)
		return
	}
	reqID := g.requestIDFrom(r)
	actorID := strings.TrimSpace(r.Header.Get("X-FDE-User-ID"))
	actorName := strings.TrimSpace(r.Header.Get("X-FDE-Actor-Name"))
	if actorName == "" {
		actorName = actorID
	}
	packID := strings.TrimSpace(r.Header.Get("X-Pack-ID"))
	clientApp := strings.TrimSpace(r.Header.Get("X-Client-App"))
	if clientApp == "" {
		clientApp = "gateway"
	}
	if _, err := g.billing.RecordAndDebitUsage(ctx, ten.KeyMode, billing.DebitRequest{
		TenantID:             ten.ID,
		RequestID:            reqID,
		SceneCode:            sceneCode,
		FDEUserID:            actorID,
		ActorName:            actorName,
		PackID:               packID,
		ClientApp:            clientApp,
		PromptTokens:         usage.PromptTokens,
		CompletionTokens:     usage.CompletionTokens,
		TotalTokens:          totalTokens,
		CostCNYMicros:        costCNYMicros,
		RetailCostMicros:     retailMicros,
		FxRateSnapshotMicros: fxMicros,
		Now:                  g.now().UTC(),
	}); err != nil {
		log.Printf("gateway: billing ledger debit failed (tenant=%s req=%s): %v", ten.ID, reqID, err)
	}
}
