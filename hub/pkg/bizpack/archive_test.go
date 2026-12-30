package bizpack

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

type rawZipEntry struct {
	name string
	data []byte
	mode fs.FileMode
}

func buildRawZip(t *testing.T, entries []rawZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:     e.name,
			Method:   zip.Deflate,
			Modified: time.Unix(0, 0).UTC(),
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip header %q: %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("write zip entry %q: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	return buf.Bytes()
}

func readRawZipEntries(t *testing.T, archiveBytes []byte) []rawZipEntry {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		t.Fatalf("open zip reader: %v", err)
	}
	out := make([]rawZipEntry, 0, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %q: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %q: %v", f.Name, err)
		}
		out = append(out, rawZipEntry{name: f.Name, data: b, mode: f.Mode()})
	}
	return out
}

func findZipEntry(t *testing.T, entries []rawZipEntry, name string) []byte {
	t.Helper()
	for _, e := range entries {
		if e.name == name {
			return e.data
		}
	}
	t.Fatalf("zip entry %q not found", name)
	return nil
}

func mustGenerateEd25519Key(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return pub, priv
}

func TestBuildAndVerifyRoundTrip(t *testing.T) {
	p := mustLoadKpMall(t)
	pub, priv := mustGenerateEd25519Key(t)
	trusted := map[string]ed25519.PublicKey{"studio-key-1": pub}

	t1 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 31, 18, 30, 45, 0, time.UTC)

	expectedDigests, err := ComputeDigests(p)
	if err != nil {
		t.Fatalf("ComputeDigests: %v", err)
	}
	expectedFeatures := DeriveFeatures(p)
	expectedBundle, err := CanonicalBundleJSON(p)
	if err != nil {
		t.Fatalf("CanonicalBundleJSON: %v", err)
	}

	raw1, err := BuildArchive(p, BuildOptions{
		KeyID:      "studio-key-1",
		PrivateKey: priv,
		VerifiedAt: t1,
	})
	if err != nil {
		t.Fatalf("BuildArchive(t1): %v", err)
	}

	raw1Repeat, err := BuildArchive(p, BuildOptions{
		KeyID:      "studio-key-1",
		PrivateKey: priv,
		VerifiedAt: t1,
	})
	if err != nil {
		t.Fatalf("BuildArchive(t1 repeat): %v", err)
	}
	if !bytes.Equal(raw1, raw1Repeat) {
		t.Fatalf("expected identical .fdepack ZIP bytes for identical VerifiedAt")
	}

	raw2, err := BuildArchive(p, BuildOptions{
		KeyID:      "studio-key-1",
		PrivateKey: priv,
		VerifiedAt: t2,
	})
	if err != nil {
		t.Fatalf("BuildArchive(t2): %v", err)
	}

	entries1 := readRawZipEntries(t, raw1)
	entries2 := readRawZipEntries(t, raw2)
	if len(entries1) != 4 {
		t.Fatalf("expected exact 4 entries in archive, got %d", len(entries1))
	}
	bundle1 := findZipEntry(t, entries1, "bundle.jcs.json")
	bundle2 := findZipEntry(t, entries2, "bundle.jcs.json")
	if !bytes.Equal(bundle1, expectedBundle) {
		t.Fatalf("bundle.jcs.json mismatch with CanonicalBundleJSON")
	}
	if !bytes.Equal(bundle1, bundle2) {
		t.Fatalf("bundle.jcs.json must be byte-identical across different VerifiedAt timestamps")
	}
	if !bytes.Equal(findZipEntry(t, entries1, "manifest.json"), findZipEntry(t, entries2, "manifest.json")) {
		t.Fatalf("manifest.json must be byte-identical across different VerifiedAt timestamps")
	}

	va1, err := VerifyAndLoadArchive(raw1, trusted, 1)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive(raw1): %v", err)
	}
	va2, err := VerifyAndLoadArchive(raw2, trusted, 1)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive(raw2): %v", err)
	}

	if va1.KeyID != "studio-key-1" {
		t.Fatalf("KeyID = %q, want %q", va1.KeyID, "studio-key-1")
	}
	if va1.Digests.BundleDigest != expectedDigests.BundleDigest ||
		va1.Digests.SemanticDigest != expectedDigests.SemanticDigest ||
		!maps.Equal(va1.Digests.OperationDigests, expectedDigests.OperationDigests) {
		t.Fatalf("Digests mismatch: got %+v, want %+v", va1.Digests, expectedDigests)
	}
	if va2.Digests.BundleDigest != va1.Digests.BundleDigest {
		t.Fatalf("BundleDigest changed across VerifiedAt: %s vs %s", va1.Digests.BundleDigest, va2.Digests.BundleDigest)
	}
	if !slices.Equal(va1.Features, expectedFeatures) {
		t.Fatalf("Features = %v, want %v", va1.Features, expectedFeatures)
	}
	if va1.Pack == nil || va1.Pack.Manifest.ID != p.Manifest.ID || va1.Pack.Manifest.Version != p.Manifest.Version {
		t.Fatalf("loaded pack manifest mismatch: got %+v", va1.Pack)
	}
	loadedBundle, err := CanonicalBundleJSON(va1.Pack)
	if err != nil {
		t.Fatalf("CanonicalBundleJSON(va1.Pack): %v", err)
	}
	if !bytes.Equal(loadedBundle, expectedBundle) {
		t.Fatalf("loaded pack canonical JSON differs from original pack")
	}

	t.Run("approved local evidence round trip", func(t *testing.T) {
		localPack := mustLoadKpMall(t)
		evID := localPack.Evidence[0].ID
		localPack.Evidence[0].Reproducible = false

		if _, err := BuildArchive(localPack, BuildOptions{
			KeyID:      "studio-key-1",
			PrivateKey: priv,
			VerifiedAt: t1,
		}); err == nil {
			t.Fatal("expected BuildArchive to reject unapproved non-reproducible evidence")
		}

		approved := map[string]string{evID: "lead@kp"}
		raw, err := BuildArchive(localPack, BuildOptions{
			KeyID:                 "studio-key-1",
			PrivateKey:            priv,
			VerifiedAt:            t1,
			ApprovedLocalEvidence: approved,
		})
		if err != nil {
			t.Fatalf("BuildArchive with approval failed: %v", err)
		}
		va, err := VerifyAndLoadArchive(raw, trusted, 1)
		if err != nil {
			t.Fatalf("VerifyAndLoadArchive with approval failed: %v", err)
		}
		if va.Attestation.ApprovedLocalEvidence[evID] != "lead@kp" {
			t.Fatalf("expected approval preserved in attestation, got %+v", va.Attestation.ApprovedLocalEvidence)
		}
	})

	t.Run("rejects unpublishable pack", func(t *testing.T) {
		bad := mustLoadKpMall(t)
		bad.Conflicts[0].Status = "open"
		bad.Conflicts[0].Resolution = nil
		if _, err := BuildArchive(bad, BuildOptions{
			KeyID:      "studio-key-1",
			PrivateKey: priv,
			VerifiedAt: t1,
		}); err == nil {
			t.Fatal("expected BuildArchive to reject pack with open conflict")
		}
	})

	t.Run("rejects invalid build options", func(t *testing.T) {
		if _, err := BuildArchive(nil, BuildOptions{KeyID: "k", PrivateKey: priv, VerifiedAt: t1}); err == nil {
			t.Fatal("expected error for nil pack")
		}
		if _, err := BuildArchive(p, BuildOptions{KeyID: "", PrivateKey: priv, VerifiedAt: t1}); err == nil {
			t.Fatal("expected error for empty KeyID")
		}
		if _, err := BuildArchive(p, BuildOptions{KeyID: "   ", PrivateKey: priv, VerifiedAt: t1}); err == nil {
			t.Fatal("expected error for whitespace KeyID")
		}
		if _, err := BuildArchive(p, BuildOptions{KeyID: "k", PrivateKey: ed25519.PrivateKey("short"), VerifiedAt: t1}); err == nil {
			t.Fatal("expected error for invalid PrivateKey length")
		}
	})
}

