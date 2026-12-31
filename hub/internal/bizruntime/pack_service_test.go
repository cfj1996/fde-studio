package bizruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func buildSignedKpMallArchive(
	t *testing.T,
	priv ed25519.PrivateKey,
	keyID, version string,
	epoch int,
	mutate func(*bizpack.Pack),
) []byte {
	t.Helper()
	dir := filepath.Join("..", "..", "pkg", "bizpack", "testdata", "kp-mall")
	p, err := bizpack.LoadDir(os.DirFS(dir))
	if err != nil {
		t.Fatalf("bizpack.LoadDir(%s): %v", dir, err)
	}
	p.Manifest.Version = version
	p.Manifest.SecurityEpoch = epoch
	if mutate != nil {
		mutate(p)
	}
	raw, err := bizpack.BuildArchive(p, bizpack.BuildOptions{
		KeyID:      keyID,
		PrivateKey: priv,
		VerifiedAt: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("bizpack.BuildArchive(%s): %v", version, err)
	}
	return raw
}

func TestPackService_UploadVerifyAndImmutability(t *testing.T) {
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	_, untrustedPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey untrusted: %v", err)
	}

	stores := NewMemoryStores()
	fixedNow := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	svc := NewPackService(stores, map[string]ed25519.PublicKey{"studio-k1": pub}, 2, func() time.Time { return fixedNow })

	v010 := buildSignedKpMallArchive(t, priv, "studio-k1", "0.1.0", 2, nil)
	sum, err := svc.UploadAndVerifyPack(ctx, "ten-a", v010, "dev_alice")
	if err != nil {
		t.Fatalf("UploadAndVerifyPack valid: %v", err)
	}
	if sum.PackID != "kp-mall" || sum.Version != "0.1.0" || sum.SecurityEpoch != 2 || sum.BundleSHA256 == "" {
		t.Fatalf("unexpected PackVersionSummary: %+v", sum)
	}

	// Duplicate upload of same (tenant, pack_id, version) must return ErrVersionImmutable.
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", v010, "dev_alice"); !errors.Is(err, ErrVersionImmutable) {
		t.Fatalf("duplicate upload: expected ErrVersionImmutable, got %v", err)
	}

	// Tampered archive bytes must be rejected.
	tampered := append([]byte(nil), v010...)
	tampered[len(tampered)/2] ^= 0xff
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", tampered, "dev_alice"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tampered archive: expected ErrInvalidInput, got %v", err)
	}

	// Untrusted signing key must be rejected.
	untrustedRaw := buildSignedKpMallArchive(t, untrustedPriv, "studio-k1", "0.1.1", 2, nil)
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", untrustedRaw, "dev_alice"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("untrusted key: expected ErrInvalidInput, got %v", err)
	}

	// Low security_epoch (< minSecurityEpoch=2) must be rejected.
	lowEpochRaw := buildSignedKpMallArchive(t, priv, "studio-k1", "0.1.2", 1, nil)
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", lowEpochRaw, "dev_alice"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("low security_epoch: expected ErrInvalidInput, got %v", err)
	}

	// Empty archive must be rejected.
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", nil, "dev_alice"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty archive: expected ErrInvalidInput, got %v", err)
	}
}

