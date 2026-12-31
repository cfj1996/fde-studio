package flowlang

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type docCodeBlock struct {
	tag  string
	body string
	line int
}

func extractFencedBlocks(md string) []docCodeBlock {
	lines := strings.Split(md, "\n")
	var out []docCodeBlock
	inBlock := false
	curTag := ""
	curStart := 0
	var buf []string
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inBlock && strings.HasPrefix(trimmed, "```flowlang-") {
			inBlock = true
			curTag = strings.TrimPrefix(trimmed, "```")
			curStart = i + 1
			buf = buf[:0]
			continue
		}
		if inBlock && trimmed == "```" {
			out = append(out, docCodeBlock{
				tag:  curTag,
				body: strings.Join(buf, "\n"),
				line: curStart,
			})
			inBlock = false
			continue
		}
		if inBlock {
			buf = append(buf, line)
		}
	}
	return out
}

func TestDocsRecipesCompileCleanly(t *testing.T) {
	recipesPath := filepath.Join("..", "docs", "recipes.md")
	raw, err := os.ReadFile(recipesPath)
	if err != nil {
		t.Fatalf("read recipes.md: %v", err)
	}
	blocks := extractFencedBlocks(string(raw))
	if len(blocks) == 0 {
		t.Fatal("expected flowlang-* fenced blocks in docs/recipes.md")
	}

	apiFiles := map[string]string{}
	apiCount, flowCount, exprCount := 0, 0, 0

	for _, b := range blocks {
		switch {
		case strings.HasPrefix(b.tag, "flowlang-api:"):
			name := strings.TrimPrefix(b.tag, "flowlang-api:")
			_, diags := ParseAPI(name, b.body)
			if HasErrors(diags) {
				t.Fatalf("recipes.md:%d (%s) ParseAPI failed: %v", b.line, name, diags)
			}
			apiFiles[name] = b.body
			apiCount++

		case strings.HasPrefix(b.tag, "flowlang-flow:"):
			name := strings.TrimPrefix(b.tag, "flowlang-flow:")
			pol := DefaultCheckPolicy()
			pol.RequireDocs = true
			compiled, diags := CompileFlow(name, b.body, CheckOptions{
				SourceLoader: MapSourceLoader{Files: apiFiles},
				Policy:       &pol,
			})
			if HasErrors(diags) || compiled == nil {
				t.Fatalf("recipes.md:%d (%s) CompileFlow failed: %v", b.line, name, diags)
			}
			if compiled.Digest() == "" || compiled.Plan().FlowName == "" {
				t.Fatalf("recipes.md:%d (%s) produced empty digest or plan", b.line, name)
			}
			flowCount++

		case b.tag == "flowlang-expr":
			_, diags := ParseExpr("recipes.expr", b.body)
			if HasErrors(diags) {
				t.Fatalf("recipes.md:%d ParseExpr failed: %v", b.line, diags)
			}
			exprCount++
		}
	}
	if apiCount < 3 || flowCount < 3 || exprCount < 3 {
		t.Fatalf("expected at least 3 api, 3 flow, 3 expr recipes; got api=%d flow=%d expr=%d", apiCount, flowCount, exprCount)
	}
}

func TestPromptExamplesCompileCleanly(t *testing.T) {
	promptPath := filepath.Join("..", "spec", "llm-system-prompt.md")
	raw, err := os.ReadFile(promptPath)
	if err != nil {
		t.Fatalf("read llm-system-prompt.md: %v", err)
	}
	blocks := extractFencedBlocks(string(raw))
	apiFiles := map[string]string{}
	flowsChecked := 0
	for _, b := range blocks {
		if strings.HasPrefix(b.tag, "flowlang-api:") {
			name := strings.TrimPrefix(b.tag, "flowlang-api:")
			if _, diags := ParseAPI(name, b.body); HasErrors(diags) {
				t.Fatalf("llm-system-prompt.md:%d (%s) ParseAPI failed: %v", b.line, name, diags)
			}
			apiFiles[name] = b.body
		} else if strings.HasPrefix(b.tag, "flowlang-flow:") {
			name := strings.TrimPrefix(b.tag, "flowlang-flow:")
			pol := DefaultCheckPolicy()
			pol.RequireDocs = true
			compiled, diags := CompileFlow(name, b.body, CheckOptions{
				SourceLoader: MapSourceLoader{Files: apiFiles},
				Policy:       &pol,
			})
			if HasErrors(diags) || compiled == nil {
				t.Fatalf("llm-system-prompt.md:%d (%s) CompileFlow failed: %v", b.line, name, diags)
			}
			flowsChecked++
		}
	}
	if len(apiFiles) == 0 || flowsChecked == 0 {
		t.Fatalf("expected at least 1 api and 1 flow example in llm-system-prompt.md, got api=%d flow=%d", len(apiFiles), flowsChecked)
	}
}

func TestDocsCoverAllBuiltinsAndDiagnosticCodes(t *testing.T) {
	docPath := filepath.Join("..", "docs", "builtins-and-errors.md")
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read builtins-and-errors.md: %v", err)
	}
	text := string(raw)

	for name := range builtinFuncs {
		if !strings.Contains(text, "`"+name+"(") {
			t.Errorf("builtin %q is missing from docs/builtins-and-errors.md", name)
		}
	}

	allCodes := []string{
		CodeSyntaxUnexpected, CodeImportInvalid, CodeSymbolUndefined,
		CodeSymbolDuplicate, CodeSymbolShadowing, CodeCycleDAG, CodeCycleFn,
		CodeTypeMismatch, CodeNullableAssign, CodeNullableDeref,
		CodeAnnUnknown, CodeAnnType, CodeSecEffect, CodeSecEnvLeak,
		CodeSecTaintExposed, CodeBudgetUnbounded, CodeBudgetExceeded,
		CodeDocRequired, CodePolicyInvalid,
		CodeWarnDeprecated, CodeWarnDynamicAny, CodeWarnTaint, CodeWarnUnused,
	}
	for _, code := range allCodes {
		if !strings.Contains(text, "`"+code+"`") {
			t.Errorf("diagnostic code %q is missing from docs/builtins-and-errors.md", code)
		}
	}
}
