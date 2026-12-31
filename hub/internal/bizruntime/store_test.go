package bizruntime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/internal/security"
	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

func TestResolveRoute(t *testing.T) {
	if _, _, err := ResolveRoute(nil, "fde_alice"); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("nil slot: expected ErrNoActiveVersion, got %v", err)
	}

	slot := &TenantPackSlot{
		TenantID:         "t1",
		PackID:           "kp-mall",
		ProdVersion:      "0.1.0",
		CandidateVersion: "0.2.0",
		CandidateTesters: []string{"fde_alice", "fde_qa"},
	}
	ver, name, err := ResolveRoute(slot, "fde_alice")
	if err != nil || ver != "0.2.0" || name != SlotCandidate {
		t.Fatalf("expected candidate 0.2.0 for fde_alice, got ver=%q slot=%q err=%v", ver, name, err)
	}
	ver, name, err = ResolveRoute(slot, "fde_bob")
	if err != nil || ver != "0.1.0" || name != SlotProd {
		t.Fatalf("expected prod 0.1.0 for fde_bob, got ver=%q slot=%q err=%v", ver, name, err)
	}

	candOnly := &TenantPackSlot{
		PackID:           "kp-mall",
		CandidateVersion: "0.2.0",
		CandidateTesters: []string{"fde_alice"},
	}
	ver, name, err = ResolveRoute(candOnly, "fde_alice")
	if err != nil || ver != "0.2.0" || name != SlotCandidate {
		t.Fatalf("cand-only tester: got ver=%q slot=%q err=%v", ver, name, err)
	}
	if _, _, err := ResolveRoute(candOnly, "fde_bob"); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("cand-only non-tester: expected ErrNoActiveVersion, got %v", err)
	}
}

func TestValidateProdEnvInput(t *testing.T) {
	valid := ProdEnvConfigInput{
		BaseURL:            "https://api.example.com",
		AllowedHosts:       []string{"api.example.com"},
		OAuthDiscoveryURL:  "https://auth.example.com/.well-known/oauth-authorization-server",
		OAuthClientID:      "hub-prod-client",
		OAuthClientSecret:  "top-secret",
		PermissionKeysPath: "/api/permission-keys",
		ContextDefaults:    map[string]string{"shop_id": "S001"},
	}
	if err := ValidateProdEnvInput(valid); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}

	manualCases := []ProdEnvConfigInput{
		{BaseURL: "https://api.example.com", ManualToken: "tok"},
		{BaseURL: "https://api.example.com", AccessToken: "tok"},
		{BaseURL: "https://api.example.com", BearerToken: "tok"},
		{BaseURL: "https://api.example.com", Token: "tok"},
		{BaseURL: "https://api.example.com", AuthHeader: "Bearer x"},
		{BaseURL: "https://api.example.com", ContextDefaults: map[string]string{"access_token": "x"}},
	}
	for i, tc := range manualCases {
		if err := ValidateProdEnvInput(tc); !errors.Is(err, ErrManualTokenForbidden) {
			t.Fatalf("manual case %d: expected ErrManualTokenForbidden, got %v", i, err)
		}
	}

	if err := RejectManualTokenKeys(map[string]any{"bearer_token": "abc"}); !errors.Is(err, ErrManualTokenForbidden) {
		t.Fatalf("RejectManualTokenKeys expected ErrManualTokenForbidden, got %v", err)
	}

	badURLs := []string{
		"",
		"http://api.example.com",
		"https://localhost:8443",
		"https://127.0.0.1:8443",
		"https://10.0.0.5",
		"https://169.254.169.254/latest",
		"https://user:pass@api.example.com",
	}
	for _, u := range badURLs {
		in := valid
		in.BaseURL = u
		if err := ValidateProdEnvInput(in); err == nil {
			t.Fatalf("expected URL %q to be rejected in prod mode", u)
		}
	}

	localAllowed := valid
	localAllowed.BaseURL = "http://127.0.0.1:18080"
	localAllowed.OAuthDiscoveryURL = "http://127.0.0.1:18081/.well-known/oauth-authorization-server"
	localAllowed.AllowPrivateNet = true
	if err := ValidateProdEnvInput(localAllowed); err != nil {
		t.Fatalf("expected AllowPrivateNet=true to permit loopback HTTP, got %v", err)
	}
}

