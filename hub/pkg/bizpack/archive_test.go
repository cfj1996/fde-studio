package bizpack

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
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

	t.Run("verifies signature before decompressing large bundle.jcs.json", func(t *testing.T) {
		largeBundle := make([]byte, 31*1024*1024)
		forgedSig := slices.Clone(findZipEntry(t, validEntries, "attestation.sig"))
		forgedSig[0] ^= 0xff

		raw := buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: findZipEntry(t, validEntries, "attestation.json"), mode: 0o644},
			{name: "attestation.sig", data: forgedSig, mode: 0o644},
			{name: "bundle.jcs.json", data: largeBundle, mode: 0o644},
			{name: "manifest.json", data: findZipEntry(t, validEntries, "manifest.json"), mode: 0o644},
		})

		// Corrupt bundle.jcs.json compressed bytes in-place so decompressing it would fail with flate/CRC error.
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("open zip reader: %v", err)
		}
		corrupted := slices.Clone(raw)
		for _, f := range zr.File {
			if f.Name == "bundle.jcs.json" {
				off, err := f.DataOffset()
				if err != nil {
					t.Fatalf("DataOffset: %v", err)
				}
				corrupted[off+int64(f.CompressedSize64)/2] ^= 0xff
			}
		}

		_, err = VerifyAndLoadArchive(corrupted, trusted, 1)
		if err == nil {
			t.Fatal("expected forged signature + 31MB bundle to be rejected")
		}
		if !strings.Contains(err.Error(), "signature verification failed") {
			t.Fatalf("expected signature verification failure before decompressing bundle.jcs.json, got: %v", err)
		}
	})

	t.Run("rejects duplicate JSON keys in attestation.json and manifest.json", func(t *testing.T) {
		origBundle := findZipEntry(t, validEntries, "bundle.jcs.json")
		origManifest := findZipEntry(t, validEntries, "manifest.json")
		origAtt := findZipEntry(t, validEntries, "attestation.json")

		// 1) Duplicate key inside attestation.json (validly signed!)
		dupAtt := bytes.Replace(origAtt, []byte(`"alg":"ed25519"`), []byte(`"alg":"ed25519","alg":"ed25519"`), 1)
		if bytes.Equal(dupAtt, origAtt) {
			t.Fatal("failed to inject duplicate key into attestation.json")
		}
		dupAttZip := buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: dupAtt, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, dupAtt), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: origManifest, mode: 0o644},
		})
		if _, err := VerifyAndLoadArchive(dupAttZip, trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject attestation.json with duplicate JSON keys")
		}

		// 2) Duplicate key inside manifest.json (with matching signed attestation!)
		dupManifest := bytes.Replace(origManifest, []byte(`"pack_id":"kp-mall"`), []byte(`"pack_id":"kp-mall","pack_id":"kp-mall"`), 1)
		if bytes.Equal(dupManifest, origManifest) {
			t.Fatal("failed to inject duplicate key into manifest.json")
		}
		conflictsDigest, err := computeConflictsDigest(p.Conflicts)
		if err != nil {
			t.Fatalf("computeConflictsDigest: %v", err)
		}
		attForDupManifest, err := marshalJCS(ArchiveAttestation{
			Alg:                     archiveAlgEd25519,
			KeyID:                   "studio-key-1",
			PackID:                  p.Manifest.ID,
			Version:                 p.Manifest.Version,
			SecurityEpoch:           p.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(origBundle),
			ManifestDigest:          sha256Digest(dupManifest),
			VerifiedAt:              ts.Format(time.RFC3339),
			ConflictsResolvedDigest: conflictsDigest,
		})
		if err != nil {
			t.Fatalf("marshalJCS(att): %v", err)
		}
		dupManifestZip := buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: attForDupManifest, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, attForDupManifest), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: dupManifest, mode: 0o644},
		})
		if _, err := VerifyAndLoadArchive(dupManifestZip, trusted, 1); err == nil {
			t.Fatal("expected VerifyAndLoadArchive to reject manifest.json with duplicate JSON keys")
		}
	})

	t.Run("rejects wrong-length trusted public keys without panic", func(t *testing.T) {
		for _, badPub := range []ed25519.PublicKey{nil, {}, make(ed25519.PublicKey, 16), make(ed25519.PublicKey, 64)} {
			_, err := VerifyAndLoadArchive(validRaw, map[string]ed25519.PublicKey{"studio-key-1": badPub}, 1)
			if err == nil {
				t.Fatalf("expected error for public key of length %d", len(badPub))
			}
		}
	})

	t.Run("rejects trailing JSON garbage and invalid attestation metadata", func(t *testing.T) {
		origBundle := findZipEntry(t, validEntries, "bundle.jcs.json")
		origManifest := findZipEntry(t, validEntries, "manifest.json")
		origAtt := findZipEntry(t, validEntries, "attestation.json")
		conflictsDigest, err := computeConflictsDigest(p.Conflicts)
		if err != nil {
			t.Fatalf("computeConflictsDigest: %v", err)
		}

		// Trailing garbage after attestation.json (even signed)
		trailAtt := append(slices.Clone(origAtt), []byte(`{"extra":1}`)...)
		if _, err := VerifyAndLoadArchive(buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: trailAtt, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, trailAtt), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: origManifest, mode: 0o644},
		}), trusted, 1); err == nil {
			t.Fatal("expected rejection for trailing JSON garbage in attestation.json")
		}

		// Trailing garbage after manifest.json (even signed)
		trailManifest := append(slices.Clone(origManifest), []byte(`{}`)...)
		attTrailManifest, _ := marshalJCS(ArchiveAttestation{
			Alg:                     archiveAlgEd25519,
			KeyID:                   "studio-key-1",
			PackID:                  p.Manifest.ID,
			Version:                 p.Manifest.Version,
			SecurityEpoch:           p.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(origBundle),
			ManifestDigest:          sha256Digest(trailManifest),
			VerifiedAt:              ts.Format(time.RFC3339),
			ConflictsResolvedDigest: conflictsDigest,
		})
		if _, err := VerifyAndLoadArchive(buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: attTrailManifest, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, attTrailManifest), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: trailManifest, mode: 0o644},
		}), trusted, 1); err == nil {
			t.Fatal("expected rejection for trailing JSON garbage in manifest.json")
		}

		// Trailing garbage after bundle.jcs.json (even signed)
		trailBundle := append(slices.Clone(origBundle), []byte(`{}`)...)
		attTrailBundle, _ := marshalJCS(ArchiveAttestation{
			Alg:                     archiveAlgEd25519,
			KeyID:                   "studio-key-1",
			PackID:                  p.Manifest.ID,
			Version:                 p.Manifest.Version,
			SecurityEpoch:           p.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(trailBundle),
			ManifestDigest:          sha256Digest(origManifest),
			VerifiedAt:              ts.Format(time.RFC3339),
			ConflictsResolvedDigest: conflictsDigest,
		})
		if _, err := VerifyAndLoadArchive(buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: attTrailBundle, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, attTrailBundle), mode: 0o644},
			{name: "bundle.jcs.json", data: trailBundle, mode: 0o644},
			{name: "manifest.json", data: origManifest, mode: 0o644},
		}), trusted, 1); err == nil {
			t.Fatal("expected rejection for trailing JSON garbage in bundle.jcs.json")
		}

		// Whitespace around key_id in attestation.json
		wsAtt, _ := marshalJCS(ArchiveAttestation{
			Alg:                     archiveAlgEd25519,
			KeyID:                   " studio-key-1 ",
			PackID:                  p.Manifest.ID,
			Version:                 p.Manifest.Version,
			SecurityEpoch:           p.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(origBundle),
			ManifestDigest:          sha256Digest(origManifest),
			VerifiedAt:              ts.Format(time.RFC3339),
			ConflictsResolvedDigest: conflictsDigest,
		})
		if _, err := VerifyAndLoadArchive(buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: wsAtt, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, wsAtt), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: origManifest, mode: 0o644},
		}), map[string]ed25519.PublicKey{" studio-key-1 ": pub}, 1); err == nil {
			t.Fatal("expected rejection for attestation key_id with surrounding whitespace")
		}

		// Year <= 1 verified_at (e.g. 0001-01-01T00:00:00+08:00 has non-zero UTC or year <= 1)
		zeroYearAtt, _ := marshalJCS(ArchiveAttestation{
			Alg:                     archiveAlgEd25519,
			KeyID:                   "studio-key-1",
			PackID:                  p.Manifest.ID,
			Version:                 p.Manifest.Version,
			SecurityEpoch:           p.Manifest.SecurityEpoch,
			BundleDigest:            sha256Digest(origBundle),
			ManifestDigest:          sha256Digest(origManifest),
			VerifiedAt:              "0001-01-01T08:00:00+08:00",
			ConflictsResolvedDigest: conflictsDigest,
		})
		if _, err := VerifyAndLoadArchive(buildRawZip(t, []rawZipEntry{
			{name: "attestation.json", data: zeroYearAtt, mode: 0o644},
			{name: "attestation.sig", data: ed25519.Sign(priv, zeroYearAtt), mode: 0o644},
			{name: "bundle.jcs.json", data: origBundle, mode: 0o644},
			{name: "manifest.json", data: origManifest, mode: 0o644},
		}), trusted, 1); err == nil {
			t.Fatal("expected rejection for year <= 1 verified_at timestamp")
		}
	})
}

