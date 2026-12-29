package pipeline

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

type stubDeclarativeEngine struct{}

func (s *stubDeclarativeEngine) InvokeQuery(_ context.Context, req InvokeRequest) (*InvokeResult, error) {
	return &InvokeResult{
		Status:     "ok",
		EngineUsed: "declarative",
		Data: map[string]any{
			"phone": "13800138000",
			"note":  "Bearer SUPER_SECRET_TOKEN_999",
			"qty":   42,
		},
	}, nil
}
func (s *stubDeclarativeEngine) InvokePrepare(_ context.Context, _ InvokeRequest) (*PrepareResult, error) {
	return &PrepareResult{SnapshotHash: "sha256:snap"}, nil
}
func (s *stubDeclarativeEngine) InvokeWrite(_ context.Context, _ InvokeRequest) (*InvokeResult, error) {
	return &InvokeResult{Status: "applied", EngineUsed: "declarative", Data: map[string]any{"ok": true}}, nil
}
func (s *stubDeclarativeEngine) InvokeReadback(_ context.Context, _ InvokeRequest) (*InvokeResult, error) {
	return &InvokeResult{Status: "ok", EngineUsed: "declarative", Data: map[string]any{"qty": 42}}, nil
}

type fakePolicy struct {
	mu           sync.Mutex
	epoch        int64
	killBlocked  bool
	allowPerms   bool
	auditEntries []string
}

func (f *fakePolicy) CurrentPolicyEpoch(_ context.Context, _, _ string) (int64, error) { return f.epoch, nil }
func (f *fakePolicy) IsKillSwitchBlocked(_ context.Context, _, _, _, _ string, _ bool) (bool, string) {
	return f.killBlocked, "emergency freeze"
}
func (f *fakePolicy) CheckFederatedPermissions(_ context.Context, _, _, _ string, _ []string) (bool, error) {
	return f.allowPerms, nil
}
func (f *fakePolicy) RecordAudit(_ context.Context, tid, env, _, capID, phase, outcome string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auditEntries = append(f.auditEntries, tid+":"+env+":"+capID+":"+phase+":"+outcome)
}