func TestResolveKillSwitchMode(t *testing.T) {
	rules := []KillSwitchRule{
		{PackID: "kp-mall", OpID: "", Mode: engine.KillSwitchReadOnly},
		{PackID: "kp-mall", OpID: "product.create", Mode: engine.KillSwitchDisabled},
	}
	if got := ResolveKillSwitchMode(rules, "product.create"); got != engine.KillSwitchDisabled {
		t.Fatalf("expected op disabled over pack readonly, got %q", got)
	}
	if got := ResolveKillSwitchMode(rules, "product.get"); got != engine.KillSwitchReadOnly {
		t.Fatalf("expected pack readonly for other op, got %q", got)
	}
	packDisabled := []KillSwitchRule{
		{PackID: "kp-mall", OpID: "", Mode: engine.KillSwitchDisabled},
		{PackID: "kp-mall", OpID: "product.get", Mode: engine.KillSwitchReadOnly},
	}
	if got := ResolveKillSwitchMode(packDisabled, "product.get"); got != engine.KillSwitchDisabled {
		t.Fatalf("expected pack disabled to override op readonly, got %q", got)
	}
}

func TestMemoryStoreContract(t *testing.T) {
	stores := NewMemoryStores()
	runStoreContractSuite(t, stores, "mem")
}

func runStoreContractSuite(t *testing.T, stores *Stores, prefix string) {
	t.Helper()
	ctx := context.Background()
	tenantA := prefix + "-ten-a"
	tenantB := prefix + "-ten-b"

	testPackStoreContract(t, ctx, stores.Packs, tenantA, tenantB)
	testEnvConfigStoreContract(t, ctx, stores.EnvConfigs, tenantA)
	testOAuthStoreContract(t, ctx, stores.OAuth, tenantA, prefix)
	testKillSwitchStoreContract(t, ctx, stores.KillSwitches, tenantA)
	testConfirmStoreConcurrency(t, ctx, stores.Confirm, tenantA, prefix)
	testDraftStoreCAS(t, ctx, stores.Drafts, tenantA, prefix)
	testAuditStoreContract(t, ctx, stores.Audits, tenantA, tenantB, prefix)
}

func testPackStoreContract(t *testing.T, ctx context.Context, packs PackStore, tenantA, tenantB string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	rec := PackVersionRecord{
		TenantID:      tenantA,
		PackID:        "kp-mall",
		Version:       "0.1.0",
		ArchiveBytes:  []byte("signed-zip-bytes-v010"),
		BundleSHA256:  "sha256-v010",
		SecurityEpoch: 2,
		Manifest: bizpack.ArchiveManifest{
			APIVersion:    "bizpack/v0.2",
			PackID:        "kp-mall",
			Version:       "0.1.0",
			SecurityEpoch: 2,
		},
		Attestation: bizpack.ArchiveAttestation{
			Alg:     "ed25519",
			KeyID:   "k1",
			PackID:  "kp-mall",
			Version: "0.1.0",
		},
		UploadedBy: "admin_1",
		UploadedAt: now,
	}
	if err := packs.PutVersion(ctx, rec); err != nil {
		t.Fatalf("PutVersion initial: %v", err)
	}
	if err := packs.PutVersion(ctx, rec); !errors.Is(err, ErrVersionImmutable) {
		t.Fatalf("PutVersion duplicate: expected ErrVersionImmutable, got %v", err)
	}
	if _, err := packs.GetVersion(ctx, tenantB, "kp-mall", "0.1.0"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant GetVersion: expected ErrNotFound, got %v", err)
	}
	got, err := packs.GetVersion(ctx, tenantA, "kp-mall", "0.1.0")
	if err != nil {
		t.Fatalf("GetVersion: %v", err)
	}
	if string(got.ArchiveBytes) != "signed-zip-bytes-v010" || got.SecurityEpoch != 2 || got.Manifest.PackID != "kp-mall" {
		t.Fatalf("unexpected GetVersion record: %+v", got)
	}

	versions, err := packs.ListVersions(ctx, tenantA, "kp-mall")
	if err != nil || len(versions) != 1 {
		t.Fatalf("ListVersions: len=%d err=%v", len(versions), err)
	}

	slot := TenantPackSlot{
		TenantID:         tenantA,
		PackID:           "kp-mall",
		ProdVersion:      "0.1.0",
		CandidateVersion: "0.2.0",
		CandidateTesters: []string{"fde_alice"},
		UpdatedBy:        "admin_1",
		UpdatedAt:        now,
	}
	if err := packs.SaveSlot(ctx, slot); err != nil {
		t.Fatalf("SaveSlot: %v", err)
	}
	gotSlot, err := packs.GetSlot(ctx, tenantA, "kp-mall")
	if err != nil || gotSlot.ProdVersion != "0.1.0" || len(gotSlot.CandidateTesters) != 1 {
		t.Fatalf("GetSlot mismatch: %+v err=%v", gotSlot, err)
	}
	slots, err := packs.ListSlots(ctx, tenantA)
	if err != nil || len(slots) != 1 {
		t.Fatalf("ListSlots: len=%d err=%v", len(slots), err)
	}
}