func TestUnpackRejectsZipSlipAndTamper(t *testing.T) {
	p := mustLoadKpMall(t)
	pub, priv := mustGenerateEd25519Key(t)
	trusted := map[string]ed25519.PublicKey{"studio-key-1": pub}
	ts := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	validRaw, err := BuildArchive(p, BuildOptions{
		KeyID:      "studio-key-1",
		PrivateKey: priv,
		VerifiedAt: ts,
	})
	if err != nil {
		t.Fatalf("BuildArchive: %v", err)
	}
	validEntries := readRawZipEntries(t, validRaw)

	t.Run("rejects zip slip absolute backslash and symlink", func(t *testing.T) {
		cases := []struct {
			name  string
			entry rawZipEntry
		}{
			{name: "parent traversal", entry: rawZipEntry{name: "../../evil", data: []byte("x"), mode: 0o644}},
			{name: "absolute path", entry: rawZipEntry{name: "/abs/path", data: []byte("x"), mode: 0o644}},
			{name: "backslash path", entry: rawZipEntry{name: `a\b`, data: []byte("x"), mode: 0o644}},
			{name: "symlink entry", entry: rawZipEntry{name: "manifest.json", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var entries []rawZipEntry
				if tc.entry.name == "manifest.json" {
					for _, e := range validEntries {
						if e.name == "manifest.json" {
							entries = append(entries, tc.entry)
						} else {
							entries = append(entries, e)
						}
					}
				} else {
					entries = append(slices.Clone(validEntries), tc.entry)
				}
				raw := buildRawZip(t, entries)
				if _, err := VerifyAndLoadArchive(raw, trusted, 1); err == nil {
					t.Fatalf("expected VerifyAndLoadArchive to reject %s", tc.name)
				}
			})
		}
	})

	t.Run("rejects duplicate entry name", func(t *testing.T) {
		dup := append(slices.Clone(validEntries), rawZipEntry{
			name: "manifest.json",
			data: findZipEntry(t, validEntries, "manifest.json"),
			mode: 0o644,
		})
		raw := buildRawZip(t, dup)
		if _, err := VerifyAndLoadArchive(raw, trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject duplicate manifest.json")
		}
	})

	t.Run("rejects zip bomb exceeding 32MB", func(t *testing.T) {
		// 33 MiB of zeros compresses to ~33 KiB with Deflate, testing streaming decompression limit.
		bombPayload := make([]byte, 33*1024*1024)
		entries := make([]rawZipEntry, 0, len(validEntries))
		for _, e := range validEntries {
			if e.name == "bundle.jcs.json" {
				entries = append(entries, rawZipEntry{name: e.name, data: bombPayload, mode: 0o644})
			} else {
				entries = append(entries, e)
			}
		}
		raw := buildRawZip(t, entries)
		if _, err := VerifyAndLoadArchive(raw, trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject 33MB zip bomb")
		}

		// Cumulative multi-entry bomb: 17 MiB + 17 MiB = 34 MiB > 32 MiB.
		halfBomb := make([]byte, 17*1024*1024)
		multiEntries := make([]rawZipEntry, 0, len(validEntries))
		for _, e := range validEntries {
			if e.name == "bundle.jcs.json" || e.name == "manifest.json" {
				multiEntries = append(multiEntries, rawZipEntry{name: e.name, data: halfBomb, mode: 0o644})
			} else {
				multiEntries = append(multiEntries, e)
			}
		}
		if _, err := VerifyAndLoadArchive(buildRawZip(t, multiEntries), trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject 34MB cumulative zip bomb")
		}
	})

	t.Run("rejects unknown extra entry and missing entry", func(t *testing.T) {
		withExtra := append(slices.Clone(validEntries), rawZipEntry{
			name: "extra.txt",
			data: []byte("sneaky"),
			mode: 0o644,
		})
		if _, err := VerifyAndLoadArchive(buildRawZip(t, withExtra), trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject unknown extra.txt entry")
		}

		missing := validEntries[:3]
		if _, err := VerifyAndLoadArchive(buildRawZip(t, missing), trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject incomplete 3-entry archive")
		}
	})

	t.Run("rejects tampered bundle manifest or attestation", func(t *testing.T) {
		for _, target := range []string{"bundle.jcs.json", "manifest.json", "attestation.json", "attestation.sig"} {
			t.Run("tamper_"+target, func(t *testing.T) {
				tampered := make([]rawZipEntry, 0, len(validEntries))
				for _, e := range validEntries {
					cp := slices.Clone(e.data)
					if e.name == target {
						cp[len(cp)/2] ^= 0x01
					}
					tampered = append(tampered, rawZipEntry{name: e.name, data: cp, mode: e.mode})
				}
				if _, err := VerifyAndLoadArchive(buildRawZip(t, tampered), trusted, 1); err == nil {
					t.Fatalf("expected VerifyAndLoadArchive to reject tampered %s", target)
				}
			})
		}
	})

	t.Run("rejects unknown key_id or empty trustedKeys", func(t *testing.T) {
		otherPub, _ := mustGenerateEd25519Key(t)
		if _, err := VerifyAndLoadArchive(validRaw, nil, 1); err == nil {
			t.Fatal("expected rejection for nil trustedKeys")
		}
		if _, err := VerifyAndLoadArchive(validRaw, map[string]ed25519.PublicKey{}, 1); err == nil {
			t.Fatal("expected rejection for empty trustedKeys")
		}
		if _, err := VerifyAndLoadArchive(validRaw, map[string]ed25519.PublicKey{"other-key": pub}, 1); err == nil {
			t.Fatal("expected rejection for unknown key_id")
		}
		if _, err := VerifyAndLoadArchive(validRaw, map[string]ed25519.PublicKey{"studio-key-1": otherPub}, 1); err == nil {
			t.Fatal("expected rejection for mismatched public key")
		}
	})

	t.Run("rejects security_epoch downgrade", func(t *testing.T) {
		if _, err := VerifyAndLoadArchive(validRaw, trusted, 2); err == nil {
			t.Fatal("expected minSecurityEpoch=2 to reject security_epoch=1 archive")
		}
	})

	t.Run("rejects validly signed pack violating safety invariants", func(t *testing.T) {
		unsafePack := mustLoadKpMall(t)
		for i := range unsafePack.Operations {
			if unsafePack.Operations[i].ID == "mall.product.create_basic" {
				unsafePack.Operations[i].Confirm = "none"
			}
		}
		bundleBytes, err := CanonicalBundleJSON(unsafePack)
		if err != nil {
			t.Fatalf("CanonicalBundleJSON: %v", err)
		}
		digests, err := ComputeDigests(unsafePack)
		if err != nil {
			t.Fatalf("ComputeDigests: %v", err)
		}
		manifest := ArchiveManifest{
			APIVersion:    unsafePack.Manifest.APIVersion,
			PackID:        unsafePack.Manifest.ID,
			Version:       unsafePack.Manifest.Version,
			SecurityEpoch: unsafePack.Manifest.SecurityEpoch,
			Digests:       digests,
			Features:      DeriveFeatures(unsafePack),
		}
		manifestBytes, err := marshalJCS(manifest)
		if err != nil {
			t.Fatalf("marshalJCS(manifest): %v", err)
		}
		conflictsBytes, err := marshalJCS(unsafePack.Conflicts)
		if err != nil {
			t.Fatalf("marshalJCS(conflicts): %v", err)
		}
		att := ArchiveAttestation{
			Alg:                     "ed25519",
			KeyID:                   "studio-key-1",
			PackID:                  unsafePack.Manifest.ID,
			Version:                 unsafePack.Manifest.Version,
			SecurityEpoch:           unsafePack.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(bundleBytes),
			ManifestDigest:          sha256Digest(manifestBytes),
			VerifiedAt:              ts.Format(time.RFC3339),
			ConflictsResolvedDigest: sha256Digest(conflictsBytes),
		}
		attBytes, err := marshalJCS(att)
		if err != nil {
			t.Fatalf("marshalJCS(att): %v", err)
		}
		sig := ed25519.Sign(priv, attBytes)

		signedUnsafeZip := buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: attBytes, mode: 0o644},
			{name: "attestation.sig", data: sig, mode: 0o644},
			{name: "bundle.jcs.json", data: bundleBytes, mode: 0o644},
			{name: "manifest.json", data: manifestBytes, mode: 0o644},
		})
		_, err = VerifyAndLoadArchive(signedUnsafeZip, trusted, 1)
		if err == nil {
			t.Fatal("expected Hub verification to re-run Validate+CheckPublishable and reject confirm: none")
		}
		if !strings.Contains(err.Error(), CodeConfirmRequired) {
			t.Fatalf("expected error to mention %q, got: %v", CodeConfirmRequired, err)
		}
	})
}

