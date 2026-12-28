package control_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/golang-jwt/jwt/v5"
)

type kbTestEnv struct {
	api            *control.API
	handler        http.Handler
	accSvc         *auth.AccountService
	sessMgr        *auth.SessionManager
	privKey        ed25519.PrivateKey
	adminAToken    string
	adminAUserID   string
	opAToken       string
	audAToken      string
	devAJWTToken   string
	devAFdeToken   string
	devAFdeTokenID string
	devAUserID     string
	memberAToken   string
	memberAUserID  string
	adminBToken    string
	devBToken      string
}

func setupKnowledgeDraftsTestEnv(t *testing.T) *kbTestEnv {
	t.Helper()
	ctx := context.Background()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}

	accStore := auth.NewInMemoryAccountStore()
	sessStore := auth.NewInMemorySessionStore()
	epochs := auth.NewInMemoryAuthStore()
	accSvc := auth.NewAccountService(accStore, epochs)
	sessMgr, err := auth.NewSessionManager(sessStore, epochs, auth.SessionConfig{
		PrivateKey: priv,
		Issuer:     "fde-hub",
	})
	if err != nil {
		t.Fatalf("new session manager: %v", err)
	}

	mkUser := func(tenantID, email string, role auth.AccountRole) (auth.UserAccount, auth.TokenPair) {
		t.Helper()
		inv, err := accSvc.IssueInvite(ctx, auth.IssueInviteInput{
			TenantID: tenantID,
			Email:    email,
			Role:     role,
		})
		if err != nil {
			t.Fatalf("issue invite %s: %v", email, err)
		}
		user, err := accSvc.AcceptInvite(ctx, inv.Invite.InviteID, inv.InviteToken, email, "StrongPass1!")
		if err != nil {
			t.Fatalf("accept invite %s: %v", email, err)
		}
		pair, err := sessMgr.CreateSession(ctx, user, auth.DeviceMeta{})
		if err != nil {
			t.Fatalf("create session %s: %v", email, err)
		}
		return user, pair
	}

	adminA, adminAPair := mkUser("tenant-a", "admin@a.local", auth.RoleTenantAdmin)
	_, opAPair := mkUser("tenant-a", "op@a.local", auth.RoleOperator)
	_, audAPair := mkUser("tenant-a", "aud@a.local", auth.RoleAuditor)
	devA, devAPair := mkUser("tenant-a", "dev@a.local", auth.RoleFDEDeveloper)
	memberA, memberAPair := mkUser("tenant-a", "member@a.local", auth.RoleMember)
	_, adminBPair := mkUser("tenant-b", "admin@b.local", auth.RoleTenantAdmin)
	_, devBPair := mkUser("tenant-b", "dev@b.local", auth.RoleFDEDeveloper)

	dtRes, err := accSvc.IssueDeveloperToken(ctx, devA.UserID, "Studio Dev A", []string{"pack:submit", "catalog:read"}, time.Hour)
	if err != nil {
		t.Fatalf("issue dev token: %v", err)
	}

	compAuth := &control.CompositeAuthenticator{
		Sessions: sessMgr,
		Accounts: accSvc,
	}

	api, err := control.NewAPI(control.Config{
		HubEnv:        pack.EnvDev,
		Authenticator: compAuth,
		ApprovalStore: approval.NewInMemoryApprovalStore(),
		AuthStore:     epochs,
	})
	if err != nil {
		t.Fatalf("new api: %v", err)
	}

	return &kbTestEnv{
		api:            api,
		handler:        api.Handler(),
		accSvc:         accSvc,
		sessMgr:        sessMgr,
		privKey:        priv,
		adminAToken:    adminAPair.AccessToken,
		adminAUserID:   adminA.UserID,
		opAToken:       opAPair.AccessToken,
		audAToken:      audAPair.AccessToken,
		devAJWTToken:   devAPair.AccessToken,
		devAFdeToken:   dtRes.PlaintextToken,
		devAFdeTokenID: dtRes.Token.TokenID,
		devAUserID:     devA.UserID,
		memberAToken:   memberAPair.AccessToken,
		memberAUserID:  memberA.UserID,
		adminBToken:    adminBPair.AccessToken,
		devBToken:      devBPair.AccessToken,
	}
}

