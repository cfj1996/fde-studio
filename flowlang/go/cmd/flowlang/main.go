package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/cfj1996/flowlang"
)

type dirSourceLoader struct {
	baseDir string
}

func (l dirSourceLoader) Load(importPath string) (string, string, error) {
	cleaned := filepath.Clean(importPath)
	if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
		return "", "", fmt.Errorf("import path %q escapes flow directory", importPath)
	}
	full := filepath.Join(l.baseDir, cleaned)
	raw, err := os.ReadFile(full)
	if err != nil {
		return "", "", err
	}
	return cleaned, string(raw), nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "plan":
		return runPlan(args[1:], stdout, stderr)
	case "eval":
		return runEval(args[1:], stdout, stderr)
	case "fmt":
		return runFmt(args[1:], stdin, stdout, stderr)
	case "import":
		return runImport(args[1:], stdin, stdout, stderr)
	case "protocol":
		return runProtocol(stdin, stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: flowlang <command> [flags] [args]")
	fmt.Fprintln(w, "Commands:")
	fmt.Fprintln(w, "  check [--json] [--require-docs] [--extern-funcs manifest.json] <file.api|file.flow>")
	fmt.Fprintln(w, "  plan [--require-docs] [--extern-funcs manifest.json] <file.flow>")
	fmt.Fprintln(w, "  eval --expr <expr> [--env JSON] [--vars JSON] [--expected TYPE]")
	fmt.Fprintln(w, "  fmt [-w] [--check] [file...]")
	fmt.Fprintln(w, "  import --format <openapi|har|curl> [--module NAME] [--out FILE] [input-file]")
	fmt.Fprintln(w, "  protocol                                               Read ProtocolRequest JSON from stdin")
}

func loadExternFuncsFlag(path string) (flowlang.BuiltinRegistry, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read extern funcs %s: %w", path, err)
	}
	return flowlang.LoadManifestRegistryJSON(raw)
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	requireDocs := fs.Bool("require-docs", false, "enforce /// doc comments")
	externPath := fs.String("extern-funcs", "", "path to platform FuncManifest JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "check requires exactly 1 .api or .flow file path")
		return 2
	}
	path := fs.Arg(0)
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "read %s: %v\n", path, err)
		return 1
	}
	if strings.HasSuffix(path, ".api") {
		return finishAPICheck(path, string(src), *asJSON, stdout)
	}
	if strings.HasSuffix(path, ".fn") {
		return finishFnLibCheck(path, string(src), *asJSON, stdout)
	}
	reg, err := loadExternFuncsFlag(*externPath)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return finishFlowCheck(path, string(src), *requireDocs, *asJSON, reg, stdout)
}

func finishFnLibCheck(path, src string, asJSON bool, stdout io.Writer) int {
	lib, diags := flowlang.ParseFnLib(filepath.Base(path), src)
	ok := !flowlang.HasErrors(diags)
	if asJSON {
		writeJSON(stdout, map[string]any{
			"ok":          ok,
			"file":        path,
			"types":       len(lib.Types),
			"functions":   len(lib.Functions),
			"diagnostics": diags,
		})
	} else {
		printDiags(stdout, diags)
		if ok {
			fmt.Fprintf(stdout, "OK %s (types=%d functions=%d)\n", path, len(lib.Types), len(lib.Functions))
		}
	}
	if ok {
		return 0
	}
	return 1
}

func finishAPICheck(path, src string, asJSON bool, stdout io.Writer) int {
	af, diags := flowlang.ParseAPI(filepath.Base(path), src)
	ok := !flowlang.HasErrors(diags)
	if asJSON {
		writeJSON(stdout, map[string]any{
			"ok":          ok,
			"file":        path,
			"connectors":  len(af.Connectors),
			"types":       len(af.Types),
			"endpoints":   len(af.Endpoints),
			"diagnostics": diags,
		})
	} else {
		printDiags(stdout, diags)
		if ok {
			fmt.Fprintf(stdout, "OK %s (connectors=%d types=%d endpoints=%d)\n",
				path, len(af.Connectors), len(af.Types), len(af.Endpoints))
		}
	}
	if ok {
		return 0
	}
	return 1
}