func TestPackService_CandidateRoutingPromoteRollbackDiffAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	stores := NewMemoryStores()
	now := time.Date(2026, 12, 30, 16, 0, 0, 0, time.UTC)
	svc := NewPackService(stores, map[string]ed25519.PublicKey{"studio-k1": pub}, 1, func() time.Time {
		now = now.Add(time.Second)
		return now
	})

	v010 := buildSignedKpMallArchive(t, priv, "studio-k1", "0.1.0", 1, nil)
	v020 := buildSignedKpMallArchive(t, priv, "studio-k1", "0.2.0", 2, func(p *bizpack.Pack) {
		p.Manifest.Title = "KP 商城 v0.2"
	})

	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", v010, "dev_1"); err != nil {
		t.Fatalf("upload v0.1.0: %v", err)
	}
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-a", v020, "dev_1"); err != nil {
		t.Fatalf("upload v0.2.0: %v", err)
	}

	// ListPacks shows uploaded versions even before any slot assignment.
	items, err := svc.ListPacks(ctx, "ten-a")
	if err != nil || len(items) != 1 || len(items[0].Versions) != 2 {
		t.Fatalf("ListPacks before slot: items=%+v err=%v", items, err)
	}

	// AssignCandidate rejects empty testers or nonexistent version.
	if _, err := svc.AssignCandidate(ctx, "ten-a", "kp-mall", "0.1.0", nil, "admin_1"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("AssignCandidate empty testers: expected ErrInvalidInput, got %v", err)
	}
	if _, err := svc.AssignCandidate(ctx, "ten-a", "kp-mall", "9.9.9", []string{"fde_alice"}, "admin_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AssignCandidate missing version: expected ErrNotFound, got %v", err)
	}

	// Stage 0.1.0 as candidate and promote it to initial prod.
	slot, err := svc.AssignCandidate(ctx, "ten-a", "kp-mall", "0.1.0", []string{"fde_alice"}, "admin_1")
	if err != nil || slot.CandidateVersion != "0.1.0" || slot.ProdVersion != "" {
		t.Fatalf("AssignCandidate 0.1.0: slot=%+v err=%v", slot, err)
	}
	if _, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_bob"); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("non-tester before prod: expected ErrNoActiveVersion, got %v", err)
	}
	slot, err = svc.PromoteCandidate(ctx, "ten-a", "kp-mall", "admin_1")
	if err != nil || slot.ProdVersion != "0.1.0" || slot.CandidateVersion != "" {
		t.Fatalf("PromoteCandidate 0.1.0: slot=%+v err=%v", slot, err)
	}
	if _, err := svc.RollbackProd(ctx, "ten-a", "kp-mall", "admin_1"); !errors.Is(err, ErrNoPreviousVersion) {
		t.Fatalf("RollbackProd without previous prod: expected ErrNoPreviousVersion, got %v", err)
	}

	// Assign 0.2.0 as candidate for fde_alice without disturbing prod=0.1.0.
	slot, err = svc.AssignCandidate(ctx, "ten-a", "kp-mall", "0.2.0", []string{"fde_alice", "fde_alice", " "}, "admin_1")
	if err != nil || slot.ProdVersion != "0.1.0" || slot.CandidateVersion != "0.2.0" || len(slot.CandidateTesters) != 1 {
		t.Fatalf("AssignCandidate 0.2.0: slot=%+v err=%v", slot, err)
	}

	resAlice, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_alice")
	if err != nil || resAlice.Version != "0.2.0" || resAlice.Slot != SlotCandidate || resAlice.Pack == nil {
		t.Fatalf("ResolvePackForUser fde_alice: %+v err=%v", resAlice, err)
	}
	resBob, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_bob")
	if err != nil || resBob.Version != "0.1.0" || resBob.Slot != SlotProd || resBob.Pack == nil {
		t.Fatalf("ResolvePackForUser fde_bob: %+v err=%v", resBob, err)
	}

	// DiffVersions returns real changes between 0.1.0 and 0.2.0.
	changes, err := svc.DiffVersions(ctx, "ten-a", "kp-mall", "0.1.0", "0.2.0")
	if err != nil || len(changes) == 0 {
		t.Fatalf("DiffVersions expected non-empty changes, got len=%d err=%v", len(changes), err)
	}

	// PromoteCandidate moves 0.2.0 -> prod and saves 0.1.0 -> prev_prod.
	slot, err = svc.PromoteCandidate(ctx, "ten-a", "kp-mall", "admin_1")
	if err != nil || slot.ProdVersion != "0.2.0" || slot.PrevProdVersion != "0.1.0" || slot.CandidateVersion != "" {
		t.Fatalf("PromoteCandidate 0.2.0: slot=%+v err=%v", slot, err)
	}
	if res, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_bob"); err != nil || res.Version != "0.2.0" || res.Slot != SlotProd {
		t.Fatalf("after promote fde_bob: %+v err=%v", res, err)
	}
	if res, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_alice"); err != nil || res.Version != "0.2.0" || res.Slot != SlotProd {
		t.Fatalf("after promote fde_alice: %+v err=%v", res, err)
	}

	// RollbackProd restores 0.1.0 for everyone; second rollback returns ErrNoPreviousVersion.
	slot, err = svc.RollbackProd(ctx, "ten-a", "kp-mall", "admin_1")
	if err != nil || slot.ProdVersion != "0.1.0" || slot.PrevProdVersion != "" {
		t.Fatalf("RollbackProd: slot=%+v err=%v", slot, err)
	}
	if res, err := svc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_bob"); err != nil || res.Version != "0.1.0" {
		t.Fatalf("after rollback fde_bob: %+v err=%v", res, err)
	}
	if _, err := svc.RollbackProd(ctx, "ten-a", "kp-mall", "admin_1"); !errors.Is(err, ErrNoPreviousVersion) {
		t.Fatalf("second RollbackProd: expected ErrNoPreviousVersion, got %v", err)
	}

	// Cold-cache PackService sharing the same store verifies and loads from stored archive bytes.
	coldSvc := NewPackService(stores, map[string]ed25519.PublicKey{"studio-k1": pub}, 1, nil)
	if res, err := coldSvc.ResolvePackForUser(ctx, "ten-a", "kp-mall", "fde_bob"); err != nil || res.Version != "0.1.0" || res.BundleSHA256 == "" {
		t.Fatalf("cold cache ResolvePackForUser: %+v err=%v", res, err)
	}

	// Multi-tenant isolation: ten-b cannot see or resolve ten-a's packs, and can upload its own 0.1.0.
	itemsB, err := svc.ListPacks(ctx, "ten-b")
	if err != nil || len(itemsB) != 0 {
		t.Fatalf("ten-b ListPacks expected empty, got %+v err=%v", itemsB, err)
	}
	if _, err := svc.ResolvePackForUser(ctx, "ten-b", "kp-mall", "fde_alice"); !errors.Is(err, ErrNoActiveVersion) {
		t.Fatalf("ten-b ResolvePackForUser expected ErrNoActiveVersion, got %v", err)
	}
	if _, err := svc.UploadAndVerifyPack(ctx, "ten-b", v010, "dev_b"); err != nil {
		t.Fatalf("ten-b independent upload v0.1.0: %v", err)
	}
}
