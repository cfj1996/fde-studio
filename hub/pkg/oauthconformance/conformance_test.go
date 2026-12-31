package oauthconformance_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/mockauth"
	"github.com/cfj1996/fde-studio/hub/pkg/oauthconformance"
)

func TestConformancePassesAgainstMockAuth(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil)
	issuer := "http://" + srv.Listener.Addr().String()

	cfg := mockauth.DefaultKPConfig(issuer)
	cfg.AutoApproveUser = "op_alice"
	mockSrv, err := mockauth.NewServer(cfg)
	if err != nil {
		t.Fatalf("mockauth.NewServer: %v", err)
	}
	srv.Config.Handler = mockSrv
	srv.Start()
	t.Cleanup(srv.Close)

	target := oauthconformance.TargetConfig{
		Issuer:             issuer,
		Resource:           issuer,
		ClientID:           cfg.Clients[0].ClientID,
		RedirectURI:        cfg.Clients[0].RedirectURIs[0],
		Scopes:             []string{"openid", "product:read", "product:write", "permission:read"},
		PermissionKeysPath: "/api/permission-keys",
		AuthorizeHeaders: map[string]string{
			"X-Mock-Auto-Approve-User": "op_alice",
		},
		AllowPrivateNet: true,
		HTTPTimeout:     5 * time.Second,
	}

	report, err := oauthconformance.Run(context.Background(), target)
	if err != nil {
		t.Fatalf("oauthconformance.Run returned error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("expected conformance report Passed=true against mockauth, got report: %+v", report)
	}

	wantIDs := []string{
		oauthconformance.CheckDiscoveryRFC8414,
		oauthconformance.CheckAuthorizePKCERedirect,
		oauthconformance.CheckTokenExchangeReplay,
		oauthconformance.CheckRefreshRotationReplay,
		oauthconformance.CheckRevokeRFC7009,
		oauthconformance.CheckPermissionKeysContract,
	}
	if len(report.Checks) != len(wantIDs) {
		t.Fatalf("expected %d checks, got %d: %+v", len(wantIDs), len(report.Checks), report.Checks)
	}
	for i, wantID := range wantIDs {
		got := report.Checks[i]
		if got.ID != wantID {
			t.Errorf("checks[%d].ID = %q, want %q", i, got.ID, wantID)
		}
		if got.Status != oauthconformance.StatusPassed {
			t.Errorf("check %s status = %q, want %q (detail: %s)", got.ID, got.Status, oauthconformance.StatusPassed, got.Detail)
		}
	}
}
