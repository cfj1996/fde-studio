package flowlang

import (
	"context"
	"fmt"
	"sync"
	"time"
)

func (r *Runtime) execFlowSteps(ctx context.Context, env *evalEnv, principal Principal, cat EndpointCatalog, fl *FlowDecl, fetchBag map[string]Value) error {
	steps := normalizeFlowSteps(fl)
	for _, st := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				if err := r.runFetchStage(ctx, env, principal, cat, []FetchDecl{*st.Fetch}, fetchBag); err != nil {
					return err
				}
			}
		case "parallel":
			if st.Parallel != nil {
				if err := r.execParallelStep(ctx, env, principal, cat, *st.Parallel, fetchBag); err != nil {
					return err
				}
			}
		case "let":
			if st.Let != nil {
				if err := r.execLetStep(env, *st.Let); err != nil {
					return err
				}
			}
		case "view":
			if st.View != nil {
				if err := r.execViewStep(env, *st.View); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (r *Runtime) execParallelStep(ctx context.Context, env *evalEnv, principal Principal, cat EndpointCatalog, pd ParallelDecl, fetchBag map[string]Value) error {
	pCtx := ctx
	var cancel context.CancelFunc
	if pd.TimeoutMs > 0 {
		pCtx, cancel = context.WithTimeout(ctx, time.Duration(pd.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	limit := pd.Concurrency
	if limit <= 0 || limit > len(pd.Fetches) {
		limit = len(pd.Fetches)
	}
	snapEnv := snapshotEvalEnv(env, pCtx)
	results := make(map[string]Value, len(pd.Fetches))
	var mu sync.Mutex

	if pd.OnError == "settle" {
		sem := make(chan struct{}, limit)
		var wg sync.WaitGroup
		for _, fd := range pd.Fetches {
			fd := fd
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-pCtx.Done():
					mu.Lock()
					results[fd.ID] = NullValue()
					mu.Unlock()
					return
				}
				branchEnv := snapshotEvalEnv(snapEnv, pCtx)
				val, err := r.execFetchNode(pCtx, branchEnv, principal, cat, fd)
				if err != nil {
					val = NullValue()
				}
				mu.Lock()
				results[fd.ID] = val
				mu.Unlock()
			}()
		}
		wg.Wait()
	} else {
		cg := newCancelGroup(pCtx, limit)
		for _, fd := range pd.Fetches {
			fd := fd
			cg.Go(func(gctx context.Context) error {
				branchEnv := snapshotEvalEnv(snapEnv, gctx)
				val, err := r.execFetchNode(gctx, branchEnv, principal, cat, fd)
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
			return err
		}
		if err := pCtx.Err(); err != nil {
			return err
		}
	}

	for id, val := range results {
		env.globals[id] = val
		fetchBag[id] = val
	}
	return nil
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
			return err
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
			return err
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
		return fmt.Errorf("flowlang: view %q source %q not found", vd.ID, vd.Source)
	}
	rows, err := extractRowsFromGlobal(srcVal)
	if err != nil {
		return err
	}
	outRows, err := execClauses(env, rows, vd.Clauses)
	if err != nil {
		return err
	}
	env.globals[vd.ID] = ListValue(outRows)
	return nil
}
