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

const (
	archiveFileAttestation = "attestation.json"
	archiveFileSignature   = "attestation.sig"
	archiveFileBundle      = "bundle.jcs.json"
	archiveFileManifest    = "manifest.json"

	archiveAlgEd25519           = "ed25519"
	maxArchiveUncompressedBytes = 32 * 1024 * 1024
)

// BuildOptions configures deterministic .fdepack archive creation and signing.
type BuildOptions struct {
	KeyID                 string
	PrivateKey            ed25519.PrivateKey
	VerifiedAt            time.Time // Written only to outer attestation.json; never affects bundle.jcs.json.
	ApprovedLocalEvidence map[string]string
}

// ArchiveManifest is the canonical manifest.json embedded inside a .fdepack archive.
type ArchiveManifest struct {
	APIVersion    string   `json:"api_version"`
	PackID        string   `json:"pack_id"`
	Version       string   `json:"version"`
	SecurityEpoch int      `json:"security_epoch"`
	Digests       Digests  `json:"digests"`
	Features      []string `json:"features"`
}

// ArchiveAttestation is the signed outer metadata envelope (attestation.json).
type ArchiveAttestation struct {
	Alg                     string            `json:"alg"`
	KeyID                   string            `json:"key_id"`
	PackID                  string            `json:"pack_id"`
	Version                 string            `json:"version"`
	SecurityEpoch           int               `json:"security_epoch"`
	BundleDigest            string            `json:"bundle_digest"`
	ManifestDigest          string            `json:"manifest_digest"`
	VerifiedAt              string            `json:"verified_at"`
	ConflictsResolvedDigest string            `json:"conflicts_resolved_digest"`
	ApprovedLocalEvidence   map[string]string `json:"approved_local_evidence,omitempty"`
}

// VerifiedArchive holds a cryptographically and semantically verified BizPack archive.
type VerifiedArchive struct {
	Pack        *Pack
	Digests     Digests
	Features    []string
	KeyID       string
	Attestation ArchiveAttestation
}

type archiveEntry struct {
	name string
	data []byte
}

// BuildArchive validates p against the publish gate and produces a deterministic,
// Ed25519-signed .fdepack ZIP archive without mutating p.
func BuildArchive(p *Pack, opts BuildOptions) ([]byte, error) {
	if err := validateBuildInputs(p, opts); err != nil {
		return nil, err
	}
	if issues := CheckPublishable(p, opts.ApprovedLocalEvidence); len(issues) > 0 {
		first := issues[0]
		return nil, fmt.Errorf("bizpack: pack is not publishable (%d issues, first: %s at %s: %s)",
			len(issues), first.Code, first.Path, first.Message)
	}

	bundleBytes, err := CanonicalBundleJSON(p)
	if err != nil {
		return nil, fmt.Errorf("bizpack: canonicalize bundle: %w", err)
	}
	digests, err := ComputeDigests(p)
	if err != nil {
		return nil, fmt.Errorf("bizpack: compute digests: %w", err)
	}
	features := DeriveFeatures(p)

	manifestBytes, err := marshalJCS(ArchiveManifest{
		APIVersion:    p.Manifest.APIVersion,
		PackID:        p.Manifest.ID,
		Version:       p.Manifest.Version,
		SecurityEpoch: p.Manifest.SecurityEpoch,
		Digests:       digests,
		Features:      features,
	})
	if err != nil {
		return nil, fmt.Errorf("bizpack: marshal manifest.json: %w", err)
	}

	conflictsDigest, err := computeConflictsDigest(p.Conflicts)
	if err != nil {
		return nil, fmt.Errorf("bizpack: compute conflicts digest: %w", err)
	}

	verifiedAt := opts.VerifiedAt.UTC()
	if opts.VerifiedAt.IsZero() {
		verifiedAt = time.Now().UTC().Truncate(time.Second)
	}

	attBytes, err := marshalJCS(ArchiveAttestation{
		Alg:                     archiveAlgEd25519,
		KeyID:                   opts.KeyID,
		PackID:                  p.Manifest.ID,
		Version:                 p.Manifest.Version,
		SecurityEpoch:           p.Manifest.SecurityEpoch,
		BundleDigest:            sha256Digest(bundleBytes),
		ManifestDigest:          sha256Digest(manifestBytes),
		VerifiedAt:              verifiedAt.Format(time.RFC3339Nano),
		ConflictsResolvedDigest: conflictsDigest,
		ApprovedLocalEvidence:   cloneStringMap(opts.ApprovedLocalEvidence),
	})
	if err != nil {
		return nil, fmt.Errorf("bizpack: marshal attestation.json: %w", err)
	}

	sigBytes := ed25519.Sign(opts.PrivateKey, attBytes)
	entries := []archiveEntry{
		{name: archiveFileAttestation, data: attBytes},
		{name: archiveFileSignature, data: sigBytes},
		{name: archiveFileBundle, data: bundleBytes},
		{name: archiveFileManifest, data: manifestBytes},
	}
	return writeDeterministicZip(entries)
}

