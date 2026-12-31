package flowlang

import (
	"context"
	"fmt"
)

func (r *Runtime) execCommit(ctx context.Context, env *evalEnv, flow *CompiledFlow, req RunRequest, cd *CommitDecl) (*CommitOutcome, error) {
	shouldRun, err := evalOptionalBool(env, cd.When, true)
	if err != nil {
		return nil, err
	}
	if !shouldRun {
		return &CommitOutcome{EndpointID: cd.EndpointID, Executed: false, Output: NullValue()}, nil
	}
	ep, ok := flow.catalog.LookupEndpoint(cd.EndpointID)
	if !ok {
		return nil, fmt.Errorf("flowlang: commit endpoint %q not found", cd.EndpointID)
	}
	payload, err := evalWithParams(env, cd.With)
	if err != nil {
		return nil, err
	}
	if r.commitGate == nil {
		return nil, &FlowError{
			Code: "E_RT_COMMIT_DENIED", Category: ErrCatCommitDenied,
			Message: "flowlang: commit blocked fail-closed (no CommitGate configured)",
			NodeID:  "commit", EndpointID: cd.EndpointID, Certainty: "definite",
		}
	}
	gateErr := r.commitGate.AuthorizeCommit(ctx, CommitGateRequest{
		Principal:  req.Principal,
		FlowName:   flow.file.Flow.Name,
		IRDigest:   flow.digest,
		EndpointID: cd.EndpointID,
		Payload:    payload,
		Meta:       req.Meta,
	})
	if gateErr != nil {
		r.recordAuditBestEffort(ctx, AuditEvent{
			Phase: "write_intent", Principal: req.Principal, FlowName: flow.file.Flow.Name,
			IRDigest: flow.digest, EndpointID: cd.EndpointID, Status: "denied", Error: gateErr.Error(), Timestamp: r.now().UTC(),
		})
		return nil, &FlowError{
			Code: "E_RT_COMMIT_DENIED", Category: ErrCatCommitDenied,
			Message: fmt.Sprintf("flowlang: commit denied by CommitGate: %v", gateErr),
			NodeID:  "commit", EndpointID: cd.EndpointID, Certainty: "definite", Cause: gateErr,
		}
	}
	if r.auditSink != nil {
		if err := r.auditSink.Record(ctx, AuditEvent{
			Phase: "write_intent", Principal: req.Principal, FlowName: flow.file.Flow.Name,
			IRDigest: flow.digest, EndpointID: cd.EndpointID, Status: "pending", Timestamp: r.now().UTC(),
		}); err != nil {
			return nil, &FlowError{
				Code: "E_RT_COMMIT_DENIED", Category: ErrCatCommitDenied,
				Message: fmt.Sprintf("flowlang: write_intent audit failed (fail-closed): %v", err),
				NodeID:  "commit", EndpointID: cd.EndpointID, Certainty: "definite", Cause: err,
			}
		}
	}
	if err := env.budget.ChargeWriteCall(); err != nil {
		return nil, err
	}
	resp, err := r.transport.Invoke(ctx, TransportRequest{
		Principal: req.Principal,
		Endpoint:  ep,
		Params:    payload,
	})
	if err != nil {
		r.recordAuditBestEffort(ctx, AuditEvent{
			Phase: "write_result", Principal: req.Principal, FlowName: flow.file.Flow.Name,
			IRDigest: flow.digest, EndpointID: cd.EndpointID, Status: "failed", Error: err.Error(), Timestamp: r.now().UTC(),
		})
		return nil, classifyCommitTransportError(cd.EndpointID, err)
	}
	r.recordAuditBestEffort(ctx, AuditEvent{
		Phase: "write_result", Principal: req.Principal, FlowName: flow.file.Flow.Name,
		IRDigest: flow.digest, EndpointID: cd.EndpointID, Status: "succeeded", Timestamp: r.now().UTC(),
	})
	return &CommitOutcome{EndpointID: cd.EndpointID, Executed: true, Output: resp.Data}, nil
}

func (r *Runtime) recordAuditBestEffort(ctx context.Context, ev AuditEvent) {
	if r.auditSink != nil {
		_ = r.auditSink.Record(ctx, ev)
	}
}