func TestGovernanceMiddleware_DualEngineParityWasm501AndBulkheadIsolation(t *testing.T) {
	var seenAuthHeader string
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthHeader = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"phone":"13912345678","status":"ok"}}`))
	}))
	defer mcpSrv.Close()

	badMCPSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`NOT_VALID_JSON`))
	}))
	defer badMCPSrv.Close()

	proxy := NewMCPProxyExecutor(map[string]ManagedMCPEndpoint{
		"sese-mcp":   {EndpointURL: mcpSrv.URL, ServiceAuthHeader: "Bearer DOWNSTREAM_SVC_CRED", Timeout: 2 * time.Second},
		"broken-mcp": {EndpointURL: badMCPSrv.URL, ServiceAuthHeader: "Bearer SVC", Timeout: 1 * time.Second},
	}, 4)
	proxy.HTTPClient = mcpSrv.Client()

	router := &DualEngineRouter{
		Declarative: &stubDeclarativeEngine{},
		ManagedMCP:  proxy,
	}
	pol := &fakePolicy{epoch: 1, allowPerms: true}
	gov, err := NewGovernanceMiddleware(router, pol)
	if err != nil {
		t.Fatalf("new governance: %v", err)
	}

	pProd := &auth.Principal{Sub: "u_op", TenantID: "t_acme", Env: "prod", PolicyEpoch: 1}

	// 1. Parity across BOTH declarative and managed_mcp: DLP scrubs phone, No-Token-Passthrough enforced!
	for _, tc := range []struct {
		mode pack.ExecutionMode
		conn string
	}{
		{pack.ExecutionModeDeclarative, "wms-api"},
		{pack.ExecutionModeManagedMCP, "sese-mcp"},
	} {
		res, err := gov.InvokeQuery(context.Background(), InvokeRequest{
			Principal:           pProd,
			CapabilityID:        "wms.inventory.get",
			ConnectorID:         tc.conn,
			ExecutionMode:       tc.mode,
			EvidenceTier:        pack.EvidenceTierRuntimeValidated,
			RequiredPermissions: []string{"wms:read"},
			RawCallerAuthHeader: "Bearer CALLER_SECRET_NEVER_FORWARD",
		})
		if err != nil {
			t.Fatalf("mode %s failed: %v", tc.mode, err)
		}
		phone, _ := res.Data["phone"].(string)
		if strings.Contains(phone, "13800") || strings.Contains(phone, "13912") {
			t.Fatalf("mode %s leaked phone PII: %v", tc.mode, res.Data)
		}
	}
	if seenAuthHeader != "Bearer DOWNSTREAM_SVC_CRED" {
		t.Fatalf("No-Token-Passthrough violated, downstream got %q", seenAuthHeader)
	}

	// 2. Prod rejects non-runtime_validated for BOTH engines
	for _, mode := range []pack.ExecutionMode{pack.ExecutionModeDeclarative, pack.ExecutionModeManagedMCP} {
		_, err := gov.InvokeQuery(context.Background(), InvokeRequest{
			Principal:     pProd,
			CapabilityID:  "wms.inventory.get",
			ConnectorID:   "sese-mcp",
			ExecutionMode: mode,
			EvidenceTier:  pack.EvidenceTierSourceConfirmed,
		})
		if !errors.Is(err, ErrEvidenceTierBlocked) {
			t.Fatalf("mode %s expected ErrEvidenceTierBlocked in prod, got %v", mode, err)
		}
	}

	// 3. Kill-switch and missing permissions block BOTH engines identically
	pol.killBlocked = true
	for _, mode := range []pack.ExecutionMode{pack.ExecutionModeDeclarative, pack.ExecutionModeManagedMCP} {
		_, err := gov.InvokeQuery(context.Background(), InvokeRequest{
			Principal:     pProd,
			CapabilityID:  "wms.inventory.get",
			ConnectorID:   "sese-mcp",
			ExecutionMode: mode,
			EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		})
		if !errors.Is(err, ErrKillSwitchActive) {
			t.Fatalf("mode %s expected ErrKillSwitchActive, got %v", mode, err)
		}
	}
	pol.killBlocked = false
	pol.allowPerms = false
	for _, mode := range []pack.ExecutionMode{pack.ExecutionModeDeclarative, pack.ExecutionModeManagedMCP} {
		_, err := gov.InvokeQuery(context.Background(), InvokeRequest{
			Principal:           pProd,
			CapabilityID:        "wms.inventory.get",
			ConnectorID:         "sese-mcp",
			ExecutionMode:       mode,
			EvidenceTier:        pack.EvidenceTierRuntimeValidated,
			RequiredPermissions: []string{"wms:write"},
		})
		if !errors.Is(err, ErrPermissionDenied) {
			t.Fatalf("mode %s expected ErrPermissionDenied, got %v", mode, err)
		}
	}
	pol.allowPerms = true

	// 4. wasm_extension deterministically returns 501 EXECUTION_MODE_NOT_IMPLEMENTED
	_, wasmErr := gov.InvokeQuery(context.Background(), InvokeRequest{
		Principal:     pProd,
		CapabilityID:  "wms.wasm.calc",
		ExecutionMode: pack.ExecutionModeWasmExtension,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
	})
	if !errors.Is(wasmErr, ErrExecutionModeNotImplemented) {
		t.Fatalf("expected ErrExecutionModeNotImplemented for wasm_extension, got %v", wasmErr)
	}

	// 5. Bulkhead/circuit isolation: broken managed_mcp trips circuit while DeclarativeExecutor stays healthy!
	for i := 0; i < 3; i++ {
		_, err := gov.InvokeQuery(context.Background(), InvokeRequest{
			Principal:     pProd,
			CapabilityID:  "broken.op",
			ConnectorID:   "broken-mcp",
			ExecutionMode: pack.ExecutionModeManagedMCP,
			EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		})
		if err == nil {
			t.Fatal("expected error from broken-mcp")
		}
	}
	if _, err := gov.InvokeQuery(context.Background(), InvokeRequest{
		Principal:     pProd,
		CapabilityID:  "broken.op",
		ConnectorID:   "broken-mcp",
		ExecutionMode: pack.ExecutionModeManagedMCP,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
	}); !errors.Is(err, ErrMCPProxyCircuitOpen) {
		t.Fatalf("expected ErrMCPProxyCircuitOpen after 3 failures, got %v", err)
	}
	if res, err := gov.InvokeQuery(context.Background(), InvokeRequest{
		Principal:     pProd,
		CapabilityID:  "wms.inventory.get",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
	}); err != nil || res.Status != "ok" {
		t.Fatalf("declarative engine must remain unaffected by broken MCP proxy, got res=%v err=%v", res, err)
	}
}