func testEnvConfigStoreContract(t *testing.T, ctx context.Context, envStore EnvConfigStore, tenantA string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	cfg := ProdEnvConfig{
		TenantID:          tenantA,
		PackID:            "kp-mall",
		BaseURL:           "https://mall.example.com",
		AllowedHosts:      []string{"mall.example.com"},
		OAuthDiscoveryURL: "https://auth.example.com/.well-known/oauth-authorization-server",
		OAuthClientID:     "hub-client",
		OAuthClientSecretEnv: &security.EncryptedEnvelope{
			KeyVersion: "v1",
			Alg:        security.EnvelopeAlgAES256GCM,
			WrappedDEK: "wrapped",
			Ciphertext: "cipher",
		},
		PermissionKeysPath: "/api/permission-keys",
		ContextDefaults:    map[string]string{"tenant_code": "KP"},
		UpdatedBy:          "admin_1",
		UpdatedAt:          now,
	}
	if err := envStore.SaveEnvConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveEnvConfig: %v", err)
	}
	got, err := envStore.GetEnvConfig(ctx, tenantA, "kp-mall")
	if err != nil {
		t.Fatalf("GetEnvConfig: %v", err)
	}
	if got.OAuthClientSecretEnv == nil || got.OAuthClientSecretEnv.Ciphertext != "cipher" {
		t.Fatalf("expected encrypted secret envelope, got %+v", got.OAuthClientSecretEnv)
	}
	view := got.View()
	if !view.HasClientSecret || view.ContextDefaults["tenant_code"] != "KP" {
		t.Fatalf("unexpected ProdEnvConfigView: %+v", view)
	}
	list, err := envStore.ListEnvConfigs(ctx, tenantA)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListEnvConfigs: len=%d err=%v", len(list), err)
	}
}

