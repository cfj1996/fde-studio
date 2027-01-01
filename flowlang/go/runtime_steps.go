package flowlang

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type stepOutcome struct {
	violations []RuleViolation
	earlyExit  bool
	stoppedAt  string
	output     Value
}

func (r *Runtime) execFlowSteps(flowCtx context.Context, env *evalEnv, principal Principal, flow *CompiledFlow, fetchBag map[string]Value) (stepOutcome, error) {
	cat := flow.catalog
	fl := flow.file.Flow
	steps := normalizeFlowSteps(fl)
	for _, st := range steps {
		if err := flowCtx.Err(); err != nil {
			return stepOutcome{}, classifyFlowError(flowCtx, err)
		}
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				val, err := r.execFetchNode(flowCtx, flowCtx, env, principal, cat, *st.Fetch)
				if err != nil {
					return stepOutcome{}, err
				}
				env.globals[st.Fetch.ID] = val
				fetchBag[st.Fetch.ID] = val
			}
		case "use":
			if st.Use != nil {
				uOut, err := r.execUseStep(flowCtx, env, principal, flow, *st.Use)
				if err != nil {
					return stepOutcome{}, err
				}
				if len(uOut.violations) > 0 {
					return uOut, nil
				}
			}
		case "parallel":
			if st.Parallel != nil {
				if err := r.execParallelStep(flowCtx, env, principal, cat, *st.Parallel, fetchBag); err != nil {
					return stepOutcome{}, err
				}
			}
		case "let":
			if st.Let != nil {
				if err := r.execLetStep(env, *st.Let); err != nil {
					return stepOutcome{}, err
				}
			}
		case "view":
			if st.View != nil {
				if err := r.execViewStep(env, *st.View); err != nil {
					return stepOutcome{}, err
				}
			}
		case "rules":
			violations, err := evalAllRules(env, st.Rules)
			if err != nil {
				return stepOutcome{}, wrapRuntimeEvalErr("rules", err)
			}
			if len(violations) > 0 {
				return stepOutcome{violations: violations, stoppedAt: "rules:" + violations[0].RuleID}, nil
			}
		case "return":
			if st.Return != nil {
				shouldRet, err := evalOptionalBool(env, st.Return.When, false)
				if err != nil {
					return stepOutcome{}, wrapRuntimeEvalErr("return", err)
				}
				if shouldRet {
					val, err := env.eval(st.Return.Value)
					if err != nil {
						return stepOutcome{}, wrapRuntimeEvalErr("return", err)
					}
					return stepOutcome{earlyExit: true, stoppedAt: "return", output: val}, nil
				}
			}
		}
	}
	return stepOutcome{}, nil
}