func validateBuildInputs(p *Pack, opts BuildOptions) error {
	if p == nil {
		return errors.New("bizpack: pack is nil")
	}
	trimmed := strings.TrimSpace(opts.KeyID)
	if trimmed == "" || trimmed != opts.KeyID {
		return errors.New("bizpack: build options key_id must be non-empty without surrounding whitespace")
	}
	if len(opts.PrivateKey) != ed25519.PrivateKeySize {
		return fmt.Errorf("bizpack: invalid ed25519 private key length %d (want %d)",
			len(opts.PrivateKey), ed25519.PrivateKeySize)
	}
	return nil
}

func writeDeterministicZip(entries []archiveEntry) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fixedTime := time.Unix(0, 0).UTC()
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:     e.name,
			Method:   zip.Deflate,
			Modified: fixedTime,
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, fmt.Errorf("bizpack: create zip entry %q: %w", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			return nil, fmt.Errorf("bizpack: write zip entry %q: %w", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("bizpack: close zip archive: %w", err)
	}
	return buf.Bytes(), nil
}

// VerifyAndLoadArchive safely unpacks a .fdepack archive, verifies its Ed25519 signature,
// content digests, anti-downgrade security_epoch, and re-runs full Hub semantic/publish checks.
func VerifyAndLoadArchive(
	data []byte,
	trustedKeys map[string]ed25519.PublicKey,
	minSecurityEpoch int,
) (*VerifiedArchive, error) {
	if len(data) == 0 {
		return nil, errors.New("bizpack: archive data is empty")
	}

	files, err := extractArchiveFiles(data)
	if err != nil {
		return nil, err
	}

	att, err := verifyAttestationSignature(files[archiveFileAttestation], files[archiveFileSignature], trustedKeys)
	if err != nil {
		return nil, err
	}

	bundleBytes := files[archiveFileBundle]
	manifestBytes := files[archiveFileManifest]
	if err := verifyOuterDigests(att, bundleBytes, manifestBytes); err != nil {
		return nil, err
	}

	var manifest ArchiveManifest
	if err := decodeStrictJSON(manifestBytes, &manifest, false); err != nil {
		return nil, fmt.Errorf("bizpack: decode manifest.json: %w", err)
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

func extractArchiveFiles(data []byte) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("bizpack: invalid zip archive: %w", err)
	}

	files := make(map[string][]byte, 4)
	var totalRead int64
	for _, f := range zr.File {
		if err := validateArchiveEntry(f); err != nil {
			return nil, err
		}
		if _, dup := files[f.Name]; dup {
			return nil, fmt.Errorf("bizpack: duplicate archive entry %q", f.Name)
		}

		remaining := maxArchiveUncompressedBytes - totalRead
		if remaining < 0 || f.UncompressedSize64 > uint64(remaining) {
			return nil, fmt.Errorf("bizpack: archive uncompressed size exceeds limit (%d bytes)", maxArchiveUncompressedBytes)
		}

		content, err := readBoundedZipEntry(f, remaining)
		if err != nil {
			return nil, err
		}
		totalRead += int64(len(content))
		files[f.Name] = content
	}

	for _, required := range []string{
		archiveFileAttestation,
		archiveFileSignature,
		archiveFileBundle,
		archiveFileManifest,
	} {
		if _, ok := files[required]; !ok {
			return nil, fmt.Errorf("bizpack: archive missing required entry %q", required)
		}
	}
	return files, nil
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
			f.Name, maxArchiveUncompressedBytes)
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
	if strings.TrimSpace(att.KeyID) == "" {
		return ArchiveAttestation{}, errors.New("bizpack: attestation key_id is empty")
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
	if ts, err := time.Parse(time.RFC3339, att.VerifiedAt); err != nil || ts.IsZero() {
		return ArchiveAttestation{}, fmt.Errorf("bizpack: invalid attestation verified_at %q", att.VerifiedAt)
	}
	return att, nil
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

func computeConflictsDigest(conflicts []Conflict) (string, error) {
	cp := make([]Conflict, len(conflicts))
	copy(cp, conflicts)
	if err := sortSliceByID(cp, func(c Conflict) string { return c.ID }); err != nil {
		return "", err
	}
	raw, err := marshalJCS(cp)
	if err != nil {
		return "", err
	}
	return sha256Digest(raw), nil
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

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
