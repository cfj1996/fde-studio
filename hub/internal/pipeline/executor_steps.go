package pipeline

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"golang.org/x/sync/errgroup"
)

func (e *Executor) execStep(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, error) {
	start := e.cfg.Now()
	stepCtx := ctx
	var cancel context.CancelFunc
	if strings.TrimSpace(step.Timeout) != "" {
		d, err := time.ParseDuration(step.Timeout)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("%w: step %q invalid timeout %q", ErrInvalidPipeline, step.ID, step.Timeout)
		}
		if d > pack.MaxPipelineTimeout {
			d = pack.MaxPipelineTimeout
		}
		stepCtx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}

	var (
		traceInput any
		output     any
		details    stepTraceDetails
		err        error
	)

	switch step.Op {
	case pack.OpSequence:
		ids := make([]string, 0, len(step.Steps))
		for _, ch := range step.Steps {
			ids = append(ids, ch.ID)
		}
		traceInput = map[string]any{"steps": ids}
		for _, child := range step.Steps {
			output, err = e.execStep(stepCtx, scope, child, inLoop)
			if err != nil {
				break
			}
		}

	case pack.OpParallel:
		ids := make([]string, 0, len(step.Steps))
		for _, ch := range step.Steps {
			ids = append(ids, ch.ID)
		}
		traceInput = map[string]any{"steps": ids}
		output, err = e.execParallel(stepCtx, scope, step, inLoop)

	case pack.OpForEach:
		output, traceInput, err = e.execForEach(stepCtx, scope, step)

	case pack.OpPaginate:
		output, traceInput, details, err = e.execPaginate(stepCtx, scope, step)

	case pack.OpSwitch:
		output, traceInput, err = e.execSwitch(stepCtx, scope, step, inLoop)

	case pack.OpCall:
		output, traceInput, details, err = e.execCall(stepCtx, scope, step, inLoop)

	case pack.OpTransform:
		output, traceInput, err = e.execTransform(scope, step)

	default:
		err = fmt.Errorf("%w: unsupported step op %q", ErrInvalidPipeline, step.Op)
	}

	durationMs := e.cfg.Now().Sub(start).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	if err != nil {
		// Security boundaries MUST NEVER be bypassed via on_error: fallback.
		if strings.EqualFold(strings.TrimSpace(step.OnError), "fallback") && !isHardSecurityError(err) {
			scope.setStepOutput(step.ID, step.Fallback)
			scope.state.appendTrace(StepTrace{
				StepID:                step.ID,
				Op:                    string(step.Op),
				Input:                 traceInput,
				Output:                step.Fallback,
				Error:                 err.Error(),
				DurationMs:            durationMs,
				FallbackUsed:          true,
				Children:              details.Children,
				NullFields:            collectNullFields(step.Fallback),
				RequestURL:            details.RequestURL,
				SanitizedHeaders:      details.SanitizedHeaders,
				AuthorizationStripped: details.AuthorizationStripped,
			})
			return step.Fallback, nil
		}

		scope.state.appendTrace(StepTrace{
			StepID:                step.ID,
			Op:                    string(step.Op),
			Input:                 traceInput,
			Error:                 err.Error(),
			DurationMs:            durationMs,
			Children:              details.Children,
			RequestURL:            details.RequestURL,
			SanitizedHeaders:      details.SanitizedHeaders,
			AuthorizationStripped: details.AuthorizationStripped,
		})
		return nil, err
	}

	if len(step.OutputPick) > 0 && step.Op != pack.OpTransform {
		output = PruneOutputPick(output, step.OutputPick)
	}

	scope.setStepOutput(step.ID, output)
	scope.state.appendTrace(StepTrace{
		StepID:                step.ID,
		Op:                    string(step.Op),
		Input:                 traceInput,
		Output:                output,
		DurationMs:            durationMs,
		Children:              details.Children,
		NullFields:            collectNullFields(output),
		RequestURL:            details.RequestURL,
		SanitizedHeaders:      details.SanitizedHeaders,
		AuthorizationStripped: details.AuthorizationStripped,
	})
	return output, nil
}