func TestFlowLangFilesLoadPackAndVerifyArchive(t *testing.T) {
	const mallAPI = "connector mall_erp { protocol: http }\ntype Order { id: string }\n"
	const ordersFlow = "import mall from \"./mall.api\"\nflow list_orders {\n  output { ok: true }\n}\n"

	// Copy kp-mall to a temp dir and add apis/mall.api + flows/orders.flow
	tmpDir := t.TempDir()
	srcRoot := filepath.Join("testdata", "kp-mall")
	if err := filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		dst := filepath.Join(tmpDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	}); err != nil {
		t.Fatalf("copy kp-mall fixture: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "apis"), 0o755); err != nil {
		t.Fatalf("mkdir apis: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "flows"), 0o755); err != nil {
		t.Fatalf("mkdir flows: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "apis", "mall.api"), []byte(mallAPI), 0o644); err != nil {
		t.Fatalf("write apis/mall.api: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "flows", "orders.flow"), []byte(ordersFlow), 0o644); err != nil {
		t.Fatalf("write flows/orders.flow: %v", err)
	}

	// 1) LoadDir from disk loads apis/*.api and flows/*.flow cleanly
	p, err := LoadDir(os.DirFS(tmpDir))
	if err != nil {
		t.Fatalf("LoadDir(tmpDir): %v", err)
	}
	if p.APIFiles["apis/mall.api"] != mallAPI {
		t.Fatalf("APIFiles[apis/mall.api] = %q, want %q", p.APIFiles["apis/mall.api"], mallAPI)
	}
	if p.FlowFiles["flows/orders.flow"] != ordersFlow {
		t.Fatalf("FlowFiles[flows/orders.flow] = %q, want %q", p.FlowFiles["flows/orders.flow"], ordersFlow)
	}

	// 2) BuildArchive packs apis/mall.api and flows/orders.flow deterministically + VerifyAndLoadArchive reloads them
	pub, priv := mustGenerateEd25519Key(t)
	trusted := map[string]ed25519.PublicKey{"studio-key-1": pub}
	ts := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)

	raw1, err := BuildArchive(p, BuildOptions{KeyID: "studio-key-1", PrivateKey: priv, VerifiedAt: ts})
	if err != nil {
		t.Fatalf("BuildArchive: %v", err)
	}
	raw2, err := BuildArchive(p, BuildOptions{KeyID: "studio-key-1", PrivateKey: priv, VerifiedAt: ts})
	if err != nil {
		t.Fatalf("BuildArchive repeat: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("BuildArchive with FlowLang files must be byte-deterministic")
	}

	zipEntries := readRawZipEntries(t, raw1)
	if len(zipEntries) != 6 {
		t.Fatalf("expected 6 ZIP entries (4 core + 1 api + 1 flow), got %d", len(zipEntries))
	}
	if zipEntries[4].name != "apis/mall.api" || zipEntries[5].name != "flows/orders.flow" {
		t.Fatalf("unexpected sorted FlowLang ZIP entry order: %q, %q", zipEntries[4].name, zipEntries[5].name)
	}

	va, err := VerifyAndLoadArchive(raw1, trusted, 1)
	if err != nil {
		t.Fatalf("VerifyAndLoadArchive: %v", err)
	}
	if va.Pack.APIFiles["apis/mall.api"] != mallAPI {
		t.Fatalf("reloaded APIFiles[apis/mall.api] mismatch: %q", va.Pack.APIFiles["apis/mall.api"])
	}
	if va.Pack.FlowFiles["flows/orders.flow"] != ordersFlow {
		t.Fatalf("reloaded FlowFiles[flows/orders.flow] mismatch: %q", va.Pack.FlowFiles["flows/orders.flow"])
	}

	// 3) Tampering with apis/mall.api or flows/orders.flow must fail verification
	for _, target := range []string{"apis/mall.api", "flows/orders.flow"} {
		t.Run("tamper_"+target, func(t *testing.T) {
			tampered := make([]rawZipEntry, 0, len(zipEntries))
			for _, e := range zipEntries {
				cp := slices.Clone(e.data)
				if e.name == target {
					cp = append(cp, '\n')
				}
				tampered = append(tampered, rawZipEntry{name: e.name, data: cp, mode: e.mode})
			}
			if _, err := VerifyAndLoadArchive(buildRawZip(t, tampered), trusted, 1); err == nil {
				t.Fatalf("expected VerifyAndLoadArchive to reject tampered %s", target)
			}
		})
	}

	// 4) LoadDir directly from a ZIP archive loads apis/*.api and flows/*.flow, and rejects traversal
	t.Run("load_from_zip_and_reject_traversal", func(t *testing.T) {
		var diskEntries []rawZipEntry
		if err := filepath.WalkDir(tmpDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(tmpDir, path)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			diskEntries = append(diskEntries, rawZipEntry{
				name: filepath.ToSlash(rel),
				data: b,
				mode: 0o644,
			})
			return nil
		}); err != nil {
			t.Fatalf("walk tmpDir: %v", err)
		}
		goodZip := buildRawZip(t, diskEntries)
		zr, err := zip.NewReader(bytes.NewReader(goodZip), int64(len(goodZip)))
		if err != nil {
			t.Fatalf("zip.NewReader: %v", err)
		}
		loadedFromZip, err := LoadDir(zr)
		if err != nil {
			t.Fatalf("LoadDir(zip.Reader): %v", err)
		}
		if loadedFromZip.APIFiles["apis/mall.api"] != mallAPI || loadedFromZip.FlowFiles["flows/orders.flow"] != ordersFlow {
			t.Fatalf("ZIP LoadDir missing FlowLang files: apis=%+v flows=%+v", loadedFromZip.APIFiles, loadedFromZip.FlowFiles)
		}

		badZip := buildRawZip(t, append(slices.Clone(diskEntries), rawZipEntry{
			name: "apis/../evil.api",
			data: []byte("bad"),
			mode: 0o644,
		}))
		badZR, err := zip.NewReader(bytes.NewReader(badZip), int64(len(badZip)))
		if err != nil {
			t.Fatalf("zip.NewReader(bad): %v", err)
		}
		if _, err := LoadDir(badZR); err == nil {
			t.Fatal("expected LoadDir(zip.Reader) to reject path traversal entry")
		}
	})

	// 5) BuildArchive rejects invalid FlowLang paths
	t.Run("build_rejects_traversal_keys", func(t *testing.T) {
		badPack := mustLoadKpMall(t)
		badPack.APIFiles = map[string]string{"../evil.api": "x"}
		if _, err := BuildArchive(badPack, BuildOptions{KeyID: "studio-key-1", PrivateKey: priv, VerifiedAt: ts}); err == nil {
			t.Fatal("expected BuildArchive to reject traversal APIFiles key")
		}
	})
}
