package bizpack

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
)

// VerifyAndLoadArchive safely validates ZIP headers, verifies the Ed25519 signature
// and canonical JCS attestation BEFORE decompressing manifest.json and bundle.jcs.json,
// enforces anti-downgrade security_epoch, and re-runs full Hub semantic/publish checks.
func VerifyAndLoadArchive(
	data []byte,
	trustedKeys map[string]ed25519.PublicKey,
	minSecurityEpoch int,
) (*VerifiedArchive, error) {
	if len(data) == 0 {
		return nil, errors.New("bizpack: archive data is empty")
	}

	entries, err := indexArchiveEntries(data)
	if err != nil {
		return nil, err
	}

	// Read and verify small outer attestation files BEFORE decompressing manifest/bundle.
	sigBytes, err := readBoundedZipEntry(entries[archiveFileSignature], maxSignatureBytes)
	if err != nil {
		return nil, err
	}
	attBytes, err := readBoundedZipEntry(entries[archiveFileAttestation], maxAttestationBytes)
	if err != nil {
		return nil, err
	}
	att, err := verifyAttestationSignature(attBytes, sigBytes, trustedKeys)
	if err != nil {
		return nil, err
	}

	// Only after signature verification passes, decompress manifest.json & bundle.jcs.json
	// under the shared 32 MiB cumulative uncompressed byte budget.
	remaining := maxArchiveUncompressedBytes - int64(len(sigBytes)) - int64(len(attBytes))
	manifestBytes, err := readBoundedZipEntry(entries[archiveFileManifest], remaining)
	if err != nil {
		return nil, err
	}
	remaining -= int64(len(manifestBytes))
	bundleBytes, err := readBoundedZipEntry(entries[archiveFileBundle], remaining)
	if err != nil {
		return nil, err
	}

	if err := verifyOuterDigests(att, bundleBytes, manifestBytes); err != nil {
		return nil, err
	}

	manifest, err := decodeCanonicalManifest(manifestBytes)
	if err != nil {
		return nil, err
	}

	var pack Pack
	if err := decodeStrictJSON(bundleBytes, &pack, true); err != nil {
		return nil, fmt.Errorf("bizpack: decode bundle.jcs.json: %w", err)
	}

	digests, features, err := verifyPackConsistency(&pack, manifest, att, sha256Digest(bundleBytes))
	if err != nil {
		return nil, err
	}

	if pack.Manifest.SecurityEpoch < minSecurityEpoch {
		return nil, fmt.Errorf("bizpack: security_epoch %d is below minimum required %d",
			pack.Manifest.SecurityEpoch, minSecurityEpoch)
	}

	if issues := CheckPublishable(&pack, att.ApprovedLocalEvidence); len(issues) > 0 {
		first := issues[0]
		return nil, fmt.Errorf("bizpack: archive failed publish gate (%d issues, first: %s at %s: %s)",
			len(issues), first.Code, first.Path, first.Message)
	}

	return &VerifiedArchive{
		Pack:        &pack,
		Digests:     digests,
		Features:    features,
		KeyID:       att.KeyID,
		Attestation: att,
	}, nil
}

func indexArchiveEntries(data []byte) (map[string]*zip.File, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("bizpack: invalid zip archive: %w", err)
	}

	entries := make(map[string]*zip.File, 4)
	for _, f := range zr.File {
		if err := validateArchiveEntry(f); err != nil {
			return nil, err
		}
		if _, dup := entries[f.Name]; dup {
			return nil, fmt.Errorf("bizpack: duplicate archive entry %q", f.Name)
		}
		entries[f.Name] = f
	}
	if len(zr.File) != 4 || len(entries) != 4 {
		return nil, fmt.Errorf("bizpack: archive must contain exact 4 entries (got %d)", len(zr.File))
	}
	for _, required := range []string{
		archiveFileAttestation,
		archiveFileSignature,
		archiveFileBundle,
		archiveFileManifest,
	} {
		if _, ok := entries[required]; !ok {
			return nil, fmt.Errorf("bizpack: archive missing required entry %q", required)
		}
	}
	return entries, nil
}

func validateArchiveEntry(f *zip.File) error {
	name := f.Name
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, `\:`+"\x00") ||
		strings.Contains(name, "..") || strings.Contains(name, "/") {
		return fmt.Errorf("bizpack: unsafe archive entry path %q", name)
	}
	if !isAllowedArchiveEntry(name) {
		return fmt.Errorf("bizpack: unexpected archive entry %q", name)
	}
	if !f.Mode().IsRegular() {
		return fmt.Errorf("bizpack: non-regular archive entry %q (mode %v)", name, f.Mode())
	}
	return nil
}

func isAllowedArchiveEntry(name string) bool {
	switch name {
	case archiveFileAttestation, archiveFileSignature, archiveFileBundle, archiveFileManifest:
		return true
	default:
		return false
	}
}

func readBoundedZipEntry(f *zip.File, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 || f.UncompressedSize64 > uint64(maxBytes) {
		return nil, fmt.Errorf("bizpack: archive entry %q exceeds uncompressed size limit (%d bytes)",
			f.Name, maxBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("bizpack: open archive entry %q: %w", f.Name, err)
	}
	defer func() { _ = rc.Close() }()

	content, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("bizpack: read archive entry %q: %w", f.Name, err)
	}
	if int64(len(content)) > maxBytes {
		return nil, fmt.Errorf("bizpack: archive entry %q exceeds uncompressed size limit (%d bytes)",
			f.Name, maxBytes)
	}
	return content, nil
}

