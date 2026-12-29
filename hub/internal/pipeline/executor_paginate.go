package pipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

func (e *Executor) execPaginate(ctx context.Context, scope *execScope, step pack.StepSpec) (any, any, stepTraceDetails, error) {
	conn, ep, ok := e.resolveEndpoint(ctx, scope.state.pack, step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: step %q connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, step.ID, step.ConnectorID, step.EndpointID, step.Call)
	}
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID)
	}
	if ep.Kind == pack.EndpointKindMutation {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("%w: paginate step %q references mutation endpoint %q", ErrMutationForbiddenInLoopOrRetry, step.ID, ep.ID)
	}

	maxPages := step.MaxPages
	if maxPages <= 0 || maxPages > pack.MaxPaginatePages {
		maxPages = pack.MaxPaginatePages
	}
	cursorParam := strings.TrimSpace(step.CursorParam)
	if cursorParam == "" {
		cursorParam = "cursor"
	}
	itemsPath := strings.TrimSpace(step.ItemsPath)
	if itemsPath == "" {
		itemsPath = "items"
	}

	traceInput := map[string]any{
		"connector_id": conn.ID,
		"endpoint_id":  ep.ID,
		"max_pages":    maxPages,
		"cursor_param": cursorParam,
	}

	allItems := make([]any, 0)
	cursor := ""
	pagesFetched := 0
	truncated := false
	var lastMeta httpCallMeta

	for page := 0; page < maxPages; page++ {
		params, err := e.evalParams(step.Params, scope.evalContext(nil))
		if err != nil {
			return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: paginate %q params: %w", step.ID, err)
		}
		if cursor != "" {
			params[cursorParam] = cursor
		}

		var body any
		if strings.TrimSpace(step.BodyExpr) != "" {
			body, err = e.cel.Eval(step.BodyExpr, scope.evalContext(nil))
			if err != nil {
				return nil, traceInput, stepTraceDetails{}, fmt.Errorf("pipeline: paginate %q body_expr: %w", step.ID, err)
			}
		}

		respObj, meta, err := e.callWithRetry(ctx, conn, ep, params, body, scope.state.principal, scope.state.traceID, step.Retry)
		lastMeta = meta
		if err != nil {
			return nil, traceInput, stepTraceDetails{
				RequestURL:            lastMeta.RequestURL,
				SanitizedHeaders:      lastMeta.SanitizedHeaders,
				AuthorizationStripped: lastMeta.AuthorizationStripped,
			}, err
		}
		pagesFetched++

		pageItems := extractItemsByPath(respObj, itemsPath)
		allItems = append(allItems, pageItems...)

		nextCursor, err := e.extractNextCursor(step.CursorExpr, scope.evalContext(respObj), respObj)
		if err != nil {
			return nil, traceInput, stepTraceDetails{
				RequestURL:            lastMeta.RequestURL,
				SanitizedHeaders:      lastMeta.SanitizedHeaders,
				AuthorizationStripped: lastMeta.AuthorizationStripped,
			}, fmt.Errorf("pipeline: paginate %q cursor_expr: %w", step.ID, err)
		}
		if nextCursor == "" {
			cursor = ""
			truncated = false
			break
		}
		cursor = nextCursor
		if page == maxPages-1 {
			truncated = true
		}
	}

	result := map[string]any{
		"items":       allItems,
		"pages":       pagesFetched,
		"truncated":   truncated,
		"next_cursor": cursor,
	}
	return result, traceInput, stepTraceDetails{
		RequestURL:            lastMeta.RequestURL,
		SanitizedHeaders:      lastMeta.SanitizedHeaders,
		AuthorizationStripped: lastMeta.AuthorizationStripped,
	}, nil
}