func testOAuthStoreContract(t *testing.T, ctx context.Context, oauth OAuthStore, tenantA, prefix string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	stHash := prefix + "-state-hash-1"
	st := OAuthStateRecord{
		StateHash: stHash,
		TenantID:  tenantA,
		FDEUserID: "fde_alice",
		PackID:    "kp-mall",
		CodeVerifierEnv: security.EncryptedEnvelope{
			KeyVersion: "v1",
			Alg:        security.EnvelopeAlgAES256GCM,
			WrappedDEK: "dek",
			Ciphertext: "verifier-ct",
		},
		RedirectURI: "https://hub.example.com/callback",
		Issuer:      "https://auth.example.com",
		Resource:    "https://mall.example.com",
		ExpiresAt:   now.Add(5 * time.Minute),
	}
	if err := oauth.SaveOAuthState(ctx, st); err != nil {
		t.Fatalf("SaveOAuthState: %v", err)
	}
	consumed, err := oauth.ConsumeOAuthState(ctx, stHash, now)
	if err != nil || consumed.FDEUserID != "fde_alice" || consumed.ConsumedAt == nil {
		t.Fatalf("ConsumeOAuthState first: %+v err=%v", consumed, err)
	}
	if _, err := oauth.ConsumeOAuthState(ctx, stHash, now.Add(time.Second)); !errors.Is(err, ErrStateConsumed) {
		t.Fatalf("ConsumeOAuthState replay: expected ErrStateConsumed, got %v", err)
	}

	expiredHash := prefix + "-state-expired"
	stExp := st
	stExp.StateHash = expiredHash
	stExp.ExpiresAt = now.Add(-time.Second)
	if err := oauth.SaveOAuthState(ctx, stExp); err != nil {
		t.Fatalf("SaveOAuthState expired: %v", err)
	}
	if _, err := oauth.ConsumeOAuthState(ctx, expiredHash, now); !errors.Is(err, ErrStateExpired) {
		t.Fatalf("ConsumeOAuthState expired: expected ErrStateExpired, got %v", err)
	}

	// Concurrent atomic consume: 10 goroutines, exactly 1 winner.
	concHash := prefix + "-state-conc"
	stConc := st
	stConc.StateHash = concHash
	if err := oauth.SaveOAuthState(ctx, stConc); err != nil {
		t.Fatalf("SaveOAuthState conc: %v", err)
	}
	var stateWins atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := oauth.ConsumeOAuthState(ctx, concHash, now); err == nil {
				stateWins.Add(1)
			}
		}()
	}
	wg.Wait()
	if stateWins.Load() != 1 {
		t.Fatalf("expected exactly 1 ConsumeOAuthState winner, got %d", stateWins.Load())
	}

	// Employee binding CRUD + revoke clears envelopes.
	binding := EmployeeOAuthBinding{
		TenantID:       tenantA,
		FDEUserID:      "fde_alice",
		PackID:         "kp-mall",
		UpstreamUserID: "op_alice",
		Issuer:         "https://auth.example.com",
		Resource:       "https://mall.example.com",
		AccessTokenEnv: &security.EncryptedEnvelope{
			KeyVersion: "v1", Alg: security.EnvelopeAlgAES256GCM, WrappedDEK: "d1", Ciphertext: "at-ct",
		},
		RefreshTokenEnv: &security.EncryptedEnvelope{
			KeyVersion: "v1", Alg: security.EnvelopeAlgAES256GCM, WrappedDEK: "d2", Ciphertext: "rt-ct",
		},
		ExpiresAt: now.Add(time.Hour),
		Status:    BindingStatusActive,
		UpdatedAt: now,
	}
	if err := oauth.SaveBinding(ctx, binding); err != nil {
		t.Fatalf("SaveBinding: %v", err)
	}
	gotB, err := oauth.GetBinding(ctx, tenantA, "fde_alice", "kp-mall")
	if err != nil || gotB.UpstreamUserID != "op_alice" || gotB.Status != BindingStatusActive {
		t.Fatalf("GetBinding: %+v err=%v", gotB, err)
	}
	listB, err := oauth.ListBindingsByUser(ctx, tenantA, "fde_alice")
	if err != nil || len(listB) != 1 {
		t.Fatalf("ListBindingsByUser: len=%d err=%v", len(listB), err)
	}
	if err := oauth.RevokeBinding(ctx, tenantA, "fde_alice", "kp-mall", now.Add(time.Minute)); err != nil {
		t.Fatalf("RevokeBinding: %v", err)
	}
	revokedB, err := oauth.GetBinding(ctx, tenantA, "fde_alice", "kp-mall")
	if err != nil || revokedB.Status != BindingStatusRevoked || revokedB.AccessTokenEnv != nil || revokedB.RefreshTokenEnv != nil {
		t.Fatalf("expected revoked binding with cleared tokens, got %+v err=%v", revokedB, err)
	}
}

