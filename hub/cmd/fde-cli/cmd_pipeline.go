package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

func runPipeline(args []string, stdout, stderr io.Writer) int {
	reordered := reorderFlags(args, map[string]bool{
		"trace":               true,
		"allow-prod-readonly": true,
		"save":                true,
	})
	fs := flag.NewFlagSet("run-pipeline", flag.ContinueOnError)
	fs.SetOutput(stderr)

	inputJSON := fs.String("input", "{}", "JSON input object for pipeline execution")
	overrideFile := fs.String("override-file", "", "path to .fde-local.json local overrides file")
	permsJSON := fs.String("perms", "", "JSON array of simulated permission keys (e.g. [\"mall-api::order:read\"])")
	traceFlag := fs.Bool("trace", false, "include formatted StepTrace[] for FDE Studio Step Inspector")
	allowProdReadonly := fs.Bool("allow-prod-readonly", false, "explicitly allow read-only query calls against env=prod connectors (prod mutations remain physically forbidden)")
	runSave := fs.Bool("save", false, "also invoke capability save_endpoint (physically blocked on env=prod)")
	userID := fs.String("user-id", "local-fde", "simulated user subject ID")
	siteID := fs.String("site-id", "", "simulated site/store ID")

	if err := fs.Parse(reordered); err != nil {
		return 2
	}
	if fs.NArg() < 2 {
		fmt.Fprintln(stderr, "run-pipeline: <packDir> and <capabilityId> are required")
		return 2
	}
	packDir := fs.Arg(0)
	capabilityID := fs.Arg(1)

	emitReport := func(rep RunPipelineReport, exitCode int) int {
		if rep.Output == nil {
			rep.Output = map[string]any{}
		}
		if rep.Steps == nil {
			rep.Steps = map[string]any{}
		}
		if rep.Traces == nil {
			rep.Traces = []EnrichedStepTrace{}
		}
		if rep.GuardrailResults == nil {
			rep.GuardrailResults = []GuardrailEvalResult{}
		}
		if rep.HandoffCandidates == nil {
			rep.HandoffCandidates = []HandoffCandidate{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return exitCode
	}

	failWith := func(code, msg string) int {
		fmt.Fprintf(stderr, "run-pipeline: %s\n", msg)
		return emitReport(RunPipelineReport{
			OK:           false,
			ErrorCode:    code,
			ErrorMessage: msg,
		}, 1)
	}

	var inputMap map[string]any
	if strings.TrimSpace(*inputJSON) != "" {
		if err := json.Unmarshal([]byte(*inputJSON), &inputMap); err != nil {
			return failWith("INVALID_INPUT", fmt.Sprintf("invalid --input JSON: %v", err))
		}
	}
	if inputMap == nil {
		inputMap = map[string]any{}
	}

	var overrides *LocalOverrides
	if strings.TrimSpace(*overrideFile) != "" {
		var ovErr error
		overrides, ovErr = loadLocalOverrides(strings.TrimSpace(*overrideFile))
		if ovErr != nil {
			return failWith("INVALID_OVERRIDES", ovErr.Error())
		}
	}

	var cliPerms []string
	hasPermsFlag := strings.TrimSpace(*permsJSON) != ""
	if hasPermsFlag {
		if err := json.Unmarshal([]byte(*permsJSON), &cliPerms); err != nil {
			return failWith("INVALID_PERMS", fmt.Sprintf("invalid --perms JSON: %v", err))
		}
	}

	p, err := pack.LoadPackFromDir(packDir)
	if err != nil {
		return failWith("LOAD_PACK_FAILED", fmt.Sprintf("load pack: %v", err))
	}
	lock, lockErr := pack.LoadPackDepsLock(packDir)
	if lockErr != nil && !errors.Is(lockErr, os.ErrNotExist) {
		return failWith("LOAD_LOCK_FAILED", fmt.Sprintf("load pack-deps.lock: %v", lockErr))
	}

	if valErrs := pack.ValidatePackWithOptions(p, pack.ValidateOptions{DraftMode: true, DepsLock: lock}); len(valErrs) > 0 {
		return failWith(valErrs[0].Code, fmt.Sprintf("pack failed static validation (%d error(s)): %s", len(valErrs), valErrs[0].Error()))
	}

	execPack := applyConnectorOverrides(p, overrides)

	capSpec, ok := execPack.Capabilities[capabilityID]
	if !ok {
		return failWith("UNKNOWN_CAPABILITY", fmt.Sprintf("capability %q not found in pack %q", capabilityID, execPack.Manifest.ID))
	}
	if capSpec.QueryPipeline == nil && capSpec.SaveEndpoint == nil {
		return failWith("INVALID_CAPABILITY", fmt.Sprintf("capability %q has neither query_pipeline nor save_endpoint", capabilityID))
	}

	if err := checkLocalModeEnvSafetyWithOverrides(execPack, capSpec, *runSave, *allowProdReadonly, overrides); err != nil {
		errCode := "PROD_LOCKED"
		if errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
			errCode = "ErrProdWriteForbiddenInLocalMode"
		}
		return failWith(errCode, err.Error())
	}

	celEng, err := celengine.NewEngine()
	if err != nil {
		return failWith("CEL_INIT_FAILED", fmt.Sprintf("init cel engine: %v", err))
	}

	runner, err := newLocalPipelineRunner(celEng, overrides, lock, cliPerms, hasPermsFlag, *allowProdReadonly)
	if err != nil {
		return failWith("RUNNER_INIT_FAILED", err.Error())
	}

	if allowed, missing := runner.hasPermission(capSpec.RequiredPermissions); !allowed {
		return failWith("NON_RETRYABLE_BUSINESS", fmt.Sprintf("permission denied for capability %q (missing: %s)", capabilityID, missing))
	}

	principal := &auth.Principal{
		Sub:    strings.TrimSpace(*userID),
		SiteID: strings.TrimSpace(*siteID),
	}

	ctx := context.Background()
	report := RunPipelineReport{
		OK:     true,
		Output: map[string]any{},
		Steps:  map[string]any{},
		Traces: []EnrichedStepTrace{},
	}

	if capSpec.QueryPipeline != nil {
		out, steps, traces, runErr := runner.runSpec(ctx, execPack, packDir, *capSpec.QueryPipeline, inputMap, principal, nil, 0)
		report.Output = out
		report.Steps = steps
		report.Traces = traces
		if runErr != nil {
			report.OK = false
			report.ErrorCode = classifyRunErrorCode(runErr)
			report.ErrorMessage = runErr.Error()
			fmt.Fprintf(stderr, "run-pipeline: %v\n", runErr)
			return emitReport(report, 1)
		}
	}

	report.GuardrailResults = runner.evaluateGuardrails(capSpec, inputMap, report.Output, report.Steps, principal)

	if (*runSave || capSpec.QueryPipeline == nil) && capSpec.SaveEndpoint != nil {
		for _, gr := range report.GuardrailResults {
			if !gr.Passed {
				report.OK = false
				report.ErrorCode = "GUARDRAIL_BLOCKED"
				report.ErrorMessage = fmt.Sprintf("guardrail %q blocked mutation: %s", gr.RuleID, gr.Message)
				fmt.Fprintf(stderr, "run-pipeline: %s\n", report.ErrorMessage)
				return emitReport(report, 1)
			}
		}

		saveStart := time.Now()
		var (
			saveOut any
			saveErr error
			capture = &httpCallCapture{}
		)

		var saveOv *StepOverride
		if overrides != nil {
			if ov, exists := overrides.StepOverrides["save_endpoint"]; exists {
				saveOv = &ov
			} else if capSpec.SaveEndpoint.EndpointID != "" {
				if ov, exists := overrides.StepOverrides[capSpec.SaveEndpoint.EndpointID]; exists {
					saveOv = &ov
				}
			}
		}

		if saveOv != nil {
			saveOut, saveErr = runner.applyStepOverride(ctx, "save_endpoint", *saveOv)
		} else {
			conn, ep, ok := execPack.ResolveEndpoint(capSpec.SaveEndpoint.ConnectorID, capSpec.SaveEndpoint.EndpointID, capSpec.SaveEndpoint.Call)
			if !ok {
				saveErr = fmt.Errorf("undeclared save_endpoint")
			} else {
				callCtx := withStepHTTPMeta(ctx, stepHTTPMeta{
					connectorID: conn.ID,
					isMutation:  ep.Kind == pack.EndpointKindMutation,
					capture:     capture,
				})
				saveOut, saveErr = runner.exec.CallEndpoint(callCtx, execPack, *capSpec.SaveEndpoint, inputMap, inputMap, principal)
			}
		}

		saveTrace := EnrichedStepTrace{
			StepID:                "save_endpoint",
			Op:                    string(pack.OpCall),
			Input:                 inputMap,
			Output:                saveOut,
			DurationMs:            time.Since(saveStart).Milliseconds(),
			NullFields:            collectNullFields(saveOut),
			RequestURL:            capture.RequestURL,
			SanitizedHeaders:      capture.SanitizedHeaders,
			AuthorizationStripped: capture.AuthorizationStripped,
		}

		if saveErr != nil {
			saveTrace.Error = saveErr.Error()
			report.Traces = append(report.Traces, saveTrace)
			report.OK = false

			if !capSpec.Idempotent && (errors.Is(saveErr, context.DeadlineExceeded) || strings.Contains(strings.ToLower(saveErr.Error()), "timeout")) {
				bizKey := ""
				if strings.TrimSpace(capSpec.BusinessObjectKeyExpr) != "" {
					if v, kErr := celEng.EvalString(capSpec.BusinessObjectKeyExpr, celengine.EvalContext{
						Input: inputMap,
						Draft: inputMap,
						Steps: report.Steps,
					}); kErr == nil {
						bizKey = v
					}
				}
				report.ErrorCode = "MANUAL_REVIEW_REQUIRED"
				report.ErrorMessage = fmt.Sprintf("non-idempotent save_endpoint timed out: %v", saveErr)
				report.ManualReviewLock = &ManualReviewLock{
					Locked:            true,
					Status:            "manual_review",
					BusinessObjectKey: bizKey,
					RetryCount:        0,
					Reason:            "non-idempotent write timed out; retries physically disabled (retry=0) and locked for manual review",
				}
				fmt.Fprintf(stderr, "run-pipeline: %s\n", report.ErrorMessage)
				return emitReport(report, 1)
			}

			report.ErrorCode = classifyRunErrorCode(saveErr)
			report.ErrorMessage = saveErr.Error()
			fmt.Fprintf(stderr, "run-pipeline: %v\n", saveErr)
			return emitReport(report, 1)
		}

		report.Steps["save_endpoint"] = saveOut
		report.Output["save_endpoint"] = saveOut
		report.Traces = append(report.Traces, saveTrace)
	}

	report.HandoffCandidates = runner.evaluateHandoffCandidates(execPack, packDir, capSpec, inputMap, report.Output, report.Steps, principal)

	_ = traceFlag
	return emitReport(report, 0)
}

func classifyRunErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, pack.ErrProdWriteForbiddenInLocalMode) {
		return "ErrProdWriteForbiddenInLocalMode"
	}
	msg := err.Error()
	for _, code := range []string{
		pack.ErrCodeCrossPackCycle,
		pack.ErrCodeUndeclaredExport,
		pack.ErrCodeExportMutationForbidden,
		"NON_RETRYABLE_BUSINESS",
		"RETRYABLE_UPSTREAM",
	} {
		if strings.Contains(msg, code) {
			return code
		}
	}
	return "EXECUTION_ERROR"
}