func (r *Runtime) bindAndValidateInputs(env *evalEnv, flow *CompiledFlow, rawInputs map[string]any) (map[string]Value, error) {
	out := make(map[string]Value, len(flow.file.Flow.Inputs))
	for _, fd := range flow.file.Flow.Inputs {
		raw, provided := rawInputs[fd.Name]
		var val Value
		if !provided || raw == nil {
			if fd.Default != nil {
				var err error
				val, err = env.eval(fd.Default)
				if err != nil {
					return nil, err
				}
			} else if fd.Optional {
				val = NullValue()
			} else {
				return nil, fmt.Errorf("flowlang: missing required input %q", fd.Name)
			}
		} else {
			var err error
			val, err = coerceInputValue(raw, fd.Type)
			if err != nil {
				return nil, fmt.Errorf("flowlang: invalid input %q: %w", fd.Name, err)
			}
		}
		if err := validateRuntimeFieldAnnotations(fd.Name, val, fd.Annotations); err != nil {
			return nil, err
		}
		out[fd.Name] = val
	}
	return out, nil
}

func coerceInputValue(raw any, tr TypeRef) (Value, error) {
	if tr.Kind == "named" && tr.Name == "decimal" {
		if s, ok := raw.(string); ok {
			d, err := ParseDecimal(s)
			if err != nil {
				return NullValue(), err
			}
			return DecimalValue(d), nil
		}
	}
	v, err := FromGo(raw)
	if err != nil {
		return NullValue(), err
	}
	if tr.Kind == "named" && tr.Name == "decimal" && v.Kind == ValInt {
		return DecimalValue(DecimalFromInt(v.Int)), nil
	}
	return v, nil
}

func validateRuntimeFieldAnnotations(field string, val Value, anns []AnnotationSpec) error {
	if val.IsNull() {
		return nil
	}
	for _, ann := range anns {
		switch ann.Name {
		case "range":
			d, ok := val.AsDecimal()
			if !ok {
				return fmt.Errorf("flowlang: input %q expects numeric value for @range", field)
			}
			if minV, hasMin := ann.Args["min"]; hasMin {
				minD, _ := minV.AsDecimal()
				if d.Cmp(minD) < 0 {
					return fmt.Errorf("flowlang: input %q value %s < min %s", field, d.String(), minD.String())
				}
			}
			if maxV, hasMax := ann.Args["max"]; hasMax {
				maxD, _ := maxV.AsDecimal()
				if d.Cmp(maxD) > 0 {
					return fmt.Errorf("flowlang: input %q value %s > max %s", field, d.String(), maxD.String())
				}
			}
		case "len":
			var n int64
			switch val.Kind {
			case ValString:
				n = int64(len([]rune(val.Str)))
			case ValList:
				n = int64(len(val.List))
			default:
				return fmt.Errorf("flowlang: input %q expects string/list for @len", field)
			}
			if minV, hasMin := ann.Args["min"]; hasMin && n < minV.Int {
				return fmt.Errorf("flowlang: input %q length %d < min %d", field, n, minV.Int)
			}
			if maxV, hasMax := ann.Args["max"]; hasMax && n > maxV.Int {
				return fmt.Errorf("flowlang: input %q length %d > max %d", field, n, maxV.Int)
			}
		case "enum":
			matched := false
			for _, allowed := range ann.Pos {
				if val.Equal(allowed) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("flowlang: input %q value not in allowed @enum set", field)
			}
		}
	}
	return nil
}

func evalAllRules(env *evalEnv, rules []RuleDecl) ([]RuleViolation, error) {
	var violations []RuleViolation
	for _, rd := range rules {
		okVal, err := env.eval(rd.Check)
		if err != nil {
			return nil, fmt.Errorf("flowlang: rule %q evaluation failed: %w", rd.ID, err)
		}
		if okVal.Kind != ValBool {
			return nil, fmt.Errorf("flowlang: rule %q check must evaluate to bool, got %s", rd.ID, okVal.Kind)
		}
		if !okVal.Bool {
			msg := rd.ID
			if rd.Message != nil {
				mv, err := env.eval(rd.Message)
				if err != nil {
					return nil, fmt.Errorf("flowlang: rule %q message evaluation failed: %w", rd.ID, err)
				}
				if mv.Kind == ValString {
					msg = mv.Str
				}
			}
			violations = append(violations, RuleViolation{RuleID: rd.ID, Message: msg})
		}
	}
	return violations, nil
}

func evalOptionalBool(env *evalEnv, expr Expr, defaultVal bool) (bool, error) {
	if expr == nil {
		return defaultVal, nil
	}
	v, err := env.eval(expr)
	if err != nil {
		return false, err
	}
	if v.Kind != ValBool {
		return false, fmt.Errorf("flowlang: condition must evaluate to bool, got %s", v.Kind)
	}
	return v.Bool, nil
}

func ensureCtx(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
