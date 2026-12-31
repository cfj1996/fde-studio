package flowlang

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// LoadCompiledIR validates a canonical JCS FlowIR JSON payload against catalog & policy
// and reconstructs an executable, concurrency-safe *CompiledFlow.
func LoadCompiledIR(irJSON []byte, catalog EndpointCatalog, policy *CheckPolicy) (*CompiledFlow, error) {
	resolvedPol, err := resolveCheckPolicy(policy)
	if err != nil {
		return nil, err
	}
	jcs, err := canonicalizeJCS(irJSON)
	if err != nil {
		return nil, fmt.Errorf("flowlang: invalid FlowIR JSON: %w", err)
	}
	ir, err := decodeCanonicalIR(jcs)
	if err != nil {
		return nil, err
	}
	if err := validateIRHeaderAndCatalog(&ir, catalog, &resolvedPol); err != nil {
		return nil, err
	}
	ff, fnParamTypes, err := rebuildFlowFileFromIR(&ir)
	if err != nil {
		return nil, err
	}
	if _, cycle := buildFetchDAGStages(ff.Flow.Fetches); len(cycle) > 0 {
		return nil, fmt.Errorf("flowlang: FlowIR contains fetch cycle: %s", strings.Join(cycle, " -> "))
	}
	steps := normalizeFlowSteps(ff.Flow)
	stages := buildExplicitFetchStages(steps)
	sum := sha256.Sum256(jcs)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	plan := buildPlanFromIR(&ir, steps, stages, digest)
	return &CompiledFlow{
		file:         ff,
		catalog:      catalog,
		policy:       resolvedPol,
		stages:       stages,
		fnParamTypes: fnParamTypes,
		plan:         plan,
		irJSON:       jcs,
		digest:       digest,
	}, nil
}

func decodeCanonicalIR(jcs []byte) (canonicalClosureIR, error) {
	dec := json.NewDecoder(bytes.NewReader(jcs))
	dec.UseNumber()
	var ir canonicalClosureIR
	if err := dec.Decode(&ir); err != nil {
		return ir, fmt.Errorf("flowlang: decode FlowIR: %w", err)
	}
	return ir, nil
}

func validateIRHeaderAndCatalog(ir *canonicalClosureIR, catalog EndpointCatalog, pol *CheckPolicy) error {
	if ir.Version != "v1" || ir.FlowName == "" {
		return fmt.Errorf("flowlang: unsupported FlowIR version %q or empty flow_name", ir.Version)
	}
	if ir.Arithmetic.DivScale > 0 {
		pol.DecimalDivScale = ir.Arithmetic.DivScale
	}
	if ir.Arithmetic.Rounding != "" {
		pol.DecimalRounding = ir.Arithmetic.Rounding
	}
	if err := pol.Validate(); err != nil {
		return err
	}
	if catalog != nil {
		for id, snap := range ir.Endpoints {
			ep, ok := catalog.LookupEndpoint(id)
			if !ok {
				return fmt.Errorf("flowlang: FlowIR endpoint %q missing in catalog", id)
			}
			if ep.Effect != snap.Effect {
				return fmt.Errorf("flowlang: FlowIR endpoint %q effect drift (%s vs %s)", id, snap.Effect, ep.Effect)
			}
		}
	}
	return nil
}

func rebuildFlowFileFromIR(ir *canonicalClosureIR) (*FlowFile, map[string][]ParamTypeSpec, error) {
	inputs, err := irFieldsToDecls(ir.Inputs)
	if err != nil {
		return nil, nil, err
	}
	fns, fnParamTypes, err := irFunctionsToDecls(ir.Functions)
	if err != nil {
		return nil, nil, err
	}
	fetches, err := irFetchesToDecls(ir.Fetches)
	if err != nil {
		return nil, nil, err
	}
	views, err := irViewsToDecls(ir.Views)
	if err != nil {
		return nil, nil, err
	}
	rules, err := irRulesToDecls(ir.Rules)
	if err != nil {
		return nil, nil, err
	}
	outDecl, err := irOutputToDecl(ir.Output)
	if err != nil {
		return nil, nil, err
	}
	commitDecl, err := irCommitToDecl(ir.Commit)
	if err != nil {
		return nil, nil, err
	}
	steps, err := irStepsToFlowSteps(ir.Steps)
	if err != nil {
		return nil, nil, err
	}
	ff := &FlowFile{
		File:      ir.FlowName + ".ir.json",
		Functions: fns,
		Flow: &FlowDecl{
			Name:    ir.FlowName,
			Inputs:  inputs,
			Fetches: fetches,
			Views:   views,
			Steps:   steps,
			Rules:   rules,
			Output:  outDecl,
			Commit:  commitDecl,
		},
	}
	return ff, fnParamTypes, nil
}