func TestDiffDetectsBreakingChanges(t *testing.T) {
	t.Run("identical pack has empty diff", func(t *testing.T) {
		p := mustLoadKpMall(t)
		if changes := Diff(p, p); len(changes) != 0 {
			t.Fatalf("expected empty diff for identical pack, got %+v", changes)
		}
	})

	t.Run("removed operation is breaking", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)
		filtered := make([]Operation, 0, len(newP.Operations))
		for _, op := range newP.Operations {
			if op.ID != "mall.product.set_tags" {
				filtered = append(filtered, op)
			}
		}
		newP.Operations = filtered

		changes := Diff(oldP, newP)
		ch := requireDiffChange(t, changes, KindOperation, "mall.product.set_tags", "removed")
		if !ch.Breaking {
			t.Fatalf("expected removed operation to be breaking: %+v", ch)
		}
	})

	t.Run("breaking operation and request mutations", func(t *testing.T) {
		t.Run("add required input field", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.create_basic" {
					newP.Operations[i].Input.Properties["sku_code"] = SchemaDef{Type: "string"}
					newP.Operations[i].Input.Required = append(newP.Operations[i].Input.Required, "sku_code")
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", "modified")
			if !ch.Breaking {
				t.Fatalf("expected adding required input field to be breaking: %+v", ch)
			}
		})

		t.Run("modify permission_keys", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.set_level_price" {
					newP.Operations[i].PermissionKeys.AllOf = []string{"price:admin"}
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.set_level_price", "modified")
			if !ch.Breaking {
				t.Fatalf("expected modifying permission_keys to be breaking: %+v", ch)
			}
		})

		t.Run("remove output_schema field", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.create_basic" {
					delete(newP.Operations[i].OutputSchema.Properties, "price")
					newP.Operations[i].OutputSchema.Required = []string{"product_id"}
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", "modified")
			if !ch.Breaking {
				t.Fatalf("expected removing output_schema field to be breaking: %+v", ch)
			}
		})

		t.Run("change request effect", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Requests {
				if newP.Requests[i].ID == "mall.product.search" {
					newP.Requests[i].Effect = "write"
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindRequest, "mall.product.search", "modified")
			if !ch.Breaking {
				t.Fatalf("expected changing request.effect to be breaking: %+v", ch)
			}
		})
	})

	t.Run("non-breaking additions and UI copy changes", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)

		// 1) Add new operation
		newP.Operations = append(newP.Operations, Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.archive",
			Object:         "mall.product",
			Role:           "action",
			Title:          "归档商品",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:archive"}},
			Confirm:        "required",
		})
		// 2) Add optional input parameter
		for i := range newP.Operations {
			if newP.Operations[i].ID == "mall.product.create_basic" {
				newP.Operations[i].Input.Properties["remark"] = SchemaDef{Type: "string", Title: "备注"}
			}
		}
		// 3) Modify UI copy only
		newP.UISections[0].Overrides.Fields["items"].Cell.DisabledReason = "规格未上架，暂不支持调整等级价"

		changes := Diff(oldP, newP)
		chAdd := requireDiffChange(t, changes, KindOperation, "mall.product.archive", "added")
		if chAdd.Breaking {
			t.Fatalf("expected added operation to be non-breaking: %+v", chAdd)
		}
		chOpt := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", "modified")
		if chOpt.Breaking {
			t.Fatalf("expected adding optional input field to be non-breaking: %+v", chOpt)
		}
		chUI := requireDiffChange(t, changes, KindUISection, newP.UISections[0].ID, "modified")
		if chUI.Breaking {
			t.Fatalf("expected UI copy change to be non-breaking: %+v", chUI)
		}
		assertDiffSorted(t, changes)
	})

	t.Run("deterministic sorting by Kind ID Action", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)

		newP.UISections[0].Title = "新标题"
		newP.Requests[0].Effect = "destructive"
		newP.Operations = append(newP.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.aaa_first",
			Role:       "action",
			Title:      "First",
		})
		newP.Operations = slices.DeleteFunc(newP.Operations, func(op Operation) bool {
			return op.ID == "mall.product.set_tags"
		})

		changes := Diff(oldP, newP)
		if len(changes) < 4 {
			t.Fatalf("expected at least 4 diff changes, got %d: %+v", len(changes), changes)
		}
		assertDiffSorted(t, changes)
	})
}

func requireDiffChange(t *testing.T, changes []DiffChange, kind, id, action string) DiffChange {
	t.Helper()
	for _, ch := range changes {
		if ch.Kind == kind && ch.ID == id && ch.Action == action {
			return ch
		}
	}
	t.Fatalf("expected diff change (%s, %s, %s), got: %+v", kind, id, action, changes)
	return DiffChange{}
}

func assertDiffSorted(t *testing.T, changes []DiffChange) {
	t.Helper()
	for i := 1; i < len(changes); i++ {
		prev, cur := changes[i-1], changes[i]
		less := prev.Kind < cur.Kind ||
			(prev.Kind == cur.Kind && prev.ID < cur.ID) ||
			(prev.Kind == cur.Kind && prev.ID == cur.ID && prev.Action <= cur.Action)
		if !less {
			t.Fatalf("diff changes not sorted at index %d: %+v before %+v", i, prev, cur)
		}
	}
}
