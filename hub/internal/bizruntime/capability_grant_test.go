package bizruntime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
	"github.com/cfj1996/flowlang"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testCapProviderAPI = `
connector sf_http {
  protocol: http
}

type WaybillResp {
  status: string
  eta: string
  courier_phone: string @pii
}

endpoint sf.waybill.get {
  connector: sf_http
  effect: read
  method: GET
  path: "/internal/secret/waybill/{waybill_no}"
  input {
    waybill_no: string
  }
  output: WaybillResp
}
`

const testCapProviderFlow = `
import sf from "api/sf"

/// Track shipment status and courier contact
flow track_waybill {
  inputs {
    waybill_no: string
  }
  fetch wb = sf.waybill.get {
    with { waybill_no: input.waybill_no }
  }
  output {
    status: wb.status
    eta: wb.eta
    courier_phone: wb.courier_phone
  }
}
`

const testCapConsumerFlow = `
import sf_track from "@sf-express/logistics/flow/track"

flow order_track {
  inputs {
    waybill_no: string
  }
  use tr = sf_track {
    with { waybill_no: input.waybill_no }
  }
  output {
    status: tr.status
    eta: tr.eta
    masked_phone: mask_phone(tr.courier_phone)
  }
}
`

type capTestEmployeeAuth struct {
	principals map[string]EmployeePrincipal
}

func (a *capTestEmployeeAuth) AuthenticateEmployee(r *http.Request) (*EmployeePrincipal, error) {
	raw := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
	p, ok := a.principals[raw]
	if !ok {
		return nil, ErrForbidden
	}
	cp := p
	return &cp, nil
}

type capTestHarness struct {
	mux     *http.ServeMux
	stores  *Stores
	packs   *PackService
	oauth   *OAuthService
	relSvc  *ReleaseService
	apprSvc *ReleaseApprovalService
	capSvc  *CapabilityGrantService
	rtSvc   *RuntimeService
	priv    ed25519.PrivateKey
}

func newCapTestHarness(t *testing.T) *capTestHarness {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	kek := bytes.Repeat([]byte{0x55}, 32)
	cipher, err := security.NewEnvelopeCipher("v1", map[string][]byte{"v1": kek})
	if err != nil {
		t.Fatal(err)
	}
	stores := NewMemoryStores()
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	packs := NewPackService(stores, map[string]ed25519.PublicKey{"dev-k1": pub}, 1, nowFn)
	oauth := NewOAuthService(stores, cipher, OAuthServiceOptions{Now: nowFn})
	relSvc := NewReleaseService(stores, packs, cipher, true, nowFn)
	capSvc := NewCapabilityGrantService(stores, packs, cipher, nowFn)
	confirmKey := bytes.Repeat([]byte{0x77}, 32)
	rtSvc, err := NewRuntimeService(stores, packs, oauth, confirmKey, nowFn)
	if err != nil {
		t.Fatal(err)
	}
	rtSvc.SetCapabilityService(capSvc)

	adminAuth := control.NewStaticTokenAuthenticator(map[string]control.AdminPrincipal{
		"tok-dev":     {UserID: "dev_alice", TenantID: "t_cap", Role: control.RolePackSubmitter},
		"tok-admin":   {UserID: "admin_bob", TenantID: "t_cap", Role: control.RolePlatformAdmin},
		"tok-auditor": {UserID: "aud_carol", TenantID: "t_cap", Role: control.RoleAuditor},
	})
	empAuth := &capTestEmployeeAuth{
		principals: map[string]EmployeePrincipal{
			"tok-emp": {TenantID: "t_cap", UserID: "emp_dave", PolicyEpoch: 1},
		},
	}

	ctrlHandler := NewControlHandler(packs, oauth, stores, adminAuth)
	ctrlHandler.SetReleaseService(relSvc)
	ctrlHandler.SetCapabilityService(capSvc)
	apiHandler := NewRuntimeHandler(rtSvc, oauth, empAuth)
	apiHandler.SetCapabilityService(capSvc)

	mux := http.NewServeMux()
	ctrlHandler.RegisterRoutes(mux)
	apiHandler.RegisterRoutes(mux)
	return &capTestHarness{
		mux:     mux,
		stores:  stores,
		packs:   packs,
		oauth:   oauth,
		relSvc:  relSvc,
		apprSvc: ctrlHandler.approvals,
		capSvc:  capSvc,
		rtSvc:   rtSvc,
		priv:    priv,
	}
}