func irFieldsToDecls(fields []irField) ([]FieldDecl, error) {
	out := make([]FieldDecl, 0, len(fields))
	for _, f := range fields {
		defExpr, err := irToExpr(f.Default)
		if err != nil {
			return nil, err
		}
		anns, err := irAnnsToSpecs(f.Annotations)
		if err != nil {
			return nil, err
		}
		out = append(out, FieldDecl{
			Name:        f.Name,
			Optional:    f.Optional,
			Type:        parseTypeRefFromString(f.Type),
			Default:     defExpr,
			Annotations: anns,
		})
	}
	return out, nil
}

func irAnnsToSpecs(anns []irSemanticAnn) ([]AnnotationSpec, error) {
	out := make([]AnnotationSpec, 0, len(anns))
	for _, a := range anns {
		spec := AnnotationSpec{Name: a.Name}
		if len(a.Args) > 0 {
			spec.Args = make(map[string]Value, len(a.Args))
			for k, raw := range a.Args {
				v, err := FromGo(raw)
				if err != nil {
					return nil, err
				}
				spec.Args[k] = v
			}
		}
		for _, raw := range a.Pos {
			v, err := FromGo(raw)
			if err != nil {
				return nil, err
			}
			spec.Pos = append(spec.Pos, v)
		}
		out = append(out, spec)
	}
	return out, nil
}

func irFunctionsToDecls(fns []irFn) ([]FnDecl, map[string][]ParamTypeSpec, error) {
	decls := make([]FnDecl, 0, len(fns))
	paramTypes := make(map[string][]ParamTypeSpec, len(fns))
	for _, fn := range fns {
		body, err := irToExpr(fn.Body)
		if err != nil {
			return nil, nil, err
		}
		params := make([]ParamDecl, len(fn.Params))
		specs := make([]ParamTypeSpec, len(fn.Params))
		for i, p := range fn.Params {
			params[i] = ParamDecl{Name: p.Name, Optional: p.Optional, Type: parseTypeRefFromString(p.Type)}
			specs[i] = ParamTypeSpec{Name: p.Name, Type: parseSimpleTypeName(p.Type)}
		}
		decls = append(decls, FnDecl{
			Name:       fn.Name,
			Params:     params,
			ReturnType: parseTypeRefFromString(fn.Return),
			Body:       body,
		})
		paramTypes[fn.Name] = specs
	}
	return decls, paramTypes, nil
}

func irFetchesToDecls(fetches []irFetch) ([]FetchDecl, error) {
	out := make([]FetchDecl, 0, len(fetches))
	for _, f := range fetches {
		withExpr, err := irToExpr(f.With)
		if err != nil {
			return nil, err
		}
		whenExpr, err := irToExpr(f.When)
		if err != nil {
			return nil, err
		}
		clauses, err := irToClauses(f.Transform)
		if err != nil {
			return nil, err
		}
		fd := FetchDecl{
			ID:         f.ID,
			EndpointID: f.EndpointID,
			When:       whenExpr,
			TimeoutMs:  f.TimeoutMs,
			OnError:    f.OnError,
			Transform:  clauses,
		}
		if obj, ok := withExpr.(*ObjectLitExpr); ok {
			fd.With = obj
		}
		if f.MaxPages > 0 {
			fd.Paginate = &PaginateDecl{MaxPages: f.MaxPages}
		}
		if fbMap, ok := f.ForEachBatch.(map[string]any); ok {
			fd.ForEachBatch = &ForEachBatchDecl{
				From:        asIRString(fbMap["from"]),
				Pick:        asIRStringSlice(fbMap["pick"]),
				Distinct:    asIRBool(fbMap["distinct"]),
				BatchSize:   asIRInt(fbMap["batch_size"]),
				MaxBatches:  asIRInt(fbMap["max_batches"]),
				Concurrency: asIRInt(fbMap["concurrency"]),
				OnOverflow:  asIRString(fbMap["on_overflow"]),
			}
		}
		out = append(out, fd)
	}
	return out, nil
}