func finishFlowCheck(path, src string, requireDocs, asJSON bool, reg flowlang.BuiltinRegistry, stdout io.Writer) int {
	pol := flowlang.DefaultCheckPolicy()
	pol.RequireDocs = requireDocs
	compiled, diags := flowlang.CompileFlow(filepath.Base(path), src, flowlang.CheckOptions{
		SourceLoader: dirSourceLoader{baseDir: filepath.Dir(path)},
		Policy:       &pol,
		Builtins:     reg,
	})
	ok := !flowlang.HasErrors(diags) && compiled != nil
	if asJSON {
		payload := map[string]any{"ok": ok, "file": path, "diagnostics": diags}
		if compiled != nil {
			payload["digest"] = compiled.Digest()
			payload["plan"] = compiled.Plan()
		}
		writeJSON(stdout, payload)
	} else {
		printDiags(stdout, diags)
		if ok {
			p := compiled.Plan()
			fmt.Fprintf(stdout, "OK %s (flow=%s stages=%d reads<=%d writes<=%d digest=%s)\n",
				path, p.FlowName, len(p.Stages), p.WorstCaseReadCalls, p.WorstCaseWriteCalls, compiled.Digest())
		}
	}
	if ok {
		return 0
	}
	return 1
}

func runPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	requireDocs := fs.Bool("require-docs", false, "enforce /// doc comments")
	externPath := fs.String("extern-funcs", "", "path to platform FuncManifest JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "plan requires exactly 1 .flow file path")
		return 2
	}
	path := fs.Arg(0)
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "read %s: %v\n", path, err)
		return 1
	}
	reg, err := loadExternFuncsFlag(*externPath)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	pol := flowlang.DefaultCheckPolicy()
	pol.RequireDocs = *requireDocs
	compiled, diags := flowlang.CompileFlow(filepath.Base(path), string(src), flowlang.CheckOptions{
		SourceLoader: dirSourceLoader{baseDir: filepath.Dir(path)},
		Policy:       &pol,
		Builtins:     reg,
	})
	if flowlang.HasErrors(diags) || compiled == nil {
		writeJSON(stdout, map[string]any{"ok": false, "diagnostics": diags})
		return 1
	}
	writeJSON(stdout, map[string]any{
		"ok":          true,
		"digest":      compiled.Digest(),
		"plan":        compiled.Plan(),
		"diagnostics": diags,
	})
	return 0
}

func runEval(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	expr := fs.String("expr", "", "FlowLang pure expression")
	envJSON := fs.String("env", "{}", "static type environment JSON object")
	varsJSON := fs.String("vars", "{}", "runtime variable values JSON object")
	expected := fs.String("expected", "", "optional expected output type")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*expr) == "" {
		fmt.Fprintln(stderr, "eval requires --expr")
		return 2
	}
	reqBytes, err := buildEvalProtoRequest(*expr, *envJSON, *varsJSON, *expected)
	if err != nil {
		fmt.Fprintf(stderr, "invalid eval arguments: %v\n", err)
		return 2
	}
	respBytes := flowlang.HandleProtocolJSON(reqBytes)
	fmt.Fprintln(stdout, string(respBytes))
	var resp flowlang.ProtocolResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil || !resp.OK {
		return 1
	}
	return 0
}

func buildEvalProtoRequest(expr, envRaw, varsRaw, expected string) ([]byte, error) {
	var envMap map[string]string
	if err := json.Unmarshal([]byte(envRaw), &envMap); err != nil {
		return nil, fmt.Errorf("--env JSON: %w", err)
	}
	var varsMap map[string]any
	if err := json.Unmarshal([]byte(varsRaw), &varsMap); err != nil {
		return nil, fmt.Errorf("--vars JSON: %w", err)
	}
	params, err := json.Marshal(map[string]any{
		"filename": "<cli>",
		"src":      expr,
		"env":      envMap,
		"vars":     varsMap,
		"expected": expected,
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(flowlang.ProtocolRequest{
		Version: "v1",
		Method:  "eval_expr",
		Params:  params,
	})
}

func runProtocol(stdin io.Reader, stdout, stderr io.Writer) int {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "read stdin: %v\n", err)
		return 1
	}
	respBytes := flowlang.HandleProtocolJSON(raw)
	fmt.Fprintln(stdout, string(respBytes))
	var resp flowlang.ProtocolResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil || !resp.OK {
		return 1
	}
	return 0
}

func printDiags(w io.Writer, diags []flowlang.Diagnostic) {
	for _, d := range diags {
		fmt.Fprintln(w, d.String())
	}
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