func buildSignedProviderArchive(t *testing.T, priv ed25519.PrivateKey, version, extraSummary string) []byte {
	t.Helper()
	p := &bizpack.Pack{
		Manifest: bizpack.Manifest{
			APIVersion:    bizpack.APIVersionV02,
			Kind:          bizpack.KindPack,
			ID:            "@sf-express/logistics",
			Version:       version,
			SecurityEpoch: 1,
			Auth:          bizpack.AuthConfig{Type: "none"},
			Exports: map[string]bizpack.PackExportEntry{
				"flow/track": {
					From:    "flows/track.flow",
					Effect:  "read",
					Summary: "Track waybill status" + extraSummary,
				},
			},
		},
		APIFiles:  map[string]string{"apis/sf.api": testCapProviderAPI},
		FlowFiles: map[string]string{"flows/track.flow": testCapProviderFlow},
	}
	raw, err := bizpack.BuildArchive(p, bizpack.BuildOptions{
		KeyID:      "dev-k1",
		PrivateKey: priv,
		VerifiedAt: time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("build provider archive %s: %v", version, err)
	}
	return raw
}

func buildSignedConsumerArchive(t *testing.T, priv ed25519.PrivateKey, version, providerVersion, providerBundleSHA string, stub flowlang.CapabilityPackageStub) []byte {
	t.Helper()
	p := &bizpack.Pack{
		Manifest: bizpack.Manifest{
			APIVersion:    bizpack.APIVersionV02,
			Kind:          bizpack.KindPack,
			ID:            "order-app",
			Version:       version,
			SecurityEpoch: 1,
			Auth:          bizpack.AuthConfig{Type: "none"},
			Dependencies: map[string]bizpack.PackDependency{
				"@sf-express/logistics": {
					Version: providerVersion,
					Mode:    bizpack.DependencyModeCapability,
				},
			},
		},
		Lock: &bizpack.PackLock{
			LockVersion: bizpack.PackLockVersionV1,
			Packages: map[string]bizpack.LockedPackage{
				"@sf-express/logistics": {
					Version:                providerVersion,
					Mode:                   bizpack.DependencyModeCapability,
					BundleSHA256:           providerBundleSHA,
					SignerKeyID:            "dev-k1",
					ExportedContractSHA256: stub.ExportedContractSHA256,
				},
			},
		},
		CapabilityStubs: map[string]flowlang.CapabilityPackageStub{
			"@sf-express/logistics": stub,
		},
		FlowFiles: map[string]string{
			"flows/order_track.flow": testCapConsumerFlow,
		},
	}
	raw, err := bizpack.BuildArchive(p, bizpack.BuildOptions{
		KeyID:      "dev-k1",
		PrivateKey: priv,
		VerifiedAt: time.Date(2027, 1, 1, 9, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("build consumer archive %s: %v", version, err)
	}
	return raw
}

func decodeCapErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("unmarshal error body %q: %v", string(body), err)
	}
	return env.Error.Code
}

func TestCapabilityContractStubAndGrantLifecycle(t *testing.T) {
	h := newCapTestHarness(t)
	ctx := context.Background()

	provArchive := buildSignedProviderArchive(t, h.priv, "1.0.0", "")
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", provArchive, "dev_alice"); err != nil {
		t.Fatalf("upload provider: %v", err)
	}

	// 1. GET contract-stub returns pure zero-source stub with @pii sensitivity & ZERO source code.
	stubPath := "/control/v2/bizruntime/packs/" + url.PathEscape("@sf-express/logistics") + "/versions/1.0.0/contract-stub"
	rec := doJSONReq(h.mux, http.MethodGet, stubPath, "tok-dev", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET contract-stub status=%d body=%s", rec.Code, rec.Body.String())
	}
	bodyStr := rec.Body.String()
	for _, secret := range []string{"/internal/secret/waybill", "SF_SECRET_URL", "sf_api_secret", "sf_http"} {
		if strings.Contains(bodyStr, secret) {
			t.Fatalf("contract-stub leaked %q: %s", secret, bodyStr)
		}
	}
	var stub flowlang.CapabilityPackageStub
	if err := json.Unmarshal(rec.Body.Bytes(), &stub); err != nil {
		t.Fatalf("decode stub: %v", err)
	}
	if stub.Exports["flow/track"].Output["courier_phone"].Sensitivity != "pii" {
		t.Fatalf("expected pii sensitivity in stub, got %+v", stub.Exports["flow/track"].Output["courier_phone"])
	}

	// 2. Wildcard and empty allowed_exports MUST be rejected (400).
	for _, badBody := range []string{
		`{"consumer_pack_id":"order-app","provider_pack_id":"@sf-express/logistics","allowed_exports":[]}`,
		`{"consumer_pack_id":"order-app","provider_pack_id":"@sf-express/logistics","allowed_exports":["*"]}`,
		`{"consumer_pack_id":"order-app","provider_pack_id":"@sf-express/logistics","allowed_exports":["flow/*"]}`,
	} {
		rBad := doJSONReq(h.mux, http.MethodPost, "/control/v2/bizruntime/capability-grants", "tok-admin", badBody)
		if rBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad grant %s, got %d body=%s", badBody, rBad.Code, rBad.Body.String())
		}
	}

	// 3. Create valid grant (201) + verify audit event.
	rCreate := doJSONReq(h.mux, http.MethodPost, "/control/v2/bizruntime/capability-grants", "tok-admin",
		`{"consumer_pack_id":"order-app","provider_pack_id":"@sf-express/logistics","provider_version":"1.0.0","allowed_exports":["flow/track"]}`)
	if rCreate.Code != http.StatusCreated {
		t.Fatalf("create grant status=%d body=%s", rCreate.Code, rCreate.Body.String())
	}
	var createResp struct {
		Grant CapabilityGrant `json:"grant"`
	}
	if err := json.Unmarshal(rCreate.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	grantID := createResp.Grant.ID
	if grantID == "" || len(createResp.Grant.AllowedExports) != 1 || createResp.Grant.AllowedExports[0] != "flow/track" {
		t.Fatalf("unexpected created grant: %+v", createResp.Grant)
	}

	// 4. List grants filters correctly.
	rList := doJSONReq(h.mux, http.MethodGet, "/control/v2/bizruntime/capability-grants?consumer_pack_id=order-app", "tok-auditor", "")
	if rList.Code != http.StatusOK || !strings.Contains(rList.Body.String(), grantID) {
		t.Fatalf("list grants failed: status=%d body=%s", rList.Code, rList.Body.String())
	}

	// 5. Revoke grant (DELETE) and verify hidden unless include_revoked=true.
	rDel := doJSONReq(h.mux, http.MethodDelete, "/control/v2/bizruntime/capability-grants/"+grantID, "tok-admin", `{"reason":"security_rotation"}`)
	if rDel.Code != http.StatusOK {
		t.Fatalf("revoke grant status=%d body=%s", rDel.Code, rDel.Body.String())
	}
	rListActive := doJSONReq(h.mux, http.MethodGet, "/control/v2/bizruntime/capability-grants?consumer_pack_id=order-app", "tok-auditor", "")
	if strings.Contains(rListActive.Body.String(), grantID) {
		t.Fatalf("revoked grant should not appear without include_revoked=true: %s", rListActive.Body.String())
	}
	rListAll := doJSONReq(h.mux, http.MethodGet, "/control/v2/bizruntime/capability-grants?consumer_pack_id=order-app&include_revoked=true", "tok-auditor", "")
	if !strings.Contains(rListAll.Body.String(), grantID) {
		t.Fatalf("revoked grant should appear with include_revoked=true: %s", rListAll.Body.String())
	}

	// Verify capability_grant & capability_revoke audit events were recorded.
	audits, err := h.stores.ReleaseApprovals.ListReleaseAudits(ctx, ReleaseAuditFilter{TenantID: "t_cap", PackID: "@sf-express/logistics"})
	if err != nil {
		t.Fatal(err)
	}
	seenActions := map[string]bool{}
	for _, ev := range audits {
		seenActions[ev.Action] = true
	}
	if !seenActions[ReleaseAuditCapabilityGrant] || !seenActions[ReleaseAuditCapabilityRevoke] {
		t.Fatalf("expected capability_grant and capability_revoke audit events, got %+v", seenActions)
	}

	// 6. Revoking provider version must make GET contract-stub return 409 version_revoked.
	if _, err := h.apprSvc.RevokeVersion(ctx, "t_cap", "@sf-express/logistics", "1.0.0", RevokeVersionInput{Reason: "cve"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	rRevokedStub := doJSONReq(h.mux, http.MethodGet, stubPath, "tok-dev", "")
	if rRevokedStub.Code != http.StatusConflict || decodeCapErrorCode(t, rRevokedStub.Body.Bytes()) != "version_revoked" {
		t.Fatalf("expected 409 version_revoked on revoked stub, got %d body=%s", rRevokedStub.Code, rRevokedStub.Body.String())
	}
}

func TestCapabilityPreviewProxy_SecurityGuardsAndExecution(t *testing.T) {
	h := newCapTestHarness(t)
	ctx := context.Background()

	var authHeaderSeen atomic.Value
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaderSeen.Store(r.Header.Get("X-Provider-Key"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"IN_TRANSIT","eta":"2027-01-05","courier_phone":"13812345678"}`))
	}))
	defer upstream.Close()

	provArchive := buildSignedProviderArchive(t, h.priv, "1.0.0", "")
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", provArchive, "dev_alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.SavePackEnvConfig(ctx, "t_cap", "@sf-express/logistics", "test", SavePackEnvRequest{
		BaseURL:        upstream.URL,
		AuthMode:       AuthModeTenantSecret,
		AuthHeaderName: "X-Provider-Key",
		AuthPrefix:     "Bearer",
		TenantSecret:   "sf-test-secret-999",
	}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "@sf-express/logistics", "test", DeployEnvRequest{Version: "1.0.0"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}

	preview := func(envID, exportKey string) *httptest.ResponseRecorder {
		payload := fmt.Sprintf(`{"consumer_pack_id":"order-app","provider_pack_id":"@sf-express/logistics","export_key":%q,"env_id":%q,"inputs":{"waybill_no":"SF888"}}`, exportKey, envID)
		return doJSONReq(h.mux, http.MethodPost, "/api/v2/bizruntime/capability-preview", "tok-emp", payload)
	}

	// Guard 1: prod preview MUST be hard rejected with 403 prod_preview_forbidden.
	rProd := preview("prod", "flow/track")
	if rProd.Code != http.StatusForbidden || decodeCapErrorCode(t, rProd.Body.Bytes()) != "prod_preview_forbidden" {
		t.Fatalf("expected 403 prod_preview_forbidden, got %d body=%s", rProd.Code, rProd.Body.String())
	}
	rLocal := preview("local", "flow/track")
	if rLocal.Code != http.StatusForbidden || decodeCapErrorCode(t, rLocal.Body.Bytes()) != "prod_preview_forbidden" {
		t.Fatalf("expected 403 prod_preview_forbidden for local env, got %d body=%s", rLocal.Code, rLocal.Body.String())
	}

	// Guard 2: Ungranted export MUST be rejected with 403 capability_not_granted.
	rNoGrant := preview("test", "flow/track")
	if rNoGrant.Code != http.StatusForbidden || decodeCapErrorCode(t, rNoGrant.Body.Bytes()) != "capability_not_granted" {
		t.Fatalf("expected 403 capability_not_granted, got %d body=%s", rNoGrant.Code, rNoGrant.Body.String())
	}

	// Guard 3: Grant flow/track -> 200 OK with real server-executed output & audit log recorded!
	grant, err := h.capSvc.CreateGrant(ctx, "t_cap", CreateCapabilityGrantInput{
		ConsumerPackID: "order-app",
		ProviderPackID: "@sf-express/logistics",
		AllowedExports: []string{"flow/track"},
	}, "admin_bob")
	if err != nil {
		t.Fatal(err)
	}

	rOK := preview("test", "flow/track")
	if rOK.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for granted test preview, got %d body=%s", rOK.Code, rOK.Body.String())
	}
	var resp CapabilityPreviewResponse
	if err := json.Unmarshal(rOK.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	outMap, ok := resp.Output.(map[string]any)
	if !resp.OK || !ok || outMap["status"] != "IN_TRANSIT" || resp.ProviderVersion != "1.0.0" {
		t.Fatalf("unexpected preview response: %+v", resp)
	}
	if gotHdr, _ := authHeaderSeen.Load().(string); gotHdr != "Bearer sf-test-secret-999" {
		t.Fatalf("expected provider decrypted tenant_secret header, got %q", gotHdr)
	}

	// Verify capability_preview audit event was recorded.
	audits, err := h.stores.ReleaseApprovals.ListReleaseAudits(ctx, ReleaseAuditFilter{TenantID: "t_cap", PackID: "@sf-express/logistics"})
	if err != nil {
		t.Fatal(err)
	}
	foundPreviewAudit := false
	for _, ev := range audits {
		if ev.Action == ReleaseAuditCapabilityPreview && ev.EnvID == "test" && ev.Actor == "emp_dave" {
			foundPreviewAudit = true
			break
		}
	}
	if !foundPreviewAudit {
		t.Fatalf("expected capability_preview audit event, got %+v", audits)
	}

	// Guard 4: Kill-switched provider MUST be blocked (403 forbidden).
	if err := h.stores.KillSwitches.UpsertRule(ctx, KillSwitchRule{
		TenantID: "t_cap", PackID: "@sf-express/logistics", OpID: "", Mode: engine.KillSwitchDisabled, Source: KillSwitchSourceManual, UpdatedBy: "admin_bob",
	}); err != nil {
		t.Fatal(err)
	}
	rKS := preview("test", "flow/track")
	if rKS.Code != http.StatusForbidden || decodeCapErrorCode(t, rKS.Body.Bytes()) != "forbidden" {
		t.Fatalf("expected 403 forbidden when kill-switched, got %d body=%s", rKS.Code, rKS.Body.String())
	}
	_ = h.stores.KillSwitches.DeleteRule(ctx, "t_cap", "@sf-express/logistics", "")

	// Guard 5: Revoked grant MUST block preview immediately (403 capability_not_granted).
	if _, err := h.capSvc.RevokeGrant(ctx, "t_cap", grant.ID, "expired", "admin_bob"); err != nil {
		t.Fatal(err)
	}
	rRevGrant := preview("test", "flow/track")
	if rRevGrant.Code != http.StatusForbidden || decodeCapErrorCode(t, rRevGrant.Body.Bytes()) != "capability_not_granted" {
		t.Fatalf("expected 403 capability_not_granted after grant revocation, got %d body=%s", rRevGrant.Code, rRevGrant.Body.String())
	}

	// Guard 6: Re-grant, then revoke provider version -> MUST block immediately (409 version_revoked).
	if _, err := h.capSvc.CreateGrant(ctx, "t_cap", CreateCapabilityGrantInput{
		ConsumerPackID: "order-app",
		ProviderPackID: "@sf-express/logistics",
		AllowedExports: []string{"flow/track"},
	}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.apprSvc.RevokeVersion(ctx, "t_cap", "@sf-express/logistics", "1.0.0", RevokeVersionInput{Reason: "compromised"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	rRevVer := preview("test", "flow/track")
	if rRevVer.Code != http.StatusConflict || decodeCapErrorCode(t, rRevVer.Body.Bytes()) != "version_revoked" {
		t.Fatalf("expected 409 version_revoked after provider version revocation, got %d body=%s", rRevVer.Code, rRevVer.Body.String())
	}
}

func TestProdReleaseApprovalGate_CapabilityDependencies(t *testing.T) {
	h := newCapTestHarness(t)
	ctx := context.Background()

	// Upload provider 1.0.0 and obtain its zero-source stub.
	prov100 := buildSignedProviderArchive(t, h.priv, "1.0.0", "")
	provSum, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", prov100, "dev_alice")
	if err != nil {
		t.Fatal(err)
	}
	stub, err := h.capSvc.GetContractStub(ctx, "t_cap", "@sf-express/logistics", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	// Upload consumer 1.0.0 locked to provider 1.0.0, deploy consumer to staging, submit prod release request.
	cons100 := buildSignedConsumerArchive(t, h.priv, "1.0.0", "1.0.0", provSum.BundleSHA256, *stub)
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", cons100, "dev_alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "order-app", "staging", DeployEnvRequest{Version: "1.0.0"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	relReq, err := h.apprSvc.SubmitReleaseRequest(ctx, "t_cap", SubmitReleaseRequestInput{
		PackID:       "order-app",
		Version:      "1.0.0",
		EnvID:        "prod",
		ReleaseNotes: "Initial capability-backed release",
	}, "dev_alice")
	if err != nil {
		t.Fatal(err)
	}

	approvePath := "/control/v2/bizruntime/release-requests/" + relReq.ID + "/approve"
	approveBody := `{"decision_note":"ship it","confirm_high_risk":true}`

	// 1. Provider NOT active in prod -> MUST fail with 409 capability_dependency_unsatisfied.
	r1 := doJSONReq(h.mux, http.MethodPost, approvePath, "tok-admin", approveBody)
	if r1.Code != http.StatusConflict || decodeCapErrorCode(t, r1.Body.Bytes()) != "capability_dependency_unsatisfied" {
		t.Fatalf("expected 409 capability_dependency_unsatisfied without prod provider, got %d body=%s", r1.Code, r1.Body.String())
	}

	// 2. Deploy provider 1.0.0 to prod, still NO tenant grant -> MUST fail with 409 capability_dependency_unsatisfied.
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "@sf-express/logistics", "prod", DeployEnvRequest{Version: "1.0.0"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	r2 := doJSONReq(h.mux, http.MethodPost, approvePath, "tok-admin", approveBody)
	if r2.Code != http.StatusConflict || decodeCapErrorCode(t, r2.Body.Bytes()) != "capability_dependency_unsatisfied" {
		t.Fatalf("expected 409 capability_dependency_unsatisfied without grant, got %d body=%s", r2.Code, r2.Body.String())
	}

	// 3. Grant capability -> Approve MUST succeed (200 OK)!
	if _, err := h.capSvc.CreateGrant(ctx, "t_cap", CreateCapabilityGrantInput{
		ConsumerPackID: "order-app",
		ProviderPackID: "@sf-express/logistics",
		AllowedExports: []string{"flow/track"},
	}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	r3 := doJSONReq(h.mux, http.MethodPost, approvePath, "tok-admin", approveBody)
	if r3.Code != http.StatusOK {
		t.Fatalf("expected 200 OK once provider is in prod and granted, got %d body=%s", r3.Code, r3.Body.String())
	}

	// 4. Deploy different provider 1.0.1 to prod; consumer 1.0.1 still locked to 1.0.0 bundle_sha256 -> MUST fail 409!
	prov101 := buildSignedProviderArchive(t, h.priv, "1.0.1", " v2")
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", prov101, "dev_alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "@sf-express/logistics", "prod", DeployEnvRequest{Version: "1.0.1"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	cons101 := buildSignedConsumerArchive(t, h.priv, "1.0.1", "1.0.0", provSum.BundleSHA256, *stub)
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", cons101, "dev_alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "order-app", "staging", DeployEnvRequest{Version: "1.0.1"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	relReq2, err := h.apprSvc.SubmitReleaseRequest(ctx, "t_cap", SubmitReleaseRequestInput{
		PackID:       "order-app",
		Version:      "1.0.1",
		EnvID:        "prod",
		ReleaseNotes: "Stale lock digest release",
	}, "dev_alice")
	if err != nil {
		t.Fatal(err)
	}
	r4 := doJSONReq(h.mux, http.MethodPost, "/control/v2/bizruntime/release-requests/"+relReq2.ID+"/approve", "tok-admin", approveBody)
	if r4.Code != http.StatusConflict || decodeCapErrorCode(t, r4.Body.Bytes()) != "capability_dependency_unsatisfied" {
		t.Fatalf("expected 409 capability_dependency_unsatisfied on bundle_sha256 mismatch, got %d body=%s", r4.Code, r4.Body.String())
	}
}

func TestHubCapabilityInvoker_EndToEndRunPackFlow(t *testing.T) {
	h := newCapTestHarness(t)
	ctx := context.Background()

	var providerHits atomic.Int32
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"DELIVERED","eta":"2027-01-03","courier_phone":"13987654321"}`))
	}))
	defer providerSrv.Close()

	consumerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected hit to consumer upstream server: %s", r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer consumerSrv.Close()

	// Upload & activate provider in prod with its own prod env BaseURL.
	provRaw := buildSignedProviderArchive(t, h.priv, "1.0.0", "")
	provSum, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", provRaw, "dev_alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "@sf-express/logistics", "prod", DeployEnvRequest{Version: "1.0.0"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	if err := h.stores.EnvConfigs.SaveEnvConfig(ctx, ProdEnvConfig{
		TenantID: "t_cap", PackID: "@sf-express/logistics", BaseURL: providerSrv.URL, AllowPrivateNet: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Build & activate zero-source consumer in prod with its own separate BaseURL.
	stub, err := h.capSvc.GetContractStub(ctx, "t_cap", "@sf-express/logistics", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	consRaw := buildSignedConsumerArchive(t, h.priv, "1.0.0", "1.0.0", provSum.BundleSHA256, *stub)
	if _, err := h.packs.UploadAndVerifyPack(ctx, "t_cap", consRaw, "dev_alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.relSvc.DeployToEnv(ctx, "t_cap", "order-app", "prod", DeployEnvRequest{Version: "1.0.0"}, "admin_bob"); err != nil {
		t.Fatal(err)
	}
	if err := h.stores.EnvConfigs.SaveEnvConfig(ctx, ProdEnvConfig{
		TenantID: "t_cap", PackID: "order-app", BaseURL: consumerSrv.URL, AllowPrivateNet: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Without grant -> RunPackFlow MUST fail closed!
	if _, err := h.rtSvc.RunPackFlow(ctx, "t_cap", "emp_dave", "order-app", "order_track", map[string]any{"waybill_no": "SF1001"}, false); err == nil {
		t.Fatalf("expected RunPackFlow without grant to fail closed")
	}

	// 2. Grant capability -> RunPackFlow succeeds end-to-end via HubCapabilityInvoker!
	grant, err := h.capSvc.CreateGrant(ctx, "t_cap", CreateCapabilityGrantInput{
		ConsumerPackID: "order-app",
		ProviderPackID: "@sf-express/logistics",
		AllowedExports: []string{"flow/track"},
	}, "admin_bob")
	if err != nil {
		t.Fatal(err)
	}
	resAny, err := h.rtSvc.RunPackFlow(ctx, "t_cap", "emp_dave", "order-app", "order_track", map[string]any{"waybill_no": "SF1001"}, false)
	if err != nil {
		t.Fatalf("RunPackFlow with grant failed: %v", err)
	}
	runRes, ok := resAny.(*flowlang.RunResult)
	if !ok || runRes == nil {
		t.Fatalf("expected *flowlang.RunResult, got %T", resAny)
	}
	if runRes.Output.Map["status"].Str != "DELIVERED" || runRes.Output.Map["masked_phone"].Str != "139****4321" {
		t.Fatalf("unexpected RunPackFlow output: %+v", runRes.Output.ToWireAny())
	}
	if providerHits.Load() != 1 {
		t.Fatalf("expected 1 hit to provider upstream, got %d", providerHits.Load())
	}

	// 3. DryRun also works cleanly through HubCapabilityInvoker.
	dryAny, err := h.rtSvc.RunPackFlow(ctx, "t_cap", "emp_dave", "order-app", "order_track", map[string]any{"waybill_no": "SF1001"}, true)
	if err != nil {
		t.Fatalf("DryRun RunPackFlow failed: %v", err)
	}
	dryRes, ok := dryAny.(*flowlang.DryRunResult)
	if !ok || dryRes == nil || dryRes.Output.Map["masked_phone"].Str != "139****4321" {
		t.Fatalf("unexpected DryRun output: %+v", dryAny)
	}

	// 4. Revoke grant -> RunPackFlow MUST fail closed immediately!
	if _, err := h.capSvc.RevokeGrant(ctx, "t_cap", grant.ID, "revoked", "admin_bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.rtSvc.RunPackFlow(ctx, "t_cap", "emp_dave", "order-app", "order_track", map[string]any{"waybill_no": "SF1001"}, false); err == nil {
		t.Fatalf("expected RunPackFlow after grant revoke to fail closed")
	}
}

func TestPostgresCapabilityGrantStoreAndAudits(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set; skipping live PostgreSQL capability grant verification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	stores := NewPostgresStores(pool)
	tenantID := fmt.Sprintf("pg-cap-%d", time.Now().UTC().UnixNano())
	grant := CapabilityGrant{
		ID:              newCapabilityGrantID(),
		TenantID:        tenantID,
		ConsumerPackID:  "order-app",
		ProviderPackID:  "@sf-express/logistics",
		ProviderVersion: "1.0.0",
		AllowedExports:  []string{"flow/track"},
		GrantedBy:       "admin_bob",
		GrantedAt:       time.Now().UTC(),
	}
	if err := stores.CapabilityGrants.CreateGrant(ctx, grant); err != nil {
		t.Fatalf("PG CreateGrant: %v", err)
	}
	got, err := stores.CapabilityGrants.GetGrant(ctx, tenantID, grant.ID)
	if err != nil || got.ConsumerPackID != "order-app" || len(got.AllowedExports) != 1 {
		t.Fatalf("PG GetGrant: got=%+v err=%v", got, err)
	}
	activeList, err := stores.CapabilityGrants.ListGrants(ctx, CapabilityGrantFilter{
		TenantID: tenantID, ConsumerPackID: "order-app", ProviderPackID: "@sf-express/logistics", IncludeRevoked: false,
	})
	if err != nil || len(activeList) != 1 {
		t.Fatalf("PG ListGrants active: len=%d err=%v", len(activeList), err)
	}
	if err := stores.CapabilityGrants.RevokeGrant(ctx, tenantID, grant.ID, "admin_bob", "cleanup", time.Now().UTC()); err != nil {
		t.Fatalf("PG RevokeGrant: %v", err)
	}
	activeAfter, err := stores.CapabilityGrants.ListGrants(ctx, CapabilityGrantFilter{
		TenantID: tenantID, ConsumerPackID: "order-app", IncludeRevoked: false,
	})
	if err != nil || len(activeAfter) != 0 {
		t.Fatalf("PG ListGrants after revoke expected 0, got %d err=%v", len(activeAfter), err)
	}
	allAfter, err := stores.CapabilityGrants.ListGrants(ctx, CapabilityGrantFilter{
		TenantID: tenantID, ConsumerPackID: "order-app", IncludeRevoked: true,
	})
	if err != nil || len(allAfter) != 1 || allAfter[0].RevokedAt == nil {
		t.Fatalf("PG ListGrants include_revoked: got=%+v err=%v", allAfter, err)
	}

	// Verify all three new capability audit actions pass PostgreSQL CHECK constraint!
	for _, act := range []string{ReleaseAuditCapabilityGrant, ReleaseAuditCapabilityRevoke, ReleaseAuditCapabilityPreview} {
		if err := stores.ReleaseApprovals.AppendReleaseAudit(ctx, ReleaseAuditEvent{
			TenantID: tenantID,
			PackID:   "@sf-express/logistics",
			Version:  "1.0.0",
			EnvID:    "test",
			Action:   act,
			Actor:    "admin_bob",
			Detail:   map[string]any{"grant_id": grant.ID},
		}); err != nil {
			t.Fatalf("PG AppendReleaseAudit(%s): %v", act, err)
		}
	}
}
