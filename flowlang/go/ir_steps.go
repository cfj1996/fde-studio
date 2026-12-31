package flowlang

import "fmt"

type irStep struct {
	Kind     string      `json:"kind"` // "fetch" | "parallel" | "let" | "view" | "rules" | "return"
	Fetch    *irFetch    `json:"fetch,omitempty"`
	Parallel *irParallel `json:"parallel,omitempty"`
	Let      *irLet      `json:"let,omitempty"`
	View     *irView     `json:"view,omitempty"`
	Rules    []irRule    `json:"rules,omitempty"`
	Return   *irReturn   `json:"return,omitempty"`
}

type irReturn struct {
	When  any `json:"when"`
	Value any `json:"value"`
}

type irParallel struct {
	Concurrency int       `json:"concurrency,omitempty"`
	TimeoutMs   int       `json:"timeout_ms,omitempty"`
	MinOK       int       `json:"min_ok,omitempty"`
	OnError     string    `json:"on_error,omitempty"`
	Fetches     []irFetch `json:"fetches"`
}

type irLet struct {
	ID     string       `json:"id"`
	Expr   any          `json:"expr,omitempty"`
	Fields []irLetField `json:"fields,omitempty"`
}

type irLetField struct {
	Key string `json:"key"`
	Val any    `json:"val"`
}

func hasExtendedSteps(fl *FlowDecl) bool {
	if fl == nil || len(fl.Steps) == 0 {
		return false
	}
	seenView := false
	seenRules := false
	for _, st := range fl.Steps {
		switch st.Kind {
		case "parallel", "let", "return":
			return true
		case "view":
			if seenRules {
				return true
			}
			seenView = true
		case "rules":
			seenRules = true
		case "fetch":
			if seenView || seenRules {
				return true
			}
		}
	}
	return false
}

func buildIRSteps(fl *FlowDecl) []irStep {
	if !hasExtendedSteps(fl) {
		return nil
	}
	out := make([]irStep, 0, len(fl.Steps))
	for _, st := range fl.Steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch != nil {
				f := buildIRFetches([]FetchDecl{*st.Fetch})[0]
				out = append(out, irStep{Kind: "fetch", Fetch: &f})
			}
		case "parallel":
			if st.Parallel != nil {
				out = append(out, irStep{
					Kind: "parallel",
					Parallel: &irParallel{
						Concurrency: st.Parallel.Concurrency,
						TimeoutMs:   st.Parallel.TimeoutMs,
						MinOK:       st.Parallel.MinOK,
						OnError:     st.Parallel.OnError,
						Fetches:     buildIRFetches(st.Parallel.Fetches),
					},
				})
			}
		case "let":
			if st.Let != nil {
				il := irLet{ID: st.Let.ID, Expr: exprToIR(st.Let.Expr)}
				if len(st.Let.Fields) > 0 {
					il.Fields = make([]irLetField, len(st.Let.Fields))
					for i, f := range st.Let.Fields {
						il.Fields[i] = irLetField{Key: f.Key, Val: exprToIR(f.Val)}
					}
				}
				out = append(out, irStep{Kind: "let", Let: &il})
			}
		case "view":
			if st.View != nil {
				v := buildIRViews([]ViewDecl{*st.View})[0]
				out = append(out, irStep{Kind: "view", View: &v})
			}
		case "rules":
			if len(st.Rules) > 0 {
				out = append(out, irStep{Kind: "rules", Rules: buildIRRules(st.Rules)})
			}
		case "return":
			if st.Return != nil {
				out = append(out, irStep{
					Kind:   "return",
					Return: &irReturn{When: exprToIR(st.Return.When), Value: exprToIR(st.Return.Value)},
				})
			}
		}
	}
	return out
}

func irStepsToFlowSteps(steps []irStep) ([]FlowStep, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	out := make([]FlowStep, 0, len(steps))
	for _, st := range steps {
		switch st.Kind {
		case "fetch":
			if st.Fetch == nil {
				continue
			}
			fds, err := irFetchesToDecls([]irFetch{*st.Fetch})
			if err != nil {
				return nil, err
			}
			fd := fds[0]
			out = append(out, FlowStep{Kind: "fetch", Fetch: &fd})
		case "parallel":
			if st.Parallel == nil {
				continue
			}
			fds, err := irFetchesToDecls(st.Parallel.Fetches)
			if err != nil {
				return nil, err
			}
			pd := ParallelDecl{
				Concurrency: st.Parallel.Concurrency,
				TimeoutMs:   st.Parallel.TimeoutMs,
				MinOK:       st.Parallel.MinOK,
				OnError:     st.Parallel.OnError,
				Fetches:     fds,
			}
			out = append(out, FlowStep{Kind: "parallel", Parallel: &pd})
		case "let":
			if st.Let == nil {
				continue
			}
			ld, err := irLetToDecl(*st.Let)
			if err != nil {
				return nil, err
			}
			out = append(out, FlowStep{Kind: "let", Let: &ld})
		case "view":
			if st.View == nil {
				continue
			}
			vds, err := irViewsToDecls([]irView{*st.View})
			if err != nil {
				return nil, err
			}
			vd := vds[0]
			out = append(out, FlowStep{Kind: "view", View: &vd})
		case "rules":
			rds, err := irRulesToDecls(st.Rules)
			if err != nil {
				return nil, err
			}
			out = append(out, FlowStep{Kind: "rules", Rules: rds})
		case "return":
			if st.Return == nil {
				continue
			}
			wh, err := irToExpr(st.Return.When)
			if err != nil {
				return nil, err
			}
			val, err := irToExpr(st.Return.Value)
			if err != nil {
				return nil, err
			}
			out = append(out, FlowStep{Kind: "return", Return: &ReturnStep{When: wh, Value: val}})
		default:
			return nil, fmt.Errorf("flowlang: unknown FlowIR step kind %q", st.Kind)
		}
	}
	return out, nil
}

func irLetToDecl(il irLet) (LetDecl, error) {
	ld := LetDecl{ID: il.ID}
	if il.Expr != nil {
		e, err := irToExpr(il.Expr)
		if err != nil {
			return LetDecl{}, err
		}
		ld.Expr = e
	}
	if len(il.Fields) > 0 {
		ld.Fields = make([]ObjectField, len(il.Fields))
		for i, f := range il.Fields {
			v, err := irToExpr(f.Val)
			if err != nil {
				return LetDecl{}, err
			}
			ld.Fields[i] = ObjectField{Key: f.Key, Val: v}
		}
	}
	return ld, nil
}