func checkLocalModeEnvSafety(p *pack.Pack, capSpec pack.Capability, runSave, allowProdReadonly bool) error {
	return checkLocalModeEnvSafetyWithOverrides(p, capSpec, runSave, allowProdReadonly, nil)
}

func checkLocalModeEnvSafetyWithOverrides(p *pack.Pack, capSpec pack.Capability, runSave, allowProdReadonly bool, overrides *LocalOverrides) error {
	var hasProdQuery bool
	var blocklist []string
	if overrides != nil {
		blocklist = overrides.ProdDomainBlocklist
	}

	checkRef := func(connID, epID, shorthand string) error {
		conn, ep, ok := p.ResolveEndpoint(connID, epID, shorthand)
		if !ok {
			return nil
		}
		isProdTarget := conn.Env == pack.EnvProd || isProdBlocklistedURL(conn.BaseURL, blocklist)
		if isProdTarget {
			if ep.Kind == pack.EndpointKindMutation {
				return fmt.Errorf("%w: connector=%q endpoint=%q base_url=%q", pack.ErrProdWriteForbiddenInLocalMode, conn.ID, ep.ID, conn.BaseURL)
			}
			hasProdQuery = true
		}
		return nil
	}

	var walkSteps func(steps []pack.StepSpec) error
	walkSteps = func(steps []pack.StepSpec) error {
		for _, st := range steps {
			switch st.Op {
			case pack.OpCall, pack.OpPaginate:
				if _, _, isCross := pack.ParseCrossPackCall(st); isCross {
					continue
				}
				if err := checkRef(st.ConnectorID, st.EndpointID, st.Call); err != nil {
					return err
				}
			case pack.OpSequence, pack.OpParallel, pack.OpForEach:
				if st.ConnectorID != "" || st.EndpointID != "" || st.Call != "" {
					if err := checkRef(st.ConnectorID, st.EndpointID, st.Call); err != nil {
						return err
					}
				}
				if err := walkSteps(st.Steps); err != nil {
					return err
				}
			case pack.OpSwitch:
				for _, c := range st.Cases {
					if err := walkSteps(c.Steps); err != nil {
						return err
					}
				}
				if err := walkSteps(st.Default); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if capSpec.QueryPipeline != nil {
		if err := walkSteps(capSpec.QueryPipeline.Steps); err != nil {
			return err
		}
	}
	if (runSave || capSpec.QueryPipeline == nil) && capSpec.SaveEndpoint != nil {
		if err := checkRef(capSpec.SaveEndpoint.ConnectorID, capSpec.SaveEndpoint.EndpointID, capSpec.SaveEndpoint.Call); err != nil {
			return err
		}
	}

	if hasProdQuery && !allowProdReadonly {
		return errors.New("refusing to invoke env=prod read-only connector in local mode without --allow-prod-readonly")
	}
	return nil
}