func (e *Executor) execParallel(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, error) {
	g, gCtx := errgroup.WithContext(ctx)
	var mu sync.Mutex
	results := make(map[string]any, len(step.Steps))

	for i, child := range step.Steps {
		idx := i
		ch := child
		g.Go(func() error {
			branchScope := scope
			if scope.localSteps != nil {
				copied := make(map[string]any, len(scope.localSteps))
				for k, v := range scope.localSteps {
					copied[k] = v
				}
				branchScope = &execScope{
					state:      scope.state,
					input:      scope.input,
					localSteps: copied,
					item:       scope.item,
				}
			}
			out, err := e.execStep(gCtx, branchScope, ch, inLoop)
			if err != nil {
				return err
			}
			key := ch.ID
			if key == "" {
				key = fmt.Sprintf("step_%d", idx)
			}
			mu.Lock()
			results[key] = out
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return results, nil
}

func (e *Executor) execForEach(ctx context.Context, scope *execScope, step pack.StepSpec) (any, any, error) {
	if strings.TrimSpace(step.ItemsExpr) == "" {
		return nil, nil, fmt.Errorf("%w: for_each step %q requires items_expr", ErrInvalidPipeline, step.ID)
	}
	rawItems, err := e.cel.Eval(step.ItemsExpr, scope.evalContext(nil))
	if err != nil {
		return nil, nil, fmt.Errorf("pipeline: for_each %q items_expr: %w", step.ID, err)
	}
	items, err := toAnySlice(rawItems)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: for_each %q items_expr did not return list: %v", ErrInvalidPipeline, step.ID, err)
	}

	maxItems := step.MaxItems
	if maxItems <= 0 || maxItems > pack.MaxForEachItems {
		maxItems = pack.MaxForEachItems
	}
	if len(items) > maxItems {
		return nil, map[string]any{"count": len(items), "max_items": maxItems},
			fmt.Errorf("%w: for_each %q got %d items (max %d)", ErrMaxItemsExceeded, step.ID, len(items), maxItems)
	}

	concurrency := step.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > pack.MaxForEachConcurrency {
		concurrency = pack.MaxForEachConcurrency
	}

	traceInput := map[string]any{
		"count":       len(items),
		"max_items":   maxItems,
		"concurrency": concurrency,
	}

	results := make([]any, len(items))
	baseSteps := scope.state.snapshotSteps()
	if scope.localSteps != nil {
		for k, v := range scope.localSteps {
			baseSteps[k] = v
		}
	}

	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(concurrency)

	for i, elem := range items {
		idx := i
		itemVal := elem
		g.Go(func() error {
			itemInput := shallowCopyMap(scope.input)
			if step.ItemVar != "" {
				itemInput[step.ItemVar] = itemVal
			}
			itemSteps := make(map[string]any, len(baseSteps))
			for k, v := range baseSteps {
				itemSteps[k] = v
			}
			itemScope := &execScope{
				state:      scope.state,
				input:      itemInput,
				localSteps: itemSteps,
				item:       itemVal,
			}

			if len(step.Steps) > 0 {
				var lastOut any
				for _, child := range step.Steps {
					out, err := e.execStep(gCtx, itemScope, child, true)
					if err != nil {
						return err
					}
					lastOut = out
				}
				results[idx] = lastOut
				return nil
			}

			if step.ConnectorID != "" || step.EndpointID != "" || step.Call != "" || step.PackRef != "" || step.ExportID != "" {
				callStep := pack.StepSpec{
					ID:          fmt.Sprintf("%s[%d]", step.ID, idx),
					Op:          pack.OpCall,
					ConnectorID: step.ConnectorID,
					EndpointID:  step.EndpointID,
					Call:        step.Call,
					PackRef:     step.PackRef,
					ExportID:    step.ExportID,
					Params:      step.Params,
					BodyExpr:    step.BodyExpr,
					Retry:       step.Retry,
					OnError:     step.OnError,
					Fallback:    step.Fallback,
				}
				out, err := e.execStep(gCtx, itemScope, callStep, true)
				if err != nil {
					return err
				}
				results[idx] = out
				return nil
			}

			results[idx] = itemVal
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, traceInput, err
	}
	return results, traceInput, nil
}

func (e *Executor) execSwitch(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, any, error) {
	evalCtx := scope.evalContext(nil)
	for i, c := range step.Cases {
		matched, err := e.cel.EvalBool(c.When, evalCtx)
		if err != nil {
			return nil, map[string]any{"case_index": i, "when": c.When}, fmt.Errorf("pipeline: switch %q case[%d]: %w", step.ID, i, err)
		}
		if matched {
			var lastOut any
			for _, child := range c.Steps {
				out, err := e.execStep(ctx, scope, child, inLoop)
				if err != nil {
					return nil, map[string]any{"matched_case": i, "when": c.When}, err
				}
				lastOut = out
			}
			return lastOut, map[string]any{"matched_case": i, "when": c.When}, nil
		}
	}

	var lastOut any
	for _, child := range step.Default {
		out, err := e.execStep(ctx, scope, child, inLoop)
		if err != nil {
			return nil, map[string]any{"matched_case": "default"}, err
		}
		lastOut = out
	}
	return lastOut, map[string]any{"matched_case": "default"}, nil
}

func (e *Executor) execCall(ctx context.Context, scope *execScope, step pack.StepSpec, inLoop bool) (any, any, stepTraceDetails, error) {
	if packRef, exportID, isCross := pack.ParseCrossPackCall(step); isCross {
		return e.executeExportCall(ctx, scope, step, packRef, exportID)
	}

	conn, ep, ok := e.resolveEndpoint(ctx, scope.state.pack, step.ConnectorID, step.EndpointID, step.Call)
	if !ok {
		return nil, map[string]any{"call": step.Call, "connector_id": step.ConnectorID, "endpoint_id": step.EndpointID},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q connector=%q endpoint=%q call=%q", ErrEndpointNotAllowed, step.ID, step.ConnectorID, step.EndpointID, step.Call)
	}

	// Local-mode environment physical lock: reject prod mutations BEFORE any HTTP call.
	if e.cfg.LocalDevMode && conn.Env == pack.EnvProd && ep.Kind == pack.EndpointKindMutation {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID, "env": conn.Env},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q connector=%q endpoint=%q", pack.ErrProdWriteForbiddenInLocalMode, step.ID, conn.ID, ep.ID)
	}

	// Runtime enforcement: mutation endpoints are strictly forbidden in loops or with retry > 0.
	if ep.Kind == pack.EndpointKindMutation && (inLoop || step.Retry > 0) {
		return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
			stepTraceDetails{},
			fmt.Errorf("%w: step %q endpoint %q", ErrMutationForbiddenInLoopOrRetry, step.ID, ep.ID)
	}

	// Query-pipeline & cross-pack read-only lock: strictly forbids any mutation endpoint
	// and requires read_only_confirmed=true for POST query endpoints.
	if scope.state.readOnly {
		if ep.Kind == pack.EndpointKindMutation {
			if scope.state.depth > 0 {
				return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
					stepTraceDetails{},
					fmt.Errorf("%w: step %q endpoint %q", ErrCrossPackMutationForbidden, step.ID, ep.ID)
			}
			return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
				stepTraceDetails{},
				fmt.Errorf("%w: step %q endpoint %q", ErrQueryMutationForbidden, step.ID, ep.ID)
		}
		if strings.EqualFold(ep.Method, http.MethodPost) && !ep.ReadOnlyConfirmed {
			return nil, map[string]any{"connector_id": conn.ID, "endpoint_id": ep.ID},
				stepTraceDetails{},
				fmt.Errorf("%w: step %q POST query endpoint %q requires read_only_confirmed=true", ErrQueryMutationForbidden, step.ID, ep.ID)
		}
	}

	evalCtx := scope.evalContext(nil)
	params, err := e.evalParams(step.Params, evalCtx)
	if err != nil {
		return nil, nil, stepTraceDetails{}, fmt.Errorf("pipeline: call %q params: %w", step.ID, err)
	}

	var body any
	if strings.TrimSpace(step.BodyExpr) != "" {
		body, err = e.cel.Eval(step.BodyExpr, evalCtx)
		if err != nil {
			return nil, params, stepTraceDetails{}, fmt.Errorf("pipeline: call %q body_expr: %w", step.ID, err)
		}
	}

	traceInput := map[string]any{
		"connector_id": conn.ID,
		"endpoint_id":  ep.ID,
		"params":       params,
	}
	if body != nil {
		traceInput["body"] = body
	}

	callCtx := ctx
	var cancel context.CancelFunc
	if strings.TrimSpace(step.Timeout) == "" && strings.TrimSpace(ep.Timeout) != "" {
		if d, dErr := time.ParseDuration(ep.Timeout); dErr == nil && d > 0 {
			if d > pack.MaxPipelineTimeout {
				d = pack.MaxPipelineTimeout
			}
			callCtx, cancel = context.WithTimeout(ctx, d)
			defer cancel()
		}
	}

	retries := step.Retry
	if ep.Kind != pack.EndpointKindQuery {
		retries = 0
	} else if retries > pack.MaxReadOnlyRetries {
		retries = pack.MaxReadOnlyRetries
	}

	resp, meta, err := e.callWithRetry(callCtx, conn, ep, params, body, scope.state.principal, scope.state.traceID, retries)
	return resp, traceInput, stepTraceDetails{
		RequestURL:            meta.RequestURL,
		SanitizedHeaders:      meta.SanitizedHeaders,
		AuthorizationStripped: meta.AuthorizationStripped,
	}, err
}