func testKillSwitchStoreContract(t *testing.T, ctx context.Context, ks KillSwitchStore, tenantA string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	r1 := KillSwitchRule{
		TenantID:  tenantA,
		PackID:    "kp-mall",
		OpID:      "",
		Mode:      engine.KillSwitchReadOnly,
		Source:    KillSwitchSourceManual,
		Reason:    "maintenance window",
		UpdatedBy: "ops_1",
		UpdatedAt: now,
	}
	r2 := KillSwitchRule{
		TenantID:  tenantA,
		PackID:    "kp-mall",
		OpID:      "product.create",
		Mode:      engine.KillSwitchDisabled,
		Source:    KillSwitchSourceDriftAuto,
		Reason:    "schema drift threshold reached",
		UpdatedBy: "system",
		UpdatedAt: now,
	}
	if err := ks.UpsertRule(ctx, r1); err != nil {
		t.Fatalf("UpsertRule r1: %v", err)
	}
	if err := ks.UpsertRule(ctx, r2); err != nil {
		t.Fatalf("UpsertRule r2: %v", err)
	}
	rules, err := ks.ListRules(ctx, tenantA, "kp-mall")
	if err != nil || len(rules) != 2 {
		t.Fatalf("ListRules: len=%d err=%v", len(rules), err)
	}
	if err := ks.DeleteRule(ctx, tenantA, "kp-mall", "product.create"); err != nil {
		t.Fatalf("DeleteRule: %v", err)
	}
	if err := ks.DeleteRule(ctx, tenantA, "kp-mall", "product.create"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteRule missing: expected ErrNotFound, got %v", err)
	}
}

func testConfirmStoreConcurrency(t *testing.T, ctx context.Context, store ConfirmTokenStore, tenantA, prefix string) {
	t.Helper()
	tokID := prefix + "-tok-race-1"
	rec := engine.ConfirmRecord{
		TokenID:       tokID,
		TenantID:      tenantA,
		UserID:        "fde_alice",
		UpstreamUser:  "op_alice",
		SessionID:     "sess-1",
		PolicyEpoch:   3,
		PackID:        "kp-mall",
		PackDigest:    "pd-1",
		BundleDigest:  "bd-1",
		DraftID:       "draft-1",
		DraftRevision: 2,
		ExpiresAt:     time.Now().UTC().Add(5 * time.Minute),
		Status:        engine.ConfirmStatusPending,
	}
	if err := store.SavePending(ctx, rec); err != nil {
		t.Fatalf("SavePending: %v", err)
	}
	if err := store.SavePending(ctx, rec); err == nil {
		t.Fatalf("SavePending duplicate should fail")
	}

	var winners atomic.Int32
	var claimed engine.ConfirmRecord
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := store.ClaimForExecution(ctx, tokID)
			if err == nil {
				winners.Add(1)
				mu.Lock()
				claimed = got
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("expected exactly 1 ClaimForExecution winner across 10 goroutines, got %d", winners.Load())
	}
	if claimed.Status != engine.ConfirmStatusExecuting || claimed.TokenID != tokID {
		t.Fatalf("unexpected claimed ConfirmRecord: %+v", claimed)
	}
	if err := store.MarkFinished(ctx, tokID, engine.DraftCompleted); err != nil {
		t.Fatalf("MarkFinished: %v", err)
	}
}

func testDraftStoreCAS(t *testing.T, ctx context.Context, drafts DraftStore, tenantA, prefix string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	draftID := prefix + "-draft-1"
	rec := SessionDraftRecord{
		TenantID:    tenantA,
		DraftID:     draftID,
		FDEUserID:   "fde_alice",
		PackID:      "kp-mall",
		PackVersion: "0.2.0",
		Revision:    1,
		Draft: engine.SessionPlanDraft{
			ID:       draftID,
			TenantID: tenantA,
			UserID:   "fde_alice",
			PackID:   "kp-mall",
			Revision: 1,
			Status:   engine.DraftEditing,
		},
		UpdatedAt: now,
	}
	if err := drafts.SaveDraft(ctx, rec, 0); err != nil {
		t.Fatalf("SaveDraft create: %v", err)
	}
	if err := drafts.SaveDraft(ctx, rec, 0); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("SaveDraft duplicate create: expected ErrDraftRevisionConflict, got %v", err)
	}

	rec2 := rec
	rec2.Revision = 2
	rec2.Draft.Revision = 2
	rec2.UpdatedAt = now.Add(time.Second)
	if err := drafts.SaveDraft(ctx, rec2, 1); err != nil {
		t.Fatalf("SaveDraft CAS 1->2: %v", err)
	}
	// Stale expectedRevision=1 must fail.
	if err := drafts.SaveDraft(ctx, rec2, 1); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("SaveDraft stale CAS: expected ErrDraftRevisionConflict, got %v", err)
	}

	// Concurrent 10-goroutine CAS 2->3: exactly 1 winner.
	var casWins atomic.Int32
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			next := rec2
			next.Revision = 3
			next.Draft.Revision = 3
			next.Draft.SessionID = fmt.Sprintf("sess-%d", idx)
			if err := drafts.SaveDraft(ctx, next, 2); err == nil {
				casWins.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if casWins.Load() != 1 {
		t.Fatalf("expected exactly 1 draft CAS winner, got %d", casWins.Load())
	}
	got, err := drafts.GetDraft(ctx, tenantA, draftID)
	if err != nil || got.Revision != 3 {
		t.Fatalf("GetDraft after CAS: got=%+v err=%v", got, err)
	}
}