func (r *Runtime) execParallelStep(flowCtx context.Context, env *evalEnv, principal Principal, cat EndpointCatalog, pd ParallelDecl, fetchBag map[string]Value) error {
	stepCtx := flowCtx
	if pd.TimeoutMs > 0 {
		var cancel context.CancelFunc
		stepCtx, cancel = context.WithTimeout(flowCtx, time.Duration(pd.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	limit := pd.Concurrency
	if limit <= 0 || limit > len(pd.Fetches) {
		limit = len(pd.Fetches)
	}
	snapEnv := snapshotEvalEnv(env, stepCtx)

	var results map[string]Value
	var err error
	switch {
	case pd.MinOK > 0:
		results, err = r.execParallelMinOK(flowCtx, stepCtx, snapEnv, principal, cat, pd, limit)
	case pd.OnError == "settle":
		results, err = r.execParallelSettle(flowCtx, stepCtx, snapEnv, principal, cat, pd, limit)
	default:
		results, err = r.execParallelFailFast(flowCtx, stepCtx, snapEnv, principal, cat, pd, limit)
	}
	if err != nil {
		return err
	}
	for id, val := range results {
		env.globals[id] = val
		fetchBag[id] = val
	}
	return nil
}

type parallelBranchResult struct {
	id         string
	endpointID string
	val        Value
	err        error
}

func (r *Runtime) execParallelMinOK(flowCtx, stepCtx context.Context, snapEnv *evalEnv, principal Principal, cat EndpointCatalog, pd ParallelDecl, limit int) (map[string]Value, error) {
	pCtx, pCancel := context.WithCancel(stepCtx)
	defer pCancel()

	sem := make(chan struct{}, limit)
	ch := make(chan parallelBranchResult, len(pd.Fetches))
	for _, fd := range pd.Fetches {
		fd := fd
		go func() {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-pCtx.Done():
				ch <- parallelBranchResult{id: fd.ID, endpointID: fd.EndpointID, err: pCtx.Err()}
				return
			}
			branchEnv := snapshotEvalEnv(snapEnv, pCtx)
			val, err := r.execFetchNode(flowCtx, pCtx, branchEnv, principal, cat, fd)
			ch <- parallelBranchResult{id: fd.ID, endpointID: fd.EndpointID, val: val, err: err}
		}()
	}

	results := make(map[string]Value, len(pd.Fetches))
	okCount := 0
	failedCount := 0
	var firstErr *FlowError

	for i := 0; i < len(pd.Fetches); i++ {
		br := <-ch
		if br.err != nil {
			fe, recoverable := classifyFetchError(flowCtx, pCtx, "fetch:"+br.id, br.endpointID, br.err)
			if !recoverable {
				pCancel()
				return nil, fe
			}
			if firstErr == nil {
				firstErr = fe
			}
			failedCount++
			results[br.id] = NullValue()
			snapEnv.budget.RecordDegraded(DegradedFetch{
				NodeID: "fetch:" + br.id, EndpointID: br.endpointID, Category: fe.Category, Reason: fe.Message,
			})
			if len(pd.Fetches)-failedCount < pd.MinOK {
				pCancel()
				return nil, &FlowError{
					Code: "E_RT_PARALLEL_MIN_OK", Category: firstErr.Category,
					Message:    fmt.Sprintf("flowlang: parallel min_ok(%d) unreachable (%d/%d failed): %s", pd.MinOK, failedCount, len(pd.Fetches), firstErr.Message),
					NodeID:     firstErr.NodeID,
					EndpointID: firstErr.EndpointID,
					Retryable:  firstErr.Retryable,
					Cause:      firstErr,
				}
			}
			continue
		}
		results[br.id] = br.val
		if !br.val.IsNull() {
			okCount++
		} else {
			failedCount++
		}
		if okCount >= pd.MinOK {
			pCancel()
			for _, fd := range pd.Fetches {
				if _, done := results[fd.ID]; !done {
					results[fd.ID] = NullValue()
					snapEnv.budget.RecordDegraded(DegradedFetch{
						NodeID: "fetch:" + fd.ID, EndpointID: fd.EndpointID,
						Category: ErrCatUpstreamTransient, Reason: "canceled after parallel min_ok satisfied",
					})
				}
			}
			return results, nil
		}
		if len(pd.Fetches)-failedCount < pd.MinOK {
			pCancel()
			return nil, &FlowError{
				Code: "E_RT_PARALLEL_MIN_OK", Category: ErrCatUpstreamTransient,
				Message: fmt.Sprintf("flowlang: parallel min_ok(%d) not met (%d ok of %d)", pd.MinOK, okCount, len(pd.Fetches)),
				NodeID:  "parallel", Retryable: true,
			}
		}
	}
	return results, nil
}

func (r *Runtime) execParallelSettle(flowCtx, stepCtx context.Context, snapEnv *evalEnv, principal Principal, cat EndpointCatalog, pd ParallelDecl, limit int) (map[string]Value, error) {
	sCtx, sCancel := context.WithCancel(stepCtx)
	defer sCancel()

	sem := make(chan struct{}, limit)
	results := make(map[string]Value, len(pd.Fetches))
	var mu sync.Mutex
	var firstFatal *FlowError
	var wg sync.WaitGroup

	for _, fd := range pd.Fetches {
		fd := fd
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-sCtx.Done():
				fe, recoverable := classifyFetchError(flowCtx, sCtx, "fetch:"+fd.ID, fd.EndpointID, sCtx.Err())
				mu.Lock()
				if !recoverable && firstFatal == nil {
					firstFatal = fe
					sCancel()
				} else if recoverable {
					results[fd.ID] = NullValue()
					snapEnv.budget.RecordDegraded(DegradedFetch{
						NodeID: "fetch:" + fd.ID, EndpointID: fd.EndpointID, Category: fe.Category, Reason: fe.Message,
					})
				}
				mu.Unlock()
				return
			}
			branchEnv := snapshotEvalEnv(snapEnv, sCtx)
			val, err := r.execFetchNode(flowCtx, sCtx, branchEnv, principal, cat, fd)
			if err != nil {
				fe, recoverable := classifyFetchError(flowCtx, sCtx, "fetch:"+fd.ID, fd.EndpointID, err)
				mu.Lock()
				if !recoverable {
					if firstFatal == nil {
						firstFatal = fe
						sCancel()
					}
					mu.Unlock()
					return
				}
				results[fd.ID] = NullValue()
				mu.Unlock()
				snapEnv.budget.RecordDegraded(DegradedFetch{
					NodeID: "fetch:" + fd.ID, EndpointID: fd.EndpointID, Category: fe.Category, Reason: fe.Message,
				})
				return
			}
			mu.Lock()
			results[fd.ID] = val
			mu.Unlock()
		}()
	}
	wg.Wait()
	if firstFatal != nil {
		return nil, firstFatal
	}
	if err := flowCtx.Err(); err != nil {
		return nil, classifyFlowError(flowCtx, err)
	}
	return results, nil
}

