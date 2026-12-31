package flowlang

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// cancelGroup is a zero-dependency stdlib bounded-concurrency errgroup with first-error cancellation.
type cancelGroup struct {
	ctx     context.Context
	cancel  context.CancelFunc
	sem     chan struct{}
	wg      sync.WaitGroup
	errOnce sync.Once
	err     error
}

func newCancelGroup(parent context.Context, limit int) *cancelGroup {
	ctx, cancel := context.WithCancel(parent)
	var sem chan struct{}
	if limit > 0 {
		sem = make(chan struct{}, limit)
	}
	return &cancelGroup{ctx: ctx, cancel: cancel, sem: sem}
}

func (g *cancelGroup) Go(fn func(ctx context.Context) error) {
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		if g.sem != nil {
			select {
			case g.sem <- struct{}{}:
				defer func() { <-g.sem }()
			case <-g.ctx.Done():
				return
			}
		}
		if err := g.ctx.Err(); err != nil {
			return
		}
		if err := fn(g.ctx); err != nil {
			g.errOnce.Do(func() {
				g.err = err
				g.cancel()
			})
		}
	}()
}

func (g *cancelGroup) Wait() error {
	g.wg.Wait()
	g.cancel()
	return g.err
}

// buildFetchDAGStages computes deterministic parallel topological stages for fetch declarations
// and reports any cyclic dependency path.
func buildFetchDAGStages(fetches []FetchDecl) ([][]FetchDecl, []string) {
	byID := make(map[string]FetchDecl, len(fetches))
	order := make([]string, 0, len(fetches))
	for _, f := range fetches {
		byID[f.ID] = f
		order = append(order, f.ID)
	}
	deps := make(map[string][]string, len(fetches))
	inDeg := make(map[string]int, len(fetches))
	adj := make(map[string][]string, len(fetches))
	for _, f := range fetches {
		dset := collectFetchDeps(f, byID)
		deps[f.ID] = dset
		inDeg[f.ID] = len(dset)
		for _, dep := range dset {
			adj[dep] = append(adj[dep], f.ID)
		}
	}

	var stages [][]FetchDecl
	visited := 0
	var frontier []string
	for _, id := range order {
		if inDeg[id] == 0 {
			frontier = append(frontier, id)
		}
	}
	for len(frontier) > 0 {
		sort.Strings(frontier)
		stage := make([]FetchDecl, 0, len(frontier))
		var next []string
		for _, id := range frontier {
			stage = append(stage, byID[id])
			visited++
			for _, child := range adj[id] {
				inDeg[child]--
				if inDeg[child] == 0 {
					next = append(next, child)
				}
			}
		}
		stages = append(stages, stage)
		frontier = next
	}
	if visited != len(fetches) {
		var cycle []string
		for _, id := range order {
			if inDeg[id] > 0 {
				cycle = append(cycle, id)
			}
		}
		return nil, cycle
	}
	return stages, nil
}

