package flowlang

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

func buildDemoCryptoRegistry(version string) *FuncRegistry {
	nonDet := false
	reg := NewFuncRegistry()
	reg.MustRegister(FuncManifest{
		Name:          "encrypt_name",
		Doc:           "Encrypt customer name using platform crypto service",
		Params:        []string{"string?"},
		Return:        "string",
		ClearsTaint:   true,
		Version:       version,
		Cost:          5,
		Deterministic: &nonDet,
	}, func(_ *EvalContext, args []Value) (Value, error) {
		if args[0].IsNull() {
			return StringValue(""), nil
		}
		return StringValue("enc_name:" + hex.EncodeToString([]byte(args[0].Str))), nil
	})

	reg.MustRegister(FuncManifest{
		Name:        "encrypt_bank_card",
		Doc:         "Encrypt bank card number using platform crypto service",
		Params:      []string{"string?"},
		Return:      "string",
		ClearsTaint: true,
		Version:     version,
		Cost:        5,
	}, func(_ *EvalContext, args []Value) (Value, error) {
		if args[0].IsNull() {
			return StringValue(""), nil
		}
		return StringValue("enc_card:" + hex.EncodeToString([]byte(args[0].Str))), nil
	})
	return reg
}

func TestPlatformFuncRegistryEncryptPIIAndDigestPinning(t *testing.T) {
	apiSrc := `
connector crm { protocol: http }
type Customer {
  id: string
  @pii
  user_name: string
  @pii
  bank_card: string
}
endpoint crm.customers.list {
  connector: crm
  effect: read
  method: GET
  path: "/customers"
  input {}
  output: list<Customer>
}
`
	flowSrc := `
import crm from "./crm.api"

/// 导出客户列表并对姓名与银行卡号执行平台加密
flow export_customers {
  fetch customers = crm.customers.list {
    with {}
  }

  output customers {
    select {
      id: id
      user_name_cipher: encrypt_name(user_name)
      bank_card_cipher: encrypt_bank_card(bank_card)
      bank_card_display: mask_bank_card(bank_card)
    }
  }
}
`
	loader := MapSourceLoader{Files: map[string]string{"crm.api": apiSrc}}

	// 1. Without registering platform functions, flow fails with E_SYMBOL_UNDEFINED
	if _, diags := CompileFlow("export.flow", flowSrc, CheckOptions{SourceLoader: loader}); !HasErrors(diags) {
		t.Fatal("expected compile failure when platform functions are not registered")
	}

	// 2. With v1.0.0 crypto registry, @pii taint is cleared and execution calls native Go handlers
	regV1 := buildDemoCryptoRegistry("1.0.0")
	compiledV1, diags := CompileFlow("export.flow", flowSrc, CheckOptions{
		SourceLoader: loader,
		Builtins:     regV1,
	})
	if HasErrors(diags) || compiledV1 == nil {
		t.Fatalf("compile with crypto registry failed: %v", diags)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"crm.customers.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{
					Data: ListValue([]Value{
						MapValue(map[string]Value{
							"id":        StringValue("c1"),
							"user_name": StringValue("张三"),
							"bank_card": StringValue("6222 0202 0001 1234"),
						}),
					}),
				}, nil
			},
		},
	}
	rt, err := NewRuntime(RuntimeConfig{Transport: transport, Builtins: regV1})
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.Run(context.Background(), compiledV1, RunRequest{})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	row := res.Output.List[0].Map
	if !strings.HasPrefix(row["user_name_cipher"].Str, "enc_name:") ||
		!strings.HasPrefix(row["bank_card_cipher"].Str, "enc_card:") ||
		row["bank_card_display"].Str != "6222 **** **** 1234" {
		t.Fatalf("unexpected encrypted output row: %+v", row)
	}

	// 3. Bumping platform function version MUST change IRDigest (anti-tamper pinning!)
	regV2 := buildDemoCryptoRegistry("2.0.0")
	compiledV2, diags := CompileFlow("export.flow", flowSrc, CheckOptions{
		SourceLoader: loader,
		Builtins:     regV2,
	})
	if HasErrors(diags) || compiledV2 == nil {
		t.Fatalf("compile v2 failed: %v", diags)
	}
	if compiledV1.Digest() == compiledV2.Digest() {
		t.Fatalf("expected IRDigest to change when extern_func version changes (%s)", compiledV1.Digest())
	}

	// 4. Manifest export -> Protocol JSON static check works without runtime handlers!
	manifestBytes, err := regV1.ManifestJSON()
	if err != nil {
		t.Fatal(err)
	}
	var manifests []FuncManifest
	if err := json.Unmarshal(manifestBytes, &manifests); err != nil || len(manifests) != 2 {
		t.Fatalf("unexpected ManifestJSON: %s", string(manifestBytes))
	}
	protoReq, _ := json.Marshal(ProtocolRequest{
		Version: "v1",
		Method:  "check_flow",
		Params: mustMarshalRaw(map[string]any{
			"filename":     "export.flow",
			"src":          flowSrc,
			"files":        map[string]string{"crm.api": apiSrc},
			"extern_funcs": manifests,
		}),
	})
	var protoResp ProtocolResponse
	if err := json.Unmarshal(HandleProtocolJSON(protoReq), &protoResp); err != nil || !protoResp.OK {
		t.Fatalf("protocol check_flow with extern_funcs failed: %+v", protoResp)
	}
}

