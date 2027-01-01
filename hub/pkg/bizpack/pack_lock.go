package bizpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	PackLockFilename  = "pack.lock"
	PackLockVersionV1 = 1
)

// PackLock represents the deterministic dependency lockfile (`pack.lock`).
type PackLock struct {
	LockVersion int                      `yaml:"lock_version" json:"lock_version"`
	Packages    map[string]LockedPackage `yaml:"packages" json:"packages"`
}

// LockedPackage records cryptographic provenance for a single locked dependency package.
type LockedPackage struct {
	Version                string `yaml:"version" json:"version"`
	Mode                   string `yaml:"mode" json:"mode"`
	BundleSHA256           string `yaml:"bundle_sha256" json:"bundle_sha256"`
	SignerKeyID            string `yaml:"signer_key_id" json:"signer_key_id"`
	ExportedContractSHA256 string `yaml:"exported_contract_sha256,omitempty" json:"exported_contract_sha256,omitempty"`
	VendorDir              string `yaml:"vendor_dir,omitempty" json:"vendor_dir,omitempty"`
	VendorSHA256           string `yaml:"vendor_sha256,omitempty" json:"vendor_sha256,omitempty"`
}

// ComputeVendorDirDigest deterministically hashes all files under vendorDir+"/"
// in sorted relative-path order using length-prefixed framing and returns "sha256:<hex>".
// Returns "" if vendorDir is empty/invalid or has no matching files.
func ComputeVendorDirDigest(vendorFiles map[string]string, vendorDir string) string {
	dir := strings.TrimSuffix(path.Clean(strings.TrimSpace(vendorDir)), "/")
	if dir == "" || dir == "." || dir == "/" || len(vendorFiles) == 0 {
		return ""
	}
	prefix := dir + "/"
	keys := sortedVendorFileKeys(vendorFiles, prefix)
	if len(keys) == 0 {
		return ""
	}
	h := sha256.New()
	for _, fullPath := range keys {
		rel := strings.TrimPrefix(fullPath, prefix)
		content := vendorFiles[fullPath]
		_, _ = fmt.Fprintf(h, "%d:%s\x00%d:", len(rel), rel, len(content))
		_, _ = io.WriteString(h, content)
		_, _ = h.Write([]byte{'\n'})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// LoadPackLock loads optional `pack.lock` from fsys, returning (nil, nil) when absent.
func LoadPackLock(fsys fs.FS) (*PackLock, error) {
	if fsys == nil {
		return nil, nil
	}
	info, err := ensureNoSymlinkChain(fsys, PackLockFilename)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s: expected regular file, got directory", PackLockFilename)
	}
	raw, err := fs.ReadFile(fsys, PackLockFilename)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", PackLockFilename, err)
	}
	return ParsePackLock(raw)
}

// ParsePackLock strictly parses YAML 1.2 bytes into a PackLock.
func ParsePackLock(data []byte) (*PackLock, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%s: lockfile is empty", PackLockFilename)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", PackLockFilename, err)
	}
	if err := validateYAML12Node(&root, PackLockFilename, false); err != nil {
		return nil, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var lock PackLock
	if err := dec.Decode(&lock); err != nil {
		return nil, fmt.Errorf("%s: %w", PackLockFilename, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: unexpected trailing YAML document", PackLockFilename)
	}
	if lock.LockVersion != PackLockVersionV1 {
		return nil, fmt.Errorf("%s: unsupported lock_version %d (want %d)", PackLockFilename, lock.LockVersion, PackLockVersionV1)
	}
	if lock.Packages == nil {
		lock.Packages = make(map[string]LockedPackage)
	}
	return &lock, nil
}

// MarshalPackLock deterministically serializes lock into canonical YAML bytes for .fdepack embedding.
func MarshalPackLock(lock *PackLock) ([]byte, error) {
	if lock == nil {
		return nil, errors.New("bizpack: pack lock is nil")
	}
	cp := PackLock{
		LockVersion: lock.LockVersion,
		Packages:    make(map[string]LockedPackage, len(lock.Packages)),
	}
	for k, v := range lock.Packages {
		cp.Packages[k] = v
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("bizpack: marshal pack.lock: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("bizpack: close pack.lock encoder: %w", err)
	}
	return buf.Bytes(), nil
}
