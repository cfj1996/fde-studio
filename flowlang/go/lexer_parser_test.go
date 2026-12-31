package flowlang

import "testing"

func TestLexerThreeTierCommentsAndUTF16Spans(t *testing.T) {
	src := "// 普通注释应被忽略\n/// 第一行文档\n/// 第二行文档\n@title(\"订单😀\")\nstatus?: string\n"
	toks, diags := tokenize("test.flow", src)
	if HasErrors(diags) {
		t.Fatalf("unexpected lexer errors: %v", diags)
	}
	var docs []string
	var titleTok Token
	var statusTok Token
	for _, tok := range toks {
		if tok.Kind == TokDocComment {
			docs = append(docs, tok.Text)
		}
		if tok.Kind == TokString && tok.Text == "订单😀" {
			titleTok = tok
		}
		if tok.Kind == TokIdent && tok.Text == "status" {
			statusTok = tok
		}
	}
	if len(docs) != 2 || docs[0] != "第一行文档" || docs[1] != "第二行文档" {
		t.Fatalf("unexpected doc comments: %#v", docs)
	}
	// "@title(" is 7 ASCII chars -> string starts at col 8, UTF16Col 8;
	// "\"订单😀\"" has 2 quotes + 2 CJK BMP + 1 non-BMP emoji (2 UTF-16 code units) => 5 Unicode cols, 6 UTF-16 units.
	if titleTok.Span.Line != 4 || titleTok.Span.Col != 8 || titleTok.Span.UTF16Col != 8 {
		t.Fatalf("unexpected string start span: %+v", titleTok.Span)
	}
	if titleTok.Span.EndCol-titleTok.Span.Col != 5 {
		t.Fatalf("expected 5 unicode code points, got span %+v", titleTok.Span)
	}
	if titleTok.Span.EndUTF16Col-titleTok.Span.UTF16Col != 6 {
		t.Fatalf("expected 6 UTF-16 code units (emoji surrogate pair), got span %+v", titleTok.Span)
	}
	if statusTok.Span.Line != 5 || statusTok.Span.Col != 1 {
		t.Fatalf("unexpected status span: %+v", statusTok.Span)
	}
}

func TestParseExprPrecedenceAndNullSafety(t *testing.T) {
	expr, diags := ParseExpr("expr.flow", `store?.name ?? "未知" + "门店"`)
	if HasErrors(diags) {
		t.Fatalf("unexpected parse errors: %v", diags)
	}
	bin, ok := expr.(*BinaryExpr)
	if !ok || bin.Op != TokCoalesce {
		t.Fatalf("expected top-level ?? binary expr, got %T (%+v)", expr, expr)
	}
	mem, ok := bin.Left.(*MemberExpr)
	if !ok || !mem.Optional || mem.Field != "name" {
		t.Fatalf("expected optional member store?.name, got %#v", bin.Left)
	}
	rhs, ok := bin.Right.(*BinaryExpr)
	if !ok || rhs.Op != TokPlus {
		t.Fatalf("expected higher-precedence + on RHS of ??, got %#v", bin.Right)
	}

	// Arithmetic precedence: 1 + 2 * 3 == 7
	expr2, diags2 := ParseExpr("expr2.flow", `1 + 2 * 3 == 7`)
	if HasErrors(diags2) {
		t.Fatalf("unexpected parse errors: %v", diags2)
	}
	cmp := expr2.(*BinaryExpr)
	if cmp.Op != TokEq {
		t.Fatalf("expected == at top, got %s", cmp.Op)
	}
	add := cmp.Left.(*BinaryExpr)
	if add.Op != TokPlus || add.Right.(*BinaryExpr).Op != TokStar {
		t.Fatalf("unexpected arithmetic precedence tree: %#v", add)
	}
}

func TestParseAPIAndFlowDeclarative(t *testing.T) {
	apiFile, diags := ParseAPI("mall.api", sampleMallAPI)
	if HasErrors(diags) {
		t.Fatalf("ParseAPI errors: %v", diags)
	}
	if len(apiFile.Connectors) != 1 || len(apiFile.Types) != 2 || len(apiFile.Endpoints) != 2 {
		t.Fatalf("unexpected API counts: conn=%d types=%d ep=%d", len(apiFile.Connectors), len(apiFile.Types), len(apiFile.Endpoints))
	}
	cat, catDiags := BuildCatalog(apiFile)
	if HasErrors(catDiags) {
		t.Fatalf("BuildCatalog errors: %v", catDiags)
	}
	ep, ok := cat.LookupEndpoint("mall.orders.list")
	if !ok || ep.Effect != EffectRead || ep.Pagination == nil {
		t.Fatalf("unexpected orders endpoint: %+v", ep)
	}

	flowFile, fDiags := ParseFlow("orders.flow", sampleOrdersFlow)
	if HasErrors(fDiags) {
		t.Fatalf("ParseFlow errors: %v", fDiags)
	}
	if len(flowFile.Imports) != 1 || len(flowFile.Functions) != 2 || flowFile.Flow == nil {
		t.Fatalf("unexpected FlowFile structure: %+v", flowFile)
	}
	if len(flowFile.Flow.Fetches) != 2 || len(flowFile.Flow.Views) != 1 || flowFile.Flow.Output == nil {
		t.Fatalf("unexpected FlowDecl sections: %+v", flowFile.Flow)
	}
	if flowFile.Flow.Doc != "分页查询订单并关联门店" {
		t.Fatalf("expected attached doc comment, got %q", flowFile.Flow.Doc)
	}
}