func TestPlatformFuncRegistryGuardrails(t *testing.T) {
	reg := NewFuncRegistry()
	noop := func(_ *EvalContext, _ []Value) (Value, error) { return IntValue(0), nil }

	// Cannot shadow core builtins
	for _, core := range []string{"sum", "decimal", "mask_phone", "has"} {
		if err := reg.Register(FuncManifest{Name: core, Params: []string{"string"}, Return: "string"}, noop); err == nil {
			t.Fatalf("expected shadowing core builtin %q to fail", core)
		}
	}
	// Invalid type rejected
	if err := reg.Register(FuncManifest{Name: "bad_sig", Params: []string{"not_a_type"}, Return: "int"}, noop); err == nil {
		t.Fatal("expected invalid param type to fail")
	}
	// Strict non-null enforcement on custom platform function
	reg.MustRegister(FuncManifest{Name: "double_int", Params: []string{"int"}, Return: "int"}, func(_ *EvalContext, args []Value) (Value, error) {
		return IntValue(args[0].Int * 2), nil
	})
	if _, diags := CompileExpr("bad.expr", `double_int(x)`, StaticEnv{"x": IntType().AsNullable()}, IntType(), ExprCheckOptions{Builtins: reg}); !HasErrors(diags) {
		t.Fatal("expected passing int? into required int param of custom func to fail")
	}
	// Manifest-only registry errors cleanly if accidentally evaluated at runtime
	mo, err := NewManifestOnlyRegistry([]FuncManifest{{Name: "remote_only", Params: []string{"int"}, Return: "int"}})
	if err != nil {
		t.Fatal(err)
	}
	ce, diags := CompileExpr("mo.expr", `remote_only(1)`, StaticEnv{}, IntType(), ExprCheckOptions{Builtins: mo})
	if HasErrors(diags) {
		t.Fatalf("compile failed: %v", diags)
	}
	rt, _ := NewRuntime(RuntimeConfig{Builtins: mo})
	if _, err := rt.EvalExpr(context.Background(), ce, nil); err == nil {
		t.Fatal("expected manifest-only handler to fail at runtime")
	}
}

func TestSharedFnLibraryImportAndIRRoundTrip(t *testing.T) {
	fnLib := `
/// 分转元并按折扣抹零为 .99 心理价
fn vip_price_99(fen: int, rate: decimal) -> decimal = decimal(floor(fen / 100 * rate)) + 0.99
`
	apiSrc := `
connector shop { protocol: http }
type Sku { id: string, price_fen: int }
endpoint shop.skus.list {
  connector: shop
  effect: read
  method: GET
  path: "/skus"
  input {}
  output: list<Sku>
}
`
	flowSrc := `
import shop from "./shop.api"
import pricing from "./pricing.fn"

/// 使用共享 .fn 库计算会员心理价
flow vip_catalog {
  inputs { rate: decimal = 0.85 }
  fetch skus = shop.skus.list { with {} }
  output skus {
    derive { vip_yuan: vip_price_99(price_fen, input.rate) }
  }
}
`
	loader := MapSourceLoader{Files: map[string]string{
		"shop.api":   apiSrc,
		"pricing.fn": fnLib,
	}}
	compiled, diags := CompileFlow("vip.flow", flowSrc, CheckOptions{SourceLoader: loader})
	if HasErrors(diags) || compiled == nil {
		t.Fatalf("compile with .fn import failed: %v", diags)
	}

	transport := &MemoryTransport{
		Handlers: map[string]func(context.Context, TransportRequest) (*TransportResponse, error){
			"shop.skus.list": func(_ context.Context, _ TransportRequest) (*TransportResponse, error) {
				return &TransportResponse{
					Data: ListValue([]Value{
						MapValue(map[string]Value{"id": StringValue("s1"), "price_fen": IntValue(10000)}),
					}),
				}, nil
			},
		},
	}
	rt, _ := NewRuntime(RuntimeConfig{Transport: transport})
	res, err := rt.Run(context.Background(), compiled, RunRequest{})
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	// 10000 / 100 * 0.85 = 85 -> floor = 85 -> + 0.99 = 85.99
	if got := res.Output.List[0].Map["vip_yuan"].Dec.String(); got != "85.99" {
		t.Fatalf("vip_yuan = %s, want 85.99", got)
	}

	// Reload from JCS IR without needing .fn file again!
	irBytes, err := compiled.MarshalJCS()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadCompiledIR(irBytes, compiled.catalog, nil)
	if err != nil {
		t.Fatal(err)
	}
	res2, err := rt.Run(context.Background(), reloaded, RunRequest{})
	if err != nil || !res2.Output.Equal(res.Output) {
		t.Fatalf("reloaded IR output diverged: err=%v got=%+v", err, res2)
	}
}

func mustMarshalRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