func verifyAttestationSignature(
	attBytes, sigBytes []byte,
	trustedKeys map[string]ed25519.PublicKey,
) (ArchiveAttestation, error) {
	var att ArchiveAttestation
	if err := decodeStrictJSON(attBytes, &att, false); err != nil {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: decode attestation.json: %w", err)
	}
	if att.Alg != archiveAlgEd25519 {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: unsupported attestation alg %q", att.Alg)
	}
	trimmedKeyID := strings.TrimSpace(att.KeyID)
	if trimmedKeyID == "" || trimmedKeyID != att.KeyID {
		return ArchiveAttestation{}, errors.New("bizpack: attestation key_id must be non-empty without surrounding whitespace")
	}
	if len(trustedKeys) == 0 {
		return ArchiveAttestation{}, errors.New("bizpack: trustedKeys map is empty")
	}
	pub, ok := trustedKeys[att.KeyID]
	if !ok || len(pub) != ed25519.PublicKeySize {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: untrusted or invalid key_id %q", att.KeyID)
	}
	if len(sigBytes) != ed25519.SignatureSize {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: invalid attestation.sig length %d (want %d)",
			len(sigBytes), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, attBytes, sigBytes) {
		return ArchiveAttestation{}, errors.New("bizpack: attestation signature verification failed")
	}
	canonAtt, err := marshalJCS(att)
	if err != nil {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: canonicalize attestation.json: %w", err)
	}
	if !bytes.Equal(canonAtt, attBytes) {
		return ArchiveAttestation{}, errors.New("bizpack: attestation.json is not canonical JCS")
	}
	if ts, err := time.Parse(time.RFC3339, att.VerifiedAt); err != nil || ts.IsZero() || ts.UTC().Year() <= 1 {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: invalid attestation verified_at %q", att.VerifiedAt)
	}
	return att, nil
}

func decodeCanonicalManifest(manifestBytes []byte) (ArchiveManifest, error) {
	var manifest ArchiveManifest
	if err := decodeStrictJSON(manifestBytes, &manifest, false); err != nil {
		return ArchiveManifest{}, fmt.Errorf("bizpack: decode manifest.json: %w", err)
	}
	canonManifest, err := marshalJCS(manifest)
	if err != nil {
		return ArchiveManifest{}, fmt.Errorf("bizpack: canonicalize manifest.json: %w", err)
	}
	if !bytes.Equal(canonManifest, manifestBytes) {
		return ArchiveManifest{}, errors.New("bizpack: manifest.json is not canonical JCS")
	}
	return manifest, nil
}

func verifyOuterDigests(att ArchiveAttestation, bundleBytes, manifestBytes []byte) error {
	actualBundle := sha256Digest(bundleBytes)
	if !digestEqual(actualBundle, att.BundleDigest) {
		return fmt.Errorf("bizpack: bundle_digest mismatch (actual %s, attestation %s)", actualBundle, att.BundleDigest)
	}
	actualManifest := sha256Digest(manifestBytes)
	if !digestEqual(actualManifest, att.ManifestDigest) {
		return fmt.Errorf("bizpack: manifest_digest mismatch (actual %s, attestation %s)", actualManifest, att.ManifestDigest)
	}
	return nil
}

func verifyPackConsistency(
	pack *Pack,
	manifest ArchiveManifest,
	att ArchiveAttestation,
	actualBundleDigest string,
) (Digests, []string, error) {
	if pack.Manifest.APIVersion != APIVersionV02 || manifest.APIVersion != APIVersionV02 {
		return Digests{}, nil, fmt.Errorf("bizpack: unsupported api_version (bundle=%q manifest=%q)",
			pack.Manifest.APIVersion, manifest.APIVersion)
	}
	if manifest.PackID != pack.Manifest.ID || att.PackID != pack.Manifest.ID ||
		manifest.Version != pack.Manifest.Version || att.Version != pack.Manifest.Version ||
		manifest.SecurityEpoch != pack.Manifest.SecurityEpoch || att.SecurityEpoch != pack.Manifest.SecurityEpoch {
		return Digests{}, nil, errors.New("bizpack: metadata mismatch between bundle.jcs.json, manifest.json, and attestation.json")
	}

	computedDigests, err := ComputeDigests(pack)
	if err != nil {
		return Digests{}, nil, fmt.Errorf("bizpack: recompute digests: %w", err)
	}
	if !digestEqual(computedDigests.BundleDigest, actualBundleDigest) ||
		!digestEqual(computedDigests.BundleDigest, manifest.Digests.BundleDigest) ||
		!digestEqual(computedDigests.SemanticDigest, manifest.Digests.SemanticDigest) ||
		!maps.Equal(computedDigests.OperationDigests, manifest.Digests.OperationDigests) {
		return Digests{}, nil, errors.New("bizpack: manifest.json digests do not match bundle.jcs.json")
	}

	computedFeatures := DeriveFeatures(pack)
	if !slices.Equal(computedFeatures, manifest.Features) {
		return Digests{}, nil, errors.New("bizpack: manifest.json features do not match bundle.jcs.json")
	}

	conflictsDigest, err := computeConflictsDigest(pack.Conflicts)
	if err != nil {
		return Digests{}, nil, fmt.Errorf("bizpack: recompute conflicts digest: %w", err)
	}
	if !digestEqual(conflictsDigest, att.ConflictsResolvedDigest) {
		return Digests{}, nil, errors.New("bizpack: attestation conflicts_resolved_digest mismatch")
	}

	return computedDigests, computedFeatures, nil
}

func decodeStrictJSON(data []byte, dst any, useNumber bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if useNumber {
		dec.UseNumber()
	}
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("unexpected trailing data after JSON document")
	}
	return nil
}

func digestEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