func (r *Runtime) execParallelFailFast(flowCtx, stepCtx context.Context, snapEnv *evalEnv, principal Principal, cat EndpointCatalog, pd ParallelDecl, limit int) (map[string]Value, error) {
	results := make(map[string]Value, len(pd.Fetches))
	var mu sync.Mutex
	cg := newCancelGroup(stepCtx, limit)
	for _, fd := range pd.Fetches {
		fd := fd
		cg.Go(func(gctx context.Context) error {
			branchEnv := snapshotEvalEnv(snapEnv, gctx)
			val, err := r.execFetchNode(flowCtx, gctx, branchEnv, principal, cat, fd)
			if err != nil {
				return err
			}
			mu.Lock()
			results[fd.ID] = val
			mu.Unlock()
			return nil
		})
	}
	if err := cg.Wait(); err != nil {
		return nil, err
	}
	if err := flowCtx.Err(); err != nil {
		return nil, classifyFlowError(flowCtx, err)
	}
	if err := stepCtx.Err(); err != nil {
		for _, fd := range pd.Fetches {
			if _, ok := results[fd.ID]; ok {
				continue
			}
			if fd.OnError == "null" {
				results[fd.ID] = NullValue()
				snapEnv.budget.RecordDegraded(DegradedFetch{
					NodeID: "fetch:" + fd.ID, EndpointID: fd.EndpointID,
					Category: ErrCatUpstreamTransient, Reason: err.Error(),
				})
				continue
			}
			return nil, &FlowError{
				Code: "E_RT_TIMEOUT", Category: ErrCatUpstreamTransient,
				Message:    fmt.Sprintf("flowlang: fetch %q timed out: %v", fd.ID, err),
				NodeID:     "fetch:" + fd.ID,
				EndpointID: fd.EndpointID,
				Retryable:  true,
				Cause:      err,
			}
		}
	}
	return results, nil
}

func snapshotEvalEnv(env *evalEnv, ctx context.Context) *evalEnv {
	cp := *env
	cp.ctx = ctx
	globals := make(map[string]Value, len(env.globals))
	for k, v := range env.globals {
		globals[k] = v
	}
	cp.globals = globals
	return &cp
}

func (r *Runtime) execLetStep(env *evalEnv, ld LetDecl) error {
	if ld.Expr != nil {
		val, err := env.eval(ld.Expr)
		if err != nil {
			return wrapRuntimeEvalErr("let:"+ld.ID, err)
		}
		if env.budget != nil {
			if err := env.budget.ChargeMemory(val.EstimateBytes()); err != nil {
				return err
			}
		}
		env.globals[ld.ID] = val
		return nil
	}
	letEnv := *env
	locals := make(map[string]Value, len(env.locals)+len(ld.Fields))
	for k, v := range env.locals {
		locals[k] = v
	}
	letEnv.locals = locals
	objMap := make(map[string]Value, len(ld.Fields))
	for _, f := range ld.Fields {
		val, err := letEnv.eval(f.Val)
		if err != nil {
			return wrapRuntimeEvalErr("let:"+ld.ID, err)
		}
		locals[f.Key] = val
		objMap[f.Key] = val
	}
	res := MapValue(objMap)
	if env.budget != nil {
		if err := env.budget.ChargeMemory(res.EstimateBytes()); err != nil {
			return err
		}
	}
	env.globals[ld.ID] = res
	return nil
}

func (r *Runtime) execViewStep(env *evalEnv, vd ViewDecl) error {
	srcVal, ok := env.globals[vd.Source]
	if !ok {
		return wrapRuntimeEvalErr("view:"+vd.ID, fmt.Errorf("flowlang: view %q source %q not found", vd.ID, vd.Source))
	}
	rows, err := extractRowsFromGlobal(srcVal)
	if err != nil {
		return wrapRuntimeEvalErr("view:"+vd.ID, err)
	}
	outRows, err := execClauses(env, rows, vd.Clauses)
	if err != nil {
		return wrapRuntimeEvalErr("view:"+vd.ID, err)
	}
	env.globals[vd.ID] = ListValue(outRows)
	return nil
}

func (r *Runtime) execCapabilityUseStep(flowCtx context.Context, env *evalEnv, ud UseDecl, capTarget *compiledCapability) (stepOutcome, error) {
	if r.capabilities == nil {
		return stepOutcome{}, wrapRuntimeEvalErr(
			"use:"+ud.ID,
			fmt.Errorf("flowlang: runtime CapabilityInvoker is required to invoke capability %s/%s", capTarget.Package, capTarget.ExportKey),
		)
	}
	cost := capTarget.WorstCaseReadCalls
	if cost < 1 {
		cost = 1
	}
	if env.budget != nil {
		if err := env.budget.ChargeReadCalls(cost); err != nil {
			return stepOutcome{}, err
		}
	}
	passed, err := evalWithParams(env, ud.With)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}
	wireInputs := make(map[string]any, len(passed))
	for k, v := range passed {
		wireInputs[k] = v.ToWireAny()
	}
	rawOut, err := r.capabilities.InvokeCapability(flowCtx, capTarget.Package, capTarget.ExportKey, wireInputs)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}
	val, err := FromGo(rawOut)
	if err != nil {
		return stepOutcome{}, wrapRuntimeEvalErr("use:"+ud.ID, err)
	}
	if env.budget != nil {
		if err := env.budget.ChargeMemory(val.EstimateBytes()); err != nil {
			return stepOutcome{}, err
		}
	}
	env.globals[ud.ID] = val
	return stepOutcome{}, nil
}