func irViewsToDecls(views []irView) ([]ViewDecl, error) {
	out := make([]ViewDecl, 0, len(views))
	for _, v := range views {
		cls, err := irToClauses(v.Clauses)
		if err != nil {
			return nil, err
		}
		out = append(out, ViewDecl{ID: v.ID, Source: v.Source, Clauses: cls})
	}
	return out, nil
}

func irRulesToDecls(rules []irRule) ([]RuleDecl, error) {
	out := make([]RuleDecl, 0, len(rules))
	for _, r := range rules {
		chk, err := irToExpr(r.Check)
		if err != nil {
			return nil, err
		}
		msg, err := irToExpr(r.Message)
		if err != nil {
			return nil, err
		}
		out = append(out, RuleDecl{ID: r.ID, Check: chk, Message: msg})
	}
	return out, nil
}

func irOutputToDecl(raw any) (*OutputDecl, error) {
	m, ok := raw.(map[string]any)
	if !ok || m == nil {
		return nil, nil
	}
	if asIRString(m["kind"]) == "object" {
		e, err := irToExpr(m["expr"])
		if err != nil {
			return nil, err
		}
		obj, _ := e.(*ObjectLitExpr)
		return &OutputDecl{Object: obj}, nil
	}
	cls, err := irToClauses(asIRAnySlice(m["clauses"]))
	if err != nil {
		return nil, err
	}
	return &OutputDecl{Source: asIRString(m["source"]), Clauses: cls}, nil
}

func irCommitToDecl(c *irCommit) (*CommitDecl, error) {
	if c == nil {
		return nil, nil
	}
	w, err := irToExpr(c.With)
	if err != nil {
		return nil, err
	}
	wh, err := irToExpr(c.When)
	if err != nil {
		return nil, err
	}
	obj, _ := w.(*ObjectLitExpr)
	return &CommitDecl{EndpointID: c.EndpointID, With: obj, When: wh}, nil
}

func buildPlanFromIR(ir *canonicalClosureIR, steps []FlowStep, stages [][]FetchDecl, digest string) *ExecutionPlan {
	planStages := make([][]PlanCall, 0, len(stages)+1)
	degradable := collectDegradableFetches(steps)
	worstRead := 0
	for _, st := range stages {
		calls := make([]PlanCall, 0, len(st))
		for _, fd := range st {
			snap := ir.Endpoints[fd.EndpointID]
			wc := worstCaseFetchCalls(fd)
			worstRead += wc
			calls = append(calls, PlanCall{
				NodeID: fd.ID, Kind: "fetch", EndpointID: fd.EndpointID,
				Protocol: snap.Protocol, Effect: snap.Effect, WorstCaseCalls: wc,
				Concurrency: maxInt(1, batchConc(fd)), Degradable: degradable[fd.ID],
			})
		}
		planStages = append(planStages, calls)
	}
	worstWrite := 0
	if ir.Commit != nil {
		worstWrite = 1
		snap := ir.Endpoints[ir.Commit.EndpointID]
		planStages = append(planStages, []PlanCall{{
			NodeID: "commit", Kind: "commit", EndpointID: ir.Commit.EndpointID,
			Protocol: snap.Protocol, Effect: snap.Effect, WorstCaseCalls: 1, Concurrency: 1,
		}})
	}
	return &ExecutionPlan{
		FlowName: ir.FlowName, Stages: planStages,
		WorstCaseReadCalls: worstRead, WorstCaseWriteCalls: worstWrite,
		HasCommit: ir.Commit != nil, IRDigest: digest,
	}
}

func batchConc(fd FetchDecl) int {
	if fd.ForEachBatch != nil {
		return fd.ForEachBatch.Concurrency
	}
	return 1
}
