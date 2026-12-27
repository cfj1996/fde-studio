package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

const (
	// MasterKeySize is the required byte length for AES-256 master keys (KEKs) and DEKs.
	MasterKeySize = 32
	gcmNonceSize  = 12
	dekAAD        = "fde-platform-dek-v1"
)

var (
	ErrInvalidKeySize  = errors.New("crypto: master key must be exactly 32 bytes (AES-256)")
	ErrUnknownKeyVer   = errors.New("crypto: unknown key_version")
	ErrInvalidEnvelope = errors.New("crypto: malformed envelope ciphertext")
	ErrVersionMismatch = errors.New("crypto: envelope key_version mismatch")
	ErrDecryptFailed   = errors.New("crypto: envelope decryption failed")
)

// EnvelopeCipher provides AES-256-GCM envelope encryption with versioned KEK rotation and DEK rewrap.
// Each secret is encrypted with a fresh random 256-bit DEK, which is then wrapped by the active KEK.
type EnvelopeCipher struct {
	mu             sync.RWMutex
	keys           map[int][]byte
	currentVersion int
}

// GenerateMasterKey generates a cryptographically random 32-byte AES-256 master key.
func GenerateMasterKey() ([]byte, error) {
	key := make([]byte, MasterKeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("crypto: generate master key: %w", err)
	}
	return key, nil
}

// NewEnvelopeCipher creates an EnvelopeCipher initialized with version 1 masterKey.
func NewEnvelopeCipher(masterKey []byte) (*EnvelopeCipher, error) {
	if len(masterKey) != MasterKeySize {
		return nil, ErrInvalidKeySize
	}
	copied := make([]byte, MasterKeySize)
	copy(copied, masterKey)
	return &EnvelopeCipher{
		keys: map[int][]byte{
			1: copied,
		},
		currentVersion: 1,
	}, nil
}

// NewEnvelopeCipherFromHex creates an EnvelopeCipher from a 64-character hex-encoded 32-byte key.
func NewEnvelopeCipherFromHex(hexKey string) (*EnvelopeCipher, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return nil, fmt.Errorf("crypto: decode hex master key: %w", err)
	}
	return NewEnvelopeCipher(raw)
}

// CurrentVersion returns the active KEK version.
func (c *EnvelopeCipher) CurrentVersion() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.currentVersion
}

// Encrypt encrypts plaintext using a fresh 256-bit DEK wrapped by the active KEK version.
// Envelope format: "env:v<version>:<b64(wrapNonce||wrappedDEK)>:<b64(dataNonce||ciphertext)>".
func (c *EnvelopeCipher) Encrypt(plaintext string) (string, int, error) {
	c.mu.RLock()
	ver := c.currentVersion
	kek := c.keys[ver]
	c.mu.RUnlock()

	if len(kek) != MasterKeySize {
		return "", 0, ErrUnknownKeyVer
	}

	dek := make([]byte, MasterKeySize)
	defer clear(dek)
	if _, err := io.ReadFull(rand.Reader, dek); err != nil {
		return "", 0, fmt.Errorf("crypto: generate DEK: %w", err)
	}

	dataBlob, err := sealGCM(dek, []byte(plaintext), []byte(dekAAD))
	if err != nil {
		return "", 0, fmt.Errorf("crypto: seal payload: %w", err)
	}

	wrappedDEK, err := sealGCM(kek, dek, kekAAD(ver))
	if err != nil {
		return "", 0, fmt.Errorf("crypto: wrap DEK: %w", err)
	}

	envelope := fmt.Sprintf("env:v%d:%s:%s",
		ver,
		base64.RawURLEncoding.EncodeToString(wrappedDEK),
		base64.RawURLEncoding.EncodeToString(dataBlob),
	)
	return envelope, ver, nil
}

// Decrypt unwraps the DEK with the KEK at keyVersion and decrypts the envelope payload.
func (c *EnvelopeCipher) Decrypt(ciphertext string, keyVersion int) (string, error) {
	envVer, wrappedDEK, dataBlob, err := parseEnvelope(ciphertext)
	if err != nil {
		return "", err
	}
	if envVer != keyVersion {
		return "", ErrVersionMismatch
	}

	c.mu.RLock()
	kek, ok := c.keys[keyVersion]
	c.mu.RUnlock()
	if !ok {
		return "", ErrUnknownKeyVer
	}

	dek, err := openGCM(kek, wrappedDEK, kekAAD(keyVersion))
	if err != nil {
		return "", ErrDecryptFailed
	}
	defer clear(dek)

	plainBytes, err := openGCM(dek, dataBlob, []byte(dekAAD))
	if err != nil {
		return "", ErrDecryptFailed
	}
	return string(plainBytes), nil
}