func collectFetchDeps(f FetchDecl, fetchIDs map[string]FetchDecl) []string {
	seen := make(map[string]bool)
	addRef := func(name string) {
		if _, ok := fetchIDs[name]; ok {
			seen[name] = true
		}
	}
	if f.ForEachBatch != nil && f.ForEachBatch.From != "" {
		addRef(f.ForEachBatch.From)
	}
	walkExprRefs(f.When, addRef)
	if f.With != nil {
		walkExprRefs(f.With, addRef)
	}
	for _, cl := range f.Transform {
		walkClauseRefs(cl, addRef)
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func walkExprRefs(e Expr, onIdent func(string)) {
	if e == nil {
		return
	}
	switch n := e.(type) {
	case *IdentExpr:
		onIdent(n.Name)
	case *MemberExpr:
		if id, ok := n.Object.(*IdentExpr); ok && id.Name == "fetch" {
			onIdent(n.Field)
			return
		}
		walkExprRefs(n.Object, onIdent)
	case *IndexExpr:
		walkExprRefs(n.Object, onIdent)
		walkExprRefs(n.Index, onIdent)
	case *UnaryExpr:
		walkExprRefs(n.Arg, onIdent)
	case *BinaryExpr:
		walkExprRefs(n.Left, onIdent)
		walkExprRefs(n.Right, onIdent)
	case *TernaryExpr:
		walkExprRefs(n.Cond, onIdent)
		walkExprRefs(n.Then, onIdent)
		walkExprRefs(n.Else, onIdent)
	case *CallExpr:
		for _, a := range n.Args {
			walkExprRefs(a, onIdent)
		}
	case *ListLitExpr:
		for _, el := range n.Elems {
			walkExprRefs(el, onIdent)
		}
	case *ObjectLitExpr:
		for _, f := range n.Fields {
			walkExprRefs(f.Val, onIdent)
		}
	case *HasExpr:
		walkExprRefs(n.Target, onIdent)
	case *ListCompExpr:
		walkExprRefs(n.List, onIdent)
		walkExprRefs(n.Body, onIdent)
	}
}

func walkClauseRefs(cl Clause, onIdent func(string)) {
	switch c := cl.(type) {
	case *WhereClause:
		walkExprRefs(c.Cond, onIdent)
	case *AttachClause:
		onIdent(c.Target)
	case *DeriveClause:
		walkExprRefs(c.Fields, onIdent)
	case *SelectClause:
		walkExprRefs(c.Fields, onIdent)
	case *SortClause:
		for _, it := range c.Items {
			walkExprRefs(it.Expr, onIdent)
		}
	case *TakeClause:
		walkExprRefs(c.Count, onIdent)
	}
}

func (r *Runtime) execFetchNode(flowCtx, stepCtx context.Context, env *evalEnv, principal Principal, cat EndpointCatalog, fd FetchDecl) (Value, error) {
	nodeID := "fetch:" + fd.ID
	if fd.When != nil {
		okVal, err := env.eval(fd.When)
		if err != nil {
			return NullValue(), wrapRuntimeEvalErr(nodeID, err)
		}
		if okVal.Kind != ValBool {
			return NullValue(), wrapRuntimeEvalErr(nodeID, fmt.Errorf("flowlang: fetch %q when must evaluate to bool", fd.ID))
		}
		if !okVal.Bool {
			return NullValue(), nil
		}
	}
	ep, ok := cat.LookupEndpoint(fd.EndpointID)
	if !ok {
		return NullValue(), wrapRuntimeEvalErr(nodeID, fmt.Errorf("flowlang: unknown endpoint %q on fetch %q", fd.EndpointID, fd.ID))
	}
	if ep.Effect != EffectRead {
		return NullValue(), wrapRuntimeEvalErr(nodeID, fmt.Errorf("flowlang: fetch %q cannot invoke non-read endpoint %q (%s)", fd.ID, ep.ID, ep.Effect))
	}
	nodeCtx := stepCtx
	if fd.TimeoutMs > 0 {
		var cancel context.CancelFunc
		nodeCtx, cancel = context.WithTimeout(stepCtx, time.Duration(fd.TimeoutMs)*time.Millisecond)
		defer cancel()
	}
	nodeEnv := env
	if nodeCtx != env.ctx {
		cp := *env
		cp.ctx = nodeCtx
		nodeEnv = &cp
	}

	var val Value
	var err error
	switch {
	case fd.ForEachBatch != nil:
		val, err = r.execBatchedFetch(nodeCtx, nodeEnv, principal, ep, fd)
	case fd.Paginate != nil:
		val, err = r.execPaginatedFetch(nodeCtx, nodeEnv, principal, ep, fd)
	default:
		val, err = r.execSingleFetch(nodeCtx, nodeEnv, principal, ep, fd)
	}
	if err != nil {
		fe, recoverable := classifyFetchError(flowCtx, nodeCtx, nodeID, fd.EndpointID, err)
		if fd.OnError == "null" && recoverable {
			env.budget.RecordDegraded(DegradedFetch{
				NodeID: nodeID, EndpointID: fd.EndpointID, Category: fe.Category, Reason: fe.Message,
			})
			return NullValue(), nil
		}
		return NullValue(), fe
	}
	if len(fd.Transform) > 0 {
		val, err = applyFetchTransform(nodeEnv, val, fd.Paginate != nil, fd.Transform)
		if err != nil {
			return NullValue(), wrapRuntimeEvalErr(nodeID, err)
		}
	}
	return val, nil
}

func applyFetchTransform(env *evalEnv, val Value, isPaginated bool, clauses []Clause) (Value, error) {
	if isPaginated && val.Kind == ValMap {
		items := val.Map["items"].List
		out, err := execClauses(env, items, clauses)
		if err != nil {
			return NullValue(), err
		}
		cp := val.Clone()
		cp.Map["items"] = ListValue(out)
		return cp, nil
	}
	if val.Kind == ValList {
		out, err := execClauses(env, val.List, clauses)
		if err != nil {
			return NullValue(), err
		}
		return ListValue(out), nil
	}
	return val, nil
}

func (r *Runtime) execSingleFetch(ctx context.Context, env *evalEnv, principal Principal, ep *EndpointSpec, fd FetchDecl) (Value, error) {
	if err := env.budget.ChargeReadCall(); err != nil {
		return NullValue(), err
	}
	params, err := evalWithParams(env, fd.With)
	if err != nil {
		return NullValue(), wrapRuntimeEvalErr("fetch:"+fd.ID, err)
	}
	resp, err := r.transport.Invoke(ctx, TransportRequest{
		Principal: principal,
		Endpoint:  ep,
		Params:    params,
	})
	if err != nil {
		return NullValue(), err
	}
	if err := env.budget.ChargeMemory(resp.Data.EstimateBytes()); err != nil {
		return NullValue(), err
	}
	return resp.Data, nil
}

func (r *Runtime) execPaginatedFetch(ctx context.Context, env *evalEnv, principal Principal, ep *EndpointSpec, fd FetchDecl) (Value, error) {
	params, err := evalWithParams(env, fd.With)
	if err != nil {
		return NullValue(), wrapRuntimeEvalErr("fetch:"+fd.ID, err)
	}
	pageSize := 50
	if ps, ok := params["page_size"]; ok && ps.Kind == ValInt && ps.Int > 0 {
		pageSize = int(ps.Int)
	}
	if ep.Pagination != nil && ep.Pagination.MaxSize > 0 && pageSize > ep.Pagination.MaxSize {
		pageSize = ep.Pagination.MaxSize
	}

	var allItems []Value
	var totalVal Value = NullValue()
	pages := 0
	truncated := false
	cursor := ""
	for page := 1; page <= fd.Paginate.MaxPages; page++ {
		if err := env.budget.ChargeReadCall(); err != nil {
			return NullValue(), err
		}
		resp, err := r.transport.Invoke(ctx, TransportRequest{
			Principal: principal,
			Endpoint:  ep,
			Params:    params,
			Page:      page,
			PageSize:  pageSize,
			Cursor:    cursor,
		})
		if err != nil {
			return NullValue(), err
		}
		pages++
		if resp.Total != nil {
			totalVal = IntValue(*resp.Total)
		}
		if resp.Data.Kind == ValList {
			if err := env.budget.ChargeMemory(resp.Data.EstimateBytes()); err != nil {
				return NullValue(), err
			}
			allItems = append(allItems, resp.Data.List...)
			if err := env.budget.CheckRowCount(len(allItems)); err != nil {
				return NullValue(), err
			}
		}
		cursor = resp.NextCursor
		if !resp.HasMore {
			break
		}
		if page == fd.Paginate.MaxPages && resp.HasMore {
			truncated = true
			env.budget.RecordTruncation(fd.ID)
		}
	}
	return MapValue(map[string]Value{
		"items":     ListValue(allItems),
		"total":     totalVal,
		"pages":     IntValue(int64(pages)),
		"truncated": BoolValue(truncated),
	}), nil
}

func collectBatchSlices(env *evalEnv, fd FetchDecl) ([][]Value, error) {
	fb := fd.ForEachBatch
	srcVal, ok := env.globals[fb.From]
	if !ok {
		return nil, fmt.Errorf("flowlang: for_each_batch source %q not found", fb.From)
	}
	srcRows, err := extractRowsFromGlobal(srcVal)
	if err != nil {
		return nil, err
	}
	picked := make([]Value, 0, len(srcRows))
	seen := make(map[string]bool)
	for _, row := range srcRows {
		v := getFieldPath(row, fb.Pick)
		if v.IsNull() || (v.Kind == ValString && v.Str == "") {
			continue
		}
		if fb.Distinct {
			ks := v.KeyString()
			if seen[ks] {
				continue
			}
			seen[ks] = true
		}
		picked = append(picked, v)
	}
	if len(picked) == 0 {
		return nil, nil
	}
	maxItems := fb.BatchSize * fb.MaxBatches
	if len(picked) > maxItems {
		if fb.OnOverflow == "truncate" {
			picked = picked[:maxItems]
			env.budget.RecordTruncation(fd.ID)
		} else {
			return nil, fmt.Errorf("flowlang: for_each_batch %q overflow: %d items exceed batch_size(%d)*max_batches(%d)=%d", fd.ID, len(picked), fb.BatchSize, fb.MaxBatches, maxItems)
		}
	}
	var batches [][]Value
	for i := 0; i < len(picked); i += fb.BatchSize {
		end := i + fb.BatchSize
		if end > len(picked) {
			end = len(picked)
		}
		batches = append(batches, picked[i:end])
	}
	return batches, nil
}

func (r *Runtime) execBatchedFetch(ctx context.Context, env *evalEnv, principal Principal, ep *EndpointSpec, fd FetchDecl) (Value, error) {
	batches, err := collectBatchSlices(env, fd)
	if err != nil {
		return NullValue(), wrapRuntimeEvalErr("fetch:"+fd.ID, err)
	}
	if len(batches) == 0 {
		return ListValue(nil), nil
	}
	results := make([][]Value, len(batches))
	conc := fd.ForEachBatch.Concurrency
	if conc <= 0 {
		conc = 1
	}
	cg := newCancelGroup(ctx, conc)
	for idx, batch := range batches {
		batchIdx, batchSlice := idx, batch
		cg.Go(func(bctx context.Context) error {
			if err := env.budget.ChargeReadCall(); err != nil {
				return err
			}
			bEnv := *env
			bEnv.ctx = bctx
			bGlobals := make(map[string]Value, len(env.globals)+1)
			for k, v := range env.globals {
				bGlobals[k] = v
			}
			bGlobals["batch"] = ListValue(batchSlice)
			bEnv.globals = bGlobals
			params, err := evalWithParams(&bEnv, fd.With)
			if err != nil {
				return wrapRuntimeEvalErr("fetch:"+fd.ID, err)
			}
			resp, err := r.transport.Invoke(bctx, TransportRequest{
				Principal: principal,
				Endpoint:  ep,
				Params:    params,
			})
			if err != nil {
				return err
			}
			if err := env.budget.ChargeMemory(resp.Data.EstimateBytes()); err != nil {
				return err
			}
			if resp.Data.Kind == ValList {
				results[batchIdx] = resp.Data.List
			} else if !resp.Data.IsNull() {
				results[batchIdx] = []Value{resp.Data}
			}
			return nil
		})
	}
	if err := cg.Wait(); err != nil {
		return NullValue(), err
	}
	var merged []Value
	for _, part := range results {
		merged = append(merged, part...)
	}
	if err := env.budget.CheckRowCount(len(merged)); err != nil {
		return NullValue(), err
	}
	return ListValue(merged), nil
}