func doKBReq(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestKnowledgeDrafts_AuthSecurityBoundaries(t *testing.T) {
	env := setupKnowledgeDraftsTestEnv(t)
	ctx := context.Background()

	// 1. Unauthenticated requests MUST return 401 across all knowledge/draft/impact endpoints.
	unauthCalls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/control/v1/knowledge/docs", ""},
		{http.MethodGet, "/control/v1/catalog/knowledge", ""},
		{http.MethodGet, "/control/v1/knowledge/docs/refund-2026", ""},
		{http.MethodPut, "/control/v1/knowledge/docs/refund-2026", `{}`},
		{http.MethodGet, "/control/v1/knowledge/docs/refund-2026/impact", ""},
		{http.MethodPost, "/control/v1/knowledge/drafts", `{}`},
		{http.MethodGet, "/control/v1/knowledge/drafts", ""},
		{http.MethodPost, "/control/v1/knowledge/drafts/kbd_1/approve", `{}`},
		{http.MethodPost, "/control/v1/knowledge/drafts/kbd_1/reject", `{}`},
	}
	for _, tc := range unauthCalls {
		rec := doKBReq(env.handler, tc.method, tc.path, "", tc.body)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s %s expected 401, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 2. Expired EdDSA JWT MUST return 401 (Constitution IV).
	expiredClaims := auth.SessionClaims{
		TenantID:    "tenant-a",
		Role:        auth.RoleTenantAdmin,
		SessionID:   "sess-expired",
		PolicyEpoch: 0,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "fde-hub",
			Subject:   env.adminAUserID,
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-20 * time.Minute)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-5 * time.Minute)),
		},
	}
	expiredJWT, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, expiredClaims).SignedString(env.privKey)
	if err != nil {
		t.Fatalf("sign expired jwt: %v", err)
	}
	if rec := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs", expiredJWT, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired JWT expected 401, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Revoked fdetok_* MUST return 401 (Constitution IV).
	if err := env.accSvc.RevokeDeveloperToken(ctx, "tenant-a", env.devAFdeTokenID); err != nil {
		t.Fatalf("revoke dev token: %v", err)
	}
	if rec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, `{}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked fdetok_* expected 401, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Disabled account increments policy_epoch -> previously issued JWT MUST return 401 (Constitution IV).
	disabled := auth.AccountStatusDisabled
	if _, _, err := env.accSvc.UpdateUser(ctx, "tenant-a", env.devAUserID, env.adminAUserID, auth.UpdateUserInput{Status: &disabled}); err != nil {
		t.Fatalf("disable dev user: %v", err)
	}
	if rec := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs", env.devAJWTToken, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled account JWT expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestKnowledgeDrafts_RoleBoundariesAndWorkflow(t *testing.T) {
	env := setupKnowledgeDraftsTestEnv(t)

	validDraftBody := `{
		"doc_id": "refund-compliance-2026",
		"base_revision": 0,
		"title": "退款合规红线（2026版）",
		"category": "compliance",
		"override_policy": "locked",
		"content": "## §1 单笔退款上限\n单笔超过 500 元需二次审批",
		"required_permissions": {
			"connector_id": "order-api",
			"match": "ALL",
			"keys": ["order:refund"]
		},
		"data_scopes": ["store_ids"],
		"change_note": "初始合规红线"
	}`

	// 1. member and auditor MUST get 403 Forbidden on POST /control/v1/knowledge/drafts.
	for name, tok := range map[string]string{"member": env.memberAToken, "auditor": env.audAToken} {
		rec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", tok, validDraftBody)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s POST /control/v1/knowledge/drafts expected 403, got %d: %s", name, rec.Code, rec.Body.String())
		}
	}

	// 2. Missing required_permissions.keys returns 400 KNOWLEDGE_MISSING_PERMISSIONS.
	missingPermBody := `{
		"doc_id": "bad-doc",
		"title": "Bad",
		"override_policy": "locked",
		"content": "body"
	}`
	if rec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, missingPermBody); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), pack.ErrCodeKnowledgeMissingPermissions) {
		t.Fatalf("missing perms expected 400 KNOWLEDGE_MISSING_PERMISSIONS, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Invalid override_policy returns 400.
	badPolicyBody := `{
		"doc_id": "bad-pol",
		"title": "Bad Policy",
		"override_policy": "invalid_mode",
		"content": "body",
		"required_permissions": {"keys": ["order:refund"]}
	}`
	if rec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, badPolicyBody); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid override_policy expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. fde_developer (via fdetok_*) POST /control/v1/knowledge/drafts -> 201 Created.
	rec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, validDraftBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("fde_developer POST draft expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		DraftID      string `json:"draft_id"`
		Status       string `json:"status"`
		DocID        string `json:"doc_id"`
		BaseRevision int    `json:"base_revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create draft: %v", err)
	}
	if created.DraftID == "" || created.Status != control.KnowledgeDraftStatusPending || created.DocID != "refund-compliance-2026" {
		t.Fatalf("unexpected draft creation response: %+v", created)
	}

	// 5. fde_developer MUST be 403 Forbidden on approve, reject, and PUT hot-edit (D2).
	if r := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+created.DraftID+"/approve", env.devAJWTToken, `{}`); r.Code != http.StatusForbidden {
		t.Fatalf("fde_developer approve expected 403, got %d: %s", r.Code, r.Body.String())
	}
	if r := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+created.DraftID+"/reject", env.devAFdeToken, `{"review_comment":"no"}`); r.Code != http.StatusForbidden {
		t.Fatalf("fde_developer reject expected 403, got %d: %s", r.Code, r.Body.String())
	}
	if r := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/refund-compliance-2026", env.devAFdeToken, `{"content":"bypass"}`); r.Code != http.StatusForbidden {
		t.Fatalf("fde_developer PUT hot-edit expected 403, got %d: %s", r.Code, r.Body.String())
	}

	// 6. tenant_admin approves draft -> 200 OK, revision increments to 1, draft status becomes approved.
	appRec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+created.DraftID+"/approve", env.adminAToken, `{"review_comment":"合规确认通过","force_overwrite_if_stale":false}`)
	if appRec.Code != http.StatusOK {
		t.Fatalf("tenant_admin approve expected 200, got %d: %s", appRec.Code, appRec.Body.String())
	}
	var appResp struct {
		Doc   control.RuleDocument      `json:"doc"`
		Draft control.RuleDocumentDraft `json:"draft"`
	}
	if err := json.Unmarshal(appRec.Body.Bytes(), &appResp); err != nil {
		t.Fatalf("decode approve resp: %v", err)
	}
	if appResp.Doc.Revision != 1 || appResp.Doc.TenantID != "tenant-a" || appResp.Doc.OverridePolicy != control.KnowledgePolicyLocked || appResp.Doc.Category != "compliance" {
		t.Fatalf("unexpected approved doc: %+v", appResp.Doc)
	}
	if appResp.Draft.Status != control.KnowledgeDraftStatusApproved || appResp.Draft.ReviewComment != "合规确认通过" {
		t.Fatalf("unexpected approved draft: %+v", appResp.Draft)
	}

	// 7. Admin hot-edits doc to revision 2; developer submits stale draft (base_revision=1) -> approve returns 409 Conflict!
	hotRec := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/refund-compliance-2026", env.opAToken, `{
		"title": "退款合规红线（2026版）",
		"category": "compliance",
		"override_policy": "locked",
		"content": "## §1 线上热更：单笔超过 300 元需审批",
		"change_note": "大促收紧"
	}`)
	if hotRec.Code != http.StatusOK {
		t.Fatalf("operator hot-edit expected 200, got %d: %s", hotRec.Code, hotRec.Body.String())
	}

	staleDraftBody := `{
		"doc_id": "refund-compliance-2026",
		"base_revision": 1,
		"title": "退款合规红线（2026版）",
		"category": "compliance",
		"override_policy": "locked",
		"content": "## §1 开发者旧基线修改",
		"required_permissions": {"connector_id": "order-api", "match": "ALL", "keys": ["order:refund"]},
		"change_note": "补充虚拟卡券条款"
	}`
	staleCreate := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, staleDraftBody)
	if staleCreate.Code != http.StatusCreated {
		t.Fatalf("create stale draft expected 201, got %d: %s", staleCreate.Code, staleCreate.Body.String())
	}
	var staleCreated struct {
		DraftID string `json:"draft_id"`
	}
	_ = json.Unmarshal(staleCreate.Body.Bytes(), &staleCreated)

	conflictRec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+staleCreated.DraftID+"/approve", env.adminAToken, `{"review_comment":"try approve","force_overwrite_if_stale":false}`)
	if conflictRec.Code != http.StatusConflict {
		t.Fatalf("stale draft approve expected 409 Conflict, got %d: %s", conflictRec.Code, conflictRec.Body.String())
	}
	var conflictBody struct {
		LiveRevision int    `json:"live_revision"`
		LiveContent  string `json:"live_content"`
	}
	_ = json.Unmarshal(conflictRec.Body.Bytes(), &conflictBody)
	if conflictBody.LiveRevision != 2 || !strings.Contains(conflictBody.LiveContent, "300") {
		t.Fatalf("409 response should include live_revision=2 and live_content, got %+v", conflictBody)
	}

	// Approving with force_overwrite_if_stale=true succeeds and increments revision to 3.
	forceRec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+staleCreated.DraftID+"/approve", env.adminAToken, `{"review_comment":"强制覆盖","force_overwrite_if_stale":true}`)
	if forceRec.Code != http.StatusOK {
		t.Fatalf("force overwrite approve expected 200, got %d: %s", forceRec.Code, forceRec.Body.String())
	}
	var forceResp struct {
		Doc control.RuleDocument `json:"doc"`
	}
	_ = json.Unmarshal(forceRec.Body.Bytes(), &forceResp)
	if forceResp.Doc.Revision != 3 {
		t.Fatalf("expected revision=3 after force overwrite, got %d", forceResp.Doc.Revision)
	}

	// 8. Reject workflow sets draft status=rejected.
	rejDraftCreate := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, staleDraftBody)
	var rejCreated struct {
		DraftID string `json:"draft_id"`
	}
	_ = json.Unmarshal(rejDraftCreate.Body.Bytes(), &rejCreated)
	rejRec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts/"+rejCreated.DraftID+"/reject", env.adminAToken, `{"review_comment":"条款需法务补充"}`)
	if rejRec.Code != http.StatusOK {
		t.Fatalf("reject draft expected 200, got %d: %s", rejRec.Code, rejRec.Body.String())
	}
	var rejResp struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(rejRec.Body.Bytes(), &rejResp)
	if rejResp.Status != control.KnowledgeDraftStatusRejected {
		t.Fatalf("expected status=rejected, got %q", rejResp.Status)
	}
}

func TestKnowledgeDrafts_MultiTenantIsolationAndImpact(t *testing.T) {
	env := setupKnowledgeDraftsTestEnv(t)

	// 1. Tenant A and Tenant B create the SAME doc_id ("shared-refund-rule") without collision.
	bodyA := `{
		"title": "Tenant A Refund Rule",
		"scope": "global",
		"category": "compliance",
		"override_policy": "locked",
		"content": "Tenant A secret threshold: 500",
		"required_permissions": {"connector_id": "a-api", "keys": ["a:refund"]}
	}`
	bodyB := `{
		"title": "Tenant B Refund Rule",
		"scope": "global",
		"category": "ops",
		"override_policy": "overridable",
		"content": "Tenant B secret threshold: 9999",
		"required_permissions": {"connector_id": "b-api", "keys": ["b:refund"]}
	}`
	if r := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/shared-refund-rule", env.adminAToken, bodyA); r.Code != http.StatusOK {
		t.Fatalf("Tenant A put doc failed: %d %s", r.Code, r.Body.String())
	}
	if r := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/shared-refund-rule", env.adminBToken, bodyB); r.Code != http.StatusOK {
		t.Fatalf("Tenant B put doc failed: %d %s", r.Code, r.Body.String())
	}

	// Also create a tenant-a-only doc and a tenant-a-only draft to verify cross-tenant IDOR protection.
	if r := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/tenant-a-only", env.adminAToken, bodyA); r.Code != http.StatusOK {
		t.Fatalf("Tenant A put private doc failed: %d %s", r.Code, r.Body.String())
	}
	draftARec := doKBReq(env.handler, http.MethodPost, "/control/v1/knowledge/drafts", env.devAFdeToken, `{
		"doc_id": "tenant-a-only",
		"base_revision": 1,
		"title": "Tenant A Draft",
		"category": "compliance",
		"override_policy": "locked",
		"content": "Tenant A draft body",
		"required_permissions": {"keys": ["a:refund"]}
	}`)
	if draftARec.Code != http.StatusCreated {
		t.Fatalf("Tenant A create draft failed: %d %s", draftARec.Code, draftARec.Body.String())
	}
	var draftA struct {
		DraftID string `json:"draft_id"`
	}
	_ = json.Unmarshal(draftARec.Body.Bytes(), &draftA)

	// Verify Tenant A and Tenant B see ONLY their own copy of "shared-refund-rule" (independent revision=1).
	getA := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs/shared-refund-rule", env.adminAToken, "")
	getB := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs/shared-refund-rule", env.adminBToken, "")
	if getA.Code != http.StatusOK || getB.Code != http.StatusOK {
		t.Fatalf("get shared doc failed: A=%d B=%d", getA.Code, getB.Code)
	}
	var docA, docB control.RuleDocument
	_ = json.Unmarshal(getA.Body.Bytes(), &docA)
	_ = json.Unmarshal(getB.Body.Bytes(), &docB)
	if docA.Revision != 1 || docB.Revision != 1 {
		t.Fatalf("expected independent revision=1 in both tenants, got A=%d B=%d", docA.Revision, docB.Revision)
	}
	if docA.TenantID != "tenant-a" || !strings.Contains(docA.Content, "500") || docB.TenantID != "tenant-b" || !strings.Contains(docB.Content, "9999") {
		t.Fatalf("tenant content collision! docA=%+v docB=%+v", docA, docB)
	}

	// Cross-tenant IDOR checks: Tenant B MUST get 404/403 on Tenant A's doc, revisions, impact, draft approve/reject, and list must not leak Tenant A items.
	idorCalls := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/control/v1/knowledge/docs/tenant-a-only", ""},
		{http.MethodGet, "/control/v1/knowledge/docs/tenant-a-only/revisions", ""},
		{http.MethodGet, "/control/v1/knowledge/docs/tenant-a-only/impact", ""},
		{http.MethodPost, "/control/v1/knowledge/drafts/" + draftA.DraftID + "/approve", `{}`},
		{http.MethodPost, "/control/v1/knowledge/drafts/" + draftA.DraftID + "/reject", `{}`},
	}
	for _, tc := range idorCalls {
		rec := doKBReq(env.handler, tc.method, tc.path, env.adminBToken, tc.body)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
			t.Fatalf("cross-tenant IDOR %s %s expected 404/403, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// List docs & catalog & drafts for Tenant B MUST NOT include Tenant A docs/drafts.
	listB := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs?scope=global&category=ops", env.adminBToken, "")
	if listB.Code != http.StatusOK || strings.Contains(listB.Body.String(), "tenant-a-only") || strings.Contains(listB.Body.String(), "500") {
		t.Fatalf("Tenant B list docs leaked Tenant A data or failed filter: %d %s", listB.Code, listB.Body.String())
	}
	catB := doKBReq(env.handler, http.MethodGet, "/control/v1/catalog/knowledge?scope=global&q=9999", env.devBToken, "")
	if catB.Code != http.StatusOK || !strings.Contains(catB.Body.String(), "shared-refund-rule") || strings.Contains(catB.Body.String(), "tenant-a-only") {
		t.Fatalf("Tenant B catalog/knowledge failed tenant isolation or query filter: %d %s", catB.Code, catB.Body.String())
	}
	draftsB := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/drafts?status=pending", env.adminBToken, "")
	if draftsB.Code != http.StatusOK || strings.Contains(draftsB.Body.String(), draftA.DraftID) {
		t.Fatalf("Tenant B list drafts leaked Tenant A draft: %d %s", draftsB.Code, draftsB.Body.String())
	}

	// 2. Impact endpoint: install a pack referencing global://shared-refund-rule at base_revision=1, then bump Tenant A doc to rev=2.
	_, err := env.api.PackStore().InstallPack(context.Background(), &pack.Pack{
		Manifest: pack.Manifest{
			ID:        "mall-pack",
			Namespace: "mall",
			Version:   "1.0.0",
		},
		GlobalKBRefs: []pack.GlobalKBRef{
			{
				DocID:              "shared-refund-rule",
				BaseRevision:       1,
				OverridePolicy:     pack.GlobalKBPolicyLocked,
				LinkedCapabilities: []string{"mall.orders.refund"},
			},
		},
		Capabilities: map[string]pack.Capability{
			"mall.orders.refund": {
				ID:   "mall.orders.refund",
				Name: "Refund",
				Guardrails: []pack.GuardrailRule{
					{ID: "g1", Expr: "true", Message: "m", SourceDocRef: "global://shared-refund-rule#s1"},
				},
			},
		},
	}, env.adminAUserID, true)
	if err != nil {
		t.Fatalf("install pack for impact test: %v", err)
	}
	// Bump Tenant A doc to revision 2 so base_revision=1 becomes stale=true.
	if r := doKBReq(env.handler, http.MethodPut, "/control/v1/knowledge/docs/shared-refund-rule", env.adminAToken, bodyA); r.Code != http.StatusOK {
		t.Fatalf("bump Tenant A doc to rev 2: %d %s", r.Code, r.Body.String())
	}

	impactRec := doKBReq(env.handler, http.MethodGet, "/control/v1/knowledge/docs/shared-refund-rule/impact", env.devAFdeToken, "")
	if impactRec.Code != http.StatusOK {
		t.Fatalf("GET impact expected 200, got %d: %s", impactRec.Code, impactRec.Body.String())
	}
	var impact control.KnowledgeDocImpact
	if err := json.Unmarshal(impactRec.Body.Bytes(), &impact); err != nil {
		t.Fatalf("decode impact: %v", err)
	}
	if impact.DocID != "shared-refund-rule" || impact.LiveRevision != 2 || impact.OverridePolicy != control.KnowledgePolicyLocked {
		t.Fatalf("unexpected impact header: %+v", impact)
	}
	if len(impact.References) != 1 || impact.References[0].PackID != "mall-pack" || !impact.References[0].Stale || len(impact.References[0].Capabilities) != 1 || impact.References[0].Capabilities[0] != "mall.orders.refund" {
		t.Fatalf("unexpected impact references: %+v", impact.References)
	}
}