// RotateKey installs a new 32-byte KEK under currentVersion+1 while retaining older KEKs for decryption and rewrap.
func (c *EnvelopeCipher) RotateKey(newMasterKey []byte) (int, error) {
	if len(newMasterKey) != MasterKeySize {
		return 0, ErrInvalidKeySize
	}
	copied := make([]byte, MasterKeySize)
	copy(copied, newMasterKey)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.currentVersion++
	c.keys[c.currentVersion] = copied
	return c.currentVersion, nil
}

// Rewrap unwraps the envelope's DEK using oldKeyVersion and re-wraps it under the current KEK version
// without exposing or re-encrypting the underlying ciphertext payload.
func (c *EnvelopeCipher) Rewrap(ciphertext string, oldKeyVersion int) (string, int, error) {
	envVer, wrappedDEK, dataBlob, err := parseEnvelope(ciphertext)
	if err != nil {
		return "", 0, err
	}
	if envVer != oldKeyVersion {
		return "", 0, ErrVersionMismatch
	}

	c.mu.RLock()
	oldKEK, okOld := c.keys[oldKeyVersion]
	newVer := c.currentVersion
	newKEK, okNew := c.keys[newVer]
	c.mu.RUnlock()

	if !okOld || !okNew {
		return "", 0, ErrUnknownKeyVer
	}

	dek, err := openGCM(oldKEK, wrappedDEK, kekAAD(oldKeyVersion))
	if err != nil {
		return "", 0, ErrDecryptFailed
	}
	defer clear(dek)

	rewrappedDEK, err := sealGCM(newKEK, dek, kekAAD(newVer))
	if err != nil {
		return "", 0, fmt.Errorf("crypto: rewrap DEK: %w", err)
	}

	newEnvelope := fmt.Sprintf("env:v%d:%s:%s",
		newVer,
		base64.RawURLEncoding.EncodeToString(rewrappedDEK),
		base64.RawURLEncoding.EncodeToString(dataBlob),
	)
	return newEnvelope, newVer, nil
}

// MaskSecret returns a safe masked preview (e.g. "sk-...9a2f") suitable for API responses and logs.
// Plaintext API keys must NEVER be returned by GET endpoints or logged.
func MaskSecret(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "***"
	}
	suffix := s[len(s)-4:]
	if idx := strings.IndexByte(s, '-'); idx >= 2 && idx <= 4 && len(s) >= idx+7 {
		return s[:idx+1] + "..." + suffix
	}
	if idx := strings.IndexByte(s, '_'); idx >= 2 && idx <= 4 && len(s) >= idx+7 {
		return s[:idx+1] + "..." + suffix
	}
	return s[:2] + "..." + suffix
}

// HashToken returns the hex-encoded SHA-256 digest of a raw secret token (gateway key or invite token).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// VerifyTokenHash verifies a raw token against an expected hex-encoded SHA-256 digest in constant time.
func VerifyTokenHash(raw, expectedHash string) bool {
	if raw == "" || expectedHash == "" {
		return false
	}
	actual := HashToken(raw)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedHash)) == 1
}

// GeneratePrefixedToken generates a cryptographically random hex token with the given prefix.
func GeneratePrefixedToken(prefix string, numBytes int) (string, error) {
	if numBytes <= 0 {
		numBytes = 24
	}
	buf := make([]byte, numBytes)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", fmt.Errorf("crypto: generate token: %w", err)
	}
	return prefix + hex.EncodeToString(buf), nil
}

func kekAAD(version int) []byte {
	return []byte(fmt.Sprintf("fde-platform-kek-v%d", version))
}

func sealGCM(key, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcmNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, gcmNonceSize+len(plaintext)+gcm.Overhead())
	out = append(out, nonce...)
	out = gcm.Seal(out, nonce, plaintext, aad)
	return out, nil
}

func openGCM(key, blob, aad []byte) ([]byte, error) {
	if len(blob) < gcmNonceSize {
		return nil, ErrInvalidEnvelope
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := blob[:gcmNonceSize]
	ciphertext := blob[gcmNonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, err
	}
	return plain, nil
}

func parseEnvelope(ciphertext string) (int, []byte, []byte, error) {
	parts := strings.Split(ciphertext, ":")
	if len(parts) != 4 || parts[0] != "env" || !strings.HasPrefix(parts[1], "v") {
		return 0, nil, nil, ErrInvalidEnvelope
	}
	ver, err := strconv.Atoi(strings.TrimPrefix(parts[1], "v"))
	if err != nil || ver <= 0 {
		return 0, nil, nil, ErrInvalidEnvelope
	}
	wrappedDEK, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return 0, nil, nil, ErrInvalidEnvelope
	}
	dataBlob, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return 0, nil, nil, ErrInvalidEnvelope
	}
	return ver, wrappedDEK, dataBlob, nil
}
