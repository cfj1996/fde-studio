package bizpack

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"sort"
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
	maxAttestationBytes         = 1 * 1024 * 1024
	maxSignatureBytes           = ed25519.SignatureSize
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
	APIVersion      string            `json:"api_version"`
	PackID          string            `json:"pack_id"`
	Version         string            `json:"version"`
	SecurityEpoch   int               `json:"security_epoch"`
	Digests         Digests           `json:"digests"`
	Features        []string          `json:"features"`
	FlowLangDigests map[string]string `json:"flowlang_digests,omitempty"`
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

	flowLangEntries, flowLangDigests, err := collectPackFlowLangArchiveEntries(p)
	if err != nil {
		return nil, err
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
		APIVersion:      p.Manifest.APIVersion,
		PackID:          p.Manifest.ID,
		Version:         p.Manifest.Version,
		SecurityEpoch:   p.Manifest.SecurityEpoch,
		Digests:         digests,
		Features:        features,
		FlowLangDigests: flowLangDigests,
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
	entries := make([]archiveEntry, 0, 4+len(flowLangEntries))
	entries = append(entries,
		archiveEntry{name: archiveFileAttestation, data: attBytes},
		archiveEntry{name: archiveFileSignature, data: sigBytes},
		archiveEntry{name: archiveFileBundle, data: bundleBytes},
		archiveEntry{name: archiveFileManifest, data: manifestBytes},
	)
	entries = append(entries, flowLangEntries...)
	return writeDeterministicZip(entries)
}

func collectPackFlowLangArchiveEntries(p *Pack) ([]archiveEntry, map[string]string, error) {
	total := len(p.APIFiles) + len(p.FlowFiles)
	if total == 0 {
		return nil, nil, nil
	}
	entries := make([]archiveEntry, 0, total)
	digests := make(map[string]string, total)

	apiKeys := make([]string, 0, len(p.APIFiles))
	for k := range p.APIFiles {
		if err := validateFlowLangRelPath(k, "apis/", ".api"); err != nil {
			return nil, nil, err
		}
		apiKeys = append(apiKeys, k)
	}
	sort.Strings(apiKeys)
	for _, k := range apiKeys {
		raw := []byte(p.APIFiles[k])
		entries = append(entries, archiveEntry{name: k, data: raw})
		digests[k] = sha256Digest(raw)
	}

	flowKeys := make([]string, 0, len(p.FlowFiles))
	for k := range p.FlowFiles {
		if err := validateFlowLangRelPath(k, "flows/", ".flow"); err != nil {
			return nil, nil, err
		}
		flowKeys = append(flowKeys, k)
	}
	sort.Strings(flowKeys)
	for _, k := range flowKeys {
		raw := []byte(p.FlowFiles[k])
		entries = append(entries, archiveEntry{name: k, data: raw})
		digests[k] = sha256Digest(raw)
	}

	return entries, digests, nil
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

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