func testAuditStoreContract(t *testing.T, ctx context.Context, audits AuditStore, tenantA, tenantB, prefix string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	rbTrue := true
	events := []BizAuditRecord{
		{
			AuditID:        prefix + "-aud-1",
			Kind:           engine.AuditWriteIntent,
			CreatedAt:      now,
			TenantID:       tenantA,
			FDEUserID:      "fde_alice",
			UpstreamUserID: "op_alice",
			SessionID:      "sess-1",
			PackID:         "kp-mall",
			PackVersion:    "0.2.0",
			PolicyEpoch:    4,
			DraftID:        "draft-1",
			ConfirmTokenID: prefix + "-tok-1",
			OpID:           "product.create",
			SanitizedInput: map[string]any{"name": "Tea", "secret": "***"},
			Status:         "intent",
		},
		{
			AuditID:          prefix + "-aud-2",
			Kind:             engine.AuditReadback,
			CreatedAt:        now.Add(time.Second),
			TenantID:         tenantA,
			FDEUserID:        "fde_alice",
			UpstreamUserID:   "op_alice",
			PackID:           "kp-mall",
			PackVersion:      "0.2.0",
			ConfirmTokenID:   prefix + "-tok-1",
			OpID:             "product.create",
			Status:           "succeeded",
			ReadbackVerified: &rbTrue,
		},
		{
			AuditID:        prefix + "-aud-other-tenant",
			Kind:           engine.AuditWriteIntent,
			CreatedAt:      now.Add(2 * time.Second),
			TenantID:       tenantB,
			FDEUserID:      "fde_charlie",
			UpstreamUserID: "op_charlie",
			PackID:         "kp-mall",
			OpID:           "product.create",
			Status:         "intent",
		},
	}
	for _, ev := range events {
		if err := audits.AppendAudit(ctx, ev); err != nil {
			t.Fatalf("AppendAudit %s: %v", ev.AuditID, err)
		}
	}

	items, total, err := audits.QueryAudits(ctx, AuditQuery{
		TenantID:       tenantA,
		PackID:         "kp-mall",
		ConfirmTokenID: prefix + "-tok-1",
		Limit:          10,
	})
	if err != nil {
		t.Fatalf("QueryAudits: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("expected 2 tenantA audits, got total=%d len=%d", total, len(items))
	}
	if items[0].AuditID != prefix+"-aud-2" || items[0].ReadbackVerified == nil || !*items[0].ReadbackVerified {
		t.Fatalf("expected newest readback audit first, got %+v", items[0])
	}

	filtered, filteredTotal, err := audits.QueryAudits(ctx, AuditQuery{
		TenantID: tenantA,
		Kind:     engine.AuditWriteIntent,
		OpID:     "product.create",
	})
	if err != nil || filteredTotal != 1 || len(filtered) != 1 || filtered[0].AuditID != prefix+"-aud-1" {
		t.Fatalf("filtered QueryAudits mismatch: total=%d items=%+v err=%v", filteredTotal, filtered, err)
	}
}
